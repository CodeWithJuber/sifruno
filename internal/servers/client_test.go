package servers

import (
	"context"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const goodReading = `{"name":"web2","version":"v0.6.0","update":"available","disk":{"used_bytes":1,"total_bytes":2},"memory":{"used_bytes":3,"total_bytes":2},"websites_known":true,"website_count":2,
"websites":[{"id":"0123456789abcdef0123456789abcdef","domain":"example.com","state":"active","attention":["disk","new_reason","newer_still"]},
{"id":"0123456789abcdef0123456789abcde0","domain":"<img src=x>","state":"active","attention":[]}]}`

func panel(t *testing.T, handler http.HandlerFunc) (*Client, string) {
	t.Helper()
	s := httptest.NewTLSServer(handler)
	t.Cleanup(s.Close)
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	return &Client{TestRoots: roots, TestLoopback: true}, s.URL
}

func TestAskReadsAndBoundsTheAnswer(t *testing.T) {
	c, address := panel(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RequestURI() != "/api/v1/look" || r.Header.Get("Authorization") != "Bearer "+testToken || r.Header.Get("Cookie") != "" {
			t.Errorf("request: %s %s", r.Method, r.URL)
		}
		_, _ = w.Write([]byte(goodReading))
	})
	look, problem := c.Ask(context.Background(), address, testToken)
	if problem != nil {
		t.Fatalf("%+v", problem)
	}
	if look.Name != "web2" || look.Version != "v0.6.0" || look.Update != UpdateAvailable || look.Disk == nil || look.Memory != nil || look.WebsiteCount != 2 || len(look.Websites) != 1 ||
		!slices.Equal(look.Websites[0].Attention, []string{Disk, Other}) {
		t.Fatalf("%+v", look)
	}
}

func TestAskSaysWhyNot(t *testing.T) {
	answer := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	for name, c := range map[string]struct {
		handler http.HandlerFunc
		kind    string
	}{
		"refused token": {answer(401, `{"error":"invalid_token"}`), "token"},
		"wrong access":  {answer(403, `{"error":"token_scope"}`), "access"},
		"too much":      {answer(403, `{"error":"token_not_look"}`), "access"},
		"older":         {answer(404, ""), "old"},
		"older, admin":  {answer(403, `{"error":"token_not_allowed"}`), "old"},
		"busy":          {answer(429, ""), "busy"},
		"page":          {answer(200, "<html>"), "answer"},
		"other JSON":    {answer(200, `{"ok":true}`), "answer"},
		"too large":     {answer(200, `{"version":"v1","websites":[],"name":"`+strings.Repeat("a", maxAnswerBytes)+`"}`), "answer"},
		"error":         {answer(500, testToken), "answer"},
		"host":          {answer(421, "no"), "answer"},
		"redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://elsewhere.example.com/", http.StatusTemporaryRedirect)
		}, "redirect"},
	} {
		client, address := panel(t, c.handler)
		look, p := client.Ask(context.Background(), address, testToken)
		if look != nil || p == nil || p.Kind != c.kind || p.What == "" || p.Why == "" || p.Next == "" {
			t.Errorf("%s: %+v", name, p)
			continue
		}
		if strings.Contains(p.What+p.Why+p.Next+p.Technical, "sfr_") {
			t.Errorf("%s: the token is in the problem", name)
		}
	}
}

func TestAskChecksTheCertificateAndTheAddress(t *testing.T) {
	var asked bool
	c, address := panel(t, func(http.ResponseWriter, *http.Request) { asked = true })
	// The panel's client trusts only the system's authorities.
	if _, p := (&Client{TestLoopback: true}).Ask(context.Background(), address, testToken); p == nil || p.Kind != "certificate" {
		t.Fatalf("self-signed: %+v", p)
	}
	// And does not connect to loopback or link-local.
	for _, at := range []string{address, "https://169.254.169.254", "https://0.0.0.0:1"} {
		if _, p := (&Client{}).Ask(context.Background(), at, testToken); p == nil || p.Kind != "blocked" {
			t.Fatalf("%s: %+v", at, p)
		}
	}
	if asked {
		t.Fatal("a request was sent")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	off := "https://" + l.Addr().String()
	l.Close()
	if _, p := c.Ask(context.Background(), off, testToken); p == nil || p.Kind != "unreachable" {
		t.Fatalf("off: %+v", p)
	}
}

func TestAskGivesUpOnASilentServer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 200_000_000)
	defer cancel()
	if _, p := (&Client{TestLoopback: true}).Ask(ctx, "https://"+l.Addr().String(), testToken); p == nil || p.Kind != "timeout" {
		t.Fatalf("%+v", p)
	}
}
