package siteterminal

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/termwire"
)

const (
	siteA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	siteB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// fakeShell shows what a test puts in show and keeps what is typed.
type fakeShell struct {
	show   chan []byte
	drop   chan struct{}
	finish chan termwire.End
	closed chan struct{}
	once   sync.Once

	mu    sync.Mutex
	typed []byte
	sizes []hostaccounts.TerminalInput
	reads int
	fail  error
}

func (s *fakeShell) Next() ([]byte, termwire.End, error) {
	s.mu.Lock()
	s.reads++
	s.mu.Unlock()
	select {
	case b := <-s.show:
		return b, termwire.End{}, nil
	case <-s.drop:
		return nil, termwire.End{}, hostaccounts.ErrTerminalDropped
	case e := <-s.finish:
		return nil, e, io.EOF
	case <-s.closed:
		return nil, termwire.End{}, errors.New("lost")
	}
}
func (s *fakeShell) Type(p []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.typed = append(s.typed, p...)
	return s.fail
}
func (s *fakeShell) Resume() error { return s.Type([]byte("<resume>")) }
func (s *fakeShell) Resize(c, r int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sizes = append(s.sizes, hostaccounts.TerminalInput{Columns: c, Rows: r})
	return nil
}
func (s *fakeShell) Close() error { s.once.Do(func() { close(s.closed) }); return nil }
func (s *fakeShell) got() string  { s.mu.Lock(); defer s.mu.Unlock(); return string(s.typed) }
func (s *fakeShell) isClosed() bool {
	select {
	case <-s.closed:
		return true
	default:
		return false
	}
}

// rig is a hub with a clock and a broker of the test's own.
type rig struct {
	*Hub
	t      *testing.T
	mu     sync.Mutex
	clock  time.Time
	shells []*fakeShell
	refuse error
	gate   chan struct{} // OpenTerminal waits for it
	asked  chan struct{}
	dead   map[string]bool
	ends   []string
}

func (r *rig) OpenTerminal(_ context.Context, id string, in hostaccounts.TerminalInput, actor string) (hostaccounts.Terminal, error) {
	if r.gate != nil {
		r.asked <- struct{}{}
		<-r.gate
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.refuse != nil {
		return nil, r.refuse
	}
	s := &fakeShell{show: make(chan []byte), drop: make(chan struct{}), finish: make(chan termwire.End), closed: make(chan struct{})}
	r.shells = append(r.shells, s)
	return s, nil
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, clock: time.Unix(1_800_000_000, 0), dead: map[string]bool{}, asked: make(chan struct{}, 1)}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r.Hub, err = Open(Config{Dir: filepath.Join(dir, "terminals"), Terminals: r,
		Live: func(s string) bool { r.mu.Lock(); defer r.mu.Unlock(); return !r.dead[s] },
		Ended: func(o Opened, why string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.ends = append(r.ends, o.Domain+" "+why)
		}})
	if err != nil {
		t.Fatal(err)
	}
	r.now = func() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.clock }
	r.tick = time.Millisecond
	t.Cleanup(r.Stop)
	return r
}

func (r *rig) on() *rig {
	r.t.Helper()
	if s, err := r.Save(true, 0); err != nil || !s.On || s.Revision != 1 {
		r.t.Fatalf("turn on: %+v %v", s, err)
	}
	return r
}

func (r *rig) pass(d time.Duration) { r.mu.Lock(); r.clock = r.clock.Add(d); r.mu.Unlock() }
func (r *rig) ended() []string      { r.mu.Lock(); defer r.mu.Unlock(); return slices.Clone(r.ends) }
func (r *rig) kill(session string)  { r.mu.Lock(); r.dead[session] = true; r.mu.Unlock() }
func (r *rig) last() *fakeShell {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.shells[len(r.shells)-1]
}

func opened(session string) Opened {
	return Opened{AccountID: siteA, Domain: "a.example", By: operator.Principal{Actor: "local-operator", Admin: "jo", Session: session}}
}

func (r *rig) start(session string) Ref {
	r.t.Helper()
	id, err := r.Hub.Open(context.Background(), opened(session), hostaccounts.TerminalInput{Columns: 80, Rows: 24})
	if err != nil || len(id) != 32 {
		r.t.Fatalf("open: %q %v", id, err)
	}
	return Ref{ID: id, AccountID: siteA, Session: session}
}

// watcher reads a stream as the page does.
type watcher struct {
	mu     sync.Mutex
	shown  []byte
	quiet  []int
	alive  int
	drops  int
	end    termwire.End
	over   chan struct{}
	cancel context.CancelFunc
}

func (r *rig) watch(ref Ref) *watcher {
	r.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	w := &watcher{over: make(chan struct{}), cancel: cancel}
	begun := make(chan struct{})
	go func() {
		defer close(w.over)
		first := true
		err := r.Stream(ctx, ref, func(b []byte) error {
			kind, content, err := termwire.NewReader(bytes.NewReader(b), termwire.Alive, termwire.Shown, termwire.Dropped, termwire.Ended, termwire.Quiet).Next()
			if err != nil {
				return err
			}
			w.mu.Lock()
			defer w.mu.Unlock()
			switch kind {
			case termwire.Alive:
				w.alive++
			case termwire.Shown:
				w.shown = append(w.shown, content...)
			case termwire.Dropped:
				w.drops++
			case termwire.Quiet:
				w.quiet = append(w.quiet, int(content[0])<<8|int(content[1]))
			case termwire.Ended:
				w.end, _ = termwire.DecodeEnd(content)
			}
			if first {
				first = false
				close(begun)
			}
			return nil
		})
		if err != nil {
			r.t.Error(err)
		}
	}()
	<-begun
	return w
}

func (w *watcher) saw() (string, []int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.shown), slices.Clone(w.quiet)
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("waited in vain for " + what)
		}
	}
}

func (r *rig) wantEnd(w *watcher, reason string) {
	r.t.Helper()
	select {
	case <-w.over:
	case <-time.After(5 * time.Second):
		r.t.Fatalf("still open, want the end %q", reason)
	}
	if w.end.Reason != reason {
		r.t.Fatalf("ended with %+v, want %q", w.end, reason)
	}
	until(r.t, "the record of the end", func() bool { return slices.Contains(r.ended(), "a.example "+reason) })
	if !r.last().isClosed() {
		r.t.Fatal("the shell was not closed")
	}
	if _, n, _ := r.Setting(); n != 0 {
		r.t.Fatalf("%d still open", n)
	}
}

func TestShowsTypesAndSaysWhyItEnded(t *testing.T) {
	r := newRig(t).on()
	ref := r.start("one")
	w := r.watch(ref)
	shell := r.last()
	for i := range 50 {
		shell.show <- []byte(strings.Repeat(string(rune('a'+i%26)), 100))
	}
	for i, in := range []Input{{Data: []byte("ls\r")}, {Columns: 100, Rows: 30}, {Data: []byte("q"), Columns: 90, Rows: 20}} {
		in.Sequence = uint64(i + 1)
		if err := r.Type(ref, in); err != nil {
			t.Fatal(err)
		}
	}
	shell.show <- []byte("last words")
	shell.finish <- termwire.End{Reason: hostaccounts.TerminalExited, Status: 3}
	r.wantEnd(w, "exited")
	if w.end.Status != 3 || shell.got() != "ls\rq" || !slices.Equal(shell.sizes, []hostaccounts.TerminalInput{{Columns: 100, Rows: 30}, {Columns: 90, Rows: 20}}) {
		t.Fatalf("%+v %q %v", w.end, shell.got(), shell.sizes)
	}
	want := ""
	for i := range 50 {
		want += strings.Repeat(string(rune('a'+i%26)), 100)
	}
	if got, _ := w.saw(); got != want+"last words" {
		t.Fatalf("shown %d bytes, want %d", len(got), len(want)+10)
	}
	if err := r.Type(ref, Input{Sequence: 4, Data: []byte("x")}); !errors.Is(err, ErrNone) {
		t.Fatalf("typing after the end: %v", err)
	}
}

// A program that did not take what was typed: the page is told, and nothing of
// the hub decides when typing goes on, but the page.
func TestSaysWhatWasDropped(t *testing.T) {
	r := newRig(t).on()
	ref := r.start("one")
	w := r.watch(ref)
	shell := r.last()
	go func() {
		shell.show <- []byte("before ")
		shell.drop <- struct{}{}
		shell.show <- []byte("after")
	}()
	until(t, "both", func() bool { shown, _ := w.saw(); return shown == "before after" })
	if w.mu.Lock(); w.drops != 1 {
		t.Errorf("%d drops", w.drops)
	}
	w.mu.Unlock()
	for i, in := range []Input{{Data: []byte("the rest ")}, {Data: []byte("new"), Resume: true, Columns: 90, Rows: 20}, {Resume: true}} {
		in.Sequence = uint64(i + 1)
		if err := r.Type(ref, in); err != nil {
			t.Fatal(err)
		}
	}
	if got := shell.got(); got != "the rest <resume>new<resume>" {
		t.Fatalf("typed %q", got)
	}
}

// Input is typed once and in order.
func TestInputOrder(t *testing.T) {
	r := newRig(t).on()
	ref := r.start("one")
	for _, c := range []struct {
		sequence uint64
		data     string
		want     error
	}{
		{0, "x", ErrInput}, {2, "x", ErrOrder}, {1, "a", nil}, {1, "a", nil}, {3, "x", ErrOrder}, {2, "b", nil}, {1, "a", ErrOrder}, {3, strings.Repeat("c", MaxTyped), nil}, {4, strings.Repeat("c", MaxTyped+1), ErrInput}, {4, "d", nil},
	} {
		if err := r.Type(ref, Input{Sequence: c.sequence, Data: []byte(c.data)}); !errors.Is(err, c.want) {
			t.Fatalf("%d: %v, want %v", c.sequence, err, c.want)
		}
	}
	if got := r.last().got(); got != "ab"+strings.Repeat("c", MaxTyped)+"d" {
		t.Fatalf("typed %d bytes", len(got))
	}
	for _, size := range [][2]int{{0, 5}, {5, 0}, {1, 5}, {-1, 5}, {5, 501}, {1001, 5}} {
		if err := r.Type(ref, Input{Sequence: 5, Columns: size[0], Rows: size[1]}); !errors.Is(err, ErrInput) {
			t.Fatalf("%v: %v", size, err)
		}
	}
}

// A terminal is for the session that opened it, on its website, for one
// reader.
func TestBelongsToItsSession(t *testing.T) {
	r := newRig(t).on()
	ref := r.start("one")
	send := func([]byte) error { t.Fatal("something was shown"); return nil }
	for _, other := range []Ref{{ref.ID, siteA, "two"}, {ref.ID, siteA, ""}, {ref.ID, siteB, "one"}, {strings.Repeat("0", 32), siteA, "one"}, {"", siteA, "one"}} {
		if err := r.Stream(context.Background(), other, send); !errors.Is(err, ErrNone) {
			t.Fatalf("%+v reads: %v", other, err)
		}
		if err := r.Type(other, Input{Sequence: 1, Data: []byte("x")}); !errors.Is(err, ErrNone) {
			t.Fatalf("%+v types: %v", other, err)
		}
		if err := r.Close(other); !errors.Is(err, ErrNone) {
			t.Fatalf("%+v closes: %v", other, err)
		}
	}
	w := r.watch(ref)
	if err := r.Stream(context.Background(), ref, send); !errors.Is(err, ErrShown) {
		t.Fatalf("a second reader: %v", err)
	}
	if r.last().got() != "" || r.last().isClosed() {
		t.Fatal("a refusal touched the shell")
	}
	if err := r.Close(ref); err != nil {
		t.Fatal(err)
	}
	r.wantEnd(w, Closed)
	if _, err := r.Hub.Open(context.Background(), opened(""), hostaccounts.TerminalInput{Columns: 80, Rows: 24}); !errors.Is(err, ErrNone) {
		t.Fatalf("opened without a session: %v", err)
	}
}

func TestOffUntilTurnedOn(t *testing.T) {
	r := newRig(t)
	size := hostaccounts.TerminalInput{Columns: 80, Rows: 24}
	if _, err := r.Hub.Open(context.Background(), opened("one"), size); !errors.Is(err, ErrOff) {
		t.Fatalf("never turned on: %v", err)
	}
	r.on()
	w, second := r.watch(r.start("one")), r.start("two")
	if s, err := r.Save(false, 0); !errors.Is(err, ErrStale) || !s.On || s.Revision != 1 {
		t.Fatalf("an old page's save: %+v %v", s, err)
	}
	if s, err := r.Save(false, 1); err != nil || s.On || s.Revision != 2 {
		t.Fatalf("turn off: %+v %v", s, err)
	}
	r.wantEnd(w, SwitchedOff)
	if err := r.Type(second, Input{Sequence: 1, Data: []byte("x")}); !errors.Is(err, ErrNone) {
		t.Fatalf("the other one: %v", err)
	}
	if _, err := r.Hub.Open(context.Background(), opened("one"), size); !errors.Is(err, ErrOff) {
		t.Fatalf("after it was turned off: %v", err)
	}
	// Kept over a restart, and not believed when it is not the panel's.
	again, err := Open(Config{Dir: r.dir, Terminals: r, Live: r.live})
	if err != nil {
		t.Fatal(err)
	}
	if s, _, err := again.Setting(); err != nil || s != (Setting{Revision: 2}) {
		t.Fatalf("%+v %v", s, err)
	}
	for _, bad := range []string{"", "{}", `{"version":1,"revision":0,"on":true}`, `{"version":2,"revision":1,"on":true}`, `{"version":1,"revision":1,"on":true,"x":1}`, `{"version":1,"revision":1,"on":true}{}`, strings.Repeat(" ", maxFileBytes) + `{"version":1,"revision":1,"on":true}`} {
		if err := os.WriteFile(r.Path(), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Hub.Open(context.Background(), opened("one"), size); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("%q opened: %v", bad, err)
		}
		if _, err := r.Save(true, 0); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("%q was replaced: %v", bad, err)
		}
	}
}

// One that is being opened while its reason to end comes is not left over.
func TestEndsWhileItOpens(t *testing.T) {
	for reason, end := range map[string]func(*rig){
		SwitchedOff: func(r *rig) { _, _ = r.Save(false, 1) },
		"stopping":  func(r *rig) { r.Stop() },
	} {
		r := newRig(t).on()
		r.gate = make(chan struct{})
		answer := make(chan error)
		go func() {
			_, err := r.Hub.Open(context.Background(), opened("one"), hostaccounts.TerminalInput{Columns: 80, Rows: 24})
			answer <- err
		}()
		<-r.asked
		end(r)
		close(r.gate)
		var early *EndedEarly
		if err := <-answer; !errors.As(err, &early) || early.Reason != reason {
			t.Fatalf("%s: %v", reason, err)
		}
		if !r.last().isClosed() {
			t.Fatalf("%s: the shell stayed", reason)
		}
		if _, n, _ := r.Setting(); n != 0 || len(r.ended()) != 0 {
			t.Fatalf("%s: %d open, %q recorded", reason, n, r.ended())
		}
	}
}

func TestEndsWithItsSession(t *testing.T) {
	r := newRig(t).on()
	r.start("two")
	w := r.watch(r.start("one"))
	r.kill("one")
	select {
	case <-w.over:
	case <-time.After(5 * time.Second):
		t.Fatal("still open")
	}
	if _, n, _ := r.Setting(); w.end.Reason != SignedOut || n != 1 || !r.last().isClosed() {
		t.Fatalf("%+v, %d open", w.end, n)
	}
}

// Fifteen minutes without a key end it, with a warning; what xterm.js answers
// a program by itself is no key, whole or cut, or a program could keep it open.
func TestEndsWhenLeftIdle(t *testing.T) {
	r := newRig(t).on()
	ref := r.start("one")
	w := r.watch(ref)
	r.pass(Idle - Warning - time.Second)
	time.Sleep(20 * time.Millisecond)
	if _, quiet := w.saw(); len(quiet) != 0 {
		t.Fatalf("warned too early: %v", quiet)
	}
	r.pass(time.Second)
	until(t, "the warning", func() bool { _, quiet := w.saw(); return slices.Equal(quiet, []int{60}) })
	replies := "\x1b[?1;2c\x1b[>0;276;0c\x1b[12;40R\x1b[0n\x1b[I\x1b[O\x1b[?2004;1$y\x1b]11;rgb:0000/0000/0000\x1b\\\x1b]10;rgb:ffff/ffff/ffff\x07\x1bP1$r0m\x1b\\"
	// Thousands of answers are cut where the page's limit is, and a page that
	// would call answers a key is not believed.
	flood := strings.Repeat("\x1b[1;80R", MaxTyped/7+1)
	for i, in := range []Input{{Data: []byte(replies)}, {Data: []byte(flood[:MaxTyped])}, {Data: []byte(flood[MaxTyped:])}, {Data: []byte(replies), Pressed: true}, {Resume: true, Pressed: true}, {Columns: 81, Rows: 24}} {
		in.Sequence = uint64(i + 1)
		if err := r.Type(ref, in); err != nil {
			t.Fatal(err)
		}
	}
	if got := r.last().got(); got != replies+flood+replies+"<resume>" {
		t.Fatalf("an answer must reach the program: %d bytes", len(got))
	}
	time.Sleep(20 * time.Millisecond)
	if _, quiet := w.saw(); !slices.Equal(quiet, []int{60}) {
		t.Fatalf("an answer or a size counted as a key: %v", quiet)
	}
	if err := r.Type(ref, Input{Sequence: 7, Data: []byte("\x1b[A"), Pressed: true}); err != nil {
		t.Fatal(err)
	}
	until(t, "the warning to be taken back", func() bool { _, quiet := w.saw(); return slices.Equal(quiet, []int{60, 0}) })
	r.pass(Idle - time.Second)
	until(t, "the second warning", func() bool { _, quiet := w.saw(); return slices.Equal(quiet, []int{60, 0, 1}) })
	r.pass(time.Second)
	r.wantEnd(w, IdleTooLong)
}

func TestAnswersAreNoKeys(t *testing.T) {
	for _, key := range []string{"a", "\r", "\x03", "\x1b", "\x1b[A", "\x1bOP", "\x1b[15~", "\x1b[1;5C", "\x1b[200~\x1b[0n\x1b[201~", "\x1b[0na", "a\x1b[0n", "é", "\x1b[<0;1;1M", "\x1b[Z"} {
		if answers.MatchString(key) {
			t.Errorf("%q is a key", key)
		}
	}
}

// The page's end is the terminal's: a stream that breaks, one that nobody asks
// for, and a reader that fails.
func TestEndsWithItsPage(t *testing.T) {
	r := newRig(t).on()
	w := r.watch(r.start("one"))
	w.cancel()
	<-w.over
	until(t, "the end", func() bool { return slices.Equal(r.ended(), []string{"a.example left"}) })
	if !r.last().isClosed() {
		t.Fatal("the shell stayed")
	}

	r = newRig(t).on()
	ref := r.start("one")
	r.pass(attach)
	until(t, "the end", func() bool { return slices.Equal(r.ended(), []string{"a.example left"}) })
	if err := r.Stream(context.Background(), ref, func([]byte) error { return nil }); !errors.Is(err, ErrNone) {
		t.Fatalf("a late page: %v", err)
	}

	r = newRig(t).on()
	if err := r.Stream(context.Background(), r.start("one"), func([]byte) error { return errors.New("gone") }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.ended(), []string{"a.example left"}) || !r.last().isClosed() {
		t.Fatalf("%q", r.ended())
	}
}

// While a page takes nothing, the shell is not read: two frames wait at most.
func TestASlowPageStopsTheReading(t *testing.T) {
	r := newRig(t).on()
	ref, hold := r.start("one"), make(chan struct{})
	first := make(chan struct{})
	go func() {
		n := 0
		_ = r.Stream(context.Background(), ref, func([]byte) error {
			if n++; n == 2 {
				close(first)
				<-hold
			}
			return nil
		})
	}()
	shell := r.last()
	shell.show <- []byte("one")
	<-first
	shell.show <- []byte("two")
	select {
	case shell.show <- []byte("three"):
		t.Fatal("the shell was read on")
	case <-time.After(50 * time.Millisecond):
	}
	close(hold)
	shell.show <- []byte("three")
}

func TestLimitsAndTheBrokersRefusals(t *testing.T) {
	r := newRig(t).on()
	size := hostaccounts.TerminalInput{Columns: 80, Rows: 24}
	r.refuse = hostaccounts.ErrTerminalLimit
	if _, err := r.Hub.Open(context.Background(), opened("one"), size); !errors.Is(err, hostaccounts.ErrTerminalLimit) {
		t.Fatal(err)
	}
	r.refuse = nil
	if _, n, _ := r.Setting(); n != 0 {
		t.Fatal("a refusal kept its place")
	}
	var refs []Ref
	for range PerSignIn {
		refs = append(refs, r.start("one"))
	}
	if _, err := r.Hub.Open(context.Background(), opened("one"), size); !errors.Is(err, ErrMany) {
		t.Fatal(err)
	}
	r.start("two")
	if err := r.Close(refs[0]); err != nil {
		t.Fatal(err)
	}
	r.start("one")
}

// A broker that goes away ends it, also when typing finds out first.
func TestTheBrokerGoes(t *testing.T) {
	r := newRig(t).on()
	w := r.watch(r.start("one"))
	r.last().Close()
	r.wantEnd(w, Lost)

	ref := r.start("one")
	w = r.watch(ref)
	r.last().mu.Lock()
	r.last().fail = hostaccounts.ErrUnavailable
	r.last().mu.Unlock()
	if err := r.Type(ref, Input{Sequence: 1, Data: []byte("x")}); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}
	r.wantEnd(w, Lost)
}

func TestTheEndIsTheFirstReasonOnce(t *testing.T) {
	r := newRig(t).on()
	refs := []Ref{r.start("one"), r.start("one"), r.start("two")}
	var all sync.WaitGroup
	for _, ref := range refs {
		all.Go(func() { _ = r.Close(ref) })
		all.Go(func() { r.kill(ref.Session) })
	}
	all.Go(func() { _, _ = r.Save(false, 1) })
	all.Go(r.Stop)
	all.Wait()
	until(t, "every end", func() bool { return len(r.ended()) == 3 })
	time.Sleep(10 * time.Millisecond)
	if n := len(r.ended()); n != 3 {
		t.Fatalf("%d ends for 3 terminals", n)
	}
	if _, err := r.Hub.Open(context.Background(), opened("one"), hostaccounts.TerminalInput{Columns: 80, Rows: 24}); !errors.Is(err, ErrStopping) {
		t.Fatalf("after the stop: %v", err)
	}
}
