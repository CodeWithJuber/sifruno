package operator

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const adminsPath = "/api/v1/session/admins"

func adminPath(username, action string) string { return adminsPath + "/" + username + "/" + action }

// person is an admin signed in to its own browser.
type person struct {
	name, password, secret string
	cookie                 *http.Cookie
	csrf                   string
}

// adminsRig is a panel whose admin "admin" is signed in.
type adminsRig struct {
	m     *Manager
	h     http.Handler
	clock *customerClock
	admin person
}

func adminsFixture(t *testing.T) *adminsRig {
	t.Helper()
	f := resetFixture(t)
	rig := &adminsRig{m: f.m, h: f.h, clock: f.clock}
	rig.admin = rig.signIn(t, person{name: "admin", password: setupWords, secret: f.secret})
	return rig
}

// code is a fresh authenticator code: each one works once.
func (f *adminsRig) code(t *testing.T, p person) string {
	t.Helper()
	f.clock.now = f.clock.now.Add(30 * time.Second)
	return codeAt(t, p.secret, f.clock.now)
}

func (f *adminsRig) signIn(t *testing.T, p person) person {
	t.Helper()
	refillLoginBuckets(f.m)
	p.cookie, p.csrf = signInAs(t, f.h, p.name, p.password, f.code(t, p))
	return p
}

func (f *adminsRig) post(p person, path, body string) *httptest.ResponseRecorder {
	return opRequest(f.h, "POST", path, body, p.cookie, p.csrf)
}

// act makes a change with p's password and a fresh code.
func (f *adminsRig) act(t *testing.T, p person, username, action string) *httptest.ResponseRecorder {
	t.Helper()
	refillLoginBuckets(f.m)
	return f.post(p, adminPath(username, action), confirmBody(p.password, f.code(t, p)))
}

// link makes a change that answers with a setup link, and returns its secret.
func (f *adminsRig) link(t *testing.T, p person, username, action string) string {
	t.Helper()
	w := f.act(t, p, username, action)
	if w.Code != 200 {
		t.Fatalf("%s %s: %d %s", action, username, w.Code, w.Body.String())
	}
	out := decodeBody[AdminSetupLink](t, w.Body.Bytes())
	if out.Username != username || out.Setup != "pending" || out.SetupExpiresAt == nil || !out.SetupExpiresAt.Equal(f.clock.now.Add(24*time.Hour)) {
		t.Fatalf("%s %s: %+v", action, username, out)
	}
	return linkToken(t, out.SetupLink)
}

// finish sets a login up from its link, as the new admin's browser does.
func (f *adminsRig) finish(t *testing.T, username, token string) person {
	t.Helper()
	w := opRequest(f.h, "POST", resetBegin, jsonBody(map[string]string{"token": token}), nil, "")
	if w.Code != 200 {
		t.Fatalf("open the link: %d %s", w.Code, w.Body.String())
	}
	begun := decodeBody[customerSetupSecret](t, w.Body.Bytes())
	p := person{name: username, password: username + " has a long password", secret: begun.Secret}
	w = opRequest(f.h, "POST", resetFinish, jsonBody(map[string]string{"token": token, "password": p.password, "totp_code": codeAt(t, p.secret, f.clock.now)}), nil, "")
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatalf("finish the setup: %d %s", w.Code, w.Body.String())
	}
	s := decodeBody[Session](t, w.Body.Bytes())
	if begun.Username != username || s.Username != username || s.Role != "admin" {
		t.Fatalf("the link set up %q and signed in %+v", begun.Username, s)
	}
	p.cookie, p.csrf = w.Result().Cookies()[0], s.CSRFToken
	return p
}

// add is a second admin, added by the first and set up from its link.
func (f *adminsRig) add(t *testing.T, username string) person {
	t.Helper()
	return f.finish(t, username, f.link(t, f.admin, username, "add"))
}

func (f *adminsRig) list(t *testing.T, p person) map[string]string {
	t.Helper()
	w := opRequest(f.h, "GET", adminsPath, "", p.cookie, "")
	if w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	out := map[string]string{}
	for _, a := range decodeBody[AdminLoginList](t, w.Body.Bytes()).Items {
		out[a.Username] = a.Setup
	}
	return out
}

func (f *adminsRig) stored(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.m.dir, adminsFile))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (f *adminsRig) signedIn(p person) bool { return sessionState(f.h, p.cookie) == signedIn }

func refusedWith(t *testing.T, what string, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status || problemCode(t, w.Body.Bytes()) != code || strings.Contains(w.Body.String(), "/setup#") {
		t.Fatalf("%s: got %d %s, want %d %s", what, w.Code, w.Body.String(), status, code)
	}
}

// An admin adds another by handing over a link. The link is shown once, stored
// as a hash and works once; then both admins work side by side.
func TestAnAdminAddsAnother(t *testing.T) {
	f := adminsFixture(t)
	before := f.stored(t)
	if strings.Contains(before, `"setup"`) {
		t.Fatal("the fixture has a pending link")
	}
	link := f.link(t, f.admin, "second", "add")
	if raw := f.stored(t); strings.Contains(raw, link) || !strings.Contains(raw, `"setup"`) {
		t.Fatal("the file must hold the link's hash and not the link")
	}
	w := opRequest(f.h, "GET", adminsPath, "", f.admin.cookie, "")
	for _, secret := range []string{link, "hash", "password", "totp", f.admin.secret} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("the list shows %q", secret)
		}
	}
	if l := decodeBody[AdminLoginList](t, w.Body.Bytes()); l.Capacity != 16 || len(l.Items) != 2 || l.Items[0].Username != "admin" || l.Items[0].Setup != "done" || l.Items[0].SetupExpiresAt != nil || l.Items[1].Setup != "pending" || l.Items[1].SetupExpiresAt == nil {
		t.Fatalf("list: %s", w.Body.String())
	}
	// Until it is set up the new admin cannot sign in, and is told no more
	// than anyone with a wrong password.
	refusedWith(t, "sign-in before setup", customerSignIn(f.h, "second", setupWords, "123456"), 401, "invalid_credentials")

	second := f.finish(t, "second", link)
	if !f.signedIn(f.admin) || !f.signedIn(second) || f.list(t, second)["second"] != "done" {
		t.Fatal("both admins must be signed in and set up")
	}
	refusedWith(t, "the link again", opRequest(f.h, "POST", resetBegin, jsonBody(map[string]string{"token": link}), nil, ""), 404, "setup_link_invalid")
	// With nobody waiting, the file has the form it had before this existed.
	if strings.Contains(f.stored(t), `"setup"`) {
		t.Fatal("a finished setup left its link in the file")
	}
	// The new admin is an admin like the first: it can add one too.
	f.finish(t, "third", f.link(t, second, "third", "add"))
	// All of it is still there after a restart.
	m, h := restart(t, f.m)
	f.m, f.h = m, h
	if l := f.list(t, second); len(l) != 3 || l["third"] != "done" {
		t.Fatalf("after a restart: %v", l)
	}
}

// Who may not change the admins at all, on every route. Nothing changes.
func TestChangingAdminsIsRefused(t *testing.T) {
	f := adminsFixture(t)
	second := f.add(t, "second")
	f.link(t, f.admin, "waiting", "add")
	byKey, keySession := adminAgain(t, f.m, f.h)
	key := person{cookie: byKey, csrf: keySession}
	login := createLogin(t, f.h, byKey, keySession, "bakery", siteA)
	customerSecret, customerCookie, customerSession := setUpCustomer(t, f.h, linkToken(t, login.SetupLink), f.clock.now)
	customer := person{name: "bakery", password: customerPassword, secret: customerSecret, cookie: customerCookie, csrf: customerSession.CSRFToken}
	viewing := f.signIn(t, person{name: "admin", password: setupWords, secret: f.admin.secret})
	if w := f.post(viewing, "/api/v1/session/view-as", `{"username":"bakery"}`); w.Code != 200 {
		t.Fatalf("view as: %d", w.Code)
	}
	token := createToken(t, f.h, byKey, keySession, `{"name":"Billing","expires_in_days":30}`)
	before := f.stored(t)
	good := func() string { return confirmBody(setupWords, f.code(t, f.admin)) }

	for path, name := range map[string]string{adminPath("third", "add"): "add", adminPath("waiting", "setup-link"): "setup-link", adminPath("second", "reset-sign-in"): "reset", adminPath("second", "remove"): "remove"} {
		refillLoginBuckets(f.m)
		refusedWith(t, name+" signed out", opRequest(f.h, "POST", path, good(), nil, ""), 401, "unauthorized")
		refusedWith(t, name+" without CSRF", opRequest(f.h, "POST", path, good(), f.admin.cookie, ""), 403, "csrf_invalid")
		refusedWith(t, name+" as a customer", f.post(customer, path, confirmBody(customer.password, f.code(t, customer))), 403, "admin_only")
		refusedWith(t, name+" viewing as a customer", f.post(viewing, path, good()), 403, "admin_only")
		refusedWith(t, name+" with the access key's session", f.post(key, path, good()), 403, "admin_sign_in_required")
		if w := bearer(f.h, "POST", path, token.Token); w.Code != 403 {
			t.Fatalf("%s with an API token: %d %s", name, w.Code, w.Body.String())
		}
		foreign := httptest.NewRequest("POST", "http://127.0.0.1:8080"+path, strings.NewReader(good()))
		foreign.RemoteAddr = "127.0.0.1:12345"
		foreign.Header.Set("Origin", "https://evil.example")
		foreign.Header.Set("Content-Type", "application/json")
		foreign.Header.Set("X-CSRF-Token", f.admin.csrf)
		foreign.AddCookie(f.admin.cookie)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, foreign)
		refusedWith(t, name+" from another page", w, 403, "origin_not_allowed")

		// An open browser is not enough: the password and the code are.
		refusedWith(t, name+" unconfirmed", f.post(f.admin, path, `{}`), 400, "invalid_request")
		refusedWith(t, name+" with a password only", f.post(f.admin, path, `{"current_password":"`+setupWords+`"}`), 400, "invalid_request")
		both := map[string]any{"current_password": setupWords, "totp_code": f.code(t, f.admin), "ceremony": strings.Repeat("A", 43), "credential": map[string]any{}}
		refusedWith(t, name+" confirmed twice", f.post(f.admin, path, jsonBody(both)), 400, "invalid_request")
		refusedWith(t, name+" with a wrong password", f.post(f.admin, path, confirmBody("not the right password", f.code(t, f.admin))), 422, "invalid_credentials")
		refusedWith(t, name+" with a wrong code", f.post(f.admin, path, confirmBody(setupWords, "000000")), 422, "invalid_credentials")
		refusedWith(t, name+" with another admin's code", f.post(f.admin, path, confirmBody(setupWords, f.code(t, second))), 422, "invalid_credentials")
	}
	if f.stored(t) != before || !f.signedIn(second) || !f.signedIn(f.admin) {
		t.Fatal("a refused change changed something")
	}

	// Reading the list is for an admin's session, the access key's included.
	if l := f.list(t, key); len(l) != 3 {
		t.Fatalf("the access key's list: %v", l)
	}
	refusedWith(t, "list signed out", opRequest(f.h, "GET", adminsPath, "", nil, ""), 401, "unauthorized")
	refusedWith(t, "list as a customer", opRequest(f.h, "GET", adminsPath, "", customer.cookie, ""), 403, "admin_only")
	refusedWith(t, "list viewing as a customer", opRequest(f.h, "GET", adminsPath, "", viewing.cookie, ""), 403, "admin_only")
	if w := bearer(f.h, "GET", adminsPath, token.Token); w.Code != 403 {
		t.Fatalf("list with an API token: %d", w.Code)
	}
}

// What cannot be changed is refused with its reason, before a code is used up.
func TestAdminChangesThatCannotBeMade(t *testing.T) {
	f := adminsFixture(t)
	f.add(t, "second")
	f.link(t, f.admin, "waiting", "add")
	byKey, csrf := adminAgain(t, f.m, f.h)
	createLogin(t, f.h, byKey, csrf, "bakery", siteA)
	before := f.stored(t)
	body := confirmBody(setupWords, f.code(t, f.admin)) // One code for all of them.
	for _, c := range []struct {
		username, action string
		status           int
		code, says       string
	}{
		{"No", "add", 422, "invalid_username", "3 to 32 lowercase"},
		{"Bad%20Name", "add", 422, "invalid_username", "3 to 32 lowercase"},
		{"bakery", "add", 409, "username_taken", "A customer already"},
		{"second", "add", 409, "username_taken", "An admin already"},
		{"waiting", "add", 409, "username_taken", "An admin already"},
		{"admin", "add", 409, "own_login", "your own login"},
		{"admin", "setup-link", 409, "own_login", "your own login"},
		{"admin", "reset-sign-in", 409, "own_login", "your own login"},
		{"admin", "remove", 409, "own_login", "your own login"},
		{"nobody", "setup-link", 404, "admin_not_found", "not on the list"},
		{"nobody", "reset-sign-in", 404, "admin_not_found", "not on the list"},
		{"bakery", "reset-sign-in", 404, "admin_not_found", "not on the list"},
		{"bakery", "remove", 404, "admin_not_found", "not on the list"},
		{"second", "setup-link", 409, "admin_ready", "can sign in"},
		{"waiting", "reset-sign-in", 409, "admin_waiting", "nothing to reset"},
	} {
		w := f.post(f.admin, adminPath(c.username, c.action), body)
		refusedWith(t, c.action+" "+c.username, w, c.status, c.code)
		if !strings.Contains(w.Body.String(), c.says) {
			t.Fatalf("%s %s does not say why: %s", c.action, c.username, w.Body.String())
		}
	}
	if f.stored(t) != before {
		t.Fatal("a refused change changed the file")
	}
	// The code was not used up: it still makes a change, once.
	if w := f.post(f.admin, adminPath("third", "add"), body); w.Code != 200 {
		t.Fatalf("the unused code: %d %s", w.Code, w.Body.String())
	}
	refusedWith(t, "the used code", f.post(f.admin, adminPath("fourth", "add"), body), 422, "invalid_credentials")

	for i := len(f.list(t, f.admin)); i < maxAdmins; i++ {
		f.link(t, f.admin, fmt.Sprintf("extra%d", i), "add")
	}
	refusedWith(t, "a seventeenth admin", f.act(t, f.admin, "onemore", "add"), 409, "admin_limit")
	// And a customer cannot take an admin's name, waiting or not.
	w := opRequest(f.h, "POST", "/api/v1/session/customers", `{"username":"waiting","websites":["`+siteA+`"]}`, byKey, csrf)
	refusedWith(t, "a customer with an admin's name", w, 409, "username_taken")
}

// Confirming has the limit that signing in has, and shares it.
func TestConfirmingAnAdminChangeIsLimited(t *testing.T) {
	f := adminsFixture(t)
	refillLoginBuckets(f.m)
	for i := 0; i < 5; i++ {
		refusedWith(t, "a wrong password", f.post(f.admin, adminPath("second", "add"), confirmBody("not the right password", "000000")), 422, "invalid_credentials")
	}
	w := f.post(f.admin, adminPath("second", "add"), confirmBody(setupWords, f.code(t, f.admin)))
	refusedWith(t, "the sixth try", w, 429, "rate_limited")
	if w.Header().Get("Retry-After") != "60" {
		t.Fatal("no Retry-After")
	}
	refusedWith(t, "signing in after them", customerSignIn(f.h, "admin", setupWords, f.code(t, f.admin)), 429, "rate_limited")
}

// A new link ends the old one, also half way through a setup. A link ends
// after a day, which the list says, and another can be made.
func TestANewAdminLinkEndsTheOldOne(t *testing.T) {
	f := adminsFixture(t)
	first := f.link(t, f.admin, "second", "add")
	w := opRequest(f.h, "POST", resetBegin, jsonBody(map[string]string{"token": first}), nil, "")
	secret := decodeBody[customerSetupSecret](t, w.Body.Bytes()).Secret
	second := f.link(t, f.admin, "second", "setup-link")
	if len(f.m.customerPending) != 0 {
		t.Fatal("the old link's half-done setup is still kept")
	}
	w = opRequest(f.h, "POST", resetFinish, jsonBody(map[string]string{"token": first, "password": newAdminWords, "totp_code": codeAt(t, secret, f.clock.now)}), nil, "")
	refusedWith(t, "finishing the old link", w, 404, "setup_link_invalid")
	f.clock.now = f.clock.now.Add(24 * time.Hour)
	refusedWith(t, "the expired link", opRequest(f.h, "POST", resetBegin, jsonBody(map[string]string{"token": second}), nil, ""), 404, "setup_link_invalid")
	f.admin = f.signIn(t, f.admin)
	if s := f.list(t, f.admin)["second"]; s != "expired" {
		t.Fatalf("the list says %q", s)
	}
	f.finish(t, "second", f.link(t, f.admin, "second", "setup-link"))
}

// endedLogin is an admin with everything a login can have open: a second
// session that views the panel as a customer, and half an authenticator change.
func endedLogin(t *testing.T, f *adminsRig) (second, viewing person) {
	t.Helper()
	second = f.add(t, "second")
	byKey, csrf := adminAgain(t, f.m, f.h)
	createLogin(t, f.h, byKey, csrf, "bakery", siteA)
	viewing = f.signIn(t, second)
	if w := f.post(viewing, "/api/v1/session/view-as", `{"username":"bakery"}`); w.Code != 200 {
		t.Fatalf("view as: %d", w.Code)
	}
	if w := f.post(second, "/api/v1/session/authenticator/begin", confirmBody(second.password, f.code(t, second))); w.Code != 200 {
		t.Fatalf("begin an authenticator change: %d %s", w.Code, w.Body.String())
	}
	return second, viewing
}

func (f *adminsRig) requireEnded(t *testing.T, second, viewing person) {
	t.Helper()
	if f.signedIn(second) || f.signedIn(viewing) || !f.signedIn(f.admin) {
		t.Fatal("the other admin's sessions must end, and only those")
	}
	if len(f.m.authenticatorPending) != 0 {
		t.Fatal("what a session had begun is still there")
	}
	if w := f.post(second, tokensPath, `{"name":"Late","expires_in_days":30}`); w.Code != 401 {
		t.Fatalf("an ended session made a token: %d", w.Code)
	}
	refillLoginBuckets(f.m)
	w := customerSignIn(f.h, "second", second.password, f.code(t, second))
	refusedWith(t, "the old login", w, 401, "invalid_credentials")
	if wrong := customerSignIn(f.h, "nobody", second.password, "123456"); wrong.Body.String() != w.Body.String() {
		t.Fatal("the answer tells an ended admin from an unknown name")
	}
}

// A reset ends the other admin's login at once and puts a link in its place.
func TestAnAdminResetsAnother(t *testing.T) {
	f := adminsFixture(t)
	second, viewing := endedLogin(t, f)
	link := f.link(t, f.admin, "second", "reset-sign-in")
	f.requireEnded(t, second, viewing)
	if f.list(t, f.admin)["second"] != "pending" {
		t.Fatal("a reset admin is not shown as waiting")
	}
	again := f.finish(t, "second", link)
	if again.secret == second.secret {
		t.Fatal("the authenticator did not change")
	}
}

// Removing an admin ends its login, sessions and link at once, also after a
// restart. The panel's API tokens stay, and the name is free again.
func TestAnAdminRemovesAnother(t *testing.T) {
	f := adminsFixture(t)
	f.h = withProbe(f.m, f.h)
	second, viewing := endedLogin(t, f)
	token := createToken(t, f.h, second.cookie, second.csrf, `{"name":"Billing","expires_in_days":30}`)
	if err := f.m.saveSessions(); err != nil {
		t.Fatal(err)
	}
	sessionsBefore, err := os.ReadFile(savedSessionsPath(f.m))
	if err != nil {
		t.Fatal(err)
	}
	w := f.act(t, f.admin, "second", "remove")
	if w.Code != 200 || decodeBody[AdminLogin](t, w.Body.Bytes()).Username != "second" {
		t.Fatalf("remove: %d %s", w.Code, w.Body.String())
	}
	f.requireEnded(t, second, viewing)
	if l := f.list(t, f.admin); len(l) != 1 || strings.Contains(f.stored(t), "second") {
		t.Fatalf("still there: %v", l)
	}
	if w := bearer(f.h, "GET", "/probe", token.Token); w.Code != 200 {
		t.Fatalf("the panel's token stopped: %d", w.Code)
	}
	refusedWith(t, "removing it again", f.act(t, f.admin, "second", "remove"), 404, "admin_not_found")

	// One who never finished: the link is dead, half used or not.
	link := f.link(t, f.admin, "third", "add")
	w = opRequest(f.h, "POST", resetBegin, jsonBody(map[string]string{"token": link}), nil, "")
	secret := decodeBody[customerSetupSecret](t, w.Body.Bytes()).Secret
	if w := f.act(t, f.admin, "third", "remove"); w.Code != 200 {
		t.Fatalf("remove a waiting admin: %d %s", w.Code, w.Body.String())
	}
	w = opRequest(f.h, "POST", resetFinish, jsonBody(map[string]string{"token": link, "password": newAdminWords, "totp_code": codeAt(t, secret, f.clock.now)}), nil, "")
	refusedWith(t, "a removed admin's link", w, 404, "setup_link_invalid")

	// Even if the panel stopped before the sessions file was written.
	if err := f.m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(savedSessionsPath(f.m), sessionsBefore, 0600); err != nil {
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
	if f.signedIn(second) || f.signedIn(viewing) {
		t.Fatal("a restart brought a removed admin's session back")
	}
	f.admin = f.signIn(t, f.admin)
	createLogin(t, f.h, f.admin.cookie, f.admin.csrf, "second", siteA)
}

// An admin who is removed or reset, by another admin or on the server, does not
// come back through a setup link it made for somebody else and kept. The
// others who wait are told that their link expired and get a new one; a
// customer's link has nothing to do with it.
func TestALostAdminsKeptLinkEnds(t *testing.T) {
	byAdmin := func(action string) func(t *testing.T, f *adminsRig) string {
		return func(t *testing.T, f *adminsRig) string {
			w := f.act(t, f.admin, "second", action)
			if w.Code != 200 {
				t.Fatalf("%s: %d %s", action, w.Code, w.Body.String())
			}
			if action == "remove" {
				return ""
			}
			return linkToken(t, decodeBody[AdminSetupLink](t, w.Body.Bytes()).SetupLink)
		}
	}
	for name, lose := range map[string]func(t *testing.T, f *adminsRig) string{
		"removed": byAdmin("remove"),
		"reset":   byAdmin("reset-sign-in"),
		"reset on the server": func(t *testing.T, f *adminsRig) string {
			byKey, csrf := adminAgain(t, f.m, f.h)
			w := opRequest(f.h, "POST", adminPath("second", "reset"), `{}`, byKey, csrf)
			if w.Code != 200 {
				t.Fatalf("reset: %d %s", w.Code, w.Body.String())
			}
			return linkToken(t, decodeBody[adminReset](t, w.Body.Bytes()).SetupLink)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := adminsFixture(t)
			second := f.add(t, "second")
			kept := f.link(t, second, "temp", "add")
			half := f.link(t, second, "half", "add")
			begin := func(token string) *httptest.ResponseRecorder {
				return opRequest(f.h, "POST", resetBegin, jsonBody(map[string]string{"token": token}), nil, "")
			}
			w := begin(half)
			secret := decodeBody[customerSetupSecret](t, w.Body.Bytes()).Secret
			byKey, csrf := adminAgain(t, f.m, f.h)
			customer := linkToken(t, createLogin(t, f.h, byKey, csrf, "bakery", siteA).SetupLink)
			if w := begin(customer); w.Code != 200 {
				t.Fatalf("a customer's link: %d", w.Code)
			}
			f.m.adminMu.Lock()
			halfHash := f.m.admins.Admins[3].Setup.Hash
			f.m.adminMu.Unlock()

			own := lose(t, f)

			refusedWith(t, "the kept link", begin(kept), 404, "setup_link_invalid")
			finish := func(token string) *httptest.ResponseRecorder {
				return opRequest(f.h, "POST", resetFinish, jsonBody(map[string]string{"token": token, "password": newAdminWords, "totp_code": codeAt(t, secret, f.clock.now)}), nil, "")
			}
			refusedWith(t, "the setup half done", finish(half), 404, "setup_link_invalid")
			// Only the customer's setup is still under way.
			f.m.adminMu.Lock()
			left := len(f.m.customerPending)
			f.m.adminMu.Unlock()
			if left != 1 {
				t.Fatalf("%d half-done setups are kept, wanted the customer's only", left)
			}
			// One whose password was being hashed meanwhile is decided again.
			late := httptest.NewRecorder()
			if f.m.finishAdminReset(late, "half", halfHash, passwordHash{}, adminTOTP{}) {
				t.Fatal("a setup finished on a link that had ended")
			}
			refusedWith(t, "a setup finishing at that moment", late, 404, "setup_link_invalid")

			list := f.list(t, f.admin)
			if list["temp"] != "expired" || list["half"] != "expired" || list["admin"] != "done" {
				t.Fatalf("the list says %v", list)
			}
			// It is saved, not only remembered.
			f.m, f.h = restart(t, f.m)
			refusedWith(t, "the kept link after a restart", begin(kept), 404, "setup_link_invalid")
			if list := f.list(t, f.admin); list["temp"] != "expired" {
				t.Fatalf("after a restart the list says %v", list)
			}

			// A new link works, for them and for the admin who was reset.
			f.finish(t, "temp", f.link(t, f.admin, "temp", "setup-link"))
			if own != "" {
				f.finish(t, "second", own)
			}
			setUpCustomer(t, f.h, customer, f.clock.now)
		})
	}
}

// Adding an admin, making one a new link, and a removal or reset that is
// refused leave the links of the others who wait alone, also half way through
// a setup.
func TestOtherChangesKeepWaitingLinks(t *testing.T) {
	f := adminsFixture(t)
	waiting := f.link(t, f.admin, "waiting", "add")
	w := opRequest(f.h, "POST", resetBegin, jsonBody(map[string]string{"token": waiting}), nil, "")
	secret := decodeBody[customerSetupSecret](t, w.Body.Bytes()).Secret
	f.link(t, f.admin, "another", "add")
	f.link(t, f.admin, "another", "setup-link")
	f.add(t, "second")
	for _, action := range []string{"remove", "reset-sign-in"} {
		w := f.post(f.admin, adminPath("second", action), confirmBody("not the right password", f.code(t, f.admin)))
		refusedWith(t, action+" with a wrong password", w, 422, "invalid_credentials")
	}
	w = opRequest(f.h, "POST", resetFinish, jsonBody(map[string]string{"token": waiting, "password": newAdminWords, "totp_code": codeAt(t, secret, f.clock.now)}), nil, "")
	if w.Code != 200 {
		t.Fatalf("finish: %d %s", w.Code, w.Body.String())
	}
}

// Two admins remove each other at the same moment: one is refused, and one
// admin is always left who can sign in.
func TestTwoAdminsRemoveEachOther(t *testing.T) {
	f := adminsFixture(t)
	for round := 0; round < 6; round++ {
		second := f.add(t, "second")
		refillLoginBuckets(f.m)
		f.clock.now = f.clock.now.Add(30 * time.Second)
		people := []person{f.admin, second}
		bodies := []string{confirmBody(f.admin.password, codeAt(t, f.admin.secret, f.clock.now)), confirmBody(second.password, codeAt(t, second.secret, f.clock.now))}
		answers := make([]*httptest.ResponseRecorder, 2)
		var start, done sync.WaitGroup
		start.Add(1)
		for i := range people {
			done.Add(1)
			go func() {
				defer done.Done()
				start.Wait()
				answers[i] = f.post(people[i], adminPath(people[1-i].name, "remove"), bodies[i])
			}()
		}
		start.Done()
		done.Wait()
		winner := 0
		if answers[1].Code == 200 {
			winner = 1
		}
		loser := answers[1-winner]
		if answers[winner].Code != 200 || (loser.Code != 401 && loser.Code != 409 && loser.Code != 404) {
			t.Fatalf("round %d: %d %s, %d %s", round, answers[0].Code, answers[0].Body.String(), answers[1].Code, answers[1].Body.String())
		}
		if l := f.list(t, people[winner]); len(l) != 1 || l[people[winner].name] != "done" || f.signedIn(people[1-winner]) {
			t.Fatalf("round %d left %v", round, l)
		}
		f.admin = f.signIn(t, people[winner])
		if winner == 1 { // Start the next round with the first admin again.
			first := f.add(t, "admin")
			if w := f.act(t, first, "second", "remove"); w.Code != 200 {
				t.Fatalf("round %d: %d %s", round, w.Code, w.Body.String())
			}
			f.admin = first
		}
	}
}

// Two admins make the same change at the same moment: one gets the link that
// works, and the other is told, not given a link that is dead already.
func TestTwoAdminsMakeTheSameChange(t *testing.T) {
	f := adminsFixture(t)
	second := f.add(t, "second")
	f.add(t, "third")
	for _, c := range []struct{ username, action, code string }{{"fourth", "add", "username_taken"}, {"third", "reset-sign-in", "admin_waiting"}, {"third", "remove", "admin_not_found"}} {
		refillLoginBuckets(f.m)
		f.clock.now = f.clock.now.Add(30 * time.Second)
		answers := make([]*httptest.ResponseRecorder, 2)
		var done sync.WaitGroup
		for i, p := range []person{f.admin, second} {
			body := confirmBody(p.password, codeAt(t, p.secret, f.clock.now))
			done.Add(1)
			go func() { defer done.Done(); answers[i] = f.post(p, adminPath(c.username, c.action), body) }()
		}
		done.Wait()
		if answers[0].Code != 200 {
			answers[0], answers[1] = answers[1], answers[0]
		}
		if answers[0].Code != 200 {
			t.Fatalf("%s %s: nobody succeeded: %s", c.action, c.username, answers[0].Body.String())
		}
		if answers[1].Code < 400 || problemCode(t, answers[1].Body.Bytes()) != c.code {
			t.Fatalf("%s %s twice: %d %s", c.action, c.username, answers[1].Code, answers[1].Body.String())
		}
	}
}

// An admin removed while its own change is on the way makes no change.
func TestARemovedAdminsRunningChangeIsRefused(t *testing.T) {
	f := adminsFixture(t)
	second := f.add(t, "second")
	refillLoginBuckets(f.m)
	r := managementRequest(adminPath("third", "add"), "", second.cookie, second.csrf)
	body := confirmBody(second.password, f.code(t, second))
	gate := &gatedBody{make(chan struct{}), make(chan struct{}), sync.Once{}, strings.NewReader(body)}
	r.Body, r.ContentLength = gate, int64(len(body))
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { w := httptest.NewRecorder(); f.h.ServeHTTP(w, r); done <- w }()
	select {
	case <-gate.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the change did not start")
	}
	removed := f.post(f.admin, adminPath("second", "remove"), confirmBody(setupWords, codeAt(t, f.admin.secret, f.clock.now)))
	close(gate.release)
	if removed.Code != 200 {
		t.Fatalf("remove: %d %s", removed.Code, removed.Body.String())
	}
	refusedWith(t, "the removed admin's change", <-done, 409, "login_changed")
	if l := f.list(t, f.admin); len(l) != 1 {
		t.Fatalf("a removed admin added one: %v", l)
	}
}

// An admin signed out while its change is on the way makes no change either.
func TestAnEndedSessionsRunningAdminChangeIsRefused(t *testing.T) {
	f := adminsFixture(t)
	f.m.adminMu.Lock()
	next := f.m.admins.clone()
	hash := next.Admins[0].Password
	f.m.adminMu.Unlock()
	f.m.mu.Lock()
	var id string
	var a activeSession
	for k, s := range f.m.active {
		if s.username == "admin" {
			id, a = k, s
		}
	}
	delete(f.m.active, id)
	f.m.mu.Unlock()
	never := func(*adminFile) bool { t.Error("the change was made"); return true }
	for name, proof := range map[string]adminProof{
		"a code":    {CurrentPassword: setupWords, TOTPCode: f.code(t, f.admin)},
		"a passkey": {Ceremony: "used", Credential: json.RawMessage("{}")},
	} {
		w := httptest.NewRecorder()
		if _, ok := f.m.saveAdminChange(w, id, a, proof, hash, "third", never); ok {
			t.Fatalf("with %s: saved", name)
		}
		refusedWith(t, "with "+name, w, 401, "unauthorized")
	}
	// A live session is not enough when its login cannot sign in any more.
	for _, admins := range [][]adminRecord{{}, {{Username: "admin", CreatedAt: f.clock.now, Setup: &setupLink{}}}} {
		f.m.adminMu.Lock()
		f.m.admins.Admins = admins
		f.m.adminMu.Unlock()
		f.m.mu.Lock()
		f.m.active[id], f.m.seen[id] = a, f.clock.now
		f.m.mu.Unlock()
		w := httptest.NewRecorder()
		if _, ok := f.m.saveAdminChange(w, id, a, adminProof{Ceremony: "used", Credential: json.RawMessage("{}")}, hash, "third", never); ok {
			t.Fatal("saved for an admin who cannot sign in")
		}
		refusedWith(t, "without a login", w, 409, "login_changed")
	}
}

// A save that fails changes nothing: nobody is signed out, and the code still
// works.
func TestAnAdminChangeThatCannotBeSaved(t *testing.T) {
	f := adminsFixture(t)
	second := f.add(t, "second")
	path := filepath.Join(f.m.dir, adminsFile)
	kept := path + ".kept"
	if err := os.Rename(path, kept); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "in-the-way"), 0700); err != nil {
		t.Fatal(err)
	}
	refillLoginBuckets(f.m)
	body := confirmBody(setupWords, f.code(t, f.admin))
	refusedWith(t, "a failed save", f.post(f.admin, adminPath("second", "remove"), body), 503, "operator_unavailable")
	if !f.signedIn(second) || len(f.list(t, f.admin)) != 2 {
		t.Fatal("a failed save changed something")
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(kept, path); err != nil {
		t.Fatal(err)
	}
	if w := f.post(f.admin, adminPath("second", "remove"), body); w.Code != 200 {
		t.Fatalf("after the disk is back: %d %s", w.Code, w.Body.String())
	}
}

// The recovery on the server resets one of several admins. One who can sign in
// is left alone; one who waits needs a new link.
func TestServerResetWithSeveralAdmins(t *testing.T) {
	f := adminsFixture(t)
	second := f.add(t, "second")
	waiting := f.link(t, f.admin, "third", "add")
	byKey, csrf := adminAgain(t, f.m, f.h)
	w := opRequest(f.h, "POST", adminPath("admin", "reset"), `{}`, byKey, csrf)
	if w.Code != 200 {
		t.Fatalf("reset: %d %s", w.Code, w.Body.String())
	}
	link := linkToken(t, decodeBody[adminReset](t, w.Body.Bytes()).SetupLink)
	if f.signedIn(f.admin) || !f.signedIn(second) {
		t.Fatal("the reset must end the named admin's sessions only")
	}
	// The other admin sees it, and can act meanwhile.
	if l := f.list(t, second); l["admin"] != "pending" || l["second"] != "done" || l["third"] != "expired" {
		t.Fatalf("list: %v", l)
	}
	refusedWith(t, "the waiting admin's link", opRequest(f.h, "POST", resetBegin, jsonBody(map[string]string{"token": waiting}), nil, ""), 404, "setup_link_invalid")
	f.finish(t, "third", f.link(t, second, "third", "setup-link"))
	f.finish(t, "admin", link)
}

// With several admins, the list says whose session each one is. A customer's
// own list does not hold a name, and no list shows a customer's session to
// an admin.
func TestTheSessionListNamesTheAdmin(t *testing.T) {
	f := adminsFixture(t)
	second := f.add(t, "second")
	byKey, csrf := adminAgain(t, f.m, f.h)
	login := createLogin(t, f.h, byKey, csrf, "bakery", siteA)
	_, customer, _ := setUpCustomer(t, f.h, linkToken(t, login.SetupLink), f.clock.now)
	for name, tc := range map[string]struct {
		cookie *http.Cookie
		want   []string
	}{"admin": {f.admin.cookie, []string{"", "admin", "second"}}, "second": {second.cookie, []string{"", "admin", "second"}}, "customer": {customer, []string{""}}} {
		w := opRequest(f.h, "GET", "/api/v1/session/sessions", "", tc.cookie, "")
		if w.Code != 200 {
			t.Fatalf("%s: %d", name, w.Code)
		}
		var names []string
		for _, item := range decodeBody[Inventory](t, w.Body.Bytes()).Items {
			names = append(names, item.Username)
			if item.Current && item.Username != map[string]string{"admin": "admin", "second": "second"}[name] {
				t.Fatalf("%s: this browser is named %q", name, item.Username)
			}
		}
		slices.Sort(names)
		names = slices.Compact(names)
		if !slices.Equal(names, tc.want) {
			t.Fatalf("%s: %q, wanted %q", name, names, tc.want)
		}
	}
}

// ---- With a passkey -----------------------------------------------------------

func (f passkeyFixture) ceremony(t *testing.T) (string, passkeyOptions) {
	t.Helper()
	w := f.remote("POST", "/api/v1/session/passkey-login/begin", "{}", nil, "")
	if w.Code != 200 {
		t.Fatalf("begin: %d %s", w.Code, w.Body.String())
	}
	begun := decodeBody[struct {
		Ceremony string         `json:"ceremony"`
		Options  passkeyOptions `json:"options"`
	}](t, w.Body.Bytes())
	return begun.Ceremony, begun.Options
}

func (f passkeyFixture) proof(t *testing.T, k *softKey) string {
	t.Helper()
	ceremony, options := f.ceremony(t)
	return jsonBody(map[string]any{"ceremony": ceremony, "credential": k.get(options.RPID, options.Challenge, passkeyOrigin)})
}

func TestAnAdminConfirmsWithItsOwnPasskey(t *testing.T) {
	f := passkeyPanel(t)
	cookie, csrf := f.signInWithPassword(t, "admin", setupWords, f.secret)
	mine := newSoftKey(t)
	f.addPasskey(t, mine, cookie, csrf, setupWords, f.secret, "Laptop")
	post := func(username, action, body string) *httptest.ResponseRecorder {
		return f.remote("POST", adminPath(username, action), body, cookie, csrf)
	}

	body := f.proof(t, mine)
	w := post("second", "add", body)
	if w.Code != 200 {
		t.Fatalf("add with a passkey: %d %s", w.Code, w.Body.String())
	}
	refusedWith(t, "the same answer again", post("third", "add", body), 409, "passkey_expired")

	// A second admin with a passkey of its own, and a customer with one.
	token := linkToken(t, decodeBody[AdminSetupLink](t, w.Body.Bytes()).SetupLink)
	w = f.remote("POST", resetBegin, jsonBody(map[string]string{"token": token}), nil, "")
	secret := decodeBody[customerSetupSecret](t, w.Body.Bytes()).Secret
	w = f.remote("POST", resetFinish, jsonBody(map[string]string{"token": token, "password": newAdminWords, "totp_code": codeAt(t, secret, f.clock.now)}), nil, "")
	if w.Code != 200 {
		t.Fatalf("set the second admin up: %d %s", w.Code, w.Body.String())
	}
	theirs := newSoftKey(t)
	f.refill()
	secondCookie := w.Result().Cookies()[0]
	f.addPasskey(t, theirs, secondCookie, decodeBody[Session](t, w.Body.Bytes()).CSRFToken, newAdminWords, secret, "Phone")

	f.refill()
	stranger := newSoftKey(t)
	stranger.handle = mine.handle
	wrong := post("third", "add", f.proof(t, theirs))
	refusedWith(t, "another admin's passkey", wrong, 422, "invalid_credentials")
	for name, body := range map[string]string{
		"an unknown passkey": f.proof(t, stranger),
		"another page's": func() string {
			ceremony, options := f.ceremony(t)
			return jsonBody(map[string]any{"ceremony": ceremony, "credential": mine.get(options.RPID, options.Challenge, "https://evil.example")})
		}(),
		"an answer that is none": func() string {
			ceremony, _ := f.ceremony(t)
			return jsonBody(map[string]any{"ceremony": ceremony, "credential": map[string]string{"id": "x"}})
		}(),
	} {
		w := post("third", "add", body)
		refusedWith(t, name, w, 422, "invalid_credentials")
		if w.Body.String() != wrong.Body.String() {
			t.Fatalf("%s gets its own answer: %s", name, w.Body.String())
		}
	}
	refusedWith(t, "a made-up ceremony", post("third", "add", `{"ceremony":"nope","credential":{"id":"x"}}`), 400, "invalid_request")

	// Removing the second admin ends its passkey and its session.
	f.refill()
	if w := post("second", "remove", f.proof(t, mine)); w.Code != 200 {
		t.Fatalf("remove: %d %s", w.Code, w.Body.String())
	}
	if w := f.passkeySignIn(t, theirs, false); w.Code != 404 {
		t.Fatalf("a removed admin's passkey: %d %s", w.Code, w.Body.String())
	}
	if w := f.remote("GET", adminsPath, "", secondCookie, ""); w.Code != 401 {
		t.Fatalf("a removed admin's session: %d", w.Code)
	}

	// A copied passkey is refused and blocked, and every try is counted.
	f.refill()
	mine.count -= 2
	refusedWith(t, "a use count that went back", post("third", "add", f.proof(t, mine)), 422, "passkey_blocked")
	mine.count += 10
	refusedWith(t, "the blocked passkey", post("third", "add", f.proof(t, mine)), 422, "passkey_blocked")
	f.refill()
	for i := 0; i < 5; i++ {
		post("third", "add", f.proof(t, theirs))
	}
	refusedWith(t, "the sixth try", post("third", "add", f.proof(t, mine)), 429, "rate_limited")

	// Where passkeys do not work, the panel says so.
	r := opRequest(f.local, "POST", adminPath("third", "add"), `{"ceremony":"`+strings.Repeat("A", 43)+`","credential":{"id":"x"}}`, cookie, csrf)
	refusedWith(t, "a passkey on the server's own address", r, 409, "passkeys_unavailable")
	if l := decodeBody[AdminLoginList](t, f.remote("GET", adminsPath, "", cookie, "").Body.Bytes()); len(l.Items) != 1 {
		t.Fatalf("a refused change was made: %+v", l)
	}
}
