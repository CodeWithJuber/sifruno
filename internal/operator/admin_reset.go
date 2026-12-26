package operator

import (
	"net/http"
	"slices"
	"strings"
	"time"
)

// An admin who lost its password or authenticator app gets back in through a
// reset made on the server itself: the access key signs in over loopback and
// asks the running panel, which holds the admins in memory, to reset one of
// them (`panelctl admin reset`). The answer is a setup link of the same kind a
// customer login gets: one use, 24 hours, only its SHA-256 stored.
//
// The record changes in one atomic write, from the old login to the pending
// link, so a crash leaves one or the other. A link that expires unused locks
// nobody out: the access key still signs in, and another reset makes another
// link.
//
// The setup links of other admins who are still waiting end in the same write,
// as when an admin resets another (admin_manage.go).

type adminReset struct {
	Username  string    `json:"username"`
	SetupLink string    `json:"setup_link"`
	ExpiresAt time.Time `json:"expires_at"`
}

// resetAdminSignIn ends one admin's password, authenticator, passkeys and
// sessions and answers with its setup link, which is shown nowhere else.
func (m *Manager) resetAdminSignIn(w http.ResponseWriter, r *http.Request) {
	if IsRemote(r) || !localRequest(r) {
		WriteError(w, 403, "local_access_required", "An admin's sign-in can be reset only on the server itself. Run panelctl admin reset there as root.")
		return
	}
	_, a, ok := m.managementAuthorization(w, r, true)
	if !ok {
		return
	}
	// A session without a username is the access key's: only root and the
	// panel's own user can read the key.
	if a.username != "" {
		WriteError(w, 403, "access_key_required", "Only the access key can reset an admin's sign-in. Run panelctl admin reset on the server as root.")
		return
	}
	var input struct{}
	if !decodeJSON(w, r, &input, false) {
		return
	}
	username := r.PathValue("username")
	token, link, err := m.newSetupLink()
	if err != nil {
		WriteError(w, 503, "operator_unavailable", "The link could not be made, so nothing changed. Try again in a minute.")
		return
	}
	if !m.saveAdminReset(w, username, link) {
		return
	}
	// The saved sessions no longer hold this admin's before the answer. If
	// this write fails, the next save makes it, and a panel that starts in
	// between drops them because the admin is waiting for its setup.
	_ = m.saveSessions()
	writeJSON(w, adminReset{Username: username, SetupLink: m.setupLinkURL(token), ExpiresAt: link.ExpiresAt})
}

// saveAdminReset writes the pending link in place of the admin's login and
// ends its sessions, or answers why it did not.
func (m *Manager) saveAdminReset(w http.ResponseWriter, username string, link setupLink) bool {
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	if len(m.admins.Admins) == 0 {
		WriteError(w, 409, "no_admin", "This panel has no admin yet, so there is nothing to reset. Sign in with the access key and set up the first admin.")
		return false
	}
	i, found := m.admins.find(username)
	if !found {
		if _, customer := m.customers.Load().find(username); customer {
			WriteError(w, 404, "admin_not_found", "That is a customer's login, not an admin's. In the panel, open Customers and make a new setup link for it.")
			return false
		}
		names := make([]string, 0, len(m.admins.Admins))
		for _, a := range m.admins.Admins {
			names = append(names, a.Username)
		}
		slices.Sort(names)
		WriteError(w, 404, "admin_not_found", "No admin has that username, so nothing changed. The admins on this panel: "+strings.Join(names, ", ")+".")
		return false
	}
	next := m.admins.clone()
	next.endSetupLinks(m.now())
	next.Admins[i] = adminRecord{Username: username, CreatedAt: next.Admins[i].CreatedAt, Setup: &link}
	if err := saveAdmins(m.dir, next); err != nil {
		WriteError(w, 503, "operator_unavailable", "The reset could not be saved on the server, so nothing changed. Check the panel's disk, then try again.")
		return false
	}
	m.admins = next
	m.endAdminLocked(username)
	return true
}

// endAdminLocked ends everything a reset or removed admin has open: a setup
// half done from an earlier link, whose authenticator secret is for that link
// only, its sessions, what it began in them, and phpMyAdmin. A setup half done from any
// other admin's link that has ended goes too. Called with adminMu held, after
// the admins without that login are saved.
func (m *Manager) endAdminLocked(username string) {
	m.dropPendingLocked(username)
	now := m.now()
	for _, a := range m.admins.Admins {
		if a.Setup != nil && !now.Before(a.Setup.ExpiresAt) {
			m.dropPendingLocked(a.Username)
		}
	}
	m.mu.Lock()
	for id, s := range m.active {
		if !s.customer && s.username == username {
			delete(m.active, id)
			delete(m.authenticatorPending, id)
			delete(m.passkeyAdds, id)
		}
	}
	m.mu.Unlock()
	m.saveSoon()
	m.endOutside(adminLogin(username))
}

// finishAdminReset gives a reset admin its new login and retires the link.
// It answers the request when it could not.
func (m *Manager) finishAdminReset(w http.ResponseWriter, username, hash string, password passwordHash, totp adminTOTP) bool {
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	// Another reset may have replaced the link while the password was
	// hashed: decide on the record as it is now.
	i, found := m.admins.find(username)
	if !found || m.admins.Admins[i].ready() || m.admins.Admins[i].Setup.Hash != hash || !m.now().Before(m.admins.Admins[i].Setup.ExpiresAt) {
		WriteError(w, 404, "setup_link_invalid", setupLinkWrong)
		return false
	}
	next := m.admins.clone()
	record := &next.Admins[i]
	record.Password, record.TOTP, record.Setup = password, totp, nil
	if err := saveAdmins(m.dir, next); err != nil {
		WriteError(w, 503, "operator_unavailable", "Your login could not be saved on the server, so nothing changed. Try again; if it keeps failing, check the panel's disk.")
		return false
	}
	m.admins = next
	delete(m.customerPending, hash)
	return true
}
