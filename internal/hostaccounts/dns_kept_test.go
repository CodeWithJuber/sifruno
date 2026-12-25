package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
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
		return DNSKept(sets, "fixture.test", DNSKeep{Aliases: aliases, Server: panel}, DNSRecordSet{Name: name, Type: typ, TTL: 300, Values: values})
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
	if got := DNSKept(sets, "fixture.test", DNSKeep{Aliases: []string{"shop.fixture.test"}, Server: panel}, DNSRecordSet{Name: "*", Type: "A", TTL: 300, Values: []string{"192.0.2.1"}}); got != "" {
		t.Errorf("a wildcard that covers no kept name: %q", got)
	}
	// A panel name without a record is covered by one, of any type.
	if got := DNSKept(sets, "fixture.test", DNSKeep{Server: []string{"new.fixture.test"}}, DNSRecordSet{Name: "*", Type: "TXT", TTL: 300, Values: []string{"token"}}); got != DNSKeptAnswer {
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
	if got := DNSKept(sets, "fixture.test", DNSKeep{Server: []string{"fixture.test"}}, DNSRecordSet{Name: "@", Type: "MX", TTL: 300, Values: []string{"10 mail.example.net"}}); got != "" {
		t.Errorf("mail at a domain that is also the panel's: %q", got)
	}
}

// slowKept is DNSKept with nothing kept between questions and no shortcut:
// the zone is searched anew for every name, and every kept name is asked
// again after every change.
func slowKept(sets []DNSRecordSet, domain string, keep DNSKeep, change DNSRecordSet) string {
	next := slices.DeleteFunc(slices.Clone(sets), func(s DNSRecordSet) bool { return s.Name == change.Name && s.Type == change.Type })
	if len(change.Values) > 0 {
		next = append(next, change)
	}
	at := func(zone []DNSRecordSet, name string) map[string]string {
		out := map[string]string{}
		for _, s := range zone {
			if dnsFullName(s.Name, domain) == name {
				out[s.Type] = dnsValuesKey(s.Values)
			}
		}
		return out
	}
	answers := func(zone []DNSRecordSet, name string, above bool) map[string]string {
		there := func(n string) bool {
			return slices.ContainsFunc(zone, func(s DNSRecordSet) bool {
				full := dnsFullName(s.Name, domain)
				return full == n || above && dnsUnder(full, n)
			})
		}
		if there(name) {
			return at(zone, name)
		}
		for up := dnsParent(name); dnsUnder(up, domain); up = dnsParent(up) {
			if wildcard := at(zone, "*."+up); len(wildcard) > 0 {
				return wildcard
			}
			if there(up) {
				return nil
			}
		}
		return nil
	}
	lead := func(names []string) []string {
		for i := 0; i < len(names); i++ {
			for _, above := range []bool{true, false} {
				if to := answers(sets, names[i], above)["CNAME"]; dnsUnder(to, domain) && !slices.Contains(names, to) {
					names = append(names, to)
				}
			}
		}
		return names
	}
	website, server := dnsWebsiteNames(domain, keep.Aliases), dnsServerNames(sets, domain, keep.Server)
	inside := slices.Clone(server)
	for _, s := range sets {
		if name := dnsFullName(s.Name, domain); slices.ContainsFunc(server, func(n string) bool { return dnsUnder(name, n) }) {
			inside = append(inside, name)
		}
	}
	var challenges []string
	for _, n := range inside {
		challenges = append(challenges, "_acme-challenge."+n)
	}
	name := dnsFullName(change.Name, domain)
	differs := func(names, types []string, but string) bool {
		return slices.ContainsFunc(names, func(n string) bool {
			return n != but && slices.ContainsFunc([]bool{true, false}, func(above bool) bool {
				before, after := answers(sets, n, above), answers(next, n, above)
				return slices.ContainsFunc(types, func(typ string) bool { return before[typ] != after[typ] })
			})
		})
	}
	but := ""
	switch {
	case slices.ContainsFunc(server, func(n string) bool { return dnsUnder(name, n) }):
		return DNSKeptServer
	case DNSWebsiteAddress(domain, keep.Aliases, change.Name, change.Type):
		now := at(sets, name)
		if change.Type != "A" || keep.Address == "" || !slices.Equal(change.Values, []string{keep.Address}) || now["A"]+now["AAAA"]+now["CNAME"] != "" {
			return DNSKeptWebsite
		}
		but = name
	}
	if differs(server, dnsTypes, but) || differs(lead(slices.Concat(website, inside)), dnsAddressTypes, but) || differs(lead(challenges), []string{"TXT", "CNAME"}, but) {
		return DNSKeptAnswer
	}
	return ""
}

// DNSKept reads a zone once and asks again only the names a change can
// reach; it says the same as asking everything anew, for small zones of
// every shape: wildcards, names with only names inside them, CNAMEs that
// lead on, in circles and out of the zone.
func TestDNSKeptSaysWhatAskingEverythingWould(t *testing.T) {
	r := rand.New(rand.NewPCG(159, 2026))
	pick := func(from []string) string { return from[r.IntN(len(from))] }
	labels := []string{"a", "b", "www", "late", "panel", "ns1", "_acme-challenge"}
	name := func() string {
		if r.IntN(10) == 0 {
			return "@"
		}
		parts := []string{pick(labels)}
		if r.IntN(4) == 0 {
			parts[0] = "*"
		}
		for r.IntN(2) == 0 && len(parts) < 4 {
			parts = append(parts, pick(labels))
		}
		return strings.Join(parts, ".")
	}
	record := func() DNSRecordSet {
		s := DNSRecordSet{Name: name(), Type: pick([]string{"A", "A", "CNAME", "CNAME", "TXT", "MX"}), TTL: 300}
		switch s.Type {
		case "A":
			s.Values = []string{pick([]string{"203.0.113.10", "192.0.2.1"})}
		case "CNAME":
			s.Values = []string{"x.example.net"}
			if to := name(); r.IntN(4) > 0 && !strings.HasPrefix(to, "*") {
				s.Values = []string{dnsFullName(to, "fixture.test")}
			}
		default:
			s.Values = []string{pick([]string{"one", "two"})}
		}
		return s
	}
	said := map[string]int{}
	for range 1500 {
		sets := []DNSRecordSet{{Name: "@", Type: "SOA", Values: []string{"soa"}}}
		if r.IntN(2) == 0 {
			sets = append(sets, DNSRecordSet{Name: "@", Type: "NS", Values: []string{"ns1.fixture.test", "ns2.host.test"}})
		}
		for range r.IntN(9) {
			if s := record(); !slices.ContainsFunc(sets, func(o DNSRecordSet) bool { return o.Name == s.Name && o.Type == s.Type }) {
				sets = append(sets, s)
			}
		}
		keep := DNSKeep{Aliases: []string{"late.fixture.test", "a.b.fixture.test", "other.example"}, Address: "203.0.113.10"}
		if r.IntN(2) == 0 {
			keep.Server = []string{"panel.fixture.test"}
		}
		for i, row := range DNSKeptRows(sets, "fixture.test", keep) {
			want := DNSKeptServer
			if s := sets[i]; s.Type != "SOA" && s.Type != "NS" {
				want = slowKept(sets, "fixture.test", keep, DNSRecordSet{Name: s.Name, Type: s.Type})
			}
			if row != want {
				t.Fatalf("row %v of %v, keeping %+v: %q, want %q", sets[i], sets, keep, row, want)
			}
		}
		for range 4 {
			change := record()
			got, want := DNSKept(sets, "fixture.test", keep, change), slowKept(sets, "fixture.test", keep, change)
			if got != want {
				t.Fatalf("%v in %v, keeping %+v: %q, want %q", change, sets, keep, got, want)
			}
			said[got]++
		}
	}
	for _, why := range []string{"", DNSKeptWebsite, DNSKeptServer, DNSKeptAnswer} {
		if said[why] < 100 {
			t.Errorf("only %d changes answered %q: the zones do not try it", said[why], why)
		}
	}
}

// A customer may fill its zone to the last set, with names as deep as DNS
// allows and domains of its website among them: marking its rows stays
// cheap, since every read of the page does it.
func TestDNSKeptRowsOfAFullZoneAreCheap(t *testing.T) {
	deep := strings.TrimSuffix(strings.Repeat("a.", 108), ".")
	keep := DNSKeep{Server: []string{"panel.fixture.test", "ns1.fixture.test"}, Address: "203.0.113.10"}
	for i := range MaxSiteAliases {
		keep.Aliases = append(keep.Aliases, fmt.Sprintf("s%02d.%s.fixture.test", i, deep))
	}
	zones := map[string]func(i int) string{
		"side by side": func(i int) string { return fmt.Sprintf("r%03d", i) },
		"deep":         func(i int) string { return fmt.Sprintf("r%03d.%s", i, deep) },
		"one inside another": func(i int) string {
			return strings.TrimSuffix(strings.Repeat("a.", i%108+1), ".") + []string{"", ".b", ".c", ".d", ".e"}[i/108]
		},
	}
	for what, name := range zones {
		sets := []DNSRecordSet{{Name: "@", Type: "SOA", Values: []string{"soa"}}, {Name: "@", Type: "NS", Values: []string{"ns1.fixture.test", "ns2.host.test"}}}
		for i := range maxDNSRecordSets - len(sets) {
			s := DNSRecordSet{Name: name(i), Type: "A", TTL: 300, Values: []string{"192.0.2.1"}}
			if _, ok := dnsAbsolute(s.Name, "fixture.test"); !ok {
				t.Fatalf("%s: %s is no name", what, s.Name)
			}
			sets = append(sets, s)
		}
		began := time.Now()
		rows := DNSKeptRows(sets, "fixture.test", keep)
		// Reading the zone anew for each row took from 1 to 29 seconds.
		if took := time.Since(began); took > time.Second || len(rows) != maxDNSRecordSets {
			t.Errorf("%s: %d rows took %v", what, len(rows), took)
		}
	}
}

// A CNAME carries a kept name's answer to another name of the zone, which
// is then as much the host's as the name itself: where visitors of the
// website or the panel end, and where the text that proves the panel's name
// is read.
func TestDNSKeptFollowsCNAMEs(t *testing.T) {
	set := func(name, typ string, values ...string) DNSRecordSet {
		return DNSRecordSet{Name: name, Type: typ, TTL: 3600, Values: values}
	}
	zone := []DNSRecordSet{
		set("@", "A", "203.0.113.10"), set("@", "SOA", "soa"), set("@", "NS", "ns1.host.test", "ns2.host.test"),
		set("panel", "CNAME", "server.fixture.test"), set("server", "CNAME", "box.fixture.test"), set("box", "A", "203.0.113.10"),
		set("www", "CNAME", "web.fixture.test"), set("web", "A", "203.0.113.10"),
		set("shop", "CNAME", "missing.fixture.test"), set("_acme-challenge.panel", "CNAME", "proof.fixture.test"),
		set("blog", "CNAME", "pages.fixture.test"), set("pages", "A", "192.0.2.1"),
	}
	keep := DNSKeep{Aliases: []string{"shop.fixture.test"}, Server: []string{"panel.fixture.test"}, Address: "203.0.113.10"}
	for _, tc := range []struct {
		change DNSRecordSet
		want   string
	}{
		{set("server", "CNAME", "x.example.net"), DNSKeptAnswer}, {set("server", "CNAME"), DNSKeptAnswer},
		{set("box", "A", "192.0.2.66"), DNSKeptAnswer}, {set("box", "A"), DNSKeptAnswer}, {set("box", "AAAA", "2001:db8::1"), DNSKeptAnswer},
		{set("web", "A", "192.0.2.66"), DNSKeptAnswer}, {set("missing", "A", "192.0.2.66"), DNSKeptAnswer},
		{set("*", "A", "192.0.2.66"), DNSKeptAnswer}, // missing has no record
		{set("proof", "TXT", "token"), DNSKeptAnswer}, {set("proof", "CNAME", "x.example.net"), DNSKeptAnswer},
		// Mail and text where only visitors are led to, and names no kept
		// name leads to.
		{set("web", "TXT", "hello"), ""}, {set("box", "MX", "10 mail.example.net"), ""}, {set("proof", "MX", "10 mail.example.net"), ""},
		{set("pages", "A", "192.0.2.66"), ""}, {set("blog", "CNAME"), ""},
	} {
		if got := DNSKept(zone, "fixture.test", keep, tc.change); got != tc.want {
			t.Errorf("%s %s %q: %q, want %q", tc.change.Name, tc.change.Type, tc.change.Values, got, tc.want)
		}
	}
	rows := DNSKeptRows(zone, "fixture.test", keep)
	if want := []string{"website", "server", "server", "server", "answer", "answer", "website", "answer", "website", "server", "", ""}; !slices.Equal(rows, want) {
		t.Errorf("rows %q, want %q", rows, want)
	}
	// A wildcard CNAME stands in for a panel name with no record, and for
	// the name its certificate is proved at.
	wild := []DNSRecordSet{set("@", "SOA", "soa"), set("@", "A", "203.0.113.10"), set("*", "CNAME", "fixture.test")}
	if got := DNSKept(wild, "fixture.test", keep, set("@", "TXT", "token")); got != DNSKeptAnswer {
		t.Errorf("a text the panel's name leads to: %q", got)
	}
	if got := DNSKept(append(wild, set("panel", "A", "203.0.113.10")), "fixture.test", keep, set("@", "TXT", "token")); got != "" {
		t.Errorf("a text the panel's name no longer leads to: %q", got)
	}
}

// A domain of the website with no address yet, such as one added after the
// zone was made, may be given the server's address by its customer, and
// nothing else.
func TestDNSKeptLetsAMissingAddressBeAdded(t *testing.T) {
	sets, aliases, panel := keptZone()
	keep := DNSKeep{Aliases: aliases, Server: panel, Address: "203.0.113.10"}
	kept := func(name, typ string, values ...string) string {
		return DNSKept(sets, "fixture.test", keep, DNSRecordSet{Name: name, Type: typ, TTL: 300, Values: values})
	}
	if got := kept("late", "A", "203.0.113.10"); got != "" {
		t.Fatalf("the server's address at a domain without one: %q", got)
	}
	for _, values := range [][]string{{"192.0.2.1"}, {"203.0.113.10", "192.0.2.1"}, nil} {
		if got := kept("late", "A", values...); got != DNSKeptWebsite {
			t.Errorf("late A %q: %q", values, got)
		}
	}
	// One that has an address stays the host's, whatever it is.
	for _, set := range []DNSRecordSet{{Name: "late", Type: "A", Values: []string{"192.0.2.1"}}, {Name: "late", Type: "AAAA", Values: []string{"2001:db8::1"}}, {Name: "late", Type: "CNAME", Values: []string{"x.example.net"}}} {
		if got := DNSKept(append(slices.Clone(sets), set), "fixture.test", keep, DNSRecordSet{Name: "late", Type: "A", TTL: 300, Values: []string{"203.0.113.10"}}); got != DNSKeptWebsite {
			t.Errorf("over %s %q: %q", set.Type, set.Values, got)
		}
	}
	// Without the server's address there is none to give.
	keep.Address = ""
	if got := kept("late", "A", "203.0.113.10"); got != DNSKeptWebsite {
		t.Errorf("no address known: %q", got)
	}
	// It may not take another kept name out of a wildcard's reach.
	keep = DNSKeep{Aliases: aliases, Server: []string{"panel.late.fixture.test"}, Address: "203.0.113.10"}
	sets = append(sets, DNSRecordSet{Name: "*", Type: "A", TTL: 300, Values: []string{"203.0.113.10"}})
	if got := kept("late", "A", "203.0.113.10"); got != DNSKeptAnswer {
		t.Errorf("over a panel name that only a wildcard answers: %q", got)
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

// What a kept name's CNAME leads to is the host's too, though an admin made
// the CNAME after the zone: a customer cannot move the panel, or its
// website, to a machine of its own that way.
func TestCustomerRecordsKeepWhereTheHostsNamesLead(t *testing.T) {
	ctx := context.Background()
	s, f, a := dnsLiveStore(t)
	z, err := s.enableDNS(ctx, a.ID, EnableDNSInput{ExpectedRevision: a.Revision, Nameservers: testNameservers, Address: "203.0.113.10", PanelHosts: []string{"panel.fixture.test"}}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	set := func(customer bool, name, typ string, values ...string) error {
		in := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: name, Type: typ, Values: values, Customer: customer}
		if len(values) > 0 {
			in.TTL = 300
		}
		if customer {
			in.PanelHosts = []string{"panel.fixture.test"}
		}
		next, err := s.setDNSRecords(ctx, a.ID, in, "test operator")
		if err == nil {
			z = next
		}
		return err
	}
	for _, change := range [][]string{{"server", "A", "203.0.113.10"}, {"web", "A", "203.0.113.10"}, {"panel", "A"}, {"panel", "CNAME", "server.fixture.test"}, {"www", "A"}, {"www", "CNAME", "web.fixture.test"}} {
		if err := set(false, change[0], change[1], change[2:]...); err != nil {
			t.Fatalf("%q: %v", change, err)
		}
	}
	patches := f.patches
	for _, change := range [][]string{{"server", "A", "192.0.2.66"}, {"server", "A"}, {"server", "AAAA", "2001:db8::1"}, {"web", "A", "192.0.2.66"}, {"web", "A"}} {
		if err := set(true, change[0], change[1], change[2:]...); !errors.Is(err, ErrDNSNameKept) {
			t.Fatalf("%q: %v", change, err)
		}
	}
	if f.patches != patches {
		t.Fatal("a refused change reached PowerDNS")
	}
	if err := set(true, "web", "TXT", "hello"); err != nil {
		t.Fatal(err)
	}
}

// The panel's own name servers are the host's before the zone names them:
// a customer could otherwise put one at a machine of its own, and the
// repair, which keeps an address that is there, would leave it.
func TestCustomerRecordsKeepThePanelsNameServers(t *testing.T) {
	ctx := context.Background()
	s, f, a := dnsStore(t)
	z := enableFixture(t, s, a) // names ns1.host.test and ns2.host.test
	in := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: "ns1", Type: "A", TTL: 300, Values: []string{"192.0.2.66"}, Customer: true, Nameservers: []string{"ns1.fixture.test", "ns2.fixture.test"}}
	if _, err := s.setDNSRecords(ctx, a.ID, in, "customer:shop"); !errors.Is(err, ErrDNSNameKept) || f.patches != 0 {
		t.Fatalf("%v, %d patches", err, f.patches)
	}
	z, err := s.setDNSNameservers(ctx, a.ID, DNSNameserversInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Nameservers: in.Nameservers, Address: "203.0.113.10"}, "test operator")
	if err != nil || !slices.Equal(setValues(z, "ns1", "A"), []string{"203.0.113.10"}) {
		t.Fatalf("%+v %v", z, err)
	}
	// They are checked as the panel's names are, and mean nothing without
	// the customer.
	in.ExpectedSerial, in.Name = z.Serial, "blog"
	for _, names := range [][]string{{"ns1.other.test"}, {"NS1.fixture.test"}, {"ns1.fixture.test", "ns1.fixture.test"}, {"ns1.fixture.test", "ns2.fixture.test", "ns3.fixture.test"}} {
		in.Nameservers = names
		if _, err = s.setDNSRecords(ctx, a.ID, in, "customer:shop"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q: %v", names, err)
		}
	}
	in.Nameservers, in.Customer = []string{"ns1.fixture.test"}, false
	if _, err = s.setDNSRecords(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("name servers without a customer: %v", err)
	}
}

// A customer adds a domain to its website after the zone was made: nothing
// writes its address, so the customer may, with the server's address only.
func TestCustomerPointsAnAddedDomainAtTheServer(t *testing.T) {
	ctx := context.Background()
	s, _, a := dnsLiveStore(t)
	z := enableFixture(t, s, a)
	r, _, err := s.dnsAccount(ctx, a.ID, 0, false, false)
	if err != nil {
		t.Fatal(err)
	}
	added, err := s.setSiteDomains(ctx, a.ID, domainsInput(r, []string{"shop.fixture.test"}), "customer:shop")
	if err != nil {
		t.Fatal(err)
	}
	in := DNSRecordsInput{ExpectedRevision: added.Account.Revision, ExpectedSerial: z.Serial, Name: "shop", Type: "A", TTL: 300, Values: []string{"192.0.2.66"}, Customer: true, Address: "203.0.113.10"}
	if _, err = s.setDNSRecords(ctx, a.ID, in, "customer:shop"); !errors.Is(err, ErrDNSNameKept) {
		t.Fatalf("another address: %v", err)
	}
	for _, address := range []string{"192.168.0.1", "2001:db8::1", "shop.fixture.test"} {
		wrong := in
		wrong.Address = address
		if _, err = s.setDNSRecords(ctx, a.ID, wrong, "customer:shop"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", address, err)
		}
	}
	in.Values = []string{"203.0.113.10"}
	if z, err = s.setDNSRecords(ctx, a.ID, in, "customer:shop"); err != nil || !slices.Equal(setValues(z, "shop", "A"), in.Values) {
		t.Fatalf("%+v %v", z, err)
	}
	// From then on it is the host's, as at every other domain.
	in.ExpectedSerial, in.TTL, in.Values = z.Serial, 0, nil
	if _, err = s.setDNSRecords(ctx, a.ID, in, "customer:shop"); !errors.Is(err, ErrDNSNameKept) {
		t.Fatalf("removing it again: %v", err)
	}
	in.Customer = false
	if _, err = s.setDNSRecords(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an address without a customer: %v", err)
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
	in := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: "panel", Type: "A", TTL: 300, Values: []string{"192.0.2.1"}, Customer: true, PanelHosts: []string{"panel.fixture.test"}, Nameservers: []string{"ns1.fixture.test"}, Address: "203.0.113.10"}
	if _, err := c.SetDNSRecords(ctx, a.ID, in, "customer:shop"); !errors.Is(err, ErrDNSNameKept) || asked != 1 {
		t.Fatalf("%v, asked %d", err, asked)
	}
	in.Name = "ns1"
	if _, err := c.SetDNSRecords(ctx, a.ID, in, "customer:shop"); !errors.Is(err, ErrDNSNameKept) || asked != 2 {
		t.Fatalf("%v, asked %d", err, asked)
	}
	in.Name = "blog"
	if z, err := c.SetDNSRecords(ctx, a.ID, in, "customer:shop"); err != nil || !slices.Equal(setValues(z, "blog", "A"), []string{"192.0.2.1"}) {
		t.Fatalf("%v", err)
	}
	in.Customer = false
	if _, err := c.SetDNSRecords(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrInvalid) || asked != 3 {
		t.Fatalf("panel names without a customer: %v, asked %d", err, asked)
	}
	for _, bad := range []string{`"customer":"yes"`, `"customer":true,"panel_hosts":"panel.fixture.test"`, `"customer":null`, `"customer":true,"customer":false`, `"customer":true,"nameservers":"ns1.fixture.test"`, `"customer":true,"address":["203.0.113.10"]`} {
		req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+a.ID+"/dns/records", strings.NewReader(`{"input":{"expected_revision":1,"expected_serial":1,"name":"www","type":"A",`+bad+`},"actor":"customer:shop"}`))
		req.Host = "unix"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		if h.ServeHTTP(rec, req); rec.Code != 400 {
			t.Fatalf("%s: %d %s", bad, rec.Code, rec.Body)
		}
	}
}
