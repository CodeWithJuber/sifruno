package acme

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// A refused install takes two rows of the account's journal, so the panel
// waits a week before it tries that site again; other failures wait 6 hours.
func TestRefusedInstallWaitsAWeek(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	refused := record{LastAttempt: now.Add(-24 * time.Hour), LastResult: ErrInstall.Error()}
	if due(time.Time{}, refused.LastAttempt.Add(retryWait(refused)), now) {
		t.Fatal("a site whose install was refused a day ago was tried again")
	}
	refused.LastAttempt = now.Add(-8 * 24 * time.Hour)
	if !due(time.Time{}, refused.LastAttempt.Add(retryWait(refused)), now) {
		t.Fatal("a site whose install was refused 8 days ago was not tried again")
	}
	dns := record{LastAttempt: now.Add(-7 * time.Hour), LastResult: ErrValidation.Error()}
	if !due(time.Time{}, dns.LastAttempt.Add(retryWait(dns)), now) {
		t.Fatal("a site that failed validation 7 hours ago was not tried again")
	}
}

// A website the web server does not serve (its PHP is off or its site
// folder changed) is not renewed while it is not: the account service
// would refuse the certificate, after an order was spent on it, and the
// refusal would hold the site back a week. Nothing is asked for or
// recorded, it is said once, and the loop does not come back sooner for
// it. Once the website is served again, the next check renews it.
func TestRenewalWaitsForTheWebsiteToBeServed(t *testing.T) {
	f := newManagerFixture(t)
	ctx := context.Background()
	id := strings.Repeat("a", 32)
	day := 24 * time.Hour
	notAfter, last := f.now.Add(10*day), f.now.Add(-80*day)
	f.m.records.change(id, func(r *record) {
		r.Domain, r.NotAfter, r.LastAttempt, r.LastResult = "shop.example", notAfter, last, "installed"
	})
	f.sites.sites = []Site{{AccountID: id, Domain: "shop.example", Revision: 4, Active: true, NotAfter: notAfter}}
	// What the account service answers for a site it does not serve.
	f.installer.err = errors.New("account service: conflict")
	for i := range 3 {
		if wait := f.m.check(ctx); wait != checkEvery {
			t.Errorf("check %d: next check in %v", i, wait)
		}
		f.now = f.now.Add(checkEvery)
	}
	if len(f.issuer.domains) != 0 || len(f.installer.calls) != 0 {
		t.Errorf("a website that is not served: asked for %q, installed %q", f.issuer.domains, f.installer.calls)
	}
	if r, _ := f.m.records.get(id); !r.LastAttempt.Equal(last) || r.LastResult != "installed" {
		t.Errorf("record %+v", r)
	}
	want := "acme: shop.example (account " + id + "): the certificate runs out on 2026-12-03 and is not renewed: the website is not served (its PHP is off or its site folder changed), and the account service installs a certificate only on a website it serves; the panel asks for none until the website is served again, and renews it at the first check after that"
	if got := f.lines(); !slices.Equal(got, []string{want}) {
		t.Errorf("log %q", got)
	}

	// Served again: the next check renews it.
	f.sites.sites[0].Live = true
	f.installer.err = nil
	f.issuer.domains, f.installer.calls = nil, nil
	f.log.Reset()
	f.m.check(ctx)
	if !slices.Equal(f.issuer.domains, []string{"shop.example"}) || !slices.Equal(f.installer.calls, []string{id + " rev=4 chain shop.example"}) {
		t.Fatalf("served again: asked for %q, installed %q", f.issuer.domains, f.installer.calls)
	}
	if r, _ := f.m.records.get(id); r.LastResult != "installed" || !r.NotAfter.Equal(f.installer.notAfter) {
		t.Fatalf("record %+v", r)
	}
}
