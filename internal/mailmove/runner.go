// Package mailmove is the panel's side of copying a moved website's old
// mail. The account service copies one mailbox for at most
// hostaccounts.MailCopyTime and then answers (hostaccounts/mailcopy.go);
// this package asks it again until nothing is left, one mailbox after the
// other and one website after the other on the whole server, so that the
// browser may be closed. What is still to do is on disk, and goes on after a
// restart of the panel.
//
// The runner never opens a connection to the old server. When that has
// ended, the copy waits until an admin connects again.
//
// It keeps no counts: how far a mailbox is stands in the account service's
// own record, which the page reads (api/website_email_move.go).
package mailmove

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/securestate"
)

// Broker is the part of the account service's client a copy needs.
type Broker interface {
	List(ctx context.Context) ([]hostaccounts.Account, error)
	CopyMail(ctx context.Context, id string, in hostaccounts.MailCopyInput, actor string) (hostaccounts.MailMove, error)
	StopMailCopy(ctx context.Context, id, actor string) (hostaccounts.MailMove, error)
}

const (
	// copyWait is how long one request for a copy may take. The account
	// service ends it itself after MailCopyTime and five minutes more.
	copyWait = hostaccounts.MailCopyTime + 6*time.Minute
	// StopWait is how long Stop waits for a copy to end. The account service
	// waits up to 30 seconds itself. The page's own limits, which are longer,
	// are in web/src/lib/mail-copy.ts.
	StopWait = 40 * time.Second
	// quietTime is how long a cause that passes by itself is not shown.
	quietTime = 5 * time.Minute
	// busyGap is the time between two questions while the account service
	// still copies for an earlier request.
	busyGap = 15 * time.Second
	// connectionGap is how often a copy that waits for a person asks whether
	// the website and the connection are there after all.
	connectionGap = time.Hour
)

// The times between two tries when something does not answer or is not in
// order; the last one stays. An old server that refused a connection may
// lock out who keeps asking, so it is asked less often.
var (
	gaps          = []time.Duration{5 * time.Second, 15 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}
	oldServerGaps = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute}
)

// What a copy waits for (State.Waiting). Empty: it is at the first mailbox,
// or about to be.
const (
	WaitTurn       = "turn"       // another website's copy
	WaitConnection = "connection" // a person who connects to the old server
	WaitSuspended  = "suspended"  // the website is suspended
	WaitRetry      = "retry"      // Problem is over; asked again at RetryAt
)

// The causes of WaitRetry that no mailbox's record has. The others are the
// account service's own (hostaccounts.CopyOldServer and so on).
const (
	ProblemBusy       = "busy"        // an earlier copy on this server has not ended
	ProblemChanging   = "changing"    // the website is busy with another change
	ProblemNoAnswer   = "no_answer"   // the account service did not answer
	ProblemOldService = "old_service" // the account service does not know this operation
	ProblemRecovery   = "recovery"    // the website is not whole
)

var (
	// ErrUnsaved: what was asked for could not be written, so nothing began.
	ErrUnsaved = errors.New("the mail copy could not be saved")
	// ErrInvalid: not an account, a connection or a list of mailboxes.
	ErrInvalid = errors.New("not a mail copy")
	// errOver: a person pressed Stop before the request was sent.
	errOver = errors.New("stopped before it was asked for")
)

// State is what is left to do for one website.
type State struct {
	// Names are the mailboxes still to copy, the next one first.
	Names   []string
	Waiting string
	Problem string    // with WaitRetry, and while Stopping what holds that up
	RetryAt time.Time // with WaitRetry
	// Stopping: Stop was pressed and the last messages are on their way.
	Stopping bool
}

// Runner copies for the whole server.
type Runner struct {
	dir    string
	broker Broker
	log    func(string)
	wake   chan struct{}

	mu   sync.Mutex
	jobs map[string]*job
	// flight is the one request for a copy on its way.
	flight *flight
	// busyUntil: the account service still copies for an earlier request,
	// since busySince.
	busyUntil, busySince time.Time
	// changed is closed, and made anew, whenever a job changes.
	changed chan struct{}
}

type job struct {
	saved
	due   time.Time // not asked before
	tries int       // without getting further
	// Why it waits, and since when. copied is how many messages were here
	// at the last try.
	waiting, problem string
	since            time.Time
	copied           int
	// turn counts the times a person asked. ending: a request to stop is on
	// its way, and no copy begins meanwhile.
	turn   int
	ending bool
}

type flight struct {
	id   string
	job  *job
	turn int
	name string
}

// Open reads what is left to do. log gets one line for whatever a person may
// want to look up later.
func Open(dir string, broker Broker, log func(string)) (*Runner, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	r := &Runner{dir: dir, broker: broker, log: log, wake: make(chan struct{}, 1), jobs: map[string]*job{}, changed: make(chan struct{})}
	return r, r.load()
}

// Start copies the old mail of the mailboxes names through the open
// connection migration, or goes on with them. What was asked for before and
// is not done stays on the list, and now comes over this connection.
func (r *Runner) Start(id, migration string, names []string, actor string) error {
	if !idPattern.MatchString(id) || !idPattern.MatchString(migration) || len(names) == 0 || !validNames(names) || actor == "" || len(actor) > maxActor {
		return ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	next, old := &job{saved: saved{Version: fileVersion, AccountID: id, AskedAt: time.Now().UTC()}}, r.jobs[id]
	if old != nil {
		next.saved, next.turn, next.ending = old.saved, old.turn+1, old.ending
	}
	next.Migration, next.Actor, next.Stopping = migration, actor, false
	next.Names = slices.Clone(next.Names)
	for _, name := range names {
		if !slices.Contains(next.Names, name) {
			next.Names = append(next.Names, name)
		}
	}
	if !next.valid(id) {
		return ErrInvalid
	}
	if err := r.save(next.saved); err != nil {
		return fmt.Errorf("%w: %v", ErrUnsaved, err)
	}
	if old == nil {
		r.jobs[id] = next
	} else {
		*old = *next
	}
	r.tell()
	return nil
}

// Stop ends the website's copy after the messages that are on their way, and
// waits up to StopWait for that. Then, or when the account service did not
// answer, State says that it is still stopping, and the runner goes on
// trying. Without a copy it asks the account service all the same, which may
// be at one that an earlier panel began.
func (r *Runner) Stop(ctx context.Context, id, actor string) error {
	if !idPattern.MatchString(id) || actor == "" || len(actor) > maxActor {
		return ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.jobs[id]
	if j == nil {
		j = &job{saved: saved{Version: fileVersion, AccountID: id, AskedAt: time.Now().UTC(), Names: []string{}}}
		r.jobs[id] = j
	}
	turn := j.turn + 1
	j.turn, j.Actor, j.Stopping = turn, actor, true
	j.due, j.tries, j.waiting, j.problem = time.Time{}, 0, "", ""
	// Only for a restart before it has ended: a full disk stops no stop.
	if err := r.save(j.saved); err != nil {
		r.log(fmt.Sprintf("mail copy: website %s: that it is to stop could not be saved: %v", id, err))
	}
	r.tell()
	limit := time.NewTimer(StopWait)
	defer limit.Stop()
	for r.jobs[id] == j && j.turn == turn && j.problem == "" {
		changed := r.changed
		r.mu.Unlock()
		over := false
		select {
		case <-changed:
		case <-limit.C:
			over = true
		case <-ctx.Done():
			over = true
		}
		r.mu.Lock()
		if over {
			break
		}
	}
	return nil
}

// Forget drops the copy of a website that was deleted. The account service
// ends what is on its way when it deletes the account.
func (r *Runner) Forget(id string) error {
	if !idPattern.MatchString(id) {
		return ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.drop(id)
}

// ForgetMailbox takes a mailbox that was deleted off the website's list. The
// account service ends its copy when that is on its way.
func (r *Runner) ForgetMailbox(id, name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j := r.jobs[id]; j != nil && !j.Stopping && slices.Contains(j.Names, name) {
		r.done(j, name)
		r.tell()
	}
}

// done takes a mailbox off the list, and ends the job with the last one.
// r.mu is held.
func (r *Runner) done(j *job, name string) {
	j.Names = slices.DeleteFunc(slices.Clone(j.Names), func(n string) bool { return n == name })
	if len(j.Names) == 0 {
		_ = r.drop(j.AccountID)
	} else if err := r.save(j.saved); err != nil {
		// After a restart it is asked for once more, which copies nothing
		// twice.
		r.log(fmt.Sprintf("mail copy: website %s: what is left could not be saved: %v", j.AccountID, err))
	}
}

// State is what is left to do for the website; false when nothing is.
func (r *Runner) State(id string) (State, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.jobs[id]
	if j == nil {
		return State{}, false
	}
	s, now := State{Names: slices.Clone(j.Names), Stopping: j.Stopping}, time.Now()
	switch {
	case j.Stopping:
		s.Problem = j.problem
	case r.flight != nil && r.flight.job == j:
	case j.due.After(now):
		if j.waiting != WaitRetry || !quiet(j.problem) || now.Sub(j.since) >= quietTime {
			s.Waiting, s.Problem = j.waiting, j.problem
		}
		if s.Waiting == WaitRetry {
			s.RetryAt = j.due
		}
	case r.flight != nil || r.next(now) != j:
		s.Waiting = WaitTurn
	case r.busyUntil.After(now) && now.Sub(r.busySince) >= quietTime:
		s.Waiting, s.Problem, s.RetryAt = WaitRetry, ProblemBusy, r.busyUntil
	}
	return s, true
}

// quiet causes pass by themselves in seconds, and are shown when they do not.
func quiet(problem string) bool {
	return problem == ProblemChanging || problem == hostaccounts.CopyInterrupted || problem == hostaccounts.CopyEmailOff
}

// Run copies until ctx ends. What is on its way then is asked for again by
// the next Run.
func (r *Runner) Run(ctx context.Context) {
	var working sync.WaitGroup
	defer working.Wait()
	for {
		r.mu.Lock()
		now := time.Now()
		var next time.Time
		soon := func(t time.Time) {
			if next.IsZero() || t.Before(next) {
				next = t
			}
		}
		for id, j := range r.jobs {
			switch {
			case !j.Stopping || j.ending:
			case j.due.After(now):
				soon(j.due)
			default:
				j.ending = true
				actor := j.Actor
				working.Go(func() { r.end(ctx, id, j, actor) })
			}
		}
		if r.flight == nil {
			if r.busyUntil.After(now) {
				soon(r.busyUntil)
			} else if j := r.next(now); j != nil {
				f := &flight{id: j.AccountID, job: j, turn: j.turn, name: j.Names[0]}
				r.flight = f
				working.Go(func() { r.copy(ctx, f) })
			} else {
				for _, j := range r.jobs {
					if !j.Stopping && !j.ending {
						soon(j.due)
					}
				}
			}
		}
		r.mu.Unlock()
		if next.IsZero() {
			next = now.Add(connectionGap)
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-r.wake:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// next is the job whose turn it is: the one asked for first of those that do
// not wait for anything.
func (r *Runner) next(now time.Time) *job {
	var first *job
	for _, j := range r.jobs {
		if j.Stopping || j.ending || j.due.After(now) {
			continue
		}
		if first == nil || cmp.Or(j.AskedAt.Compare(first.AskedAt), cmp.Compare(j.AccountID, first.AccountID)) < 0 {
			first = j
		}
	}
	return first
}

// tell wakes the loop and whoever waits for a change. r.mu is held.
func (r *Runner) tell() {
	close(r.changed)
	r.changed = make(chan struct{})
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// drop ends a job and removes its file. r.mu is held.
func (r *Runner) drop(id string) error {
	delete(r.jobs, id)
	r.tell()
	err := r.erase(id)
	if err != nil {
		r.log(fmt.Sprintf("mail copy: %s could not be removed: %v", r.path(id), err))
	}
	return err
}

// copy is one request: the website as it is now, then one mailbox.
func (r *Runner) copy(ctx context.Context, f *flight) {
	began := time.Now()
	m, state, err := r.ask(ctx, f)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flight = nil
	defer r.tell()
	id, j := f.id, f.job
	if ctx.Err() != nil || r.jobs[id] != j || errors.Is(err, errOver) {
		return
	}
	if err == nil && state == "deleted" {
		_ = r.drop(id)
		return
	}
	if j.Stopping {
		// The answer to a copy is the last word on it. Without one the
		// account service is asked.
		if err == nil && state == "active" && !running(m) {
			_ = r.drop(id)
		}
		return
	}
	if errors.Is(err, hostaccounts.ErrMailCopyBusy) {
		if r.busySince.IsZero() {
			r.busySince = began
			r.log("mail copy: the account service is still at an earlier copy")
		}
		r.busyUntil = time.Now().Add(busyGap)
		return
	}
	if state == "active" {
		r.busyUntil, r.busySince = time.Time{}, time.Time{}
	}
	next, problem := judge(m, state, f.name, err)
	if j.turn != f.turn && next != nextDone {
		// A person asked again since, perhaps over a new connection or after
		// making room: what this request met may be over.
		j.waiting, j.problem, j.due, j.tries = "", "", time.Time{}, 0
		return
	}
	if c, _ := copyOf(m, f.name); c != nil && c.Copied > j.copied {
		j.copied, j.tries = c.Copied, 0
	}
	switch next {
	case nextDone, nextSkip:
		if next == nextSkip {
			r.log(fmt.Sprintf("mail copy: website %s: a mailbox was left: %s", id, problem))
		}
		j.due, j.tries, j.copied, j.waiting, j.problem = time.Time{}, 0, 0, "", ""
		r.done(j, f.name)
	case nextOver:
		r.log(fmt.Sprintf("mail copy: website %s: ended: %s", id, problem))
		_ = r.drop(id)
	case nextAgain:
		j.waiting, j.problem, j.due = "", "", time.Time{}
		if time.Since(began) < time.Minute {
			// One that pauses at once would be asked without end.
			j.hold(WaitRetry, hostaccounts.CopyInterrupted, gaps)
		}
	case nextConnect:
		r.held(j, WaitConnection, "", []time.Duration{connectionGap})
	case nextResume:
		r.held(j, WaitSuspended, "", gaps)
	case nextRetrySlowly:
		r.held(j, WaitRetry, problem, oldServerGaps)
	case nextRetry:
		r.held(j, WaitRetry, problem, gaps)
	}
}

// held is hold, with a line in the log when the cause is a new one.
func (r *Runner) held(j *job, waiting, problem string, after []time.Duration) {
	if j.waiting != waiting || j.problem != problem {
		r.log(fmt.Sprintf("mail copy: website %s: waits (%s)", j.AccountID, cmp.Or(problem, waiting)))
	}
	j.hold(waiting, problem, after)
}

// hold lets a job wait, longer after each try that got no further.
func (j *job) hold(waiting, problem string, after []time.Duration) {
	now := time.Now()
	if j.waiting != waiting || j.problem != problem {
		j.since = now
	}
	j.waiting, j.problem, j.due = waiting, problem, now.Add(after[min(j.tries, len(after)-1)])
	j.tries++
}

// ask reads the website as it is, since its revision may have changed while
// the copy waited, and copies one mailbox of it. state is the website's, or
// "deleted".
func (r *Runner) ask(ctx context.Context, f *flight) (m hostaccounts.MailMove, state string, err error) {
	accounts, err := r.broker.List(ctx)
	if err != nil {
		return m, "", err
	}
	i := slices.IndexFunc(accounts, func(a hostaccounts.Account) bool { return a.ID == f.id })
	if i < 0 {
		return m, "deleted", nil
	}
	if state = accounts[i].State; state != "active" {
		return m, state, nil
	}
	r.mu.Lock()
	in, actor := hostaccounts.MailCopyInput{Migration: f.job.Migration, ExpectedRevision: accounts[i].Revision, Name: f.name}, f.job.Actor
	over := r.jobs[f.id] != f.job || f.job.Stopping
	f.turn = f.job.turn
	r.mu.Unlock()
	if over {
		return m, state, errOver
	}
	ctx, cancel := context.WithTimeout(ctx, copyWait)
	defer cancel()
	m, err = r.broker.CopyMail(ctx, f.id, in, actor)
	return m, state, err
}

// end asks the account service to stop, until it says that nothing runs and
// no request for a copy is on its way to it.
func (r *Runner) end(ctx context.Context, id string, j *job, actor string) {
	m, err := r.broker.StopMailCopy(ctx, id, actor)
	r.mu.Lock()
	defer r.mu.Unlock()
	j.ending = false
	defer r.tell()
	if ctx.Err() != nil || r.jobs[id] != j || !j.Stopping {
		return
	}
	// An account service that does not know the website, or no such
	// operation, copies nothing for it.
	if errors.Is(err, hostaccounts.ErrNotFound) || errors.Is(err, hostaccounts.ErrInvalid) {
		m, err = hostaccounts.MailMove{}, nil
	}
	switch {
	case err != nil:
		problem := ProblemNoAnswer
		if errors.Is(err, hostaccounts.ErrConflict) {
			problem = ProblemChanging
		}
		r.held(j, "", problem, gaps)
	case running(m) || r.flight != nil && r.flight.job == j:
		j.waiting, j.problem, j.due = "", "", time.Now().Add(2*time.Second)
	default:
		_ = r.drop(id)
	}
}

// What to do after a request.
type verdict int

const (
	nextDone        verdict = iota // this mailbox is done
	nextSkip                       // it stops for a reason of its own: go on with the others
	nextAgain                      // it paused: ask again at once
	nextRetry                      // wait, then ask again
	nextRetrySlowly                // the old server's reason: wait longer
	nextConnect                    // wait for a person who connects
	nextResume                     // wait until the website is resumed
	nextOver                       // nothing more to do for this website
)

// judge says what the answer to a request for the mailbox name means, and
// the cause in one word.
func judge(m hostaccounts.MailMove, state, name string, err error) (verdict, string) {
	var refused *hostaccounts.MigrationError
	switch {
	case err == nil && state == "recovery_required":
		return nextRetry, ProblemRecovery
	case err == nil && state != "active":
		return nextResume, ""
	case err == nil:
		return judgeCopy(m, name)
	case errors.As(err, &refused):
		return nextRetrySlowly, hostaccounts.CopyOldServer
	case errors.Is(err, hostaccounts.ErrMailMoveEnded), errors.Is(err, hostaccounts.ErrInvalid):
		// A connection that is of no use for this ends the same way.
		return nextConnect, ""
	case errors.Is(err, hostaccounts.ErrMailCopyNotReady):
		return nextSkip, "not_ready"
	case errors.Is(err, hostaccounts.ErrMailboxNotFound):
		return nextSkip, hostaccounts.CopyMailboxGone
	case errors.Is(err, hostaccounts.ErrEmailNotHosted), errors.Is(err, hostaccounts.ErrEmailOff):
		return nextOver, hostaccounts.CopyEmailOff
	case errors.Is(err, hostaccounts.ErrMailMoveUnsaved):
		return nextRetry, hostaccounts.CopyUnsaved
	case errors.Is(err, hostaccounts.ErrNotFound):
		return nextRetry, ProblemOldService
	case errors.Is(err, hostaccounts.ErrRecovery):
		return nextRetry, ProblemRecovery
	case errors.Is(err, hostaccounts.ErrConflict), errors.Is(err, hostaccounts.ErrBusy):
		return nextRetry, ProblemChanging
	}
	// No answer: the copy may run or be done. Asking again goes on with it.
	return nextRetry, ProblemNoAnswer
}

func judgeCopy(m hostaccounts.MailMove, name string) (verdict, string) {
	c, there := copyOf(m, name)
	switch {
	case !there:
		return nextSkip, hostaccounts.CopyMailboxGone
	case c == nil:
		return nextRetry, ProblemNoAnswer
	case c.State == hostaccounts.CopyDone:
		return nextDone, ""
	case c.State == hostaccounts.CopyPaused:
		return nextAgain, ""
	case c.State != hostaccounts.CopyStopped:
		return nextRetry, hostaccounts.CopyInterrupted
	}
	switch c.Problem {
	case hostaccounts.CopyAsked:
		return nextOver, c.Problem
	case hostaccounts.CopyConnectionEnded:
		return nextConnect, ""
	case hostaccounts.CopyOldServer:
		return nextRetrySlowly, c.Problem
	case hostaccounts.CopyInterrupted, hostaccounts.CopyEmailOff, hostaccounts.CopyMailServer, hostaccounts.CopyMailRefused,
		hostaccounts.CopyCertificate, hostaccounts.CopyDiskFull, hostaccounts.CopyUnsaved:
		return nextRetry, c.Problem
	}
	return nextSkip, c.Problem
}
