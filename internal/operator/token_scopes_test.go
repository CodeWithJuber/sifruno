package operator

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	scopeAccount = "0123456789abcdef0123456789abcdef"
	scopeJob     = "fedcba9876543210fedcba9876543210"
)

func TestWebsitesTokenAllowsEveryWHMCSRoute(t *testing.T) {
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/v1/websites/sites"},
		{"GET", "/api/v1/websites/sites/" + scopeAccount},
		{"GET", "/api/v1/websites/jobs/" + scopeJob},
		{"POST", "/api/v1/websites/wordpress"},
		{"POST", "/api/v1/websites/sites/" + scopeAccount + "/state"},
		{"POST", "/api/v1/websites/sites/" + scopeAccount + "/php"},
		{"POST", "/api/v1/websites/sites/" + scopeAccount + "/disk"},
		{"POST", "/api/v1/websites/sites/" + scopeAccount + "/delete"},
	} {
		if !websitesTokenAllowed(route.method, route.path) {
			t.Errorf("%s %s refused, but the WHMCS module calls it", route.method, route.path)
		}
	}
}

func TestWebsitesTokenRefusesNearMisses(t *testing.T) {
	site := "/api/v1/websites/sites/" + scopeAccount
	for _, route := range []struct{ method, path string }{
		// Other methods on allowed paths.
		{"POST", "/api/v1/websites/sites"},
		{"HEAD", "/api/v1/websites/sites"},
		{"DELETE", site},
		{"PUT", site + "/state"},
		{"GET", site + "/delete"},
		// The sign-in link opens a customer's session with its full access:
		// only a websites_sign_in token may make it (see below).
		{"POST", site + "/sign-in-link"},
		{"GET", site + "/sign-in-link"},
		{"POST", site + "/sign-in-link/"},
		{"POST", "/api/v1/session/sign-in-link/finish"},
		{"GET", "/api/v1/websites/wordpress"},
		{"POST", "/api/v1/websites/jobs/" + scopeJob},
		// Extra, missing or doubled path segments.
		{"GET", "/api/v1/websites/sites/"},
		{"GET", site + "/"},
		{"POST", site + "/state/"},
		{"POST", site + "/state/extra"},
		{"GET", "/api/v1/websites/jobs"},
		{"GET", "/api/v1/websites/jobs/"},
		{"GET", "/api/v1//websites/sites"},
		{"POST", "/api/v1/websites/sites/" + scopeAccount + "/../" + scopeAccount + "/state"},
		// IDs that are not 32 lowercase hex characters.
		{"GET", "/api/v1/websites/sites/0123456789ABCDEF0123456789ABCDEF"},
		{"GET", "/api/v1/websites/sites/0123456789abcdef0123456789abcdeg"},
		{"GET", "/api/v1/websites/sites/0123456789abcdef"},
		{"GET", "/api/v1/websites/sites/{id}"},
		{"POST", "/api/v1/websites/sites/example.com/state"},
		// Routes an admin token reaches but WHMCS does not call.
		{"GET", "/api/v1/session"},
		{"POST", "/api/v1/session/tokens"},
		{"GET", site + "/backups"},
		{"POST", site + "/backups/restore"},
		{"GET", site + "/files"},
		{"POST", site + "/databases"},
		{"POST", site + "/php-settings"},
		{"POST", site + "/folder"},
		{"GET", "/api/v1/customers"},
		{"GET", "/api/v1/backups"},
		{"GET", "/api/v1/sites"},
		{"GET", "/api/v1/accounts"},
		{"POST", "/api/v1/websites/php"},
		{"GET", "/openapi.json"},
		{"GET", ""},
		{"GET", "/"},
	} {
		if websitesTokenAllowed(route.method, route.path) {
			t.Errorf("%s %s allowed for a websites token", route.method, route.path)
		}
	}
}

func TestSignInTokenAddsOnlyTheSignInLinkAndCustomerLogin(t *testing.T) {
	site := "/api/v1/websites/sites/" + scopeAccount
	for _, action := range []string{"/sign-in-link", "/customer-login"} {
		if !scopeAllows(scopeWebsitesSignIn, "POST", site+action) || scopeAllows(scopeWebsites, "POST", site+action) {
			t.Fatalf("%s must be allowed for websites_sign_in and refused for websites", action)
		}
	}
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/v1/websites/sites"}, {"POST", site + "/state"}, {"POST", "/api/v1/websites/wordpress"},
	} {
		if !scopeAllows(scopeWebsitesSignIn, route.method, route.path) {
			t.Errorf("%s %s refused for websites_sign_in, which has every websites route", route.method, route.path)
		}
	}
	for _, route := range []struct{ method, path string }{
		{"GET", site + "/sign-in-link"}, {"POST", site + "/sign-in-link/"}, {"POST", "/api/v1/websites/sites/x/sign-in-link"},
		{"POST", "/api/v1/session/sign-in-link/finish"}, {"POST", site + "/php-settings"}, {"POST", "/api/v1/session/tokens"}, {"GET", "/api/v1/accounts"},
		{"GET", site + "/customer-login"}, {"POST", "/api/v1/websites/sites/x/customer-login"}, {"POST", "/api/v1/session/customers"},
	} {
		if scopeAllows(scopeWebsitesSignIn, route.method, route.path) {
			t.Errorf("%s %s allowed for websites_sign_in", route.method, route.path)
		}
	}
}

// Every token may connect an assistant, by one method at one path, and that
// opens nothing else to it.
func TestAssistantRouteForEveryScope(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	m, h, cookie, s := tokenFixture(t, &now)
	mux := http.NewServeMux()
	var seen Principal
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if p, ok := m.AuthorizePrincipal(w, r, true); ok {
			seen = p
		}
	})
	sites, backups := "/api/v1/websites/sites", "/api/v1/websites/sites/"+scopeAccount+"/backups"
	for scope, may := range map[string]struct{ look, sites, backups bool }{
		scopeAdmin: {true, true, true}, scopeWebsites: {false, true, false}, scopeWebsitesSignIn: {false, true, false}, scopeLook: {true, false, false},
	} {
		for _, route := range []struct{ method, path string }{{"GET", "/mcp"}, {"DELETE", "/mcp"}, {"POST", "/mcp/"}, {"POST", "/mcp/x"}, {"POST", "//mcp"}, {"POST", "/MCP"}} {
			if scope != scopeAdmin && scopeAllows(scope, route.method, route.path) {
				t.Errorf("%s %s allowed for %s", route.method, route.path, scope)
			}
		}
		token := createToken(t, h, cookie, s.CSRFToken, `{"name":"`+scope+`","scope":"`+scope+`"}`)
		seen = Principal{}
		if w := bearer(mux, "POST", "/mcp", token.Token); w.Code != 200 || seen.TokenID != token.ID {
			t.Fatalf("%s at /mcp: %d %s", scope, w.Code, w.Body.String())
		}
		if seen.TokenMay("GET", "/api/v1/look") != may.look || seen.TokenMay("GET", sites) != may.sites || seen.TokenMay("GET", backups) != may.backups {
			t.Errorf("%s: what it may do is not what its scope says", scope)
		}
	}
	if scopeAllows("unknown", "POST", "/mcp") || (Principal{Admin: "ana"}).TokenMay("GET", sites) || (Principal{TokenID: "x"}).TokenMay("GET", sites) {
		t.Error("something without a known scope may use a route")
	}
}

func TestSignInTokenThroughTheGuard(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	m, h, cookie, s := tokenFixture(t, &now)
	h = withWebsitesProbe(m, h)
	plain := createToken(t, h, cookie, s.CSRFToken, `{"name":"Plain","scope":"websites"}`)
	signIn := createToken(t, h, cookie, s.CSRFToken, `{"name":"WHMCS","scope":"websites_sign_in"}`)
	if signIn.Scope != scopeWebsitesSignIn {
		t.Fatalf("scope %q", signIn.Scope)
	}
	link := "/api/v1/websites/sites/" + scopeAccount + "/sign-in-link"
	if w := bearer(h, "POST", link, plain.Token); w.Code != 403 || problemCode(t, w.Body.Bytes()) != "token_scope" {
		t.Fatalf("websites token on the link: %d %s", w.Code, w.Body.String())
	}
	if w := bearer(h, "POST", link, signIn.Token); w.Code != 200 {
		t.Fatalf("sign-in token on the link: %d %s", w.Code, w.Body.String())
	}
	if w := bearer(h, "GET", "/api/v1/websites/sites/"+scopeAccount+"/backups", signIn.Token); w.Code != 403 || problemCode(t, w.Body.Bytes()) != "token_scope" || !strings.Contains(w.Body.String(), "Websites and client sign-in") {
		t.Fatalf("sign-in token on an admin route: %d %s", w.Code, w.Body.String())
	}
	if w := bearer(h, "GET", "/api/v1/websites/sites", signIn.Token); w.Code != 200 {
		t.Fatalf("sign-in token on a websites route: %d", w.Code)
	}
}

// withWebsitesProbe adds an Authorize-guarded route under /api/v1/websites/,
// standing in for the website routes.
func withWebsitesProbe(m *Manager, h http.Handler) http.Handler {
	h.(*http.ServeMux).HandleFunc("/api/v1/websites/", func(w http.ResponseWriter, r *http.Request) {
		if actor, ok := m.Authorize(w, r, r.Method != http.MethodGet); ok {
			writeJSON(w, map[string]string{"actor": actor})
		}
	})
	return h
}

func TestAPITokenScopeOnCreateAndList(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	_, h, cookie, s := tokenFixture(t, &now)
	admin := createToken(t, h, cookie, s.CSRFToken, `{"name":"Old script"}`)
	if admin.Scope != scopeAdmin {
		t.Fatalf("a token created without a scope is %q, want admin", admin.Scope)
	}
	explicit := createToken(t, h, cookie, s.CSRFToken, `{"name":"Nightly","scope":"admin"}`)
	websites := createToken(t, h, cookie, s.CSRFToken, `{"name":"WHMCS","scope":"websites"}`)
	if explicit.Scope != scopeAdmin || websites.Scope != scopeWebsites {
		t.Fatalf("scopes: %q %q", explicit.Scope, websites.Scope)
	}
	for _, body := range []string{`{"name":"A","scope":"Websites"}`, `{"name":"B","scope":""}`, `{"name":"C","scope":"root"}`} {
		if w := opRequest(h, "POST", tokensPath, body, cookie, s.CSRFToken); w.Code != 422 || problemCode(t, w.Body.Bytes()) != "invalid_scope" {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	for _, body := range []string{`{"name":"E","scope":1}`, `{"name":"F","scope":["websites"]}`} {
		if w := opRequest(h, "POST", tokensPath, body, cookie, s.CSRFToken); w.Code != 400 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	list, body := tokenList(t, h, cookie)
	scopes := map[string]string{}
	for _, item := range list.Items {
		scopes[item.Name] = item.Scope
	}
	if scopes["Old script"] != scopeAdmin || scopes["Nightly"] != scopeAdmin || scopes["WHMCS"] != scopeWebsites {
		t.Fatalf("list scopes: %s", body)
	}
}

func TestWebsitesTokenIsRefusedOutsideTheWHMCSRoutes(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	m, h, cookie, s := tokenFixture(t, &now)
	h = withWebsitesProbe(m, h)
	websites := createToken(t, h, cookie, s.CSRFToken, `{"name":"WHMCS","scope":"websites"}`)
	admin := createToken(t, h, cookie, s.CSRFToken, `{"name":"Admin"}`)

	for _, route := range []struct{ method, path string }{
		{"GET", "/api/v1/websites/sites"},
		{"POST", "/api/v1/websites/sites/" + scopeAccount + "/state"},
		{"GET", "/api/v1/websites/jobs/" + scopeJob},
	} {
		if w := bearer(h, route.method, route.path, websites.Token); w.Code != 200 || !strings.Contains(w.Body.String(), `"local-operator"`) {
			t.Fatalf("websites token on %s %s: %d %s", route.method, route.path, w.Code, w.Body.String())
		}
	}
	for _, route := range []struct{ method, path string }{
		{"GET", "/probe"},
		{"POST", "/probe"},
		{"GET", "/api/v1/websites/sites/" + scopeAccount + "/backups"},
		{"POST", "/api/v1/websites/sites/" + scopeAccount + "/backups/restore"},
	} {
		w := bearer(h, route.method, route.path, websites.Token)
		if w.Code != 403 || problemCode(t, w.Body.Bytes()) != "token_scope" || !strings.Contains(w.Body.String(), "Websites only") || !strings.Contains(w.Body.String(), "Full admin access") {
			t.Fatalf("websites token on %s %s: %d %s", route.method, route.path, w.Code, w.Body.String())
		}
	}
	// An admin token is unchanged: it reaches every guarded route.
	for _, route := range []struct{ method, path string }{
		{"GET", "/probe"},
		{"POST", "/probe"},
		{"GET", "/api/v1/websites/sites/" + scopeAccount + "/backups"},
		{"GET", "/api/v1/websites/sites"},
	} {
		if w := bearer(h, route.method, route.path, admin.Token); w.Code != 200 {
			t.Fatalf("admin token on %s %s: %d %s", route.method, route.path, w.Code, w.Body.String())
		}
	}
	// A refused request still counts as use: the token reached the panel.
	list, _ := tokenList(t, h, cookie)
	for _, item := range list.Items {
		if item.Name == "WHMCS" && item.LastUsedAt == nil {
			t.Fatalf("last use of the websites token not recorded: %+v", item)
		}
	}
}

func TestTokenFileWithoutScopeIsAdmin(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	m, h, cookie, s := tokenFixture(t, &now)
	created := createToken(t, h, cookie, s.CSRFToken, `{"name":"Old WHMCS"}`)

	// Rewrite the file as a panel from before scopes wrote it: no scope field.
	file, err := loadTokens(m.dir)
	if err != nil {
		t.Fatal(err)
	}
	file.Tokens[0].Scope = ""
	if err := saveTokens(m.dir, file); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(m.dir, tokensFile)); strings.Contains(string(raw), `"scope"`) {
		t.Fatalf("the rewritten file still names a scope: %s", raw)
	}
	m2, err := Open(m.dir)
	if err != nil {
		t.Fatalf("a token file without scopes was refused: %v", err)
	}
	m2.now = m.now
	mux2 := http.NewServeMux()
	m2.Register(mux2)
	h2 := withProbe(m2, mux2)
	if w := bearer(h2, "POST", "/probe", created.Token); w.Code != 200 {
		t.Fatalf("an old token lost admin access: %d %s", w.Code, w.Body.String())
	}
	if got := m2.tokens.Tokens[0].public(now).Scope; got != scopeAdmin {
		t.Fatalf("an old token lists as %q", got)
	}
	// Saving the last use keeps the record as it was: no scope is added.
	if raw, _ := os.ReadFile(filepath.Join(m.dir, tokensFile)); strings.Contains(string(raw), `"scope"`) {
		t.Fatal("recording a use added a scope to an old record")
	}
}

func TestTokenFileScopeIsValidated(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	m, h, cookie, s := tokenFixture(t, &now)
	createToken(t, h, cookie, s.CSRFToken, `{"name":"WHMCS","scope":"websites"}`)
	file, err := loadTokens(m.dir)
	if err != nil || file.Tokens[0].Scope != scopeWebsites {
		t.Fatalf("stored scope: %+v %v", file.Tokens, err)
	}
	for _, scope := range []string{"Admin", "websites ", "root", "*", "websites_sign_in "} {
		edited := tokenFile{Version: 1, Tokens: append([]tokenRecord(nil), file.Tokens...)}
		edited.Tokens[0].Scope = scope
		if edited.validate() == nil {
			t.Errorf("scope %q passed validation", scope)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(m.dir, tokensFile))
	if err := os.WriteFile(filepath.Join(m.dir, tokensFile), []byte(strings.Replace(string(raw), `"websites"`, `"superuser"`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(m.dir); err == nil {
		t.Fatal("a token file with an unknown scope was accepted")
	}
}

// saveTokens writes both token files from one list, for tests that rewrite
// them.
func saveTokens(dir string, file tokenFile) error {
	if err := saveTokenFile(dir, file, false); err != nil {
		return err
	}
	return saveTokenFile(dir, file, true)
}
