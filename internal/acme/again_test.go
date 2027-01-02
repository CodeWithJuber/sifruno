package acme

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// refused asks for a certificate, then 3 minutes later adds www and is
// refused as too soon.
func refused(t *testing.T) (*managerFixture, Site) {
	t.Helper()
	f := newManagerFixture(t)
	id := strings.Repeat("9", 32)
	if _, _, err := f.m.Secure(context.Background(), id, "example.com", 1); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(3 * time.Minute)
	site := Site{AccountID: id, Domain: "example.com", Aliases: []string{"www.example.com"}, Covered: []string{"example.com"}, NotAfter: f.installer.notAfter, Revision: 2, Active: true, Live: true}
	f.sites.sites = []Site{site}
	f.issuer.domains = nil
	if err := f.m.Refresh(context.Background(), site); !errors.Is(err, ErrTooSoon) {
		t.Fatalf("a refresh 3 minutes after an order: %v", err)
	}
	return f, site
}

// TestARefusedRefreshIsAskedWhenItsLogSays: the loop comes back an hour
// after the last attempt, not 6 hours after it, and asks for every name.
func TestARefusedRefreshIsAskedWhenItsLogSays(t *testing.T) {
	f, _ := refused(t)
	if got := f.m.nextWait(); got != 57*time.Minute {
		t.Fatalf("next check in %v, want 57m", got)
	}
	f.now = f.now.Add(56 * time.Minute)
	if got := f.m.check(context.Background()); len(f.issuer.domains) != 0 || got != minWait {
		t.Fatalf("before the hour: asked %q, next in %v", f.issuer.domains, got)
	}
	f.now = f.now.Add(time.Minute)
	f.m.check(context.Background())
	if !slices.Equal(f.issuer.domains, []string{"example.com,www.example.com"}) {
		t.Fatalf("at the hour: asked %q", f.issuer.domains)
	}
	if r, _ := f.m.records.get(f.sites.sites[0].AccountID); r.Again {
		t.Fatal("still remembered after its order")
	}
}

// TestARefusedRefreshIsAskedAfterARestart: the panel opened again on the same
// state asks at the time its log named, once, also when that time passed while
// it was stopped.
func TestARefusedRefreshIsAskedAfterARestart(t *testing.T) {
	for name, stopped := range map[string]time.Duration{"within the hour": 10 * time.Minute, "over the hour": 5 * time.Hour} {
		f, site := refused(t)
		again := func() {
			t.Helper()
			list, err := openRecords(filepath.Dir(f.m.records.path), f.m.log)
			if err != nil {
				t.Fatal(err)
			}
			f.m.records = list
		}
		again()
		f.now = f.now.Add(stopped)
		f.m.check(context.Background())
		if stopped < time.Hour {
			if got := f.m.nextWait(); len(f.issuer.domains) != 0 || got != 47*time.Minute {
				t.Fatalf("%s: asked %q, next in %v, want 47m", name, f.issuer.domains, got)
			}
			f.now = f.now.Add(47 * time.Minute)
			f.m.check(context.Background())
		}
		if !slices.Equal(f.issuer.domains, []string{"example.com,www.example.com"}) {
			t.Fatalf("%s: asked %q", name, f.issuer.domains)
		}
		// Asked is asked: another restart does not ask again.
		again()
		if r, _ := f.m.records.get(site.AccountID); r.Again {
			t.Errorf("%s: still remembered after its order and a restart", name)
		}
		f.m.check(context.Background())
		if len(f.issuer.domains) != 1 {
			t.Errorf("%s: asked again: %q", name, f.issuer.domains)
		}
	}
}

// TestAnOldPanelReadsTheListOfRefusedSites: what 0.9.12 knows of the two files
// is still all it needs, since it refuses a field of certificates.json it does
// not know.
func TestAnOldPanelReadsTheListOfRefusedSites(t *testing.T) {
	f, site := refused(t)
	raw, err := os.ReadFile(f.m.records.path)
	if err != nil || strings.Contains(strings.ToLower(string(raw)), "again") {
		t.Fatalf("certificates.json: %s, %v", raw, err)
	}
	raw, err = os.ReadFile(f.m.records.holdsPath)
	if err != nil || !strings.Contains(string(raw), `"again":["`+site.AccountID+`"]`) {
		t.Fatalf("certificates-left-out.json: %s, %v", raw, err)
	}
}

// TestARefusedRefreshIsForgotten: nothing is asked, and the loop does not
// spin, when the site no longer needs or cannot take a certificate at that
// time, or the week after a refused install is not over.
func TestARefusedRefreshIsForgotten(t *testing.T) {
	for name, change := range map[string]func(*Site){
		"alias removed": func(s *Site) { s.Aliases = nil },
		"suspended":     func(s *Site) { s.Active = false },
		"not live":      func(s *Site) { s.Live = false },
	} {
		f, _ := refused(t)
		change(&f.sites.sites[0])
		f.now = f.now.Add(57 * time.Minute)
		wait := f.m.check(context.Background())
		r, _ := f.m.records.get(f.sites.sites[0].AccountID)
		if len(f.issuer.domains) != 0 || wait < time.Hour || r.Again {
			t.Errorf("%s: asked %q, next in %v, remembered %v", name, f.issuer.domains, wait, r.Again)
		}
	}
	// Gone, or another domain: the record and its memory go.
	for name, sites := range map[string][]Site{"gone": nil, "new domain": {{AccountID: strings.Repeat("9", 32), Domain: "example.org"}}} {
		f, _ := refused(t)
		f.sites.sites = sites
		if wait := f.m.check(context.Background()); wait != checkEvery || len(f.m.records.all()) != 0 {
			t.Errorf("%s: next in %v, records %v", name, wait, f.m.records.all())
		}
	}
}

func TestARefusedRefreshKeepsTheWeekAfterARefusedInstall(t *testing.T) {
	f, site := refused(t)
	f.m.records.change(site.AccountID, func(r *record) { r.LastResult = ErrInstall.Error() })
	f.now = f.now.Add(2 * time.Hour)
	f.m.check(context.Background())
	if len(f.issuer.domains) != 0 {
		t.Fatalf("asked within the week: %q", f.issuer.domains)
	}
	f.now = f.now.Add(installRetryEvery)
	f.m.check(context.Background())
	if len(f.issuer.domains) != 1 {
		t.Fatalf("after the week: %q", f.issuer.domains)
	}
}

// TestARefusedRefreshWakesTheLoop: the sleeping loop sets its timer again,
// so it does not sleep past the time the log names.
func TestARefusedRefreshWakesTheLoop(t *testing.T) {
	f := newManagerFixture(t)
	type sleep struct {
		d    time.Duration
		ring chan time.Time
	}
	sleeps := make(chan sleep, 8)
	f.m.after = func(d time.Duration) <-chan time.Time {
		s := sleep{d, make(chan time.Time, 1)}
		sleeps <- s
		return s.ring
	}
	next := func() sleep {
		t.Helper()
		select {
		case s := <-sleeps:
			return s
		case <-time.After(10 * time.Second):
			t.Fatal("the loop set no timer")
			return sleep{}
		}
	}
	id := strings.Repeat("9", 32)
	if _, _, err := f.m.Secure(context.Background(), id, "example.com", 1); err != nil {
		t.Fatal(err)
	}
	site := Site{AccountID: id, Domain: "example.com", Covered: []string{"example.com"}, NotAfter: f.installer.notAfter, Revision: 2, Active: true, Live: true}
	f.sites.sites = []Site{site}
	f.issuer.domains = nil
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	first := next()
	f.now = f.now.Add(firstCheck)
	first.ring <- f.now
	if s := next(); s.d != checkEvery {
		t.Fatalf("asleep for %v", s.d)
	}
	f.now = f.now.Add(time.Minute)
	site.Aliases = []string{"www.example.com"}
	f.sites.sites = []Site{site}
	if err := f.m.Refresh(ctx, site); !errors.Is(err, ErrTooSoon) {
		t.Fatal(err)
	}
	woken := next()
	if woken.d != 57*time.Minute {
		t.Fatalf("woken to sleep %v, want 57m", woken.d)
	}
	f.now = f.now.Add(woken.d)
	woken.ring <- f.now
	next()
	if !slices.Equal(f.issuer.domains, []string{"example.com,www.example.com"}) {
		t.Fatalf("asked %q", f.issuer.domains)
	}
}
