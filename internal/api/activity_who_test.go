package api

import (
	"encoding/json"
	"testing"
	"time"

	"sifruno/internal/activitylog"
)

// The actor stays "local-operator"; beside it the record says which admin,
// the access key, or which API token, and the read route answers that.
func TestActivitySaysWhichAdminOrToken(t *testing.T) {
	a := newActivityFixture(t)
	site := a.site
	keyCookie, keyCSRF := websiteSignIn(t, a.siteFixture)
	change := map[string]any{"state": "active", "expected_revision": 999}
	check := func(who string, e activitylog.Entry, admin string, key bool, tokenID, tokenName string) {
		t.Helper()
		if e.Actor != "local-operator" || e.Admin != admin || e.AccessKey != key || e.TokenID != tokenID || e.TokenName != tokenName {
			t.Fatalf("%s: %+v", who, e)
		}
	}
	websiteRequest(a.handler, "POST", sitePath(site, "state"), change, keyCookie, keyCSRF)
	check("access key", a.newest(t), "", true, "", "")

	// Viewing as a customer is still the same session.
	viewing := func(who, admin string, key bool) {
		t.Helper()
		websiteRequest(a.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "bakery"}, keyCookie, keyCSRF)
		websiteRequest(a.handler, "POST", sitePath(site, "state"), change, keyCookie, keyCSRF)
		e := a.newest(t)
		actor := admin
		if actor == "" {
			actor = "local-operator"
		}
		if e.Actor != "admin:"+actor+" as customer:bakery" || e.Admin != admin || e.AccessKey != key {
			t.Fatalf("%s viewing: %+v", who, e)
		}
		websiteRequest(a.handler, "POST", "/api/v1/session/view-as/end", map[string]any{}, keyCookie, keyCSRF)
	}
	customerSession(t, a.siteFixture, keyCookie, keyCSRF, "bakery", loopback(a.siteFixture), site.AccountID)
	viewing("access key", "", true)

	w := websiteRequest(a.handler, "POST", "/api/v1/session/setup/totp", map[string]string{"username": "admin"}, keyCookie, keyCSRF)
	var secret struct {
		Secret string `json:"secret"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &secret) != nil {
		t.Fatalf("begin setup: %d", w.Code)
	}
	body := map[string]string{"username": "admin", "password": "a long enough password", "totp_code": testCode(secret.Secret, time.Now().Unix()/30)}
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/setup/admin", body, keyCookie, keyCSRF); w.Code != 200 {
		t.Fatalf("finish setup: %d %s", w.Code, w.Body.String())
	}
	// The session is now the admin's.
	websiteRequest(a.handler, "POST", sitePath(site, "state"), change, keyCookie, keyCSRF)
	check("admin", a.newest(t), "admin", false, "", "")
	viewing("admin", "admin", false)

	token := createToken(t, a.handler, keyCookie, keyCSRF, "Billing")
	check("token creation", a.newest(t), "admin", false, "", "")
	clientRequest(a.handler, false, "POST", "/api/v1/sites", token.Token, map[string]string{"name": "Made by token", "domain": "token.example.com"})
	check("token", a.newest(t), "", false, token.ID, "Billing")
	if !a.newest(t).Token {
		t.Fatal("not marked as a token's change")
	}

	got := activityRead(t, a.handler, "?limit=1", keyCookie).Items[0]
	if got.TokenID != token.ID || got.TokenName != "Billing" || got.Admin != "" || got.AccessKey {
		t.Fatalf("read: %+v", got)
	}
}
