package operator

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"net"
	"net/http"
	"slices"
	"time"

	"golang.org/x/time/rate"
)

// A website's customer can be signed in from outside the panel, for
// example from a hosting billing system's client area. An admin (or an API
// token with the websites scope) asks for a link for one website; the link
// opens a normal customer session for the one customer login that has the
// website. Nothing is kept on disk: a link lives in memory for a minute, is
// used once, and is gone when the panel restarts.
//
// The link is made like a setup link (customer_setup.go): a 256-bit secret
// of which only the SHA-256 is kept, compared in constant time, carried in
// the address's # so it reaches neither a server log nor a Referer. A wrong
// link is counted by its own limiters.
//
// The link is a sign-in and no more. Changing the password, the
// authenticator app or the passkeys still takes the current password and a
// code from the app, so a session made from a link cannot take a login over.

const (
	signInLinkLifetime = time.Minute
	// maxSignInLinks bounds the links waiting to be used; past it the
	// oldest is dropped.
	maxSignInLinks = 300

	signInLinkWrong = "This sign-in link does not work. It works once and for one minute only, or the login it was made for has changed. Go back to where you opened it and open the panel from there again."
)

var (
	ErrNoCustomerLogin       = errors.New("no customer login for this website")
	ErrSeveralCustomerLogins = errors.New("several customer logins for this website")
	ErrNoPublicAddress       = errors.New("the panel does not know the address customers reach it at")
)

// SignInLink is what a mint answers: the address to send the customer to.
type SignInLink struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type signInGrant struct {
	hash      [32]byte
	username  string
	accountID string
	expires   time.Time
}

// MintSignInLink makes a link for the one customer login that has the
// website, is turned on and has finished setup. The caller has already
// checked that the website exists.
func (m *Manager) MintSignInLink(accountID string) (SignInLink, error) {
	base := ""
	if p := m.publicAddress.Load(); p != nil {
		base = *p
	}
	if base == "" {
		return SignInLink{}, ErrNoPublicAddress
	}
	var usernames []string
	for _, c := range m.customers.Load().Customers {
		if c.ready() && slices.Contains(c.Websites, accountID) {
			usernames = append(usernames, c.Username)
		}
	}
	switch len(usernames) {
	case 0:
		return SignInLink{}, ErrNoCustomerLogin
	case 1:
	default:
		return SignInLink{}, ErrSeveralCustomerLogins
	}
	token, err := randomToken()
	if err != nil {
		return SignInLink{}, err
	}
	now := m.now()
	grant := signInGrant{hash: sha256.Sum256([]byte(token)), username: usernames[0], accountID: accountID, expires: now.Add(signInLinkLifetime)}
	m.signInMu.Lock()
	m.signInLinks = slices.DeleteFunc(m.signInLinks, func(g signInGrant) bool { return !now.Before(g.expires) })
	m.signInLinks = append(m.signInLinks, grant)
	if over := len(m.signInLinks) - maxSignInLinks; over > 0 {
		m.signInLinks = slices.Delete(m.signInLinks, 0, over)
	}
	m.signInMu.Unlock()
	return SignInLink{URL: base + "/sign-in#" + token, ExpiresAt: grant.expires.UTC().Truncate(time.Second)}, nil
}

// takeSignInLink finds the link's grant and removes it, whether or not it
// is still good: a link is used once. Every stored hash is compared,
// without stopping at a match.
func (m *Manager) takeSignInLink(token string) (signInGrant, bool) {
	if !validToken(token) {
		return signInGrant{}, false
	}
	sum := sha256.Sum256([]byte(token))
	m.signInMu.Lock()
	defer m.signInMu.Unlock()
	index := -1
	for i, g := range m.signInLinks {
		if subtle.ConstantTimeCompare(sum[:], g.hash[:]) == 1 {
			index = i
		}
	}
	if index < 0 {
		return signInGrant{}, false
	}
	grant := m.signInLinks[index]
	m.signInLinks = slices.Delete(m.signInLinks, index, index+1)
	return grant, m.now().Before(grant.expires)
}

// stillSignsIn decides on the login as it is now, not as it was at the
// mint: it must exist, be turned on, have finished setup, and still have
// the website.
func (m *Manager) stillSignsIn(g signInGrant) bool {
	customers := m.customers.Load()
	i, found := customers.find(g.username)
	return found && customers.Customers[i].ready() && slices.Contains(customers.Customers[i].Websites, g.accountID)
}

// signInLinkLimiters are the limiters a wrong link uses, as setupLinkLimiters
// for setup links.
func (m *Manager) signInLinkLimiters(r *http.Request) (global, peer *rate.Limiter) {
	if !IsRemote(r) {
		return m.signInLimiter, nil
	}
	addr, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		addr = r.RemoteAddr
	}
	mac := hmac.New(sha256.New, m.bucketKey[:])
	mac.Write([]byte("sign-in-link\x00"))
	mac.Write([]byte(addr))
	return m.remoteSignInLimiter, m.remoteSignInBuckets[binary.BigEndian.Uint16(mac.Sum(nil))%remoteLoginBuckets]
}

// refuseSignInLink answers a wrong link and counts it, as refuseSetupLink.
func (m *Manager) refuseSignInLink(w http.ResponseWriter, r *http.Request) {
	global, peer := m.signInLinkLimiters(r)
	if (peer != nil && peer.Tokens() < 1) || global.Tokens() < 1 {
		retry := "3"
		if peer != nil && peer.Tokens() < 1 {
			retry = "60"
		}
		w.Header().Set("Retry-After", retry)
		WriteError(w, 429, "rate_limited", "Too many tries with a sign-in link that does not work. Wait a minute, then open the panel again from where you started.")
		return
	}
	global.Allow()
	if peer != nil {
		peer.Allow()
	}
	WriteError(w, 404, "sign_in_link_invalid", signInLinkWrong)
}

// finishSignInLink signs the customer in from its link. It needs no session
// and works on the server and over the HTTPS listener, with the exact Origin.
func (m *Manager) finishSignInLink(w http.ResponseWriter, r *http.Request) {
	if !admitted(r) {
		WriteError(w, 403, "local_access_required", "Local operator access required")
		return
	}
	if !sameOrigin(r) {
		WriteError(w, 403, "origin_not_allowed", "Open the sign-in link in the browser at the panel's own address.")
		return
	}
	var input struct {
		Token string `json:"token"`
	}
	if !decodeJSON(w, r, &input, false) {
		return
	}
	grant, ok := m.takeSignInLink(input.Token)
	if !ok || !m.stillSignsIn(grant) {
		m.refuseSignInLink(w, r)
		return
	}
	m.startSession(w, r, grant.username, true, false)
}
