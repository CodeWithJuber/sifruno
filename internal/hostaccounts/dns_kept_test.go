package hostaccounts

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// keptZone is a zone with everything the host keeps in it: the website's
// addresses, a name server and the panel inside the domain, and an alias
// (late) added after the zone was made, which has no record of its own.
func keptZone() ([]DNSRecordSet, []string, []string) {
	set := func(name, typ string, values ...string) DNSRecordSet {
		return DNSRecordSet{Name: name, Type: typ, TTL: 3600, Values: values}
	}
	return []DNSRecordSet{
		set("@", "A", "203.0.113.10"), set("@", "MX", "10 mail.example.net"),
		set("@", "NS", "ns1.fixture.test", "ns2.host.test"),
		set("@", "SOA", "ns1.fixture.test. hostmaster.fixture.test. 1 10800 3600 604800 3600"),
		set("www", "A", "203.0.113.10"), set("shop", "A", "203.0.113.10"),
		set("ns1", "A", "203.0.113.10"), set("panel", "A", "203.0.113.10"), set("blog", "A", "192.0.2.1"),
	}, []string{"shop.fixture.test", "late.fixture.test", "other.example"}, []string{"panel.fixture.test"}
}

func TestDNSKeptNames(t *testing.T) {
	sets, aliases, panel := keptZone()
	kept := func(sets []DNSRecordSet, name, typ string, values ...string) string {
		return DNSKept(sets, "fixture.test", aliases, panel, DNSRecordSet{Name: name, Type: typ, TTL: 300, Values: values})
	}
	for _, tc := range []struct {
		name, typ, value, want string
	}{
		// The website's address, at every name it serves: set or removed.
		{"@", "A", "192.0.2.1", DNSKeptWebsite}, {"@", "A", "", DNSKeptWebsite}, {"@", "AAAA", "2001:db8::1", DNSKeptWebsite},
		{"www", "A", "", DNSKeptWebsite}, {"www", "CNAME", "x.example.net", DNSKeptWebsite}, {"www", "AAAA", "2001:db8::1", DNSKeptWebsite},
		{"shop", "A", "192.0.2.1", DNSKeptWebsite}, {"shop", "CNAME", "x.example.net", DNSKeptWebsite}, {"late", "A", "192.0.2.1", DNSKeptWebsite},
		// The server's own names, with everything at and inside them.
		{"ns1", "A", "", DNSKeptServer}, {"ns1", "TXT", "hello", DNSKeptServer}, {"panel", "A", "192.0.2.1", DNSKeptServer}, {"panel", "MX", "10 mail.example.net", DNSKeptServer},
		{"_acme-challenge.panel", "TXT", "token", DNSKeptServer}, {"*.panel", "A", "192.0.2.1", DNSKeptServer},
		// late has no record, so a wildcard would answer for it.
		{"*", "A", "192.0.2.1", DNSKeptAnswer}, {"*", "CNAME", "x.example.net", DNSKeptAnswer}, {"*", "AAAA", "2001:db8::1", DNSKeptAnswer},
		// Everything else is the customer's.
		{"@", "MX", "10 mail.example.net", ""}, {"@", "MX", "", ""}, {"@", "TXT", "v=spf1 -all", ""}, {"www", "TXT", "hello", ""}, {"shop", "MX", "10 mail.example.net", ""},
		{"blog", "A", "192.0.2.2", ""}, {"blog", "A", "", ""}, {"mail", "A", "192.0.2.2", ""}, {"*", "MX", "10 mail.example.net", ""}, {"*", "TXT", "hello", ""}, {"*.blog", "A", "192.0.2.2", ""},
		{"_dmarc", "TXT", "v=DMARC1; p=none", ""}, {"key._domainkey", "TXT", "v=DKIM1", ""}, {"xpanel", "A", "192.0.2.2", ""}, {"x.shop", "A", "192.0.2.2", ""}, {"late", "TXT", "hello", ""},
	} {
		var values []string
		if tc.value != "" {
			values = []string{tc.value}
		}
		if got := kept(sets, tc.name, tc.typ, values...); got != tc.want {
			t.Errorf("%s %s %q: %q, want %q", tc.name, tc.typ, tc.value, got, tc.want)
		}
	}

	// Without the alias that has no record, a wildcard changes nothing kept.
	if got := DNSKept(sets, "fixture.test", []string{"shop.fixture.test"}, panel, DNSRecordSet{Name: "*", Type: "A", TTL: 300, Values: []string{"192.0.2.1"}}); got != "" {
		t.Errorf("a wildcard that covers no kept name: %q", got)
	}
	// A panel name without a record is covered by one, of any type.
	if got := DNSKept(sets, "fixture.test", nil, []string{"new.fixture.test"}, DNSRecordSet{Name: "*", Type: "TXT", TTL: 300, Values: []string{"token"}}); got != DNSKeptAnswer {
		t.Errorf("a wildcard TXT over the panel's name: %q", got)
	}

	// The host's own wildcard answers for late: removing it, or taking late
	// out of its reach with a record at or inside it, changes that answer.
	wild := append(slices.Clone(sets), DNSRecordSet{Name: "*", Type: "A", TTL: 300, Values: []string{"203.0.113.10"}})
	for _, tc := range []struct{ name, typ, value, want string }{
		{"*", "A", "", DNSKeptAnswer}, {"*", "A", "192.0.2.1", DNSKeptAnswer}, {"late", "TXT", "hello", DNSKeptAnswer}, {"x.late", "TXT", "hello", DNSKeptAnswer},
		{"*", "TXT", "hello", ""}, {"mail", "A", "192.0.2.2", ""}, {"x.blog", "TXT", "hello", ""},
	} {
		var values []string
		if tc.value != "" {
			values = []string{tc.value}
		}
		if got := kept(wild, tc.name, tc.typ, values...); got != tc.want {
			t.Errorf("with a wildcard, %s %s %q: %q, want %q", tc.name, tc.typ, tc.value, got, tc.want)
		}
	}

	// A panel at the domain itself keeps the website's address, not the zone.
	if got := DNSKept(sets, "fixture.test", nil, []string{"fixture.test"}, DNSRecordSet{Name: "@", Type: "MX", TTL: 300, Values: []string{"10 mail.example.net"}}); got != "" {
		t.Errorf("mail at a domain that is also the panel's: %q", got)
	}
}

// The broker holds a customer's change to the rule, whatever the panel
// checked, and an admin's change to none of it.
func TestCustomerRecordsKeepTheHostsNames(t *testing.T) {
	ctx := context.Background()
	s, f, a := dnsLiveStore(t, "shop.fixture.test")
	z, err := s.enableDNS(ctx, a.ID, EnableDNSInput{ExpectedRevision: a.Revision, Nameservers: []string{"ns1.fixture.test", "ns2.host.test"}, Address: "203.0.113.10", PanelHosts: []string{"panel.fixture.test"}}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	change := func(name, typ string, values ...string) DNSRecordsInput {
		in := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: name, Type: typ, Values: values, Customer: true, PanelHosts: []string{"panel.fixture.test"}}
		if len(values) > 0 {
			in.TTL = 300
		}
		return in
	}
	for _, in := range []DNSRecordsInput{
		change("@", "A", "192.0.2.1"), change("www", "A"), change("www", "AAAA", "2001:db8::1"), change("shop", "A", "192.0.2.1"), change("shop", "A"),
		change("ns1", "A", "192.0.2.1"), change("panel", "A"), change("panel", "TXT", "x"), change("_acme-challenge.panel", "TXT", "token"),
	} {
		got, err := s.setDNSRecords(ctx, a.ID, in, "customer:shop")
		if !errors.Is(err, ErrDNSNameKept) || !errors.Is(err, ErrConflict) || got.Hosted {
			t.Fatalf("%s %s %q: %v", in.Name, in.Type, in.Values, err)
		}
	}
	if f.patches != 0 || len(z.Recent) != 1 {
		t.Fatalf("a refused change reached PowerDNS: %d patches", f.patches)
	}
	if now, err := s.dnsZone(ctx, a.ID); err != nil || now.Serial != z.Serial || len(now.Recent) != 1 {
		t.Fatalf("a refused change was journaled: %+v %v", now.Recent, err)
	}
	for _, in := range []DNSRecordsInput{change("@", "MX", "10 mail.example.net"), change("@", "TXT", "v=spf1 -all"), change("shop", "TXT", "x"), change("blog", "A", "192.0.2.1"), change("*", "A", "192.0.2.1"), change("blog", "A")} {
		in.ExpectedSerial = z.Serial
		if z, err = s.setDNSRecords(ctx, a.ID, in, "customer:shop"); err != nil {
			t.Fatalf("%s %s %q: %v", in.Name, in.Type, in.Values, err)
		}
	}
	// SOA and NS stay out of anyone's reach.
	for _, typ := range []string{"SOA", "NS", "CAA"} {
		if _, err = s.setDNSRecords(ctx, a.ID, change("@", typ, "ns1.example.net"), "customer:shop"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	// The panel's names are checked, and mean nothing without the customer.
	for _, hosts := range [][]string{{"panel.other.test"}, {"Panel.fixture.test"}, {"panel.fixture.test", "panel.fixture.test"}, make([]string, maxDNSPanelHosts+1)} {
		in := change("blog", "A", "192.0.2.1")
		in.PanelHosts = hosts
		if _, err = s.setDNSRecords(ctx, a.ID, in, "customer:shop"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q: %v", hosts, err)
		}
	}
	admin := change("www", "A", "192.0.2.1")
	admin.Customer = false
	if _, err = s.setDNSRecords(ctx, a.ID, admin, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("panel names without a customer: %v", err)
	}
	admin.PanelHosts = nil
	if z, err = s.setDNSRecords(ctx, a.ID, admin, "test operator"); err != nil || !slices.Equal(setValues(z, "www", "A"), []string{"192.0.2.1"}) {
		t.Fatalf("an admin's change: %v", err)
	}
}

// Another account's names inside the zone are out of a customer's reach for
// removing too, which an admin may do.
func TestCustomerRecordsLeaveAnotherAccountsNames(t *testing.T) {
	ctx := context.Background()
	s, _, a := dnsStore(t)
	z := enableFixture(t, s, a)
	set := func(customer bool, name, typ string, values ...string) error {
		in := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: name, Type: typ, Values: values, Customer: customer}
		if len(values) > 0 {
			in.TTL = 300
		}
		next, err := s.setDNSRecords(ctx, a.ID, in, "test operator")
		if err == nil {
			z = next
		}
		return err
	}
	for _, name := range []string{"b.shop", "old.shop", "*"} {
		if err := set(false, name, "A", "203.0.113.10"); err != nil {
			t.Fatal(err)
		}
	}
	for username, domain := range map[string]string{"shopacct": "b.shop.fixture.test", "wideacct": "deep.wide.fixture.test"} {
		if _, err := s.create(ctx, CreateInput{Username: username, Domain: domain, Reason: "Synthetic"}, "test operator"); err != nil {
			t.Fatal(err)
		}
	}
	for _, change := range [][]string{{"b.shop", "A"}, {"x.b.shop", "A"}, {"b.shop", "TXT", "x"}, {"*", "A"}, {"wide", "TXT", "x"}} {
		if err := set(true, change[0], change[1], change[2:]...); !errors.Is(err, ErrDNSZoneTaken) {
			t.Fatalf("%q: %v", change, err)
		}
	}
	// Names beside it stay the customer's; the admin may still tidy up.
	if err := set(true, "old.shop", "A"); err != nil {
		t.Fatal(err)
	}
	if err := set(false, "b.shop", "A"); err != nil {
		t.Fatal(err)
	}
}

// The flag and the panel's names reach the broker through the client, and
// its refusal comes back as what it is.
func TestCustomerRecordsThroughTheClient(t *testing.T) {
	ctx := context.Background()
	s, _, a := dnsStore(t)
	z := enableFixture(t, s, a)
	h := handler(s)
	asked := 0
	c := &client{configured: true, slow: &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
		asked++
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result(), nil
	})}}
	in := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: "panel", Type: "A", TTL: 300, Values: []string{"192.0.2.1"}, Customer: true, PanelHosts: []string{"panel.fixture.test"}}
	if _, err := c.SetDNSRecords(ctx, a.ID, in, "customer:shop"); !errors.Is(err, ErrDNSNameKept) || asked != 1 {
		t.Fatalf("%v, asked %d", err, asked)
	}
	in.Name = "blog"
	if z, err := c.SetDNSRecords(ctx, a.ID, in, "customer:shop"); err != nil || !slices.Equal(setValues(z, "blog", "A"), []string{"192.0.2.1"}) {
		t.Fatalf("%v", err)
	}
	in.Customer = false
	if _, err := c.SetDNSRecords(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrInvalid) || asked != 2 {
		t.Fatalf("panel names without a customer: %v, asked %d", err, asked)
	}
	for _, bad := range []string{`"customer":"yes"`, `"customer":true,"panel_hosts":"panel.fixture.test"`, `"customer":null`, `"customer":true,"customer":false`} {
		req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+a.ID+"/dns/records", strings.NewReader(`{"input":{"expected_revision":1,"expected_serial":1,"name":"www","type":"A",`+bad+`},"actor":"customer:shop"}`))
		req.Host = "unix"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		if h.ServeHTTP(rec, req); rec.Code != 400 {
			t.Fatalf("%s: %d %s", bad, rec.Code, rec.Body)
		}
	}
}
