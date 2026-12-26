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
