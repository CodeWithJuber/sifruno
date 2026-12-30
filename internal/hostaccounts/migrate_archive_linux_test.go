//go:build linux

package hostaccounts

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/htaccess"
)

func archiveRecord(t *testing.T, m *migrator, data []byte) migrationRecord {
	t.Helper()
	id := strings.Repeat("d", 32)
	if _, err := m.SaveArchive(context.Background(), id, int64(len(data)), bytes.NewReader(data), nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(filepath.Join(m.mail, id, archiveName))
	if err != nil || info.Mode().Perm() != 0600 || info.Size() != int64(len(data)) {
		t.Fatalf("the kept file: %v %v", info, err)
	}
	return migrationRecord{ID: id, Via: ViaArchive, CreatedAt: time.Now().UTC(), Archive: &MigrationArchive{User: "fixtureacct", Domain: "fixture.test", Databases: []string{"fixtureacct_wp"}, Bytes: int64(len(data)), Home: "/home/fixtureacct"}}
}

// A backup file's home is staged as root, in the root-only staging folder,
// and reaches the site's home through cp as the site's user, as an SSH
// copy's does; no ssh or rsync runs, and mail stays out.
func TestArchiveFilesStageTheBackupsHome(t *testing.T) {
	m, f, _ := testMigrator(t)
	data := fixtureArchive(t, "cpmove-fixtureacct", map[string]string{
		"homedir/public_html/wp-config.php": "<?php define('DB_NAME', 'fixtureacct_wp');",
		"homedir/public_html/.htaccess":     "RewriteEngine On\nRewriteRule ^old$ /new [R=301,L]\n",
	})
	rec := archiveRecord(t, m, data)
	r := engineRecord(filepath.Dir(m.e.dir))
	l := backupLeftover{Op: strings.Repeat("1", 32)}
	got, err := m.Files(context.Background(), rec, "/home/fixtureacct", r, 1, l, noProtection(t))
	if err != nil || !got.WordPress {
		t.Fatalf("files: %+v %v", got, err)
	}
	var cp *ranCommand
	for i := range f.ran {
		switch f.ran[i].path {
		case rsyncPath, sshPath:
			t.Fatalf("%s ran for a backup file", f.ran[i].path)
		case cpPath:
			cp = &f.ran[i]
		}
	}
	if cp == nil || cp.uid != 20000 || cp.gid != 20000 {
		t.Fatalf("cp: %+v", cp)
	}
	staged := filepath.Join(m.e.stage, l.Op, "files")
	if b, err := os.ReadFile(filepath.Join(staged, "public_html", "index.php")); err != nil || string(b) != "<?php echo 1;\n" {
		t.Fatalf("index.php: %q %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(staged, "mail")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("mail was staged")
	}
	if _, err := os.Lstat(filepath.Join(staged, "mysql")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a dump was staged with the home")
	}
}

// A backup file's links that stay inside the home reach the site as links,
// a link to a folder in public_html included, and the tier check does not
// refuse them. One that leaves the home stops the files step before cp
// runs, as the plan stops it first.
func TestArchiveFilesCarryTheHomesLinks(t *testing.T) {
	m, f, _ := testMigrator(t)
	rec := archiveRecord(t, m, fixtureArchiveLinks(t, "cpmove-fixtureacct", map[string]string{
		"homedir/public_html/assets/img/logo.png": "png",
		"homedir/public_html/.htaccess":           "RewriteEngine On\nRewriteRule ^old$ /new [R=301,L]\n",
		"homedir/notes.txt":                       "notes\n",
	}, map[string]string{"homedir/public_html/images": "assets/img", "homedir/public_html/notes.txt": "../notes.txt", "homedir/data": "public_html/assets"}))
	r := engineRecord(filepath.Dir(m.e.dir))
	l := backupLeftover{Op: strings.Repeat("1", 32)}
	if _, err := m.Files(context.Background(), rec, "/home/fixtureacct", r, 1, l, noProtection(t)); err != nil {
		t.Fatalf("files: %v", err)
	}
	staged := filepath.Join(m.e.stage, l.Op, "files")
	for name, want := range map[string]string{"public_html/images": "assets/img", "public_html/notes.txt": "../notes.txt", "data": "public_html/assets"} {
		if target, err := os.Readlink(filepath.Join(staged, name)); err != nil || target != want {
			t.Errorf("%s: %q %v", name, target, err)
		}
	}
	if !slices.ContainsFunc(f.ran, func(c ranCommand) bool { return c.path == cpPath }) {
		t.Fatal("cp did not run")
	}

	m, f, _ = testMigrator(t)
	rec = archiveRecord(t, m, fixtureArchiveLinks(t, "cpmove-fixtureacct", nil, map[string]string{"homedir/public_html/etc": "/etc"}))
	var failed *MigrationError
	if _, err := m.Files(context.Background(), rec, "/home/fixtureacct", engineRecord(filepath.Dir(m.e.dir)), 1, l, noProtection(t)); !errors.As(err, &failed) || failed.Step != "source" || !strings.Contains(failed.Detail, "public_html/etc") {
		t.Fatalf("a link to /etc: %v", err)
	}
	if slices.ContainsFunc(f.ran, func(c ranCommand) bool { return c.path == cpPath }) {
		t.Fatal("cp ran for a file with a link out of the home")
	}
}

// Links outside public_html that lead out of the home are left out of a
// backup file's move: the files step takes out of what it staged those the
// read made, and the rest of the home moves, links inside it included.
func TestArchiveFilesLeaveOutAppLinks(t *testing.T) {
	m, f, _ := testMigrator(t)
	links := map[string]string{"homedir/public_html/images": "assets/img"}
	for name, target := range cloudLinuxLinks {
		links["homedir/"+name] = target
	}
	rec := archiveRecord(t, m, fixtureArchiveLinks(t, "cpmove-fixtureacct", map[string]string{
		"homedir/public_html/assets/img/logo.png": "png", "homedir/virtualenv/app/3.9/lib/site.py": "x", "homedir/virtualenv/app/3.9/bin/activate": "x",
	}, links))
	l := backupLeftover{Op: strings.Repeat("5", 32)}
	if _, err := m.Files(context.Background(), rec, "/home/fixtureacct", engineRecord(filepath.Dir(m.e.dir)), 1, l, noProtection(t)); err != nil {
		t.Fatalf("files: %v", err)
	}
	staged := filepath.Join(m.e.stage, l.Op, "files")
	for _, name := range []string{"virtualenv/app/3.9/bin/python", "virtualenv/app/3.9/bin/python3", "nodevenv/app/14/bin/node"} {
		if _, err := os.Lstat(filepath.Join(staged, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s was staged: %v", name, err)
		}
	}
	for name, want := range map[string]string{"virtualenv/app/3.9/lib64": "lib", "public_html/images": "assets/img"} {
		if target, err := os.Readlink(filepath.Join(staged, name)); err != nil || target != want {
			t.Errorf("%s: %q %v", name, target, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(staged, "virtualenv/app/3.9/bin/activate")); err != nil {
		t.Errorf("the app's own files: %v", err)
	}
	if !slices.ContainsFunc(f.ran, func(c ranCommand) bool { return c.path == cpPath }) {
		t.Fatal("cp did not run")
	}
}

func TestArchivePreflightStagesOnlyHtaccess(t *testing.T) {
	m, _, _ := testMigrator(t)
	rec := archiveRecord(t, m, fixtureArchive(t, "cpmove-fixtureacct", map[string]string{
		"homedir/public_html/staff/.htaccess": "AuthType Basic\nAuthName \"Staff\"\nAuthUserFile /home/fixtureacct/.htpasswds/public_html/staff/passwd\nRequire valid-user\n",
		"homedir/public_html/.user.ini":       "auto_prepend_file = '/home/fixtureacct/public_html/wordfence-waf.php'\n",
		"homedir/public_html/staff/.user.ini": "auto_prepend_file = '/home/fixtureacct/public_html/x.php'\n",
	}))
	l := backupLeftover{Op: strings.Repeat("3", 32)}
	site, home, err := m.Preflight(context.Background(), rec, "/home/fixtureacct", l)
	if err != nil || home || site.Verdict != htaccess.VerdictCompat {
		t.Fatalf("preflight: %+v %v %v", site, home, err)
	}
	// The document root's .user.ini is staged too, and no other.
	if len(site.UserINI) != 1 || site.UserINI[0].File != ".user.ini" {
		t.Fatalf(".user.ini warnings %+v", site.UserINI)
	}
	if _, err := os.Lstat(filepath.Join(m.e.stage, l.Op, "htaccess", "public_html", "staff", ".user.ini")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the tier check staged a folder's .user.ini")
	}
	if _, err := os.Lstat(filepath.Join(m.e.stage, l.Op, "htaccess", "public_html", "index.php")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the tier check staged more than .htaccess files")
	}
}

func TestArchiveDatabaseLoadsTheBackupsDump(t *testing.T) {
	m, f, _ := testMigrator(t)
	rec := archiveRecord(t, m, fixtureArchive(t, "cpmove-fixtureacct", nil))
	r := engineRecord(filepath.Dir(m.e.dir))
	l := backupLeftover{Op: strings.Repeat("6", 32), Users: map[string]string{"fixtureacct_wp": "sifruno_rst_0123456789abcdef"}}
	var staged string
	run := f.run
	m.e.run = func(ctx context.Context, c backupCommand) ([]byte, int, error) {
		if c.path == mariadbPath && c.uid != 0 {
			b, _ := os.ReadFile(m.e.stage + "/" + l.Op + "/db/fixtureacct_wp.sql")
			staged = string(b)
		}
		if c.path == sshPath || c.path == rsyncPath {
			t.Fatalf("%s ran for a backup file", c.path)
		}
		return run(ctx, c)
	}
	got, err := m.Database(context.Background(), rec, "fixtureacct_wp", "fixtureacct_wp", r, l)
	if err != nil || len(got.Tables) == 0 || got.Tables[0].Source != got.Tables[0].Copy {
		t.Fatalf("database: %+v %v", got, err)
	}
	if staged != "CREATE TABLE t (id int);\n" {
		t.Fatalf("the import read %q", staged)
	}
	// A dump that made a trigger is refused once loaded, as the SSH path
	// refuses one before its dump; the job's undo drops the database.
	f.localObjects = "trigger\n"
	var failed *MigrationError
	if _, err := m.Database(context.Background(), rec, "fixtureacct_wp", "fixtureacct_wp", r, backupLeftover{Op: strings.Repeat("5", 32), Users: l.Users}); !errors.As(err, &failed) || failed.Step != "database_objects" ||
		failed.Detail != "The database fixtureacct_wp in the backup file has triggers. This version does not copy them: they run as a named MariaDB user, and it copies tables and rows only." {
		t.Fatalf("a trigger in the dump: %v %+v", err, failed)
	}
	f.localObjects = ""
	l.Op = strings.Repeat("7", 32)
	if _, err := m.Database(context.Background(), rec, "fixtureacct_shop", "fixtureacct_shop", r, backupLeftover{Op: l.Op, Users: map[string]string{"fixtureacct_shop": "sifruno_rst_0123456789abcdef"}}); !errors.As(err, &failed) || failed.Step != "database" {
		t.Fatalf("a dump the file does not hold: %v", err)
	}
}

func TestSaveArchiveKeepsNothingOfAShortUpload(t *testing.T) {
	m, _, _ := testMigrator(t)
	data := fixtureArchive(t, "cpmove-fixtureacct", nil)
	id := strings.Repeat("e", 32)
	var failed *MigrationError
	if _, err := m.SaveArchive(context.Background(), id, int64(len(data))+10, bytes.NewReader(data), nil); !errors.As(err, &failed) || failed.Step != "archive" {
		t.Fatalf("short upload: %v", err)
	}
}

// The file of a website's move lies beside the broker's state, which an update
// and a rollback copy whole (TestMailFileIsInNoKeptCopy). It is gone when the
// migration's end is answered, also while much mail of another one is deleted.
func TestArchiveIsNotInTheState(t *testing.T) {
	m, _, _ := testMigrator(t)
	rec := archiveRecord(t, m, fixtureArchive(t, "cpmove-fixtureacct", nil))
	if left, _ := os.ReadDir(m.dir); len(left) != 0 {
		t.Error("in the state: ", left)
	}
	if ids, err := m.Folders(); err != nil || !slices.Equal(ids, []string{rec.ID}) {
		t.Error(ids, err)
	}
	m.clearing.Lock()
	err := m.Forget(rec.ID)
	left, _ := os.ReadDir(filepath.Join(m.mail, mailForgotten+rec.ID))
	m.clearing.Unlock()
	if err != nil || len(left) != 0 {
		t.Error("at the answer: ", left, err)
	}
	if _, err := m.ReadArchive(context.Background(), rec); err != ErrUnavailable {
		t.Error("read after the end: ", err)
	}
	if left := unpackedFolders(m); len(left) != 0 {
		t.Error("left behind: ", left)
	}
}

// A broker before this one kept the file in the state. Its move goes on after
// the update, and its end deletes the file there.
func TestArchiveFromBeforeTheUpdate(t *testing.T) {
	m, _, _ := testMigrator(t)
	rec := archiveRecord(t, m, fixtureArchive(t, "cpmove-fixtureacct", nil))
	if err := errors.Join(m.prepareDir(), os.Rename(filepath.Join(m.mail, rec.ID), filepath.Join(m.dir, rec.ID))); err != nil {
		t.Fatal(err)
	}
	if ids, err := m.Folders(); err != nil || !slices.Equal(ids, []string{rec.ID}) {
		t.Error(ids, err)
	}
	a, err := m.ReadArchive(context.Background(), rec)
	if err != nil || a.Site.Account != "fixtureacct" {
		t.Errorf("%+v %v", a, err)
	}
	if err := m.Forget(rec.ID); err != nil {
		t.Error(err)
	}
	for _, dir := range []string{m.dir, m.mail} {
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Error("left behind: ", dir, left)
		}
	}
}

// The next file is uploaded right after the end of a move. The room that one
// took counts for it, although what it left is deleted beside the answer.
func TestArchiveWaitsForTheRoomOfTheOneBefore(t *testing.T) {
	m, _, _ := testMigrator(t)
	left := filepath.Join(m.mail, mailForgotten+strings.Repeat("a", 32))
	if err := os.MkdirAll(filepath.Join(left, "mail"), 0700); err != nil {
		t.Fatal(err)
	}
	m.e.space = func(string) (uint64, uint64, uint64, error) {
		if _, err := os.Lstat(left); err == nil {
			return 0, 100 << 30, 4096, nil
		}
		return 90 << 30, 100 << 30, 4096, nil
	}
	archiveRecord(t, m, fixtureArchive(t, "cpmove-fixtureacct", nil))
}

// A DirectAdmin backup's website is staged as the home's public_html, with
// the old path a link to it, and its dump is the one the database step loads.
func TestArchiveFilesStageADirectAdminBackup(t *testing.T) {
	m, f, _ := testMigrator(t)
	rec := archiveRecord(t, m, directAdminArchive(t, nil))
	l := backupLeftover{Op: strings.Repeat("6", 32)}
	if _, err := m.Files(context.Background(), rec, "/home/fixtureacct", engineRecord(filepath.Dir(m.e.dir)), 1, l, noProtection(t)); err != nil {
		t.Fatalf("files: %v", err)
	}
	staged := filepath.Join(m.e.stage, l.Op, "files")
	if b, err := os.ReadFile(filepath.Join(staged, "public_html", "index.php")); err != nil || string(b) != "<?php echo 1;\n" {
		t.Fatalf("index.php: %q %v", b, err)
	}
	if target, err := os.Readlink(filepath.Join(staged, "domains/fixture.test/public_html")); err != nil || target != "../../public_html" {
		t.Fatalf("the old path: %q %v", target, err)
	}
	if !slices.ContainsFunc(f.ran, func(c ranCommand) bool { return c.path == cpPath }) {
		t.Fatal("cp did not run")
	}
	stage := t.TempDir()
	if err := os.Mkdir(filepath.Join(stage, "db"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.archiveDump(context.Background(), rec, stage, "fixtureacct_wp"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(stage, "db", "fixtureacct_wp.sql")); err != nil || string(b) != "CREATE TABLE t (id int);\n" {
		t.Fatalf("dump: %q %v", b, err)
	}
}

// An .htaccess above where a DirectAdmin website was is not lost without a
// word: the plan's check and the files step refuse it, as one in a cPanel
// home.
func TestDirectAdminHtaccessAboveTheWebsiteIsSeen(t *testing.T) {
	for _, name := range []string{"domains/fixture.test/.htaccess", "domains/.htaccess"} {
		m, _, _ := testMigrator(t)
		rec := archiveRecord(t, m, directAdminArchive(t, map[string]string{name: "Require ip 192.0.2.1\n"}))
		rec.Archive.Panel = PanelDirectAdmin
		_, above, err := m.Preflight(context.Background(), rec, "/home/fixtureacct", backupLeftover{Op: strings.Repeat("7", 32)})
		if err != nil || !above {
			t.Fatalf("%s: the plan's check: %v %v", name, above, err)
		}
		_, err = m.Files(context.Background(), rec, "/home/fixtureacct", engineRecord(filepath.Dir(m.e.dir)), 1, backupLeftover{Op: strings.Repeat("8", 32)}, noProtection(t))
		var failed *MigrationError
		if !errors.As(err, &failed) || failed.Step != "tier" {
			t.Fatalf("%s: the files step: %v", name, err)
		}
	}
	m, _, _ := testMigrator(t)
	rec := archiveRecord(t, m, directAdminArchive(t, nil))
	rec.Archive.Panel = PanelDirectAdmin
	if _, above, err := m.Preflight(context.Background(), rec, "/home/fixtureacct", backupLeftover{Op: strings.Repeat("9", 32)}); err != nil || above {
		t.Fatalf("a backup with none: %v %v", above, err)
	}
}

// AuthUserFile names the website by its old path, which is a link here.
func TestDirectAdminPasswordFileUnderTheOldPath(t *testing.T) {
	m, _, _ := testMigrator(t)
	rec := archiveRecord(t, m, directAdminArchive(t, map[string]string{
		"domains/fixture.test/public_html/private/.htaccess": "AuthType Basic\nAuthName \"Staff\"\nAuthUserFile /home/fixtureacct/domains/fixture.test/public_html/private/.htpasswd\nRequire valid-user\n",
		"domains/fixture.test/public_html/private/.htpasswd": "u:$apr1$abcdefgh$0123456789012345678901\n",
		"domains/fixture.test/public_html/a/.htaccess":       "",
	}))
	rec.Archive.Panel = PanelDirectAdmin
	var got SiteProtection
	_, err := m.Files(context.Background(), rec, "/home/fixtureacct", engineRecord(filepath.Dir(m.e.dir)), 1, backupLeftover{Op: strings.Repeat("a", 32)}, func(p SiteProtection) error { got = p; return nil })
	if err != nil {
		t.Fatalf("files: %v", err)
	}
	if len(got.Users) != 1 {
		t.Fatalf("protection: %+v", got)
	}
}

// A CyberPanel backup's home is the account's home, its WordPress
// database's dump is the one under the old name, and the staged
// wp-config.php names the new one.
func TestArchiveFilesStageACyberPanelBackup(t *testing.T) {
	m, _, _ := testMigrator(t)
	rec := archiveRecord(t, m, cyberArchive(t, nil))
	name := "fixtureacct_" + cyberDatabase
	rec.Archive.Panel, rec.Archive.Home, rec.Archive.Databases = PanelCyberPanel, "/home/fixture.test", []string{name}
	rec.Archive.WordPress = &ArchiveWordPress{Source: cyberDatabase, Database: name, User: name}
	l := backupLeftover{Op: strings.Repeat("b", 32)}
	if _, err := m.Files(context.Background(), rec, rec.Archive.Home, engineRecord(filepath.Dir(m.e.dir)), 1, l, noProtection(t)); err != nil {
		t.Fatalf("files: %v", err)
	}
	config, err := os.ReadFile(filepath.Join(m.e.stage, l.Op, "files", "public_html", "wp-config.php"))
	if err != nil || !strings.Contains(string(config), "'DB_NAME', '"+name+"'") || !strings.Contains(string(config), "'DB_USER', '"+name+"'") {
		t.Fatalf("wp-config.php: %q %v", config, err)
	}
	stage := t.TempDir()
	if err := os.Mkdir(filepath.Join(stage, "db"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.archiveDump(context.Background(), rec, stage, name); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(stage, "db", name+".sql")); err != nil || string(b) != "CREATE TABLE t (id int);\n" {
		t.Fatalf("dump: %q %v", b, err)
	}
}

// A Plesk backup's website is staged as the home's public_html with the old
// name a link to it, the folders beside it where they were; its
// wp-config.php names the new database, and a password file is found by the
// path the old server gave it.
func TestArchiveFilesStageAPleskBackup(t *testing.T) {
	m, _, _ := testMigrator(t)
	rec := archiveRecord(t, m, pleskArchive(t, map[string]string{
		"private/": "", "private/x": "x", "logs/": "", "logs/access_log": "x",
		"httpdocs/staff/": "", "httpdocs/staff/.htaccess": "AuthType Basic\nAuthName \"Staff\"\nAuthUserFile /var/www/vhosts/fixture.test/httpdocs/staff/.htpasswd\nRequire valid-user\n",
		"httpdocs/staff/.htpasswd": "u:$apr1$abcdefgh$0123456789012345678901\n",
	}))
	name := "fixtureacct_wp_x7"
	rec.Archive.Panel, rec.Archive.Home, rec.Archive.Databases = PanelPlesk, "/var/www/vhosts/fixture.test", []string{name}
	rec.Archive.WordPress = &ArchiveWordPress{Source: "wp_x7", Database: name, User: "fixtureacct_wpuser"}
	l := backupLeftover{Op: strings.Repeat("c", 32)}
	var got SiteProtection
	if _, err := m.Files(context.Background(), rec, rec.Archive.Home, engineRecord(filepath.Dir(m.e.dir)), 1, l, func(p SiteProtection) error { got = p; return nil }); err != nil {
		t.Fatalf("files: %v", err)
	}
	if len(got.Users) != 1 {
		t.Fatalf("protection: %+v", got)
	}
	staged := filepath.Join(m.e.stage, l.Op, "files")
	if b, err := os.ReadFile(filepath.Join(staged, "public_html", "index.php")); err != nil || string(b) != "<?php echo 1;\n" {
		t.Fatalf("index.php: %q %v", b, err)
	}
	if target, err := os.Readlink(filepath.Join(staged, "httpdocs")); err != nil || target != "public_html" {
		t.Fatalf("the old path: %q %v", target, err)
	}
	if b, err := os.ReadFile(filepath.Join(staged, "private", "x")); err != nil || string(b) != "x" {
		t.Fatalf("a folder beside the website: %q %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(staged, "logs")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("logs: %v", err)
	}
	config, err := os.ReadFile(filepath.Join(staged, "public_html", "wp-config.php"))
	if err != nil || !strings.Contains(string(config), "'DB_NAME', '"+name+"'") || !strings.Contains(string(config), "'DB_USER', 'fixtureacct_wpuser'") {
		t.Fatalf("wp-config.php: %q %v", config, err)
	}
	stage := t.TempDir()
	if err := os.Mkdir(filepath.Join(stage, "db"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.archiveDump(context.Background(), rec, stage, name); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(stage, "db", name+".sql")); err != nil || string(b) != "CREATE TABLE t (id int);\n" {
		t.Fatalf("dump: %q %v", b, err)
	}
}

// Rules in the subscription's folder, above httpdocs, are not lost without a
// word.
func TestPleskHtaccessAboveTheWebsiteIsSeen(t *testing.T) {
	m, _, _ := testMigrator(t)
	rec := archiveRecord(t, m, pleskArchive(t, map[string]string{".htaccess": "Require ip 192.0.2.1\n"}))
	rec.Archive.Panel, rec.Archive.Home = PanelPlesk, "/var/www/vhosts/fixture.test"
	if _, above, err := m.Preflight(context.Background(), rec, rec.Archive.Home, backupLeftover{Op: strings.Repeat("d", 32)}); err != nil || !above {
		t.Fatalf("the plan's check: %v %v", above, err)
	}
}

// The database has the account's prefix already and its user has not: the
// record says that the user is renamed, and the staged wp-config.php names it.
func TestArchiveFilesNameAUserRenamedAlone(t *testing.T) {
	s, _, _ := migrateStore(t)
	data := pleskArchive(t, map[string]string{"httpdocs/wp-config.php": "<?php\ndefine('DB_NAME', 'fixtureacct_wp');\ndefine('DB_USER', 'wpuser');\ndefine('DB_PASSWORD', 'fixture-only');\ndefine('DB_HOST', 'localhost');\n"},
		`<database name="wp_x7" type="mysql"/>`, `<database name="fixtureacct_wp" type="mysql"><content><cid path="databases/wp_x7"><content-file>backup_sqldump_2612291730.tzst</content-file></cid></content></database>`)
	up, err := openArchive(t, s, data)
	if err != nil {
		t.Fatal(err)
	}
	want := ArchiveWordPress{Source: "fixtureacct_wp", Database: "fixtureacct_wp", User: "fixtureacct_wpuser"}
	if up.Archive.WordPress == nil || *up.Archive.WordPress != want {
		t.Fatalf("rename: %+v", up.Archive.WordPress)
	}
	if _, err := s.planMigration(context.Background(), up.ID, MigrationPlanInput{Username: "fixtureacct", Reason: "x"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	m, _, _ := testMigrator(t)
	rec := archiveRecord(t, m, data)
	rec.Archive = up.Archive
	l := backupLeftover{Op: strings.Repeat("d", 32)}
	if _, err := m.Files(context.Background(), rec, rec.Archive.Home, engineRecord(filepath.Dir(m.e.dir)), 1, l, noProtection(t)); err != nil {
		t.Fatalf("files: %v", err)
	}
	config, err := os.ReadFile(filepath.Join(m.e.stage, l.Op, "files", "public_html", "wp-config.php"))
	if err != nil || !strings.Contains(string(config), "'DB_NAME', 'fixtureacct_wp'") || !strings.Contains(string(config), "'DB_USER', 'fixtureacct_wpuser'") {
		t.Fatalf("wp-config.php: %q %v", config, err)
	}
}
