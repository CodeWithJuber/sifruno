package hostaccounts

import (
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"sifruno/internal/cpsource"
)

func detailOf(err error) string {
	var failed *BackupError
	if errors.As(err, &failed) {
		return failed.Step + ": " + failed.Detail
	}
	return ""
}

func TestParseObjectList(t *testing.T) {
	got, err := parseObjectList([]byte("function\t66\nview\t61C3A9\ntrigger\t7472\n"), "fixtureacct_wp")
	if err != nil || !slices.Equal(got, []objectName{{"function", "f"}, {"view", "aé"}, {"trigger", "tr"}}) {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := parseObjectList(nil, "fixtureacct_wp"); err != nil || len(got) != 0 {
		t.Fatalf("a database of tables only: %+v %v", got, err)
	}
	for out, want := range map[string]string{
		"missing\t\n":          "does not exist",
		"package\t706B\n":      "Oracle-mode package",
		"package body\t706B\n": "Oracle-mode package",
		"sequence\t73\n":       "do not cover yet",
		"view\tzz\n":           "could not be read",
		"view\n":               "could not be read",
		"view\t\n":             "could not be read",
		strings.Repeat("view\t61\n", 1+maxDatabaseObjects): "more than the 1000",
	} {
		if _, err := parseObjectList([]byte(out), "fixtureacct_wp"); !strings.Contains(detailOf(err), want) {
			t.Errorf("%.20q: %v", out, detailOf(err))
		}
	}
}

// The DEFINER is taken out exactly where MariaDB prints it, whatever the
// rest of the text says; a form it never prints is refused.
func TestParseObjectsTakesTheDefinerOut(t *testing.T) {
	row := func(f ...string) string { return strings.Join(f, "\t") + "\n" }
	for name, c := range map[string]struct {
		object objectName
		out    string
		want   string
	}{
		"a view": {objectName{"view", "v"}, row("v", "CREATE ALGORITHM=MERGE DEFINER=`a``b`@`%` SQL SECURITY INVOKER VIEW `v` AS select 'DEFINER=`x`@`y` ' AS `d`", "utf8mb4", "utf8mb4_unicode_ci") + "1\n",
			"CREATE ALGORITHM=MERGE SQL SECURITY INVOKER VIEW `v` AS select 'DEFINER=`x`@`y` ' AS `d`"},
		"a trigger": {objectName{"trigger", "tr"}, row("tr", "", `CREATE DEFINER=`+"`root`@`localhost`"+` trigger tr after insert on t for each row begin\n\tset @a='\\n';\nend`, "latin1", "latin1_swedish_ci", "x", "2026"),
			"CREATE trigger tr after insert on t for each row begin\n\tset @a='\\n';\nend"},
		"a role": {objectName{"procedure", "p"}, row("p", "ANSI_QUOTES", `CREATE DEFINER="manager" PROCEDURE "p"()`+"\\nSELECT 1", "utf8mb4", "utf8mb4_bin", "x"),
			"CREATE PROCEDURE \"p\"()\nSELECT 1"},
		"an aggregate": {objectName{"function", "f"}, row("f", "", "CREATE DEFINER=``@`%` AGGREGATE FUNCTION `f`(x INT) RETURNS int(11)", "utf8mb4", "utf8mb4_bin", "x"),
			"CREATE AGGREGATE FUNCTION `f`(x INT) RETURNS int(11)"},
		"an event": {objectName{"event", "e"}, row("e", "", "SYSTEM", "CREATE DEFINER=`root`@`localhost` EVENT `e` ON SCHEDULE EVERY 1 DAY DO SET @a=1", "utf8mb4", "utf8mb4_bin", "x"),
			"CREATE EVENT `e` ON SCHEDULE EVERY 1 DAY DO SET @a=1"},
	} {
		got, err := parseObjects([]byte(c.out), "fixtureacct_wp", []objectName{c.object})
		if err != nil || len(got) != 1 || string(got[0].create) != c.want {
			t.Errorf("%s: %v\n%+v", name, detailOf(err), got)
		}
	}
	view := "CREATE ALGORITHM=UNDEFINED DEFINER=`a`@`%` SQL SECURITY DEFINER VIEW `v` AS select 1 AS `1`"
	for name, out := range map[string]string{
		"no DEFINER":          row("v", strings.Replace(view, "DEFINER=`a`@`%` ", "", 1), "utf8mb4", "utf8mb4_bin") + "1\n",
		"another view":        row("w", view, "utf8mb4", "utf8mb4_bin") + "1\n",
		"a character set":     row("v", view, "utf8mb4; DROP", "utf8mb4_bin") + "1\n",
		"a missing column":    row("v", view, "utf8mb4") + "1\n",
		"no count":            row("v", view, "utf8mb4", "utf8mb4_bin"),
		"a line too many":     row("v", view, "utf8mb4", "utf8mb4_bin") + "1\n1\n",
		"an unknown escape":   row("v", view+`\x`, "utf8mb4", "utf8mb4_bin") + "1\n",
		"no answer":           "",
		"hidden by the right": row("v", "NULL", "utf8mb4", "utf8mb4_bin") + "1\n",
	} {
		if got, err := parseObjects([]byte(out), "fixtureacct_wp", []objectName{{"view", "v"}}); err == nil {
			t.Errorf("%s was read: %+v", name, got)
		}
	}
	_, err := parseObjects([]byte(row("v", view, "utf8mb4", "utf8mb4_bin")+"0\n"), "fixtureacct_wp", []objectName{{"view", "v"}})
	if !strings.Contains(detailOf(err), `view "v" in the database fixtureacct_wp no longer works`) {
		t.Errorf("a broken view: %v", detailOf(err))
	}
}

func TestOrderObjects(t *testing.T) {
	view := func(name, reads string) databaseObject {
		return databaseObject{objectName: objectName{"view", name}, create: []byte("CREATE ALGORITHM=UNDEFINED SQL SECURITY DEFINER VIEW `" + name + "` AS select `x`.`a` AS `b` from " + reads)}
	}
	in := []databaseObject{
		{objectName: objectName{"event", "e"}}, {objectName: objectName{"trigger", "t2"}}, {objectName: objectName{"trigger", "t1"}},
		view("a", "(`b` join `fixtureacct_wp`.`c` on(1))"), view("b", "`c` `x` where `x`.`a` = '`a`'"), view("c", "`other`.`a`"),
		{objectName: objectName{"procedure", "p"}}, {objectName: objectName{"function", "f"}},
	}
	got, err := orderObjects("fixtureacct_wp", in)
	names := []string{}
	for _, o := range got {
		names = append(names, o.name)
	}
	if err != nil || strings.Join(names, " ") != "f p c b a t2 t1 e" {
		t.Fatalf("%v %v", names, detailOf(err))
	}
	if _, err := orderObjects("fixtureacct_wp", []databaseObject{view("a", "`b`"), view("b", "`a`")}); !strings.Contains(detailOf(err), `"a", "b"`) {
		t.Fatalf("a circle: %v", detailOf(err))
	}
}

// Every name and definition is a hexadecimal literal: nothing a tenant wrote
// reaches the client as text, apart from its name in a comment, as ASCII.
func TestObjectsFile(t *testing.T) {
	file := objectsFile([]databaseObject{
		{objectName: objectName{"trigger", "x\n\\! id; é"}, create: []byte("CREATE TRIGGER x"), charset: "latin1", collation: "latin1_swedish_ci", sqlMode: "ANSI_QUOTES"},
		{objectName: objectName{"event", "e"}, create: []byte("CREATE EVENT e"), charset: "utf8mb4", collation: "utf8mb4_bin", timeZone: "+00:00"},
	})
	if kinds, ok := objectsFileKinds(file); !ok || !slices.Equal(kinds, []string{"trigger", "event"}) {
		t.Fatalf("kinds %v %v", kinds, ok)
	}
	want := `-- trigger "x\n\\! id; \u00e9"
SET NAMES utf8mb4;
SET sql_mode='';
EXECUTE IMMEDIATE 0x44524f5020545249474745522049462045584953545320` + "60780a5c212069643b20c3a960" + `;
SET character_set_client=latin1, collation_connection=latin1_swedish_ci, sql_mode='ANSI_QUOTES';
EXECUTE IMMEDIATE 0x435245415445205452494747455220` + `78;
-- event "e"
SET NAMES utf8mb4;
SET sql_mode='';
EXECUTE IMMEDIATE 0x44524f50204556454e54204946204558495354532060` + `6560;
SET character_set_client=utf8mb4, collation_connection=utf8mb4_bin, sql_mode='', time_zone='+00:00';
EXECUTE IMMEDIATE 0x435245415445204556454e542065;
`
	if got := string(file); got != objectsHeader+" trigger event\n"+objectsGuard+want {
		t.Fatalf("file:\n%s", got)
	}
	for _, first := range []string{"", "-- Sifruno database objects 1:", "-- Sifruno database objects 2: view", "-- Sifruno database objects 1: table", "CREATE TABLE t (a int);"} {
		if kinds, ok := objectsFileKinds([]byte(first + "\n")); ok {
			t.Errorf("%q: %v", first, kinds)
		}
	}
	// The client names the line; the object above it is what a person needs.
	line := strconv.Itoa(strings.Count(objectsHeader+objectsGuard, "\n") + 7)
	out := "--------------\nEXECUTE IMMEDIATE 0x4352\n--------------\n\nERROR 1146 (42S02) at line " + line + ": Table 'x.y' doesn't exist"
	if got := objectsFailure(file, []byte(out)); got != `trigger "x\n\\! id; \u00e9": ERROR 1146 (42S02) at line `+line+`: Table 'x.y' doesn't exist` {
		t.Errorf("failure: %s", got)
	}
}

// A definition follows its database to another name: only where the old name
// stands for the database, and only when that is certain.
func TestRenameDatabases(t *testing.T) {
	names := map[string]string{"old_wp": "new_wp", "old_shop": "new_shop"}
	for name, c := range map[string]struct{ text, charset, mode, want string }{
		"a trigger's own name":   {"CREATE trigger if not exists old_wp.tr BEFORE INSERT ON old_wp . t FOR EACH ROW SET NEW.a=1", "utf8mb4", "", "CREATE trigger if not exists `new_wp`.tr BEFORE INSERT ON `new_wp` . t FOR EACH ROW SET NEW.a=1"},
		"in backquotes":          {"CREATE TRIGGER `old_wp`.`tr` AFTER INSERT ON`old_wp`.`t` FOR EACH ROW INSERT INTO old_shop.log VALUES (1)", "utf8mb4", "", "CREATE TRIGGER `new_wp`.`tr` AFTER INSERT ON`new_wp`.`t` FOR EACH ROW INSERT INTO `new_shop`.log VALUES (1)"},
		"a view's function":      {"CREATE VIEW `v` AS select `old_wp`.`f`(`t`.`id`) AS `a`,'it\\'s \\\\ old_wp.x' AS `s` from `t`", "latin1", "", "CREATE VIEW `v` AS select `new_wp`.`f`(`t`.`id`) AS `a`,'it\\'s \\\\ old_wp.x' AS `s` from `t`"},
		"a comment between":      {"SELECT * FROM old_wp /* old_wp. */ -- old_wp.\n.t # old_wp.t", "utf8mb4", "", "SELECT * FROM `new_wp` /* old_wp. */ -- old_wp.\n.t # old_wp.t"},
		"text and variables":     {"SET @old_wp.x='old_wp.t', @'old_wp'=\"old_wp.t\", @@a=1--1, @b='a''old_wp.'", "utf8mb4", "", "SET @old_wp.x='old_wp.t', @'old_wp'=\"old_wp.t\", @@a=1--1, @b='a''old_wp.'"},
		"quoted as a name":       {`SELECT "old_wp"."t", 'back\' FROM "old_wp"."t"`, "utf8mb4", "ANSI_QUOTES,NO_BACKSLASH_ESCAPES", "SELECT `new_wp`.\"t\", 'back\\' FROM `new_wp`.\"t\""},
		"part of another name":   {"SELECT * FROM old_wp2.t, my_old_wp.t, `old_wp.t`, `a``old_wp`", "utf8mb4", "", "SELECT * FROM old_wp2.t, my_old_wp.t, `old_wp.t`, `a``old_wp`"},
		"nothing to change":      {"CREATE TRIGGER tr /* never ends", "sjis", "", "CREATE TRIGGER tr /* never ends"},
		"text of any letters":    {"SELECT 'gr\xf6\xdfe', old_wp.f(1)", "latin1", "", "SELECT 'gr\xf6\xdfe', `new_wp`.f(1)"},
		"an alias of that name":  {"SELECT old_wp.a FROM v old_wp", "utf8mb4", "", ""},
		"a table of that name":   {"SELECT * FROM old_wp.old_wp", "utf8mb4", "", ""},
		"a column of that name":  {"SELECT t.old_wp FROM t", "utf8mb4", "", ""},
		"half letters":           {"SELECT old_wp.f(1)", "sjis", "", ""},
		"a comment MariaDB runs": {"SELECT /*!50003 old_wp.*/ 1", "utf8mb4", "", ""},
		"and one for it alone":   {"SELECT old_wp /*M! .t */", "utf8mb4", "", ""},
		"a string without end":   {"SELECT old_wp.t, 'x\\'", "utf8mb4", "", ""},
		"a comment without end":  {"SELECT old_wp.t /* x", "utf8mb4", "", ""},
	} {
		got, ok := renameDatabases([]byte(c.text), c.charset, c.mode, names)
		if ok != (c.want != "") || string(got) != c.want {
			t.Errorf("%s: %v\n%s", name, ok, got)
		}
	}
	// Two databases that trade names stay two.
	if got, ok := renameDatabases([]byte("a_x.t b_x.t"), "utf8mb4", "", map[string]string{"a_x": "b_x", "b_x": "a_x"}); !ok || string(got) != "`b_x`.t `a_x`.t" {
		t.Errorf("traded names: %v %s", ok, got)
	}
}

func TestObjectsHere(t *testing.T) {
	object := func(kind, name, create, zone string) databaseObject {
		return databaseObject{objectName: objectName{kind, name}, create: []byte(create), charset: "utf8mb4", collation: "utf8mb4_bin", sqlMode: "ANSI_QUOTES", timeZone: zone}
	}
	was := objectsFile([]databaseObject{object("trigger", "tr", `CREATE TRIGGER old_wp.tr BEFORE INSERT ON "old_wp".t`, ""), object("event", "a", "CREATE EVENT a", "SYSTEM"), object("event", "b", "CREATE EVENT b", "+05:30"), object("event", "c", "CREATE EVENT c", "Europe/Berlin")})
	// Under the same name nothing is read into the definitions, nor changed.
	got, zones, left := objectsHere(was, nil)
	if len(left) != 0 || string(got) != string(was) || !slices.Equal(zones, []eventZone{{`event "c"`, "Europe/Berlin"}}) {
		t.Fatalf("%v %v\n%s", zones, left, got)
	}
	names := map[string]string{"old_wp": "new_wp"}
	want := objectsFile([]databaseObject{object("trigger", "tr", "CREATE TRIGGER `new_wp`.tr BEFORE INSERT ON `new_wp`.t", ""), object("event", "a", "CREATE EVENT a", "SYSTEM"), object("event", "b", "CREATE EVENT b", "+05:30"), object("event", "c", "CREATE EVENT c", "Europe/Berlin")})
	if got, _, left := objectsHere(was, names); len(left) != 0 || string(got) != string(want) {
		t.Fatalf("%v\n%s", left, got)
	}
	// One that cannot follow is neither made nor dropped, and named; the
	// others are made.
	long := strings.Repeat("é", 64)
	got, _, left = objectsHere(objectsFile([]databaseObject{object("view", long, "CREATE VIEW v AS SELECT old_wp.a FROM t old_wp", ""), object("view", "w", "CREATE VIEW w AS SELECT old_wp.f(1)", "")}), names)
	if len(left) != 1 || !strings.HasPrefix(left[0], `view "\u00e9`) || len(left[0]) > 100 || strings.Contains(string(got), hex.EncodeToString([]byte(long))) ||
		strings.Contains(string(got), hex.EncodeToString([]byte("CREATE VIEW v"))) || !strings.Contains(string(got), hex.EncodeToString([]byte("CREATE VIEW w AS SELECT `new_wp`.f(1)"))) {
		t.Fatalf("%q\n%s", left, got)
	}
	broken := strings.Replace(string(was), "EXECUTE IMMEDIATE 0x"+hex.EncodeToString([]byte("CREATE EVENT a")), "SELECT 1", 1)
	if got, _, left := objectsHere([]byte(broken), names); !slices.Equal(left, []string{`event "a"`}) || strings.Contains(string(got), "SELECT 1;") {
		t.Fatalf("a definition that is not where it belongs: %q\n%s", left, got)
	}
}

func TestObjectOwners(t *testing.T) {
	grant := func(db string, p ...string) []cpsource.Grant { return []cpsource.Grant{{Database: db, Privileges: p}} }
	hash := "*0123456789ABCDEF0123456789ABCDEF01234567"
	users := []cpsource.DatabaseUser{
		{Name: "acct_a", Hash: hash, Grants: grant("acct_wp", "SELECT", "INSERT")},
		{Name: "acct_b", Hash: hash, Grants: grant("acct_wp", "SELECT", "DROP", "CREATE VIEW", "TRIGGER")},
		{Name: "acct_c", Hash: hash, Grants: grant("acct_other", "ALL PRIVILEGES")},
		{Name: "acct_d", Grants: grant("acct_wp", "ALL PRIVILEGES")},
		{Name: "acct_e", Hash: hash, Grants: grant("acct_wp", "ALL PRIVILEGES")},
	}
	if got := objectOwners(users, "acct_wp", []string{"view", "trigger"}); !slices.Equal(got, []string{"acct_e", "acct_b"}) {
		t.Errorf("a view and a trigger: %v", got)
	}
	if got := objectOwners(users, "acct_wp", []string{"view", "event"}); !slices.Equal(got, []string{"acct_e"}) {
		t.Errorf("an event too: %v", got)
	}
}

func TestSoleNativeHash(t *testing.T) {
	hash := "*0123456789ABCDEF0123456789ABCDEF01234567"
	for _, raw := range []string{
		`{"access":0,"plugin":"mysql_native_password","authentication_string":"` + hash + `","max_user_connections":50}`,
		`{"access":0,"plugin":"mysql_native_password","authentication_string":"` + hash + `","auth_or":[{}]}`,
	} {
		if got, ok := soleNativeHash([]byte(raw + "\n")); !ok || got != hash {
			t.Errorf("%s: %q %v", raw, got, ok)
		}
	}
	for _, raw := range []string{
		"", "{}", `{"access":0,"plugin":"unix_socket","authentication_string":""}`,
		`{"access":1,"plugin":"mysql_native_password","authentication_string":"` + hash + `"}`,
		`{"access":0,"plugin":"mysql_native_password","authentication_string":"` + hash + `","account_locked":true}`,
		`{"access":0,"plugin":"mysql_native_password","authentication_string":"` + hash + `","auth_or":[{},{"plugin":"mysql_native_password","authentication_string":"` + hash + `"}]}`,
		`{"access":0,"plugin":"mysql_native_password","authentication_string":"` + hash + `","auth_or":[{"plugin":"unix_socket"}]}`,
		`{"access":0,"plugin":"mysql_native_password","authentication_string":"invalid"}`,
	} {
		if got, ok := soleNativeHash([]byte(raw)); ok {
			t.Errorf("%s: %q", raw, got)
		}
	}
	// SELECT PASSWORD('site-password') on MariaDB 10.11.
	if got := nativePasswordHash("site-password"); got != "*EECFE2ACB0023107D0C318E9FE5A7B9F025CCB43" {
		t.Errorf("hash %q", got)
	}
}

func TestLeftoverSignIn(t *testing.T) {
	l := backupLeftover{Op: strings.Repeat("b", 32), SignIn: nativePasswordHash("x")}
	if !l.valid() {
		t.Fatal("a leftover with a temporary password must be valid")
	}
	l.SignIn = "*x' OR '1"
	if l.valid() {
		t.Fatal("a leftover's hash must be a hash")
	}
}
