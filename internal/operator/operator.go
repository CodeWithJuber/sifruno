// Package operator signs people in to the panel: with the server's local
// access key, or as an admin or a customer with a password and an
// authenticator code. A customer reaches only its own websites. See README.md.
package operator

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/gofrs/flock"
	"github.com/gorilla/sessions"
	"golang.org/x/time/rate"
	"sifruno/internal/securestate"
)

// signInRequiredMessage answers every 401: it says what happened and what to do.
const signInRequiredMessage = "Sign in to the panel to continue. Your session has ended or was never started."

func writeSignInRequired(w http.ResponseWriter) {
	WriteError(w, 401, "unauthorized", signInRequiredMessage)
}

const (
	cookieName = "sifruno_operator"
	// A session ends after sessionIdle without a request, and at sessionMax in
	// any case. "Keep me signed in on this device" uses keptIdle and keptMax,
	// and its cookie outlives the browser; a normal one ends with it.
	sessionIdle   = 30 * time.Minute
	sessionMax    = 12 * time.Hour
	keptIdle      = 24 * time.Hour
	keptMax       = 7 * 24 * time.Hour
	maxSessions   = 1024
	maxLoginBytes = 2048
	// Customers share the session table with admins, so 64 places are left
	// for admins, and each customer login has at most four sessions (a new
	// sign-in ends that login's oldest). Customers signing in cannot keep an
	// admin out, and one customer with all its people (maxPeople) holds at
	// most 44, so a few cannot keep the others out.
	maxCustomerSessions    = 960
	maxSessionsPerCustomer = 4
)

type Session struct {
	Authenticated bool      `json:"authenticated"`
	CSRFToken     string    `json:"csrf_token,omitempty"`
	ExpiresAt     time.Time `json:"expires_at,omitempty"`
	// Username is set for a password-and-code session, an admin's or a
	// customer's, and empty for a session opened with the local access key.
	Username string `json:"username,omitempty"`
	// Role is "admin" (the access key, an admin) or "customer".
	Role string `json:"role,omitempty"`
	// ViewAs names the customer an admin is viewing the panel as. While it
	// is set the session has only that customer's access.
	ViewAs string `json:"view_as,omitempty"`
	// Person is set for the session of a person a customer added, who
	// reaches that customer's websites and does not manage its people.
	Person bool `json:"person,omitempty"`
	// Reseller is set for the session of a reseller's own login, and of an
	// admin viewing the panel as it: the panel shows its Customers page then
	// (customer_resellers.go).
	Reseller bool `json:"reseller,omitempty"`
	// Routes is set for a restricted session (a customer's, or an admin's
	// while it views as a customer): the API routes it may use, as the API's
	// customer table names them (SetCustomerRoutes). The panel shows only
	// what they allow; the API still decides every request.
	Routes []string `json:"routes,omitempty"`
	// KeptSignedIn is set for a "Keep me signed in on this device" session.
	KeptSignedIn bool `json:"kept_signed_in,omitempty"`
}

type activeSession struct {
	// expires is the hard limit; the idle limit is in deadlineLocked.
	expires      time.Time
	csrf         [32]byte
	managementID string
	created      time.Time
	username     string
	kept         bool
	// customer marks a customer's session; it never changes. viewAs is an
	// admin session viewing the panel as that customer, set and cleared by
	// the view-as routes (viewas.go).
	customer bool
	viewAs   string
}

func (a activeSession) public(csrf string) Session {
	role := "admin"
	if a.customer {
		role = "customer"
	}
	return Session{Authenticated: true, CSRFToken: csrf, ExpiresAt: a.expires, Username: a.username, Role: role, ViewAs: a.viewAs, KeptSignedIn: a.kept}
}

func (a activeSession) idleLimit() time.Duration {
	if a.kept {
		return keptIdle
	}
	return sessionIdle
}

type Manager struct {
	keyPath string
	keyHash [32]byte
	cookies *sessions.CookieStore
	limiter *rate.Limiter
	now     func() time.Time
	// signInLog gets the line of each failed sign-in (signin_log.go); nil
	// writes none.
	signInLog atomic.Pointer[func(string)]
	mu        sync.Mutex
	active    map[string]activeSession
	// seen holds, by session ID under mu, the last request that counted as
	// activity. It is kept outside activeSession because authorizingSessionLocked
	// compares whole entries: one request's activity must not make a parallel
	// request's snapshot look changed.
	seen map[string]time.Time

	// Admin accounts. adminMu guards the file, its cached copy, the login
	// buckets and pending 2FA setups. Lock order is adminMu, then mu, and mu
	// is never held while taking adminMu or touching the disk, so a slow disk
	// cannot stall ordinary session checks.
	dir       string
	adminMu   sync.Mutex
	admins    adminFile
	bucketKey [32]byte
	buckets   [loginBuckets]*rate.Limiter
	// Network sign-ins have their own limits, so traffic from outside can
	// never use up the server's own (the access key is the way back in).
	remoteLimiter *rate.Limiter
	remoteBuckets [remoteLoginBuckets]*rate.Limiter
	pending       map[string]pendingSetup
	dummy         passwordHash
	hashSlots     chan struct{}
	// authenticatorPending holds, by session ID, the new key a signed-in
	// person is moving to (credentials.go), under adminMu.
	authenticatorPending map[string]pendingSetup

	// Customer logins (customers.go). Writers hold adminMu and store a new
	// snapshot; readers, every customer request among them, load one
	// without a lock, so a slow disk never stalls a session check.
	// customerPending holds setup secrets by setup-link hash, under
	// adminMu. Wrong setup links are limited like wrong API tokens.
	customers          atomic.Pointer[customerFile]
	customerPending    map[string]pendingSetup
	setupLimiter       *rate.Limiter
	remoteSetupLimiter *rate.Limiter
	remoteSetupBuckets [remoteLoginBuckets]*rate.Limiter
	publicAddress      atomic.Pointer[string]
	websiteCheck       atomic.Pointer[WebsiteCheck]
	plansCheck         atomic.Pointer[PlansCheck]
	customerRoutes     atomic.Pointer[routeLists]
	loginEnded         atomic.Pointer[func(string)]

	// Sign-in links for a website's customer (sign_in_link.go): held in
	// memory only, under signInMu, and limited like wrong setup links.
	signInMu            sync.Mutex
	signInLinks         []signInGrant
	signInLimiter       *rate.Limiter
	remoteSignInLimiter *rate.Limiter
	remoteSignInBuckets [remoteLoginBuckets]*rate.Limiter

	// Links for a forgotten password (password_reset.go): held in memory
	// only, with the limits on how many go out, under resetMu. Lock order is
	// adminMu, then resetMu, then mu.
	resetMail          atomic.Pointer[PasswordResetMail]
	resetMu            sync.Mutex
	resetGrants        []resetGrant
	resetLogins        map[string]*rate.Limiter
	resetsSent         *rate.Limiter
	resetSlots         chan struct{}
	resetLimiter       *rate.Limiter
	remoteResetLimiter *rate.Limiter
	remoteResetBuckets [remoteLoginBuckets]*rate.Limiter

	// Saved sessions (saved_sessions.go). saveMu orders writes of
	// sessions.json and guards lastSaved and saveDone; lock order is saveMu,
	// then mu, and saveMu is never held with adminMu or tokenMu.
	saveMu      sync.Mutex
	savedKey    [32]byte
	lastSaved   []byte
	loadProblem string
	saveWake    chan struct{}
	saveStop    chan struct{}
	saveDone    chan struct{}
	closeOnce   sync.Once

	// Passkeys (passkeys.go): where they work, set when the panel starts,
	// and the ceremonies in progress, which are under adminMu.
	passkeySites  atomic.Pointer[passkeySites]
	passkeyLogins map[string]pendingPasskeyLogin
	passkeyAdds   map[string]pendingPasskeyAdd

	// API tokens (tokens.go). tokenMu guards the token file, its cached copy
	// and the bearer limiters. It is never held together with adminMu; when
	// a session is rechecked, tokenMu is taken first, then mu.
	tokenMu             sync.Mutex
	tokenKey            [32]byte
	tokens              tokenFile
	bearerLimiter       *rate.Limiter
	remoteBearerLimiter *rate.Limiter
	remoteBearerBuckets [remoteLoginBuckets]*rate.Limiter
}

// Open creates project-owned private state without rotating existing secrets.
// access.key is 43 base64url characters followed by one newline. The key itself
// is never returned by the manager or by an HTTP response.
func Open(dir string) (*Manager, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, errors.New("operator private state unavailable")
	}
	lockPath := filepath.Join(dir, "operator.lock")
	if err := securestate.CheckPath(lockPath); err != nil {
		return nil, errors.New("operator private state unavailable")
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, errors.New("operator private state unavailable")
	}
	lockInfo, err := f.Stat()
	if err != nil || privateHandle(f, lockInfo) != nil {
		f.Close()
		return nil, errors.New("operator private state unavailable")
	}
	if err = f.Close(); err != nil {
		return nil, errors.New("operator private state unavailable")
	}
	lock := flock.New(lockPath)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	locked, err := lock.TryLockContext(ctx, 50*time.Millisecond)
	if err != nil || !locked {
		return nil, errors.New("operator private state unavailable")
	}
	defer lock.Unlock()
	accessPath := filepath.Join(dir, "access.key")
	access, err := privateBytes(accessPath, 44, func() ([]byte, error) {
		v, err := randomToken()
		if err != nil {
			return nil, err
		}
		return []byte(v + "\n"), nil
	})
	if err != nil {
		return nil, errors.New("operator access key unavailable")
	}
	if len(access) != 44 || access[43] != '\n' || !validToken(string(access[:43])) {
		return nil, errors.New("operator access key invalid")
	}
	keys, err := privateBytes(filepath.Join(dir, "session.keys"), 64, func() ([]byte, error) {
		v := make([]byte, 64)
		_, err := rand.Read(v)
		return v, err
	})
	if err != nil {
		return nil, errors.New("operator session keys unavailable")
	}
	admins, err := loadAdmins(dir)
	if err != nil {
		return nil, errors.New("operator admin accounts unavailable")
	}
	customers, err := loadCustomers(dir, admins)
	if err != nil {
		return nil, errors.New("operator customer logins unavailable: " + customersFile + " in the panel's private folder is damaged, has the wrong mode (it must be 0600) or shares a username with an admin. Move it aside and start the panel again; then give the customers new logins")
	}
	// Unknown usernames are checked against this hash so a wrong username
	// costs the same time as a wrong password.
	dummy, err := hashPassword("unknown-user-timing-equalizer")
	if err != nil {
		return nil, errors.New("operator admin accounts unavailable")
	}
	tokenKey, err := privateBytes(filepath.Join(dir, tokensKeyFile), 32, func() ([]byte, error) {
		v := make([]byte, 32)
		_, err := rand.Read(v)
		return v, err
	})
	// The panel does not start without its token files rather than ignore
	// them, as for the other private files. The message says how to recover.
	if err != nil {
		return nil, errors.New("operator API tokens unavailable: " + tokensKeyFile + " in the panel's private folder is damaged or has the wrong mode (it must be 0600, " + "32 bytes). Move " + tokensKeyFile + " and " + tokensFile + " aside and start the panel again; then create new API tokens, because the old ones stop working")
	}
	tokens, err := loadTokens(dir)
	if err != nil {
		return nil, errors.New("operator API tokens unavailable: " + tokensFile + " or " + lookTokensFile + " in the panel's private folder is damaged or has the wrong mode (it must be 0600). Move the damaged one aside and start the panel again; then create new API tokens, because the old ones stop working")
	}
	cookies := sessions.NewCookieStore(keys[:32], keys[32:])
	// The codecs accept a cookie for as long as a kept session can last; the
	// session table decides whether it still opens anything. MaxAge 0 makes a
	// normal session's cookie end with the browser; startSession sets a kept
	// one's Max-Age.
	cookies.MaxAge(int(keptMax.Seconds()))
	cookies.Options = &sessions.Options{Path: "/api/v1", MaxAge: 0, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	m := &Manager{keyPath: accessPath, keyHash: sha256.Sum256(access[:43]), cookies: cookies,
		limiter: rate.NewLimiter(rate.Every(3*time.Second), 20), now: time.Now, active: make(map[string]activeSession), seen: make(map[string]time.Time),
		dir: dir, admins: admins, pending: map[string]pendingSetup{}, dummy: dummy, hashSlots: make(chan struct{}, 2),
		customerPending: map[string]pendingSetup{}, authenticatorPending: map[string]pendingSetup{},
		savedKey: savedSessionsKey(keys), saveWake: make(chan struct{}, 1), saveStop: make(chan struct{}),
		passkeyLogins: map[string]pendingPasskeyLogin{}, passkeyAdds: map[string]pendingPasskeyAdd{}}
	m.customers.Store(&customers)
	// A damaged sessions file does not stop the panel; StartSaving logs why
	// everyone has to sign in again.
	m.loadProblem, m.lastSaved = m.loadSavedSessions(m.savedKey)
	if _, err := rand.Read(m.bucketKey[:]); err != nil {
		return nil, errors.New("operator admin accounts unavailable")
	}
	for i := range m.buckets {
		m.buckets[i] = newAccountLimiter()
	}
	m.remoteLimiter = rate.NewLimiter(rate.Every(3*time.Second), 20)
	for i := range m.remoteBuckets {
		m.remoteBuckets[i] = newAccountLimiter()
	}
	copy(m.tokenKey[:], tokenKey)
	m.tokens = tokens
	m.bearerLimiter = rate.NewLimiter(rate.Every(3*time.Second), 20)
	m.remoteBearerLimiter = rate.NewLimiter(rate.Every(3*time.Second), 20)
	for i := range m.remoteBearerBuckets {
		m.remoteBearerBuckets[i] = newAccountLimiter()
	}
	m.setupLimiter = rate.NewLimiter(rate.Every(3*time.Second), 20)
	m.remoteSetupLimiter = rate.NewLimiter(rate.Every(3*time.Second), 20)
	for i := range m.remoteSetupBuckets {
		m.remoteSetupBuckets[i] = newAccountLimiter()
	}
	m.signInLimiter = rate.NewLimiter(rate.Every(3*time.Second), 20)
	m.remoteSignInLimiter = rate.NewLimiter(rate.Every(3*time.Second), 20)
	for i := range m.remoteSignInBuckets {
		m.remoteSignInBuckets[i] = newAccountLimiter()
	}
	m.resetLogins = map[string]*rate.Limiter{}
	m.resetsSent = rate.NewLimiter(rate.Every(time.Minute), resetsInAll)
	m.resetSlots = make(chan struct{}, resetWorkers)
	m.resetLimiter = rate.NewLimiter(rate.Every(3*time.Second), 20)
	m.remoteResetLimiter = rate.NewLimiter(rate.Every(3*time.Second), 20)
	for i := range m.remoteResetBuckets {
		m.remoteResetBuckets[i] = newAccountLimiter()
	}
	return m, nil
}

func privateBytes(path string, size int64, generate func() ([]byte, error)) ([]byte, error) {
	if err := securestate.CheckPath(path); err != nil {
		return nil, err
	}
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		b, err := generate()
		if err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		st, err := f.Stat()
		if err != nil || privateHandle(f, st) != nil {
			f.Close()
			return nil, errors.New("invalid private file")
		}
		_, writeErr := f.Write(b)
		if writeErr == nil {
			writeErr = f.Sync()
		}
		closeErr := f.Close()
		if writeErr != nil {
			return nil, writeErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		return b, nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() != size || (runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0) {
		return nil, errors.New("invalid private file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) || privateHandle(f, opened) != nil {
		return nil, errors.New("private file changed")
	}
	b, err := io.ReadAll(io.LimitReader(f, size+1))
	if err != nil || int64(len(b)) != size {
		return nil, errors.New("invalid private file")
	}
	return b, nil
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b), err
}
func validToken(s string) bool {
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil && len(s) == 43 && len(b) == 32
}
func (m *Manager) AccessKeyPath() string { return m.keyPath }

// WriteError uses fixed problem details and never includes an input value,
// private filesystem path, cookie, or underlying SDK error.
func WriteError(w http.ResponseWriter, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(struct {
		Type          string `json:"type"`
		Title         string `json:"title"`
		Status        int    `json:"status"`
		Detail        string `json:"detail"`
		Error         string `json:"error"`
		Authenticated bool   `json:"authenticated"`
	}{"about:blank", http.StatusText(status), status, detail, code, false})
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	json.NewEncoder(w).Encode(value)
}

func localRequest(r *http.Request) bool {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return false
	}
	remote, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(remote)
	return ip != nil && ip.IsLoopback()
}

func sameOrigin(r *http.Request) bool {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return r.Header.Get("Origin") == scheme+"://"+r.Host && r.Header.Get("Sec-Fetch-Site") != "cross-site"
}

func (m *Manager) session(r *http.Request) (*sessions.Session, string, activeSession, bool) {
	var cookieBytes int
	for _, value := range r.Header.Values("Cookie") {
		cookieBytes += len(value)
	}
	if cookieBytes > 4096 {
		return nil, "", activeSession{}, false
	}
	s, err := m.cookies.New(r, cookieName)
	if err != nil || s.IsNew {
		return nil, "", activeSession{}, false
	}
	id, idOK := s.Values["id"].(string)
	csrf, csrfOK := s.Values["csrf"].(string)
	expires, expOK := s.Values["expires"].(int64)
	if !idOK || !csrfOK || !expOK || !validToken(id) || !validToken(csrf) {
		return nil, "", activeSession{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked()
	a, ok := m.active[id]
	supplied := sha256.Sum256([]byte(csrf))
	if !ok || a.expires.Unix() != expires || subtle.ConstantTimeCompare(a.csrf[:], supplied[:]) != 1 {
		return nil, "", activeSession{}, false
	}
	return s, id, a, true
}

func (m *Manager) pruneLocked() {
	now := m.now()
	for id, a := range m.active {
		if !now.Before(m.deadlineLocked(id, a)) {
			delete(m.active, id)
		}
	}
	for id := range m.seen {
		if _, ok := m.active[id]; !ok {
			delete(m.seen, id)
		}
	}
}

// deadlineLocked is when a session ends: its idle limit after the last
// activity (its creation until the first), but never after its hard limit.
func (m *Manager) deadlineLocked(id string, a activeSession) time.Time {
	last, ok := m.seen[id]
	if !ok {
		last = a.created
	}
	if idle := last.Add(a.idleLimit()); idle.Before(a.expires) {
		return idle
	}
	return a.expires
}

// Authorize protects every website read. Mutations additionally require an
// exact request Origin and the active session's independent CSRF token. A
// request with an Authorization header is checked as an API token instead
// (tokens.go): a token is not a session, so it needs no cookie, Origin or
// CSRF token.
// The answer is the actor the broker records: see AuthorizePrincipal.
func (m *Manager) Authorize(w http.ResponseWriter, r *http.Request, mutation bool) (string, bool) {
	p, ok := m.AuthorizePrincipal(w, r, mutation)
	return p.Actor, ok
}

// AuthorizePrincipal is Authorize, answering who the request acts for. An API
// token acts as an admin.
func (m *Manager) AuthorizePrincipal(w http.ResponseWriter, r *http.Request, mutation bool) (Principal, bool) {
	if len(r.Header.Values("Authorization")) > 0 {
		if !admitted(r) {
			WriteError(w, 403, "local_access_required", "Local operator access required")
			return Principal{}, false
		}
		return m.authorizeToken(w, r)
	}
	_, id, a, ok := m.checkSession(w, r, mutation)
	if !ok {
		return Principal{}, false
	}
	return m.sessionPrincipal(w, id, a)
}

// authorizeSession admits a session only. The /api/v1/session routes use it
// directly, so an API token never works there.
func (m *Manager) authorizeSession(w http.ResponseWriter, r *http.Request, mutation bool) (string, bool) {
	_, id, a, ok := m.checkSession(w, r, mutation)
	if !ok {
		return "", false
	}
	p, ok := m.sessionPrincipal(w, id, a)
	return p.Actor, ok
}

// checkSession admits a live session cookie: on loopback or the HTTPS
// listener, not an access-key session over the network, and for a mutation
// with the exact Origin and the session's CSRF token. It says nothing about
// what the session may reach; sessionPrincipal does.
func (m *Manager) checkSession(w http.ResponseWriter, r *http.Request, mutation bool) (*sessions.Session, string, activeSession, bool) {
	s, id, a, ok := m.checkSessionOnly(w, r, mutation)
	if ok {
		m.mu.Lock()
		if current, live := m.active[id]; live && current == a {
			m.seen[id] = m.now()
		}
		m.mu.Unlock()
	}
	return s, id, a, ok
}

// checkSessionOnly is checkSession without counting the request as activity.
// GET /api/v1/session uses it: the panel asks it once a minute, and an open
// tab must still go idle.
func (m *Manager) checkSessionOnly(w http.ResponseWriter, r *http.Request, mutation bool) (*sessions.Session, string, activeSession, bool) {
	if !admitted(r) {
		WriteError(w, 403, "local_access_required", "Local operator access required")
		return nil, "", activeSession{}, false
	}
	s, id, a, ok := m.session(r)
	if !ok {
		writeSignInRequired(w)
		return nil, "", activeSession{}, false
	}
	// A session opened with the access key on the server is not accepted over
	// the network, even if its cookie travels there.
	if IsRemote(r) && a.username == "" {
		WriteError(w, 403, "admin_sign_in_required", "Sign in with your admin account. The access key works only on the server itself.")
		return nil, "", activeSession{}, false
	}
	if mutation {
		if !sameOrigin(r) {
			WriteError(w, 403, "origin_not_allowed", "Exact local Origin required")
			return nil, "", activeSession{}, false
		}
		csrf := r.Header.Get("X-CSRF-Token")
		supplied := sha256.Sum256([]byte(csrf))
		if !validToken(csrf) || subtle.ConstantTimeCompare(a.csrf[:], supplied[:]) != 1 || s.Values["csrf"] != csrf {
			WriteError(w, 403, "csrf_invalid", "Valid session CSRF token required")
			return nil, "", activeSession{}, false
		}
	}
	return s, id, a, true
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any, allowEmpty bool) bool {
	return decodeJSONWithin(w, r, target, allowEmpty, maxLoginBytes)
}

// decodeJSONWithin is decodeJSON with its own size bound, for a request that
// carries a list (a customer's websites).
func decodeJSONWithin(w http.ResponseWriter, r *http.Request, target any, allowEmpty bool, limit int) bool {
	ct, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/json" || (params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
		WriteError(w, 415, "invalid_request", "JSON content type required")
		return false
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	defer http.NewResponseController(w).SetReadDeadline(time.Time{})
	b, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
	if err != nil {
		WriteError(w, 400, "invalid_request", "Invalid JSON request")
		return false
	}
	if len(b) > limit {
		WriteError(w, 413, "invalid_request", "Request body too large")
		return false
	}
	trimmed := strings.TrimSpace(string(b))
	if allowEmpty && len(trimmed) == 0 {
		return true
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		WriteError(w, 400, "invalid_request", "JSON object required")
		return false
	}
	if DecodeObject(b, target) != nil {
		WriteError(w, 400, "invalid_request", "Invalid JSON request")
		return false
	}
	return true
}

// DecodeObject strictly decodes a single typed JSON object. Duplicate fields,
// unknown fields, trailing data, and a null root are rejected without exposing
// the decoder's error text. Callers must bound the bytes before calling it.
func DecodeObject(b []byte, target any) error {
	invalid := errors.New("invalid JSON object")
	if !utf8.Valid(b) {
		return invalid
	}
	d := json.NewDecoder(bytes.NewReader(b))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return invalid
	}
	seen := make(map[string]bool)
	for d.More() {
		token, err = d.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] || len(seen) >= 16 {
			return invalid
		}
		seen[key] = true
		var raw json.RawMessage
		if d.Decode(&raw) != nil {
			return invalid
		}
	}
	if token, err = d.Token(); err != nil || token != json.Delim('}') {
		return invalid
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return invalid
	}
	d = json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(target) != nil || d.Decode(&struct{}{}) != io.EOF {
		return invalid
	}
	return nil
}

// Register serves the /api/v1/session routes. Every one refuses a request
// that carries an Authorization header (sessionOnly): sign-in, sessions,
// first-run setup, API tokens, the admins, customer logins, their people and
// setup links,
// viewing as a customer, and passkeys are for a person with a session. Credential
// management added later belongs under this prefix too.
func (m *Manager) Register(mux interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}) {
	for _, route := range []struct {
		pattern string
		handler http.HandlerFunc
	}{
		{"POST /api/v1/session/login", m.signInAttempt(m.login)},
		{"GET /api/v1/session", m.getSession},
		{"POST /api/v1/session/logout", m.logout},
		{"GET /api/v1/session/sessions", m.getSessions},
		{"POST /api/v1/session/sessions/{id}/revoke", m.revokeSession},
		{"POST /api/v1/session/revoke-others", m.revokeOthers},
		{"GET /api/v1/session/setup", m.getSetup},
		{"POST /api/v1/session/setup/totp", m.beginSetup},
		{"POST /api/v1/session/setup/admin", m.finishSetup},
		{"GET /api/v1/session/tokens", m.listTokens},
		{"POST /api/v1/session/tokens", m.createToken},
		{"POST /api/v1/session/tokens/{id}/revoke", m.revokeToken},
		{"GET /api/v1/session/customers", customerRoute(m.askingAdmin, m.listCustomers)},
		{"POST /api/v1/session/customers", customerRoute(m.askingAdmin, m.createCustomer)},
		{"POST /api/v1/session/customers/{username}/websites", customerRoute(m.askingAdmin, m.setCustomerWebsites)},
		{"POST /api/v1/session/customers/{username}/profile", customerRoute(m.askingAdmin, m.setCustomerProfile)},
		{"POST /api/v1/session/customers/{username}/state", customerRoute(m.askingAdmin, m.setCustomerState)},
		{"POST /api/v1/session/customers/{username}/setup-link", customerRoute(m.askingAdmin, m.newCustomerSetupLink)},
		{"POST /api/v1/session/customers/{username}/delete", customerRoute(m.askingAdmin, m.deleteCustomer)},
		{"POST /api/v1/session/customers/{username}/people", customerRoute(m.askingAdmin, m.addPersonForCustomer)},
		{"POST /api/v1/session/customers/{username}/reseller", customerRoute(m.askingAdmin, m.setReseller)},
		{"GET /api/v1/session/my-customers", customerRoute(m.askingReseller, m.listCustomers)},
		{"POST /api/v1/session/my-customers", customerRoute(m.askingReseller, m.createCustomer)},
		{"POST /api/v1/session/my-customers/{username}/websites", customerRoute(m.askingReseller, m.setCustomerWebsites)},
		{"POST /api/v1/session/my-customers/{username}/profile", customerRoute(m.askingReseller, m.setCustomerProfile)},
		{"POST /api/v1/session/my-customers/{username}/state", customerRoute(m.askingReseller, m.setCustomerState)},
		{"POST /api/v1/session/my-customers/{username}/setup-link", customerRoute(m.askingReseller, m.newCustomerSetupLink)},
		{"POST /api/v1/session/my-customers/{username}/delete", customerRoute(m.askingReseller, m.deleteCustomer)},
		{"GET /api/v1/session/people", m.listPeople},
		{"POST /api/v1/session/people/{username}/add", m.addPerson},
		{"POST /api/v1/session/people/{username}/setup-link", m.newPersonSetupLink},
		{"POST /api/v1/session/people/{username}/remove", m.removePerson},
		{"POST /api/v1/session/customer-setup/begin", m.beginCustomerSetup},
		{"POST /api/v1/session/customer-setup/finish", m.finishCustomerSetup},
		{"POST /api/v1/session/sign-in-link/finish", m.finishSignInLink},
		{"GET /api/v1/session/password-reset", m.getPasswordReset},
		{"POST /api/v1/session/password-reset/request", m.requestPasswordReset},
		{"POST /api/v1/session/password-reset/open", m.openPasswordReset},
		{"POST /api/v1/session/password-reset/finish", m.finishPasswordReset},
		{"POST /api/v1/session/view-as", m.beginViewAs},
		{"POST /api/v1/session/view-as/end", m.endViewAs},
		{"POST /api/v1/session/admins/{username}/reset", m.resetAdminSignIn},
		{"GET /api/v1/session/admins", m.listAdmins},
		{"POST /api/v1/session/admins/{username}/add", m.addAdmin},
		{"POST /api/v1/session/admins/{username}/setup-link", m.newAdminSetupLink},
		{"POST /api/v1/session/admins/{username}/reset-sign-in", m.resetOtherAdmin},
		{"POST /api/v1/session/admins/{username}/remove", m.removeAdmin},
		{"POST /api/v1/session/password", m.changePassword},
		{"POST /api/v1/session/authenticator/begin", m.beginAuthenticatorChange},
		{"POST /api/v1/session/authenticator/finish", m.finishAuthenticatorChange},
		{"GET /api/v1/session/passkeys", m.listPasskeys},
		{"POST /api/v1/session/passkeys/begin", m.beginPasskey},
		{"POST /api/v1/session/passkeys/finish", m.finishPasskey},
		{"POST /api/v1/session/passkeys/{id}/remove", m.removePasskey},
		{"GET /api/v1/session/passkey-login", m.getPasskeyLogin},
		{"POST /api/v1/session/passkey-login/begin", m.beginPasskeyLogin},
		{"POST /api/v1/session/passkey-login/finish", m.signInAttempt(m.finishPasskeyLogin)},
	} {
		mux.HandleFunc(route.pattern, sessionOnly(route.handler))
	}
}

func (m *Manager) login(w http.ResponseWriter, r *http.Request) {
	if !admitted(r) {
		WriteError(w, 403, "local_access_required", "Local operator access required")
		return
	}
	if !sameOrigin(r) {
		WriteError(w, 403, "origin_not_allowed", "Exact local Origin required")
		return
	}
	limiter := m.limiter
	if IsRemote(r) {
		limiter = m.remoteLimiter
	}
	if !limiter.Allow() {
		w.Header().Set("Retry-After", "3")
		WriteError(w, 429, "rate_limited", "Login attempt limit reached")
		return
	}
	var input struct {
		AccessKey string `json:"access_key"`
		Username  string `json:"username"`
		Password  string `json:"password"`
		TOTPCode  string `json:"totp_code"`
		// Remember asks for "Keep me signed in on this device".
		Remember bool `json:"remember"`
	}
	if !decodeJSON(w, r, &input, false) {
		return
	}
	username, customer := "", false
	adminFields := input.Username != "" || input.Password != "" || input.TOTPCode != ""
	switch {
	case !adminFields:
		if input.Remember {
			WriteError(w, 400, "invalid_request", "Keep me signed in works with a username, password and code, not with the access key.")
			return
		}
		if IsRemote(r) {
			WriteError(w, 403, "local_access_required", "The access key works only on the server itself. Sign in with your username, password and code.")
			return
		}
		supplied := sha256.Sum256([]byte(input.AccessKey))
		valid := subtle.ConstantTimeCompare(m.keyHash[:], supplied[:]) == 1 && validToken(input.AccessKey)
		if !valid {
			WriteError(w, 401, "unauthorized", "Invalid operator credential")
			return
		}
	case input.AccessKey == "" && input.Username != "" && input.Password != "" && input.TOTPCode != "":
		var ok bool
		if customer, ok = m.passwordLogin(w, r, input.Username, input.Password, input.TOTPCode); !ok {
			return
		}
		username = input.Username
	default:
		WriteError(w, 400, "invalid_request", "Send either the local access key, or a username, password and 6-digit code")
		return
	}
	m.startSession(w, r, username, customer, input.Remember)
}

// canSignInLocked reports whether the admin or customer login is set up and
// turned on now. Called with adminMu held.
func (m *Manager) canSignInLocked(username string, customer bool) bool {
	if customer {
		logins := m.customers.Load()
		i, found := logins.find(username)
		return found && logins.canSignIn(logins.Customers[i])
	}
	i, found := m.admins.find(username)
	return found && m.admins.Admins[i].ready()
}

// sessionRefusal is why nobody was signed in, for WriteError.
type sessionRefusal struct {
	status     int
	code, text string
}

// startSession replaces any session the request carried with a new one, so a
// session ID is never reused across a sign-in. kept is "Keep me signed in on
// this device".
func (m *Manager) startSession(w http.ResponseWriter, r *http.Request, username string, customer, kept bool) {
	if no := m.tryStartSession(w, r, username, customer, kept); no != nil {
		WriteError(w, no.status, no.code, no.text)
	}
}

// tryStartSession is startSession for a caller with an answer of its own to a
// refusal; it has answered the request only when it returns nil.
func (m *Manager) tryStartSession(w http.ResponseWriter, r *http.Request, username string, customer, kept bool) *sessionRefusal {
	_, oldID, _, _ := m.session(r)
	id, err := randomToken()
	if err != nil {
		return &sessionRefusal{503, "operator_unavailable", "Operator session unavailable"}
	}
	csrf, err := randomToken()
	if err != nil {
		return &sessionRefusal{503, "operator_unavailable", "Operator session unavailable"}
	}
	// A reset, a removal or a turn-off of this login may have landed since its
	// password or passkey was checked. Holding adminMu until the session is in
	// the table means that change either refuses it here or ends it with the
	// others.
	if username != "" {
		m.adminMu.Lock()
		defer m.adminMu.Unlock()
		if !m.canSignInLocked(username, customer) {
			return &sessionRefusal{409, "login_changed", loginChanged}
		}
	}
	m.mu.Lock()
	m.pruneLocked()
	managementID, err := m.newManagementIDLocked()
	if err != nil {
		m.mu.Unlock()
		return &sessionRefusal{503, "operator_unavailable", "Operator session unavailable"}
	}
	if oldID != "" {
		delete(m.active, oldID)
	}
	if customer && !m.customerSessionRoomLocked(username) {
		m.mu.Unlock()
		return &sessionRefusal{429, "rate_limited", "Too many people are signed in to this panel right now. Wait a few minutes and sign in again."}
	}
	if len(m.active) >= maxSessions {
		m.mu.Unlock()
		return &sessionRefusal{429, "rate_limited", "Active session limit reached"}
	}
	created := m.now().UTC().Truncate(time.Second)
	limit := sessionMax
	if kept {
		limit = keptMax
	}
	expires := created.Add(limit)
	session := activeSession{expires: expires, csrf: sha256.Sum256([]byte(csrf)), managementID: managementID, created: created, username: username, customer: customer, kept: kept}
	m.active[id] = session
	m.seen[id] = created
	m.mu.Unlock()
	// The sign-in may have replaced the request's old session, or a
	// customer's oldest one.
	m.saveSoon()
	s := sessions.NewSession(m.cookies, cookieName)
	s.Values = map[any]any{"id": id, "csrf": csrf, "expires": expires.Unix()}
	options := *m.cookies.Options
	if kept {
		options.MaxAge = int(keptMax.Seconds())
	}
	options.Secure = r.TLS != nil
	s.Options = &options
	if err := m.cookies.Save(r, w, s); err != nil {
		m.mu.Lock()
		delete(m.active, id)
		m.mu.Unlock()
		return &sessionRefusal{503, "operator_unavailable", "Operator session unavailable"}
	}
	if told, _ := r.Context().Value(signedInKey{}).(func(Principal)); told != nil {
		if p, ok := m.principalFor(session); ok {
			told(p)
		}
	}
	writeJSON(w, m.publicSession(session, csrf))
	return nil
}

// getSession answers who is signed in. Nobody signed in (no session cookie,
// or one that is forged, ended or expired) is an answer, not an error: 200
// with authenticated=false, as a sign-out answers, because the panel asks on
// every visit to the sign-in page and a 401 there showed as a failed request
// in the browser's console. A request from outside is still refused first,
// and a live session goes through the same checks as before.
func (m *Manager) getSession(w http.ResponseWriter, r *http.Request) {
	if admitted(r) {
		if _, _, _, live := m.session(r); !live {
			writeJSON(w, struct {
				Authenticated bool `json:"authenticated"`
			}{false})
			return
		}
	}
	s, id, a, ok := m.checkSessionOnly(w, r, false)
	if !ok {
		return
	}
	if _, ok := m.sessionPrincipal(w, id, a); !ok {
		return
	}
	writeJSON(w, m.publicSession(a, s.Values["csrf"].(string)))
}

func (m *Manager) logout(w http.ResponseWriter, r *http.Request) {
	if _, _, _, ok := m.checkSession(w, r, true); !ok {
		return
	}
	var input struct{}
	if !decodeJSON(w, r, &input, true) {
		return
	}
	s, id, a, ok := m.session(r)
	if !ok {
		writeSignInRequired(w)
		return
	}
	m.mu.Lock()
	if !m.authorizingSessionLocked(id, a) {
		m.mu.Unlock()
		writeSignInRequired(w)
		return
	}
	delete(m.active, id)
	m.mu.Unlock()
	m.saveSoon()
	options := *m.cookies.Options
	options.MaxAge = -1
	options.Secure = r.TLS != nil
	s.Options = &options
	s.Values = map[any]any{}
	if err := m.cookies.Save(r, w, s); err != nil {
		WriteError(w, 503, "operator_unavailable", "Operator session unavailable")
		return
	}
	writeJSON(w, struct {
		Authenticated bool `json:"authenticated"`
	}{false})
}
