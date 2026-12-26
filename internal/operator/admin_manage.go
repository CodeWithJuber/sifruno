package operator

import (
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"time"
)

// More than one admin: an admin sees who the admins are, adds another by
// handing over a setup link, makes that link again, resets another admin's
// sign-in, and removes an admin. All admins are equal.
//
//   - GET  /api/v1/session/admins: who they are. Never a hash or a link.
//   - POST /api/v1/session/admins/{username}/add
//   - POST /api/v1/session/admins/{username}/setup-link: a new link for an
//     admin who has not finished setting up; the old link ends.
//   - POST /api/v1/session/admins/{username}/reset-sign-in: a link in place of
//     a working login (password, authenticator, passkeys, sessions).
//   - POST /api/v1/session/admins/{username}/remove
//
// A removal or a reset also ends every setup link that waits for another admin
// (endSetupLinks): whoever lost the login may have made or seen one, and a
// link is a way in as an admin.
//
// A stolen session cookie alone changes nothing here. Each change carries the
// acting admin's own password and a current code, or a passkey, checked as
// credentials.go checks them: one try from the sign-in bucket, one answer for
// a wrong password and a wrong code, a code or a passkey's answer works once.
// The name is in the address, so Activity records who was changed.
//
// changeAdmins is the only way in. Nobody changes its own login here, and the
// change is decided under adminMu, on the admins as they are at that moment,
// and saved before anything ends. That is also why one admin can always sign
// in: whoever acts has a working login and a live session at that moment, and
// is not the one removed or reset. Of two admins who remove each other at
// once, the second finds its own login gone and is refused.
//
// `panelctl admin reset` (admin_reset.go) is separate and works with any
// number of admins.

// AdminLogin is what the panel shows about an admin.
type AdminLogin struct {
	Username string `json:"username"`
	// Setup is "done", "pending" (the link works) or "expired".
	Setup          string     `json:"setup"`
	SetupExpiresAt *time.Time `json:"setup_expires_at"`
	CreatedAt      time.Time  `json:"created_at"`
}

type AdminLoginList struct {
	Items    []AdminLogin `json:"items"`
	Capacity int          `json:"capacity"`
}

// AdminSetupLink answers a new admin, a new link and a reset. It is the only
// place the link appears; the server keeps only its hash.
type AdminSetupLink struct {
	AdminLogin
	SetupLink string `json:"setup_link"`
}

func (a adminRecord) public(now time.Time) AdminLogin {
	out := AdminLogin{Username: a.Username, Setup: "done", CreatedAt: a.CreatedAt}
	if a.Setup != nil {
		expires := a.Setup.ExpiresAt
		out.SetupExpiresAt, out.Setup = &expires, "pending"
		if !now.Before(expires) {
			out.Setup = "expired"
		}
	}
	return out
}

func (m *Manager) listAdmins(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := m.managementAuthorization(w, r, false); !ok {
		return
	}
	now := m.now()
	m.adminMu.Lock()
	admins := m.admins.Admins // Replaced whole on every change, never edited.
	m.adminMu.Unlock()
	out := AdminLoginList{Items: make([]AdminLogin, 0, len(admins)), Capacity: maxAdmins}
	for _, a := range admins {
		out.Items = append(out.Items, a.public(now))
	}
	sort.Slice(out.Items, func(i, j int) bool { return out.Items[i].Username < out.Items[j].Username })
	writeJSON(w, out)
}

// adminProof is how the acting admin, or the customer who changes its people
// (customer_people.go), shows it is there: its password and a current code, or
// a passkey's answer to POST /session/passkey-login/begin.
type adminProof struct {
	CurrentPassword string          `json:"current_password"`
	TOTPCode        string          `json:"totp_code"`
	Ceremony        string          `json:"ceremony"`
	Credential      json.RawMessage `json:"credential"`
}

func (p adminProof) code() bool    { return p.CurrentPassword != "" && p.TOTPCode != "" }
func (p adminProof) passkey() bool { return p.Ceremony != "" && len(p.Credential) != 0 }

// one makes sure that exactly one of the two was sent.
func (p adminProof) one(w http.ResponseWriter) bool {
	if p.code() == p.passkey() {
		WriteError(w, 400, "invalid_request", "Confirm with your password and a current code, or with your passkey.")
		return false
	}
	return true
}

// checkProof checks the password or the passkey. The code is checked with the
// change, in one write (confirmCodeLocked).
func (m *Manager) checkProof(w http.ResponseWriter, r *http.Request, a activeSession, proof adminProof) (passwordHash, bool) {
	if proof.passkey() {
		return passwordHash{}, m.checkOwnPasskey(w, r, a, proof)
	}
	return m.checkOwnPassword(w, r, a, proof.CurrentPassword)
}

// adminChange edits a copy of the admins, or answers the request and returns
// false. It is called with adminMu held, and more than once.
type adminChange func(next *adminFile) bool

// changeAdmins admits and confirms one change to the admin the address names,
// makes and saves it, and returns that change's admins. It answers the request
// when it does not.
func (m *Manager) changeAdmins(w http.ResponseWriter, r *http.Request, change adminChange) (adminFile, bool) {
	id, a, ok := m.managementAuthorization(w, r, true)
	if !ok {
		return adminFile{}, false
	}
	username := r.PathValue("username")
	switch a.username {
	case "":
		WriteError(w, 403, "admin_sign_in_required", "You signed in with the server's access key, which has no password or code to confirm this with. Sign in with your admin username. If no admin can sign in, run panelctl admin reset on the server as root.")
		return adminFile{}, false
	case username:
		WriteError(w, 409, "own_login", "This is your own login, so nothing changed. Change your password, authenticator app and passkeys on Account. Only another admin can remove you or reset your sign-in.")
		return adminFile{}, false
	}
	var proof adminProof
	if !decodeJSONWithin(w, r, &proof, false, passkeyBodyBytes) {
		return adminFile{}, false
	}
	if !proof.one(w) {
		return adminFile{}, false
	}
	// Try the change on a copy that is thrown away: what would be refused
	// anyway should not use up a code first.
	m.adminMu.Lock()
	trial := m.admins.clone()
	ok = change(&trial)
	m.adminMu.Unlock()
	if !ok {
		return adminFile{}, false
	}
	checked, ok := m.checkProof(w, r, a, proof)
	if !ok {
		return adminFile{}, false
	}
	next, ok := m.saveAdminChange(w, id, a, proof, checked, username, change)
	if ok {
		// The saved sessions no longer hold the ended ones before the answer.
		// If this write fails, the next save makes it, and a panel that starts
		// in between drops them: they belong to no admin who can sign in.
		_ = m.saveSessions()
	}
	return next, ok
}

// saveAdminChange finishes the confirmation and makes the change, both on the
// admins as they are now and in one write, then ends what the named admin had
// open.
func (m *Manager) saveAdminChange(w http.ResponseWriter, id string, a activeSession, proof adminProof, checked passwordHash, username string, change adminChange) (adminFile, bool) {
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next := m.admins.clone()
	i, found := next.find(a.username)
	if !found || !next.Admins[i].ready() {
		writeLoginChanged(w)
		return adminFile{}, false
	}
	if proof.passkey() {
		// checkOwnPasskey used up the answer and saved that; the session must
		// still be live.
		if !m.stillActiveLocked(id, a) {
			WriteError(w, 401, "unauthorized", "Your session ended before anything was saved. Sign in again.")
			return adminFile{}, false
		}
	} else {
		_, totp, _, ok := m.confirmCodeLocked(w, id, a, checked, proof.TOTPCode)
		if !ok {
			return adminFile{}, false
		}
		next.Admins[i].TOTP = *totp // Saved with the change, so the code is used up.
	}
	if !change(&next) {
		return adminFile{}, false
	}
	if err := saveAdmins(m.dir, next); err != nil {
		WriteError(w, 503, "operator_unavailable", "The change could not be saved on the server, so nothing changed. Check the panel's disk, then try again.")
		return adminFile{}, false
	}
	m.admins = next
	m.endAdminLocked(username)
	return next, true
}

// changeWithLink makes a change that gives the named admin a new setup link,
// and answers with that link.
func (m *Manager) changeWithLink(w http.ResponseWriter, r *http.Request, change func(next *adminFile, link *setupLink) bool) {
	token, link, err := m.newSetupLink()
	if err != nil {
		WriteError(w, 503, "operator_unavailable", "The link could not be made, so nothing changed. Try again in a minute.")
		return
	}
	next, ok := m.changeAdmins(w, r, func(next *adminFile) bool { return change(next, &link) })
	if !ok {
		return
	}
	i, _ := next.find(r.PathValue("username"))
	writeJSON(w, AdminSetupLink{AdminLogin: next.Admins[i].public(m.now()), SetupLink: m.setupLinkURL(token)})
}

// addAdmin adds an admin who waits for its setup link.
func (m *Manager) addAdmin(w http.ResponseWriter, r *http.Request) {
	username := r.PathValue("username")
	m.changeWithLink(w, r, func(next *adminFile, link *setupLink) bool {
		_, isCustomer := m.customers.Load().find(username)
		_, isAdmin := next.find(username)
		switch {
		case !validUsername(username):
			WriteError(w, 422, "invalid_username", "Choose a username of 3 to 32 lowercase letters, digits, dots, dashes or underscores, starting with a letter.")
		case isCustomer:
			WriteError(w, 409, "username_taken", "A customer already signs in with this username. Choose another one for the admin.")
		case isAdmin:
			WriteError(w, 409, "username_taken", "An admin already has this username. Choose another one.")
		case len(next.Admins) >= maxAdmins:
			WriteError(w, 409, "admin_limit", "This panel already has 16 admins, the most it keeps. Remove one that is no longer needed, then try again.")
		default:
			next.Admins = append(next.Admins, adminRecord{Username: username, CreatedAt: m.now().UTC().Truncate(time.Second), Setup: link})
			return true
		}
		return false
	})
}

// newAdminSetupLink replaces the link of an admin who has not finished setting
// up. One who has since is left alone: a new link would end a working login.
func (m *Manager) newAdminSetupLink(w http.ResponseWriter, r *http.Request) {
	m.changeWithLink(w, r, func(next *adminFile, link *setupLink) bool {
		i, found := findAdmin(w, r, next)
		if !found {
			return false
		}
		if next.Admins[i].ready() {
			WriteError(w, 409, "admin_ready", "This admin has finished setting up and can sign in, so no new link was made. Reload the page. If they lost their password or authenticator app, reset their sign-in.")
			return false
		}
		next.Admins[i].Setup = link
		return true
	})
}

// resetOtherAdmin puts a setup link in the place of another admin's login. One
// who waits for a link already has nothing to reset.
func (m *Manager) resetOtherAdmin(w http.ResponseWriter, r *http.Request) {
	m.changeWithLink(w, r, func(next *adminFile, link *setupLink) bool {
		i, found := findAdmin(w, r, next)
		if !found {
			return false
		}
		if !next.Admins[i].ready() {
			WriteError(w, 409, "admin_waiting", "This admin is waiting to set up already, so there is nothing to reset. Reload the page. If they need another link, make a new one.")
			return false
		}
		next.endSetupLinks(m.now())
		next.Admins[i] = adminRecord{Username: next.Admins[i].Username, CreatedAt: next.Admins[i].CreatedAt, Setup: link}
		return true
	})
}

// removeAdmin removes another admin: its login, passkeys, sessions and setup
// link end. API tokens belong to the panel, not to a person, and stay.
func (m *Manager) removeAdmin(w http.ResponseWriter, r *http.Request) {
	var removed AdminLogin
	if _, ok := m.changeAdmins(w, r, func(next *adminFile) bool {
		i, found := findAdmin(w, r, next)
		if !found {
			return false
		}
		removed = next.Admins[i].public(m.now())
		next.Admins = slices.Delete(next.Admins, i, i+1)
		next.endSetupLinks(m.now())
		return true
	}); ok {
		writeJSON(w, removed)
	}
}

// endSetupLinks ends every setup link that still works. Its admin stays on the
// list, as one whose link expired, and needs a new link. A record is given a
// new setupLink, because a clone shares the old one with the admins it is of.
func (f *adminFile) endSetupLinks(now time.Time) {
	for i, a := range f.Admins {
		if a.Setup != nil && now.Before(a.Setup.ExpiresAt) {
			f.Admins[i].Setup = &setupLink{Hash: a.Setup.Hash, ExpiresAt: now.UTC().Truncate(time.Second)}
		}
	}
}

// findAdmin finds the admin the address names, or answers that there is none.
func findAdmin(w http.ResponseWriter, r *http.Request, admins *adminFile) (int, bool) {
	i, found := admins.find(r.PathValue("username"))
	if !found {
		WriteError(w, 404, "admin_not_found", "That admin is not on the list. They may have been removed. Reload the page.")
	}
	return i, found
}
