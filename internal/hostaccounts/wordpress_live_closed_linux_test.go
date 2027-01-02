//go:build linux

package hostaccounts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/sitesource"
)

// A website that stopped closed, or open with a part of its test copy: what the
// backups, a restore, a full disk limit and the .htaccess watcher make of it.

func (b *liveBench) path(name string) string { return filepath.Join(b.live.PublicHTML, name) }

// stopped puts the copy live and breaks it where its files come (files), or else
// where its database is loaded.
func (b *liveBench) stopped(t *testing.T, files bool) {
	t.Helper()
	b.tools.failLoad = !files
	if files {
		b.breaks = func(_ record, path string, args []string) bool {
			return path == tarPath && slices.Contains(args, "--extract")
		}
	}
	if _, err := b.put(t); err == nil || !b.closed(t) {
		t.Fatalf("it did not stop: %v", err)
	}
	b.tools.failLoad, b.breaks = false, nil
}

func (b *liveBench) restore(t *testing.T, files bool, dbs ...string) {
	t.Helper()
	if _, err := b.s.restoreAccount(context.Background(), b.live.ID, RestoreInput{ExpectedRevision: b.live.Revision, Snapshot: liveBackup, Files: files, Databases: append([]string{}, dbs...), Reason: "By hand"}, "test operator"); err != nil {
		t.Fatal(err)
	}
}

func (b *liveBench) lockFree(t *testing.T) {
	t.Helper()
	if !b.s.backupMu.TryLock() {
		t.Error("the backup lock is not free")
		return
	}
	b.s.backupMu.Unlock()
}

func (b *liveBench) watched(t *testing.T) bool {
	t.Helper()
	targets, err := b.s.accessTargets()
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(targets, func(r record) bool { return r.Account.ID == b.live.ID })
}

func backupStep(err error) string {
	var failed *BackupError
	if errors.As(err, &failed) {
		return failed.Step
	}
	return ""
}

// diskFull refuses every write in the live website until Clear has deleted
// something, as a disk limit that is full does.
type diskFull struct {
	*fakeNative
	full   bool
	writes int
}

func (b *liveBench) fillDisk() *diskFull {
	f := &diskFull{fakeNative: b.f, full: true}
	b.s.native = f
	b.before = func(_ record, path string, args []string) {
		if path == findPath && slices.Contains(args, "-delete") {
			f.full = false
		}
	}
	return f
}

func (f *diskFull) RunFiles(ctx context.Context, r record, stdin io.Reader, stdout io.Writer) error {
	asked, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	if line, _, _ := bytes.Cut(asked, []byte("\n")); bytes.Contains(line, []byte(`"write"`)) {
		if f.full {
			_, err = io.WriteString(stdout, `{"error":"quota"}`+"\n")
			return err
		}
		f.writes++
	}
	return f.fakeNative.RunFiles(ctx, r, bytes.NewReader(asked), stdout)
}

// The lock that the helper's start keeps is free once the website is open.
func TestUndoThatOnlyReopensFreesTheLock(t *testing.T) {
	b := newLiveBench(t)
	config, err := os.ReadFile(b.path("wp-config.php"))
	if err != nil {
		t.Fatal(err)
	}
	if err = b.s.wordPressCopies.KeepConfig(b.live.ID, config); err != nil {
		t.Fatal(err)
	}
	if err = b.s.writeBackup(wordPressLiveKey(b.live.ID), wordPressLiveRecord{Backup: liveBackup, Database: "fixtureacct_wp", State: LiveFilling, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err = b.s.closeWordPressLive(context.Background(), recordFor(t, b.s, b.live.ID), recordFor(t, b.s, b.copied.ID), config); err != nil {
		t.Fatal(err)
	}
	if err = b.s.cleanBackupLeftoversAtStart(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b.s.backupMu.TryLock() {
		t.Fatal("the lock was not kept at the start")
	}
	b.undo(t)
	b.wantTree(t, b.was)
	b.lockFree(t)
}

// Nothing of a closed website goes to the storage, whoever asks.
func TestNoBackupOfAClosedWebsite(t *testing.T) {
	b := newLiveBench(t)
	b.stopped(t, true)
	in := BackupInput{Databases: []string{"fixtureacct_wp"}, Reason: "Every night"}
	b.tools.ran = nil
	_, err := b.s.backupAccount(context.Background(), b.live.ID, in, "panel")
	if backupStep(err) != "closed" {
		t.Errorf("a backup of it: %v", err)
	}
	for _, c := range b.tools.ran {
		if c.path == resticPath {
			t.Errorf("restic ran: %v", c.args)
		}
	}
	// It does not take the lock that is kept for the way back.
	if b.s.backupMu.TryLock() {
		t.Fatal("the lock is free")
	}
	b.undo(t)
	if _, err = b.s.backupAccount(context.Background(), b.live.ID, in, "panel"); backupStep(err) == "closed" {
		t.Errorf("once it is back: %v", err)
	}
}

// Closed while the backup waited for the lock.
func TestABackupLooksAgainOnceItHasTheLock(t *testing.T) {
	b := newLiveBench(t)
	b.s.backupMu.Lock()
	done := waits(t, func() error {
		_, err := b.s.backupAccount(context.Background(), b.live.ID, BackupInput{Databases: []string{}, Reason: "Every night"}, "panel")
		return err
	})
	if err := b.s.writeBackup(wordPressLiveKey(b.live.ID), wordPressLiveRecord{Backup: liveBackup, State: LiveFilling, Files: true, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": string(sitesource.WPConfigFilling)})
	b.s.backupMu.Unlock()
	if err := ended(t, done); backupStep(err) != "closed" {
		t.Errorf("%v", err)
	}
}

// A backup that was made while the website was closed does not end the way back.
func TestRestoreOfABackupOfTheClosedWebsite(t *testing.T) {
	b := newLiveBench(t)
	b.stopped(t, true)
	own := b.tools.restored["public_html/wp-config.php"]
	b.tools.restored["public_html/wp-config.php"] = string(sitesource.WPConfigFilling)
	b.restore(t, true, "fixtureacct_wp")
	if state := b.liveState(t, false); state.State != LiveFilling || !state.Closed || !state.Files || !state.Database || !b.wayBack() {
		t.Errorf("state: %+v, way back %v", state, b.wayBack())
	}
	b.tools.restored["public_html/wp-config.php"] = own
	b.undo(t)
	b.wantTree(t, b.was)
}

// The files alone open it: the .htaccess watcher has it again, and the database
// can still be put back, with the time from which something of it is lost.
func TestFilesAloneOpenAStoppedWebsite(t *testing.T) {
	b := newLiveBench(t)
	b.stopped(t, false)
	before := time.Now().Add(-time.Second)
	b.restore(t, true)
	if b.closed(t) || !b.watched(t) {
		t.Errorf("closed %v, watched %v", b.closed(t), b.watched(t))
	}
	if state := b.liveState(t, false); state.State != LiveFilling || state.Closed || state.Files || !state.Database {
		t.Errorf("state: %+v", state)
	}
	// People use it, so it is backed up again.
	if err := b.s.refuseClosed(context.Background(), recordFor(t, b.s, b.live.ID)); err != nil {
		t.Errorf("a backup of it: %v", err)
	}
	got := b.undo(t)
	if got.DatabaseFrom == nil || got.DatabaseFrom.Before(before) || got.FilesFrom != nil {
		t.Errorf("lost: %+v", got)
	}
	if loads := b.loads(); !strings.HasSuffix(loads[len(loads)-1], b.orders) {
		t.Errorf("loaded %q", loads[len(loads)-1])
	}
	b.wantTree(t, b.was)
	if b.wayBack() {
		t.Error("the kept database stays")
	}
}

// Opened by hand, or by a restore the helper did not see to the end.
func TestTheWatcherTakesAnOpenWebsiteBack(t *testing.T) {
	b := newLiveBench(t)
	b.stopped(t, true)
	if err := b.s.reloadForHtaccess(context.Background()); err != nil || b.watched(t) {
		t.Fatalf("a closed one is watched: %v", err)
	}
	putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": shopConfig, "private/.htaccess": "Require all denied\n"})
	if err := b.s.reloadForHtaccess(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !b.watched(t) || len(b.s.access[b.live.ID].Rules) != 1 {
		t.Errorf("watched %v, rules %+v", b.watched(t), b.s.access[b.live.ID].Rules)
	}
	// It was open from some moment on, so what came in may be lost.
	if got := b.undo(t); got.DatabaseFrom == nil || got.FilesFrom == nil {
		t.Errorf("lost: %+v", got)
	}
}

// One that stopped once it was closed, and that somebody opened by hand, is what
// it was: its record ends when the panel looks, and its dump goes.
func TestAnOpenWebsiteWithNothingReplacedIsEnded(t *testing.T) {
	b := newLiveBench(t)
	b.stopped(t, true)
	var was wordPressLiveRecord
	if _, err := b.s.readBackup(wordPressLiveKey(b.live.ID), &was); err != nil {
		t.Fatal(err)
	}
	was.Tables, was.Files, was.Undone = false, false, nil
	if err := b.s.writeBackup(wordPressLiveKey(b.live.ID), was); err != nil {
		t.Fatal(err)
	}
	if state := b.liveState(t, false); state.State != LiveFilling || !state.Closed || !b.wayBack() {
		t.Errorf("closed: %+v", state)
	}
	putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": shopConfig})
	if state := b.liveState(t, false); state.State != LiveUndone || state.Undone == nil || state.Undone.FilesFrom != nil || b.wayBack() || !b.watched(t) {
		t.Errorf("open: %+v, way back %v", state, b.wayBack())
	}
	b.lockFree(t)
}

// An undo of a live copy that cannot close it leaves it open with all of its copy, and watched.
func TestUndoThatCannotCloseALiveWebsite(t *testing.T) {
	b := newLiveBench(t)
	if _, err := b.put(t); err != nil {
		t.Fatal(err)
	}
	b.s.native = &failOnce{fakeNative: b.f}
	if _, err := b.s.undoWordPressLive(context.Background(), b.live.ID, b.undoInput(), "test operator"); err == nil {
		t.Fatal("it ended well")
	}
	if state := b.liveState(t, false); state.State != LiveFilling || state.Result == nil || !b.watched(t) || b.closed(t) {
		t.Errorf("state %+v, watched %v", state, b.watched(t))
	}
	if got := b.undo(t); got.DatabaseFrom == nil || got.FilesFrom == nil {
		t.Errorf("lost: %+v", got)
	}
	b.wantTree(t, b.was)
}

// What the copy brings is counted with all that the website's user has.
func TestPutWordPressLiveCountsTheWholeHome(t *testing.T) {
	b := newLiveBench(t)
	putTree(t, b.live.PublicHTML, map[string]string{"wp-content/plugins/old/big.bin": strings.Repeat("a", 2<<20)})
	putTree(t, b.copied.PublicHTML, map[string]string{"wp-content/plugins/new.bin": strings.Repeat("b", 3<<20), "wp-content/uploads/2026/film.mp4": strings.Repeat("c", 4<<20)})
	b.backUp(t, time.Now())
	hard := int64(100 << 10)
	for name, tc := range map[string]struct {
		used      int64
		filesOnly bool
		reason    string
	}{
		"room for all of it":                   {hard - 7<<10, false, ""},
		"no room, though the copy alone fits":  {hard - 4<<10, false, CopyPlanSpace},
		"the copy's pictures do not come":      {hard - 2<<10, true, ""},
		"its files do not fit beside the home": {hard, true, CopyPlanSpace},
	} {
		b.f.tools().quota[b.live.UID] = quotaUsage{UsedKiB: tc.used, HardKiB: hard}
		in := b.input().check()
		in.FilesOnly = tc.filesOnly
		_, err := b.s.checkWordPressLive(context.Background(), b.live.ID, in, "test operator")
		var failed *WordPressCopyError
		if copyReason(err) != tc.reason || tc.reason != "" && (!errors.As(err, &failed) || !failed.Live || failed.Need <= failed.Free) {
			t.Errorf("%s: %+v %v", name, failed, err)
		}
	}
	delete(b.f.tools().quota, b.live.UID)
	if _, err := b.s.checkWordPressLive(context.Background(), b.live.ID, b.input().check(), "test operator"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a limit that cannot be read: %v", err)
	}
	b.wantTree(t, b.was)
}

// With a full disk limit, every way back deletes before it writes.
func TestGoingBackWithAFullDisk(t *testing.T) {
	for name, back := range map[string]func(t *testing.T, b *liveBench){
		"an undo of one that is closed": func(t *testing.T, b *liveBench) {
			b.stopped(t, true)
			b.fillDisk()
			b.undo(t)
		},
		"an undo of one that is live": func(t *testing.T, b *liveBench) {
			if _, err := b.put(t); err != nil {
				t.Fatal(err)
			}
			b.fillDisk()
			b.undo(t)
		},
		"the restore the page advises": func(t *testing.T, b *liveBench) {
			b.stopped(t, true)
			full := b.fillDisk()
			cp := b.before
			b.before = func(r record, path string, args []string) {
				cp(r, path, args)
				if path == cpPath && full.full {
					t.Error("the backup's files come before the copy's are gone")
				}
			}
			b.restore(t, true, "fixtureacct_wp")
			if state := b.liveState(t, false); state.State != LiveUndone || b.wayBack() {
				t.Errorf("state: %+v", state)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newLiveBench(t)
			back(t, b)
			b.wantTree(t, b.was)
			b.idle(t)
		})
	}
}

// An ordinary restore of a website that is open deletes nothing.
func TestRestoreOfAnOpenWebsiteDeletesNothing(t *testing.T) {
	b := newLiveBench(t)
	putTree(t, b.live.PublicHTML, map[string]string{"since.txt": "since the backup"})
	b.restore(t, true)
	if _, err := os.Stat(b.path("since.txt")); err != nil {
		t.Error(err)
	}
	for _, c := range b.tools.ran {
		if c.path == findPath && slices.Contains(c.args, "-delete") {
			t.Errorf("find ran: %v", c.args)
		}
	}
}

// The three files the copy replaces come back as they were at the closing.
func TestUndoPutsNewerOwnFilesBack(t *testing.T) {
	b := newLiveBench(t)
	putTree(t, b.live.PublicHTML, map[string]string{".user.ini": "memory_limit = 64M\n"})
	// Nothing else is newer than the backup, which is written down in seconds.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	b.backUp(t, time.Now())
	delete(b.tools.restored, "public_html/.htaccess")
	putTree(t, b.live.PublicHTML, map[string]string{".htaccess": "# added since the backup\n"})
	err := os.Remove(b.path(".user.ini"))
	if err != nil {
		t.Fatal(err)
	}
	want := tree(t, b.live.PublicHTML)
	b.breaks = func(_ record, path string, args []string) bool {
		return path == "wp" && slices.Contains(args, "search-replace")
	}
	if _, err = b.put(t); copyReason(err) != CopyAddresses {
		t.Fatal(err)
	}
	b.breaks = nil
	if got := b.undo(t); got.FilesFrom != nil {
		t.Errorf("a file that was put back is told as lost: %+v", got)
	}
	b.wantTree(t, want)
}

// PHP that goes on with what it read of wp-config.php is ended before the
// database is kept, and again once the website is open.
func TestWordPressLiveStartsPHPAgain(t *testing.T) {
	b := newLiveBench(t)
	user := b.live.Username
	b.before = func(_ record, path string, _ []string) {
		if path == mariadbDumpPath && b.f.restarts[user] != 1 {
			t.Errorf("PHP was started again %d times before the dump", b.f.restarts[user])
		}
	}
	if _, err := b.put(t); err != nil {
		t.Fatal(err)
	}
	if b.f.restarts[user] != 2 {
		t.Errorf("after the put: %d", b.f.restarts[user])
	}
	b.before = nil
	b.undo(t)
	if b.f.restarts[user] != 4 {
		t.Errorf("after the undo: %d", b.f.restarts[user])
	}
	// One that cannot be ended may still take orders: nothing is replaced.
	b = newLiveBench(t)
	b.before = func(_ record, path string, args []string) {
		if path == resticPath && slices.Contains(args, "snapshots") {
			b.f.failure = "php"
		}
	}
	if _, err := b.put(t); copyReason(err) != CopyClose {
		t.Errorf("%v", err)
	}
	b.wantTree(t, b.was)
}

// An undo that came to its end, but could not write that down, is told as what
// it is, with what it lost.
func TestUndoWhoseLastSaveFailed(t *testing.T) {
	for _, how := range []string{"state", "undo"} {
		b := newLiveBench(t)
		if _, err := b.put(t); err != nil {
			t.Fatal(err)
		}
		first := b.undo(t)
		if first.DatabaseFrom == nil || first.FilesFrom == nil {
			t.Fatalf("lost: %+v", first)
		}
		var was wordPressLiveRecord
		if _, err := b.s.readBackup(wordPressLiveKey(b.live.ID), &was); err != nil {
			t.Fatal(err)
		}
		was.State = LiveFilling
		if err := b.s.writeBackup(wordPressLiveKey(b.live.ID), was); err != nil {
			t.Fatal(err)
		}
		if err := b.s.wordPressCopies.KeepConfig(b.live.ID, []byte(b.was["wp-config.php"])); err != nil {
			t.Fatal(err)
		}
		b.s.setLiveFilling(b.live.ID, true)
		b.s.backupMu.Lock()
		b.s.passBackupLock(b.live.ID, b.s.backupMu.Unlock)
		got := first
		if how == "state" {
			state := b.liveState(t, false)
			if state.State != LiveUndone || state.Undone == nil {
				t.Fatalf("state: %+v", state)
			}
			got = *state.Undone
		} else {
			restarts := b.f.restarts[b.live.Username]
			got = b.undo(t)
			if b.f.restarts[b.live.Username] != restarts {
				t.Error("the website was closed once more")
			}
		}
		if got.DatabaseFrom == nil || got.FilesFrom == nil || !got.DatabaseFrom.Equal(*first.DatabaseFrom) {
			t.Errorf("%s: %+v, want %+v", how, got, first)
		}
		if b.wayBack() || !b.watched(t) {
			t.Errorf("%s: way back %v, watched %v", how, b.wayBack(), b.watched(t))
		}
		b.lockFree(t)
	}
}

// A copy that is live and was never said to stay does, in the end, and with it
// goes the dump. So does one whose own database nobody put back.
func TestOldWaysBackAreSwept(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(was *wordPressLiveRecord)
		kept   bool
	}{
		"live, new":                 {func(*wordPressLiveRecord) {}, false},
		"live, old":                 {func(was *wordPressLiveRecord) { was.At = was.At.Add(-wordPressLiveFresh) }, true},
		"open with its copy's, new": {func(was *wordPressLiveRecord) { was.State, was.Files, was.SeenOpen = LiveFilling, false, time.Now() }, false},
		"open with its copy's, old": {func(was *wordPressLiveRecord) {
			was.State, was.Files, was.SeenOpen = LiveFilling, false, time.Now().Add(-wordPressLiveOld)
		}, true},
	} {
		b := newLiveBench(t)
		if _, err := b.put(t); err != nil {
			t.Fatal(err)
		}
		var was wordPressLiveRecord
		if _, err := b.s.readBackup(wordPressLiveKey(b.live.ID), &was); err != nil {
			t.Fatal(err)
		}
		tc.change(&was)
		if err := b.s.writeBackup(wordPressLiveKey(b.live.ID), was); err != nil {
			t.Fatal(err)
		}
		b.s.sweepWordPressLive()
		if state := b.liveState(t, false); (state.State == LiveKept) != tc.kept || b.wayBack() == tc.kept {
			t.Errorf("%s: %+v, way back %v", name, state, b.wayBack())
		}
	}
	// A restore over a copy that is live is the person's own decision.
	b := newLiveBench(t)
	if _, err := b.put(t); err != nil {
		t.Fatal(err)
	}
	b.restore(t, true)
	if state := b.liveState(t, false); state.State != LiveKept || b.wayBack() {
		t.Errorf("after a restore: %+v, way back %v", state, b.wayBack())
	}
}

// While a website has the lock the others are told to come again, and nothing
// of them is begun.
func TestBackupOperationsDoNotWaitForEver(t *testing.T) {
	b := newLiveBench(t)
	b.stopped(t, true)
	b.s.backupLockWait = 20 * time.Millisecond
	b.tools.ran = nil
	ctx, by := context.Background(), "panel"
	other := b.copied
	for name, run := range map[string]func() error{
		"a backup": func() error {
			_, err := b.s.backupAccount(ctx, other.ID, BackupInput{Databases: []string{}, Reason: "Every night"}, by)
			return err
		},
		"a restore": func() error {
			_, err := b.s.restoreAccount(ctx, other.ID, RestoreInput{ExpectedRevision: other.Revision, Snapshot: liveBackup, Files: true, Databases: []string{}, Reason: "By hand"}, by)
			return err
		},
		"one file": func() error {
			_, err := b.s.restoreBackupFile(ctx, other.ID, RestoreFileInput{ExpectedRevision: other.Revision, Snapshot: liveBackup, Path: "public_html/a.txt", Reason: "By hand"}, by)
			return err
		},
		"a test of the backups": func() error {
			got, err := b.s.drillAccount(ctx, other.ID, DrillInput{Reason: "Every week"}, by)
			if err == nil {
				t.Errorf("a drill that did not run answers %+v", got)
			}
			return err
		},
		"the clean-up": func() error { _, err := b.s.pruneBackups(ctx, PruneInput{Reason: "Every week"}, by); return err },
		"the server's": func() error { _, err := b.s.backupServer(ctx, ServerCopyInput{Reason: "Every night"}, by); return err },
	} {
		if err := run(); backupStep(err) != "wait" {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, c := range b.tools.ran {
		t.Errorf("%s ran", c.path)
	}
	b.undo(t)
	b.wantTree(t, b.was)
}
