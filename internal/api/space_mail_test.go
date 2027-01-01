package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/alerts"
	"sifruno/internal/hostcontact"
	"sifruno/internal/operator"
	"sifruno/internal/outmail"
	"sifruno/internal/spacemail"
)

// customerPost is a mail account that keeps what it was asked to send.
type customerPost struct {
	mu   sync.Mutex
	sent []outmail.Message
}

func (*customerPost) Account() (uint64, bool, error) { return 1, true, nil }
func (p *customerPost) Send(_ context.Context, m outmail.Message) outmail.Result {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, m)
	if strings.Contains(m.To, "refused") {
		return outmail.Result{Kind: outmail.KindRecipient, Reason: "Not sent: the mail server refused the address.", Technical: "550 no such user"}
	}
	return outmail.Result{Delivered: true, Kind: outmail.Sent, Reason: "Sent."}
}

func (p *customerPost) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.sent)
}

func spaceMailFixture(t *testing.T) (siteFixture, *spacemail.Sender, *customerPost, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	post := &customerPost{}
	s, err := spacemail.Open(spacemail.Config{Dir: filepath.Join(realTempDir(t), "customer-mail"), Mailer: post, Owners: f.manager.WebsiteOwners,
		Panel: func() string { return "" }, Contact: func() hostcontact.Contact { return hostcontact.Contact{} }})
	if err != nil {
		t.Fatal(err)
	}
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, SpaceMail: s, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, s, post, site
}

func spaceMailSave(enabled bool, revision int) map[string]any {
	return map[string]any{"enabled": enabled, "expected_revision": revision}
}

// An admin turns the emails on, and the customer of a website that is almost
// full is written to; the answer says how it went.
func TestCustomerEmails(t *testing.T) {
	f, s, post, site := spaceMailFixture(t)
	admin, csrf := websiteSignIn(t, f)
	customerSession(t, f, admin, csrf, "alice", loopback(f), site.AccountID)
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/customers/alice/profile", map[string]string{"name": "Alice", "email": "alice@example.test"}, admin, csrf); w.Code != 200 {
		t.Fatalf("profile: %d %s", w.Code, w.Body.String())
	}
	ask := func(method string, body any) SpaceMail {
		t.Helper()
		w := websiteRequest(f.handler, method, spaceMailPath, body, admin, csrf)
		var got SpaceMail
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Sent == nil {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body.String())
		}
		return got
	}
	if got := ask("GET", nil); got.Enabled || got.AccountSet || got.Checked || got.Percent != 80 || got.Websites != 0 || len(got.Sent) != 0 || got.Revision != 0 {
		t.Fatalf("at first: %+v", got)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	defer func() { stop(); <-done }()
	near := alerts.WebsiteSpace{ID: site.AccountID, Domain: site.Domain, Used: "870 MB", Limit: "1.0 GB", Percent: 85, Near: true}
	s.See([]alerts.WebsiteSpace{near, {ID: strings.Repeat("e", 32), Domain: "nobody.example", Used: "1.0 GB", Limit: "1.0 GB", Percent: 100, Near: true, Full: true}, {ID: strings.Repeat("d", 32), Domain: "roomy.example"}})
	if got := ask("GET", nil); got.Enabled || !got.Checked || got.Websites != 2 || got.Reachable != 1 {
		t.Fatalf("off, two near: %+v", got)
	}
	if got := ask("POST", spaceMailSave(true, 0)); !got.Enabled || got.Revision != 1 {
		t.Fatalf("on: %+v", got)
	}
	var sent []SpaceMailSent
	for deadline := time.Now().Add(10 * time.Second); len(sent) == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		sent = ask("GET", nil).Sent
	}
	if len(sent) != 1 {
		t.Fatalf("nothing was sent: %+v", sent)
	}
	if e := sent[0]; e.Domain != site.Domain || e.Address != "alice@example.test" || e.Full || !e.Delivered || e.Unknown || e.Again || e.At.IsZero() {
		t.Fatalf("sent: %+v", e)
	}
	if post.count() != 1 || post.sent[0].To != "alice@example.test" || !strings.Contains(post.sent[0].Subject, site.Domain) {
		t.Fatalf("the message: %+v", post.sent)
	}
	if got := ask("POST", spaceMailSave(false, 1)); got.Enabled || got.Revision != 2 || len(got.Sent) != 1 {
		t.Fatalf("off again: %+v", got)
	}
}

// Who may not, and what a save does not take. Nothing of it changes the
// setting, and no answer names a customer's address.
func TestCustomerEmailsRefusals(t *testing.T) {
	f, s, post, site := spaceMailFixture(t)
	admin, csrf := websiteSignIn(t, f)
	refused := func(name string, cookie *http.Cookie, csrf string, status int, code string) {
		t.Helper()
		for _, method := range []string{"GET", "POST"} {
			var body any
			if method == "POST" {
				body = spaceMailSave(true, 0)
			}
			if w := websiteRequest(f.handler, method, spaceMailPath, body, cookie, csrf); w.Code != status || problem(w) != code || strings.Contains(w.Body.String(), "percent") {
				t.Fatalf("%s %s: %d %s", name, method, w.Code, w.Body.String())
			}
		}
	}
	customer, customerCSRF := customerSession(t, f, admin, csrf, "alice", loopback(f), site.AccountID)
	refused("a customer", customer, customerCSRF, 403, "customer_not_allowed")
	if w := websiteRequest(f.handler, "GET", spaceMailPath, nil, nil, ""); w.Code != 401 {
		t.Fatalf("no session: %d", w.Code)
	}
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "WHMCS", "expires_in_days": 30}, admin, csrf)
	var token operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &token) != nil {
		t.Fatalf("token: %d", w.Code)
	}
	for _, method := range []string{"GET", "POST"} {
		if w := clientRequest(f.handler, false, method, spaceMailPath, token.Token, spaceMailSave(true, 0)); w.Code != 403 {
			t.Fatalf("a token's %s: %d %s", method, w.Code, w.Body.String())
		}
	}
	for _, step := range []string{"", "/end"} {
		body := map[string]string{"username": "alice"}
		if step != "" {
			refused("viewing as a customer", admin, csrf, 403, "customer_not_allowed")
			body = map[string]string{}
		}
		if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as"+step, body, admin, csrf); w.Code != 200 {
			t.Fatalf("view as%s: %d %s", step, w.Code, w.Body.String())
		}
	}
	if w := websiteRequest(f.handler, "POST", spaceMailPath, spaceMailSave(true, 0), admin, ""); w.Code != 403 || problem(w) != "csrf_invalid" {
		t.Fatalf("no CSRF: %d %s", w.Code, w.Body.String())
	}
	for _, c := range []struct {
		body   any
		status int
		detail string
	}{
		{spaceMailSave(true, 7), 409, outmailStale},
		{`{"enabled":true}`, 422, outmailNoRevision},
		{`{"expected_revision":0}`, 422, outmailNoRevision},
		{`{"enabled":"yes","expected_revision":0}`, 422, "enabled must be true or false."},
		{`{"enabled":true,"expected_revision":0,"to":"x@example.test"}`, 422, "Send only enabled and expected_revision."},
	} {
		if w := websiteRequest(f.handler, "POST", spaceMailPath, c.body, admin, csrf); w.Code != c.status || !strings.Contains(problemDetail(t, w), c.detail) {
			t.Fatalf("%v: %d %s", c.body, w.Code, w.Body.String())
		}
	}
	if got, err := s.Status(); err != nil || got.Enabled || got.Revision != 0 || post.count() != 0 {
		t.Fatalf("a refused save changed it: %+v %v", got, err)
	}
	// A damaged file is said with its place, and is not written over.
	if err := os.WriteFile(s.Path(), []byte("{damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	for method, body := range map[string]any{"GET": nil, "POST": spaceMailSave(true, 0)} {
		if w := websiteRequest(f.handler, method, spaceMailPath, body, admin, csrf); w.Code != 503 || !strings.HasPrefix(problemTechnical(t, w), s.Path()+": ") {
			t.Fatalf("damaged, %s: %d %s", method, w.Code, w.Body.String())
		}
	}
	if raw, _ := os.ReadFile(s.Path()); string(raw) != "{damaged" {
		t.Fatalf("written over: %q", raw)
	}
	without := websiteFixture(t)
	cookie, token2 := websiteSignIn(t, without)
	for method, body := range map[string]any{"GET": nil, "POST": spaceMailSave(true, 0)} {
		if w := websiteRequest(without.handler, method, spaceMailPath, body, cookie, token2); w.Code != 503 || !strings.Contains(problemDetail(t, w), "cannot write to customers") {
			t.Fatalf("without it, %s: %d %s", method, w.Code, w.Body.String())
		}
	}
}
