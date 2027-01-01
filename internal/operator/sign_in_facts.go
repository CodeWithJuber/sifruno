package operator

import "time"

// How sign-in to this panel is set up, as counts for the security advice on
// the Security page (internal/api/security_advice.go). Counts only: no
// username, token name, token value, hash or address leaves this package
// here, and nothing is changed.

// TokenIdleAfter is how long an API token may go unused before the advice
// asks an admin to look at it: as long as a new token lives when its maker
// names no end.
const TokenIdleAfter = 90 * 24 * time.Hour

// SignInFacts counts the admin logins and the API tokens.
type SignInFacts struct {
	// Admins are the logins that can sign in. SecondStep is how many of them
	// have an authenticator app or a passkey beside the password.
	Admins     int
	SecondStep int
	// Passkey is how many of Admins have a passkey.
	Passkey int
	// LinksOpen are logins that wait behind a setup link that still works.
	// Whoever has the link becomes that admin.
	LinksOpen int
	// Tokens are the API tokens that work now, and TokensIdle how many of
	// them were not used for TokenIdleAfter (or never, since they were made).
	// Every token has an end (maxTokenDays), so none is counted as endless.
	Tokens     int
	TokensIdle int
}

// SignInFacts reads the cached files. The two locks are taken one after the
// other, never together (operator.go).
func (m *Manager) SignInFacts() SignInFacts {
	now := m.now()
	var out SignInFacts
	m.adminMu.Lock()
	for _, a := range m.admins.Admins {
		if !a.ready() {
			if now.Before(a.Setup.ExpiresAt) {
				out.LinksOpen++
			}
			continue
		}
		out.Admins++
		if len(a.Passkeys) > 0 {
			out.Passkey++
		}
		if a.TOTP.Secret != "" || len(a.Passkeys) > 0 {
			out.SecondStep++
		}
	}
	m.adminMu.Unlock()

	m.tokenMu.Lock()
	defer m.tokenMu.Unlock()
	for _, t := range m.tokens.Tokens {
		if !now.Before(t.ExpiresAt) {
			continue
		}
		out.Tokens++
		used := t.CreatedAt
		if t.LastUsedAt != nil && t.LastUsedAt.After(used) {
			used = *t.LastUsedAt
		}
		if now.Sub(used) >= TokenIdleAfter {
			out.TokensIdle++
		}
	}
	return out
}
