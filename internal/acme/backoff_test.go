package acme

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	legoacme "github.com/go-acme/lego/v5/acme"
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

// A refusal for that moment only (ErrNotNow) says nothing of the
// certificate: a change of the site waits its usual hour, the loop a day.
func TestAnInstallRefusedForTheMomentDoesNotWaitAWeek(t *testing.T) {
	f := newManagerFixture(t)
	id := strings.Repeat("b", 32)
	site := Site{AccountID: id, Domain: "example.com", Aliases: []string{"www.example.com"}, Revision: 2, Active: true, Live: true}
	f.sites.sites = []Site{site}
	f.installer.err = fmt.Errorf("%w: account service: conflict", ErrNotNow)
	if err := f.m.Refresh(context.Background(), site); !errors.Is(err, ErrInstall) || !errors.Is(err, ErrNotNow) || ReasonOf(err) != ReasonInstall {
		t.Fatalf("a refused install: %v, reason %q", err, ReasonOf(err))
	}
	f.installer.err = nil
	asked := func(after time.Duration, ask func()) int {
		f.now, f.issuer.domains = f.now.Add(after), nil
		ask()
		return len(f.issuer.domains)
	}
	loop := func() { f.m.check(context.Background()) }
	if n := asked(23*time.Hour, loop); n != 0 {
		t.Fatalf("the loop asked %d times within the day", n)
	}
	if got := f.m.nextWait(); got != time.Hour {
		t.Fatalf("the next check in %v, want 1h", got)
	}
	if n := asked(time.Hour, loop); n != 1 {
		t.Fatalf("the loop asked %d times after a day", n)
	}

	f.installer.err = ErrNotNow
	site.Aliases = append(site.Aliases, "shop.example.com")
	refresh := func() { _ = f.m.Refresh(context.Background(), site) }
	if n := asked(2*time.Hour, refresh); n != 1 {
		t.Fatalf("a changed site asked %d times", n)
	}
	if n := asked(59*time.Minute, refresh); n != 0 {
		t.Fatalf("a changed site asked %d times within the hour", n)
	}
	if n := asked(time.Minute, refresh); n != 1 {
		t.Fatalf("a changed site asked %d times after the hour", n)
	}
}

// The loop decides that a site is due, and before its turn comes a change
// of the site's domains asks for the certificate: that is one order.
func TestTheLoopAsksNothingForASiteJustAskedFor(t *testing.T) {
	f := newManagerFixture(t)
	id := strings.Repeat("c", 32)
	site := Site{AccountID: id, Domain: "example.com", Revision: 2, Active: true, Live: true, NotAfter: f.now.Add(10 * 24 * time.Hour)}
	f.sites.sites = []Site{site}
	f.m.records.change(id, func(r *record) {
		r.Domain, r.LastAttempt, r.LastResult, r.NotAfter = site.Domain, f.now.Add(-80*24*time.Hour), "installed", site.NotAfter
	})
	seen, _ := f.m.records.get(id)
	f.now = f.now.Add(time.Second)
	if err := f.m.Refresh(context.Background(), site); err != nil || len(f.issuer.domains) != 1 {
		t.Fatalf("the change: %v, asked %q", err, f.issuer.domains)
	}
	if err := f.m.renew(context.Background(), site, true, byLoop, seen.LastAttempt); err != nil || len(f.issuer.domains) != 1 || len(f.installer.calls) != 1 {
		t.Fatalf("the loop after it: %v, asked %q, installed %q", err, f.issuer.domains, f.installer.calls)
	}
	// With nothing in between it asks.
	seen, _ = f.m.records.get(id)
	if err := f.m.renew(context.Background(), site, true, byLoop, seen.LastAttempt); err != nil || len(f.issuer.domains) != 2 {
		t.Fatalf("the loop alone: %v, asked %q", err, f.issuer.domains)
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

// brokerFake stands in for the account broker behind the installer and the
// site list: it refuses a certificate for a site that is not live, as the
// account service does, and after an install reports the new certificate's
// expiry and names in the list, as the account list does.
type brokerFake struct {
	sites *sitesFake
	next  *installerFake
}

func (b brokerFake) Install(ctx context.Context, id string, revision uint64, certPEM, keyPEM []byte) (uint64, time.Time, error) {
	i := slices.IndexFunc(b.sites.sites, func(s Site) bool { return s.AccountID == id })
	if i < 0 || !b.sites.sites[i].Live {
		return 0, time.Time{}, errors.New("account service: conflict")
	}
	newRevision, notAfter, err := b.next.Install(ctx, id, revision, certPEM, keyPEM)
	if err == nil {
		s := &b.sites.sites[i]
		s.Revision, s.NotAfter, s.Covered = newRevision, notAfter, strings.Split(strings.TrimPrefix(string(certPEM), "chain "), ",")
	}
	return newRevision, notAfter, err
}

// TestLoopTranscript drives the renewal loop as Run does (each check
// answers the wait before the next one), over the fake issuer, broker and
// clock, and logs every check and every line the manager writes: run it
// with -v for the transcript. No real certificate authority is used. One
// website is not served (its site folder changed) and its certificate runs
// out in 10 days; another's alias has a CAA record for another authority.
func TestLoopTranscript(t *testing.T) {
	f := newManagerFixture(t)
	broker := brokerFake{sites: f.sites, next: f.installer}
	f.m.installer = broker
	day := 24 * time.Hour
	folder, aliased := strings.Repeat("a", 32), strings.Repeat("b", 32)
	f.issuer.failMany = fmt.Errorf("resolver: one or more domains had a problem: [shop.example.net: invalid challenge: %w]", &legoacme.ProblemDetails{Type: legoacme.CaaErrorType, Detail: "CAA record for shop.example.net prevents issuance", HTTPStatus: 403})
	for _, s := range []Site{
		{AccountID: folder, Domain: "folder.example", Covered: []string{"folder.example"}, Revision: 4, Active: true, NotAfter: f.now.Add(10 * day)},
		{AccountID: aliased, Domain: "example.com", Aliases: []string{"shop.example.net"}, Covered: []string{"example.com", "shop.example.net"}, Revision: 7, Active: true, Live: true, NotAfter: f.now.Add(10 * day)},
	} {
		f.sites.sites = append(f.sites.sites, s)
		f.m.records.change(s.AccountID, func(r *record) {
			r.Domain, r.NotAfter, r.LastAttempt, r.LastResult = s.Domain, s.NotAfter, f.now.Add(-80*day), "installed"
		})
	}
	t.Log("No real certificate authority: the issuer, the broker and the clock are fakes.")
	run := func(note string) time.Duration {
		t.Helper()
		t.Logf("--- check at %s: %s", f.now.UTC().Format(time.RFC3339), note)
		f.log.Reset()
		ordered := len(f.issuer.domains)
		wait := f.m.check(context.Background())
		for _, line := range f.lines() {
			if line != "" {
				t.Log(line)
			}
		}
		t.Logf("orders this check: %q; next check in %v", f.issuer.domains[ordered:], wait)
		return wait
	}

	wait := run("folder.example is not served; example.com's alias has a CAA record for another authority")
	if wait != checkEvery || !slices.Equal(f.issuer.domains, []string{"example.com,shop.example.net", "example.com"}) {
		t.Fatalf("first check: next in %v, orders %q", wait, f.issuer.domains)
	}
	if got := f.m.Waiting(aliased); !slices.Equal(got, []string{"shop.example.net"}) {
		t.Fatalf("waiting %q", got)
	}
	f.now = f.now.Add(wait)
	wait = run("nothing changed")
	if wait != checkEvery || slices.Contains(f.issuer.domains, "folder.example") {
		t.Fatalf("second check: next in %v, orders %q", wait, f.issuer.domains)
	}
	f.now = f.now.Add(wait)
	f.sites.sites[0].Live = true
	run("folder.example's folder was put back, so it is served again")
	if !slices.Contains(f.issuer.domains, "folder.example") {
		t.Fatalf("orders %q", f.issuer.domains)
	}
	if r, _ := f.m.records.get(folder); r.LastResult != "installed" || !r.NotAfter.Equal(f.installer.notAfter) {
		t.Fatalf("folder.example record %+v", r)
	}
	if r, _ := f.m.records.get(aliased); !r.NotAfter.Equal(f.installer.notAfter) {
		t.Fatalf("example.com record %+v", r)
	}
	t.Logf("installs: %q", f.installer.calls)
}
