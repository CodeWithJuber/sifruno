package acme

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// A website's own certificate, installed by its owner on its page, is
// neither renewed nor replaced by the panel: not when it nears its end, not
// once it has ended, and not when a domain it does not name is added. The
// server's alerts say when it ends; the owner installs a new one or goes
// back to a free certificate.
func TestOwnCertificateIsLeftAlone(t *testing.T) {
	f := newManagerFixture(t)
	ctx := context.Background()
	id := strings.Repeat("0", 32)
	day := 24 * time.Hour
	site := Site{AccountID: id, Domain: "example.test", Aliases: []string{"www.example.test", "shop.example.test"},
		Covered: []string{"example.test", "www.example.test"}, Revision: 4, Active: true, Live: true,
		NotAfter: f.now.Add(10 * day), Own: true}
	f.sites.sites = []Site{site}
	for _, at := range []time.Time{f.now, f.now.Add(11 * day), f.now.Add(40 * day)} {
		f.now = at
		f.m.check(ctx)
		if err := f.m.Refresh(ctx, site); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.issuer.domains) != 0 || len(f.installer.calls) != 0 {
		t.Fatalf("asked for %q, installed %q", f.issuer.domains, f.installer.calls)
	}
	if _, ok := f.m.records.get(id); ok {
		t.Fatal("the panel keeps a record of a certificate it did not install")
	}
}

// Going back to a free certificate replaces the own one at once, though it
// has long to run: by the refresh after the owner asks, and by the renewal
// check if that refresh failed.
func TestReplaceAsksForAFreeCertificateAtOnce(t *testing.T) {
	f := newManagerFixture(t)
	ctx := context.Background()
	id := strings.Repeat("1", 32)
	site := Site{AccountID: id, Domain: "example.test", Aliases: []string{"www.example.test"},
		Covered: []string{"example.test", "www.example.test"}, Revision: 4, Active: true, Live: true,
		NotAfter: f.now.Add(300 * 24 * time.Hour), Replace: true}
	if err := f.m.Refresh(ctx, site); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.installer.calls, []string{id + " rev=4 chain example.test,www.example.test"}) {
		t.Fatalf("installed %q", f.installer.calls)
	}

	// The refresh failed: the renewal check asks again.
	g := newManagerFixture(t)
	g.issuer.err = errors.New("the authority is away")
	if err := g.m.Refresh(ctx, site); err == nil {
		t.Fatal("a failed request answered no error")
	}
	g.issuer.err = nil
	g.now = g.now.Add(retryEvery)
	g.sites.sites = []Site{site}
	g.m.check(ctx)
	// After a failed request for every name the check asks for the
	// website's own domain first, as for any website.
	if len(g.installer.calls) != 1 || !strings.HasPrefix(g.installer.calls[0], id+" rev=4 chain example.test") {
		t.Fatalf("installed %q", g.installer.calls)
	}

	// Without Replace the same certificate is not due.
	h := newManagerFixture(t)
	site.Replace = false
	h.sites.sites = []Site{site}
	h.m.check(ctx)
	if len(h.installer.calls) != 0 {
		t.Fatalf("installed %q", h.installer.calls)
	}
}
