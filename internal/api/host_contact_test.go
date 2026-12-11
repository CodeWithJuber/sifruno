package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sifruno/internal/hostcontact"
	"sifruno/internal/operator"
)

// hostContactFixture is the actions fixture's panel (an account service
// with a website, so a customer can be given a login) with a host contact
// store in a temporary state folder.
func hostContactFixture(t *testing.T) (siteFixture, *hostcontact.Store, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	store, err := hostcontact.Open(filepath.Join(realTempDir(t), "host-contact"))
	if err != nil {
		t.Fatal(err)
	}
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, HostContact: store, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, store, site
}

func readHostContact(t *testing.T, w *httptest.ResponseRecorder) HostContact {
	t.Helper()
	var got HostContact
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return got
}

func hostContactSave(c HostContact, revision any) map[string]any {
	return map[string]any{"name": c.Name, "email": c.Email, "phone": c.Phone, "url": c.URL, "expected_revision": revision}
}

var hostLelo = HostContact{Name: "HostLelo", Email: "support@example.com", Phone: "+1 (555) 010-0199", URL: "https://example.com/support"}

// unchanged fails unless the stored record is still want.
func unchanged(t *testing.T, store *hostcontact.Store, want HostContact) {
	t.Helper()
	saved, err := store.Read()
	if err != nil || hostContactBody(saved) != want {
		t.Fatalf("record changed: %+v %v", saved, err)
	}
}

// An admin's own session reads and saves; the save answers the record, and
// a later read returns it. A customer's session reads it and is refused a
// save, on loopback and over the HTTPS listener; so is an admin viewing as
// the customer, until it goes back to its own view.
func TestHostContactAdminSavesAndEveryoneSignedInReads(t *testing.T) {
	f, store, site := hostContactFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	if got := readHostContact(t, websiteRequest(f.handler, "GET", hostContactPath, nil, adminCookie, "")); got != (HostContact{}) {
		t.Fatalf("not set yet: %+v", got)
	}
	want := hostLelo
	want.Revision = 1
	if got := readHostContact(t, websiteRequest(f.handler, "POST", hostContactPath, hostContactSave(hostLelo, 0), adminCookie, adminCSRF)); got != want {
		t.Fatalf("save answered %+v", got)
	}
	if got := readHostContact(t, websiteRequest(f.handler, "GET", hostContactPath, nil, adminCookie, "")); got != want {
		t.Fatalf("read after save %+v", got)
	}

	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	if got := readHostContact(t, websiteRequest(f.handler, "GET", hostContactPath, nil, cookie, "")); got != want {
		t.Fatalf("customer reads %+v", got)
	}
	if w := websiteRequest(f.handler, "POST", hostContactPath, hostContactSave(HostContact{Name: "Mine now"}, 1), cookie, csrf); w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("customer saves: %d %s", w.Code, w.Body.String())
	}
	unchanged(t, store, want)

	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	request := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		return remoteRequest(remote, method, path, body, cookie, csrf)
	}
	remoteCookie, remoteCSRF := customerSession(t, f, adminCookie, adminCSRF, "bob", request, site.AccountID)
	if got := readHostContact(t, request("GET", hostContactPath, nil, remoteCookie, "")); got != want {
		t.Fatalf("customer over HTTPS reads %+v", got)
	}
	if w := request("POST", hostContactPath, hostContactSave(HostContact{Name: "Mine now"}, 1), remoteCookie, remoteCSRF); w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("customer over HTTPS saves: %d %s", w.Code, w.Body.String())
	}

	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body.String())
	}
	if got := readHostContact(t, websiteRequest(f.handler, "GET", hostContactPath, nil, adminCookie, "")); got != want {
		t.Fatalf("viewing as reads %+v", got)
	}
	if w := websiteRequest(f.handler, "POST", hostContactPath, hostContactSave(HostContact{Name: "While viewing"}, 1), adminCookie, adminCSRF); w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("viewing as saves: %d %s", w.Code, w.Body.String())
	}
	unchanged(t, store, want)
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as/end", map[string]string{}, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("end view as: %d", w.Code)
	}
	cleared := HostContact{Revision: 2}
	if got := readHostContact(t, websiteRequest(f.handler, "POST", hostContactPath, hostContactSave(HostContact{}, 1), adminCookie, adminCSRF)); got != cleared {
		t.Fatalf("admin clears: %+v", got)
	}
}

// Without a session neither route answers, on loopback or over HTTPS, with
// the 401 every other session route gives. An API token, even a valid one,
// is refused on both before anything is read: the route is outside the
// token areas, as Updates is, and a billing script has no use for it.
func TestHostContactNeedsASessionAndRefusesTokens(t *testing.T) {
	f, store, _ := hostContactFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	saved := readHostContact(t, websiteRequest(f.handler, "POST", hostContactPath, hostContactSave(hostLelo, 0), adminCookie, adminCSRF))
	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	for _, method := range []string{"GET", "POST"} {
		var body any
		if method == "POST" {
			body = hostContactSave(HostContact{Name: "Nobody"}, 1)
		}
		if w := websiteRequest(f.handler, method, hostContactPath, body, nil, ""); w.Code != 401 || problem(w) != "unauthorized" || strings.Contains(w.Body.String(), "HostLelo") {
			t.Fatalf("no session %s: %d %s", method, w.Code, w.Body.String())
		}
		if w := remoteRequest(remote, method, hostContactPath, body, nil, ""); w.Code != 401 || strings.Contains(w.Body.String(), "HostLelo") {
			t.Fatalf("no session over HTTPS %s: %d %s", method, w.Code, w.Body.String())
		}
	}
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "WHMCS", "expires_in_days": 30}, adminCookie, adminCSRF)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil || created.Token == "" {
		t.Fatalf("create token: %d", w.Code)
	}
	// The token works where tokens may go, so its refusal here is the route's.
	if w := clientRequest(f.handler, false, "GET", "/api/v1/server", created.Token, nil); w.Code != 200 {
		t.Fatalf("token on a token route: %d", w.Code)
	}
	for _, network := range []bool{false, true} {
		h := f.handler
		if network {
			h = remote
		}
		for _, method := range []string{"GET", "POST"} {
			var body any
			if method == "POST" {
				body = hostContactSave(HostContact{Name: "Billing"}, 1)
			}
			if w := clientRequest(h, network, method, hostContactPath, created.Token, body); w.Code != 403 || problem(w) != "token_not_allowed" || strings.Contains(w.Body.String(), "HostLelo") {
				t.Fatalf("token network=%v %s: %d %s", network, method, w.Code, w.Body.String())
			}
		}
	}
	unchanged(t, store, saved)
}

// A save from another origin, or without the session's CSRF header, is
// refused and changes nothing, as on every other POST.
func TestHostContactSaveNeedsOriginAndCSRF(t *testing.T) {
	f, store, _ := hostContactFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	body := `{"name":"Evil","email":"","phone":"","url":"","expected_revision":0}`
	if w := websiteRequest(f.handler, "POST", hostContactPath, body, cookie, ""); w.Code != 403 || problem(w) != "csrf_invalid" {
		t.Fatalf("no CSRF: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", hostContactPath, body, cookie, strings.Repeat("x", 43)); w.Code != 403 || problem(w) != "csrf_invalid" {
		t.Fatalf("wrong CSRF: %d %s", w.Code, w.Body.String())
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1:8080"+hostContactPath, strings.NewReader(body))
	r.RemoteAddr, r.Header["Origin"], r.Header["Content-Type"], r.Header["X-Csrf-Token"] = "127.0.0.1:14000", []string{"http://evil.example"}, []string{"application/json"}, []string{csrf}
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 || problem(w) != "origin_not_allowed" {
		t.Fatalf("other origin: %d %s", w.Code, w.Body.String())
	}
	unchanged(t, store, HostContact{})
	// Only POST changes it.
	if w := websiteRequest(f.handler, "PUT", hostContactPath, body, cookie, csrf); w.Code != 405 {
		t.Fatalf("PUT: %d", w.Code)
	}
}

// Each field at its limit and shape, through the handler; a refused save
// says which field and changes nothing.
func TestHostContactFieldsAtTheirLimits(t *testing.T) {
	f, store, _ := hostContactFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	revision := uint64(0)
	for _, c := range []struct {
		name   string
		body   any
		status int
		detail string
	}{
		{"name of 80 bytes", hostContactSave(HostContact{Name: strings.Repeat("a", 80)}, nil), 200, ""},
		{"name of 81 bytes", hostContactSave(HostContact{Name: strings.Repeat("a", 81)}, nil), 422, "The business name is longer than 80 bytes."},
		{"https address", hostContactSave(HostContact{URL: "https://example.com/help"}, nil), 200, ""},
		{"http address", hostContactSave(HostContact{URL: "http://example.com/help"}, nil), 422, "The support page must be a whole https:// address"},
		{"javascript address", hostContactSave(HostContact{URL: "javascript:alert(1)"}, nil), 422, "The support page must be a whole https:// address"},
		{"address with user:pass", hostContactSave(HostContact{URL: "https://user:pass@example.com/"}, nil), 422, "without a user name or password"},
		{"control character", hostContactSave(HostContact{Name: "Host\x07Lelo"}, nil), 422, "The business name has a control character"},
		{"space at the end", hostContactSave(HostContact{Email: "support@example.com "}, nil), 422, "The support email starts or ends with a space."},
		{"email without @", hostContactSave(HostContact{Email: "support"}, nil), 422, "The support email must be one email address"},
		{"phone with a letter", hostContactSave(HostContact{Phone: "555-HOST"}, nil), 422, "The support phone may hold only digits"},
		{"phone of 41 bytes", hostContactSave(HostContact{Phone: strings.Repeat("1", 41)}, nil), 422, "The support phone is longer than 40 bytes."},
		{"a key the form does not use", `{"name":"a","expected_revision":REV,"logo":"x"}`, 422, "Send only name, email, phone, url and expected_revision."},
		{"no revision", `{"name":"a"}`, 422, "did not say which saved details it replaces"},
		{"revision as text", `{"name":"a","expected_revision":"1"}`, 422, "expected_revision must be a whole number."},
		{"a name that is not text", `{"name":5,"expected_revision":REV}`, 422, "name must be text."},
	} {
		body := c.body
		if m, ok := body.(map[string]any); ok {
			m["expected_revision"] = revision
		} else {
			body = strings.ReplaceAll(body.(string), "REV", "1")
		}
		before, _ := store.Read()
		w := websiteRequest(f.handler, "POST", hostContactPath, body, cookie, csrf)
		if w.Code != c.status || (c.detail != "" && !strings.Contains(problemDetail(t, w), c.detail)) {
			t.Fatalf("%s: %d %s", c.name, w.Code, w.Body.String())
		}
		if c.status == 200 {
			revision++
			continue
		}
		if _, field := c.body.(map[string]any); field && !strings.Contains(problemDetail(t, w), "Nothing was saved.") {
			t.Fatalf("%s: does not say nothing was saved: %s", c.name, w.Body.String())
		}
		unchanged(t, store, hostContactBody(before))
	}
}

// A save over a newer record is refused with 409, as the other forms'
// expected_revision is, and the newer record stays.
func TestHostContactStaleSaveIsRefused(t *testing.T) {
	f, store, _ := hostContactFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	first := readHostContact(t, websiteRequest(f.handler, "POST", hostContactPath, hostContactSave(hostLelo, 0), cookie, csrf))
	w := websiteRequest(f.handler, "POST", hostContactPath, hostContactSave(HostContact{Name: "From an old tab"}, 0), cookie, csrf)
	if w.Code != 409 || problemDetail(t, w) != hostContactStale {
		t.Fatalf("stale: %d %s", w.Code, w.Body.String())
	}
	unchanged(t, store, first)
}

// A panel without the store answers 503 on both routes, and does not crash.
func TestHostContactWithoutAStore(t *testing.T) {
	f := websiteFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	for _, method := range []string{"GET", "POST"} {
		var body any
		if method == "POST" {
			body = hostContactSave(hostLelo, 0)
		}
		if w := websiteRequest(f.handler, method, hostContactPath, body, cookie, csrf); w.Code != 503 || problemDetail(t, w) != hostContactUnavailable {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body.String())
		}
	}
}

// A damaged file is an error an admin sees, with the file's path under
// Technical details; a customer gets the same words without the path. A
// save does not overwrite it.
func TestHostContactDamagedFile(t *testing.T) {
	f, store, site := hostContactFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	customerCookie, _ := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	if err := os.WriteFile(store.Path(), []byte("{damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	w := websiteRequest(f.handler, "GET", hostContactPath, nil, adminCookie, "")
	if w.Code != 503 || !strings.Contains(problemDetail(t, w), "could not be read") || !strings.HasPrefix(problemTechnical(t, w), store.Path()+": ") {
		t.Fatalf("admin: %d %s", w.Code, w.Body.String())
	}
	w = websiteRequest(f.handler, "GET", hostContactPath, nil, customerCookie, "")
	if w.Code != 503 || !strings.Contains(problemDetail(t, w), "could not be read") || strings.Contains(w.Body.String(), store.Path()) || strings.Contains(w.Body.String(), "host-contact") {
		t.Fatalf("customer: %d %s", w.Code, w.Body.String())
	}
	w = websiteRequest(f.handler, "POST", hostContactPath, hostContactSave(hostLelo, 0), adminCookie, adminCSRF)
	if w.Code != 503 || !strings.Contains(problemDetail(t, w), "Nothing was saved") {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if raw, _ := os.ReadFile(store.Path()); string(raw) != "{damaged" {
		t.Fatalf("overwritten: %q", raw)
	}
}
