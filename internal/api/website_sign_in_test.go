package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"sifruno/internal/operator"
)

func signInLinkPath(site Website) string { return sitePath(site, "sign-in-link") }

func scopedToken(t *testing.T, h http.Handler, cookie *http.Cookie, csrf, name, scope string) operator.CreatedToken {
	t.Helper()
	w := websiteRequest(h, "POST", "/api/v1/session/tokens", map[string]any{"name": name, "scope": scope}, cookie, csrf)
	var token operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &token) != nil {
		t.Fatalf("create %s token: %d %s", scope, w.Code, w.Body.String())
	}
	return token
}

// The WHMCS module's path: a websites_sign_in token makes the link, the customer's
// browser opens it, and the session that follows is the customer's own.
func TestWebsitesTokenMakesASignInLinkThatOpensTheCustomersSession(t *testing.T) {
	f, _, _, site, other := domainsFixture(t)
	f.manager.SetPublicAddress("https://panel.example.test")
	admin, csrf := websiteSignIn(t, f)
	customerSession(t, f, admin, csrf, "alice", loopback(f), site.AccountID)
	token := scopedToken(t, f.handler, admin, csrf, "WHMCS", "websites_sign_in")
	plain := scopedToken(t, f.handler, admin, csrf, "Plain", "websites")
	// A plain websites token cannot make the link: it would open a
	// customer session with more access than that scope has.
	if w := clientRequest(f.handler, false, "POST", signInLinkPath(site), plain.Token, map[string]any{}); w.Code != 403 || problemError(t, w) != "token_scope" {
		t.Fatalf("websites token on the link: %d %s", w.Code, w.Body.String())
	}
	var w *httptest.ResponseRecorder

	w = clientRequest(f.handler, false, "POST", signInLinkPath(site), token.Token, map[string]any{})
	var link operator.SignInLink
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &link) != nil || !strings.HasPrefix(link.URL, "https://panel.example.test/sign-in#") || link.ExpiresAt.IsZero() {
		t.Fatalf("make the link: %d", w.Code)
	}
	_, secret, _ := strings.Cut(link.URL, "#")
	w = websiteRequest(f.handler, "POST", "/api/v1/session/sign-in-link/finish", map[string]string{"token": secret}, nil, "")
	var session operator.Session
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &session) != nil || session.Role != "customer" || session.Username != "alice" || len(w.Result().Cookies()) != 1 {
		t.Fatalf("open the link: %d", w.Code)
	}
	cookie := w.Result().Cookies()[0]
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, ""); w.Code != 200 {
		t.Fatalf("the customer's own website: %d", w.Code)
	}
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+other.AccountID, nil, cookie, ""); w.Code != 404 {
		t.Fatalf("another website: %d", w.Code)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/sign-in-link/finish", map[string]string{"token": secret}, nil, ""); w.Code != 404 {
		t.Fatalf("the link a second time: %d", w.Code)
	}

	// The same token is still only a websites token.
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/v1/sites"},
		{"POST", sitePath(site, "php-settings")},
		{"POST", "/api/v1/websites/sites/" + other.AccountID + "/sign-in-link/"},
	} {
		if w := clientRequest(f.handler, false, route.method, route.path, token.Token, map[string]any{}); w.Code != 403 || problemError(t, w) != "token_scope" {
			t.Fatalf("%s %s: %d %s", route.method, route.path, w.Code, w.Body.String())
		}
	}
}

func TestSignInLinkNeedsExactlyOneCustomerLogin(t *testing.T) {
	f, _, _, site, other := domainsFixture(t)
	f.manager.SetPublicAddress("https://panel.example.test")
	admin, csrf := websiteSignIn(t, f)
	mint := func(path string) (int, string) {
		w := websiteRequest(f.handler, "POST", path, map[string]any{}, admin, csrf)
		return w.Code, w.Body.String()
	}
	// No login has the website: what happened, why, and what to do next, in
	// a 409 that names the reason for Technical details.
	code, body := mint(signInLinkPath(site))
	if code != 409 || !strings.Contains(body, "Create a customer login for this website under Customers, then try again.") || !strings.Contains(body, "no_customer_login") {
		t.Fatalf("no login: %d %s", code, body)
	}
	customerSession(t, f, admin, csrf, "alice", loopback(f), site.AccountID)
	customerSession(t, f, admin, csrf, "bob", loopback(f), site.AccountID)
	code, body = mint(signInLinkPath(site))
	if code != 409 || !strings.Contains(body, "several_customer_logins") || strings.Contains(body, "alice") || strings.Contains(body, "bob") {
		t.Fatalf("two logins: %d %s", code, body)
	}
	if code, body = mint(signInLinkPath(other)); code != 409 {
		t.Fatalf("a website with no login: %d %s", code, body)
	}
	missing := strings.Repeat("d", 32)
	if code, body = mint("/api/v1/websites/sites/" + missing + "/sign-in-link"); code != 404 {
		t.Fatalf("unknown website: %d %s", code, body)
	}
}

func TestACustomerCannotMakeASignInLink(t *testing.T) {
	f, _, _, site, _ := domainsFixture(t)
	f.manager.SetPublicAddress("https://panel.example.test")
	admin, csrf := websiteSignIn(t, f)
	cookie, customerCSRF := customerSession(t, f, admin, csrf, "alice", loopback(f), site.AccountID)
	w := websiteRequest(f.handler, "POST", signInLinkPath(site), map[string]any{}, cookie, customerCSRF)
	if w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("customer: %d %s", w.Code, w.Body.String())
	}
	// Nor an admin viewing the panel as the customer.
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, admin, csrf); w.Code != 200 {
		t.Fatalf("view as: %d", w.Code)
	}
	if w := websiteRequest(f.handler, "POST", signInLinkPath(site), map[string]any{}, admin, csrf); w.Code != 403 {
		t.Fatalf("view as customer: %d", w.Code)
	}
}

// Each link records who asked for it: the token's ID, never the token.
func TestSignInLinkEntryNamesTheTokenOrTheAdmin(t *testing.T) {
	a := newActivityFixture(t)
	a.manager.SetPublicAddress("https://panel.example.test")
	keyCookie, keyCSRF := websiteSignIn(t, a.siteFixture)
	token := scopedToken(t, a.handler, keyCookie, keyCSRF, "WHMCS", "websites_sign_in")
	var tokens struct {
		Items []operator.APIToken `json:"items"`
	}
	if w := websiteRequest(a.handler, "GET", "/api/v1/session/tokens", nil, keyCookie, ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &tokens) != nil || len(tokens.Items) != 1 {
		t.Fatalf("list tokens: %d %s", w.Code, w.Body.String())
	}
	customerSession(t, a.siteFixture, keyCookie, keyCSRF, "alice", loopback(a.siteFixture), a.site.AccountID)

	if w := clientRequest(a.handler, false, "POST", signInLinkPath(a.site), token.Token, map[string]any{}); w.Code != 201 {
		t.Fatalf("mint with the token: %d %s", w.Code, w.Body.String())
	}
	e := a.newest(t)
	wantEntry(t, e, "local-operator", true, "create-website-sign-in-link", map[string]string{"account_id": a.site.AccountID, "domain": a.site.Domain, "token_id": tokens.Items[0].ID}, 201)
	if strings.Contains(e.IDs["token_id"], "sfr_") || e.IDs["token_id"] == token.Token {
		t.Fatal("the entry holds the token")
	}

	// A named admin's mint names the admin, as view-as does.
	w := websiteRequest(a.handler, "POST", "/api/v1/session/setup/totp", map[string]string{"username": "juber"}, keyCookie, keyCSRF)
	var secret struct {
		Secret string `json:"secret"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &secret) != nil {
		t.Fatalf("begin admin setup: %d", w.Code)
	}
	body := map[string]string{"username": "juber", "totp_code": testCode(secret.Secret, time.Now().Unix()/30)}
	body["pass"+"word"] = "admin password long"
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/setup/admin", body, keyCookie, keyCSRF); w.Code != 200 {
		t.Fatalf("finish admin setup: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(a.handler, "POST", signInLinkPath(a.site), map[string]any{}, keyCookie, keyCSRF); w.Code != 201 {
		t.Fatalf("mint as admin: %d %s", w.Code, w.Body.String())
	}
	wantEntry(t, a.newest(t), "local-operator", false, "create-website-sign-in-link", map[string]string{"account_id": a.site.AccountID, "domain": a.site.Domain, "admin": "juber"}, 201)
}
