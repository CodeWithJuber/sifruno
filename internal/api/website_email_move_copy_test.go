package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/activitylog"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/mailmove"
)

// emailCopyBroker adds the copy of old mail to the fake of the mailbox
// moves. A copy runs until it is stopped, or answers copyErr. connection is
// what the migration's id leads to.
type emailCopyBroker struct {
	*emailMoveBroker
	hostaccounts.MigrationService
	copyErr, stopErr error
	stop, copying    chan struct{}
	report           hostaccounts.MailCopyReport
	reportErr        error
	connection       hostaccounts.Migration
	connectionErr    error
	// reads is told how often the connection's record was read.
	reads func(n int)
	read  int
	// later is what happens right after the record was read once.
	later func()
}

func (b *emailCopyBroker) MailMove(ctx context.Context, id string) (hostaccounts.MailMove, error) {
	m, err := b.emailMoveBroker.MailMove(ctx, id)
	if b.later != nil {
		b.later()
		b.later = nil
	}
	return m, err
}

func (b *emailCopyBroker) CopyMail(ctx context.Context, id string, in hostaccounts.MailCopyInput, actor string) (hostaccounts.MailMove, error) {
	_ = b.moved(fmt.Sprintf("copy %s rev=%d from=%s name=%s actor=%s", id, in.ExpectedRevision, in.Migration, in.Name, actor))
	if b.copyErr != nil {
		return hostaccounts.MailMove{}, b.copyErr
	}
	b.copying <- struct{}{}
	select {
	case <-b.stop:
	case <-ctx.Done():
		return hostaccounts.MailMove{}, hostaccounts.ErrUnavailable
	}
	return copiedMove("stopped", "asked"), nil
}

func (b *emailCopyBroker) StopMailCopy(_ context.Context, id, actor string) (hostaccounts.MailMove, error) {
	_ = b.moved("stop " + id + " actor=" + actor)
	if b.stopErr != nil {
		return hostaccounts.MailMove{}, b.stopErr
	}
	select {
	case b.stop <- struct{}{}:
	case <-time.After(20 * time.Millisecond):
	}
	return copiedMove("stopped", "asked"), nil
}

func (b *emailCopyBroker) MailCopyReport(_ context.Context, id, name string) (hostaccounts.MailCopyReport, error) {
	return b.report, errors.Join(b.reportErr, b.moved("report "+id+" "+name))
}

func (b *emailCopyBroker) GetMigration(_ context.Context, id string) (hostaccounts.Migration, error) {
	if b.reads != nil {
		b.read++
		b.reads(b.read)
	}
	return b.connection, b.connectionErr
}

func copiedMove(state, problem string) hostaccounts.MailMove {
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	return hostaccounts.MailMove{Domain: "example.com", SourceHost: "old.example.net", Mailboxes: []hostaccounts.MovedMailbox{
		{Name: "info", State: "ready", Password: "old", Copy: &hostaccounts.MailCopy{State: state, Problem: problem, Found: 10, Copied: 4, NotCopied: 1, StartedAt: at, ChangedAt: at}},
		{Name: "sales", State: "ready", Password: "old"}, {Name: "desk", State: "needs_password", Password: "old", Problem: "interrupted"}}}
}

type copyFixture struct {
	siteFixture
	t      *testing.T
	b      *emailCopyBroker
	site   Website
	copies *mailmove.Runner
	folder string
	cookie *http.Cookie
	csrf   string
	// options are the handler's, with another fake for the account service.
	options func(hostaccounts.Service) Options
}

func mailCopyFixture(t *testing.T, activity *activitylog.Store) copyFixture {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	b := &emailCopyBroker{emailMoveBroker: &emailMoveBroker{emailBroker: &emailBroker{dnsBroker: &dnsBroker{sitesBroker: broker}}, move: copiedMove("running", "")},
		stop: make(chan struct{}), copying: make(chan struct{}, 10),
		connection: hostaccounts.Migration{ID: testMove, Host: "old.example.net", Pinned: "SHA256:x", ExpiresAt: time.Now().Add(time.Hour)},
		report:     hostaccounts.MailCopyReport{Name: "info", NotCopied: []hostaccounts.MailNotCopied{{Folder: "INBOX", Bytes: 60 << 20, Reason: "too_large"}}, Folders: []hostaccounts.MailFolderMoved{}}}
	folder := filepath.Join(realTempDir(t), "mail-moves")
	copies, err := mailmove.Open(folder, b, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); copies.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	options := func(accounts hostaccounts.Service) Options {
		return Options{Operator: f.manager, Accounts: accounts, Wizard: runner, Activity: activity, MailCopies: copies, Migrations: b, AllowedOrigins: []string{"http://127.0.0.1:8080"}}
	}
	f.handler = New(options(b))
	cookie, csrf := websiteSignIn(t, f)
	return copyFixture{f, t, b, site, copies, folder, cookie, csrf, options}
}

func (f copyFixture) post(action, body string) *httptest.ResponseRecorder {
	return websiteRequest(f.handler, "POST", sitePath(f.site, "email/"+action), body, f.cookie, f.csrf)
}

func (f copyFixture) body(names string) string {
	return fmt.Sprintf(`{"expected_revision":%d,"migration":%q,"mailboxes":%s}`, f.site.Revision, testMove, names)
}

func (f copyFixture) read(w *httptest.ResponseRecorder) (got WebsiteEmailMove) {
	f.t.Helper()
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		f.t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return got
}

// refused checks an answer's status, code, and how its words begin and go on.
func (f copyFixture) refused(w *httptest.ResponseRecorder, status int, code, why, next string) {
	f.t.Helper()
	var p struct{ Detail, Next, Code string }
	if json.Unmarshal(w.Body.Bytes(), &p) != nil || w.Code != status || p.Code != code || !strings.HasPrefix(p.Detail, why) || !strings.Contains(p.Next, next) {
		f.t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func (f copyFixture) nothingLeft() {
	f.t.Helper()
	if s, on := f.copies.State(f.site.AccountID); on {
		f.t.Fatalf("a copy is on: %+v", s)
	}
	if _, err := os.Lstat(filepath.Join(f.folder, f.site.AccountID+".json")); !errors.Is(err, os.ErrNotExist) {
		f.t.Fatalf("its file is there: %v", err)
	}
}

func TestWebsiteMailCopy(t *testing.T) {
	dir := filepath.Join(realTempDir(t), "activity")
	activity := openActivity(t, dir)
	f := mailCopyFixture(t, activity)
	id := f.site.AccountID
	got := f.read(f.post("move/copy", f.body(`["info","sales"]`)))
	if got.Copy == nil || !slices.Equal(got.Copy.Mailboxes, []string{"info", "sales"}) || got.Copy.Stopping {
		t.Fatalf("%+v", got.Copy)
	}
	<-f.b.copying
	got = f.read(websiteRequest(f.handler, "GET", sitePath(f.site, "email/move"), nil, f.cookie, ""))
	if got.Copy == nil || got.Copy.Waiting != "" || got.Mailboxes[0].Copy == nil || got.Mailboxes[0].Copy.Copied != 4 || got.Mailboxes[1].Copy != nil {
		t.Fatalf("%+v", got)
	}
	// Stopping needs no page that is up to date, and works while the website
	// is suspended.
	f.b.sitesBroker.mu.Lock()
	f.b.sitesBroker.accounts[0].State = "suspended"
	f.b.sitesBroker.accounts[0].Revision++
	f.b.sitesBroker.mu.Unlock()
	if got = f.read(f.post("move/stop", `{}`)); got.Copy != nil || got.Revision != f.site.Revision+1 {
		t.Fatalf("%+v", got)
	}
	f.nothingLeft()
	f.b.mu.Lock()
	want := []string{"move " + id, fmt.Sprintf("copy %s rev=%d from=%s name=info actor=local-operator", id, f.site.Revision, testMove), "move " + id, "stop " + id + " actor=local-operator"}
	if len(f.b.asked) < 4 || !slices.Equal(f.b.asked[:4], want) {
		t.Fatalf("%q", f.b.asked)
	}
	f.b.mu.Unlock()
	f.refused(f.post("move/copy", strings.Replace(f.body(`["info"]`), fmt.Sprint(f.site.Revision), fmt.Sprint(f.site.Revision+1), 1)), 409, "", "This website is suspended", "Resume the website first")
	f.nothingLeft()

	w := websiteRequest(f.handler, "GET", sitePath(f.site, "email/move/report/info"), nil, f.cookie, "")
	var report hostaccounts.MailCopyReport
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &report) != nil || len(report.NotCopied) != 1 || report.NotCopied[0].Reason != "too_large" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	f.b.reportErr = hostaccounts.ErrMailboxNotFound
	f.refused(websiteRequest(f.handler, "GET", sitePath(f.site, "email/move/report/info"), nil, f.cookie, ""), 404, "", "This mailbox is not here any more", "Reload")

	// Activity names what a person did and for which website, and not what the
	// runner asked for.
	activity.Sync()
	entries := ""
	if err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			raw, err := os.ReadFile(path)
			entries += string(raw)
			return err
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(entries, "\n") {
		if strings.Contains(line, "website-mail") && !strings.Contains(line, "example.com") {
			t.Errorf("without the website: %s", line)
		}
	}
	if strings.Count(entries, "copy-website-mail") != 2 || strings.Count(entries, "stop-website-mail-copy") != 1 {
		t.Errorf("%s", entries)
	}
}

func TestWebsiteMailCopyIsTheAdminsOwn(t *testing.T) {
	f := mailCopyFixture(t, nil)
	customer, customerCSRF := customerSession(t, f.siteFixture, f.cookie, f.csrf, "alice", loopback(f.siteFixture), f.site.AccountID)
	f.b.asked = nil
	for action, body := range map[string]string{"copy": f.body(`["info"]`), "stop": `{}`, "report/info": ""} {
		method, given := "POST", any(body)
		if body == "" {
			method, given = "GET", nil
		}
		path := sitePath(f.site, "email/move/"+action)
		if w := websiteRequest(f.handler, method, path, given, customer, customerCSRF); w.Code != 403 {
			t.Errorf("a customer's %s: %d %s", action, w.Code, w.Body.String())
		}
		r := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, bytes.NewReader([]byte(body)))
		r.Header.Set("Authorization", "Bearer anything")
		w := httptest.NewRecorder()
		if f.handler.ServeHTTP(w, r); w.Code != 403 {
			t.Errorf("a token's %s: %d %s", action, w.Code, w.Body.String())
		}
		if w := websiteRequest(f.handler, method, path, given, nil, ""); w.Code != 401 {
			t.Errorf("without a session, %s: %d", action, w.Code)
		}
		if method == "GET" {
			continue
		}
		if w := websiteRequest(f.handler, method, path, given, f.cookie, "wrong"); w.Code != 403 {
			t.Errorf("without the CSRF token, %s: %d", action, w.Code)
		}
	}
	// Nor does a stale page's or a malformed request begin anything.
	for body, code := range map[string]int{
		strings.Replace(f.body(`["info"]`), fmt.Sprintf(`:%d,`, f.site.Revision), `:99,`, 1): 409,
		f.body(`"info"`): 422, f.body(`[1]`): 422, f.body(`[]`): 422, f.body(`["info","info"]`): 422,
		f.body(`["info"],"all":true`): 422, f.body(`["info"]`)[:40]: 400,
		f.body(`["` + strings.Repeat("a", 16<<10) + `"]`): 413,
	} {
		if w := f.post("move/copy", body); w.Code != code {
			t.Errorf("%.120s: %d %s", body, w.Code, w.Body.String())
		}
	}
	if w := f.post("move/stop", `{"expected_revision":1}`); w.Code != 422 {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
	f.nothingLeft()
	for _, call := range f.b.asked {
		if !strings.HasPrefix(call, "move ") {
			t.Errorf("reached the account service: %s", call)
		}
	}
}

// A refusal comes before anything began, says so where that could be asked,
// and leaves a copy that is on as it is.
func TestWebsiteMailCopyRefusals(t *testing.T) {
	f := mailCopyFixture(t, nil)
	open := f.b.connection
	copying := func(why, code string, status int, next string) {
		t.Helper()
		f.refused(f.post("move/copy", f.body(`["info"]`)), status, code, why, next)
		f.nothingLeft()
		f.b.connection, f.b.connectionErr, f.b.moveErr = open, nil, nil
	}
	f.b.connectionErr = hostaccounts.ErrNotFound
	copying("The connection to the old server has ended, or what this server had unpacked of the backup file is deleted. Both last 24 hours at most.", "ended", 409, "Connect again. What was copied stays.")
	f.b.connection.ExpiresAt = time.Now().Add(-time.Second)
	copying("The connection to the old server has ended, or what", "ended", 409, "Connect again.")
	for _, via := range []string{hostaccounts.ViaServer, hostaccounts.ViaArchive} {
		f.b.connection.Via = via
		copying("This is no confirmed connection to a cPanel server", "", 422, "Connect again.")
	}
	f.b.connection.Pinned = ""
	copying("This is no confirmed connection to a cPanel server", "", 422, "Connect again.")
	f.b.connectionErr = hostaccounts.ErrUnavailable
	copying("The account service on this server did not answer. Nothing was started.", "", 503, "press Try again")
	f.b.moveErr = hostaccounts.ErrUnavailable
	copying("The mail server or the account service did not answer. Nothing was changed.", "", 503, "press Try again")
	f.b.moveErr = hostaccounts.ErrEmailNotHosted
	copying("Email is not on for this website.", "", 409, "turn email on")
	for _, name := range []string{"desk", "gone"} {
		f.refused(f.post("move/copy", f.body(`["info","`+name+`"]`)), 409, "", "One of these mailboxes was deleted here meanwhile, is not finished being made, or its move is finished. Nothing was started.", "press Copy the mail again")
		f.nothingLeft()
	}
	blocked := filepath.Join(f.folder, f.site.AccountID+".json")
	if err := os.MkdirAll(filepath.Join(blocked, "x"), 0700); err != nil {
		t.Fatal(err)
	}
	f.refused(f.post("move/copy", f.body(`["info"]`)), 503, "", "The panel could not write to its own disk what is to be copied, so nothing was started.", "free disk space")
	if err := os.RemoveAll(blocked); err != nil {
		t.Fatal(err)
	}
	f.nothingLeft()

	// Stop while the account service is away: it is remembered, and said.
	f.read(f.post("move/copy", f.body(`["info"]`)))
	<-f.b.copying
	f.b.sitesBroker.mu.Lock()
	f.b.sitesBroker.listErr = hostaccounts.ErrUnavailable
	f.b.sitesBroker.mu.Unlock()
	f.b.stopErr = hostaccounts.ErrUnavailable
	f.refused(f.post("move/stop", `{}`), 503, "", "The account service on this server does not answer, so it has not confirmed yet that the copy stopped.", "sifruno-broker")
	if s, on := f.copies.State(f.site.AccountID); !on || !s.Stopping {
		t.Fatalf("%+v %v", s, on)
	}
	// The account service answers for the stop, and not for the record.
	f.b.sitesBroker.mu.Lock()
	f.b.sitesBroker.listErr = nil
	f.b.sitesBroker.mu.Unlock()
	f.b.stopErr, f.b.moveErr = nil, hostaccounts.ErrUnavailable
	f.refused(f.post("move/stop", `{}`), 503, "", "The copy has stopped, but the page could not read how far it is.", "What was copied stays.")
	f.nothingLeft()
}

// A copy that ends while the page is read is not shown as over beside a record
// in which it still runs.
func TestWebsiteMailCopyIsReadWithItsRecord(t *testing.T) {
	f := mailCopyFixture(t, nil)
	f.read(f.post("move/copy", f.body(`["info"]`)))
	<-f.b.copying
	f.b.later = func() {
		if err := f.copies.Forget(f.site.AccountID); err != nil {
			t.Error(err)
		}
		f.b.move = copiedMove("done", "")
	}
	got := f.read(websiteRequest(f.handler, "GET", sitePath(f.site, "email/move"), nil, f.cookie, ""))
	if got.Copy != nil || got.Mailboxes[0].Copy.State != "done" {
		t.Fatalf("%+v beside %+v", got.Copy, got.Mailboxes[0].Copy)
	}
}

func TestWebsiteMailCopyWithoutItsRunner(t *testing.T) {
	fixture, _, site := emailMoveFixture(t, nil)
	cookie, csrf := websiteSignIn(t, fixture)
	f := copyFixture{siteFixture: fixture, t: t, site: site, cookie: cookie, csrf: csrf}
	f.refused(f.post("move/copy", f.body(`["info"]`)), 503, "", mailCopyNotSetUp, "systemctl restart sifruno")
	f.refused(f.post("move/stop", `{}`), 503, "", mailCopyNotSetUp, "systemctl restart sifruno")
}

// What is left to copy goes with the mailbox, with the website's email and
// with the website.
func TestWebsiteMailCopyGoesWithTheWebsite(t *testing.T) {
	begin := func(t *testing.T) copyFixture {
		f := mailCopyFixture(t, nil)
		f.b.copyErr = hostaccounts.ErrMailMoveEnded // it waits for a connection
		f.read(f.post("move/copy", f.body(`["info","sales"]`)))
		return f
	}
	t.Run("mailbox", func(t *testing.T) {
		f := begin(t)
		remove := func(name string) {
			t.Helper()
			if w := f.post("mailboxes/delete", fmt.Sprintf(`{"expected_revision":%d,"expected_version":"v","name":%q}`, f.site.Revision, name)); w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
		}
		remove("info")
		if s, on := f.copies.State(f.site.AccountID); !on || !slices.Equal(s.Names, []string{"sales"}) {
			t.Fatalf("%+v %v", s, on)
		}
		remove("sales")
		f.nothingLeft()
	})
	t.Run("email", func(t *testing.T) {
		f := begin(t)
		if w := f.post("disable", fmt.Sprintf(`{"expected_revision":%d,"domain":"example.com"}`, f.site.Revision)); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		f.nothingLeft()
	})
	t.Run("website", func(t *testing.T) {
		f := begin(t)
		if w := websiteRequest(f.handler, "POST", sitePath(f.site, "delete"), map[string]any{"expected_revision": f.site.Revision, "confirm_domain": f.site.Domain}, f.cookie, f.csrf); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		f.nothingLeft()
	})
	t.Run("hosting account", func(t *testing.T) {
		f := begin(t)
		if w := websiteRequest(f.handler, "POST", "/api/v1/accounts/"+f.site.AccountID+"/delete", map[string]any{"expected_revision": f.site.Revision, "reason": "customer left"}, f.cookie, f.csrf); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		f.nothingLeft()
	})
}
