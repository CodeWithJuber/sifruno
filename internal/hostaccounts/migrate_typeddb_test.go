package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/cpsource"
	"sifruno/internal/sitemodel"
	"sifruno/internal/sitesource"
)

// A website on another Linux server that is not WordPress names its
// database in its own configuration, which Sifruno does not read, so the
// admin types the database's name, user and password in the panel. The
// move proves the database is the website's with them as it does with a
// WordPress site's wp-config.php, copies it under the account's prefix,
// and leaves the website's configuration as it is.

const typedSecret = "typed-db-secret"

func typedShop() *TypedDatabase {
	return &TypedDatabase{Name: "shop", User: "shopuser", Password: typedSecret}
}

// typedMigrate is serverMigrate's server whose blog.example.test has no
// wp-config.php, and whose database lets shopuser in at localhost with
// typedSecret alone, with a grant on shop. signIns holds what each sign-in
// read on standard input.
func typedMigrate(t *testing.T) (*store, *fakeMigrate, Migration, *[]string) {
	t.Helper()
	s, f, m := serverMigrate(t)
	wp, _ := sitesource.WPConfigCommand("/var/www/blog", sitesource.Owner{Name: "nginx", UID: 995})
	f.fails = map[string]fakeFailure{wp: {out: "/usr/bin/head: cannot open '/var/www/blog/wp-config.php' for reading: No such file or directory", code: 1}}
	f.answers[cpsource.SQLCommand()] = typedGrant("shopuser", "shop")
	signIns := &[]string{}
	f.reply = func(command string, stdin []byte) (string, int, bool) {
		if command != sitesource.DatabaseSignInCommand {
			return "", 0, false
		}
		*signIns = append(*signIns, string(stdin))
		if !strings.Contains(string(stdin), `password="`+typedSecret+`"`) {
			return "ERROR 1045 (28000): Access denied for user 'shopuser'@'localhost' (using password: YES)", 1, true
		}
		user := strings.TrimPrefix(strings.SplitN(string(stdin), "\n", 3)[1], "user=")
		return strings.Trim(user, `"`) + "@localhost\n", 0, true
	}
	return s, f, m, signIns
}

// typedGrant is the old server's answer to root's question about user's
// grants: all privileges on db.
func typedGrant(user, db string) string {
	return "sifruno-grant\t" + user + "\t" + db + "\t" + strings.TrimSuffix(strings.Repeat("Y\t", 18), "\t") + "\n"
}

func typedPlan(s *store, m Migration, account string, typed *TypedDatabase) (MigrationPlan, error) {
	return s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: account, Site: "blog.example.test", TypedDatabase: typed, Reason: "Move a website here"}, "test operator")
}

// noSecret fails when the typed password is in what an answer or a
// command holds.
func noSecret(t *testing.T, what string, values ...string) {
	t.Helper()
	for _, v := range values {
		if strings.Contains(v, typedSecret) {
			t.Fatalf("%s holds the typed password: %q", what, v)
		}
	}
}

func TestTypedDatabaseIsProvedThenPlannedUnderTheAccountsPrefix(t *testing.T) {
	s, f, m, signIns := typedMigrate(t)
	plan, err := typedPlan(s, m, "blog", typedShop())
	if err != nil {
		t.Fatal(err)
	}
	hash := (sitesource.WPConfig{Password: typedSecret}).NativeHash()
	if len(plan.Databases) != 1 || plan.Databases[0].Name != "blog_shop" || !slices.Equal(plan.Databases[0].Users, []string{"blog_shopuser"}) ||
		len(plan.Users) != 1 || plan.Users[0].Name != "blog_shopuser" || plan.Users[0].Hash != hash ||
		len(plan.Users[0].Grants) != 1 || plan.Users[0].Grants[0].Database != "blog_shop" || !slices.Equal(plan.Users[0].Grants[0].Privileges, []string{"ALL PRIVILEGES"}) {
		t.Fatalf("database = %+v users = %+v", plan.Databases, plan.Users)
	}
	if plan.Site == nil || plan.Site.WordPress || plan.Site.Database != "shop" || plan.Tier != "native" {
		t.Fatalf("site = %+v tier %s", plan.Site, plan.Tier)
	}
	// The plan says the website's configuration is not changed, and names
	// what to put in it before cutover.
	var note string
	for _, item := range plan.NotCarried {
		if item.Part == "database" {
			note += item.Text
		}
	}
	for _, want := range []string{"does not change the website's own configuration", "its database is blog_shop and its user blog_shopuser, with the same password (on the old server shop and shopuser)", "Before cutover, put blog_shop and blog_shopuser where the website's configuration names its database and user"} {
		if !strings.Contains(note, want) {
			t.Errorf("the plan's database line lacks %q:\n%s", want, note)
		}
	}
	// The password went to the old server's database on standard input,
	// once, as the option file SignInOptions writes, and nowhere else.
	want, _ := (sitesource.WPConfig{User: "shopuser", Password: typedSecret}).SignInOptions()
	if len(*signIns) != 1 || (*signIns)[0] != string(want) {
		t.Fatalf("sign-ins = %q", *signIns)
	}
	raw, _ := json.Marshal(plan)
	noSecret(t, "the plan", string(raw))
	noSecret(t, "a command", f.commands...)
}

// A database whose names start with the account's already keeps them, so
// the website's configuration needs no change for it.
func TestTypedDatabaseWithTheAccountsPrefixKeepsItsNames(t *testing.T) {
	s, f, m, _ := typedMigrate(t)
	f.answers[cpsource.SQLCommand()] = typedGrant("blog_user", "blog_shop")
	plan, err := typedPlan(s, m, "blog", &TypedDatabase{Name: "blog_shop", User: "blog_user", Password: typedSecret})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Databases) != 1 || plan.Databases[0].Name != "blog_shop" || plan.Users[0].Name != "blog_user" {
		t.Fatalf("database = %+v users = %+v", plan.Databases, plan.Users)
	}
	i := slices.IndexFunc(plan.NotCarried, func(item sitemodel.Item) bool { return strings.Contains(item.Text, "keep their names here") })
	if i < 0 || plan.NotCarried[i].Part != "info" || !strings.Contains(plan.NotCarried[i].Text, "Sifruno does not change the website's own configuration") {
		t.Fatalf("not carried = %+v", plan.NotCarried)
	}
}

// Each way a typed database fails to prove it is the website's stops the
// plan with words that say why, before anything is made, and none of them
// holds the password.
func TestTypedDatabaseRefusedUnlessTheWebsiteOwnsIt(t *testing.T) {
	denied := fakeFailure{out: "ERROR 1045 (28000): Access denied for user 'shopuser'@'localhost' (using password: YES)", code: 1}
	for _, c := range []struct {
		name    string
		typed   TypedDatabase
		account string
		grants  string
		signIn  string // an answer to the sign-in in place of the typed password's check
		fails   map[string]fakeFailure
		want    string
		signsIn bool
	}{
		{name: "a wrong password", typed: TypedDatabase{Name: "shop", User: "shopuser", Password: "not-the-" + typedSecret[:5]}, want: "The password typed in does not sign in to the old server's database as the user shopuser at localhost", signsIn: true},
		{name: "a refused sign-in", typed: *typedShop(), fails: map[string]fakeFailure{sitesource.DatabaseSignInCommand: denied}, want: "The password typed in does not sign in", signsIn: true},
		{name: "the same user at another host", typed: *typedShop(), signIn: "shopuser@%\n", want: "does not sign in to the old server's database as the user shopuser at localhost", signsIn: true},
		{name: "no grant on the database", typed: *typedShop(), grants: typedGrant("shopuser", "bob_other"), want: "The database user shopuser has no grant on the database shop", signsIn: true},
		{name: "root cannot ask the grants", typed: *typedShop(), fails: map[string]fakeFailure{cpsource.SQLCommand(): {out: "ERROR 1045 (28000): Access denied for user 'root'@'localhost'", code: 1}}, want: "did not tell root the grants of the user shopuser", signsIn: true},
		{name: "the server's own database", typed: TypedDatabase{Name: "mysql", User: "shopuser", Password: typedSecret}, want: "The database typed in, mysql, is the database server's own database"},
		{name: "the server's own database in capitals", typed: TypedDatabase{Name: "Information_Schema", User: "shopuser", Password: typedSecret}, want: "is the database server's own database"},
		{name: "the server's sys schema", typed: TypedDatabase{Name: "sys", User: "shopuser", Password: typedSecret}, want: "is the database server's own database"},
		{name: "the database's root", typed: TypedDatabase{Name: "shop", User: "ROOT", Password: typedSecret}, want: "The user typed in is root, the database server's administrator"},
		{name: "a name with a dash", typed: TypedDatabase{Name: "shop-db", User: "shopuser", Password: typedSecret}, want: "The database name typed in, shop-db, is not 1 to 64 letters, digits or _"},
		{name: "a name with a wildcard", typed: TypedDatabase{Name: "sho%", User: "shopuser", Password: typedSecret}, want: "is not 1 to 64 letters, digits or _"},
		{name: "a user with a space", typed: TypedDatabase{Name: "shop", User: "shop user", Password: typedSecret}, want: "The database user typed in, shop user, is not 1 to 64 letters, digits or _"},
		{name: "a user with a quote", typed: TypedDatabase{Name: "shop", User: `shop"x`, Password: typedSecret}, want: "is not 1 to 64 letters, digits or _"},
		{name: "an empty password", typed: TypedDatabase{Name: "shop", User: "shopuser"}, want: "was left empty"},
		{name: "an empty name", typed: TypedDatabase{User: "shopuser", Password: typedSecret}, want: "was left empty"},
		{name: "a control character in the password", typed: TypedDatabase{Name: "shop", User: "shopuser", Password: typedSecret + "\t"}, want: "The password typed in has a control character or is longer than 1 KiB"},
		{name: "a password longer than 1 KiB", typed: TypedDatabase{Name: "shop", User: "shopuser", Password: typedSecret + strings.Repeat("x", 1024)}, want: "The password typed in has a control character or is longer than 1 KiB"},
		{name: "a name too long for the prefix", typed: TypedDatabase{Name: strings.Repeat("s", 60), User: "shopuser", Password: typedSecret}, want: "is too long to take the account's prefix here (blog_)"},
		{name: "a user too long for the prefix", typed: TypedDatabase{Name: "shop", User: strings.Repeat("u", 44), Password: typedSecret}, want: "database users here are at most 47 characters"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, f, m, _ := typedMigrate(t)
			if c.grants != "" {
				f.answers[cpsource.SQLCommand()] = c.grants
			}
			if c.signIn != "" {
				f.reply = nil
				f.answers[sitesource.DatabaseSignInCommand] = c.signIn
			}
			for command, fail := range c.fails {
				f.fails[command] = fail
			}
			if c.fails[sitesource.DatabaseSignInCommand].code != 0 {
				f.reply = nil
			}
			typed := c.typed
			plan, err := typedPlan(s, m, "blog", &typed)
			var failed *MigrationError
			if !errors.As(err, &failed) || failed.Step != "database" || !strings.Contains(failed.Detail, c.want) {
				t.Fatalf("plan = %+v, err = %v (%+v), want %q", plan, err, failed, c.want)
			}
			noSecret(t, "the refusal", failed.Detail, failed.Output, err.Error())
			if signed := slices.Contains(f.commands, sitesource.DatabaseSignInCommand); signed != c.signsIn {
				t.Fatalf("signed in: %v, want %v", signed, c.signsIn)
			}
			noSecret(t, "a command", f.commands...)
		})
	}
}

// The copy proves the typed database is the website's again, with the
// typed password the panel sends it once more, and copies the old name
// into the new one; the website's files are copied as they are, with no
// configuration file pointed anywhere.
func TestTypedDatabaseCopyProvesItAgain(t *testing.T) {
	s, f, m, signIns := typedMigrate(t)
	ctx := context.Background()
	a := createFixtureNamed(t, s, "blog", "blog.example.test")
	if _, err := s.migrateFiles(ctx, a.ID, MigrateFilesInput{Migration: m.ID, ExpectedRevision: a.Revision, Reason: "Move a website here"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if len(f.files) != 1 || !strings.Contains(f.files[0], "wp-config  , home") {
		t.Fatalf("files = %v", f.files)
	}
	copyInput := func(db string, typed *TypedDatabase) MigrateDatabaseInput {
		return MigrateDatabaseInput{Migration: m.ID, Database: db, ExpectedRevision: a.Revision, TypedDatabase: typed, Reason: "Move a website here"}
	}
	var failed *MigrationError
	// Without the typed database the website names none.
	if _, err := s.migrateDatabase(ctx, a.ID, copyInput("blog_shop", nil), "test operator"); !errors.As(err, &failed) || failed.Step != "database" || !strings.Contains(failed.Detail, "names no database that becomes blog_shop") {
		t.Fatalf("no typed database: %v", err)
	}
	// A password that no longer signs in copies nothing.
	wrong := typedShop()
	wrong.Password = "another"
	if _, err := s.migrateDatabase(ctx, a.ID, copyInput("blog_shop", wrong), "test operator"); !errors.As(err, &failed) || !strings.Contains(failed.Detail, "The password typed in does not sign in") || len(f.databases) != 0 {
		t.Fatalf("a wrong password at the copy: %v %v", err, f.databases)
	}
	// Nor does a database the typed one does not become here.
	if _, err := s.migrateDatabase(ctx, a.ID, copyInput("blog_other", typedShop()), "test operator"); !errors.As(err, &failed) || !strings.Contains(failed.Detail, "names no database that becomes blog_other") || len(f.databases) != 0 {
		t.Fatalf("another database: %v %v", err, f.databases)
	}
	before := len(*signIns)
	res, err := s.migrateDatabase(ctx, a.ID, copyInput("blog_shop", typedShop()), "test operator")
	if err != nil || res.Database != "blog_shop" || len(f.databases) != 1 || !strings.HasPrefix(f.databases[0], "shop into blog_shop as ") {
		t.Fatalf("copy: %+v %v %v", res, err, f.databases)
	}
	if len(*signIns) != before+1 {
		t.Fatalf("the copy signed in %d times, want once", len(*signIns)-before)
	}
	noSecret(t, "a command", f.commands...)
	// A cPanel answer beside a typed database is refused before anything.
	if _, err := s.migrateDatabase(ctx, a.ID, MigrateDatabaseInput{Migration: m.ID, Database: "blog_shop", ExpectedRevision: a.Revision, CPanel: &CPanelAnswers{}, TypedDatabase: typedShop(), Reason: "x"}, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cpanel answers with a typed database: %v", err)
	}
}

// A WordPress site moves with the database its wp-config.php names, as
// before; a database typed in for it is refused, in the plan and at the
// copy, and the plan without one is unchanged.
func TestTypedDatabaseIsRefusedForWordPress(t *testing.T) {
	s, f, m := serverMigrate(t)
	ctx := context.Background()
	// The sign-in wp-config.php's password makes is answered as before;
	// the typed password is never tried.
	var signIns []string
	f.reply = func(command string, stdin []byte) (string, int, bool) {
		if command == sitesource.DatabaseSignInCommand {
			signIns = append(signIns, string(stdin))
		}
		return "", 0, false
	}
	var failed *MigrationError
	_, err := typedPlan(s, m, "blog", typedShop())
	if !errors.As(err, &failed) || failed.Step != "database" || !strings.Contains(failed.Detail, "has a wp-config.php, so it moves as a WordPress site") {
		t.Fatalf("typed database for WordPress: %v", err)
	}
	noSecret(t, "the refusal", failed.Detail, failed.Output, err.Error())
	noSecret(t, "a sign-in", signIns...)
	if len(signIns) == 0 {
		t.Fatal("wp-config.php's own password was not checked")
	}
	plan, err := typedPlan(s, m, "blog", nil)
	if err != nil || len(plan.Databases) != 1 || plan.Databases[0].Name != "blog_wordpress" || plan.Users[0].Name != "blog_wpuser" || !plan.Site.WordPress || plan.Site.Database != "wordpress" {
		t.Fatalf("WordPress plan: %+v %v", plan, err)
	}
	a := createFixtureNamed(t, s, "blog", "blog.example.test")
	if _, err := s.migrateDatabase(ctx, a.ID, MigrateDatabaseInput{Migration: m.ID, Database: "blog_wordpress", ExpectedRevision: a.Revision, TypedDatabase: typedShop(), Reason: "x"}, "test operator"); !errors.As(err, &failed) || !strings.Contains(failed.Detail, "has a wp-config.php") || len(f.databases) != 0 {
		t.Fatalf("typed database at a WordPress copy: %v %v", err, f.databases)
	}
	if _, err := s.migrateDatabase(ctx, a.ID, MigrateDatabaseInput{Migration: m.ID, Database: "blog_wordpress", ExpectedRevision: a.Revision, Reason: "x"}, "test operator"); err != nil || len(f.databases) != 1 || !strings.HasPrefix(f.databases[0], "wordpress into blog_wordpress as ") {
		t.Fatalf("WordPress copy: %v %v", err, f.databases)
	}
}

// A database is typed in only for a website on another Linux server, and
// a request with one stays within its bounds.
func TestTypedDatabaseOnlyForAnotherLinuxServer(t *testing.T) {
	s, f, _ := migrateStore(t)
	ssh := pinnedMigration(t, s)
	if _, err := s.planMigration(context.Background(), ssh.ID, MigrationPlanInput{Username: "fixtureacct", TypedDatabase: typedShop(), Reason: "x"}, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a cPanel move with a typed database: %v", err)
	}
	if len(f.commands) != 0 {
		t.Fatalf("the old server was asked: %v", f.commands)
	}
	in := MigrationPlanInput{Username: "blog", Site: "blog.example.test", TypedDatabase: typedShop(), Reason: "x"}
	if !validMigrationPlan(in, "a") {
		t.Fatal("a typed database was refused")
	}
	for _, bad := range []func(*MigrationPlanInput){
		func(in *MigrationPlanInput) { in.Site = "" },
		func(in *MigrationPlanInput) { in.CPanel = &CPanelAnswers{} },
		func(in *MigrationPlanInput) {
			in.TypedDatabase = &TypedDatabase{Name: strings.Repeat("a", 257), User: "u", Password: "p"}
		},
		func(in *MigrationPlanInput) {
			in.TypedDatabase = &TypedDatabase{Name: "a", User: "u", Password: strings.Repeat("p", 4097)}
		},
		func(in *MigrationPlanInput) {
			in.TypedDatabase = &TypedDatabase{Name: "a", User: "u\xff", Password: "p"}
		},
	} {
		x := in
		x.TypedDatabase = typedShop()
		bad(&x)
		if validMigrationPlan(x, "a") {
			t.Fatalf("taken: %+v", x)
		}
	}
}

// Over the broker's HTTP the plan and the copy take typed_database, and a
// refusal answers the step and the broker's words without the password.
func TestTypedDatabaseOverHTTP(t *testing.T) {
	s, _, m, _ := typedMigrate(t)
	h := handler(s)
	call := func(path string, input map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]any{"actor": "test operator", "input": input})
		req := httptest.NewRequest("POST", "http://unix"+path, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	typed := map[string]any{"name": "shop", "user": "shopuser", "password": typedSecret}
	rec := call("/v1/migrations/"+m.ID+"/plan", map[string]any{"username": "blog", "site": "blog.example.test", "typed_database": typed, "reason": "x"})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"name":"blog_shop"`) {
		t.Fatalf("plan over HTTP: %d %s", rec.Code, rec.Body)
	}
	noSecret(t, "the plan over HTTP", rec.Body.String())
	wrong := map[string]any{"name": "shop", "user": "shopuser", "password": typedSecret + "x"}
	rec = call("/v1/migrations/"+m.ID+"/plan", map[string]any{"username": "blog", "site": "blog.example.test", "typed_database": wrong, "reason": "x"})
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), `"step":"database"`) || !strings.Contains(rec.Body.String(), "The password typed in does not sign in") {
		t.Fatalf("a refusal over HTTP: %d %s", rec.Code, rec.Body)
	}
	noSecret(t, "a refusal over HTTP", rec.Body.String())
	// A key the typed database does not have is refused.
	extra := map[string]any{"name": "shop", "user": "shopuser", "password": typedSecret, "host": "db.example.test"}
	if rec = call("/v1/migrations/"+m.ID+"/plan", map[string]any{"username": "blog", "site": "blog.example.test", "typed_database": extra, "reason": "x"}); rec.Code != 400 {
		t.Fatalf("an unknown key: %d %s", rec.Code, rec.Body)
	}
	a := createFixtureNamed(t, s, "blog", "blog.example.test")
	rec = call("/v1/accounts/"+a.ID+"/migrate-database", map[string]any{"migration": m.ID, "database": "blog_shop", "expected_revision": a.Revision, "typed_database": typed, "reason": "x"})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"database":"blog_shop"`) {
		t.Fatalf("copy over HTTP: %d %s", rec.Code, rec.Body)
	}
}
