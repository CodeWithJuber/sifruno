package operator

import (
	"slices"
	"strings"
	"testing"
)

// A customer whose login is turned off or removed while one of its sessions
// is live is signed out on that session's next request, with 401
// login_disabled and a reason that names who can help in the words the
// customer's panel uses: its host (GLOSSARY.md, Your host), not a retired
// phrase such as "whoever gave you the login".
func TestALoginTurnedOffUnderASessionIsToldToAskItsHost(t *testing.T) {
	const want = "Your panel login was turned off or removed, so you were signed out. Ask your host to turn it on again or to send you a new setup link."
	changes := []struct {
		name   string
		change func(*customerFile, int)
	}{
		{"turned off", func(f *customerFile, i int) { f.Customers[i].Disabled = true }},
		{"removed", func(f *customerFile, i int) { f.Customers = slices.Delete(f.Customers, i, i+1) }},
	}
	// GET /api/v1/session, which every page of the panel reads, and the
	// customer's own sessions list: both resolve the session's principal.
	routes := []string{"/api/v1/session", inventoryPath}
	for _, c := range changes {
		name, change := c.name, c.change
		for _, route := range routes {
			t.Run(name+" "+route, func(t *testing.T) {
				m, h, clock, adminCookie, csrf := customerFixture(t)
				created := createLogin(t, h, adminCookie, csrf, "alice", siteA)
				_, cookie, _ := setUpCustomer(t, h, linkToken(t, created.SetupLink), clock.now)
				if got := sessionState(h, cookie); got != signedIn {
					t.Fatalf("alice after setup: %s", got)
				}
				// The admin's routes end the login's sessions as they change it;
				// the snapshot is changed here without that, as when it changes
				// between a request's session check and its principal.
				m.adminMu.Lock()
				next := m.customers.Load().clone()
				i, found := next.find("alice")
				if !found {
					m.adminMu.Unlock()
					t.Fatal("alice is not stored")
				}
				change(&next, i)
				m.customers.Store(&next)
				m.adminMu.Unlock()

				w := opRequest(h, "GET", route, "", cookie, "")
				answer := decodeBody[struct {
					Status int    `json:"status"`
					Detail string `json:"detail"`
					Error  string `json:"error"`
				}](t, w.Body.Bytes())
				if w.Code != 401 || answer.Status != 401 || answer.Error != "login_disabled" {
					t.Fatalf("a %s login's request: %d %s", name, w.Code, w.Body.String())
				}
				if answer.Detail != want {
					t.Fatalf("the reason:\n got %q\nwant %q", answer.Detail, want)
				}
				for _, retired := range []string{"whoever", "gave you the login", "this server"} {
					if strings.Contains(answer.Detail, retired) {
						t.Fatalf("the reason has the retired phrase %q: %q", retired, answer.Detail)
					}
				}
				if got := sessionState(h, cookie); got != signedOut {
					t.Fatalf("the %s login's session after the answer: %s", name, got)
				}
			})
		}
	}
}
