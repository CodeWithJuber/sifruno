package sitebackups

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/plans"
)

// A WordPress test copy put live (hostaccounts.WordPressLiveService): the
// website it was made of is filled from it. The job looks first whether that
// can work, backs the live website up, fills it, and asks for its home page.
// Whatever stops it after the backup, also a panel that restarts in the middle,
// the job itself puts the website back. A copy that the account broker had put
// live by then stays. Both websites are busy until the job ends, so no other job
// here runs on either. A website that could not be put back is looked after from
// then on (put_live_again.go).

// The parts of a job that puts a copy live.
const (
	LiveChecking  = "checking"
	LiveBackup    = "backup"
	LiveFilling   = "filling"
	LiveRestoring = "restoring"
)

// How the live website is after the job.
const (
	LivePut       = "live"      // the copy is live
	LiveUnchanged = "unchanged" // nothing was changed
	LiveRestored  = "restored"  // it was changed, and is as it was again
	LiveClosed    = "closed"    // it could not be put back yet, and answers visitors 503 or may do so
)

// LiveCopy is the test copy and what of it goes live.
type LiveCopy struct {
	Account hostaccounts.Account
	// FilesOnly leaves the live website's database and uploads alone.
	FilesOnly bool
}

// LiveJob is a job that puts a copy live, while it runs.
type LiveJob struct {
	Phase      string    `json:"phase" enum:"checking,backup,filling,restoring" doc:"checking: both websites are looked at. backup: the live website is backed up; nothing has changed. filling: once no other backup or restore runs on the server, it is filled from the copy, and answers 503 from then on. restoring: that stopped, and it is put back."`
	StartedAt  time.Time `json:"started_at"`
	Actor      string    `json:"-"`
	Copy       string    `json:"copy_account_id" doc:"The test copy's hosting account. Empty, as copy_domain is, when the reader may not see it."`
	CopyDomain string    `json:"copy_domain"`
	What       string    `json:"what" enum:"both,files" doc:"both: files and database. files: the live website's database and uploads stay."`
	Snapshot   string    `json:"snapshot,omitempty" doc:"The backup of the live website made for this, once it is there."`
}

// LiveResult is the last job that put, or was to put, a copy live.
type LiveResult struct {
	Status     string    `json:"status" enum:"succeeded,failed"`
	Website    string    `json:"website" enum:"live,unchanged,restored,closed" doc:"How the live website is now. live: the copy is live, or visitors see a part of it; with status failed something is wrong with it, and message says what. unchanged: nothing was changed. restored: it was put back. closed: it could not be put back yet, and answers visitors 503, or may do so. The panel looks again every minute, and this follows what it finds."`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	Copy       string    `json:"copy_account_id" doc:"The test copy's hosting account. Empty, as copy_domain is, when the reader may not see it."`
	CopyDomain string    `json:"copy_domain"`
	What       string    `json:"what" enum:"both,files"`
	Snapshot   string    `json:"snapshot,omitempty" doc:"The backup of the live website made just before. Restoring it goes back to that."`
	Version    string    `json:"version,omitempty" doc:"The WordPress version that is live now, when it could be read."`
	Message    string    `json:"message" doc:"What happened and why, and how the live website is now."`
	Next       string    `json:"next,omitempty" doc:"What to do about it."`
	Detail     string    `json:"detail,omitempty" doc:"For Technical details."`
	PutBack    bool      `json:"put_back,omitempty" doc:"The website is not what it was, and POST on put-live-undo puts it back."`
	// PutBackWhat is what of it is not back yet.
	PutBackWhat string `json:"put_back_what,omitempty" enum:"both,files,database,none" doc:"With put_back, what is put back. none: nothing of the website was replaced, and it only has to be opened."`
	OnlyByHand  bool   `json:"only_by_hand,omitempty" doc:"The website is closed and was open in between, so the panel does not put it back by itself."`
	NoWayBack   bool   `json:"no_way_back,omitempty" doc:"The website is not what it was, and cannot be put back: its backup, or what the server kept of it, is not there any more. next says what to do instead."`
	// For a job that succeeded.
	UpdateDatabase bool `json:"update_database,omitempty" doc:"WordPress asks for an update of its database at the next sign-in to wp-admin."`
	Unread         bool `json:"unread,omitempty" doc:"Some of the copy's files could not be read, so they are missing on the live website."`
	Rules          bool `json:"rules,omitempty" doc:"The copy's .htaccess rules are live now, beside the website's own protected folders."`
}

// left: the website is not what it was, so the panel goes on looking at it.
func (r LiveResult) left() bool { return r.PutBack || r.NoWayBack }

// liveState is a job in the state file, so that a panel that restarts can put
// the website back. Ended: that was tried and failed, and no job has the website
// now; it is closed, or open with a part of its copy.
type liveState struct {
	LiveJob
	Domain string `json:"domain"` // the live website's
	By     string `json:"by"`
	Ended  bool   `json:"ended,omitempty"`
	// Why, Next and Detail are of what stopped the copy, in every result of it.
	Why    string `json:"why,omitempty"`
	Next   string `json:"next,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Gone is the step at which the Panel helper found that the website cannot be
	// put back, stepGone or stepKept.
	Gone string `json:"gone,omitempty"`
	// Since is when it was closed for good, or somebody asked for it last; Tried
	// the last time it was put back in vain; and Tries how often the panel did
	// that by itself since.
	Since time.Time `json:"since,omitzero"`
	Tried time.Time `json:"tried,omitzero"`
	Tries int       `json:"tries,omitempty"`
}

// Live is a website's job that puts a copy live, and the last that ended.
type Live struct {
	Running *LiveJob
	Last    *LiveResult
}

var (
	// ErrCopyBusy means the test copy has a job running.
	ErrCopyBusy = errors.New("the test copy already has a backup job running")
	// ErrNoPutLive means the account broker has no such request.
	ErrNoPutLive = errors.New("the account broker cannot put a test copy live")
	// ErrStillClosed means an earlier copy stopped halfway and the website
	// was not put back: it is closed, or has a part of each.
	ErrStillClosed = errors.New("this website was not put back after a test copy that could not be put live")
	// ErrNothingToPutBack means the website is what it was, or stays as it is.
	ErrNothingToPutBack = errors.New("this website has nothing to be put back")
	// ErrLiveChanged means the website is not how the person saw it: it was
	// closed and is open now, or the other way round.
	ErrLiveChanged = errors.New("this website opened or closed meanwhile")
	// errOldHelper: the account broker has the website and not the request.
	errOldHelper = errors.New("the account broker does not know this request")
	// errLiveStays: the copy is live, and is not put back by a job any more.
	errLiveStays = errors.New("the test copy is live and stays")
)

// liveWaits are the waits between tries to put a website back; the last one
// repeats until liveUndoFor has passed. The backup storage can be out of reach
// for a while, and the Panel helper can be restarting or still stopping.
var liveWaits = []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}

const liveUndoFor = time.Hour

// liveBusyFor is how long a website that the Panel helper is putting back at
// that moment is waited for. The helper gives itself four hours for it, and a
// panel that restarted did not see it begin.
const liveBusyFor = 5 * time.Hour

// liveUndoSame is how often the same failure of one of the steps is believed
// to be one that can pass.
const liveUndoSame = 5

// SetLiveWaits replaces the waits between tries to put a website back, for
// tests.
func (m *Manager) SetLiveWaits(waits ...time.Duration) { m.liveWaits = waits }

// Live is a website's job that puts a copy live, and the last that ended.
func (m *Manager) Live(id string) Live {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.st.Sites[id]
	if s == nil {
		return Live{}
	}
	out := Live{Last: s.LastLive}
	if s.Live != nil && !s.Live.Ended {
		job := s.Live.LiveJob
		out.Running = &job
	}
	return out
}

// PutLive starts putting a test copy live in the background. The caller has
// checked that the one is the recorded copy of the other.
func (m *Manager) PutLive(live hostaccounts.Account, from LiveCopy, actor string) (LiveJob, error) {
	if _, ok := m.broker.(hostaccounts.WordPressLiveService); !ok {
		return LiveJob{}, ErrNoPutLive
	}
	job := LiveJob{Phase: LiveChecking, Actor: actor, Copy: from.Account.ID, CopyDomain: from.Account.Domain, What: "both"}
	if from.FilesOnly {
		job.What = "files"
	}
	started, err := m.beginLive(live, job)
	if err != nil {
		return LiveJob{}, err
	}
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		m.putLive(context.Background(), live, from, started)
	}()
	return started, nil
}

// beginLive marks both websites busy and saves the job, or does neither.
func (m *Manager) beginLive(live hostaccounts.Account, job LiveJob) (LiveJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := live.ID
	if _, busy := m.running[id]; busy {
		return LiveJob{}, ErrBusy
	}
	if _, busy := m.running[job.Copy]; busy {
		return LiveJob{}, ErrCopyBusy
	}
	s := m.site(&m.st, id)
	if s.Live != nil {
		return LiveJob{}, ErrStillClosed
	}
	job.StartedAt = m.now().UTC()
	s.Live = &liveState{LiveJob: job, Domain: live.Domain, By: job.Actor}
	if err := m.save(); err != nil {
		s.Live = nil
		return LiveJob{}, err
	}
	m.running[id] = BackupJob{Kind: "live", StartedAt: job.StartedAt, Actor: job.Actor}
	m.running[job.Copy] = m.running[id]
	return job, nil
}

// livePhase saves how far a job is. What was not saved did not happen: the
// caller stops when it fails before the website is changed.
func (m *Manager) livePhase(id, phase, snapshot string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.site(&m.st, id).Live
	was := now.LiveJob
	now.Phase, now.Snapshot = phase, snapshot
	err := m.save()
	if err != nil {
		now.LiveJob = was
	}
	return err
}

// endLive records how a job ended. A website that can still be put back keeps
// its job, so the panel looks after it. What could not be saved is tried again
// for a while: a panel that restarts would take the job for one that was stopped.
func (m *Manager) endLive(ctx context.Context, id string, result LiveResult) {
	result.FinishedAt = m.now().UTC()
	m.mu.Lock()
	s := m.site(&m.st, id)
	if job, ok := m.running[result.Copy]; ok && job == m.running[id] {
		delete(m.running, result.Copy)
	}
	delete(m.running, id)
	s.LastLive = &result
	if !result.left() {
		s.Live = nil
	} else if s.Live != nil {
		s.Live.Ended, s.Live.Tried = true, result.FinishedAt
		if s.Live.Since.IsZero() {
			s.Live.Since = result.FinishedAt
		}
	}
	err := m.save()
	m.mu.Unlock()
	for wait := m.liveWait(liveUndoFor); err != nil && wait(ctx); {
		m.mu.Lock()
		err = m.save()
		m.mu.Unlock()
	}
}

// liveWait are the waits of one job between its tries; it answers false when
// they have taken so long.
func (m *Manager) liveWait(most time.Duration) func(context.Context) bool {
	waits := m.liveWaits
	if len(waits) == 0 {
		waits = liveWaits
	}
	var waited time.Duration
	try := 0
	return func(ctx context.Context) bool {
		if waited >= most {
			return false
		}
		wait := waits[min(try, len(waits)-1)]
		try++
		waited += max(wait, time.Second)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(wait):
			return true
		}
	}
}

func (m *Manager) putLive(ctx context.Context, live hostaccounts.Account, from LiveCopy, job LiveJob) {
	broker := m.broker.(hostaccounts.WordPressLiveService)
	names := liveNames{live: live.Domain, copied: from.Account.Domain}
	result := LiveResult{Status: "failed", Website: LiveUnchanged, StartedAt: job.StartedAt, Copy: job.Copy, CopyDomain: job.CopyDomain, What: job.What}
	unchanged := func(why, next, detail string) {
		result.Message, result.Next, result.Detail = why+" Nothing was changed on "+live.Domain+".", next, detail
		m.endLive(ctx, live.ID, result)
	}
	if _, err := broker.CheckWordPressLive(ctx, live.ID, hostaccounts.WordPressLiveCheckInput{ExpectedRevision: live.Revision, Source: from.Account.ID, SourceRevision: from.Account.Revision, FilesOnly: from.FilesOnly}, job.Actor); err != nil {
		unchanged(names.why(m.oldHelper(ctx, err, live.ID, from.Account.ID)))
		return
	}
	before, beforeErr := m.home(ctx, live.Domain)
	if err := m.livePhase(live.ID, LiveBackup, ""); err != nil {
		unchanged(liveNotSaved, liveNotSavedNext, technical(err.Error()))
		return
	}
	backup := m.runBackup(ctx, live, job.Actor, "Backup before a test copy is put live", BackupJob{StartedAt: m.now().UTC()})
	m.mu.Lock()
	m.site(&m.st, live.ID).LastBackup = &backup
	_ = m.save()
	m.mu.Unlock()
	m.tell(ctx, live, backup)
	if backup.Status != "succeeded" {
		why, detail := JobFailure("backup", backup.Step, backup.Detail)
		unchanged("A test copy goes live only after a backup of the website, and that backup failed. "+why, "Open Technical details for the reason. Put it right, then put the copy live again.", detail)
		return
	}
	result.Snapshot = backup.Snapshot
	if err := m.livePhase(live.ID, LiveFilling, backup.Snapshot); err != nil {
		unchanged(liveNotSaved, liveNotSavedNext, technical(err.Error()))
		return
	}
	got, err := broker.PutWordPressLive(ctx, live.ID, hostaccounts.WordPressLiveInput{ExpectedRevision: live.Revision, Source: from.Account.ID, SourceRevision: from.Account.Revision, FilesOnly: from.FilesOnly, Backup: backup.Snapshot, Reason: "Test copy put live on the website's page"}, job.Actor)
	if err != nil {
		why, next, detail := names.why(m.oldHelper(ctx, err, live.ID, from.Account.ID))
		m.backFromLive(ctx, live.ID, live.Domain, result, liveCause{why, next, detail}, backStopped)
		return
	}
	result.put(got)
	done := names.done(job.What)
	if HomeUp(before, beforeErr) {
		after, afterErr := m.homeAfter(ctx, live.Domain)
		if !HomeUp(after, afterErr) {
			m.backFromLive(ctx, live.ID, live.Domain, result, liveCause{"The copy was put live, but then the home page of " + names.live + " did not answer (" + homeWords(after, afterErr) + "), and it did before.",
				"Open " + names.copied + " and check that it works. Then put it live again.", "before: " + homeDetail(before, beforeErr) + "; after: " + homeDetail(after, afterErr)}, backStopped)
			return
		}
		done += ", and its home page answers."
	} else {
		done += ". Its home page did not answer before either (" + homeWords(before, beforeErr) + "), so it was not compared: open the website to check it."
	}
	result.Status, result.Website, result.Message = "succeeded", LivePut, done
	m.keepLive(ctx, live.ID, result)
}

// put takes over what the account broker says of a copy that is live.
func (r *LiveResult) put(got hostaccounts.WordPressLiveResult) {
	r.Version, r.UpdateDatabase, r.Unread, r.Rules = got.Version, got.UpdateDatabase, got.Unread, got.Rules
}

// keepLive ends a job whose copy is live and stays. The account broker holds
// every other backup and restore up until it knows that; when it is not told, it
// takes it for that after a few minutes.
func (m *Manager) keepLive(ctx context.Context, id string, result LiveResult) {
	_, _ = m.liveState(ctx, id, result.Snapshot, true)
	m.endLive(ctx, id, result)
}

// liveState asks how far the filling with that backup came; with keep a copy
// that is live stays.
func (m *Manager) liveState(ctx context.Context, id, snapshot string, keep bool) (hostaccounts.WordPressLiveState, error) {
	broker, ok := m.broker.(hostaccounts.WordPressLiveService)
	if !ok {
		return hostaccounts.WordPressLiveState{}, ErrNoPutLive
	}
	return broker.WordPressLiveState(ctx, id, hostaccounts.WordPressLiveStateInput{Backup: snapshot, Keep: keep}, "panel")
}

// oldHelper tells an account broker that does not know a request from a website
// that is not there: both answer that nothing was found.
func (m *Manager) oldHelper(ctx context.Context, err error, ids ...string) error {
	if !errors.Is(err, hostaccounts.ErrNotFound) {
		return err
	}
	for _, id := range ids {
		if _, e := m.account(ctx, id); e != nil {
			return err
		}
	}
	return errOldHelper
}

const (
	liveNotSaved     = "The panel could not save what it was about to do, so it did not start: it could not have put the website back after a restart."
	liveNotSavedNext = "The server's disk may be full. Make room on it, then put the copy live again."
	liveRestarted    = "The panel was restarted while the copy was being put live."
	liveAgain        = "Put the copy live again when the website is quiet."
)

// liveCause is what stopped a copy on its way, and what to do about that.
type liveCause struct{ why, next, detail string }

// Steps at which the account broker does not put a website back, whoever asks
// how often.
const (
	stepOpen   = "open"   // it is or was open, and whoever asked did not see it so
	stepGone   = "gone"   // the backup with its files is not in the storage any more
	stepKept   = "kept"   // what was kept on the server when it was closed is not there
	stepConfig = "config" // its wp-config.php is no text, so it cannot be closed
)

// refusedStep is which of them it was, or empty.
func refusedStep(err error) string {
	var failed *hostaccounts.BackupError
	if errors.As(err, &failed) && slices.Contains([]string{stepOpen, stepGone, stepKept, stepConfig}, failed.Step) {
		return failed.Step
	}
	return ""
}

// How a job comes to put a website back.
const (
	backStopped     = iota // the filling, or what came after it, went wrong
	backUnseen             // the panel was restarted, and nobody saw how the filling ended: a copy that is live stays
	backGoesOn             // the panel was restarted while it put the website back
	backAskedClosed        // somebody who saw it closed asked for it again
	backAskedOpen          // somebody who saw it open did
	backOnce               // the panel tries again by itself, one time
)

// backSeen is what the first try of a job tells the account broker of who decided
// on it. Every later one, and every one after a restart, says nothing: then an
// open website is left alone, because what came to it since that try would be lost.
func backSeen(how int) string {
	switch how {
	case backStopped:
		return hostaccounts.UndoSawFail
	case backAskedClosed:
		return hostaccounts.UndoSawClosed
	case backAskedOpen:
		return hostaccounts.UndoSawOpen
	}
	return hostaccounts.UndoUnseen
}

// backFromLive puts the live website back as it was before it was filled, and
// records how that went. It tries for a while: the website is closed until it
// works.
func (m *Manager) backFromLive(ctx context.Context, id, domain string, result LiveResult, cause liveCause, how int) {
	m.mu.Lock()
	if now := m.site(&m.st, id).Live; now != nil {
		now.Why, now.Next, now.Detail = cause.why, cause.next, cause.detail
		if how != backUnseen {
			now.Phase, now.Snapshot = LiveRestoring, result.Snapshot
		}
		// Not saved is no reason to leave the website closed: from filling a
		// restarted panel comes here too.
		_ = m.save()
	}
	m.mu.Unlock()
	result.Status, result.Version, result.UpdateDatabase, result.Unread, result.Rules, result.PutBack = "failed", "", false, false, false, false
	result.PutBackWhat, result.OnlyByHand, result.NoWayBack = "", false, false
	undone, state, err := m.undoLive(ctx, id, result.Snapshot, how)
	if errors.Is(err, errLiveStays) {
		if state.Result != nil {
			result.put(*state.Result)
		}
		m.liveStays(ctx, id, domain, result, cause.why, cause.detail, how == backUnseen)
		return
	}
	result.Next, result.Detail = cause.next, cause.detail
	if err == nil {
		result.back(domain, cause.why, undone)
		m.endLive(ctx, id, result)
		return
	}
	result.Detail = lines(cause.detail, "putting it back: "+liveDetail(err))
	if errors.Is(err, hostaccounts.ErrNotFound) {
		result.Website, result.Message, result.Next = LiveClosed, cause.why+" "+domain+" could not be put back: its hosting account is not on this server any more.", ""
		m.endLive(ctx, id, result)
		return
	}
	step := refusedStep(err)
	gone := ""
	if step == stepGone || step == stepKept {
		gone = step
	}
	m.mu.Lock()
	if now := m.site(&m.st, id).Live; now != nil {
		now.Gone = gone // saved as the job ends
	}
	m.mu.Unlock()
	// Only the website itself says whether visitors can open it.
	state, unseen := m.liveState(ctx, id, result.Snapshot, false)
	if unseen != nil {
		state = hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, Closed: true, Replaced: true, Files: true, Database: result.What == "both"}
		result.Detail = lines(result.Detail, "reading how the website is: "+liveDetail(unseen))
	}
	result.tell(domain, cause, gone, state, unseen != nil)
	if errors.Is(err, errOldHelper) && result.PutBack {
		result.Message += " The Panel helper on the server is older than the panel and cannot put it back by itself."
		result.Next = "Run the installer again on the server first. " + result.Next
	}
	if step == stepOpen && state.State == hostaccounts.LiveFilling && !state.Closed {
		switch {
		case how == backAskedOpen:
			result.Message += " Putting it back did not work this time. The reason is under Technical details."
		case state.Result != nil:
			result.Message += " It could not be put back at once, so it was left open: people may use it by now."
		default:
			result.Message += " It was opened meanwhile, so it was left as it is."
		}
	}
	if step == stepConfig && result.PutBack {
		result.Message += " Its public_html/wp-config.php is no plain text file, so it could not be closed first, and nothing was changed."
		result.Next = "Save public_html/wp-config.php as plain text (UTF-8) under Files, not as a link. " + result.Next
	}
	m.endLive(ctx, id, result)
}

// back says that a website is what it was before its copy came.
func (r *LiveResult) back(domain, why string, undone hostaccounts.WordPressLiveUndoResult) {
	r.PutBack = false
	if !undone.Restored {
		r.Website, r.Message = LiveUnchanged, why+" Nothing was changed on "+domain+"."
		return
	}
	r.Website, r.Message = LiveRestored, why+" "+backWords(domain, r.What, undone)
}

// tell says how a website is that was not put back, or not by this job. The
// reader can be its customer as well as an admin. gone is the step at which the
// Panel helper found that it cannot be put back, if it did; unseen: nobody knows
// how the website is.
func (r *LiveResult) tell(domain string, cause liveCause, gone string, state hostaccounts.WordPressLiveState, unseen bool) {
	r.Next, r.PutBack, r.PutBackWhat, r.NoWayBack, r.OnlyByHand = cause.next, false, "", false, false
	page := " on the Backups page of " + domain
	restore := "restore backup " + shortSnapshot(r.Snapshot) + " with " + liveParts(r.What) + page
	if gone == stepGone {
		restore = "restore another backup with " + liveParts(r.What) + page
	}
	// left: it is not what it was. Its own files are needed from the backup only
	// while they are not back.
	left := func(website string) {
		r.Website, r.PutBackWhat = website, "none"
		switch {
		case state.Files && state.Database:
			r.PutBackWhat = "both"
		case state.Files:
			r.PutBackWhat = "files"
		case state.Database:
			r.PutBackWhat = "database"
		}
		r.NoWayBack = gone == stepKept || gone == stepGone && state.Files
		r.PutBack = !r.NoWayBack
		if r.NoWayBack {
			r.PutBackWhat = ""
		}
	}
	instead := ""
	switch {
	case gone == stepKept:
		instead = upperFirst(restore) + ". What came to it after that backup is not in it."
	case state.Database:
		instead = "Restore Files from another backup" + page + ". Then press Put the website back here: its own database, as it was when it was closed, is kept on the server."
	default:
		instead = "Restore Files from another backup" + page + "."
	}
	why := " The backup made just before, which has its own files, is not in the backup storage any more, so it cannot be put back from here."
	if gone == stepKept {
		why = " What the server kept of it when it was closed is not there any more, so it cannot be put back from here."
	}
	switch {
	case state.State == hostaccounts.LiveUndone && state.Undone != nil:
		r.back(domain, cause.why, *state.Undone)
	case state.Closed:
		left(LiveClosed)
		r.OnlyByHand = state.SeenOpen
		r.Message = cause.why + " Then " + domain + " could not be put back, so visitors still read that it is being updated."
		if unseen {
			r.Message = cause.why + " Then " + domain + " could not be put back, and the server does not say whether visitors can open it now."
		}
		if r.NoWayBack {
			r.Message += why
			r.Next = instead
			return
		}
		switch r.PutBackWhat {
		case "both":
			r.Message += " Its own files are in the backup made just before, and its database, as it was when it was closed, is kept on the server."
		case "files":
			r.Message += " Its own files are in the backup made just before."
		case "database":
			r.Message += " It has its own files again, and its database, as it was when it was closed, is kept on the server."
		default:
			r.Message += " Nothing on it is the test copy's, so it only has to be opened."
		}
		r.Next = "The panel tries again by itself for a week. When the cause under Technical details is put right, press Put the website back."
		if r.OnlyByHand {
			r.Next = "It was open in between, so the panel does not put it back by itself. Press Put the website back: what came to it while it was open is then lost."
		}
		r.Next += " Only if that does not help, " + restore + "."
		if state.Database {
			r.Next += " Orders, comments and other entries that came in after that backup are not in it."
		}
	case state.State == hostaccounts.LiveFilling:
		left(LivePut)
		switch {
		case state.Result != nil:
			r.Message = cause.why + " " + domain + " is open, with what " + r.CopyDomain + " has."
		case state.Files && state.Database:
			r.Message = cause.why + " " + domain + " is open, but has files of " + r.CopyDomain + " that do not belong to it, or not all of its own, and its database is still the one " + r.CopyDomain + " had, or a part of it."
		case state.Files:
			r.Message = cause.why + " " + domain + " is open, but has files of " + r.CopyDomain + " that do not belong to it, or not all of its own."
		case state.Database:
			r.Message = cause.why + " " + domain + " is open and has its own files again, but its database is still the one " + r.CopyDomain + " had, or a part of it."
		default:
			r.Message = cause.why + " Nothing on " + domain + " is the test copy's, but its wp-config.php is missing, so its WordPress does not run."
		}
		switch {
		case r.NoWayBack:
			r.Message += why
			r.Next = instead
		case state.Files:
			r.Next = "Press Put the website back. What came to it since it opened again is then lost."
		case state.Database:
			r.Next = "Press Put the website back: its own database comes back as it was when the website was closed, and what came in since it opened again is lost."
		default:
			r.Next = "Press Put the website back: its own wp-config.php comes back, and nothing else is changed."
		}
		r.Next += " Or press Keep it as it is. If you press neither, it stays as it is after 30 days."
	case state.State == hostaccounts.LiveDone:
		left(LivePut)
		r.Message = cause.why + " Then " + domain + " could not be put back. It is open, with what " + r.CopyDomain + " has."
		r.Next = "Open " + domain + " and check it. To go back, press Put the website back soon, or later " + restore + ". What came to it since then is lost."
		if r.NoWayBack {
			r.Message += why
			r.Next = "Open " + domain + " and check it. To go back, " + restore + ". What came to it after that backup is then lost. Or press Keep it as it is."
		}
	case state.State == hostaccounts.LiveKept && state.Result == nil:
		r.Website = LivePut
		r.Message = cause.why + " " + domain + " is open and stays as it is now. It was not put back."
		r.Next = "To go back, " + restore + ". What came to it after that backup is then lost."
	case state.State == hostaccounts.LiveKept:
		r.Website = LivePut
		r.Message = cause.why + " " + domain + " is open, with what " + r.CopyDomain + " has, and stays like that."
		r.Next = "Open " + domain + " and check it. To go back, " + restore + ". What came to it after that backup is then lost."
	default:
		r.Website, r.Message = LiveUnchanged, cause.why+" Nothing was replaced on "+domain+", and visitors can open it."
	}
}

// liveParts is what to choose on the Backups page for a job's what.
func liveParts(what string) string {
	if what == "files" {
		return "Files"
	}
	return "Files and database"
}

// liveStays ends a job whose copy is live and is not put back by itself: the
// panel was restarted before it saw how the filling ended, or going back came
// too late.
func (m *Manager) liveStays(ctx context.Context, id, domain string, result LiveResult, why, detail string, resumed bool) {
	names := liveNames{live: domain, copied: result.CopyDomain}
	result.Website, result.Message, result.Detail = LivePut, names.done(result.What), detail
	after, err := m.homeAfter(ctx, domain)
	switch {
	case HomeUp(after, err):
		result.Status = "succeeded"
		result.Message += ", and its home page answers."
	case resumed:
		result.Message += ", but its home page does not answer (" + homeWords(after, err) + "). The panel was restarted meanwhile, so it cannot tell whether the page answered before, and left the website as it is."
	default:
		result.Message = why + " It was too late to put " + domain + " back by itself, so what " + names.copied + " has stays live."
	}
	if result.Status != "succeeded" {
		result.Next = "Open " + domain + " and check it. To go back, restore backup " + shortSnapshot(result.Snapshot) + " with " + liveParts(result.What) + " on its Backups page. What came to it after that backup is then lost."
		result.Detail = lines(detail, "home page: "+homeDetail(after, err))
	}
	m.keepLive(ctx, id, result)
}

// backWords says that a website was put back, and from when on something of it
// is lost, if anything is.
func backWords(domain, what string, undone hostaccounts.WordPressLiveUndoResult) string {
	files := "Files that were added or changed"
	if what == "files" {
		files += " outside the uploads folder"
	}
	lost := ""
	switch undone.ByRestore {
	case "both":
		return domain + " was restored from a backup, and is open again."
	case "files":
		lost += " Its files are those of the backup that was restored before: what was added or changed after that backup is not there."
	case "database":
		lost += " Its database is that of the backup that was restored before: orders, comments and other entries that came in after that backup are not in it."
	}
	if undone.FilesFrom != nil {
		lost += " " + files + " on it from " + liveTime(*undone.FilesFrom) + " on are lost."
	}
	if undone.DatabaseFrom != nil {
		lost += " Orders, comments and other entries that came in from " + liveTime(*undone.DatabaseFrom) + " on are lost."
	}
	if lost == "" {
		return domain + " is open again as it was, and nothing of it is lost."
	}
	return domain + " was put back as it was before." + lost
}

// liveTime is a time in a sentence. The panel does not know the reader's zone.
func liveTime(at time.Time) string { return at.UTC().Format("2 Jan 2006, 15:04 UTC") }

func lowerFirst(s string) string { return strings.ToLower(s[:1]) + s[1:] }
func upperFirst(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// liveDetail is an error for Technical details.
func liveDetail(err error) string {
	var stopped *hostaccounts.WordPressCopyError
	if errors.As(err, &stopped) {
		return strings.TrimSuffix(stopped.Reason+": "+technical(stopped.Detail), ": ")
	}
	_, step, detail := Explain(err, "restore")
	if step != "" {
		detail = lines("step: "+step, technical(detail))
	}
	return detail
}

// shortSnapshot is a backup's id as the Backups page shows it.
func shortSnapshot(id string) string { return id[:min(len(id), 8)] }

// undoLive asks for the website to be put back until it is, or until nothing
// speaks for another try; with backOnce one time. Only the first try can close an
// open website (backSeen). Restored is false when nothing had been changed. It
// answers errLiveStays, with the state, for a copy that stays live; with backUnseen
// that is every copy that is live.
func (m *Manager) undoLive(ctx context.Context, id, snapshot string, how int) (undone hostaccounts.WordPressLiveUndoResult, state hostaccounts.WordPressLiveState, err error) {
	broker, ok := m.broker.(hostaccounts.WordPressLiveService)
	if !ok {
		return undone, state, ErrNoPutLive
	}
	// stays: the copy is live. An error of the website itself says that it is not.
	stays := func() (bool, error) {
		state, err = m.liveState(ctx, id, snapshot, false)
		var ofWebsite *hostaccounts.WordPressCopyError
		if errors.As(err, &ofWebsite) || errors.Is(err, hostaccounts.ErrNotFound) {
			return false, nil
		}
		return err == nil && (state.State == hostaccounts.LiveKept || how == backUnseen && state.State == hostaccounts.LiveDone), err
	}
	wait, busyWait := m.liveWait(liveUndoFor), m.liveWait(liveBusyFor)
	same, last := 0, ""
	before := error(nil) // of the try before
	for seen := backSeen(how); ; seen = hostaccounts.UndoUnseen {
		known := error(nil)
		if how == backUnseen {
			var is bool
			if is, known = stays(); is {
				return undone, state, errLiveStays
			}
		}
		if err = known; err == nil {
			var account hostaccounts.Account
			if account, err = m.account(ctx, id); err == nil {
				undone, err = broker.UndoWordPressLive(ctx, id, hostaccounts.WordPressLiveUndoInput{ExpectedRevision: account.Revision, Backup: snapshot, Seen: seen, Reason: "Website put back after its test copy could not be put live"}, "panel")
				if err == nil {
					return undone, state, nil
				}
				err = m.oldHelper(ctx, err, id)
			}
		}
		if errors.Is(err, hostaccounts.ErrNotFound) || errors.Is(err, hostaccounts.ErrInvalid) || errors.Is(err, errOldHelper) || refusedStep(err) != "" {
			if before != nil && refusedStep(err) == stepOpen {
				// Why it is not back is what stopped that one.
				err = &hostaccounts.BackupError{Step: stepOpen, Detail: strings.ReplaceAll(liveDetail(before), "\n", ", ")}
			}
			return undone, state, err
		}
		before = err
		next := wait
		if errors.Is(err, hostaccounts.ErrConflict) {
			// It is busy, maybe with an earlier try that goes on without us, or
			// it is too late.
			busy := err
			if is, _ := stays(); is {
				return undone, state, errLiveStays
			}
			if err == nil && state.Busy {
				next = busyWait
			}
			err = busy
		}
		if how == backOnce {
			return undone, state, err
		}
		if !canPass(err) {
			if now := liveDetail(err); now == last {
				same++
			} else {
				same, last = 1, now
			}
			if same >= liveUndoSame {
				return undone, state, err
			}
		}
		if !next(ctx) {
			return undone, state, err
		}
	}
}

// canPass: a failure that only time or somebody else ends, however often it is
// the same. The backup storage is the usual one, and a Panel helper that does not
// answer. What a step of the website itself says does not pass by itself, nor
// does a backup that is not there, which the helper says in a sentence.
func canPass(err error) bool {
	var failed *hostaccounts.BackupError
	var stopped *hostaccounts.WordPressCopyError
	switch {
	case errors.As(err, &stopped):
		return false
	case errors.As(err, &failed):
		return slices.Contains([]string{"connect", "target", "password", "repository", "restore", "wait"}, failed.Step) || failed.Step == "snapshot" && !human(failed.Detail)
	}
	return true
}

// account is a hosting account as it is now.
func (m *Manager) account(ctx context.Context, id string) (hostaccounts.Account, error) {
	accounts, err := m.broker.List(ctx)
	if err != nil {
		return hostaccounts.Account{}, err
	}
	for _, a := range accounts {
		if a.ID == id {
			return a, nil
		}
	}
	return hostaccounts.Account{}, hostaccounts.ErrNotFound
}

// ResumeLive ends what a panel that stopped left: a website that was being
// filled is put back in the background, unless its copy is live by then, and a
// job that had changed nothing yet is recorded as one. Call it once, before anything else
// can start a job.
func (m *Manager) ResumeLive() {
	m.mu.Lock()
	left := map[string]liveState{}
	for id, s := range m.st.Sites {
		if s == nil || s.Live == nil || s.Live.Ended {
			continue
		}
		left[id] = *s.Live
		job := BackupJob{Kind: "live", StartedAt: s.Live.StartedAt, Actor: s.Live.By}
		m.running[id], m.running[s.Live.Copy] = job, job
	}
	m.mu.Unlock()
	for id, job := range left {
		m.jobs.Add(1)
		go func() {
			defer m.jobs.Done()
			result := job.result()
			if job.Phase == LiveChecking || job.Phase == LiveBackup {
				result.Message, result.Next = liveRestarted+" Nothing was changed on "+job.Domain+".", liveAgain
				m.endLive(context.Background(), id, result)
				return
			}
			how, cause := backGoesOn, liveCause{job.Why, job.Next, job.Detail}
			if job.Phase == LiveFilling {
				how = backUnseen
			}
			if cause.why == "" {
				cause.why, cause.next = liveRestarted, liveAgain
			}
			m.backFromLive(context.Background(), id, job.Domain, result, cause, how)
		}()
	}
}

// result begins what is told of a job that did not end well.
func (l liveState) result() LiveResult {
	return LiveResult{Status: "failed", Website: LiveUnchanged, StartedAt: l.StartedAt, Copy: l.Copy, CopyDomain: l.CopyDomain, What: l.What, Snapshot: l.Snapshot}
}

// sizeText is a number of bytes in the words the panel shows a person.
func sizeText(n uint64) string { return plans.SizeText(int64((n + 1<<20 - 1) >> 20)) }

// liveNames puts a refusal into words.
type liveNames struct{ live, copied string }

// done begins the sentence about a copy that is live.
func (n liveNames) done(what string) string {
	if what == "files" {
		return "The files of " + n.copied + " are live at " + n.live + " now, with the database and uploads it had"
	}
	return n.copied + " is live at " + n.live + " now"
}

// why is what stopped a copy on its way, why, and what to do next. Whoever has
// both websites reads it as well as an admin.
func (n liveNames) why(err error) (why, next, detail string) {
	var failed *hostaccounts.WordPressCopyError
	var backup *hostaccounts.BackupError
	switch {
	case errors.As(err, &failed):
		why, next = n.reason(failed)
		return why, next, liveDetail(err)
	case errors.As(err, &backup):
		return "The server could not use the backup storage.", "Ask whoever runs this server to check the backup storage, then put the copy live again.", liveDetail(err)
	case errors.Is(err, hostaccounts.ErrConflict):
		return "One of the two websites was busy, for example with a job of the file manager, or was changed after the page was loaded.", "Wait for that to finish, reload the page and try again.", "account service: " + technical(err.Error())
	case errors.Is(err, hostaccounts.ErrInvalid):
		return "The server refused the request as invalid.", "Reload the page and try again. If it says so again, the panel and the Panel helper may be different versions: run the installer again.", "account service: " + technical(err.Error())
	case errors.Is(err, hostaccounts.ErrNotFound):
		return "One of the two websites was not found on this server.", "Reload the page to see the websites there are.", "account service: " + technical(err.Error())
	case errors.Is(err, errOldHelper):
		return "The Panel helper on the server is older than the panel and cannot put a test copy live.", "Run the installer again on the server, then put the copy live again.", technical(err.Error())
	case errors.Is(err, hostaccounts.ErrBusy):
		return "The server was busy with other work and did not get to this in time.", "Wait a few minutes, then put the copy live again.", "account service: " + technical(err.Error())
	case errors.Is(err, hostaccounts.ErrRecovery):
		return "The server has an unfinished change that must be checked first.", "Whoever runs this server can see it in the Panel helper's log (journalctl -u sifruno-broker).", "account service: " + technical(err.Error())
	case errors.Is(err, hostaccounts.ErrUnavailable):
		return "The server's WordPress and database tools could not run.", "Run the installer again on the server, then put the copy live again.", "account service: " + technical(err.Error())
	}
	return "The server stopped answering while the copy was put live.", liveAgain, technical(err.Error())
}

// reason is why the account service did not put the copy live.
func (n liveNames) reason(f *hostaccounts.WordPressCopyError) (why, next string) {
	about := n.copied
	if f.Live {
		about = n.live
	}
	const again = "then put the copy live again."
	switch f.Reason {
	case hostaccounts.CopyNotWordPress:
		return "There is no WordPress in public_html of " + about + ".", "Both websites must have their WordPress in public_html itself. Put it back there, " + again
	case hostaccounts.CopyConfig:
		return "The wp-config.php of " + about + " is not a plain file in public_html, or works out its database settings or keys instead of naming them.", "Write the database settings and the keys into public_html/wp-config.php as plain text, as WordPress does, " + again
	case hostaccounts.CopyMultisite:
		return about + " is a network of websites (WordPress multisite), and a network cannot be put live this way.", "Make the change on the live website itself, after a backup."
	case hostaccounts.CopyStart:
		return "The WordPress of " + about + " stopped with an error when it was asked about itself.", "Open Technical details for the error. Put it right on " + about + ", " + again
	case hostaccounts.CopySlow:
		return "The WordPress of " + about + " did not answer within a minute.", "Try again when the website is less busy."
	case hostaccounts.CopyPlace:
		// The Panel helper names the link from the website's home on.
		if at, ok := strings.CutPrefix(f.Detail, "public_html/"); ok {
			return "The uploads folder of " + about + ", or something in it, is a link that leads elsewhere: " + technical(at) + ". With Files only, files behind it could be lost.", "Put the files themselves where the link is, " + again
		}
		return "The plugins, themes or uploads of " + about + " are not in its public_html, or are behind a link.", "Put them into wp-content, " + again
	case hostaccounts.CopyDatabase:
		return "The database that " + about + " uses is not one of its own on this server.", "Check DB_NAME and DB_HOST in public_html/wp-config.php, " + again
	case hostaccounts.CopyObjects:
		what := f.Detail
		if what == "" {
			what = "views, triggers, routines or events"
		}
		return "The database of " + about + " has " + what + ", which cannot be taken along.", "Choose Files only, or remove them if the website does not need them, " + again
	case hostaccounts.CopyContainer:
		return "An app in a container answers for " + about + ", not its WordPress.", "Only a website that the web server serves itself can be put live this way."
	case hostaccounts.CopyPasswords:
		return "A folder of " + about + " asks for a password that came from the server the website was moved from, and it would not work on the live website.", "Protect the folder on the website's Protection page instead, " + again
	case hostaccounts.CopyPlanSpace:
		return "The copy's files take " + sizeText(f.Need) + ", and only " + sizeText(f.Free) + " of the disk limit of " + n.live + " are left for them beside what stays of it, such as its mail and other folders.", "Delete files that " + n.live + " or the copy does not need, or put " + n.live + " on a plan with more disk. Then put the copy live again."
	case hostaccounts.CopyServerSpace:
		if f.Need == 0 {
			return "The server's disk had too little room.", "Make room on the server, " + again
		}
		return "Putting the copy live needs " + sizeText(f.Need) + " free on the server, so that the website can also be put back, and " + sizeText(f.Free) + " can be used.", "Make room on the server, " + again
	case hostaccounts.CopyBackup:
		return "The backup made just before could not be used to put " + n.live + " back: it is not of this website, or lacks its database.", "Use Back up now on the Backups page of " + n.live + " and check that it lists the database, " + again
	case hostaccounts.CopyAddress:
		return "The WordPress of " + n.live + " says it is at another address than this website has here.", "Open Technical details for the address. Put it right in WordPress under Settings, General, or add the domain to the website, " + again
	case hostaccounts.CopyPrefix:
		return "The two websites name their database tables differently ($table_prefix in wp-config.php).", "Choose Files only, or make a new test copy and change that one."
	case hostaccounts.CopyLocked:
		return "A folder of " + about + " does not let the website itself change what is in it: " + f.Detail + ".", "Give the folder the access rights 755 under Files, " + again
	case hostaccounts.CopyOlder:
		return "The WordPress of " + n.copied + " is older than the live website's database, so its files alone would not work with it.", "Update WordPress on " + n.copied + ", " + again
	case hostaccounts.CopyWait:
		return "Other backups or restores ran on this server for an hour, and a copy goes live only when none does.", "Put the copy live again when they have ended."
	case hostaccounts.CopyClear:
		return "The old files of " + n.live + " could not be taken away.", "Open Technical details for the reason. Put it right, " + again
	case hostaccounts.CopyClose:
		return n.live + " could not be closed to visitors with its protected folders and blocked addresses in place.", "Open Technical details for the reason, " + again
	case hostaccounts.CopyDump, hostaccounts.CopyLoad:
		return "The database of " + n.copied + " could not be put into " + n.live + ".", "Open Technical details for the database server's own words. Put the cause right, " + again
	case hostaccounts.CopyFiles:
		return "The files of " + n.copied + " could not be put into " + n.live + ".", "The website may be out of disk space. Open Technical details for the reason, put it right, " + again
	case hostaccounts.CopySettings:
		return "The wp-config.php of " + n.live + " could not be written.", "The website may be out of disk space. Make room, " + again
	case hostaccounts.CopyAddresses:
		return "The copy's address could not be changed to " + n.live + " in the database.", "Open Technical details for the reason. Put it right, " + again
	case hostaccounts.CopySlowRun:
		return "WordPress took longer than 15 minutes for one step, so it was stopped. Code in wp-content/mu-plugins or wp-config.php can keep a step from ending, and so can a very large table.", "Look there on " + n.copied + ", empty large tables it does not need, such as old logs, " + again
	case hostaccounts.CopySlowDump:
		return "Reading the database of " + n.copied + " stopped on one table: something kept it locked, or it took too long to read.", "Try again after a few minutes, when the website is less busy."
	case hostaccounts.CopyTooLong:
		return "It took longer than 3 hours, the most it may take.", "Delete files the copy does not need, such as old backups in wp-content, or try when the server is less busy. Then put the copy live again."
	case hostaccounts.CopyCheck:
		return "With the copy's files, WordPress did not answer as " + n.live + " on its own address and database.", "Open Technical details for what it answered. A plugin in wp-content/mu-plugins or code in wp-config.php of " + n.copied + " can be the cause."
	}
	return "The web server could not take the copy's files and rules.", "Open Technical details for the reason. Put it right, " + strings.TrimSpace(again)
}
