package hostaccounts

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// The broker's start takes the soft disk limit of earlier releases off every
// website's user, also a suspended one's and one's with an unfinished web
// operation, and off no account without a website. No record changes.
func TestStartTakesTheSoftDiskLimitOff(t *testing.T) {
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
	if err := s.removeSoftQuotasAtStart(ctx); err != nil || f.softQuotasRemoved != nil {
		t.Fatalf("without a website: %v, %v", err, f.softQuotasRemoved)
	}
	running := liveSite(t, s, account("running"))
	suspended := liveSite(t, s, account("suspended"))
	if _, err := s.setState(ctx, suspended.ID, StateInput{State: "suspended", ExpectedRevision: suspended.Revision, Reason: "Unpaid"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	account("nosite")
	unfinished := account("unfinished")
	f.failure = "web-after"
	if _, err := s.setWeb(ctx, unfinished.ID, WebInput{PHPVersion: "8.3", QuotaMiB: 200, ExpectedRevision: unfinished.Revision, Reason: "Go live"}, "test operator"); !errors.Is(err, ErrRecovery) {
		t.Fatalf("an interrupted web operation: %v", err)
	}
	f.failure = ""

	records := func() []record {
		t.Helper()
		items, err := s.records()
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	before := records()
	if err := s.removeSoftQuotasAtStart(ctx); err != nil {
		t.Fatal(err)
	}
	want := []int{running.UID, suspended.UID, unfinished.UID}
	slices.Sort(want)
	if len(f.softQuotasRemoved) != 1 || !slices.Equal(slices.Sorted(slices.Values(f.softQuotasRemoved[0])), want) {
		t.Fatalf("soft limits taken off %v, want %v", f.softQuotasRemoved, want)
	}
	for i, r := range records() {
		if r.Account.Revision != before[i].Account.Revision || r.Web != before[i].Web || (r.Pending == nil) != (before[i].Pending == nil) {
			t.Fatalf("%s: the record changed", r.Account.Username)
		}
	}

	f.softQuotaErr = ErrUnavailable
	if err := s.removeSoftQuotasAtStart(ctx); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a failure is not told: %v", err)
	}
	// Without the web operation there is no disk limit to look after.
	f.softQuotaErr, f.softQuotasRemoved, s.web = nil, nil, nil
	if err := s.removeSoftQuotasAtStart(ctx); err != nil || f.softQuotasRemoved != nil {
		t.Fatalf("without the web operation: %v, %v", err, f.softQuotasRemoved)
	}
}
