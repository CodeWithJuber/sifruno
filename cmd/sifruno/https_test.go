package main

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// startHTTPS serves handler as run does it: httpsServer on a listener with
// httpsTLS. The certificate is the one of httptest, for example.com.
func startHTTPS(t *testing.T, handler http.Handler) (string, *tls.Config) {
	t.Helper()
	borrowed := httptest.NewUnstartedServer(nil)
	borrowed.StartTLS()
	cert, roots := borrowed.TLS.Certificates[0], borrowed.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	borrowed.Close()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", httpsTLS(cert))
	if err != nil {
		t.Fatal(err)
	}
	server := httpsServer(listener.Addr().String(), handler)
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		server.Close()
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	})
	return listener.Addr().String(), &tls.Config{RootCAs: roots, ServerName: "example.com"}
}

// The files of the panel's page share one connection, and what speaks only
// HTTP/1.1, such as a script with an API token, is still answered.
func TestHTTPSOffersHTTP2AndStillAnswersHTTP1(t *testing.T) {
	connections := make(chan string, 100)
	addr, client := startHTTPS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			t.Error("a request over HTTPS has no TLS state: operator.Remote would refuse it")
		}
		connections <- r.RemoteAddr
		io.WriteString(w, r.Proto)
	}))
	for _, c := range []struct {
		name, proto string
		http2       bool
	}{{"a browser", "HTTP/2.0", true}, {"an HTTP/1.1 client", "HTTP/1.1", false}} {
		transport := &http.Transport{TLSClientConfig: client.Clone(), ForceAttemptHTTP2: c.http2}
		seen := map[string]bool{}
		for range 30 {
			response, err := (&http.Client{Transport: transport, Timeout: 10 * time.Second}).Get("https://" + addr + "/")
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if string(body) != c.proto {
				t.Fatalf("%s is answered over %s, want %s", c.name, body, c.proto)
			}
			seen[<-connections] = true
		}
		if len(seen) != 1 {
			t.Errorf("%s used %d connections for 30 requests", c.name, len(seen))
		}
		transport.CloseIdleConnections()
	}
	// A client that offers no protocol at all gets HTTP/1.1 too.
	conn, err := tls.Dial("tcp", addr, client)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if got := conn.ConnectionState().NegotiatedProtocol; got != "" {
		t.Errorf("a client that offers no protocol is given %q", got)
	}
}

// A handler that takes an upload or a long answer extends its deadlines; over
// HTTP/2 that must reach its own request, and an upload larger than the
// receive buffers must come through whole.
func TestHTTPSHandlersExtendTheirDeadlinesOverHTTP2(t *testing.T) {
	const size = 12 << 20
	addr, client := startHTTPS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		control := http.NewResponseController(w)
		for _, set := range []func(time.Time) error{control.SetReadDeadline, control.SetWriteDeadline} {
			if err := set(time.Now().Add(time.Minute)); err != nil {
				t.Errorf("the deadline cannot be extended over %s: %v", r.Proto, err)
			}
		}
		n, err := io.Copy(io.Discard, r.Body)
		if n != size || err != nil {
			t.Errorf("%d bytes arrived: %v", n, err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	transport := &http.Transport{TLSClientConfig: client, ForceAttemptHTTP2: true}
	defer transport.CloseIdleConnections()
	response, err := (&http.Client{Transport: transport, Timeout: 30 * time.Second}).Post("https://"+addr+"/", "application/octet-stream", bytes.NewReader(make([]byte, size)))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.ProtoMajor != 2 || response.StatusCode != http.StatusNoContent {
		t.Errorf("answered %s over %s", response.Status, response.Proto)
	}
}

// An open tab asks after its session once a minute (AppShell.tsx).
func TestHTTPSKeepsAnOpenTabsConnection(t *testing.T) {
	if s := httpsServer("", nil); s.IdleTimeout <= time.Minute+10*time.Second {
		t.Errorf("an idle connection ends after %s: just when an open tab uses it again", s.IdleTimeout)
	}
}
