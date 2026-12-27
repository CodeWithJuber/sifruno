package api

import (
	"errors"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/wizard"
)

// A reseller's website takes no name that reaches into somebody else's, and
// the refusal does not say what is in the way.
func TestADomainForAReseller(t *testing.T) {
	account := func(id byte, domain string, aliases ...string) hostaccounts.Account {
		return hostaccounts.Account{ID: strings.Repeat(string(id), 32), Username: "secretname", Domain: domain, SiteDomains: &hostaccounts.SiteDomainsSummary{Aliases: aliases}}
	}
	own, others := strings.Repeat("a", 32), []hostaccounts.Account{
		account('a', "agency.example", "agency.test", "www.studio.example"),
		account('b', "shop.client.example", "client-shop.test"),
		account('c', "www.bakery.example"),
		account('d', "deep.agency.example"),
	}
	o := Options{PanelHosts: []string{"panel.host.example", "192.0.2.10", "localhost"}, MailHost: "mail.host.example", DNSNameservers: []string{"ns1.servers.example", "ns2.servers.example"}}
	p := operator.Principal{Customer: "agency", Login: "agency", Websites: []string{own}}
	for domain, want := range map[string]string{
		"new.example":              "",
		"notclient.example":        "", // no label of its own
		"blog.agency.example":      "", // under its own
		"a.b.studio.example":       "",
		"example.org":              "",
		"client-shop.test.example": "",

		"agency.example":     "You have a website",
		"www.agency.example": "You have a website",
		"agency.test":        "You have a website",
		"studio.example":     "You have a website",

		"shop.client.example":     "cannot be used", // here already
		"www.shop.client.example": "cannot be used",
		"client-shop.test":        "cannot be used",
		"a.shop.client.example":   "cannot be used", // under
		"b.client-shop.test":      "cannot be used",
		"client.example":          "cannot be used", // above
		"www.client.example":      "cannot be used",
		"bakery.example":          "cannot be used", // the same as its www.
		"a.bakery.example":        "cannot be used",
		"x.deep.agency.example":   "cannot be used", // under its own, and under another's there
		"panel.host.example":      "cannot be used", // the server's own
		"host.example":            "cannot be used",
		"x.mail.host.example":     "cannot be used",
		"servers.example":         "cannot be used",
		"x.localhost":             "cannot be used",
		"co.uk":                   "cannot be used", // everybody's
		"www.co.uk":               "cannot be used",
		"github.io":               "cannot be used",
	} {
		err := freeForReseller(o, p, domain, others)
		if want == "" {
			if err != nil {
				t.Errorf("%s: %v", domain, err)
			}
			continue
		}
		var refusal *wizard.Refusal
		if !errors.As(err, &refusal) || refusal.Field != "domain" || !strings.Contains(refusal.Detail, want) || !strings.Contains(refusal.Detail, domain) {
			t.Errorf("%s: %v", domain, err)
			continue
		}
		// Nothing but the name that was asked for.
		rest := strings.ReplaceAll(refusal.Detail, domain, "")
		for _, secret := range []string{"secretname", "client", "bakery", "deep", "host.example", "servers", ".test"} {
			if strings.Contains(rest, secret) {
				t.Errorf("%s: the refusal says %q: %s", domain, secret, refusal.Detail)
			}
		}
	}
}

// A customer adds what lies below its own names, and otherwise only what
// touches nobody else's.
func TestADomainACustomerMayAdd(t *testing.T) {
	account := func(id byte, domain string, aliases ...string) hostaccounts.Account {
		return hostaccounts.Account{ID: strings.Repeat(string(id), 32), Domain: domain, SiteDomains: &hostaccounts.SiteDomainsSummary{Aliases: aliases}}
	}
	accounts := []hostaccounts.Account{
		account('a', "agency.example", "www.studio.example"),
		account('b', "shop.client.example"),
		account('c', "client.example", "www.bakery.example"),
		account('d', "deep.agency.example"),
	}
	o := Options{PanelHosts: []string{"panel.host.example", "localhost"}, MailHost: "mail.host.example", DNSNameservers: []string{"ns1.agency.example", "ns2.servers.example"}}
	may := func(customer string, ids string, names map[string]bool) {
		t.Helper()
		p := operator.Principal{Customer: customer, Login: customer}
		for _, id := range ids {
			p.Websites = append(p.Websites, strings.Repeat(string(id), 32))
		}
		for domain, want := range names {
			if got, err := aliasFreeForCustomer(o, p, domain, accounts); err != nil || got != want {
				t.Errorf("%s adds %s: %v, %v", customer, domain, got, err)
			}
		}
	}
	may("agency", "a", map[string]bool{
		"new.example":             true,
		"notclient.example":       true, // no label of its own
		"www.agency.example":      true, // its own
		"studio.example":          true,
		"blog.agency.example":     true, // below its own
		"a.b.studio.example":      true,
		"client.example":          false, // another's
		"blog.client.example":     false, // below another's
		"www.blog.client.example": false,
		"a.shop.client.example":   false,
		"a.bakery.example":        false,
		"x.deep.agency.example":   false, // below its own, and closer to another's
		"ns1.agency.example":      false, // the server's own, inside its own
		"host.example":            false, // above the server's own
		"x.mail.host.example":     false,
		"servers.example":         false,
		"co.uk":                   false, // everybody's
		"www.co.uk":               false,
	})
	// The website inside another customer's domain keeps its own names, and
	// gets nothing beside them.
	may("shop", "b", map[string]bool{
		"www.shop.client.example":  true,
		"blog.shop.client.example": true,
		"www.client.example":       false,
		"other.client.example":     false,
	})
	may("client", "c", map[string]bool{
		"blog.client.example":      true,
		"blog.shop.client.example": false,
	})
	// With both websites, both are its own.
	may("both", "bc", map[string]bool{"blog.shop.client.example": true, "other.client.example": true})
	may("nobody", "", map[string]bool{"new.example": true, "blog.agency.example": false})
}
