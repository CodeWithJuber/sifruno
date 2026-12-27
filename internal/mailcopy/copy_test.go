package mailcopy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// oldBox is a mailbox on the old server: a Maildir as cPanel keeps it.
type oldBox struct {
	*testing.T
	dir   string
	clock int64
}

func newOldBox(t *testing.T) *oldBox {
	return &oldBox{T: t, dir: t.TempDir(), clock: 1_700_000_000}
}

func (o *oldBox) path(name string) string { return o.dir + "/" + name }

func (o *oldBox) put(name, body string) {
	o.Helper()
	if err := os.MkdirAll(filepath.Dir(o.path(name)), 0o755); err != nil {
		o.Fatal(err)
	}
	if err := os.WriteFile(o.path(name), []byte(body), 0o644); err != nil {
		o.Fatal(err)
	}
	o.clock += 60
	o.touch(name, o.clock)
}

func (o *oldBox) touch(name string, at int64) {
	o.Helper()
	if err := os.Chtimes(o.path(name), time.Unix(at, 0), time.Unix(at, 0)); err != nil {
		o.Fatal(err)
	}
}

func (o *oldBox) move(from, to string) {
	o.Helper()
	if err := os.MkdirAll(filepath.Dir(o.path(to)), 0o755); err != nil {
		o.Fatal(err)
	}
	if err := os.Rename(o.path(from), o.path(to)); err != nil {
		o.Fatal(err)
	}
}

func (o *oldBox) remove(name string) {
	o.Helper()
	if err := os.Remove(o.path(name)); err != nil {
		o.Fatal(err)
	}
}

// listLine is a line as rsync 3.2 prints it.
func listLine(kind byte, size, at int64, name string) string {
	escape := regexp.MustCompile(`^\\#[0-9]{3}`)
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		if c := name[i]; c < ' ' || c == 0x7f || escape.MatchString(name[i:]) {
			fmt.Fprintf(&b, `\#%03o`, c)
		} else {
			b.WriteByte(c)
		}
	}
	digits := fmt.Sprint(size)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return fmt.Sprintf("%crw-r--r-- %14s %s %s\n", kind, digits, time.Unix(at, 0).UTC().Format("2006/01/02 15:04:05"), b.String())
}

func (o *oldBox) list() []byte {
	o.Helper()
	var b bytes.Buffer
	err := filepath.WalkDir(o.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(o.dir, path)
		kind := byte('-')
		switch {
		case d.IsDir():
			kind = 'd'
		case d.Type()&fs.ModeSymlink != 0:
			kind = 'l'
		case !d.Type().IsRegular():
			kind = 'p'
		}
		b.WriteString(listLine(kind, info.Size(), info.ModTime().Unix(), name))
		return nil
	})
	if err != nil {
		o.Fatal(err)
	}
	return b.Bytes()
}

// broker is the account broker as slice 2b will be: a folder for the
// program, and the records beside it.
type broker struct {
	*testing.T
	dir     string
	server  Server
	stop    bool
	kill    func(event string) bool // after which event the program loses its broker
	killIn  func()
	over    chan struct{} // closed when the program is
	log     []string
	refused []NotCopied
	earlier []string // what an earlier source could not deliver
	notes   []FolderNote
	rounds  int
	fetched func(files string) // between the fetch and the add
	words   bytes.Buffer       // all the program said
	errs    []error            // and how it ended
}

func newBroker(t *testing.T, s Server) *broker {
	b := &broker{T: t, dir: t.TempDir(), server: s}
	b.write(KeptFile, nil)
	// In every test: nothing a message holds, and not the key, comes out.
	t.Cleanup(func() {
		for _, secret := range []string{"secret-subject", "Message-ID", "Text ", `lab \"key`, `lab "key`} {
			if bytes.Contains(b.words.Bytes(), []byte(secret)) || strings.Contains(fmt.Sprint(b.refused, b.notes, b.errs), secret) {
				t.Errorf("%q came out of the program", secret)
			}
		}
	})
	return b
}

func (b *broker) write(name string, data []byte) {
	b.Helper()
	if err := os.WriteFile(b.dir+"/"+name, data, 0o600); err != nil {
		b.Fatal(err)
	}
}

func (b *broker) read(name string) []byte {
	data, err := os.ReadFile(b.dir + "/" + name)
	if err != nil {
		return nil
	}
	return data
}

var errKilled = errors.New("the test killed the program here")

func (b *broker) event(name string) error {
	b.log = append(b.log, name)
	if b.kill != nil && b.kill(name) {
		b.kill = nil
		b.killIn()
		return errKilled
	}
	return nil
}

func (b *broker) Stopped() bool { return b.stop }

func (b *broker) Announce(i Intent) error {
	if b.read("intent") != nil {
		b.Error("a second intent while one stands")
	}
	line, err := i.Encode()
	if err != nil {
		return err
	}
	if err := b.event("before intent"); err != nil {
		return err
	}
	b.write("intent", line)
	return b.event("intent")
}

func (b *broker) Keep(records []byte) error {
	kept := b.read(KeptFile)
	kept = append(kept[:WholeRecords(int64(len(kept)))], records...)
	b.write(KeptFile, kept)
	if err := b.event("kept"); err != nil {
		return err
	}
	os.Remove(b.dir + "/intent")
	return b.event("answered")
}

func (b *broker) Doubtful(int) error          { return nil }
func (b *broker) NotCopied(n NotCopied) error { b.refused = append(b.refused, n); return nil }
func (b *broker) Folder(n FolderNote) error   { b.notes = append(b.notes, n); return nil }

// program starts Run as the broker starts the real one. It is over when
// ended is closed.
func (b *broker) program() (in io.WriteCloser, out *io.PipeReader, ended chan error) {
	b.Helper()
	folder, err := os.Open(b.dir)
	if err != nil {
		b.Fatal(err)
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ended = make(chan error, 1)
	b.killIn = func() { inW.Close() }
	over := make(chan struct{})
	b.over = over
	go func() {
		defer close(over)
		defer folder.Close()
		err := run(folder, inR, outW, func(ctx context.Context, _ time.Duration) error { return ctx.Err() })
		outW.Close()
		inR.Close()
		ended <- err
	}()
	return inW, outR, ended
}

func (b *broker) wait(out *io.PipeReader, ended chan error) {
	b.Helper()
	out.Close()
	select {
	case err := <-ended:
		b.errs = append(b.errs, err)
	case <-time.After(20 * time.Second):
		b.Fatal("the program did not end with its broker")
	}
}

func (b *broker) choose(after Place) (Chosen, error) {
	b.Helper()
	in, out, ended := b.program()
	var round bytes.Buffer
	c, err := Choose(in, io.TeeReader(out, &b.words), ChooseRun{ListBytes: int64(len(b.read(ListFile))), KeptBytes: int64(len(b.read(KeptFile))), After: after, Earlier: b.earlier}, &round, b.NotCopied)
	b.wait(out, ended)
	b.write(RoundFile, round.Bytes())
	return c, err
}

// fetch is rsync: of the round, what is still there, with its time.
func (b *broker) fetch(o *oldBox) {
	b.Helper()
	files := b.dir + "/" + FilesFolder
	os.RemoveAll(files)
	for name := range strings.SplitSeq(strings.TrimSuffix(string(b.read(RoundFile)), "\x00"), "\x00") {
		info, err := os.Lstat(o.path(name))
		if name == "" || err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(o.path(name))
		if err != nil {
			b.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(files+"/"+name), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(files+"/"+name, data, 0o644); err != nil {
			b.Fatal(err)
		}
		if err := os.Chtimes(files+"/"+name, info.ModTime(), info.ModTime()); err != nil {
			b.Fatal(err)
		}
	}
	if b.fetched != nil {
		b.fetched(files)
	}
}

func (b *broker) add(messages int) (Added, error) {
	b.Helper()
	run := AddRun{Server: b.server, ListBytes: int64(len(b.read(ListFile))), KeptBytes: int64(len(b.read(KeptFile))), Messages: messages}
	if line := b.read("intent"); line != nil {
		i, err := ParseIntent(line)
		if err != nil {
			b.Fatal(err)
		}
		run.Pending = &i
	}
	in, out, ended := b.program()
	a, err := Add(in, io.TeeReader(out, &b.words), run, b)
	b.wait(out, ended)
	return a, err
}

// copy brings over one listing in as many rounds as it takes.
func (b *broker) copy(o *oldBox) (Added, error) {
	b.Helper()
	b.write(ListFile, o.list())
	sum := Added{NotCopied: map[string]int{}}
	var after Place
	for {
		c, err := b.choose(after)
		if err != nil {
			return sum, err
		}
		for reason, n := range c.Unfit {
			if after == (Place{}) {
				sum.NotCopied[reason] += n
			}
		}
		if c.Messages == 0 && b.read("intent") == nil {
			return sum, nil
		}
		b.rounds++
		b.fetch(o)
		a, err := b.add(c.Messages)
		sum.Copied += a.Copied
		sum.Moved += a.Moved
		sum.Same += a.Same
		sum.Missing += a.Missing
		sum.Missed = append(sum.Missed, a.Missed...)
		sum.Doubtful += a.Doubtful
		sum.Junk = sum.Junk || a.Junk
		sum.Unanswered = a.Unanswered
		for reason, n := range a.NotCopied {
			sum.NotCopied[reason] += n
		}
		if err != nil {
			return sum, err
		}
		if c.Messages > 0 {
			after = c.Next
		}
	}
}

func (b *broker) mustCopy(o *oldBox) Added {
	b.Helper()
	a, err := b.copy(o)
	if err != nil {
		b.Fatalf("copy: %v (log %v)", err, b.log)
	}
	return a
}

func body(n int) string {
	return fmt.Sprintf("Message-ID: <%d@old.test>\nSubject: secret-subject-%d\n\nText %d\n", n, n, n)
}

func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

func bodies(ns ...int) (all []string) {
	for _, n := range ns {
		all = append(all, crlf(body(n)))
	}
	slices.Sort(all)
	return all
}

func (s *imapServer) want(folder string, ns ...int) {
	s.Helper()
	if got := s.all()[folder]; !slices.Equal(got, bodies(ns...)) {
		s.Errorf("%s holds %q, want messages %v", folder, got, ns)
	}
}

func TestACopyKeepsBytesFlagsDatesAndFolders(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	o.put("cur/1700000001.M1P1.host,S=60:2,FRS", body(1))
	o.put("new/1700000002.M2P1.host", "a: b\r\n\r\nmixed\nends\r\n")
	o.put(".Sent/cur/1700000003.M3P1.host:2,S", body(3))
	o.put(".Caf&AOk-.2024/cur/1700000004.M4P1.host:2,DPTab", body(4))
	o.put(".Caf&AOk-.2024/dovecot-keywords", "0 $Label1\n1 NonJunk\n")
	o.put(".spam/cur/1700000005.M5P1.host:2,", body(5))
	o.put(".Empty/cur/.keep", "")
	o.touch("cur/1700000001.M1P1.host,S=60:2,FRS", 1_600_000_000)
	o.touch("new/1700000002.M2P1.host", 0)
	a := b.mustCopy(o)
	if a.Copied != 5 || !a.Junk || len(a.NotCopied) != 0 || a.Doubtful != 0 {
		t.Errorf("sum = %+v", a)
	}
	s.want("Sent Items", 3)
	s.want("Junk Mail", 5)
	s.want("Café/2024", 4)
	in := s.folder("inbox").mail
	if len(in) != 2 {
		t.Fatalf("inbox = %+v", in)
	}
	// Oldest first; the one without a time is dated by its name.
	if m := in[1]; m.body != crlf(body(1)) || m.flags != `\Flagged \Answered \Seen` || m.date != "13-Sep-2020 12:26:40 +0000" {
		t.Errorf("first message = %+v", m)
	}
	if m := in[0]; m.body != "a: b\r\n\r\nmixed\r\nends\r\n" || m.flags != "" || m.date != "14-Nov-2023 22:13:22 +0000" {
		t.Errorf("second message = %+v", m)
	}
	if m := s.folder("Café/2024").mail[0]; m.flags != `\Draft $Forwarded \Deleted $Label1` {
		t.Errorf("flags = %q", m.flags)
	}
	if s.folder("Empty") == nil {
		t.Error("a folder without mail was dropped")
	}
	if a := b.mustCopy(o); a.Copied != 0 {
		t.Errorf("the second run copied %d", a.Copied)
	}
}

// The cases of the measured second run, and those the brief adds.
func TestALaterRunBringsOnlyWhatIsNew(t *testing.T) {
	const seen = ":2,S"
	for _, c := range []struct {
		name   string
		change func(*oldBox, *imapServer)
		copied int
		moved  int
	}{
		{"nothing", func(*oldBox, *imapServer) {}, 0, 0},
		{"deleted here", func(_ *oldBox, s *imapServer) { s.folder("inbox").mail = nil }, 0, 0},
		{"flags changed there", func(o *oldBox, _ *imapServer) { o.move("cur/1.a"+seen, "cur/1.a:2,FS") }, 0, 0},
		{"read there", func(o *oldBox, _ *imapServer) { o.move("new/2.b", "cur/2.b"+seen) }, 0, 0},
		{"deleted there", func(o *oldBox, _ *imapServer) { o.remove("cur/1.a" + seen) }, 0, 0},
		{"moved there under a new name", func(o *oldBox, _ *imapServer) { o.move("cur/1.a"+seen, ".Sent/cur/9.z"+seen) }, 0, 1},
		{"moved there under the same name", func(o *oldBox, _ *imapServer) { o.move("cur/1.a"+seen, ".Sent/cur/1.a"+seen) }, 0, 1},
		{"copied there, the old name is still there", func(o *oldBox, _ *imapServer) { o.put(".Sent/cur/9.z"+seen, body(1)) }, 1, 0},
		{"three new ones, one with a Message-ID of before and one without any", func(o *oldBox, _ *imapServer) {
			o.put("new/7.g", body(7))
			o.put("new/8.h", body(1)+"other text\n")
			o.put("new/9.i", "Subject: x\n\nno id\n")
		}, 3, 0},
		{"one of two equal messages moved", func(o *oldBox, _ *imapServer) { o.move("cur/3.c"+seen, ".Sent/cur/9.z"+seen) }, 0, 1},
		{"one moved and a third equal one came", func(o *oldBox, _ *imapServer) {
			o.move("cur/3.c"+seen, ".Sent/cur/9.z"+seen)
			o.put("new/9.y", body(3))
		}, 1, 1},
		{"one deleted, and two equal ones came", func(o *oldBox, _ *imapServer) {
			o.remove("cur/1.a" + seen)
			o.put("new/9.x", body(1))
			o.put("new/9.y", body(1))
		}, 1, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, o := newServer(t), newOldBox(t)
			b := newBroker(t, s.server)
			o.put("cur/1.a"+seen, body(1))
			o.put("new/2.b", body(2))
			// Two copies of one message.
			o.put("cur/3.c"+seen, body(3))
			o.put(".Work/cur/3.c"+seen, body(3))
			if a := b.mustCopy(o); a.Copied != 4 || a.Moved != 0 {
				t.Fatalf("first run = %+v", a)
			}
			c.change(o, s)
			if a := b.mustCopy(o); a.Copied != c.copied || a.Moved != c.moved {
				t.Errorf("second run copied %d and moved %d, want %d and %d", a.Copied, a.Moved, c.copied, c.moved)
			}
			if a := b.mustCopy(o); a.Copied != 0 || a.Moved != 0 {
				t.Errorf("third run copied %d and moved %d", a.Copied, a.Moved)
			}
		})
	}
}

// moved back: the entry that was given away can be earned again.
func TestAMessageMovedThereAndBackIsNotCopiedAgain(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	o.put("cur/1.a:2,S", body(1))
	b.mustCopy(o)
	for range 2 {
		o.move("cur/1.a:2,S", ".Trash/cur/1.a:2,S")
		if a := b.mustCopy(o); a.Copied != 0 || a.Moved != 1 {
			t.Fatalf("moved away: %+v", a)
		}
		o.move(".Trash/cur/1.a:2,S", "cur/1.a:2,S")
		if a := b.mustCopy(o); a.Copied != 0 || a.Moved != 1 {
			t.Fatalf("moved back: %+v", a)
		}
	}
	if s.count() != 1 {
		t.Errorf("%d messages here", s.count())
	}
}

// One name with two contents, in new and in cur: no server should make
// that, but if it does no message is lost.
func TestOneNameForTwoMessages(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	o.put("new/1.a", body(1))
	o.put("cur/1.a:2,S", body(2))
	o.put("cur/3.c:2,S", body(3))
	o.put("new/3.c", body(3)) // the same message listed on its way from new to cur
	b.mustCopy(o)
	s.want("INBOX", 1, 2, 3)
	b.mustCopy(o)
	s.want("INBOX", 1, 2, 3)
	o.put("new/3.c", body(4)) // the name of one that is here, with other bytes
	b.mustCopy(o)
	s.want("INBOX", 1, 2, 3, 4)
}

// The second file of a message is here only if the first is.
func TestTwoFilesOfOneMessage(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	o.put("cur/1.a:2,S", body(1))
	o.put("cur/1.a:2,RS", body(1))
	s.append = func(int, *folder, []mail) (int, string) { return 0, "NO [CANNOT] no" }
	if a := b.mustCopy(o); a.Copied != 0 || a.Same != 0 || a.Missing != 1 || a.NotCopied[Refused] != 1 {
		t.Errorf("refused: %+v", a)
	}
	s.append = nil
	if a := b.mustCopy(o); a.Copied != 1 || a.Same != 1 || a.Missing != 0 {
		t.Errorf("taken: %+v", a)
	}
	if a := b.mustCopy(o); a.Copied != 0 || a.Same != 2 || a.Missing != 0 {
		t.Errorf("once more: %+v", a)
	}
	s.want("INBOX", 1)
}
