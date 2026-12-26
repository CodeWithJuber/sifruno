package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
)

// emailFinishBroker adds the end of the move to the fake of the copies. It
// answers as client_mailfinish.go says: with an error those before the
// mailbox it names are finished, and the record says how far each is.
type emailFinishBroker struct {
	*emailCopyBroker
	finishErr error
	// at is the mailbox that finishErr is about; none before it when empty.
	at string
}

func (b *emailFinishBroker) FinishMailMove(ctx context.Context, id string, in hostaccounts.MailFinishInput, actor string) (hostaccounts.MailMove, error) {
	_ = b.moved(fmt.Sprintf("finish %s rev=%d names=%s actor=%s", id, in.ExpectedRevision, in.Names, actor))
	if deadline, ok := ctx.Deadline(); !ok || deadline.IsZero() {
		return hostaccounts.MailMove{}, errors.New("asked without a limit")
	}
	if b.finishErr != nil && b.at == "" {
		return hostaccounts.MailMove{}, b.finishErr
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.move.Mailboxes = slices.Clone(b.move.Mailboxes)
	for _, name := range in.Names {
		i := slices.IndexFunc(b.move.Mailboxes, func(m hostaccounts.MovedMailbox) bool { return m.Name == name })
		if name == b.at {
			if !errors.Is(b.finishErr, hostaccounts.ErrMailMoveStopped) { // that one was not begun
				b.move.Mailboxes[i].Finish = hostaccounts.FinishBegun
			}
			return hostaccounts.MailMove{}, b.finishErr
		}
		b.move.Mailboxes[i].Finish = hostaccounts.FinishDone
		b.move.Mailboxes[i].CopyUntil = nil
	}
	return b.move, nil
}

func mailFinishFixture(t *testing.T) (copyFixture, *emailFinishBroker) {
	t.Helper()
	f := mailCopyFixture(t, nil)
	b := &emailFinishBroker{emailCopyBroker: f.b}
	b.move = copiedMove("done", "")
	f.handler = New(f.options(b))
	return f, b
}

func (f copyFixture) finish(names string) *httptest.ResponseRecorder {
	return f.post("move/finish", fmt.Sprintf(`{"expected_revision":%d,"names":%s}`, f.site.Revision, names))
}

func finishes(m WebsiteEmailMove) string {
	out := []string{}
	for _, box := range m.Mailboxes {
		out = append(out, box.Name+":"+box.Finish)
	}
	return strings.Join(out, " ")
}

func TestWebsiteMailFinish(t *testing.T) {
	f, b := mailFinishFixture(t)
	got := f.read(f.finish(`["info"]`))
	if finishes(got) != "info:done sales: desk:" || got.Mailboxes[0].Copy == nil || got.Copy != nil {
		t.Fatalf("%+v", got)
	}
	b.mu.Lock()
	want := fmt.Sprintf("finish %s rev=%d names=[info] actor=local-operator", f.site.AccountID, f.site.Revision)
	if !slices.Contains(b.asked, want) {
		t.Fatalf("%q", b.asked)
	}
	b.mu.Unlock()
	// Its old mail is not copied any more, and the other mailbox's is.
	f.refused(f.post("move/copy", f.body(`["info","sales"]`)), 409, "", "One of these mailboxes was deleted here meanwhile, is not finished being made, or its move is finished. Nothing was started.", "Look at the list")
	f.nothingLeft()
	f.read(f.post("move/copy", f.body(`["sales"]`)))
	<-b.copying
	// One that is on its way, or waits, is stopped first.
	f.refused(f.finish(`["info","sales"]`), 409, "copying", "The old mail of these mailboxes is still being copied, so nothing was finished.", "Press Stop")
	b.mu.Lock()
	if last := b.asked[len(b.asked)-1]; strings.HasPrefix(last, "finish") {
		t.Errorf("the account service was asked: %s", last)
	}
	b.mu.Unlock()
	// A copy of another mailbox is no hindrance.
	f.read(f.finish(`["info"]`))
	if got = f.read(f.post("move/stop", `{}`)); got.Copy != nil {
		t.Fatalf("%+v", got.Copy)
	}
	if got = f.read(f.finish(`["info","sales"]`)); finishes(got) != "info:done sales:done desk:" {
		t.Fatalf("%+v", got)
	}
}

// What the account service refused, or did not say, and what is left of it.
func TestWebsiteMailFinishRefusals(t *testing.T) {
	named := func(err error) error { return &hostaccounts.MailboxError{Err: err, Name: "sales"} }
	for _, c := range []struct {
		err             error
		at              string
		status          int
		code, why, next string
	}{
		{named(hostaccounts.ErrMailFinishKey), "sales", 503, "stopped", "The mail server did not confirm that the key for adding old mail to sales@example.com is gone, so that mailbox is not finished. The ones before it are.", "check the stalwart service"},
		{hostaccounts.ErrMailCopyBusy, "", 409, "copying", "The old mail of these mailboxes is still being copied, so nothing was finished.", "Press Stop"},
		{named(hostaccounts.ErrMailFinishState), "sales", 503, "stopped", "This server could not read what it keeps for the move of sales@example.com, so that mailbox is not finished. The ones before it are.", "says what it could not read (journalctl -u sifruno-broker)"},
		{hostaccounts.ErrMailFinishState, "", 503, "", "This server could not read its record of the mailboxes that were brought, so nothing was finished.", "says what it could not read (journalctl -u sifruno-broker)"},
		{named(hostaccounts.ErrMailCopyBusy), "sales", 409, "stopped", "A copy of old mail into sales@example.com was still running and did not stop, so that mailbox is not finished. The ones before it are.", "Wait a minute"},
		{hostaccounts.ErrMailCopyNotReady, "", 409, "stopped", "One of these mailboxes was deleted here meanwhile, or is not finished being made.", "press Finish again"},
		{hostaccounts.ErrMailboxNotFound, "", 409, "stopped", "One of these mailboxes was deleted here meanwhile", "press Finish again"},
		{named(hostaccounts.ErrMailMoveUnsaved), "sales", 503, "stopped", "This server could not write to its own disk, so sales@example.com is not finished.", "free disk space"},
		{hostaccounts.ErrInvalid, "", 422, "", "The request names no mailbox, one twice, or more than 100, so nothing was finished.", "Reload"},
		{hostaccounts.ErrNotFound, "", 503, "", "The account service on this server is older than this page and cannot finish a move yet, so nothing was finished.", "systemctl restart sifruno-broker"},
		{hostaccounts.ErrConflict, "", 409, "", "The website changed after the page loaded it", "Reload"},
		{hostaccounts.ErrEmailNotHosted, "", 409, "", "Email is not on for this website.", "turn email on"},
		{hostaccounts.ErrEmailOff, "", 409, "", "This server does not host email.", "install.sh"},
		{hostaccounts.ErrRecovery, "", 503, "", websiteRecovery, "journalctl"},
		{hostaccounts.ErrMailMoveNotStarted, "", 503, "", "The mail server or the account service on this server did not answer, so nothing was finished.", "sifruno-broker and stalwart"},
		{hostaccounts.ErrUnavailable, "", 503, "stopped", "The server did not confirm the change, so the panel cannot tell which mailboxes are finished.", "press Finish again"},
	} {
		f, b := mailFinishFixture(t)
		b.finishErr, b.at = c.err, c.at
		f.refused(f.finish(`["info","sales"]`), c.status, c.code, c.why, c.next)
		want := "info: sales: desk:"
		if c.at != "" {
			want = "info:done sales:begun desk:"
		}
		if got := f.read(websiteRequest(f.handler, "GET", sitePath(f.site, "email/move"), nil, f.cookie, "")); finishes(got) != want {
			t.Errorf("%v: %s", c.err, finishes(got))
		}
		if c.at == "" {
			continue
		}
		// Neither of the two is copied into any more, and asking again goes on.
		f.refused(f.post("move/copy", f.body(`["sales"]`)), 409, "", "One of these mailboxes was deleted here meanwhile", "Look at the list")
		b.finishErr, b.at = nil, ""
		if got := f.read(f.finish(`["sales"]`)); finishes(got) != "info:done sales:done desk:" {
			t.Errorf("%v: %s", c.err, finishes(got))
		}
	}
}

// The website was changed between two mailboxes: the second was not begun.
func TestWebsiteMailFinishStoppedBetween(t *testing.T) {
	f, b := mailFinishFixture(t)
	b.finishErr, b.at = &hostaccounts.MailboxError{Err: hostaccounts.ErrMailMoveStopped, Name: "sales"}, "sales"
	f.refused(f.finish(`["info","sales"]`), 503, "stopped", "This website was changed meanwhile, or the mail server stopped answering, so sales@example.com is not finished. The ones before it are.", "press Finish again")
	if got := f.read(websiteRequest(f.handler, "GET", sitePath(f.site, "email/move"), nil, f.cookie, "")); finishes(got) != "info:done sales: desk:" {
		t.Errorf("%s", finishes(got))
	}
}

func TestWebsiteMailFinishIsTheAdminsOwn(t *testing.T) {
	f, b := mailFinishFixture(t)
	customer, customerCSRF := customerSession(t, f.siteFixture, f.cookie, f.csrf, "alice", loopback(f.siteFixture), f.site.AccountID)
	path, body := sitePath(f.site, "email/move/finish"), fmt.Sprintf(`{"expected_revision":%d,"names":["info"]}`, f.site.Revision)
	if w := websiteRequest(f.handler, "POST", path, body, customer, customerCSRF); w.Code != 403 {
		t.Errorf("a customer's: %d %s", w.Code, w.Body.String())
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1:8080"+path, bytes.NewReader([]byte(body)))
	r.Header.Set("Authorization", "Bearer anything")
	w := httptest.NewRecorder()
	if f.handler.ServeHTTP(w, r); w.Code != 403 {
		t.Errorf("a token's: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", path, body, nil, ""); w.Code != 401 {
		t.Errorf("without a session: %d", w.Code)
	}
	if w := websiteRequest(f.handler, "POST", path, body, f.cookie, "wrong"); w.Code != 403 {
		t.Errorf("without the CSRF token: %d", w.Code)
	}
	for body, code := range map[string]int{
		`{"names":["info"]}`: 422, `{"expected_revision":99,"names":["info"]}`: 409,
		strings.Replace(body, `["info"]`, `"info"`, 1): 422, strings.Replace(body, `["info"]`, `[1]`, 1): 422,
		strings.Replace(body, `"]}`, `"],"all":true}`, 1): 422, body[:len(body)-2]: 400,
		strings.Replace(body, "info", strings.Repeat("a", 16<<10), 1): 413,
	} {
		if w := f.post("move/finish", body); w.Code != code {
			t.Errorf("%.120s: %d, not %d: %s", body, w.Code, code, w.Body.String())
		}
	}
	b.sitesBroker.mu.Lock()
	b.sitesBroker.accounts[0].State = "suspended"
	b.sitesBroker.mu.Unlock()
	f.refused(f.finish(`["info"]`), 409, "", "This website is suspended or not set up yet", "Resume the website first")
	for _, call := range b.asked {
		if strings.HasPrefix(call, "finish") {
			t.Errorf("reached the account service: %s", call)
		}
	}
}

// An account service's client without the operation, and what the record of
// changes says.
func TestWebsiteMailFinishWithoutItsOperationAndInActivity(t *testing.T) {
	f := mailCopyFixture(t, nil)
	f.refused(f.finish(`["info"]`), 503, "", "The account service on this server is older than this page and cannot finish a move yet, so nothing was finished.", "systemctl restart sifruno-broker")

	dir := filepath.Join(realTempDir(t), "activity")
	activity := openActivity(t, dir)
	f, b := mailFinishFixture(t)
	options := f.options(b)
	options.Activity = activity
	f.handler = New(options)
	f.read(f.finish(`["info"]`))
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
	if !strings.Contains(entries, "finish-website-mail-move") || !strings.Contains(entries, "example.com") {
		t.Errorf("%s", entries)
	}
}
