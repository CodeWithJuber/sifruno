package acme

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	legoacme "github.com/go-acme/lego/v5/acme"
)

// leftOutFile is the file, beside certificates.json, of the aliases the
// panel leaves out of a site's certificate for a while.
const leftOutFile = "certificates-left-out.json"

// caaProblem is lego's error for an order one of whose domains has a CAA
// record for another certificate authority.
func caaProblem(name string) error {
	return fmt.Errorf("resolver: one or more domains had a problem: [%s: invalid challenge: %w]", name, &legoacme.ProblemDetails{Type: legoacme.CaaErrorType, Detail: "CAA record for " + name + " prevents issuance", HTTPStatus: 403})
}

// restart opens the manager again over the same state directory, as a
// panel that restarts does.
func (f *managerFixture) restart(t *testing.T) {
	t.Helper()
	m, err := NewManager(f.issuer, f.m.installer, f.sites, f.dir)
	if err != nil {
		t.Fatal(err)
	}
	m.log = f.log
	if m.records, err = openRecords(f.dir, f.log); err != nil {
		t.Fatal(err)
	}
	m.now = func() time.Time { return f.now }
	f.m = m
}

// TestLoopLeavesAStoppedAliasOutForADay drives the renewal loop as Run does
// (each check answers the wait before the next one), over the fake issuer,
// broker and clock, and logs every check, every line the manager writes and
// every order: run it with -v for the transcript. No real certificate
// authority is used. example.com's certificate runs out in 10 days; its
// alias shop.example.net has a CAA record for another authority, its alias
// www.example.com is fine.
//
// The first check orders all three names, which fails, and falls back to
// example.com alone. The next checks ask without shop.example.net: no failed
// order. A day after the failure all three are asked for again, once. The
// state survives a restart. When the CAA record is fixed, the next try a day
// later gets all three; when the alias is removed instead, the remaining
// names are asked for at once.
func TestLoopLeavesAStoppedAliasOutForADay(t *testing.T) {
	day := 24 * time.Hour
	id := strings.Repeat("b", 32)
	all := "example.com,shop.example.net,www.example.com"
	setup := func(t *testing.T) (*managerFixture, func(note string) ([]string, []string, time.Duration)) {
		f := newManagerFixture(t)
		f.m.installer = brokerFake{sites: f.sites, next: f.installer}
		f.issuer.failNames = map[string]error{"shop.example.net": caaProblem("shop.example.net")}
		s := Site{AccountID: id, Domain: "example.com", Aliases: []string{"shop.example.net", "www.example.com"}, Covered: []string{"example.com", "shop.example.net", "www.example.com"}, Revision: 7, Active: true, Live: true, NotAfter: f.now.Add(10 * day)}
		f.sites.sites = []Site{s}
		f.m.records.change(id, func(r *record) {
			r.Domain, r.NotAfter, r.LastAttempt, r.LastResult = s.Domain, s.NotAfter, f.now.Add(-80*day), "installed"
		})
		t.Log("No real certificate authority: the issuer, the broker and the clock are fakes.")
		run := func(note string) ([]string, []string, time.Duration) {
			t.Helper()
			t.Logf("--- check at %s: %s", f.now.UTC().Format(time.RFC3339), note)
			f.log.Reset()
			ordered, failed := len(f.issuer.domains), len(f.issuer.failed)
			wait := f.m.check(context.Background())
			for _, line := range f.lines() {
				if line != "" {
					t.Log(line)
				}
			}
			orders, fails := slices.Clone(f.issuer.domains[ordered:]), slices.Clone(f.issuer.failed[failed:])
			t.Logf("orders: %q; failed: %q; aliases waiting: %q; next check in %v", orders, fails, f.m.Waiting(id), wait)
			return orders, fails, wait
		}
		return f, run
	}
	expect := func(t *testing.T, check string, orders, fails []string, wantOrders, wantFails []string) {
		t.Helper()
		if !slices.Equal(orders, wantOrders) || !slices.Equal(fails, wantFails) {
			t.Errorf("%s: ordered %q, failed %q; want %q, %q", check, orders, fails, wantOrders, wantFails)
		}
	}
	says := func(t *testing.T, f *managerFixture, check, text string) {
		t.Helper()
		if !strings.Contains(f.log.String(), text) {
			t.Errorf("%s: the log does not say %q:\n%s", check, text, f.log)
		}
	}
	waiting := func(t *testing.T, f *managerFixture, check string, want ...string) {
		t.Helper()
		if got := f.m.Waiting(id); !slices.Equal(got, want) && (len(got) != 0 || len(want) != 0) {
			t.Errorf("%s: aliases waiting %q, want %q", check, got, want)
		}
	}

	t.Run("the alias is fixed", func(t *testing.T) {
		f, run := setup(t)
		orders, fails, wait := run("example.com's certificate runs out in 10 days; shop.example.net has a CAA record for another authority")
		expect(t, "check 1", orders, fails, []string{all, "example.com"}, []string{all})
		says(t, f, "check 1", "the panel leaves shop.example.net out of the site's certificate until 2026-11-24T10:00:00Z and asks for all of its domains again at its first look after that, or sooner if the site's aliases change")
		waiting(t, f, "check 1", "shop.example.net", "www.example.com")
		if saved, err := os.ReadFile(filepath.Join(f.dir, leftOutFile)); err != nil {
			t.Errorf("check 1: %v", err)
		} else {
			t.Logf("%s: %s", leftOutFile, bytes.TrimSpace(saved))
		}

		f.now = f.now.Add(wait)
		orders, fails, wait = run("12 hours later")
		expect(t, "check 2", orders, fails, []string{"example.com,www.example.com"}, nil)
		says(t, f, "check 2", "asks without shop.example.net until 2026-11-24T10:00:00Z, since an order with it failed at 2026-11-23T10:00:00Z (reason: caa)")
		waiting(t, f, "check 2", "shop.example.net")

		f.now = f.now.Add(wait)
		orders, fails, wait = run("a day after the failed order")
		expect(t, "check 3", orders, fails, []string{all}, []string{all})
		says(t, f, "check 3", "asks for all of the site's domains again, shop.example.net included")
		says(t, f, "check 3", "the installed certificate stays, and the panel leaves shop.example.net out of the site's certificate until 2026-11-25T10:00:00Z")
		waiting(t, f, "check 3", "shop.example.net")

		f.restart(t)
		t.Log("--- the panel restarts")
		f.now = f.now.Add(wait)
		orders, fails, wait = run("after the restart")
		expect(t, "check 4", orders, fails, nil, nil)
		waiting(t, f, "check 4", "shop.example.net")

		delete(f.issuer.failNames, "shop.example.net")
		f.now = f.now.Add(wait)
		orders, fails, wait = run("shop.example.net's CAA record was fixed")
		expect(t, "check 5", orders, fails, []string{all}, nil)
		waiting(t, f, "check 5")

		f.now = f.now.Add(wait)
		orders, fails, _ = run("nothing changed")
		expect(t, "check 6", orders, fails, nil, nil)
		if saved, err := os.ReadFile(filepath.Join(f.dir, leftOutFile)); err != nil || strings.Contains(string(saved), "shop.example.net") {
			t.Errorf("after the fix %s: %s %v", leftOutFile, saved, err)
		}
		t.Logf("installs: %q", f.installer.calls)
	})

	t.Run("the alias is removed", func(t *testing.T) {
		f, run := setup(t)
		orders, fails, wait := run("example.com's certificate runs out in 10 days; shop.example.net has a CAA record for another authority")
		expect(t, "check 1", orders, fails, []string{all, "example.com"}, []string{all})
		f.now = f.now.Add(wait)
		orders, fails, wait = run("12 hours later")
		expect(t, "check 2", orders, fails, []string{"example.com,www.example.com"}, nil)

		// The website's domains page takes shop.example.net off and adds
		// blog.example.com, and asks for the certificate at once (Refresh).
		f.now = f.now.Add(2 * time.Hour)
		f.sites.sites[0].Aliases = []string{"www.example.com", "blog.example.com"}
		t.Logf("--- refresh at %s: shop.example.net removed and blog.example.com added on the website's domains page", f.now.UTC().Format(time.RFC3339))
		f.log.Reset()
		ordered := len(f.issuer.domains)
		if err := f.m.Refresh(context.Background(), f.sites.sites[0]); err != nil {
			t.Errorf("refresh: %v", err)
		}
		for _, line := range f.lines() {
			t.Log(line)
		}
		t.Logf("orders: %q", f.issuer.domains[ordered:])
		if got := f.issuer.domains[ordered:]; !slices.Equal(got, []string{"example.com,www.example.com,blog.example.com"}) {
			t.Errorf("refresh: ordered %q", got)
		}
		says(t, f, "refresh", "the site's aliases changed, so the panel no longer leaves out shop.example.net, left out since 2026-11-23T10:00:00Z (reason: caa)")
		waiting(t, f, "refresh")

		f.now = f.now.Add(wait - 2*time.Hour)
		orders, fails, _ = run("nothing changed")
		expect(t, "check 3", orders, fails, nil, nil)
		t.Logf("installs: %q", f.installer.calls)
	})
}

// TestAliasChangeEndsTheHoldAtOnce: while an alias is left out, a change of
// the site's aliases asks for all of them at once, the stopped alias
// included; the next look leaves it out again. Removing the stopped alias
// ends its hold; adding it again asks for it at once.
func TestAliasChangeEndsTheHoldAtOnce(t *testing.T) {
	f := newManagerFixture(t)
	id := strings.Repeat("6", 32)
	f.issuer.failNames = map[string]error{"shop.example.net": caaProblem("shop.example.net")}
	site := Site{AccountID: id, Domain: "example.com", Aliases: []string{"shop.example.net", "www.example.com"}, Covered: []string{"example.com", "shop.example.net", "www.example.com"}, NotAfter: f.now.Add(10 * 24 * time.Hour), Revision: 7, Active: true, Live: true}
	refresh := func(step string, want error, orders ...string) {
		t.Helper()
		f.issuer.domains = nil
		f.log.Reset()
		if err := f.m.Refresh(context.Background(), site); !errors.Is(err, want) || want == nil && err != nil {
			t.Fatalf("%s: %v, want %v\n%s", step, err, want, f.log)
		}
		if !slices.Equal(f.issuer.domains, orders) {
			t.Fatalf("%s: ordered %q, want %q\n%s", step, f.issuer.domains, orders, f.log)
		}
	}
	refresh("the expiring certificate", nil, "example.com,shop.example.net,www.example.com", "example.com")
	site.Covered, site.NotAfter = []string{"example.com"}, f.installer.notAfter

	f.now = f.now.Add(2 * time.Hour)
	site.Aliases = []string{"shop.example.net", "www.example.com", "blog.example.com"}
	refresh("an alias added", ErrAuthority, "example.com,shop.example.net,www.example.com,blog.example.com")
	if !strings.Contains(f.log.String(), "the site's aliases changed, so the panel no longer leaves out shop.example.net") {
		t.Fatalf("log:\n%s", f.log)
	}

	f.now = f.now.Add(2 * time.Hour)
	refresh("the next look", nil, "example.com,www.example.com,blog.example.com")
	site.Covered = []string{"example.com", "www.example.com", "blog.example.com"}
	if got := f.m.Waiting(id); !slices.Equal(got, []string{"shop.example.net"}) {
		t.Fatalf("waiting %q", got)
	}

	f.now = f.now.Add(2 * time.Hour)
	site.Aliases = []string{"www.example.com", "blog.example.com"}
	refresh("the stopped alias removed", nil)
	if got := f.m.Waiting(id); len(got) != 0 {
		t.Fatalf("waiting %q", got)
	}

	f.now = f.now.Add(2 * time.Hour)
	site.Aliases = []string{"shop.example.net", "www.example.com", "blog.example.com"}
	refresh("the stopped alias added again", ErrAuthority, "example.com,shop.example.net,www.example.com,blog.example.com")
}

// TestLeftOutAliasesSurviveARestartAndOlderPanelsReadTheState: the aliases
// left out are kept in their own file, so certificates.json stays exactly
// what versions 0.1.0 and 0.2.0 read (they refuse a field they do not know,
// and would set the whole list aside). After a restart they are still left
// out. A state an older panel wrote, without that file, loads, and the site's
// aliases are asked for again.
func TestLeftOutAliasesSurviveARestartAndOlderPanelsReadTheState(t *testing.T) {
	f := newManagerFixture(t)
	id := strings.Repeat("7", 32)
	f.issuer.failNames = map[string]error{"shop.example.net": caaProblem("shop.example.net")}
	site := Site{AccountID: id, Domain: "example.com", Aliases: []string{"shop.example.net", "www.example.com"}, Covered: []string{"example.com", "shop.example.net", "www.example.com"}, NotAfter: f.now.Add(10 * 24 * time.Hour), Revision: 7, Active: true, Live: true}
	if err := f.m.Refresh(context.Background(), site); err != nil {
		t.Fatal(err)
	}

	// certificates.json as version 0.2.0 reads it: every field known.
	type v020Record struct {
		AccountID   string    `json:"account_id"`
		Domain      string    `json:"domain"`
		NotAfter    time.Time `json:"not_after"`
		LastAttempt time.Time `json:"last_attempt"`
		LastResult  string    `json:"last_result"`
		Waiting     []string  `json:"waiting,omitempty"`
		Copied      bool      `json:"copied,omitempty"`
	}
	raw, err := os.ReadFile(filepath.Join(f.dir, recordsFile))
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Version int          `json:"version"`
		Sites   []v020Record `json:"sites"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&old); err != nil || dec.More() || old.Version != 1 || len(old.Sites) != 1 || old.Sites[0].LastResult != "installed" {
		t.Fatalf("version 0.2.0 would not read %s: %v %+v", raw, err, old)
	}
	info, err := os.Stat(filepath.Join(f.dir, leftOutFile))
	if err != nil || info.Mode().Perm() != privateFileMode {
		t.Fatalf("%s: %v %v", leftOutFile, info, err)
	}

	f.restart(t)
	site.Covered, site.NotAfter = []string{"example.com"}, f.installer.notAfter
	f.now = f.now.Add(2 * time.Hour)
	f.issuer.domains, f.issuer.failed = nil, nil
	if err := f.m.Refresh(context.Background(), site); err != nil || !slices.Equal(f.issuer.domains, []string{"example.com,www.example.com"}) {
		t.Fatalf("after a restart: %v, ordered %q", err, f.issuer.domains)
	}

	// The state as an older panel left it: no file of aliases left out.
	if err := os.Remove(filepath.Join(f.dir, leftOutFile)); err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	site.Covered = []string{"example.com", "www.example.com"}
	f.now = f.now.Add(2 * time.Hour)
	f.issuer.domains = nil
	if err := f.m.Refresh(context.Background(), site); !errors.Is(err, ErrAuthority) || !slices.Equal(f.issuer.domains, []string{"example.com,shop.example.net,www.example.com"}) {
		t.Fatalf("an older panel's state: %v, ordered %q", err, f.issuer.domains)
	}
	if _, err := os.Stat(filepath.Join(f.dir, leftOutFile)); err != nil {
		t.Fatalf("the alias stopped again is not kept: %v", err)
	}
}

// TestUnusableLeftOutFileIsReplaced: the file of aliases left out is a hint.
// One that cannot be used is said once and replaced at the next change; the
// certificate list is read as ever. One from a newer panel, with fields this
// one does not know, is read.
func TestUnusableLeftOutFileIsReplaced(t *testing.T) {
	f := newManagerFixture(t)
	id := strings.Repeat("3", 32)
	f.m.records.change(id, func(r *record) {
		r.Domain, r.NotAfter, r.LastAttempt, r.LastResult = "example.com", f.now.Add(60*24*time.Hour), f.now.Add(-30*24*time.Hour), "installed"
	})
	site := Site{AccountID: id, Domain: "example.com", Aliases: []string{"shop.example.net"}, Covered: []string{"example.com"}, NotAfter: f.now.Add(60 * 24 * time.Hour), Revision: 3, Active: true, Live: true}
	path := filepath.Join(f.dir, leftOutFile)
	until := f.now.Add(12 * time.Hour).UTC().Format(time.RFC3339)
	newer := `{"version":1,"note":"from a newer panel","sites":[{"account_id":"` + id + `","domain":"example.com","aliases":["shop.example.net"],"site_aliases":["shop.example.net"],"reason":"caa","at":"2026-11-23T04:00:00Z","until":"` + until + `","tries":3},{"account_id":"gone","domain":"gone.example","aliases":["a.gone.example"],"site_aliases":["a.gone.example"],"until":"` + until + `"}]}`
	for _, c := range []struct {
		name, content string
		mode          os.FileMode
		usable        bool
	}{
		{"cut short", `{"version":1,"sites":[`, 0o600, false},
		{"another version", `{"version":2,"sites":[]}`, 0o600, false},
		{"readable by others", newer, 0o644, false},
		{"from a newer panel", newer, 0o600, true},
	} {
		if err := os.WriteFile(path, []byte(c.content), c.mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, c.mode); err != nil {
			t.Fatal(err)
		}
		f.log.Reset()
		f.restart(t)
		if got := len(f.m.records.all()); got != 1 {
			t.Fatalf("%s: %d records", c.name, got)
		}
		if aside, _ := filepath.Glob(filepath.Join(f.dir, recordsFile+".corrupt-*")); len(aside) != 0 {
			t.Fatalf("%s: the certificate list was set aside: %q", c.name, aside)
		}
		said := strings.Count(f.log.String(), "\n")
		if c.usable && said != 0 || !c.usable && (said != 1 || !strings.Contains(f.log.String(), path+" could not be used")) {
			t.Fatalf("%s: log %q", c.name, f.log)
		}
		f.issuer.domains = nil
		f.now = f.now.Add(time.Minute)
		if err := f.m.Refresh(context.Background(), site); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		// Read, the hold leaves the alias out; unusable, it is asked for.
		if asked := len(f.issuer.domains) == 1; asked == c.usable {
			t.Fatalf("%s: ordered %q", c.name, f.issuer.domains)
		}
		if !c.usable {
			saved, err := readPrivate(path, maxRecordsBytes)
			if err != nil || !json.Valid(saved) {
				t.Fatalf("%s: not replaced: %v %s", c.name, err, saved)
			}
			// The certificate installed: the site's record goes back.
			f.m.records.change(id, func(r *record) { r.LastAttempt = f.now.Add(-30 * 24 * time.Hour) })
		}
	}
}

// TestNoHoldWhenAskingAgainCannotHelp: a rate limit, an authority that did
// not answer and a refused install say nothing of an alias, so none is
// left out: the next look asks for all of the site's domains as before. A
// rate limit on an order made without a left-out alias leaves it out as
// before.
func TestNoHoldWhenAskingAgainCannotHelp(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		installErr error
	}{
		{"a rate limit", &legoacme.ProblemDetails{Type: legoacme.RateLimitedErrorType, Detail: "too many new orders recently", HTTPStatus: 429}, nil},
		{"no answer in time", context.DeadlineExceeded, nil},
		{"a refused install", nil, errors.New("account service: conflict")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newManagerFixture(t)
			id := strings.Repeat("8", 32)
			f.issuer.err, f.installer.err = tc.err, tc.installErr
			site := Site{AccountID: id, Domain: "example.com", Aliases: []string{"shop.example.net"}, Covered: []string{"example.com"}, NotAfter: f.now.Add(60 * 24 * time.Hour), Revision: 7, Active: true, Live: true}
			if err := f.m.Refresh(context.Background(), site); err == nil {
				t.Fatal("no error")
			}
			if _, err := os.Stat(filepath.Join(f.dir, leftOutFile)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("aliases left out after %s: %v", tc.name, err)
			}
			f.issuer.err, f.installer.err, f.issuer.domains = nil, nil, nil
			f.now = f.now.Add(8 * 24 * time.Hour)
			if err := f.m.Refresh(context.Background(), site); err != nil || !slices.Equal(f.issuer.domains, []string{"example.com,shop.example.net"}) {
				t.Fatalf("the next look: %v, ordered %q", err, f.issuer.domains)
			}
		})
	}

	f := newManagerFixture(t)
	id := strings.Repeat("9", 32)
	f.issuer.failNames = map[string]error{"shop.example.net": caaProblem("shop.example.net")}
	site := Site{AccountID: id, Domain: "example.com", Aliases: []string{"shop.example.net", "www.example.com"}, Covered: []string{"example.com"}, NotAfter: f.now.Add(60 * 24 * time.Hour), Revision: 7, Active: true, Live: true}
	if err := f.m.Refresh(context.Background(), site); !errors.Is(err, ErrAuthority) {
		t.Fatal(err)
	}
	f.issuer.err = &legoacme.ProblemDetails{Type: legoacme.RateLimitedErrorType, Detail: "too many new orders recently", HTTPStatus: 429}
	f.now = f.now.Add(2 * time.Hour)
	f.issuer.domains = nil
	if err := f.m.Refresh(context.Background(), site); !errors.Is(err, ErrRateLimited) || !slices.Equal(f.issuer.domains, []string{"example.com,www.example.com"}) {
		t.Fatalf("rate limited: %v, ordered %q", err, f.issuer.domains)
	}
	f.issuer.err = nil
	f.now = f.now.Add(2 * time.Hour)
	f.issuer.domains = nil
	if err := f.m.Refresh(context.Background(), site); err != nil || !slices.Equal(f.issuer.domains, []string{"example.com,www.example.com"}) {
		t.Fatalf("after the rate limit: %v, ordered %q", err, f.issuer.domains)
	}
}

// TestLeftOutAliasNeverStopsTheDomain: while an alias is left out, the
// site's expiring certificate is still renewed. When another alias stops
// that order too, it is left out as well and the site's domain is asked for
// alone.
func TestLeftOutAliasNeverStopsTheDomain(t *testing.T) {
	f := newManagerFixture(t)
	id := strings.Repeat("4", 32)
	f.issuer.failNames = map[string]error{"shop.example.net": caaProblem("shop.example.net")}
	site := Site{AccountID: id, Domain: "example.com", Aliases: []string{"shop.example.net", "www.example.com"}, Covered: []string{"example.com", "shop.example.net", "www.example.com"}, NotAfter: f.now.Add(10 * 24 * time.Hour), Revision: 7, Active: true, Live: true}
	if err := f.m.Refresh(context.Background(), site); err != nil {
		t.Fatal(err)
	}
	// The certificate installed runs out within the day, and
	// www.example.com now has a CAA record for another authority too.
	site.Covered, site.NotAfter = []string{"example.com"}, f.now.Add(5*24*time.Hour)
	f.issuer.failNames["www.example.com"] = caaProblem("www.example.com")
	f.now = f.now.Add(2 * time.Hour)
	f.issuer.domains, f.installer.calls = nil, nil
	f.log.Reset()
	if err := f.m.Refresh(context.Background(), site); err != nil {
		t.Fatalf("%v\n%s", err, f.log)
	}
	if !slices.Equal(f.issuer.domains, []string{"example.com,www.example.com", "example.com"}) || !slices.Equal(f.installer.calls, []string{id + " rev=7 chain example.com"}) {
		t.Fatalf("asked %q, installed %q\n%s", f.issuer.domains, f.installer.calls, f.log)
	}
	if got := f.m.Waiting(id); !slices.Equal(got, []string{"shop.example.net", "www.example.com"}) {
		t.Fatalf("waiting %q", got)
	}
	if !strings.Contains(f.log.String(), "the panel leaves shop.example.net, www.example.com out of the site's certificate until 2026-11-24T12:00:00Z") {
		t.Fatalf("log:\n%s", f.log)
	}
	// Both left out: nothing more is asked for until the day is over.
	site.NotAfter = f.installer.notAfter
	f.now = f.now.Add(2 * time.Hour)
	f.issuer.domains = nil
	if err := f.m.Refresh(context.Background(), site); err != nil || len(f.issuer.domains) != 0 {
		t.Fatalf("%v, asked %q", err, f.issuer.domains)
	}
}

// TestLeftOutAliasStaysOnTheInstalledCertificate: an alias the installed
// certificate names, that stops a new order (a CAA record added since it
// was issued), keeps https until that certificate is due: no certificate
// without it is asked for before then. Due, the site's other names are
// renewed without it, and no order fails.
func TestLeftOutAliasStaysOnTheInstalledCertificate(t *testing.T) {
	f := newManagerFixture(t)
	id := strings.Repeat("2", 32)
	f.issuer.failNames = map[string]error{"shop.example.net": caaProblem("shop.example.net")}
	// A person adds blog.example.com; the certificate names example.com and
	// shop.example.net for 60 more days.
	site := Site{AccountID: id, Domain: "example.com", Aliases: []string{"shop.example.net", "blog.example.com"}, Covered: []string{"example.com", "shop.example.net"}, NotAfter: f.now.Add(60 * 24 * time.Hour), Revision: 7, Active: true, Live: true}
	if err := f.m.Refresh(context.Background(), site); !errors.Is(err, ErrAuthority) || !slices.Equal(f.issuer.domains, []string{"example.com,shop.example.net,blog.example.com"}) {
		t.Fatalf("%v, ordered %q", err, f.issuer.domains)
	}
	f.now = f.now.Add(2 * time.Hour)
	f.issuer.domains = nil
	if err := f.m.Refresh(context.Background(), site); err != nil || len(f.issuer.domains) != 0 {
		t.Fatalf("a certificate without shop.example.net was asked for while it still names it: %v, ordered %q", err, f.issuer.domains)
	}
	site.NotAfter = f.now.Add(10 * 24 * time.Hour)
	f.now = f.now.Add(2 * time.Hour)
	if err := f.m.Refresh(context.Background(), site); err != nil || !slices.Equal(f.issuer.domains, []string{"example.com,blog.example.com"}) || len(f.issuer.failed) != 1 {
		t.Fatalf("due: %v, ordered %q, failed %q", err, f.issuer.domains, f.issuer.failed)
	}
}
