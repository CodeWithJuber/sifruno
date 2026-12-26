package hostaccounts

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sifruno/internal/mailcopy"
)

func testCopyFolder(t *testing.T) (mailMoveDir, *mailCopyFolder) {
	t.Helper()
	d := mailMoveDir{state: t.TempDir(), owner: os.Geteuid()}
	id := strings.Repeat("a", 32)
	if err := d.SaveKey(id, "info", copyKey{ID: "k", Secret: "s"}); err != nil {
		t.Fatal(err)
	}
	f, err := d.FindCopy(id, "info")
	if err != nil || f == nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.dir.Close() })
	return d, f
}

func entry(n byte) mailcopy.Entry { return mailcopy.Entry(bytes.Repeat([]byte{n}, 32)) }

func copiedRecord(n ...byte) (b []byte) {
	for _, n := range n {
		e := entry(n)
		b = append(append(b, 'c'), e[:]...)
	}
	return b
}

// The kept list is cut anywhere while a batch is added to it. What counts is
// the whole batch or none of it, and the intent stays until it is whole.
func TestMailCopySettlesAnyCut(t *testing.T) {
	now := time.Now().UTC()
	batch := mailcopy.Intent{Folder: "INBOX", Messages: []mailcopy.Message{{Entry: entry(3), Size: 5}, {Entry: entry(4), Size: 6}, {Entry: entry(5), Size: 7}}}
	before, all := copiedRecord(1, 2), copiedRecord(1, 2, 3, 4, 5)
	for size := 0; size <= len(all); size++ {
		_, f := testCopyFolder(t)
		if err := errors.Join(f.save(copyBooks, mailCopyBooks{MailID: "x1", Copy: MailCopy{State: CopyRunning, Found: 9, Copied: 2, StartedAt: now, ChangedAt: now}, KeptBytes: int64(len(before))}),
			f.announce(batch, int64(len(before))), os.WriteFile(filepath.Join(f.path, copyKept), all[:size], 0o600)); err != nil {
			t.Fatal(err)
		}
		want, copied, answered := int64(min(size, len(before))/keptRecord*keptRecord), 2, size == len(all)
		if answered {
			want, copied = int64(len(all)), 5
		}
		b, ok, err := f.books()
		if err != nil || !ok || b.Copy.Copied != copied {
			t.Fatalf("%d bytes: %+v %v %v", size, b.Copy, ok, err)
		}
		got, pending, err := f.settle()
		left, _ := os.ReadFile(filepath.Join(f.path, copyKept))
		if err != nil || got != want || (pending == nil) != answered || !bytes.Equal(left, all[:want]) {
			t.Errorf("%d bytes: %d kept, pending %v, %v", size, got, pending, err)
		}
		if there, _ := f.has(copyIntent); there == answered {
			t.Errorf("%d bytes: the intent is there: %v", size, there)
		}
	}
	// Without an intent, as after moved messages, each whole record counts.
	_, f := testCopyFolder(t)
	if err := os.WriteFile(filepath.Join(f.path, copyKept), all[:4*keptRecord+7], 0o600); err != nil {
		t.Fatal(err)
	}
	if size, pending, err := f.settle(); size != 4*int64(keptRecord) || pending != nil || err != nil {
		t.Error(size, pending, err)
	}
	// A batch that is none of the intent's is not believed.
	if err := errors.Join(f.announce(batch, 0), os.WriteFile(filepath.Join(f.path, copyKept), copiedRecord(7, 8, 9), 0o600)); err != nil {
		t.Fatal(err)
	}
	if size, pending, err := f.settle(); size != 0 || pending == nil || err != nil {
		t.Error(size, pending, err)
	}
}

// Books that cannot be read are none, a broken intent is an error, and a
// folder that was removed is not made again by a copy that still runs.
func TestMailCopyFolderIsReadWithCare(t *testing.T) {
	d, f := testCopyFolder(t)
	for _, raw := range []string{"", "{", `{"mail_id":"x1"}`, `{"mail_id":"../x","copy":{"state":"done"}}`, strings.Repeat(" ", maxCopyFile+1)} {
		if err := os.WriteFile(filepath.Join(f.path, copyBooks), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := f.books(); ok || err != nil {
			t.Errorf("%.40q: %v %v", raw, ok, err)
		}
	}
	if err := os.WriteFile(filepath.Join(f.path, copyIntent), []byte(`{"kept_bytes":0,"intent":{"folder":"INBOX","messages":[]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.settle(); err == nil {
		t.Error("an intent without a message is taken")
	}
	other := filepath.Join(t.TempDir(), "other")
	if err := errors.Join(os.WriteFile(other, []byte("{}"), 0o600), os.Remove(filepath.Join(f.path, copyIntent)), os.Symlink(other, filepath.Join(f.path, copyIntent))); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.intent(); err == nil {
		t.Error("a link is followed")
	}
	if all, err := d.Copies(); err != nil || len(all) != 1 || all[0][1] != "info" {
		t.Error(all, err)
	}
	if err := d.Forget(strings.Repeat("a", 32), "info"); err != nil {
		t.Fatal(err)
	}
	if gone, err := d.FindCopy(strings.Repeat("a", 32), "info"); gone != nil || err != nil {
		t.Error(gone, err)
	}
	_, _, settled := f.settle()
	_, kept := f.keep(0, copiedRecord(1))
	_, files := f.emptyFiles()
	for _, err := range []error{f.save(copyBooks, 1), settled, kept, f.openStage(), files} {
		if err == nil {
			t.Error("a removed folder is written to")
		}
	}
	if _, err := os.Stat(f.path); !errors.Is(err, os.ErrNotExist) {
		t.Error("the folder is back: ", err)
	}
}

// The program is another user: it can read what is in the stage, and enter
// nothing else. A link that a round left is removed, not followed.
func TestMailCopyStage(t *testing.T) {
	_, f := testCopyFolder(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "stays"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.settle(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := f.openStage(); err != nil {
			t.Fatal(err)
		}
		files, err := f.emptyFiles()
		if err != nil {
			t.Fatal(err)
		}
		list, err := f.staged(mailcopy.ListFile)
		if err != nil {
			t.Fatal(err)
		}
		list.Close()
		for path, mode := range map[string]os.FileMode{f.path: 0o700, f.stage(): 0o755, files: 0o755, f.stage() + "/list": 0o644, f.stage() + "/kept": 0o644} {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
				t.Errorf("%s: %v %v", path, info, err)
			}
		}
		if err := os.Symlink(outside, filepath.Join(files, "cur")); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "stays")); err != nil {
		t.Error("the stage's link was followed: ", err)
	}
}
