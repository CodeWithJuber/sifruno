//go:build linux

package hostaccounts

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
	"golang.org/x/sys/unix"
	"sifruno/internal/mailcopy"
)

// ---- The mail server --------------------------------------------------------

type oldLetter struct{ flags, date, body string }

type hereFolder struct {
	validity, next int
	mail           []oldLetter
}

// copyIMAP is the part of a mail server that a copy needs. It lets in who
// has a copy key of the mailbox, as fakeStalwart does.
type copyIMAP struct {
	mail    *fakeStalwart
	address string

	mu      sync.Mutex
	folders map[string]*hereFolder
	appends int
	// append is asked before a batch is stored: how many of it to store, and
	// the answer; "" is OK, "cut" hangs up.
	append func(nth int, folder string, batch []oldLetter) (store int, answer string)
}

func newCopyIMAP(t *testing.T, f *fakeStalwart) (*copyIMAP, []byte) {
	t.Helper()
	cert, chain, key := issue(t, nil, &x509.Certificate{DNSNames: []string{"mail.host.test"}})
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{cert.Raw}, PrivateKey: key}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := &copyIMAP{mail: f, address: l.Addr().String(), folders: map[string]*hereFolder{}}
	for _, name := range []string{"INBOX", "Sent Items", "Drafts", "Deleted Items", "Junk Mail"} {
		s.folders[name] = &hereFolder{validity: len(s.folders) + 7, next: 1}
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s, chain
}

var (
	copyLiteral = regexp.MustCompile(`^(.*?) ?\(([^)]*)\)(?: "([^"]*)")? \{([0-9]+)\+\}$`)
	copyName    = regexp.MustCompile(`^"((?:[^"\\]|\\.)*)" ?(.*)$`)
	copyRole    = map[string]string{"Sent Items": `\Sent`, "Drafts": `\Drafts`, "Deleted Items": `\Trash`, "Junk Mail": `\Junk`}
)

func (s *copyIMAP) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	fmt.Fprint(c, "* OK ready\r\n")
	var user string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		tag, rest, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		word, args, _ := strings.Cut(rest, " ")
		name := ""
		if m := copyName.FindStringSubmatch(args); m != nil {
			name, args = m[1], m[2]
		}
		answer := "OK done"
		if word == "LOGIN" {
			s.mail.mu.Lock()
			box := s.mail.named(strings.Split(name, "@")[0])
			if box != nil && !box.suspended && slices.ContainsFunc(box.appPasswords, func(k fakeAppPassword) bool { return `"`+k.secret+`"` == args }) {
				user = box.name
				answer = "OK [CAPABILITY IMAP4rev1 LITERAL+ MULTIAPPEND UIDPLUS STATUS=SIZE] in"
			} else {
				answer = "NO [AUTHENTICATIONFAILED] no"
			}
			s.mail.mu.Unlock()
		} else if user == "" {
			answer = "BAD not signed in"
		}
		s.mu.Lock()
		f := s.folders[name]
		switch word {
		case "LIST":
			for name := range s.folders {
				fmt.Fprintf(c, "* LIST (%s) \"/\" \"%s\"\r\n", copyRole[name], name)
			}
		case "CREATE":
			s.folders[name] = &hereFolder{validity: len(s.folders) + 7, next: 1}
		case "STATUS":
			if f == nil {
				answer = "NO [NONEXISTENT] none"
				break
			}
			size := 0
			for _, m := range f.mail {
				size += len(m.body)
			}
			fmt.Fprintf(c, "* STATUS \"%s\" (UIDVALIDITY %d UIDNEXT %d MESSAGES %d SIZE %d)\r\n", name, f.validity, f.next, len(f.mail), size)
		case "APPEND":
			var batch []oldLetter
			for args != "" {
				m := copyLiteral.FindStringSubmatch(args)
				if m == nil {
					s.mu.Unlock()
					return
				}
				n, _ := strconv.Atoi(m[4])
				body := make([]byte, n)
				if _, err = io.ReadFull(r, body); err != nil {
					s.mu.Unlock()
					return
				}
				batch = append(batch, oldLetter{m[2], m[3], string(body)})
				if line, err = r.ReadString('\n'); err != nil {
					s.mu.Unlock()
					return
				}
				args = strings.TrimRight(line, "\r\n")
			}
			s.appends++
			store := len(batch)
			if s.append != nil {
				var a string
				if store, a = s.append(s.appends, name, batch); a != "" {
					answer = a
				}
			}
			f.mail, f.next = append(f.mail, batch[:store]...), f.next+store
			if name == "Junk Mail" {
				s.mail.mu.Lock()
				if box := s.mail.named(user); box != nil {
					for range store {
						box.samples = append(box.samples, s.mail.id())
					}
				}
				s.mail.mu.Unlock()
			}
		}
		s.mu.Unlock()
		if answer == "cut" {
			return
		}
		fmt.Fprint(c, tag+" "+answer+"\r\n")
	}
}

// has is every message here as "folder|flags|body", sorted.
func (s *copyIMAP) has() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := []string{}
	for name, f := range s.folders {
		for _, m := range f.mail {
			all = append(all, name+"|"+m.flags+"|"+m.body)
		}
	}
	slices.Sort(all)
	return all
}

// ---- The program ------------------------------------------------------------

// testRunner runs the real program's code, but in this process.
type testRunner struct {
	mu    sync.Mutex
	runs  int
	stops int
	live  int
	// at is told the number of a run and its stage before it starts; its
	// error is the run's.
	at     func(run int, stage string) error
	stop   error
	limits []time.Duration
}

func (r *testRunner) Stop(context.Context) error { r.stops++; return r.stop }

func (r *testRunner) Run(ctx context.Context, stage string, limit time.Duration, talk func(io.WriteCloser, io.Reader) error) error {
	r.mu.Lock()
	r.runs++
	n := r.runs
	r.live++
	r.limits = append(r.limits, limit)
	r.mu.Unlock()
	defer func() { r.mu.Lock(); r.live--; r.mu.Unlock() }()
	if r.at != nil {
		if err := r.at(n, stage); err != nil {
			return err
		}
	}
	folder, err := os.Open(stage)
	if err != nil {
		return err
	}
	defer folder.Close()
	theirIn, in, _ := os.Pipe()
	out, theirOut, _ := os.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = mailcopy.Run(folder, theirIn, theirOut)
		theirIn.Close()
		theirOut.Close()
	}()
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	leave := context.AfterFunc(ctx, func() { in.Close(); out.Close() })
	err = talk(in, out)
	leave()
	in.Close()
	out.Close()
	<-done
	return err
}

// ---- The fixture ------------------------------------------------------------

type copyPeer struct {
	*movePeer
	imap *copyIMAP
	run  *testRunner
	old  *oldMaildir
	log  fmt.Stringer
}

// copyFixture is moveFixture with the mailbox info brought here, whose old
// mail is seven messages in five folders.
func copyFixture(t *testing.T) *copyPeer {
	t.Helper()
	p := &copyPeer{movePeer: moveFixture(t), old: &oldMaildir{dir: filepath.Join(t.TempDir(), "old"), clock: 1_700_000_000}}
	p.log = captureRecoveryLog(t)
	p.movePeer.old.oldMail = p.old
	if _, err := p.bring(keep("info")); err != nil {
		t.Fatal(err)
	}
	imap, chain := newCopyIMAP(t, p.mail)
	p.imap = imap
	p.s.mailTLS.system = &fakeMailTLS{file: append(chain, "-----BEGIN PRIVATE KEY-----\nbm90IGEga2V5\n-----END PRIVATE KEY-----\n"...)}
	p.restart()
	p.old.put(t, "cur/1700000001.M1P1.old:2,S", letter("one"))
	p.old.put(t, "cur/1700000002.M1P1.old:2,RS", letter("two"))
	p.old.put(t, "new/1700000003.M1P1.old", letter("three"))
	p.old.put(t, ".Sent/cur/1700000004.M1P1.old:2,S", letter("four"))
	p.old.put(t, ".Projekte.B&APw-ro/cur/1700000005.M1P1.old:2,S", letter("five"))
	p.old.put(t, ".Junk/cur/1700000006.M1P1.old:2,S", letter("six"))
	p.old.put(t, ".Trash/cur/1700000007.M1P1.old:2,S", letter("seven"))
	p.mail.named("info").samples = []string{"s1", "s2", "s3", "s4"}
	return p
}

func letter(word string) string {
	return "Subject: " + word + "\r\n\r\nThe text of " + word + ".\r\n"
}

var oldLetters = []string{
	"Deleted Items|\\Seen|" + letter("seven"), "INBOX|\\Answered \\Seen|" + letter("two"), "INBOX|\\Seen|" + letter("one"), "INBOX||" + letter("three"),
	"Junk Mail|\\Seen|" + letter("six"), "Projekte/B&APw-ro|\\Seen|" + letter("five"), "Sent Items|\\Seen|" + letter("four"),
}

// restart is a new broker on the same disk: it knows nothing of a copy.
func (p *copyPeer) restart() {
	p.run = &testRunner{}
	p.s.copies = mailCopies{files: p.s.moveFiles.(mailMoveDir), runner: p.run, address: p.imap.address, time: MailCopyTime}
}

func (p *copyPeer) copy() (MailMove, error) {
	return p.s.copyMail(context.Background(), p.a.ID, MailCopyInput{p.migration, p.a.Revision, "info"}, "test operator")
}

// copied is a request's outcome.
func (p *copyPeer) copied(t *testing.T) MailCopy {
	t.Helper()
	m, err := p.copy()
	if err != nil || !m.valid() || len(m.Mailboxes) != 1 || m.Mailboxes[0].Copy == nil {
		t.Fatalf("%+v %v", m, err)
	}
	return *m.Mailboxes[0].Copy
}

// now is what a GET says.
func (p *copyPeer) now(t *testing.T) *MailCopy {
	t.Helper()
	m, err := p.s.mailMove(context.Background(), p.a.ID)
	if err != nil || !m.valid() || len(m.Mailboxes) != 1 {
		t.Fatalf("%+v %v", m, err)
	}
	return m.Mailboxes[0].Copy
}

func (p *copyPeer) folder(name string) string {
	return filepath.Join(filepath.Dir(p.keyFile("info")), name)
}

func (p *copyPeer) samples() string { return strings.Join(p.mail.named("info").samples, " ") }

// brief is a copy without its times.
func brief(c *MailCopy) string {
	if c == nil {
		return "none"
	}
	return strings.TrimSuffix(fmt.Sprintf("%s%s found %d copied %d not %d twice %d", c.State, strings.TrimRight(" "+c.Problem, " "), c.Found, c.Copied, c.NotCopied, c.Doubled), " twice 0")
}

// ---- The tests --------------------------------------------------------------

// A mailbox is copied whole, once, with its folders and flags, and its next
// copy brings only what is new. Nothing stays in the stage, and the spam
// filter knows no more than before.
func TestMailCopy(t *testing.T) {
	p := copyFixture(t)
	c := p.routes()
	ctx := context.Background()
	if got := brief(p.now(t)); got != "none" {
		t.Fatal(got)
	}
	r, err := c.MailCopyReport(ctx, p.a.ID, "info")
	if err != nil || len(r.NotCopied)+len(r.Folders) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	m, err := c.CopyMail(ctx, p.a.ID, MailCopyInput{p.migration, p.a.Revision, "info"}, "test operator")
	if err != nil || brief(m.Mailboxes[0].Copy) != "done found 7 copied 7 not 0" {
		t.Fatalf("%+v %v %s", m, err, p.log)
	}
	if got := p.imap.has(); !slices.Equal(got, oldLetters) {
		t.Errorf("%q", got)
	}
	if p.samples() != "s1 s2 s3 s4" {
		t.Error("the spam filter learned from the old mail: ", p.samples())
	}
	files, _ := os.ReadDir(p.folder(""))
	var names []string
	for _, f := range files {
		names = append(names, f.Name())
	}
	if !slices.Equal(names, []string{"copied", "copy", "key"}) {
		t.Error("left behind: ", names)
	}
	if !slices.Equal(p.old.calls, []string{"list", "fetch", "list"}) || p.run.stops != 1 {
		t.Error(p.old.calls, p.run.stops)
	}

	p.old.put(t, "cur/1700000008.M1P1.old:2,", letter("eight"))
	if got := p.copied(t); brief(&got) != "done found 8 copied 8 not 0" || len(p.imap.has()) != 8 {
		t.Error(brief(&got))
	}
	p.restart()
	if got := brief(p.now(t)); got != "done found 8 copied 8 not 0" {
		t.Error("after a restart: ", got)
	}
}

// What a copy says it added is what came since the one that was last done:
// not what is here already under another name, and all of it when it took more
// than one request. Up to when the old mail is here changes only with a copy
// that is done, and is when the listing before its last was asked for.
func TestMailCopySaysWhatItBrought(t *testing.T) {
	p := copyFixture(t)
	var asked []time.Time
	p.old.list = func() error { asked = append(asked, time.Now()); return nil }
	check := func(label, want string, added, listing int) {
		t.Helper()
		before := asked
		if got := p.copied(t); brief(&got) != want || got.Added != added {
			t.Errorf("%s: %s, %d of them added", label, brief(&got), got.Added)
		}
		got := p.now(t)
		if got.UpTo == nil || got.Added != added {
			t.Fatalf("%s: then %d added, up to %v", label, got.Added, got.UpTo)
		}
		// The broker notes the time and then asks for the listing.
		if got.UpTo.After(asked[listing]) || listing > 0 && !got.UpTo.After(asked[listing-1]) {
			t.Errorf("%s: up to %v, after %d listings and then %v", label, got.UpTo, len(before), asked[len(before):])
		}
	}
	check("the first", "done found 7 copied 7 not 0", 7, 0)
	check("nothing new", "done found 7 copied 7 not 0", 0, 2)

	p.old.put(t, "new/1700000008.M1P1.old", letter("eight"))
	p.old.put(t, "new/1700000001.M1P1.old", letter("one"))
	if err := os.Rename(filepath.Join(p.old.dir, "cur/1700000002.M1P1.old:2,RS"), filepath.Join(p.old.dir, ".Sent/cur/1700000002.M1P1.old:2,RS")); err != nil {
		t.Fatal(err)
	}
	check("one new, one moved, one there twice", "done found 9 copied 9 not 0", 1, 4)

	// Two more, the second after the old server went away for a while.
	p.old.put(t, "new/1700000009.M1P1.old", letter("nine"))
	p.old.fetched = func() error { return fmt.Errorf("after: %w", &MigrationError{Step: "unreachable"}) }
	if got := p.copied(t); brief(&got) != "stopped old_server found 10 copied 10 not 0" || got.Added != 1 || !got.UpTo.Before(asked[5]) {
		t.Errorf("not done: %s, %d of them added, up to %v", brief(&got), got.Added, got.UpTo)
	}
	p.old.put(t, "new/1700000010.M1P1.old", letter("ten"))
	p.old.fetched = nil
	check("the rest", "done found 11 copied 11 not 0", 2, len(asked))
	check("nothing new again", "done found 11 copied 11 not 0", 0, len(asked))
}

// Whether what a copy added is new since an earlier one is written down. The
// counts of these copies would say the opposite.
func TestMailCopyLater(t *testing.T) {
	empty := func(p *copyPeer) {
		if err := filepath.WalkDir(p.old.dir, func(path string, e os.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return err
			}
			return os.Remove(path)
		}); err != nil {
			t.Fatal(err)
		}
	}
	comes := func(p *copyPeer, n int) {
		for i := range n {
			p.old.put(t, fmt.Sprintf("new/170000010%d.M1P1.old", i), letter(fmt.Sprintf("new %d", i)))
		}
	}
	check := func(p *copyPeer, label, want string, added int, later bool) {
		t.Helper()
		if got := p.copied(t); brief(&got) != want || got.Added != added || got.Later != later {
			t.Errorf("%s: %s, %d of them added, later %v; %s", label, brief(&got), got.Added, got.Later, p.log)
		}
		p.restart()
		if got := p.now(t); brief(got) != want || got.Added != added || got.Later != later {
			t.Errorf("%s, after a restart: %s, %d of them added, later %v", label, brief(got), got.Added, got.Later)
		}
	}

	p := copyFixture(t)
	empty(p)
	check(p, "the first finds nothing", "done found 0 copied 0 not 0", 0, false)
	comes(p, 1)
	check(p, "then one comes", "done found 1 copied 1 not 0", 1, true)

	p = copyFixture(t)
	check(p, "the first of seven", "done found 7 copied 7 not 0", 7, false)
	empty(p) // by a mail program over POP3
	comes(p, 2)
	check(p, "all there is is new", "done found 2 copied 2 not 0", 2, true)
	check(p, "nothing since", "done found 2 copied 2 not 0", 0, true)

	p = copyFixture(t)
	p.old.put(t, "new/1700000001.M1P1.old", letter("one"))
	check(p, "the first, with one there twice", "done found 8 copied 8 not 0", 7, false)

	// The first that is done is the first, whatever came before it, and one
	// that stops is still about the same.
	p = copyFixture(t)
	away := func() error { return fmt.Errorf("after: %w", &MigrationError{Step: "unreachable"}) }
	p.old.fetched = away
	check(p, "the first stops", "stopped old_server found 7 copied 7 not 0", 7, false)
	p.old.fetched = nil
	check(p, "and is done", "done found 7 copied 7 not 0", 7, false)
	p.old.fetched = away
	comes(p, 1)
	check(p, "a later one stops", "stopped old_server found 8 copied 8 not 0", 1, true)
	p.old.fetched = nil
	check(p, "and is done", "done found 8 copied 8 not 0", 1, true)

	// Also one that can write only how it ended.
	comes(p, 2)
	tries := 0
	p.s.copies.step = func(name string) error {
		if name == "save copy" {
			if tries++; tries == 1 {
				return unix.ENOSPC
			}
		}
		return nil
	}
	check(p, "a later one cannot begin", "stopped disk_full found 8 copied 8 not 0", 0, true)
	check(p, "the next", "done found 9 copied 9 not 0", 1, true)
}

// Until when old mail can be copied is what the mail server was told of the
// key, and is not made up for a key that was kept without it.
func TestMailCopyUntil(t *testing.T) {
	p := copyFixture(t)
	until := func() *time.Time {
		t.Helper()
		m, err := p.routes().MailMove(context.Background(), p.a.ID)
		if err != nil {
			t.Fatal(err)
		}
		return m.Mailboxes[0].CopyUntil
	}
	key := p.mail.named("info").appPasswords[0]
	if got := until(); got == nil || got.Format("2006-01-02T15:04:05Z") != key.made["expiresAt"] {
		t.Error(got, key.made["expiresAt"])
	}
	if m, err := p.copy(); err != nil || m.Mailboxes[0].CopyUntil == nil || !m.Mailboxes[0].CopyUntil.Equal(*until()) {
		t.Errorf("a copy's answer: %+v %v", m, err)
	}
	for name, raw := range map[string]string{"without its end": `{"id":"` + key.id + `","secret":"` + key.secret + `"}`, "that cannot be read": "{"} {
		if err := os.WriteFile(p.keyFile("info"), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := until(); got != nil {
			t.Errorf("a key %s ends at %v", name, got)
		}
		if name == "without its end" {
			if got := p.copied(t); brief(&got) != "done found 7 copied 7 not 0" {
				t.Error(brief(&got))
			}
		}
	}
	if err := os.Remove(p.keyFile("info")); err != nil {
		t.Fatal(err)
	}
	if got := until(); got != nil || p.log.String() != "" {
		t.Error(got, p.log)
	}
}

// The counts add up, and only grow, at every moment a GET can see them, and
// the GET waits for nothing.
func TestMailCopyCountsAsItGoes(t *testing.T) {
	p := copyFixture(t)
	var seen []string
	p.imap.append = func(nth int, _ string, batch []oldLetter) (int, string) {
		began := time.Now()
		c := p.now(t)
		if c == nil || time.Since(began) > time.Second/2 {
			t.Errorf("%v after %v", c, time.Since(began))
			return len(batch), ""
		}
		seen = append(seen, brief(c))
		return len(batch), ""
	}
	p.copied(t)
	if got := strings.Join(seen, "; "); got != "running found 7 copied 0 not 0; running found 7 copied 3 not 0; running found 7 copied 4 not 0; running found 7 copied 5 not 0; running found 7 copied 6 not 0" {
		t.Error(got)
	}
}

// Whatever stays on the old server is counted and named, and the copy ends.
func TestMailCopyNotCopied(t *testing.T) {
	p := copyFixture(t)
	p.old.put(t, "cur/1700000009.M1P1.old:2,S", "")
	p.old.put(t, "cur/1700000010.M1P1.old:2,S", letter("large"))
	if err := os.Truncate(filepath.Join(p.old.dir, "cur/1700000010.M1P1.old:2,S"), mailcopy.MaxMessageBytes+1); err != nil {
		t.Fatal(err)
	}
	p.old.put(t, "cur/1700000011.M1P1.old:2,S", letter("bad"))
	p.imap.append = func(_ int, _ string, batch []oldLetter) (int, string) {
		if slices.ContainsFunc(batch, func(m oldLetter) bool { return m.body == letter("bad") }) {
			return 0, "NO [CANNOT] a message that has a word of the mail"
		}
		return len(batch), ""
	}
	if got := p.copied(t); brief(&got) != "done found 10 copied 7 not 3" || len(p.imap.has()) != 7 {
		t.Error(brief(&got), p.imap.has())
	}
	r, err := p.routes().MailCopyReport(context.Background(), p.a.ID, "info")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range r.NotCopied {
		got = append(got, fmt.Sprint(m.Folder, " ", m.Bytes, " ", m.Reason, " ", m.Date != nil))
	}
	slices.Sort(got)
	if want := []string{"INBOX 0 empty true", "INBOX 34 refused true", "INBOX 52428801 too_large true"}; !slices.Equal(got, want) || r.Unfetched != 0 {
		t.Errorf("%q", got)
	}
	// The next listing begins the notes anew.
	if err := os.Remove(filepath.Join(p.old.dir, "cur/1700000010.M1P1.old:2,S")); err != nil {
		t.Fatal(err)
	}
	if got := p.copied(t); brief(&got) != "done found 9 copied 7 not 2" {
		t.Error(brief(&got))
	}
	if r, err = p.routes().MailCopyReport(context.Background(), p.a.ID, "info"); err != nil || len(r.NotCopied) != 2 {
		t.Errorf("%+v %v", r, err)
	}
}

// A message that the old server lists and never hands over does not keep a
// copy from its end, and is not called copied.
func TestMailCopyUnfetched(t *testing.T) {
	p := copyFixture(t)
	p.old.hold = "1700000002*"
	if got := p.copied(t); brief(&got) != "done found 7 copied 6 not 1" {
		t.Error(brief(&got))
	}
	r, err := p.routes().MailCopyReport(context.Background(), p.a.ID, "info")
	if err != nil || r.Unfetched != 1 || len(r.NotCopied) != 0 {
		t.Errorf("%+v %v", r, err)
	}
	if want := []string{"list", "fetch", "list", "fetch", "list", "fetch"}; !slices.Equal(p.old.calls, want) {
		t.Error(p.old.calls)
	}
	// What an earlier copy did not get is not said again before it is known.
	p.old.fetched = func() error { return &MigrationError{Step: "unreachable"} }
	if got := p.copied(t); brief(&got) != "stopped old_server found 7 copied 6 not 0" {
		t.Error(brief(&got))
	}
	if r, err = p.routes().MailCopyReport(context.Background(), p.a.ID, "info"); err != nil || r.Unfetched != 0 {
		t.Errorf("%+v %v", r, err)
	}
	p.old.hold, p.old.fetched = "", nil
	if got := p.copied(t); brief(&got) != "done found 7 copied 7 not 0" || !slices.Equal(p.imap.has(), oldLetters) {
		t.Error(brief(&got))
	}
	if r, err = p.routes().MailCopyReport(context.Background(), p.a.ID, "info"); err != nil || r.Unfetched != 0 {
		t.Errorf("%+v %v", r, err)
	}
}

// A message that is opened or gets a flag while rsync lists the mailbox may be
// in none of the places it looks at, and mostly rsync does not say so. A copy
// ends neither with its first listing nor with one that is known to be short,
// but it does end.
func TestMailCopyMissedByAListing(t *testing.T) {
	p := copyFixture(t)
	p.copied(t)
	for n, c := range []struct {
		missed []int
		torn   bool
		copied int
		calls  string
	}{
		{nil, false, 8, "list fetch list"},
		{[]int{1}, false, 9, "list list fetch list"},
		{[]int{1}, true, 10, "list list fetch list"},
		{[]int{1, 2}, true, 10, "list list"},
		{nil, false, 12, "list fetch list"},
	} {
		name := fmt.Sprintf("17000001%02d.M1P1.old", n)
		p.old.put(t, "new/"+name, letter(name))
		p.old.calls, p.old.moves, p.old.missed, p.old.torn = nil, name, c.missed, c.torn
		if got := p.copied(t); got.State != CopyDone || got.Copied != c.copied || strings.Join(p.old.calls, " ") != c.calls {
			t.Errorf("%d: %s after %v", n, brief(&got), p.old.calls)
		}
	}
	// A short one after a round is not the last either.
	p.old.put(t, "new/1700000201.M1P1.old", letter("first"))
	p.old.put(t, "new/1700000202.M1P1.old", letter("second"))
	p.old.calls, p.old.moves, p.old.missed, p.old.torn = nil, "1700000202*", []int{1, 2}, true
	if got := p.copied(t); got.Copied != 14 || strings.Join(p.old.calls, " ") != "list fetch list list fetch list" {
		t.Error(brief(&got), p.old.calls)
	}
}

// An rsync into the old mailbox, or a backup put back over it, can leave two
// files of one name. With the same bytes they are one message, which is here
// once and counts as copied; with other bytes they are two.
func TestMailCopyOneNameTwice(t *testing.T) {
	p := copyFixture(t)
	p.old.put(t, "cur/1700000001.M1P1.old:2,RS", letter("one"))
	p.old.put(t, "new/1700000002.M1P1.old", letter("two"))
	for n := range 2 {
		if got := p.copied(t); brief(&got) != "done found 9 copied 9 not 0" || len(p.imap.has()) != 7 {
			t.Errorf("copy %d: %s, %q", n, brief(&got), p.imap.has())
		}
	}
	p.old.put(t, "new/1700000002.M1P1.old", letter("two, or another"))
	if got := p.copied(t); brief(&got) != "done found 9 copied 9 not 0" || len(p.imap.has()) != 8 {
		t.Errorf("another message: %s, %q", brief(&got), p.imap.has())
	}
	r, err := p.routes().MailCopyReport(context.Background(), p.a.ID, "info")
	if err != nil || r.Unfetched != 0 || len(r.NotCopied) != 0 {
		t.Errorf("%+v %v", r, err)
	}
}

// Stop does not wait for a mail server that does not answer: the copy ends
// while StopMailCopy still waits for it, on a busy machine too. What arrives
// after that is found by the next copy, and taught the spam filter nothing.
func TestMailCopyStopEndsIt(t *testing.T) {
	p := copyFixture(t)
	silent, asked := make(chan struct{}), time.Now()
	p.imap.append = func(_ int, folder string, batch []oldLetter) (int, string) {
		if folder == "Junk Mail" {
			asked = time.Now()
			go p.routes().StopMailCopy(context.Background(), p.a.ID, "test operator")
			<-silent
			return len(batch), "cut"
		}
		return len(batch), ""
	}
	got := p.copied(t)
	if took := time.Since(asked); got.Problem != CopyAsked || got.Copied == 7 || took < mailCopyGrace || took > mailCopyStopTimeout {
		t.Error(brief(&got), took)
	}
	close(silent)
	stored := func() int {
		p.mail.mu.Lock()
		defer p.mail.mu.Unlock()
		return len(p.mail.named("info").samples)
	}
	for range 100 {
		if stored() == 5 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.imap.append = nil
	if got = p.copied(t); brief(&got) != "done found 7 copied 7 not 0" || !slices.Equal(p.imap.has(), oldLetters) || p.samples() != "s1 s2 s3 s4" {
		t.Error(brief(&got), p.imap.has(), p.samples())
	}
}

// A mailbox that gets new mail all the time pauses.
func TestMailCopyDoesNotGoOnForEver(t *testing.T) {
	p := copyFixture(t)
	n := 0
	p.old.fetched = func() error {
		n++
		p.old.put(t, fmt.Sprintf("new/17000001%02d.M1P1.old", n), letter(fmt.Sprint("new ", n)))
		return nil
	}
	if got := p.copied(t); brief(&got) != "paused found 11 copied 11 not 0" || n != maxCopyPasses {
		t.Error(brief(&got), n)
	}
	p.old.fetched = nil
	if got := p.copied(t); brief(&got) != "done found 12 copied 12 not 0" {
		t.Error(brief(&got))
	}
}

// Cut off before any of its writes, or while a batch is in the air, a copy
// says how far it is, and the next one finishes it: every message is here
// once, and what the old mail taught the spam filter is gone.
func TestMailCopyCutOffAnywhere(t *testing.T) {
	dead := errors.New("the broker is gone")
	check := func(t *testing.T, label string, p *copyPeer) {
		t.Helper()
		p.imap.append = nil
		// A broker that is killed leaves its stage.
		if err := errors.Join(os.MkdirAll(p.folder("stage"), 0o755), os.WriteFile(p.folder("stage/list"), []byte("left"), 0o644)); err != nil {
			t.Fatal(err)
		}
		p.restart()
		if err := p.s.mailCopiesAtStart(context.Background()); err != nil {
			t.Fatal(label, err)
		}
		if _, err := os.Stat(p.folder("stage")); !errors.Is(err, os.ErrNotExist) || p.run.stops != 1 {
			t.Error(label, ": the stage is still there, or the program was not stopped")
		}
		kept, _ := os.ReadFile(p.folder("copied"))
		n := len(kept) / keptRecord
		if c := p.now(t); c != nil && (c.State != CopyStopped || c.Problem != CopyInterrupted || c.Copied > 7 || c.Found == 7 && c.Copied != n) {
			t.Errorf("%s: %s, and %d are in the kept list", label, brief(c), n)
		} else if c == nil && n > 0 {
			t.Errorf("%s: %d messages nobody counts", label, n)
		}
		if got := p.copied(t); brief(&got) != "done found 7 copied 7 not 0" || got.Added != 7 {
			t.Errorf("%s: %s, %d of them added", label, brief(&got), got.Added)
		}
		if got := p.imap.has(); !slices.Equal(got, oldLetters) {
			t.Errorf("%s: %q", label, got)
		}
		if p.samples() != "s1 s2 s3 s4" {
			t.Errorf("%s: the spam filter has %s", label, p.samples())
		}
	}
	steps := map[string]bool{}
	for cut := 1; ; cut++ {
		p := copyFixture(t)
		count, at := 0, ""
		p.s.copies.step = func(name string) error {
			if count++; count < cut {
				return nil
			}
			if count == cut {
				at = name
			}
			return dead
		}
		p.copy()
		if count < cut {
			if cut < 20 {
				t.Fatal("cut off nowhere: ", cut)
			}
			break
		}
		steps[at] = true
		check(t, fmt.Sprintf("cut %d before %q", cut, at), p)
	}
	if want := []string{"keep", "remove copied", "remove copy", "remove intent", "remove samples", "save copy", "save intent", "save samples", "settle"}; !slices.Equal(slices.Sorted(maps.Keys(steps)), want) {
		t.Errorf("%q", slices.Sorted(maps.Keys(steps)))
	}
	// To see that a batch did not arrive takes the program ten seconds.
	for _, one := range []struct {
		nth    int
		stored string
	}{{1, "all"}, {1, "some"}, {2, "all"}, {2, "none"}} {
		p := copyFixture(t)
		p.imap.append = func(n int, _ string, batch []oldLetter) (int, string) {
			if n < one.nth {
				return len(batch), ""
			}
			p.s.copies.running().cancel(dead)
			return map[string]int{"all": len(batch), "some": len(batch) / 2}[one.stored], "cut"
		}
		p.s.copies.step = func(string) error {
			return context.Cause(p.s.copies.running().ctx)
		}
		p.copy()
		check(t, fmt.Sprintf("batch %d, %s of it stored", one.nth, one.stored), p)
	}
}

// The making of a mailbox stopped before it had a copy key, and a person gave
// it a password instead of bringing it again. Its old mail comes all the same.
func TestMailCopyAfterAPersonFinishedTheMailbox(t *testing.T) {
	for _, down := range []bool{false, true} {
		p := copyFixture(t)
		p.edit(t, func(r *mailMoveRecord) {
			r.Mailboxes[0].State, r.Mailboxes[0].Problem = MovedNeedsPassword, MovedInterrupted
		})
		p.mail.named("info").appPasswords = nil
		if err := os.RemoveAll(filepath.Dir(p.keyFile("info"))); err != nil {
			t.Fatal(err)
		}
		p.mail.hook = func(method string, _ map[string]any) (string, any, bool) {
			return "error", map[string]any{"type": "serverFail"}, down && strings.HasPrefix(method, "x:AppPassword/")
		}
		const theirs = "A-password-somebody-chose-1"
		if _, err := p.s.setMailboxPassword(context.Background(), p.a.ID, MailboxPasswordInput{p.a.Revision, "info", theirs}, "test operator"); err != nil || p.moved(t) != "info ready new" || !p.opens("info", theirs) {
			t.Fatal(down, err, p.moved(t))
		}
		want := map[bool]string{false: "done found 7 copied 7 not 0", true: "stopped no_key found 0 copied 0 not 0"}[down]
		if got := p.copied(t); brief(&got) != want {
			t.Error(down, brief(&got))
		}
		// The password is in no file and no log.
		if raw, _ := os.ReadFile(p.keyFile("info")); strings.Contains(string(raw), theirs) || strings.Contains(p.log.String(), theirs) || down != strings.Contains(p.log.String(), "make the key for the old mail") {
			t.Error(down, p.log)
		}
	}
	// One that cannot be kept does not stay at the mail server either.
	p := copyFixture(t)
	p.edit(t, func(r *mailMoveRecord) {
		r.Mailboxes[0].State, r.Mailboxes[0].Problem = MovedNeedsPassword, MovedInterrupted
	})
	p.s.moveFiles = fullDisk{p.s.moveFiles, "info"}
	if _, err := p.s.setMailboxPassword(context.Background(), p.a.ID, MailboxPasswordInput{p.a.Revision, "info", "A-password-somebody-chose-1"}, "test operator"); err != nil || p.moved(t) != "info ready new" || len(p.mail.named("info").appPasswords) != 0 {
		t.Error(err, p.moved(t), len(p.mail.named("info").appPasswords), "keys")
	}
}

// Every reason the program can give has a Problem that the page knows. The
// reasons are read from the program's own source, so that a new one cannot
// become "failed" without someone deciding that.
func TestMailCopyStopsAreAllKnown(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "../mailcopy/protocol.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	constants, reasons := map[string]string{}, []string{}
	ast.Inspect(file, func(n ast.Node) bool {
		v, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, name := range v.Names {
			if i >= len(v.Values) {
				break
			}
			switch value := v.Values[i].(type) {
			case *ast.BasicLit:
				constants[name.Name], _ = strconv.Unquote(value.Value)
			case *ast.CallExpr:
				if name.Name == "stopReasons" {
					for _, arg := range value.Args {
						reasons = append(reasons, arg.(*ast.Ident).Name)
					}
				}
			}
		}
		return true
	})
	if len(reasons) < 14 || len(reasons) != len(copyStops) {
		t.Errorf("%d reasons, %d are known", len(reasons), len(copyStops))
	}
	p := copyFixture(t)
	for _, name := range reasons {
		problem, ok := copyStops[constants[name]]
		if !ok || !slices.Contains(copyProblems, problem) {
			t.Errorf("%s (%q) has no problem: %q", name, constants[name], problem)
			continue
		}
		stop := &mailcopy.Stop{Reason: constants[name], Detail: "NO [LIMIT]"}
		p.run.at = func(int, string) error {
			if stop.Reason == mailcopy.Asked {
				p.s.copies.ask(p.a.ID)
			}
			return stop
		}
		if got := p.copied(t); got.State != CopyStopped || got.Problem != problem {
			t.Errorf("%s: %s", name, brief(&got))
		}
		if failed := strings.Contains(p.log.String(), "the mail copy stopped: "+stop.Reason+" (NO [LIMIT])"); failed != (problem == CopyFailed) {
			t.Errorf("%s: in the log: %v", name, failed)
		}
	}
}

// What else can stop a copy has a code of its own, and asking again goes on
// from there.
func TestMailCopyProblems(t *testing.T) {
	refused := &MigrationError{Step: "unreachable"}
	odd := errors.New("an odd one")
	for _, one := range []struct {
		name, want, log string
		change          func(p *copyPeer)
	}{
		{"no answer to the list", "stopped old_server found 0 copied 0 not 0", "", func(p *copyPeer) { p.old.list = func() error { return refused } }},
		{"the list takes too long", "stopped old_server found 0 copied 0 not 0", "", func(p *copyPeer) { p.old.list = func() error { return errMailTime } }},
		{"the list is too long", "stopped too_many found 0 copied 0 not 0", "", func(p *copyPeer) { p.old.list = func() error { return errMailTooLong } }},
		{"the disk is full", "stopped disk_full found 0 copied 0 not 0", "", func(p *copyPeer) { p.old.list = func() error { return errMailRoom } }},
		{"nothing is fetched", "stopped old_server found 7 copied 0 not 0", "", func(p *copyPeer) { p.old.fetched = func() error { return refused } }},
		{"no room for the round", "stopped disk_full found 7 copied 0 not 0", "", func(p *copyPeer) { p.old.fetched = func() error { return fmt.Errorf("after: %w", errMailRoom) } }},
		{"files that grow", "stopped failed found 7 copied 0 not 0", "the old server sent more than it had listed", func(p *copyPeer) { p.old.fetched = func() error { return fmt.Errorf("after: %w", errMailMore) } }},
		{"the connection breaks after some", "stopped old_server found 7 copied 7 not 0", "", func(p *copyPeer) { p.old.fetched = func() error { return fmt.Errorf("after: %w", refused) } }},
		{"the migration is closed", "stopped connection_ended found 0 copied 0 not 0", "", func(p *copyPeer) {
			p.old.list = func() error { p.closeMigration(); return refused }
		}},
		{"its folder is gone", "stopped connection_ended found 0 copied 0 not 0", "", func(p *copyPeer) {
			p.old.list = func() error { p.closeMigration(); return ErrUnavailable }
		}},
		{"rsync is missing", "stopped failed found 0 copied 0 not 0", "unavailable", func(p *copyPeer) { p.old.list = func() error { return ErrUnavailable } }},
		{"no such domain there", "stopped old_mailbox found 0 copied 0 not 0", "", func(p *copyPeer) {
			p.movePeer.old.answers[oldOwner] = `{"metadata":{"result":0,"reason":"The domain is not on this server."},"data":{}}`
		}},
		{"no such mailbox there", "stopped old_mailbox found 0 copied 0 not 0", "", func(p *copyPeer) { p.movePeer.old.answers[oldForms] = oldAt + "sales/cur\x00" }},
		{"mdbox", "stopped mdbox found 0 copied 0 not 0", "", func(p *copyPeer) { p.movePeer.old.answers[oldForms] = oldAt + "info/storage\x00" }},
		{"both forms", "stopped both_forms found 0 copied 0 not 0", "", func(p *copyPeer) {
			p.movePeer.old.answers[oldForms] = oldAt + "info/cur\x00" + oldAt + "info/storage\x00"
		}},
		{"no sign-in there", "stopped old_server found 0 copied 0 not 0", "", func(p *copyPeer) { p.movePeer.old.removed = true }},
		{"no key", "stopped no_key found 7 copied 0 not 0", "", func(p *copyPeer) { os.Remove(p.folder("key")) }},
		{"an ended key", "stopped no_key found 7 copied 0 not 0", "", func(p *copyPeer) { p.mail.named("info").appPasswords = nil }},
		{"no certificate", "stopped certificate found 7 copied 0 not 0", "", func(p *copyPeer) { p.s.mailTLS.system.(*fakeMailTLS).file = nil }},
		{"another certificate", "stopped certificate found 7 copied 0 not 0", "", func(p *copyPeer) {
			_, chain, _ := issue(t, nil, &x509.Certificate{DNSNames: []string{"mail.host.test"}})
			p.s.mailTLS.system.(*fakeMailTLS).file = chain
		}},
		{"a full mailbox", "stopped mailbox_full found 7 copied 0 not 0", "", func(p *copyPeer) {
			p.imap.append = func(int, string, []oldLetter) (int, string) { return 0, "NO [OVERQUOTA] full" }
		}},
		{"a program that cannot be ended", "stopped failed found 0 copied 0 not 0", "could not be stopped", func(p *copyPeer) { p.run.stop = errCopyRuns }},
		{"a program that says nothing", "stopped failed found 0 copied 0 not 0", "ended before its work was done", func(p *copyPeer) { p.run.at = func(int, string) error { return mailcopy.ErrEnded } }},
		{"an error nobody thought of", "stopped failed found 0 copied 0 not 0", "an odd one", func(p *copyPeer) { p.run.at = func(int, string) error { return odd } }},
		{"the disk does not take the books", "stopped unsaved found 0 copied 0 not 0", "input/output error", func(p *copyPeer) { p.s.copies.step = func(string) error { return unix.EIO } }},
		{"nor the kept list", "stopped disk_full found 7 copied 0 not 0", "", func(p *copyPeer) {
			p.s.copies.step = func(name string) error { return map[bool]error{true: unix.ENOSPC}[name == "keep"] }
		}},
		{"the mail server is gone", "stopped mail_server found 7 copied 0 not 0", "", func(p *copyPeer) {
			p.old.fetched = func() error { p.mail.down = true; return nil }
		}},
		{"it does not say what it learned", "stopped mail_server found 7 copied 3 not 0", "", func(p *copyPeer) {
			p.mail.hook = func(method string, _ map[string]any) (string, any, bool) {
				return "error", map[string]any{"type": "serverFail"}, method == "x:SpamTrainingSample/query"
			}
		}},
	} {
		p := copyFixture(t)
		one.change(p)
		if got := p.copied(t); brief(&got) != one.want {
			t.Errorf("%s: %s", one.name, brief(&got))
		}
		p.mail.down = false
		if got := p.now(t); brief(got) != one.want {
			t.Errorf("%s: then %s", one.name, brief(got))
		}
		if log := p.log.String(); (one.log == "") != (log == "") || !strings.Contains(log, one.log) || strings.Contains(log, "fixture.test") || strings.Contains(log, "app_") {
			t.Errorf("%s: the log says %q", one.name, log)
		}
		if _, err := os.Stat(p.folder("stage")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: the stage stays", one.name)
		}
	}
}

// closeMigration is what ending the migration, or its 24 hours, does.
func (p *copyPeer) closeMigration() {
	p.s.db.Update(func(tx *bolt.Tx) error { return tx.DeleteBucket(migrateBucket) })
}

// Refused before anything is begun.
func TestMailCopyRefused(t *testing.T) {
	p := copyFixture(t)
	ctx := context.Background()
	ask := func(change func(in *MailCopyInput)) error {
		in := MailCopyInput{p.migration, p.a.Revision, "info"}
		change(&in)
		_, err := p.s.copyMail(ctx, p.a.ID, in, "test operator")
		return err
	}
	for _, one := range []struct {
		name string
		want error
		in   func(in *MailCopyInput)
	}{
		{"an older revision", ErrConflict, func(in *MailCopyInput) { in.ExpectedRevision++ }},
		{"a mailbox that no move made", ErrMailCopyNotReady, func(in *MailCopyInput) { in.Name = "sales" }},
		{"another migration", ErrMailMoveEnded, func(in *MailCopyInput) { in.Migration = strings.Repeat("0", 32) }},
		{"a name that leads out", ErrInvalid, func(in *MailCopyInput) { in.Name = "../info" }},
	} {
		if err := ask(one.in); !errors.Is(err, one.want) {
			t.Errorf("%s: %v", one.name, err)
		}
	}
	// A server without cPanel keeps its mail elsewhere.
	server := p.connectVia(t, ViaServer)
	if err := ask(func(in *MailCopyInput) { in.Migration = server }); !errors.Is(err, ErrInvalid) {
		t.Error("a server without cPanel: ", err)
	}
	p.edit(t, func(r *mailMoveRecord) {
		r.Mailboxes[0].State, r.Mailboxes[0].Problem = MovedNeedsPassword, MovedInterrupted
	})
	if err := ask(func(*MailCopyInput) {}); !errors.Is(err, ErrMailCopyNotReady) {
		t.Error("an unfinished mailbox: ", err)
	}
	if _, err := p.s.mailCopyReport(ctx, p.a.ID, "sales"); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
	if len(p.old.calls) != 0 || p.run.runs != 0 {
		t.Error("something was begun")
	}
	if _, err := os.Stat(p.folder("copy")); !errors.Is(err, os.ErrNotExist) {
		t.Error(err)
	}
	// It is deleted while the copy is looked at, before anything is begun.
	gone := copyFixture(t)
	woken := false
	gone.s.emailWake = func() { woken = true }
	gone.mail.hook = func(string, map[string]any) (string, any, bool) {
		gone.mail.hook = nil
		done := make(chan struct{})
		go func() { gone.s.mailMoveForget(gone.a.ID, "fixture.test", "info"); close(done) }()
		time.Sleep(100 * time.Millisecond)
		t.Cleanup(func() { <-done })
		return "", nil, false
	}
	if _, err := gone.copy(); !errors.Is(err, ErrMailCopyNotReady) || gone.run.runs != 0 || len(gone.old.calls) != 0 || gone.s.mailCopyRuns() || woken {
		t.Error("deleted just then: ", err, gone.old.calls)
	}
	p.s.copies.runner = nil
	if _, err := p.copy(); !errors.Is(err, ErrUnavailable) {
		t.Error(err)
	}
	if got := brief(p.now(t)); got != "none" {
		t.Error(got)
	}
}

// What ends a copy from outside, in the middle of a round: the program is
// gone before the change is answered, not one message is added after it, and
// the copy says what ended it.
func TestMailCopyEndsWithItsMailbox(t *testing.T) {
	ctx := context.Background()
	for _, one := range []struct {
		name, want string
		here       bool // the mailbox is still there afterwards
		do         func(p *copyPeer) error
	}{
		{"stop", "stopped asked", true, func(p *copyPeer) error {
			m, err := p.routes().StopMailCopy(ctx, p.a.ID, "test operator")
			if err == nil && (m.Mailboxes[0].Copy == nil || m.Mailboxes[0].Copy.State != CopyStopped) {
				err = fmt.Errorf("answered %v", m.Mailboxes[0].Copy)
			}
			return err
		}},
		{"suspend", "stopped email_off", true, func(p *copyPeer) error {
			_, err := p.s.setState(ctx, p.a.ID, StateInput{"suspended", p.a.Revision, "Synthetic"}, "test operator")
			return err
		}},
		{"delete the mailbox", "stopped mailbox_gone", false, func(p *copyPeer) error {
			v, err := p.s.email(ctx, p.a.ID)
			if err == nil {
				_, err = p.s.deleteMailbox(ctx, p.a.ID, DeleteMailboxInput{ExpectedRevision: p.a.Revision, ExpectedVersion: v.Version, Name: "info"}, "test operator")
			}
			return err
		}},
		{"turn email off", "stopped email_off", false, func(p *copyPeer) error {
			_, err := p.s.disableEmail(ctx, p.a.ID, DisableEmailInput{ExpectedRevision: p.a.Revision, Domain: "fixture.test"}, "test operator")
			return err
		}},
		{"delete the account", "stopped email_off", false, func(p *copyPeer) error {
			// Its email went without this broker, or it could not be deleted.
			p.mail.mu.Lock()
			p.mail.accounts, p.mail.keys = nil, nil
			delete(p.mail.domains, p.mail.domainID("fixture.test"))
			p.mail.mu.Unlock()
			_, err := p.s.delete(ctx, p.a.ID, DeleteInput{ExpectedRevision: p.a.Revision, Reason: "Synthetic"}, "test operator")
			return err
		}},
		{"stop the broker", "stopped interrupted", true, func(p *copyPeer) error {
			p.s.copies.end("", "", CopyInterrupted)
			return nil
		}},
	} {
		for _, step := range []string{"list", "fetch", "add"} {
			p := copyFixture(t)
			changed, answered := make(chan error, 1), time.Duration(0)
			change := func() {
				began := time.Now()
				err := one.do(p)
				answered = time.Since(began)
				if p.run.live != 0 || p.s.mailCopyRuns() {
					err = errors.Join(err, errors.New("the copy still runs"))
				}
				changed <- err
			}
			// The step goes on once the change has told the copy to end, however
			// long a busy machine takes for that.
			slow := func() error {
				live := p.s.copies.running()
				go change()
				select {
				case <-live.asked:
				case <-live.ctx.Done():
				case <-time.After(20 * time.Second):
				}
				return nil
			}
			switch step {
			case "list":
				p.old.list = slow
			case "fetch":
				p.old.fetched = slow
			case "add":
				p.imap.append = func(n int, _ string, batch []oldLetter) (int, string) {
					if n == 2 {
						slow()
					}
					return len(batch), ""
				}
			}
			m, err := p.copy()
			label := one.name + " while it does " + step
			// A copy that fails before its step never starts the change.
			select {
			case e := <-changed:
				if e != nil || answered > 5*time.Second {
					t.Errorf("%s: %v after %v", label, e, answered)
				}
			case <-time.After(30 * time.Second):
				t.Fatalf("%s: no answer from the change after 30s; the copy gave %+v, %v", label, m, err)
			}
			if err != nil || !m.valid() || len(m.Mailboxes) != 1 || !strings.HasPrefix(brief(m.Mailboxes[0].Copy), one.want+" ") {
				t.Errorf("%s: %+v %v", label, m, err)
			}
			if n := len(p.imap.has()); n > 5 || step != "add" && n > 0 {
				t.Errorf("%s: %d messages", label, n)
			}
			if step == "fetch" && p.run.runs != 1 {
				t.Errorf("%s: the program was started again", label)
			}
			if _, err := os.Stat(p.folder("")); (err == nil) != one.here {
				t.Errorf("%s: its folder: %v", label, err)
			}
			if one.here && one.name != "suspend" {
				p.old.list, p.old.fetched, p.imap.append = nil, nil, nil
				if got := p.copied(t); brief(&got) != "done found 7 copied 7 not 0" || !slices.Equal(p.imap.has(), oldLetters) {
					t.Errorf("%s: then %s", label, brief(&got))
				}
			}
		}
	}
}

// One copy runs at a time on the whole server, a second is refused at once,
// and nobody's Stop but the account's own ends it.
func TestMailCopyOneAtATime(t *testing.T) {
	p := copyFixture(t)
	c := p.routes()
	p.old.list = func() error {
		began := time.Now()
		if _, err := c.CopyMail(context.Background(), p.a.ID, MailCopyInput{p.migration, p.a.Revision, "info"}, "test operator"); !errors.Is(err, ErrMailCopyBusy) || time.Since(began) > time.Second/2 {
			t.Errorf("a second copy: %v after %v", err, time.Since(began))
		}
		if p.s.copies.ask(strings.Repeat("0", 32)) != nil {
			t.Error("another account's copy is ended")
		}
		p.s.copies.end(strings.Repeat("0", 32), "", CopyEmailOff)
		p.s.copies.end(p.a.ID, "sales", CopyMailboxGone)
		return nil
	}
	if got := p.copied(t); brief(&got) != "done found 7 copied 7 not 0" {
		t.Error(brief(&got))
	}
	if m, err := c.StopMailCopy(context.Background(), p.a.ID, "test operator"); err != nil || brief(m.Mailboxes[0].Copy) != "done found 7 copied 7 not 0" {
		t.Error("a Stop without a copy: ", m, err)
	}
}

// Through the broker's own handler a copy has its own time, not the 45
// seconds of a request, also when the panel hangs up; and while the mail
// server does not answer, a GET still does.
func TestMailCopyHasATimeOfItsOwn(t *testing.T) {
	p := copyFixture(t)
	h := handler(p.s)
	gone, hangUp := context.WithCancel(context.Background())
	p.old.list = func() error {
		hangUp()
		if p.old.left < MailCopyTime || p.old.left > mailCopyTimeout {
			t.Errorf("%v left", p.old.left)
		}
		return nil
	}
	p.imap.append = func(n int, _ string, batch []oldLetter) (int, string) {
		if n == 1 {
			p.s.emailReads = make(chan struct{}) // no read of the mail server gets its turn
			began := time.Now()
			if got := brief(p.now(t)); got != "running found 7 copied 0 not 0" || time.Since(began) > time.Second {
				t.Errorf("%s after %v", got, time.Since(began))
			}
			p.s.emailReads = make(chan struct{}, maxEmailReads)
		}
		return len(batch), ""
	}
	r := httptest.NewRequestWithContext(gone, "POST", "/v1/accounts/"+p.a.ID+"/mail-move/copy",
		strings.NewReader(fmt.Sprintf(`{"input":{"migration":%q,"expected_revision":%d,"name":"info"},"actor":"test operator"}`, p.migration, p.a.Revision)))
	r.Host = "unix"
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if got := brief(p.now(t)); w.Code != 200 || got != "done found 7 copied 7 not 0" {
		t.Error(w.Code, w.Body, got)
	}
	for _, limit := range p.run.limits {
		if limit > mailCopyTimeout-time.Minute {
			t.Error("a run may take ", limit)
		}
	}
}

// When its time is over a copy pauses between two batches, and the next
// request goes on. One that is nearly over begins no round.
func TestMailCopyPauses(t *testing.T) {
	p := copyFixture(t)
	p.s.copies.time = 1500 * time.Millisecond
	p.imap.append = func(n int, _ string, batch []oldLetter) (int, string) {
		if n == 2 {
			time.Sleep(time.Until(time.Now().Add(1600 * time.Millisecond)))
		}
		return len(batch), ""
	}
	if got := p.copied(t); brief(&got) != "paused found 7 copied 4 not 0" {
		t.Error(brief(&got))
	}
	p.imap.append = nil
	p.old.list = func() error { time.Sleep(1300 * time.Millisecond); return nil }
	before := len(p.old.calls)
	if got := p.copied(t); brief(&got) != "paused found 7 copied 4 not 0" || len(p.old.calls) != before+1 {
		t.Error(brief(&got), p.old.calls[before:])
	}
	// What a slow old server managed to send in the time is kept.
	p.old.list, p.old.fetched = nil, func() error { return fmt.Errorf("after: %w", errMailTime) }
	if got := p.copied(t); brief(&got) != "paused found 7 copied 7 not 0" {
		t.Error(brief(&got))
	}
	p.old.fetched = nil
	if got := p.copied(t); brief(&got) != "done found 7 copied 7 not 0" || !slices.Equal(p.imap.has(), oldLetters) {
		t.Error(brief(&got))
	}
	// An old server that had little time left is not at fault.
	p = copyFixture(t)
	p.s.copies.time = 4400 * time.Millisecond
	p.old.list = func() error { time.Sleep(3 * time.Second); return nil }
	p.old.fetched = func() error { return errMailTime }
	if got := p.copied(t); brief(&got) != "paused found 7 copied 0 not 0" {
		t.Error(brief(&got))
	}
}

// Another mailbox of the same name is another person's: what was copied into
// the first does not count for it. Books that are gone take the kept list
// with them.
func TestMailCopyIsForOneMailbox(t *testing.T) {
	for _, gone := range []bool{false, true} {
		p := copyFixture(t)
		p.copied(t)
		if gone {
			if err := os.Remove(p.folder("copy")); err != nil {
				t.Fatal(err)
			}
		} else {
			p.mail.named("info").id = "z9"
			p.edit(t, func(r *mailMoveRecord) { r.Mailboxes[0].MailID = "z9" })
		}
		if got := brief(p.now(t)); got != "none" {
			t.Error(gone, got)
		}
		for _, f := range p.imap.folders {
			f.mail = nil
		}
		if got := p.copied(t); brief(&got) != "done found 7 copied 7 not 0" || !slices.Equal(p.imap.has(), oldLetters) {
			t.Error(gone, brief(&got))
		}
	}
	// It changes in the middle: the round that was fetched is not added.
	p := copyFixture(t)
	p.old.fetched = func() error { p.mail.named("info").id = "z9"; return nil }
	m, err := p.copy()
	if err != nil || brief(m.Mailboxes[0].Copy) != "stopped mailbox_gone found 7 copied 0 not 0" || len(p.imap.has()) != 0 {
		t.Error(m, err)
	}
	// It is made anew while a batch is in the air: that is the reason, and
	// not that its key no longer signs in.
	p = copyFixture(t)
	p.imap.append = func(int, string, []oldLetter) (int, string) {
		p.mail.mu.Lock()
		defer p.mail.mu.Unlock()
		p.mail.named("info").id, p.mail.named("info").appPasswords = "z9", nil
		return 0, "cut"
	}
	if m, err = p.copy(); err != nil || brief(m.Mailboxes[0].Copy) != "stopped mailbox_gone found 7 copied 0 not 0" {
		t.Error(brief(m.Mailboxes[0].Copy), err)
	}
	// It changes with the last batch: that is not a copy that is done.
	p = copyFixture(t)
	p.imap.append = func(n int, _ string, batch []oldLetter) (int, string) {
		if n == 5 {
			p.mail.mu.Lock()
			p.mail.named("info").id = "z9"
			p.mail.mu.Unlock()
		}
		return len(batch), ""
	}
	if m, err = p.copy(); err != nil || brief(m.Mailboxes[0].Copy) != "stopped mailbox_gone found 7 copied 7 not 0" {
		t.Error(brief(m.Mailboxes[0].Copy), err)
	}
	// The copy of the mailbox that had the name is not this one's.
	p = copyFixture(t)
	now := ""
	p.old.fetched = func() error {
		p.mail.named("info").id = "z9"
		p.edit(t, func(r *mailMoveRecord) { r.Mailboxes[0].MailID = "z9" })
		now = brief(p.now(t))
		return nil
	}
	if _, err = p.copy(); now != "none" {
		t.Error(now, err)
	}
}

// When mail from elsewhere arrives together with a batch that has no answer,
// nobody can say which of it is here. It is sent again, and said so, also
// after the broker was killed before that request was over.
func TestMailCopyDoubled(t *testing.T) {
	for _, killed := range []bool{false, true} {
		p := copyFixture(t)
		p.imap.append = func(n int, folder string, batch []oldLetter) (int, string) {
			if n != 1 {
				return len(batch), ""
			}
			f := p.imap.folders[folder]
			f.mail, f.next = append(f.mail, oldLetter{body: letter("from elsewhere")}), f.next+1
			return len(batch), "cut"
		}
		if killed {
			// The batch is sent again, and before the next one the broker goes.
			intents := 0
			p.s.copies.step = func(name string) error {
				if name == "save intent" {
					intents++
				}
				if intents > 2 {
					return errors.New("the broker is gone")
				}
				return nil
			}
			if _, _ = p.copy(); intents < 3 {
				t.Fatal("it was not cut off: ", intents)
			}
			p.restart()
			if err := p.s.mailCopiesAtStart(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		got := p.copied(t)
		if here := len(p.imap.has()); got.State != CopyDone || got.Copied != 7 || got.Doubled == 0 || here != 8+got.Doubled {
			t.Error(killed, brief(&got), here)
		}
	}
}

// What the old mail in Junk taught the spam filter of all websites goes,
// also when the copy could not see to it itself, and only that.
func TestMailCopyUnlearns(t *testing.T) {
	// The server does not say that this is its folder for spam.
	role := copyRole["Junk Mail"]
	delete(copyRole, "Junk Mail")
	unsaid := copyFixture(t)
	unsaid.old.put(t, ".Junk Mail/cur/1700000008.M1P1.old:2,S", letter("eight"))
	unsaid.copied(t)
	copyRole["Junk Mail"] = role
	if unsaid.samples() != "s1 s2 s3 s4" || !slices.Contains(unsaid.imap.has(), "Junk Mail|\\Seen|"+letter("eight")) {
		t.Error(unsaid.samples(), unsaid.imap.has())
	}
	p := copyFixture(t)
	many := []string{"s1"}
	for n := range 1203 {
		p.old.put(t, fmt.Sprintf(".Junk/cur/17001%05d.M1P1.old:2,S", n), letter("spam "+strconv.Itoa(n)))
	}
	p.mail.named("info").samples = slices.Clone(many)
	other := p.mail.add(fakeMailObject{name: "other", kind: "User", domain: p.mail.named("info").domain, samples: []string{"o1"}})
	refuse := true
	p.mail.hook = func(method string, _ map[string]any) (string, any, bool) {
		return "error", map[string]any{"type": "serverFail"}, refuse && method == "x:SpamTrainingSample/set"
	}
	if got := p.copied(t); brief(&got) != "stopped mail_server found 1210 copied 1210 not 0" {
		t.Fatal(brief(&got))
	}
	follower := newEmailFollower()
	if follower.follow(context.Background(), p.s) || len(p.mail.named("info").samples) != 1205 {
		t.Error("the follower is content")
	}
	refuse = false
	// While a copy runs it waits, and is woken after it.
	l := p.s.copies.begin(context.Background(), p.a.ID, "sales")
	if !follower.follow(context.Background(), p.s) || len(p.mail.named("info").samples) != 1205 || !p.s.copies.finish(l) {
		t.Error("it does not wait for the copy")
	}
	if !follower.follow(context.Background(), p.s) || p.samples() != "s1" || strings.Join(other.samples, "") != "o1" {
		t.Error(p.samples(), other.samples)
	}
	if left, _ := os.Stat(p.folder("samples")); left != nil || p.s.mailCopyRuns() {
		t.Error("not tidied up")
	}
	if got := p.copied(t); brief(&got) != "done found 1210 copied 1210 not 0" {
		t.Error(brief(&got))
	}
}

// A listing made to harm: too many names, and names that lead out of the
// mailbox. The broker asks for no name but those the program let through.
func TestMailCopyHostileList(t *testing.T) {
	p := copyFixture(t)
	line := func(name string) string {
		return fmt.Sprintf("-rw-r--r-- %14d 2020/09/13 12:26:40 %s\n", 9, name)
	}
	p.old.listing = func(w io.Writer) {
		b := bufio.NewWriter(w)
		for n := range mailcopy.MaxMessages + 1 {
			fmt.Fprint(b, line(fmt.Sprintf("cur/%d.x:2,S", n)))
		}
		b.Flush()
	}
	if got := p.copied(t); brief(&got) != "stopped too_many found 0 copied 0 not 0" || slices.Contains(p.old.calls, "fetch") {
		t.Error(brief(&got))
	}
	p.old.listing = func(w io.Writer) {
		for _, name := range []string{"../../etc/shadow", "/etc/shadow", "cur/../../../etc/shadow", "cur/./x:2,", "../cur/1:2,", "..", "cur/..", ".Sent/../cur/1:2,", "cur//1:2,", ".../cur/2:2,"} {
			fmt.Fprint(w, line(name))
		}
	}
	p.run.at = func(_ int, stage string) error {
		round, _ := os.ReadFile(filepath.Join(stage, "round"))
		for _, name := range strings.Split(strings.TrimSuffix(string(round), "\x00"), "\x00") {
			if strings.HasPrefix(name, "/") || slices.Contains(strings.Split(name, "/"), "..") {
				t.Errorf("rsync is asked for %q", name)
			}
		}
		return nil
	}
	got := p.copied(t)
	if got.Copied != 0 || got.State != CopyDone && got.State != CopyStopped || len(p.imap.has()) != 0 {
		t.Error(brief(&got), p.imap.has())
	}
	t.Log(brief(&got), p.log)
}
