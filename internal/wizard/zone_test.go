package wizard

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/cpsource"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitemodel"
	"sifruno/internal/whmsource/whmtest"
)

const oldZone = "$TTL 14400\nmail IN A 192.0.2.10\n"

func (f *migrationFixture) zoneFiles(t *testing.T) []string {
	t.Helper()
	items, err := os.ReadDir(filepath.Join(f.dir, "zones"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	names := []string{}
	for _, item := range items {
		names = append(names, item.Name())
	}
	return names
}

// The old DNS zone is kept in a private file of its own, not in the job
// file, which an older panel must still read; it outlives a restart and
// goes with the website. It closes no gate: nothing is wrong.
func TestMoveKeepsTheOldZone(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.plan.DNSZone = oldZone
	f.broker.plan.NotCarried = []sitemodel.Item{{Part: "info", Text: cpsource.ZoneKept}}
	job := f.migrate(t)
	if job.State != StateSucceeded || job.Migration.Gate != GateOpen || len(job.Migration.Notes) != 0 || !strings.HasSuffix(job.Steps[0].Message, zoneKept) {
		t.Fatalf("job: %s gate %s notes %q source %q", job.State, job.Migration.Gate, job.Migration.Notes, job.Steps[0].Message)
	}
	account := job.Result.AccountID
	if text, err := f.runner.OldZone(account, job.Domain); err != nil || text != oldZone || f.runner.OldZoneAt(account, job.Domain) != job.CreatedAt {
		t.Fatalf("kept: %q %v at %q", text, err, f.runner.OldZoneAt(account, job.Domain))
	}
	path := filepath.Join(f.dir, "zones", job.ID+".zone")
	for name, mode := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700 | os.ModeDir} {
		if info, err := os.Stat(name); err != nil || info.Mode() != mode {
			t.Fatalf("%s: %v %v", name, info.Mode(), err)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(f.dir, "jobs.json")); strings.Contains(string(raw), "192.0.2.10") {
		t.Fatal("the job file holds the zone")
	}
	// Another website, or this one under another domain, is not offered it.
	for _, c := range [][2]string{{"other", job.Domain}, {account, "other.example.test"}} {
		if text, err := f.runner.OldZone(c[0], c[1]); text != "" || err != nil || f.runner.OldZoneAt(c[0], c[1]) != "" {
			t.Errorf("%v: %q %v", c, text, err)
		}
	}
	// A restart keeps it and deletes a file no website stands for.
	stray := filepath.Join(filepath.Dir(path), strings.Repeat("a", 32)+".zone")
	if err := os.WriteFile(stray, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := OpenStore(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := again.zone(job.ID); err != nil || text != oldZone || !slices.Equal(f.zoneFiles(t), []string{job.ID + ".zone"}) {
		t.Fatalf("after a restart: %q %v %v", text, err, f.zoneFiles(t))
	}
	if err = f.runner.store.markRemoved(account, job.CreatedAt); err != nil || len(f.zoneFiles(t)) != 0 {
		t.Fatalf("the website is gone, its zone is not: %v %v", err, f.zoneFiles(t))
	}
}

// A move that fails leaves no zone behind, and one whose zone could not be
// had or saved goes on with a note that says why.
func TestMoveWithoutTheOldZone(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.plan.DNSZone, f.broker.filesErr = oldZone, &hostaccounts.MigrationError{Step: "copy"}
	if job := f.migrate(t); job.State != StateFailed || len(f.zoneFiles(t)) != 0 {
		t.Fatalf("a failed move: %s %v", job.State, f.zoneFiles(t))
	}

	note := cpsource.ZoneNotKept("it is larger than 256 KiB")
	f = newMigrationFixture(t)
	f.broker.plan.NotCarried = []sitemodel.Item{{Part: "dns", Text: note}}
	job := f.migrate(t)
	if job.State != StateSucceeded || !slices.Equal(job.Migration.Notes, []string{note}) || strings.Contains(job.Steps[0].Message, zoneKept) || len(f.zoneFiles(t)) != 0 || f.runner.OldZoneAt(job.Result.AccountID, job.Domain) != "" {
		t.Fatalf("not had: %s %q %q", job.State, job.Migration.Notes, job.Steps[0].Message)
	}

	// A backup file that never held one: told, and nothing to accept.
	f = newMigrationFixture(t)
	f.broker.plan.NotCarried = []sitemodel.Item{{Part: "info", Text: cpsource.ZoneNone}}
	job = f.migrate(t)
	if job.State != StateSucceeded || job.Migration.Gate != GateOpen || len(job.Migration.Notes) != 0 || !strings.HasSuffix(job.Steps[0].Message, zoneNone) || len(f.zoneFiles(t)) != 0 {
		t.Fatalf("none in the backup: %s gate %s notes %q source %q", job.State, job.Migration.Gate, job.Migration.Notes, job.Steps[0].Message)
	}

	// The folder is a file: the zone cannot be saved.
	f = newMigrationFixture(t)
	f.broker.plan.DNSZone = oldZone
	if err := os.WriteFile(filepath.Join(f.dir, "zones"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	job = f.migrate(t)
	if job.State != StateSucceeded || !slices.Equal(job.Migration.Notes, []string{cpsource.ZoneNotKept("this server could not save them")}) || strings.Contains(job.Steps[0].Message, zoneKept) {
		t.Fatalf("not saved: %s %q", job.State, job.Migration.Notes)
	}
}

// On the WHM path the panel asks WHM for the zone; the broker is not sent it.
func TestWHMMoveKeepsTheOldZone(t *testing.T) {
	f, whm, _ := whmFixture(t)
	job := f.migrate(t)
	if text, err := f.runner.OldZone(job.Result.AccountID, job.Domain); err != nil || text != whmtest.Zone || len(job.Migration.Notes) != 0 {
		t.Fatalf("zone %q %v notes %q", text, err, job.Migration.Notes)
	}
	if q := whm.Query("export_zone_files"); q.Get("zone") != whmtest.Domain {
		t.Fatalf("query: %v", q)
	}
	f, whm, _ = whmFixture(t)
	whm.Failing["export_zone_files"] = "Unknown app (export_zone_files) requested"
	job = f.migrate(t)
	if job.State != StateSucceeded || len(job.Migration.Notes) != 1 || !strings.Contains(job.Migration.Notes[0], "(it answered: Unknown app (export_zone_files) requested)") {
		t.Fatalf("an old WHM: %s %q", job.State, job.Migration.Notes)
	}
}

func TestZoneStoreBounds(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "wizard"))
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("b", 32)
	for name, c := range map[string][2]string{"a path": {"../jobs", "x"}, "too large": {id, strings.Repeat("x", cpsource.MaxZone+1)}} {
		if err := s.keepZone(c[0], c[1]); err == nil {
			t.Errorf("%s was kept", name)
		}
	}
	if err := os.MkdirAll(filepath.Join(s.dir, "zones"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/hostname", s.zonePath(id)); err != nil {
		t.Fatal(err)
	}
	if text, err := s.zone(id); err == nil || text != "" {
		t.Errorf("a link was followed: %q", text)
	}
	if err := s.keepZone(id, "x"); err == nil {
		t.Error("a link was written over")
	}
}

// The Email page offers to bring mailboxes for a website that came from
// cPanel, with the old server's name when it is known.
func TestCPanelSource(t *testing.T) {
	f := newMigrationFixture(t)
	job := f.migrate(t)
	account := job.Result.AccountID
	for via, want := range map[string]string{"": job.Migration.SourceHost, hostaccounts.ViaWHM: job.Migration.SourceHost, hostaccounts.ViaServer: "-"} {
		f.runner.store.mu.Lock()
		f.runner.store.jobs[len(f.runner.store.jobs)-1].Migration.Via = via
		f.runner.store.mu.Unlock()
		if host, moved := f.runner.CPanelSource(account, job.Domain); moved != (want != "-") || moved && host != want {
			t.Errorf("%q: %q %v", via, host, moved)
		}
	}
	// Of the backup files, only cPanel's is cPanel.
	for panel := range hostaccounts.ArchivePanels {
		f.runner.store.mu.Lock()
		m := f.runner.store.jobs[len(f.runner.store.jobs)-1].Migration
		m.Via, m.SourceHost = hostaccounts.ViaArchive, sourceName(hostaccounts.Migration{Via: hostaccounts.ViaArchive, Archive: &hostaccounts.MigrationArchive{Panel: panel}})
		f.runner.store.mu.Unlock()
		if host, moved := f.runner.CPanelSource(account, job.Domain); moved != (panel == "") || host != "" {
			t.Errorf("%q file: %q %v", panel, host, moved)
		}
	}
	// Under another domain it has none of the old server's addresses.
	for _, c := range [][2]string{{"other", job.Domain}, {account, "other.example.test"}} {
		if host, moved := f.runner.CPanelSource(c[0], c[1]); moved || host != "" {
			t.Errorf("%v: %q", c, host)
		}
	}
}
