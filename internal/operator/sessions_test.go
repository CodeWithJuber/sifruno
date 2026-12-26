package operator

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const inventoryPath = "/api/v1/session/sessions"

func inventoryFor(t *testing.T, h http.Handler, c *http.Cookie) Inventory {
	t.Helper()
	w := opRequest(h, "GET", inventoryPath, "", c, "")
	if w.Code != 200 {
		t.Fatalf("inventory status %d", w.Code)
	}
	var v Inventory
	if json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatal("inventory JSON")
	}
	return v
}
func currentID(t *testing.T, h http.Handler, c *http.Cookie) string {
	t.Helper()
	v := inventoryFor(t, h, c)
	for _, s := range v.Items {
		if s.Current {
			return s.ID
		}
	}
	t.Fatal("current session absent")
	return ""
}
func revokePath(id string) string { return inventoryPath + "/" + id + "/revoke" }
func TestManagementInventoryRevokeReplayAndCurrentProtection(t *testing.T) {
	m, h, key := fixture(t)
	a, as := signIn(t, h, key, nil)
	b, _ := signIn(t, h, key, nil)
	c, _ := signIn(t, h, key, nil)
	v := inventoryFor(t, h, a)
	if len(v.Items) != 3 || v.Capacity != maxSessions || v.IdleSeconds != 1800 || v.KeptIdleSeconds != 86400 {
		t.Fatal("inventory bounds")
	}
	seen := map[string]bool{}
	current := 0
	for i, s := range v.Items {
		if !validManagementID(s.ID) || seen[s.ID] || s.CreatedAt.IsZero() || s.ExpiresAt.Sub(s.CreatedAt) != sessionMax || s.KeptSignedIn {
			t.Fatal("inventory metadata")
		}
		seen[s.ID] = true
		if s.Current {
			current++
		}
		if i > 0 && (v.Items[i-1].CreatedAt.Before(s.CreatedAt) || v.Items[i-1].CreatedAt.Equal(s.CreatedAt) && v.Items[i-1].ID > s.ID) {
			t.Fatal("inventory unsorted")
		}
	}
	if current != 1 {
		t.Fatal("current marker")
	}
	body := opRequest(h, "GET", inventoryPath, "", a, "").Body.String()
	m.mu.Lock()
	for rawID, s := range m.active {
		if strings.Contains(body, rawID) || strings.Contains(body, fmt.Sprintf("%x", s.csrf)) {
			m.mu.Unlock()
			t.Fatal("sensitive metadata exposed")
		}
	}
	m.mu.Unlock()
	for _, secret := range []string{key, a.Value, as.CSRFToken} {
		if strings.Contains(body, secret) {
			t.Fatal("credential in inventory")
		}
	}
	own := currentID(t, h, a)
	target := currentID(t, h, b)
	if w := opRequest(h, "POST", revokePath(own), "{}", a, as.CSRFToken); w.Code != 409 {
		t.Fatal("current revoke allowed")
	}
	if w := opRequest(h, "POST", revokePath(target), "{}", a, as.CSRFToken); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"revoked_count":1}` {
		t.Fatal("target revoke failed")
	}
	if got := sessionState(h, b); got != signedOut {
		t.Fatal("revoked cookie replay")
	}
	if w := opRequest(h, "POST", revokePath(target), "{}", a, as.CSRFToken); w.Code != 404 {
		t.Fatal("unknown target status")
	}
	if w := opRequest(h, "POST", "/api/v1/session/revoke-others", "{}", a, as.CSRFToken); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"revoked_count":1}` {
		t.Fatal("revoke others failed")
	}
	if got := sessionState(h, c); got != signedOut {
		t.Fatal("other replay")
	}
	v = inventoryFor(t, h, a)
	if len(v.Items) != 1 || !v.Items[0].Current || v.Items[0].ID != own {
		t.Fatal("authorizer was not preserved")
	}
	if w := opRequest(h, "POST", "/api/v1/session/revoke-others", "{}", a, as.CSRFToken); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"revoked_count":0}` {
		t.Fatal("empty revocation count")
	}
	next, _ := signIn(t, h, key, a)
	if currentID(t, h, next) == own {
		t.Fatal("rotation reused management ID")
	}
	if len(inventoryFor(t, h, next).Items) != 1 {
		t.Fatal("rotation retained old inventory")
	}
}

func TestManagementAdmissionAndStrictEmptyBodies(t *testing.T) {
	_, h, key := fixture(t)
	a, as := signIn(t, h, key, nil)
	b, _ := signIn(t, h, key, nil)
	target := currentID(t, h, b)
	for _, path := range []string{revokePath(target), "/api/v1/session/revoke-others"} {
		for _, test := range []struct {
			body   string
			status int
		}{{"", 400}, {" ", 400}, {"null", 400}, {"[]", 400}, {"{} {}", 400}, {`{"id":"x"}`, 400}, {`{"ID":"x"}`, 400}, {`{"revoked_count":0}`, 400}, {`{"current":true,"current":false}`, 400}, {"{\xff}", 400}, {strings.Repeat(" ", maxLoginBytes) + "{}", 413}} {
			if w := opRequest(h, "POST", path, test.body, a, as.CSRFToken); w.Code != test.status {
				t.Fatalf("body admission status %d wanted %d", w.Code, test.status)
			}
		}
		for _, test := range []struct {
			name   string
			mutate func(*http.Request)
			status int
		}{
			{"unauthenticated", func(r *http.Request) { r.Header.Del("Cookie") }, 401},
			{"nonlocal", func(r *http.Request) { r.RemoteAddr = "192.0.2.1:1234" }, 403},
			{"foreign host", func(r *http.Request) { r.Host = "evil.invalid:8080" }, 403},
			{"missing origin", func(r *http.Request) { r.Header.Del("Origin") }, 403},
			{"foreign origin", func(r *http.Request) { r.Header.Set("Origin", "http://foreign.invalid") }, 403},
			{"cross site", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
			{"missing CSRF", func(r *http.Request) { r.Header.Del("X-CSRF-Token") }, 403},
			{"wrong CSRF", func(r *http.Request) { r.Header.Set("X-CSRF-Token", strings.Repeat("a", 43)) }, 403},
			{"wrong content type", func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, 415},
		} {
			t.Run(test.name+path, func(t *testing.T) {
				r := managementRequest(path, "{}", a, as.CSRFToken)
				test.mutate(r)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != test.status {
					t.Fatalf("admission status %d wanted %d", w.Code, test.status)
				}
			})
		}
	}
	for _, id := range []string{strings.Repeat("A", 32), strings.Repeat("a", 31), strings.Repeat("g", 32)} {
		if w := opRequest(h, "POST", revokePath(id), "{}", a, as.CSRFToken); w.Code != 400 {
			t.Fatal("malformed management ID admitted")
		}
	}
	if len(inventoryFor(t, h, a).Items) != 2 {
		t.Fatal("refusal mutated inventory")
	}
	if w := opRequest(h, "GET", inventoryPath, "", nil, ""); w.Code != 401 || !strings.Contains(w.Body.String(), signInRequiredMessage) || !strings.Contains(w.Body.String(), `"unauthorized"`) {
		t.Fatalf("unauthenticated inventory: %d %s", w.Code, w.Body.String())
	}
	r := managementRequest(inventoryPath, "", a, "")
	r.Method = "GET"
	r.RemoteAddr = "192.0.2.1:1234"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("nonlocal inventory")
	}
}
func managementRequest(path, body string, c *http.Cookie, csrf string) *http.Request {
	r := httptest.NewRequest("POST", "http://127.0.0.1:8080"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Origin", "http://127.0.0.1:8080")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-CSRF-Token", csrf)
	if c != nil {
		r.AddCookie(c)
	}
	return r
}

type gatedBody struct {
	entered, release chan struct{}
	once             sync.Once
	reader           io.Reader
}

func (b *gatedBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.entered) })
	<-b.release
	return b.reader.Read(p)
}
func (b *gatedBody) Close() error { return nil }
func TestManagementRevokedAuthorizerDuringBodyReadCannotMutate(t *testing.T) {
	for _, others := range []bool{false, true} {
		t.Run(fmt.Sprint(others), func(t *testing.T) {
			_, h, key := fixture(t)
			a, as := signIn(t, h, key, nil)
			b, bs := signIn(t, h, key, nil)
			c, _ := signIn(t, h, key, nil)
			aid := currentID(t, h, a)
			cid := currentID(t, h, c)
			path := revokePath(cid)
			if others {
				path = "/api/v1/session/revoke-others"
			}
			r := managementRequest(path, "", a, as.CSRFToken)
			gate := &gatedBody{make(chan struct{}), make(chan struct{}), sync.Once{}, strings.NewReader("{}")}
			r.Body = gate
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { w := httptest.NewRecorder(); h.ServeHTTP(w, r); done <- w }()
			select {
			case <-gate.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("body gate not reached")
			}
			w := opRequest(h, "POST", revokePath(aid), "{}", b, bs.CSRFToken)
			close(gate.release)
			if w.Code != 200 {
				t.Fatal("rescuer revoke failed")
			}
			select {
			case w = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("stale authorizer blocked")
			}
			if w.Code != 401 {
				t.Fatal("stale authorization mutated sessions")
			}
			if got := sessionState(h, c); got != signedIn {
				t.Fatal("stale revocation removed target")
			}
			if len(inventoryFor(t, h, b).Items) != 2 {
				t.Fatal("stale mutation changed inventory")
			}
		})
	}
}
func TestManagementInventoryExpiryBoundAndRestart(t *testing.T) {
	m, h, key := fixture(t)
	c, _ := signIn(t, h, key, nil)
	now := m.now()
	m.mu.Lock()
	for i := 1; i < maxSessions; i++ {
		m.active[fmt.Sprintf("fixture-%d", i)] = activeSession{managementID: fmt.Sprintf("%032x", i), created: now.Add(-time.Minute), expires: now.Add(time.Minute)}
	}
	m.active["fixture-expired"] = activeSession{managementID: strings.Repeat("f", 32), created: now.Add(-sessionMax), expires: now}
	m.mu.Unlock()
	v := inventoryFor(t, h, c)
	if len(v.Items) != maxSessions {
		t.Fatal("expiry pruning or capacity inventory")
	}
	m.mu.Lock()
	if len(m.active) != maxSessions {
		m.mu.Unlock()
		t.Fatal("expired entry retained")
	}
	m.mu.Unlock()
	if w := opRequest(h, "POST", "/api/v1/session/login", fmt.Sprintf(`{"access_key":%q}`, key), nil, ""); w.Code != 429 {
		t.Fatal("management bypassed session cap")
	}
	m.now = func() time.Time { return now.Add(sessionIdle + time.Second) }
	if w := opRequest(h, "GET", inventoryPath, "", c, ""); w.Code != 401 {
		t.Fatal("expired current enumerated sessions")
	}
	// Access-key sessions are never saved, so a restart ends them.
	if e := m.Close(); e != nil {
		t.Fatal(e)
	}
	m2, e := Open(strings.TrimSuffix(m.AccessKeyPath(), "access.key"))
	if e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	m2.Register(mux)
	if w := opRequest(mux, "GET", inventoryPath, "", c, ""); w.Code != 401 {
		t.Fatal("restart restored inventory")
	}
}

func TestManagementConcurrentRevokeOthersHasOneAuthorizer(t *testing.T) {
	_, h, key := fixture(t)
	a, as := signIn(t, h, key, nil)
	b, bs := signIn(t, h, key, nil)
	done := make(chan int, 2)
	gates := []*gatedBody{}
	for i, cookie := range []*http.Cookie{a, b} {
		csrf := []string{as.CSRFToken, bs.CSRFToken}[i]
		r := managementRequest("/api/v1/session/revoke-others", "", cookie, csrf)
		gate := &gatedBody{entered: make(chan struct{}), release: make(chan struct{}), reader: strings.NewReader("{}")}
		gates = append(gates, gate)
		r.Body = gate
		go func() { w := httptest.NewRecorder(); h.ServeHTTP(w, r); done <- w.Code }()
	}
	for _, gate := range gates {
		select {
		case <-gate.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("body gate not reached")
		}
	}
	for _, gate := range gates {
		close(gate.release)
	}
	statuses := map[int]int{}
	for i := 0; i < 2; i++ {
		select {
		case status := <-done:
			statuses[status]++
		case <-time.After(5 * time.Second):
			t.Fatal("concurrent revoke blocked")
		}
	}
	if statuses[200] != 1 || statuses[401] != 1 {
		t.Fatal("concurrent stale authorizer accepted")
	}
	active := 0
	for _, cookie := range []*http.Cookie{a, b} {
		if sessionState(h, cookie) == signedIn {
			active++
		}
	}
	if active != 1 {
		t.Fatal("concurrent revocation lost current winner")
	}
}

func TestManagementAuthorizerExpiresDuringBodyRead(t *testing.T) {
	m, h, key := fixture(t)
	base := time.Now().UTC()
	m.now = func() time.Time { return base }
	a, as := signIn(t, h, key, nil)
	m.now = func() time.Time { return base.Add(2 * time.Minute) }
	b, _ := signIn(t, h, key, nil)
	target := currentID(t, h, b)
	r := managementRequest(revokePath(target), "", a, as.CSRFToken)
	gate := &gatedBody{entered: make(chan struct{}), release: make(chan struct{}), reader: strings.NewReader("{}")}
	r.Body = gate
	done := make(chan int, 1)
	go func() { w := httptest.NewRecorder(); h.ServeHTTP(w, r); done <- w.Code }()
	select {
	case <-gate.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("body gate not reached")
	}
	// The target keeps working while the authorizer's request waits; the
	// authorizer's own last activity was the start of that request.
	m.mu.Lock()
	m.now = func() time.Time { return base.Add(20 * time.Minute) }
	m.mu.Unlock()
	if w := opRequest(h, "GET", inventoryPath, "", b, ""); w.Code != 200 {
		t.Fatalf("target activity: %d", w.Code)
	}
	m.mu.Lock()
	m.now = func() time.Time { return base.Add(2*time.Minute + sessionIdle + time.Second) }
	m.mu.Unlock()
	close(gate.release)
	select {
	case status := <-done:
		if status != 401 {
			t.Fatal("expired authorizer accepted")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("expiry revoke blocked")
	}
	if sessionState(h, b) != signedIn {
		t.Fatal("expired authorizer removed target")
	}
}

// Two customers, two admins and an admin viewing the panel as the first
// customer. Each person's session list and sign-outs reach that person's
// own sessions: a customer's, its own login's only (never an admin's,
// another customer's, or the admin's viewing as it); an admin's, every
// session that is not a customer's, as before. An admin viewing as a
// customer is refused. A handle the caller does not manage answers as one
// that does not exist.
func TestSessionsAreEachPersonsOwn(t *testing.T) {
	m, h, clock, adminCookie, adminCSRF := customerFixture(t)
	aliceLink := createLogin(t, h, adminCookie, adminCSRF, "alice", siteA)
	bobLink := createLogin(t, h, adminCookie, adminCSRF, "bob", siteB)
	aliceSecret, alice, aliceSession := setUpCustomer(t, h, linkToken(t, aliceLink.SetupLink), clock.now)
	_, bob, bobSession := setUpCustomer(t, h, linkToken(t, bobLink.SetupLink), clock.now)
	signInAlice := func(kept bool) *http.Cookie {
		t.Helper()
		clock.now = clock.now.Add(30 * time.Second)
		refillLoginBuckets(m)
		body := adminLoginBody("alice", customerPassword, codeAt(t, aliceSecret, clock.now))
		if kept {
			body = keepSignedInBody("alice", customerPassword, codeAt(t, aliceSecret, clock.now))
		}
		w := opRequest(h, "POST", "/api/v1/session/login", body, nil, "")
		if w.Code != 200 || len(w.Result().Cookies()) != 1 {
			t.Fatalf("alice signs in: %d %s", w.Code, w.Body.String())
		}
		return w.Result().Cookies()[0]
	}
	aliceKept := signInAlice(true)
	aliceThird := signInAlice(false)
	admin2, _ := adminAgain(t, m, h)
	viewer, viewerCSRF := adminAgain(t, m, h)

	ids := map[string]string{}
	for name, c := range map[string]*http.Cookie{"alice": alice, "alice kept": aliceKept, "alice third": aliceThird, "bob": bob, "admin": adminCookie, "admin 2": admin2, "viewer": viewer} {
		ids[name] = currentID(t, h, c)
	}
	// The viewer's handle was read before it started viewing; view-as keeps it.
	if w := opRequest(h, "POST", "/api/v1/session/view-as", `{"username":"alice"}`, viewer, viewerCSRF); w.Code != 200 {
		t.Fatalf("view as alice: %d %s", w.Code, w.Body.String())
	}
	handles := func(names ...string) []string {
		out := make([]string, len(names))
		for i, name := range names {
			out[i] = ids[name]
		}
		slices.Sort(out)
		return out
	}
	everyone := []*http.Cookie{alice, aliceKept, aliceThird, bob, adminCookie, admin2, viewer}
	allSignedIn := func(step string, except ...*http.Cookie) {
		t.Helper()
		for _, c := range everyone {
			want := signedIn
			if slices.Contains(except, c) {
				want = signedOut
			}
			if got := sessionState(h, c); got != want {
				t.Fatalf("%s: a session is %s, wanted %s", step, got, want)
			}
		}
	}

	// The lists.
	for _, tc := range []struct {
		name     string
		cookie   *http.Cookie
		want     []string
		capacity int
	}{
		{"alice", alice, handles("alice", "alice kept", "alice third"), maxSessionsPerCustomer},
		{"alice kept", aliceKept, handles("alice", "alice kept", "alice third"), maxSessionsPerCustomer},
		{"bob", bob, handles("bob"), maxSessionsPerCustomer},
		{"admin", adminCookie, handles("admin", "admin 2", "viewer"), maxSessions},
		{"admin 2", admin2, handles("admin", "admin 2", "viewer"), maxSessions},
	} {
		t.Run("list "+tc.name, func(t *testing.T) {
			v := inventoryFor(t, h, tc.cookie)
			var got []string
			current := ""
			for _, s := range v.Items {
				got = append(got, s.ID)
				if s.Current {
					current = s.ID
				}
				if s.KeptSignedIn != (s.ID == ids["alice kept"]) {
					t.Fatalf("kept flag of %s: %v", s.ID, s.KeptSignedIn)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) || current != ids[tc.name] {
				t.Fatalf("lists %v (current %s), wanted %v (current %s)", got, current, tc.want, ids[tc.name])
			}
			if v.Capacity != tc.capacity || v.IdleSeconds != 1800 || v.KeptIdleSeconds != 86400 {
				t.Fatalf("bounds: %+v", v)
			}
		})
	}

	// An admin viewing as alice gets today's refusal on all three, and
	// nothing changes.
	for _, route := range []struct{ method, path, body string }{
		{"GET", inventoryPath, ""},
		{"POST", revokePath(ids["alice third"]), "{}"},
		{"POST", revokePath(ids["admin"]), "{}"},
		{"POST", "/api/v1/session/revoke-others", "{}"},
	} {
		w := opRequest(h, route.method, route.path, route.body, viewer, viewerCSRF)
		if w.Code != 403 || problemCode(t, w.Body.Bytes()) != "admin_only" || !strings.Contains(w.Body.String(), viewingAsRefusal) {
			t.Fatalf("viewing as alice, %s %s: %d %s", route.method, route.path, w.Code, w.Body.String())
		}
	}
	allSignedIn("after the viewer's refusals")

	// A handle alice does not manage answers exactly as one that does not
	// exist; so does one of alice's to bob and to an admin.
	unknown := opRequest(h, "POST", revokePath(strings.Repeat("0", 32)), "{}", alice, aliceSession.CSRFToken)
	if unknown.Code != 404 || problemCode(t, unknown.Body.Bytes()) != "session_not_found" {
		t.Fatalf("unknown handle: %d %s", unknown.Code, unknown.Body.String())
	}
	for _, tc := range []struct {
		name, target string
		cookie       *http.Cookie
		csrf         string
	}{
		{"alice ends bob's", ids["bob"], alice, aliceSession.CSRFToken},
		{"alice ends an admin's", ids["admin"], alice, aliceSession.CSRFToken},
		{"alice ends the admin's viewing as her", ids["viewer"], alice, aliceSession.CSRFToken},
		{"bob ends alice's", ids["alice third"], bob, bobSession.CSRFToken},
		{"an admin ends alice's", ids["alice third"], adminCookie, adminCSRF},
	} {
		w := opRequest(h, "POST", revokePath(tc.target), "{}", tc.cookie, tc.csrf)
		if w.Code != unknown.Code || w.Body.String() != unknown.Body.String() {
			t.Fatalf("%s: %d %s", tc.name, w.Code, w.Body.String())
		}
	}
	allSignedIn("after the refused sign-outs")

	// Alice signs out one of her own, not her current one.
	if w := opRequest(h, "POST", revokePath(ids["alice"]), "{}", alice, aliceSession.CSRFToken); w.Code != 409 || problemCode(t, w.Body.Bytes()) != "current_session" {
		t.Fatalf("alice ends her current session: %d %s", w.Code, w.Body.String())
	}
	if w := opRequest(h, "POST", revokePath(ids["alice third"]), "{}", alice, aliceSession.CSRFToken); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"revoked_count":1}` {
		t.Fatalf("alice ends her third session: %d %s", w.Code, w.Body.String())
	}
	allSignedIn("after alice ended one", aliceThird)
	if w := opRequest(h, "POST", revokePath(ids["alice third"]), "{}", alice, aliceSession.CSRFToken); w.Code != 404 {
		t.Fatalf("an ended session again: %d", w.Code)
	}

	// Everywhere else: alice's kept session goes; bob's, the admins' and
	// the admin's view of alice stay.
	if w := opRequest(h, "POST", "/api/v1/session/revoke-others", "{}", alice, aliceSession.CSRFToken); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"revoked_count":1}` {
		t.Fatalf("alice signs out everywhere else: %d %s", w.Code, w.Body.String())
	}
	allSignedIn("after alice's sign out everywhere else", aliceThird, aliceKept)
	if s := decodeBody[Session](t, opRequest(h, "GET", "/api/v1/session", "", viewer, "").Body.Bytes()); s.ViewAs != "alice" {
		t.Fatalf("the admin's view of alice: %+v", s)
	}
	if v := inventoryFor(t, h, alice); len(v.Items) != 1 || v.Items[0].ID != ids["alice"] || !v.Items[0].Current {
		t.Fatalf("alice's list after: %+v", v.Items)
	}
	if w := opRequest(h, "POST", "/api/v1/session/revoke-others", "{}", alice, aliceSession.CSRFToken); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"revoked_count":0}` {
		t.Fatalf("nothing left to end: %d %s", w.Code, w.Body.String())
	}

	// An admin's "everywhere else" is as before: the other admins' sessions,
	// the one viewing as alice included, and no customer's.
	if w := opRequest(h, "POST", "/api/v1/session/revoke-others", "{}", adminCookie, adminCSRF); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"revoked_count":2}` {
		t.Fatalf("admin signs out everywhere else: %d %s", w.Code, w.Body.String())
	}
	allSignedIn("after the admin's sign out everywhere else", aliceThird, aliceKept, admin2, viewer)

	// A customer whose login can no longer act is answered as on its other
	// routes, and its session ends.
	m.adminMu.Lock()
	next := m.customers.Load().clone()
	i, _ := next.find("bob")
	next.Customers[i].Disabled = true
	m.customers.Store(&next)
	m.adminMu.Unlock()
	if w := opRequest(h, "GET", inventoryPath, "", bob, ""); w.Code != 401 || problemCode(t, w.Body.Bytes()) != "login_disabled" {
		t.Fatalf("a turned-off login's list: %d %s", w.Code, w.Body.String())
	}
	if got := sessionState(h, bob); got != signedOut {
		t.Fatalf("the turned-off login's session: %s", got)
	}
}
