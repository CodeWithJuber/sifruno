package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"sifruno/internal/operator"
)

// Panel address is for an admin's own session: no session, an API token, a
// customer's session and an admin's viewing as a customer are refused, on
// the server and over HTTPS, and none of them learns the panel's names or
// its certificate. There is nothing to change on it.
func TestPanelAddressIsForAdminsOnly(t *testing.T) {
	f, runner, broker, _, site := actionsFixture(t)
	p := panelHTTPS("panel.example.org")
	p.Certificate = PanelListenerCertificate{NotAfter: time.Now().Add(300 * 24 * time.Hour), Fingerprint: panelFingerprint}
	p.WhyNotLetsEncrypt = PanelNoContactEmail
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, PanelAddress: &p, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	adminCookie, adminCSRF := websiteSignIn(t, f)
	leaks := func(w *httptest.ResponseRecorder) bool {
		body := w.Body.String()
		return strings.Contains(body, "panel.example.org") || strings.Contains(body, panelFingerprint)
	}

	// The admin reads it.
	if got, _ := readPanelAddress(t, websiteRequest(f.handler, "GET", panelAddressPath, nil, adminCookie, "")); got.HTTPS == nil {
		t.Fatal("the admin does not see the HTTPS listener")
	}
	// No session: on the server, as Updates and Activity, nothing.
	if w := websiteRequest(f.handler, "GET", panelAddressPath, nil, nil, ""); w.Code != 401 || leaks(w) {
		t.Fatalf("no session: %d %s", w.Code, w.Body.String())
	}
	// An API token is refused: one that is not accepted at sign-in, as on
	// every API route (a valid one: token_not_allowed, tokens_test.go).
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080"+panelAddressPath, nil)
	r.RemoteAddr = "127.0.0.1:14000"
	r.Header.Set("Authorization", "Bearer "+strings.Repeat("a", 40))
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 401 || problem(w) != "invalid_token" || leaks(w) {
		t.Fatalf("token: %d %s", w.Code, w.Body.String())
	}
	// It is read only.
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		if w := websiteRequest(f.handler, method, panelAddressPath, map[string]any{"names": "evil.example"}, adminCookie, adminCSRF); w.Code != 405 {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body.String())
		}
	}
	// Another page's origin is refused.
	r = httptest.NewRequest("GET", "http://127.0.0.1:8080"+panelAddressPath, nil)
	r.RemoteAddr = "127.0.0.1:14000"
	r.Header.Set("Origin", "https://evil.example")
	r.AddCookie(adminCookie)
	w = httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 || problem(w) != "origin_not_allowed" || leaks(w) {
		t.Fatalf("foreign origin: %d %s", w.Code, w.Body.String())
	}

	// A customer, on the server and over HTTPS.
	cookie, _ := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	if w := websiteRequest(f.handler, "GET", panelAddressPath, nil, cookie, ""); w.Code != 403 || problem(w) != "customer_not_allowed" || leaks(w) {
		t.Fatalf("customer: %d %s", w.Code, w.Body.String())
	}
	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	remoteCall := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		return remoteRequest(remote, method, path, body, cookie, csrf)
	}
	bobCookie, _ := customerSession(t, f, adminCookie, adminCSRF, "bob", remoteCall, site.AccountID)
	if w := remoteCall("GET", panelAddressPath, nil, bobCookie, ""); w.Code != 403 || problem(w) != "customer_not_allowed" || leaks(w) {
		t.Fatalf("customer over HTTPS: %d %s", w.Code, w.Body.String())
	}
	if w := remoteCall("GET", panelAddressPath, nil, nil, ""); w.Code != 401 || leaks(w) {
		t.Fatalf("no session over HTTPS: %d %s", w.Code, w.Body.String())
	}

	// An admin viewing the panel as a customer sees what the customer sees.
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "GET", panelAddressPath, nil, adminCookie, ""); w.Code != 403 || problem(w) != "customer_not_allowed" || leaks(w) {
		t.Fatalf("viewing as a customer: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as/end", map[string]string{}, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("view as end: %d %s", w.Code, w.Body.String())
	}
	if got, _ := readPanelAddress(t, websiteRequest(f.handler, "GET", panelAddressPath, nil, adminCookie, "")); got.HTTPS == nil || got.HTTPS.WhyNotLetsEncrypt != PanelNoContactEmail {
		t.Fatalf("back as the admin: %+v", got)
	}
}

// The customer route table names the route admin only, and so does the
// panel's copy of it.
func TestPanelAddressRouteIsAdminOnlyInTheTable(t *testing.T) {
	access, ok := customerRoutes["GET "+panelAddressPath]
	if !ok || access != adminOnly {
		t.Fatalf("customerRoutes entry: %v %v", access, ok)
	}
	for _, allowed := range customerAllowedRoutes() {
		if strings.Contains(allowed, "panel-address") {
			t.Fatalf("a restricted session is told it may use %s", allowed)
		}
	}
}
