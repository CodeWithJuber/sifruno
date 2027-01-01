package sitebackups

import (
	"context"
	"errors"
	"strings"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/plans"
)

// A WordPress test copy put live (hostaccounts.WordPressLiveService): the
// website it was made of is filled from it. The job looks first whether that
// can work, backs the live website up, fills it, and asks for its home page.
// Whatever stops it after the backup, also a panel that restarts in the middle,
// the job itself puts the website back from that backup. Both websites are busy
// until it ends, so no other job here runs on either.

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
	LiveClosed    = "closed"    // it answers visitors 503, and could not be put back
)

// LiveCopy is the test copy and what of it goes live.
type LiveCopy struct {
	Account hostaccounts.Account
	// FilesOnly leaves the live website's database and uploads alone.
	FilesOnly bool
}

// LiveJob is a job that puts a copy live, while it runs.
type LiveJob struct {
	Phase      string    `json:"phase" enum:"checking,backup,filling,restoring" doc:"checking: both websites are looked at. backup: the live website is backed up; nothing has changed. filling: it is filled from the copy and answers 503. restoring: that stopped, and it is put back from the backup."`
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
	Website    string    `json:"website" enum:"live,unchanged,restored,closed" doc:"How the live website is now. live: the copy is live. unchanged: nothing was changed. restored: it was put back from the backup. closed: it could not be put back, and answers visitors 503 until a backup is restored."`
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
	// For a job that succeeded.
	UpdateDatabase bool `json:"update_database,omitempty" doc:"WordPress asks for an update of its database at the next sign-in to wp-admin."`
	Unread         bool `json:"unread,omitempty" doc:"Some saved settings could not be read while the addresses were changed, so they may still name the copy."`
	Rules          bool `json:"rules,omitempty" doc:"The copy's .htaccess rules are live now, beside the website's own protected folders."`
}

// liveState is a job in the state file, so that a panel that restarts can put
// the website back. Closed: that was tried and failed, and no job tries again.
type liveState struct {
	LiveJob
	Domain string `json:"domain"` // the live website's
	By     string `json:"by"`
	Closed bool   `json:"closed,omitempty"`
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
	// was not put back: a backup of it now would hold half of each.
	ErrStillClosed = errors.New("this website is still closed after a test copy that could not be put live")
)

// liveWaits are the waits between tries to put a website back; the last one
// repeats until liveUndoFor has passed. The backup storage can be out of reach
// for a while, and the Panel helper can be restarting or still stopping.
var liveWaits = []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}

const liveUndoFor = time.Hour

// liveUndoSame is how often the same failure of one of the steps is believed
// to be one that can pass.
const liveUndoSame = 3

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
	if s.Live != nil && !s.Live.Closed {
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

// endLive records how a job ended. A website that is still closed keeps its
// job, so the panel remembers what it is waiting for.
func (m *Manager) endLive(id string, result LiveResult) {
	result.FinishedAt = m.now().UTC()
	m.end(id, func(st *state) {
		s := m.site(st, id)
		delete(m.running, result.Copy)
		s.LastLive = &result
		if result.Website != LiveClosed {
			s.Live = nil
		} else if s.Live != nil {
			s.Live.Closed = true
		}
	})
}

func (m *Manager) putLive(ctx context.Context, live hostaccounts.Account, from LiveCopy, job LiveJob) {
	broker := m.broker.(hostaccounts.WordPressLiveService)
	names := liveNames{live: live.Domain, copied: from.Account.Domain}
	result := LiveResult{Status: "failed", Website: LiveUnchanged, StartedAt: job.StartedAt, Copy: job.Copy, CopyDomain: job.CopyDomain, What: job.What}
	unchanged := func(why, next, detail string) {
		result.Message, result.Next, result.Detail = why+" Nothing was changed on "+live.Domain+".", next, detail
		m.endLive(live.ID, result)
	}
	if _, err := broker.CheckWordPressLive(ctx, live.ID, hostaccounts.WordPressLiveCheckInput{ExpectedRevision: live.Revision, Source: from.Account.ID, SourceRevision: from.Account.Revision, FilesOnly: from.FilesOnly}, job.Actor); err != nil {
		unchanged(names.why(err))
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
		why, next, detail := names.why(err)
		m.backFromLive(ctx, live.ID, live.Domain, result, why, next, detail)
		return
	}
	result.Version, result.UpdateDatabase, result.Unread, result.Rules = got.Version, got.UpdateDatabase, got.Unread, got.Rules
	done := names.copied + " is live at " + names.live + " now"
	if job.What == "files" {
		done = "The files of " + names.copied + " are live at " + names.live + " now, with the database and uploads it had"
	}
	if HomeUp(before, beforeErr) {
		after, afterErr := m.homeAfter(ctx, live.Domain)
		if !HomeUp(after, afterErr) {
			m.backFromLive(ctx, live.ID, live.Domain, result, "The copy was put live, but then the home page of "+names.live+" did not answer ("+homeWords(after, afterErr)+"), and it did before.",
				"Open "+names.copied+" and check that it works. Then put it live again.", "before: "+homeDetail(before, beforeErr)+"; after: "+homeDetail(after, afterErr))
			return
		}
		done += ", and its home page answers."
	} else {
		done += ". Its home page did not answer before either (" + homeWords(before, beforeErr) + "), so it was not compared: open the website to check it."
	}
	result.Status, result.Website, result.Message = "succeeded", LivePut, done
	m.endLive(live.ID, result)
}

const (
	liveNotSaved     = "The panel could not save what it was about to do, so it did not start: it could not have put the website back after a restart."
	liveNotSavedNext = "The server's disk may be full. Make room on it, then put the copy live again."
	liveRestarted    = "The panel was restarted while the copy was being put live."
	liveAgain        = "Put the copy live again when the website is quiet."
)

// backFromLive puts the live website back from the backup made before it was
// filled, and records how that went. It tries for a while: the website is closed
// until it works.
func (m *Manager) backFromLive(ctx context.Context, id, domain string, result LiveResult, why, next, detail string) {
	// Not saved is no reason to leave the website closed: from filling a
	// restarted panel comes here too.
	_ = m.livePhase(id, LiveRestoring, result.Snapshot)
	result.Status, result.Version, result.UpdateDatabase, result.Unread, result.Rules = "failed", "", false, false, false
	restored, err := m.undoLive(ctx, id, result.Snapshot)
	switch {
	case err == nil && restored:
		result.Website, result.Message, result.Next, result.Detail = LiveRestored, why+" "+domain+" was put back as it was just before, from the backup made for that.", next, detail
	case err == nil:
		result.Website, result.Message, result.Next, result.Detail = LiveUnchanged, why+" Nothing was changed on "+domain+".", next, detail
	case errors.Is(err, hostaccounts.ErrNotFound):
		result.Website, result.Message, result.Detail = LiveClosed, why+" "+domain+" could not be put back: its hosting account is not on this server any more.", lines(detail, liveDetail(err))
	default:
		what := "Files and database"
		if result.What == "files" {
			what = "Files"
		}
		result.Website = LiveClosed
		result.Message = why + " Then " + domain + " could not be put back from the backup made just before, so visitors still read that it is being updated. That backup has the website as it was: " + shortSnapshot(result.Snapshot) + "."
		result.Next = "On the Backups page of " + domain + ", restore backup " + shortSnapshot(result.Snapshot) + " with " + what + ". That opens the website again."
		result.Detail = lines(detail, "putting it back: "+liveDetail(err))
	}
	m.endLive(id, result)
}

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
// speaks for another try. restored is false when nothing had been changed.
func (m *Manager) undoLive(ctx context.Context, id, snapshot string) (restored bool, err error) {
	broker, ok := m.broker.(hostaccounts.WordPressLiveService)
	if !ok {
		return false, ErrNoPutLive
	}
	waits := m.liveWaits
	if len(waits) == 0 {
		waits = liveWaits
	}
	var waited time.Duration
	same, last := 0, ""
	for try := 0; ; try++ {
		var account hostaccounts.Account
		if account, err = m.account(ctx, id); err == nil {
			var got hostaccounts.WordPressLiveUndoResult
			if got, err = broker.UndoWordPressLive(ctx, id, hostaccounts.WordPressLiveUndoInput{ExpectedRevision: account.Revision, Backup: snapshot, Reason: "Website put back after its test copy could not be put live"}, "panel"); err == nil {
				return got.Restored, nil
			}
		}
		if errors.Is(err, hostaccounts.ErrNotFound) || errors.Is(err, hostaccounts.ErrInvalid) {
			return false, err
		}
		// A step that fails the same way again and again will not pass by
		// itself. The storage being out of reach can.
		var failed *hostaccounts.BackupError
		var stopped *hostaccounts.WordPressCopyError
		if errors.As(err, &stopped) || errors.As(err, &failed) && failed.Step != "connect" {
			if now := liveDetail(err); now == last {
				same++
			} else {
				same, last = 1, now
			}
			if same >= liveUndoSame {
				return false, err
			}
		}
		wait := waits[min(try, len(waits)-1)]
		if waited >= liveUndoFor {
			return false, err
		}
		waited += max(wait, time.Second)
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(wait):
		}
	}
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
// filled is put back from its backup in the background, and a job that had
// changed nothing yet is recorded as one. Call it once, before anything else
// can start a job.
func (m *Manager) ResumeLive() {
	m.mu.Lock()
	left := map[string]liveState{}
	for id, s := range m.st.Sites {
		if s == nil || s.Live == nil || s.Live.Closed {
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
			result := LiveResult{Status: "failed", Website: LiveUnchanged, StartedAt: job.StartedAt, Copy: job.Copy, CopyDomain: job.CopyDomain, What: job.What, Snapshot: job.Snapshot}
			if job.Phase == LiveChecking || job.Phase == LiveBackup {
				result.Message, result.Next = liveRestarted+" Nothing was changed on "+job.Domain+".", liveAgain
				m.endLive(id, result)
				return
			}
			m.backFromLive(context.Background(), id, job.Domain, result, liveRestarted, liveAgain, "")
		}()
	}
}

// liveOpened forgets the last copy that was put live, or was to be: the
// website's files were restored from a backup, and with them the wp-config.php
// that opens a closed one. The caller holds mu.
func (s *siteState) liveOpened(what string) {
	if what != "files" && what != "both" {
		return
	}
	s.LastLive = nil
	if s.Live != nil && s.Live.Closed {
		s.Live = nil
	}
}

// sizeText is a number of bytes in the words the panel shows a person.
func sizeText(n uint64) string { return plans.SizeText(int64((n + 1<<20 - 1) >> 20)) }

// liveNames puts a refusal into words.
type liveNames struct{ live, copied string }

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
		return "One of the two websites was busy, or was changed after the page was loaded.", "Reload the page and try again in a few minutes.", "account service: " + technical(err.Error())
	case errors.Is(err, hostaccounts.ErrInvalid):
		return "The server refused the request as invalid.", "Reload the page and try again. If it says so again, the panel and the Panel helper may be different versions: run the installer again.", "account service: " + technical(err.Error())
	case errors.Is(err, hostaccounts.ErrNotFound):
		return "One of the two websites was not found on this server, or the Panel helper is older than the panel.", "Reload the page to see the websites there are. If both are there, run the installer again.", "account service: " + technical(err.Error())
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
		return "The files take " + sizeText(f.Need) + ", and the disk limit of " + n.live + " is " + sizeText(f.Free) + ".", "Delete files the copy does not need, or put " + n.live + " on a plan with more disk. Then put the copy live again."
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
	case hostaccounts.CopyClear:
		return "The old files of " + n.live + " could not be taken away.", "Open Technical details for the reason. Put it right, " + again
	case hostaccounts.CopyClose:
		return "The protected folders and blocked addresses could not be kept in place on " + n.live + ", and it is not made open.", "Open Technical details for the reason, " + again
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
