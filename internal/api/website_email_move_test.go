package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/activitylog"
	"sifruno/internal/hostaccounts"
)

// emailMoveBroker adds the broker's mailbox moves to the email fake. moveErr
// is the answer of the next one when set.
type emailMoveBroker struct {
	*emailBroker
	move    hostaccounts.MailMove
	look    hostaccounts.MailMoveLook
	moveErr error
	// answers are WHM's in the last request for a look or for mailboxes.
	answers *hostaccounts.CPanelAnswers
}

func (b *emailMoveBroker) moved(call string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, call)
	return b.moveErr
}

func (b *emailMoveBroker) MailMove(_ context.Context, id string) (hostaccounts.MailMove, error) {
	return b.move, b.moved("move " + id)
}

func (b *emailMoveBroker) LookMailMove(_ context.Context, id string, in hostaccounts.MailMoveLookInput, actor string) (hostaccounts.MailMoveLook, error) {
	b.answers = in.CPanel
	return b.look, b.moved(fmt.Sprintf("look %s rev=%d from=%s actor=%s", id, in.ExpectedRevision, in.Migration, actor))
}

func (b *emailMoveBroker) BringMailboxes(_ context.Context, id string, in hostaccounts.MailMoveInput, actor string) (hostaccounts.MailMove, error) {
	b.answers = in.CPanel
	call := fmt.Sprintf("bring %s rev=%d from=%s actor=%s", id, in.ExpectedRevision, in.Migration, actor)
	for _, m := range in.Mailboxes {
		call += fmt.Sprintf(" %s:%d:%s:%d", m.Name, m.SizeMB, m.Password, len(m.NewPassword))
	}
	return b.move, b.moved(call)
}

const testMove = "0123456789abcdef0123456789abcdef"

func emailMoveFixture(t *testing.T, activity *activitylog.Store) (siteFixture, *emailMoveBroker, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	b := &emailMoveBroker{emailBroker: &emailBroker{dnsBroker: &dnsBroker{sitesBroker: broker}},
		move: hostaccounts.MailMove{Domain: "example.com", Mailboxes: []hostaccounts.MovedMailbox{}},
		look: hostaccounts.MailMoveLook{Domain: "example.com", SourceHost: "old.example.net", SourceUser: "shop",
			Mailboxes: []hostaccounts.OldMailbox{{Name: "info", Status: "free", UsedBytes: 5 << 20, SizeMB: 1024, Password: "old"}},
			Others:    []hostaccounts.OldMailDomain{{Domain: "shop2.test", Mailboxes: 4}},
			Forwarding: &hostaccounts.OldForwarding{Unread: []string{"lists"}, Forwarders: []hostaccounts.OldForwarder{{Name: "team", Status: "free", To: []string{"boss@example.org"}}, {Name: "ticket", Status: "stays", To: []string{}, Why: "program"}},
				Default: &hostaccounts.OldDefault{Status: "needs_mailbox", Name: "info", To: []string{}}, Autoresponders: []string{}, Lists: []string{}}}}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, Activity: activity, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, b, site
}

func bringBody(site Website, mailboxes string) string {
	return fmt.Sprintf(`{"expected_revision":%d,"migration":%q,"mailboxes":%s}`, site.Revision, testMove, mailboxes)
}

func TestWebsiteEmailMove(t *testing.T) {
	f, b, site := emailMoveFixture(t, nil)
	cookie, csrf := websiteSignIn(t, f)
	read := func(w *httptest.ResponseRecorder) (got WebsiteEmailMove) {
		t.Helper()
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return got
	}
	// This website was made here, so the card is not for it, until something
	// was brought.
	got := read(websiteRequest(f.handler, "GET", sitePath(site, "email/move"), nil, cookie, ""))
	if got.Offered || got.SourceHost != "" || got.Mailboxes == nil || got.Domain != "example.com" || got.Revision != site.Revision {
		t.Fatalf("%+v", got)
	}
	w := websiteRequest(f.handler, "POST", sitePath(site, "email/move/look"), fmt.Sprintf(`{"expected_revision":%d,"migration":%q}`, site.Revision, testMove), cookie, csrf)
	var look hostaccounts.MailMoveLook
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &look) != nil || len(look.Mailboxes) != 1 || look.Mailboxes[0] != b.look.Mailboxes[0] || look.Others[0].Mailboxes != 4 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	// The forwarders as the broker tells of them, and nothing when it is older
	// and says nothing.
	if !reflect.DeepEqual(look.Forwarding, b.look.Forwarding) {
		t.Fatalf("%s", w.Body.String())
	}
	forwarding := b.look.Forwarding
	b.look.Forwarding = nil
	if w := websiteRequest(f.handler, "POST", sitePath(site, "email/move/look"), fmt.Sprintf(`{"expected_revision":%d,"migration":%q}`, site.Revision, testMove), cookie, csrf); w.Code != 200 || strings.Contains(w.Body.String(), "forwarding") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	b.look.Forwarding, b.asked = forwarding, b.asked[:len(b.asked)-1]
	b.move = hostaccounts.MailMove{Domain: "example.com", SourceHost: "old.example.net", Mailboxes: []hostaccounts.MovedMailbox{{Name: "info", State: "ready", Password: "old"}, {Name: "sales", State: "needs_password", Password: "old", Problem: "interrupted", Again: true}}}
	got = read(websiteRequest(f.handler, "POST", sitePath(site, "email/move/mailboxes"), bringBody(site, `[{"name":"info","size_mb":1024,"password":"old"},{"name":"sales","size_mb":50,"password":"new","new_password":"battery staple"}]`), cookie, csrf))
	if !got.Offered || got.SourceHost != "old.example.net" || !slices.Equal(got.Mailboxes, b.move.Mailboxes) {
		t.Fatalf("%+v", got)
	}
	id := site.AccountID
	if want := []string{"move " + id, fmt.Sprintf("look %s rev=%d from=%s actor=local-operator", id, site.Revision, testMove), fmt.Sprintf("bring %s rev=%d from=%s actor=local-operator info:1024:old:0 sales:50:new:14", id, site.Revision, testMove)}; !slices.Equal(b.asked, want) {
		t.Fatalf("%q", b.asked)
	}

	// Only the admin's own session: neither the website's customer nor a token.
	customer, customerCSRF := customerSession(t, f, cookie, csrf, "alice", loopback(f), site.AccountID)
	b.asked = nil
	for _, action := range []string{"", "/look", "/mailboxes"} {
		method, body := "POST", any(bringBody(site, "[]"))
		if action == "" {
			method, body = "GET", nil
		}
		if w := websiteRequest(f.handler, method, sitePath(site, "email/move"+action), body, customer, customerCSRF); w.Code != 403 {
			t.Fatalf("a customer's %q: %d %s", action, w.Code, w.Body.String())
		}
		r := httptest.NewRequest(method, "http://127.0.0.1:8080"+sitePath(site, "email/move"+action), nil)
		r.Header.Set("Authorization", "Bearer anything")
		w := httptest.NewRecorder()
		if f.handler.ServeHTTP(w, r); w.Code != 403 {
			t.Fatalf("a token's %q: %d %s", action, w.Code, w.Body.String())
		}
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "email/move/mailboxes"), bringBody(site, "[]"), cookie, "wrong"); w.Code != 403 {
		t.Fatalf("without the CSRF token: %d", w.Code)
	}
	// Nor does a stale page's or a malformed request reach the broker.
	for body, code := range map[string]int{
		strings.Replace(bringBody(site, "[]"), fmt.Sprintf(`:%d,`, site.Revision), `:99,`, 1): 409,
		bringBody(site, `{"name":"info"}`):                                           422,
		bringBody(site, `["info"]`):                                                  422,
		bringBody(site, `[{"name":"info","size_mb":"1","password":"old"}]`):          422,
		bringBody(site, `[{"name":"info","size_mb":-1,"password":"old"}]`):           422,
		bringBody(site, `[{"name":"info","size_mb":1,"password":"old","hash":"x"}]`): 422,
		bringBody(site, `[]`)[:40]:                                                   400,
		bringBody(site, `[{"name":"`+strings.Repeat("a", hostaccounts.MaxMailMoveRequest)+`","size_mb":1,"password":"old"}]`): 413,
	} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/move/mailboxes"), body, cookie, csrf); w.Code != code {
			t.Errorf("%.120s: %d %s", body, w.Code, w.Body.String())
		}
	}
	b.sitesBroker.mu.Lock()
	b.sitesBroker.accounts[0].State = "suspended"
	b.sitesBroker.mu.Unlock()
	for _, action := range []string{"/look", "/mailboxes"} {
		body := bringBody(site, "[]")
		if action == "/look" {
			body = strings.Replace(body, `,"mailboxes":[]`, "", 1)
		}
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/move"+action), body, cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), "Resume the website first") {
			t.Fatalf("suspended, %s: %d %s", action, w.Code, w.Body.String())
		}
	}
	if len(b.asked) != 0 {
		t.Fatalf("%q", b.asked)
	}
	// What was brought can still be read then.
	read(websiteRequest(f.handler, "GET", sitePath(site, "email/move"), nil, cookie, ""))
}

// Every refusal says what happened and the next step, in words of its own.
func TestWebsiteEmailMoveRefusalsSayWhatToDo(t *testing.T) {
	f, b, site := emailMoveFixture(t, nil)
	cookie, csrf := websiteSignIn(t, f)
	box := func(err error) error { return &hostaccounts.MailboxError{Err: err, Name: "info"} }
	step := func(name, detail string) error { return &hostaccounts.MigrationError{Step: name, Detail: detail} }
	seen := map[string]string{}
	for _, c := range []struct {
		action string
		err    error
		status int
		code   string
		why    string // begins with
		next   string // holds
	}{
		{"look", hostaccounts.ErrMailMoveEnded, 409, "ended", "The connection to the old server has ended, or what this server had unpacked of the backup file is deleted. Both last 24 hours at most.", "Connect again."},
		{"mailboxes", box(hostaccounts.ErrMailMoveChanged), 409, "changed", "info@example.com is gone from the old server, or its old password cannot come along.", "Look again"},
		{"mailboxes", box(hostaccounts.ErrMailMoveStopped), 503, "stopped", "The mail server stopped answering while it made info@example.com", "Wait a minute"},
		{"mailboxes", box(hostaccounts.ErrMailMoveUnsaved), 503, "stopped", "This server could not write to its own disk while it made info@example.com, so that one is not finished. The ones before it are here.", "free disk space"},
		{"mailboxes", hostaccounts.ErrMailMoveNotStarted, 503, "", "The mail server or the account service on this server did not answer.", "press Try again"},
		{"mailboxes", box(hostaccounts.ErrWebmailData), 503, "stopped", "Webmail on this server could not remove what an earlier mailbox of this name left there, so info@example.com was not made.", "bring the others again"},
		{"mailboxes", box(hostaccounts.ErrMailboxTaken), 409, "changed", "info@example.com exists here already. It was not touched", "Look again"},
		{"mailboxes", box(hostaccounts.ErrForwarderTaken), 409, "changed", "info@example.com is a forwarder here. It was not touched", "Look again"},
		{"mailboxes", box(hostaccounts.ErrMailboxPasswordWeak), 422, "stopped", "The mail server refused the new password for info@example.com", "Choose a longer password"},
		{"mailboxes", hostaccounts.ErrEmailAllowance, 409, "", "The mailboxes need more than this website's email allowance.", "Raise the allowance"},
		{"mailboxes", hostaccounts.ErrMailboxLimit, 409, "", "A website may have at most 100 mailboxes", "Bring fewer"},
		{"look", hostaccounts.ErrEmailOff, 409, "", "This server does not host email.", "--email --mail-host NAME"},
		{"look", hostaccounts.ErrEmailNotHosted, 409, "", "Email is not on for this website.", "turn email on"},
		{"look", hostaccounts.ErrNotFound, 503, "", "The account service on this server is older than this panel", "systemctl restart sifruno-broker"},
		{"look", hostaccounts.ErrRecovery, 503, "", websiteRecovery, "journalctl"},
		{"look", hostaccounts.ErrConflict, 409, "", "The website changed after the page loaded it", "Reload the page"},
		{"look", hostaccounts.ErrInvalid, 422, "", "The server refused the request as it was sent.", "connect again"},
		{"look", hostaccounts.ErrUnavailable, 503, "", "The mail server or the account service did not answer. Nothing was changed.", "press Try again"},
		{"mailboxes", hostaccounts.ErrUnavailable, 503, "stopped", "The server did not confirm the change, so the panel cannot tell", "Look at the list of mailboxes"},
		{"look", step("unreachable", ""), 422, "", "Sifruno could not reach the old server", "press Try again"},
		{"mailboxes", step("no_answer", ""), 422, "", "The old server did not answer in time.", "not overloaded"},
		{"look", step("key_refused", ""), 422, "", "The old server did not accept the migration key", "press Try again"},
		{"look", step("cpanel_tool", ""), 422, "", "cPanel's own tools on the old server did not answer properly.", "press Disconnect and connect with the WHM login."},
		{"look", step("mail_domain", "The old server has no account with the domain example.com."), 422, "", "The mailboxes could not be listed. The old server has no account with the domain example.com.", "Press Disconnect"},
		{"look", step("mail_list", "cPanel does not list the mailboxes of the account shop. It is suspended."), 422, "", "The mailboxes could not be listed. cPanel does not list the mailboxes of the account shop. It is suspended.", "unsuspended"},
	} {
		b.moveErr = c.err
		body := bringBody(site, `[{"name":"info","size_mb":1024,"password":"old"}]`)
		if c.action == "look" {
			body = fmt.Sprintf(`{"expected_revision":%d,"migration":%q}`, site.Revision, testMove)
		}
		w := websiteRequest(f.handler, "POST", sitePath(site, "email/move/"+c.action), body, cookie, csrf)
		var p struct{ Detail, Next, Technical, Code string }
		if json.Unmarshal(w.Body.Bytes(), &p) != nil || w.Code != c.status || p.Code != c.code || !strings.HasPrefix(p.Detail, c.why) || !strings.Contains(p.Next, c.next) {
			t.Errorf("%s %v: %d %s", c.action, c.err, w.Code, w.Body.String())
		}
		// The page sends many mailboxes in several requests, so a refusal of one
		// says nothing about all of them.
		if strings.Contains(strings.ToLower(p.Detail), "no mailbox was made") {
			t.Errorf("%v speaks of more than its own request: %q", c.err, p.Detail)
		}
		if other := seen[p.Detail]; other != "" {
			t.Errorf("%v says the same as %s", c.err, other)
		}
		seen[p.Detail] = c.err.Error()
	}
	// An account service of an older release does not know the route. The page
	// of a website that did not come from cPanel says nothing about that.
	read := func() (int, string) {
		w := websiteRequest(f.handler, "GET", sitePath(site, "email/move"), nil, cookie, "")
		return w.Code, w.Body.String()
	}
	b.moveErr = hostaccounts.ErrNotFound
	if code, body := read(); code != 200 || !strings.Contains(body, `"offered":false`) {
		t.Fatalf("%d %s", code, body)
	}
	b.move.Mailboxes = []hostaccounts.MovedMailbox{{Name: "info", State: "ready", Password: "old"}}
	if code, body := read(); code != 503 || !strings.Contains(body, "older than this panel") {
		t.Fatalf("%d %s", code, body)
	}
	b.moveErr = hostaccounts.ErrUnavailable
	if code, body := read(); code != 503 || !strings.Contains(body, "did not answer") {
		t.Fatalf("%d %s", code, body)
	}
}

// A new password typed for a mailbox is in no answer, log line or activity
// entry, also of a refused or malformed request.
func TestWebsiteEmailMoveKeepsPasswordsOut(t *testing.T) {
	dir := filepath.Join(realTempDir(t), "activity")
	store := openActivity(t, dir)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old); log.SetOutput(os.Stderr) })
	f, b, site := emailMoveFixture(t, store)
	cookie, csrf := websiteSignIn(t, f)
	const secret = "Sup3r-Secret-Passw0rd!"
	said := ""
	for _, one := range []string{
		`{"name":"info","size_mb":1024,"password":"new","new_password":%q}`,
		`{"name":"info","size_mb":"1024","password":"new","new_password":%q}`,
		`{"name":"info","size_mb":99999999999,"password":"new","new_password":%q}`,
		`{"name":"info","size_mb":1024,"password":"new","new_password":[%q]}`,
		`{"name":"info","size_mb":1024,"password":"new","newpassword":%q}`,
		`{"name":"info","size_mb":1024,"password":%q}`,
		`%q`,
	} {
		for _, b.moveErr = range []error{nil, hostaccounts.ErrInvalid, &hostaccounts.MailboxError{Err: hostaccounts.ErrMailboxPasswordWeak, Name: "info"}, hostaccounts.ErrUnavailable} {
			w := websiteRequest(f.handler, "POST", sitePath(site, "email/move/mailboxes"), bringBody(site, "["+fmt.Sprintf(one, secret)+"]"), cookie, csrf)
			said += w.Body.String() + fmt.Sprint(w.Header())
		}
	}
	store.Sync()
	entries := ""
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, err := os.ReadFile(path)
			entries += string(data)
			return err
		}
		return err
	})
	if err != nil || !strings.Contains(entries, "bring-website-mailboxes") {
		t.Fatalf("the activity record was not written: %v %q", err, entries)
	}
	for where, text := range map[string]string{"an answer": said, "the log": logged.String(), "the activity record": entries} {
		if strings.Contains(text, "Sup3r") {
			t.Errorf("the password is in %s: %s", where, text)
		}
	}
}
