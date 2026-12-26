package alerts

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// tlsServer is an HTTPS test server on loopback and a sender that trusts
// its certificate and may reach loopback (the test-only options).
func tlsServer(t *testing.T, h http.HandlerFunc) (*httptest.Server, *Sender) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	return srv, newSender(senderOptions{allowLoopback: true, roots: roots})
}

// noAddress fails when a result's words hold the address or its token.
func noAddress(t *testing.T, r Result, address string) {
	t.Helper()
	if strings.Contains(r.Reason, address) || strings.Contains(r.Reason, "SYNTHETIC") {
		t.Fatalf("the reason holds the address: %q", r.Reason)
	}
}

func TestDeliveryBodyShape(t *testing.T) {
	var got map[string]json.RawMessage
	var contentType string
	srv, sender := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		contentType = r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		w.WriteHeader(http.StatusNoContent)
	})
	address := srv.URL + "/services/SYNTHETIC"
	res := sender.Send(t.Context(), address, newMessage("host1", []Finding{{Key: "disk:disk-1", Kind: KindDisk, Title: "Volume 1 is 91% full", Since: now}}, nil))
	if !res.Delivered || res.Status != 204 || contentType != "application/json" {
		t.Fatalf("%+v %q", res, contentType)
	}
	noAddress(t, res, address)
	if len(got) != 4 || got["text"] == nil || got["server"] == nil || got["new"] == nil || string(got["resolved"]) != "[]" {
		t.Fatalf("keys: %v", got)
	}
	var text string
	_ = json.Unmarshal(got["text"], &text)
	if !strings.HasPrefix(text, "Sifruno on host1: 1 thing needs attention.") {
		t.Fatalf("text: %q", text)
	}
}

func TestDeliveryDoesNotFollowRedirects(t *testing.T) {
	var followed atomic.Bool
	other, _ := tlsServer(t, func(w http.ResponseWriter, r *http.Request) { followed.Store(true) })
	srv, sender := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/elsewhere", http.StatusTemporaryRedirect)
	})
	res := sender.Send(t.Context(), srv.URL+"/services/SYNTHETIC", testMessage("h"))
	if res.Delivered || res.Status != 307 || !strings.Contains(res.Reason, "redirect") || followed.Load() {
		t.Fatalf("%+v followed=%v", res, followed.Load())
	}
}

func TestDeliveryTimesOut(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	sender := newSender(senderOptions{allowLoopback: true, roots: roots, timeout: 300 * time.Millisecond})
	start := time.Now()
	res := sender.Send(t.Context(), srv.URL+"/services/SYNTHETIC", testMessage("h"))
	if res.Delivered || !strings.Contains(res.Reason, "did not answer within") || time.Since(start) > 5*time.Second {
		t.Fatalf("%+v after %v", res, time.Since(start))
	}
	if DeliveryTimeout != 10*time.Second || NewSender().client.Timeout != 10*time.Second {
		t.Fatal("the panel's timeout is not 10 seconds")
	}
}

// The answer is read up to a small cap and never kept: only its status.
func TestDeliveryDropsTheAnswer(t *testing.T) {
	srv, sender := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "RECEIVER-WORDS "+strings.Repeat("x", 1<<20))
	})
	res := sender.Send(t.Context(), srv.URL+"/services/SYNTHETIC", testMessage("h"))
	if res.Delivered || res.Status != 400 || strings.Contains(res.Reason, "RECEIVER-WORDS") || len(res.Reason) > 300 {
		t.Fatalf("%+v", res)
	}
}

func TestDeliveryRefusesHTTP(t *testing.T) {
	var hit atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit.Store(true) }))
	t.Cleanup(srv.Close)
	sender := newSender(senderOptions{allowLoopback: true})
	address := srv.URL + "/services/SYNTHETIC"
	res := sender.Send(t.Context(), address, testMessage("h"))
	if res.Delivered || hit.Load() || !strings.Contains(res.Reason, "https://") {
		t.Fatalf("%+v hit=%v", res, hit.Load())
	}
	noAddress(t, res, address)
}

// The panel's own sender refuses loopback at connect time: by IP, and by a
// name that resolves to it. The test server is never reached.
func TestDeliveryRefusesLoopback(t *testing.T) {
	var hit atomic.Bool
	srv, _ := tlsServer(t, func(w http.ResponseWriter, r *http.Request) { hit.Store(true) })
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))
	for _, address := range []string{srv.URL + "/services/SYNTHETIC", "https://localhost:" + port + "/services/SYNTHETIC"} {
		res := NewSender().Send(t.Context(), address, testMessage("h"))
		if res.Delivered || !strings.Contains(res.Reason, "reserved network address") {
			t.Fatalf("%s: %+v", address, res)
		}
		noAddress(t, res, address)
	}
	if hit.Load() {
		t.Fatal("the loopback server was reached")
	}
}

// Link-local (the cloud metadata address) is refused by the dial check,
// end to end over IPv4 (this container has no IPv6 route; TestAllowedIP
// covers fe80::/10),
// even by a sender that may reach loopback; the check runs before connect.
func TestDeliveryRefusesLinkLocal(t *testing.T) {
	sender := newSender(senderOptions{allowLoopback: true, timeout: 2 * time.Second})
	for _, address := range []string{"https://169.254.169.254/services/SYNTHETIC", "https://169.254.0.1:8443/services/SYNTHETIC"} {
		res := sender.Send(context.Background(), address, testMessage("h"))
		if res.Delivered || !strings.Contains(res.Reason, "reserved network address") {
			t.Fatalf("%s: %+v", address, res)
		}
	}
}

// A host name that does not exist is told apart from a resolver that is down.
func TestDeliveryTellsLookupFailuresApart(t *testing.T) {
	for _, c := range []struct {
		err   net.DNSError
		words string
	}{
		{net.DNSError{Err: "no such host", IsNotFound: true}, "could not be found"},
		{net.DNSError{Err: "server misbehaving", IsTemporary: true}, "The address may be right"},
		{net.DNSError{Err: "i/o timeout", IsTimeout: true}, "The address may be right"},
	} {
		if got := failure(&net.OpError{Op: "dial", Err: &c.err}); !strings.Contains(got, c.words) {
			t.Errorf("%v: %q", c.err, got)
		}
	}
}

func TestAllowedIP(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "127.8.8.8", "::1", "::ffff:127.0.0.1", "169.254.169.254", "fe80::1", "0.0.0.0", "::", "0.1.2.3", "224.0.0.1", "ff02::1", "255.255.255.255",
		// Cloud metadata services outside link-local, also as IPv4 in IPv6.
		"fd00:ec2::254", "fd20:ce::254", "100.100.100.200", "::ffff:100.100.100.200"} {
		if allowedIP(net.ParseIP(s), false) || allowedIP(net.ParseIP(s), true) && !net.ParseIP(s).IsLoopback() {
			t.Fatalf("%s allowed", s)
		}
	}
	// Their neighbours in the same private and shared ranges stay allowed.
	for _, s := range []string{"10.0.0.5", "192.168.1.10", "172.16.0.1", "93.184.216.34", "2001:db8::1", "fd00:ec2::253", "fd12:3456::1", "100.100.100.201", "100.64.0.1"} {
		if !allowedIP(net.ParseIP(s), false) {
			t.Fatalf("%s refused", s)
		}
	}
	if allowedIP(nil, true) {
		t.Fatal("no IP allowed")
	}
}
