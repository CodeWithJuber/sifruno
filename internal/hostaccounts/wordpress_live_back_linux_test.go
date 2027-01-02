//go:build linux

package hostaccounts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// What a put that goes wrong, or is undone, must leave behind.

func (b *liveBench) put(t *testing.T) (WordPressLiveResult, error) {
	t.Helper()
	return b.s.putWordPressLive(context.Background(), b.live.ID, b.input(), "test operator")
}

func (b *liveBench) undo(t *testing.T) WordPressLiveUndoResult {
	t.Helper()
	got, err := b.s.undoWordPressLive(context.Background(), b.live.ID, b.undoInput(), "test operator")
	if err != nil || !got.Restored {
		t.Fatalf("going back: %+v %v", got, err)
	}
	return got
}

// waits reports that run is still going after a moment, and answers its end.
func waits(t *testing.T, run func() error) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- run() }()
	select {
	case err := <-done:
		t.Fatalf("it did not wait: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	return done
}

func ended(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("it waits for ever")
		return nil
	}
}

// The watcher has checked the live website's .htaccess files before, and the
// copy closes a folder the live website does not: both are closed by the merged
// rules, which count as checked now.
func TestPutWordPressLiveOverACheckedWebsite(t *testing.T) {
	b := newLiveBench(t)
	putTree(t, b.copied.PublicHTML, map[string]string{"private/.htaccess": "Require all denied\n", "private/list.csv": "names"})
	if err := b.s.reloadForHtaccess(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b.s.access[b.live.ID].checked.IsZero() {
		t.Fatal("the live website was not checked")
	}
	if _, err := b.put(t); err != nil {
		t.Fatal(err)
	}
	if len(b.s.access[b.live.ID].Rules) != 1 {
		t.Errorf("rules: %+v", b.s.access[b.live.ID])
	}
}

// The same for a new copy, whose empty folder the watcher was quick to check.
func TestCopyWordPressIntoACheckedWebsite(t *testing.T) {
	b := newCopyBench(t)
	putTree(t, b.from.PublicHTML, map[string]string{"private/.htaccess": "Require all denied\n", "private/list.csv": "names"})
	if err := b.s.reloadForHtaccess(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b.s.access[b.to.ID].checked.IsZero() {
		t.Fatal("the copy was not checked")
	}
	if _, err := b.s.copyWordPress(context.Background(), b.to.ID, b.input(), "test operator"); err != nil {
		t.Fatal(err)
	}
}

// The website is open, and nothing is held, while another backup runs.
func TestPutWordPressLiveWaitsForTheBackupLockWhileOpen(t *testing.T) {
	b := newLiveBench(t)
	b.s.backupMu.Lock()
	done := waits(t, func() error { _, err := b.put(t); return err })
	if b.closed(t) {
		t.Error("the website is closed while the put waits")
	}
	b.s.mu.Lock()
	if len(b.s.installing) != 0 {
		t.Errorf("held: %v", b.s.installing)
	}
	b.s.mu.Unlock()
	b.s.backupMu.Unlock()
	if err := ended(t, done); err != nil {
		t.Fatal(err)
	}

	// It does not wait for ever, and says so.
	other := newLiveBench(t)
	other.s.wordPressLiveWait = 20 * time.Millisecond
	other.s.backupMu.Lock()
	if _, err := other.put(t); copyReason(err) != CopyWait {
		t.Errorf("after the wait: %v", err)
	}
	other.wantTree(t, other.was)
	// The one that gave up gives back what it then gets.
	other.s.backupMu.Unlock()
	if _, err := other.put(t); err != nil && copyReason(err) != CopyWait {
		t.Errorf("the next one: %v", err)
	}
}

// A backup that waits since the website was closed comes after the way back.
func TestUndoWordPressLiveDoesNotWaitForABackup(t *testing.T) {
	for name, fails := range map[string]bool{"after a failure": true, "after it went live": false} {
		t.Run(name, func(t *testing.T) {
			b := newLiveBench(t)
			b.tools.failLoad = fails
			if _, err := b.put(t); (err != nil) != fails {
				t.Fatal(err)
			}
			b.tools.failLoad = false
			backup := waits(t, func() error { b.s.backupMu.Lock(); return nil })
			// The put ended, and its own way back has the lock.
			going := make(chan error, 1)
			go func() {
				_, err := b.s.undoWordPressLive(context.Background(), b.live.ID, b.undoInput(), "test operator")
				going <- err
			}()
			if err := ended(t, going); err != nil {
				t.Fatal(err)
			}
			if err := ended(t, backup); err != nil {
				t.Fatal(err)
			}
			b.s.backupMu.Unlock()
		})
	}
}

// Kept, the lock is free at once. With nobody to say anything, it is free after
// a while, and the website that is live stays.
func TestWordPressLiveLockIsGivenBack(t *testing.T) {
	b := newLiveBench(t)
	if _, err := b.put(t); err != nil {
		t.Fatal(err)
	}
	if b.s.backupMu.TryLock() {
		t.Fatal("the lock is free before anyone said that the website is to stay")
	}
	if state := b.liveState(t, true); state.State != LiveKept || state.Closed || state.Result == nil {
		t.Errorf("state: %+v", state)
	}
	if !b.s.backupMu.TryLock() {
		t.Fatal("the lock is not free")
	}
	b.s.backupMu.Unlock()
	if b.wayBack() {
		t.Error("the kept database stays on the server")
	}
	if got, err := b.s.undoWordPressLive(context.Background(), b.live.ID, b.undoInput(), "test operator"); !errors.Is(err, ErrConflict) || got.Restored {
		t.Errorf("one that stays was undone: %+v %v", got, err)
	}

	b = newLiveBench(t)
	b.s.backupLockKept = 50 * time.Millisecond
	if _, err := b.put(t); err != nil {
		t.Fatal(err)
	}
	b.s.backupMu.Lock()
	b.s.backupMu.Unlock()
	if state := b.liveState(t, false); state.State != LiveKept || b.wayBack() {
		t.Errorf("state: %+v", state)
	}
}

// After a restart of the helper in the middle, the lock is the website's again,
// and its .htaccess files are still left alone.
func TestWordPressLiveAfterARestart(t *testing.T) {
	b := newLiveBench(t)
	b.tools.failLoad = true
	if _, err := b.put(t); err == nil {
		t.Fatal("it ended well")
	}
	b.tools.failLoad = false
	b.s.freeBackupLock(b.live.ID)
	b.s.liveFilling = nil
	if err := b.s.loadLiveFilling(); err != nil || !b.s.liveFilling[b.live.ID] {
		t.Fatalf("after a restart: %v %v", b.s.liveFilling, err)
	}
	if err := b.s.cleanBackupLeftoversAtStart(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !b.wayBack() {
		t.Fatal("the kept database was swept away")
	}
	if b.s.backupMu.TryLock() {
		t.Fatal("another backup can come first")
	}
	b.undo(t)
	b.wantTree(t, b.was)
	if !b.s.backupMu.TryLock() {
		t.Fatal("the lock is not free")
	}
	b.s.backupMu.Unlock()
	if len(b.s.liveFilling) != 0 {
		t.Errorf("still left alone: %v", b.s.liveFilling)
	}
}

// The lock that is kept for a website goes with the website: neither its delete
// nor a later start of the helper holds up the backups of the others.
func TestWordPressLiveLockOfADeletedWebsite(t *testing.T) {
	b := newLiveBench(t)
	b.tools.failLoad = true
	if _, err := b.put(t); err == nil {
		t.Fatal("it ended well")
	}
	if b.s.backupMu.TryLock() {
		t.Fatal("the lock was not kept for the website")
	}
	if _, err := b.s.delete(context.Background(), b.live.ID, DeleteInput{ExpectedRevision: b.live.Revision, Reason: "Gone"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if !b.s.backupMu.TryLock() {
		t.Fatal("the lock is kept for a website that is gone")
	}
	b.s.backupMu.Unlock()
	if was := b.record(t); !was.unsettled() {
		t.Fatalf("the record that the start finds: %+v", was)
	}
	if err := b.s.cleanBackupLeftoversAtStart(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !b.s.backupMu.TryLock() {
		t.Fatal("after a restart the lock is kept for a website that is gone")
	}
	b.s.backupMu.Unlock()
	if b.wayBack() {
		t.Error("its kept database stays on the server")
	}
}

// What stops a put before it has replaced anything opens the website at once,
// and its database is never touched. An order of after the backup stays.
func TestPutWordPressLiveThatReplacedNothing(t *testing.T) {
	for name, change := range map[string]func(b *liveBench){
		"the live dump": func(b *liveBench) { b.tools.failSQL = "CREATE USER" },
		"the copy's dump": func(b *liveBench) {
			run := b.s.backup.(*resticEngine).run
			b.s.backup.(*resticEngine).run = func(ctx context.Context, c backupCommand) ([]byte, int, error) {
				if c.path == mariadbDumpPath && c.uid == b.copied.UID {
					return []byte("Lost connection"), 2, nil
				}
				return run(ctx, c)
			}
		},
		"a look at what is newer": func(b *liveBench) {
			b.breaks = func(_ record, path string, args []string) bool {
				return path == findPath && slices.Contains(args, "-newerct")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newLiveBench(t)
			change(b)
			if name == "a look at what is newer" {
				run := b.s.backup.(*resticEngine).run
				b.s.backup.(*resticEngine).run = func(ctx context.Context, c backupCommand) ([]byte, int, error) {
					if b.breaks(record{}, c.path, c.args) {
						return nil, 1, nil
					}
					return run(ctx, c)
				}
			}
			if _, err := b.put(t); err == nil {
				t.Fatal("it ended well")
			}
			if b.closed(t) {
				t.Error("the website stays closed")
			}
			b.wantTree(t, b.was)
			if loads := b.loads(); len(loads) != 0 {
				t.Errorf("its database was written: %q", loads)
			}
			b.idle(t)
			if got := b.undo(t); got.DatabaseFrom != nil || got.FilesFrom != nil {
				t.Errorf("lost: %+v", got)
			}
			if loads := b.loads(); len(loads) != 0 {
				t.Errorf("going back wrote its database: %q", loads)
			}
			if b.wayBack() || !b.s.backupMu.TryLock() {
				t.Error("something of it stays")
			}
		})
	}
}

// Stopped right after it was closed, as by a restart: going back opens it, and
// asks nothing of the backup storage or the database.
func TestUndoWordPressLiveOfAWebsiteThatWasOnlyClosed(t *testing.T) {
	b := newLiveBench(t)
	config, err := os.ReadFile(filepath.Join(b.live.PublicHTML, "wp-config.php"))
	if err != nil {
		t.Fatal(err)
	}
	if err = b.s.wordPressCopies.KeepConfig(b.live.ID, config); err != nil {
		t.Fatal(err)
	}
	if err = b.s.writeBackup(wordPressLiveKey(b.live.ID), wordPressLiveRecord{Backup: liveBackup, Database: "fixtureacct_wp", State: LiveFilling, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err = b.s.closeWordPressLive(context.Background(), recordFor(t, b.s, b.live.ID), recordFor(t, b.s, b.copied.ID), config); err != nil || !b.closed(t) {
		t.Fatalf("closing: %v", err)
	}
	b.tools.ran = nil
	// Somebody else's backup runs.
	b.s.backupMu.Lock()
	b.undo(t)
	b.wantTree(t, b.was)
	for _, c := range b.tools.ran {
		if c.path == resticPath || c.path == mariadbPath && c.uid != 0 {
			t.Errorf("going back ran %s", c.path)
		}
	}
}

// An order of between the backup and the closing is in what comes back, and the
// files of that time are named as not being there.
func TestUndoWordPressLiveKeepsLaterOrders(t *testing.T) {
	b := newLiveBench(t)
	taken := time.Now().Add(-time.Hour).Truncate(time.Second).UTC()
	b.backUp(t, taken)
	b.orders = "INSERT INTO `wp_posts` VALUES (7); -- an order since the backup\n"
	b.tools.failLoad = true
	if _, err := b.put(t); copyReason(err) != CopyLoad {
		t.Fatal(err)
	}
	b.tools.failLoad = false
	got := b.undo(t)
	loads := b.loads()
	if !strings.HasSuffix(loads[len(loads)-1], b.orders) {
		t.Errorf("loaded %q", loads[len(loads)-1])
	}
	// Its files were never touched, so none is lost, and the backup is not read.
	if got.DatabaseFrom != nil || got.FilesFrom != nil {
		t.Errorf("lost: %+v", got)
	}
	for _, c := range b.tools.ran {
		if c.path == resticPath && slices.Contains(c.args, "restore") {
			t.Error("the files were restored although none was changed")
		}
	}

	b = newLiveBench(t)
	b.backUp(t, taken)
	b.breaks = func(_ record, path string, args []string) bool { return path == tarPath }
	if _, err := b.put(t); copyReason(err) != CopyFiles {
		t.Fatal(err)
	}
	b.breaks = nil
	if got := b.undo(t); got.DatabaseFrom != nil || got.FilesFrom == nil || !got.FilesFrom.Equal(taken) {
		t.Errorf("lost: %+v", got)
	}
}

// Only public_html of the backup is unpacked, and the room for it is looked for
// where it is unpacked, before anything is closed.
func TestWordPressLiveRoomForGoingBack(t *testing.T) {
	b := newLiveBench(t)
	putTree(t, b.live.PublicHTML, map[string]string{"wp-content/cache/big.html": strings.Repeat("a", 3<<20), "wp-content/uploads/2026/old.jpg": strings.Repeat("b", 1<<20)})
	b.backUp(t, time.Now())
	e := b.s.backup.(*resticEngine)
	copier := b.s.wordPressCopies.(*siteCopier)
	copier.disk = func(dir string) (uint64, error) {
		if dir == e.stage {
			return 2, nil
		}
		return 1, nil
	}
	total := uint64(1 << 30)
	e.space = func(dir string) (uint64, uint64, uint64, error) {
		if dir == e.stage {
			return freeMargin(total) + 2<<20, total, 4096, nil
		}
		return 500 << 30, 1 << 40, 4096, nil
	}
	in := b.input()
	in.FilesOnly = true
	for name, check := range map[string]func() error{
		"the check": func() error {
			_, err := b.s.checkWordPressLive(context.Background(), b.live.ID, in.check(), "test operator")
			return err
		},
		"the put": func() error {
			_, err := b.s.putWordPressLive(context.Background(), b.live.ID, in, "test operator")
			return err
		},
	} {
		if err := check(); copyReason(err) != CopyServerSpace {
			t.Errorf("%s: %v", name, err)
		}
	}
	b.wantTree(t, b.was)

	// With room for that, and not for the whole home as restic counts it, both
	// ways go.
	b.tools.stats = `{"total_size":107374182400,"total_file_count":100,"snapshots_count":1}`
	e.space = func(dir string) (uint64, uint64, uint64, error) {
		if dir == e.stage {
			return freeMargin(total) + 20<<20, total, 4096, nil
		}
		return 500 << 30, 1 << 40, 4096, nil
	}
	if _, err := b.put(t); err != nil {
		t.Fatal(err)
	}
	b.undo(t)
	b.wantTree(t, b.was)
	for _, c := range b.tools.ran {
		if at := slices.Index(c.args, "restore"); c.path == resticPath && at >= 0 && !slices.Contains(c.args, "/public_html") {
			t.Errorf("the whole home is unpacked: %v", c.args[at:])
		}
	}
}

func TestPutWordPressLiveFilesOnlyRefusesLinkedUploads(t *testing.T) {
	for name, tc := range map[string]struct {
		link, to string
		copied   bool
		refused  string
	}{
		"the folder itself":           {"wp-content/uploads", "../media", false, "public_html/wp-content/uploads"},
		"a folder in it":              {"wp-content/uploads/2025", "../../archive", false, "public_html/wp-content/uploads/2025"},
		"a file in it":                {"wp-content/uploads/2026/logo.png", "/srv/logo.png", false, "public_html/wp-content/uploads/2026/logo.png"},
		"the copy's folder":           {"wp-content/uploads", "../media", true, "public_html/wp-content/uploads"},
		"a link that stays in it":     {"wp-content/uploads/latest", "2026", false, ""},
		"a link of another folder":    {"brochure", "wp-content/uploads", false, ""},
		"one that only looks like it": {"wp-content/uploads/x", "../uploads-old/a", false, "public_html/wp-content/uploads/x"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newLiveBench(t)
			a := b.live
			if tc.copied {
				a = b.copied
			}
			at := filepath.Join(a.PublicHTML, tc.link)
			if _, err := os.Lstat(at); err == nil {
				if err = os.Rename(at, filepath.Join(a.PublicHTML, "media")); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(tc.to, at); err != nil {
				t.Fatal(err)
			}
			was := tree(t, b.live.PublicHTML)
			in := b.input()
			in.FilesOnly = true
			_, err := b.s.putWordPressLive(context.Background(), b.live.ID, in, "test operator")
			if tc.refused == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var failed *WordPressCopyError
			if !errors.As(err, &failed) || failed.Reason != CopyPlace || failed.Detail != tc.refused || failed.Live == tc.copied {
				t.Errorf("%+v %v", failed, err)
			}
			b.wantTree(t, was)
		})
	}
}

// Closing that fails leaves the website as it was, and it is not called closed.
func TestPutWordPressLiveThatCannotCloseLeavesItOpen(t *testing.T) {
	b := newLiveBench(t)
	putTree(t, b.copied.PublicHTML, map[string]string{"private/.htaccess": "Require all denied\n", "private/list.csv": "names"})
	before := tree(t, b.live.PublicHTML)
	// The new rules are refused by the web server.
	b.before = func(_ record, path string, args []string) {
		if path == resticPath && slices.Contains(args, "snapshots") {
			b.f.failure = "sites-reject"
		}
	}
	_, err := b.put(t)
	b.f.failure = ""
	if copyReason(err) != CopyClose {
		t.Fatalf("%v", err)
	}
	b.wantTree(t, before)
	if len(b.s.access[b.live.ID].Rules) != 0 || len(b.s.liveFilling) != 0 {
		t.Errorf("rules %+v, held %v", b.s.access[b.live.ID], b.s.liveFilling)
	}
	if state := b.liveState(t, false); state.State != LiveUndone || state.Closed {
		t.Errorf("state: %+v", state)
	}
}

// failOnce fails the first write of a website's wp-config.php.
type failOnce struct {
	*fakeNative
	failed bool
}

func (f *failOnce) RunFiles(ctx context.Context, r record, stdin io.Reader, stdout io.Writer) error {
	asked, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	if line, _, _ := bytes.Cut(asked, []byte("\n")); !f.failed && bytes.Contains(line, []byte(`"write"`)) && bytes.Contains(line, []byte(wordPressConfigFile)) {
		f.failed = true
		return ErrUnavailable
	}
	return f.fakeNative.RunFiles(ctx, r, bytes.NewReader(asked), stdout)
}

// The rules were in place already, and wp-config.php could not be written: the
// folder that only the copy closes is open again.
func TestPutWordPressLiveThatCannotWriteItsConfig(t *testing.T) {
	b := newLiveBench(t)
	putTree(t, b.copied.PublicHTML, map[string]string{"private/.htaccess": "Require all denied\n", "private/list.csv": "names"})
	broken := &failOnce{fakeNative: b.f}
	b.s.native = broken
	if _, err := b.put(t); err == nil || !broken.failed {
		t.Fatalf("%v", err)
	}
	b.wantTree(t, b.was)
	if rules := b.s.access[b.live.ID].Rules; len(rules) != 0 {
		t.Errorf("the copy's rules stay: %+v", rules)
	}
	b.idle(t)
}

// The state says what visitors get, also when a file was put back by hand.
func TestWordPressLiveStateReadsTheWebsite(t *testing.T) {
	b := newLiveBench(t)
	if state := b.liveState(t, false); state.State != LiveNone || state.Closed {
		t.Errorf("before: %+v", state)
	}
	b.tools.failLoad = true
	if _, err := b.put(t); err == nil {
		t.Fatal("it ended well")
	}
	if state := b.liveState(t, true); state.State != LiveFilling || !state.Closed {
		t.Errorf("stopped: %+v", state)
	}
	putTree(t, b.live.PublicHTML, map[string]string{"wp-config.php": shopConfig})
	if state := b.liveState(t, false); state.State != LiveFilling || state.Closed {
		t.Errorf("opened by hand: %+v", state)
	}
}

func TestPutWordPressLiveRefusesWhileTheFileManagerRuns(t *testing.T) {
	for _, which := range []string{"live", "copy"} {
		b := newLiveBench(t)
		b.s.wordPressLiveFileWait = 300 * time.Millisecond
		id := map[string]string{"live": b.live.ID, "copy": b.copied.ID}[which]
		b.s.fileRuns = map[string]int{id: 1}
		if _, err := b.s.checkWordPressLive(context.Background(), b.live.ID, b.input().check(), "test operator"); !errors.Is(err, ErrConflict) {
			t.Errorf("%s, check: %v", which, err)
		}
		if _, err := b.put(t); !errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v", which, err)
		}
		b.wantTree(t, b.was)
		b.idle(t)
		// A short one is waited for.
		go func() {
			time.Sleep(100 * time.Millisecond)
			b.s.mu.Lock()
			b.s.fileRuns = nil
			b.s.mu.Unlock()
		}()
		if _, err := b.put(t); err != nil {
			t.Errorf("%s, after it ended: %v", which, err)
		}
	}
}

// Going back empties the object cache while the website is still closed, after
// its own database is back.
func TestUndoWordPressLiveEmptiesTheObjectCache(t *testing.T) {
	b := newLiveBench(t)
	b.breaks = func(_ record, path string, args []string) bool {
		return path == "wp" && slices.Contains(args, "search-replace")
	}
	if _, err := b.put(t); copyReason(err) != CopyAddresses {
		t.Fatal(err)
	}
	b.breaks = nil
	flushed := 0
	b.before = func(r record, path string, args []string) {
		if path != "wp" || !strings.Contains(strings.Join(args, " "), "wp_cache_flush()") {
			return
		}
		flushed++
		if r.Account.ID != b.live.ID || !b.closed(t) || len(b.loads()) != 2 {
			t.Errorf("as %s, closed %v, after %d loads", r.Account.Username, b.closed(t), len(b.loads()))
		}
	}
	b.undo(t)
	if flushed != 1 {
		t.Errorf("emptied %d times", flushed)
	}
	b.wantTree(t, b.was)
	// A WordPress that does not start does not keep the website closed.
	b = newLiveBench(t)
	if _, err := b.put(t); err != nil {
		t.Fatal(err)
	}
	b.breaks = func(_ record, path string, args []string) bool { return path == "wp" }
	b.undo(t)
	b.wantTree(t, b.was)
}

// The .htaccess watcher keeps its hands off a website that is being filled.
func TestHtaccessWatcherLeavesAFillingWebsiteAlone(t *testing.T) {
	b := newLiveBench(t)
	putTree(t, b.copied.PublicHTML, map[string]string{"private/.htaccess": "Require all denied\n", "private/list.csv": "names"})
	looked := 0
	b.before = func(r record, path string, args []string) {
		if path != tarPath || !slices.Contains(args, "--create") || looked > 0 {
			return
		}
		looked++
		if err := b.s.reloadForHtaccess(context.Background()); err != nil {
			t.Error(err)
		}
		b.s.mu.Lock()
		defer b.s.mu.Unlock()
		if len(b.s.access[b.live.ID].Rules) != 1 {
			t.Errorf("the watcher opened a folder of the copy: %+v", b.s.access[b.live.ID])
		}
	}
	if _, err := b.put(t); err != nil || looked != 1 {
		t.Fatalf("looked %d times: %v", looked, err)
	}
	targets, err := b.s.accessTargets()
	if err != nil || !slices.ContainsFunc(targets, func(r record) bool { return r.Account.ID == b.live.ID }) {
		t.Errorf("it is left alone afterwards: %v", err)
	}
}

// A restore somebody asks for is a way back as well. With the files alone the
// website is open, so the .htaccess watcher has it again, and the kept database
// stays until that is back too.
func TestRestoreEndsAStoppedWordPressLive(t *testing.T) {
	b := newLiveBench(t)
	b.breaks = func(_ record, path string, args []string) bool { return path == tarPath }
	if _, err := b.put(t); copyReason(err) != CopyFiles {
		t.Fatal(err)
	}
	b.breaks = nil
	for i, in := range []RestoreInput{{Files: true}, {Databases: []string{"fixtureacct_wp"}}} {
		in.ExpectedRevision, in.Snapshot, in.Reason = b.live.Revision, liveBackup, "By hand"
		if _, err := b.s.restoreAccount(context.Background(), b.live.ID, in, "test operator"); err != nil {
			t.Fatal(err)
		}
		if want := i == 0; b.wayBack() != want || b.s.liveFilling[b.live.ID] {
			t.Errorf("restore %d: kept %v, held %v", i, b.wayBack(), b.s.liveFilling)
		}
		if state := b.liveState(t, false); i == 0 && (state.State != LiveFilling || state.Closed || state.Files || !state.Database) {
			t.Errorf("with its files alone: %+v", state)
		}
	}
	if state := b.liveState(t, false); state.State != LiveUndone || state.Undone == nil || state.Undone.ByRestore != restoredBoth {
		t.Errorf("state: %+v", state)
	}
}

func TestWordPressLiveStateOverTheSocket(t *testing.T) {
	b := newLiveBench(t)
	socket := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler(b.s)}
	go server.Serve(l)
	t.Cleanup(func() { server.Close() })
	c := testSocketClient(socket).(WordPressLiveService)
	ctx := context.Background()
	in := WordPressLiveStateInput{Backup: liveBackup}
	if got, err := c.WordPressLiveState(ctx, b.live.ID, in, "panel"); err != nil || got.State != LiveNone {
		t.Errorf("before: %+v %v", got, err)
	}
	if _, err := c.PutWordPressLive(ctx, b.live.ID, b.input(), "test operator"); err != nil {
		t.Fatal(err)
	}
	in.Keep = true
	if got, err := c.WordPressLiveState(ctx, b.live.ID, in, "panel"); err != nil || got.State != LiveKept || got.Result == nil || len(got.Result.Replaced) != 2 {
		t.Errorf("kept: %+v %v", got, err)
	}
	if _, err := c.WordPressLiveState(ctx, b.live.ID, WordPressLiveStateInput{Backup: "latest"}, "panel"); !errors.Is(err, ErrInvalid) {
		t.Errorf("no backup: %v", err)
	}
}
