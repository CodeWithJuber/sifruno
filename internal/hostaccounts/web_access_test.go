package hostaccounts

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// The broker's start gives the web server's user of now every live
// website, protected folders included, and a website that cannot be done
// holds up no other.
func TestStartGrantsTheWebServersUserEveryWebsite(t *testing.T) {
	s, f := webStore(t)
	ctx := context.Background()
	account := func(name string) Account {
		t.Helper()
		a, err := s.create(ctx, CreateInput{Username: name, Domain: name + ".test", Reason: "Fixture"}, "test operator")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	first := liveSite(t, s, account("firstsite"))
	account("nosite")
	folders := liveSite(t, s, account("folders"))
	done := busy(s, folders.ID)
	if err := s.setSiteFolders(ctx, folders.ID, fixtureProtection(folders.ID), "test operator", "Move a website here"); err != nil {
		t.Fatal(err)
	}
	done()

	start := func() error {
		f.webGranted, f.realmGrants = nil, nil
		err := s.grantWebAccessAtStart(ctx)
		slices.Sort(f.webGranted)
		return err
	}
	before, err := s.list(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := start(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"firstsite", "folders"}; !slices.Equal(f.webGranted, want) {
		t.Fatalf("granted %v, want %v: every website and no account without one", f.webGranted, want)
	}
	if want := []string{siteName(folders.ID)}; !slices.Equal(f.realmGrants, want) {
		t.Fatalf("realm files granted for %v, want %v", f.realmGrants, want)
	}
	after, err := s.list(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := range before {
		if before[i].Revision != after[i].Revision {
			t.Fatalf("%s: the grant changed the record", before[i].Username)
		}
	}

	// A refused website is reported, and the others are done.
	f.grantRefused = first.Username
	if err := start(); !errors.Is(err, errWebAccessSkipped) {
		t.Fatalf("a refused website: %v", err)
	}
	if !slices.Contains(f.webGranted, "folders") || len(f.realmGrants) != 1 {
		t.Fatalf("the refused website held up another: %v %v", f.webGranted, f.realmGrants)
	}

	// Without the web operation there is no web server's user.
	s.web = nil
	if err := start(); err != nil || len(f.webGranted) != 0 {
		t.Fatalf("without --web-user: %v, granted %v", err, f.webGranted)
	}
}

// No new account takes a name of the accounts OpenLiteSpeed's package makes;
// a record that has one is still read.
func TestNoNewAccountTakesAWebServerName(t *testing.T) {
	s, _ := webStore(t)
	for _, name := range []string{"lsadm", "lswrkr"} {
		in := CreateInput{Username: name, Domain: "example.test", Reason: "Fixture"}
		if _, err := s.create(context.Background(), in, "test operator"); !errors.Is(err, ErrInvalid) {
			t.Errorf("create %s: %v", name, err)
		}
		if !validUsername(name) {
			t.Errorf("a stored record named %s would stop the broker", name)
		}
	}
}
