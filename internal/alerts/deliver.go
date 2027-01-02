package alerts

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"time"

	"sifruno/internal/netguard"
	"sifruno/internal/webpost"
)

// DeliveryTimeout is how long one message may take. The rules every request
// out follows are internal/webpost's; deliver_test.go tests them here.
const DeliveryTimeout = webpost.Timeout

// Result is what a delivery did, in words the panel may show and keep.
type Result = webpost.Result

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

// NewSender is the panel's sender, with every rule.
func NewSender() *Sender { return newSender(senderOptions{}) }

func newSender(o senderOptions) *Sender {
	return &Sender{client: webpost.Client(webpost.Options{AllowLoopback: o.allowLoopback, Roots: o.roots, Timeout: o.timeout})}
}

// allowedIP is the dial check: the IP the connection is about to use.
func allowedIP(ip net.IP, allowLoopback bool) bool { return netguard.Allowed(ip, allowLoopback) }

func failure(err error) string { return webpost.Failure(err) }

// Send posts m to address as JSON and answers what happened. It never
// returns the address or the receiver's words.
func (s *Sender) Send(ctx context.Context, address string, m Message) Result {
	body, err := json.Marshal(m)
	if err != nil {
		return Result{Reason: "The message could not be put together, so nothing was sent."}
	}
	return webpost.Post(ctx, s.client, address, http.Header{"User-Agent": {"Sifruno-alerts"}}, body, " The panel tries again at the next check, in 5 minutes.")
}
