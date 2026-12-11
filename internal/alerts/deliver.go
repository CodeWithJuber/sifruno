package alerts

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"syscall"
	"time"
)

// The rules every request out follows (each has a test in deliver_test.go):
//   - only an https:// address of the shape ValidWebhook takes;
//   - no redirect is followed: a 3xx answer is a failed delivery;
//   - the whole request has DeliveryTimeout;
//   - at most maxAnswerBytes of the answer are read, then dropped: the
//     answer is never shown or stored, only its status code;
//   - the connection goes to the resolved IP only when it is not loopback,
//     link-local (which covers the cloud metadata address 169.254.169.254),
//     a cloud metadata address that is not link-local (metadataAddresses),
//     unspecified, "this network" (0.0.0.0/8), broadcast or multicast. It
//     is checked at connect time on the IP the dialer uses, so a name that
//     resolves, or re-resolves, to such an address is refused. Other
//     private network addresses are allowed: a host may run its own chat
//     server;
//   - no proxy from the environment: the check is on the receiver's IP;
//   - the address never appears in a Reason, a log line or an error.
const (
	DeliveryTimeout = 10 * time.Second
	maxAnswerBytes  = 4 << 10
)

// Result is what a delivery did, in words the panel may show and keep.
type Result struct {
	Delivered bool
	Status    int // the receiver's HTTP status; 0 when none came
	Reason    string
}

// errBlockedAddress is the dial check's refusal.
var errBlockedAddress = errors.New("alerts: the address is one the panel does not send to")

// Sender posts messages. The zero value is not usable; use NewSender.
type Sender struct {
	client *http.Client
}

// senderOptions are for tests only: the test server's loopback address and
// its certificate.
type senderOptions struct {
	allowLoopback bool
	roots         *x509.CertPool
	timeout       time.Duration
}

// NewSender is the panel's sender, with every rule above.
func NewSender() *Sender { return newSender(senderOptions{}) }

func newSender(o senderOptions) *Sender {
	if o.timeout == 0 {
		o.timeout = DeliveryTimeout
	}
	dialer := &net.Dialer{Timeout: o.timeout, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return errBlockedAddress
		}
		if !allowedIP(net.ParseIP(host), o.allowLoopback) {
			return errBlockedAddress
		}
		return nil
	}}
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            dialer.DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: o.roots},
		TLSHandshakeTimeout:    o.timeout,
		ResponseHeaderTimeout:  o.timeout,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 16 << 10,
	}
	return &Sender{client: &http.Client{
		Transport:     transport,
		Timeout:       o.timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// metadataAddresses are the cloud metadata services that do not sit at a
// link-local address, from each provider's own documentation: Amazon EC2
// over IPv6, Google Compute Engine over IPv6, and Alibaba Cloud ECS. They
// lie in private or shared ranges that are otherwise allowed, and nobody's
// chat server lives at them.
var metadataAddresses = []net.IP{net.ParseIP("fd00:ec2::254"), net.ParseIP("fd20:ce::254"), net.ParseIP("100.100.100.200")}

// allowedIP is the dial check: the IP the connection is about to use.
func allowedIP(ip net.IP, allowLoopback bool) bool {
	if ip == nil {
		return false
	}
	for _, metadata := range metadataAddresses {
		if ip.Equal(metadata) {
			return false
		}
	}
	if ip.IsLoopback() {
		return allowLoopback
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	if v4 := ip.To4(); v4 != nil && (v4[0] == 0 || v4.Equal(net.IPv4bcast)) {
		return false
	}
	return true
}

// Send posts m to address as JSON and answers what happened. It never
// returns the address or the receiver's words.
func (s *Sender) Send(ctx context.Context, address string, m Message) Result {
	if ValidWebhook(address) != nil {
		return Result{Reason: "The saved address is not a whole https:// address, so nothing was sent."}
	}
	body, err := json.Marshal(m)
	if err != nil {
		return Result{Reason: "The message could not be put together, so nothing was sent."}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return Result{Reason: "The saved address could not be used, so nothing was sent."}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Sifruno-alerts")
	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Reason: failure(err)}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxAnswerBytes))
	_ = resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return Result{Delivered: true, Status: resp.StatusCode, Reason: fmt.Sprintf("Delivered: the receiver answered HTTP %d.", resp.StatusCode)}
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return Result{Status: resp.StatusCode, Reason: fmt.Sprintf("Not delivered: the receiver answered with a redirect (HTTP %d), which the panel does not follow. Use the final address the tool gives you.", resp.StatusCode)}
	case resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 || resp.StatusCode == 410:
		return Result{Status: resp.StatusCode, Reason: fmt.Sprintf("Not delivered: the receiver refused it (HTTP %d). The webhook may have been removed or its address copied wrong; make a new one and save its address.", resp.StatusCode)}
	default:
		return Result{Status: resp.StatusCode, Reason: fmt.Sprintf("Not delivered: the receiver answered HTTP %d. The panel tries again at the next check, in 5 minutes.", resp.StatusCode)}
	}
}

// failure words a request that got no answer, from the kind of error only:
// the error's own text holds the address.
func failure(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	var hostname x509.HostnameError
	switch {
	case errors.Is(err, errBlockedAddress):
		return "Not sent: the address leads to this server itself or to a reserved network address (loopback, link-local, a cloud metadata service, or multicast), which the panel does not send to."
	case errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
		return fmt.Sprintf("Not delivered: the receiver did not answer within %d seconds.", int(DeliveryTimeout/time.Second))
	case errors.As(err, &dns):
		return "Not delivered: the address's host name could not be found. Check the address."
	case errors.As(err, &cert) || errors.As(err, &unknown) || errors.As(err, &hostname):
		return "Not delivered: the receiver's certificate is not valid for its address, so the panel did not send the message."
	case errors.Is(err, syscall.ECONNREFUSED):
		return "Not delivered: the receiver refused the connection."
	default:
		return "Not delivered: the connection to the receiver failed."
	}
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}
