package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"sifruno/internal/alerts"
	"sifruno/internal/operator"
	"sifruno/internal/serverinfo"
)

// alertsHook is a distinctive synthetic address: no answer body may hold
// it, or its token, ever.
const alertsHook = "https://hooks.example.test/services/SYNTHETIC-ALERTS-TOKEN"

// alertsSent is a Deliverer that keeps what it was asked to send, so the
// tests send nothing anywhere.
type alertsSent struct {
	mu   sync.Mutex
	to   []string
	fail bool
}

func (a *alertsSent) Send(_ context.Context, address string, _ alerts.Message) alerts.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.to = append(a.to, address)
	if a.fail {
		return alerts.Result{Reason: "Not delivered: the receiver did not answer within 10 seconds."}
	}
	return alerts.Result{Delivered: true, Status: 200, Reason: "Delivered: the receiver answered HTTP 200."}
}

// fullDisk is the server monitor with one volume 92% full.
type fullDisk struct{}

func (fullDisk) Snapshot(int) serverinfo.Report {
	p := 92.0
	return serverinfo.Report{Storage: serverinfo.Storage{Availability: serverinfo.Availability{Available: true}, Disks: []serverinfo.Disk{{ID: "disk-1", Label: "Volume 1", Availability: serverinfo.Availability{Available: true}, UsedPercent: &p}}}}
}

func alertsFixture(t *testing.T) (siteFixture, *alerts.Evaluator, *alertsSent, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	store, err := alerts.Open(filepath.Join(realTempDir(t), "alerts"))
	if err != nil {
		t.Fatal(err)
	}
	sent := &alertsSent{}
	e := alerts.NewEvaluator(store, []alerts.Check{alerts.DiskCheck{Monitor: fullDisk{}}}, sent, "host1", nil)
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, Alerts: e, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, e, sent, site
}

// noHook fails when an answer holds the address or its token.
func noHook(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if body := w.Body.String(); strings.Contains(body, "SYNTHETIC-ALERTS-TOKEN") || strings.Contains(body, "hooks.example.test/services") {
		t.Fatalf("the answer holds the webhook address: %s", body)
	}
}

func readAlerts(t *testing.T, w *httptest.ResponseRecorder) Alerts {
	t.Helper()
	noHook(t, w)
	var got Alerts
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return got
}

func alertsSave(enabled bool, webhook *string, revision any) map[string]any {
	m := map[string]any{"enabled": enabled, "expected_revision": revision}
	if webhook != nil {
		m["webhook"] = *webhook
	}
	return m
}

func hookPtr(s string) *string { return &s }

// An admin's own session reads, saves and sends a test; the answers never
// hold the address. A customer's session and an admin viewing as a
// customer are refused on all three, on loopback and over HTTPS.
func TestAlertsAdminOnly(t *testing.T) {
	f, e, sent, site := alertsFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	got := readAlerts(t, websiteRequest(f.handler, "GET", alertsPath, nil, adminCookie, ""))
	if got.Enabled || got.WebhookSet || got.WebhookHost != "" || len(got.Findings) != 0 || got.CheckedAt != nil || got.LastDelivery != nil || got.Revision != 0 {
		t.Fatalf("empty: %+v", got)
	}
	got = readAlerts(t, websiteRequest(f.handler, "POST", alertsPath, alertsSave(true, hookPtr(alertsHook), 0), adminCookie, adminCSRF))
	if !got.Enabled || !got.WebhookSet || got.WebhookHost != "hooks.example.test" || got.Revision != 1 {
		t.Fatalf("saved: %+v", got)
	}
	// The checks ran: the finding and when show on the next read.
	e.RunOnce(context.Background())
	got = readAlerts(t, websiteRequest(f.handler, "GET", alertsPath, nil, adminCookie, ""))
	if len(got.Findings) != 1 || got.Findings[0].Key != "disk:disk-1" || got.CheckedAt == nil || got.LastDelivery == nil || !got.LastDelivery.Delivered || got.LastDelivery.Test {
		t.Fatalf("after a run: %+v", got)
	}
	got = readAlerts(t, websiteRequest(f.handler, "POST", alertsTestPath, map[string]any{}, adminCookie, adminCSRF))
	if got.LastDelivery == nil || !got.LastDelivery.Test || !got.LastDelivery.Delivered || got.LastDelivery.Status != 200 {
		t.Fatalf("test: %+v", got)
	}
	if len(sent.to) != 2 || sent.to[1] != alertsHook {
		t.Fatalf("sent to %d", len(sent.to))
	}

	refused := func(name string, request func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder, cookie *http.Cookie, csrf string) {
		t.Helper()
		for _, c := range []struct {
			method, path string
			body         any
		}{{"GET", alertsPath, nil}, {"POST", alertsPath, alertsSave(false, hookPtr(""), 1)}, {"POST", alertsTestPath, map[string]any{}}} {
			w := request(c.method, c.path, c.body, cookie, csrf)
			noHook(t, w)
			if w.Code != 403 || problem(w) != "customer_not_allowed" || strings.Contains(w.Body.String(), "disk-1") {
				t.Fatalf("%s %s %s: %d %s", name, c.method, c.path, w.Code, w.Body.String())
			}
		}
	}
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	refused("customer", loopback(f), cookie, csrf)
	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	request := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		return remoteRequest(remote, method, path, body, cookie, csrf)
	}
	remoteCookie, remoteCSRF := customerSession(t, f, adminCookie, adminCSRF, "bob", request, site.AccountID)
	refused("customer over HTTPS", request, remoteCookie, remoteCSRF)

	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body.String())
	}
	refused("viewing as", loopback(f), adminCookie, adminCSRF)
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as/end", map[string]string{}, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("end view as: %d", w.Code)
	}
	if len(sent.to) != 2 {
		t.Fatal("a refused test was sent")
	}
	if r, _ := e.Store().Read(); !r.Enabled || r.Webhook != alertsHook || r.Revision != 1 {
		t.Fatalf("a refused save changed it: rev %d", r.Revision)
	}
	// Back in its own view, the admin removes the address.
	got = readAlerts(t, websiteRequest(f.handler, "POST", alertsPath, alertsSave(false, hookPtr(""), 1), adminCookie, adminCSRF))
	if got.Enabled || got.WebhookSet || got.WebhookHost != "" || got.Revision != 2 {
		t.Fatalf("removed: %+v", got)
	}
}

// No session: 401 on all three, on loopback and over HTTPS. An API token,
// even a valid one, is refused on all three.
func TestAlertsNeedASessionAndRefuseTokens(t *testing.T) {
	f, e, sent, _ := alertsFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	readAlerts(t, websiteRequest(f.handler, "POST", alertsPath, alertsSave(true, hookPtr(alertsHook), 0), adminCookie, adminCSRF))
	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "WHMCS", "expires_in_days": 30}, adminCookie, adminCSRF)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil || created.Token == "" {
		t.Fatalf("create token: %d", w.Code)
	}
	if w := clientRequest(f.handler, false, "GET", "/api/v1/server", created.Token, nil); w.Code != 200 {
		t.Fatalf("token on a token route: %d", w.Code)
	}
	for _, c := range []struct {
		method, path string
		body         any
	}{{"GET", alertsPath, nil}, {"POST", alertsPath, alertsSave(false, hookPtr(""), 1)}, {"POST", alertsTestPath, map[string]any{}}} {
		if w := websiteRequest(f.handler, c.method, c.path, c.body, nil, ""); w.Code != 401 || problem(w) != "unauthorized" {
			t.Fatalf("no session %s %s: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
		if w := remoteRequest(remote, c.method, c.path, c.body, nil, ""); w.Code != 401 {
			t.Fatalf("no session over HTTPS %s %s: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
		for _, network := range []bool{false, true} {
			h := f.handler
			if network {
				h = remote
			}
			w := clientRequest(h, network, c.method, c.path, created.Token, c.body)
			noHook(t, w)
			if w.Code != 403 || problem(w) != "token_not_allowed" {
				t.Fatalf("token network=%v %s %s: %d %s", network, c.method, c.path, w.Code, w.Body.String())
			}
		}
	}
	if r, _ := e.Store().Read(); r.Revision != 1 || r.Webhook != alertsHook || len(sent.to) != 0 {
		t.Fatalf("changed or sent: rev %d, %d sent", r.Revision, len(sent.to))
	}
}

// Both POSTs need the session's CSRF header and the panel's origin.
func TestAlertsPostsNeedOriginAndCSRF(t *testing.T) {
	f, e, sent, _ := alertsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	readAlerts(t, websiteRequest(f.handler, "POST", alertsPath, alertsSave(false, hookPtr(alertsHook), 0), cookie, csrf))
	for _, c := range []struct{ path, body string }{
		{alertsPath, `{"enabled":true,"webhook":"https://evil.example.test/x","expected_revision":1}`},
		{alertsTestPath, `{}`},
	} {
		if w := websiteRequest(f.handler, "POST", c.path, c.body, cookie, ""); w.Code != 403 || problem(w) != "csrf_invalid" {
			t.Fatalf("%s no CSRF: %d %s", c.path, w.Code, w.Body.String())
		}
		if w := websiteRequest(f.handler, "POST", c.path, c.body, cookie, strings.Repeat("x", 43)); w.Code != 403 || problem(w) != "csrf_invalid" {
			t.Fatalf("%s wrong CSRF: %d %s", c.path, w.Code, w.Body.String())
		}
		r := httptest.NewRequest("POST", "http://127.0.0.1:8080"+c.path, strings.NewReader(c.body))
		r.RemoteAddr, r.Header["Origin"], r.Header["Content-Type"], r.Header["X-Csrf-Token"] = "127.0.0.1:14000", []string{"http://evil.example"}, []string{"application/json"}, []string{csrf}
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != 403 || problem(w) != "origin_not_allowed" {
			t.Fatalf("%s other origin: %d %s", c.path, w.Code, w.Body.String())
		}
		if w := websiteRequest(f.handler, "PUT", c.path, c.body, cookie, csrf); w.Code != 405 {
			t.Fatalf("%s PUT: %d", c.path, w.Code)
		}
	}
	if r, _ := e.Store().Read(); r.Enabled || r.Webhook != alertsHook || r.Revision != 1 || len(sent.to) != 0 {
		t.Fatalf("changed or sent: %d sent", len(sent.to))
	}
}

// A stale save is 409 and changes nothing.
func TestAlertsStaleSave(t *testing.T) {
	f, e, _, _ := alertsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	readAlerts(t, websiteRequest(f.handler, "POST", alertsPath, alertsSave(true, hookPtr(alertsHook), 0), cookie, csrf))
	w := websiteRequest(f.handler, "POST", alertsPath, alertsSave(false, hookPtr(""), 0), cookie, csrf)
	noHook(t, w)
	if w.Code != 409 || problemDetail(t, w) != alertsStale {
		t.Fatalf("stale: %d %s", w.Code, w.Body.String())
	}
	if r, _ := e.Store().Read(); !r.Enabled || r.Webhook != alertsHook || r.Revision != 1 {
		t.Fatal("a stale save changed it")
	}
}

// What a save takes, and what it refuses; a refusal never repeats the
// address it was given.
func TestAlertsSaveBodies(t *testing.T) {
	f, e, _, _ := alertsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	readAlerts(t, websiteRequest(f.handler, "POST", alertsPath, alertsSave(true, hookPtr(alertsHook), 0), cookie, csrf))
	// No webhook key: the address is kept.
	if got := readAlerts(t, websiteRequest(f.handler, "POST", alertsPath, alertsSave(false, nil, 1), cookie, csrf)); got.Enabled || !got.WebhookSet || got.Revision != 2 {
		t.Fatalf("kept: %+v", got)
	}
	for _, c := range []struct {
		name   string
		body   any
		status int
		detail string
	}{
		{"http address", alertsSave(true, hookPtr("http://hooks.example.test/services/SYNTHETIC-ALERTS-TOKEN"), 2), 422, "The webhook address was not saved"},
		{"address with user", alertsSave(true, hookPtr("https://u:p@hooks.example.test/services/SYNTHETIC-ALERTS-TOKEN"), 2), 422, "without a user name or password"},
		{"a key the form does not use", `{"enabled":true,"expected_revision":2,"url":"x"}`, 422, "Send only enabled, webhook and expected_revision."},
		{"no revision", `{"enabled":true}`, 422, "did not say which saved settings it replaces"},
		{"no enabled", `{"expected_revision":2}`, 422, "did not say whether alerts are on or off"},
		{"enabled as text", `{"enabled":"yes","expected_revision":2}`, 422, "enabled must be true or false."},
		{"webhook as a number", `{"enabled":true,"webhook":5,"expected_revision":2}`, 422, "webhook must be text."},
	} {
		w := websiteRequest(f.handler, "POST", alertsPath, c.body, cookie, csrf)
		noHook(t, w)
		if w.Code != c.status || !strings.Contains(problemDetail(t, w), c.detail) {
			t.Fatalf("%s: %d %s", c.name, w.Code, w.Body.String())
		}
	}
	if r, _ := e.Store().Read(); r.Enabled || r.Webhook != alertsHook || r.Revision != 2 {
		t.Fatal("a refused save changed it")
	}
	// A test with a key is refused; the test body is an empty object.
	if w := websiteRequest(f.handler, "POST", alertsTestPath, `{"webhook":"https://elsewhere.example.test/x"}`, cookie, csrf); w.Code != 422 {
		t.Fatalf("test with a key: %d %s", w.Code, w.Body.String())
	}
}

// A test with no address saved is refused and says what to do; a failed
// delivery is answered (200) with its reason.
func TestAlertsTestOutcomes(t *testing.T) {
	f, _, sent, _ := alertsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "POST", alertsTestPath, map[string]any{}, cookie, csrf)
	if w.Code != 422 || problemDetail(t, w) != alertsNoWebhook || len(sent.to) != 0 {
		t.Fatalf("no address: %d %s", w.Code, w.Body.String())
	}
	readAlerts(t, websiteRequest(f.handler, "POST", alertsPath, alertsSave(false, hookPtr(alertsHook), 0), cookie, csrf))
	sent.fail = true
	got := readAlerts(t, websiteRequest(f.handler, "POST", alertsTestPath, map[string]any{}, cookie, csrf))
	if got.LastDelivery == nil || got.LastDelivery.Delivered || !strings.Contains(got.LastDelivery.Reason, "did not answer") {
		t.Fatalf("failed: %+v", got)
	}
}

// A panel without alerts answers 503 on all three, and does not crash.
func TestAlertsWithoutAStore(t *testing.T) {
	f := websiteFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	for _, c := range []struct {
		method, path string
		body         any
	}{{"GET", alertsPath, nil}, {"POST", alertsPath, alertsSave(true, nil, 0)}, {"POST", alertsTestPath, map[string]any{}}} {
		if w := websiteRequest(f.handler, c.method, c.path, c.body, cookie, csrf); w.Code != 503 || problemDetail(t, w) != alertsUnavailable {
			t.Fatalf("%s %s: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
	}
}

// A damaged file: 503 with its path under Technical details, and a save
// does not overwrite it.
func TestAlertsDamagedFile(t *testing.T) {
	f, e, _, _ := alertsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	if err := os.WriteFile(e.Store().Path(), []byte("{damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	w := websiteRequest(f.handler, "GET", alertsPath, nil, cookie, "")
	if w.Code != 503 || !strings.Contains(problemDetail(t, w), "could not be read") || !strings.HasPrefix(problemTechnical(t, w), e.Store().Path()+": ") {
		t.Fatalf("read: %d %s", w.Code, w.Body.String())
	}
	w = websiteRequest(f.handler, "POST", alertsPath, alertsSave(true, hookPtr(alertsHook), 0), cookie, csrf)
	noHook(t, w)
	if w.Code != 503 || !strings.Contains(problemDetail(t, w), "Nothing was saved") {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if raw, _ := os.ReadFile(e.Store().Path()); string(raw) != "{damaged" {
		t.Fatalf("overwritten: %q", raw)
	}
}

// The API description names every check, so a reader of the description
// knows what an alert can be about.
func TestAlertsDescriptionNamesTheServiceChecks(t *testing.T) {
	f, _, _, _ := alertsFixture(t)
	body := adminSpec(t, f).Body.String()
	for _, name := range []string{"OpenLiteSpeed", "MariaDB", "Sifruno broker", "PowerDNS", "Stalwart"} {
		i := strings.Index(body, "Every 5 minutes the server checks")
		if i < 0 || !strings.Contains(body[i:i+520], name) {
			t.Fatalf("the alerts description does not name %s", name)
		}
	}
}
