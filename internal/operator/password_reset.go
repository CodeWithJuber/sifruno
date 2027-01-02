package operator

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"net"
	"net/http"
	"slices"
	"time"

	"golang.org/x/time/rate"
)

// A customer who forgot its password chooses a new one from a link the panel
// emails to the address the admin keeps for it. It is off until an admin
// turns it on (internal/resetmail).
//
//   - GET /api/v1/session/password-reset: whether the sign-in page offers it.
//   - POST /api/v1/session/password-reset/request {username}: one answer for
//     every username, so that it tells nobody which logins exist. The login is
//     looked up, and the email sent, after the answer.
//   - POST /api/v1/session/password-reset/open {token}: whose link it is.
//   - POST /api/v1/session/password-reset/finish {token, password, totp_code}:
//     saves the password, ends the login's other sessions and signs it in.
//
// The link is one of two proofs. The other is a current code from the
// authenticator app the login already has, so whoever reads the customer's
// email, or changes the address kept for it, still cannot get in. A lost phone
// therefore stays with the host: only a new setup link connects another app.
// The app and the passkeys stay as they are.
//
// A link goes only to a customer's own login that is set up, turned on and has
// an address. Left out are admins (panelctl admin reset), a person a customer
// added (who has no address; the customer makes a new setup link) and a
// reseller's customer (it is the reseller, not this server, who writes to it).
//
// Nothing is kept on disk: a link lives in memory for an hour, is used once,
// and is gone when the panel restarts. Only its SHA-256 is held. It stops
// working as soon as the login's password is another one, however that came
// about, after maxResetCodes wrong codes, and while this is turned off.

const (
	resetLinkLifetime = time.Hour
	// maxResetLinks bounds the links waiting to be used; past it the oldest
	// is dropped.
	maxResetLinks = 300
	maxResetCodes = 5
	// A login is sent resetsPerLogin links at once and then one every
	// resetEvery, whoever asks; all logins together resetsInAll and then one a
	// minute. Without them anyone who knows a username could fill its mailbox
	// and use up the host's email account. One more comes as soon as a link has
	// run out, so whoever uses up a login's links leaves it one that works.
	resetsPerLogin = 3
	resetEvery     = resetLinkLifetime
	resetsInAll    = 30
	// resetWorkers bounds the requests being handled after their answer.
	resetWorkers = 8

	resetLinkWrong = "This link does not work. It works once and for one hour only, and a newer password or a panel restart ends it. Ask for a new link on the sign-in page."
	resetOff       = "This panel does not send links for a forgotten password. Ask whoever gave you your login for a new setup link."
)

// PasswordReset is a link to email: who it is for and what it opens.
type PasswordReset struct {
	Username string
	// Name is the customer's, when the admin kept one.
	Name      string
	Email     string
	URL       string
	ExpiresAt time.Time
	// Works reports whether the link still opens the page: a late try does not
	// send one that has ended. Nil when there is no link.
	Works func() bool
}

// PasswordResetMail writes the emails (internal/resetmail). SendLink and
// SendChanged wait for the mail server and are never called while a request
// waits for its answer.
type PasswordResetMail interface {
	// Available: an admin turned it on, and there is an account to send from.
	Available() bool
	SendLink(PasswordReset)
	// SendChanged says that the password was changed; URL is the panel's
	// address and ExpiresAt is zero.
	SendChanged(PasswordReset)
	// Skipped says why no link was sent, for the service log.
	Skipped(username, why string)
}

// SetPasswordResetMail has customers choose a new password from an emailed
// link. Without it, or while it is not available, every route refuses.
func (m *Manager) SetPasswordResetMail(mail PasswordResetMail) { m.resetMail.Store(&mail) }

type resetGrant struct {
	hash     [32]byte
	username string
	// password is the one the login had when the link was made.
	password passwordHash
	expires  time.Time
	wrong    int
}

type passwordResetStatus struct {
	Available bool `json:"available"`
}

type passwordResetAccepted struct {
	Accepted bool `json:"accepted"`
}

type passwordResetLink struct {
	Username  string    `json:"username"`
	ExpiresAt time.Time `json:"expires_at"`
}

// resetMailer answers the mail to send through, when a link can go out: the
// panel needs an address of its own, or the link would open nothing on
// another computer.
func (m *Manager) resetMailer() (PasswordResetMail, bool) {
	mail := m.resetMail.Load()
	if mail == nil || *mail == nil || m.PublicAddress() == "" || !(*mail).Available() {
		return nil, false
	}
	return *mail, true
}

// canReset answers the customer's own login that a link may be made for.
func (f *customerFile) canReset(username string) (customerRecord, bool) {
	i, found := f.find(username)
	if !found {
		return customerRecord{}, false
	}
	c := f.Customers[i]
	return c, c.Of == "" && c.Under == "" && f.canSignIn(c)
}

func (m *Manager) getPasswordReset(w http.ResponseWriter, r *http.Request) {
	if !admitted(r) {
		WriteError(w, 403, "local_access_required", "Local operator access required")
		return
	}
	_, available := m.resetMailer()
	writeJSON(w, passwordResetStatus{Available: available})
}

func resetAdmitted(w http.ResponseWriter, r *http.Request) bool {
	if !admitted(r) {
		WriteError(w, 403, "local_access_required", "Local operator access required")
		return false
	}
	if !sameOrigin(r) {
		WriteError(w, 403, "origin_not_allowed", "Open this page in the browser at the panel's own address.")
		return false
	}
	return true
}

// resetLimiters are the limiters a request for a link and a wrong link use, as
// setupLinkLimiters for setup links.
func (m *Manager) resetLimiters(r *http.Request) (global, peer *rate.Limiter) {
	if !IsRemote(r) {
		return m.resetLimiter, nil
	}
	addr, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		addr = r.RemoteAddr
	}
	mac := hmac.New(sha256.New, m.bucketKey[:])
	mac.Write([]byte("password-reset\x00"))
	mac.Write([]byte(addr))
	return m.remoteResetLimiter, m.remoteResetBuckets[binary.BigEndian.Uint16(mac.Sum(nil))%remoteLoginBuckets]
}

// takeResetTry uses one try, or answers the request and returns false when
// none is left.
func (m *Manager) takeResetTry(w http.ResponseWriter, r *http.Request) bool {
	global, peer := m.resetLimiters(r)
	switch {
	case peer != nil && !peer.Allow():
		w.Header().Set("Retry-After", "60")
	case !global.Allow():
		w.Header().Set("Retry-After", "3")
	default:
		return true
	}
	WriteError(w, 429, "rate_limited", "Too many tries for a new password. Wait a minute, then try again.")
	return false
}

// requestPasswordReset answers the same for every username, and before it
// looks at any, so neither the words nor the time say whether it exists.
func (m *Manager) requestPasswordReset(w http.ResponseWriter, r *http.Request) {
	if !resetAdmitted(w, r) {
		return
	}
	var input struct {
		Username string `json:"username"`
	}
	if !decodeJSON(w, r, &input, false) {
		return
	}
	mail, available := m.resetMailer()
	if !available {
		WriteError(w, 409, "password_reset_off", resetOff)
		return
	}
	if !m.takeResetTry(w, r) {
		return
	}
	select {
	case m.resetSlots <- struct{}{}:
		go func() {
			defer func() { <-m.resetSlots }()
			m.sendPasswordReset(mail, input.Username)
		}()
	default:
		mail.Skipped("", "too many requests were being handled at once")
	}
	writeJSON(w, passwordResetAccepted{Accepted: true})
}

// sendPasswordReset makes and sends a link, when the login may have one.
func (m *Manager) sendPasswordReset(mail PasswordResetMail, username string) {
	c, ok := m.customers.Load().canReset(username)
	if !ok {
		return
	}
	if c.Email == "" {
		mail.Skipped(c.Username, "no email address is kept for it")
		return
	}
	token, err := randomToken()
	if err != nil {
		mail.Skipped(c.Username, "the link could not be made")
		return
	}
	now := m.now()
	grant := resetGrant{hash: sha256.Sum256([]byte(token)), username: c.Username, password: *c.Password, expires: now.Add(resetLinkLifetime)}
	m.resetMu.Lock()
	allowed := m.allowResetLocked(c.Username, now)
	if allowed {
		m.resetGrants = slices.DeleteFunc(m.resetGrants, func(g resetGrant) bool { return !now.Before(g.expires) })
		m.resetGrants = append(m.resetGrants, grant)
		if over := len(m.resetGrants) - maxResetLinks; over > 0 {
			m.resetGrants = slices.Delete(m.resetGrants, 0, over)
		}
	}
	m.resetMu.Unlock()
	if !allowed {
		mail.Skipped(c.Username, "too many links were asked for")
		return
	}
	mail.SendLink(PasswordReset{Username: c.Username, Name: c.Name, Email: c.Email, URL: m.PublicAddress() + "/new-password#" + token, ExpiresAt: grant.expires.UTC().Truncate(time.Second), Works: func() bool {
		_, ok := m.findReset(token)
		return ok
	}})
}

// allowResetLocked counts a link against the login's limit, then against the
// one for all. Called with resetMu held.
func (m *Manager) allowResetLocked(username string, now time.Time) bool {
	for name, l := range m.resetLogins {
		if l.TokensAt(now) >= resetsPerLogin {
			delete(m.resetLogins, name)
		}
	}
	login := m.resetLogins[username]
	if login == nil {
		login = rate.NewLimiter(rate.Every(resetEvery), resetsPerLogin)
		m.resetLogins[username] = login
	}
	// A link that the limit for all stops is not taken from the login's own.
	return m.resetsSent.TokensAt(now) >= 1 && login.AllowN(now, 1) && m.resetsSent.AllowN(now, 1)
}

// findResetLocked finds the link a secret opens, while it still works: not run
// out, and for a login that may have one and whose password is still the one it
// was made for. Every stored hash is compared, without stopping at a match.
// Called with resetMu held.
func (m *Manager) findResetLocked(token string) (index int, ok bool) {
	if !validToken(token) {
		return -1, false
	}
	sum := sha256.Sum256([]byte(token))
	index = -1
	for i, g := range m.resetGrants {
		if subtle.ConstantTimeCompare(sum[:], g.hash[:]) == 1 {
			index = i
		}
	}
	if index < 0 || !m.now().Before(m.resetGrants[index].expires) {
		return -1, false
	}
	c, may := m.customers.Load().canReset(m.resetGrants[index].username)
	return index, may && *c.Password == m.resetGrants[index].password
}

func (m *Manager) findReset(token string) (resetGrant, bool) {
	m.resetMu.Lock()
	defer m.resetMu.Unlock()
	i, ok := m.findResetLocked(token)
	if !ok {
		return resetGrant{}, false
	}
	return m.resetGrants[i], true
}

// refuseResetLink answers a wrong link and counts it. A link that works is
// never refused for the limit.
func (m *Manager) refuseResetLink(w http.ResponseWriter, r *http.Request) {
	if m.takeResetTry(w, r) {
		WriteError(w, 404, "reset_link_invalid", resetLinkWrong)
	}
}

func (m *Manager) openPasswordReset(w http.ResponseWriter, r *http.Request) {
	if !resetAdmitted(w, r) {
		return
	}
	var input struct {
		Token string `json:"token"`
	}
	if !decodeJSON(w, r, &input, false) {
		return
	}
	if _, available := m.resetMailer(); !available {
		WriteError(w, 409, "password_reset_off", resetOff)
		return
	}
	grant, ok := m.findReset(input.Token)
	if !ok {
		m.refuseResetLink(w, r)
		return
	}
	writeJSON(w, passwordResetLink{Username: grant.username, ExpiresAt: grant.expires.UTC().Truncate(time.Second)})
}

// finishPasswordReset saves the new password once the link and a code from the
// login's own app are both right.
func (m *Manager) finishPasswordReset(w http.ResponseWriter, r *http.Request) {
	if !resetAdmitted(w, r) {
		return
	}
	var input struct {
		Token    string `json:"token"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if !decodeJSON(w, r, &input, false) {
		return
	}
	if _, available := m.resetMailer(); !available {
		WriteError(w, 409, "password_reset_off", resetOff)
		return
	}
	grant, ok := m.findReset(input.Token)
	if !ok {
		m.refuseResetLink(w, r)
		return
	}
	if problem := passwordProblem(grant.username, input.Password); problem != "" {
		WriteError(w, 422, "invalid_password", problem)
		return
	}
	// A try here is a try to sign in, and takes one from the same limit.
	m.adminMu.Lock()
	allowed := m.loginBucket(grant.username, r).Allow()
	m.adminMu.Unlock()
	if !allowed {
		w.Header().Set("Retry-After", "60")
		WriteError(w, 429, "rate_limited", "Too many tries for this login. Wait a minute and try again.")
		return
	}
	if !m.acquireHash(r) {
		WriteError(w, 503, "operator_unavailable", "The change was interrupted. Try again.")
		return
	}
	password, err := hashPassword(input.Password)
	m.releaseHash()
	if err != nil {
		WriteError(w, 503, "operator_unavailable", "The password could not be changed right now. Try again in a minute.")
		return
	}
	changed, ok := m.saveReset(w, r, input.Token, password, input.TOTPCode)
	if !ok {
		return
	}
	if mail := m.resetMail.Load(); mail != nil && *mail != nil && changed.Email != "" {
		go (*mail).SendChanged(PasswordReset{Username: changed.Username, Name: changed.Name, Email: changed.Email, URL: m.PublicAddress()})
	}
	// The password is saved and the link used up, whatever stops the session.
	if no := m.tryStartSession(w, r, changed.Username, true, false); no != nil {
		WriteError(w, 409, "password_changed", "Your new password is saved, but this browser could not be signed in just now.")
	}
}

// saveReset decides on the link and the login as they are now, for both may
// have changed while the password was hashed, and answers the request when it
// fails. Lock order: adminMu, then resetMu.
func (m *Manager) saveReset(w http.ResponseWriter, r *http.Request, token string, password passwordHash, code string) (customerRecord, bool) {
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	m.resetMu.Lock()
	defer m.resetMu.Unlock()
	at, ok := m.findResetLocked(token)
	if !ok {
		m.refuseResetLink(w, r)
		return customerRecord{}, false
	}
	username := m.resetGrants[at].username
	next := m.customers.Load().clone()
	i, _ := next.find(username)
	c := &next.Customers[i]
	step, valid := verifyTOTP(c.TOTP.Secret, code, m.now(), c.TOTP.LastStep)
	if !valid {
		m.resetGrants[at].wrong++
		if m.resetGrants[at].wrong >= maxResetCodes {
			m.resetGrants = slices.Delete(m.resetGrants, at, at+1)
			WriteError(w, 404, "reset_link_invalid", "That code did not match either, and after 5 wrong codes a link stops working. Ask for a new link on the sign-in page. If the app is not on your phone any more, ask whoever gave you your login for a new setup link.")
			return customerRecord{}, false
		}
		WriteError(w, 422, "invalid_code", "That code did not match. Use the entry for this panel in your authenticator app, check that your phone's clock is right, and enter the newest code.")
		return customerRecord{}, false
	}
	c.Password, c.TOTP.LastStep = &password, step
	if err := saveCustomers(m.dir, next, m.admins); err != nil {
		WriteError(w, 503, "operator_unavailable", "The new password could not be saved on the server, so the old one still works. Try again; if it keeps failing, tell whoever gave you your login.")
		return customerRecord{}, false
	}
	m.customers.Store(&next)
	m.resetGrants = slices.DeleteFunc(m.resetGrants, func(g resetGrant) bool { return g.username == username })
	m.endLoginsLocked([]string{username}, false)
	return *c, true
}
