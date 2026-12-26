package mailmove

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"sifruno/internal/hostaccounts"
)

var (
	shop   = strings.Repeat("a", 32)
	blog   = strings.Repeat("b", 32)
	first  = strings.Repeat("1", 32)
	second = strings.Repeat("2", 32)
)

// peer stands in for the account service: it copies messages one second
// after the other, one mailbox at a time, and goes on when nobody waits for
// the answer any more.
type peer struct {
	mu        sync.Mutex
	accounts  map[string]*hostaccounts.Account
	boxes     map[string]map[string]*hostaccounts.MailCopy
	finished  map[string]bool // names whose move has ended
	found     map[string]int  // what the old server has, by name
	open      string          // the connection that is open
	perSecond int
	running   string // "website name" of the copy that runs
	stop      bool
	away      bool
	// The next answers: lose drops that many while the copy goes on, refuse
	// and end answer or end with what they hold. late is the time between a
	// request and the start of its copy.
	lose   int
	refuse error
	end    string
	late   time.Duration
	// lateList and lateStop are the times before the other two answer.
	lateList, lateStop time.Duration
	// changing: until then the website is busy with another change.
	changing time.Time
	asked    []string // each CopyMail that arrived
	stops    int
	lists    int
}

func newPeer() *peer {
	return &peer{accounts: map[string]*hostaccounts.Account{shop: {ID: shop, State: "active", Revision: 3}, blog: {ID: blog, State: "active", Revision: 8}},
		boxes: map[string]map[string]*hostaccounts.MailCopy{shop: {"info": nil, "sales": nil}, blog: {"info": nil}}, found: map[string]int{}, open: first, perSecond: 1}
}

func (p *peer) do(change func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change()
}

// slow passes the time d without the lock.
func (p *peer) slow(d time.Duration) {
	p.mu.Unlock()
	defer p.mu.Lock()
	time.Sleep(d)
}

func (p *peer) List(context.Context) ([]hostaccounts.Account, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lists++
	p.slow(p.lateList)
	if p.away {
		return nil, hostaccounts.ErrUnavailable
	}
	var out []hostaccounts.Account
	for _, a := range p.accounts {
		out = append(out, *a)
	}
	return out, nil
}

func (p *peer) answer(id string) hostaccounts.MailMove {
	m := hostaccounts.MailMove{Domain: "shop.test", Mailboxes: []hostaccounts.MovedMailbox{}}
	for name, c := range p.boxes[id] {
		box := hostaccounts.MovedMailbox{Name: name, State: hostaccounts.MovedReady, Password: hostaccounts.PasswordOld}
		if c != nil {
			now := *c
			box.Copy = &now
		}
		m.Mailboxes = append(m.Mailboxes, box)
	}
	return m
}

func (p *peer) CopyMail(ctx context.Context, id string, in hostaccounts.MailCopyInput, _ string) (hostaccounts.MailMove, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked = append(p.asked, in.Name)
	p.slow(p.late)
	refuse := p.refuse
	p.refuse = nil
	a := p.accounts[id]
	switch {
	case p.away:
		return hostaccounts.MailMove{}, hostaccounts.ErrUnavailable
	case refuse != nil:
		return hostaccounts.MailMove{}, refuse
	case a == nil:
		return hostaccounts.MailMove{}, hostaccounts.ErrNotFound
	case time.Now().Before(p.changing):
		return hostaccounts.MailMove{}, hostaccounts.ErrConflict
	case a.Revision != in.ExpectedRevision || a.State != "active":
		return hostaccounts.MailMove{}, hostaccounts.ErrConflict
	case p.running != "":
		return hostaccounts.MailMove{}, hostaccounts.ErrMailCopyBusy
	case p.open != in.Migration:
		return hostaccounts.MailMove{}, hostaccounts.ErrMailMoveEnded
	case p.finished[in.Name]:
		return hostaccounts.MailMove{}, hostaccounts.ErrMailCopyNotReady
	}
	p.running, p.stop = id+" "+in.Name, false
	done := make(chan struct{})
	go func() { defer close(done); p.work(id, in) }()
	lost := p.lose > 0
	if lost {
		p.lose--
	}
	p.mu.Unlock()
	if !lost {
		select {
		case <-done:
		case <-ctx.Done():
			lost = true
		}
	}
	p.mu.Lock()
	if lost {
		return hostaccounts.MailMove{}, hostaccounts.ErrUnavailable
	}
	return p.answer(id), nil
}

func (p *peer) work(id string, in hostaccounts.MailCopyInput) {
	p.mu.Lock()
	defer p.mu.Unlock()
	began := time.Now()
	c := p.boxes[id][in.Name]
	if c == nil {
		c = &hostaccounts.MailCopy{StartedAt: began}
		p.boxes[id][in.Name] = c
	}
	finish := func(state, problem string) {
		c.State, c.Problem, c.ChangedAt, p.running = state, problem, time.Now(), ""
	}
	c.State, c.Problem, c.Found = hostaccounts.CopyRunning, "", max(p.found[in.Name], c.Found)
	for {
		switch {
		case p.accounts[id] == nil || p.accounts[id].State != "active":
			finish(hostaccounts.CopyStopped, hostaccounts.CopyEmailOff)
			return
		case p.stop:
			finish(hostaccounts.CopyStopped, hostaccounts.CopyAsked)
			return
		case p.end != "":
			finish(hostaccounts.CopyStopped, p.end)
			p.end = ""
			return
		case p.open != in.Migration:
			finish(hostaccounts.CopyStopped, hostaccounts.CopyConnectionEnded)
			return
		case c.Copied == c.Found:
			finish(hostaccounts.CopyDone, "")
			return
		case time.Since(began) >= hostaccounts.MailCopyTime:
			finish(hostaccounts.CopyPaused, "")
			return
		}
		p.mu.Unlock()
		time.Sleep(time.Second)
		p.mu.Lock()
		c.Copied = min(c.Copied+p.perSecond, c.Found)
	}
}

func (p *peer) StopMailCopy(_ context.Context, id, _ string) (hostaccounts.MailMove, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stops++
	p.slow(p.lateStop)
	if p.away {
		return hostaccounts.MailMove{}, hostaccounts.ErrUnavailable
	}
	if strings.HasPrefix(p.running, id) {
		p.stop = true
		for range 30 {
			if p.running == "" {
				break
			}
			p.mu.Unlock()
			time.Sleep(time.Second)
			p.mu.Lock()
		}
	}
	return p.answer(id), nil
}

// names are the mailboxes that were asked for.
func (p *peer) names() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.asked)
}

func (p *peer) copied(id, name string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.boxes[id][name]
	if c == nil {
		return "none"
	}
	return strings.TrimSpace(fmt.Sprintf("%d of %d %s %s", c.Copied, c.Found, c.State, c.Problem))
}

// panel is one start of the panel over the folder dir.
type panel struct {
	*Runner
	t     *testing.T
	lines *[]string
	quit  func()
}

func start(t *testing.T, dir string, p Broker) panel {
	t.Helper()
	lines := &[]string{}
	var mu sync.Mutex
	r, err := Open(dir, p, func(line string) { mu.Lock(); defer mu.Unlock(); *lines = append(*lines, line) })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	return panel{r, t, lines, func() { cancel(); <-done }}
}

func (p panel) begin(id, migration string, names ...string) {
	p.t.Helper()
	if err := p.Start(id, migration, names, "admin"); err != nil {
		p.t.Fatal(err)
	}
	synctest.Wait()
}

func (p panel) want(id string, want State) {
	p.t.Helper()
	synctest.Wait()
	got, ok := p.State(id)
	if want.RetryAt.IsZero() {
		got.RetryAt = time.Time{}
	}
	if !ok || !reflect.DeepEqual(got, want) {
		p.t.Fatalf("state: %+v (%v), want %+v", got, ok, want)
	}
}

func (p panel) over(id string) {
	p.t.Helper()
	synctest.Wait()
	if s, ok := p.State(id); ok {
		p.t.Fatalf("something is left: %+v", s)
	}
	if _, err := os.Lstat(p.path(id)); !errors.Is(err, os.ErrNotExist) {
		p.t.Fatalf("its file is there: %v", err)
	}
}

func same(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func wait(d time.Duration) { time.Sleep(d); synctest.Wait() }

// Every request copies one mailbox, and the next website's begins once this
// one's are done.
func TestOneMailboxAfterTheOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPeer()
		p.found = map[string]int{"info": 3000, "sales": 100}
		r := start(t, t.TempDir(), p)
		defer r.quit()
		r.begin(shop, first, "info", "sales")
		wait(time.Second)
		r.begin(blog, first, "info")
		r.want(shop, State{Names: []string{"info", "sales"}})
		r.want(blog, State{Names: []string{"info"}, Waiting: WaitTurn})
		same(t, p.copied(blog, "info"), "none")
		// 3,000 seconds are two pauses.
		wait(3010 * time.Second)
		r.want(shop, State{Names: []string{"sales"}})
		r.want(blog, State{Names: []string{"info"}, Waiting: WaitTurn})
		same(t, p.names(), []string{"info", "info", "info", "sales"})
		wait(100 * time.Second)
		r.over(shop)
		r.want(blog, State{Names: []string{"info"}})
		wait(time.Hour)
		r.over(blog)
		same(t, []string{p.copied(shop, "info"), p.copied(shop, "sales"), p.copied(blog, "info")}, []string{"3000 of 3000 done", "100 of 100 done", "3000 of 3000 done"})
	})
}

// A restarted panel goes on by itself, also while the account service is
// still at what the panel before it asked for.
func TestRestartInTheMiddle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, dir := newPeer(), t.TempDir()
		p.found = map[string]int{"info": 2000, "sales": 100}
		r := start(t, dir, p)
		r.begin(shop, first, "info", "sales")
		wait(10 * time.Minute)
		r.quit()
		r = start(t, dir, p)
		r.want(shop, State{Names: []string{"info", "sales"}})
		wait(4 * time.Minute)
		r.want(shop, State{Names: []string{"info", "sales"}})
		if n := len(p.names()); n < 10 || n > 20 {
			t.Fatalf("asked %d times in 4 minutes while the account service was busy", n)
		}
		// Only what lasts is shown.
		wait(2 * time.Minute)
		r.want(shop, State{Names: []string{"info", "sales"}, Waiting: WaitRetry, Problem: ProblemBusy})
		wait(5 * time.Minute)
		r.want(shop, State{Names: []string{"info", "sales"}})
		wait(time.Hour)
		r.over(shop)
		same(t, []string{p.copied(shop, "info"), p.copied(shop, "sales")}, []string{"2000 of 2000 done", "100 of 100 done"})
		// A restart after the first mailbox does not ask for that one again.
		p.do(func() { p.found["info"], p.found["sales"], p.asked = 2100, 200, nil })
		r.begin(shop, first, "info", "sales")
		wait(101 * time.Second)
		r.quit()
		p.do(func() { p.asked = nil })
		r = start(t, dir, p)
		defer r.quit()
		wait(10 * time.Minute)
		r.over(shop)
		if slices.Contains(p.names(), "info") {
			t.Fatalf("asked again: %v", p.names())
		}
	})
}

func TestStop(t *testing.T) {
	stop := func(t *testing.T, r panel, id string) time.Duration {
		t.Helper()
		began := time.Now()
		if err := r.Stop(t.Context(), id, "other"); err != nil {
			t.Error(err) // not Fatal: some of these run beside the test
		}
		return time.Since(began)
	}
	run := func(name string, test func(t *testing.T, p *peer, dir string)) {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newPeer()
				p.found = map[string]int{"info": 5000, "sales": 5000}
				test(t, p, t.TempDir())
			})
		})
	}
	run("while it copies", func(t *testing.T, p *peer, dir string) {
		r := start(t, dir, p)
		defer r.quit()
		r.begin(shop, first, "info", "sales")
		wait(time.Minute)
		if took := stop(t, r, shop); took > 5*time.Second {
			t.Fatalf("took %v", took)
		}
		r.over(shop)
		wait(time.Hour)
		same(t, p.copied(shop, "info"), "61 of 5000 stopped asked")
		same(t, p.names(), []string{"info"})
	})
	run("while another website's runs", func(t *testing.T, p *peer, dir string) {
		r := start(t, dir, p)
		defer r.quit()
		r.begin(shop, first, "info")
		wait(time.Second)
		r.begin(blog, first, "info")
		stop(t, r, blog)
		r.over(blog)
		wait(2 * time.Hour)
		r.over(shop)
		same(t, []string{p.copied(shop, "info"), p.copied(blog, "info")}, []string{"5000 of 5000 done", "none"})
	})
	run("before the copy has begun there", func(t *testing.T, p *peer, dir string) {
		p.late = 3 * time.Second
		r := start(t, dir, p)
		defer r.quit()
		r.begin(shop, first, "info")
		if took := stop(t, r, shop); took > 10*time.Second {
			t.Fatalf("took %v", took)
		}
		r.over(shop)
		wait(time.Hour)
		if got := p.copied(shop, "info"); !strings.HasSuffix(got, "stopped asked") {
			t.Fatal(got)
		}
	})
	run("before it was asked for", func(t *testing.T, p *peer, dir string) {
		p.lateList = 3 * time.Second
		r := start(t, dir, p)
		defer r.quit()
		r.begin(shop, first, "info")
		stop(t, r, shop)
		r.over(shop)
		wait(time.Hour)
		same(t, p.names(), []string(nil))
	})
	run("while it waits, and copying again at once", func(t *testing.T, p *peer, dir string) {
		p.refuse, p.lateStop = hostaccounts.ErrUnavailable, 3*time.Second
		r := start(t, dir, p)
		defer r.quit()
		r.begin(shop, first, "info")
		go stop(t, r, shop)
		synctest.Wait()
		r.begin(shop, first, "info")
		wait(2 * time.Hour)
		r.over(shop)
		same(t, p.copied(shop, "info"), "5000 of 5000 done")
	})
	run("one that an earlier panel began", func(t *testing.T, p *peer, dir string) {
		r := start(t, dir, p)
		r.begin(shop, first, "info")
		wait(time.Minute)
		r.quit()
		if err := os.Remove(r.path(shop)); err != nil {
			t.Fatal(err)
		}
		r = start(t, dir, p)
		defer r.quit()
		stop(t, r, shop)
		r.over(shop)
		same(t, p.copied(shop, "info"), "61 of 5000 stopped asked")
	})
	run("while the account service is away", func(t *testing.T, p *peer, dir string) {
		r := start(t, dir, p)
		r.begin(shop, first, "info", "sales")
		wait(time.Minute)
		p.do(func() { p.away = true })
		if took := stop(t, r, shop); took > time.Second {
			t.Fatalf("an answer that is not to come was waited for: %v", took)
		}
		r.want(shop, State{Names: []string{"info", "sales"}, Stopping: true, Problem: ProblemNoAnswer})
		// It stops after a restart of the panel too, and copies nothing more.
		r.quit()
		p.do(func() { p.lists = 0 })
		r = start(t, dir, p)
		defer r.quit()
		r.want(shop, State{Names: []string{"info", "sales"}, Stopping: true, Problem: ProblemNoAnswer})
		wait(time.Hour)
		p.do(func() {
			if p.stops > 25 {
				t.Errorf("asked %d times in an hour", p.stops)
			}
			if p.lists > 0 {
				t.Errorf("began a copy that was to stop, %d times", p.lists)
			}
		})
		p.do(func() { p.away = false })
		wait(5 * time.Minute)
		r.over(shop)
		same(t, p.names(), []string{"info"})
	})
	run("and copying again at once", func(t *testing.T, p *peer, dir string) {
		r := start(t, dir, p)
		defer r.quit()
		r.begin(shop, first, "info")
		wait(time.Minute)
		go stop(t, r, shop)
		synctest.Wait()
		r.begin(shop, first, "info")
		wait(time.Minute)
		r.want(shop, State{Names: []string{"info"}})
		wait(2 * time.Hour)
		r.over(shop)
		same(t, p.copied(shop, "info"), "5000 of 5000 done")
	})
}

// After an hour away the copy goes on within five minutes, and nobody was
// asked without end meanwhile.
func TestAccountServiceAwayForAnHour(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPeer()
		p.found["info"] = 1000
		r := start(t, t.TempDir(), p)
		defer r.quit()
		p.do(func() { p.away = true })
		r.begin(shop, first, "info")
		r.want(shop, State{Names: []string{"info"}, Waiting: WaitRetry, Problem: ProblemNoAnswer, RetryAt: time.Now().Add(5 * time.Second)})
		wait(time.Hour)
		r.want(shop, State{Names: []string{"info"}, Waiting: WaitRetry, Problem: ProblemNoAnswer})
		if n := len(*r.lines); n != 1 {
			t.Fatalf("%d lines in the log for one cause: %v", n, *r.lines)
		}
		p.do(func() { p.away = false })
		wait(5 * time.Minute)
		r.want(shop, State{Names: []string{"info"}})
		wait(time.Hour)
		r.over(shop)
		same(t, p.copied(shop, "info"), "1000 of 1000 done")
	})
}

// No answer is not a no: the copy went on, and is asked for until it says
// that it is done.
func TestLostAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPeer()
		p.found = map[string]int{"info": 100, "sales": 1}
		p.lose = 1
		r := start(t, t.TempDir(), p)
		defer r.quit()
		r.begin(shop, first, "info", "sales")
		wait(90 * time.Second)
		r.want(shop, State{Names: []string{"info", "sales"}})
		wait(10 * time.Minute)
		r.over(shop)
		same(t, []string{p.copied(shop, "info"), p.copied(shop, "sales")}, []string{"100 of 100 done", "1 of 1 done"})
		// The next one is as quiet as the first was.
		p.do(func() { p.found["sales"], p.lose = 200, 1 })
		r.begin(shop, first, "sales")
		wait(time.Minute)
		r.want(shop, State{Names: []string{"sales"}})
		wait(10 * time.Minute)
		r.over(shop)
	})
}

func TestDeletedWebsite(t *testing.T) {
	for name, forget := range map[string]bool{"in the panel": true, "without the panel": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newPeer()
				p.found["info"] = 600
				r := start(t, t.TempDir(), p)
				defer r.quit()
				r.begin(blog, first, "info")
				wait(time.Second)
				r.begin(shop, first, "info", "sales")
				remove := func(id string) {
					p.do(func() { delete(p.accounts, id) })
					if forget {
						if err := r.Forget(id); err != nil {
							t.Fatal(err)
						}
						r.over(id)
					}
				}
				// One while it waits, the other while it is copied.
				remove(shop)
				wait(time.Minute)
				remove(blog)
				wait(time.Hour)
				r.over(shop)
				r.over(blog)
				same(t, p.names(), []string{"info"})
			})
		})
	}
}

// Without the connection a copy waits for a person, and goes on over a new
// one where it was.
func TestConnectionEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, dir := newPeer(), t.TempDir()
		p.found = map[string]int{"info": 1000, "sales": 10}
		r := start(t, dir, p)
		r.begin(shop, first, "info", "sales")
		wait(5 * time.Minute)
		p.do(func() { p.open = second })
		wait(time.Minute)
		waits := State{Names: []string{"info", "sales"}, Waiting: WaitConnection}
		r.want(shop, waits)
		if got := p.copied(shop, "info"); got != "301 of 1000 stopped connection_ended" {
			t.Fatal(got)
		}
		// Another website's copy does not wait for it.
		r.begin(blog, second, "info")
		wait(30 * time.Minute)
		r.over(blog)
		asked := len(p.names())
		wait(10 * time.Hour)
		if n := len(p.names()) - asked; n > 11 {
			t.Fatalf("asked %d times in ten hours for a connection that nobody made", n)
		}
		r.quit()
		r = start(t, dir, p)
		defer r.quit()
		r.want(shop, waits)
		r.begin(shop, second, "info")
		r.want(shop, State{Names: []string{"info", "sales"}})
		wait(time.Hour)
		r.over(shop)
		same(t, []string{p.copied(shop, "info"), p.copied(shop, "sales")}, []string{"1000 of 1000 done", "10 of 10 done"})
	})
}

// A person who connects again before the old connection's request has ended
// is not told that there is none.
func TestAskedAgainMeanwhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPeer()
		p.found["info"] = 1000
		r := start(t, t.TempDir(), p)
		defer r.quit()
		r.begin(shop, first, "info")
		wait(time.Minute)
		p.do(func() { p.open = second })
		r.begin(shop, second, "info")
		wait(2 * time.Second)
		r.want(shop, State{Names: []string{"info"}})
		wait(time.Hour)
		r.over(shop)
		same(t, p.copied(shop, "info"), "1000 of 1000 done")
	})
}

// Asking for what is copied already asks for nothing more.
func TestAskedTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPeer()
		p.found["info"] = 100
		r := start(t, t.TempDir(), p)
		defer r.quit()
		r.begin(shop, first, "info")
		wait(time.Second)
		r.begin(shop, first, "info")
		wait(100 * time.Second)
		r.over(shop)
		same(t, p.names(), []string{"info"})
	})
}

// An old server that does not answer is asked a few times an hour, and one
// whose line breaks now and then every minute.
func TestOldServerDoesNotAnswer(t *testing.T) {
	for name, perSecond := range map[string]int{"at all": 0, "now and then": 1} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newPeer()
				p.found["info"], p.perSecond = 100000, perSecond
				r := start(t, t.TempDir(), p)
				defer r.quit()
				r.begin(shop, first, "info")
				for range 60 {
					wait(time.Minute)
					p.do(func() {
						if p.running != "" {
							p.end = hostaccounts.CopyOldServer
						}
					})
					wait(time.Second)
				}
				if n := len(p.names()); perSecond == 0 && (n < 4 || n > 6) || perSecond == 1 && n < 20 {
					t.Fatalf("asked %d times in an hour", n)
				}
				if err := r.Stop(t.Context(), shop, "admin"); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestSuspendedWebsite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPeer()
		p.found["info"] = 1000
		r := start(t, t.TempDir(), p)
		defer r.quit()
		r.begin(shop, first, "info")
		wait(time.Minute)
		p.do(func() { p.accounts[shop].State = "suspended"; p.accounts[shop].Revision++ })
		wait(time.Minute)
		r.want(shop, State{Names: []string{"info"}, Waiting: WaitSuspended})
		// Its revision is another one by then.
		p.do(func() { p.accounts[shop].State = "active"; p.accounts[shop].Revision++ })
		wait(5 * time.Minute)
		r.want(shop, State{Names: []string{"info"}})
		wait(time.Hour)
		r.over(shop)
	})
}

// A mailbox whose move was finished while its copy waited is left at the first
// answer, and the others are copied.
func TestAFinishedMailboxIsLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPeer()
		p.found = map[string]int{"info": 60, "sales": 60}
		r := start(t, t.TempDir(), p)
		defer r.quit()
		r.begin(shop, second, "info", "sales")
		r.want(shop, State{Names: []string{"info", "sales"}, Waiting: WaitConnection})
		p.do(func() { p.finished = map[string]bool{"info": true}; p.asked = nil })
		r.begin(shop, first, "sales")
		r.want(shop, State{Names: []string{"sales"}})
		wait(2 * time.Hour)
		r.over(shop)
		if asked := p.names(); !slices.Equal(asked, []string{"info", "sales"}) || p.copied(shop, "info") != "none" || p.copied(shop, "sales") != "60 of 60 done" {
			t.Fatalf("%q, info %s, sales %s", asked, p.copied(shop, "info"), p.copied(shop, "sales"))
		}
	})
}

// What each answer means: go on with the other mailboxes, wait, or end.
func TestAnswers(t *testing.T) {
	skip := State{Names: []string{"sales"}}
	hold := func(problem string) State {
		return State{Names: []string{"info", "sales"}, Waiting: WaitRetry, Problem: problem}
	}
	quietly := State{Names: []string{"info", "sales"}}
	refusals := map[error]State{
		hostaccounts.ErrMailMoveEnded:                                {Names: []string{"info", "sales"}, Waiting: WaitConnection},
		hostaccounts.ErrInvalid:                                      {Names: []string{"info", "sales"}, Waiting: WaitConnection},
		hostaccounts.ErrMailCopyNotReady:                             skip,
		hostaccounts.ErrMailboxNotFound:                              skip,
		hostaccounts.ErrEmailNotHosted:                               {},
		hostaccounts.ErrEmailOff:                                     {},
		hostaccounts.ErrConflict:                                     quietly,
		hostaccounts.ErrMailCopyBusy:                                 quietly,
		hostaccounts.ErrMailMoveUnsaved:                              hold(hostaccounts.CopyUnsaved),
		hostaccounts.ErrNotFound:                                     hold(ProblemOldService),
		hostaccounts.ErrRecovery:                                     hold(ProblemRecovery),
		hostaccounts.ErrUnavailable:                                  hold(ProblemNoAnswer),
		error(&hostaccounts.MigrationError{Step: "ssh", Detail: ""}): hold(hostaccounts.CopyOldServer),
	}
	problems := map[string]State{
		hostaccounts.CopyAsked:           {},
		hostaccounts.CopyInterrupted:     quietly,
		hostaccounts.CopyEmailOff:        quietly,
		hostaccounts.CopyConnectionEnded: {Names: []string{"info", "sales"}, Waiting: WaitConnection},
		"a word of a newer service":      skip,
	}
	for _, problem := range []string{hostaccounts.CopyOldServer, hostaccounts.CopyMailServer, hostaccounts.CopyMailRefused, hostaccounts.CopyCertificate, hostaccounts.CopyDiskFull, hostaccounts.CopyUnsaved} {
		problems[problem] = hold(problem)
	}
	for _, problem := range []string{hostaccounts.CopyMailboxFull, hostaccounts.CopyNoKey, hostaccounts.CopyMdbox, hostaccounts.CopyBothForms, hostaccounts.CopyTooMany, hostaccounts.CopyMailboxGone, hostaccounts.CopyFailed} {
		problems[problem] = skip
	}
	run := func(name string, set func(*peer), want State) {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newPeer()
				p.found = map[string]int{"info": 100000, "sales": 100000}
				set(p)
				r := start(t, t.TempDir(), p)
				defer r.quit()
				r.begin(shop, first, "info", "sales")
				if want.Names == nil {
					r.over(shop)
					return
				}
				r.want(shop, want)
				if want.Waiting != WaitRetry && want.Waiting != "" {
					return
				}
				// The cause is over: the copy goes on by itself.
				wait(5 * time.Minute)
				r.want(shop, State{Names: want.Names})
				if got := p.copied(shop, want.Names[0]); !strings.HasSuffix(got, "running") {
					t.Fatal(got)
				}
				if err := r.Stop(t.Context(), shop, "admin"); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
	for err, want := range refusals {
		run(err.Error(), func(p *peer) { p.refuse = err }, want)
	}
	for problem, want := range problems {
		run(problem, func(p *peer) { p.end = problem }, want)
	}
}

// A cause that ought to pass by itself is shown once it does not.
func TestQuietCauseThatLasts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPeer()
		p.found["info"], p.changing = 10, time.Now().Add(10*time.Minute)
		r := start(t, t.TempDir(), p)
		defer r.quit()
		r.begin(shop, first, "info")
		r.want(shop, State{Names: []string{"info"}})
		wait(4 * time.Minute)
		r.want(shop, State{Names: []string{"info"}})
		wait(4 * time.Minute)
		r.want(shop, State{Names: []string{"info"}, Waiting: WaitRetry, Problem: ProblemChanging})
		wait(10 * time.Minute)
		r.over(shop)
	})
}

// A copy that pauses without having worked is not asked for without end.
func TestPausesAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPeer()
		r := start(t, t.TempDir(), pausing{p})
		defer r.quit()
		r.begin(shop, first, "info")
		wait(time.Hour)
		if n := len(p.names()); n > 20 {
			t.Fatalf("asked %d times in an hour", n)
		}
	})
}

type pausing struct{ *peer }

func (p pausing) CopyMail(_ context.Context, _ string, in hostaccounts.MailCopyInput, _ string) (hostaccounts.MailMove, error) {
	p.do(func() { p.asked = append(p.asked, in.Name) })
	return hostaccounts.MailMove{Mailboxes: []hostaccounts.MovedMailbox{{Name: in.Name, Copy: &hostaccounts.MailCopy{State: hostaccounts.CopyPaused}}}}, nil
}

func TestFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "mail-moves")
		p := newPeer()
		p.away = true
		r := start(t, dir, p)
		r.begin(shop, first, "info", "sales")
		r.begin(shop, second, "info")
		info, err := os.Stat(r.path(shop))
		if err != nil || info.Mode() != 0600 {
			t.Fatal(info, err)
		}
		if info, err = os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
			t.Fatal(info, err)
		}
		kept, err := read(r.path(shop))
		if err != nil {
			t.Fatal(err)
		}
		same(t, []any{kept.Migration, kept.Names, kept.Actor, kept.Stopping}, []any{second, []string{"info", "sales"}, "admin", false})
		// The folder has a mark of its own (securestate).
		if list, _ := os.ReadDir(dir); len(list) != 2 {
			t.Fatal(list)
		}

		// What is not asked for as it should be changes nothing.
		for _, bad := range [][]string{nil, {}, {"info", "info"}, {"../x"}, {"Info"}, {""}} {
			if err := r.Start(blog, first, bad, "admin"); err != ErrInvalid {
				t.Fatalf("%q: %v", bad, err)
			}
		}
		if r.Start("x", first, []string{"info"}, "admin") != ErrInvalid || r.Start(blog, "x", []string{"info"}, "admin") != ErrInvalid || r.Start(blog, first, []string{"info"}, "") != ErrInvalid || r.Forget("../x") != ErrInvalid || r.Stop(t.Context(), "x", "admin") != ErrInvalid {
			t.Fatal("an id that is none was taken")
		}
		r.over(blog)

		// What cannot be saved was not begun, and what was there stays.
		full := func(id string) {
			t.Helper()
			_ = os.Remove(r.path(id))
			if err := os.MkdirAll(filepath.Join(r.path(id), "x"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		full(shop)
		full(blog)
		if err := r.Start(shop, first, []string{"desk"}, "admin"); !errors.Is(err, ErrUnsaved) {
			t.Fatal(err)
		}
		if err := r.Start(blog, first, []string{"info"}, "admin"); !errors.Is(err, ErrUnsaved) {
			t.Fatal(err)
		}
		if s, _ := r.State(shop); !slices.Equal(s.Names, []string{"info", "sales"}) {
			t.Fatal(s)
		}
		if _, there := r.State(blog); there {
			t.Fatal("it was begun")
		}
		r.quit()

		// Files that are not this panel's stop nothing and stay; what was cut
		// off while it was written goes.
		_ = os.RemoveAll(r.path(shop))
		_ = os.RemoveAll(r.path(blog))
		foreign := map[string]string{
			shop + ".json": `{"version":2,"account_id":"` + shop + `"}`, blog + ".json": `{"version":1,"account_id":"` + shop + `","migration":"` + first + `","actor":"admin","asked_at":"2026-12-26T10:00:00Z","names":["info"]}`,
			strings.Repeat("c", 32) + ".json": `{`, "notes.txt": "x",
		}
		for name, content := range foreign {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(r.path(shop)+".tmp-00", []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		r = start(t, dir, p)
		defer r.quit()
		if len(*r.lines) != 3 {
			t.Fatal(*r.lines)
		}
		if _, there := r.State(blog); there {
			t.Fatal("another website's file was taken")
		}
		list, err := os.ReadDir(dir)
		if err != nil || len(list) != 1+len(foreign) {
			t.Fatal(list, err)
		}
	})
}
