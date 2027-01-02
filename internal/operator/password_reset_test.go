package operator

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

const (
	resetRoute  = "/api/v1/session/password-reset"
	newPassword = "another password two"
)

// postbox stands in for the emails: what was sent, and why nothing was.
type postbox struct {
	mu      sync.Mutex
	off     bool
	links   []PasswordReset
	changed []PasswordReset
	skipped []string
	hold    chan struct{}
}

func (p *postbox) Available() bool { p.mu.Lock(); defer p.mu.Unlock(); return !p.off }
func (p *postbox) SendLink(r PasswordReset) {
	if p.hold != nil {
		<-p.hold
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.links = append(p.links, r)
}
func (p *postbox) SendChanged(r PasswordReset) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.changed = append(p.changed, r)
}
func (p *postbox) Skipped(username, why string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.skipped = append(p.skipped, username+": "+why)
}

type forgotRig struct {
	m           *Manager
	h           http.Handler
	clock       *customerClock
	admin       *http.Cookie
	csrf        string
	post        *postbox
	alice       string // alice's authenticator secret
	aliceCookie *http.Cookie
}

// forgotFixture has one customer, alice, who is set up and has an address.
func forgotFixture(t *testing.T) *forgotRig {
	t.Helper()
	m, h, clock, admin, csrf := customerFixture(t)
	m.SetPublicAddress("https://panel.example.test")
	f := &forgotRig{m: m, h: h, clock: clock, admin: admin, csrf: csrf, post: &postbox{}}
	m.SetPasswordResetMail(f.post)
	f.alice, f.aliceCookie, _ = setUpCustomer(t, h, linkToken(t, createLogin(t, h, admin, csrf, "alice", siteA).SetupLink), clock.now)
	f.address(t, "alice", "alice@bakery.example.com")
	return f
}

func (f *forgotRig) address(t *testing.T, username, email string) {
	t.Helper()
	if w := opRequest(f.h, "POST", "/api/v1/session/customers/"+username+"/profile", jsonBody(map[string]string{"name": "Alice Baker", "email": email}), f.admin, f.csrf); w.Code != 200 {
		t.Fatalf("address: %d %s", w.Code, w.Body)
	}
}

// refill gives back the tries, which run on real time.
func (f *forgotRig) refill() {
	refillLoginBuckets(f.m)
	f.m.resetLimiter = rate.NewLimiter(rate.Every(3*time.Second), 20)
}

// idle waits until every request was handled.
func (f *forgotRig) idle() {
	for range resetWorkers {
		f.m.resetSlots <- struct{}{}
	}
	for range resetWorkers {
		<-f.m.resetSlots
	}
}

func (f *forgotRig) ask(username string) *httptest.ResponseRecorder {
	w := opRequest(f.h, "POST", resetRoute+"/request", jsonBody(map[string]string{"username": username}), nil, "")
	f.idle()
	return w
}

// link asks for a link and returns its secret.
func (f *forgotRig) link(t *testing.T, username string) string {
	t.Helper()
	before := len(f.post.links)
	if w := f.ask(username); w.Code != 200 {
		t.Fatalf("ask: %d %s", w.Code, w.Body)
	}
	if len(f.post.links) != before+1 {
		t.Fatalf("%d links, not %d; %v", len(f.post.links), before+1, f.post.skipped)
	}
	prefix, token, _ := strings.Cut(f.post.links[before].URL, "#")
	if prefix != "https://panel.example.test/new-password" || !validToken(token) {
		t.Fatalf("not a link for a new password: %q", prefix)
	}
	return token
}

func (f *forgotRig) open(token string) *httptest.ResponseRecorder {
	return opRequest(f.h, "POST", resetRoute+"/open", jsonBody(map[string]string{"token": token}), nil, "")
}

func (f *forgotRig) finish(token, password, code string) *httptest.ResponseRecorder {
	return opRequest(f.h, "POST", resetRoute+"/finish", jsonBody(map[string]string{"token": token, "password": password, "totp_code": code}), nil, "")
}

func (f *forgotRig) code(t *testing.T) string {
	t.Helper()
	f.clock.now = f.clock.now.Add(time.Minute)
	return codeAt(t, f.alice, f.clock.now)
}

func requireReset(t *testing.T, w *httptest.ResponseRecorder, status int, code, what string) {
	t.Helper()
	if w.Code != status || problemCode(t, w.Body.Bytes()) != code || len(w.Result().Cookies()) != 0 {
		t.Fatalf("%s: %d %s", what, w.Code, w.Body)
	}
}

func TestACustomerChoosesANewPasswordFromTheEmailedLink(t *testing.T) {
	f := forgotFixture(t)
	if w := opRequest(f.h, "GET", resetRoute, "", nil, ""); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"available":true}` {
		t.Fatalf("status: %d %s", w.Code, w.Body)
	}
	token := f.link(t, "alice")
	sent := f.post.links[0]
	if sent.Username != "alice" || sent.Name != "Alice Baker" || sent.Email != "alice@bakery.example.com" || !sent.ExpiresAt.Equal(f.clock.now.UTC().Add(time.Hour)) {
		t.Fatalf("sent: %+v", sent)
	}
	w := f.open(token)
	if got := decodeBody[passwordResetLink](t, w.Body.Bytes()); w.Code != 200 || got.Username != "alice" || !got.ExpiresAt.Equal(sent.ExpiresAt) {
		t.Fatalf("open: %d %+v", w.Code, got)
	}
	// Nothing changed so far.
	if _, live, _ := scopeOf(f.m, f.aliceCookie); !live {
		t.Fatal("asking and opening signed the customer out")
	}
	requireReset(t, f.finish(token, "short", f.code(t)), 422, "invalid_password", "a short password")
	code := f.code(t)
	w = f.finish(token, newPassword, code)
	if s := decodeBody[Session](t, w.Body.Bytes()); w.Code != 200 || s.Username != "alice" || s.Role != "customer" || s.KeptSignedIn || len(w.Result().Cookies()) != 1 {
		t.Fatalf("finish: %d %s", w.Code, w.Body)
	}
	if _, live, _ := scopeOf(f.m, f.aliceCookie); live {
		t.Fatal("the session from before is still live")
	}
	if _, live, _ := scopeOf(f.m, w.Result().Cookies()[0]); !live {
		t.Fatal("the new session is not live")
	}
	requireReset(t, f.open(token), 404, "reset_link_invalid", "the link a second time")
	f.refill()
	if w := customerSignIn(f.h, "alice", newPassword, code); w.Code != 401 {
		t.Fatalf("the code of the reset a second time: %d", w.Code)
	}
	if w := customerSignIn(f.h, "alice", customerPassword, f.code(t)); w.Code != 401 {
		t.Fatalf("the old password: %d", w.Code)
	}
	if w := customerSignIn(f.h, "alice", newPassword, f.code(t)); w.Code != 200 {
		t.Fatalf("the new password with the same app: %d %s", w.Code, w.Body)
	}
	for range 100 {
		f.post.mu.Lock()
		n := len(f.post.changed)
		f.post.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.post.mu.Lock()
	defer f.post.mu.Unlock()
	if len(f.post.changed) != 1 || f.post.changed[0].URL != "https://panel.example.test" || f.post.changed[0].Email != "alice@bakery.example.com" {
		t.Fatalf("told: %+v", f.post.changed)
	}
}

// Whoever reads the email alone does not get in.
func TestTheLinkAloneChangesNothing(t *testing.T) {
	f := forgotFixture(t)
	token := f.link(t, "alice")
	for i := range maxResetCodes {
		f.refill()
		w := f.finish(token, newPassword, "000000")
		if i < maxResetCodes-1 {
			requireReset(t, w, 422, "invalid_code", "a wrong code")
		} else {
			requireReset(t, w, 404, "reset_link_invalid", "the last wrong code")
		}
	}
	f.refill()
	requireReset(t, f.finish(token, newPassword, f.code(t)), 404, "reset_link_invalid", "the right code after that")
	if w := customerSignIn(f.h, "alice", customerPassword, f.code(t)); w.Code != 200 {
		t.Fatalf("the password changed: %d", w.Code)
	}
	if _, live, _ := scopeOf(f.m, f.aliceCookie); !live {
		t.Fatal("the customer was signed out")
	}
	// Tries share the login's sign-in limit.
	f.refill()
	token = f.link(t, "alice")
	for range 5 {
		customerSignIn(f.h, "alice", "wrong password here", "000000")
	}
	requireReset(t, f.finish(token, newPassword, f.code(t)), 429, "rate_limited", "past the sign-in limit")
}

// Every username gets the same answer; only a customer's own login that can
// sign in and has an address gets a link.
func TestWhoIsSentALink(t *testing.T) {
	f := forgotFixture(t)
	readyLogin(t, f.h, f.clock, f.admin, f.csrf, "noaddress", siteA)
	createLogin(t, f.h, f.admin, f.csrf, "waiting", siteA)
	f.address(t, "waiting", "waiting@bakery.example.com")
	readyLogin(t, f.h, f.clock, f.admin, f.csrf, "switched-off", siteA)
	f.address(t, "switched-off", "off@bakery.example.com")
	if w := opRequest(f.h, "POST", "/api/v1/session/customers/switched-off/state", `{"disabled":true}`, f.admin, f.csrf); w.Code != 200 {
		t.Fatalf("turn off: %d %s", w.Code, w.Body)
	}
	// A person alice added and a customer of a reseller, as the file holds them.
	f.m.adminMu.Lock()
	next := f.m.customers.Load().clone()
	i, _ := next.find("alice")
	person, under := next.Customers[i], next.Customers[i]
	person.Username, person.Of, person.Websites = "alice.sam", "alice", []string{}
	under.Username, under.Under = "client", "reseller"
	next.Customers = append(next.Customers, person, under)
	f.m.customers.Store(&next)
	f.m.adminMu.Unlock()

	for _, username := range []string{"nobody", "", "Alice", "alice ", strings.Repeat("a", 500), "noaddress", "waiting", "switched-off", "alice.sam", "client"} {
		f.refill()
		w := f.ask(username)
		if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"accepted":true}` {
			t.Fatalf("%q: %d %s", username, w.Code, w.Body)
		}
	}
	if len(f.post.links) != 0 || len(f.post.skipped) != 1 || !strings.HasPrefix(f.post.skipped[0], "noaddress: ") {
		t.Fatalf("sent %+v, skipped %v", f.post.links, f.post.skipped)
	}
	if w := f.ask("alice"); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"accepted":true}` || len(f.post.links) != 1 {
		t.Fatalf("alice: %d %s", w.Code, w.Body)
	}
}

// The answer does not wait for the mail server, which only a login that
// exists would make it do.
func TestTheAnswerDoesNotWaitForTheEmail(t *testing.T) {
	f := forgotFixture(t)
	f.post.hold = make(chan struct{})
	body := jsonBody(map[string]string{"username": "alice"})
	if w := opRequest(f.h, "POST", resetRoute+"/request", body, nil, ""); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	close(f.post.hold)
	f.idle()
	if len(f.post.links) != 1 {
		t.Fatalf("%+v", f.post.links)
	}
}

func TestALinkEndsWithTheHourThePasswordAndTheLogin(t *testing.T) {
	change := func(t *testing.T, f *forgotRig, path, body string) {
		t.Helper()
		if w := opRequest(f.h, "POST", "/api/v1/session/customers/alice/"+path, body, f.admin, f.csrf); w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	for name, end := range map[string]func(*testing.T, *forgotRig){
		"an hour": func(_ *testing.T, f *forgotRig) { f.clock.now = f.clock.now.Add(time.Hour) },
		"another link was used": func(t *testing.T, f *forgotRig) {
			if w := f.finish(f.link(t, "alice"), newPassword, f.code(t)); w.Code != 200 {
				t.Fatalf("finish: %d %s", w.Code, w.Body)
			}
		},
		"a new setup link": func(t *testing.T, f *forgotRig) { change(t, f, "setup-link", `{}`) },
		"turned off":       func(t *testing.T, f *forgotRig) { change(t, f, "state", `{"disabled":true}`) },
		"removed":          func(t *testing.T, f *forgotRig) { change(t, f, "delete", `{}`) },
		"a changed password": func(t *testing.T, f *forgotRig) {
			w := customerSignIn(f.h, "alice", customerPassword, f.code(t))
			cookie, s := w.Result().Cookies()[0], decodeBody[Session](t, w.Body.Bytes())
			if w := opRequest(f.h, "POST", "/api/v1/session/password", jsonBody(map[string]string{"current_password": customerPassword, "totp_code": f.code(t), "new_password": "a third password"}), cookie, s.CSRFToken); w.Code != 200 {
				t.Fatalf("change: %d %s", w.Code, w.Body)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := forgotFixture(t)
			token := f.link(t, "alice")
			end(t, f)
			f.refill()
			requireReset(t, f.open(token), 404, "reset_link_invalid", "open")
			requireReset(t, f.finish(token, newPassword, f.code(t)), 404, "reset_link_invalid", "finish")
		})
	}
}

// Anyone who knows a username can ask for links: its mailbox and the host's
// email account are protected.
func TestHowManyLinksGoOut(t *testing.T) {
	f := forgotFixture(t)
	for range resetsPerLogin {
		f.link(t, "alice")
	}
	first := strings.Split(f.post.links[0].URL, "#")[1]
	if w := f.ask("alice"); w.Code != 200 || len(f.post.links) != resetsPerLogin || len(f.post.skipped) != 1 {
		t.Fatalf("one more: %d, %d links", w.Code, len(f.post.links))
	}
	// The earlier links still work, and one more comes as they run out: who
	// asks for a stranger does not shut it out.
	if w := f.open(first); w.Code != 200 {
		t.Fatalf("the first link: %d %s", w.Code, w.Body)
	}
	f.clock.now = f.clock.now.Add(resetEvery)
	f.link(t, "alice")
	if w := f.ask("alice"); w.Code != 200 || len(f.post.links) != resetsPerLogin+1 {
		t.Fatalf("one more: %d links", len(f.post.links))
	}
	f.clock.now = f.clock.now.Add(24 * time.Hour)
	f.m.resetsSent = rate.NewLimiter(rate.Every(time.Minute), 1)
	f.link(t, "alice")
	if f.ask("alice"); len(f.post.links) != resetsPerLogin+2 {
		t.Fatalf("past the limit for all: %d links", len(f.post.links))
	}
}

// A link that the limit for all stops is not counted against its login.
func TestTheLimitForAllTakesNoLinkFromALogin(t *testing.T) {
	f := forgotFixture(t)
	f.m.resetsSent = rate.NewLimiter(rate.Every(time.Minute), 1)
	f.m.resetsSent.AllowN(f.clock.now, 1)
	for range resetsPerLogin + 1 {
		f.ask("alice")
	}
	if len(f.post.links) != 0 {
		t.Fatalf("%d links past the limit", len(f.post.links))
	}
	for range resetsPerLogin {
		f.clock.now = f.clock.now.Add(time.Minute)
		f.link(t, "alice")
	}
}

// The password is saved before the session starts: an answer that nothing was
// saved would be wrong.
func TestANewPasswordWithoutARoomForItsSession(t *testing.T) {
	f := forgotFixture(t)
	token := f.link(t, "alice")
	f.m.mu.Lock()
	for i := range maxCustomerSessions {
		f.m.active[fmt.Sprint("other", i)] = activeSession{expires: f.clock.now.Add(time.Hour), created: f.clock.now, username: fmt.Sprint("other", i), customer: true}
	}
	f.m.mu.Unlock()
	w := f.finish(token, newPassword, f.code(t))
	requireReset(t, w, 409, "password_changed", "finish")
	if len(w.Result().Cookies()) != 0 {
		t.Fatal("a cookie without a session")
	}
	f.m.mu.Lock()
	clear(f.m.active)
	f.m.mu.Unlock()
	f.clock.now = f.clock.now.Add(time.Minute)
	if w := opRequest(f.h, "POST", "/api/v1/session/login", jsonBody(map[string]string{"username": "alice", "password": newPassword, "totp_code": f.code(t)}), nil, ""); w.Code != 200 {
		t.Fatalf("the new password: %d %s", w.Code, w.Body)
	}
}

func TestAskingIsLimitedForEachAddress(t *testing.T) {
	f := forgotFixture(t)
	from := func(addr, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Host, r.RemoteAddr = "127.0.0.1:8080", addr
		r.Header.Set("Origin", "http://127.0.0.1:8080")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), remoteKey{}, true)))
		return w
	}
	token := f.link(t, "alice")
	tries, refused := 0, 0
	for range 10 {
		w := from("203.0.113.7:4000", resetRoute+"/request", `{"username":"nobody"}`)
		switch w.Code {
		case 200:
			tries++
		case 429:
			refused++
			if w.Header().Get("Retry-After") == "" {
				t.Fatal("no Retry-After")
			}
		}
	}
	if tries != 5 || refused != 5 {
		t.Fatalf("%d tries, %d refused", tries, refused)
	}
	if w := from("203.0.113.7:4001", resetRoute+"/open", jsonBody(map[string]string{"token": strings.Repeat("A", 43)})); w.Code != 429 {
		t.Fatalf("a wrong link shares the limit: %d", w.Code)
	}
	if w := from("203.0.113.7:4001", resetRoute+"/open", jsonBody(map[string]string{"token": token})); w.Code != 200 {
		t.Fatalf("a link that works is refused for the limit: %d", w.Code)
	}
	if w := from("203.0.113.8:4000", resetRoute+"/request", `{"username":"nobody"}`); w.Code != 200 {
		t.Fatalf("another address: %d", w.Code)
	}
}

func TestWithoutTheSwitchOrAnAddressNoLinkIsMade(t *testing.T) {
	for name, off := range map[string]func(*forgotRig){
		"turned off":       func(f *forgotRig) { f.post.off = true },
		"no panel address": func(f *forgotRig) { f.m.SetPublicAddress("") },
		"no email set up":  func(f *forgotRig) { f.m.SetPasswordResetMail(nil) },
	} {
		t.Run(name, func(t *testing.T) {
			f := forgotFixture(t)
			token := f.link(t, "alice")
			off(f)
			if w := opRequest(f.h, "GET", resetRoute, "", nil, ""); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"available":false}` {
				t.Fatalf("status: %d %s", w.Code, w.Body)
			}
			requireReset(t, f.ask("alice"), 409, "password_reset_off", "ask")
			if len(f.post.links) != 1 {
				t.Fatal("a link was sent")
			}
			// Nor does one sent before work.
			requireReset(t, f.open(token), 409, "password_reset_off", "open")
			requireReset(t, f.finish(token, newPassword, f.code(t)), 409, "password_reset_off", "finish")
		})
	}
}

func TestPasswordResetNeedsThePanelsOwnOrigin(t *testing.T) {
	f := forgotFixture(t)
	for _, step := range []string{"request", "open", "finish"} {
		r := httptest.NewRequest("POST", resetRoute+"/"+step, strings.NewReader(`{"username":"alice"}`))
		r.Host, r.RemoteAddr = "127.0.0.1:8080", "127.0.0.1:4000"
		r.Header.Set("Origin", "https://elsewhere.example")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, r)
		requireReset(t, w, 403, "origin_not_allowed", step)
	}
	f.idle()
	if len(f.post.links) != 0 {
		t.Fatal("a link was sent")
	}
}
