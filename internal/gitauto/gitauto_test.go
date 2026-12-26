package gitauto

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitefiles"
)

var (
	siteA = strings.Repeat("a", 32)
	siteB = strings.Repeat("b", 32)
	one   = strings.Repeat("1", 40)
	two   = strings.Repeat("2", 40)
)

type call struct {
	id string
	in hostaccounts.GitDeployInput
}

// host answers as the account service does: tip is the branch's newest
// commit, and inTheWay how many files are in its way.
type host struct {
	mu       sync.Mutex
	tip      string
	inTheWay int
	always   bool // answers in full also when tip is what the panel has
	err      error
	calls    []call
	during   func()
}

func (h *host) DeployGit(ctx context.Context, id string, in hostaccounts.GitDeployInput, actor string) (hostaccounts.GitStatus, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, call{id, in})
	if h.during != nil {
		h.during()
	}
	if actor != Actor || in.Replace != "" {
		return hostaccounts.GitStatus{}, errors.New("an automatic deploy never replaces files")
	}
	if h.err != nil {
		return hostaccounts.GitStatus{}, h.err
	}
	run := &hostaccounts.GitRun{Commit: h.tip, Same: h.tip == in.Unless && !h.always}
	if !run.Same {
		run.Taken, run.Placed = h.inTheWay, h.inTheWay == 0
	}
	return hostaccounts.GitStatus{Connected: true, Run: run}, nil
}

type fixture struct {
	*Runner
	host     *host
	now      time.Time
	deployed []string
	dir      string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{host: &host{tip: one}, now: time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC), dir: filepath.Join(dir, "git-deploys")}
	f.open(t)
	return f
}

func (f *fixture) open(t *testing.T) {
	t.Helper()
	r, err := Open(Config{Dir: f.dir, Files: f.host, Now: func() time.Time { return f.now }, Log: func(line string) { t.Error(line) },
		Deployed: func(id, domain string, placed bool) {
			word := "placed"
			if !placed {
				word = "stopped"
			}
			f.deployed = append(f.deployed, domain+" "+word)
		}})
	if err != nil {
		t.Fatal(err)
	}
	f.Runner = r
}

// round looks at everything that is due and answers how many looks it took.
func (f *fixture) round() int {
	n := 0
	for f.look(context.Background()) {
		n++
	}
	return n
}

func (f *fixture) site(t *testing.T, id string) Site {
	t.Helper()
	s, _, on := f.Get(id)
	if !on {
		t.Fatal("the website is not on the list")
	}
	return s
}

func TestDeploysNewCommits(t *testing.T) {
	f := newFixture(t)
	if f.round() != 0 {
		t.Fatal("a look with an empty list")
	}
	if err := f.TurnOn(siteA, "a.example.com", one); err != nil {
		t.Fatal(err)
	}
	if f.round() != 1 || f.host.calls[0] != (call{siteA, hostaccounts.GitDeployInput{Unless: one}}) || len(f.deployed) != 0 {
		t.Fatalf("the first look: %+v %v", f.host.calls, f.deployed)
	}
	if _, checked, _ := f.Get(siteA); !checked.Equal(f.now) {
		t.Errorf("looked at %v", checked)
	}
	f.now = f.now.Add(Interval - time.Second)
	if f.round() != 0 {
		t.Error("a look before its time")
	}
	f.now = f.now.Add(time.Second)
	f.host.tip = two
	if f.round() != 1 || f.site(t, siteA).Seen != two || len(f.deployed) != 1 || f.deployed[0] != "a.example.com placed" {
		t.Fatalf("a new commit: %+v %v", f.site(t, siteA), f.deployed)
	}
	// After a restart the list and the commit are still known, and every
	// website is due.
	f.open(t)
	if f.round() != 1 || f.host.calls[len(f.host.calls)-1].in.Unless != two || len(f.deployed) != 1 {
		t.Fatalf("after a restart: %+v", f.host.calls)
	}
	if err := f.TurnOff(siteA); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)
	f.open(t)
	if _, _, on := f.Get(siteA); on || f.round() != 0 {
		t.Error("still on the list")
	}
}

func TestWaitsForFilesInTheWay(t *testing.T) {
	f := newFixture(t)
	if err := f.TurnOn(siteA, "a.example.com", ""); err != nil {
		t.Fatal(err)
	}
	f.host.inTheWay = 3
	f.round()
	if w := f.site(t, siteA).Waiting; w == nil || w.Commit != one || w.Taken != 3 || len(f.deployed) != 1 || f.deployed[0] != "a.example.com stopped" {
		t.Fatalf("waiting: %+v %v", w, f.deployed)
	}
	// The same commit is not tried or recorded again, and still waits.
	f.now = f.now.Add(Interval)
	f.round()
	if len(f.deployed) != 1 || f.host.calls[1].in.Unless != one || f.site(t, siteA).Waiting == nil {
		t.Fatalf("the second look: %+v %v", f.host.calls, f.deployed)
	}
	// The person deploys by hand and replaces them.
	f.Deployed(siteA, hostaccounts.GitRun{Commit: one, Placed: true, Taken: 3})
	if s := f.site(t, siteA); s.Waiting != nil || s.Seen != one {
		t.Fatalf("after a deploy by hand: %+v", s)
	}
}

func TestFailedLooksGoFurtherApart(t *testing.T) {
	f := newFixture(t)
	if err := f.TurnOn(siteA, "a.example.com", one); err != nil {
		t.Fatal(err)
	}
	f.host.err = &hostaccounts.FileError{Code: sitefiles.ErrGitKeyRefused, Detail: "Permission denied (publickey)."}
	start := f.now
	f.round()
	for _, wait := range []time.Duration{5, 10, 20, 40, 60, 60} {
		f.now = f.now.Add(wait*time.Minute - time.Second)
		if f.round() != 0 {
			t.Fatalf("a look before %d minutes", wait)
		}
		f.now = f.now.Add(time.Second)
		if f.round() != 1 {
			t.Fatalf("no look after %d minutes", wait)
		}
	}
	f.open(t)
	if p := f.site(t, siteA).Problem; p == nil || p.Code != sitefiles.ErrGitKeyRefused || p.Detail != "Permission denied (publickey)." || !p.Since.Equal(start) {
		t.Fatalf("the problem: %+v", p)
	}
	f.host.err = nil
	f.round()
	if s := f.site(t, siteA); s.Problem != nil || s.Seen != one {
		t.Fatalf("once it works again: %+v", s)
	}
	f.now = f.now.Add(Interval)
	if f.round() != 1 {
		t.Error("the usual time does not come back")
	}
	// A suspended or busy website, or no answer, says nothing about Git.
	for _, err := range []error{hostaccounts.ErrConflict, hostaccounts.ErrUnavailable, hostaccounts.ErrRecovery, &hostaccounts.FileError{Code: sitefiles.ErrGitBusy}} {
		f.host.err = err
		f.now = f.now.Add(Interval)
		if f.round() != 1 || f.site(t, siteA).Problem != nil {
			t.Errorf("%v: %+v", err, f.site(t, siteA))
		}
	}
}

// A deploy that stopped half way is looked at in full each time, so its
// question comes again: it is told once, and waits since then.
func TestAskedAgainIsToldOnce(t *testing.T) {
	f := newFixture(t)
	if err := f.TurnOn(siteA, "a.example.com", ""); err != nil {
		t.Fatal(err)
	}
	f.host.inTheWay, f.host.always = 3, true
	f.round()
	since := f.site(t, siteA).Waiting.Since
	f.now = f.now.Add(Interval)
	f.round()
	if w := f.site(t, siteA).Waiting; w == nil || !w.Since.Equal(since) || len(f.deployed) != 1 {
		t.Fatalf("asked again: %+v %v", w, f.deployed)
	}
	f.host.inTheWay = 2
	f.now = f.now.Add(Interval)
	f.round()
	if w := f.site(t, siteA).Waiting; w == nil || w.Taken != 2 || !w.Since.Equal(f.now) || len(f.deployed) != 2 {
		t.Fatalf("another question: %+v %v", w, f.deployed)
	}
}

// A website whose looks are slow, with an answer or without one, leaves the
// workers to the others for four times as long.
func TestSlowLooksLeaveRoom(t *testing.T) {
	for _, err := range []error{nil, hostaccounts.ErrUnavailable} {
		f := newFixture(t)
		if err := f.TurnOn(siteA, "a.example.com", one); err != nil {
			t.Fatal(err)
		}
		for spent, wait := range map[time.Duration]time.Duration{time.Minute: Interval, 6 * time.Minute: 24 * time.Minute, 16 * time.Minute: maxInterval} {
			f.host.err, f.host.during = err, func() { f.now = f.now.Add(spent) }
			f.round()
			f.host.during = nil
			f.now = f.now.Add(wait - time.Second)
			if f.round() != 0 {
				t.Errorf("%v: a look sooner than %v after one of %v", err, wait, spent)
			}
			f.now = f.now.Add(time.Second)
		}
	}
}

func TestForgetsWhatIsGone(t *testing.T) {
	for _, err := range []error{hostaccounts.ErrNotFound, &hostaccounts.FileError{Code: sitefiles.ErrGitNotConnected}} {
		f := newFixture(t)
		if e := errors.Join(f.TurnOn(siteA, "a.example.com", one), f.TurnOn(siteB, "b.example.com", one)); e != nil {
			t.Fatal(e)
		}
		f.host.err = err
		f.look(context.Background())
		f.host.err = nil
		f.round()
		f.open(t)
		if len(f.sites) != 1 {
			t.Errorf("%v: %d websites on the list", err, len(f.sites))
		}
	}
	// The website's own folder missing is a problem to show.
	f := newFixture(t)
	if err := f.TurnOn(siteA, "a.example.com", one); err != nil {
		t.Fatal(err)
	}
	f.host.err = &hostaccounts.FileError{Code: sitefiles.ErrNotFound}
	f.round()
	if f.site(t, siteA).Problem == nil {
		t.Error("a missing folder is not told")
	}
}

// What a person changes while a look is on its way counts, not the look.
func TestChangesWinOverALook(t *testing.T) {
	f := newFixture(t)
	if err := f.TurnOn(siteA, "a.example.com", one); err != nil {
		t.Fatal(err)
	}
	f.host.tip = two
	f.host.during = func() { f.Changed(siteA, "") }
	f.round()
	if s, checked, _ := f.Get(siteA); s.Seen != "" || !checked.IsZero() {
		t.Errorf("the settings changed during the look: %+v, looked at %v", s, checked)
	}
	f.now = f.now.Add(Interval)
	f.host.during = func() {
		if err := errors.Join(f.TurnOff(siteA), f.TurnOn(siteA, "a.example.com", one)); err != nil {
			t.Error(err)
		}
		f.host.during = nil
	}
	f.look(context.Background())
	if s := f.site(t, siteA); s.Seen != one {
		t.Errorf("off and on during the look: %+v", s)
	}
	// The panel stops during a look: nothing is concluded from it.
	ctx, stop := context.WithCancel(context.Background())
	f.host.err, f.host.during = context.Canceled, stop
	f.look(ctx)
	if s := f.site(t, siteA); s.Problem != nil {
		t.Errorf("a stop: %+v", s)
	}
}

func TestRunStops(t *testing.T) {
	f := newFixture(t)
	if err := f.TurnOn(siteA, "a.example.com", ""); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	looked := make(chan struct{})
	f.host.during = sync.OnceFunc(func() { close(looked) })
	done := make(chan struct{})
	go func() { f.Run(ctx); close(done) }()
	<-looked
	stop()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("it runs on")
	}
}

func TestTheListOnDisk(t *testing.T) {
	f := newFixture(t)
	if f.TurnOn("../x", "a.example.com", "") == nil || f.TurnOn(siteA, "a.example.com", "main") == nil {
		t.Error("a bad id or commit is taken")
	}
	if err := f.TurnOn(siteA, "a.example.com", ""); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.dir, fileName)
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the file: %v %v", info, err)
	}
	for _, bad := range []string{
		"", "[]", `{"version":2,"websites":{}}`, `{"version":1,"websites":{},"more":1}`, `{"version":1,"websites":{"x":{"domain":"a","since":"2026-12-26T12:00:00Z"}}}`,
		`{"version":1,"websites":{"` + siteA + `":{"domain":"a","since":"2026-12-26T12:00:00Z","seen":"--exec"}}}`,
		`{"version":1,"websites":{"` + siteA + `":{"domain":"a","since":"2026-12-26T12:00:00Z","problem":{"code":"other","since":"2026-12-26T12:00:00Z"}}}}`,
	} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(Config{Dir: f.dir, Files: f.host}); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
