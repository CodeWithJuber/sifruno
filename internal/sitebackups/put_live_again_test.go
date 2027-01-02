package sitebackups

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

var (
	// storageAway is what the account broker says when ssh cannot reach the
	// storage while it looks for the backup.
	storageAway = &hostaccounts.BackupError{Step: "snapshot", Detail: "ssh: connect to host b.example port 22: Connection timed out"}
	noTurn      = &hostaccounts.BackupError{Step: "wait", Detail: "Another backup or restore on this server was still running."}
)

// leftClosed is a manager with a website that a job could not put back.
func leftClosed(t *testing.T) (*liveBroker, *Manager, hostaccounts.Account, LiveCopy) {
	t.Helper()
	full := &hostaccounts.BackupError{Step: "space", Detail: "disk full"}
	b := &liveBroker{fakeBroker: &fakeBroker{configured: true}, putErr: &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyFiles}, undoErrs: slices.Repeat([]error{full}, liveUndoSame)}
	home, _ := homes(200)
	m, live, from := liveManager(t, b, home)
	if r := started(t, m, live, from); r.Website != LiveClosed || !r.PutBack {
		t.Fatalf("%+v", r)
	}
	b.undoIn = nil
	return b, m, live, from
}

// The storage is away for longer than a few tries: that is no reason to give up.
func TestPutLiveWaitsForTheStorage(t *testing.T) {
	for _, away := range []*hostaccounts.BackupError{storageAway, {Step: "restore", Detail: "Fatal: connection lost"}, {Step: "repository"}, {Step: "connect"}, noTurn} {
		b := &liveBroker{fakeBroker: &fakeBroker{configured: true}, putErr: &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyFiles}, undoErrs: slices.Repeat([]error{away}, 40)}
		home, _ := homes(200)
		m, live, from := liveManager(t, b, home)
		if r := started(t, m, live, from); r.Website != LiveRestored || len(b.undoIn) != 41 {
			t.Errorf("%s: %d tries, %+v", away.Step, len(b.undoIn), r)
		}
	}
	// A backup that is not there does not come back.
	gone := &hostaccounts.BackupError{Step: "snapshot", Detail: "That backup is not in the storage any more."}
	b := &liveBroker{fakeBroker: &fakeBroker{configured: true}, putErr: &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyFiles}, undoErrs: slices.Repeat([]error{gone}, 40)}
	home, _ := homes(200)
	m, live, from := liveManager(t, b, home)
	if r := started(t, m, live, from); r.Website != LiveClosed || len(b.undoIn) != liveUndoSame {
		t.Errorf("%d tries, %+v", len(b.undoIn), r)
	}
}

// An earlier try goes on in the helper for hours: it is waited for.
func TestPutLiveWaitsForAnUndoThatGoesOn(t *testing.T) {
	b := &liveBroker{fakeBroker: &fakeBroker{configured: true}, putErr: errors.New("socket closed"), undoErrs: slices.Repeat([]error{hostaccounts.ErrConflict}, 4000)}
	b.tells = &hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, Closed: true, Replaced: true, Files: true, Busy: true}
	home, _ := homes(200)
	m, live, from := liveManager(t, b, home)
	if r := started(t, m, live, from); r.Website != LiveRestored || len(b.undoIn) != 4001 {
		t.Errorf("%d tries, %+v", len(b.undoIn), r)
	}
}

// What is told of a closed website follows what it is.
func TestLiveDueCorrectsWhatIsTold(t *testing.T) {
	at := time.Date(2026, 12, 30, 8, 15, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		state   hostaccounts.WordPressLiveState
		website string
		says    string
		left    bool // it can still be put back
	}{
		"put back by an earlier try": {hostaccounts.WordPressLiveState{State: hostaccounts.LiveUndone, Undone: &hostaccounts.WordPressLiveUndoResult{Restored: true, DatabaseFrom: &at}}, LiveRestored, "from 30 Dec 2026, 08:15 UTC on are lost", false},
		"restored without the panel": {hostaccounts.WordPressLiveState{State: hostaccounts.LiveUndone, Undone: &hostaccounts.WordPressLiveUndoResult{Restored: true, ByRestore: "both"}}, LiveRestored, "was restored from a backup", false},
		"its files alone are back":   {hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, Replaced: true, Database: true}, LivePut, "its database is still the one", true},
		"opened by hand, in full":    {hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, SeenOpen: true, Replaced: true, Files: true, Database: true}, LivePut, "not all of its own, and its database is still the one", true},
		"its wp-config.php is gone":  {hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, SeenOpen: true}, LivePut, "its wp-config.php is missing", true},
		"it was said to stay":        {hostaccounts.WordPressLiveState{State: hostaccounts.LiveKept, Replaced: true}, LivePut, "stays as it is now", false},
		"opened by hand":             {hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, Replaced: true, Files: true}, LivePut, "is open, but has files of", true},
		"it stays":                   {hostaccounts.WordPressLiveState{State: hostaccounts.LiveKept, Replaced: true, Result: &hostaccounts.WordPressLiveResult{Version: "6.9"}}, LivePut, "stays like that", false},
		"it is closed still":         {hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, Closed: true, Replaced: true, Files: true, Database: true}, LiveClosed, "visitors still read", true},
		"it never began":             {hostaccounts.WordPressLiveState{}, LiveUnchanged, "Nothing was replaced", false},
	} {
		b, m, live, from := leftClosed(t)
		b.tells = &tc.state
		m.LiveDue(context.Background(), time.Now())
		m.Wait()
		r := m.Live(live.ID).Last
		if r == nil || r.Website != tc.website || !strings.Contains(r.Message, tc.says) || r.PutBack != tc.left || len(b.undoIn) != 0 {
			t.Errorf("%s: %d tries, %+v", name, len(b.undoIn), r)
		}
		again := openLive(t, m.path, b, m.home)
		if got := again.Live(live.ID).Last; *got != *r {
			t.Errorf("%s: on the disk: %+v", name, got)
		}
		if _, err := m.PutLive(live, from, "admin"); errors.Is(err, ErrStillClosed) != tc.left {
			t.Errorf("%s: another copy: %v", name, err)
		}
		m.Wait()
	}
}

// A closed website is put back as soon as that works, without anybody asking; an
// open one is not touched, and neither is one the helper has at that moment.
func TestLiveDueTriesAgain(t *testing.T) {
	b, m, live, _ := leftClosed(t)
	b.undoErrs = []error{storageAway, storageAway}
	look := func(after time.Duration) int {
		m.LiveDue(context.Background(), m.now().Add(after))
		m.Wait()
		return len(b.undoIn)
	}
	if n := look(time.Minute); n != 0 {
		t.Errorf("after a minute: %d tries", n)
	}
	b.tells = &hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, Closed: true, Replaced: true, Busy: true}
	if n := look(16 * time.Minute); n != 0 {
		t.Errorf("while the helper has it: %d tries", n)
	}
	b.tells = nil
	if n := look(16 * time.Minute); n != 1 || m.Live(live.ID).Last.Website != LiveClosed {
		t.Errorf("when it is due: %d tries, %+v", n, m.Live(live.ID).Last)
	}
	if n := look(16 * time.Minute); n != 1 {
		t.Errorf("the next one comes later: %d tries", n)
	}
	if n := look(31 * time.Minute); n != 2 {
		t.Errorf("then: %d tries", n)
	}
	if n := look(liveAgainFor + time.Hour); n != 2 {
		t.Errorf("after a week: %d tries", n)
	}
	b.open = true
	if n := look(61 * time.Minute); n != 2 {
		t.Errorf("one that is open: %d tries", n)
	}
	b.open = false
	if n := look(61 * time.Minute); n != 3 {
		t.Errorf("once the storage is there: %d tries", n)
	}
	r := m.Live(live.ID).Last
	if r.Website != LiveRestored || r.PutBack || m.st.Sites[live.ID].Live != nil || !strings.HasPrefix(r.Message, "The files of beta.example could not be put into") {
		t.Errorf("%+v", r)
	}
}

// Asked for on the page, also after a restart of the panel.
func TestPutBackAgain(t *testing.T) {
	b, m, live, _ := leftClosed(t)
	m = openLive(t, m.path, b, m.home)
	m.ResumeLive()
	if _, err := m.PutBackAgain(context.Background(), strings.Repeat("b", 32), LiveClosed, "admin"); !errors.Is(err, ErrNothingToPutBack) {
		t.Errorf("another website: %v", err)
	}
	if _, err := m.begin(live.ID, "restore", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutBackAgain(context.Background(), live.ID, LiveClosed, "admin"); !errors.Is(err, ErrBusy) {
		t.Errorf("a busy one: %v", err)
	}
	m.end(live.ID, nil)
	b.open = true
	if _, err := m.PutBackAgain(context.Background(), live.ID, LiveClosed, "admin"); !errors.Is(err, ErrLiveChanged) {
		t.Errorf("one that has opened: %v", err)
	}
	b.open = false
	// It tries for as long as the first job did.
	b.undoErrs = []error{storageAway, storageAway}
	job, err := m.PutBackAgain(context.Background(), live.ID, LiveClosed, "admin")
	if err != nil || job.Phase != LiveRestoring || job.Snapshot != snapE {
		t.Fatalf("%+v %v", job, err)
	}
	m.Wait()
	if r := m.Live(live.ID).Last; r.Website != LiveRestored || len(b.undoIn) != 3 || b.website != "live as it was" {
		t.Errorf("%d tries: %+v", len(b.undoIn), r)
	}
	if _, err = m.PutBackAgain(context.Background(), live.ID, LiveClosed, "admin"); !errors.Is(err, ErrNothingToPutBack) {
		t.Errorf("once it is back: %v", err)
	}
}

// A restore of the files alone opens the website, and the page goes on saying
// that the database is not back.
func TestARestoreOfAClosedWebsiteIsLookedAt(t *testing.T) {
	b, m, live, _ := leftClosed(t)
	b.tells = &hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, Replaced: true, Database: true}
	snap := hostaccounts.Snapshot{ID: snapE, Databases: []string{"alpha_wp"}}
	if _, err := m.Restore(context.Background(), live, snap, "files", "admin", false); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if r := m.Live(live.ID).Last; r == nil || r.Website != LivePut || !strings.Contains(r.Message, "its database is still") || !r.PutBack {
		t.Fatalf("its files alone: %+v", r)
	}
	b.tells = &hostaccounts.WordPressLiveState{State: hostaccounts.LiveUndone, Undone: &hostaccounts.WordPressLiveUndoResult{Restored: true, ByRestore: "both"}}
	if _, err := m.Restore(context.Background(), live, snap, "database", "admin", false); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if r := m.Live(live.ID).Last; r != nil || m.st.Sites[live.ID].Live != nil {
		t.Fatalf("all of it: %+v", r)
	}
	// A backup that was made while it was closed leaves it closed.
	b, m, live, _ = leftClosed(t)
	b.tells = &hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, Closed: true, Replaced: true, Files: true}
	if _, err := m.Restore(context.Background(), live, snap, "both", "admin", false); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if r := m.Live(live.ID).Last; r == nil || r.Website != LiveClosed || !r.PutBack {
		t.Fatalf("closed still: %+v", r)
	}
}

// A customer's restore makes a backup first, which a closed website has not.
func TestACustomerRestoresAClosedWebsite(t *testing.T) {
	b, m, live, _ := leftClosed(t)
	b.backupErr = &hostaccounts.BackupError{Step: "closed", Detail: "The website answers every visitor with 503"}
	last := m.Site(live.ID).LastBackup
	if _, err := m.Restore(context.Background(), live, hostaccounts.Snapshot{ID: snapE, Databases: []string{"alpha_wp"}}, "both", "customer", true); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	r := m.Site(live.ID).LastRestore
	if r.Status != "succeeded" || r.Before != "" || strings.Contains(r.Message, "kept as a backup") || m.Site(live.ID).LastBackup != last {
		t.Errorf("%+v", r)
	}
	// Asked for by itself it fails, and says why.
	if _, err := m.BackUpNow(t.Context(), live, "admin"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	got := WebsiteResult(m.Site(live.ID).LastBackup)
	if got.Status != "failed" || !strings.Contains(got.Message, "closed to visitors") || !strings.Contains(got.Message, "Put the website back first") {
		t.Errorf("%+v", got)
	}
}

// turns answers a number of requests with "not your turn", then no more.
type turns struct {
	*liveBroker
	left map[string]int
}

func (b *turns) none(what string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.left[what] > 0 {
		b.left[what]--
		return noTurn
	}
	return nil
}

func (b *turns) BackupAccount(ctx context.Context, id string, in hostaccounts.BackupInput, actor string) (hostaccounts.Snapshot, error) {
	if err := b.none("backup"); err != nil {
		return hostaccounts.Snapshot{}, err
	}
	return b.liveBroker.BackupAccount(ctx, id, in, actor)
}

func (b *turns) RestoreAccount(ctx context.Context, id string, in hostaccounts.RestoreInput, actor string) (hostaccounts.RestoreResult, error) {
	if err := b.none("restore"); err != nil {
		return hostaccounts.RestoreResult{}, err
	}
	return b.liveBroker.RestoreAccount(ctx, id, in, actor)
}

func (b *turns) DrillAccount(ctx context.Context, id string, in hostaccounts.DrillInput, actor string) (hostaccounts.DrillResult, error) {
	if err := b.none("drill"); err != nil {
		return hostaccounts.DrillResult{}, err
	}
	return b.liveBroker.DrillAccount(ctx, id, in, actor)
}

func (b *turns) PruneBackups(ctx context.Context, in hostaccounts.PruneInput, actor string) (hostaccounts.PruneResult, error) {
	if err := b.none("prune"); err != nil {
		return hostaccounts.PruneResult{}, err
	}
	return b.liveBroker.PruneBackups(ctx, in, actor)
}

func (b *turns) BackupServer(ctx context.Context, in hostaccounts.ServerCopyInput, actor string) (hostaccounts.ServerCopy, error) {
	if err := b.none("server"); err != nil {
		return hostaccounts.ServerCopy{}, err
	}
	return b.liveBroker.BackupServer(ctx, in, actor)
}

func turnManager(t *testing.T, left map[string]int) (*turns, *Manager, hostaccounts.Account) {
	t.Helper()
	b := &turns{&liveBroker{fakeBroker: &fakeBroker{configured: true, drill: hostaccounts.DrillResult{Passed: true}}}, left}
	_, live, _ := liveManager(t, b.liveBroker, nil)
	m, err := Open(t.TempDir()+"/site-backups.json", b, fakeRegistry{"alpha": {"alpha_wp"}})
	if err != nil {
		t.Fatal(err)
	}
	m.turnWait, m.loc = time.Microsecond, time.UTC
	if err = m.SetServerState(&packed{}); err != nil {
		t.Fatal(err)
	}
	return b, m, live
}

type packed struct{}

func (*packed) Pack() error   { return nil }
func (*packed) Remove() error { return nil }

// What a person starts waits for its turn.
func TestJobsWaitForTheirTurn(t *testing.T) {
	_, m, live := turnManager(t, map[string]int{"backup": 3, "restore": 3, "drill": 3, "server": 3})
	for name, start := range map[string]func() error{
		"a backup": func() error { _, err := m.BackUpNow(t.Context(), live, "admin"); return err },
		"a restore": func() error {
			_, err := m.Restore(context.Background(), live, hostaccounts.Snapshot{ID: snapE}, "files", "admin", false)
			return err
		},
		"a drill":         func() error { _, err := m.DrillNow(live, "admin"); return err },
		"the server copy": func() error { return m.CopyServerNow("admin") },
	} {
		if err := start(); err != nil {
			t.Fatal(name, err)
		}
		m.Wait()
	}
	s := m.Site(live.ID)
	if s.Running != nil || s.LastBackup.Status != "succeeded" || s.LastRestore.Status != "succeeded" || !s.LastDrill.Passed || m.Server().ServerCopies.Last.Status != "succeeded" || m.Server().ServerCopies.RunningSince != nil {
		t.Errorf("%+v %+v %+v %+v", s.LastBackup, s.LastRestore, s.LastDrill, m.Server().ServerCopies)
	}
}

// A night that has no turn records no failure: each minute goes on where the
// last one stopped. The weekly work is the next night's then.
func TestTheNightWaitsForItsTurn(t *testing.T) {
	b, m, live := turnManager(t, map[string]int{"server": 1, "backup": 2, "prune": 1, "drill": 1})
	night := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	for minute := range 4 {
		m.RunDue(context.Background(), night.Add(time.Duration(minute)*time.Minute))
		s := m.Site(live.ID)
		if s.Running != nil || s.LastBackup != nil && s.LastBackup.Status != "succeeded" || m.st.ServerCopy != nil && m.st.ServerCopy.Status != "succeeded" {
			t.Fatalf("minute %d: %+v %+v", minute, s, m.st.ServerCopy)
		}
		if ended := m.st.LastNightly != ""; ended != (minute == 3) {
			t.Errorf("minute %d: the night ended: %v", minute, ended)
		}
	}
	if m.st.LastPrune != nil || m.st.LastPruneWeek != "" {
		t.Errorf("the prune had no turn: %+v", m.st.LastPrune)
	}
	m.RunDue(context.Background(), night.AddDate(0, 0, 1))
	if m.st.LastPrune == nil || !m.st.LastPrune.Passed || m.st.LastDrill != nil || m.st.LastDrillWeek != "" || m.st.DrillAfter != "" {
		t.Errorf("the next night: %+v %+v", m.st.LastPrune, m.st.LastDrill)
	}
	m.RunDue(context.Background(), night.AddDate(0, 0, 2))
	if m.st.LastDrill == nil || !m.st.LastDrill.Passed {
		t.Errorf("the one after that: %+v", m.st.LastDrill)
	}
	if n := len(b.calls); n == 0 {
		t.Error("nothing ran")
	}
}
