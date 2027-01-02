package operator

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/time/rate"
)

// API tokens let a program, such as the WHMCS module, call the panel API
// without a browser session. An admin token has the access an admin session
// has on every route Authorize guards; a websites token only the routes in
// websitesTokenRoutes; a look token only the one reading in lookTokenRoutes,
// which another Sifruno's Servers page makes. None has any on /api/v1/session/...: a token cannot
// sign in, list or end sessions, run setup, or create, list or revoke tokens.
// A token is not a session: no cookie, no CSRF token, no Origin check.
//
// A token is "sfr_" and 43 base64url characters (32 bytes from crypto/rand).
// It appears once, in the create response. tokens.json keeps an HMAC-SHA256
// of it, keyed with tokens.key (32 random bytes beside admins.json). The token
// already carries 256 random bits, so a keyed hash is enough; a slow password
// hash would only slow every API call. tokens.json follows admins.json: 0600,
// at most 64 KiB, written atomically.
//
// Look tokens are kept in a file of their own, look-tokens.json, written the
// same way. A release from before them refuses a token file that names a scope
// it does not know, and does not start; it never reads this one, so going back
// to it leaves the panel running and the look tokens refused.

const (
	tokensFile       = "tokens.json"
	tokensKeyFile    = "tokens.key"
	lookTokensFile   = "look-tokens.json"
	maxTokensBytes   = 64 << 10
	maxTokens        = 32
	maxTokenName     = 64 // characters
	tokenPrefix      = "sfr_"
	apiTokenLength   = len(tokenPrefix) + 43
	shownPrefixChars = 6 // of the random part: 36 of its 256 bits, shown in the list
	defaultTokenDays = 90
	maxTokenDays     = 365
	// The last-used time is saved at most once a minute per token, so a busy
	// client does not turn every request into a disk write.
	lastUsedStep = time.Minute
)

var shownPrefixPattern = regexp.MustCompile(`^sfr_[A-Za-z0-9_-]{6}$`)

// A token's scope. A record written before scopes existed has none and is an
// admin token, as it always was.
const (
	scopeAdmin    = "admin"
	scopeWebsites = "websites"
	// scopeWebsitesSignIn is websites plus the sign-in link route. A link
	// opens a customer session with that customer's full access, which is
	// more than the websites routes give, so it is a scope of its own that
	// nothing grants by default.
	scopeWebsitesSignIn = "websites_sign_in"
	// scopeLook reads what another panel's Servers page shows, and nothing
	// else: the token is kept on another server.
	scopeLook = "look"
)

// lookTokenRoutes are the only requests a look token may make. Its answer
// (internal/api/look.go) holds no secret, no customer, no path and no log
// line. A route added here leaves this server with every look token. An AI
// assistant may read it too (assistantTokenRoutes).
var lookTokenRoutes = []struct{ method, path string }{
	{http.MethodGet, "/api/v1/look"},
}

// websitesTokenRoutes are the only requests a websites token may make: the
// calls the WHMCS module makes (integrations/whmcs/modules/servers/sifruno).
// Methods and paths match exactly; {id} is a hosting account or job ID, 32
// lowercase hex characters. Anything else is refused.
var websitesTokenRoutes = []struct{ method, path string }{
	{http.MethodGet, "/api/v1/websites/sites"},
	{http.MethodGet, "/api/v1/websites/sites/{id}"},
	{http.MethodPost, "/api/v1/websites/sites/{id}/state"},
	{http.MethodPost, "/api/v1/websites/sites/{id}/php"},
	{http.MethodPost, "/api/v1/websites/sites/{id}/disk"},
	{http.MethodPost, "/api/v1/websites/sites/{id}/delete"},
	{http.MethodGet, "/api/v1/websites/jobs/{id}"},
	{http.MethodPost, "/api/v1/websites/wordpress"},
	{http.MethodPost, "/api/v1/websites/sites/{id}/plan"},
}

// signInTokenRoutes are the requests a websites_sign_in token may make on
// top of websitesTokenRoutes: the website's sign-in link, and the customer
// login its client signs in with (website_login.go).
var signInTokenRoutes = []struct{ method, path string }{
	{http.MethodPost, "/api/v1/websites/sites/{id}/sign-in-link"},
	{http.MethodPost, "/api/v1/websites/sites/{id}/customer-login"},
}

// assistantTokenRoutes is where an AI assistant connects (internal/mcp), while
// an admin has that turned on; a token of any scope may. It opens nothing by
// itself: each thing an assistant asks there is a request of its own, a GET of
// one of the routes above or another of the API, made with the same token
// through this same check.
var assistantTokenRoutes = []struct{ method, path string }{
	{http.MethodPost, "/mcp"},
}

// websitesTokenAllowed reports whether a websites token may make the request.
func websitesTokenAllowed(method, path string) bool {
	return routeListed(websitesTokenRoutes, method, path)
}

func routeListed(routes []struct{ method, path string }, method, path string) bool {
	segments := strings.Split(path, "/")
	for _, route := range routes {
		if route.method == method && routeMatches(strings.Split(route.path, "/"), segments) {
			return true
		}
	}
	return false
}

// scopeAllows reports whether a token of this scope may make the request.
// An admin token may make any request that reaches here; a scope this does
// not know may make none.
func scopeAllows(scope, method, path string) bool {
	switch scope {
	case scopeAdmin:
		return true
	case scopeLook:
		return routeListed(lookTokenRoutes, method, path) || routeListed(assistantTokenRoutes, method, path)
	case scopeWebsites:
		return websitesTokenAllowed(method, path) || routeListed(assistantTokenRoutes, method, path)
	case scopeWebsitesSignIn:
		return websitesTokenAllowed(method, path) || routeListed(signInTokenRoutes, method, path) || routeListed(assistantTokenRoutes, method, path)
	}
	return false
}

func routeMatches(pattern, segments []string) bool {
	if len(pattern) != len(segments) {
		return false
	}
	for i, want := range pattern {
		if want == "{id}" && !accountIDPattern.MatchString(segments[i]) || want != "{id}" && want != segments[i] {
			return false
		}
	}
	return true
}

type tokenRecord struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Hash       string     `json:"hash"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	// Scope is empty in a record from before scopes, which is an admin token.
	// A new record always names it, so an older panel refuses the file
	// instead of reading a websites token as an admin one.
	Scope string `json:"scope,omitempty"`
}

func (t tokenRecord) scope() string {
	if t.Scope == "" {
		return scopeAdmin
	}
	return t.Scope
}

type tokenFile struct {
	Version int           `json:"version"`
	Tokens  []tokenRecord `json:"tokens"`
}

// APIToken is what the panel shows about a token: never the token or its hash.
type APIToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	Expired    bool       `json:"expired"`
	Scope      string     `json:"scope"`
}

type TokenList struct {
	Items    []APIToken `json:"items"`
	Capacity int        `json:"capacity"`
}

// CreatedToken is the create response, the only place the token appears.
type CreatedToken struct {
	APIToken
	Token string `json:"token"`
}

func (t tokenRecord) public(now time.Time) APIToken {
	out := APIToken{ID: t.ID, Name: t.Name, Prefix: t.Prefix, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt, Expired: !now.Before(t.ExpiresAt), Scope: t.scope()}
	if t.LastUsedAt != nil {
		used := *t.LastUsedAt
		out.LastUsedAt = &used
	}
	return out
}

// tokenNameProblem returns a sentence for the person naming the token, or ""
// when the name is acceptable. Names are shown in the panel, so control and
// formatting characters (which can reorder text) are refused.
func tokenNameProblem(name string) string {
	switch {
	case !utf8.ValidString(name) || strings.TrimSpace(name) == "":
		return "Give the token a name that says where it is used, such as WHMCS."
	case utf8.RuneCountInString(name) > maxTokenName:
		return "Use a name of at most 64 characters."
	case name != strings.TrimSpace(name):
		return "Remove the spaces at the start and end of the name."
	}
	for _, c := range name {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
			return "Remove line breaks, tabs and other invisible characters from the name."
		}
	}
	return ""
}

// Names are unique regardless of case, so the list is never ambiguous.
func tokenNameKey(name string) string { return strings.ToLower(name) }

func (f tokenFile) validate() error {
	if f.Version != 1 || len(f.Tokens) > maxTokens {
		return errors.New("unsupported token file")
	}
	ids, names, hashes := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, t := range f.Tokens {
		hash, err := base64.RawStdEncoding.Strict().DecodeString(t.Hash)
		if !validManagementID(t.ID) || ids[t.ID] || tokenNameProblem(t.Name) != "" || names[tokenNameKey(t.Name)] ||
			!shownPrefixPattern.MatchString(t.Prefix) || err != nil || len(hash) != sha256.Size || hashes[t.Hash] ||
			t.CreatedAt.IsZero() || !t.ExpiresAt.After(t.CreatedAt) || t.ExpiresAt.Sub(t.CreatedAt) > maxTokenDays*24*time.Hour ||
			(t.LastUsedAt != nil && t.LastUsedAt.IsZero()) || (t.Scope != "" && t.Scope != scopeAdmin && t.Scope != scopeWebsites && t.Scope != scopeWebsitesSignIn && t.Scope != scopeLook) {
			return errors.New("invalid token record")
		}
		ids[t.ID], names[tokenNameKey(t.Name)], hashes[t.Hash] = true, true, true
	}
	return nil
}

// loadTokens reads both token files as one list. Each file is checked on its
// own: a release without look tokens may have given one of its tokens a name a
// look token has, and that must not stop the panel.
func loadTokens(dir string) (tokenFile, error) {
	out := tokenFile{Version: 1, Tokens: []tokenRecord{}}
	for _, look := range []bool{false, true} {
		var one tokenFile
		found, err := readPrivateJSON(dir, tokenFileName(look), maxTokensBytes, &one)
		if err != nil {
			return tokenFile{}, err
		}
		if !found {
			continue
		}
		if err := one.validate(); err != nil {
			return tokenFile{}, err
		}
		for _, t := range one.Tokens {
			if (t.Scope == scopeLook) != look {
				return tokenFile{}, errors.New("a token in the wrong file")
			}
		}
		out.Tokens = append(out.Tokens, one.Tokens...)
	}
	return out, nil
}

func tokenFileName(look bool) string {
	if look {
		return lookTokensFile
	}
	return tokensFile
}

// saveTokenFile writes the one file that holds the look tokens, or the one
// that holds the others, from the whole list. A change touches one record, so
// one file, and each write is atomic.
func saveTokenFile(dir string, all tokenFile, look bool) error {
	file := tokenFile{Version: 1, Tokens: []tokenRecord{}}
	for _, t := range all.Tokens {
		if (t.Scope == scopeLook) == look {
			file.Tokens = append(file.Tokens, t)
		}
	}
	if err := file.validate(); err != nil {
		return err
	}
	return writePrivateJSON(dir, tokenFileName(look), maxTokensBytes, file)
}

func (m *Manager) tokenHash(token string) []byte {
	mac := hmac.New(sha256.New, m.tokenKey[:])
	mac.Write([]byte(token))
	return mac.Sum(nil)
}

// validAPIToken checks the shape only: "sfr_" and 43 strict base64url
// characters that decode to 32 bytes.
func validAPIToken(s string) bool {
	return len(s) == apiTokenLength && strings.HasPrefix(s, tokenPrefix) && validToken(s[len(tokenPrefix):])
}

// bearerToken reads exactly one "Authorization: Bearer <token>" header. The
// scheme name is case-insensitive (RFC 9110); anything else is not a token.
func bearerToken(r *http.Request) (string, bool) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	scheme, token, found := strings.Cut(values[0], " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || !validAPIToken(token) {
		return "", false
	}
	return token, true
}

// sessionOnly keeps API tokens off every /api/v1/session route.
func sessionOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Values("Authorization")) > 0 {
			WriteError(w, 403, "token_not_allowed", "An API token cannot sign in, manage sessions or manage tokens. Sign in to the panel in a browser to do this.")
			return
		}
		next(w, r)
	}
}

// Failed bearer attempts are limited the way sign-ins are, with their own
// limiters, so bad tokens cannot use up sign-in attempts or the reverse. On
// the server: a 20-attempt burst refilling every 3 seconds. Over the network:
// a separate burst of the same size, plus 5 attempts per caller IP refilling
// one a minute, so one outside address cannot lock out the others. Only a
// failure uses an attempt, and only a failure is refused while a limit is
// used up: a valid token is always admitted (see authorizeToken). Called
// with tokenMu held.
func (m *Manager) bearerLimiters(r *http.Request) (global, peer *rate.Limiter) {
	if !IsRemote(r) {
		return m.bearerLimiter, nil
	}
	addr, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		addr = r.RemoteAddr
	}
	mac := hmac.New(sha256.New, m.bucketKey[:])
	mac.Write([]byte("bearer\x00"))
	mac.Write([]byte(addr))
	return m.remoteBearerLimiter, m.remoteBearerBuckets[binary.BigEndian.Uint16(mac.Sum(nil))%remoteLoginBuckets]
}

// scopeWords names a restricted scope as the panel's token screen does.
var scopeWords = map[string]string{
	scopeWebsites:       "Websites only, which covers what the WHMCS module does",
	scopeWebsitesSignIn: "Websites and client sign-in, which covers what the WHMCS module does, signing a website's customer in and making that customer's login",
	scopeLook:           "Look only, which covers what another Sifruno's Servers page reads",
}

// authorizeToken admits a request that carries an Authorization header. Every
// wrong, expired or revoked token gets the same answer, so a response does not
// reveal whether a token ever existed.
func (m *Manager) authorizeToken(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	if _, err := r.Cookie(cookieName); err == nil {
		WriteError(w, 400, "invalid_request", "The request carried both an API token and a panel session cookie. Send only the token: remove the cookie from the API client.")
		return Principal{}, false
	}
	// Remote already requires TLS. This keeps tokens off any plain-HTTP
	// listener other than loopback, should one ever be added.
	if !localRequest(r) && r.TLS == nil {
		WriteError(w, 403, "https_required", "API tokens work only over HTTPS or on the server itself. Use the panel's https:// address.")
		return Principal{}, false
	}
	m.tokenMu.Lock()
	defer m.tokenMu.Unlock()
	now := m.now()
	index := -1
	if token, ok := bearerToken(r); ok {
		sum := m.tokenHash(token)
		// Compare with every record, without stopping at a match.
		for i, t := range m.tokens.Tokens {
			stored, err := base64.RawStdEncoding.Strict().DecodeString(t.Hash)
			if err == nil && subtle.ConstantTimeCompare(sum, stored) == 1 {
				index = i
			}
		}
	}
	// A valid token is admitted whatever the failure limits say. The limits
	// slow down guessing, and a 256-bit token cannot be guessed, so holding
	// back a valid one adds no safety; it would only let anyone who can send
	// wrong tokens, such as a customer's script on this server, lock out the
	// real clients.
	if index >= 0 && now.Before(m.tokens.Tokens[index].ExpiresAt) {
		m.recordTokenUseLocked(index, now)
		token := m.tokens.Tokens[index]
		if !scopeAllows(token.scope(), r.Method, r.URL.Path) {
			WriteError(w, 403, "token_scope", "This API token cannot use this part of the panel API: its access is "+scopeWords[token.scope()]+". If the program needs more, create a token with other access under Security › API tokens: Full admin access, or Websites and client sign-in.")
			return Principal{}, false
		}
		return Principal{Actor: "local-operator", TokenID: token.ID, TokenName: token.Name, LookToken: token.scope() == scopeLook, scope: token.scope()}, true
	}
	global, peer := m.bearerLimiters(r)
	if (peer != nil && peer.Tokens() < 1) || global.Tokens() < 1 {
		retry := "3"
		if peer != nil && peer.Tokens() < 1 {
			retry = "60"
		}
		w.Header().Set("Retry-After", retry)
		WriteError(w, 429, "rate_limited", "Too many requests with a wrong API token. Wait a minute, check the token in the API client, and try again.")
		return Principal{}, false
	}
	global.Allow()
	if peer != nil {
		peer.Allow()
	}
	w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
	WriteError(w, 401, "invalid_token", "The API token was not accepted. It may be mistyped, expired or revoked. Create a new token under Security, API tokens, and put it in the API client.")
	return Principal{}, false
}

// recordTokenUseLocked saves the last-used time, at most once a minute per
// token. A failed write does not refuse the request: the token is valid, and
// it must not stop working because a timestamp could not be saved. The new
// time is kept in memory and goes to disk with the next write that succeeds.
func (m *Manager) recordTokenUseLocked(index int, now time.Time) {
	used := now.UTC().Truncate(time.Second)
	if last := m.tokens.Tokens[index].LastUsedAt; last != nil && !used.Before(*last) && used.Sub(*last) < lastUsedStep {
		return
	}
	next := tokenFile{Version: 1, Tokens: append([]tokenRecord(nil), m.tokens.Tokens...)}
	next.Tokens[index].LastUsedAt = &used
	_ = saveTokenFile(m.dir, next, next.Tokens[index].Scope == scopeLook) // see above: the in-memory copy carries the time.
	m.tokens = next
}

// newTokenIDLocked returns a public handle, as for sessions. Called with
// tokenMu held.
func (m *Manager) newTokenIDLocked() (string, error) {
	for attempt := 0; attempt < 4; attempt++ {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		id := hex.EncodeToString(b[:])
		taken := false
		for _, t := range m.tokens.Tokens {
			taken = taken || t.ID == id
		}
		if !taken {
			return id, nil
		}
	}
	return "", errors.New("token handle unavailable")
}

// stillActiveLocked rechecks the session that authorized a change, after the
// body was read (lock order tokenMu, then mu).
func (m *Manager) stillActiveLocked(id string, a activeSession) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.authorizingSessionLocked(id, a)
}

func (m *Manager) listTokens(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := m.managementAuthorization(w, r, false); !ok {
		return
	}
	now := m.now()
	m.tokenMu.Lock()
	// More than maxTokens only after a release without look tokens filled
	// its own file and this one came back.
	out := TokenList{Items: make([]APIToken, 0, len(m.tokens.Tokens)), Capacity: max(maxTokens, len(m.tokens.Tokens))}
	for _, t := range m.tokens.Tokens {
		out.Items = append(out.Items, t.public(now))
	}
	m.tokenMu.Unlock()
	sort.Slice(out.Items, func(i, j int) bool {
		if out.Items[i].CreatedAt.Equal(out.Items[j].CreatedAt) {
			return out.Items[i].ID < out.Items[j].ID
		}
		return out.Items[i].CreatedAt.After(out.Items[j].CreatedAt)
	})
	writeJSON(w, out)
}

func (m *Manager) createToken(w http.ResponseWriter, r *http.Request) {
	id, a, ok := m.managementAuthorization(w, r, true)
	if !ok {
		return
	}
	var input struct {
		Name          string  `json:"name"`
		ExpiresInDays *int    `json:"expires_in_days"`
		Scope         *string `json:"scope"`
	}
	if !decodeJSON(w, r, &input, false) {
		return
	}
	if problem := tokenNameProblem(input.Name); problem != "" {
		WriteError(w, 422, "invalid_token_name", problem)
		return
	}
	days := defaultTokenDays
	if input.ExpiresInDays != nil {
		days = *input.ExpiresInDays
	}
	if days < 1 || days > maxTokenDays {
		WriteError(w, 422, "invalid_expiry", "Choose an expiry from 1 to 365 days. A token cannot last longer than a year.")
		return
	}
	// Left out means admin, so programs written before scopes keep working.
	scope := scopeAdmin
	if input.Scope != nil {
		scope = *input.Scope
	}
	if scope != scopeAdmin && scope != scopeWebsites && scope != scopeWebsitesSignIn && scope != scopeLook {
		WriteError(w, 422, "invalid_scope", "Choose the token's access: websites (Websites only, for WHMCS), websites_sign_in (Websites and client sign-in, for WHMCS), look (Look only, for another Sifruno's Servers page) or admin (Full admin access).")
		return
	}
	secret, err := randomToken()
	if err != nil {
		WriteError(w, 503, "operator_unavailable", "The token could not be made right now. Try again.")
		return
	}
	token := tokenPrefix + secret
	m.tokenMu.Lock()
	defer m.tokenMu.Unlock()
	if len(m.tokens.Tokens) >= maxTokens {
		WriteError(w, 409, "token_limit", "This panel already has 32 API tokens, the most it keeps. Revoke one you no longer use, then try again.")
		return
	}
	for _, t := range m.tokens.Tokens {
		if tokenNameKey(t.Name) == tokenNameKey(input.Name) {
			WriteError(w, 409, "token_name_taken", "Another token already has this name. Choose a different name.")
			return
		}
	}
	tokenID, err := m.newTokenIDLocked()
	if err != nil {
		WriteError(w, 503, "operator_unavailable", "The token could not be made right now. Try again.")
		return
	}
	created := m.now().UTC().Truncate(time.Second)
	record := tokenRecord{ID: tokenID, Name: input.Name, Prefix: token[:len(tokenPrefix)+shownPrefixChars],
		Hash: base64.RawStdEncoding.EncodeToString(m.tokenHash(token)), CreatedAt: created, ExpiresAt: created.Add(time.Duration(days) * 24 * time.Hour), Scope: scope}
	if !m.stillActiveLocked(id, a) {
		WriteError(w, 401, "unauthorized", "Your session ended before the token was made. Sign in again, then create the token again.")
		return
	}
	next := tokenFile{Version: 1, Tokens: append(append([]tokenRecord(nil), m.tokens.Tokens...), record)}
	if err := saveTokenFile(m.dir, next, record.Scope == scopeLook); err != nil {
		WriteError(w, 503, "operator_unavailable", "The token could not be saved on the server, so it was not made. Check the panel's disk, then try again.")
		return
	}
	m.tokens = next
	writeJSON(w, CreatedToken{APIToken: record.public(m.now()), Token: token})
}

func (m *Manager) revokeToken(w http.ResponseWriter, r *http.Request) {
	id, a, ok := m.managementAuthorization(w, r, true)
	if !ok {
		return
	}
	var input struct{}
	if !decodeJSON(w, r, &input, false) {
		return
	}
	target := r.PathValue("id")
	if !validManagementID(target) {
		WriteError(w, 400, "invalid_request", "That is not a token ID the panel made. Refresh the token list and try again.")
		return
	}
	m.tokenMu.Lock()
	defer m.tokenMu.Unlock()
	index := -1
	for i, t := range m.tokens.Tokens {
		if t.ID == target {
			index = i
		}
	}
	if index < 0 {
		WriteError(w, 404, "token_not_found", "That token is not on the list. It may have been revoked already. Refresh the token list.")
		return
	}
	if !m.stillActiveLocked(id, a) {
		WriteError(w, 401, "unauthorized", "Your session ended before the token was revoked. Sign in again, then revoke it again.")
		return
	}
	removed := m.tokens.Tokens[index]
	next := tokenFile{Version: 1, Tokens: make([]tokenRecord, 0, len(m.tokens.Tokens)-1)}
	next.Tokens = append(append(next.Tokens, m.tokens.Tokens[:index]...), m.tokens.Tokens[index+1:]...)
	if err := saveTokenFile(m.dir, next, removed.Scope == scopeLook); err != nil {
		WriteError(w, 503, "operator_unavailable", "The token was not revoked: the change could not be saved on the server. Check the panel's disk, then try again.")
		return
	}
	m.tokens = next
	writeJSON(w, removed.public(m.now()))
}
