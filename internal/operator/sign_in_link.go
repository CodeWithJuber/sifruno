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
// A login an API token made for the website (website_login.go) has not
// been set up when its client first clicks; that click gets a setup link
// instead, which also lives in the address's # and is shown nowhere else.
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
// Setup is true when it is a setup link instead (setupForSignIn).
type SignInLink struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
	Setup     bool      `json:"setup"`
}

type signInGrant struct {
	hash      [32]byte
	username  string
	accountID string
	expires   time.Time
}

// websiteLogins are the logins a link for the website may open. A website of a
// reseller's customer is on the reseller's list too, so one of the two is left
// out. An admin's link is for whoever has the website: the customer, and never
// the reseller, also when the customer is turned off or not set up. An API
// token is a billing system signing its client in, and the client is the
// reseller: it must never land in the login of the reseller's customer. Which
// token asks does not matter. A reseller that was reset, or whose token was
// replaced, is the same client, and its login no longer names that token.
func (f *customerFile) websiteLogins(accountID, tokenID string) []customerRecord {
	var out []customerRecord
	left := map[string]bool{}
	for _, c := range f.Customers {
		if !slices.Contains(c.Websites, accountID) {
			continue
		}
		out = append(out, c)
		switch {
		case c.Under == "":
		case tokenID != "":
			left[c.Username] = true
		default:
			left[c.Under] = true
		}
	}
	return slices.DeleteFunc(out, func(c customerRecord) bool { return left[c.Username] })
}

// MintSignInLink makes a link for the one customer login that has the
// website (websiteLogins), is turned on and has finished setup. With none
// such, a login that the calling API token (tokenID, "" for an admin) made
// and that is still waiting for setup gets a setup link (setupForSignIn).
// The caller has already checked that the website exists.
func (m *Manager) MintSignInLink(accountID, tokenID string) (SignInLink, error) {
	base := ""
	if p := m.publicAddress.Load(); p != nil {
		base = *p
	}
	if base == "" {
		return SignInLink{}, ErrNoPublicAddress
	}
	var usernames []string
	for _, c := range m.customers.Load().websiteLogins(accountID, tokenID) {
		if c.ready() {
			usernames = append(usernames, c.Username)
		}
	}
	switch len(usernames) {
	case 0:
		return m.setupForSignIn(accountID, tokenID, base)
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

// signInSetupLifetime: a setup link made by a click is opened at once, so
// it lasts an hour, not a day; the next click makes another.
const signInSetupLifetime = time.Hour

// setupForSignIn answers a website whose only login this API token made
// (website_login.go) and has not finished setup: a new setup link replaces
// the old one, so the client who clicked sets the login up. Only the token
// that made the login gets it, as only that token adds websites to it. A
// login an admin made, or reset with a new setup link (which forgets the
// token), is left to the admin's own link, and a turned-off one is not
// opened at all.
func (m *Manager) setupForSignIn(accountID, tokenID, base string) (SignInLink, error) {
	if tokenID == "" {
		return SignInLink{}, ErrNoCustomerLogin
	}
	token, link, err := m.newSetupLink()
	if err != nil {
		return SignInLink{}, err
	}
	link.ExpiresAt = m.now().UTC().Truncate(time.Second).Add(signInSetupLifetime)
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next := m.customers.Load().clone()
	index := -1
	for _, c := range next.websiteLogins(accountID, tokenID) {
		if !c.Disabled {
			if index >= 0 {
				return SignInLink{}, ErrSeveralCustomerLogins
			}
			index, _ = next.find(c.Username)
		}
	}
	if index < 0 || next.Customers[index].Setup == nil || next.Customers[index].Token != tokenID {
		return SignInLink{}, ErrNoCustomerLogin
	}
	next.Customers[index].Setup = &link
	if err := saveCustomers(m.dir, next, m.admins); err != nil {
		return SignInLink{}, err
	}
	m.customers.Store(&next)
	m.dropPendingLocked(next.Customers[index].Username)
	return SignInLink{URL: base + "/setup#" + token, ExpiresAt: link.ExpiresAt, Setup: true}, nil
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
