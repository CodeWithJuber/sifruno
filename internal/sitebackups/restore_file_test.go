package sitebackups

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
)

// filesBroker is fakeBroker with the account service's one-file restore.
type filesBroker struct {
	*fakeBroker
	fileIn  []hostaccounts.RestoreFileInput
	fileErr error
	kind    string
}

func (b *filesBroker) ListBackupFiles(_ context.Context, _ string, in hostaccounts.BackupFilesInput) (hostaccounts.BackupFiles, error) {
	return hostaccounts.BackupFiles{Path: in.Path}, nil
}
func (b *filesBroker) RestoreBackupFile(_ context.Context, id string, in hostaccounts.RestoreFileInput, actor string) (hostaccounts.RestoreFileResult, error) {
	b.record("restore file " + id[:1] + " " + actor)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.fileIn = append(b.fileIn, in)
	if b.fileErr != nil {
		return hostaccounts.RestoreFileResult{}, b.fileErr
	}
	return hostaccounts.RestoreFileResult{Snapshot: in.Snapshot, Path: in.Path, CopyAs: in.CopyAs, Type: b.kind}, nil
}

// In its old place a file replaces what is there, so the website is backed
// up first, whoever asks; a copy replaces nothing and needs no backup.
func TestRestoreFile(t *testing.T) {
	b := &filesBroker{fakeBroker: &fakeBroker{configured: true}, kind: "file"}
	m, _ := testManager(t, b.fakeBroker)
	m.broker = b
	a := site("a", "alpha", true)
	snap := strings.Repeat("d", 64)
	const who = "customer:bakery"

	started, err := m.RestoreFile(a, snap, "public_html/index.php", "", who)
	if err != nil || started.Kind != "restore" {
		t.Fatalf("started %+v: %v", started, err)
	}
	m.Wait()
	if want := []string{"backup a [alpha_wp] " + who, "restore file a " + who}; !slices.Equal(b.calls, want) {
		t.Fatalf("calls %q, want %q", b.calls, want)
	}
	if in := b.fileIn[0]; in.ExpectedRevision != a.Revision || in.Snapshot != snap || in.Path != "public_html/index.php" || in.CopyAs != "" || in.Reason == "" {
		t.Fatalf("asked for %+v", in)
	}
	r := m.Site(a.ID).LastRestore
	if r == nil || r.Status != "succeeded" || r.What != "item" || r.Path != "public_html/index.php" || r.Before != strings.Repeat("e", 64) || !strings.HasPrefix(r.Message, "The file index.php was put back as it was in the backup.") || !strings.Contains(r.Message, "kept as a backup") {
		t.Fatalf("result %+v", r)
	}

	b.calls, b.kind = nil, "folder"
	if _, err := m.RestoreFile(a, snap, "public_html/wp-content", "wp-content-old", who); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	r = m.Site(a.ID).LastRestore
	if !slices.Equal(b.calls, []string{"restore file a " + who}) || r.Before != "" || r.CopyAs != "wp-content-old" || r.Message != "The folder wp-content was restored from the backup as a copy named wp-content-old, beside where it was. Nothing was replaced." {
		t.Fatalf("a copy: %q %+v", b.calls, r)
	}

	// The broker's own sentence reaches the website's tab as it is.
	b.fileErr = &hostaccounts.BackupError{Step: "place", Detail: "The website has no disk space left, so nothing was restored."}
	if _, err := m.RestoreFile(a, snap, "public_html/wp-content", "", who); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	r = m.Site(a.ID).LastRestore
	if words := WebsiteResult(r); r.Status != "failed" || r.Step != "place" || r.BeforeFailed || words.Message != "The website has no disk space left, so nothing was restored." || words.Detail != "" {
		t.Fatalf("a refused place: %+v", r)
	}

	// A copy into the website that stops part way: what is left there, that
	// the disk may be full, and where the file is as it was. The website's
	// customer and the admin's record both say so.
	const full, hidden = "cp: error writing: No space left on device", ".sifruno-5555.tmp"
	for name, c := range map[string]struct {
		copyAs, detail, want string
		lacks                string
	}{
		"in its old place": {"", full, "Putting index.php back stopped part way, so what the website has there now may be incomplete. The website may be out of disk space. The backup made just before this restore has it as it was.", "copy"},
		"as a copy":        {"index-old.php", full, "Restoring index.php as a copy stopped part way, so there is no copy, and the website is as it was. The website may be out of disk space.", "just before"},
		"a copy that could not be removed": {"index-old.php", full + " " + hostaccounts.CopyLeft + hidden + " in the same folder. Delete it under Files.",
			"Restoring index.php as a copy stopped part way. The website may be out of disk space. The part that was copied could not be removed: it is in the same folder as " + hidden + ". Delete it under Files.", "is as it was"},
		"no right to write": {"", "cp: cannot remove 'index.php': Permission denied", "Putting index.php back stopped part way, so what the website has there now may be incomplete. The access rights of a file or folder there do not let the website change it. The backup made just before this restore has it as it was.", "disk space"},
	} {
		b.fileErr = &hostaccounts.BackupError{Step: "copy", Detail: c.detail}
		if _, err := m.RestoreFile(a, snap, "public_html/index.php", c.copyAs, who); err != nil {
			t.Fatal(err)
		}
		m.Wait()
		r = m.Site(a.ID).LastRestore
		words := WebsiteResult(r)
		if r.Status != "failed" || r.Step != "copy" || words.Message != c.want || strings.Contains(words.Message, c.lacks) || !strings.Contains(words.Detail, "cp: ") {
			t.Fatalf("%s: %q, details %q", name, words.Message, words.Detail)
		}
		if !strings.HasPrefix(r.Message, c.want) {
			t.Fatalf("%s: the admin's record says %q", name, r.Message)
		}
	}
	// One that worked but for a few access rights is not one that stopped.
	b.fileErr = &hostaccounts.BackupError{Step: "copy", Detail: "The files were restored, but some kept a group read bit the backup did not have."}
	if _, err := m.RestoreFile(a, snap, "public_html/index.php", "", who); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if words := WebsiteResult(m.Site(a.ID).LastRestore); !strings.HasPrefix(words.Message, "The files were restored, but their access rights") {
		t.Fatalf("access rights: %q", words.Message)
	}

	// No backup of the website as it is now: the file is not touched.
	b.calls, b.fileErr, b.backupErr = nil, nil, &hostaccounts.BackupError{Step: "connect", Detail: "Connection refused"}
	if _, err := m.RestoreFile(a, snap, "public_html/index.php", "", "admin:owner"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if r = m.Site(a.ID).LastRestore; len(b.calls) != 1 || !r.BeforeFailed || r.What != "item" {
		t.Fatalf("after a failed backup: %q %+v", b.calls, r)
	}
}

// An account service from before this has neither call.
func TestRestoreFileNeedsTheAccountServicesCalls(t *testing.T) {
	m, _ := testManager(t, &fakeBroker{configured: true})
	a := site("a", "alpha", true)
	if _, err := m.RestoreFile(a, strings.Repeat("d", 64), "x", "", "admin:owner"); !errors.Is(err, hostaccounts.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := m.BackupFiles(context.Background(), a.ID, hostaccounts.BackupFilesInput{}); !errors.Is(err, hostaccounts.ErrUnavailable) {
		t.Fatal(err)
	}
	if m.Site(a.ID).Running != nil {
		t.Fatal("a job was left running")
	}
}
