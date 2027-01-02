package dbhost

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

// fakeDumper writes a fixed dump and notes what it was asked for.
type fakeDumper struct {
	user, password, database string
	leaveOut                 []string
	during                   func()
	err                      error
}

func (f *fakeDumper) Dump(_ context.Context, user, password, database string, leaveOut []string, w io.Writer) error {
	f.user, f.password, f.database, f.leaveOut = user, password, database, leaveOut
	if f.during != nil {
		f.during()
	}
	_, _ = io.WriteString(w, "-- dump\n")
	return f.err
}

func downloadFixture(t *testing.T) (*LocalService, *fakeRunner, *fakeDumper) {
	t.Helper()
	svc, f := newTestService(t)
	for owner, db := range map[string]string{"alpha": "alpha_wp", "beta": "beta_wp"} {
		if err := svc.CreateDatabase(context.Background(), owner, db); err != nil {
			t.Fatal(err)
		}
	}
	f.stmts = nil
	d := &fakeDumper{}
	svc.Dumper = d
	return svc, f, d
}

func TestDumpDatabaseReadsOneDatabaseAsATemporaryUser(t *testing.T) {
	svc, f, d := downloadFixture(t)
	f.rows = map[string][]string{
		sqlViews("alpha_wp"):               {"6F6C64", "676F6F64", "612E620A63"},
		sqlCheckView("alpha_wp", "good"):   {"alpha_wp.good\tcheck\tstatus\tOK"},
		sqlCheckView("alpha_wp", "old"):    {"alpha_wp.old\tcheck\tError\tTable 'alpha_wp.gone' doesn't exist", "alpha_wp.old\tcheck\terror\tCorrupt"},
		sqlCheckView("alpha_wp", "a.b\nc"): {"alpha_wp.a.b", "c\tcheck\terror\tCorrupt"},
	}
	var out strings.Builder
	if err := svc.DumpDatabase(context.Background(), "alpha", "alpha_wp", &out); err != nil || out.String() != "-- dump\n" {
		t.Fatalf("%v %q", err, out.String())
	}
	if !dumpUserPattern.MatchString(d.user) || len(d.password) != 32 || d.database != "alpha_wp" || !slices.Equal(d.leaveOut, []string{"old", "a.b\nc"}) {
		t.Fatalf("asked for %+v", d)
	}
	create := slices.IndexFunc(f.stmts, func(s string) bool { return strings.HasPrefix(s, "CREATE USER") })
	if create < 0 {
		t.Fatal("no user was made")
	}
	want := "CREATE USER '" + d.user + "'@'localhost' IDENTIFIED BY '" + d.password + "' WITH MAX_USER_CONNECTIONS 2;\n" +
		"GRANT SELECT, SHOW VIEW, TRIGGER, EVENT ON `alpha\\_wp`.* TO '" + d.user + "'@'localhost';\n" +
		"GRANT SELECT ON mysql.proc TO '" + d.user + "'@'localhost'"
	if f.stmts[create] != want {
		t.Fatalf("made with\n%s\nwant\n%s", f.stmts[create], want)
	}
	if last := f.stmts[len(f.stmts)-1]; last != "DROP USER IF EXISTS '"+d.user+"'@'localhost';\nKILL HARD USER '"+d.user+"'@'localhost'" {
		t.Fatalf("the last statement is %q", last)
	}
	if svc.dumps.has(d.user) {
		t.Fatal("the download still counts as running")
	}
}

func TestDumpDatabaseRefusesWhatIsNotTheOwners(t *testing.T) {
	svc, f, d := downloadFixture(t)
	for _, c := range [][2]string{{"alpha", "beta_wp"}, {"", "alpha_wp"}, {"alpha", "alpha_none"}, {"alpha", "alpha_wp`"}, {"alpha", "--all-databases"}, {"alpha", "mysql"}} {
		if err := svc.DumpDatabase(context.Background(), c[0], c[1], io.Discard); err == nil {
			t.Fatalf("%q got %q", c[0], c[1])
		}
	}
	if d.user != "" || len(f.stmts) != 0 {
		t.Fatalf("something was asked of the server: %q", f.stmts)
	}
	f.fail = true
	if err := svc.DumpDatabase(context.Background(), "alpha", "alpha_wp", io.Discard); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestDumpDatabaseDropsItsUserWhateverHappens(t *testing.T) {
	svc, f, d := downloadFixture(t)
	dropped := func() bool {
		return slices.ContainsFunc(f.stmts, func(s string) bool { return strings.HasPrefix(s, "DROP USER IF EXISTS '"+d.user) })
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.during, d.err = cancel, errors.New("gone")
	if err := svc.DumpDatabase(ctx, "alpha", "alpha_wp", io.Discard); err == nil || !dropped() {
		t.Fatalf("%v, dropped %v", err, dropped())
	}
	// The server's refusal never carries the password on.
	d.during, d.err, f.stmts = nil, nil, nil
	svc.Run = refuseCreate{f}
	err := svc.DumpDatabase(context.Background(), "alpha", "alpha_wp", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "[secret]") {
		t.Fatal(err)
	}
}

// refuseCreate echoes a refused CREATE USER, as MariaDB can.
type refuseCreate struct{ *fakeRunner }

func (r refuseCreate) Run(ctx context.Context, sql string) ([]string, error) {
	if strings.HasPrefix(sql, "CREATE USER") {
		return nil, errors.New("ERROR 1064 near: " + sql)
	}
	return r.fakeRunner.Run(ctx, sql)
}

func TestSweepDumpUsersLeavesRunningDownloadsAlone(t *testing.T) {
	svc, f, d := downloadFixture(t)
	stale := "SifrunoDump_0123456789abcdef0123"
	d.during = func() {
		f.stmts = nil
		f.rows = map[string][]string{sqlDumpUsers: {stale, d.user, "SifrunoDump_x", "SifrunoDump_0123456789abcdef012'"}}
		if err := svc.SweepDumpUsers(context.Background()); err != nil {
			t.Error(err)
		}
		var drops []string
		for _, s := range f.stmts {
			if strings.HasPrefix(s, "DROP USER") {
				drops = append(drops, s)
			}
		}
		if len(drops) != 1 || !strings.Contains(drops[0], stale) {
			t.Errorf("dropped %q", drops)
		}
	}
	if err := svc.DumpDatabase(context.Background(), "alpha", "alpha_wp", io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestDumpArgsNameOneDatabaseAndNoPassword(t *testing.T) {
	args := dumpArgs("alpha_wp", []string{"old"})
	if args[0] != "--defaults-file=/dev/fd/3" || !slices.Equal(args[len(args)-3:], []string{"--ignore-table=alpha_wp.old", "--", "alpha_wp"}) {
		t.Fatalf("%q", args)
	}
	if err := (CLIDumper{Socket: "/run/x\"\n", Bin: "/bin/true"}).Dump(context.Background(), "u", "p", "alpha_wp", nil, io.Discard); err == nil {
		t.Fatal("a socket name that breaks the option file was taken")
	}
	// The program's own words reach the caller, cut to size, and the login
	// is what it reads on descriptor 3.
	script := t.TempDir() + "/dump"
	writeScript(t, script, "#!/bin/sh\ncat /dev/fd/3 >&2\nenv >&2\nexit 3\n")
	err := CLIDumper{Socket: "/run/my.sock", Bin: script}.Dump(context.Background(), "u1", "p1", "alpha_wp", nil, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "user=u1\npassword=p1") || !strings.Contains(err.Error(), `socket="/run/my.sock"`) || strings.Contains(err.Error(), "HOME=") {
		t.Fatal(err)
	}
}

func writeScript(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
		t.Fatal(err)
	}
}
