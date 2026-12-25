//go:build linux

package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const oldConfigFile = "<?php\ndefine('DB_NAME', 'olduser_wp');\ndefine('DB_USER', 'olduser_wp');\ndefine('DB_PASSWORD', 'fixture-old');\ndefine('DB_HOST', 'localhost');\n$table_prefix = 'wp_';\n"

// oldRestoreFixture is a restore of a former account's website, WordPress,
// into the fixture account.
func oldRestoreFixture(t *testing.T) (*resticEngine, *fakeTools, record, *oldBackup, backupLeftover) {
	t.Helper()
	e, tools, _ := testEngine(t)
	r := engineRecord(filepath.Dir(e.dir))
	was := strings.Repeat("9", 32)
	raw, _ := json.Marshal([]any{fixtureSnapshot("d", "2026-12-01T01:00:00Z", was, "olduser", "site-old.example", "db-olduser_wp")})
	tools.snapshots = string(raw)
	tools.restored = map[string]string{"public_html/index.php": "hi", "public_html/wp-config.php": oldConfigFile, "olduser_wp.sql": "CREATE TABLE t (a int);\n"}
	tools.answers = map[string]string{
		"SELECT 'user', User": "user\tfixtureacct_wp\tmysql_native_password\t" + fixtureHash + "\ngrant\tfixtureacct_wp\tfixtureacct\\_wp" + strings.Repeat("\tY", len(exportPrivileges)) + "\n",
		"SELECT Priv FROM":    `{"access":0,"plugin":"mysql_native_password","authentication_string":"` + fixtureHash + `"}` + "\n",
		"SET @sifruno=":       changedMark + "\n",
	}
	l := engineLeftover()
	l.secret = strings.Repeat("5", 32)
	l.SignIn = nativePasswordHash(l.secret)
	return e, tools, r, &oldBackup{account: was, names: map[string]string{"fixtureacct_wp": "olduser_wp"}}, l
}

var oldRestoreInput = RestoreInput{ExpectedRevision: 1, Snapshot: strings.Repeat("d", 64), Files: true, Databases: []string{"fixtureacct_wp"}, Reason: "Restore"}

// A former account's files and databases go into this account's, and its
// WordPress is pointed at the database here with the password it had.
func TestRestoreOldBackupIntoAnotherAccount(t *testing.T) {
	e, tools, r, old, l := oldRestoreFixture(t)
	var config string
	tools.duringRun = func(c backupCommand) {
		if c.path == cpPath {
			b, _ := os.ReadFile(filepath.Join(e.stage, l.Op, "files/public_html/wp-config.php"))
			config = string(b)
		}
	}
	found, err := e.Restore(context.Background(), engineTarget(t), r, engineNames, oldRestoreInput, old, l)
	if err != nil || found != ConfigWordPress {
		t.Fatalf("%q %v", found, err)
	}
	if want := strings.NewReplacer("'DB_NAME', 'olduser_wp'", "'DB_NAME', 'fixtureacct_wp'", "'DB_USER', 'olduser_wp'", "'DB_USER', 'fixtureacct_wp'").Replace(oldConfigFile); config != want {
		t.Fatalf("the copied wp-config.php:\n%s", config)
	}
	var sources []string
	for _, c := range tools.ran {
		if c.path == resticPath && c.args[8] == "restore" {
			sources = append(sources, c.args[slices.Index(c.args, "--target")-1])
		}
		if c.path == cpPath && (c.uid != r.Account.UID || c.args[len(c.args)-1] != r.Account.Home) {
			t.Fatalf("the copy ran as %d: %q", c.uid, c.args)
		}
		if c.path == mariadbPath && c.uid != 0 && c.args[len(c.args)-1] != "fixtureacct_wp" {
			t.Fatalf("the dump went into %q", c.args)
		}
	}
	id := strings.Repeat("d", 64)
	if !slices.Equal(sources, []string{id + ":/home/olduser", id + ":/var/lib/sifruno-broker/backup/dump/" + old.account}) {
		t.Fatalf("restored from %q", sources)
	}
	if last := tools.sql[len(tools.sql)-1]; last != dropRestoreUserSQL("sifruno_rst_0123456789abcdef") && last != replacePasswordSQL("fixtureacct_wp", fixtureHash, nativePasswordHash("fixture-old")) {
		t.Fatalf("root's last SQL: %s", last)
	}
	if sql := strings.Join(tools.sql, ""); !strings.Contains(sql, replacePasswordSQL("fixtureacct_wp", fixtureHash, nativePasswordHash("fixture-old"))) || strings.Contains(sql, "fixture-old") {
		t.Fatalf("root's SQL:\n%s", sql)
	}
}

// What a website of the backup needs here is checked before its files are
// copied, and a configuration the broker cannot read is said, not guessed.
func TestRestoreOldBackupLooksAtTheConfiguration(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*fakeTools)
		found  string
		detail string
	}{
		"no WordPress": {func(f *fakeTools) { delete(f.restored, "public_html/wp-config.php") }, ConfigNone, ""},
		"above the folder": {func(f *fakeTools) {
			f.restored["wp-config.php"] = oldConfigFile
			delete(f.restored, "public_html/wp-config.php")
		}, ConfigWordPress, ""},
		"built from code":  {func(f *fakeTools) { f.restored["public_html/wp-config.php"] = "<?php define('DB_NAME', getenv('X'));" }, ConfigUnread, ""},
		"no database user": {func(f *fakeTools) { f.answers["SELECT 'user', User"] = "" }, "", "every privilege on fixtureacct_wp"},
		"another backup":   {func(f *fakeTools) { f.snapshots = "[]" }, "", "not in the backup storage any more"},
	} {
		t.Run(name, func(t *testing.T) {
			e, tools, r, old, l := oldRestoreFixture(t)
			c.change(tools)
			found, err := e.Restore(context.Background(), engineTarget(t), r, engineNames, oldRestoreInput, old, l)
			var failed *BackupError
			if c.detail == "" {
				if err != nil || found != c.found {
					t.Fatalf("%q %v", found, err)
				}
				return
			}
			if !errors.As(err, &failed) || !strings.Contains(failed.Detail, c.detail) {
				t.Fatalf("%v", err)
			}
			for _, ran := range tools.ran {
				if ran.uid != 0 {
					t.Fatalf("%s ran as the site user before the refusal", ran.path)
				}
			}
		})
	}
	// The account's own database user set another password meanwhile: it is
	// kept, and the answer says what to do.
	e, tools, r, old, l := oldRestoreFixture(t)
	tools.answers["SET @sifruno="] = ""
	_, err := e.Restore(context.Background(), engineTarget(t), r, engineNames, oldRestoreInput, old, l)
	var failed *BackupError
	if !errors.As(err, &failed) || !strings.Contains(failed.Detail, "Set that user's password under Databases") {
		t.Fatalf("a password changed meanwhile: %v", err)
	}
}

// The copied wp-config.php holds the old password, so its database user gets
// it also when a database's tables, or its views and triggers, fail: the
// website must not lose its sign-in with them.
func TestRestoreOldBackupSignsInWhenADatabaseFails(t *testing.T) {
	password := replacePasswordSQL("fixtureacct_wp", fixtureHash, nativePasswordHash("fixture-old"))
	for step, failing := range map[string]int{"import": 1, "objects": 2} {
		t.Run(step, func(t *testing.T) {
			e, tools, r, old, l := oldRestoreFixture(t)
			tools.restored["olduser_wp.objects.sql"] = string(objectsFile([]databaseObject{{objectName: objectName{"view", "v"}, create: []byte("CREATE VIEW v"), charset: "utf8mb4", collation: "utf8mb4_bin"}}))
			loads := 0
			tools.duringRun = func(c backupCommand) {
				if c.path == mariadbPath && c.uid != 0 {
					loads++
					tools.failLoad = loads == failing
				}
			}
			_, err := e.Restore(context.Background(), engineTarget(t), r, engineNames, oldRestoreInput, old, l)
			var failed *BackupError
			if !errors.As(err, &failed) || failed.Step != step || !strings.Contains(failed.Detail, "ERROR 1064") {
				t.Fatalf("%s", errorDetail(err))
			}
			if last := tools.sql[len(tools.sql)-1]; loads != failing || last != password {
				t.Fatalf("after %d loads root's last SQL was %s", loads, last)
			}
		})
	}
	// A view that cannot follow its database to another name is left out and
	// named; the other one is made, and the website signs in.
	left, tools, r, old, l := oldRestoreFixture(t)
	view := func(name, text string) databaseObject {
		return databaseObject{objectName: objectName{"view", name}, create: []byte(text), charset: "utf8mb4", collation: "utf8mb4_bin"}
	}
	tools.restored["olduser_wp.objects.sql"] = string(objectsFile([]databaseObject{view("v", "CREATE VIEW v AS SELECT olduser_wp.a FROM t olduser_wp"), view("w", "CREATE VIEW w AS SELECT olduser_wp.f(1)")}))
	_, err := left.Restore(context.Background(), engineTarget(t), r, engineNames, oldRestoreInput, old, l)
	var failed *BackupError
	if !errors.As(err, &failed) || failed.Step != "objects" || !strings.Contains(failed.Detail, `The view "v" was left out`) || len(failed.Detail) > 512 {
		t.Fatalf("%s", errorDetail(err))
	}
	want, _, _ := objectsHere([]byte(tools.restored["olduser_wp.objects.sql"]), map[string]string{"olduser_wp": "fixtureacct_wp"})
	if last := tools.sql[len(tools.sql)-1]; last != password || !slices.ContainsFunc(tools.ran, func(c ranCommand) bool { return c.uid == r.Account.UID && c.stdin == string(want) }) {
		t.Fatalf("the other view was not made, or the password not set: %s", last)
	}
	// Both fail: the answer says both.
	e, tools, r, old, l := oldRestoreFixture(t)
	tools.failLoad, tools.answers["SET @sifruno="] = true, ""
	_, err = e.Restore(context.Background(), engineTarget(t), r, engineNames, oldRestoreInput, old, l)
	if !errors.As(err, &failed) || failed.Step != "import" || !strings.Contains(failed.Detail, "ERROR 1064") || !strings.Contains(failed.Detail, "Also: the database user fixtureacct_wp could not be given the password") {
		t.Fatalf("%s", errorDetail(err))
	}
}
