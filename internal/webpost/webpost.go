// Package webpost posts one JSON message to an https:// address an admin typed
// in: the alerts' webhook (internal/alerts) and the event webhooks
// (internal/webhooks). Such an address is a secret, for chat services and
// automation tools put their token into it.
package webpost

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/netguard"
)

// The rules every request out follows (each has a test in
// internal/alerts/deliver_test.go or internal/webhooks):
//   - only an https:// address of the shape ValidAddress takes;
//   - no redirect is followed: a 3xx answer is a failed delivery;
//   - the whole request has Timeout;
//   - at most maxAnswerBytes of the answer are read, then dropped: the
//     answer is never shown or stored, only its status code;
//   - the connection goes to the resolved IP only when it is not loopback,
//     link-local (which covers the cloud metadata address 169.254.169.254),
//     a cloud metadata address that is not link-local, unspecified,
//     "this network" (0.0.0.0/8), broadcast or multicast (internal/netguard).
//     It is checked at connect time on the IP the dialer uses, so a name that
//     resolves, or re-resolves, to such an address is refused. Other
//     private network addresses are allowed: a host may run its own chat
//     server;
//   - no proxy from the environment: the check is on the receiver's IP;
//   - the address never appears in a Reason, a log line or an error.
const (
	Timeout        = 10 * time.Second
	maxAnswerBytes = 4 << 10
	// MaxAddress is the longest address, in bytes.
	MaxAddress = 2048
	maxHost    = 253 // the longest name DNS has
)

// Result is what a delivery did, in words the panel may show and keep.
type Result struct {
	Delivered bool
	Status    int // the receiver's HTTP status; 0 when none came
	Reason    string
}

// ErrAddress: the address is not one the panel sends to. Its text never holds
// the address.
var ErrAddress = errors.New("the address must be a whole https:// address, such as https://hooks.example.com/services/…, without a user name or password, spaces or line breaks, and at most 2048 characters")

// ValidAddress checks the address's shape as the host contact's support page
// is checked: an absolute https:// address with a host and no user name or
// password; no control characters, spaces or backslashes.
func ValidAddress(s string) error {
	if !utf8.ValidString(s) || len(s) > MaxAddress || !strings.HasPrefix(s, "https://") || strings.ContainsAny(s, "\\") || strings.ContainsFunc(s, unicode.IsSpace) || strings.ContainsFunc(s, unicode.IsControl) {
		return ErrAddress
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Hostname() == "" || len(u.Hostname()) > maxHost {
		return ErrAddress
	}
	return nil
}

// Host is a saved address's host name, which the panel may show; "" when there
// is none.
func Host(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// Options are for tests only, but for the zero value: the test server's
// loopback address and its certificate.
type Options struct {
	AllowLoopback bool
	Roots         *x509.CertPool
	Timeout       time.Duration
}

// Client is a client with every rule above, when o is the zero value.
func Client(o Options) *http.Client {
	if o.Timeout == 0 {
		o.Timeout = Timeout
	}
	dialer := &net.Dialer{Timeout: o.Timeout, Control: netguard.Control(o.AllowLoopback)}
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            dialer.DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: o.Roots},
		TLSHandshakeTimeout:    o.Timeout,
		ResponseHeaderTimeout:  o.Timeout,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 16 << 10,
	}
	return &http.Client{
		Transport:     transport,
		Timeout:       o.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Post posts body, which is JSON, to address with a client of Client, and
// answers what happened. It never returns the address or the receiver's
// words. later ends the reason when the receiver had trouble of its own (an
// HTTP 500): what the panel does next.
func Post(ctx context.Context, client *http.Client, address string, header http.Header, body []byte, later string) Result {
	if ValidAddress(address) != nil {
		return Result{Reason: "The saved address is not a whole https:// address, so nothing was sent."}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return Result{Reason: "The saved address could not be used, so nothing was sent."}
	}
	for name, values := range header {
		req.Header[name] = values
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return Result{Reason: Failure(err)}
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
		return Result{Status: resp.StatusCode, Reason: fmt.Sprintf("Not delivered: the receiver answered HTTP %d.%s", resp.StatusCode, later)}
	}
}

// Failure words a request that got no answer, from the kind of error only:
// the error's own text holds the address.
func Failure(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	var hostname x509.HostnameError
	switch {
	case errors.Is(err, netguard.ErrBlocked):
		return "Not sent: the address leads to this server itself or to a reserved network address (loopback, link-local, a cloud metadata service, or multicast), which the panel does not send to."
	case errors.As(err, &dns) && dns.IsNotFound:
		return "Not delivered: the address's host name could not be found. Check the address."
	case errors.As(err, &dns):
		return "Not delivered: the address's host name could not be looked up just now, because this server's DNS resolver did not answer or reported an error. The address may be right. If a later try fails too, check the resolver this server uses (/etc/resolv.conf)."
	case errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
		return fmt.Sprintf("Not delivered: the receiver did not answer within %d seconds.", int(Timeout/time.Second))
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
