//go:build linux

package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func (p *movePeer) finish(names ...string) (MailMove, error) {
	return p.s.finishMailMove(context.Background(), p.a.ID, MailFinishInput{p.a.Revision, names}, "test operator")
}

// ends is how far the end of each mailbox's move is, by what a GET says.
func (p *movePeer) ends(t *testing.T) string {
	t.Helper()
	m, err := p.s.mailMove(context.Background(), p.a.ID)
	if err != nil || !m.valid() {
		t.Fatalf("%+v %v", m, err)
	}
	out := []string{}
	for _, b := range m.Mailboxes {
		if (b.CopyUntil == nil) != (b.Finish != "") {
			t.Errorf("%s: finish %q, and it can be copied until %v", b.Name, b.Finish, b.CopyUntil)
		}
		out = append(out, strings.TrimSpace(b.Name+" "+b.Finish))
	}
	return strings.Join(out, ", ")
}

// kept are the files the broker keeps for a mailbox.
func (p *movePeer) kept(name string) string {
	all, _ := os.ReadDir(filepath.Dir(p.keyFile(name)))
	out := []string{}
	for _, f := range all {
		out = append(out, f.Name())
	}
	return strings.Join(out, " ")
}

func (p *movePeer) keys(name string) int { return len(p.mail.named(name).appPasswords) }

// readOnly makes the database one that takes no change, until the function it
// answers is called.
func (p *movePeer) readOnly(t *testing.T) (writable func()) {
	t.Helper()
	path := p.s.db.Path()
	open := func(readOnly bool) {
		if err := p.s.db.Close(); err != nil {
			t.Fatal(err)
		}
		db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: time.Second, ReadOnly: readOnly})
		if err != nil {
			t.Fatal(err)
		}
		p.s.db = db
	}
	open(true)
	return func() { open(false) }
}

// cutOff leaves what a broker leaves that is stopped while a batch for Junk
// is on its way: it arrived, nobody knows that, and the spam filter learned
// from it.
func (p *copyPeer) cutOff(t *testing.T) {
	t.Helper()
	p.cutShort()
	p.restart()
	if got := p.kept("info"); got != "copied copy intent key samples" || p.samples() == "s1 s2 s3 s4" || brief(p.now(t)) != "stopped interrupted found 7 copied 3 not 0" {
		t.Fatal(got, "; ", p.samples(), "; ", brief(p.now(t)))
	}
}

// cutShort is the same with a broker that goes on, and could not write any of
// it down.
func (p *copyPeer) cutShort() {
	dead := errors.New("the broker is gone")
	p.imap.append = func(n int, _ string, batch []oldLetter) (int, string) {
		if n < 2 {
			return len(batch), ""
		}
		p.s.copies.running().cancel(dead)
		return len(batch), "cut"
	}
	p.s.copies.step = func(string) error { return context.Cause(p.s.copies.running().ctx) }
	p.copy()
	p.imap.append, p.s.copies.step = nil, nil
}

// Finishing takes the key away and what was kept for copying, needs no old
// server, and changes nothing else: the mailbox opens with its password, its
// mail and the report stay.
func TestMailFinish(t *testing.T) {
	ctx := context.Background()
	p := copyFixture(t)
	c := p.routes()
	p.old.put(t, "cur/1700000009.M1P1.old:2,S", "")
	copied := p.copied(t)
	if brief(&copied) != "done found 8 copied 7 not 1" || p.ends(t) != "info" || p.keys("info") != 1 {
		t.Fatal(brief(&copied), p.ends(t), p.keys("info"))
	}
	phone := fakeAppPassword{"p1", "app_ThePersonsOwnPhone01234567", map[string]any{"description": "my phone"}}
	p.mail.named("info").appPasswords = append(p.mail.named("info").appPasswords, phone)
	p.closeMigration()
	calls := len(p.old.calls)
	p.movePeer.old.removed = true

	m, err := c.FinishMailMove(ctx, p.a.ID, MailFinishInput{p.a.Revision, []string{"info"}}, "test operator")
	if err != nil || len(m.Mailboxes) != 1 || m.Mailboxes[0].Finish != FinishDone || m.Mailboxes[0].CopyUntil != nil || m.Mailboxes[0].Copy == nil || !m.Mailboxes[0].Copy.UpTo.Equal(*copied.UpTo) || brief(m.Mailboxes[0].Copy) != brief(&copied) {
		t.Fatalf("%+v %v %s", m, err, p.log)
	}
	if left := p.mail.named("info").appPasswords; len(left) != 1 || left[0].id != "p1" {
		t.Error("app passwords left: ", len(left))
	}
	if got := p.kept("info"); got != "copy" {
		t.Error("kept: ", got)
	}
	if got := p.imap.has(); !slices.Equal(got, oldLetters) || !p.opens("info", oldPasswordOf("info")) || p.samples() != "s1 s2 s3 s4" {
		t.Error(got, p.samples())
	}
	if len(p.old.calls) != calls {
		t.Error("the old server was asked: ", p.old.calls[calls:])
	}
	p.restart()
	r, err := c.MailCopyReport(ctx, p.a.ID, "info")
	if err != nil || len(r.NotCopied) != 1 || p.ends(t) != "info done" || p.now(t).Added != 7 {
		t.Errorf("%+v %v %s", r, err, p.ends(t))
	}

	// Asking again changes and asks nothing; nothing is copied any more.
	asked := len(p.mail.calls)
	p.s.copies.step = func(name string) error { t.Error("again: ", name); return nil }
	if m, err = c.FinishMailMove(ctx, p.a.ID, MailFinishInput{p.a.Revision, []string{"info"}}, "test operator"); err != nil || m.Mailboxes[0].Finish != FinishDone {
		t.Errorf("%+v %v", m, err)
	}
	if again := p.mail.calls[asked:]; slices.ContainsFunc(again, func(call string) bool { return strings.HasPrefix(call, "info@") }) {
		t.Error(again)
	}
	for range 2 { // without a connection to the old server, and with one
		if _, err = c.CopyMail(ctx, p.a.ID, MailCopyInput{p.migration, p.a.Revision, "info"}, "test operator"); !errors.Is(err, ErrMailCopyNotReady) || p.run.runs != 0 {
			t.Error(err)
		}
		p.migration, p.movePeer.old.removed = p.connect(t), false
	}
	if got := statusOf(p.look(t)); !strings.Contains(got, "info moved") {
		t.Error(got)
	}
	if _, err = p.bring(keep("info")); !errors.Is(err, ErrMailboxTaken) {
		t.Error(err)
	}
	if p.log.String() != "" {
		t.Error(p.log)
	}
}

// For the mailbox itself, and for those after it, a finished move is over.
func TestMailFinishIsNotInTheWay(t *testing.T) {
	ctx := context.Background()
	p := copyFixture(t)
	p.copied(t)
	if _, err := p.finish("info"); err != nil {
		t.Fatal(err)
	}
	// The next mailbox is brought, and its mail copied.
	if _, err := p.bring(keep("sales")); err != nil {
		t.Fatal(err)
	}
	p.movePeer.old.answers[oldForms] = oldAt + "sales/cur\x00"
	m, err := p.s.copyMail(ctx, p.a.ID, MailCopyInput{p.migration, p.a.Revision, "sales"}, "test operator")
	if err != nil || len(m.Mailboxes) != 2 || brief(m.Mailboxes[1].Copy) != "done found 7 copied 7 not 0" || p.ends(t) != "info done, sales" {
		t.Fatalf("%+v %v", m, err)
	}
	// Its password and size are a person's to change, and it gets no key.
	const theirs = "A-password-somebody-chose-1"
	_, err1 := p.s.setMailboxPassword(ctx, p.a.ID, MailboxPasswordInput{p.a.Revision, "info", theirs}, "test operator")
	_, err2 := p.s.setMailboxQuota(ctx, p.a.ID, MailboxQuotaInput{p.a.Revision, "info", 300}, "test operator")
	if err1 != nil || err2 != nil || !p.opens("info", theirs) || p.keys("info") != 0 || p.ends(t) != "info done, sales" {
		t.Error(err1, err2, p.keys("info"), p.ends(t))
	}
	for _, state := range []string{"suspended", "active"} {
		if p.a, err = p.s.setState(ctx, p.a.ID, StateInput{state, p.a.Revision, "Synthetic"}, "test operator"); err != nil {
			t.Fatal(err)
		}
	}
	if p.ends(t) != "info done, sales" || !p.opens("info", theirs) {
		t.Error(p.ends(t))
	}
	// Deleted, it takes its report along, and can be brought anew.
	if _, err = p.s.deleteMailbox(ctx, p.a.ID, DeleteMailboxInput{p.a.Revision, seen(t, p.s, p.a), "info"}, "test operator"); err != nil || p.ends(t) != "sales" || p.kept("info") != "" {
		t.Error(err, p.ends(t), p.kept("info"))
	}
	if _, err = p.bring(keep("info")); err != nil || p.ends(t) != "sales, info" || p.keys("info") != 1 {
		t.Error(err, p.ends(t))
	}
	if _, err = p.finish("sales", "info"); err != nil || p.ends(t) != "sales done, info done" {
		t.Error(err, p.ends(t))
	}
	if _, err = p.s.disableEmail(ctx, p.a.ID, DisableEmailInput{p.a.Revision, "fixture.test"}, "test operator"); err != nil || p.ends(t) != "" {
		t.Error(err, p.ends(t))
	}
	if left, _ := os.ReadDir(filepath.Join(p.s.opts.StateDir, "mailmove")); len(left) != 0 {
		t.Error(left)
	}
}

// What can be refused is refused before the first mailbox is begun.
func TestMailFinishRefused(t *testing.T) {
	ctx := context.Background()
	for _, one := range []struct {
		name   string
		want   error
		change func(t *testing.T, p *copyPeer, in *MailFinishInput)
	}{
		{"an older revision", ErrConflict, func(_ *testing.T, _ *copyPeer, in *MailFinishInput) { in.ExpectedRevision++ }},
		{"a name twice", ErrInvalid, func(_ *testing.T, _ *copyPeer, in *MailFinishInput) { in.Names = []string{"info", "info"} }},
		{"one that no move made", ErrMailCopyNotReady, func(_ *testing.T, _ *copyPeer, in *MailFinishInput) { in.Names = []string{"info", "sales"} }},
		{"one that is not made to the end", ErrMailCopyNotReady, func(t *testing.T, p *copyPeer, in *MailFinishInput) {
			if _, err := p.bring(keep("sales")); err != nil {
				t.Fatal(err)
			}
			p.edit(t, func(r *mailMoveRecord) {
				r.Mailboxes[1].State, r.Mailboxes[1].Problem = MovedNeedsPassword, MovedInterrupted
			})
			in.Names = []string{"info", "sales"}
		}},
		{"a suspended website", ErrConflict, func(t *testing.T, p *copyPeer, in *MailFinishInput) {
			a, err := p.s.setState(ctx, p.a.ID, StateInput{"suspended", p.a.Revision, "Synthetic"}, "test operator")
			if err != nil {
				t.Fatal(err)
			}
			in.ExpectedRevision = a.Revision
		}},
		{"no answer of the mail server", ErrMailMoveNotStarted, func(_ *testing.T, p *copyPeer, _ *MailFinishInput) { p.mail.down = true }},
		{"no copies on this server", ErrMailMoveNotStarted, func(_ *testing.T, p *copyPeer, _ *MailFinishInput) { p.s.copies.runner = nil }},
	} {
		p := copyFixture(t)
		in := MailFinishInput{p.a.Revision, []string{"info"}}
		one.change(t, p, &in)
		if _, err := p.s.finishMailMove(ctx, p.a.ID, in, "test operator"); !errors.Is(err, one.want) || errors.As(err, new(*MailboxError)) {
			t.Errorf("%s: %v", one.name, err)
		}
		if !p.s.emailMu.TryLock() {
			t.Fatalf("%s: nobody can change email any more", one.name)
		}
		p.s.emailMu.Unlock()
		p.mail.down = false
		if r, err := p.s.mailMoveOf(p.a.ID, "fixture.test"); err != nil || r.Mailboxes[0].Finish != "" || p.keys("info") != 1 || p.kept("info") != "key" {
			t.Errorf("%s: %+v %v, %d keys, kept %s", one.name, r, err, p.keys("info"), p.kept("info"))
		}
	}
}

// One that is being copied is busy, and goes on; the others are not.
func TestMailFinishWhileOneIsCopied(t *testing.T) {
	p := copyFixture(t)
	if _, err := p.bring(keep("sales")); err != nil {
		t.Fatal(err)
	}
	c, ctx := p.routes(), context.Background()
	p.old.list = func() error {
		p.old.list = nil
		if _, err := c.FinishMailMove(ctx, p.a.ID, MailFinishInput{p.a.Revision, []string{"sales", "info"}}, "test operator"); !errors.Is(err, ErrMailCopyBusy) || p.ends(t) != "info, sales" || p.keys("sales") != 1 {
			t.Error(err, p.ends(t))
		}
		if _, err := c.FinishMailMove(ctx, p.a.ID, MailFinishInput{p.a.Revision, []string{"sales"}}, "test operator"); err != nil || p.ends(t) != "info, sales done" {
			t.Error(err, p.ends(t))
		}
		return nil
	}
	m, err := p.copy()
	if err != nil || brief(m.Mailboxes[0].Copy) != "done found 7 copied 7 not 0" || p.log.String() != "" {
		t.Errorf("%+v %v; %s", m, err, p.log)
	}
}

// A copy that begins just when Finish looked is ended before the key goes,
// and when it cannot be ended, the key does not count as gone.
func TestMailFinishEndsACopyThatSlippedIn(t *testing.T) {
	p := copyFixture(t)
	finish := func() (string, error) {
		move, err := p.s.mailMoveOf(p.a.ID, "fixture.test")
		if err != nil {
			t.Fatal(err)
		}
		p.s.emailMu.Lock()
		defer p.s.emailMu.Unlock()
		err = p.s.finishMailbox(context.Background(), &move, &move.Mailboxes[0])
		return p.ends(t), err
	}
	stuck := p.s.copies.begin(context.Background(), p.a.ID, "info")
	if state, err := finish(); !errors.Is(err, ErrMailCopyBusy) || errors.Is(err, ErrMailFinishKey) || state != "info begun" || p.keys("info") != 1 || p.kept("info") != "key" || context.Cause(stuck.ctx) == nil {
		t.Fatal("one that cannot be ended: ", err, state, p.kept("info"))
	}
	p.s.copies.finish(stuck)
	p.edit(t, func(r *mailMoveRecord) { r.Mailboxes[0].Finish = "" })

	var state string
	done := make(chan error, 1)
	p.imap.append = func(n int, _ string, batch []oldLetter) (int, string) {
		if n == 2 {
			go func() {
				var err error
				state, err = finish()
				done <- err
			}()
			time.Sleep(200 * time.Millisecond)
		}
		return len(batch), ""
	}
	m, err := p.copy()
	if err != nil || m.Mailboxes[0].Copy.Problem != CopyAsked || m.Mailboxes[0].Finish == "" {
		t.Fatalf("the copy: %+v %v", m, err) // without its second batch nobody finishes
	}
	if err = <-done; err != nil || state != "info done" || p.keys("info") != 0 || p.kept("info") != "copy" || p.imap.appends != 2 {
		t.Errorf("%v; %s, %d keys, kept %s, %d batches", err, state, p.keys("info"), p.kept("info"), p.imap.appends)
	}
}

// Only the mail server's word that a key opens nothing ends a move. Until it
// says so the mailbox is begun and its key is kept to ask again; those before
// it are finished, and those after it are as they were.
func TestMailFinishTakesOnlyAClearAnswer(t *testing.T) {
	is := func(one, of string) bool { return one == of }
	for _, one := range []struct {
		name   string
		change func(p *copyPeer)
	}{
		{"it is gone before the removal", func(p *copyPeer) {
			p.mail.signIn = func(address, _ string) int { return map[bool]int{true: 503}[is(address, "sales@fixture.test")] }
		}},
		{"it is gone after the removal", func(p *copyPeer) {
			p.mail.signIn = func(address, _ string) int {
				return map[bool]int{true: 503}[is(address, "sales@fixture.test") && p.keys("sales") == 0]
			}
		}},
		{"it says so and does not do it", func(p *copyPeer) {
			p.mail.signIn = func(address, _ string) int {
				p.mail.hook = func(method string, args map[string]any) (string, any, bool) {
					return method, map[string]any{"destroyed": args["destroy"]}, is(method, "x:AppPassword/set") && is(address, "sales@fixture.test")
				}
				return 0
			}
		}},
		{"the mailbox was shut just then", func(p *copyPeer) {
			p.mail.signIn = func(address, _ string) int { return map[bool]int{true: 403}[is(address, "sales@fixture.test")] }
		}},
	} {
		p := copyFixture(t)
		if _, err := p.bring(keep("sales"), BringMailbox{"desk", 200, PasswordNew, "Autumn-kites-88 hum"}); err != nil {
			t.Fatal(err)
		}
		one.change(p)
		_, err := p.routes().FinishMailMove(context.Background(), p.a.ID, MailFinishInput{p.a.Revision, []string{"info", "sales", "desk"}}, "test operator")
		var which *MailboxError
		if !errors.Is(err, ErrMailFinishKey) || !errors.As(err, &which) || which.Name != "sales" {
			t.Errorf("%s: %v", one.name, err)
		}
		if got := p.ends(t); got != "info done, sales begun, desk" || p.kept("sales") != "key" || p.keys("desk") != 1 {
			t.Errorf("%s: %s; kept %s", one.name, got, p.kept("sales"))
		}
		if _, err = p.s.copyMail(context.Background(), p.a.ID, MailCopyInput{p.migration, p.a.Revision, "sales"}, "test operator"); !errors.Is(err, ErrMailCopyNotReady) {
			t.Errorf("%s: a copy: %v", one.name, err)
		}
		if log := p.log.String(); strings.Contains(log, "app_") || strings.Contains(log, "sales") {
			t.Errorf("%s: the log says %q", one.name, log)
		}
		p.mail.signIn, p.mail.hook = nil, nil
		if _, err = p.finish("info", "sales", "desk"); err != nil || p.ends(t) != "info done, sales done, desk done" || p.keys("sales")+p.keys("desk") != 0 {
			t.Errorf("%s: again: %v, %s", one.name, err, p.ends(t))
		}
	}
}

// A key that opens nothing any more is gone, whoever removed it. One in a
// file that cannot be read is not known to be.
func TestMailFinishWithoutAKey(t *testing.T) {
	for _, one := range []struct {
		name   string
		change func(p *copyPeer) error
		want   error
	}{
		{"it ended", func(p *copyPeer) error { p.mail.named("info").appPasswords = nil; return nil }, nil},
		{"it ended, and the spam filter still has what it learned", func(p *copyPeer) error {
			p.cutOff(t)
			p.mail.named("info").appPasswords = nil
			return nil
		}, nil},
		{"none was kept", func(p *copyPeer) error { return os.Remove(p.keyFile("info")) }, nil},
		{"nor a folder", func(p *copyPeer) error { return os.RemoveAll(filepath.Dir(p.keyFile("info"))) }, nil},
		{"it cannot be read", func(p *copyPeer) error { return os.WriteFile(p.keyFile("info"), []byte("{"), 0o600) }, ErrMailFinishState},
		{"its file has none", func(p *copyPeer) error { return os.WriteFile(p.keyFile("info"), []byte("{}"), 0o600) }, ErrMailFinishState},
	} {
		p := copyFixture(t)
		if err := one.change(p); err != nil {
			t.Fatal(err)
		}
		_, err := p.finish("info")
		if want := map[bool]string{true: "info done", false: "info begun"}[one.want == nil]; !errors.Is(err, one.want) || p.ends(t) != want {
			t.Errorf("%s: %v, %s", one.name, err, p.ends(t))
		}
	}
}

// What this server cannot read is no word of the mail server, nor of a disk
// that is full: the answer says which it is, and the key stays as it was.
func TestMailFinishCannotReadWhatIsKept(t *testing.T) {
	// A folder in a file's place opens and cannot be read, for root too.
	folder := func(p *copyPeer, name string) error {
		return errors.Join(os.Remove(p.folder(name)), os.Mkdir(p.folder(name), 0o700))
	}
	for _, one := range []struct {
		name   string
		change func(p *copyPeer) error
		keys   int
	}{
		{"the key", func(p *copyPeer) error { return folder(p, "key") }, 1},
		{"what the spam filter knew", func(p *copyPeer) error { return folder(p, "samples") }, 1},
		{"the books", func(p *copyPeer) error { return folder(p, "copy") }, 0},
		{"the mailbox's folder", func(p *copyPeer) error { return os.Chmod(p.folder(""), 0o755) }, 1},
	} {
		p := copyFixture(t)
		p.cutOff(t)
		if err := one.change(p); err != nil {
			t.Fatal(err)
		}
		_, err := p.routes().FinishMailMove(context.Background(), p.a.ID, MailFinishInput{p.a.Revision, []string{"info"}}, "test operator")
		var which *MailboxError
		if !errors.Is(err, ErrMailFinishState) || errors.Is(err, ErrMailFinishKey) || errors.Is(err, ErrMailMoveUnsaved) || !errors.As(err, &which) || which.Name != "info" {
			t.Errorf("%s: %v", one.name, err)
		}
		r, err := p.s.mailMoveOf(p.a.ID, "fixture.test")
		if err != nil || r.Mailboxes[0].Finish != FinishBegun || p.keys("info") != one.keys {
			t.Errorf("%s: %+v %v, %d keys", one.name, r, err, p.keys("info"))
		}
		if log := p.log.String(); !strings.Contains(log, "cannot be read") && one.name != "the mailbox's folder" || strings.Contains(log, "app_") {
			t.Errorf("%s: the log says %q", one.name, log)
		}
	}

	// Without the record nobody knows which mailboxes there are.
	p := copyFixture(t)
	if err := p.s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(mailMoveBucket).Put([]byte(p.a.ID), []byte("{")) }); err != nil {
		t.Fatal(err)
	}
	_, err := p.routes().FinishMailMove(context.Background(), p.a.ID, MailFinishInput{p.a.Revision, []string{"info"}}, "test operator")
	if !errors.Is(err, ErrMailFinishState) || errors.As(err, new(*MailboxError)) || p.keys("info") != 1 || p.kept("info") != "key" {
		t.Error("the record: ", err, p.keys("info"), p.kept("info"))
	}
}

// switchedOff is a mail server whose API key goes while a mailbox is finished.
type switchedOff struct{ mailSystem }

func (switchedOff) TrainingSamples(context.Context, string, copyKey) ([]string, error) {
	return nil, ErrEmailOff
}

// The key is the only way to take back what the old mail taught the spam
// filter, so it stays until that is done.
func TestMailFinishWaitsForTheSpamFilter(t *testing.T) {
	p := copyFixture(t)
	p.cutOff(t)
	p.mail.hook = func(method string, _ map[string]any) (string, any, bool) {
		return "error", map[string]any{"type": "serverFail"}, method == "x:SpamTrainingSample/set"
	}
	if _, err := p.finish("info"); !errors.Is(err, ErrMailFinishKey) || p.ends(t) != "info begun" || p.keys("info") != 1 || p.samples() == "s1 s2 s3 s4" {
		t.Error(err, p.ends(t), p.keys("info"), p.samples())
	}
	p.mail.hook = nil
	mail := p.s.mail
	p.s.mail = switchedOff{mail}
	if _, err := p.finish("info"); !errors.Is(err, ErrMailFinishKey) || p.keys("info") != 1 {
		t.Error("the mail server is switched off just then: ", err, p.keys("info"))
	}
	p.s.mail = mail
	if _, err := p.finish("info"); err != nil || p.ends(t) != "info done" || p.keys("info") != 0 || p.samples() != "s1 s2 s3 s4" {
		t.Error(err, p.ends(t), p.keys("info"), p.samples())
	}
}

// A mailbox that is gone takes what was kept for it along, and one that was
// made under its name since is not touched.
func TestMailFinishOfAMailboxThatIsGone(t *testing.T) {
	alone := copyFixture(t)
	alone.mail.accounts = slices.DeleteFunc(alone.mail.accounts, func(a *fakeMailObject) bool { return a.name == "info" })
	if m, err := alone.finish("info"); err != nil || len(m.Mailboxes) != 0 || alone.ends(t) != "" || alone.kept("info") != "" {
		t.Errorf("alone: %+v %v; kept %s", m, err, alone.kept("info"))
	}
	for _, anew := range []bool{false, true} {
		p := copyFixture(t)
		p.copied(t)
		if _, err := p.bring(keep("sales")); err != nil {
			t.Fatal(err)
		}
		old := p.mail.named("info")
		p.mail.accounts = slices.DeleteFunc(p.mail.accounts, func(a *fakeMailObject) bool { return a == old })
		if anew {
			p.mail.add(fakeMailObject{name: "info", kind: "User", domain: old.domain, quota: 50 << 20, password: testMailPassword,
				appPasswords: []fakeAppPassword{{"p1", "app_ThePersonsOwnPhone01234567", map[string]any{"description": "my phone"}}}})
		}
		asked := len(p.mail.calls)
		m, err := p.finish("info", "sales")
		if err != nil || len(m.Mailboxes) != 1 || p.ends(t) != "sales done" || p.kept("info") != "" {
			t.Errorf("made anew %v: %+v %v; %s; kept %s", anew, m, err, p.ends(t), p.kept("info"))
		}
		if anew && p.keys("info") != 1 || slices.ContainsFunc(p.mail.calls[asked:], func(call string) bool { return strings.HasPrefix(call, "info@") }) {
			t.Error("the new mailbox was touched: ", p.mail.calls[asked:])
		}
	}
}

// The last messages of a copy that was cut off are counted, by the mailbox's
// own answer. When another mailbox is being copied just then, or a program of
// before cannot be stopped, nobody can ask, and the move is finished all the
// same.
func TestMailFinishCountsTheLastBatch(t *testing.T) {
	for _, one := range []struct {
		name   string
		cut    func(p *copyPeer)
		copied int
		state  string
	}{
		{"a new broker", func(p *copyPeer) { p.cutOff(t) }, 4, "stopped interrupted"},
		{"the same broker", func(p *copyPeer) { p.cutShort() }, 4, "stopped unsaved"},
		{"another copy runs", func(p *copyPeer) {
			p.cutOff(t)
			p.s.copies.begin(context.Background(), strings.Repeat("0", 32), "info")
		}, 3, "stopped interrupted"},
		{"the program is not stopped", func(p *copyPeer) { p.cutOff(t); p.run.stop = errors.New("systemd is away") }, 3, "stopped interrupted"},
	} {
		p := copyFixture(t)
		one.cut(p)
		p.closeMigration()
		before, runs, stops := p.log.String(), p.run.runs, p.run.stops
		p.run.at = func(int, string) error {
			if p.run.stops == stops {
				t.Errorf("%s: a program of before may still run", one.name)
			}
			return nil
		}
		want := fmt.Sprintf("%s found 7 copied %d not 0", one.state, one.copied)
		m, err := p.finish("info")
		if err != nil || m.Mailboxes[0].Finish != FinishDone || brief(m.Mailboxes[0].Copy) != want || m.Mailboxes[0].Copy.Added != one.copied {
			t.Fatalf("%s: %+v %v; %s; %s", one.name, m, err, brief(m.Mailboxes[0].Copy), p.log)
		}
		if asked := one.copied == 4; p.kept("info") != "copy" || p.samples() != "s1 s2 s3 s4" || p.keys("info") != 0 || len(p.imap.has()) != 4 || asked != (p.run.runs == runs+1) || asked != (p.log.String() == before) {
			t.Errorf("%s: kept %s, the spam filter has %s, %d messages, %d runs; %s", one.name, p.kept("info"), p.samples(), len(p.imap.has()), p.run.runs-runs, p.log)
		}
		p.run.at = nil
		p.restart()
		if got := p.now(t); brief(got) != want || got.Added != one.copied {
			t.Errorf("%s: then %s, %d of them added", one.name, brief(got), got.Added)
		}
	}
}

// Cut off before any of its writes, here or at the mail server, and also when
// the mail server did it and the answer was lost, a Finish is either over or
// not finished, with the key still known here if it opens anything. Asking
// again ends it.
func TestMailFinishCutOffAnywhere(t *testing.T) {
	dead := errors.New("the broker is gone")
	steps := map[string]bool{}
	for mode := range 4 {
		returns, lost := mode&1 != 0, mode&2 != 0
		for cut := 1; ; cut++ {
			p := copyFixture(t)
			p.cutOff(t)
			count, at := 0, ""
			fails := func(name string) bool {
				if count++; count == cut {
					at = name
				}
				return count == cut || count > cut && !returns
			}
			p.s.copies.step = func(name string) error { return map[bool]error{true: dead}[fails(name)] }
			p.mail.hook = func(method string, args map[string]any) (string, any, bool) {
				if method != "x:AppPassword/set" && method != "x:SpamTrainingSample/set" {
					return "", nil, false
				}
				failed := fails(method)
				if box := p.mail.named("info"); failed && lost && method == "x:AppPassword/set" {
					box.appPasswords = nil
				} else if failed && lost {
					box.samples = box.samples[:4]
				}
				return "error", map[string]any{"type": "serverFail"}, failed
			}
			_, err := p.finish("info")
			if count < cut {
				if err != nil {
					t.Error("not cut off, and ", err)
				}
				break
			}
			steps[at] = true
			label := fmt.Sprintf("cut %d at %q, comes back %v, lost %v", cut, at, returns, lost)
			which := new(MailboxError)
			if state := p.ends(t); (err == nil) != (state == "info done") || err != nil && (state != "info begun" || !errors.As(err, &which) || which.Name != "info" || !errors.Is(err, ErrMailFinishKey) && !errors.Is(err, ErrMailMoveUnsaved)) {
				t.Errorf("%s: %v, %s", label, err, state)
			}
			if _, e := os.Stat(p.keyFile("info")); p.keys("info") > 0 && (e != nil || err == nil) {
				t.Errorf("%s: a key lives on that nobody knows of: %v", label, e)
			}
			p.mail.hook = nil
			p.restart()
			if err = p.s.mailCopiesAtStart(context.Background()); err != nil {
				t.Error(label, err)
			}
			if _, err = p.finish("info"); err != nil || p.ends(t) != "info done" {
				t.Errorf("%s: again: %v, %s", label, err, p.ends(t))
			}
			if got := p.now(t); p.keys("info") != 0 || p.kept("info") != "copy" || p.samples() != "s1 s2 s3 s4" || got == nil || got.Copied != got.Added || got.Copied != 4 && got.Copied != 3 {
				t.Errorf("%s: in the end %d keys, kept %s, the spam filter has %s, %s", label, p.keys("info"), p.kept("info"), p.samples(), brief(got))
			}
		}
	}
	if got, want := strings.Join(slices.Sorted(maps.Keys(steps)), ", "), "keep, remove copied, remove intent, remove key, remove samples, save copy, settle, x:AppPassword/set, x:SpamTrainingSample/set"; got != want {
		t.Errorf("cut off at %s", got)
	}
}

// Other changes of email do not wait for all the mailboxes of a Finish, and what
// they change in between holds for those that are left.
func TestMailFinishLetsOthersIn(t *testing.T) {
	ctx := context.Background()
	names := []string{"info", "sales", "desk", "post"}
	for _, one := range []struct {
		name   string
		change func(p *copyPeer) error
		stops  bool
		ends   string // of the mailboxes after it
	}{
		{"another password", func(p *copyPeer) error {
			_, err := p.s.setMailboxPassword(ctx, p.a.ID, MailboxPasswordInput{p.a.Revision, "post", "A-password-somebody-chose-1"}, "test operator")
			return err
		}, false, "post done"},
		{"the mailbox goes", func(p *copyPeer) error {
			_, err := p.s.deleteMailbox(ctx, p.a.ID, DeleteMailboxInput{p.a.Revision, seen(t, p.s, p.a), "post"}, "test operator")
			return err
		}, false, ""},
		{"the mailbox goes behind the broker's back", func(p *copyPeer) error {
			p.s.emailMu.Lock()
			defer p.s.emailMu.Unlock()
			p.mail.mu.Lock()
			defer p.mail.mu.Unlock()
			p.mail.accounts = slices.DeleteFunc(p.mail.accounts, func(a *fakeMailObject) bool { return a.name == "post" })
			return nil
		}, false, ""},
		{"the mailbox is another one, brought under its name", func(p *copyPeer) error {
			p.s.emailMu.Lock()
			defer p.s.emailMu.Unlock()
			p.mail.mu.Lock()
			p.mail.named("post").id = "another"
			p.mail.mu.Unlock()
			p.edit(t, func(r *mailMoveRecord) { r.Mailboxes[r.index("post")].MailID = "another" })
			return nil
		}, false, "post"},
		{"one more is brought", func(p *copyPeer) error {
			_, err := p.bring(BringMailbox{"locked", 200, PasswordNew, "Autumn-kites-88 hum"})
			return err
		}, false, "post done, locked"},
		{"the website is suspended", func(p *copyPeer) error {
			_, err := p.s.setState(ctx, p.a.ID, StateInput{"suspended", p.a.Revision, "Synthetic"}, "test operator")
			return err
		}, true, "post"},
	} {
		p := copyFixture(t)
		p.movePeer.old.answers[oldList] = strings.Replace(p.movePeer.old.answers[oldList], `{"email":"desk@fixture.test"`, `{"email":"post@fixture.test","_diskquota":0,"_diskused":"0","suspended_login":0},{"email":"desk@fixture.test"`, 1)
		if _, err := p.bring(keep("sales"), BringMailbox{"desk", 200, PasswordNew, "Autumn-kites-88 hum"}, BringMailbox{"post", 200, PasswordNew, "Autumn-kites-88 hum"}); err != nil {
			t.Fatal(err)
		}
		changed := make(chan error, 1)
		p.mail.hook = func(method string, _ map[string]any) (string, any, bool) {
			if method == "x:AppPassword/set" {
				p.mail.hook = nil
				go func() { changed <- one.change(p) }()
				time.Sleep(50 * time.Millisecond) // it waits for its turn
			}
			return "", nil, false
		}
		_, err := p.finish(names...)
		var which *MailboxError
		if errors.As(err, &which) != one.stops || one.stops && !errors.Is(err, ErrMailMoveStopped) || !one.stops && err != nil {
			t.Errorf("%s: %v", one.name, err)
		}
		if err = <-changed; err != nil {
			t.Fatalf("%s: the change: %v", one.name, err)
		}
		// At the latest it came after the second.
		got := p.ends(t)
		want := strings.TrimSuffix("info done, sales done, desk done, "+one.ends, ", ")
		if one.stops && which != nil && which.Name == "sales" {
			want = "info done, sales, desk, post"
		} else if one.stops {
			want = "info done, sales done, desk, post"
		}
		if got != want {
			t.Errorf("%s: %s", one.name, got)
		}
		if box, kept := p.mail.named("post"), p.kept("post"); one.ends == "" && kept != "" || one.ends == "post" && (kept != "key" || p.keys("post") != 1) || one.ends == "post done" && len(box.appPasswords) != 0 {
			t.Errorf("%s: of the last is kept %s", one.name, kept)
		}
	}
}

// The record is written first and last: without the first nothing is done,
// and without the last the mailbox is not finished, though all is gone.
func TestMailFinishRecordIsNotSaved(t *testing.T) {
	p := copyFixture(t)
	p.copied(t)
	writable := p.readOnly(t)
	_, err := p.finish("info")
	if which := new(MailboxError); !errors.Is(err, ErrMailMoveUnsaved) || !errors.As(err, &which) || which.Name != "info" || p.ends(t) != "info" || p.keys("info") != 1 || p.kept("info") != "copied copy key" {
		t.Error("the first: ", err, p.ends(t), p.keys("info"), p.kept("info"))
	}
	writable()
	p.s.copies.step = func(name string) error {
		if name == "remove key" {
			writable = p.readOnly(t)
		}
		return nil
	}
	if _, err = p.finish("info"); !errors.Is(err, ErrMailMoveUnsaved) || p.ends(t) != "info begun" || p.keys("info") != 0 || p.kept("info") != "copy" {
		t.Error("the last: ", err, p.ends(t), p.keys("info"), p.kept("info"))
	}
	writable()
	p.restart()
	if _, err = p.finish("info"); err != nil || p.ends(t) != "info done" {
		t.Error(err, p.ends(t))
	}
}

// The key goes only after "begun" is on the disk and what the old mail taught
// the spam filter is taken back, and the files go only after the key.
func TestMailFinishOrder(t *testing.T) {
	p := copyFixture(t)
	p.cutOff(t)
	did := []string{}
	p.mail.hook = func(method string, _ map[string]any) (string, any, bool) {
		if method == "x:AppPassword/set" {
			r, err := p.s.mailMoveOf(p.a.ID, "fixture.test")
			did = append(did, fmt.Sprint("the key, at ", r.Mailboxes[0].Finish, ", samples ", p.samples(), ", ", err))
		}
		return "", nil, false
	}
	p.s.copies.step = func(name string) error {
		if name != "remove samples" && name != "remove intent" && strings.HasPrefix(name, "remove ") {
			did = append(did, fmt.Sprintf("%s, with %d keys", name, len(p.mail.named("info").appPasswords)))
		}
		return nil
	}
	if _, err := p.finish("info"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"the key, at begun, samples s1 s2 s3 s4, <nil>", "remove copied, with 0 keys", "remove key, with 0 keys"}; !slices.Equal(did, want) {
		t.Errorf("%q", did)
	}
}

// Through the broker's own handler a Finish has its own time, and goes on
// when the panel hangs up.
func TestMailFinishHasATimeOfItsOwn(t *testing.T) {
	p := copyFixture(t)
	gone, hangUp := context.WithCancel(context.Background())
	p.mail.hook = func(string, map[string]any) (string, any, bool) { hangUp(); return "", nil, false }
	r := httptest.NewRequestWithContext(gone, "POST", "/v1/accounts/"+p.a.ID+"/mail-move/finish",
		strings.NewReader(fmt.Sprintf(`{"input":{"expected_revision":%d,"names":["info"]},"actor":"test operator"}`, p.a.Revision)))
	r.Host = "unix"
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler(p.s).ServeHTTP(w, r)
	var out MailMove
	if err := json.Unmarshal(w.Body.Bytes(), &out); w.Code != 200 || err != nil || !out.valid() || out.Mailboxes[0].Finish != FinishDone || p.keys("info") != 0 {
		t.Error(w.Code, w.Body, err)
	}
}

// A record of a broker from before is read, and the end of no move is in it.
func TestMailFinishReadsAnOlderRecord(t *testing.T) {
	p := copyFixture(t)
	raw := fmt.Sprintf(`{"account_id":%q,"domain":"fixture.test","source_host":"source.example.test","source_user":"fixtureacct","started_at":"2026-12-26T03:00:00Z","actor":"test operator","mailboxes":[{"name":"info","mail_id":%q,"state":"ready","password":"old"}],"journal":4}`, p.a.ID, p.mail.named("info").id)
	if err := p.s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(mailMoveBucket).Put([]byte(p.a.ID), []byte(raw)) }); err != nil {
		t.Fatal(err)
	}
	if got := p.ends(t); got != "info" {
		t.Error(got)
	}
	if _, err := p.finish("info"); err != nil || p.ends(t) != "info done" {
		t.Error(err, p.ends(t))
	}
}
