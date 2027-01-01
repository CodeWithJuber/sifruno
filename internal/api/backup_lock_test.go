package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

const backupLockFile = "testdata/backup-storage-lock.json"

// Storage this server can only add to: the choice reaches the account
// service, and the page says what its check found. The answers are written
// to testdata/backup-storage-lock.json, which the panel's own test
// (web/src/lib/site-backups-api.test.mjs) parses. After changing an answer,
// run go test ./internal/api -run TestBackupStorageLockAnswers -update
func TestBackupStorageLockAnswers(t *testing.T) {
	f, b, _, site := backupsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	const storage, check = "/api/v1/websites/backup-storage", "/api/v1/websites/backup-storage/lock-check"
	at := time.Date(2026, 12, 30, 2, 31, 0, 0, time.UTC)
	before := at.Add(-26 * time.Hour)
	oldest := at.Add(-75 * 24 * time.Hour)
	answers := map[string]json.RawMessage{}
	keep := func(name, method, path string, body any) BackupStorage {
		t.Helper()
		w := websiteRequest(f.handler, method, path, body, cookie, csrf)
		var got BackupStorage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
		answers[name] = bytes.TrimSpace(w.Body.Bytes())
		return got
	}

	// Ordinary storage: no lock at all, and nothing is said about one.
	if got := keep("sftp", "POST", storage, storageBody()); got.Lock != nil || got.Target.AppendOnly || b.targets[0].AppendOnly {
		t.Fatalf("SFTP storage %+v %+v", got.Target, got.Lock)
	}
	body := storageBody()
	body["append_only"] = true
	b.lock = &hostaccounts.BackupLock{State: hostaccounts.Locked, CheckedAt: &at, LockedAt: &at, Stored: &hostaccounts.BackupStored{At: at, Bytes: 52428800, Backups: 61, Oldest: &oldest, Overdue: 7}}
	if got := keep("saved", "POST", storage, body); got.Lock == nil || got.Lock.State != "locked" || !got.Target.AppendOnly || !b.targets[1].AppendOnly || got.Lock.Stored.Overdue != 7 || !strings.Contains(got.Lock.Message, "refused") {
		t.Fatalf("add-only storage %+v %+v", got.Target, got.Lock)
	}
	keep("locked", "GET", storage, nil)
	b.lock = &hostaccounts.BackupLock{State: hostaccounts.NotLocked, Why: "sftp", Detail: "the storage server gave this server's key SFTP", CheckedAt: &at, LockedAt: &before, NotLockedAt: &at}
	if got := keep("not_locked", "POST", check, map[string]any{}); got.Lock.State != "not_locked" || !strings.Contains(got.Lock.Message, "opens SFTP") || got.Lock.Technical == "" {
		t.Fatalf("not locked %+v", got.Lock)
	}
	b.lock = &hostaccounts.BackupLock{State: hostaccounts.LockUnknown, Why: "connect", Detail: "ssh: connect to host backup.example.test port 22: Connection refused", CheckedAt: &at, LockedAt: &before}
	if got := keep("unknown", "POST", check, map[string]any{}); got.Lock.State != "unknown" || !strings.Contains(got.Lock.Message, "could not be reached") {
		t.Fatalf("not known %+v", got.Lock)
	}
	// Found not locked before, and the last check did not get through.
	b.lock = &hostaccounts.BackupLock{State: hostaccounts.LockUnknown, Why: "timeout", CheckedAt: &at, NotLockedAt: &before}
	if got := keep("unknown_after_not_locked", "POST", check, map[string]any{}); got.Lock.NotLockedAt == nil || got.Lock.LockedAt != nil {
		t.Fatalf("not known after not locked %+v", got.Lock)
	}
	b.lock = &hostaccounts.BackupLock{State: hostaccounts.NotLocked, Why: "home", Detail: "the storage has the login file /srv/restic/.profile", CheckedAt: &at, NotLockedAt: &at}
	if got := keep("home", "POST", check, map[string]any{}); got.Lock.State != "not_locked" || !strings.Contains(got.Lock.Message, "a folder that holds only the backups") {
		t.Fatalf("a home %+v", got.Lock)
	}
	b.lock = &hostaccounts.BackupLock{State: hostaccounts.LockUnknown, Why: "never"}
	if got := keep("never", "GET", storage, nil); got.Lock.CheckedAt != nil || got.Lock.LockedAt != nil || got.Lock.Stored != nil {
		t.Fatalf("never checked %+v", got.Lock)
	}
	// A website's own page, which its customer reads, says only that the
	// storage server does the cleaning up.
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID+"/backups", nil, cookie, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"storage_cleans_up":true`) || strings.Contains(w.Body.String(), "backup.example.test") {
		t.Fatalf("a website on add-only storage: %d %s", w.Code, w.Body)
	}
	if b.checks != 4 {
		t.Fatalf("checks asked for: %d", b.checks)
	}

	raw, err := json.MarshalIndent(answers, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	// What differs from run to run and from machine to machine.
	raw = regexp.MustCompile(`("created_at": )"[^"]+"`).ReplaceAll(raw, []byte(`$1"2026-12-01T09:00:00Z"`))
	raw = regexp.MustCompile(`("timezone": )"[^"]+"`).ReplaceAll(raw, []byte(`$1"UTC"`))
	raw = append(raw, '\n')
	if *updateCustomerRoutes {
		if err := os.WriteFile(backupLockFile, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if got, err := os.ReadFile(backupLockFile); err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("%s is not what the panel answers (%v). Run go test ./internal/api -run TestBackupStorageLockAnswers -update and commit the file", backupLockFile, err)
	}
}

func TestBackupStorageLockRefusals(t *testing.T) {
	f, b, _, _ := backupsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	const storage, check = "/api/v1/websites/backup-storage", "/api/v1/websites/backup-storage/lock-check"
	body := storageBody()
	body["append_only"] = "yes"
	if w := websiteRequest(f.handler, "POST", storage, body, cookie, csrf); w.Code != 422 || len(b.targets) != 0 {
		t.Fatalf("append_only as text: %d %s", w.Code, w.Body)
	}
	body["append_only"] = true
	b.targetErr = &hostaccounts.BackupError{Step: "not_locked", Detail: "deleted: the storage server answered 200 OK"}
	w := websiteRequest(f.handler, "POST", storage, body, cookie, csrf)
	detail, technical := problemTexts(t, w)
	if w.Code != 422 || !strings.HasPrefix(detail, "This storage was not saved, because it is not locked. The storage server let this server delete a file") || !strings.Contains(strings.Join(technical, "\n"), "200 OK") {
		t.Fatalf("storage that is not locked: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", check, map[string]any{}, cookie, ""); w.Code != 403 || b.checks != 0 {
		t.Fatalf("a check without CSRF: %d", w.Code)
	}
	if w := websiteRequest(f.handler, "POST", check, map[string]any{"host": "other.example.com"}, cookie, csrf); w.Code != 422 || b.checks != 0 {
		t.Fatalf("a check with a field: %d %s", w.Code, w.Body)
	}
	for _, c := range []struct {
		err  error
		code int
		say  string
	}{
		{hostaccounts.ErrConflict, 409, lockCheckBusy},
		{&hostaccounts.BackupError{Step: "plain"}, 422, "ordinary SFTP one"},
		{&hostaccounts.BackupError{Step: "target"}, 422, "not set up"},
		{errors.New("dial unix: no such file"), 503, ""},
		{hostaccounts.ErrNotFound, 503, "It may be older than the panel"}, // a Panel helper older than the panel
	} {
		b.lockErr = c.err
		w := websiteRequest(f.handler, "POST", check, map[string]any{}, cookie, csrf)
		if detail, _ := problemTexts(t, w); w.Code != c.code || !strings.Contains(detail, c.say) || strings.Contains(detail, "backed up") {
			t.Errorf("%v: %d %q", c.err, w.Code, detail)
		}
	}
}

// Opening old backups sends the same choice.
func TestOldBackupsOpenOnAddOnlyStorage(t *testing.T) {
	f, b, _, _ := backupsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	body := storageBody()
	body["password"], body["replace"], body["append_only"] = "repository-password-saved-long-ago", false, true
	w := websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage/open", body, cookie, csrf)
	if w.Code != 200 || len(b.opened) != 1 || !b.opened[0].AppendOnly {
		t.Fatalf("open: %d %s %+v", w.Code, w.Body, b.opened)
	}
}
