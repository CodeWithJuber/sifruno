package hostaccounts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/cpsource"
	"sifruno/internal/cyberbackup"
)

const cyberDatabase = "x7Kd92LmQpRt4a"

// cyberArchive is a synthetic CyberPanel backup of fixture.test, in the
// layout internal/cyberbackup describes: a WordPress site whose database
// and user have the random name a one-click installer makes. The account
// takes externalApp's name, the store's fixture account's.
func cyberArchive(t *testing.T, extra map[string]string) []byte {
	t.Helper()
	files := map[string]string{
		"meta.xml": `<?xml version="1.0" ?><metaFile><BackupWholeDir>1</BackupWholeDir><masterDomain>fixture.test</masterDomain>` +
			`<phpSelection>PHP 8.1</phpSelection><externalApp>fixtureacct</externalApp><Databases><database><dbName>` + cyberDatabase + `</dbName>` +
			`<databaseUsers><dbUser>` + cyberDatabase + `</dbUser><dbHost>localhost</dbHost><password>*` + strings.Repeat("AB", 20) + `</password></databaseUsers></database></Databases></metaFile>`,
		cyberDatabase + ".sql":                  "CREATE TABLE t (id int);\n",
		"vhost.conf":                            "docRoot $VH_ROOT/public_html\n",
		"public_html/":                          "",
		"public_html/public_html/":              "",
		"public_html/public_html/index.php":     "<?php echo 1;\n",
		"public_html/public_html/wp-config.php": "<?php\ndefine('DB_NAME', '" + cyberDatabase + "');\ndefine('DB_USER', '" + cyberDatabase + "');\ndefine('DB_PASSWORD', 'fixture-only');\ndefine('DB_HOST', 'localhost');\n",
	}
	for k, v := range extra {
		files[k] = v
	}
	return directAdminTar(t, files)
}

func TestCyberPanelArchiveMigration(t *testing.T) {
	s, f, _ := migrateStore(t)
	ctx := context.Background()
	m, err := openArchive(t, s, cyberArchive(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	name := "fixtureacct_" + cyberDatabase
	want := ArchiveWordPress{Source: cyberDatabase, Database: name, User: name}
	if a := m.Archive; a == nil || a.Panel != PanelCyberPanel || a.User != "fixtureacct" || a.Domain != "fixture.test" || a.Home != "/home/fixture.test" ||
		!slices.Equal(a.Databases, []string{name}) || a.WordPress == nil || *a.WordPress != want {
		t.Fatalf("migration = %+v %+v", a, a.WordPress)
	}
	plan, err := s.planMigration(ctx, m.ID, MigrationPlanInput{Username: "fixtureacct", Reason: "x"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if v, exact := cpsource.PHPVersion(plan.PHPSource); v != "8.1" || !exact {
		t.Fatalf("PHP source %q gives %s %v", plan.PHPSource, v, exact)
	}
	if plan.Tier != "native" || len(plan.Users) != 1 || plan.Users[0].Name != name || !slices.Equal(plan.Databases[0].Users, []string{name}) {
		t.Fatalf("plan = %+v", plan)
	}
	a := createFixture(t, s)
	if _, err := s.migrateFiles(ctx, a.ID, MigrateFilesInput{Migration: m.ID, ExpectedRevision: a.Revision, Reason: "x"}, "test operator"); err != nil {
		t.Fatalf("files: %v %v", err, f.files)
	}
	if _, err := s.migrateDatabase(ctx, a.ID, MigrateDatabaseInput{Migration: m.ID, Database: name, ExpectedRevision: a.Revision, Reason: "x"}, "test operator"); err != nil {
		t.Fatal(err)
	}
}

// The account the fixture names is taken: the backup gets the next name,
// and its database the prefix of that one.
func TestCyberPanelAccountNameTaken(t *testing.T) {
	s, _, _ := migrateStore(t)
	createFixture(t, s)
	m, err := openArchive(t, s, cyberArchive(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if m.Archive.User != "fixt" || m.Archive.WordPress == nil || m.Archive.WordPress.Database != "fixt_"+cyberDatabase {
		t.Fatalf("%+v %+v", m.Archive, m.Archive.WordPress)
	}
}

func TestCyberPanelArchiveRefusals(t *testing.T) {
	s, _, _ := migrateStore(t)
	var failed *MigrationError
	_, err := openArchive(t, s, cyberArchive(t, map[string]string{"vhost.conf": "docRoot $VH_ROOT/public_html\ncontext / {\n  realm x\n}\n"}))
	if !errors.As(err, &failed) || failed.Step != "archive_refused" || !strings.Contains(failed.Detail, "password protection") || len(failed.Detail) > 512 {
		t.Fatalf("a protected site: %v", err)
	}
	if err := archiveFailure(cyberbackup.ErrNotCyberPanel); !errors.As(err, &failed) || !strings.Contains(failed.Detail, "CyberPanel") || len(failed.Detail) > 512 {
		t.Fatalf("an unknown file: %v", err)
	}
	for _, bad := range []ArchiveWordPress{
		{Source: cyberDatabase, Database: "other_wp", User: "fixtureacct_u"},
		{Source: cyberDatabase, Database: "fixtureacct_wp", User: "other_u"},
		{Source: "../x", Database: "fixtureacct_wp", User: "fixtureacct_u"},
	} {
		a := &MigrationArchive{User: "fixtureacct", Domain: "fixture.test", Bytes: 1, Home: "/home/fixture.test", Panel: PanelCyberPanel, Databases: []string{"fixtureacct_wp"}, WordPress: &bad}
		if validArchive(a) {
			t.Errorf("%+v passed", bad)
		}
	}
	if validArchiveHome(PanelCyberPanel, "/home/other.test", "fixtureacct", "fixture.test") || !validArchiveHome(PanelCyberPanel, "/home/Fixture.test", "fixtureacct", "fixture.test") {
		t.Error("the old home of a CyberPanel website")
	}
}

// The plan reads the file again: one that now reads as another panel's is
// not the file that was uploaded.
func TestArchivePlanRefusesAnotherPanel(t *testing.T) {
	s, _, _ := migrateStore(t)
	m, err := openArchive(t, s, cyberArchive(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	rec, err := s.lockedMigration(m.ID)
	if err != nil {
		t.Fatal(err)
	}
	changed := *rec.Archive
	changed.Panel, rec.Archive = PanelDirectAdmin, &changed
	var failed *MigrationError
	if _, err := s.planArchive(context.Background(), rec, MigrationPlanInput{Username: "fixtureacct", Reason: "x"}); !errors.As(err, &failed) || !strings.Contains(failed.Detail, "no longer holds") {
		t.Fatal(err)
	}
}
