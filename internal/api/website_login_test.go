package api

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/operator"
)

func customerLoginPath(site Website) string { return sitePath(site, "customer-login") }

// The WHMCS module's first click: the token gives the website to the
// client's login, then the sign-in link is a setup link for it.
func TestSignInTokenMakesTheClientsLoginThenASetupLink(t *testing.T) {
	f, _, _, site, other := domainsFixture(t)
	f.manager.SetPublicAddress("https://panel.example.test")
	admin, csrf := websiteSignIn(t, f)
	token := scopedToken(t, f.handler, admin, csrf, "WHMCS", "websites_sign_in")
	body := map[string]any{"username": "whmcs-7", "name": "Alice Baker", "email": "alice@example.com"}

	for range 2 {
		w := clientRequest(f.handler, false, "POST", customerLoginPath(site), token.Token, body)
		var login operator.CustomerLogin
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &login) != nil || login.Username != "whmcs-7" || login.Setup != "pending" || !slices.Equal(login.Websites, []string{site.AccountID}) {
			t.Fatalf("make the login: %d %s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "/setup") || strings.Contains(w.Body.String(), "setup_link") {
			t.Fatal("the answer carries a setup link")
		}
	}
	// Who else the customer lets sign in is not the token's to know.
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/customers/whmcs-7/people", map[string]string{"username": "whmcs-7.ali", "name": "Ali"}, admin, csrf); w.Code != 200 {
		t.Fatalf("add a person: %d %s", w.Code, w.Body.String())
	}
	if w := clientRequest(f.handler, false, "POST", customerLoginPath(site), token.Token, body); w.Code != 200 || strings.Contains(w.Body.String(), "people") || strings.Contains(w.Body.String(), "ali\"") {
		t.Fatalf("the token is told about the customer's people: %d %s", w.Code, w.Body.String())
	}
	w := clientRequest(f.handler, false, "POST", signInLinkPath(site), token.Token, map[string]any{})
	var link operator.SignInLink
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &link) != nil || !link.Setup || !strings.HasPrefix(link.URL, "https://panel.example.test/setup#") {
		t.Fatalf("first sign-in: %d %s", w.Code, w.Body.String())
	}

	// Another token cannot add a website to this login.
	second := scopedToken(t, f.handler, admin, csrf, "Other WHMCS", "websites_sign_in")
	if w := clientRequest(f.handler, false, "POST", customerLoginPath(other), second.Token, body); w.Code != 409 || !strings.Contains(w.Body.String(), "made by another API token") {
		t.Fatalf("another token: %d %s", w.Code, w.Body.String())
	}
	// Nor can it give this website to a login of its own.
	if w := clientRequest(f.handler, false, "POST", customerLoginPath(site), second.Token, map[string]any{"username": "whmcs-8"}); w.Code != 409 || !strings.Contains(w.Body.String(), "already has this website") {
		t.Fatalf("a second login for the website: %d %s", w.Code, w.Body.String())
	}
}

func TestOnlyASignInTokenMakesAWebsitesLogin(t *testing.T) {
	f, _, _, site, other := domainsFixture(t)
	f.manager.SetPublicAddress("https://panel.example.test")
	admin, csrf := websiteSignIn(t, f)
	body := map[string]any{"username": "whmcs-7"}
	plain := scopedToken(t, f.handler, admin, csrf, "Plain", "websites")
	if w := clientRequest(f.handler, false, "POST", customerLoginPath(site), plain.Token, body); w.Code != 403 || problemError(t, w) != "token_scope" {
		t.Fatalf("websites token: %d %s", w.Code, w.Body.String())
	}
	// An admin makes logins under Customers: a login made here remembers
	// the token that made it.
	if w := websiteRequest(f.handler, "POST", customerLoginPath(site), body, admin, csrf); w.Code != 403 || !strings.Contains(w.Body.String(), "Only an API token") {
		t.Fatalf("admin session: %d %s", w.Code, w.Body.String())
	}
	cookie, customerCSRF := customerSession(t, f, admin, csrf, "alice", loopback(f), other.AccountID)
	if w := websiteRequest(f.handler, "POST", customerLoginPath(other), body, cookie, customerCSRF); w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("customer: %d %s", w.Code, w.Body.String())
	}
	token := scopedToken(t, f.handler, admin, csrf, "WHMCS", "websites_sign_in")
	missing := "/api/v1/websites/sites/" + strings.Repeat("d", 32) + "/customer-login"
	if w := clientRequest(f.handler, false, "POST", missing, token.Token, body); w.Code != 404 {
		t.Fatalf("unknown website: %d %s", w.Code, w.Body.String())
	}
	if w := clientRequest(f.handler, false, "POST", customerLoginPath(site), token.Token, map[string]any{"username": "whmcs-7", "websites": []string{other.AccountID}}); w.Code != 422 {
		t.Fatalf("a field the form does not use: %d %s", w.Code, w.Body.String())
	}
	if w := clientRequest(f.handler, false, "POST", customerLoginPath(site), token.Token, map[string]any{"username": "alice"}); w.Code != 409 || !strings.Contains(w.Body.String(), "made under Customers already uses this username") {
		t.Fatalf("an admin-made login's username: %d %s", w.Code, w.Body.String())
	}
	if w := clientRequest(f.handler, false, "POST", customerLoginPath(site), token.Token, map[string]any{"username": "No Spaces"}); w.Code != 422 {
		t.Fatalf("bad username: %d %s", w.Code, w.Body.String())
	}
}

// The entry names the token's ID, never the token.
func TestWebsitesLoginEntryNamesTheToken(t *testing.T) {
	a := newActivityFixture(t)
	keyCookie, keyCSRF := websiteSignIn(t, a.siteFixture)
	token := scopedToken(t, a.handler, keyCookie, keyCSRF, "WHMCS", "websites_sign_in")
	if w := clientRequest(a.handler, false, "POST", customerLoginPath(a.site), token.Token, map[string]any{"username": "whmcs-7"}); w.Code != 200 {
		t.Fatalf("make the login: %d %s", w.Code, w.Body.String())
	}
	e := a.newest(t)
	if e.Operation != "ensure-website-customer-login" || e.IDs["username"] != "whmcs-7" || e.IDs["token_id"] == "" || strings.Contains(e.IDs["token_id"], "sfr_") {
		t.Fatalf("entry: %+v", e)
	}
}
