package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/acme"
	"sifruno/internal/panelcert"
	"sifruno/internal/version"
)

// panelLetsEncryptFake stands for the panel's Let's Encrypt certificate
// (*panelcert.Issued), whose state a test changes between two requests.
type panelLetsEncryptFake struct {
	mu     sync.Mutex
	status panelcert.Status
}

func (f *panelLetsEncryptFake) Status() panelcert.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *panelLetsEncryptFake) set(s panelcert.Status) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = s
}

const panelFingerprint = "AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89"

func panelAddressFixture(t *testing.T, p *PanelAddress) (siteFixture, *http.Cookie) {
	t.Helper()
	f := websiteFixture(t)
	f.handler = New(Options{Operator: f.manager, PanelAddress: p, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, _ := websiteSignIn(t, f)
	return f, cookie
}

// readPanelAddress reads an answer, and checks that it holds the keys the
// page reads and nothing that looks like a key or a file's path.
func readPanelAddress(t *testing.T, w *httptest.ResponseRecorder) (PanelAddressReport, map[string]any) {
	t.Helper()
	var got PanelAddressReport
	var raw map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || json.Unmarshal(w.Body.Bytes(), &raw) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, secret := range []string{"PRIVATE", "BEGIN", ".pem", "/var/lib", "tls-key", "access.key"} {
		if strings.Contains(body, secret) {
			t.Fatalf("the answer holds %q: %s", secret, body)
		}
	}
	return got, raw
}

func panelHTTPS(names ...string) PanelAddress {
	addresses := make([]string, 0, len(names))
	for _, n := range names {
		addresses = append(addresses, "https://"+n+":8443")
	}
	return PanelAddress{Loopback: "http://127.0.0.1:8080", HTTPSListen: "0.0.0.0:8443", Names: names, Addresses: addresses}
}

// Without --https-listen the panel answers on this server only: the page
// gets the loopback address and no HTTPS part, and the release the
// installer command names.
func TestPanelAddressWithoutHTTPS(t *testing.T) {
	before := version.Tag
	version.Tag = "v0.2.0"
	t.Cleanup(func() { version.Tag = before })
	f, cookie := panelAddressFixture(t, &PanelAddress{Loopback: "http://127.0.0.1:8080"})
	got, raw := readPanelAddress(t, websiteRequest(f.handler, "GET", panelAddressPath, nil, cookie, ""))
	if got.Loopback != "http://127.0.0.1:8080" || got.HTTPS != nil || got.Release != "v0.2.0" {
		t.Fatalf("%+v", got)
	}
	if v, ok := raw["https"]; !ok || v != nil {
		t.Fatalf("https is not null: %v", raw)
	}
	// A development build names no release.
	version.Tag = ""
	got, _ = readPanelAddress(t, websiteRequest(f.handler, "GET", panelAddressPath, nil, cookie, ""))
	if got.Release != "" {
		t.Fatalf("release %q for a development build", got.Release)
	}
}

// The self-signed certificate, with the reason the panel asks Let's
// Encrypt for none, and from when a start replaces it.
func TestPanelAddressSelfSigned(t *testing.T) {
	notAfter := time.Date(2028, 1, 13, 10, 0, 0, 0, time.UTC)
	p := panelHTTPS("panel.test", "203.0.113.9")
	p.Certificate = PanelListenerCertificate{NotAfter: notAfter, Fingerprint: panelFingerprint}
	p.WhyNotLetsEncrypt = PanelNoPublicName
	f, cookie := panelAddressFixture(t, &p)
	got, raw := readPanelAddress(t, websiteRequest(f.handler, "GET", panelAddressPath, nil, cookie, ""))
	h := got.HTTPS
	if h == nil || h.Listen != "0.0.0.0:8443" || !slices.Equal(h.Names, []string{"panel.test", "203.0.113.9"}) || !slices.Equal(h.Addresses, []string{"https://panel.test:8443", "https://203.0.113.9:8443"}) {
		t.Fatalf("%+v", got)
	}
	if h.Serves != "self_signed" || h.Certificate.Kind != "self_signed" || !h.Certificate.NotAfter.Equal(notAfter) || h.Certificate.Fingerprint != panelFingerprint {
		t.Fatalf("certificate %+v", h)
	}
	if !h.Certificate.RenewFrom.Equal(panelcert.SelfSignedRenewFrom(notAfter)) || !h.Certificate.RenewFrom.Equal(notAfter.Add(-30*24*time.Hour)) {
		t.Fatalf("renew from %v", h.Certificate.RenewFrom)
	}
	if h.WhyNotLetsEncrypt != "no_public_name" || h.LetsEncrypt != nil {
		t.Fatalf("why not %q, lets encrypt %+v", h.WhyNotLetsEncrypt, h.LetsEncrypt)
	}
	https := raw["https"].(map[string]any)
	if v, ok := https["lets_encrypt"]; !ok || v != nil {
		t.Fatalf("lets_encrypt is not null: %v", https)
	}
	for _, code := range []string{PanelNoPublicName, PanelNoContactEmail, PanelNoWebsiteCertificates} {
		p.WhyNotLetsEncrypt = code
		got, _ := readPanelAddress(t, websiteRequest(f.handler, "GET", panelAddressPath, nil, cookie, ""))
		if got.HTTPS.WhyNotLetsEncrypt != code {
			t.Fatalf("%s: %q", code, got.HTTPS.WhyNotLetsEncrypt)
		}
	}
}

// A certificate file the admin gave (--tls-cert): Sifruno does not renew
// it, so it has no renewal date, and there is no Let's Encrypt part.
func TestPanelAddressOperatorFile(t *testing.T) {
	notAfter := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	p := panelHTTPS("panel.example.com")
	p.Certificate = PanelListenerCertificate{Operator: true, NotAfter: notAfter, Fingerprint: panelFingerprint}
	f, cookie := panelAddressFixture(t, &p)
	got, raw := readPanelAddress(t, websiteRequest(f.handler, "GET", panelAddressPath, nil, cookie, ""))
	h := got.HTTPS
	if h == nil || h.Serves != "operator" || h.Certificate.Kind != "operator" || !h.Certificate.NotAfter.Equal(notAfter) || !h.Certificate.RenewFrom.IsZero() || h.LetsEncrypt != nil || h.WhyNotLetsEncrypt != "" {
		t.Fatalf("%+v", got)
	}
	certificate := raw["https"].(map[string]any)["certificate"].(map[string]any)
	if _, ok := certificate["renew_from"]; ok {
		t.Fatalf("an operator file has a renewal date: %v", certificate)
	}
}

// The panel's own Let's Encrypt certificate is read at each request: it
// may arrive, renew or run out while the panel runs.
func TestPanelAddressLetsEncryptIsReadLive(t *testing.T) {
	selfSignedEnd := time.Now().Add(300 * 24 * time.Hour).UTC().Truncate(time.Second)
	p := panelHTTPS("panel.example.com", "www.panel.example.com", "203.0.113.9")
	p.Certificate = PanelListenerCertificate{NotAfter: selfSignedEnd, Fingerprint: panelFingerprint}
	// Set by main.go only when the panel asks for none; never with one.
	p.WhyNotLetsEncrypt = ""
	le := &panelLetsEncryptFake{}
	p.LetsEncrypt = le
	f, cookie := panelAddressFixture(t, &p)
	read := func() *PanelHTTPSReport {
		t.Helper()
		got, _ := readPanelAddress(t, websiteRequest(f.handler, "GET", panelAddressPath, nil, cookie, ""))
		if got.HTTPS == nil || got.HTTPS.LetsEncrypt == nil {
			t.Fatalf("%+v", got)
		}
		return got.HTTPS
	}
	names := []string{"panel.example.com", "www.panel.example.com"}

	// Pending: asked for, none yet; the self-signed one answers.
	le.set(panelcert.Status{Names: names})
	h := read()
	if h.Serves != "self_signed" || h.LetsEncrypt.State != "pending" || !slices.Equal(h.LetsEncrypt.Names, names) || len(h.LetsEncrypt.Covered) != 0 || h.LetsEncrypt.Covered == nil || !h.LetsEncrypt.NotAfter.IsZero() || h.LetsEncrypt.LastFailure != nil {
		t.Fatalf("pending: %+v %+v", h, h.LetsEncrypt)
	}

	// The request at start got none: when and why.
	failedAt := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	le.set(panelcert.Status{Names: names, FailedAt: failedAt, Failure: acme.ReasonDNS})
	h = read()
	if h.LetsEncrypt.State != "pending" || h.LetsEncrypt.LastFailure == nil || !h.LetsEncrypt.LastFailure.At.Equal(failedAt) || h.LetsEncrypt.LastFailure.Reason != "dns" {
		t.Fatalf("failed: %+v", h.LetsEncrypt)
	}

	// In place, for the first name; the second waits for its DNS.
	notAfter := time.Now().Add(89 * 24 * time.Hour).UTC().Truncate(time.Second)
	le.set(panelcert.Status{Names: names, Covered: names[:1], NotAfter: notAfter, RenewFrom: notAfter.Add(-30 * 24 * time.Hour), Fingerprint: panelFingerprint})
	h = read()
	if h.Serves != "lets_encrypt" || h.LetsEncrypt.State != "in_place" || !slices.Equal(h.LetsEncrypt.Covered, names[:1]) || !h.LetsEncrypt.NotAfter.Equal(notAfter) || !h.LetsEncrypt.RenewFrom.Equal(notAfter.Add(-30*24*time.Hour)) || h.LetsEncrypt.Fingerprint != panelFingerprint || h.LetsEncrypt.LastFailure != nil {
		t.Fatalf("in place: %+v %+v", h, h.LetsEncrypt)
	}
	// The self-signed one still answers an IP address, and is still shown.
	if h.Certificate.Kind != "self_signed" || !h.Certificate.NotAfter.Equal(selfSignedEnd) || h.WhyNotLetsEncrypt != "" {
		t.Fatalf("listener certificate %+v", h)
	}

	// Run out (renewals failed): the self-signed one answers again.
	ended := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	le.set(panelcert.Status{Names: names, Covered: names, NotAfter: ended, RenewFrom: ended.Add(-30 * 24 * time.Hour), Fingerprint: panelFingerprint})
	h = read()
	if h.Serves != "self_signed" || h.LetsEncrypt.State != "expired" || !h.LetsEncrypt.NotAfter.Equal(ended) {
		t.Fatalf("expired: %+v %+v", h, h.LetsEncrypt)
	}
}

// A panel started without what the page reads says so, in words.
func TestPanelAddressNotKnown(t *testing.T) {
	f, cookie := panelAddressFixture(t, nil)
	w := websiteRequest(f.handler, "GET", panelAddressPath, nil, cookie, "")
	if w.Code != 503 || problemDetail(t, w) != panelAddressUnknown {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
