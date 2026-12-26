package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sifruno/internal/alerts"
	"sifruno/internal/outmail"
)

const mailSecret = "SYNTHETIC-SMTP-PASSWORD"

func outmailFixture(t *testing.T) (siteFixture, *outmail.Store) {
	t.Helper()
	f, runner, broker, _, _ := actionsFixture(t)
	dir := realTempDir(t)
	store, err := alerts.Open(filepath.Join(dir, "alerts"))
	if err != nil {
		t.Fatal(err)
	}
	emails, err := alerts.OpenEmail(filepath.Join(dir, "alerts"))
	if err != nil {
		t.Fatal(err)
	}
	ms, err := outmail.Open(filepath.Join(dir, "outmail"))
	if err != nil {
		t.Fatal(err)
	}
	m := outmail.NewMailer(ms)
	e := alerts.NewEvaluator(store, nil, &alertsSent{}, "host1", nil)
	e.UseEmail(emails, m)
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, Alerts: e, Outmail: m, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, ms
}

// The answer to a send is 200 even when nothing went out, so its entry carries
// a word for that; a test alert's too.
func TestActivitySaysAnEmailWasNotSent(t *testing.T) {
	a := newActivityFixture(t)
	dir := realTempDir(t)
	ms, err := outmail.Open(filepath.Join(dir, "outmail"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := alerts.Open(filepath.Join(dir, "alerts"))
	if err != nil {
		t.Fatal(err)
	}
	a.options.Outmail = outmail.NewMailer(ms)
	a.options.Alerts = alerts.NewEvaluator(store, nil, &alertsSent{fail: true}, "host1", nil)
	a.handler = New(a.options)
	a.manager.SetPublicAddress("https://panel.example.test:2083")
	cookie, csrf := websiteSignIn(t, a.siteFixture)
	post := func(path string, body any) string {
		t.Helper()
		w := websiteRequest(a.handler, "POST", path, body, cookie, csrf)
		if w.Code != 200 {
			t.Fatalf("POST %s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	made := post("/api/v1/session/customers", map[string]any{"username": "alice", "websites": []string{a.site.AccountID}})
	_, rest, _ := strings.Cut(made, "/setup#")
	token, _, _ := strings.Cut(rest, `"`)
	post(outgoingEmailPath, accountBody(0))
	post(outgoingEmailTestPath, map[string]any{"to": "alice@example.test"})
	if e := a.newest(t); e.Operation != "send-test-email" || e.Variant != "not-sent" || e.Status != 200 {
		t.Fatalf("%+v", e)
	}
	post(setupLinkEmailPath, map[string]any{"username": "alice", "token": token, "to": "alice@example.test"})
	if e := a.newest(t); e.Operation != "email-setup-link" || e.Variant != "not-sent" || e.IDs["username"] != "alice" {
		t.Fatalf("%+v", e)
	}
	post(alertsPath, map[string]any{"enabled": false, "webhook": "https://hooks.example.test/x", "expected_revision": 0})
	post(alertsTestPath, map[string]any{})
	if e := a.newest(t); e.Operation != "send-test-alert" || e.Variant != "not-sent" {
		t.Fatalf("%+v", e)
	}
}

func accountBody(revision any) map[string]any {
	return map[string]any{"server": "smtp.example.test", "port": 587, "security": "starttls", "username": "panel@example.test", "password": mailSecret,
		"from_name": "Panel", "from_address": "panel@example.test", "expected_revision": revision}
}

func noMailSecret(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if strings.Contains(w.Body.String(), mailSecret) {
		t.Fatalf("the answer holds the password: %d %s", w.Code, w.Body.String())
	}
}

func TestOutgoingEmailSettings(t *testing.T) {
	f, ms := outmailFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	do := func(method, path string, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := websiteRequest(f.handler, method, path, body, cookie, csrf)
		noMailSecret(t, w)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	read := func(w *httptest.ResponseRecorder) (v OutgoingEmail) {
		t.Helper()
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := read(do("GET", outgoingEmailPath, nil, 200)); v.Set || v.PasswordSaved || v.Revision != 0 {
		t.Fatalf("%+v", v)
	}
	do("POST", outgoingEmailTestPath, map[string]any{"to": "a@example.test"}, 422)
	if v := read(do("POST", outgoingEmailPath, accountBody(0), 200)); !v.Set || !v.PasswordSaved || v.Server != "smtp.example.test" || v.Revision != 1 {
		t.Fatalf("%+v", v)
	}
	do("POST", outgoingEmailPath, accountBody(0), 409)
	// Another server or user name asks for the password again.
	for _, key := range []string{"server", "username"} {
		body := accountBody(1)
		delete(body, "password")
		body[key] = "other.example.test"
		if w := do("POST", outgoingEmailPath, body, 422); !strings.Contains(w.Body.String(), "body.password") {
			t.Fatal(w.Body.String())
		}
	}
	// Bodies the panel refuses, none echoing the password.
	for key, value := range map[string]any{"port": 1e30, "expected_revision": json.Number("99999999999999999999"), "security": 5, "from_name": "a\r\nBcc: x", "extra": "x"} {
		body := accountBody(1)
		body[key] = value
		w := websiteRequest(f.handler, "POST", outgoingEmailPath, body, cookie, csrf)
		noMailSecret(t, w)
		if w.Code < 400 {
			t.Fatalf("%s accepted: %s", key, w.Body.String())
		}
	}
	if s, _ := ms.Read(); s.Revision != 1 || s.Password != mailSecret {
		t.Fatalf("changed: %d", s.Revision)
	}
	do("POST", outgoingEmailTestPath, map[string]any{"to": "a@example.test\r\nRCPT TO:<b@example.test>"}, 422)

	// Who is emailed.
	rows := []map[string]string{{"address": "a@example.test"}}
	w := do("POST", alertEmailPath, map[string]any{"enabled": true, "recipients": rows, "expected_revision": 0}, 200)
	if !strings.Contains(w.Body.String(), `"account_set":true`) {
		t.Fatal(w.Body.String())
	}
	if w := do("GET", alertsPath, nil, 200); !strings.Contains(w.Body.String(), `"email_on":true`) {
		t.Fatal(w.Body.String())
	}
	do("POST", alertEmailPath, map[string]any{"enabled": true, "recipients": []map[string]string{}, "expected_revision": 1}, 422)
	do("POST", alertEmailPath, map[string]any{"enabled": true, "recipients": []map[string]string{{"address": "nope"}}, "expected_revision": 1}, 422)

	if v := read(do("POST", outgoingEmailPath, map[string]any{"remove": true, "expected_revision": 1}, 200)); v.Set || v.PasswordSaved || v.Revision != 2 {
		t.Fatalf("%+v", v)
	}
}

// The page is told how the last alert to each address went and what the panel
// does next, with no more of the record than that.
func TestAlertEmailDeliveries(t *testing.T) {
	f, ms := outmailFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "POST", outgoingEmailPath, accountBody(0), cookie, csrf); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	dir := filepath.Join(filepath.Dir(filepath.Dir(ms.Path())), "alerts")
	finding := `{"key":"disk:a","kind":"disk","title":"A disk is full","detail":"","since":"2026-01-01T00:00:00Z"}`
	last := func(delivered, unknown bool) string {
		return fmt.Sprintf(`{"at":"2026-01-01T00:00:00Z","delivered":%t,"unknown":%t,"reason":"r","technical":"t"}`, delivered, unknown)
	}
	for name, text := range map[string]string{
		"alerts.json": `{"version":1,"current":[` + finding + `]}`,
		"email.json": `{"version":2,"enabled":true,"revision":1,"readers":[` +
			`{"address":"a@example.test","reported":[` + finding + `],"last":` + last(true, false) + `,"account":1},` +
			`{"address":"b@example.test","last":` + last(false, true) + `,"account":1,"failures":1},` +
			`{"address":"c@example.test","last":` + last(false, false) + `,"account":1,"refused":[` + finding + `]},` +
			`{"address":"d@example.test"}]}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() (v map[string]json.RawMessage) {
		t.Helper()
		w := websiteRequest(f.handler, "GET", alertEmailPath, nil, cookie, csrf)
		if err := json.Unmarshal(w.Body.Bytes(), &v); w.Code != 200 || err != nil {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return v
	}
	row := func(address string, delivered, unknown bool, next string) string {
		return `{"address":"` + address + `@example.test",` + strings.TrimSuffix(last(delivered, unknown)[1:], "}") + `,"next":"` + next + `"}`
	}
	v := read()
	if got, want := string(v["deliveries"]), "["+row("a", true, false, "")+","+row("b", false, true, "again")+","+row("c", false, false, "refused")+"]"; got != want {
		t.Fatalf("%s\nnot %s", got, want)
	}
	if got := string(v["recipients"]); got != `["a@example.test","b@example.test","c@example.test","d@example.test"]` || v["reported"] != nil || v["readers"] != nil {
		t.Fatalf("%s %v", got, v)
	}
	// Nothing is promised while no alert can be emailed.
	if w := websiteRequest(f.handler, "POST", outgoingEmailPath, map[string]any{"remove": true, "expected_revision": 1}, cookie, csrf); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if got := string(read()["deliveries"]); strings.Contains(got, "again") || strings.Contains(got, "refused") {
		t.Fatal(got)
	}
}

// Every one of the routes: no session, a token and a customer are refused,
// and a change needs the CSRF value.
func TestOutgoingEmailIsTheAdminsOwn(t *testing.T) {
	f, _ := outmailFixture(t)
	cookie, _ := websiteSignIn(t, f)
	for _, c := range []struct{ method, path string }{{"GET", outgoingEmailPath}, {"POST", outgoingEmailPath}, {"POST", outgoingEmailTestPath}, {"POST", setupLinkEmailPath}, {"GET", alertEmailPath}, {"POST", alertEmailPath}} {
		if tokenArea(c.path) {
			t.Fatalf("a token may use %s", c.path)
		}
		if w := websiteRequest(f.handler, c.method, c.path, map[string]any{}, nil, ""); w.Code != 401 {
			t.Fatalf("no session %s %s: %d", c.method, c.path, w.Code)
		}
		if c.method == "POST" {
			if w := websiteRequest(f.handler, c.method, c.path, map[string]any{}, cookie, ""); w.Code != 403 {
				t.Fatalf("no CSRF %s: %d", c.path, w.Code)
			}
		}
		if access := customerRoutes[c.method+" "+c.path]; access != adminOnly {
			t.Fatalf("%s %s is not adminOnly", c.method, c.path)
		}
	}
}
