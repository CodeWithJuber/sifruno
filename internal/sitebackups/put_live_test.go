package sitebackups

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

// liveBroker is a broker that can put a test copy live. It knows what the live
// website is at any moment: "live as it was", "half", "the copy".
type liveBroker struct {
	*fakeBroker
	m        func() *Manager
	website  string
	checkErr error
	putErr   error
	// putNothing: the filling stops before it changes anything.
	putNothing bool
	undoErrs   []error // one for each try, then none
	putIn      hostaccounts.WordPressLiveInput
	undoIn     []hostaccounts.WordPressLiveUndoInput
	// undone is what a try that works answers. kept: the copy is to stay. stateErr: no state is told. open: a half filled
	// website that visitors can open.
	undone   hostaccounts.WordPressLiveUndoResult
	kept     bool
	stateErr error
	open     bool
	// tells, when set, is the state whatever the website is.
	tells *hostaccounts.WordPressLiveState
	// tried: the copy that is live was to go back, so only a person who saw it open
	// has that done now.
	tried bool
	// listed is what the storage has of the website.
	listed []hostaccounts.Snapshot
	// stop, when set, is closed as the filling starts, which then hangs.
	stop    chan struct{}
	release chan struct{}
}

func (b *liveBroker) CheckWordPressLive(_ context.Context, id string, in hostaccounts.WordPressLiveCheckInput, actor string) (hostaccounts.WordPressLiveCheck, error) {
	b.record("check " + id[:1] + " from " + in.Source[:1] + " " + actor)
	return hostaccounts.WordPressLiveCheck{}, b.checkErr
}

func (b *liveBroker) PutWordPressLive(_ context.Context, id string, in hostaccounts.WordPressLiveInput, _ string) (hostaccounts.WordPressLiveResult, error) {
	b.record("fill " + id[:1] + " from " + in.Source[:1])
	b.mu.Lock()
	b.putIn = in
	if !b.putNothing {
		b.website = "half"
	}
	b.mu.Unlock()
	if b.stop != nil {
		close(b.stop)
		<-b.release
	}
	if b.putErr != nil {
		return hostaccounts.WordPressLiveResult{}, b.putErr
	}
	b.mu.Lock()
	b.website = "the copy"
	b.mu.Unlock()
	return hostaccounts.WordPressLiveResult{Version: "6.9", Rules: true}, nil
}

func (b *liveBroker) UndoWordPressLive(_ context.Context, id string, in hostaccounts.WordPressLiveUndoInput, _ string) (hostaccounts.WordPressLiveUndoResult, error) {
	b.record("undo " + id[:1])
	b.mu.Lock()
	defer b.mu.Unlock()
	b.undoIn = append(b.undoIn, in)
	if b.website == "the copy" && !b.kept {
		first := !b.tried
		b.tried = true
		if in.Seen != hostaccounts.UndoSawOpen && !(first && in.Seen == hostaccounts.UndoSawFail) {
			return hostaccounts.WordPressLiveUndoResult{}, &hostaccounts.BackupError{Step: "open", Detail: "The website has been open since it was closed."}
		}
	}
	if len(b.undoErrs) > 0 {
		err := b.undoErrs[0]
		b.undoErrs = b.undoErrs[1:]
		return hostaccounts.WordPressLiveUndoResult{}, err
	}
	if b.website == "live as it was" {
		return hostaccounts.WordPressLiveUndoResult{}, nil
	}
	if b.kept {
		return hostaccounts.WordPressLiveUndoResult{}, hostaccounts.ErrConflict
	}
	b.website = "live as it was"
	b.undone.Restored = true
	return b.undone, nil
}

func (b *liveBroker) RestoreAccount(ctx context.Context, id string, in hostaccounts.RestoreInput, actor string) (hostaccounts.RestoreResult, error) {
	b.mu.Lock()
	if in.Files && b.website == "half" {
		b.website = "live as it was"
	}
	b.mu.Unlock()
	return b.fakeBroker.RestoreAccount(ctx, id, in, actor)
}

func (b *liveBroker) ListBackups(context.Context, string) ([]hostaccounts.Snapshot, error) {
	return b.listed, nil
}

func (b *liveBroker) WordPressLiveState(_ context.Context, id string, in hostaccounts.WordPressLiveStateInput, _ string) (hostaccounts.WordPressLiveState, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stateErr != nil {
		return hostaccounts.WordPressLiveState{}, b.stateErr
	}
	if b.tells != nil {
		return *b.tells, nil
	}
	result := &hostaccounts.WordPressLiveResult{Version: "6.9", Rules: true}
	switch b.website {
	case "half":
		if b.kept = b.kept || in.Keep && b.open; b.kept {
			return hostaccounts.WordPressLiveState{State: hostaccounts.LiveKept, Replaced: true}, nil
		}
		return hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, Closed: !b.open, Replaced: true, Files: true, Database: !b.putIn.FilesOnly}, nil
	case "the copy":
		if b.kept = b.kept || in.Keep; b.kept {
			return hostaccounts.WordPressLiveState{State: hostaccounts.LiveKept, Replaced: true, Result: result}, nil
		}
		if b.tried {
			return hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, SeenOpen: true, Replaced: true, Files: true, Database: !b.putIn.FilesOnly, Result: result}, nil
		}
		return hostaccounts.WordPressLiveState{State: hostaccounts.LiveDone, Replaced: true, Result: result}, nil
	}
	return hostaccounts.WordPressLiveState{}, nil
}

func liveManager(t *testing.T, b *liveBroker, home HomeCheck) (m *Manager, live hostaccounts.Account, from LiveCopy) {
	t.Helper()
	live, from.Account = site("a", "alpha", true), site("b", "beta", true)
	b.website = "live as it was"
	b.accounts = []hostaccounts.Account{live, from.Account}
	m = openLive(t, t.TempDir()+"/site-backups.json", b, home)
	return m, live, from
}

func openLive(t *testing.T, path string, b *liveBroker, home HomeCheck) *Manager {
	t.Helper()
	m, err := Open(path, b, fakeRegistry{"alpha": {"alpha_wp"}})
	if err != nil {
		t.Fatal(err)
	}
	m.SetHomeCheck(home, time.Millisecond)
	m.SetLiveWaits(time.Microsecond)
	return m
}

var snapE = strings.Repeat("e", 64)

func TestPutLive(t *testing.T) {
	for _, files := range []bool{false, true} {
		b := &liveBroker{fakeBroker: &fakeBroker{configured: true}}
		home, _ := homes(200)
		m, live, from := liveManager(t, b, home)
		from.FilesOnly = files
		job, err := m.PutLive(live, from, "admin")
		if err != nil || job.Phase != LiveChecking || job.CopyDomain != from.Account.Domain {
			t.Fatalf("start: %+v %v", job, err)
		}
		m.Wait()
		if want := []string{"check a from b admin", "backup a [alpha_wp] admin", "fill a from b"}; !slices.Equal(b.calls, want) {
			t.Fatalf("calls: %v", b.calls)
		}
		if in := b.putIn; in.Backup != snapE || in.FilesOnly != files || in.ExpectedRevision != live.Revision || in.SourceRevision != from.Account.Revision {
			t.Fatalf("filled with %+v", in)
		}
		got := m.Live(live.ID)
		r := got.Last
		if got.Running != nil || r == nil || r.Status != "succeeded" || r.Website != LivePut || r.Snapshot != snapE || r.Version != "6.9" || !r.Rules || !strings.Contains(r.Message, "its home page answers") {
			t.Fatalf("result: %+v", r)
		}
		if !b.kept {
			t.Error("the account broker is not told that the copy stays")
		}
		if (r.What == "files") != files || strings.Contains(r.Message, "database and uploads it had") != files {
			t.Fatalf("files only %v: %+v", files, r)
		}
		if s := m.Site(live.ID); s.Running != nil || s.LastBackup == nil || s.LastBackup.Snapshot != snapE || m.Site(from.Account.ID).Running != nil {
			t.Fatalf("after it: %+v", s)
		}
	}
}

// Nothing is changed unless the look at both websites and the backup went well.
func TestPutLiveStopsBeforeAnythingChanges(t *testing.T) {
	for name, tc := range map[string]struct {
		set  func(*liveBroker)
		says string
	}{
		"the check": {func(b *liveBroker) { b.checkErr = &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyMultisite} }, "b.example.com is a network of websites"},
		"the check of live": {func(b *liveBroker) {
			b.checkErr = &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyMultisite, Live: true}
		}, "a.example.com is a network of websites"},
		"busy":            {func(b *liveBroker) { b.checkErr = hostaccounts.ErrConflict }, "was busy"},
		"no storage":      {func(b *liveBroker) { b.backupErr = &hostaccounts.BackupError{Step: "target"} }, "Backup storage is not set up"},
		"a failed backup": {func(b *liveBroker) { b.backupErr = &hostaccounts.BackupError{Step: "space", Detail: "no space left"} }, "that backup failed"},
	} {
		b := &liveBroker{fakeBroker: &fakeBroker{configured: true}}
		tc.set(b)
		home, _ := homes(200)
		m, live, from := liveManager(t, b, home)
		if _, err := m.PutLive(live, from, "admin"); err != nil {
			t.Fatal(name, err)
		}
		m.Wait()
		r := m.Live(live.ID).Last
		if slices.Contains(b.calls, "fill a from b") || r == nil || r.Status != "failed" || r.Website != LiveUnchanged || r.Next == "" || !strings.Contains(r.Message, strings.NewReplacer("a.example.com", live.Domain, "b.example.com", from.Account.Domain).Replace(tc.says)) || !strings.Contains(r.Message, "Nothing was changed on "+live.Domain) {
			t.Errorf("%s: %v %+v", name, b.calls, r)
		}
		if m.Site(live.ID).Running != nil || m.Site(from.Account.ID).Running != nil {
			t.Errorf("%s: still busy", name)
		}
		if _, err := m.PutLive(live, from, "admin"); err != nil {
			t.Errorf("%s: cannot be tried again: %v", name, err)
		}
		m.Wait()
	}
}

// Whatever stops the filling, the website is as it was when the job ends.
func TestPutLiveGoesBack(t *testing.T) {
	for name, tc := range map[string]struct {
		put     error
		nothing bool
		homes   []int
		undo    []error
		website string
		tries   int
	}{
		"a step failed":                {put: &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyLoad, Detail: "ERROR 1062"}, homes: []int{200}, website: LiveRestored, tries: 1},
		"refused before it began":      {put: hostaccounts.ErrConflict, nothing: true, homes: []int{200}, website: LiveUnchanged, tries: 1},
		"no answer":                    {put: errors.New("socket closed"), homes: []int{200}, website: LiveRestored, tries: 1},
		"the home page is down":        {homes: []int{200, 500}, website: LiveRestored, tries: 1},
		"the helper was still working": {put: errors.New("socket closed"), homes: []int{200}, undo: []error{hostaccounts.ErrConflict, errors.New("connection refused"), hostaccounts.ErrUnavailable, &hostaccounts.BackupError{Step: "connect"}, &hostaccounts.BackupError{Step: "connect"}, &hostaccounts.BackupError{Step: "connect"}, &hostaccounts.BackupError{Step: "connect"}}, website: LiveRestored, tries: 8},
	} {
		b := &liveBroker{fakeBroker: &fakeBroker{configured: true}, putErr: tc.put, putNothing: tc.nothing, undoErrs: tc.undo}
		home, _ := homes(tc.homes...)
		m, live, from := liveManager(t, b, home)
		if _, err := m.PutLive(live, from, "admin"); err != nil {
			t.Fatal(name, err)
		}
		m.Wait()
		r := m.Live(live.ID).Last
		if r == nil || r.Status != "failed" || r.Website != tc.website || b.website != "live as it was" || len(b.undoIn) != tc.tries || b.undoIn[0].Backup != snapE || r.Next == "" || r.Version != "" {
			t.Errorf("%s: website %q, %d tries, %+v", name, b.website, len(b.undoIn), r)
		}
		if m.st.Sites[live.ID].Live != nil {
			t.Errorf("%s: the job is still on record", name)
		}
	}
}

// A website whose home page did not answer before is not put back for that.
func TestPutLiveOverAWebsiteThatWasDown(t *testing.T) {
	b := &liveBroker{fakeBroker: &fakeBroker{configured: true}}
	home, _ := homes(500)
	m, live, from := liveManager(t, b, home)
	if _, err := m.PutLive(live, from, "admin"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if r := m.Live(live.ID).Last; r.Status != "succeeded" || !strings.Contains(r.Message, "did not answer before either") {
		t.Fatalf("%+v", r)
	}
}

// When going back fails too, the page says so and names the backup, no other
// copy starts, and restoring a backup ends it.
func TestPutLiveCannotGoBack(t *testing.T) {
	full := &hostaccounts.BackupError{Step: "space", Detail: "disk full"}
	b := &liveBroker{fakeBroker: &fakeBroker{configured: true}, putErr: &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyFiles}, undoErrs: slices.Repeat([]error{full}, 9)}
	home, _ := homes(200)
	m, live, from := liveManager(t, b, home)
	if _, err := m.PutLive(live, from, "admin"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	r := m.Live(live.ID).Last
	if r == nil || r.Website != LiveClosed || r.Snapshot != snapE || !strings.Contains(r.Message, "could not be put back") || !strings.Contains(r.Next, snapE[:8]) || !strings.Contains(r.Next, "Files and database") || !strings.Contains(r.Detail, "disk full") || len(b.undoIn) != liveUndoSame {
		t.Fatalf("%d tries: %+v", len(b.undoIn), r)
	}
	if _, err := m.PutLive(live, from, "admin"); !errors.Is(err, ErrStillClosed) {
		t.Fatalf("another one: %v", err)
	}
	// A panel that starts again knows it, and leaves it to LiveDue.
	again := openLive(t, m.path, b, home)
	again.ResumeLive()
	again.Wait()
	if len(b.undoIn) != liveUndoSame || again.Live(live.ID).Last.Website != LiveClosed {
		t.Fatalf("after a restart: %d tries, %+v", len(b.undoIn), again.Live(live.ID).Last)
	}
	restore := func(what string) {
		t.Helper()
		if _, err := again.Restore(context.Background(), live, hostaccounts.Snapshot{ID: snapE, Databases: []string{"alpha_wp"}}, what, "admin", false); err != nil {
			t.Fatal(err)
		}
		again.Wait()
	}
	restore("database")
	if _, err := again.PutLive(live, from, "admin"); !errors.Is(err, ErrStillClosed) {
		t.Fatalf("after the database alone: %v", err)
	}
	if got := again.Live(live.ID).Last; got == nil || got.Website != LiveClosed {
		t.Fatalf("the database alone does not open it: %+v", got)
	}
	restore("both")
	if got := again.Live(live.ID).Last; got != nil {
		t.Fatalf("it is open again, and the page still says it is closed: %+v", got)
	}
	if _, err := again.PutLive(live, from, "admin"); err != nil {
		t.Fatalf("after the restore: %v", err)
	}
	again.Wait()
}

// A panel that stops in the middle finds the job again and ends it: after a
// filling the website is put back, before one nothing had changed.
func TestPutLiveAfterARestart(t *testing.T) {
	b := &liveBroker{fakeBroker: &fakeBroker{configured: true}, stop: make(chan struct{}), release: make(chan struct{}), putErr: errors.New("gone")}
	home, _ := homes(200)
	m, live, from := liveManager(t, b, home)
	if _, err := m.PutLive(live, from, "admin"); err != nil {
		t.Fatal(err)
	}
	<-b.stop
	if got := m.Live(live.ID).Running; got == nil || got.Phase != LiveFilling || got.Snapshot != snapE {
		t.Fatalf("while it is filled: %+v", got)
	}
	if s, c := m.Site(live.ID).Running, m.Site(from.Account.ID).Running; s == nil || s.Kind != "live" || c == nil || c.Kind != "live" {
		t.Fatalf("both are busy: %+v %+v", s, c)
	}
	if _, err := m.BackUpNow(t.Context(), from.Account, "admin"); !errors.Is(err, ErrBusy) {
		t.Fatalf("a job on the copy meanwhile: %v", err)
	}
	// What a panel finds that stopped here.
	raw, err := os.ReadFile(m.path)
	if err != nil {
		t.Fatal(err)
	}
	for phase, want := range map[string]string{LiveChecking: LiveUnchanged, LiveBackup: LiveUnchanged, LiveFilling: LiveRestored, LiveRestoring: LiveRestored} {
		var st state
		if err := json.Unmarshal(raw, &st); err != nil {
			t.Fatal(err)
		}
		st.Sites[live.ID].Live.Phase = phase
		changed, _ := json.Marshal(st)
		path := t.TempDir() + "/site-backups.json"
		if err := os.WriteFile(path, changed, 0600); err != nil {
			t.Fatal(err)
		}
		b.mu.Lock()
		b.undoIn, b.website = nil, "half"
		b.mu.Unlock()
		next := openLive(t, path, b, home)
		next.ResumeLive()
		next.Wait()
		r := next.Live(live.ID).Last
		if r == nil || r.Status != "failed" || r.Website != want || !strings.Contains(r.Message, "restarted") || !strings.Contains(r.Message, live.Domain) || (want == LiveRestored) != (b.website == "live as it was") {
			t.Errorf("stopped while %s: website %q, %+v", phase, b.website, r)
		}
		if next.Live(live.ID).Running != nil || next.Site(live.ID).Running != nil || next.Site(from.Account.ID).Running != nil {
			t.Errorf("stopped while %s: still busy", phase)
		}
	}
	close(b.release)
	m.Wait()
}

func TestPutLiveRefusesABusyWebsite(t *testing.T) {
	b := &liveBroker{fakeBroker: &fakeBroker{configured: true}}
	home, _ := homes(200)
	m, live, from := liveManager(t, b, home)
	if _, err := m.begin(live.ID, "backup", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLive(live, from, "admin"); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	m.end(live.ID, nil)
	if _, err := m.begin(from.Account.ID, "backup", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLive(live, from, "admin"); !errors.Is(err, ErrCopyBusy) {
		t.Fatal(err)
	}
	if m.Site(live.ID).Running != nil || len(b.calls) != 0 {
		t.Fatal("the refusal left something")
	}
	plain, _ := Open(t.TempDir()+"/site-backups.json", b.fakeBroker, fakeRegistry{})
	if _, err := plain.PutLive(live, from, "admin"); !errors.Is(err, ErrNoPutLive) {
		t.Fatal(err)
	}
}

// What the panel cannot save it does not start: after a restart nobody would
// put the website back.
func TestPutLiveSavesBeforeItChangesAnything(t *testing.T) {
	b := &liveBroker{fakeBroker: &fakeBroker{configured: true}}
	home, _ := homes(200)
	m, live, from := liveManager(t, b, home)
	path := m.path
	b.during = func(string) { m.path = "/nonexistent/folder/file" }
	if _, err := m.PutLive(live, from, "admin"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if r := m.Live(live.ID).Last; r == nil || r.Website != LiveUnchanged || slices.Contains(b.calls, "fill a from b") || !strings.Contains(r.Message, "could not save") {
		t.Fatalf("%v %+v", b.calls, r)
	}
	b.during = nil
	if _, err := m.PutLive(live, from, "admin"); err == nil {
		t.Fatal("started without a record")
	}
	m.path = path
	if _, err := m.PutLive(live, from, "admin"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
}

// Every reason the account service can give has its own words.
func TestLiveReasons(t *testing.T) {
	n := liveNames{live: "example.com", copied: "test.example.com"}
	rest, _ := n.reason(&hostaccounts.WordPressCopyError{Reason: "web"})
	for _, reason := range []string{hostaccounts.CopyNotWordPress, hostaccounts.CopyConfig, hostaccounts.CopyMultisite, hostaccounts.CopyStart, hostaccounts.CopySlow, hostaccounts.CopyPlace, hostaccounts.CopyDatabase, hostaccounts.CopyObjects, hostaccounts.CopyContainer, hostaccounts.CopyPasswords, hostaccounts.CopyServerSpace, hostaccounts.CopyPlanSpace, hostaccounts.CopyBackup, hostaccounts.CopyAddress, hostaccounts.CopyPrefix, hostaccounts.CopyLocked, hostaccounts.CopyOlder, hostaccounts.CopyClear, hostaccounts.CopyClose, hostaccounts.CopyDump, hostaccounts.CopyLoad, hostaccounts.CopyFiles, hostaccounts.CopySettings, hostaccounts.CopyAddresses, hostaccounts.CopyCheck, hostaccounts.CopySlowDump, hostaccounts.CopySlowRun, hostaccounts.CopyTooLong, hostaccounts.CopyWait} {
		why, next := n.reason(&hostaccounts.WordPressCopyError{Reason: reason, Detail: "x", Need: 3 << 30, Free: 1 << 30})
		if why == rest || why == "" || next == "" || !strings.HasSuffix(why, ".") || !strings.HasSuffix(next, ".") {
			t.Errorf("%s: %q %q", reason, why, next)
		}
	}
	why, _ := n.reason(&hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyPlace, Live: true, Detail: "public_html/wp-content/uploads"})
	if !strings.Contains(why, "example.com") || !strings.Contains(why, ": wp-content/uploads.") {
		t.Errorf("a linked uploads folder: %q", why)
	}
}

// started puts a copy live and waits for the end.
func started(t *testing.T, m *Manager, live hostaccounts.Account, from LiveCopy) *LiveResult {
	t.Helper()
	if _, err := m.PutLive(live, from, "admin"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	r := m.Live(live.ID).Last
	if r == nil {
		t.Fatal("no result")
	}
	return r
}

// After going back the page says from when on something is lost, or that
// nothing is.
func TestPutLiveSaysWhatIsLost(t *testing.T) {
	files, database := time.Date(2026, 12, 30, 10, 4, 0, 0, time.UTC), time.Date(2026, 12, 30, 10, 9, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		undone    hostaccounts.WordPressLiveUndoResult
		filesOnly bool
		says      []string
	}{
		"nothing":    {says: []string{"nothing of it is lost"}},
		"files":      {undone: hostaccounts.WordPressLiveUndoResult{FilesFrom: &files}, says: []string{"Files that were added or changed on it from 30 Dec 2026, 10:04 UTC on are lost"}},
		"files only": {undone: hostaccounts.WordPressLiveUndoResult{FilesFrom: &files}, filesOnly: true, says: []string{"outside the uploads folder on it from 30 Dec 2026, 10:04 UTC on are lost"}},
		"both":       {undone: hostaccounts.WordPressLiveUndoResult{FilesFrom: &files, DatabaseFrom: &database}, says: []string{"10:04 UTC on are lost", "Orders, comments and other entries that came in from 30 Dec 2026, 10:09 UTC on are lost"}},
	} {
		b := &liveBroker{fakeBroker: &fakeBroker{configured: true}, putErr: &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyLoad}, undone: tc.undone}
		home, _ := homes(200)
		m, live, from := liveManager(t, b, home)
		from.FilesOnly = tc.filesOnly
		r := started(t, m, live, from)
		for _, says := range tc.says {
			if r.Website != LiveRestored || !strings.Contains(r.Message, says) {
				t.Errorf("%s: %q does not say %q", name, r.Message, says)
			}
		}
		if (tc.undone.FilesFrom == nil) != strings.Contains(r.Message, "nothing of it is lost") {
			t.Errorf("%s: %q", name, r.Message)
		}
	}
}

// A website that could not be put back is called closed only when it is.
func TestPutLiveCallsAnOpenWebsiteOpen(t *testing.T) {
	full := &hostaccounts.BackupError{Step: "space", Detail: "disk full"}
	for name, tc := range map[string]struct {
		set     func(*liveBroker)
		website string
		says    string
		not     string
	}{
		"nothing was replaced": {func(b *liveBroker) { b.putNothing = true }, LiveUnchanged, "visitors can open it", "being updated"},
		"it is half another":   {func(b *liveBroker) { b.open = true }, LivePut, "is open, but has files of", "being updated"},
		"it is closed":         {func(b *liveBroker) {}, LiveClosed, "visitors still read that it is being updated", "is open"},
		"nobody knows":         {func(b *liveBroker) { b.stateErr = hostaccounts.ErrUnavailable }, LiveClosed, "does not say whether visitors can open it", "still read"},
	} {
		b := &liveBroker{fakeBroker: &fakeBroker{configured: true}, putErr: &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyClose, Live: true}, undoErrs: slices.Repeat([]error{full}, 9)}
		tc.set(b)
		home, _ := homes(200)
		m, live, from := liveManager(t, b, home)
		r := started(t, m, live, from)
		if r.Status != "failed" || r.Website != tc.website || !strings.Contains(r.Message, tc.says) || strings.Contains(r.Message, tc.not) || r.Next == "" || !strings.Contains(r.Detail, "disk full") {
			t.Errorf("%s: %+v", name, r)
		}
		if (m.st.Sites[live.ID].Live != nil) != (tc.website != LiveUnchanged) || r.PutBack != (tc.website != LiveUnchanged) {
			t.Errorf("%s: whether another copy may start: %+v", name, m.st.Sites[live.ID].Live)
		}
	}
}

// A put that ended well is not undone by a panel that restarts before it has
// saved that, and neither is one that the account broker keeps by then.
func TestPutLiveThatEndedWellOutlivesARestart(t *testing.T) {
	b := &liveBroker{fakeBroker: &fakeBroker{configured: true}}
	home, _ := homes(200)
	m, live, from := liveManager(t, b, home)
	path := m.path
	var saved []byte
	asked := 0
	m.SetHomeCheck(func(context.Context, string) (int, error) {
		if asked++; asked == 2 {
			// It is live, and this is what the disk has of it.
			saved, _ = os.ReadFile(path)
		}
		return 200, nil
	}, time.Millisecond)
	if r := started(t, m, live, from); r.Status != "succeeded" || len(saved) == 0 {
		t.Fatalf("%+v", r)
	}
	for name, tc := range map[string]struct {
		kept   bool
		homes  []int
		status string
		says   string
	}{
		"not kept yet":          {false, []int{200}, "succeeded", "its home page answers"},
		"kept":                  {true, []int{200}, "succeeded", "its home page answers"},
		"its home page is down": {false, []int{500}, "failed", "its home page does not answer"},
		"kept, and it is down":  {true, []int{500}, "failed", "left the website as it is"},
	} {
		path := t.TempDir() + "/site-backups.json"
		if err := os.WriteFile(path, saved, 0600); err != nil {
			t.Fatal(err)
		}
		b.website, b.kept, b.undoIn = "the copy", tc.kept, nil
		home, _ := homes(tc.homes...)
		next := openLive(t, path, b, home)
		next.ResumeLive()
		next.Wait()
		r := next.Live(live.ID).Last
		if b.website != "the copy" || len(b.undoIn) != 0 || !b.kept || r == nil || r.Website != LivePut || r.Status != tc.status || !strings.Contains(r.Message, tc.says) || r.Version != "6.9" || r.Snapshot != snapE || (r.Next == "") != (tc.status == "succeeded") {
			t.Errorf("%s: website %q, %d undone, %+v", name, b.website, len(b.undoIn), r)
		}
	}
}

// The helper took the copy for one that stays before the panel came to put it
// back: nothing goes on asking for that.
func TestPutLiveTooLateToGoBack(t *testing.T) {
	b := &liveBroker{fakeBroker: &fakeBroker{configured: true}, kept: true}
	home, _ := homes(200, 500)
	m, live, from := liveManager(t, b, home)
	r := started(t, m, live, from)
	if len(b.undoIn) != 1 || b.website != "the copy" || r.Status != "failed" || r.Website != LivePut || !strings.Contains(r.Message, "too late") || !strings.Contains(r.Next, snapE[:8]) {
		t.Fatalf("%d tries: %+v", len(b.undoIn), r)
	}
}

// The end of a job is saved as soon as that works again.
func TestPutLiveSavesItsEndAgain(t *testing.T) {
	b := &liveBroker{fakeBroker: &fakeBroker{configured: true}}
	home, _ := homes(200)
	m, live, from := liveManager(t, b, home)
	path := m.path
	asked := 0
	m.SetHomeCheck(func(context.Context, string) (int, error) {
		if asked++; asked == 2 {
			m.mu.Lock()
			m.path = "/nonexistent/folder/file"
			m.mu.Unlock()
			go func() {
				for m.Site(live.ID).Running != nil {
					time.Sleep(time.Millisecond)
				}
				m.mu.Lock()
				m.path = path
				m.mu.Unlock()
			}()
		}
		return 200, nil
	}, time.Millisecond)
	m.SetLiveWaits(5 * time.Millisecond)
	started(t, m, live, from)
	again := openLive(t, path, b, home)
	if got := again.Live(live.ID); got.Running != nil || got.Last == nil || got.Last.Status != "succeeded" {
		t.Fatalf("on the disk: %+v", got)
	}
}

// An account broker that is older than the panel has the website and not the
// request; its "not found" is not the website's.
func TestPutLiveWithAnOlderHelper(t *testing.T) {
	b := &liveBroker{fakeBroker: &fakeBroker{configured: true}, checkErr: hostaccounts.ErrNotFound}
	home, _ := homes(200)
	m, live, from := liveManager(t, b, home)
	r := started(t, m, live, from)
	if r.Website != LiveUnchanged || !strings.Contains(r.Message, "older than the panel") || strings.Contains(r.Message, "not found") || !strings.Contains(r.Next, "installer") {
		t.Errorf("the check: %+v", r)
	}
	b.accounts = b.accounts[:1]
	if r = started(t, m, live, from); !strings.Contains(r.Message, "not found") || strings.Contains(r.Message+r.Next, "installer") {
		t.Errorf("a website that is gone: %+v", r)
	}

	b = &liveBroker{fakeBroker: &fakeBroker{configured: true}, putErr: errors.New("socket closed"), undoErrs: []error{hostaccounts.ErrNotFound}, stateErr: hostaccounts.ErrNotFound}
	m, live, from = liveManager(t, b, home)
	r = started(t, m, live, from)
	if r.Website != LiveClosed || !strings.Contains(r.Message, "older than the panel") || strings.Contains(r.Message, "not on this server") || !strings.Contains(r.Next, "installer") || !strings.Contains(r.Next, snapE[:8]) {
		t.Errorf("going back: %+v", r)
	}
}
