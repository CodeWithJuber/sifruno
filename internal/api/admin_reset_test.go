package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"sifruno/internal/operator"
)

// The reset passes the API's own checks with the access key's session, ends
// the admin's session, and is in Activity with the admin's name and without
// the link. Over the HTTPS listener it is refused.
func TestAdminResetThroughThePanel(t *testing.T) {
	a := newActivityFixture(t)
	keyCookie, keyCSRF := websiteSignIn(t, a.siteFixture)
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
	// The setup session became the admin's; the reset needs a new one from
	// the access key.
	admin := keyCookie
	keyCookie, keyCSRF = websiteSignIn(t, a.siteFixture)
	const path = "/api/v1/session/admins/admin/reset"
	remote := operator.Remote(a.handler, []string{"panel.example.test"})
	if w := remoteRequest(remote, "POST", path, map[string]string{}, keyCookie, keyCSRF); w.Code == 200 {
		t.Fatalf("reset over the network: %d", w.Code)
	}
	w = websiteRequest(a.handler, "POST", path, map[string]string{}, keyCookie, keyCSRF)
	var out struct {
		SetupLink string `json:"setup_link"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("reset: %d %s", w.Code, w.Body.String())
	}
	_, token, found := strings.Cut(out.SetupLink, "#")
	if !found {
		t.Fatalf("link %q", out.SetupLink)
	}
	wantEntry(t, a.newest(t), "local-operator", false, "operator-reset-admin-sign-in", map[string]string{"username": "admin"}, http.StatusOK)
	for _, e := range a.recorded(t) {
		if b, _ := json.Marshal(e); strings.Contains(string(b), token) {
			t.Fatal("the setup link is in Activity")
		}
	}
	if w := websiteRequest(a.handler, "GET", "/api/v1/server", nil, admin, ""); w.Code != 401 {
		t.Fatalf("the admin's old session: %d", w.Code)
	}
}
