package hostaccounts

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	bolt "go.etcd.io/bbolt"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/mailcopy"
)

const (
	fileTop  = "cpmove-fixtureacct/"
	fileMail = fileTop + "homedir/mail/fixture.test/"
)

// mailEntry is one entry of a backup file; a nil h is a file of body.
type mailEntry struct {
	name, body string
	at         time.Time
	h          *tar.Header
}

func mailBackup(t testing.TB, entries ...mailEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for _, e := range entries {
		h := e.h
		if h == nil {
			h = &tar.Header{Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(e.body)), ModTime: e.at}
		}
		h.Name = e.name
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(w.Close(), z.Close()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// accountEntries are what every backup file of the old account has.
func (p *movePeer) accountEntries() []mailEntry {
	return []mailEntry{
		{name: fileTop + "cp/fixtureacct", body: "DNS=fixture.test\nDNS1=shop2.test\nUSER=fixtureacct\n"},
		{name: fileTop + "homedir_paths", body: "/home/fixtureacct\n"},
		{name: fileTop + "homedir/public_html/index.php", body: "<?php"},
		{name: fileTop + "homedir/etc/fixture.test/shadow", body: p.old.answers[oldShadow]},
		{name: fileTop + "va/fixture.test", body: "*: :fail: No such person at this address\nteam@fixture.test: info@fixture.test, someone@example.org\nhelp@fixture.test: \"|/usr/local/bin/answer secret\"\n"},
		{name: fileTop + "vad/fixture.test", body: ""},
	}
}

// backup is a backup file of the old server as it is now, with extra.
func (p *copyPeer) backup(t *testing.T, extra ...mailEntry) []byte {
	t.Helper()
	entries := p.accountEntries()
	if err := filepath.WalkDir(p.old.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(p.old.dir, path)
		info, err := d.Info()
		if err != nil || name == "." {
			return err
		}
		if d.IsDir() {
			entries = append(entries, mailEntry{name: fileMail + "info/" + name + "/", h: &tar.Header{Typeflag: tar.TypeDir, Mode: 0o751}})
			return nil
		}
		body, err := os.ReadFile(path)
		entries = append(entries, mailEntry{name: fileMail + "info/" + name, body: string(body), at: info.ModTime()})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return mailBackup(t, append(entries, extra...)...)
}

// filePeer is a copyPeer without a connection to its old server, and with the
// real engine for backup files.
func filePeer(t *testing.T) (*copyPeer, *migrator) {
	t.Helper()
	p := copyFixture(t)
	m, _, _ := testMigrator(t)
	p.movePeer.old.disk = m
	p.disconnect(t)
	p.movePeer.old.removed = false // a new connection adds a key of its own
	return p, m
}

// calls are the listings and fetches since the last call.
func (p *copyPeer) calls() string {
	said := strings.Join(p.old.calls, " ")
	p.old.calls = nil
	return said
}

// copyOf is copied for any mailbox.
func (p *copyPeer) copyOf(t *testing.T, name string) MailCopy {
	t.Helper()
	m, err := p.s.copyMail(context.Background(), p.a.ID, MailCopyInput{p.migration, p.a.Revision, name}, "test operator")
	i := slices.IndexFunc(m.Mailboxes, func(b MovedMailbox) bool { return b.Name == name })
	if err != nil || !m.valid() || i < 0 || m.Mailboxes[i].Copy == nil {
		t.Fatalf("%+v %v %s", m, err, p.log)
	}
	return *m.Mailboxes[i].Copy
}

func (p *movePeer) upload(b []byte) (Migration, error) {
	return p.routes().OpenMailFile(context.Background(), p.a.ID, MailFileInput{int64(len(b)), p.a.Revision}, bytes.NewReader(b), "test operator")
}

func (p *movePeer) connectFile(t *testing.T, b []byte) {
	t.Helper()
	m, err := p.upload(b)
	if err != nil || m.Via != ViaMailFile || m.MailFile == nil || m.MailFile.User != "fixtureacct" || m.MailFile.Domain != "fixture.test" || m.MailFile.Bytes != int64(len(b)) {
		t.Fatalf("%+v %v", m, err)
	}
	p.migration = m.ID
}

func (p *movePeer) disconnect(t *testing.T) string {
	t.Helper()
	r, err := p.s.finishMigration(context.Background(), p.migration, MigrationFinishInput{Reason: "Disconnect"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	return r.Detail
}

// Who has only a backup file brings the mailboxes with their old passwords and
// their mail from it, and with a later file what came meanwhile. No old server
// is asked for anything.
func TestMailFile(t *testing.T) {
	p, disk := filePeer(t)
	p.movePeer.old.commands = nil
	p.connectFile(t, p.backup(t, mailEntry{name: fileMail + "sales/cur/1700000100.M1P1.old:2,S", body: letter("sales"), at: time.Unix(1_700_009_000, 0)}))

	l, err := p.routes().LookMailMove(context.Background(), p.a.ID, MailMoveLookInput{p.migration, p.a.Revision, nil}, "test operator")
	if err != nil || l.SourceHost != "" || l.SourceUser != "fixtureacct" || l.PasswordsUnread || l.File == nil || l.File.Newest == nil || l.File.Newest.Unix() != 1_700_009_000 {
		t.Fatalf("%+v %+v %v", l, l.File, err)
	}
	if want := "desk free old, info moved old, locked free new, sales free old"; statusOf(l) != want {
		t.Errorf("listed %q", statusOf(l))
	}
	if _, err := p.bring(keep("sales")); err != nil || !p.opens("sales", oldPasswordOf("sales")) {
		t.Fatal(err)
	}

	c := p.copyOf(t, "info")
	if brief(&c) != "done found 7 copied 7 not 0" || c.Added != 7 || c.Later || !c.FromFile || !c.LastFromFile || c.Newest == nil || c.Newest.Unix() != 1_700_000_420 || c.UpTo != nil {
		t.Errorf("%s %+v %s", brief(&c), c, p.log)
	}
	if got := p.imap.has(); !slices.Equal(got, oldLetters) {
		t.Errorf("%q", got)
	}
	// Nothing moves in a file, so one listing proves that all of it is here.
	if said := p.calls(); said != "list fetch" {
		t.Error(said)
	}

	first := p.migration
	if said := p.disconnect(t); said != mailFileEnded {
		t.Error(said)
	}
	if _, err := os.Lstat(filepath.Join(disk.mail, first)); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the mail stays on the disk: ", err)
	}
	if _, err := p.copy(); !errors.Is(err, ErrMailMoveEnded) {
		t.Error("a copy from a file that is gone: ", err)
	}
	p.old.put(t, "new/1700000008.M1P1.old", letter("eight"))
	p.old.put(t, "new/1700000009.M1P1.old", letter("nine"))
	p.connectFile(t, p.backup(t))
	c = p.copyOf(t, "info")
	if brief(&c) != "done found 9 copied 9 not 0" || c.Added != 2 || !c.Later || c.UpTo != nil || c.Newest.Unix() != 1_700_000_540 || len(p.imap.has()) != 9 {
		t.Errorf("a later file: %s %+v", brief(&c), c)
	}
	p.restart()
	m, err := p.routes().MailMove(context.Background(), p.a.ID)
	if err != nil || len(m.Mailboxes) != 2 || brief(m.Mailboxes[0].Copy) != "done found 9 copied 9 not 0" || !m.Mailboxes[0].Copy.FromFile || m.Mailboxes[0].Copy.Newest == nil {
		t.Errorf("after a restart: %+v %v", m, err)
	}
	if c = p.copyOf(t, "info"); brief(&c) != "done found 9 copied 9 not 0" || c.Added != 0 || len(p.imap.has()) != 9 {
		t.Errorf("the same file again: %+v", c)
	}
	// A mailbox that this file has no folder of.
	if c = p.copyOf(t, "sales"); brief(&c) != "stopped old_mailbox found 0 copied 0 not 0" || !c.FromFile || !c.LastFromFile || c.Newest != nil {
		t.Errorf("%s %+v", brief(&c), c)
	}
	if len(p.movePeer.old.commands) != 0 {
		t.Errorf("an old server was asked: %q", p.movePeer.old.commands)
	}
}

// What came over a connection is not doubled by a backup file, and the other
// way round. Up to when the old mail is here is what a connection said.
func TestMailFileAfterAConnection(t *testing.T) {
	p := copyFixture(t)
	disk, _, _ := testMigrator(t)
	p.movePeer.old.disk = disk
	c := p.copied(t)
	upTo := c.UpTo
	if brief(&c) != "done found 7 copied 7 not 0" || upTo == nil || c.FromFile || c.Newest != nil {
		t.Fatalf("%+v", c)
	}
	host, connection := "source.example.test", p.migration

	p.old.put(t, "new/1700000008.M1P1.old", letter("eight"))
	p.connectFile(t, p.backup(t))
	c = p.copied(t)
	if brief(&c) != "done found 8 copied 8 not 0" || c.Added != 1 || !c.Later || !c.FromFile || !c.LastFromFile || c.UpTo == nil || !c.UpTo.Equal(*upTo) || len(p.imap.has()) != 8 {
		t.Errorf("a file after a connection: %+v", c)
	}
	// Bringing from a file does not forget which server the others came from.
	if _, err := p.bring(keep("sales")); err != nil {
		t.Fatal(err)
	}
	if m, err := p.s.mailMove(context.Background(), p.a.ID); err != nil || m.SourceHost != host {
		t.Error(m.SourceHost, err)
	}

	p.old.put(t, "new/1700000009.M1P1.old", letter("nine"))
	p.migration = connection
	c = p.copyOf(t, "info")
	if brief(&c) != "done found 9 copied 9 not 0" || c.Added != 1 || c.FromFile || c.LastFromFile || c.Newest != nil || c.UpTo == nil || !c.UpTo.After(*upTo) || len(p.imap.has()) != 9 {
		t.Errorf("a connection after a file: %+v", c)
	}
}

// The file's mail alone, before any connection, and then the same mail over
// one: nothing twice.
func TestMailFileBeforeAConnection(t *testing.T) {
	p, _ := filePeer(t)
	p.connectFile(t, p.backup(t))
	if c := p.copied(t); brief(&c) != "done found 7 copied 7 not 0" {
		t.Fatalf("%+v", c)
	}
	p.disconnect(t)
	p.migration = p.connect(t)
	if c := p.copied(t); brief(&c) != "done found 7 copied 7 not 0" || c.Added != 0 || !c.Later || c.FromFile || c.UpTo == nil || !slices.Equal(p.imap.has(), oldLetters) {
		t.Errorf("%+v %q", c, p.imap.has())
	}
}

// What the mail that is here came from stays said while a later copy runs,
// fails or is stopped, and with it that mail from after the backup is not here:
// only a copy that is done says something else. Before the first one that is
// done there is nothing to lose. Which of the two the last one was is said by
// itself.
func TestMailFileStaysNamedUntilAnotherCopyIsDone(t *testing.T) {
	newest := time.Unix(1_700_000_420, 0)
	check := func(what string, c *MailCopy, want string, last, from bool) {
		t.Helper()
		if c == nil || c.State+" "+c.Problem != want || c.LastFromFile != last || c.FromFile != from || (c.Newest != nil) != from || from && !c.Newest.Equal(newest) || !c.valid() {
			t.Errorf("%s: %+v", what, c)
		}
	}
	p, _ := filePeer(t)
	p.connectFile(t, p.backup(t))
	c := p.copied(t)
	check("a file", &c, "done ", true, true)
	p.disconnect(t)
	p.migration = p.connect(t)
	p.old.put(t, "new/1700000008.M1P1.old", letter("eight"))
	for what, one := range map[string]struct {
		want string
		list func() error
	}{
		"no way in": {"stopped old_server", func() error { return &MigrationError{Step: "unreachable"} }},
		"stopped":   {"stopped asked", func() error { p.s.copies.ask(p.a.ID); return ErrUnavailable }},
	} {
		p.old.list = func() error {
			check(what+", while it runs", p.now(t), "running ", false, true)
			return one.list()
		}
		c = p.copied(t)
		check(what, &c, one.want, false, true)
		p.restart()
		check(what+", after a restart", p.now(t), one.want, false, true)
	}
	// Also when it brought what is new and then lost the way.
	p.old.list, p.old.fetched = nil, func() error { return fmt.Errorf("after: %w", &MigrationError{Step: "unreachable"}) }
	c = p.copied(t)
	check("a round and no more", &c, "stopped old_server", false, true)
	p.old.fetched = nil
	c = p.copied(t)
	check("a connection to the end", &c, "done ", false, false)
	if c.UpTo == nil || c.Added != 1 || !c.Later || len(p.imap.has()) != 8 {
		t.Errorf("%+v", c)
	}
	// And the other way round.
	p.old.put(t, "new/1700000009.M1P1.old", letter("nine"))
	p.connectFile(t, p.backup(t))
	p.old.fetched = func() error { return ErrUnavailable }
	c = p.copied(t)
	check("a file that fails", &c, "stopped failed", true, false)

	p, _ = filePeer(t)
	p.connectFile(t, p.backup(t))
	p.old.fetched = func() error { return ErrUnavailable }
	c = p.copied(t)
	check("the first, a file, fails", &c, "stopped failed", true, true)
	p.disconnect(t)
	p.migration, p.old.list = p.connect(t), func() error { return &MigrationError{Step: "unreachable"} }
	c = p.copied(t)
	check("the next, over a connection, too", &c, "stopped old_server", false, false)
}

// Which account and home the old mail is of is what the last look at the same
// server said. A look into a file does not change that, nor what another file
// said. A copy from a file goes by that file's own account all the same.
func TestMailFileLookLeavesTheRecord(t *testing.T) {
	saved := func(p *copyPeer) (out string) {
		_ = p.s.db.View(func(tx *bolt.Tx) error { out = string(tx.Bucket(mailMoveBucket).Get([]byte(p.a.ID))); return nil })
		return out
	}
	// The same backup, of the account as it is named now.
	renamed := func(p *copyPeer) []byte {
		z, err := gzip.NewReader(bytes.NewReader(p.backup(t)))
		if err != nil {
			t.Fatal(err)
		}
		to := strings.NewReplacer("fixtureacct", "newname")
		var entries []mailEntry
		for r := tar.NewReader(z); ; {
			h, err := r.Next()
			if err == io.EOF {
				return mailBackup(t, entries...)
			}
			body, readErr := io.ReadAll(r)
			if err = errors.Join(err, readErr); err != nil {
				t.Fatal(err)
			}
			h.Size = int64(len(to.Replace(string(body))))
			entries = append(entries, mailEntry{name: to.Replace(h.Name), body: to.Replace(string(body)), h: h})
		}
	}
	connectRenamed := func(p *copyPeer) {
		t.Helper()
		m, err := p.upload(renamed(p))
		if err != nil || m.MailFile == nil || m.MailFile.User != "newname" {
			t.Fatalf("%+v %v", m, err)
		}
		p.migration = m.ID
	}
	look := func(what string, p *copyPeer) {
		t.Helper()
		before := saved(p)
		if l := p.look(t); l.SourceUser != "newname" {
			t.Fatalf("%s: %+v", what, l)
		}
		if got := saved(p); got != before || !strings.Contains(got, `"source_user":"fixtureacct"`) {
			t.Errorf("%s changed the record\n%s\n%s", what, before, got)
		}
	}

	p := copyFixture(t)
	disk, _, _ := testMigrator(t)
	p.movePeer.old.disk = disk
	connectRenamed(p)
	look("a file after a server", p)
	if c := p.copied(t); brief(&c) != "done found 7 copied 7 not 0" || !c.FromFile {
		t.Errorf("%+v", c)
	}
	if got := saved(p); !strings.Contains(got, `"source_host":"source.example.test","source_user":"fixtureacct"`) {
		t.Errorf("a copy from the file changed whose mail it is: %s", got)
	}

	p, _ = filePeer(t)
	p.connectFile(t, p.backup(t))
	p.edit(t, func(r *mailMoveRecord) { r.SourceHost = "" }) // as brought from a file alone
	connectRenamed(p)
	look("another file", p)
}

// What came from files alone names no server, and a copy over the WHM login
// asks none whose the domain is. The file can be without the home, or the
// account has another name since: a look at a server with mailboxes of the
// domain says both, and the copy goes on by them.
func TestMailFileThenTheWHMLogin(t *testing.T) {
	record := func(p *copyPeer) mailMoveRecord {
		t.Helper()
		r, err := p.s.mailMoveOf(p.a.ID, "fixture.test")
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for name, home := range map[string]string{"a file without the home": "", "a file of the old name": "/home/fixtureacct"} {
		p, _ := filePeer(t)
		p.edit(t, func(r *mailMoveRecord) { r.SourceHost, r.SourceHome = "", home }) // as brought from a file alone
		p.movePeer.old.removed = false
		p.renamed("newname")
		p.overWHM(t)
		all := p.answers
		if c := p.copied(t); brief(&c) != "stopped old_mailbox found 0 copied 0 not 0" {
			t.Errorf("%s: %s", name, brief(&c))
		}
		want := record(p)
		// A server without a mailbox of the domain has none of its mail.
		p.answered(func(a *CPanelAnswers) {
			a.Mailboxes = json.RawMessage(strings.ReplaceAll(string(a.Mailboxes), "@fixture.test", "@other.test"))
		})
		p.look(t)
		if got := record(p); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: no mailbox of the domain changed the record\n%+v\n%+v", name, want, got)
		}
		p.answers = all
		p.look(t)
		want.SourceUser, want.SourceHome = "newname", "/home/newname"
		if got := record(p); !reflect.DeepEqual(got, want) || got.SourceHost != "" {
			t.Errorf("%s: after a look\n%+v\n%+v", name, want, got)
		}
		p.answers = nil
		if c := p.copied(t); brief(&c) != "done found 7 copied 7 not 0" || c.FromFile || !slices.Equal(p.imap.has(), oldLetters) {
			t.Errorf("%s: %s %s", name, brief(&c), p.log)
		}
		p.noTool(t)
	}
}

// second is a message's other name, as tar writes the second name of a file.
func second(name, target string) mailEntry {
	return mailEntry{name: name, h: &tar.Header{Typeflag: tar.TypeLink, Linkname: target, ModTime: time.Unix(1_700_000_060, 0)}}
}

// A message that somebody copied to another folder has two names at the old
// server, and so can one that was written to two mailboxes. It is here in both,
// with the flags that each says. One whose bytes this server does not read out
// of the file is counted and named in the mailbox that lacks it.
func TestMailFileHardLinks(t *testing.T) {
	p, disk := filePeer(t)
	one := fileMail + "info/cur/1700000001.M1P1.old:2,S"
	extra := []mailEntry{
		second(fileMail+"info/.Sent/cur/1700000101.M1P1.old:2,", one),
		second(fileMail+"info/.Projekte.2024/cur/1700000102.M1P1.old:2,FS", one),
		// A folder with a name as a message has, by a message in it that is of
		// no folder of mail.
		{name: fileMail + "info/cur/cur/1700000103.M1P1.old", body: letter("odd")},
		second(fileMail+"info/.Sent/cur/1700000104.M1P1.old:2,", fileMail+"info/cur/cur"),
		second(fileMail+"info/.Sent/cur/1700000105.M1P1.old:2,", fileMail+"info/cur/none"),
		second(fileMail+"info/.Sent/cur/1700000106.M1P1.old:2,", one+"/none"),
		second(fileMail+"info/.Sent/cur/1700000107.M1P1.old:2,", fileMail+"info/cur/"+strings.Repeat("n", 300)),
		second(fileMail+"info/.Sent/cur/1700000108.M1P1.old:2,", fileTop+"homedir/etc/fixture.test/shadow"),
		second(fileMail+"sales/cur/1700000109.M1P1.old:2,F", one),
		{name: fileTop + "homedir/mail/shop2.test/x/cur/1:2,S", body: letter("another domain's")},
		{name: fileTop + "homedir/mail/cur/1:2,S", body: letter("the account's own")},
		second(fileMail+"info/.Sent/cur/1700000110.M1P1.old:2,", fileTop+"homedir/mail/shop2.test/x/cur/1:2,S"),
		second(fileMail+"sales/cur/1700000111.M1P1.old:2,", fileTop+"homedir/mail/cur/1:2,S"),
		// One without its bytes has none for another either.
		second(fileMail+"sales/cur/1700000113.M1P1.old:2,", fileMail+"info/.Sent/cur/1700000110.M1P1.old:2,"),
		second(fileMail+"info/tmp/1700000112.M1P1.old", one),
	}
	p.connectFile(t, p.backup(t, extra...))
	l := p.look(t)
	if l.File.LeftOut != 1 || !l.valid() {
		t.Errorf("%d left out", l.File.LeftOut)
	}
	for _, b := range l.Mailboxes {
		if want := map[string]int{"info": 6, "sales": 2}[b.Name]; b.Missing != want {
			t.Errorf("%s: %+v", b.Name, b)
		}
	}
	box := filepath.Join(disk.mail, p.migration, "mail/info")
	first, err := os.Lstat(filepath.Join(box, "cur/1700000001.M1P1.old:2,S"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".Sent/cur/1700000101.M1P1.old:2,", ".Projekte.2024/cur/1700000102.M1P1.old:2,FS", "../sales/cur/1700000109.M1P1.old:2,F"} {
		if info, err := os.Lstat(filepath.Join(box, name)); err != nil || !os.SameFile(info, first) || info.Mode() != 0o600 {
			t.Errorf("%s: %v %v", name, info, err)
		}
	}
	want := append(slices.Clone(oldLetters), "Sent Items||"+letter("one"), "Projekte/2024|\\Flagged \\Seen|"+letter("one"))
	slices.Sort(want)
	if c := p.copied(t); brief(&c) != "done found 16 copied 9 not 7" || !slices.Equal(p.imap.has(), want) {
		t.Errorf("%s %q %s", brief(&c), p.imap.has(), p.log)
	}
	missing := func(name string) (dates []int64) {
		r, err := p.routes().MailCopyReport(context.Background(), p.a.ID, name)
		if err != nil || !r.valid() {
			t.Fatalf("%+v %v", r, err)
		}
		for _, m := range r.NotCopied {
			if m.Reason == mailcopy.NotInFile && m.Bytes == 0 && m.Date != nil {
				dates = append(dates, m.Date.Unix())
			}
		}
		return dates
	}
	if got := missing("info"); len(got) != 6 || got[0] != 1_700_000_060 {
		t.Error("named: ", got)
	}
	// What a mailbox has of another's is its own here: with its flags, and in
	// its count.
	if _, err := p.bring(keep("sales")); err != nil {
		t.Fatal(err)
	}
	if c := p.copyOf(t, "sales"); brief(&c) != "done found 3 copied 1 not 2" || len(missing("sales")) != 2 || !slices.Contains(p.imap.has(), "INBOX|\\Flagged|"+letter("one")) {
		t.Errorf("%s %q", brief(&c), p.imap.has())
	}
	p.disconnect(t)

	// The mail server keeps both, so the room that is needed is that of both.
	disk.e.space = func(string) (uint64, uint64, uint64, error) { return freeMargin(1<<40) + 75<<20, 1 << 40, 4096, nil }
	large := mailEntry{name: fileMail + "info/cur/1700000090.M1P1.old:2,", body: strings.Repeat("x", 40<<20)}
	if _, err := p.upload(p.backup(t, large)); err != nil {
		t.Error("one of 40 MiB: ", err)
	}
	var failed *MigrationError
	if _, err := p.upload(p.backup(t, large, second(fileMail+"info/.Sent/cur/1700000091.M1P1.old:2,", large.name))); !errors.As(err, &failed) || failed.Step != "space" {
		t.Errorf("the same in two folders: %v", err)
	}
	// In two mailboxes it is one file here, and a copy brings one of them at a
	// time: what is free holds each.
	if _, err := p.upload(p.backup(t, large, second(fileMail+"sales/cur/1700000091.M1P1.old:2,", large.name))); err != nil {
		t.Errorf("the same in two mailboxes: %v", err)
	}
	// One that is not copied needs no room, by whichever name.
	large.body = strings.Repeat("x", mailcopy.MaxMessageBytes+1)
	if _, err := p.upload(p.backup(t, large, second(fileMail+"info/.Sent/cur/1700000091.M1P1.old:2,", large.name), second(fileMail+"info/.Sent/cur/1700000092.M1P1.old:2,", large.name))); err != nil {
		t.Errorf("one that is too large, in two folders: %v", err)
	}
}

// A file can have only so many names, 65,000 on ext4. A message with more is
// whole in each folder all the same.
func TestMailFileMoreNamesThanAFileHas(t *testing.T) {
	const links = 70_000
	m, _, _ := testMigrator(t)
	text, one := letter("one"), fileMail+"info/cur/1:2,S"
	entries := []mailEntry{{name: fileTop + "cp/fixtureacct", body: "DNS=fixture.test\n"}, {name: one, body: text, at: time.Unix(1_700_000_060, 0)}}
	for n := range links {
		entries = append(entries, second(fmt.Sprintf("%sinfo/.Copies/cur/%d:2,S", fileMail, n), one))
	}
	b := mailBackup(t, entries...)
	id := strings.Repeat("c", 32)
	file, err := m.SaveMailFile(context.Background(), id, "fixture.test", int64(len(b)), bytes.NewReader(b))
	if box := file.box("info"); err != nil || box.Messages != links+1 || box.Bytes != (links+1)*int64(len(text)) || file.LeftOut != 0 {
		t.Fatalf("%+v %v", file, err)
	}
	folder := filepath.Join(m.mail, id, "mail/info/.Copies/cur")
	names, err := os.ReadDir(folder)
	first, firstErr := os.Lstat(filepath.Join(m.mail, id, "mail/info/cur/1:2,S"))
	if err := errors.Join(err, firstErr); err != nil || len(names) != links {
		t.Fatal(len(names), err)
	}
	own := 0
	for _, d := range names {
		info, err := d.Info()
		if err != nil {
			t.Fatal(err)
		}
		if os.SameFile(info, first) {
			continue
		}
		own++
		if raw, err := os.ReadFile(filepath.Join(folder, d.Name())); err != nil || string(raw) != text || info.Mode() != 0o600 || !info.ModTime().Equal(first.ModTime()) {
			t.Fatalf("%s: %q %v %v", d.Name(), raw, info, err)
		}
	}
	t.Logf("%d of %d are files of their own", own, links)
	rec := migrationRecord{ID: id, Via: ViaMailFile, MailFile: &MigrationMailFile{User: "fixtureacct", Domain: "fixture.test", Bytes: 1}}
	if err := m.listUnpacked(context.Background(), rec, testOld, io.Discard, time.Minute); err != nil {
		t.Error(err)
	}
}

// What is on the disk of a file: the domain's mail with its dates, root's
// alone, a large message as an empty file of its size, and the hashes in one
// file, which goes with the rest. No other place of the broker has a hash.
func TestMailFileOnTheDisk(t *testing.T) {
	p, disk := filePeer(t)
	large := int64(mailcopy.MaxMessageBytes + 1)
	big := mailEntry{name: fileMail + "info/cur/1700000090.M1P1.old:2,", body: strings.Repeat("x", int(large)), at: time.Unix(1_700_000_900, 0)}
	b := p.backup(t, big,
		// Its second name is as large, and here without its bytes too.
		second(fileMail+"info/.Sent/cur/1700000091.M1P1.old:2,", big.name),
		mailEntry{name: fileMail + "info/cur/link", h: &tar.Header{Typeflag: tar.TypeSymlink, Linkname: "/etc/shadow"}},
		mailEntry{name: fileMail + "info/cur/pipe", h: &tar.Header{Typeflag: tar.TypeFifo}},
		mailEntry{name: fileTop + "homedir/mail/shop2.test/x/cur/1:2,S", body: letter("another domain's")},
		mailEntry{name: fileTop + "homedir/mail/cur/1:2,S", body: letter("the account's own")})
	log := captureRecoveryLog(t)
	p.connectFile(t, b)
	l := p.look(t)
	if l.File.LeftOut != 2 || l.AccountBytes != uint64(len(letter("the account's own"))) || !slices.Equal(l.Others, []OldMailDomain{{"shop2.test", 1}}) {
		t.Errorf("%+v %+v", l, l.File)
	}
	folder := filepath.Join(disk.mail, p.migration)
	var files []string
	hashes := map[string]bool{}
	search := func(root string) {
		if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if strings.HasPrefix(path, folder) {
				if mode := map[bool]fs.FileMode{true: fs.ModeDir | 0o700, false: 0o600}[d.IsDir()]; info.Mode() != mode {
					t.Errorf("%s is %v", path, info.Mode())
				}
			}
			if d.IsDir() {
				return nil
			}
			if name, ok := strings.CutPrefix(path, folder+"/"); ok {
				files = append(files, name)
			}
			if info.Size() < large {
				raw, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				hashes[path] = strings.Contains(string(raw), "SaltOfInfo")
				if strings.Contains(string(raw), "answer secret") {
					t.Errorf("%s has the command of a forwarder", path)
				}
			} else if st := info.Sys().(*syscall.Stat_t); st.Blocks != 0 || info.Size() != large || info.ModTime().Unix() != 1_700_000_900 {
				t.Errorf("the large message: %d blocks, %d bytes, %v", st.Blocks, info.Size(), info.ModTime())
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	search(filepath.Dir(disk.mail)) // the broker's other folders too
	search(p.root)
	for path, has := range hashes {
		if has != (path == folder+"/shadow") {
			t.Errorf("%s has a hash: %v", path, has)
		}
	}
	if len(files) != 12 || !slices.Contains(files, "mail/info/.Projekte.B&APw-ro/cur/1700000005.M1P1.old:2,S") {
		t.Errorf("%d %q", len(files), files)
	}
	if strings.Contains(log.String(), "SaltOf") {
		t.Error("the log has a hash")
	}
	c := p.copied(t)
	if brief(&c) != "done found 9 copied 7 not 2" || !slices.Equal(p.imap.has(), oldLetters) {
		t.Errorf("%+v", c)
	}
	r, err := p.routes().MailCopyReport(context.Background(), p.a.ID, "info")
	if err != nil || len(r.NotCopied) != 2 || r.NotCopied[1].Bytes != uint64(large) || r.NotCopied[1].Reason != mailcopy.TooLarge || r.NotCopied[0].Bytes != uint64(large) {
		t.Errorf("%+v %v", r, err)
	}
	// What the copy program read of the hidden folder was a copy.
	p.disconnect(t)
	if left := unpackedFolders(disk); len(left) != 0 {
		t.Error("left behind: ", left)
	}
}

// Each file that cannot be used says why and what to do, and leaves nothing.
func TestMailFileRefused(t *testing.T) {
	p, disk := filePeer(t)
	good := p.backup(t)
	without := func(names ...string) []mailEntry {
		return slices.DeleteFunc(p.accountEntries(), func(e mailEntry) bool { return slices.Contains(names, strings.TrimPrefix(e.name, fileTop)) })
	}
	many := make([]mailEntry, 0, cpsource.MaxMailboxes+1)
	for n := range cpsource.MaxMailboxes + 1 {
		many = append(many, mailEntry{name: fmt.Sprintf("%sbox%d/cur/1:2,S", fileMail, n), body: "x"})
	}
	var plain bytes.Buffer
	z := gzip.NewWriter(&plain)
	z.Write([]byte(strings.Repeat("this is no tar file ", 100)))
	z.Close()
	broken := slices.Clone(good)
	broken[len(broken)/2] ^= 0xff
	for name, c := range map[string]struct {
		file       []byte
		step, says string
	}{
		"not cPanel's":       {mailBackup(t, mailEntry{name: "site/index.php", body: "<?php"}), "mail_file", "not a cPanel account backup"},
		"no archive":         {plain.Bytes(), "mail_file", "damaged, cut off"},
		"damaged":            {broken, "mail_file", "damaged, cut off"},
		"the first half":     {good[:len(good)/2], "mail_file", "damaged, cut off"},
		"a message twice":    {p.backup(t, mailEntry{name: fileMail + "info/cur/1700000001.M1P1.old:2,S", body: "again"}), "mail_file", "damaged, cut off"},
		"another account":    {mailBackup(t, append(without("cp/fixtureacct", "homedir/etc/fixture.test/shadow", "va/fixture.test", "vad/fixture.test"), mailEntry{name: fileTop + "cp/fixtureacct", body: "DNS=other.test\n"})...), "mail_file", "The account fixtureacct in the backup file does not have the domain fixture.test."},
		"no mail":            {mailBackup(t, without("homedir/etc/fixture.test/shadow", "va/fixture.test")...), "mail_file", "The backup file has no mailbox of fixture.test"},
		"too many mailboxes": {mailBackup(t, append(p.accountEntries(), many...)...), "mail_file", "more than 5,000 mailboxes"},
	} {
		_, err := p.upload(c.file)
		var failed *MigrationError
		if !errors.As(err, &failed) || failed.Step != c.step || !strings.Contains(failed.Detail, c.says) {
			t.Errorf("%s: %v %+v", name, err, failed)
		}
		if left := unpackedFolders(disk); len(left) != 0 {
			t.Fatal(name, " leaves ", left)
		}
	}
	// A disk that fills up while the mail arrives.
	free := freeMargin(1<<40) + 100<<20
	disk.e.space = func(string) (uint64, uint64, uint64, error) {
		free -= 30 << 20
		return free, 1 << 40, 4096, nil
	}
	_, err := p.upload(p.backup(t, mailEntry{name: fileMail + "info/cur/1700000090.M1P1.old:2,", body: strings.Repeat("x", 40<<20)}))
	var failed *MigrationError
	if !errors.As(err, &failed) || failed.Step != "space" || !strings.Contains(failed.Detail, "more than the 70.0 MiB that is free") {
		t.Errorf("%v %+v", err, failed)
	}
	if left := unpackedFolders(disk); len(left) != 0 {
		t.Error("left behind: ", left)
	}
	if items, err := p.s.migrationRecords(); err != nil || len(items) != 0 || len(p.s.uploading) != 0 {
		t.Error(items, p.s.uploading, err)
	}
	// Only an address that forwards is worth a file too.
	disk.e.space = func(string) (uint64, uint64, uint64, error) { return 500 << 30, 1 << 40, 4096, nil }
	if _, err := p.upload(mailBackup(t, without("homedir/etc/fixture.test/shadow")...)); err != nil {
		t.Error(err)
	}
}

// An upload that ends early leaves nothing, whether the connection broke or
// its time was over.
func TestMailFileUploadCutOff(t *testing.T) {
	p, disk := filePeer(t)
	b := p.backup(t)
	for name, body := range map[string]io.Reader{
		"at half":      bytes.NewReader(b[:len(b)/2]),
		"before all":   bytes.NewReader(nil),
		"by the other": io.MultiReader(bytes.NewReader(b[:len(b)-1]), iotest.ErrReader(io.ErrUnexpectedEOF)),
	} {
		_, err := p.s.openMailFile(context.Background(), p.a.ID, MailFileInput{int64(len(b)), p.a.Revision}, body, "test operator")
		if err != errMailFileCut {
			t.Errorf("%s: %v", name, err)
		}
		if left := unpackedFolders(disk); len(left) != 0 {
			t.Error(name, " leaves ", left)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := disk.SaveMailFile(ctx, strings.Repeat("d", 32), "fixture.test", int64(len(b)), bytes.NewReader(b)); err != errMailFileCut {
		t.Error(err)
	}
}

// whenRead calls then once its last byte was handed out.
type whenRead struct {
	r    *bytes.Reader
	then func()
}

func (w *whenRead) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if w.r.Len() == 0 && w.then != nil {
		w.then()
		w.then = nil
	}
	return n, err
}

// The id of the migration is in the answer alone, so nobody can end one whose
// answer nobody hears: with a stop once all of the file was sent, or a page
// that was closed then, nothing of the file stays.
func TestMailFileThatNobodyWaitsFor(t *testing.T) {
	p, disk := filePeer(t)
	b := p.backup(t)
	nothing := func(what string) {
		t.Helper()
		items, err := p.s.migrationRecords()
		left := unpackedFolders(disk)
		if err != nil || len(items) != 0 || len(left) != 0 || len(p.s.uploading) != 0 {
			t.Errorf("%s: %d records, folders %v, %v %v", what, len(items), left, p.s.uploading, err)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	if _, err := p.s.openMailFile(ctx, p.a.ID, MailFileInput{int64(len(b)), p.a.Revision}, &whenRead{bytes.NewReader(b), stop}, "test operator"); err != errMailFileCut {
		t.Error(err)
	}
	nothing("the caller's context")

	// The same through the server, which hears that the panel hung up.
	ctx, stop = context.WithCancel(context.Background())
	h, answered := handler(p.s), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(answered)
		all := &countedBody{ReadCloser: r.Body}
		r.Body = all
		disk.e.space = func(string) (uint64, uint64, uint64, error) {
			if all.n == r.ContentLength && ctx.Err() == nil {
				stop()
				select {
				case <-r.Context().Done():
				case <-time.After(10 * time.Second):
					t.Error("the server does not hear that nobody waits")
				}
			}
			return 500 << 30, 1 << 40, 4096, nil
		}
		h.ServeHTTP(w, r)
	}))
	defer server.Close()
	head := fmt.Sprintf(`{"input":{"size":%d,"expected_revision":%d},"actor":"test operator"}`+"\n", len(b), p.a.Revision)
	r, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/v1/accounts/"+p.a.ID+"/mail-move/file", bytes.NewReader(append([]byte(head), b...)))
	if err != nil {
		t.Fatal(err)
	}
	r.Host = "unix"
	r.Header.Set("Content-Type", "application/octet-stream")
	if answer, err := server.Client().Do(r); err == nil {
		answer.Body.Close()
		t.Errorf("answered %d", answer.StatusCode)
	}
	<-answered
	if ctx.Err() == nil {
		t.Error("the panel did not hang up")
	}
	nothing("a panel that hung up")
}

// countedBody is a request's body that counts what was read of it.
type countedBody struct {
	io.ReadCloser
	n int64
}

func (b *countedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n += int64(n)
	return n, err
}

// An upload has two hours, not the 45 seconds of the other requests.
func TestMailFileUploadTakesItsTime(t *testing.T) {
	p, _ := filePeer(t)
	b, h, now := p.backup(t), handler(p.s), time.Now()
	synctest.Test(t, func(t *testing.T) {
		// The certificates of the mail server's stand-in are of today.
		time.Sleep(time.Until(now))
		head := fmt.Sprintf(`{"input":{"size":%d,"expected_revision":%d},"actor":"test operator"}`+"\n", len(b), p.a.Revision)
		body := io.MultiReader(strings.NewReader(head), &whenRead{bytes.NewReader(b), func() { time.Sleep(30 * time.Minute) }})
		r := httptest.NewRequest("POST", "http://unix/v1/accounts/"+p.a.ID+"/mail-move/file", body)
		r.ContentLength = int64(len(head) + len(b))
		r.Header.Set("Content-Type", "application/octet-stream")
		w := httptest.NewRecorder()
		if h.ServeHTTP(w, r); w.Code != 200 {
			t.Errorf("%d %s", w.Code, w.Body)
		}
	})
}

// A state of the broker that was put back (sifruno-rollback) can name a file
// whose mail is long gone. That connection has ended, and its record goes.
func TestMailFileRecordWithoutItsFolder(t *testing.T) {
	ctx := context.Background()
	p, disk := filePeer(t)
	server := p.connect(t)
	p.connectFile(t, p.backup(t))
	if err := os.Rename(disk.mail, disk.mail+"-gone"); err != nil {
		t.Fatal(err)
	}
	_, err := p.routes().LookMailMove(ctx, p.a.ID, MailMoveLookInput{p.migration, p.a.Revision, nil}, "test operator")
	if !errors.Is(err, ErrMailMoveEnded) {
		t.Error("a look: ", err)
	}
	if _, err = p.bring(keep("sales")); !errors.Is(err, ErrMailMoveEnded) {
		t.Error("mailboxes: ", err)
	}
	if _, err = p.copy(); !errors.Is(err, ErrMailMoveEnded) {
		t.Error("a copy: ", err)
	}
	if err = p.s.sweepMigrations(ctx, time.Now().UTC()); err != nil {
		t.Error(err)
	}
	if items, err := p.s.migrationRecords(); err != nil || len(items) != 1 || items[0].ID != server {
		t.Error("after the sweep: ", len(items), err)
	}
}

// An update and a rollback copy the broker's state whole, and three of those
// copies stay (sifruno-rollback). The hashes and the mail lie in none.
func TestMailFileIsInNoKeptCopy(t *testing.T) {
	raw, err := os.ReadFile("../../scripts/install/sifruno-rollback")
	if err != nil {
		t.Fatal(err)
	}
	kept := regexp.MustCompile(`(?m)^readonly RB_STATE=\((.*)\)$`).FindSubmatch(raw)
	if kept == nil {
		t.Fatal("sifruno-rollback no longer says what it keeps as RB_STATE")
	}
	const state = "/var/lib/sifruno-broker"
	paths := strings.Fields(string(kept[1]))
	m := newMigrator(state, nil, 0)
	if !slices.Contains(paths, state) || !strings.HasPrefix(m.dir, state+"/") {
		t.Errorf("%q %s", paths, m.dir)
	}
	for _, path := range paths {
		if m.mail == "" || strings.HasPrefix(m.mail+"/", path+"/") || strings.HasPrefix(path+"/", m.mail+"/") {
			t.Errorf("%s is kept with %s", m.mail, path)
		}
	}
}

// manyFolders are n of a mailbox, each one two on the disk, in a file that is
// small whatever their number.
func manyFolders(n int) []mailEntry {
	entries := []mailEntry{{name: fileTop + "cp/fixtureacct", body: "DNS=fixture.test\n"}}
	for i := range n {
		entries = append(entries, mailEntry{name: fmt.Sprintf("%sinfo/.%d/cur/", fileMail, i), h: &tar.Header{Typeflag: tar.TypeDir, Mode: 0o751}})
	}
	return entries
}

// A small file can name very many folders. They take room as messages do, and
// there is an end to them that no mailbox comes near.
func TestMailFileFoldersTakeRoom(t *testing.T) {
	disk, _, _ := testMigrator(t)
	id := strings.Repeat("c", 32)
	save := func(entries []mailEntry) error {
		t.Helper()
		b := mailBackup(t, entries...)
		_, err := disk.SaveMailFile(context.Background(), id, "fixture.test", int64(len(b)), bytes.NewReader(b))
		if e := disk.Forget(id); e != nil {
			t.Fatal(e)
		}
		return err
	}
	// The free space is looked at when it begins, and then after each 16 MiB
	// or 4,096 folders.
	var there []int
	disk.e.space = func(string) (uint64, uint64, uint64, error) {
		all, _ := os.ReadDir(filepath.Join(disk.mail, id, "mail/info"))
		if there = append(there, len(all)); len(there) > 2 {
			return 0, 1 << 40, 4096, nil
		}
		return 500 << 30, 1 << 40, 4096, nil
	}
	var failed *MigrationError
	if err := save(manyFolders(3000)); !errors.As(err, &failed) || failed.Step != "space" || !slices.Equal(there, []int{0, 1, 2049}) {
		t.Errorf("%v %+v, looked at %v folders", err, failed, there)
	}

	disk.e.space = func(string) (uint64, uint64, uint64, error) { return 500 << 30, 1 << 40, 4096, nil }
	full := append(manyFolders(4999), mailEntry{name: fileMail + "info/new/", h: &tar.Header{Typeflag: tar.TypeDir}})
	if err := save(full); err != nil {
		t.Errorf("10,000 folders: %v", err)
	}
	if err := save(append(full, mailEntry{name: fileMail + "info/cur/1:2,S", body: letter("one")})); !errors.Is(err, errBoxFolders) {
		t.Errorf("one more: %v", err)
	}

	top, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer top.Close()
	u := &mailUnpacker{m: disk, top: top, folders: map[string]int{}, sizes: map[string]uint64{}, made: maxFileFolders - 1}
	defer u.close()
	if err := u.enter("info"); err != nil {
		t.Error("the last of a file: ", err)
	}
	if err := u.enter("info"); err != nil {
		t.Error("the same again: ", err)
	}
	if err := u.enter("sales"); err != errFileFolders {
		t.Error("one more of a file: ", err)
	}
}

// A disk can be full of files and folders while there is space left. What was
// short is said, and nothing is wrong where the filesystem has no such number.
func TestMailFileInodes(t *testing.T) {
	p, disk := filePeer(t)
	b := p.backup(t)
	free, all := uint64(6_000), uint64(100_000)
	disk.inodes = func(string) (uint64, uint64, error) { return free, all, nil }
	short := "The mail in the backup file is more files and folders than this server's disk can hold: it has places for 1000 more, beyond the 5000 it always keeps free. "
	var failed *MigrationError
	if _, err := p.upload(b); !errors.As(err, &failed) || failed.Step != "space" || !strings.HasPrefix(failed.Detail, short) {
		t.Errorf("%v %+v", err, failed)
	}
	free = 100
	if _, err := p.upload(b); !errors.As(err, &failed) || !strings.Contains(failed.Detail, "it has places for 0 more") {
		t.Errorf("%v %+v", err, failed)
	}
	if left := unpackedFolders(disk); len(left) != 0 {
		t.Error("left behind: ", left)
	}
	for _, enough := range [][2]uint64{{9_096, 100_000}, {0, 0}} {
		free, all = enough[0], enough[1]
		if _, err := p.upload(b); err != nil {
			t.Errorf("%v: %v", enough, err)
		}
	}

	// A write that found no room, by what the filesystem says then.
	free, all = 0, 100_000
	u := &mailUnpacker{m: disk, places: 1_000, free: 5 << 20, margin: 1 << 30}
	if err := u.failed(syscall.ENOSPC); !errors.As(err, &failed) || !strings.HasPrefix(failed.Detail, short) {
		t.Errorf("%v %+v", err, failed)
	}
	for _, has := range [][2]uint64{{1, 100_000}, {0, 0}} {
		free, all = has[0], has[1]
		if err := u.failed(syscall.ENOSPC); !errors.As(err, &failed) || failed.Step != "space" || !strings.Contains(failed.Detail, "more than the 5.0 MiB that is free") {
			t.Errorf("%v: %v %+v", has, err, failed)
		}
	}
}

// Whoever calls it, no folder is made or opened but below top.
func TestMakeFoldersStaysBelow(t *testing.T) {
	base := t.TempDir()
	if err := errors.Join(os.Mkdir(base+"/top", 0o700), os.Symlink(base, base+"/top/link"), os.WriteFile(base+"/top/file", nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	top, err := os.Open(base + "/top")
	if err != nil {
		t.Fatal(err)
	}
	defer top.Close()
	type folder struct {
		name string
		made int
	}
	for _, one := range []folder{{"", 0}, {".", 0}, {"..", 0}, {"../x", 0}, {"/x", 0}, {"a/", 1}, {"b/..", 1}, {"b/../../x", 0}, {"c//d", 1}, {"d/./e", 1}, {"link/x", 0}, {"file", 0}} {
		at, n, err := makeFolders(top, one.name, 0o700)
		if err == nil || at != nil || n != one.made {
			t.Errorf("%q: %v, %d made, %v", one.name, at, n, err)
		}
		if at != nil {
			at.Close()
		}
	}
	for _, one := range []folder{{"e/f/g", 3}, {"e/f/h", 1}, {"e/f/h", 0}, {"e/..f", 1}} {
		at, n, err := makeFolders(top, one.name, 0o700)
		if err != nil || n != one.made {
			t.Errorf("%q: %d made, %v", one.name, n, err)
			continue
		}
		here, _ := at.Stat()
		at.Close()
		if there, err := os.Stat(filepath.Join(base, "top", one.name)); err != nil || !os.SameFile(here, there) {
			t.Errorf("%q: %v", one.name, err)
		}
	}
	if left, _ := os.ReadDir(base); len(left) != 1 {
		t.Error("beside top: ", left)
	}
}

// The mail of one domain serves nothing else: not the steps of a website's
// move, not another website, and the mailboxes' steps take no website's file.
func TestMailFileIsForItsDomainAlone(t *testing.T) {
	ctx := context.Background()
	p, _ := filePeer(t)
	p.connectFile(t, p.backup(t))
	s, id := p.s, p.migration
	for name, call := range map[string]func() error{
		"accounts":    func() error { _, err := s.migrationAccounts(ctx, id); return err },
		"sites":       func() error { _, err := s.migrationSites(ctx, id); return err },
		"every other": func() error { _, err := s.migration(id, true); return err },
	} {
		if err := call(); err == nil || !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.mailMigration(id, "shop2.test"); !errors.Is(err, ErrInvalid) {
		t.Error("another website: ", err)
	}
	// WHM's answers belong to a WHM login.
	if _, err := s.lookMailMove(ctx, p.a.ID, MailMoveLookInput{id, p.a.Revision, &CPanelAnswers{}}, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Error("with WHM's answers: ", err)
	}
	archive, err := openArchive(t, s, fixtureArchive(t, "cpmove-fixtureacct", nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.mailMigration(archive.ID, "fixture.test"); !errors.Is(err, ErrInvalid) {
		t.Error("a website's file: ", err)
	}
	stale := p.a.Revision + 1
	b := p.backup(t)
	if _, err := p.routes().OpenMailFile(ctx, p.a.ID, MailFileInput{int64(len(b)), stale}, bytes.NewReader(b), "test operator"); !errors.Is(err, ErrConflict) {
		t.Error("another revision: ", err)
	}
}

// The forwarders of a file, and which parts it does not have.
func TestMailFileForwarding(t *testing.T) {
	p, _ := filePeer(t)
	p.connectFile(t, p.backup(t))
	f := p.look(t).Forwarding
	if f == nil || !slices.Equal(f.Unread, []string{OldPartAutoresponders, OldPartLists}) || len(f.Forwarders) != 2 || f.DomainTo != "" {
		t.Fatalf("%+v", f)
	}
	names := []string{f.Forwarders[0].Name, f.Forwarders[1].Name}
	slices.Sort(names)
	if !slices.Equal(names, []string{"help", "team"}) {
		t.Errorf("%+v", f.Forwarders)
	}
	p.disconnect(t)
	p.connectFile(t, mailBackup(t, slices.DeleteFunc(p.accountEntries(), func(e mailEntry) bool { return strings.Contains(e.name, "/va") })...))
	if f = p.look(t).Forwarding; f == nil || !slices.Equal(f.Unread, []string{OldPartForwarders, OldPartDefault, OldPartDomain, OldPartAutoresponders, OldPartLists}) || len(f.Forwarders) != 0 {
		t.Fatalf("%+v", f)
	}
}

// Of a forwarder to a program only that there is one lies on the disk, also
// when its command stands in quotes among addresses and has an @ in it.
func TestMailFileKeepsNoCommand(t *testing.T) {
	p, disk := filePeer(t)
	lines := "*: someone@example.org, \"|/bin/answer --from me@example.org hidden\", :fail: hidden\n" +
		"both@fixture.test: someone@example.org, \"|/bin/answer --from me@example.org hidden\"\n" +
		"plain@fixture.test: someone@example.org\n" +
		"tickets@fixture.test: \"|/bin/answer --token hidden\"\n"
	entries := slices.DeleteFunc(p.accountEntries(), func(e mailEntry) bool { return strings.Contains(e.name, "/va") })
	p.connectFile(t, mailBackup(t, append(entries, mailEntry{name: fileTop + "va/fixture.test", body: lines})...))
	raw, err := os.ReadFile(filepath.Join(disk.mail, p.migration, mailPartForwards))
	if err != nil || strings.Contains(string(raw), "hidden") || !strings.Contains(string(raw), "someone@example.org") {
		t.Fatalf("%s %v", raw, err)
	}
	f := p.look(t).Forwarding
	if f == nil || f.Default == nil || f.Default.Status != OldForwardStays || f.Default.Why != cpsource.ForwardUnknown || !slices.Equal(f.Unread, []string{OldPartDomain, OldPartAutoresponders, OldPartLists}) {
		t.Fatalf("%+v %+v", f, f.Default)
	}
	var got []string
	for _, one := range f.Forwarders {
		got = append(got, strings.TrimSpace(one.Name+" "+one.Status+" "+one.Why))
	}
	slices.Sort(got)
	if want := []string{"both stays unknown", "plain free", "tickets stays program"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

// A file without the passwords says so, and its mailboxes come with new ones.
func TestMailFileWithoutPasswords(t *testing.T) {
	p, _ := filePeer(t)
	entries := slices.DeleteFunc(p.accountEntries(), func(e mailEntry) bool { return strings.HasSuffix(e.name, "/shadow") })
	p.connectFile(t, mailBackup(t, append(entries, mailEntry{name: fileMail + "sales/new/1", body: letter("x"), at: time.Unix(1, 0)})...))
	if l := p.look(t); !l.PasswordsUnread || statusOf(l) != "sales free new" {
		t.Errorf("%+v", l)
	}
}

// Its day is that of every migration: what was unpacked goes with it, also
// what a stopped broker left of an upload.
func TestMailFileEndsAfterADay(t *testing.T) {
	ctx := context.Background()
	p, disk := filePeer(t)
	p.connectFile(t, p.backup(t))
	if err := os.Mkdir(filepath.Join(disk.mail, strings.Repeat("f", 32)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := p.s.sweepMigrations(ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	left := unpackedFolders(disk)
	if len(left) != 1 || left[0].Name() != p.migration {
		t.Error("before its end: ", left)
	}
	if err := p.s.sweepMigrations(ctx, time.Now().UTC().Add(migrationLifetime+time.Minute)); err != nil {
		t.Fatal(err)
	}
	if left = unpackedFolders(disk); len(left) != 0 {
		t.Error("after it: ", left)
	}
	if stale, err := p.s.staleKeys(); err != nil || len(stale) != 0 {
		t.Error("a key line on an old server: ", stale, err)
	}
	if _, err := p.copy(); !errors.Is(err, ErrMailMoveEnded) {
		t.Error(err)
	}
}

// unpackedFolders is what lies there once all that was forgotten is deleted.
func unpackedFolders(disk *migrator) []fs.DirEntry {
	disk.clearMail()
	entries, _ := os.ReadDir(disk.mail)
	return entries
}

// Deleting much mail takes minutes. Neither Disconnect nor any step of another
// move waits for that; the hashes are gone at the answer, and all of it in the
// end, also when the broker stopped in the middle.
func TestMailFileIsDeletedBesideTheAnswer(t *testing.T) {
	p, disk := filePeer(t)
	names := func() (all []string) {
		entries, _ := os.ReadDir(disk.mail)
		for _, e := range entries {
			all = append(all, e.Name())
		}
		return all
	}
	p.connectFile(t, p.backup(t))
	id := p.migration
	gone := filepath.Join(disk.mail, mailForgotten+id)
	disk.clearing.Lock()
	if said := p.disconnect(t); said != mailFileEnded {
		t.Error(said)
	}
	left, err := os.ReadDir(gone)
	if got := names(); len(got) != 1 || err != nil || len(left) != 2 || left[0].Name() != "mail" || left[1].Name() != "mail.json" {
		t.Errorf("at the answer: %v, %v, %v", got, left, err)
	}
	// The lock is free, and nothing finds the migration.
	if _, err := p.s.listStaleKeys(context.Background()); err != nil {
		t.Error(err)
	}
	if items, err := p.s.migrationRecords(); err != nil || len(items) != 0 {
		t.Error(items, err)
	}
	if ids, err := disk.Folders(); err != nil || len(ids) != 0 {
		t.Error(ids, err)
	}
	if _, err := disk.ReadMailFile(migrationRecord{ID: id, Via: ViaMailFile, MailFile: &MigrationMailFile{}}); err != ErrMailMoveEnded {
		t.Error(err)
	}
	if err := disk.Forget(id); err != nil {
		t.Error("once more: ", err)
	}

	// The next upload begins with the room that this one had.
	space, looked := disk.e.space, 0
	disk.e.space = func(dir string) (uint64, uint64, uint64, error) {
		if looked++; looked == 1 {
			if got := names(); len(got) != 1 || !idPattern.MatchString(got[0]) {
				t.Errorf("the room is looked at with %v there", got)
			}
		}
		return space(dir)
	}
	done := make(chan error)
	go func() {
		_, err := p.upload(p.backup(t))
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	disk.clearing.Unlock()
	if err := <-done; err != nil || looked == 0 {
		t.Error(looked, err)
	}

	// A broker that was stopped between the two leaves the hashes too.
	gone = filepath.Join(disk.mail, mailForgotten+strings.Repeat("e", 32))
	if err := errors.Join(os.MkdirAll(gone+"/mail/info/cur", 0o700), os.WriteFile(gone+"/shadow", []byte("x"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := p.s.sweepMigrations(context.Background(), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	only := func(n int) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); len(names()) != n; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("still there: ", names())
			}
		}
	}
	only(1)
	// And with nobody to ask for it.
	if err := disk.Forget(names()[0]); err != nil {
		t.Error(err)
	}
	only(0)
}

// Disconnect while a copy is under way ends it with the reason, and what
// came before is kept: a later file brings the rest.
func TestMailFileEndsDuringACopy(t *testing.T) {
	p, _ := filePeer(t)
	p.connectFile(t, p.backup(t))
	p.old.fetched = func() error {
		// The folder has gone and the record has not, yet.
		s, id := p.s, p.migration
		s.migrateMu.Lock()
		if err := s.migrate.Forget(id); err != nil {
			t.Error(err)
		}
		go func() {
			defer s.migrateMu.Unlock()
			time.Sleep(50 * time.Millisecond)
			if err := s.dropMigration(id); err != nil {
				t.Error(err)
			}
		}()
		return nil
	}
	if c := p.copied(t); c.State != CopyStopped || c.Problem != CopyConnectionEnded {
		t.Errorf("%+v", c)
	}
	p.old.fetched = nil
	p.connectFile(t, p.backup(t))
	if c := p.copied(t); brief(&c) != "done found 7 copied 7 not 0" || !slices.Equal(p.imap.has(), oldLetters) {
		t.Errorf("%+v", c)
	}
}

// The walk of what was unpacked writes what rsync would have.
func TestMailFileListsLikeRsync(t *testing.T) {
	m, rec, box := unpackedFixture(t)
	for i, name := range []string{"cur/1:2,S", "cur/a b", "new/tab\tand\\#134", ".B&APw-ro/cur/2:2,", ".Sent/cur/caf\xe9", ".Sent/cur/caf\u00e9", "dovecot-keywords"} {
		path := filepath.Join(box, name)
		at := time.Unix(1_600_000_000+int64(i)*86_401, 0)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, bytes.Repeat([]byte("x"), 1<<(3*i)), 0o600), os.Chtimes(path, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	summary := func(messages int) {
		raw, err := json.Marshal(mailFile{User: "fixtureacct", Boxes: []cpmove.MailBox{{Name: "info", Messages: messages}}})
		if err := errors.Join(err, os.WriteFile(filepath.Join(m.mail, rec.ID, "mail.json"), raw, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	summary(6)
	var ours, theirs bytes.Buffer
	if whole, err := m.ListMail(context.Background(), rec, testOld, &ours, "", time.Minute); err != nil || !whole {
		t.Fatal(whole, err)
	}
	c := exec.Command("/usr/bin/rsync", "--list-only", "-r", "-8", box+"/")
	c.Env, c.Stdout = []string{"TZ=UTC", "LANG=C.UTF-8"}, &theirs
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	// Of a folder nobody reads more than its name, and columns are for people.
	line, folder := regexp.MustCompile(`^(\S+) +([0-9,]+) (\S+ \S+) `), regexp.MustCompile(`^d\S+ \S+ \S+ \S+ `)
	lines := func(b bytes.Buffer) []string {
		var out []string
		for said := range strings.SplitSeq(strings.TrimSuffix(b.String(), "\n"), "\n") {
			parts := line.FindStringSubmatch(said)
			if parts == nil {
				t.Fatalf("%q", said)
			}
			said = parts[1] + " " + strings.ReplaceAll(parts[2], ",", "") + " " + parts[3] + " " + said[len(parts[0]):]
			out = append(out, folder.ReplaceAllString(said, "d "))
		}
		slices.Sort(out)
		return out
	}
	if a, b := lines(ours), lines(theirs); !slices.Equal(a, b) {
		t.Errorf("ours\n%s\nrsync's\n%s", strings.Join(a, "\n"), strings.Join(b, "\n"))
	}

	if err := m.listUnpacked(context.Background(), rec, testOld, io.Discard, 0); err != errMailTime {
		t.Error("no time: ", err)
	}
	summary(7)
	if err := m.listUnpacked(context.Background(), rec, testOld, io.Discard, time.Minute); err != ErrUnavailable {
		t.Error("a message is gone from the disk: ", err)
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if err := m.listUnpacked(gone, rec, testOld, io.Discard, time.Minute); err != ErrUnavailable {
		t.Error("ended from outside: ", err)
	}
}

// unpackedFixture is the migrator with the folder of testOld's mailbox out of a
// backup file, empty.
func unpackedFixture(t *testing.T) (*migrator, migrationRecord, string) {
	t.Helper()
	m, _, _ := testMigrator(t)
	id := strings.Repeat("c", 32)
	d, err := m.newFolder(m.mail, m.prepareMail, id)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	box := filepath.Join(m.mail, id, "mail/info")
	if err := os.MkdirAll(box, 0o700); err != nil {
		t.Fatal(err)
	}
	return m, migrationRecord{ID: id, Via: ViaMailFile, MailFile: &MigrationMailFile{User: "fixtureacct", Domain: "fixture.test", Bytes: 1}}, box
}

// A round brings regular files alone, by the names in it and from below the
// mailbox, whatever stands in its place on the disk. What came is whole.
func TestMailFileFetch(t *testing.T) {
	m, rec, box := unpackedFixture(t)
	outside := filepath.Join(filepath.Dir(box), "outside")
	at := time.Unix(1_600_000_000, 0)
	for _, dir := range []string{box + "/cur", box + "/.Sent/cur", outside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{box + "/cur/1:2,S", box + "/.Sent/cur/2:2,", box + "/cur/large", outside + "/3"} {
		if err := errors.Join(os.WriteFile(path, []byte("Subject: x\n\ny\n"), 0o600), os.Chtimes(path, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.Truncate(box+"/cur/large", mailcopy.MaxMessageBytes+1), os.Symlink(outside+"/3", box+"/cur/link"), os.Symlink(outside, box+"/new"), syscall.Mkfifo(box+"/cur/pipe", 0o600)); err != nil {
		t.Fatal(err)
	}
	fetch := func(names ...string) ([]string, error) {
		stage := t.TempDir()
		round, files := filepath.Join(stage, "round"), filepath.Join(stage, "files")
		if err := errors.Join(os.WriteFile(round, []byte(strings.Join(names, "\x00")+"\x00"), 0o600), os.Mkdir(files, 0o755)); err != nil {
			t.Fatal(err)
		}
		err := m.FetchMail(context.Background(), rec, testOld, round, files, 100, time.Minute)
		var came []string
		if e := filepath.WalkDir(files, func(path string, d fs.DirEntry, err error) error {
			info, e := d.Info()
			if err = errors.Join(err, e); err != nil || path == files {
				return err
			}
			name, _ := filepath.Rel(files, path)
			came = append(came, fmt.Sprintf("%s %v", name, info.Mode()))
			if !d.IsDir() && (info.Size() != 14 || !info.ModTime().Equal(at)) {
				t.Errorf("%s: %d bytes of %v", name, info.Size(), info.ModTime())
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
		return came, err
	}
	came, err := fetch("cur/1:2,S", ".Sent/cur/2:2,", "cur/large", "cur/gone")
	if want := []string{".Sent drwxr-xr-x", ".Sent/cur drwxr-xr-x", ".Sent/cur/2:2, -rw-r--r--", "cur drwxr-xr-x", "cur/1:2,S -rw-r--r--"}; err != nil || !slices.Equal(came, want) {
		t.Errorf("%q %v", came, err)
	}
	for _, name := range []string{"cur/link", "new/3", "cur/pipe", "../outside/3", "/etc/hostname", "cur/../cur/1:2,S", ""} {
		if came, err := fetch(name); err == nil || len(came) != 0 {
			t.Errorf("%q brings %q %v", name, came, err)
		}
	}
	free := uint64(1 << 40)
	m.e.space = func(string) (uint64, uint64, uint64, error) { return free, 1 << 40, 4096, nil }
	free = freeMargin(1<<40) + 2*100 + 64<<20 - 1
	if _, err := fetch("cur/1:2,S"); err != errMailRoom {
		t.Error("a byte short: ", err)
	}
}

// What the panel may ask, exactly.
func TestMailFileRoute(t *testing.T) {
	p, disk := filePeer(t)
	b := p.backup(t)
	h := handler(p.s)
	head := func(input string) string { return `{"input":` + input + `,"actor":"test operator"}` + "\n" }
	good := fmt.Sprintf(`{"size":%d,"expected_revision":%d}`, len(b), p.a.Revision)
	ask := func(method, kind, head string, body []byte) (int, string) {
		r := httptest.NewRequest(method, "http://unix/v1/accounts/"+p.a.ID+"/mail-move/file", bytes.NewReader(append([]byte(head), body...)))
		r.Header.Set("Content-Type", kind)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	const bytesOf = "application/octet-stream"
	for name, c := range map[string]struct {
		method, kind, head string
		body               []byte
	}{
		"a GET":          {"GET", bytesOf, head(good), b},
		"JSON":           {"POST", "application/json", head(good), b},
		"no revision":    {"POST", bytesOf, head(fmt.Sprintf(`{"size":%d}`, len(b))), b},
		"another field":  {"POST", bytesOf, head(fmt.Sprintf(`{"size":%d,"expected_revision":%d,"domain":"other.test"}`, len(b), p.a.Revision)), b},
		"another length": {"POST", bytesOf, head(good), b[1:]},
		"nothing":        {"POST", bytesOf, head(fmt.Sprintf(`{"size":0,"expected_revision":%d}`, p.a.Revision)), nil},
	} {
		if code, said := ask(c.method, c.kind, c.head, c.body); code < 400 || code >= 500 {
			t.Errorf("%s: %d %s", name, code, said)
		}
	}
	if left := unpackedFolders(disk); len(left) != 0 {
		t.Error("left behind: ", left)
	}
	code, said := ask("POST", bytesOf, head(good), b)
	var m Migration
	if code != 200 || json.Unmarshal([]byte(said), &m) != nil || m.Via != ViaMailFile || m.Host != "" || m.PublicKey != "" || m.InstallCommand != "" || strings.Contains(said, "SaltOf") {
		t.Errorf("%d %s", code, said)
	}
	// With the file still on its way, whoever sends it hears the answer after
	// all of it is read.
	b = make([]byte, 1<<20)
	rest := bytes.NewReader(append([]byte(head(fmt.Sprintf(`{"size":%d,"expected_revision":%d}`, len(b), p.a.Revision+1))), b...))
	r := httptest.NewRequest("POST", "http://unix/v1/accounts/"+p.a.ID+"/mail-move/file", rest)
	r.Header.Set("Content-Type", bytesOf)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 409 || rest.Len() != 0 {
		t.Errorf("%d, %d bytes unread", w.Code, rest.Len())
	}
}

// What a write that failed left of a message is not taken for one.
func TestMailFileKeepsNoHalfMessage(t *testing.T) {
	dir, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	half := io.MultiReader(strings.NewReader("Subject: x"), iotest.ErrReader(syscall.ENOSPC))
	if err = putMessage(dir, "1:2,S", 0o644, 20, time.Unix(1, 0), half, make([]byte, 8)); !errors.Is(err, syscall.ENOSPC) {
		t.Error(err)
	}
	if left, _ := dir.Readdirnames(-1); len(left) != 0 {
		t.Error("left behind: ", left)
	}
}

// notCopied is what the report of the mailbox info names, and how many it does
// not.
func (p *copyPeer) notCopied(t *testing.T) string {
	t.Helper()
	r, err := p.routes().MailCopyReport(context.Background(), p.a.ID, "info")
	if err != nil || !r.valid() {
		t.Fatalf("%+v %v", r, err)
	}
	var out []string
	for _, m := range r.NotCopied {
		out = append(out, m.Folder+" "+m.Reason)
	}
	slices.Sort(out)
	return fmt.Sprintf("%s, unfetched %d", strings.Join(out, ", "), r.Unfetched)
}

// A backup file that does not have a message proves nothing about it: what a
// server or a newer file could not deliver stays counted and named, until it is
// here, a file has it, or a server is asked again.
func TestMailFileKeepsWhatAnotherSourceCouldNotDeliver(t *testing.T) {
	p := copyFixture(t)
	disk, _, _ := testMigrator(t)
	p.movePeer.old.disk = disk
	want := func(what, counts, report string) {
		t.Helper()
		c := p.copied(t)
		if got := p.notCopied(t); brief(&c) != counts || got != report {
			t.Errorf("%s: %s; %s", what, brief(&c), got)
		}
		// So it is said by a broker that has only the disk.
		p.restart()
		if again := p.now(t); brief(again) != counts || p.notCopied(t) != report {
			t.Errorf("%s, after a restart: %s", what, brief(again))
		}
	}
	large := func(name string) {
		p.old.put(t, name, "x")
		if err := os.Truncate(filepath.Join(p.old.dir, name), mailcopy.MaxMessageBytes+1); err != nil {
			t.Fatal(err)
		}
	}
	gone := func(names ...string) {
		for _, name := range names {
			if err := os.Remove(filepath.Join(p.old.dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	server := p.migration

	// Over SSH first: one that is too large, one without a text, and one that
	// the old server lists and does not hand over.
	large("cur/1700000010.M1P1.old:2,S")
	p.old.put(t, ".Sent/cur/1700000011.M1P1.old:2,S", "")
	p.old.hold = "1700000002*"
	want("the server", "done found 9 copied 6 not 3", "INBOX too_large, Sent empty, unfetched 1")
	// An older file has the third, and has not heard of the others.
	gone("cur/1700000010.M1P1.old:2,S", ".Sent/cur/1700000011.M1P1.old:2,S")
	older := p.backup(t)
	p.connectFile(t, older)
	want("then an older file", "done found 9 copied 7 not 2", "INBOX too_large, Sent empty, unfetched 0")
	want("the same file again", "done found 9 copied 7 not 2", "INBOX too_large, Sent empty, unfetched 0")

	// A newer file has one of them in the same form, and one of its own.
	large("new/1700000010.M1P1.old")
	large("cur/1700000012.M1P1.old:2,S")
	p.connectFile(t, p.backup(t))
	want("a newer file", "done found 10 copied 7 not 3", "INBOX too_large, INBOX too_large, Sent empty, unfetched 0")
	p.connectFile(t, older)
	want("and the older one after it", "done found 10 copied 7 not 3", "INBOX too_large, INBOX too_large, Sent empty, unfetched 0")

	// It comes from a file that has it whole.
	gone("new/1700000010.M1P1.old", "cur/1700000012.M1P1.old:2,S")
	p.old.put(t, ".Sent/cur/1700000011.M1P1.old:2,S", letter("eleven"))
	p.connectFile(t, p.backup(t))
	want("one that has it", "done found 10 copied 8 not 2", "INBOX too_large, INBOX too_large, unfetched 0")
	p.connectFile(t, older)
	want("which is here for the older one too", "done found 9 copied 7 not 2", "INBOX too_large, INBOX too_large, unfetched 0")

	// What the server says now is all that there is.
	p.migration, p.old.hold = server, ""
	want("the server again", "done found 8 copied 8 not 0", ", unfetched 0")
}

// More than are named: they are not said twice of a file that has them too, and
// not forgotten for one that has none.
func TestMailFileKeepsHowManyWereNotCopied(t *testing.T) {
	p := copyFixture(t)
	disk, _, _ := testMigrator(t)
	p.movePeer.old.disk = disk
	older := p.backup(t)
	for n := range 130 {
		p.old.put(t, fmt.Sprintf("cur/17000002%03d.M1P1.old:2,S", n), "")
	}
	for _, one := range []struct {
		what, want string
		file       []byte
	}{{"the server", "done found 137 copied 7 not 130", nil}, {"a file with the same", "done found 137 copied 7 not 130", p.backup(t)}, {"an older one", "done found 137 copied 7 not 130", older}} {
		if one.file != nil {
			p.connectFile(t, one.file)
		}
		for range 2 {
			c := p.copied(t)
			if r, err := p.routes().MailCopyReport(context.Background(), p.a.ID, "info"); brief(&c) != one.want || err != nil || !r.valid() || len(r.NotCopied) != maxCopyNotes {
				t.Errorf("%s: %s, %d named, %v", one.what, brief(&c), len(r.NotCopied), err)
			}
		}
	}
}

// However many sources there were, the books name no more than the report does,
// and lose none in the count.
func TestMailCopyEarlierIsBounded(t *testing.T) {
	var e mailCopyEarlier
	var apart []string
	for source := range 3 {
		b := mailCopyBooks{Source: "x", Earlier: e, Unfetched: 90, Copy: MailCopy{NotCopied: e.count() + 100 + 90 + 7}}
		for n := range 100 {
			b.NotCopied = append(b.NotCopied, mailCopyNote{ID: fmt.Sprintf("%016x%016x", source, n)})
			b.Missed = append(b.Missed, fmt.Sprintf("%016x%016x", source+9, n))
		}
		b.Missed = b.Missed[:90]
		e = b.before("y")
		if ids := e.ids(); len(ids) > mailcopy.MaxEarlier || !slices.IsSorted(ids) {
			t.Errorf("source %d: %d IDs", source, len(ids))
		} else {
			apart = ids
		}
		if e = e.left(apart, nil); e.count() != 197*(source+1) || len(e.NotCopied) != maxCopyNotes || len(e.Missed) > maxCopyNotes {
			t.Errorf("source %d: %d, of which %d are named and %d known", source, e.count(), len(e.NotCopied), len(e.Missed))
		}
	}
}

// Books from before the messages had IDs there: they load, and what they name
// stays until a server is asked, but is not said twice of the same message.
func TestMailFileAfterBooksWithoutIDs(t *testing.T) {
	p := copyFixture(t)
	disk, _, _ := testMigrator(t)
	p.movePeer.old.disk = disk
	older := p.backup(t)
	p.old.put(t, "cur/1700000010.M1P1.old:2,S", "")
	p.old.put(t, ".Sent/cur/1700000011.M1P1.old:2,S", "")
	p.old.hold = "1700000002*"
	if c := p.copied(t); brief(&c) != "done found 9 copied 6 not 3" {
		t.Fatal(brief(&c))
	}
	server := p.migration
	raw, err := os.ReadFile(p.folder("copy"))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"id":"[0-9a-f]{32}",`, `,"missed":\["[0-9a-f]{32}"\]`, `,"source":"[0-9a-f]{32}"`} {
		if found := regexp.MustCompile(field); found.Match(raw) {
			raw = found.ReplaceAll(raw, nil)
		} else {
			t.Fatalf("no %s in %s", field, raw)
		}
	}
	if err := os.WriteFile(p.folder("copy"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	p.restart()
	if c := p.now(t); brief(c) != "done found 9 copied 6 not 3" || p.notCopied(t) != "INBOX empty, Sent empty, unfetched 1" {
		t.Errorf("%s; %s", brief(c), p.notCopied(t))
	}
	newer := p.backup(t)
	p.connectFile(t, older)
	if c := p.copied(t); brief(&c) != "done found 10 copied 7 not 3" || p.notCopied(t) != "INBOX empty, Sent empty, unfetched 1" {
		t.Errorf("an older file: %s; %s", brief(&c), p.notCopied(t))
	}
	p.connectFile(t, newer)
	if c := p.copied(t); brief(&c) != "done found 10 copied 7 not 3" || p.notCopied(t) != "INBOX empty, Sent empty, unfetched 1" {
		t.Errorf("one that has them: %s; %s", brief(&c), p.notCopied(t))
	}
	p.migration, p.old.hold = server, ""
	if c := p.copied(t); brief(&c) != "done found 9 copied 7 not 2" || p.notCopied(t) != "INBOX empty, Sent empty, unfetched 0" {
		t.Errorf("the server: %s; %s", brief(&c), p.notCopied(t))
	}
}
