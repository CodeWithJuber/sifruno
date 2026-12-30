package hostaccounts

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"

	"sifruno/internal/cpsource"
	"sifruno/internal/pleskbackup"
)

// pleskTar is a bare TAR of the files; a name that ends in "/" is a folder.
func pleskTar(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		kind, mode := byte(tar.TypeReg), int64(0644)
		if strings.HasSuffix(name, "/") {
			kind, mode = tar.TypeDir, 0755
		}
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(files[name])), Typeflag: kind, Gname: "psacln"}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pleskArchive is a synthetic Plesk backup of fixture.test, in the layout
// internal/pleskbackup describes: a WordPress site whose database and user
// have a name without the account's prefix. home adds files to the
// subscription's folder, and change is pairs of a text in the settings file
// and what takes its place.
func pleskArchive(t *testing.T, home map[string]string, change ...string) []byte {
	t.Helper()
	z, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	packed := func(files map[string]string) string { return string(z.EncodeAll(pleskTar(t, files), nil)) }
	info := `<?xml version="1.0" encoding="UTF-8"?><migration-dump content-included="true"><domain name="fixture.test" www="true"><databases><database name="wp_x7" type="mysql"/></databases>` +
		`<phosting www-root="httpdocs"><preferences><sysuser name="fixtureacct" home="/var/www/vhosts/fixture.test"/></preferences>` +
		`<limits-and-permissions><scripting php="true" php_handler_id="plesk-php81-fpm"/></limits-and-permissions></phosting></domain></migration-dump>`
	for i := 0; i+1 < len(change); i += 2 {
		info = strings.Replace(info, change[i], change[i+1], 1)
	}
	files := map[string]string{
		"httpdocs/": "", "httpdocs/index.php": "<?php echo 1;\n",
		"httpdocs/wp-config.php": "<?php\ndefine('DB_NAME', 'wp_x7');\ndefine('DB_USER', 'wpuser');\ndefine('DB_PASSWORD', 'fixture-only');\ndefine('DB_HOST', 'localhost');\n",
	}
	maps.Copy(files, home)
	return append(pleskTar(t, map[string]string{
		"backup_info_2612291730.xml":                     info,
		"backup_user-data_2612291730.tzst":               packed(files),
		"databases/wp_x7/backup_sqldump_2612291730.tzst": packed(map[string]string{"backup_sqldump_2612291730": "CREATE TABLE t (id int);\n"}),
	}), "what Plesk writes behind the end"...)
}

func TestPleskArchiveMigration(t *testing.T) {
	s, f, _ := migrateStore(t)
	ctx := context.Background()
	m, err := openArchive(t, s, pleskArchive(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	want := ArchiveWordPress{Source: "wp_x7", Database: "fixtureacct_wp_x7", User: "fixtureacct_wpuser"}
	if a := m.Archive; a == nil || a.Panel != PanelPlesk || a.User != "fixtureacct" || a.Domain != "fixture.test" || a.Home != "/var/www/vhosts/fixture.test" ||
		!slices.Equal(a.Databases, []string{want.Database}) || a.WordPress == nil || *a.WordPress != want {
		t.Fatalf("migration = %+v %+v", a, a.WordPress)
	}
	plan, err := s.planMigration(ctx, m.ID, MigrationPlanInput{Username: "fixtureacct", Reason: "x"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if v, exact := cpsource.PHPVersion(plan.PHPSource); v != "8.1" || !exact {
		t.Fatalf("PHP source %q gives %s %v", plan.PHPSource, v, exact)
	}
	if plan.Tier != "native" || len(plan.Users) != 1 || plan.Users[0].Name != want.User || !slices.Equal(plan.Databases[0].Users, []string{want.User}) {
		t.Fatalf("plan = %+v", plan)
	}
	a := createFixture(t, s)
	if _, err := s.migrateFiles(ctx, a.ID, MigrateFilesInput{Migration: m.ID, ExpectedRevision: a.Revision, Reason: "x"}, "test operator"); err != nil {
		t.Fatalf("files: %v %v", err, f.files)
	}
	if _, err := s.migrateDatabase(ctx, a.ID, MigrateDatabaseInput{Migration: m.ID, Database: want.Database, ExpectedRevision: a.Revision, Reason: "x"}, "test operator"); err != nil {
		t.Fatal(err)
	}
}

// The account the backup names is taken: it gets the next name, and its
// database the prefix of that one. A home this server cannot take is
// Plesk's usual one.
func TestPleskAccountNameAndHome(t *testing.T) {
	s, _, _ := migrateStore(t)
	createFixture(t, s)
	m, err := openArchive(t, s, pleskArchive(t, nil, `home="/var/www/vhosts/fixture.test"`, `home="/srv/my sites/fixture.test"`))
	if err != nil {
		t.Fatal(err)
	}
	if m.Archive.User != "fixture" || m.Archive.Home != "/var/www/vhosts/fixture.test" || m.Archive.WordPress == nil || m.Archive.WordPress.Database != "fixture_wp_x7" {
		t.Fatalf("%+v %+v", m.Archive, m.Archive.WordPress)
	}
}

func TestPleskArchiveRefusals(t *testing.T) {
	s, _, _ := migrateStore(t)
	var failed *MigrationError
	_, err := openArchive(t, s, pleskArchive(t, nil, "<preferences>", `<preferences><pdir name="/members"/>`))
	if !errors.As(err, &failed) || failed.Step != "archive_refused" || !strings.Contains(failed.Detail, "password-protected folder (/members)") || len(failed.Detail) > 512 {
		t.Fatalf("a protected site: %v", err)
	}
	if err := archiveFailure(&pleskbackup.Refusal{Text: "why"}); !errors.As(err, &failed) || failed.Step != "archive_refused" || failed.Detail != "why" {
		t.Fatal(err)
	}
	if !validArchiveHome(PanelPlesk, "/var/www/vhosts/fixture.test", "fixtureacct", "fixture.test") || validArchiveHome(PanelPlesk, "/var/www/vhosts/other.test", "fixtureacct", "fixture.test") {
		t.Error("the old home of a Plesk website")
	}
	for panel, want := range map[string]string{PanelPlesk: "httpdocs", PanelDirectAdmin: "domains/fixture.test/public_html", PanelCyberPanel: "", "": ""} {
		if got := websiteWas(migrationRecord{Archive: &MigrationArchive{Panel: panel, Domain: "fixture.test"}}); got != want {
			t.Errorf("%s: %q", panel, got)
		}
	}
	if got := websiteWas(migrationRecord{}); got != "" {
		t.Errorf("no backup file: %q", got)
	}
	for was, want := range map[string][]string{"": {".htaccess"}, "httpdocs": {".htaccess"}, "domains/a.test/public_html": {".htaccess", "domains/.htaccess", "domains/a.test/.htaccess"}} {
		if got := aboveWebsite(was); !slices.Equal(got, want) {
			t.Errorf("above %q: %q", was, got)
		}
	}
}
