package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/operator"
)

// Changing the admins passes the API's own checks, and Activity says who did
// it to whom, refused tries too, without the link or anything typed.
func TestAdminsThroughThePanel(t *testing.T) {
	a := newActivityFixture(t)
	admin, csrf := websiteSignIn(t, a.siteFixture)
	customer, customerCSRF := customerSession(t, a.siteFixture, admin, csrf, "bakery", loopback(a.siteFixture), a.site.AccountID)
	step := time.Now().Unix() / 30
	w := websiteRequest(a.handler, "POST", "/api/v1/session/setup/totp", map[string]string{"username": "admin"}, admin, csrf)
	var issued struct {
		Secret string `json:"secret"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &issued) != nil {
		t.Fatalf("begin setup: %d", w.Code)
	}
	const password = "a long enough password"
	body := map[string]string{"username": "admin", "password": password, "totp_code": testCode(issued.Secret, step-1)}
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/setup/admin", body, admin, csrf); w.Code != 200 {
		t.Fatalf("finish setup: %d %s", w.Code, w.Body.String())
	}
	const add = "/api/v1/session/admins/second/add"
	confirm := func(password string, step int64) map[string]string {
		return map[string]string{"current_password": password, "totp_code": testCode(issued.Secret, step)}
	}
	check := func(operation, admin string, status int) {
		t.Helper()
		e := a.newest(t)
		wantEntry(t, e, "local-operator", false, operation, map[string]string{"username": "second"}, status)
		if e.Admin != admin {
			t.Fatalf("%s: made by %q, want %q", operation, e.Admin, admin)
		}
	}

	if w := websiteRequest(a.handler, "POST", add, confirm("not the right password", step), admin, csrf); w.Code != 422 {
		t.Fatalf("a wrong password: %d %s", w.Code, w.Body.String())
	}
	check("operator-add-admin", "admin", 422)
	w = websiteRequest(a.handler, "POST", add, confirm(password, step), admin, csrf)
	var made operator.AdminSetupLink
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &made) != nil {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	check("operator-add-admin", "admin", 200)
	_, token, found := strings.Cut(made.SetupLink, "/setup#")
	if !found {
		t.Fatal("no setup link")
	}
	w = websiteRequest(a.handler, "GET", "/api/v1/session/admins", nil, admin, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"second"`) || strings.Contains(w.Body.String(), token) {
		t.Fatalf("list: %d", w.Code)
	}
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/admins/second/remove", confirm(password, step+1), admin, csrf); w.Code != 200 {
		t.Fatalf("remove: %d %s", w.Code, w.Body.String())
	}
	check("operator-remove-admin", "admin", 200)
	for _, e := range a.recorded(t) {
		b, _ := json.Marshal(e)
		if strings.Contains(string(b), token) || strings.Contains(string(b), password) {
			t.Fatal("Activity holds a link or a password")
		}
	}

	// Nobody but an admin's own session gets past the API, on any route.
	apiToken := createToken(t, a.handler, admin, csrf, "Billing")
	routes := []struct{ method, path, operation string }{
		{"GET", "/api/v1/session/admins", "operator-admins"},
		{"POST", add, "operator-add-admin"},
		{"POST", "/api/v1/session/admins/second/setup-link", "operator-admin-setup-link"},
		{"POST", "/api/v1/session/admins/second/reset-sign-in", "operator-reset-other-admin"},
		{"POST", "/api/v1/session/admins/second/remove", "operator-remove-admin"},
	}
	for _, r := range routes {
		if w := clientRequest(a.handler, false, r.method, r.path, apiToken.Token, map[string]string{}); w.Code != 403 || problem(w) != "token_not_allowed" {
			t.Fatalf("%s %s with a token: %d %s", r.method, r.path, w.Code, w.Body.String())
		}
		if w := websiteRequest(a.handler, r.method, r.path, map[string]string{}, customer, customerCSRF); w.Code != 403 {
			t.Fatalf("%s %s as a customer: %d", r.method, r.path, w.Code)
		}
	}
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/admins/second/promote", map[string]string{}, admin, csrf); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("an action there is not: %d", w.Code)
	}

	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string                `json:"operationId"`
			Security    []map[string][]string `json:"security"`
		}
	}
	if json.Unmarshal(websiteRequest(a.handler, "GET", "/openapi.json", nil, admin, "").Body.Bytes(), &spec) != nil {
		t.Fatal("invalid OpenAPI")
	}
	for _, r := range routes {
		op := spec.Paths[strings.Replace(r.path, "/second/", "/{username}/", 1)][strings.ToLower(r.method)]
		if op.OperationID != r.operation || len(op.Security) != 1 || slices.Contains(mapKeys(op.Security[0]), "apiToken") {
			t.Fatalf("%s in OpenAPI: %+v", r.path, op)
		}
	}
}

func mapKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}
