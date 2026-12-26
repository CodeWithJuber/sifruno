//go:build linux

package hostaccounts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

const (
	oldList   = "/usr/local/cpanel/bin/uapi --output=json --user=fixtureacct Email list_pops_with_disk"
	oldOwner  = "/usr/local/cpanel/bin/whmapi1 --output=json domainuserdata domain=fixture.test"
	oldShadow = "/usr/sbin/runuser -u fixtureacct -- /usr/bin/head -c 1048577 /home/fixtureacct/etc/fixture.test/shadow"
	oldForms  = "/usr/sbin/runuser -u fixtureacct -- /usr/bin/find /home/fixtureacct/mail/fixture.test -mindepth 2 -maxdepth 2 -type d '(' -name cur -o -name storage ')' -print0"
	oldAt     = "/home/fixtureacct/mail/fixture.test/"
)

// oldHashes are SHA-512 hashes of oldPasswordOf each, made by crypt(3).
var oldHashes = map[string]string{
	"info":  "$6$SaltOfInfo000001$B4A9EfQxwaMZDYKRiRr77P/..JPsrpGZ0h0JPoxhUIfCTDgtJUuHZ.f.GC.cRTrzRZPTgiUPhcr4K.skdr5Au.",
	"sales": "$6$SaltOfSales00002$Q9J.U4lT6fSIz2Ys4Tbcad0v6GVd9I9cfsIdNnDAdyKnMWwtvTUjymu5PKqXAhuMBkIQM2tXtjLP3duu0LJnr1",
	"desk":  "$6$SaltOfDesk000003$lTeAr19gJKMhB.8m0RWBB28cPhcnLUJq/rhPjjrDcu2embbB2/PTA63OPuQxRo9Fvux0sxwcB0U6WH8f.SU3v.",
}

func oldPasswordOf(name string) string { return "the-old-password-of-" + name }

type movePeer struct {
	s         *store
	mail      *fakeStalwart
	old       *fakeMigrate
	a         Account
	migration string
	root      string // of everything the broker keeps
	// answers are WHM's for the migration, nil for one over SSH.
	answers func() *CPanelAnswers
}

func (p *movePeer) cpanel() *CPanelAnswers {
	if p.answers == nil {
		return nil
	}
	return p.answers()
}

// moveFixture is an account with its email on, and an old server with four
// mailboxes of its domain: info and sales, one that is locked and one of a
// name this server does not make.
func moveFixture(t *testing.T) *movePeer {
	t.Helper()
	s, f, a := emailTestStore(t)
	p := &movePeer{s: s, mail: f, old: newFakeMigrate(), a: a, root: filepath.Dir(s.opts.StateDir)}
	s.migrate, s.moveFiles = p.old, mailMoveDir{s.opts.StateDir, os.Geteuid()}
	f.hashes = map[string]string{}
	var shadow strings.Builder
	for name, hash := range oldHashes {
		f.hashes[hash] = oldPasswordOf(name)
		fmt.Fprintf(&shadow, "%s:%s:20812::::::\n", name, hash)
	}
	shadow.WriteString("locked:!!" + oldHashes["info"] + ":20812::::::\n")
	box := func(name, quota, used, suspended string) string {
		return `{"email":"` + name + `","_diskquota":` + quota + `,"_diskused":"` + used + `","suspended_login":` + suspended + `}`
	}
	p.old.answers[oldList] = `{"result":{"status":1,"errors":null,"data":[` + strings.Join([]string{
		box("Main Account", "0", "7000", "0"), box("sales@fixture.test", "0", "1048576", "0"), box("info@fixture.test", "262144000", "104857600", "0"),
		box("desk@fixture.test", "104857600", "0", "1"), box("locked@fixture.test", "104857600", "0", "0"), box("a+b@fixture.test", "0", "0", "0"),
		box("x@shop2.test", "0", "0", "0"), box("y@shop2.test", "0", "0", "0"), box("z@other.test", "0", "0", "0"), box("x@192.0.2.7", "0", "0", "0")}, ",") + `]}}`
	p.old.answers[oldShadow] = shadow.String()
	for _, command := range oldForwardCalls {
		p.old.answers[command] = `{"result":{"status":1,"data":[]}}`
	}
	p.fallback(":fail: No such person at this address")
	p.old.answers[oldForms] = oldAt + "info/cur\x00" + oldAt + "sales/storage\x00" + oldAt + "locked/cur\x00" + oldAt + "locked/storage\x00"
	enableEmailFixture(t, s, a, 5000)
	p.migration = p.connect(t)
	return p
}

func (p *movePeer) connect(t *testing.T) string { return p.connectVia(t, "") }

func (p *movePeer) connectVia(t *testing.T, via string) string {
	t.Helper()
	m, err := p.s.openMigration(context.Background(), MigrationOpenInput{Host: "source.example.test", Port: 22, Via: via, Reason: "Move a website here"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.s.pinMigrationHostKey(context.Background(), m.ID, MigrationPinInput{Fingerprint: m.HostKeys[0].Fingerprint, Reason: "Fingerprint checked"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	return m.ID
}

func keep(name string) BringMailbox { return BringMailbox{Name: name, SizeMB: 200, Password: "old"} }

func (p *movePeer) bring(picks ...BringMailbox) (MailMove, error) {
	return p.s.bringMailboxes(context.Background(), p.a.ID, MailMoveInput{p.migration, p.a.Revision, picks, p.cpanel()}, "test operator")
}

func (p *movePeer) look(t *testing.T) MailMoveLook {
	t.Helper()
	l, err := p.s.lookMailMove(context.Background(), p.a.ID, MailMoveLookInput{p.migration, p.a.Revision, p.cpanel()}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func (p *movePeer) moved(t *testing.T) string {
	t.Helper()
	m, err := p.s.mailMove(context.Background(), p.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, b := range m.Mailboxes {
		out = append(out, strings.TrimRight(fmt.Sprintf("%s %s %s %s", b.Name, b.State, b.Password, b.Problem), " ")+map[bool]string{true: " again"}[b.Again])
	}
	return strings.Join(out, ", ")
}

// edit makes the record what a broker that was stopped left.
func (p *movePeer) edit(t *testing.T, change func(r *mailMoveRecord)) {
	t.Helper()
	r, err := p.s.mailMoveOf(p.a.ID, "fixture.test")
	if err != nil {
		t.Fatal(err)
	}
	change(&r)
	if err = p.s.putMailMove(r); err != nil {
		t.Fatal(err)
	}
}

func (p *movePeer) opens(name, password string) bool {
	box := p.mail.named(name)
	return box != nil && p.mail.opens(box, password)
}

func (p *movePeer) keyFile(name string) string {
	return filepath.Join(p.s.opts.StateDir, "mailmove", p.a.ID, name, "key")
}

// statusOf is what a look says of each address.
func statusOf(l MailMoveLook) string {
	var out []string
	for _, b := range l.Mailboxes {
		out = append(out, b.Name+" "+b.Status+" "+b.Password)
	}
	return strings.Join(out, ", ")
}

// routes is the panel's client against the broker's routes.
func (p *movePeer) routes() *client {
	h := handler(p.s)
	serve := &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result(), nil
	})}
	return &client{configured: true, http: serve, long: serve}
}

// slowOld is an old server that takes its time: at is told how long each
// command may still take, and answers instead of the server when it says so.
type slowOld struct {
	*fakeMigrate
	at func(left time.Duration) error
}

func (f *slowOld) Remote(ctx context.Context, m migrationRecord, command string, stdin io.Reader, stdout io.Writer, d time.Duration) ([]byte, int, error) {
	end, ok := ctx.Deadline()
	if !ok {
		return nil, 0, errors.New("a command without an end")
	}
	if err := f.at(time.Until(end)); err != nil {
		return nil, 0, err
	}
	return f.fakeMigrate.Remote(ctx, m, command, stdin, stdout, d)
}

// A slow old server has the two minutes it is meant to have, not what is left
// of the 45 seconds of an ordinary request, and what follows the reading does
// not depend on that request either.
func TestMailMoveHasATimeOfItsOwn(t *testing.T) {
	p := moveFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	asked := 0
	p.s.migrate = &slowOld{p.old, func(left time.Duration) error {
		most := mailMoveSourceTimeout
		// After the four on the mailboxes a look asks for the forwarders.
		if asked++; asked > 4 && asked <= 4+len(oldForwardCalls) {
			most = mailForwardsTimeout
		}
		if left < most-10*time.Second || left > most {
			t.Errorf("command %d has %v", asked, left)
		}
		cancel()
		return nil
	}}
	c := p.routes()
	if l, err := c.LookMailMove(ctx, p.a.ID, MailMoveLookInput{p.migration, p.a.Revision, nil}, "test operator"); err != nil || len(l.Mailboxes) != 5 {
		t.Error(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	if m, err := c.BringMailboxes(ctx, p.a.ID, MailMoveInput{p.migration, p.a.Revision, []BringMailbox{keep("info"), keep("sales")}, nil}, "test operator"); err != nil || len(m.Mailboxes) != 2 {
		t.Error(err)
	}
	// Bringing mailboxes reads no forwarders.
	if asked != 7+len(oldForwardCalls) {
		t.Error(asked)
	}
}

// Each thing that can stop a move says which it was: an old server that does
// not answer, a mail server that stopped before the first mailbox, or a disk
// that takes no more.
func TestMailMoveSaysWhatStoppedIt(t *testing.T) {
	ctx := context.Background()
	p := moveFixture(t)
	c := p.routes()
	bring := func(picks ...BringMailbox) error {
		_, err := c.BringMailboxes(ctx, p.a.ID, MailMoveInput{p.migration, p.a.Revision, picks, nil}, "test operator")
		return err
	}
	p.s.migrate = &slowOld{p.old, func(time.Duration) error { return ErrUnavailable }}
	_, err := c.LookMailMove(ctx, p.a.ID, MailMoveLookInput{p.migration, p.a.Revision, nil}, "test operator")
	for _, err := range []error{err, bring(keep("info"))} {
		if failed := (*MigrationError)(nil); !errors.As(err, &failed) || failed.Step != "no_answer" {
			t.Error(err)
		}
	}
	p.s.migrate = p.old
	p.mail.down = true
	if err := bring(keep("info")); err != ErrMailMoveNotStarted {
		t.Error(err)
	}
	p.mail.down = false
	if got := p.moved(t); got != "" || len(p.mail.accounts) != 0 {
		t.Error(got)
	}

	// The keys' folder takes no second one.
	files := p.s.moveFiles
	p.s.moveFiles = fullDisk{files, "sales"}
	var one *MailboxError
	if err := bring(keep("info"), keep("sales"), keep("locked")); !errors.Is(err, ErrMailMoveChanged) || len(p.mail.accounts) != 0 {
		t.Error(err)
	}
	if err := bring(keep("info"), keep("sales")); !errors.Is(err, ErrMailMoveUnsaved) || !errors.As(err, &one) || one.Name != "sales" {
		t.Error(err)
	}
	if got := p.moved(t); got != "info ready old, sales needs_password old interrupted again" || p.opens("sales", oldPasswordOf("sales")) {
		t.Error(got)
	}
	p.s.moveFiles = files
	if err := bring(keep("sales")); err != nil || p.moved(t) != "info ready old, sales ready old" {
		t.Error(err, p.moved(t))
	}
}

// fullDisk has no room for the key of one mailbox.
type fullDisk struct {
	mailMoveFiles
	name string
}

func (f fullDisk) SaveKey(accountID, name string, key copyKey) error {
	if name == f.name {
		return ErrUnavailable
	}
	return f.mailMoveFiles.SaveKey(accountID, name, key)
}

// As many mailboxes as one request may have, with the longest passwords in
// the longest form, reach the broker.
func TestMailMoveTakesTheLongestRequest(t *testing.T) {
	p := moveFixture(t)
	var picks []BringMailbox
	for i := range maxBring {
		picks = append(picks, BringMailbox{strings.Repeat("n", 62) + strconv.Itoa(10+i), 50 << 10, "new", strings.Repeat("<", maxMailboxPassword)})
	}
	if _, err := p.routes().BringMailboxes(context.Background(), p.a.ID, MailMoveInput{p.migration, p.a.Revision, picks, nil}, strings.Repeat("<", 120)); !errors.Is(err, ErrMailMoveChanged) {
		t.Fatal(err)
	}
}

// An account of the old server may have a name that this one gives to none.
func TestMailMoveFromAnAccountNamedLikeASystemUser(t *testing.T) {
	ctx := context.Background()
	p := moveFixture(t)
	p.old.answers[oldOwner] = strings.ReplaceAll(p.old.answers[oldOwner], "fixtureacct", "backup")
	for _, command := range []string{oldList, oldShadow, oldForms} {
		p.old.answers[strings.ReplaceAll(command, "fixtureacct", "backup")] = strings.ReplaceAll(p.old.answers[command], "fixtureacct", "backup")
	}
	c := p.routes()
	if l, err := c.LookMailMove(ctx, p.a.ID, MailMoveLookInput{p.migration, p.a.Revision, nil}, "test operator"); err != nil || l.SourceUser != "backup" || len(l.Mailboxes) != 5 {
		t.Errorf("%+v %v", l, err)
	}
	if m, err := c.BringMailboxes(ctx, p.a.ID, MailMoveInput{p.migration, p.a.Revision, []BringMailbox{keep("info")}, nil}, "test operator"); err != nil || len(m.Mailboxes) != 1 {
		t.Errorf("%+v %v", m, err)
	}
}

// brought is what a record says of how the mailboxes were made, and nothing
// of their old mail.
func brought(m MailMove) string {
	out := []string{}
	for _, b := range m.Mailboxes {
		out = append(out, fmt.Sprint("{", b.Name, " ", b.State, " ", b.Password, " ", b.Problem, " ", b.Again, "}"))
	}
	return "[" + strings.Join(out, " ") + "]"
}

// The panel's client looks and brings, against the broker's routes.
func TestMailMoveThroughTheRoutes(t *testing.T) {
	ctx := context.Background()
	p := moveFixture(t)
	h, c := handler(p.s), p.routes()
	if m, err := c.MailMove(ctx, p.a.ID); err != nil || m.Domain != "fixture.test" || m.SourceHost != "" || len(m.Mailboxes) != 0 {
		t.Fatalf("%+v %v", m, err)
	}
	l, err := c.LookMailMove(ctx, p.a.ID, MailMoveLookInput{p.migration, p.a.Revision, nil}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := statusOf(l), "a+b name new, desk free new, info free old, locked free new, sales free old"; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if l.SourceHost != "source.example.test" || l.SourceUser != "fixtureacct" || l.AccountBytes != 7000 || l.PasswordsUnread || fmt.Sprint(l.Others) != "[{other.test 1} {shop2.test 2}]" {
		t.Fatalf("%+v", l)
	}
	if desk, info, locked, sales := l.Mailboxes[1], l.Mailboxes[2], l.Mailboxes[3], l.Mailboxes[4]; !desk.Suspended || desk.SizeMB != 100 || info.SizeMB != 250 || info.UsedBytes != 100<<20 || info.QuotaBytes != 250<<20 || info.Format != "" ||
		sales.SizeMB != 1024 || sales.QuotaBytes != 0 || sales.Format != "mdbox" || locked.Format != "both" || info.Suspended {
		t.Fatalf("%+v", l.Mailboxes)
	}
	// A look changes nothing.
	if len(p.mail.accounts) != 0 || p.moved(t) != "" {
		t.Fatal(p.moved(t))
	}

	m, err := c.BringMailboxes(ctx, p.a.ID, MailMoveInput{p.migration, p.a.Revision, []BringMailbox{{"info", 250, "old", ""}, {"locked", 100, "new", testMailPassword}}, nil}, "test operator")
	if err != nil || m.SourceHost != "source.example.test" || brought(m) != "[{info ready old  false} {locked ready new  false}]" {
		t.Fatalf("%+v %v", m, err)
	}
	if again, err := c.MailMove(ctx, p.a.ID); err != nil || fmt.Sprint(again) != fmt.Sprint(m) {
		t.Fatalf("%+v %v", again, err)
	}
	if !p.opens("info", oldPasswordOf("info")) || p.opens("info", oldHashes["info"]) || !p.opens("locked", testMailPassword) || p.opens("locked", oldPasswordOf("info")) {
		t.Fatal("the wrong passwords open the mailboxes")
	}
	if box := p.mail.named("info"); box.quota != 250<<20 || len(box.appPasswords) != 1 {
		t.Fatalf("%d bytes, %d app passwords", box.quota, len(box.appPasswords))
	}
	if raw, err := os.ReadFile(p.keyFile("info")); err != nil || !strings.Contains(string(raw), p.mail.named("info").appPasswords[0].secret) {
		t.Fatal(err)
	}
	if got := emailActionsOf(t, p.s, p.a.ID); !slices.Equal(got, []string{"enabled", "mailbox_created info", "mailbox_created locked"}) {
		t.Fatal(got)
	}
	if got, want := statusOf(p.look(t)), "a+b name new, desk free new, info moved old, locked moved new, sales free old"; got != want {
		t.Fatal(got)
	}

	// Refusals keep their name on the way to the panel.
	var one *MailboxError
	if _, err = c.BringMailboxes(ctx, p.a.ID, MailMoveInput{p.migration, p.a.Revision, []BringMailbox{keep("sales"), keep("info")}, nil}, "test operator"); !errors.As(err, &one) || one.Name != "info" || !errors.Is(err, ErrMailboxTaken) || p.mail.named("sales") != nil {
		t.Fatal(err)
	}
	if _, err = c.BringMailboxes(ctx, p.a.ID, MailMoveInput{p.migration, p.a.Revision, []BringMailbox{{"desk", 100, "new", "password1234"}}, nil}, "test operator"); !errors.As(err, &one) || one.Name != "desk" || !errors.Is(err, ErrMailboxPasswordWeak) || p.mail.named("desk") != nil {
		t.Fatal(err)
	}
	if got := p.moved(t); got != "info ready old, locked ready new" {
		t.Fatal(got)
	}
	for _, raw := range []string{`{"input":{"migration":"x","expected_revision":1,"mailboxes":[{"name":"a","name":"b","size_mb":50,"password":"old"}]},"actor":"o"}`,
		`{"input":{"migration":"` + p.migration + `","expected_revision":1,"mailboxes":[{"name":"sales","size_mb":50,"password":"old","hash":"x"}]},"actor":"o"}`,
		`{"input":{"migration":"` + p.migration + `","expected_revision":1,"mailboxes":null},"actor":"o"}`,
		`{"input":{"migration":"` + p.migration + `","expected_revision":1,"user":"root","mailboxes":[]},"actor":"o"}`} {
		r := httptest.NewRequest("POST", "http://unix/v1/accounts/"+p.a.ID+"/mail-move/mailboxes", strings.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		if h.ServeHTTP(w, r); w.Code != 400 || !strings.Contains(w.Body.String(), `"invalid"`) {
			t.Errorf("%s: %d %s", raw, w.Code, w.Body)
		}
	}
}

// The old server and what it has decide what may come along.
func TestMailMoveReadsTheOldServer(t *testing.T) {
	ctx := context.Background()
	step := func(p *movePeer) string {
		_, err := p.s.lookMailMove(ctx, p.a.ID, MailMoveLookInput{p.migration, p.a.Revision, nil}, "test operator")
		_, err2 := p.bring(keep("info"))
		if err == nil || fmt.Sprint(err) != fmt.Sprint(err2) || len(p.mail.accounts) != 0 {
			t.Fatalf("a look %v, a move %v", err, err2)
		}
		var failed *MigrationError
		if errors.As(err, &failed) {
			return failed.Step + ": " + failed.Detail
		}
		return err.Error()
	}
	for name, c := range map[string]struct {
		spoil func(p *movePeer)
		want  string
	}{
		"another domain": {func(p *movePeer) {
			p.old.answers[oldOwner] = `{"metadata":{"result":0,"reason":"no such domain"},"data":{}}`
		}, "mail_domain: The old server has no account with the domain fixture.test."},
		"odd owner": {func(p *movePeer) {
			p.old.answers[oldOwner] = `{"data":{"userdata":{"user":"root;id","homedir":"/root"}}}`
		}, "cpanel_output: The old server's details of the domain could not be read (WHM API 1 domainuserdata)."},
		"uapi says no": {func(p *movePeer) {
			p.old.answers[oldList] = `{"result":{"status":0,"errors":["The Receive Mail role is off."],"data":null}}`
		}, "mail_list: cPanel does not list the mailboxes of the account fixtureacct. The Receive Mail role is off."},
		"uapi says rot":   {func(p *movePeer) { p.old.answers[oldList] = `No such user` }, "cpanel_output: The old server's list of mailboxes could not be read (UAPI Email::list_pops_with_disk)."},
		"the key is gone": {func(p *movePeer) { p.old.removed = true }, "key_refused: "},
		"ended":           {func(p *movePeer) { p.migration = strings.Repeat("0", 32) }, ErrMailMoveEnded.Error()},
	} {
		p := moveFixture(t)
		c.spoil(p)
		if got := step(p); got != c.want {
			t.Errorf("%s: %s", name, got)
		}
	}
	// A day later the connection is over.
	p := moveFixture(t)
	if err := p.s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(migrateBucket)
		v := bytes.Replace(b.Get([]byte(p.migration)), []byte(`"created_at":"`+strconv.Itoa(time.Now().UTC().Year())), []byte(`"created_at":"2020`), 1)
		return b.Put([]byte(p.migration), v)
	}); err != nil {
		t.Fatal(err)
	}
	if got := step(p); got != ErrMailMoveEnded.Error() {
		t.Error(got)
	}

	// Without the file with the hashes every mailbox needs a new password,
	// and an old one is refused, not replaced by another.
	for name, spoil := range map[string]func(p *movePeer){
		"no file":      func(p *movePeer) { p.old.fails = map[string]fakeFailure{oldShadow: {"head: cannot open", 1}} },
		"a large file": func(p *movePeer) { p.old.answers[oldShadow] = strings.Repeat("x", 1048577) },
	} {
		p := moveFixture(t)
		spoil(p)
		if l := p.look(t); !l.PasswordsUnread || statusOf(l) != "a+b name new, desk free new, info free new, locked free new, sales free new" {
			t.Errorf("%s: %v %s", name, l.PasswordsUnread, statusOf(l))
		}
		var one *MailboxError
		if _, err := p.bring(keep("info")); !errors.Is(err, ErrMailMoveChanged) || !errors.As(err, &one) || one.Name != "info" || len(p.mail.accounts) != 0 {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := p.bring(BringMailbox{"info", 200, "new", testMailPassword}); err != nil || !p.opens("info", testMailPassword) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// How the mail is kept is only a note.
	p = moveFixture(t)
	p.old.fails = map[string]fakeFailure{oldForms: {"find: no such folder", 1}}
	if l := p.look(t); l.Mailboxes[4].Format != "" || l.Mailboxes[4].Password != "old" {
		t.Errorf("%+v", l.Mailboxes[4])
	}
}

// What can be refused is refused before the first mailbox is made.
func TestMailMoveRefusesAllOrNothing(t *testing.T) {
	ctx := context.Background()
	fresh := BringMailbox{"desk", 200, "new", testMailPassword}
	many := []BringMailbox{}
	for i := range maxBring + 1 {
		many = append(many, keep("n"+strconv.Itoa(i)))
	}
	for name, c := range map[string]struct {
		spoil func(p *movePeer)
		picks []BringMailbox
		want  error
		of    string
	}{
		"a mailbox of that name": {func(p *movePeer) { createBox(t, p.s, p.a, "info", 50) }, []BringMailbox{keep("sales"), keep("info")}, ErrMailboxTaken, "info"},
		"a group made by hand": {func(p *movePeer) {
			p.mail.add(fakeMailObject{name: "info", kind: "Group", domain: p.mail.domainID("fixture.test")})
		}, []BringMailbox{keep("sales"), keep("info")}, ErrMailboxTaken, "info"},
		"a forwarder of that name": {func(p *movePeer) { p.mail.addList(p.mail.domainID("fixture.test"), "info", "a@elsewhere.test") }, []BringMailbox{keep("sales"), keep("info")}, ErrForwarderTaken, "info"},
		"more than the allowance":  {nil, []BringMailbox{{"sales", 2500, "old", ""}, {"info", 2501, "old", ""}}, ErrEmailAllowance, ""},
		"more than a hundred": {func(p *movePeer) {
			for i := range maxMailboxes - 1 {
				p.mail.add(fakeMailObject{name: "n" + strconv.Itoa(i), kind: "User", domain: p.mail.domainID("fixture.test"), quota: 1 << 20})
			}
		}, []BringMailbox{keep("sales"), keep("info")}, ErrMailboxLimit, ""},
		"an address the old one has not": {nil, []BringMailbox{keep("sales"), {"nobody", 200, "new", testMailPassword}}, ErrMailMoveChanged, "nobody"},
		"the old password of a locked":   {nil, []BringMailbox{keep("sales"), keep("locked")}, ErrMailMoveChanged, "locked"},
		"the old one of a suspended":     {nil, []BringMailbox{keep("sales"), keep("desk")}, ErrMailMoveChanged, "desk"},
		"a name it cannot have":          {nil, []BringMailbox{keep("sales"), keep("a+b")}, ErrInvalid, ""},
		"a name that climbs":             {nil, []BringMailbox{keep("..")}, ErrInvalid, ""},
		"one twice":                      {nil, []BringMailbox{keep("sales"), keep("sales")}, ErrInvalid, ""},
		"none":                           {nil, []BringMailbox{}, ErrInvalid, ""},
		"too many at once":               {nil, many, ErrInvalid, ""},
		"no size":                        {nil, []BringMailbox{{"sales", 0, "old", ""}}, ErrInvalid, ""},
		"a new password with the old":    {nil, []BringMailbox{{"sales", 200, "old", testMailPassword}}, ErrInvalid, ""},
		"no new password":                {nil, []BringMailbox{{"sales", 200, "new", ""}}, ErrInvalid, ""},
		"another kind of password":       {nil, []BringMailbox{{"sales", 200, "$6$x", ""}}, ErrInvalid, ""},
		"another revision":               {func(p *movePeer) { p.a.Revision++ }, []BringMailbox{fresh}, ErrConflict, ""},
		"email off here":                 {func(p *movePeer) { os.Remove(filepath.Join(p.s.mail.(*stalwartJMAP).dir, "api.key")) }, []BringMailbox{fresh}, ErrEmailOff, ""},
		"email off for the domain": {func(p *movePeer) {
			p.s.disableEmail(ctx, p.a.ID, DisableEmailInput{p.a.Revision, "fixture.test"}, "test operator")
		}, []BringMailbox{fresh}, ErrEmailNotHosted, ""},
		"a suspended website": {func(p *movePeer) {
			p.a, _ = p.s.setAccountState(ctx, p.a.ID, StateInput{"suspended", p.a.Revision, "Synthetic"}, "test operator")
		}, []BringMailbox{fresh}, ErrConflict, ""},
		"the mail server stopped": {func(p *movePeer) { p.mail.down = true }, []BringMailbox{fresh}, ErrUnavailable, ""},
		"no such account":         {func(p *movePeer) { p.a.ID = strings.Repeat("0", 32) }, []BringMailbox{fresh}, ErrNotFound, ""},
	} {
		p := moveFixture(t)
		if c.spoil != nil {
			c.spoil(p)
		}
		boxes, rows := len(p.mail.accounts), 0
		if events, err := p.s.emailEvents(p.a.ID); err == nil {
			rows = len(events)
		}
		_, err := p.bring(c.picks...)
		var one *MailboxError
		errors.As(err, &one)
		if !errors.Is(err, c.want) || (one == nil) != (c.of == "") || one != nil && one.Name != c.of {
			t.Errorf("%s: %v", name, err)
		}
		events, _ := p.s.emailEvents(p.a.ID)
		if _, statErr := os.Stat(filepath.Join(p.s.opts.StateDir, "mailmove")); len(p.mail.accounts) != boxes || len(events) != rows || !errors.Is(statErr, fs.ErrNotExist) {
			t.Errorf("%s: something was made", name)
		}
	}
	// A migration with the old server's WHM login, or from a backup file,
	// runs none of cPanel's tools there.
	p := moveFixture(t)
	m, err := p.s.openMigration(ctx, MigrationOpenInput{Host: "source.example.test", Port: 22, Via: ViaWHM, Reason: "Move a website here"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.s.pinMigrationHostKey(ctx, m.ID, MigrationPinInput{Fingerprint: m.HostKeys[0].Fingerprint, Reason: "Fingerprint checked"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	p.migration, p.old.commands = m.ID, nil
	if _, err = p.bring(keep("info")); err != ErrInvalid || len(p.old.commands) != 0 {
		t.Fatal(err, p.old.commands)
	}
}

// A mail server that takes the hash for the password itself: nobody may sign
// in with what stands in the old server's file.
func TestMailMoveOfAHashThatOpensTheMailbox(t *testing.T) {
	p := moveFixture(t)
	delete(p.mail.hashes, oldHashes["info"])
	m, err := p.bring(keep("info"), keep("sales"))
	if err != nil || brought(m) != "[{info needs_password old hash_refused true} {sales ready old  false}]" {
		t.Fatalf("%+v %v", m, err)
	}
	if p.opens("info", oldHashes["info"]) || !p.opens("sales", oldPasswordOf("sales")) {
		t.Fatal("the text of the hash opens the mailbox")
	}
	// The next request after the sign-in that worked shuts the mailbox.
	i := slices.Index(p.mail.calls, "info@fixture.test Core/echo")
	if i < 0 || p.mail.calls[i+1] != "x:Account/set" {
		t.Fatal(p.mail.calls)
	}
	// Its old password would only be refused again: a new one is asked for,
	// also after a try with one was cut off.
	asksForNew := func(problem string) {
		t.Helper()
		if l := p.look(t); !strings.Contains(statusOf(l), "info unfinished new, ") || l.Mailboxes[2].Problem != problem || !l.valid() {
			t.Errorf("%s, %+v", statusOf(l), l.Mailboxes[2])
		}
		var one *MailboxError
		if _, err := p.bring(keep("info")); !errors.Is(err, ErrMailMoveChanged) || !errors.As(err, &one) || one.Name != "info" {
			t.Error(err)
		}
	}
	asksForNew(MovedHashRefused)
	p.mail.hook = func(method string, _ map[string]any) (string, any, bool) {
		return "error", map[string]any{"type": "serverFail"}, method == "x:AppPassword/set"
	}
	if _, err := p.bring(BringMailbox{"info", 200, "new", testMailPassword}); !errors.Is(err, ErrMailMoveStopped) {
		t.Fatal(err)
	}
	p.mail.hook = nil
	asksForNew(MovedInterrupted)
	if _, err := p.bring(BringMailbox{"info", 200, "new", testMailPassword}); err != nil || !p.opens("info", testMailPassword) || !strings.HasPrefix(p.moved(t), "info ready new") {
		t.Fatal(err, p.moved(t))
	}
	// An answer that says neither yes nor no counts as yes.
	p = moveFixture(t)
	p.mail.signIn = func(_, password string) int {
		if password == oldHashes["info"] {
			return 500
		}
		return 0
	}
	if _, err := p.bring(keep("info")); !errors.Is(err, ErrMailMoveStopped) {
		t.Fatal(err)
	}
	if p.opens("info", oldPasswordOf("info")) || p.moved(t) != "info needs_password old interrupted again" {
		t.Fatal(p.moved(t))
	}
}

// Stalwart fails at each request of a move in turn, and stays away or comes
// back, and what it was asked it did not do, or did without saying so
// (lost). Whatever happens, no mailbox is left that the hash's text opens, the
// follower shuts what is unfinished, and bringing it again ends well.
func TestMailMoveCutOffAnywhere(t *testing.T) {
	ctx := context.Background()
	for mode := range 4 {
		returns, lost := mode&1 == 0, mode&2 != 0
		for cut := 1; ; cut++ {
			p := moveFixture(t)
			captureRecoveryLog(t)
			follower := newEmailFollower()
			p.s.emailWake = follower.wake
			count := 0
			fails := func() bool { count++; return count == cut || count > cut && !returns }
			p.mail.hook = func(method string, args map[string]any) (string, any, bool) {
				if strings.HasSuffix(method, "/query") || strings.HasSuffix(method, "/get") && method != "x:AppPassword/get" {
					return "", nil, false // reads, before and after
				}
				failed := fails()
				if object, _, _ := strings.Cut(method, "/"); failed && lost && object == "x:Account" {
					p.mail.set(object, args)
				}
				return "error", map[string]any{"type": "serverFail"}, failed
			}
			// The sign-in with the hash's text is refused before it has a method.
			p.mail.signIn = func(_, password string) int {
				return map[bool]int{true: 500}[password == oldHashes["info"] && fails()]
			}
			_, err := p.bring(keep("info"))
			if count < cut {
				if err != nil || cut != 6 {
					t.Fatal("not cut off: ", cut, err)
				}
				break
			}
			var one *MailboxError
			if !errors.Is(err, ErrMailMoveStopped) || !errors.As(err, &one) || one.Name != "info" {
				t.Fatalf("cut %d: %v", cut, err)
			}
			label := fmt.Sprintf("cut %d, comes back %v, lost %v", cut, returns, lost)
			box, state := p.mail.named("info"), p.moved(t)
			// With the mail server back, it is shut before the answer.
			if box != nil && (!strings.HasSuffix(state, " again") || returns && state != "info needs_password old interrupted again") {
				t.Errorf("%s: %q", label, state)
			}
			select {
			case <-follower.wakeup:
			default:
				t.Errorf("%s: the follower was not asked", label)
			}
			p.mail.hook, p.mail.signIn = nil, nil
			if !follower.follow(ctx, p.s) {
				t.Fatalf("%s: not put right", label)
			}
			want := "info needs_password old interrupted again"
			if box == nil {
				want = ""
			}
			if got := p.moved(t); got != want || box != nil && (p.opens("info", oldPasswordOf("info")) || p.opens("info", oldHashes["info"])) {
				t.Fatalf("%s: %q", label, got)
			}
			if want := map[bool]string{true: "info unfinished old", false: "info free old"}[box != nil]; !strings.Contains(statusOf(p.look(t)), want) {
				t.Fatalf("%s: %s", label, statusOf(p.look(t)))
			}
			// The size may be another now. A broker that is stopped here finds
			// a mailbox to shut, not one whose password a person set.
			p.mail.hook = func(method string, _ map[string]any) (string, any, bool) {
				if r, err := p.s.mailMoveOf(p.a.ID, "fixture.test"); method == "x:AppPassword/set" && (err != nil || r.Mailboxes[0].State != MovedMaking || !r.Mailboxes[0].again()) {
					t.Errorf("%s: again: %+v %v", label, r, err)
				}
				return "", nil, false
			}
			m, err := p.bring(BringMailbox{"info", 300, "old", ""})
			if err != nil || brought(m) != "[{info ready old  false}]" || !p.opens("info", oldPasswordOf("info")) || p.opens("info", oldHashes["info"]) {
				t.Fatalf("%s: again: %+v %v", label, m, err)
			}
			if again := p.mail.named("info"); box != nil && again != box || again.quota != 300<<20 || len(again.appPasswords) != 1 || len(p.mail.accounts) != 1 {
				t.Fatalf("%s: another mailbox, or a key left: %+v", label, again)
			}
		}
	}
}

// The broker is stopped in the middle: at its next start the follower shuts
// the mailbox. One whose id was not written down yet is not touched, since
// nothing proves whose it is.
func TestMailMoveAfterABrokerThatStopped(t *testing.T) {
	ctx := context.Background()
	p := moveFixture(t)
	if _, err := p.bring(keep("info"), keep("sales")); err != nil {
		t.Fatal(err)
	}
	p.edit(t, func(r *mailMoveRecord) {
		r.Mailboxes[0].State = MovedMaking
		r.Mailboxes[1].State, r.Mailboxes[1].MailID = MovedMaking, ""
	})
	if !newEmailFollower().follow(ctx, p.s) || p.moved(t) != "info needs_password old interrupted again, sales needs_password old interrupted" {
		t.Fatal(p.moved(t))
	}
	if p.opens("info", oldPasswordOf("info")) || !p.opens("sales", oldPasswordOf("sales")) {
		t.Fatal("the wrong mailbox was shut")
	}
	if got := statusOf(p.look(t)); !strings.Contains(got, "info unfinished") || !strings.Contains(got, "sales mailbox") {
		t.Fatal(got)
	}
	if _, err := p.bring(keep("sales")); !errors.Is(err, ErrMailboxTaken) || !p.opens("sales", oldPasswordOf("sales")) {
		t.Fatal(err)
	}
	// A server whose email is gone has nothing to shut.
	p.edit(t, func(r *mailMoveRecord) { r.Mailboxes[0].State, r.Mailboxes[0].Problem = MovedMaking, "" })
	os.Remove(filepath.Join(p.s.mail.(*stalwartJMAP).dir, "api.key"))
	if !newEmailFollower().follow(ctx, p.s) {
		t.Fatal("waits for a mail server that is not there")
	}
}

// A move sets a password only in the very mailbox it made, and only until a
// person was given one.
func TestMailMoveLeavesOtherPasswordsAlone(t *testing.T) {
	ctx := context.Background()
	const theirs = "A-password-somebody-chose-1"
	unfinished := func(t *testing.T) *movePeer {
		t.Helper()
		p := moveFixture(t)
		delete(p.mail.hashes, oldHashes["info"])
		if _, err := p.bring(keep("info")); err != nil || p.moved(t) != "info needs_password old hash_refused again" {
			t.Fatal(err, p.moved(t))
		}
		p.mail.hashes[oldHashes["info"]] = oldPasswordOf("info")
		return p
	}
	refused := func(t *testing.T, p *movePeer, status string) {
		t.Helper()
		if got := statusOf(p.look(t)); !strings.Contains(got, "info "+status+" ") {
			t.Error(got)
		}
		if _, err := p.bring(keep("info")); !errors.Is(err, ErrMailboxTaken) {
			t.Error(err)
		}
		if !newEmailFollower().follow(ctx, p.s) || !p.opens("info", theirs) {
			t.Error("the password was changed")
		}
	}
	remake := func(t *testing.T, p *movePeer) {
		t.Helper()
		if _, err := p.s.createMailbox(ctx, p.a.ID, CreateMailboxInput{p.a.Revision, "info", theirs, 50}, "test operator"); err != nil {
			t.Fatal(err)
		}
	}
	gone := func(t *testing.T, p *movePeer) {
		t.Helper()
		if _, err := os.Stat(filepath.Dir(p.keyFile("info"))); !errors.Is(err, fs.ErrNotExist) || p.moved(t) != "" {
			t.Errorf("%v, and the record says %q", err, p.moved(t))
		}
	}
	t.Run("a person set one", func(t *testing.T) {
		p := unfinished(t)
		// One the mail server refuses is none.
		if _, err := p.s.setMailboxPassword(ctx, p.a.ID, MailboxPasswordInput{p.a.Revision, "info", "password1234"}, "test operator"); err != ErrMailboxPasswordWeak || p.moved(t) != "info needs_password old hash_refused again" {
			t.Fatal(err, p.moved(t))
		}
		if _, err := p.s.setMailboxPassword(ctx, p.a.ID, MailboxPasswordInput{p.a.Revision, "info", theirs}, "test operator"); err != nil || p.moved(t) != "info ready new" {
			t.Fatal(err, p.moved(t))
		}
		refused(t, p, "moved")
	})
	t.Run("deleted and made anew", func(t *testing.T) {
		p := unfinished(t)
		if _, err := p.s.deleteMailbox(ctx, p.a.ID, DeleteMailboxInput{p.a.Revision, seen(t, p.s, p.a), "info"}, "test operator"); err != nil {
			t.Fatal(err)
		}
		gone(t, p)
		remake(t, p)
		refused(t, p, "mailbox")
	})
	t.Run("deleted by hand and made anew", func(t *testing.T) {
		p := unfinished(t)
		p.mail.accounts = nil
		remake(t, p)
		gone(t, p)
		refused(t, p, "mailbox")
	})
	t.Run("deleted and made anew by hand", func(t *testing.T) {
		p := unfinished(t)
		p.mail.accounts = nil
		p.mail.add(fakeMailObject{name: "info", kind: "User", domain: p.mail.domainID("fixture.test"), quota: 50 << 20, password: theirs})
		refused(t, p, "mailbox")
	})
	t.Run("email off and on", func(t *testing.T) {
		p := unfinished(t)
		if _, err := p.s.disableEmail(ctx, p.a.ID, DisableEmailInput{p.a.Revision, "fixture.test"}, "test operator"); err != nil {
			t.Fatal(err)
		}
		gone(t, p)
		enableEmailFixture(t, p.s, p.a, 5000)
		remake(t, p)
		refused(t, p, "mailbox")
	})
	t.Run("another website's", func(t *testing.T) {
		p := unfinished(t)
		b, err := p.s.create(ctx, CreateInput{Username: "otheracct", Domain: "other.test", Reason: "Synthetic"}, "test operator")
		if err != nil {
			t.Fatal(err)
		}
		enableEmailFixture(t, p.s, b, 100)
		createBox(t, p.s, b, "info", 50)
		const fresh = "Another-password-typed-1"
		if _, err := p.bring(BringMailbox{"info", 200, "new", fresh}); err != nil {
			t.Fatal(err)
		}
		for _, box := range p.mail.accounts {
			if want := map[bool]string{true: testMailPassword, false: fresh}[box.domain == p.mail.domainID("other.test")]; !p.mail.opens(box, want) {
				t.Error("the wrong mailbox changed")
			}
		}
	})
}

// cutOff is a move that was stopped with info in state, its password the text
// of a hash the mail server takes for a password.
func cutOff(t *testing.T, state string) *movePeer {
	t.Helper()
	p := moveFixture(t)
	if _, err := p.bring(keep("info"), keep("sales")); err != nil {
		t.Fatal(err)
	}
	delete(p.mail.hashes, oldHashes["info"])
	p.edit(t, func(r *mailMoveRecord) {
		r.Mailboxes[0].State = state
		if state == MovedNeedsPassword {
			r.Mailboxes[0].Problem = MovedHashRefused
		}
	})
	return p
}

// A broker older than the record is started in between. It writes the email
// journal alone, and the newer one goes by that: what a person set stays.
func TestMailMoveAfterAnOlderBroker(t *testing.T) {
	ctx := context.Background()
	const theirs = "A-password-somebody-chose-1"
	row := func(p *movePeer, actions ...string) {
		t.Helper()
		for _, action := range actions {
			e := EmailEvent{AccountID: p.a.ID, Domain: "fixture.test", Action: action, Mailbox: "info", Actor: "test operator"}
			if action == "mailbox_created" || action == "mailbox_quota" {
				e.SizeMB = 50
			}
			if err := p.s.appendEmailEvent(e); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, state := range []string{MovedMaking, MovedNeedsPassword} {
		for name, c := range map[string]struct {
			older func(p *movePeer)
			moved string // what the record says of info then
			again bool
		}{
			"sets a password": {func(p *movePeer) {
				row(p, "mailbox_password")
				p.mail.named("info").password = theirs
			}, "info needs_password old interrupted, ", false},
			"makes the mailbox anew": {func(p *movePeer) {
				row(p, "mailbox_deleted", "mailbox_created")
				p.mail.accounts = p.mail.accounts[1:]
				p.mail.add(fakeMailObject{name: "info", kind: "User", domain: p.mail.domainID("fixture.test"), quota: 50 << 20, password: theirs})
			}, "", false},
			"does so much that the journal no longer says": {func(p *movePeer) {
				row(p, "mailbox_password")
				p.mail.named("info").password = theirs
				for range maxEmailEvents {
					row(p, "mailbox_quota")
				}
			}, "info needs_password old interrupted, ", false},
			"is refused":        {func(p *movePeer) { row(p, "mailbox_password", "refused", "mailbox_deleted", "refused") }, "info needs_password old ", true},
			"does other things": {func(p *movePeer) { row(p, "mailbox_quota", "forwarder_deleted") }, "info needs_password old ", true},
		} {
			p := cutOff(t, state)
			c.older(p)
			if !newEmailFollower().follow(ctx, p.s) {
				t.Fatal(name)
			}
			if got := p.moved(t); !strings.HasPrefix(got, c.moved) || strings.Contains(got, "again") != c.again || !strings.HasSuffix(got, "sales ready old") {
				t.Errorf("%s, %s: %q", state, name, got)
			}
			_, err := p.bring(BringMailbox{"info", 200, "new", testMailPassword})
			if c.again && (err != nil || !p.opens("info", testMailPassword)) || !c.again && (!errors.Is(err, ErrMailboxTaken) || !p.opens("info", theirs)) {
				t.Errorf("%s, %s: %v", state, name, err)
			}
		}
	}
}

// Whatever happens while a person's password is set, the record does not say
// that the mailbox is ready before it is, no other password is set after it,
// and what the text of the hash might open is shut first.
func TestMailMoveWhileAPersonSetsAPassword(t *testing.T) {
	ctx := context.Background()
	const theirs = "A-password-somebody-chose-1"
	for _, state := range []string{MovedMaking, MovedNeedsPassword} {
		for _, lost := range []bool{false, true} {
			p := cutOff(t, state)
			during := ""
			p.mail.hook = func(method string, args map[string]any) (string, any, bool) {
				if raw := fmt.Sprint(args["update"]); method != "x:Account/set" || !strings.Contains(raw, theirs) {
					return "", nil, false
				}
				// What a broker finds that is started after this one was killed here.
				r, err := p.s.mailMoveOf(p.a.ID, "fixture.test")
				during = fmt.Sprint(brought(r.view()), " ", err)
				if state == MovedMaking && p.opens("info", oldHashes["info"]) {
					t.Error("the text of the hash still opens the mailbox")
				}
				if lost {
					p.mail.set("x:Account", args)
				}
				return "error", map[string]any{"type": "serverFail"}, lost
			}
			_, err := p.s.setMailboxPassword(ctx, p.a.ID, MailboxPasswordInput{p.a.Revision, "info", theirs}, "test operator")
			p.mail.hook = nil
			const unknown = "info needs_password old interrupted"
			if during != "[{"+unknown+" false} {sales ready old  false}] <nil>" {
				t.Errorf("%s, lost %v: %s", state, lost, during)
			}
			if want := map[bool]string{true: unknown, false: "info ready new"}[lost]; errors.Is(err, ErrUnavailable) != lost || p.moved(t) != want+", sales ready old" {
				t.Errorf("%s, lost %v: %v, %q", state, lost, err, p.moved(t))
			}
			if _, err = p.bring(keep("info")); !errors.Is(err, ErrMailboxTaken) || !newEmailFollower().follow(ctx, p.s) || !p.opens("info", theirs) {
				t.Errorf("%s, lost %v: the password was changed: %v", state, lost, err)
			}
			// Set once more, it is ready.
			if _, err = p.s.setMailboxPassword(ctx, p.a.ID, MailboxPasswordInput{p.a.Revision, "info", theirs + "2"}, "test operator"); err != nil || p.moved(t) != "info ready new, sales ready old" || !p.opens("info", theirs+"2") {
				t.Errorf("%s, lost %v: %v, %q", state, lost, err, p.moved(t))
			}
		}
	}
}

// A mailbox that is gone is not "here, with its old password", though the
// record still has it.
func TestMailMoveSaysWhatIsStillHere(t *testing.T) {
	ctx := context.Background()
	p := moveFixture(t)
	if _, err := p.bring(keep("info"), keep("sales")); err != nil {
		t.Fatal(err)
	}
	// It is deleted, and the answer is lost.
	version := seen(t, p.s, p.a)
	p.mail.hook = func(method string, args map[string]any) (string, any, bool) {
		if method != "x:Account/set" || args["destroy"] == nil {
			return "", nil, false
		}
		p.mail.set("x:Account", args)
		return "error", map[string]any{"type": "serverFail"}, true
	}
	if _, err := p.s.deleteMailbox(ctx, p.a.ID, DeleteMailboxInput{p.a.Revision, version, "info"}, "test operator"); !errors.Is(err, ErrUnavailable) || p.mail.named("info") != nil {
		t.Fatal(err)
	}
	p.mail.hook = nil
	if got := p.moved(t); got != "sales ready old" {
		t.Error(got)
	}
	// A mail server that does not answer says nothing about it.
	p.mail.down = true
	if got := p.moved(t); got != "info ready old, sales ready old" {
		t.Error(got)
	}
	p.mail.down = false
	if _, err := p.bring(keep("info")); err != nil || p.moved(t) != "sales ready old, info ready old" {
		t.Error(err, p.moved(t))
	}
	// Email turned off by hand takes them all.
	p.mail.accounts = nil
	delete(p.mail.domains, p.mail.domainID("fixture.test"))
	if got := p.moved(t); got != "" {
		t.Error(got)
	}
}

func TestMailMoveOfADeletedAccount(t *testing.T) {
	ctx := context.Background()
	p := moveFixture(t)
	if _, err := p.bring(keep("info")); err != nil {
		t.Fatal(err)
	}
	// Email that went without this broker leaves the record and the key.
	p.mail.accounts, p.mail.keys = nil, nil
	delete(p.mail.domains, p.mail.domainID("fixture.test"))
	suspended, err := p.s.setAccountState(ctx, p.a.ID, StateInput{"suspended", p.a.Revision, "Synthetic"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.s.delete(ctx, p.a.ID, DeleteInput{ExpectedRevision: suspended.Revision, Reason: "Synthetic"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if err = p.s.db.View(func(tx *bolt.Tx) error {
		if tx.Bucket(mailMoveBucket).Get([]byte(p.a.ID)) != nil {
			return errors.New("the record is still there")
		}
		return nil
	}); err != nil {
		t.Error(err)
	}
	if _, err = os.Stat(filepath.Join(p.s.opts.StateDir, "mailmove", p.a.ID)); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
}

// The hash of a password is nowhere but in the request to the mail server:
// not in a command on the old server, a file, the state, a journal, an
// answer, an error or the log, whether the move works, fails or is refused.
func TestNoPasswordHashLeavesTheMove(t *testing.T) {
	ctx := context.Background()
	p := moveFixture(t)
	log := captureRecoveryLog(t)
	p.s.emailWake = func() {}
	var said bytes.Buffer
	h := handler(p.s)
	ask := func(method, path, input string) int {
		var r *http.Request
		if method == "GET" {
			r = httptest.NewRequest(method, "http://unix"+path, nil)
		} else {
			r = httptest.NewRequest(method, "http://unix"+path, strings.NewReader(`{"input":`+input+`,"actor":"test operator"}`))
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		fmt.Fprintf(&said, "%d %v %s\n", w.Code, w.Header(), w.Body)
		return w.Code
	}
	base := "/v1/accounts/" + p.a.ID + "/mail-move"
	start := `{"migration":"` + p.migration + `","expected_revision":` + strconv.FormatUint(p.a.Revision, 10)
	bring := func(name string) int {
		return ask("POST", base+"/mailboxes", start+`,"mailboxes":[{"name":"`+name+`","size_mb":100,"password":"old"}]}`)
	}
	if code := ask("POST", base+"/look", start+`}`); code != 200 {
		t.Fatal(said.String())
	}
	if bring("info") != 200 || bring("info") != 409 || bring("locked") != 409 || bring("desk") != 409 {
		t.Fatal(said.String())
	}
	// Cut off right after the hash was set, and the follower after it.
	p.mail.signIn = func(string, string) int { return 500 }
	if bring("sales") != 503 {
		t.Fatal(said.String())
	}
	p.mail.signIn = nil
	// A mail server that takes it for the password.
	clear(p.mail.hashes)
	if bring("sales") != 200 {
		t.Fatal(said.String())
	}
	// An old server that says it where it should not, and a tool that fails.
	said1 := p.old.answers[oldList]
	p.old.answers[oldList] = oldHashes["info"]
	ask("POST", base+"/look", start+`}`)
	p.old.answers[oldList] = said1
	p.old.fails = map[string]fakeFailure{oldShadow: {oldHashes["info"], 1}}
	ask("POST", base+"/look", start+`}`)
	p.old.fails = map[string]fakeFailure{oldForms: {oldHashes["info"], 1}}
	ask("POST", base+"/look", start+`}`)
	ask("GET", base, "")
	newEmailFollower().follow(ctx, p.s)

	places := map[string][]byte{"the answers": said.Bytes(), "the commands on the old server": []byte(strings.Join(p.old.commands, "\n")), "the log": log.Bytes(), "the methods": []byte(strings.Join(p.mail.calls, "\n"))}
	files := 0
	if err := filepath.WalkDir(p.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		files++
		raw, err := os.ReadFile(path)
		places["the file "+path], places["the name "+path] = raw, []byte(path)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// The search reaches the state and the keys, and would find a hash.
	if state := places["the file "+filepath.Join(p.s.opts.StateDir, "hostaccounts.db")]; files < 3 || !bytes.Contains(state, []byte("mailbox_created")) || !bytes.Contains(state, []byte("hash_refused")) || places["the file "+p.keyFile("info")] == nil {
		t.Fatal("the search does not reach the broker's state")
	}
	needles := []string{}
	for _, hash := range oldHashes {
		parts := strings.Split(hash, "$")
		needles = append(needles, hash, parts[2], parts[3], parts[3][:20], strings.ReplaceAll(hash, "/", `\/`))
	}
	for place, content := range places {
		for _, needle := range needles {
			if bytes.Contains(content, []byte(needle)) {
				t.Errorf("%s holds a password hash", place)
			}
		}
	}
	if !p.mail.opens(p.mail.named("info"), oldHashes["info"]) {
		t.Fatal("the mail server never got the hash, so this test shows nothing")
	}
}

func TestMovedSizes(t *testing.T) {
	const mb = 1 << 20
	for _, c := range []struct {
		quota, used uint64
		want        uint32
	}{
		{250 * mb, 100 * mb, 250}, {250 * mb, 240 * mb, 300}, {250*mb + 1, 0, 251}, {10 * mb, 0, 100}, {10 * mb, 200 * mb, 250},
		{0, 0, 1024}, {0, 600 * mb, 1024}, {0, 1000 * mb, 1500}, {0, 1000*mb + 1, 1501}, {100 << 30, 0, 50 << 10}, {0, 40 << 30, 50 << 10},
	} {
		if got := movedSizeMB(c.quota, c.used); got != c.want || !validMailboxQuota(got) {
			t.Errorf("quota %d, used %d: %d, want %d", c.quota, c.used, got, c.want)
		}
	}
}

// An answer the broker would not give is none.
func TestMailMoveClientChecksAnswers(t *testing.T) {
	ctx := context.Background()
	id, migration := strings.Repeat("a", 32), strings.Repeat("b", 32)
	answer := func(code int, body string) *client {
		h := &http.Client{Transport: previewRoundTrip(func(*http.Request) (*http.Response, error) {
			w := httptest.NewRecorder()
			w.WriteHeader(code)
			w.WriteString(body)
			return w.Result(), nil
		})}
		return &client{configured: true, http: h, long: h}
	}
	for _, body := range []string{`{}`, `{"domain":"fixture.test"}`, `{"domain":"fixture.test","mailboxes":[{"name":"a+b","state":"ready","password":"old"}]}`,
		`{"domain":"fixture.test","mailboxes":[{"name":"info","state":"copying","password":"old"}]}`, `{"domain":"fixture.test","mailboxes":[{"name":"info","state":"needs_password","password":"old"}]}`} {
		if _, err := answer(200, body).MailMove(ctx, id); err != ErrUnavailable {
			t.Errorf("%s: %v", body, err)
		}
		if _, err := answer(200, body).BringMailboxes(ctx, id, MailMoveInput{migration, 1, []BringMailbox{keep("info")}, nil}, "o"); err != ErrUnavailable {
			t.Errorf("%s: %v", body, err)
		}
	}
	look := `{"domain":"fixture.test","source_host":"h","source_user":"fixtureacct","others":[],"mailboxes":[{"name":"%s","status":"%s","size_mb":50,"password":"%s"}]}`
	for body, want := range map[string]error{
		fmt.Sprintf(look, "info", "free", "old"): nil, fmt.Sprintf(look, "a+b", "name", "new"): nil,
		fmt.Sprintf(look, "a+b", "free", "new"): ErrUnavailable, fmt.Sprintf(look, "info", "name", "new"): ErrUnavailable,
		fmt.Sprintf(look, "info", "free", "$6$"): ErrUnavailable, fmt.Sprintf(look, "info", "open", "old"): ErrUnavailable, `{}`: ErrUnavailable,
	} {
		if _, err := answer(200, body).LookMailMove(ctx, id, MailMoveLookInput{migration, 1, nil}, "o"); err != want {
			t.Errorf("%s: %v", body, err)
		}
	}
	for body, want := range map[string]error{`{"error":"mail_move_ended"}`: ErrMailMoveEnded, `{"error":"mail_move_changed","mailbox":"../x"}`: ErrMailMoveChanged, `{"error":"mail_move_stopped"}`: ErrMailMoveStopped, `{"error":"not_found"}`: ErrNotFound} {
		if _, err := answer(409, body).BringMailboxes(ctx, id, MailMoveInput{migration, 1, []BringMailbox{keep("info")}, nil}, "o"); err != want {
			t.Errorf("%s: %v", body, err)
		}
	}
	if _, err := answer(200, "").LookMailMove(ctx, id, MailMoveLookInput{"../x", 1, nil}, "o"); err != ErrInvalid {
		t.Error(err)
	}
}
