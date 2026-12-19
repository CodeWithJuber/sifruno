package operator

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const signInFinish = "/api/v1/session/sign-in-link/finish"

// readyLogin makes a customer login for the websites and finishes its
// setup, so it can be signed in as.
func readyLogin(t *testing.T, h http.Handler, clock *customerClock, cookie *http.Cookie, csrf, username string, websites ...string) string {
	t.Helper()
	secret, _, _ := setUpCustomer(t, h, linkToken(t, createLogin(t, h, cookie, csrf, username, websites...).SetupLink), clock.now)
	return secret
}

// mintSignInToken mints a link for the website and returns its secret.
func mintSignInToken(t *testing.T, m *Manager, site string) string {
	t.Helper()
	link, err := m.MintSignInLink(site, "")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	prefix, token, found := strings.Cut(link.URL, "#")
	if !found || prefix != "https://panel.example.test/sign-in" || !validToken(token) {
		t.Fatalf("not a sign-in link: %d characters", len(link.URL))
	}
	return token
}

func finishSignIn(h http.Handler, token string) *httptest.ResponseRecorder {
	return opRequest(h, "POST", signInFinish, jsonBody(map[string]string{"token": token}), nil, "")
}

func signInPanel(t *testing.T) (*Manager, http.Handler, *customerClock, *http.Cookie, string) {
	t.Helper()
	m, h, clock, cookie, csrf := customerFixture(t)
	m.SetPublicAddress("https://panel.example.test")
	return m, h, clock, cookie, csrf
}

// refillRemoteBuckets gives every username its tries back over the network,
// where refillLoginBuckets does it on the server.
func refillRemoteBuckets(m *Manager) {
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	for i := range m.remoteBuckets {
		m.remoteBuckets[i] = newAccountLimiter()
	}
}

func requireInvalid(t *testing.T, w *httptest.ResponseRecorder, what string) {
	t.Helper()
	if w.Code != 404 || problemCode(t, w.Body.Bytes()) != "sign_in_link_invalid" || len(w.Result().Cookies()) != 0 {
		t.Fatalf("%s: %d %s", what, w.Code, w.Body.String())
	}
}

func TestSignInLinkSignsTheCustomerInOnce(t *testing.T) {
	m, h, clock, adminCookie, csrf := signInPanel(t)
	readyLogin(t, h, clock, adminCookie, csrf, "alice", siteA)
	link, err := m.MintSignInLink(siteA, "")
	if err != nil || !link.ExpiresAt.Equal(clock.now.UTC().Add(time.Minute)) {
		t.Fatalf("mint: %v %v", err, link.ExpiresAt)
	}
	_, token, _ := strings.Cut(link.URL, "#")
	w := finishSignIn(h, token)
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatalf("finish: %d %s", w.Code, w.Body.String())
	}
	if s := decodeBody[Session](t, w.Body.Bytes()); s.Role != "customer" || s.Username != "alice" || s.ViewAs != "" {
		t.Fatalf("session: %+v", s)
	}
	cookie := w.Result().Cookies()[0]
	if cookie.MaxAge != 0 {
		t.Fatalf("the session is kept signed in: Max-Age %d", cookie.MaxAge)
	}
	p, restricted, ok := scopeOf(m, cookie)
	if !restricted || !ok || p.Customer != "alice" || !p.Owns(siteA) || p.Owns(siteB) {
		t.Fatalf("principal: %+v %v %v", p, restricted, ok)
	}
	requireInvalid(t, finishSignIn(h, token), "second use")
}

func TestSignInLinkExpiresAfterSixtySeconds(t *testing.T) {
	m, h, clock, adminCookie, csrf := signInPanel(t)
	readyLogin(t, h, clock, adminCookie, csrf, "alice", siteA)
	late, justInTime := mintSignInToken(t, m, siteA), mintSignInToken(t, m, siteA)
	clock.now = clock.now.Add(59 * time.Second)
	if w := finishSignIn(h, justInTime); w.Code != 200 {
		t.Fatalf("after 59 seconds: %d", w.Code)
	}
	clock.now = clock.now.Add(time.Second)
	requireInvalid(t, finishSignIn(h, late), "after 60 seconds")
}

func TestWrongSignInLinksAreRefusedAndCounted(t *testing.T) {
	m, h, clock, adminCookie, csrf := signInPanel(t)
	readyLogin(t, h, clock, adminCookie, csrf, "alice", siteA)
	good := mintSignInToken(t, m, siteA)
	for _, wrong := range []string{"", "short", strings.Repeat("B", 43), good + "x"} {
		w := finishSignIn(h, wrong)
		if w.Code != 404 && w.Code != 429 || w.Code == 404 && problemCode(t, w.Body.Bytes()) != "sign_in_link_invalid" {
			t.Fatalf("wrong link %q: %d", wrong, w.Code)
		}
	}
	wrong := strings.Repeat("B", 43)
	for i := 0; i < 20; i++ {
		finishSignIn(h, wrong)
	}
	if w := finishSignIn(h, wrong); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("after many wrong links: %d", w.Code)
	}
	// A real link still works while the limit is used up, as a setup link does.
	if w := finishSignIn(h, good); w.Code != 200 {
		t.Fatalf("real link while limited: %d", w.Code)
	}
	// The sign-in limit is its own: setup links are not held up by it.
	if w := opRequest(h, "POST", "/api/v1/session/customer-setup/begin", jsonBody(map[string]string{"token": wrong}), nil, ""); w.Code != 404 {
		t.Fatalf("setup link after sign-in links were limited: %d", w.Code)
	}
}

func TestSignInLinkRefusesAForeignOriginAndATokenHeader(t *testing.T) {
	m, h, clock, adminCookie, csrf := signInPanel(t)
	readyLogin(t, h, clock, adminCookie, csrf, "alice", siteA)
	token := mintSignInToken(t, m, siteA)
	for name, mutate := range map[string]func(*http.Request){
		"foreign Origin": func(r *http.Request) { r.Header.Set("Origin", "http://evil.test") },
		"with a token":   func(r *http.Request) { r.Header.Set("Authorization", "Bearer x") },
	} {
		r := httptest.NewRequest("POST", "http://127.0.0.1:8080"+signInFinish, strings.NewReader(jsonBody(map[string]string{"token": token})))
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Origin", "http://127.0.0.1:8080")
		r.Header.Set("Content-Type", "application/json")
		mutate(r)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("%s: %d", name, w.Code)
		}
	}
	if w := finishSignIn(h, token); w.Code != 200 {
		t.Fatalf("the refused requests used the link up: %d", w.Code)
	}
}

func TestSignInLinkIsRefusedWhenTheLoginChangesAfterTheMint(t *testing.T) {
	post := func(h http.Handler, path, body string, cookie *http.Cookie, csrf string) {
		t.Helper()
		if w := opRequest(h, "POST", path, body, cookie, csrf); w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	for name, change := range map[string]func(h http.Handler, cookie *http.Cookie, csrf string){
		"login turned off": func(h http.Handler, cookie *http.Cookie, csrf string) {
			post(h, "/api/v1/session/customers/alice/state", `{"disabled":true}`, cookie, csrf)
		},
		"website taken off the login": func(h http.Handler, cookie *http.Cookie, csrf string) {
			post(h, "/api/v1/session/customers/alice/websites", jsonBody(map[string][]string{"websites": {siteB}}), cookie, csrf)
		},
		"login reset to a new setup link": func(h http.Handler, cookie *http.Cookie, csrf string) {
			post(h, "/api/v1/session/customers/alice/setup-link", `{}`, cookie, csrf)
		},
		"login removed": func(h http.Handler, cookie *http.Cookie, csrf string) {
			post(h, "/api/v1/session/customers/alice/delete", `{}`, cookie, csrf)
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, h, clock, adminCookie, csrf := signInPanel(t)
			readyLogin(t, h, clock, adminCookie, csrf, "alice", siteA)
			token := mintSignInToken(t, m, siteA)
			change(h, adminCookie, csrf)
			requireInvalid(t, finishSignIn(h, token), name)
		})
	}
}

func TestMintNeedsExactlyOneReadyCustomerLogin(t *testing.T) {
	m, h, clock, adminCookie, csrf := signInPanel(t)
	if _, err := m.MintSignInLink(siteA, ""); !errors.Is(err, ErrNoCustomerLogin) {
		t.Fatalf("no customer: %v", err)
	}
	// A login that has not finished setup cannot be signed in as.
	createLogin(t, h, adminCookie, csrf, "pending", siteA)
	if _, err := m.MintSignInLink(siteA, ""); !errors.Is(err, ErrNoCustomerLogin) {
		t.Fatalf("login without setup: %v", err)
	}
	readyLogin(t, h, clock, adminCookie, csrf, "alice", siteA)
	if _, err := m.MintSignInLink(siteB, ""); !errors.Is(err, ErrNoCustomerLogin) {
		t.Fatalf("another website: %v", err)
	}
	// The pending login is not counted: alice is the one.
	if _, err := m.MintSignInLink(siteA, ""); err != nil {
		t.Fatalf("one ready login: %v", err)
	}
	readyLogin(t, h, clock, adminCookie, csrf, "bob", siteA)
	if _, err := m.MintSignInLink(siteA, ""); !errors.Is(err, ErrSeveralCustomerLogins) {
		t.Fatalf("two ready logins: %v", err)
	}
	// Turning one off leaves one.
	if w := opRequest(h, "POST", "/api/v1/session/customers/bob/state", `{"disabled":true}`, adminCookie, csrf); w.Code != 200 {
		t.Fatalf("turn off: %d", w.Code)
	}
	link, err := m.MintSignInLink(siteA, "")
	if err != nil {
		t.Fatalf("one ready, one off: %v", err)
	}
	_, token, _ := strings.Cut(link.URL, "#")
	if w := finishSignIn(h, token); w.Code != 200 || decodeBody[Session](t, w.Body.Bytes()).Username != "alice" {
		t.Fatalf("signed in as the wrong login: %d %s", w.Code, w.Body.String())
	}
}

func TestMintNeedsAPublicAddress(t *testing.T) {
	m, h, clock, adminCookie, csrf := customerFixture(t)
	readyLogin(t, h, clock, adminCookie, csrf, "alice", siteA)
	if _, err := m.MintSignInLink(siteA, ""); !errors.Is(err, ErrNoPublicAddress) {
		t.Fatalf("no public address: %v", err)
	}
}

func TestSignInLinksAreBounded(t *testing.T) {
	m, h, clock, adminCookie, csrf := signInPanel(t)
	readyLogin(t, h, clock, adminCookie, csrf, "alice", siteA)
	oldest := mintSignInToken(t, m, siteA)
	var newest string
	for i := 0; i < maxSignInLinks; i++ {
		newest = mintSignInToken(t, m, siteA)
	}
	requireInvalid(t, finishSignIn(h, oldest), "the oldest link, past the bound")
	if w := finishSignIn(h, newest); w.Code != 200 {
		t.Fatalf("newest link: %d", w.Code)
	}
	m.signInMu.Lock()
	held := len(m.signInLinks)
	m.signInMu.Unlock()
	if held > maxSignInLinks {
		t.Fatalf("%d links held", held)
	}
}

// A session made from a link is a customer's own session, and a link is no
// more than a sign-in: whoever opens one still needs the current password
// and a code from the authenticator app to change the password, the app or a
// passkey, so a link cannot be used to take the login over.
func TestSignInLinkSessionCannotChangeCredentialsWithoutPasswordAndCode(t *testing.T) {
	m, h, clock, adminCookie, csrf := signInPanel(t)
	m.SetPasskeySites([]string{passkeyOrigin}, func() bool { return true })
	secret := readyLogin(t, h, clock, adminCookie, csrf, "alice", siteA)
	remote := Remote(h, []string{"panel.example.com"})
	w := remoteAt(remote, passkeyHost, "POST", signInFinish, jsonBody(map[string]string{"token": mintSignInToken(t, m, siteA)}), nil, "")
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatalf("finish: %d %s", w.Code, w.Body.String())
	}
	cookie, sessionCSRF := w.Result().Cookies()[0], decodeBody[Session](t, w.Body.Bytes()).CSRFToken
	send := func(path string, body map[string]string) *httptest.ResponseRecorder {
		return remoteAt(remote, passkeyHost, "POST", path, jsonBody(body), cookie, sessionCSRF)
	}
	clock.now = clock.now.Add(30 * time.Second)
	code := codeAt(t, secret, clock.now)
	changes := map[string]map[string]string{
		"/api/v1/session/password":            {"new_password": "another password two"},
		"/api/v1/session/authenticator/begin": {},
		"/api/v1/session/passkeys/begin":      {},
	}
	for path, extra := range changes {
		for name, body := range map[string]map[string]string{
			"nothing sent":           {},
			"code only":              {"totp_code": code},
			"wrong password, a code": {"current_password": "not the password", "totp_code": code},
			"password only":          {"current_password": customerPassword},
			"password, wrong code":   {"current_password": customerPassword, "totp_code": "000000"},
		} {
			for k, v := range extra {
				body[k] = v
			}
			// Every try gets its real answer, not the limit on wrong passwords.
			refillRemoteBuckets(m)
			if r := send(path, body); r.Code != 422 || problemCode(t, r.Body.Bytes()) != "invalid_credentials" {
				t.Fatalf("%s, %s: %d %s", path, name, r.Code, r.Body.String())
			}
		}
	}
	// The password did not change: the old one still signs in.
	clock.now = clock.now.Add(30 * time.Second)
	refillLoginBuckets(m)
	if r := customerSignIn(h, "alice", customerPassword, codeAt(t, secret, clock.now)); r.Code != 200 {
		t.Fatalf("old password after the refused changes: %d %s", r.Code, r.Body.String())
	}
	// With both, the same session may change it, as any customer session may.
	clock.now = clock.now.Add(30 * time.Second)
	body := map[string]string{"current_password": customerPassword, "totp_code": codeAt(t, secret, clock.now), "new_password": "another password two"}
	if r := send("/api/v1/session/password", body); r.Code != 200 {
		t.Fatalf("change with the password and a code: %d %s", r.Code, r.Body.String())
	}
}

// A link is one use even when many requests carry it at the same moment:
// exactly one gets the session, the rest the generic refusal.
func TestConcurrentUseOfOneSignInLinkSignsInOnce(t *testing.T) {
	m, h, clock, adminCookie, csrf := signInPanel(t)
	readyLogin(t, h, clock, adminCookie, csrf, "alice", siteA)
	token := mintSignInToken(t, m, siteA)
	const callers = 16
	answers := make([]*httptest.ResponseRecorder, callers)
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	ready.Add(callers)
	done.Add(callers)
	for i := range answers {
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			answers[i] = finishSignIn(h, token)
		}()
	}
	ready.Wait()
	close(start)
	done.Wait()
	signedIn := 0
	for _, w := range answers {
		if w.Code == 200 && len(w.Result().Cookies()) == 1 {
			signedIn++
			continue
		}
		requireInvalid(t, w, "a concurrent use")
	}
	if signedIn != 1 {
		t.Fatalf("%d of %d requests got a session, want exactly 1", signedIn, callers)
	}
}
