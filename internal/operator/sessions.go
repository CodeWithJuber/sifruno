package operator

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"time"

	"github.com/gorilla/sessions"
)

// ManagedSession exposes a revocation handle, not an authentication credential.
// Its ID is independent of the private cookie session ID and CSRF token.
type ManagedSession struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Current   bool      `json:"current"`
	// KeptSignedIn marks a "Keep me signed in on this device" session.
	KeptSignedIn bool `json:"kept_signed_in"`
	// Username is the admin whose session it is, in an admin's list only.
	// Absent for a session begun with the access key.
	Username string `json:"username,omitempty"`
}
type Inventory struct {
	Items    []ManagedSession `json:"items"`
	Capacity int              `json:"capacity"`
	// IdleSeconds is how long a session lasts without a request; a kept
	// session lasts KeptIdleSeconds.
	IdleSeconds     int `json:"idle_seconds"`
	KeptIdleSeconds int `json:"kept_idle_seconds"`
}

func validManagementID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Caller holds mu. Refuse the bounded unlikely collision rather than selecting
// an existing management handle or overwriting a different session.
func (m *Manager) newManagementIDLocked() (string, error) {
	for attempt := 0; attempt < 4; attempt++ {
		var b [16]byte
		if _, e := rand.Read(b[:]); e != nil {
			return "", e
		}
		id := hex.EncodeToString(b[:])
		collision := false
		for _, a := range m.active {
			if a.managementID == id {
				collision = true
				break
			}
		}
		if !collision {
			return id, nil
		}
	}
	return "", errors.New("operator management handle unavailable")
}
func (m *Manager) authorizingSessionLocked(id string, expected activeSession) bool {
	m.pruneLocked()
	actual, ok := m.active[id]
	return ok && actual == expected
}

// viewingAsRefusal answers an admin's session that views the panel as a
// customer on a route of the admin's own: it has only the customer's access.
const viewingAsRefusal = "You are viewing the panel as a customer. Go back to your admin view first, then try again."

// managementAuthorization admits the panel's own management (tokens, setup,
// customer logins, viewing as a customer) to an admin's session only: never
// a customer's, and never an admin's while it views the panel as a customer.
// The session list has its own rule (sessionsAuthorization).
func (m *Manager) managementAuthorization(w http.ResponseWriter, r *http.Request, mutation bool) (string, activeSession, bool) {
	_, id, a, ok := m.adminSession(w, r, mutation)
	return id, a, ok
}

// adminSession is managementAuthorization, also returning the cookie session.
func (m *Manager) adminSession(w http.ResponseWriter, r *http.Request, mutation bool) (*sessions.Session, string, activeSession, bool) {
	s, id, a, ok := m.checkSession(w, r, mutation)
	if !ok {
		return nil, "", activeSession{}, false
	}
	switch {
	case a.customer:
		WriteError(w, 403, "admin_only", "Only an admin can do this. Your login manages your own websites.")
		return nil, "", activeSession{}, false
	case a.viewAs != "":
		WriteError(w, 403, "admin_only", viewingAsRefusal)
		return nil, "", activeSession{}, false
	}
	return s, id, a, true
}

// sessionsAuthorization admits the session list and its sign-outs to the
// person's own session: an admin's, or a customer's whose login can still
// act (sessionPrincipal answers one that cannot). What each sees and may
// end is manages. An admin viewing the panel as a customer is refused as
// managementAuthorization refuses it: the customer's sessions are the
// customer's, and the viewing session is the admin's.
func (m *Manager) sessionsAuthorization(w http.ResponseWriter, r *http.Request, mutation bool) (string, activeSession, bool) {
	_, id, a, ok := m.checkSession(w, r, mutation)
	if !ok {
		return "", activeSession{}, false
	}
	switch {
	case a.customer:
		if _, ok := m.sessionPrincipal(w, id, a); !ok {
			return "", activeSession{}, false
		}
	case a.viewAs != "":
		WriteError(w, 403, "admin_only", viewingAsRefusal)
		return "", activeSession{}, false
	}
	return id, a, true
}

// manages reports whether the session a, admitted by sessionsAuthorization,
// sees and may end the session entry. An admin's session manages every
// session that is not a customer's: the admins', viewing as a customer or
// not. A customer's manages the sessions of its own login only: never an
// admin's, another customer's, or an admin's viewing as it, which is the
// admin's. An admin's session viewing as a customer manages none.
func (a activeSession) manages(entry activeSession) bool {
	switch {
	case a.viewAs != "":
		return false
	case a.customer:
		return entry.customer && entry.username == a.username
	default:
		return !entry.customer
	}
}

func (m *Manager) getSessions(w http.ResponseWriter, r *http.Request) {
	id, a, ok := m.sessionsAuthorization(w, r, false)
	if !ok {
		return
	}
	m.mu.Lock()
	if !m.authorizingSessionLocked(id, a) {
		m.mu.Unlock()
		writeSignInRequired(w)
		return
	}
	// A customer's login holds at most maxSessionsPerCustomer sessions (a
	// new sign-in ends its oldest), so that is the capacity it reads.
	capacity := maxSessions
	if a.customer {
		capacity = maxSessionsPerCustomer
	}
	inventory := Inventory{Items: make([]ManagedSession, 0, len(m.active)), Capacity: capacity, IdleSeconds: int(sessionIdle.Seconds()), KeptIdleSeconds: int(keptIdle.Seconds())}
	// Customers' sessions are theirs: the admin's list and its "sign out
	// everywhere else" leave them alone, and a customer's reach only its own.
	for rawID, entry := range m.active {
		if a.manages(entry) {
			item := ManagedSession{ID: entry.managementID, CreatedAt: entry.created, ExpiresAt: entry.expires, Current: rawID == id, KeptSignedIn: entry.kept}
			if !a.customer {
				item.Username = entry.username
			}
			inventory.Items = append(inventory.Items, item)
		}
	}
	m.mu.Unlock()
	sort.Slice(inventory.Items, func(i, j int) bool {
		if inventory.Items[i].CreatedAt.Equal(inventory.Items[j].CreatedAt) {
			return inventory.Items[i].ID < inventory.Items[j].ID
		}
		return inventory.Items[i].CreatedAt.After(inventory.Items[j].CreatedAt)
	})
	writeJSON(w, inventory)
}

// revokeSession ends one session the caller manages. A session it does not
// manage answers as one that does not exist (404), so the handles of other
// people's sessions cannot be probed.
func (m *Manager) revokeSession(w http.ResponseWriter, r *http.Request) {
	id, a, ok := m.sessionsAuthorization(w, r, true)
	if !ok {
		return
	}
	var input struct{}
	if !decodeJSON(w, r, &input, false) {
		return
	}
	target := r.PathValue("id")
	if !validManagementID(target) {
		WriteError(w, 400, "invalid_request", "Valid session management ID required")
		return
	}
	m.mu.Lock()
	if !m.authorizingSessionLocked(id, a) {
		m.mu.Unlock()
		writeSignInRequired(w)
		return
	}
	if target == a.managementID {
		m.mu.Unlock()
		WriteError(w, 409, "current_session", "Use logout for the current session")
		return
	}
	found := ""
	for rawID, entry := range m.active {
		if entry.managementID == target && a.manages(entry) {
			found = rawID
			break
		}
	}
	if found == "" {
		m.mu.Unlock()
		WriteError(w, 404, "session_not_found", "Managed session not found")
		return
	}
	delete(m.active, found)
	m.mu.Unlock()
	m.saveSoon()
	writeJSON(w, struct {
		RevokedCount int `json:"revoked_count"`
	}{1})
}

// revokeOthers ends every session the caller manages but its own.
func (m *Manager) revokeOthers(w http.ResponseWriter, r *http.Request) {
	id, a, ok := m.sessionsAuthorization(w, r, true)
	if !ok {
		return
	}
	var input struct{}
	if !decodeJSON(w, r, &input, false) {
		return
	}
	m.mu.Lock()
	if !m.authorizingSessionLocked(id, a) {
		m.mu.Unlock()
		writeSignInRequired(w)
		return
	}
	count := 0
	for other, entry := range m.active {
		if other != id && a.manages(entry) {
			delete(m.active, other)
			count++
		}
	}
	m.mu.Unlock()
	m.saveSoon()
	writeJSON(w, struct {
		RevokedCount int `json:"revoked_count"`
	}{count})
}
