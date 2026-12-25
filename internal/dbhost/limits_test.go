package dbhost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

const testHash = "*0123456789ABCDEF0123456789ABCDEF01234567"

// created makes one user in each way the panel has and returns the CREATE
// USER statements it ran.
func created(t *testing.T, svc *LocalService, f *fakeRunner) []string {
	t.Helper()
	ctx := context.Background()
	f.stmts = nil
	if err := errors.Join(
		svc.CreateDatabase(ctx, "acct", "acct_wp"),
		svc.CreateUser(ctx, "acct", "acct_a", "pw"),
		svc.CreateUserStrict(ctx, "acct", "acct_b", "pw"),
		svc.CreateUserStrictWithLimit(ctx, "acct", "acct_c", "pw", 7),
		svc.CreateUserWithHashStrict(ctx, "acct", "acct_d", testHash),
		svc.CreateSignonUser(ctx, "acct", signonName, "pw", []string{"acct_wp"}),
	); err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(slices.Clone(f.stmts), func(s string) bool { return !strings.HasPrefix(s, "CREATE USER") })
}

// Every way to make a database user gives it a connection limit: the
// default, or the number an admin chose. A server with a limit of its own
// for every user keeps it: the user gets none then, which would override it.
func TestEveryNewUserHasAConnectionLimit(t *testing.T) {
	ctx := context.Background()
	svc, f := newTestService(t)
	want := []string{
		"CREATE USER IF NOT EXISTS 'acct_a'@'localhost' IDENTIFIED BY 'pw' WITH MAX_USER_CONNECTIONS 25",
		"CREATE USER 'acct_b'@'localhost' IDENTIFIED BY 'pw' WITH MAX_USER_CONNECTIONS 25",
		"CREATE USER 'acct_c'@'localhost' IDENTIFIED BY 'pw' WITH MAX_USER_CONNECTIONS 7",
		"CREATE USER 'acct_d'@'localhost' IDENTIFIED VIA mysql_native_password USING '" + testHash + "' WITH MAX_USER_CONNECTIONS 25",
		"CREATE USER '" + signonName + "'@'localhost' IDENTIFIED BY 'pw' WITH MAX_USER_CONNECTIONS 25",
	}
	f.rows = map[string][]string{sqlServerUserConnections: {"0"}}
	if got := created(t, svc, f); !slices.Equal(got, want) {
		t.Fatalf("statements\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// Their limits are settled, so the start-up pass leaves them alone; a
	// user CREATE USER IF NOT EXISTS may only have found is looked at.
	var unchecked []string
	users, _ := svc.AllUsers(ctx)
	for _, u := range users {
		if !u.LimitChecked {
			unchecked = append(unchecked, u.Name)
		}
	}
	if len(users) != 4 || !slices.Equal(unchecked, []string{"acct_a"}) {
		t.Fatalf("unchecked users %q of %+v", unchecked, users)
	}

	// The server has its own limit, also -1, which lets nobody in.
	for _, own := range []string{"40", "-1"} {
		svc, f = newTestService(t)
		f.rows = map[string][]string{sqlServerUserConnections: {own}}
		for i, got := range created(t, svc, f) {
			limited, _, _ := strings.Cut(want[i], " WITH MAX_USER_CONNECTIONS 25")
			if got != limited {
				t.Errorf("max_user_connections %s: %s", own, got)
			}
		}
		if users, _ = svc.ListUsers(ctx, "acct"); users[1].LimitChecked || !users[2].LimitChecked {
			t.Fatalf("a user without its own limit counts as settled: %+v", users)
		}
	}

	// The server does not say: the default holds.
	svc, f = newTestService(t)
	f.errs = map[string]error{sqlServerUserConnections: errors.New("ERROR 1193 (HY000)")}
	if got := created(t, svc, f); !slices.Equal(got, want) {
		t.Fatalf("unreadable max_user_connections: %q", got)
	}
}

// A user on another access host is a copy of the one on localhost, its
// connection limit included.
func TestAccessHostCopiesTheConnectionLimit(t *testing.T) {
	ctx := context.Background()
	for limit, clause := range map[string]string{"3": " WITH MAX_USER_CONNECTIONS 3", "0": "", "": " WITH MAX_USER_CONNECTIONS 25"} {
		svc, f := newTestService(t)
		if err := svc.CreateUserStrict(ctx, "acct", "acct_u", "pw"); err != nil {
			t.Fatal(err)
		}
		f.rows = map[string][]string{
			sqlUserAuth("acct_u", "localhost"):        {"mysql_native_password\t" + testHash},
			sqlUserConnections("acct_u", "localhost"): {limit},
		}
		if err := svc.AddAccessHost(ctx, "acct", "10.0.0.%"); err != nil {
			t.Fatal(err)
		}
		want := "CREATE USER IF NOT EXISTS 'acct_u'@'10.0.0.%' IDENTIFIED VIA `mysql_native_password` USING '" + testHash + "'" + clause
		if !slices.Contains(f.stmts, want) {
			t.Errorf("limit %q: missing %q in %q", limit, want, f.stmts)
		}
	}
}

// oldUsers registers users as a panel from before the default did.
func oldUsers(t *testing.T, svc *LocalService, owner string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := svc.Registry.putUser(User{Name: name, Owner: owner, Hosts: []string{"localhost"}}); err != nil {
			t.Fatal(err)
		}
	}
}

func alters(f *fakeRunner) []string {
	return slices.DeleteFunc(slices.Clone(f.stmts), func(s string) bool { return !strings.HasPrefix(s, "ALTER") })
}

func TestCapExistingUsersOnceAndOnlyTheRegistrys(t *testing.T) {
	ctx := context.Background()
	svc, f := newTestService(t)
	// Nothing to look at: the server is not asked.
	if report, err := svc.CapExistingUsers(ctx); err != nil || report != (CapReport{}) || len(f.stmts) != 0 {
		t.Fatalf("empty registry: %+v %v %q", report, err, f.stmts)
	}
	oldUsers(t, svc, "acct", "acct_app", "acct_gone", "acct_wp")
	oldUsers(t, svc, "beta", "beta_wp")
	if err := svc.Registry.putHost("acct", "10.0.0.%"); err != nil {
		t.Fatal(err)
	}
	if err := svc.CreateUserStrict(ctx, "acct", "acct_new", "pw"); err != nil {
		t.Fatal(err)
	}
	read := "SELECT User, Host, max_user_connections FROM mysql.user WHERE User IN ('acct_app', 'acct_gone', 'acct_wp', 'beta_wp') AND CONCAT(User, '@', Host) <> CURRENT_USER() ORDER BY User, Host"
	f.rows = map[string][]string{
		sqlServerUserConnections: {"0"},
		read: {
			"acct_app\tlocalhost\t5", // an admin's own number
			"acct_wp\t10.0.0.%\t0",
			"acct_wp\t192.0.2.7\t0", // not a host the panel made
			"acct_wp\tlocalhost\t0",
			"beta_wp\t10.0.0.%\t0", // another account's access host
			"beta_wp\tlocalhost\t0",
			"root\tlocalhost\t0", // not asked for
		},
	}
	f.stmts = nil
	report, err := svc.CapExistingUsers(ctx)
	if err != nil || report != (CapReport{Capped: 2, Kept: 1}) {
		t.Fatalf("report %+v, %v", report, err)
	}
	want := []string{sqlVersion, sqlServerUserConnections, read,
		"ALTER USER IF EXISTS 'acct_wp'@'10.0.0.%', 'acct_wp'@'localhost', 'beta_wp'@'localhost' WITH MAX_USER_CONNECTIONS 25"}
	if !slices.Equal(f.stmts, want) {
		t.Fatalf("statements\n%s\nwant\n%s", strings.Join(f.stmts, "\n"), strings.Join(want, "\n"))
	}

	// Once each, also after a restart of the panel: an admin who takes a
	// limit away afterwards keeps it that way.
	reopened, err := OpenRegistry(svc.Registry.path)
	if err != nil {
		t.Fatal(err)
	}
	svc.Registry = reopened
	f.stmts = nil
	if report, err = svc.CapExistingUsers(ctx); err != nil || report != (CapReport{}) || len(alters(f)) != 0 {
		t.Fatalf("second run: %+v %v %q", report, err, f.stmts)
	}
	for _, stmt := range f.stmts {
		if strings.Contains(stmt, "'acct_wp'") {
			t.Fatalf("a settled user was read again: %s", stmt)
		}
	}
	if users, _ := svc.ListUsers(ctx, "beta"); len(users) != 1 || users[0].Owner != "beta" || !slices.Equal(users[0].Hosts, []string{"localhost"}) || !users[0].LimitChecked {
		t.Fatalf("the entry changed beyond its mark: %+v", users)
	}
}

// The admin's own server-wide limit holds for users without one, so nothing
// changes and nothing is marked: they are looked at when it is gone.
func TestCapExistingUsersKeepsAServerWideLimit(t *testing.T) {
	svc, f := newTestService(t)
	oldUsers(t, svc, "acct", "acct_wp")
	f.rows = map[string][]string{sqlServerUserConnections: {"40"}}
	report, err := svc.CapExistingUsers(context.Background())
	if err != nil || report != (CapReport{ServerWide: 40}) || len(alters(f)) != 0 || svc.Registry.users("")[0].LimitChecked {
		t.Fatalf("report %+v, %v, %q", report, err, f.stmts)
	}
}

// Whatever fails is reported and tried again by the next call: nothing is
// marked, and the other batches still run.
func TestCapExistingUsersFailures(t *testing.T) {
	ctx := context.Background()
	svc, f := newTestService(t)
	var names, first []string
	for i := range capBatch + 1 {
		names = append(names, fmt.Sprintf("acct_u%03d", i))
	}
	oldUsers(t, svc, "acct", names...)
	f.rows = map[string][]string{sqlServerUserConnections: {"0"}, sqlUsersConnections(names[capBatch:]): {names[capBatch] + "\tlocalhost\t0"}}
	for _, name := range names[:capBatch] {
		first = append(first, name+"\tlocalhost\t0")
	}
	f.rows[sqlUsersConnections(names[:capBatch])] = first
	marked := func() (n int) {
		for _, u := range svc.Registry.users("") {
			if u.LimitChecked {
				n++
			}
		}
		return n
	}

	f.fail = true
	if _, err := svc.CapExistingUsers(ctx); !errors.Is(err, ErrUnavailable) || marked() != 0 {
		t.Fatalf("server down: %v, %d marked", err, marked())
	}
	f.fail = false
	f.errs = map[string]error{sqlServerUserConnections: errors.New("ERROR 1193 (HY000)")}
	if _, err := svc.CapExistingUsers(ctx); err == nil || len(alters(f)) != 0 || marked() != 0 {
		t.Fatalf("unknown server-wide limit: %v, %q", err, alters(f))
	}

	accounts := make([]string, capBatch)
	for i, name := range names[:capBatch] {
		accounts[i] = "'" + name + "'@'localhost'"
	}
	f.errs = map[string]error{sqlCapUsers(accounts, 25): errors.New("ERROR 1396 (HY000) at line 1: Operation ALTER USER failed")}
	report, err := svc.CapExistingUsers(ctx)
	if err == nil || report != (CapReport{Capped: 1}) || marked() != 1 {
		t.Fatalf("a failed batch: %+v, %v, %d marked", report, err, marked())
	}
	f.errs = nil
	for _, bad := range []string{names[0] + "\tlocalhost", names[0] + "\tlocalhost\tmany"} {
		f.rows[sqlUsersConnections(names[:capBatch])] = []string{bad}
		if _, err = svc.CapExistingUsers(ctx); err == nil || marked() != 1 {
			t.Fatalf("row %q: %v, %d marked", bad, err, marked())
		}
	}
	f.rows[sqlUsersConnections(names[:capBatch])] = first
	if report, err = svc.CapExistingUsers(ctx); err != nil || report.Capped != capBatch || marked() != capBatch+1 {
		t.Fatalf("the next call: %+v, %v, %d marked", report, err, marked())
	}

	// The mark cannot be written: reported, and the users are capped anyway.
	svc, f = newTestService(t)
	oldUsers(t, svc, "acct", "acct_wp")
	f.rows = map[string][]string{sqlServerUserConnections: {"0"}, sqlUsersConnections([]string{"acct_wp"}): {"acct_wp\tlocalhost\t0"}}
	if err = os.Mkdir(svc.Registry.path+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if report, err = svc.CapExistingUsers(ctx); err == nil || report.Capped != 1 || len(alters(f)) != 1 {
		t.Fatalf("unwritable registry: %+v, %v", report, err)
	}
}
