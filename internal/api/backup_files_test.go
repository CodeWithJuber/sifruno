package api

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
)

func (b *backupBroker) ListBackupFiles(_ context.Context, _ string, in hostaccounts.BackupFilesInput) (hostaccounts.BackupFiles, error) {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.fileLists = append(b.fileLists, in)
	if b.filesErr != nil {
		return hostaccounts.BackupFiles{}, b.filesErr
	}
	return hostaccounts.BackupFiles{Path: in.Path, Entries: []hostaccounts.BackupFile{{Name: "index.php", Type: "file", Size: 12}}}, nil
}
func (b *backupBroker) RestoreBackupFile(_ context.Context, _ string, in hostaccounts.RestoreFileInput, _ string) (hostaccounts.RestoreFileResult, error) {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.fileRestores = append(b.fileRestores, in)
	return hostaccounts.RestoreFileResult{Snapshot: in.Snapshot, Path: in.Path, CopyAs: in.CopyAs, Type: "file", Files: 1}, nil
}

// The website's customer opens a backup's folders and brings back one file
// of its own website: where it was, with the website backed up first, or
// as a copy, which replaces nothing. Not while the website is suspended.
func TestCustomerRestoresOneFile(t *testing.T) {
	f, b, m, site := backupsFixture(t)
	admin, adminCSRF := websiteSignIn(t, f)
	b.configured = true
	snap := strings.Repeat("d", 64)
	cookie, csrf := customerSession(t, f, admin, adminCSRF, "bakery", loopback(f), site.AccountID)
	list := func(snapshot, path string) string {
		return sitePath(site, "backups/files") + "?" + url.Values{"snapshot": {snapshot}, "path": {path}}.Encode()
	}

	w := websiteRequest(f.handler, "GET", list(snap, "public_html/a b&c"), nil, cookie, "")
	var got hostaccounts.BackupFiles
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Path != "public_html/a b&c" || len(got.Entries) != 1 || got.Entries[0].Name != "index.php" {
		t.Fatalf("list %d: %s", w.Code, w.Body)
	}
	if in := b.fileLists[0]; in.Snapshot != snap || in.Path != "public_html/a b&c" {
		t.Fatalf("asked for %+v", in)
	}
	for name, path := range map[string]string{"a short id": list("dddd", ""), "a way out": list(snap, "public_html/../.."), "a full path": list(snap, "/etc")} {
		if w := websiteRequest(f.handler, "GET", path, nil, cookie, ""); w.Code != 422 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if len(b.fileLists) != 1 {
		t.Fatalf("a refused path reached the account service: %+v", b.fileLists)
	}
	b.filesErr = &hostaccounts.BackupError{Step: "snapshot", Detail: "That folder is not in this backup."}
	if w := websiteRequest(f.handler, "GET", list(snap, "gone"), nil, cookie, ""); w.Code != 404 || problemDetail(t, w) != "That folder is not in this backup." {
		t.Fatalf("a folder that is not there: %d %s", w.Code, w.Body)
	}
	b.filesErr = &hostaccounts.BackupError{Step: "connect", Detail: "Connection refused"}
	if w := websiteRequest(f.handler, "GET", list(snap, ""), nil, cookie, ""); w.Code != 503 || strings.Contains(problemDetail(t, w), "refused") {
		t.Fatalf("storage out of reach: %d %s", w.Code, w.Body)
	}
	b.filesErr = hostaccounts.ErrBackupListBusy
	if w := websiteRequest(f.handler, "GET", list(snap, ""), nil, cookie, ""); w.Code != 429 || problemDetail(t, w) != backupFilesBusy || retryAfterOf(t, w) != "10" {
		t.Fatalf("too many at once: %d %v %s", w.Code, w.Header(), w.Body)
	}
	b.filesErr = nil

	path := sitePath(site, "backups/restore-file")
	body := map[string]any{"snapshot": snap, "path": "public_html/index.php", "copy_as": "", "expected_revision": site.Revision}
	with := func(key string, value any) map[string]any {
		out := maps.Clone(body)
		out[key] = value
		return out
	}
	for name, c := range map[string]struct {
		body map[string]any
		code int
		says string
	}{
		"a short id":            {with("snapshot", "dddd"), 422, backupBadSnapshot},
		"a way out":             {with("path", "../x"), 422, filesBadPath},
		"the home folder":       {with("path", ""), 422, backupWholeFolder},
		"public_html":           {with("path", "public_html"), 422, backupWholeFolder},
		"the web server's":      {with("path", ".lsns/tmp"), 422, backupWholeFolder},
		"a copy with its name":  {with("copy_as", "index.php"), 422, backupCopyName},
		"a copy somewhere else": {with("copy_as", "../index.php"), 422, backupCopyName},
		"no revision":           {with("expected_revision", 0), 422, websiteNoRevision},
		"a stale revision":      {with("expected_revision", site.Revision+1), 409, websiteStale},
		"an unknown field":      {with("what", "files"), 422, ""},
	} {
		w := websiteRequest(f.handler, "POST", path, c.body, cookie, csrf)
		if w.Code != c.code || c.says != "" && problemDetail(t, w) != c.says {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if w := websiteRequest(f.handler, "POST", path, body, cookie, ""); w.Code != 403 {
		t.Fatalf("without CSRF: %d %s", w.Code, w.Body)
	}
	b.sitesBroker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "suspended" })
	if w := websiteRequest(f.handler, "POST", path, body, cookie, csrf); w.Code != 409 || problemDetail(t, w) != backupsSuspended {
		t.Fatalf("while it is suspended: %d %s", w.Code, w.Body)
	}
	b.sitesBroker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "active" })
	if len(b.fileRestores) != 0 || len(b.backups) != 0 {
		t.Fatalf("a refused restore reached the account service: %+v", b.fileRestores)
	}

	if w := websiteRequest(f.handler, "POST", path, body, cookie, csrf); w.Code != 202 {
		t.Fatalf("in its place: %d %s", w.Code, w.Body)
	}
	m.Wait()
	if len(b.backups) != 1 || len(b.fileRestores) != 1 || b.fileRestores[0].Path != "public_html/index.php" || b.fileRestores[0].CopyAs != "" {
		t.Fatalf("in its place: %d backups, %+v", len(b.backups), b.fileRestores)
	}
	if w := websiteRequest(f.handler, "POST", path, with("copy_as", "index-old.php"), cookie, csrf); w.Code != 202 {
		t.Fatalf("as a copy: %d %s", w.Code, w.Body)
	}
	m.Wait()
	if len(b.backups) != 1 || len(b.fileRestores) != 2 || b.fileRestores[1].CopyAs != "index-old.php" {
		t.Fatalf("as a copy: %d backups, %+v", len(b.backups), b.fileRestores)
	}
	var tab SiteBackups
	if w := websiteRequest(f.handler, "GET", sitePath(site, "backups"), nil, cookie, ""); json.Unmarshal(w.Body.Bytes(), &tab) != nil || tab.LastRestore == nil || tab.LastRestore.What != "item" || tab.LastRestore.Path != "public_html/index.php" || tab.LastRestore.CopyAs != "index-old.php" || tab.LastRestore.Status != "succeeded" {
		t.Fatalf("the tab: %s", w.Body)
	}
}

func TestBackupFilesErrorKeepsTheServersWordsUnderDetails(t *testing.T) {
	for _, err := range []error{errors.New("dial unix /run/sifruno/broker.sock"), hostaccounts.ErrUnavailable} {
		got := backupFilesError(err).Error()
		if strings.Contains(got, "sock") || strings.Contains(got, "restic") {
			t.Errorf("%v reads as %q", err, got)
		}
	}
}
