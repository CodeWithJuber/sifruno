package hostaccounts

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/cpmove"
	"sifruno/internal/dabackup"
)

// directAdminArchive is a synthetic DirectAdmin user backup of the store's
// fixture account, in the layout internal/dabackup describes. A name that
// ends in "/" is a folder.
func directAdminArchive(t *testing.T, extra map[string]string) []byte {
	t.Helper()
	files := map[string]string{
		"backup/user.conf":                             "username=fixtureacct\ndomain=fixture.test\n",
		"backup/fixtureacct_wp.sql":                    "CREATE TABLE t (id int);\n",
		"backup/fixtureacct_wp.conf":                   "fixtureacct_wpu=passwd=%2A" + strings.Repeat("AB", 20) + "\n",
		"backup/crontab.conf":                          "1=*/5 * * * * php /home/fixtureacct/domains/fixture.test/public_html/cron.php\n",
		"domains/fixture.test/public_html/":            "",
		"domains/fixture.test/public_html/index.php":   "<?php echo 1;\n",
		"domains/fixture.test/public_html/.htaccess":   "RewriteEngine On\nRewriteRule ^old$ /new [R=301,L]\n",
		"domains/fixture.test/public_html/a/.htaccess": "php_value memory_limit 64M\n",
	}
	for k, v := range extra {
		files[k] = v
	}
	return directAdminTar(t, files)
}

// directAdminTar writes the files in name order; a name that ends in "/" is
// a folder.
func directAdminTar(t *testing.T, files map[string]string) []byte {
	t.Helper()
	names := make([]string, 0, len(files))
	for k := range files {
		names = append(names, k)
	}
	slices.Sort(names)
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	tw := tar.NewWriter(z)
	for _, name := range names {
		kind := byte(tar.TypeReg)
		if strings.HasSuffix(name, "/") {
			kind = tar.TypeDir
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(files[name])), Typeflag: kind}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if tw.Close() != nil || z.Close() != nil {
		t.Fatal("archive")
	}
	return b.Bytes()
}

// A DirectAdmin backup takes the same move as a cPanel one, and the record
// says which it was, so no note speaks of cPanel.
func TestDirectAdminArchiveMigration(t *testing.T) {
	s, f, _ := migrateStore(t)
	ctx := context.Background()
	m, err := openArchive(t, s, directAdminArchive(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if m.Archive == nil || m.Archive.Panel != PanelDirectAdmin || m.Archive.User != "fixtureacct" || m.Archive.Domain != "fixture.test" || m.Archive.Home != "/home/fixtureacct" || !slices.Equal(m.Archive.Databases, []string{"fixtureacct_wp"}) {
		t.Fatalf("migration = %+v", m.Archive)
	}
	plan, err := s.planMigration(ctx, m.ID, MigrationPlanInput{Username: "fixtureacct", Reason: "x"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Tier != "native" || len(plan.Cron) != 1 || len(plan.Users) != 1 || plan.Users[0].Hash == "" || !slices.Equal(plan.Databases[0].Users, []string{"fixtureacct_wpu"}) {
		t.Fatalf("plan = %+v", plan)
	}
	for _, item := range plan.NotCarried {
		if strings.Contains(item.Text, "cPanel") {
			t.Errorf("a DirectAdmin plan speaks of cPanel: %s", item.Text)
		}
	}
	a := createFixture(t, s)
	if _, err := s.migrateFiles(ctx, a.ID, MigrateFilesInput{Migration: m.ID, ExpectedRevision: a.Revision, Reason: "x"}, "test operator"); err != nil {
		t.Fatalf("files: %v %v", err, f.files)
	}
	if _, err := s.migrateDatabase(ctx, a.ID, MigrateDatabaseInput{Migration: m.ID, Database: "fixtureacct_wp", ExpectedRevision: a.Revision, Reason: "x"}, "test operator"); err != nil {
		t.Fatal(err)
	}
}

// What the panel says about a file it cannot use: ASCII, within what it
// shows, and naming both kinds when the file is neither.
func TestArchiveFailureNamesBothKinds(t *testing.T) {
	for _, err := range []error{dabackup.ErrNotDirectAdmin, cpmove.ErrNotCPMove, cpmove.ErrArchive, &dabackup.Refusal{Text: "why"}} {
		// A backup that was read and is not moved has a step of its own, so
		// the panel does not say to check that the file is whole.
		var refusal *dabackup.Refusal
		step := "archive"
		if errors.As(err, &refusal) {
			step = "archive_refused"
		}
		var failed *MigrationError
		if !errors.As(archiveFailure(err), &failed) || failed.Step != step || len(failed.Detail) > 512 {
			t.Errorf("%v: %+v", err, failed)
		}
	}
	var failed *MigrationError
	hard := &cpmove.HardLinkError{Name: "public_html/" + strings.Repeat("d", 200) + "/.htaccess"}
	if !errors.As(archiveFailure(hard), &failed) || failed.Step != "archive_refused" || !strings.Contains(failed.Detail, "(hard link)") || len(failed.Detail) > 512 {
		t.Errorf("a hard link to rules: %+v", failed)
	}
	if !errors.As(archiveFailure(cpmove.ErrNotCPMove), &failed) || !strings.Contains(failed.Detail, "cPanel") || !strings.Contains(failed.Detail, "DirectAdmin") {
		t.Errorf("unknown file: %v", failed)
	}
	bad := &MigrationArchive{User: "fixtureacct", Domain: "fixture.test", Bytes: 1, Home: "/home/fixtureacct", Panel: "plesk"}
	if validArchive(bad) {
		t.Error("a record with an unknown panel passed")
	}
}
