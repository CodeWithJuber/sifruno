package operator

import "time"

// WaitingLink is a customer's setup link that still works, for the email that
// sends it (POST /api/v1/outgoing-email/setup-link).
type WaitingLink struct {
	Username string
	// Name is the customer's, when the admin kept one.
	Name string
	// URL is the whole link; empty when the panel has no address of its own,
	// so that a link would open nothing on another computer.
	URL       string
	ExpiresAt time.Time
}

// CustomerOff reports whether username is a customer login that cannot sign in,
// because it or the customer it belongs to is turned off. Its setup link opens
// nothing until that is undone.
func (m *Manager) CustomerOff(username string) bool {
	logins := m.customers.Load()
	i, found := logins.find(username)
	return found && !logins.turnedOn(logins.Customers[i])
}

// CustomerLink answers the link that a secret opens, when it is the one the
// login of username waits with. The panel keeps only a link's hash, so
// whoever asks must hold the link already, and only the admin who made it was
// shown it. An admin's link answers false: it is a way in as an admin, and
// the panel does not send it anywhere.
func (m *Manager) CustomerLink(username, secret string) (WaitingLink, bool) {
	of, hash, admin, ok := m.lookupSetupLink(secret)
	if !ok || admin || of != username {
		return WaitingLink{}, false
	}
	for _, c := range m.customers.Load().Customers {
		if c.Username == username && c.Setup != nil && c.Setup.Hash == hash {
			out := WaitingLink{Username: username, Name: c.Name, ExpiresAt: c.Setup.ExpiresAt}
			if p := m.publicAddress.Load(); p != nil && *p != "" {
				out.URL = m.setupLinkURL(secret)
			}
			return out, true
		}
	}
	return WaitingLink{}, false
}
