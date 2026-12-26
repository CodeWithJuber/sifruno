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
