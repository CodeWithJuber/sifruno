package operator

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// handleOf is the handle of the session a cookie carries, as a request with it
// gives it to the API.
func handleOf(t *testing.T, m *Manager, cookie *http.Cookie) string {
	t.Helper()
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080/api/v1/websites/sites", nil)
	r.RemoteAddr = "127.0.0.1:12345"
	r.AddCookie(cookie)
	p, ok := m.AuthorizePrincipal(httptest.NewRecorder(), r, false)
	if !ok || p.Session == "" || p.Session == cookie.Value {
		t.Fatalf("no handle: %v %+v", ok, p)
	}
	return p.Session
}

// What an admin's session holds open ends with it, however it ends, and asking
// does not keep it alive.
func TestAdminSessionLives(t *testing.T) {
	f := adminsFixture(t)
	first := handleOf(t, f.m, f.admin.cookie)
	again := handleOf(t, f.m, f.signIn(t, f.admin).cookie)
	if first == again || !f.m.AdminSessionLives(first) || !f.m.AdminSessionLives(again) {
		t.Fatal("each sign-in has a handle of its own")
	}
	for _, not := range []string{"", "x", siteA} {
		if f.m.AdminSessionLives(not) {
			t.Fatalf("%q lives", not)
		}
	}

	// Another admin: revoked, removed, and while it views as a customer.
	second, viewing := endedLogin(t, f)
	secondID, viewingID := handleOf(t, f.m, second.cookie), ""
	for _, a := range f.m.active {
		if a.viewAs != "" {
			viewingID = a.managementID
		}
	}
	if !f.m.AdminSessionLives(secondID) || viewingID == "" || f.m.AdminSessionLives(viewingID) {
		t.Fatal("a session that views as a customer is not an admin's own")
	}
	if w := f.post(viewing, "/api/v1/session/view-as/end", `{}`); w.Code != 200 || !f.m.AdminSessionLives(viewingID) {
		t.Fatalf("back to the admin view: %d", w.Code)
	}
	if w := f.post(f.admin, "/api/v1/session/sessions/"+viewingID+"/revoke", `{}`); w.Code != 200 || f.m.AdminSessionLives(viewingID) {
		t.Fatalf("revoked: %d", w.Code)
	}
	if w := f.act(t, f.admin, "second", "remove"); w.Code != 200 || f.m.AdminSessionLives(secondID) {
		t.Fatalf("removed: %d", w.Code)
	}

	if w := f.post(f.admin, "/api/v1/session/logout", `{}`); w.Code >= 300 || f.m.AdminSessionLives(first) || !f.m.AdminSessionLives(again) {
		t.Fatalf("signed out: %d", w.Code)
	}
	for range 4 {
		f.clock.now = f.clock.now.Add(sessionIdle / 4)
		f.m.AdminSessionLives(again)
	}
	if f.m.AdminSessionLives(again) {
		t.Fatal("asking kept the session from timing out")
	}
}

// A customer's session and an API token have no handle.
func TestOnlyAnAdminsSessionHasAHandle(t *testing.T) {
	m, h, clock, cookie, csrf := customerFixture(t)
	link := createLogin(t, h, cookie, csrf, "alice", siteA)
	_, customer, _ := setUpCustomer(t, h, linkToken(t, link.SetupLink), clock.now)
	token := createToken(t, h, cookie, csrf, `{"name":"Billing","expires_in_days":30}`)
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080/api/v1/websites/sites", nil)
	r.RemoteAddr = "127.0.0.1:12345"
	r.AddCookie(customer)
	if p, ok := m.AuthorizePrincipal(httptest.NewRecorder(), r, false); !ok || p.Session != "" {
		t.Fatalf("a customer: %+v", p)
	}
	for _, a := range m.active {
		if a.customer && m.AdminSessionLives(a.managementID) {
			t.Fatal("a customer's session is not an admin's")
		}
	}
	r = httptest.NewRequest("GET", "http://127.0.0.1:8080/api/v1/websites/sites", nil)
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Authorization", "Bearer "+token.Token)
	if p, ok := m.AuthorizePrincipal(httptest.NewRecorder(), r, false); !ok || p.Session != "" || p.TokenID == "" {
		t.Fatalf("a token: %+v", p)
	}
}
