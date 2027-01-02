//go:build linux

package hostaccounts

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/sitesource"
)

// Two rules of a website that stopped halfway: nothing puts one back by itself
// that has been open, and none is closed, and nothing of it deleted, before what
// brings it back is there.

// byItself is what the panel asks without a person.
func (b *liveBench) byItself() error { return b.undoSeen(UndoUnseen) }

func (b *liveBench) undoSeen(seen string) error {
	in := b.undoInput()
	in.Seen = seen
	_, err := b.s.undoWordPressLive(context.Background(), b.live.ID, in, "panel")
	return err
}

func (b *liveBench) record(t *testing.T) wordPressLiveRecord {
	t.Helper()
	var was wordPressLiveRecord
	if _, err := b.s.readBackup(wordPressLiveKey(b.live.ID), &was); err != nil {
		t.Fatal(err)
	}
	return was
}

// A website that was opened, and whose owner then took its wp-config.php away, is
// somebody's work.
func TestAWebsiteThatWasOpenIsLeftAlone(t *testing.T) {
	own := map[string]string{"index.html": "my new website", "docs/a.html": "a new page"}
	for name, tc := range map[string]struct {
		looked bool // somebody saw it open first
		door   string
	}{
		"opened, then replaced by another website": {true, ""},
		"the file that closed it is gone":          {false, ""},
		"opened, then closed by hand":              {true, string(sitesource.WPConfigFilling)},
		"open at this moment":                      {false, shopConfig},
	} {
		t.Run(name, func(t *testing.T) {
			b := newLiveBench(t)
			b.stopped(t, true)
			if tc.looked {
				putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": shopConfig})
				if state := b.liveState(t, false); state.Closed || !state.SeenOpen {
					t.Fatalf("opened: %+v", state)
				}
			}
			if err := os.RemoveAll(b.path("wp-content")); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(b.path("wp-config.php")); err != nil {
				t.Fatal(err)
			}
			putTree(t, b.live.PublicHTML, own)
			if tc.door != "" {
				putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": tc.door})
			}
			want := tree(t, b.live.PublicHTML)
			for range 2 {
				if err := b.byItself(); backupStep(err) != "open" {
					t.Errorf("by itself: %v", err)
				}
			}
			b.wantTree(t, want)
			if len(b.loads()) != 1 {
				t.Errorf("loads: %d", len(b.loads()))
			}
			if state := b.liveState(t, false); !state.SeenOpen || state.Closed != (tc.door == string(sitesource.WPConfigFilling)) || state.State != LiveFilling || !b.wayBack() {
				t.Errorf("state: %+v", state)
			}
			// A person's press puts it back, and says what that loses.
			if got := b.undo(t); got.FilesFrom == nil || got.DatabaseFrom == nil {
				t.Errorf("lost: %+v", got)
			}
			b.wantTree(t, b.was)
		})
	}
	// The file that closed it is gone: it is backed up and watched like any other.
	b := newLiveBench(t)
	b.stopped(t, true)
	if err := os.Remove(b.path("wp-config.php")); err != nil {
		t.Fatal(err)
	}
	if err := b.s.refuseClosed(context.Background(), recordFor(t, b.s, b.live.ID)); err != nil {
		t.Errorf("a backup of it: %v", err)
	}
	b.s.followLiveFilling(context.Background())
	if !b.watched(t) || b.record(t).SeenOpen.IsZero() {
		t.Errorf("watched %v, %+v", b.watched(t), b.record(t))
	}
	// One that nobody opened goes back by itself.
	b = newLiveBench(t)
	b.stopped(t, true)
	if err := b.byItself(); err != nil {
		t.Fatal(err)
	}
	b.wantTree(t, b.was)
}

// Nothing was replaced yet, and the file that closed it is gone: its own is not
// thrown away, and a person's press brings it back.
func TestAnEmptyDoorOfAWholeWebsite(t *testing.T) {
	b := newLiveBench(t)
	b.stopped(t, true)
	was := b.record(t)
	was.Tables, was.Files, was.Undone = false, false, nil
	if err := b.s.writeBackup(wordPressLiveKey(b.live.ID), was); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(b.path("wp-config.php")); err != nil {
		t.Fatal(err)
	}
	if state := b.liveState(t, false); state.State != LiveFilling || state.Closed || state.Replaced || !b.wayBack() {
		t.Errorf("state: %+v, way back %v", state, b.wayBack())
	}
	if err := b.byItself(); backupStep(err) != "open" {
		t.Errorf("by itself: %v", err)
	}
	b.undo(t)
	if config, err := os.ReadFile(b.path("wp-config.php")); err != nil || string(config) != b.was["wp-config.php"] || b.wayBack() {
		t.Errorf("%q %v, way back %v", config, err, b.wayBack())
	}
}

// Opened while the backup is unpacked, or before the database is loaded: that
// stops it, whoever asked, and nothing more is replaced.
func TestOpenedWhileItIsPutBack(t *testing.T) {
	for _, asked := range []bool{false, true} {
		for _, when := range []string{resticPath, cpPath} {
			b := newLiveBench(t)
			b.stopped(t, true)
			b.before = func(_ record, path string, args []string) {
				if path == when && (path != resticPath || slices.Contains(args, "restore")) {
					putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": shopConfig, "since.txt": "a visitor's"})
				}
			}
			var err error
			if asked {
				_, err = b.s.undoWordPressLive(context.Background(), b.live.ID, b.undoInput(), "test operator")
			} else {
				err = b.byItself()
			}
			if backupStep(err) != "open" || len(b.loads()) != 1 {
				t.Errorf("%s: %v, loads %d", when, err, len(b.loads()))
			}
			if _, err := os.Stat(b.path("since.txt")); err != nil || b.closed(t) {
				t.Errorf("%s: %v, closed %v", when, err, b.closed(t))
			}
			b.before = nil
			if state := b.liveState(t, false); !state.SeenOpen || state.Files != (when == resticPath) || !state.Database {
				t.Errorf("%s: %+v", when, state)
			}
			if got := b.undo(t); got.DatabaseFrom == nil {
				t.Errorf("%s: lost %+v", when, got)
			}
			if when == resticPath {
				b.wantTree(t, b.was)
			}
		}
	}
	// So does an ordinary restore not delete what is there then.
	b := newLiveBench(t)
	b.stopped(t, true)
	b.before = func(_ record, path string, args []string) {
		if path == resticPath && slices.Contains(args, "restore") {
			putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": shopConfig, "since.txt": "a visitor's"})
		}
	}
	b.restore(t, true, "fixtureacct_wp")
	if _, err := os.Stat(b.path("since.txt")); err != nil {
		t.Error(err)
	}
}

// unpackFails is a storage that is away as the backup is unpacked.
func unpackFails(_ record, path string, args []string) bool {
	return path == resticPath && slices.Contains(args, "restore")
}

// order is work on an open website. It answers the website with that.
func (b *liveBench) order(t *testing.T) map[string]string {
	t.Helper()
	putTree(t, b.live.PublicHTML, map[string]string{"order.txt": "a customer's"})
	return tree(t, b.live.PublicHTML)
}

// A copy that is live and open goes back without a person in the first try after
// its home page failed, and in no other, whatever the panel says later.
func TestALiveCopyHasOneTryByItself(t *testing.T) {
	live := func() *liveBench {
		b := newLiveBench(t)
		if _, err := b.put(t); err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := live()
	if err := b.undoSeen(UndoSawFail); err != nil {
		t.Fatal(err)
	}
	b.wantTree(t, b.was)

	for name, first := range map[string]func(*testing.T, *liveBench){
		"the first try failed": func(t *testing.T, b *liveBench) {
			b.breaks = unpackFails
			if err := b.undoSeen(UndoSawFail); backupStep(err) != "restore" {
				t.Fatal(err)
			}
			b.breaks = nil
		},
		"the panel was restarted": func(t *testing.T, b *liveBench) {
			if err := b.byItself(); backupStep(err) != "open" {
				t.Fatal(err)
			}
			b.lockFree(t)
		},
		"it went live a while ago": func(t *testing.T, b *liveBench) {
			was := b.record(t)
			was.Opened = was.Opened.Add(-liveLockKept)
			if err := b.s.writeBackup(wordPressLiveKey(b.live.ID), was); err != nil {
				t.Fatal(err)
			}
		},
	} {
		b := live()
		first(t, b)
		want, loads := b.order(t), len(b.loads())
		for _, seen := range []string{UndoSawFail, UndoUnseen, UndoSawClosed} {
			if err := b.undoSeen(seen); backupStep(err) != "open" {
				t.Errorf("%s, %q: %v", name, seen, err)
			}
		}
		b.wantTree(t, want)
		if state := b.liveState(t, false); state.State != LiveFilling || state.Closed || !state.SeenOpen || state.Result == nil || !b.wayBack() || len(b.loads()) != loads {
			t.Errorf("%s: %+v", name, state)
		}
		// It waits for a person, longer than the backup lock is kept.
		b.s.leaveWordPressLive(b.live.ID)
		if got := b.undo(t); got.DatabaseFrom == nil || got.FilesFrom == nil {
			t.Errorf("%s: lost %+v", name, got)
		}
		b.wantTree(t, b.was)
	}
	// Closed by the first try, nobody uses it, so later ones go on.
	b = live()
	b.tools.failLoad = true
	if err := b.undoSeen(UndoSawFail); err == nil {
		t.Fatal("it ended well")
	}
	b.tools.failLoad = false
	if state := b.liveState(t, false); !state.Closed || state.SeenOpen || state.Result != nil {
		t.Errorf("closed: %+v", state)
	}
	if err := b.byItself(); err != nil {
		t.Fatal(err)
	}
	b.wantTree(t, b.was)
	// Or stays, with all of the copy.
	b = live()
	_ = b.byItself()
	if state := b.liveState(t, true); state.State != LiveKept || state.Result == nil || b.wayBack() {
		t.Errorf("kept: %+v", state)
	}
}

// A press for a closed website is not one for the website that somebody opened
// before the press, or its next try, acts.
func TestAPressForAClosedWebsite(t *testing.T) {
	b := newLiveBench(t)
	b.stopped(t, true)
	b.breaks = unpackFails
	if err := b.undoSeen(UndoSawClosed); backupStep(err) != "restore" {
		t.Fatal(err)
	}
	b.breaks = nil
	putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": shopConfig})
	want := b.order(t)
	if err := b.undoSeen(UndoSawClosed); backupStep(err) != "open" {
		t.Errorf("open by then: %v", err)
	}
	b.wantTree(t, want)
	// Closed by hand after that, it goes back for a person who saw it so.
	putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": string(sitesource.WPConfigFilling)})
	if err := b.byItself(); backupStep(err) != "open" {
		t.Errorf("by itself: %v", err)
	}
	if err := b.undoSeen(UndoSawClosed); err != nil {
		t.Fatal(err)
	}
	b.wantTree(t, b.was)
	if err := b.undoSeen("live"); !errors.Is(err, ErrInvalid) {
		t.Errorf("another word: %v", err)
	}
}

// A website that was open and is closed again would stay closed for good without
// its way back: nobody keeps it, and the 30 days do not.
func TestAClosedWebsiteIsNotKept(t *testing.T) {
	b := newLiveBench(t)
	b.stopped(t, true)
	putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": shopConfig})
	b.liveState(t, false)
	putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": string(sitesource.WPConfigFilling)})
	if state := b.liveState(t, true); state.State != LiveFilling || !state.Closed || !b.wayBack() {
		t.Errorf("asked: %+v, way back %v", state, b.wayBack())
	}
	was := b.record(t)
	was.SeenOpen = time.Now().Add(-wordPressLiveOld - time.Hour)
	if err := b.s.writeBackup(wordPressLiveKey(b.live.ID), was); err != nil {
		t.Fatal(err)
	}
	b.s.sweepWordPressLive()
	if state := b.liveState(t, false); state.State != LiveFilling || !b.wayBack() {
		t.Errorf("after 30 days: %+v, way back %v", state, b.wayBack())
	}
	b.undo(t)
	b.wantTree(t, b.was)
}

// With the files only, a full restore that stops at the database has put back all
// that was the copy's.
func TestARestoreOfFilesOnlyThatStopsAtTheDatabase(t *testing.T) {
	b := newLiveBench(t)
	b.breaks = func(_ record, path string, args []string) bool {
		return path == tarPath && slices.Contains(args, "--extract")
	}
	in := b.input()
	in.FilesOnly = true
	if _, err := b.s.putWordPressLive(context.Background(), b.live.ID, in, "test operator"); err == nil || !b.closed(t) {
		t.Fatalf("it did not stop: %v", err)
	}
	b.breaks = nil
	b.tools.failLoad = true
	if _, err := b.s.restoreAccount(context.Background(), b.live.ID, RestoreInput{ExpectedRevision: b.live.Revision, Snapshot: liveBackup, Files: true, Databases: []string{"fixtureacct_wp"}, Reason: "By hand"}, "test operator"); err == nil {
		t.Fatal("it ended well")
	}
	if state := b.liveState(t, false); state.State != LiveUndone || state.Undone == nil || state.Undone.ByRestore != restoredFiles || state.Undone.FilesFrom != nil {
		t.Errorf("%+v %+v", state, state.Undone)
	}
}

// After a restore of the database alone, a full one stops at the database: that is
// half there now, so the one that was kept when the website was closed stays, and
// puts it right.
func TestARestoreThatStopsAtADatabaseThatWasBack(t *testing.T) {
	b := newLiveBench(t)
	b.stopped(t, true)
	b.restore(t, false, "fixtureacct_wp")
	if !b.closed(t) || b.record(t).Tables {
		t.Fatalf("closed %v, %+v", b.closed(t), b.record(t))
	}
	b.tools.failLoad = true
	if _, err := b.s.restoreAccount(context.Background(), b.live.ID, RestoreInput{ExpectedRevision: b.live.Revision, Snapshot: liveBackup, Files: true, Databases: []string{"fixtureacct_wp"}, Reason: "By hand"}, "test operator"); err == nil {
		t.Fatal("it ended well")
	}
	b.tools.failLoad = false
	if state := b.liveState(t, false); state.State != LiveFilling || state.Closed || !state.Database || !b.wayBack() {
		t.Errorf("%+v, way back %v", state, b.wayBack())
	}
	loads := len(b.loads())
	b.undo(t)
	if len(b.loads()) != loads+1 {
		t.Errorf("loads %q", b.loads())
	}
	b.wantTree(t, b.was)
}

// The website is open while its backup is unpacked. When that took long, people
// may have used it, so it is not closed any more without one of them asking.
func TestUnpackingThatTakesLong(t *testing.T) {
	b := newLiveBench(t)
	if _, err := b.put(t); err != nil {
		t.Fatal(err)
	}
	was := b.record(t)
	was.Opened = time.Now().UTC().Add(2*time.Second - liveLockKept)
	if err := b.s.writeBackup(wordPressLiveKey(b.live.ID), was); err != nil {
		t.Fatal(err)
	}
	var want map[string]string
	b.breaks = func(_ record, path string, args []string) bool {
		if path == resticPath && slices.Contains(args, "restore") {
			want = b.order(t)
			time.Sleep(time.Until(was.Opened.Add(liveLockKept)))
		}
		return false
	}
	loads := len(b.loads())
	if err := b.undoSeen(UndoSawFail); backupStep(err) != "open" {
		t.Fatal(err)
	}
	b.breaks = nil
	b.wantTree(t, want)
	if state := b.liveState(t, false); state.Closed || !state.SeenOpen || state.Result == nil || !b.wayBack() || len(b.loads()) != loads {
		t.Errorf("%+v", state)
	}
	b.undo(t)
	b.wantTree(t, b.was)
}

// What brings an open website back is not there, or not now: it stays open, with
// every file, also when its disk limit is full.
func TestAnOpenWebsiteIsNotClosedForNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		breaks func(t *testing.T, b *liveBench)
		step   string
	}{
		"the backup is gone": {func(_ *testing.T, b *liveBench) { b.tools.snapshots = "[]" }, "gone"},
		"the storage is away": {func(_ *testing.T, b *liveBench) {
			b.breaks = func(_ record, path string, args []string) bool {
				return path == resticPath && slices.Contains(args, "snapshots")
			}
		}, "snapshot"},
		"it cannot be unpacked": {func(_ *testing.T, b *liveBench) {
			b.breaks = func(_ record, path string, args []string) bool {
				return path == resticPath && slices.Contains(args, "restore")
			}
		}, "restore"},
		"the kept database is gone": {func(t *testing.T, b *liveBench) {
			if err := os.Remove(filepath.Join(b.s.backup.(*resticEngine).dir, wayBackFolder, b.live.ID, dumpName("fixtureacct_wp"))); err != nil {
				t.Fatal(err)
			}
		}, "kept"},
		"its wp-config.php is not ours to replace": {func(t *testing.T, b *liveBench) {
			putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": shopConfig + "// caf\xe9\n"})
		}, "config"},
	} {
		for _, half := range []bool{false, true} {
			for _, full := range []bool{false, true} {
				b := newLiveBench(t)
				if half {
					b.stopped(t, true)
					putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": shopConfig})
				} else if _, err := b.put(t); err != nil {
					t.Fatal(err)
				}
				tc.breaks(t, b)
				if full {
					b.fillDisk()
				}
				want := tree(t, b.live.PublicHTML)
				_, err := b.s.undoWordPressLive(context.Background(), b.live.ID, b.undoInput(), "test operator")
				if backupStep(err) != tc.step {
					t.Errorf("%s: %v", name, err)
				}
				b.wantTree(t, want)
				state := LiveFilling
				if !half && tc.step == "kept" {
					state = LiveDone
				}
				if got := b.liveState(t, false); got.State != state || got.Closed || !b.watched(t) || (got.Result != nil) == half {
					t.Errorf("%s: %+v, watched %v", name, got, b.watched(t))
				}
			}
		}
	}
}

// A file that is no plain text is not the one that closes a website: it is
// backed up and restored like any other.
func TestAnOddConfigIsNotAClosedWebsite(t *testing.T) {
	for _, kind := range []string{"latin1", "link"} {
		b := newLiveBench(t)
		b.stopped(t, true)
		if kind == "latin1" {
			putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": shopConfig + "// caf\xe9\n"})
		} else {
			if err := errors.Join(os.Remove(b.path("wp-config.php")), os.WriteFile(b.path("real.php"), []byte(shopConfig), 0o644), os.Symlink("real.php", b.path("wp-config.php"))); err != nil {
				t.Fatal(err)
			}
		}
		if err := b.s.refuseClosed(context.Background(), recordFor(t, b.s, b.live.ID)); err != nil {
			t.Errorf("%s: a backup: %v", kind, err)
		}
		_, err := b.s.undoWordPressLive(context.Background(), b.live.ID, b.undoInput(), "test operator")
		var failed *BackupError
		if !errors.As(err, &failed) || failed.Step != "config" || !strings.Contains(failed.Detail, "public_html/wp-config.php") {
			t.Errorf("%s: the way back: %v", kind, err)
		}
		b.restore(t, true, "fixtureacct_wp")
		if state := b.liveState(t, false); state.State != LiveUndone {
			t.Errorf("%s: after a restore: %+v", kind, state)
		}
	}
}

// The files are back though the database failed: only that is left to do, and the
// web server may read them.
func TestARestoreThatStopsAtTheDatabase(t *testing.T) {
	b := newLiveBench(t)
	b.stopped(t, true)
	granted := len(b.f.webGranted)
	b.tools.failLoad = true
	if _, err := b.s.restoreAccount(context.Background(), b.live.ID, RestoreInput{ExpectedRevision: b.live.Revision, Snapshot: liveBackup, Files: true, Databases: []string{"fixtureacct_wp"}, Reason: "By hand"}, "test operator"); err == nil {
		t.Fatal("it ended well")
	}
	b.tools.failLoad = false
	if state := b.liveState(t, false); state.Closed || state.Files || !state.Database || !b.wayBack() || len(b.f.webGranted) != granted+1 {
		t.Errorf("state: %+v, way back %v, granted %d times", state, b.wayBack(), len(b.f.webGranted)-granted)
	}
	b.tools.snapshots = "[]" // nothing of the storage is needed for the rest
	if got := b.undo(t); got.DatabaseFrom == nil || got.ByRestore != restoredFiles {
		t.Errorf("lost: %+v", got)
	}
	b.wantTree(t, b.was)
}

// The database came from the backup, and the files follow: what came in between
// that backup and the closing is gone, so it is not told as nothing.
func TestADatabaseFromTheBackupIsTold(t *testing.T) {
	b := newLiveBench(t)
	b.stopped(t, true)
	b.restore(t, false, "fixtureacct_wp")
	if state := b.liveState(t, false); !state.Closed || state.Database || !state.Files {
		t.Fatalf("state: %+v", state)
	}
	if got := b.undo(t); got.ByRestore != restoredDatabase || got.DatabaseFrom != nil {
		t.Errorf("told: %+v", got)
	}
}

// A website that was opened by hand can be said to stay, and does so after 30
// days anyway: then another copy can go live.
func TestAWebsiteOpenedByHandStays(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	for _, how := range []string{"asked", "after 30 days"} {
		b := newLiveBench(t)
		b.stopped(t, true)
		if how == "asked" {
			server := &http.Server{Handler: handler(b.s)}
			go server.Serve(l)
			t.Cleanup(func() { server.Close() })
		}
		if state := b.liveState(t, true); state.State != LiveFilling || !b.wayBack() {
			t.Fatalf("a closed one: %+v", state)
		}
		putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": shopConfig})
		b.liveState(t, false)
		if was := b.record(t); was.SeenOpen.IsZero() || !was.Opened.Equal(was.At) {
			t.Fatalf("seen %v, opened %v, began %v", was.SeenOpen, was.Opened, was.At)
		}
		if how == "asked" {
			c := testSocketClient(socket).(WordPressLiveService)
			if got, err := c.WordPressLiveState(context.Background(), b.live.ID, WordPressLiveStateInput{Backup: liveBackup, Keep: true}, "panel"); err != nil || got.State != LiveKept || got.Result != nil {
				t.Errorf("%+v %v", got, err)
			}
		} else {
			b.s.sweepWordPressLive()
			was := b.record(t)
			if was.State != LiveFilling {
				t.Fatalf("at once: %+v", was)
			}
			was.SeenOpen = time.Now().Add(-wordPressLiveOld - time.Hour)
			if err := b.s.writeBackup(wordPressLiveKey(b.live.ID), was); err != nil {
				t.Fatal(err)
			}
			b.s.sweepWordPressLive()
		}
		if state := b.liveState(t, false); state.State != LiveKept || b.wayBack() {
			t.Errorf("%s: %+v, way back %v", how, state, b.wayBack())
		}
	}
}

// The clean-up of old backups leaves the one a website still goes back to.
func TestPruneLeavesTheWayBack(t *testing.T) {
	b := newLiveBench(t)
	needs := func(want ...string) {
		t.Helper()
		if got, err := b.s.wordPressLiveNeeds(); err != nil || !slices.Equal(got, want) {
			t.Errorf("needs %v %v, want %v", got, err, want)
		}
	}
	needs()
	b.stopped(t, true)
	needs(liveBackup)
	old, other := strings.Repeat("1", 64), strings.Repeat("2", 64)
	forgets := func(list string, keep ...string) [][]string {
		t.Helper()
		b.tools.forgets = list
		b.tools.ran = nil
		if _, err := b.s.backup.Prune(context.Background(), engineTarget(t), keep); err != nil {
			t.Fatal(err)
		}
		var out [][]string
		for _, c := range b.tools.ran {
			if c.path == resticPath && slices.Contains(c.args, "forget") {
				out = append(out, c.args[8:])
			}
		}
		return out
	}
	list := `[{"remove":[{"id":"` + old + `"},{"id":"` + liveBackup + `"}]},{"remove":null},{"remove":[{"id":"` + other + `"}]}]`
	got := forgets(list, liveBackup)
	if len(got) != 2 || !slices.Contains(got[0], "--dry-run") || slices.Contains(got[0], "--prune") || !slices.Equal(got[1], []string{"forget", "--json", "--prune", old, other}) {
		t.Errorf("%q", got)
	}
	// Also when it is young still: the rule itself does not know of it.
	if got = forgets(`[{"remove":[{"id":"`+old+`"}]}]`, liveBackup); len(got) != 2 || !slices.Equal(got[1], []string{"forget", "--json", "--prune", old}) {
		t.Errorf("%q", got)
	}
	if got = forgets(list); len(got) != 1 || !slices.Equal(got[0], forgetArgs()) {
		t.Errorf("%q", got)
	}
	// restic says nothing when there is no backup at all.
	if got = forgets("\n", liveBackup); len(got) != 1 {
		t.Errorf("%q", got)
	}
	// An answer that cannot be read removes nothing.
	b.tools.forgets, b.tools.ran = `[{"remove":[{"id":"latest"}]}]`, nil
	if _, err := b.s.backup.Prune(context.Background(), engineTarget(t), []string{liveBackup}); err == nil || len(b.tools.ran) != 2 {
		t.Errorf("%v, ran %d", err, len(b.tools.ran))
	}
	b.undo(t)
	needs()
}
