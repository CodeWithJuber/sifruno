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

func half(change func(*hostaccounts.WordPressLiveState)) *hostaccounts.WordPressLiveState {
	s := &hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, Closed: true, Replaced: true, Files: true, Database: true}
	if change != nil {
		change(s)
	}
	return s
}

// A website that has been open is not put back by itself, also when it is closed
// again, and every try without a person says so to the account broker.
func TestOnlyAPersonPutsAnOpenedWebsiteBack(t *testing.T) {
	b, m, live, _ := leftClosed(t)
	due := m.now().Add(16 * time.Minute)
	b.tells = half(func(s *hostaccounts.WordPressLiveState) { s.SeenOpen = true })
	m.LiveDue(context.Background(), due)
	m.Wait()
	r := m.Live(live.ID).Last
	if len(b.undoIn) != 0 || r.Website != LiveClosed || !r.PutBack || !r.OnlyByHand || strings.Contains(r.Next, "tries again by itself") || !strings.Contains(r.Next, "what came to it while it was open is then lost") {
		t.Fatalf("%d tries, %+v", len(b.undoIn), r)
	}
	b.tells = nil
	m.LiveDue(context.Background(), due)
	m.Wait()
	if len(b.undoIn) != 1 || b.undoIn[0].Seen != hostaccounts.UndoUnseen {
		t.Fatalf("by itself: %+v", b.undoIn)
	}
	b, m, live, _ = leftClosed(t)
	if _, err := m.PutBackAgain(context.Background(), live.ID, LiveClosed, "admin"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if len(b.undoIn) != 1 || b.undoIn[0].Seen != hostaccounts.UndoSawOpen {
		t.Errorf("asked: %+v", b.undoIn)
	}
	// It opened while the job put it back: that ends the job at once.
	opened := &hostaccounts.BackupError{Step: "open", Detail: "The website was opened while it was being put back."}
	b = &liveBroker{fakeBroker: &fakeBroker{configured: true}, putErr: &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyFiles}, undoErrs: slices.Repeat([]error{opened}, 9), open: true}
	home, _ := homes(200)
	m, live, from := liveManager(t, b, home)
	if r := started(t, m, live, from); len(b.undoIn) != 1 || b.undoIn[0].Seen != hostaccounts.UndoUnseen || r.Website != LivePut || !r.PutBack {
		t.Errorf("%d tries, %+v", len(b.undoIn), r)
	}
}

func TestASuspendedWebsiteIsNotPutBackByItself(t *testing.T) {
	b, m, live, _ := leftClosed(t)
	due := m.now().Add(16 * time.Minute)
	at := slices.IndexFunc(b.accounts, func(a hostaccounts.Account) bool { return a.ID == live.ID })
	b.accounts[at].State = "suspended"
	m.LiveDue(context.Background(), due)
	m.Wait()
	if len(b.undoIn) != 0 || m.st.Sites[live.ID].Live.Tries != 0 {
		t.Errorf("%d tries", len(b.undoIn))
	}
	b.accounts[at].State = "active"
	m.LiveDue(context.Background(), due)
	m.Wait()
	if len(b.undoIn) != 1 {
		t.Errorf("once it is resumed: %d tries", len(b.undoIn))
	}
}

// A press, and a website that closes again, have a week of tries of their own.
func TestALatePressHasItsOwnWeek(t *testing.T) {
	for _, how := range []string{"a press", "closed again"} {
		b, m, live, _ := leftClosed(t)
		now := time.Now().Add(10 * 24 * time.Hour)
		m.now = func() time.Time { return now }
		m.st.Sites[live.ID].Live.Tries = 9
		b.tells = half(func(s *hostaccounts.WordPressLiveState) { s.Closed, s.SeenOpen = false, true })
		m.LiveDue(context.Background(), now)
		m.Wait()
		if how == "a press" {
			b.undoErrs = slices.Repeat([]error{&hostaccounts.BackupError{Step: "space", Detail: "disk full"}}, liveUndoSame)
			if _, err := m.PutBackAgain(context.Background(), live.ID, LivePut, "admin"); err != nil {
				t.Fatal(err)
			}
			b.mu.Lock()
			b.tells = half(nil)
			b.mu.Unlock()
			m.Wait()
		} else {
			b.tells = half(nil)
			m.LiveDue(context.Background(), now)
			m.Wait()
		}
		if r := m.Live(live.ID).Last; r.Website != LiveClosed || !strings.Contains(r.Next, "tries again by itself for a week") {
			t.Fatalf("%s: %+v", how, r)
		}
		b.undoIn, b.undoErrs = nil, []error{storageAway, storageAway}
		now = now.Add(16 * time.Minute)
		m.LiveDue(context.Background(), now)
		m.Wait()
		now = now.Add(31 * time.Minute)
		m.LiveDue(context.Background(), now)
		m.Wait()
		if len(b.undoIn) != 2 {
			t.Errorf("%s: %d tries", how, len(b.undoIn))
		}
	}
}

// What cannot be put back has no button, and says what helps instead.
func TestAWayBackThatIsGone(t *testing.T) {
	gone := &hostaccounts.BackupError{Step: "gone", Detail: "The backup with the website's own files is not in the backup storage any more, so nothing was changed."}
	kept := &hostaccounts.BackupError{Step: "kept", Detail: "The website's own database, kept on the server when it was closed, is not there any more."}
	for name, tc := range map[string]struct {
		err    error
		closed bool
		next   string
	}{
		"closed":            {gone, true, "Restore Files from another backup on the Backups page of alpha.example. Then press Put the website back here"},
		"open":              {gone, false, "Or press Keep it as it is."},
		"what was kept too": {kept, true, "Restore backup " + shortSnapshot(snapE) + " with Files and database"},
	} {
		b, m, live, from := leftClosed(t)
		b.tells = half(func(s *hostaccounts.WordPressLiveState) { s.Closed, s.SeenOpen = tc.closed, !tc.closed })
		seen := LiveClosed
		if !tc.closed {
			seen = LivePut
		}
		b.undoErrs = slices.Repeat([]error{tc.err}, 9)
		if _, err := m.PutBackAgain(context.Background(), live.ID, seen, "admin"); err != nil {
			t.Fatal(name, err)
		}
		m.Wait()
		r := m.Live(live.ID).Last
		if len(b.undoIn) != 1 || r.PutBack || !r.NoWayBack || r.PutBackWhat != "" || r.Website != seen || !strings.Contains(r.Next, tc.next) || !strings.Contains(r.Message, "not there any more") && !strings.Contains(r.Message, "not in the backup storage any more") {
			t.Errorf("%s: %d tries, %+v", name, len(b.undoIn), r)
		}
		// It is looked after still, and nothing else goes live on it.
		m.LiveDue(context.Background(), m.now())
		if got := m.Live(live.ID).Last; *got != *r {
			t.Errorf("%s: then %+v", name, got)
		}
		if _, err := m.PutLive(live, from, "admin"); !errors.Is(err, ErrStillClosed) {
			t.Errorf("%s: another copy: %v", name, err)
		}
		// Its files came from another backup: the database is on the server.
		if tc.err == error(gone) {
			b.tells = half(func(s *hostaccounts.WordPressLiveState) { s.Closed, s.SeenOpen, s.Files = false, true, false })
			m.LiveDue(context.Background(), m.now())
			if got := m.Live(live.ID).Last; !got.PutBack || got.NoWayBack || got.PutBackWhat != "database" {
				t.Errorf("%s: with its files: %+v", name, got)
			}
		}
	}
}

// A copy that stays live is not told to go back to a backup that is gone.
func TestALiveCopyWhoseBackupIsGone(t *testing.T) {
	for _, state := range []string{hostaccounts.LiveDone, hostaccounts.LiveKept} {
		r := LiveResult{What: "both", CopyDomain: "b.example", Snapshot: snapE}
		r.tell("a.example", liveCause{why: "x"}, stepGone, hostaccounts.WordPressLiveState{State: state, Replaced: true, Files: true, Database: true, Result: &hostaccounts.WordPressLiveResult{}}, false)
		if r.PutBack || strings.Contains(r.Next, shortSnapshot(snapE)) || strings.Contains(r.Next, "press Put the website back") || !strings.Contains(r.Next, "restore another backup with Files and database") {
			t.Errorf("%s: %+v", state, r)
		}
	}
}

// The words and the button name what is left, and a wp-config.php that is in the
// way.
func TestWhatIsLeftToPutBack(t *testing.T) {
	for what, change := range map[string]func(*hostaccounts.WordPressLiveState){
		"both":     nil,
		"files":    func(s *hostaccounts.WordPressLiveState) { s.Database = false },
		"database": func(s *hostaccounts.WordPressLiveState) { s.Files = false },
		"none":     func(s *hostaccounts.WordPressLiveState) { s.Files, s.Database, s.Replaced = false, false, false },
	} {
		for _, closed := range []bool{true, false} {
			b, m, live, _ := leftClosed(t)
			b.tells = half(change)
			b.tells.Closed = closed
			m.LiveDue(context.Background(), m.now())
			r := m.Live(live.ID).Last
			if r.PutBackWhat != what || !r.PutBack || strings.Contains(r.Message, "database") != b.tells.Database || b.tells.Database && !closed && !strings.Contains(r.Message, "its database is still the one beta.example had") {
				t.Errorf("%s, closed %v: %+v", what, closed, r)
			}
		}
	}
	b, m, live, _ := leftClosed(t)
	b.tells = half(func(s *hostaccounts.WordPressLiveState) { s.Closed, s.SeenOpen = false, true })
	b.undoErrs = []error{&hostaccounts.BackupError{Step: "config", Detail: "The website's public_html/wp-config.php is no plain text file."}}
	if _, err := m.PutBackAgain(context.Background(), live.ID, LivePut, "admin"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if r := m.Live(live.ID).Last; len(b.undoIn) != 1 || !r.PutBack || !strings.Contains(r.Message, "public_html/wp-config.php is no plain text file") || !strings.HasPrefix(r.Next, "Save public_html/wp-config.php") {
		t.Errorf("%d tries, %+v", len(b.undoIn), r)
	}
}

// What a restore brought back is told beside what was put back.
func TestBackWordsNameTheRestoredPart(t *testing.T) {
	at := time.Date(2026, 12, 30, 8, 15, 0, 0, time.UTC)
	for by, says := range map[string]string{"database": "Its database is that of the backup that was restored before", "files": "Its files are those of the backup that was restored before"} {
		got := backWords("a.example", "both", hostaccounts.WordPressLiveUndoResult{Restored: true, ByRestore: by, FilesFrom: &at})
		if !strings.Contains(got, says) || strings.Contains(got, "nothing of it is lost") {
			t.Errorf("%s: %s", by, got)
		}
	}
}

// An open website can be said to stay as it is, and another copy can go live then.
func TestKeepAsItIs(t *testing.T) {
	b, m, live, from := leftClosed(t)
	ctx := context.Background()
	if err := m.KeepAsItIs(ctx, live.ID); !errors.Is(err, ErrLiveChanged) {
		t.Errorf("a closed one: %v", err)
	}
	if err := m.KeepAsItIs(ctx, strings.Repeat("f", 32)); !errors.Is(err, ErrNothingToPutBack) {
		t.Errorf("another: %v", err)
	}
	b.open = true
	if err := m.KeepAsItIs(ctx, live.ID); err != nil {
		t.Fatal(err)
	}
	if r := m.Live(live.ID).Last; r.Website != LivePut || r.left() || !strings.Contains(r.Message, "stays as it is now") || m.st.Sites[live.ID].Live != nil {
		t.Errorf("%+v", r)
	}
	if _, err := m.PutLive(live, from, "admin"); err != nil {
		t.Errorf("another copy: %v", err)
	}
	m.Wait()
}
