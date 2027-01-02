package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sifruno/internal/activitylog"
	"sifruno/internal/hostcontact"
	"sifruno/internal/operator"
	"sifruno/internal/outmail"
	"sifruno/internal/resetmail"
)

// resetPost is the email account's stand-in, which hands over what it is given.
type resetPost struct{ sent chan outmail.Message }

func (p *resetPost) Account() (uint64, bool, error) { return 1, true, nil }
func (p *resetPost) Send(_ context.Context, m outmail.Message) outmail.Result {
	p.sent <- m
	return outmail.Result{Delivered: true, Kind: outmail.Sent, Reason: "Sent."}
}

func resetMailFixture(t *testing.T) (siteFixture, *resetmail.Sender, *resetPost, Website, *activitylog.Store) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	post := &resetPost{sent: make(chan outmail.Message, 8)}
	s, err := resetmail.Open(resetmail.Config{Dir: filepath.Join(realTempDir(t), "customer-mail"), Mailer: post, Contact: func() hostcontact.Contact { return hostcontact.Contact{} }})
	if err != nil {
		t.Fatal(err)
	}
	f.manager.SetPublicAddress("https://panel.example.test")
	f.manager.SetPasswordResetMail(s)
	signIns := openActivity(t, filepath.Join(realTempDir(t), "sign-ins"))
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, ResetMail: s, SignIns: signIns, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, s, post, site, signIns
}

func TestAnAdminTurnsPasswordLinksOnAndOff(t *testing.T) {
	f, s, _, _, _ := resetMailFixture(t)
	admin, csrf := websiteSignIn(t, f)
	offered := func() bool {
		t.Helper()
		w := websiteRequest(f.handler, "GET", "/api/v1/session/password-reset", nil, nil, "")
		var got struct{ Available bool }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("the sign-in page's read: %d %s", w.Code, w.Body)
		}
		return got.Available
	}
	w := websiteRequest(f.handler, "GET", resetMailPath, nil, admin, csrf)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "$schema")
	if len(fields) != 5 || string(fields["sent"]) != "[]" || string(fields["enabled"]) != "false" || string(fields["address_set"]) != "true" || fields["account_set"] == nil || string(fields["revision"]) != "0" {
		t.Fatalf("%s", w.Body)
	}
	if offered() {
		t.Fatal("offered before it was turned on")
	}
	if w := websiteRequest(f.handler, "POST", resetMailPath, spaceMailSave(true, 0), admin, csrf); w.Code != 200 || !offered() {
		t.Fatalf("on: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", resetMailPath, spaceMailSave(false, 0), admin, csrf); w.Code != 409 {
		t.Fatalf("stale: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", resetMailPath, spaceMailSave(false, 1), admin, ""); w.Code != 403 || problem(w) != "csrf_invalid" {
		t.Fatalf("no CSRF: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", resetMailPath, map[string]any{"enabled": false, "expected_revision": 1, "more": 1}, admin, csrf); w.Code != 422 {
		t.Fatalf("a field too many: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", resetMailPath, spaceMailSave(false, 1), admin, csrf); w.Code != 200 || offered() {
		t.Fatalf("off: %d %s", w.Code, w.Body)
	}
	if err := os.WriteFile(s.Path(), []byte("not this"), 0o600); err != nil {
		t.Fatal(err)
	}
	if offered() {
		t.Fatal("offered with a damaged setting")
	}
	for method, body := range map[string]any{"GET": nil, "POST": spaceMailSave(true, 2)} {
		if w := websiteRequest(f.handler, method, resetMailPath, body, admin, csrf); w.Code != 503 || !strings.HasPrefix(problemTechnical(t, w), s.Path()+": ") {
			t.Fatalf("%s of a damaged file: %d %s", method, w.Code, w.Body)
		}
	}
}

func TestOnlyAnAdminReachesPasswordLinks(t *testing.T) {
	f, _, _, site, _ := resetMailFixture(t)
	admin, csrf := websiteSignIn(t, f)
	customer, customerCSRF := customerSession(t, f, admin, csrf, "alice", loopback(f), site.AccountID)
	token := scopedToken(t, f.handler, admin, csrf, "WHMCS", "websites")
	refused := func(name string, cookie *http.Cookie, csrf string) {
		t.Helper()
		for method, body := range map[string]any{"GET": nil, "POST": spaceMailSave(true, 0)} {
			if w := websiteRequest(f.handler, method, resetMailPath, body, cookie, csrf); w.Code != 403 || problem(w) != "customer_not_allowed" || strings.Contains(w.Body.String(), "revision") {
				t.Fatalf("%s %s: %d %s", name, method, w.Code, w.Body)
			}
		}
	}
	refused("a customer", customer, customerCSRF)
	if w := websiteRequest(f.handler, "GET", resetMailPath, nil, nil, ""); w.Code != 401 {
		t.Fatalf("no session: %d", w.Code)
	}
	for method, body := range map[string]any{"GET": nil, "POST": spaceMailSave(true, 0)} {
		if w := clientRequest(f.handler, false, method, resetMailPath, token.Token, body); w.Code != 403 {
			t.Fatalf("a token's %s: %d %s", method, w.Code, w.Body)
		}
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, admin, csrf); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body)
	}
	refused("viewing as a customer", admin, csrf)
}

// The whole way through the API's own guards: nobody is signed in when the
// link is asked for and opened, the admin sees the email but not the link, and
// the new password is recorded as a sign-in.
func TestAForgottenPasswordThroughTheAPI(t *testing.T) {
	f, _, post, site, signIns := resetMailFixture(t)
	admin, csrf := websiteSignIn(t, f)
	ask := func(path string, body any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", "/api/v1/session/"+path, body, nil, "")
	}
	var login operator.CustomerSetupLink
	w := websiteRequest(f.handler, "POST", "/api/v1/session/customers", map[string]any{"username": "alice", "websites": []string{site.AccountID}}, admin, csrf)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &login) != nil {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	_, setup, _ := strings.Cut(login.SetupLink, "#")
	var app struct{ Secret string }
	if w := ask("customer-setup/begin", map[string]string{"token": setup}); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &app) != nil {
		t.Fatalf("begin: %d %s", w.Code, w.Body)
	}
	step := time.Now().Unix() / 30
	if w := ask("customer-setup/finish", map[string]string{"token": setup, "password": customerTestPassword, "totp_code": testCode(app.Secret, step)}); w.Code != 200 {
		t.Fatalf("finish: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/customers/alice/profile", map[string]string{"name": "Alice", "email": "alice@bakery.example.com"}, admin, csrf); w.Code != 200 {
		t.Fatalf("address: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", resetMailPath, spaceMailSave(true, 0), admin, csrf); w.Code != 200 {
		t.Fatalf("on: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/password-reset/request", map[string]string{"username": "alice"}, nil, ""); w.Code != 200 {
		t.Fatalf("ask: %d %s", w.Code, w.Body)
	}
	var secret string
	select {
	case m := <-post.sent:
		_, rest, _ := strings.Cut(m.Text, "https://panel.example.test/new-password#")
		secret, _, _ = strings.Cut(rest, "\n")
	case <-time.After(10 * time.Second):
		t.Fatal("no email")
	}
	w = websiteRequest(f.handler, "POST", "/api/v1/session/password-reset/open", map[string]string{"token": secret}, nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"username":"alice"`) {
		t.Fatalf("open: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/password-reset/finish", map[string]string{"token": secret, "password": "another password two", "totp_code": "000000"}, nil, ""); w.Code != 422 || problemError(t, w) != "invalid_code" {
		t.Fatalf("a wrong code: %d %s", w.Code, w.Body)
	}
	w = websiteRequest(f.handler, "GET", resetMailPath, nil, admin, csrf)
	var got ResetMail
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Sent) != 1 || got.Sent[0].Username != "alice" || got.Sent[0].Address != "alice@bakery.example.com" || strings.Contains(w.Body.String(), secret) {
		t.Fatalf("what the admin sees: %s", w.Body)
	}
	w = ask("password-reset/finish", map[string]string{"token": secret, "password": "another password two", "totp_code": testCode(app.Secret, step+1)})
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatalf("finish: %d %s", w.Code, w.Body)
	}
	signIns.Sync()
	page, err := signIns.List(activitylog.Query{})
	if err != nil || len(page.Items) == 0 || page.Items[0].Operation != "operator-password-reset-finish" || page.Items[0].Actor != "customer:alice" {
		t.Fatalf("the newest sign-in: %+v %v", page.Items, err)
	}
	for _, e := range page.Items {
		if e.Operation == "operator-password-reset-request" || e.Operation == "operator-password-reset-open" {
			t.Fatalf("not a sign-in: %+v", e)
		}
	}
}
