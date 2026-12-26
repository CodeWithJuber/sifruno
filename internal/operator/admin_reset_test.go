package operator

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	resetPath      = "/api/v1/session/admins/admin/reset"
	resetBegin     = "/api/v1/session/customer-setup/begin"
	resetFinish    = "/api/v1/session/customer-setup/finish"
	newAdminWords  = "another long password"
	oldAdminPasswd = "a long enough password"
)

type resetRig struct {
	m      *Manager
	h      http.Handler
	clock  *customerClock
	key    string
	secret string // the authenticator the admin had before
}

func resetFixture(t *testing.T) resetRig {
	t.Helper()
	m, h, key := fixture(t)
	clock := &customerClock{now: time.Unix(1_800_000_000, 0)}
	m.now = func() time.Time { return clock.now }
	secret, _ := setUpAdmin(t, m, h, key, clock.now)
	clock.now = clock.now.Add(30 * time.Second)
	return resetRig{m, h, clock, key, secret}
}

// reset signs in with the access key, as panelctl does, and resets "admin".
func (f resetRig) reset(t *testing.T) (adminReset, string) {
	t.Helper()
	cookie, s := signIn(t, f.h, f.key, nil)
	w := opRequest(f.h, "POST", resetPath, `{}`, cookie, s.CSRFToken)
	if w.Code != 200 {
		t.Fatalf("reset: %d %s", w.Code, w.Body.String())
	}
	out := decodeBody[adminReset](t, w.Body.Bytes())
	return out, linkToken(t, out.SetupLink)
}

func (f resetRig) signedIn(cookie *http.Cookie) bool {
	return sessionState(f.h, cookie) == signedIn
}

// finish sets the reset admin up from its link and returns the new
// authenticator secret and the answer.
func (f resetRig) finish(t *testing.T, token string) (string, *httptest.ResponseRecorder) {
	t.Helper()
	w := opRequest(f.h, "POST", resetBegin, jsonBody(map[string]string{"token": token}), nil, "")
	if w.Code != 200 {
		t.Fatalf("begin: %d %s", w.Code, w.Body.String())
	}
	secret := decodeBody[customerSetupSecret](t, w.Body.Bytes())
	if secret.Username != "admin" {
		t.Fatalf("begin names %q", secret.Username)
	}
	return secret.Secret, opRequest(f.h, "POST", resetFinish, jsonBody(map[string]string{"token": token, "password": newAdminWords, "totp_code": codeAt(t, secret.Secret, f.clock.now)}), nil, "")
}

// A reset ends one admin's password, authenticator, passkeys and sessions at
// once. Other admins, customers and API tokens are untouched. The link sets
// up a new password and authenticator, once.
func TestAdminSignInReset(t *testing.T) {
	f := resetFixture(t)
	m, h := f.m, f.h
	old, csrf := signInAs(t, h, "admin", oldAdminPasswd, codeAt(t, f.secret, f.clock.now))
	f.clock.now = f.clock.now.Add(30 * time.Second)

	// A second admin with its own session, a customer and an API token.
	m.adminMu.Lock()
	other := m.admins.Admins[0]
	other.Username = "second"
	other.TOTP.LastStep = 0
	next := adminFile{Version: 1, Admins: append(m.admins.Admins[:1:1], other)}
	if err := saveAdmins(m.dir, next); err != nil {
		t.Fatal(err)
	}
	m.admins = next
	m.adminMu.Unlock()
	second, _ := signInAs(t, h, "second", oldAdminPasswd, codeAt(t, f.secret, f.clock.now))
	login := createLogin(t, h, old, csrf, "bakery", siteA)
	_, customer, _ := setUpCustomer(t, h, linkToken(t, login.SetupLink), f.clock.now)
	token := createToken(t, h, old, csrf, `{"name":"Billing","expires_in_days":30}`)
	f.clock.now = f.clock.now.Add(30 * time.Second)

	out, link := f.reset(t)
	if out.Username != "admin" || !out.ExpiresAt.Equal(f.clock.now.Add(24*time.Hour)) {
		t.Fatalf("reset: %+v", out)
	}
	if f.signedIn(old) {
		t.Fatal("the admin's session survived the reset")
	}
	if !f.signedIn(second) || !f.signedIn(customer) {
		t.Fatal("another login's session ended")
	}
	apiCall := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/sites", nil)
	apiCall.RemoteAddr = "127.0.0.1:12345"
	apiCall.Header.Set("Authorization", "Bearer "+token.Token)
	if _, ok := m.AuthorizePrincipal(httptest.NewRecorder(), apiCall, true); !ok {
		t.Fatal("the reset stopped an API token")
	}
	refillLoginBuckets(m)
	if w := customerSignIn(h, "admin", oldAdminPasswd, codeAt(t, f.secret, f.clock.now)); w.Code != 401 || problemCode(t, w.Body.Bytes()) != "invalid_credentials" {
		t.Fatalf("old login: %d %s", w.Code, w.Body.String())
	}
	// Only the link's hash is stored, and nothing of the old login is left.
	stored, err := os.ReadFile(filepath.Join(m.dir, adminsFile))
	if err != nil || strings.Contains(string(stored), link) {
		t.Fatalf("stored file: %v", err)
	}
	admins, err := loadAdmins(m.dir)
	if err != nil {
		t.Fatal(err)
	}
	if a := admins.Admins[0]; a.Setup == nil || a.Password != (passwordHash{}) || a.TOTP != (adminTOTP{}) || admins.Admins[1].Password != other.Password {
		t.Fatal("the stored records are not one pending reset and one untouched admin")
	}

	secret, w := f.finish(t, link)
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatalf("finish: %d %s", w.Code, w.Body.String())
	}
	if got := decodeBody[Session](t, w.Body.Bytes()); got.Username != "admin" || got.Role != "admin" {
		t.Fatalf("finish signed in %+v", got)
	}
	if secret == f.secret {
		t.Fatal("the authenticator secret did not change")
	}
	f.clock.now = f.clock.now.Add(30 * time.Second)
	signInAs(t, h, "admin", newAdminWords, codeAt(t, secret, f.clock.now))
	if w := opRequest(h, "POST", resetBegin, jsonBody(map[string]string{"token": link}), nil, ""); w.Code != 404 {
		t.Fatalf("used link: %d", w.Code)
	}
}

// A reset survives a restart, and the sessions file written before it does
// not bring the admin's sessions back. A link that expires locks nobody out,
// and another reset replaces it.
func TestAdminResetAfterRestartAndExpiry(t *testing.T) {
	f := resetFixture(t)
	old, _ := signInAs(t, f.h, "admin", oldAdminPasswd, codeAt(t, f.secret, f.clock.now))
	if err := f.m.saveSessions(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(f.m.dir, savedSessionsFile))
	if err != nil {
		t.Fatal(err)
	}
	_, first := f.reset(t)

	// The panel stops between the two writes: the older sessions file is
	// still there.
	if err := os.WriteFile(filepath.Join(f.m.dir, savedSessionsFile), before, 0600); err != nil {
		t.Fatal(err)
	}
	m, err := Open(f.m.dir)
	if err != nil {
		t.Fatal(err)
	}
	m.now = f.m.now
	mux := http.NewServeMux()
	m.Register(mux)
	f.m, f.h = m, mux
	if f.signedIn(old) {
		t.Fatal("the restart brought back a reset admin's session")
	}

	_, second := f.reset(t)
	if w := opRequest(f.h, "POST", resetBegin, jsonBody(map[string]string{"token": first}), nil, ""); w.Code != 404 {
		t.Fatalf("replaced link: %d", w.Code)
	}
	f.clock.now = f.clock.now.Add(24 * time.Hour)
	if w := opRequest(f.h, "POST", resetBegin, jsonBody(map[string]string{"token": second}), nil, ""); w.Code != 404 {
		t.Fatalf("expired link: %d", w.Code)
	}
	_, third := f.reset(t) // the access key still signs in
	if _, w := f.finish(t, third); w.Code != 200 {
		t.Fatalf("finish: %d %s", w.Code, w.Body.String())
	}
	// With no reset pending the file is what it was before resets existed.
	stored, err := os.ReadFile(filepath.Join(f.m.dir, adminsFile))
	if err != nil || strings.Contains(string(stored), "setup") {
		t.Fatalf("stored file: %v %s", err, stored)
	}
}

// Only the access key's session on the server itself can reset.
func TestAdminResetRefusals(t *testing.T) {
	m, h, key := fixture(t)
	now := time.Unix(1_800_000_000, 0)
	m.now = func() time.Time { return now }
	cookie, s := signIn(t, h, key, nil)
	if w := opRequest(h, "POST", resetPath, `{}`, cookie, s.CSRFToken); w.Code != 409 || problemCode(t, w.Body.Bytes()) != "no_admin" {
		t.Fatalf("no admin yet: %d %s", w.Code, w.Body.String())
	}

	f := resetFixture(t)
	admin, adminCSRF := signInAs(t, f.h, "admin", oldAdminPasswd, codeAt(t, f.secret, f.clock.now))
	f.clock.now = f.clock.now.Add(30 * time.Second)
	byKey, keySession := signIn(t, f.h, f.key, nil)
	login := createLogin(t, f.h, byKey, keySession.CSRFToken, "bakery", siteA)
	_, customer, customerSession := setUpCustomer(t, f.h, linkToken(t, login.SetupLink), f.clock.now)

	refused := func(name string, w *httptest.ResponseRecorder, status int, code string) {
		t.Helper()
		if w.Code != status || problemCode(t, w.Body.Bytes()) != code || strings.Contains(w.Body.String(), "/setup#") {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	refused("an admin's password session", opRequest(f.h, "POST", resetPath, `{}`, admin, adminCSRF), 403, "access_key_required")
	refused("a customer", opRequest(f.h, "POST", resetPath, `{}`, customer, customerSession.CSRFToken), 403, "admin_only")
	refused("the HTTPS listener", remoteAt(Remote(f.h, []string{"panel.example.com"}), "panel.example.com", "POST", resetPath, `{}`, byKey, keySession.CSRFToken), 403, "local_access_required")
	outside := httptest.NewRequest("POST", "http://127.0.0.1:8080"+resetPath, strings.NewReader(`{}`))
	outside.RemoteAddr = "198.51.100.7:4000"
	outside.AddCookie(byKey)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, outside)
	refused("another address", w, 403, "local_access_required")
	if w := opRequest(f.h, "POST", resetPath, `{}`, byKey, ""); w.Code != 403 {
		t.Fatalf("without CSRF: %d", w.Code)
	}
	if w := opRequest(f.h, "POST", resetPath, `{}`, nil, ""); w.Code != 401 {
		t.Fatalf("without a session: %d", w.Code)
	}
	for _, name := range []string{"nobody", "Bad%20Name"} {
		w := opRequest(f.h, "POST", "/api/v1/session/admins/"+name+"/reset", `{}`, byKey, keySession.CSRFToken)
		refused(name, w, 404, "admin_not_found")
		if !strings.Contains(w.Body.String(), "The admins on this panel: admin.") {
			t.Fatalf("%s: %s", name, w.Body.String())
		}
	}
	w = opRequest(f.h, "POST", "/api/v1/session/admins/bakery/reset", `{}`, byKey, keySession.CSRFToken)
	refused("a customer's username", w, 404, "admin_not_found")
	if !strings.Contains(w.Body.String(), "Customers") {
		t.Fatalf("customer username: %s", w.Body.String())
	}
	if !f.signedIn(admin) {
		t.Fatal("a refused reset ended a session")
	}

	// A save that fails changes nothing: the old login and its session stay.
	path := filepath.Join(f.m.dir, adminsFile)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "in-the-way"), 0700); err != nil {
		t.Fatal(err)
	}
	refused("a failed save", opRequest(f.h, "POST", resetPath, `{}`, byKey, keySession.CSRFToken), 503, "operator_unavailable")
	if !f.signedIn(admin) || !f.m.admins.Admins[0].ready() {
		t.Fatal("a failed save changed the admin")
	}
}

// A sign-in that was checked just before a reset gets no session after it.
func TestAdminResetRefusesASessionStartedLate(t *testing.T) {
	f := resetFixture(t)
	var ended []string
	f.m.SetLoginEnded(func(login string) { ended = append(ended, login) })
	before := Principal{Actor: "local-operator", Admin: "admin"}
	if !f.m.StillReaches(before, siteA) {
		t.Fatal("an admin who can sign in")
	}
	f.reset(t)
	if !slices.Equal(ended, []string{"admin:admin"}) || f.m.StillReaches(before, siteA) {
		t.Fatalf("after the reset: ended %q, reaches %v", ended, f.m.StillReaches(before, siteA))
	}
	if !f.m.StillReaches(Principal{Actor: "local-operator", AccessKey: true}, siteA) {
		t.Fatal("the access key is not an admin's login")
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/session/login", nil)
	r.RemoteAddr = "127.0.0.1:12345"
	w := httptest.NewRecorder()
	f.m.startSession(w, r, "admin", false, false)
	if w.Code != 409 || len(w.Result().Cookies()) != 0 {
		t.Fatalf("late session: %d %s", w.Code, w.Body.String())
	}
}
