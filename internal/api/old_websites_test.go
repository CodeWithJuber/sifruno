package api

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
)

func openBody() map[string]any {
	body := storageBody()
	body["password"], body["replace"] = strings.Repeat("Q", 43), false
	return body
}

// The saved password goes to the account service and nowhere else: no
// answer, error or later read of the page carries it.
func TestOpenBackupStorageWithASavedPassword(t *testing.T) {
	f, b, _, _ := backupsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	const path = "/api/v1/websites/backup-storage/open"
	secret := strings.Repeat("Q", 43)
	if w := websiteRequest(f.handler, "POST", path, openBody(), cookie, ""); w.Code != 403 || len(b.opened) != 0 {
		t.Fatalf("without CSRF %d", w.Code)
	}
	if w := websiteRequest(f.handler, "POST", path, openBody(), nil, ""); w.Code != 401 || len(b.opened) != 0 {
		t.Fatalf("signed out %d", w.Code)
	}
	for name, change := range map[string]func(map[string]any){
		"replace as text": func(m map[string]any) { m["replace"] = "true" },
		"another field":   func(m map[string]any) { m["reason"] = "x" },
		"a port as text":  func(m map[string]any) { m["port"] = "22" },
	} {
		body := openBody()
		change(body)
		if w := websiteRequest(f.handler, "POST", path, body, cookie, csrf); w.Code != 422 || len(b.opened) != 0 || strings.Contains(w.Body.String(), secret) {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	for _, c := range []struct {
		err  error
		code int
		want string
	}{
		{&hostaccounts.BackupError{Step: "password", Detail: "The password does not open the backup repository in that storage folder."}, 422, "Check that you copied all of it"},
		{&hostaccounts.BackupError{Step: "in_use", Detail: "Backup storage is already set up (sifbackup@backup.example.test:/srv/restic) with another password."}, 422, "already set up"},
		{hostaccounts.ErrInvalid, 422, "43 characters"},
		{hostaccounts.ErrConflict, 409, "was not changed"},
		{hostaccounts.ErrNotFound, 503, "It may be older than the panel: run the installer again"},
	} {
		b.openErr = c.err
		w := websiteRequest(f.handler, "POST", path, openBody(), cookie, csrf)
		if w.Code != c.code || !strings.Contains(problemDetail(t, w), c.want) || strings.Contains(w.Body.String(), secret) {
			t.Fatalf("%v: %d %s", c.err, w.Code, w.Body)
		}
	}
	b.openErr = nil
	body := openBody()
	body["password"], body["replace"] = " "+secret+"\n", true
	w := websiteRequest(f.handler, "POST", path, body, cookie, csrf)
	var got BackupStorage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Configured || !got.PasswordSaved || got.Target == nil || strings.Contains(w.Body.String(), secret) {
		t.Fatalf("open %d: %s", w.Code, w.Body)
	}
	if in := b.opened[len(b.opened)-1]; in.Password != secret || !in.Replace || in.Host != "backup.example.test" || in.Port != 22 || in.Reason == "" {
		t.Fatalf("the account service got another request")
	}
	// The storage is open even when the account service then stops answering.
	b.statusErr = hostaccounts.ErrUnavailable
	got = BackupStorage{}
	if w := websiteRequest(f.handler, "POST", path, body, cookie, csrf); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Configured || got.Target == nil {
		t.Fatalf("open without a second answer %d: %s", w.Code, w.Body)
	}
	b.statusErr = nil
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/backup-storage", nil, cookie, ""); w.Code != 200 || strings.Contains(w.Body.String(), secret) {
		t.Fatalf("the page %d", w.Code)
	}
}

func TestOldWebsitesListAndRestore(t *testing.T) {
	f, b, m, site := backupsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	const list, restore = "/api/v1/websites/backup-storage/old-websites", "/api/v1/websites/backup-storage/old-websites/restore"
	b.oldErr = &hostaccounts.BackupError{Step: "target", Detail: "no backup storage is set up"}
	if w := websiteRequest(f.handler, "GET", list, nil, cookie, ""); w.Code != 422 || !strings.Contains(problemDetail(t, w), "Backup storage is not set up") {
		t.Fatalf("without storage %d: %s", w.Code, w.Body)
	}
	// An account service from before old websites has no such request.
	for method, path := range map[string]string{"GET": list, "POST": restore} {
		b.oldErr, b.configured = hostaccounts.ErrNotFound, true
		in := map[string]any{"old_account_id": strings.Repeat("9", 32), "snapshot": strings.Repeat("d", 64), "account_id": site.AccountID, "confirm_domain": site.Domain, "expected_revision": site.Revision}
		if w := websiteRequest(f.handler, method, path, in, cookie, csrf); w.Code != 503 || !strings.HasPrefix(problemDetail(t, w), "The account service cannot list old websites") || !strings.Contains(problemDetail(t, w), "run the installer again") {
			t.Fatalf("%s from an older account service %d: %s", method, w.Code, w.Body)
		}
	}
	b.oldErr, b.configured = nil, true
	old, snap := strings.Repeat("9", 32), strings.Repeat("d", 64)
	b.old = []hostaccounts.OldWebsite{{AccountID: old, Username: "olduser", Domain: "old.example", Snapshots: []hostaccounts.Snapshot{{ID: snap, Databases: []string{"olduser_shop"}}}}}
	var got OldWebsites
	w := websiteRequest(f.handler, "GET", list, nil, cookie, "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.OldWebsites) != 1 || got.OldWebsites[0].Domain != "old.example" || len(got.Websites) != 1 || got.Websites[0].AccountID != site.AccountID || got.Websites[0].Revision != site.Revision {
		t.Fatalf("list %d: %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "GET", list, nil, nil, ""); w.Code != 401 {
		t.Fatalf("signed out %d", w.Code)
	}
	body := func(change func(map[string]any)) map[string]any {
		in := map[string]any{"old_account_id": old, "snapshot": snap, "account_id": site.AccountID, "confirm_domain": site.Domain, "expected_revision": site.Revision}
		if change != nil {
			change(in)
		}
		return in
	}
	for name, c := range map[string]struct {
		change func(map[string]any)
		code   int
	}{
		"the old website's domain": {func(m map[string]any) { m["confirm_domain"] = "old.example" }, 422},
		"a stale revision":         {func(m map[string]any) { m["expected_revision"] = site.Revision + 1 }, 409},
		"no revision":              {func(m map[string]any) { m["expected_revision"] = 0 }, 422},
		"a short backup id":        {func(m map[string]any) { m["snapshot"] = "dddd" }, 422},
		"another backup":           {func(m map[string]any) { m["snapshot"] = strings.Repeat("c", 64) }, 404},
		"another old website":      {func(m map[string]any) { m["old_account_id"] = strings.Repeat("8", 32) }, 404},
		"a website here":           {func(m map[string]any) { m["old_account_id"] = site.AccountID }, 404},
		"no such website here":     {func(m map[string]any) { m["account_id"] = strings.Repeat("7", 32) }, 404},
		"an odd website id":        {func(m map[string]any) { m["account_id"] = "../x" }, 422},
	} {
		if w := websiteRequest(f.handler, "POST", restore, body(c.change), cookie, csrf); w.Code != c.code {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if w := websiteRequest(f.handler, "POST", restore, body(nil), cookie, ""); w.Code != 403 {
		t.Fatalf("without CSRF %d", w.Code)
	}
	if len(b.oldRestores) != 0 {
		t.Fatalf("a refused restore reached the account service: %+v", b.oldRestores)
	}
	w = websiteRequest(f.handler, "POST", restore, body(nil), cookie, csrf)
	if w.Code != 202 {
		t.Fatalf("restore %d: %s", w.Code, w.Body)
	}
	m.Wait()
	if in := b.oldRestores[0]; in.AccountID != old || in.Snapshot != snap || in.ExpectedRevision != site.Revision || !slices.Equal(in.Databases, []hostaccounts.OldDatabase{{From: "olduser_shop", To: "example_wp"}}) {
		t.Fatalf("the account service got %+v", in)
	}
	// Two databases in the backup and one here: the website needs the other
	// first, and the answer names it.
	b.old[0].Snapshots[0].Databases = []string{"olduser_shop", "olduser_wp"}
	if w := websiteRequest(f.handler, "POST", restore, body(nil), cookie, csrf); w.Code != 422 || !strings.HasSuffix(problemDetail(t, w), "then restore again: example_shop.") || len(b.oldRestores) != 1 {
		t.Fatalf("a database that is not here %d: %s", w.Code, w.Body)
	}
}
