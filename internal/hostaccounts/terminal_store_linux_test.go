//go:build linux

package hostaccounts

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"sifruno/internal/termwire"
)

const terminalActor = "test operator"

var usualSize = TerminalInput{Columns: 80, Rows: 24}

func openFixtureTerminal(t *testing.T, c *client, id string) Terminal {
	t.Helper()
	term, err := c.OpenTerminal(t.Context(), id, usualSize, terminalActor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	return term
}

// eventually waits for what another goroutine does.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for late := time.Now().Add(10 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(late) {
			t.Fatalf("never happened: %s", what)
		}
	}
}

func (t *terminals) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.live)
}

func goLive(t *testing.T, s *store, a Account) Account {
	t.Helper()
	if _, err := s.setWeb(t.Context(), a.ID, WebInput{PHPVersion: "8.3", QuotaMiB: 200, ExpectedRevision: a.Revision, Reason: "Go live"}, terminalActor); err != nil {
		t.Fatal(err)
	}
	return recordFor(t, s, a.ID).Account
}

// shown reads until the terminal has shown want, and answers all of it.
func shown(t *testing.T, term Terminal, want string) string {
	t.Helper()
	var all strings.Builder
	for {
		p, end, err := term.Next()
		all.Write(p)
		if want != "" && strings.Contains(all.String(), want) {
			return all.String()
		}
		if err != nil {
			t.Fatalf("ended (%+v, %v) before %q; shown: %q", end, err, want, all.String())
		}
	}
}

// endOf reads until the terminal has ended and answers why.
func endOf(t *testing.T, term Terminal) (string, termwire.End) {
	t.Helper()
	var all strings.Builder
	for {
		p, end, err := term.Next()
		all.Write(p)
		if err == io.EOF {
			return all.String(), end
		}
		if err != nil {
			t.Fatalf("the connection was lost before the end; shown: %q", all.String())
		}
	}
}

func TestTerminalTypesShowsAndEnds(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	c := brokerClient(t, s)
	term := openFixtureTerminal(t, c, r.Account.ID)
	sh := f.terminals.last()
	if sh.user != r.Account.Username || f.terminals.inputs[0] != usualSize {
		t.Fatalf("started for %q at %+v", sh.user, f.terminals.inputs)
	}
	// The caller's time for the opening does not end what it opened, and the
	// store is free while the terminal is open.
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	second, err := c.OpenTerminal(ctx, r.Account.ID, usualSize, terminalActor)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	other := f.terminals.last()
	if err := second.Type([]byte("still here")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "typing after the opening's time", func() bool { typed, _, _ := other.seen(); return typed == "still here" })
	second.Close()
	eventually(t, "the end of the second", func() bool { return s.terminals.count() == 1 })
	if _, _, stops := other.seen(); stops != 1 {
		t.Fatalf("a terminal the panel left was stopped %d times", stops)
	}
	if _, err := s.list(t.Context()); err != nil {
		t.Fatal(err)
	}

	big := strings.Repeat("0123456789", 10_000) // more than three frames
	go func() {
		term.Type([]byte(big))
		term.Resize(132, 43)
	}()
	eventually(t, "a long paste and a size after it", func() bool {
		typed, sizes, _ := sh.seen()
		return typed == big && len(sizes) == 1 && sizes[0] == [2]int{132, 43}
	})
	go func() {
		io.WriteString(sh.in, "last words")
		sh.exit(3)
	}()
	text, end := endOf(t, term)
	if text != "last words" || end != (termwire.End{Reason: TerminalExited, Status: 3}) {
		t.Fatalf("shown %q, end %+v", text, end)
	}
	eventually(t, "its place to be free", func() bool { return s.terminals.count() == 0 })
	if sh.rests == 0 {
		t.Fatal("what the shell left running was not ended")
	}
}

func TestTerminalOnlyInALiveWebsite(t *testing.T) {
	s, f := webStore(t)
	c := brokerClient(t, s)
	ctx := t.Context()
	open := func(id string) error {
		term, err := c.OpenTerminal(ctx, id, usualSize, terminalActor)
		if err == nil {
			term.Close()
		}
		return err
	}
	account := createFixture(t, s)
	if err := open(account.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("an account without a website: %v", err)
	}
	if err := open(strings.Repeat("0", 32)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no such account: %v", err)
	}

	s, f = webStore(t)
	c = brokerClient(t, s)
	r := liveFixture(t, s)
	id := r.Account.ID
	s.installing = map[string]bool{id: true}
	if err := open(id); !errors.Is(err, ErrConflict) {
		t.Errorf("while WordPress is installed: %v", err)
	}
	s.installing = nil
	if n := len(f.terminals.started); n != 0 {
		t.Fatalf("%d shells were started for refused terminals", n)
	}
	// A shell that does not start gives its place back.
	f.terminals.fail = ErrUnavailable
	for range TerminalsPerAccount + 1 {
		if err := open(id); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("a failed start: %v", err)
		}
	}
	f.terminals.fail = nil
	if err := open(id); err != nil {
		t.Fatalf("a live website: %v", err)
	}
	started := len(f.terminals.started)
	state := func(to string) error {
		_, err := s.setState(ctx, id, StateInput{State: to, ExpectedRevision: recordFor(t, s, id).Account.Revision, Reason: "x"}, terminalActor)
		return err
	}
	if err := state("suspended"); err != nil {
		t.Fatal(err)
	}
	if err := open(id); !errors.Is(err, ErrConflict) {
		t.Errorf("suspended: %v", err)
	}
	// A resume that stops half way leaves the account recovering.
	f.failure = "state-after"
	if err := state("active"); !errors.Is(err, ErrRecovery) {
		t.Fatalf("the resume was to stop half way: %v", err)
	}
	f.failure = ""
	if r := recordFor(t, s, id); r.Pending == nil {
		t.Fatalf("nothing is pending: %+v", r.Account)
	}
	if err := open(id); !errors.Is(err, ErrRecovery) {
		t.Errorf("recovering: %v", err)
	}
	if n := len(f.terminals.started); n != started {
		t.Fatalf("%d shells were started for refused terminals", n-started)
	}
}

func TestTerminalRouteTakesNothingElse(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	c := brokerClient(t, s)
	path := "http://unix/v1/accounts/" + r.Account.ID + "/terminal"
	good := `{"input":{"columns":80,"rows":24},"actor":"x"}`
	ask := func(method, path, upgrade, body string) int {
		req, err := http.NewRequest(method, path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if upgrade != "" {
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", upgrade)
		}
		res, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	for name, got := range map[string]int{
		"no upgrade":       ask("POST", path, "", good),
		"another protocol": ask("POST", path, "websocket", good),
		"a program":        ask("POST", path, terminalProtocol, `{"input":{"columns":80,"rows":24,"program":"/bin/sh"},"actor":"x"}`),
		"a user":           ask("POST", path, terminalProtocol, `{"input":{"columns":80,"rows":24,"user":"root"},"actor":"x"}`),
		"no actor":         ask("POST", path, terminalProtocol, `{"input":{"columns":80,"rows":24},"actor":""}`),
		"no size":          ask("POST", path, terminalProtocol, `{"input":{},"actor":"x"}`),
		"a size too large": ask("POST", path, terminalProtocol, `{"input":{"columns":1001,"rows":24},"actor":"x"}`),
		"a negative size":  ask("POST", path, terminalProtocol, `{"input":{"columns":80,"rows":-1},"actor":"x"}`),
	} {
		if got != 400 {
			t.Errorf("%s: %d", name, got)
		}
	}
	if got := ask("GET", path, terminalProtocol, ""); got != 404 {
		t.Errorf("a GET: %d", got)
	}
	if n := len(f.terminals.started); n != 0 {
		t.Fatalf("%d shells were started", n)
	}
}

func TestTerminalLimits(t *testing.T) {
	s, _ := webStore(t)
	c := brokerClient(t, s)
	open := map[string][]Terminal{}
	sites := []Account{}
	for _, name := range []string{"one", "two", "three", "four"} {
		a := createFixtureNamed(t, s, name, name+".test")
		sites = append(sites, goLive(t, s, a))
	}
	for _, a := range sites[:3] {
		for range TerminalsPerAccount {
			open[a.ID] = append(open[a.ID], openFixtureTerminal(t, c, a.ID))
		}
		if _, err := c.OpenTerminal(t.Context(), a.ID, usualSize, terminalActor); !errors.Is(err, ErrTerminalLimit) {
			t.Fatalf("a third terminal in one website: %v", err)
		}
	}
	if _, err := c.OpenTerminal(t.Context(), sites[3].ID, usualSize, terminalActor); !errors.Is(err, ErrTerminalLimit) {
		t.Fatalf("a seventh terminal on the server: %v", err)
	}
	open[sites[0].ID][0].Close()
	eventually(t, "a place", func() bool { return s.terminals.count() == TerminalsPerServer-1 })
	openFixtureTerminal(t, c, sites[3].ID)
}

// A suspend, a delete and the broker's end end the terminals, say why, and
// wait for them; other websites keep theirs.
func TestTerminalEndsWithItsWebsite(t *testing.T) {
	s, f := webStore(t)
	c := brokerClient(t, s)
	r := liveFixture(t, s)
	other := goLive(t, s, createFixtureNamed(t, s, "other", "other.test"))
	stays := openFixtureTerminal(t, c, other.ID)
	staying := f.terminals.last()
	term := openFixtureTerminal(t, c, r.Account.ID)
	sh := f.terminals.last()
	a, err := s.setState(t.Context(), r.Account.ID, StateInput{State: "suspended", ExpectedRevision: r.Account.Revision, Reason: "x"}, terminalActor)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, stops := sh.seen(); stops != 1 {
		t.Fatalf("suspended, and its shell was stopped %d times", stops)
	}
	if _, end := endOf(t, term); end != (termwire.End{Reason: TerminalSuspended, Status: termwire.NoStatus}) {
		t.Fatalf("suspended: %+v", end)
	}
	a, err = s.setState(t.Context(), a.ID, StateInput{State: "active", ExpectedRevision: a.Revision, Reason: "x"}, terminalActor)
	if err != nil {
		t.Fatal(err)
	}
	term = openFixtureTerminal(t, c, a.ID)
	if _, err := s.delete(t.Context(), a.ID, DeleteInput{ExpectedRevision: a.Revision, Reason: "x"}, terminalActor); err != nil {
		t.Fatal(err)
	}
	if _, end := endOf(t, term); end.Reason != TerminalDeleted {
		t.Fatalf("deleted: %+v", end)
	}
	if _, _, stops := staying.seen(); stops != 0 || s.terminals.count() != 1 {
		t.Fatal("another website's terminal ended too")
	}
	if !s.terminals.stop() {
		t.Fatal("the broker's end did not wait for the last one")
	}
	if _, end := endOf(t, stays); end.Reason != TerminalStopping {
		t.Fatalf("the broker's end: %+v", end)
	}
	if _, err := c.OpenTerminal(t.Context(), other.ID, usualSize, terminalActor); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a terminal after the broker's end: %v", err)
	}
}

// A suspend that comes while the shell is being started still ends it: the
// place was taken before the suspend could begin.
func TestTerminalStartedDuringASuspendEnds(t *testing.T) {
	s, f := webStore(t)
	c := brokerClient(t, s)
	r := liveFixture(t, s)
	f.terminals.gate, f.terminals.waiting = make(chan struct{}), make(chan struct{}, 1)
	opened := make(chan Terminal, 1)
	go func() {
		term, err := c.OpenTerminal(context.Background(), r.Account.ID, usualSize, terminalActor)
		if err != nil {
			t.Error(err)
		}
		opened <- term
	}()
	<-f.terminals.waiting
	suspended := make(chan error, 1)
	go func() {
		_, err := s.setState(context.Background(), r.Account.ID, StateInput{State: "suspended", ExpectedRevision: r.Account.Revision, Reason: "x"}, terminalActor)
		suspended <- err
	}()
	// The suspend waits for the start, which it has told to end.
	eventually(t, "the suspend to end the place", func() bool {
		s.terminals.mu.Lock()
		defer s.terminals.mu.Unlock()
		for l := range s.terminals.live {
			return l.ctx.Err() != nil
		}
		return false
	})
	close(f.terminals.gate)
	if err := <-suspended; err != nil {
		t.Fatal(err)
	}
	if _, _, stops := f.terminals.last().seen(); stops != 1 {
		t.Fatalf("the shell of a suspended website was stopped %d times", stops)
	}
	if term := <-opened; term != nil {
		if _, end := endOf(t, term); end.Reason != TerminalSuspended {
			t.Fatalf("%+v", end)
		}
	}
}

// A shell nobody reads from is not read by the broker either, however much it
// prints, and one that hangs at its end holds nothing up for long.
func TestTerminalWaitsForASlowReader(t *testing.T) {
	s, f := webStore(t)
	c := brokerClient(t, s)
	r := liveFixture(t, s)
	term := openFixtureTerminal(t, c, r.Account.ID)
	sh := f.terminals.last()
	const all = 64 << 20
	wrote := make(chan int, 1)
	progress := make(chan struct{}, 1<<16)
	go func() {
		chunk, n := make([]byte, 64<<10), 0
		for n < all {
			m, err := sh.in.Write(chunk)
			n += m
			if err != nil {
				break
			}
			progress <- struct{}{}
		}
		wrote <- n
	}()
	taken := 0
	for quiet := false; !quiet; {
		select {
		case <-progress:
			taken += 64 << 10
		case <-time.After(300 * time.Millisecond):
			quiet = true
		}
	}
	// What was taken is in the connection's own buffers.
	if taken >= all/2 {
		t.Fatalf("%d bytes were read from a shell that nobody listens to", taken)
	}
	term.Close()
	if n := <-wrote; n >= all {
		t.Fatalf("all %d bytes went somewhere", n)
	}
	eventually(t, "its end", func() bool { return s.terminals.count() == 0 })
}

// Once a program did not take what was typed, nothing more is typed until the
// panel says that it knows: what comes before is the rest of the same paste.
func TestTerminalTypesNothingAfterADrop(t *testing.T) {
	s, f := webStore(t)
	c := brokerClient(t, s)
	r := liveFixture(t, s)
	term := openFixtureTerminal(t, c, r.Account.ID)
	sh := f.terminals.last()
	full := func(err error) { sh.mu.Lock(); sh.full = err; sh.mu.Unlock() }
	size := func(columns int) {
		t.Helper()
		if err := term.Resize(columns, 24); err != nil {
			t.Fatal(err)
		}
		eventually(t, "a size", func() bool { _, sizes, _ := sh.seen(); return len(sizes) > 0 && sizes[len(sizes)-1][0] == columns })
	}
	say(t, term, "one ")
	size(81)
	full(os.ErrDeadlineExceeded)
	say(t, term, "the part that did not go in ")
	if p, end, err := term.Next(); err != ErrTerminalDropped || len(p) != 0 || end != (termwire.End{}) {
		t.Fatalf("a drop: %q %+v %v", p, end, err)
	}
	// The program takes it again, but this was typed before the drop was known.
	full(nil)
	say(t, term, "the rest of the paste ")
	size(82)
	if err := term.Resume(); err != nil {
		t.Fatal(err)
	}
	say(t, term, "two")
	size(83)
	if typed, _, _ := sh.seen(); typed != "one two" {
		t.Fatalf("typed %q", typed)
	}
	// It is said once for each drop, and the terminal goes on.
	go io.WriteString(sh.in, "still here")
	if p, _, err := term.Next(); err != nil || string(p) != "still here" {
		t.Fatalf("after the drop: %q %v", p, err)
	}
	// A program that has ended says so itself.
	full(os.ErrClosed)
	say(t, term, "x")
	size(84)
	sh.exit(0)
	if text, end := endOf(t, term); text != "" || end.Reason != TerminalExited {
		t.Fatalf("%q %+v", text, end)
	}
}

func TestTerminalThatCannotBeEndedIsLogged(t *testing.T) {
	log := captureRecoveryLog(t)
	s, f := webStore(t)
	c := brokerClient(t, s)
	r := liveFixture(t, s)
	term := openFixtureTerminal(t, c, r.Account.ID)
	sh := f.terminals.last()
	sh.mu.Lock()
	sh.failed = ErrUnavailable
	sh.mu.Unlock()
	term.Type([]byte("a made-up secret"))
	term.Close()
	eventually(t, "its end", func() bool { return s.terminals.count() == 0 })
	if got := log.String(); !strings.Contains(got, `terminal: account=`+r.Account.ID+` step="end the shell"`) || strings.Contains(got, "secret") {
		t.Fatalf("log: %q", got)
	}
}
