package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

// A copy holds the broker's database as it is while the broker runs, and a
// list of the websites a person can read.
func TestServerCopyHoldsTheBrokersRecords(t *testing.T) {
	s, f := backupStore(t)
	ctx := context.Background()
	why := ServerCopyInput{Reason: "Copy now"}
	var failed *BackupError
	if _, err := s.backupServer(ctx, why, "test operator"); !errors.As(err, &failed) || failed.Step != "target" {
		t.Fatalf("a copy with no storage: %v", err)
	}
	configureTarget(t, s)
	if _, err := s.backupServer(ctx, ServerCopyInput{}, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a copy with no reason: %v", err)
	}
	a := createFixture(t, s)
	r, err := s.recordByID(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	r.Domains = encodeSiteDomains(normalizeSiteDomains(SiteDomains{Aliases: []string{"shop.fixture.test"}, Redirects: []SiteRedirect{}}))
	if err := s.save(r); err != nil {
		t.Fatal(err)
	}
	got, err := s.backupServer(ctx, why, "test operator")
	if err != nil || !got.ThisServer || len(f.copies) != 1 {
		t.Fatalf("copy: %+v %v", got, err)
	}
	copied := f.copies[0]
	var sites []serverCopyAccount
	if copied.panelUID != 2000 || json.Unmarshal([]byte(copied.accounts), &sites) != nil || len(sites) != 1 {
		t.Fatalf("copied %d %s", copied.panelUID, copied.accounts)
	}
	if site := sites[0]; site.Username != "fixtureacct" || site.Domain != "fixture.test" || site.State != "active" || !slices.Equal(site.Aliases, []string{"shop.fixture.test"}) || site.Limits != DefaultLimits {
		t.Fatalf("the website written down: %+v", site)
	}
	// The database opens by itself while the broker's own is still open.
	path := filepath.Join(t.TempDir(), "hostaccounts.db")
	if err := os.WriteFile(path, copied.database, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	records, err := (&store{db: db, opts: s.opts}).records()
	if err != nil || len(records) != 1 || records[0].Account.ID != a.ID {
		t.Fatalf("the copied records: %+v %v", records, err)
	}
	if bytes.Contains(copied.database, []byte("repository-password-fixture")) || strings.Contains(copied.accounts, "repository-password-fixture") {
		t.Fatal("the copy holds the storage password")
	}
}

func serverCopyJSON(id, at, server string) map[string]any {
	return map[string]any{"id": strings.Repeat(id, 64), "time": at, "hostname": "sifruno", "tags": []string{"sifruno", "server-state"},
		"paths": []string{"/var/lib/sifruno-broker/backup/server/" + server}, "summary": map[string]any{"total_files_processed": 6, "total_bytes_processed": 700}}
}

// Each server's copies are its own, and nothing else in the storage passes
// for one.
func TestServerCopiesAreToldApart(t *testing.T) {
	here, there := strings.Repeat("1", 16), strings.Repeat("2", 16)
	website := serverCopyJSON("c", "2026-12-04T01:00:00Z", here)
	website["tags"] = []string{"sifruno", "acct-" + strings.Repeat("a", 32)}
	two := serverCopyJSON("d", "2026-12-05T01:00:00Z", here)
	two["paths"] = []string{"/var/lib/sifruno-broker/backup/server/" + here, "/etc"}
	elsewhere := serverCopyJSON("e", "2026-12-06T01:00:00Z", "../../etc")
	raw, _ := json.Marshal([]any{serverCopyJSON("a", "2026-12-01T01:00:00Z", there), serverCopyJSON("b", "2026-12-03T01:00:00Z", here), website, two, elsewhere})
	got, err := parseServerCopies(raw, here)
	if err != nil || len(got) != 2 || got[0].ID != strings.Repeat("b", 64) || !got[0].ThisServer || got[1].ThisServer || got[1].Files != 6 || got[1].Bytes != 700 {
		t.Fatalf("copies: %+v %v", got, err)
	}
	if _, err := parseServerCopies([]byte("not json"), here); err == nil {
		t.Fatal("a list that is not JSON was read")
	}
	if got, err := parseServerCopies([]byte("null"), here); err != nil || got == nil {
		t.Fatalf("an empty list: %v %v", got, err)
	}
	// Old websites are told from server copies too.
	if old, err := parseOldSnapshots(raw, nil); err != nil || len(old) != 0 {
		t.Fatalf("a server copy listed as a website: %+v %v", old, err)
	}
}
