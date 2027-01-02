package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sifruno/internal/cronmail"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/hostcontact"
	"sifruno/internal/operator"
)

// cronBroker is the websites' stand-in with no cron job anywhere.
type cronBroker struct{ *sitesBroker }

func (cronBroker) Cron(context.Context, string) (hostaccounts.CronResult, error) {
	return hostaccounts.CronResult{Recorded: true}, nil
}

func cronMailFixture(t *testing.T) (siteFixture, *cronmail.Sender, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	s, err := cronmail.Open(cronmail.Config{Dir: filepath.Join(realTempDir(t), "customer-mail"), Mailer: &customerPost{}, Broker: cronBroker{broker}, Jobs: runner,
		Owners: f.manager.WebsiteOwners, Panel: func() string { return "" }, Contact: func() hostcontact.Contact { return hostcontact.Contact{} }})
	if err != nil {
		t.Fatal(err)
	}
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, CronMail: s, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, s, site
}

func TestAnAdminTurnsCronEmailsOnAndOff(t *testing.T) {
	f, s, _ := cronMailFixture(t)
	admin, csrf := websiteSignIn(t, f)
	ask := func(method string, body any) CronMail {
		t.Helper()
		w := websiteRequest(f.handler, method, cronMailPath, body, admin, csrf)
		var got CronMail
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body)
		}
		return got
	}
	if got := ask("GET", nil); got.Enabled || got.Revision != 0 || len(got.Sent) != 0 {
		t.Fatalf("%+v", got)
	}
	if got := ask("POST", spaceMailSave(true, 0)); !got.Enabled || got.Revision != 1 {
		t.Fatalf("%+v", got)
	}
	if w := websiteRequest(f.handler, "POST", cronMailPath, spaceMailSave(false, 0), admin, csrf); w.Code != 409 {
		t.Fatalf("stale: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", cronMailPath, spaceMailSave(false, 1), admin, ""); w.Code != 403 || problem(w) != "csrf_invalid" {
		t.Fatalf("no CSRF: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", cronMailPath, map[string]any{"enabled": false, "expected_revision": 1, "more": 1}, admin, csrf); w.Code != 422 {
		t.Fatalf("a field too many: %d %s", w.Code, w.Body)
	}
	if got := ask("POST", spaceMailSave(false, 1)); got.Enabled || got.Revision != 2 {
		t.Fatalf("%+v", got)
	}
	if err := os.WriteFile(s.Path(), []byte("not this"), 0o600); err != nil {
		t.Fatal(err)
	}
	for method, body := range map[string]any{"GET": nil, "POST": spaceMailSave(true, 2)} {
		if w := websiteRequest(f.handler, method, cronMailPath, body, admin, csrf); w.Code != 503 || !strings.HasPrefix(problemTechnical(t, w), s.Path()+": ") {
			t.Fatalf("%s of a damaged file: %d %s", method, w.Code, w.Body)
		}
	}
}

// The panel's parser wants each of these fields, lists never null.
func TestCronEmailsAnswerHasTheFieldsThePageReads(t *testing.T) {
	f, _, _ := cronMailFixture(t)
	admin, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", cronMailPath, nil, admin, csrf)
	var got map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	delete(got, "$schema")
	if len(got) != 5 || string(got["sent"]) != "[]" || string(got["unrecorded"]) != "[]" || got["enabled"] == nil || got["account_set"] == nil || got["revision"] == nil {
		t.Fatalf("%s", w.Body)
	}
}

func TestOnlyAnAdminReachesCronEmails(t *testing.T) {
	f, _, site := cronMailFixture(t)
	admin, csrf := websiteSignIn(t, f)
	customer, customerCSRF := customerSession(t, f, admin, csrf, "alice", loopback(f), site.AccountID)
	refused := func(name string, cookie *http.Cookie, csrf string) {
		t.Helper()
		for _, method := range []string{"GET", "POST"} {
			var body any
			if method == "POST" {
				body = spaceMailSave(true, 0)
			}
			if w := websiteRequest(f.handler, method, cronMailPath, body, cookie, csrf); w.Code != 403 || problem(w) != "customer_not_allowed" || strings.Contains(w.Body.String(), "revision") {
				t.Fatalf("%s %s: %d %s", name, method, w.Code, w.Body)
			}
		}
	}
	refused("a customer", customer, customerCSRF)
	if w := websiteRequest(f.handler, "GET", cronMailPath, nil, nil, ""); w.Code != 401 {
		t.Fatalf("no session: %d", w.Code)
	}
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "WHMCS", "expires_in_days": 30}, admin, csrf)
	var token operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &token) != nil {
		t.Fatalf("token: %d", w.Code)
	}
	for _, method := range []string{"GET", "POST"} {
		if w := clientRequest(f.handler, false, method, cronMailPath, token.Token, spaceMailSave(true, 0)); w.Code != 403 {
			t.Fatalf("a token's %s: %d %s", method, w.Code, w.Body)
		}
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, admin, csrf); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body)
	}
	refused("viewing as a customer", admin, csrf)
}
