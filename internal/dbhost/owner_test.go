package dbhost

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// Usernames may hold "_": abc's d_shop has the same full name as the shop of
// account abc_d. The creates that adopt what exists must not hand it over.
func TestCreatesNeverTakeAnothersName(t *testing.T) {
	ctx := context.Background()
	const name = "abc_d_shop"
	for what, take := range map[string]func(*LocalService) error{
		"create database": func(s *LocalService) error { return s.CreateDatabase(ctx, "abc", name) },
		"create user":     func(s *LocalService) error { return s.CreateUser(ctx, "abc", name, "pw") },
		"rename database": func(s *LocalService) error {
			if err := s.CreateDatabase(ctx, "abc", "abc_x"); err != nil {
				t.Fatal(err)
			}
			_, err := s.RenameDatabase(ctx, "abc", "abc_x", "d_shop")
			return err
		},
		"rename user": func(s *LocalService) error {
			if err := s.CreateUser(ctx, "abc", "abc_x", "pw"); err != nil {
				t.Fatal(err)
			}
			return s.RenameUser(ctx, "abc", "abc_x", name)
		},
	} {
		t.Run(what, func(t *testing.T) {
			svc, f := newTestService(t)
			for _, err := range []error{
				svc.CreateDatabase(ctx, "abc_d", name),
				svc.CreateUser(ctx, "abc_d", name, "pw"),
				svc.SetPrivileges(ctx, "abc_d", name, name, []string{"ALL PRIVILEGES"}),
			} {
				if err != nil {
					t.Fatal(err)
				}
			}
			f.stmts = nil
			if err := take(svc); err == nil || !strings.Contains(err.Error(), "belongs to another account") {
				t.Fatalf("not refused: %v", err)
			}
			if slices.ContainsFunc(f.stmts, func(s string) bool { return strings.Contains(s, name) }) {
				t.Fatalf("the database server was asked: %q", f.stmts)
			}
			dbs, _ := svc.ListDatabases(ctx, "abc_d")
			users, _ := svc.ListUsers(ctx, "abc_d")
			if len(dbs) != 1 || !slices.Equal(dbs[0].Users, []string{name}) || len(users) != 1 {
				t.Fatalf("abc_d has databases %+v and users %+v", dbs, users)
			}
			if err := svc.DropDatabase(ctx, "abc", name); err == nil {
				t.Fatal("abc dropped abc_d's database")
			}
		})
	}
}

// A database and a user may have the same name and different owners in a
// registry from before the creates checked: each answers for its own kind.
func TestOwnerIsReadPerKind(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTestService(t)
	if err := svc.Registry.putDatabase(Database{Name: "abc_d_shop", Owner: "abc"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Registry.putUser(User{Name: "abc_d_shop", Owner: "abc_d"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetPassword(ctx, "abc", "abc_d_shop", "pw"); err == nil {
		t.Fatal("the database's owner set the password of another account's user")
	}
	if err := svc.SetPassword(ctx, "abc_d", "abc_d_shop", "pw"); err != nil {
		t.Fatalf("the user's own account: %v", err)
	}
	if err := svc.Registry.putDatabase(Database{Name: "abc_d_shop", Owner: "abc_d"}); err == nil {
		t.Fatal("a registry write moved a database to another account")
	}
}

// Creating one's own again stays harmless and keeps the database's users.
func TestCreateAgainKeepsUsers(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTestService(t)
	for _, err := range []error{
		svc.CreateDatabase(ctx, "abc", "abc_x"), svc.CreateUser(ctx, "abc", "abc_x", "pw"),
		svc.SetPrivileges(ctx, "abc", "abc_x", "abc_x", []string{"ALL PRIVILEGES"}), svc.CreateDatabase(ctx, "abc", "abc_x"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if dbs, _ := svc.ListDatabases(ctx, "abc"); len(dbs) != 1 || !slices.Equal(dbs[0].Users, []string{"abc_x"}) {
		t.Fatalf("databases %+v", dbs)
	}
}
