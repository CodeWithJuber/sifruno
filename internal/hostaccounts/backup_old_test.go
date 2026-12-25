package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/sitesource"
)

// fixtureSnapshot is one snapshot as restic lists it.
func fixtureSnapshot(digit, when, account, user string, tags ...string) map[string]any {
	return map[string]any{"id": strings.Repeat(digit, 64), "time": when, "hostname": "sifruno",
		"tags": append([]string{"sifruno", "acct-" + account}, tags...), "paths": []string{"/var/lib/sifruno-broker/backup/dump/" + account, "/home/" + user}}
}

// The storage's websites are listed by address, and one whose account is on
// this server is never among them.
func TestParseOldSnapshots(t *testing.T) {
	here, shop, plain := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)
	odd := fixtureSnapshot("8", "2026-12-09T01:00:00Z", shop, "shopacct")
	odd["paths"] = []string{"/home/shopacct"}
	two := fixtureSnapshot("9", "2026-12-09T01:00:00Z", shop, "shopacct", "acct-"+plain)
	state := map[string]any{"id": strings.Repeat("7", 64), "time": "2026-12-09T01:00:00Z", "hostname": "sifruno", "tags": []string{"sifruno", "server-state"}, "paths": []string{"/var/lib/sifruno-broker/backup/state"}}
	raw, _ := json.Marshal([]any{
		fixtureSnapshot("1", "2026-12-01T01:00:00Z", here, "hereacct", "site-here.example"),
		fixtureSnapshot("2", "2026-12-01T01:00:00Z", shop, "shopacct", "site-old-name.example", "db-shopacct_wp"),
		fixtureSnapshot("3", "2026-12-03T01:00:00Z", shop, "shopacct", "site-shop.example", "db-shopacct_wp", "db-shopacct_two"),
		fixtureSnapshot("4", "2026-12-02T01:00:00Z", plain, "plainacct", "site-", "site-../x"),
		odd, two, state,
	})
	got, err := parseOldSnapshots(raw, []string{here})
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if s := got[0]; s.AccountID != shop || s.Domain != "shop.example" || s.Username != "shopacct" || len(s.Snapshots) != 2 || s.Snapshots[0].ID != strings.Repeat("3", 64) || !slices.Equal(s.Snapshots[0].Databases, []string{"shopacct_two", "shopacct_wp"}) {
		t.Fatalf("the shop: %+v", s)
	}
	if s := got[1]; s.AccountID != plain || s.Domain != "" || s.Username != "plainacct" {
		t.Fatalf("one without its address: %+v", s)
	}
	if _, err := parseOldSnapshots([]byte("no"), nil); !errors.Is(err, ErrBackupFailed) {
		t.Fatalf("an unreadable list: %v", err)
	}
	snap, home, dumps, err := findOldSnapshot(raw, shop, strings.Repeat("3", 64))
	if err != nil || snap.ID != strings.Repeat("3", 64) || home != "/home/shopacct" || dumps != "/var/lib/sifruno-broker/backup/dump/"+shop {
		t.Fatalf("%+v %s %s %v", snap, home, dumps, err)
	}
	if _, _, _, err := findOldSnapshot(raw, plain, strings.Repeat("3", 64)); !errors.Is(err, ErrBackupFailed) {
		t.Fatalf("another website's backup: %v", err)
	}
}

func oldRestore(a Account) OldRestoreInput {
	return OldRestoreInput{ExpectedRevision: a.Revision, AccountID: strings.Repeat("9", 32), Snapshot: strings.Repeat("d", 64), Databases: []OldDatabase{{From: "olduser_wp", To: a.Username + "_wp"}}, Reason: "Bring the website back"}
}

func TestRestoreOldWebsite(t *testing.T) {
	s, f := backupStore(t)
	ctx := context.Background()
	a := createFixture(t, s)
	var failed *BackupError
	if _, err := s.oldWebsites(ctx); !errors.As(err, &failed) || failed.Step != "target" {
		t.Fatalf("without storage: %v", err)
	}
	configureTarget(t, s)
	items, err := s.oldWebsites(ctx)
	if err != nil || len(items) != 1 || !slices.Equal(f.here, []string{a.ID}) {
		t.Fatalf("%+v, told %v are here: %v", items, f.here, err)
	}
	got, err := s.restoreOldWebsite(ctx, a.ID, oldRestore(a), "test operator")
	if err != nil || got.Config != ConfigNone || len(got.Databases) != 1 {
		t.Fatalf("restore: %+v %v", got, err)
	}
	if in := f.restores[0]; !in.Files || !slices.Equal(in.Databases, []string{a.Username + "_wp"}) || f.old.account != strings.Repeat("9", 32) || f.old.name(a.Username+"_wp") != "olduser_wp" {
		t.Fatalf("the engine got %+v from %+v", in, f.old)
	}
	// A website on this server is restored from its own page only: another
	// one cannot take its files this way.
	own := oldRestore(a)
	own.AccountID = a.ID
	if _, err := s.restoreOldWebsite(ctx, a.ID, own, "test operator"); !errors.Is(err, ErrConflict) || len(f.restores) != 1 {
		t.Fatalf("from an account that is here: %v", err)
	}
	for name, change := range map[string]func(*OldRestoreInput){
		"no revision":        func(in *OldRestoreInput) { in.ExpectedRevision = 0 },
		"another's database": func(in *OldRestoreInput) { in.Databases[0].To = "someoneelse_wp" },
		"one target twice": func(in *OldRestoreInput) {
			in.Databases = append(in.Databases, OldDatabase{From: "olduser_two", To: in.Databases[0].To})
		},
		"a database name":        func(in *OldRestoreInput) { in.Databases[0].From = "../olduser_wp" },
		"a snapshot's short ID":  func(in *OldRestoreInput) { in.Snapshot = "dddddddd" },
		"an account that is not": func(in *OldRestoreInput) { in.AccountID = "x" },
	} {
		in := oldRestore(a)
		change(&in)
		if _, err := s.restoreOldWebsite(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrInvalid) || len(f.restores) != 1 {
			t.Errorf("%s: %v", name, err)
		}
	}
	stale := oldRestore(a)
	stale.ExpectedRevision++
	if _, err := s.restoreOldWebsite(ctx, a.ID, stale, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a stale revision: %v", err)
	}
	h := handler(s)
	call := func(method, path string, in any) *httptest.ResponseRecorder {
		body := ""
		if in != nil {
			b, _ := json.Marshal(map[string]any{"actor": "test operator", "input": in})
			body = string(b)
		}
		req := httptest.NewRequest(method, "http://unix"+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := call("GET", "/v1/backup/old-websites", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"domain":"old.example"`) {
		t.Fatalf("list over HTTP: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/v1/accounts/"+a.ID+"/restore-old", oldRestore(a)); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"config":"none"`) {
		t.Fatalf("restore over HTTP: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/v1/accounts/"+a.ID+"/restore-old", own); rec.Code != 409 {
		t.Fatalf("an account here over HTTP: %d %s", rec.Code, rec.Body)
	}
}

func TestOldConfig(t *testing.T) {
	old := &oldBackup{names: map[string]string{"newuser_wp": "olduser_wp"}}
	c := sitesource.WPConfig{Name: "olduser_wp", User: "olduser_wp", Password: "fixture", Host: "localhost"}
	if got, ok := oldConfig(c, old); !ok || got.db != "newuser_wp" || got.password != nativePasswordHash("fixture") {
		t.Fatalf("%+v %v", got, ok)
	}
	for name, change := range map[string]func(*sitesource.WPConfig){
		"another database":        func(c *sitesource.WPConfig) { c.Name = "olduser_two" },
		"another server's":        func(c *sitesource.WPConfig) { c.Host = "db.example" },
		"one without a password":  func(c *sitesource.WPConfig) { c.Password = "" },
		"the name it has by now ": func(c *sitesource.WPConfig) { c.Name = "newuser_wp" },
	} {
		c := c
		change(&c)
		if got, ok := oldConfig(c, old); ok {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
