//go:build linux

package hostaccounts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// realDatabase backs up and restores with a real MariaDB, restic and cp
// staying fakes. It needs a throwaway server of its own, named by its
// socket, where root signs in without a password; see the README's Backups.
type realDatabase struct {
	t      *testing.T
	e      *resticEngine
	r      record
	socket string
	// kept is the dump folder as restic took it, by file name.
	kept map[string]string
	// cnf is each option file a client signed in with.
	cnf []string
	// during runs while a client loads a file as the site user.
	during func()
}

func newRealDatabase(t *testing.T) *realDatabase {
	t.Helper()
	socket := os.Getenv("SIFRUNO_TEST_MARIADB_SOCKET")
	if socket == "" {
		t.Skip("set SIFRUNO_TEST_MARIADB_SOCKET to the socket of a throwaway MariaDB")
	}
	e, tools, _ := testEngine(t)
	d := &realDatabase{t: t, e: e, r: engineRecord(filepath.Dir(e.dir)), socket: socket}
	tools.snapshots = restoreSnapshots(d.r, e.dir)
	e.run = func(ctx context.Context, c backupCommand) ([]byte, int, error) {
		if c.path == resticPath && c.args[8] == "backup" {
			d.kept = map[string]string{}
			entries, _ := os.ReadDir(dumpDir(e.dir, d.r.Account.ID))
			for _, entry := range entries {
				b, _ := os.ReadFile(filepath.Join(dumpDir(e.dir, d.r.Account.ID), entry.Name()))
				d.kept[entry.Name()] = string(b)
			}
		}
		if c.path != mariadbPath && c.path != mariadbDumpPath {
			tools.restored = d.kept
			return tools.run(ctx, c)
		}
		args := slices.Clone(c.args)
		for i, a := range args {
			if cnf, ok := strings.CutPrefix(a, "--defaults-file="); ok {
				b, _ := os.ReadFile(cnf)
				d.cnf = append(d.cnf, string(b))
				own := filepath.Join(t.TempDir(), "client.cnf")
				os.WriteFile(own, []byte(strings.ReplaceAll(string(b), mariadbSocket, socket)), 0600)
				args[i] = "--defaults-file=" + own
				if d.during != nil {
					d.during()
				}
			} else if a == "--socket="+mariadbSocket {
				args[i] = "--socket=" + socket
			}
		}
		c.args, c.dir, c.uid, c.gid = args, "/", 0, 0
		return runBackupCommand(ctx, c)
	}
	d.reset()
	t.Cleanup(d.reset)
	return d
}

func (d *realDatabase) sql(sql string) string {
	d.t.Helper()
	out, code, err := d.e.rootSQL(context.Background(), sql)
	if err != nil || code != 0 {
		d.t.Fatalf("%s\n%s %v", sql, out, err)
	}
	return string(out)
}

func (d *realDatabase) reset() {
	d.sql("DROP DATABASE IF EXISTS fixtureacct_wp; DROP DATABASE IF EXISTS fixtureacct_two; DROP USER IF EXISTS 'fixtureacct_app'@'localhost', 'fixtureacct_ro'@'localhost', 'other_app'@'localhost';")
}

// load runs a script as a client in this character set would.
func (d *realDatabase) load(charset, db, script string) {
	d.t.Helper()
	out, code, err := d.e.run(context.Background(), backupCommand{path: mariadbPath, dir: "/", limit: time.Minute,
		args:  []string{"--no-defaults", "--socket=" + d.socket, "--user=root", "--batch", "--default-character-set=" + charset, "--comments", db},
		stdin: strings.NewReader(script)})
	if err != nil || code != 0 {
		d.t.Fatalf("load: %s %v", out, err)
	}
}

// objects is every definition in the database, the DEFINER replaced by its
// name, as MariaDB prints them.
func (d *realDatabase) objects(db string) (map[string]databaseObject, map[string]string) {
	d.t.Helper()
	items, err := d.e.readObjects(context.Background(), db)
	if err != nil {
		d.t.Fatal(errorDetail(err))
	}
	all := map[string]databaseObject{}
	for _, o := range items {
		all[o.label()] = o
	}
	definers := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(d.sql("SELECT 'view', TABLE_NAME, DEFINER FROM information_schema.VIEWS WHERE TABLE_SCHEMA='"+db+"' UNION ALL SELECT 'trigger', TRIGGER_NAME, DEFINER FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA='"+db+"' UNION ALL SELECT LOWER(ROUTINE_TYPE), ROUTINE_NAME, DEFINER FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA='"+db+"' UNION ALL SELECT 'event', EVENT_NAME, DEFINER FROM information_schema.EVENTS WHERE EVENT_SCHEMA='"+db+"'")), "\n") {
		if f := strings.Split(line, "\t"); len(f) == 3 {
			definers[objectName{f[0], f[1]}.label()] = f[2]
		}
	}
	return all, definers
}

func errorDetail(err error) string {
	if err == nil {
		return ""
	}
	var failed *BackupError
	if errors.As(err, &failed) {
		return failed.Step + ": " + failed.Detail
	}
	return err.Error()
}

const fixtureUsers = `CREATE DATABASE fixtureacct_wp CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE USER 'fixtureacct_app'@'localhost' IDENTIFIED BY 'site-password' WITH MAX_USER_CONNECTIONS 20;
GRANT ALL PRIVILEGES ON ` + "`fixtureacct\\_wp`" + `.* TO 'fixtureacct_app'@'localhost';
CREATE USER 'fixtureacct_ro'@'localhost' IDENTIFIED BY 'read-password';
GRANT SELECT ON ` + "`fixtureacct\\_wp`" + `.* TO 'fixtureacct_ro'@'localhost';
CREATE USER 'other_app'@'localhost' IDENTIFIED BY 'other-password';
`

// Text a tenant can write that breaks a naive dump: the delimiter inside a
// body (mariadb-dump 10.11 never returns from it), comments in a trigger, a
// routine that ends in a comment, a DEFINER in a string, names that need
// quoting, views that read views named after them, two triggers on one
// event, and another character set.
const fixtureObjects = "CREATE TABLE t (id INT PRIMARY KEY AUTO_INCREMENT, name VARCHAR(100) CHARACTER SET utf8mb4);\n" +
	"CREATE TABLE log (id INT PRIMARY KEY AUTO_INCREMENT, msg TEXT CHARACTER SET utf8mb4);\n" +
	"INSERT INTO t(name) VALUES ('one'),('zwei \U0001F600');\n" +
	"DELIMITER //\n" +
	"CREATE FUNCTION f(x INT) RETURNS INT DETERMINISTIC RETURN x*2//\n" +
	"CREATE DEFINER='gone'@'%' TRIGGER trg_b AFTER INSERT ON t FOR EACH ROW BEGIN /* a comment */ INSERT INTO log(msg) VALUES (CONCAT('first ', NEW.name, ' ;; ')); END//\n" +
	"create or replace trigger trg_a after insert on t for each row insert into log(msg) values (CONCAT('second ', CURRENT_USER()))//\n" +
	"CREATE VIEW `z``view é` AS SELECT id, name, f(id) AS twice, 'größe' AS word FROM t//\n" +
	"CREATE SQL SECURITY INVOKER VIEW a_view AS SELECT v.id, v.word COLLATE utf8mb4_bin AS word FROM `z``view é` v JOIN t ON t.id=v.id WHERE v.name <> 'from `never`' WITH CASCADED CHECK OPTION//\n" +
	"CREATE EVENT ev ON SCHEDULE EVERY 1 DAY STARTS '2031-01-01 03:00:00' DISABLE COMMENT 'nächtlich ;;' DO DELETE FROM log WHERE id < 0//\n" +
	"SET sql_mode='ANSI_QUOTES,NO_BACKSLASH_ESCAPES'//\n" +
	"CREATE PROCEDURE quoted() SELECT \"id\", 'back\\' FROM \"t\"//\n" +
	"DELIMITER ;\n"

// fixtureProcedure ends in a comment, which the client itself cannot send.
const fixtureProcedure = "CREATE DEFINER='fixtureacct_app'@'localhost' PROCEDURE p(IN a VARCHAR(20))\nBEGIN\n  /* kept; ;; */\n  INSERT INTO log(msg) VALUES (CONCAT('DEFINER=`root`@`localhost` ;; ', a, '\\\\ \t tab'));\nEND -- the end"

func TestDatabaseObjectsSurviveABackup(t *testing.T) {
	d := newRealDatabase(t)
	ctx := context.Background()
	d.sql(fixtureUsers)
	// The same script once from a latin1 client, whose bytes MariaDB keeps
	// as they came.
	d.load("utf8mb4", "fixtureacct_wp", strings.Replace(fixtureObjects, "CREATE VIEW", "CREATE ALGORITHM=MERGE VIEW", 1))
	d.sql("USE fixtureacct_wp; " + immediate([]byte(fixtureProcedure)) + ";")
	d.load("latin1", "fixtureacct_wp", "CREATE PROCEDURE latin() SELECT 'gr\xf6\xdfe' AS w;\n")
	before, definers := d.objects("fixtureacct_wp")
	if len(before) != 9 || definers[`trigger "trg_b"`] != "gone@%" || definers[`function "f"`] != "root@localhost" {
		t.Fatalf("fixture: %d objects, %v", len(before), definers)
	}
	rows := d.sql("SELECT * FROM fixtureacct_wp.t")
	done := make(chan error, 1)
	go func() {
		_, err := d.e.Backup(ctx, engineTarget(t), d.r, []string{"fixtureacct_wp"})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(errorDetail(err))
		}
	case <-time.After(time.Minute):
		t.Fatal("the backup did not end")
	}
	if len(d.kept) != 2 || strings.Contains(d.kept["fixtureacct_wp.sql"], "VIEW") {
		t.Fatalf("kept %d files; the tables' dump:\n%s", len(d.kept), d.kept["fixtureacct_wp.sql"])
	}
	signIn := d.sql("SELECT User, authentication_string FROM mysql.user WHERE User LIKE 'fixtureacct%' ORDER BY User")
	restore := func(name string) {
		t.Helper()
		in := RestoreInput{ExpectedRevision: 1, Snapshot: strings.Repeat("d", 64), Databases: []string{"fixtureacct_wp"}, Reason: "Restore"}
		l := engineLeftover()
		l.Op = strings.Repeat(name, 32)
		l.secret = strings.Repeat("5", 32)
		l.SignIn = nativePasswordHash(l.secret)
		d.cnf = nil
		if _, err := d.e.Restore(ctx, engineTarget(t), d.r, []string{"fixtureacct", "other"}, in, nil, l); err != nil {
			t.Fatalf("restore: %s", errorDetail(err))
		}
		after, owners := d.objects("fixtureacct_wp")
		if len(after) != len(before) {
			t.Fatalf("%d objects came back of %d", len(after), len(before))
		}
		for label, want := range before {
			got := after[label]
			if string(got.create) != string(want.create) || got.sqlMode != want.sqlMode || got.charset != want.charset || got.collation != want.collation || got.timeZone != want.timeZone {
				t.Errorf("%s came back as\n%s %s %s\nnot\n%s %s %s", label, got.create, got.charset, got.sqlMode, want.create, want.charset, want.sqlMode)
			}
			if owners[label] != "fixtureacct_app@localhost" {
				t.Errorf("%s runs as %s", label, owners[label])
			}
		}
		if got := d.sql("SELECT * FROM fixtureacct_wp.t"); got != rows {
			t.Errorf("rows: %q", got)
		}
		if got := d.sql("SELECT User, authentication_string FROM mysql.user WHERE User LIKE 'fixtureacct%' ORDER BY User"); got != signIn {
			t.Errorf("the website's database passwords changed: %q", got)
		}
		if got := d.sql("SELECT COUNT(*) FROM mysql.global_priv WHERE INSTR(Priv, '" + l.SignIn + "')>0 OR User LIKE 'sifruno\\_rst%'"); got != "0\n" {
			t.Errorf("a temporary way in was left: %s", got)
		}
		if len(d.cnf) != 2 || !strings.Contains(d.cnf[0], "user=sifruno_rst_") || !strings.Contains(d.cnf[1], "user=fixtureacct_app\n") {
			t.Errorf("signed in with %q", d.cnf)
		}
	}
	// Over the live database, with its objects in place, and into an empty
	// one, as on a new server.
	d.sql("DROP TRIGGER fixtureacct_wp.trg_b; INSERT INTO fixtureacct_wp.t(name) VALUES ('later'); DROP VIEW fixtureacct_wp.a_view;")
	restore("a")
	d.sql("DROP DATABASE fixtureacct_wp; CREATE DATABASE fixtureacct_wp CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;")
	restore("c")
	// They work, in order, with the website's own rights.
	d.sql("USE fixtureacct_wp; INSERT INTO t(name) VALUES ('three'); CALL p('x');")
	if got := d.sql("SELECT msg FROM fixtureacct_wp.log ORDER BY id"); !strings.HasPrefix(got, "first three ;; \nsecond fixtureacct_app@localhost\n") {
		t.Errorf("the triggers wrote %q", got)
	}
}

// An objects file that names another DEFINER, or that an administrator
// loads, makes nothing: MariaDB refuses the first and the file itself the
// second.
func TestObjectsFileCannotRaiseRights(t *testing.T) {
	d := newRealDatabase(t)
	ctx := context.Background()
	d.sql(fixtureUsers)
	d.sql("CREATE TABLE fixtureacct_wp.t (a int);")
	if _, err := d.e.Backup(ctx, engineTarget(t), d.r, []string{"fixtureacct_wp"}); err != nil {
		t.Fatal(err)
	}
	evil := databaseObject{objectName: objectName{"procedure", "evil"}, create: []byte("CREATE DEFINER=`root`@`localhost` PROCEDURE `evil`() SELECT * FROM mysql.global_priv"), charset: "utf8mb4", collation: "utf8mb4_unicode_ci"}
	d.kept[objectsName("fixtureacct_wp")] = string(objectsFile([]databaseObject{evil}))
	in := RestoreInput{ExpectedRevision: 1, Snapshot: strings.Repeat("d", 64), Databases: []string{"fixtureacct_wp"}, Reason: "Restore"}
	l := engineLeftover()
	l.secret = strings.Repeat("5", 32)
	l.SignIn = nativePasswordHash(l.secret)
	_, err := d.e.Restore(ctx, engineTarget(t), d.r, nil, in, nil, l)
	var failed *BackupError
	if !errors.As(err, &failed) || failed.Step != "objects" || !strings.Contains(failed.Detail, `procedure "evil": ERROR 1227`) {
		t.Fatalf("another DEFINER: %s", errorDetail(err))
	}
	if got := d.sql("SELECT COUNT(*) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA='fixtureacct_wp'"); got != "0\n" {
		t.Fatalf("%s routines were made", got)
	}
	evil.create = []byte("CREATE PROCEDURE `evil`() SELECT 1")
	out, code, err := d.e.rootSQL(ctx, "USE fixtureacct_wp;\n"+string(objectsFile([]databaseObject{evil})))
	if err != nil || code == 0 || !strings.Contains(string(out), "as the website database user") {
		t.Fatalf("an administrator loaded the file: %d %s", code, out)
	}
}

// An event in a time zone MariaDB has no table for is refused before the
// tables are loaded, as a new server's MariaDB would refuse it afterwards.
func TestObjectsNeedTheTimeZone(t *testing.T) {
	d := newRealDatabase(t)
	ctx := context.Background()
	if d.sql(unknownZonesSQL([]eventZone{{"", "Europe/Berlin"}})) == "" {
		t.Skip("this MariaDB has its time zone tables")
	}
	d.sql(fixtureUsers)
	d.sql("CREATE TABLE fixtureacct_wp.t (a int);")
	if _, err := d.e.Backup(ctx, engineTarget(t), d.r, []string{"fixtureacct_wp"}); err != nil {
		t.Fatal(err)
	}
	d.sql("DROP TABLE fixtureacct_wp.t;")
	event := databaseObject{objectName: objectName{"event", "nightly"}, create: []byte("CREATE EVENT nightly ON SCHEDULE EVERY 1 DAY DO SET @a=1"), charset: "utf8mb4", collation: "utf8mb4_unicode_ci", timeZone: "Europe/Berlin"}
	in := RestoreInput{ExpectedRevision: 1, Snapshot: strings.Repeat("d", 64), Databases: []string{"fixtureacct_wp"}, Reason: "Restore"}
	l := engineLeftover()
	l.secret = strings.Repeat("5", 32)
	l.SignIn = nativePasswordHash(l.secret)
	d.kept[objectsName("fixtureacct_wp")] = string(objectsFile([]databaseObject{event}))
	_, err := d.e.Restore(ctx, engineTarget(t), d.r, nil, in, nil, l)
	if detail := errorDetail(err); !strings.HasPrefix(detail, `objects: The event "nightly" runs in the time zone Europe/Berlin`) {
		t.Fatalf("an unknown time zone: %s", detail)
	}
	if got := d.sql("SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='fixtureacct_wp'"); got != "0\n" {
		t.Fatalf("%s tables were loaded", got)
	}
	// One it knows without them is made.
	event.timeZone = "+02:00"
	d.kept[objectsName("fixtureacct_wp")] = string(objectsFile([]databaseObject{event}))
	l.Op = strings.Repeat("c", 32)
	if _, err := d.e.Restore(ctx, engineTarget(t), d.r, nil, in, nil, l); err != nil {
		t.Fatal(errorDetail(err))
	}
	if got := d.sql("SELECT TIME_ZONE FROM information_schema.EVENTS WHERE EVENT_SCHEMA='fixtureacct_wp'"); got != "+02:00\n" {
		t.Fatalf("the event runs in %s", got)
	}
}

// A password the panel sets while the objects are made is not put back, and
// a broker that stops in between leaves nothing Cleanup does not remove.
func TestObjectsSignInKeepsAChangedPassword(t *testing.T) {
	d := newRealDatabase(t)
	ctx := context.Background()
	d.sql(fixtureUsers)
	l := engineLeftover()
	l.secret = strings.Repeat("5", 32)
	l.SignIn = nativePasswordHash(l.secret)
	own := nativePasswordHash("site-password")
	if got := d.sql(addSignInSQL("fixtureacct_app", own, l.SignIn)); got != changedMark+"\n" {
		t.Fatalf("adding the password: %q", got)
	}
	if _, ok := soleNativeHash([]byte(d.sql(userSignInSQL("fixtureacct_app")))); ok {
		t.Fatal("a user with two passwords must not be used")
	}
	// As the broker's start does after a stop.
	if err := d.e.Cleanup(ctx, l); err != nil {
		t.Fatal(err)
	}
	if hash, ok := soleNativeHash([]byte(d.sql(userSignInSQL("fixtureacct_app")))); !ok || hash != own {
		t.Fatalf("after the cleanup: %q %v", hash, ok)
	}
	d.sql(addSignInSQL("fixtureacct_app", own, l.SignIn))
	d.sql("ALTER USER 'fixtureacct_app'@'localhost' IDENTIFIED BY 'new-password';")
	if got := d.sql(removeSignInSQL("fixtureacct_app", own, l.SignIn)); got != "" {
		t.Fatalf("a stale removal ran: %q", got)
	}
	if err := d.e.Cleanup(ctx, l); err != nil {
		t.Fatal(err)
	}
	if hash, ok := soleNativeHash([]byte(d.sql(userSignInSQL("fixtureacct_app")))); !ok || hash != nativePasswordHash("new-password") {
		t.Fatalf("the new password was lost: %q %v", hash, ok)
	}
	if got := d.sql(addSignInSQL("fixtureacct_app", own, l.SignIn)); got != "" {
		t.Fatalf("a stale password was put back: %q", got)
	}
}

// A server is lost: another one opens its repository with the saved
// password, finds the website by its address and brings it back into an
// account made again under another name, with a real restic and MariaDB.
// SFTP is left out: restic opens the same folder directly.
func TestAnotherServerBringsAWebsiteBack(t *testing.T) {
	restic := os.Getenv("SIFRUNO_TEST_RESTIC")
	if restic == "" {
		t.Skip("set SIFRUNO_TEST_RESTIC to restic's path")
	}
	d := newRealDatabase(t)
	ctx := context.Background()
	repo := t.TempDir()
	mariadb := d.e.run
	real := func(ctx context.Context, c backupCommand) ([]byte, int, error) {
		switch c.path {
		case resticPath:
			c.path, c.args = restic, append([]string{"--repo", repo}, c.args[4:]...)
		case mariadbPath, mariadbDumpPath:
			return mariadb(ctx, c)
		}
		// The test's folders are root's alone, so nothing here can run as
		// the site user.
		c.uid, c.gid = 0, 0
		return runBackupCommand(ctx, c)
	}
	target := engineTarget(t)
	d.sql("DROP DATABASE IF EXISTS olduser_wp; DROP USER IF EXISTS 'olduser_wp'@'localhost', 'fixtureacct_wp'@'localhost';")
	t.Cleanup(func() {
		d.sql("DROP DATABASE IF EXISTS olduser_wp; DROP USER IF EXISTS 'olduser_wp'@'localhost', 'fixtureacct_wp'@'localhost';")
	})

	// The old server.
	was, _, _ := testEngine(t)
	was.run = real
	site := record{Account: Account{ID: strings.Repeat("9", 32), Username: "olduser", Domain: "old.example", Home: filepath.Join(filepath.Dir(was.dir), "home/olduser"), UID: 20001, GID: 20001}}
	public := filepath.Join(site.Account.Home, "public_html")
	os.MkdirAll(public, 0750)
	os.WriteFile(filepath.Join(public, "wp-config.php"), []byte(oldConfigFile), 0600)
	os.WriteFile(filepath.Join(public, "index.php"), []byte("old"), 0644)
	d.sql("CREATE DATABASE olduser_wp CHARACTER SET utf8mb4; CREATE USER 'olduser_wp'@'localhost' IDENTIFIED BY 'fixture-old'; GRANT ALL PRIVILEGES ON `olduser\\_wp`.* TO 'olduser_wp'@'localhost';")
	// The names of its own database, which the new server's is not called.
	d.load("utf8mb4", "olduser_wp", "CREATE TABLE t (a INT); CREATE TABLE log (a INT); INSERT INTO t VALUES (7); CREATE FUNCTION f(x INT) RETURNS INT DETERMINISTIC RETURN x+1; CREATE VIEW v AS SELECT olduser_wp.f(a) AS b FROM t;\n"+
		"DELIMITER //\nCREATE TRIGGER olduser_wp.tr BEFORE INSERT ON `olduser_wp`.t FOR EACH ROW BEGIN SET NEW.a=NEW.a*2; INSERT INTO olduser_wp.log VALUES (NEW.a); END//\nDELIMITER ;\n")
	if _, _, err := was.Status(ctx); err != nil {
		t.Fatal(err)
	}
	if made, _, err := was.SetTarget(ctx, target); err != nil || !made {
		t.Fatalf("a new repository: %v %s", made, errorDetail(err))
	}
	if _, err := was.Backup(ctx, target, site, []string{"olduser_wp"}); err != nil {
		t.Fatal(errorDetail(err))
	}
	password, _ := was.Password()
	d.sql("DROP DATABASE olduser_wp; DROP USER 'olduser_wp'@'localhost';")

	// The new one, with a password of its own.
	e, _, _ := testEngine(t)
	e.run = real
	if _, _, err := e.Status(ctx); err != nil {
		t.Fatal(err)
	}
	var failed *BackupError
	if _, err := e.OpenTarget(ctx, target, strings.Repeat("A", 43)); !errors.As(err, &failed) || failed.Step != "password" {
		t.Fatalf("a wrong password: %v", err)
	}
	if _, _, err := e.SetTarget(ctx, target); !errors.As(err, &failed) || failed.Step != "password" {
		t.Fatalf("the new server's own password: %v", err)
	}
	if _, err := e.OpenTarget(ctx, target, password); err != nil {
		t.Fatal(errorDetail(err))
	}
	r := engineRecord(filepath.Dir(e.dir))
	r.Account.Domain = "old.example"
	os.MkdirAll(r.Account.PublicHTML, 0750)
	os.WriteFile(filepath.Join(r.Account.PublicHTML, "wp-config.php"), []byte("<?php // the new one"), 0600)
	d.sql("CREATE DATABASE fixtureacct_wp CHARACTER SET utf8mb4; CREATE USER 'fixtureacct_wp'@'localhost' IDENTIFIED BY 'made-here'; GRANT ALL PRIVILEGES ON `fixtureacct\\_wp`.* TO 'fixtureacct_wp'@'localhost';")
	items, err := e.OldWebsites(ctx, target, []string{r.Account.ID})
	if err != nil || len(items) != 1 || items[0].Domain != "old.example" || items[0].Username != "olduser" || len(items[0].Snapshots) != 1 {
		t.Fatalf("old websites: %+v %v", items, err)
	}
	in := oldRestoreInput
	in.Snapshot = items[0].Snapshots[0].ID
	l := engineLeftover()
	l.secret = strings.Repeat("5", 32)
	l.SignIn = nativePasswordHash(l.secret)
	found, err := e.Restore(ctx, target, r, engineNames, in, &oldBackup{account: site.Account.ID, names: map[string]string{"fixtureacct_wp": "olduser_wp"}}, l)
	if err != nil || found != ConfigWordPress {
		t.Fatalf("restore: %q %s", found, errorDetail(err))
	}
	config, _ := os.ReadFile(filepath.Join(r.Account.PublicHTML, "wp-config.php"))
	index, _ := os.ReadFile(filepath.Join(r.Account.PublicHTML, "index.php"))
	info, _ := os.Stat(filepath.Join(r.Account.PublicHTML, "wp-config.php"))
	if !strings.Contains(string(config), "'DB_NAME', 'fixtureacct_wp'") || !strings.Contains(string(config), "'DB_PASSWORD', 'fixture-old'") || string(index) != "old" || info == nil || info.Mode().Perm() != 0600 {
		t.Fatalf("the files: %s, %s, %v", config, index, info)
	}
	// The website signs in with the password in its file, and its trigger
	// and view work there.
	out, code, err := d.e.run(ctx, backupCommand{path: mariadbPath, dir: "/", limit: time.Minute, stdin: strings.NewReader("INSERT INTO t VALUES (1); SELECT * FROM t; SELECT * FROM log; SELECT * FROM v; SELECT DEFINER FROM information_schema.VIEWS WHERE TABLE_NAME='v';"),
		args: []string{"--no-defaults", "--socket=" + d.socket, "--user=fixtureacct_wp", "--password=fixture-old", "--batch", "--skip-column-names", "fixtureacct_wp"}})
	if err != nil || code != 0 || string(out) != "7\n2\n2\n8\n3\nfixtureacct_wp@localhost\n" {
		t.Fatalf("the website's database: %d %s", code, out)
	}
	if got, err := e.Snapshots(ctx, target, r); err != nil || len(got) != 0 {
		t.Fatalf("the account has backups of its own already: %+v %v", got, err)
	}
	if got, err := e.Prune(ctx, target, nil); err != nil || got.Removed != 0 {
		t.Fatalf("prune: %+v %v", got, err)
	}
}
