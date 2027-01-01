package api

import (
	"maps"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
)

// The domain's name server in these tests, and this server's address.
const (
	testNS      = "198.51.100.53"
	testAddress = "203.0.113.10"
)

var nsTimeout = &net.DNSError{Err: "i/o timeout", Name: "example.com.", Server: testNS + ":53", IsTimeout: true}

// healthyMail is what DNS gives for a domain whose mail is all right: its
// name server answers for its records, and this server's address is called
// mail.host.test, which leads back to it.
func healthyMail() map[string]fakeAnswer {
	at := func(kind, name string) string { return "at " + testNS + " " + kind + " " + name + "." }
	return map[string]fakeAnswer{
		"ns example.com.":                       {names: []string{"ns1.dns.test.", "ns2.dns.test."}},
		"at - A ns1.dns.test.":                  {addrs: []string{testNS}},
		at("MX", "example.com"):                 {names: []string{"10 mail.host.test."}},
		at("TXT", "example.com"):                {names: []string{"site-verification=1", testSPF}},
		at("TXT", "sel._domainkey.example.com"): {names: []string{testDKIM}},
		at("TXT", "_dmarc.example.com"):         {names: []string{testDMARC}},
		"ptr " + testAddress:                    {names: []string{"mail.host.test."}},
		"at - A mail.host.test.":                {addrs: []string{testAddress}},
		"at " + testNS + " A example.com.":      {addrs: []string{testAddress}},
		"at - TXT _spf.provider.test.":          {},
		"txt _spf.provider.test.":               {names: []string{"v=spf1 ip4:203.0.113.0/24 ~all"}},
		"txt _spf.other.test.":                  {names: []string{"v=spf1 ip4:198.51.100.0/24 -all"}},
		"at - A mx.other.test.":                 {addrs: []string{"198.51.100.25"}},
		"txt other.test.":                       {names: []string{"v=spf1 -all"}},
		at("TXT", "_spf.example.com"):           {names: []string{"v=spf1 a:mail.host.test -all"}},
	}
}

func mailIn() mailHealthIn {
	return mailHealthIn{domain: "example.com", mailHost: "mail.host.test", records: emailRecords(), ours: netip.MustParseAddr(testAddress), admin: true}
}

func runHealth(t *testing.T, answers map[string]fakeAnswer, in mailHealthIn) WebsiteMailHealth {
	t.Helper()
	lookup := &fakeDNS{answers: answers}
	return checkMailHealth(t.Context(), lookup, in)
}

func checkOf(h WebsiteMailHealth, kind string) WebsiteMailCheck {
	for _, c := range h.Checks {
		if c.Check == kind {
			return c
		}
	}
	return WebsiteMailCheck{}
}

// summary is a check's state in one word: "ok", "ok:policy_none",
// "fix:missing", "not_checked:timeout".
func summary(c WebsiteMailCheck) string {
	out := c.State
	if c.Problem != "" {
		out += ":" + c.Problem
	}
	if c.Note != "" {
		out += ":" + c.Note
	}
	return out
}

func TestMailHealthAllRight(t *testing.T) {
	h := runHealth(t, healthyMail(), mailIn())
	if h.Verdict != mailVerdictOK || h.ToFix != 0 || h.NameServer != "ns1.dns.test" || h.Fallback != "" || h.Address != testAddress || h.MailHost != "mail.host.test" {
		t.Fatalf("%+v", h)
	}
	var order []string
	for _, c := range h.Checks {
		order = append(order, c.Check)
		if c.State != mailOK || c.Problem != "" || len(c.Records) != 0 {
			t.Errorf("%+v", c)
		}
	}
	if !slices.Equal(order, []string{"mx", "spf", "dkim", "dmarc", "ptr"}) {
		t.Fatal(order)
	}
	for _, kind := range []string{"mx", "spf", "dkim", "dmarc"} {
		if c := checkOf(h, kind); c.Source != mailFromNameServer {
			t.Errorf("%s asked %s", kind, c.Source)
		}
	}
	if c := checkOf(h, "ptr"); c.Source != mailFromResolver || c.Name != "10.113.0.203.in-addr.arpa" || !slices.Equal(c.Found, []string{"mail.host.test"}) {
		t.Fatalf("%+v", c)
	}
	if c := checkOf(h, "spf"); !slices.Equal(c.Found, []string{testSPF}) || c.Name != "example.com" {
		t.Fatalf("%+v", c)
	}
	if c := checkOf(h, "mx"); !slices.Equal(c.Found, []string{"10 mail.host.test"}) {
		t.Fatalf("%+v", c)
	}
	if c := checkOf(h, "dkim"); c.Name != "sel._domainkey.example.com" || !slices.Equal(c.Found, []string{testDKIM}) {
		t.Fatalf("%+v", c)
	}
}

// Every state of every check, each from healthy DNS with one thing changed.
func TestMailHealthStates(t *testing.T) {
	at := func(kind, name string) string { return "at " + testNS + " " + kind + " " + name + "." }
	spf := func(texts ...string) func(map[string]fakeAnswer) {
		return func(a map[string]fakeAnswer) { a[at("TXT", "example.com")] = fakeAnswer{names: texts} }
	}
	set := func(key string, answer fakeAnswer) func(map[string]fakeAnswer) {
		return func(a map[string]fakeAnswer) { a[key] = answer }
	}
	drop := func(key string) func(map[string]fakeAnswer) {
		return func(a map[string]fakeAnswer) { delete(a, key) }
	}
	var elevenLookups []string
	for i := range 11 {
		elevenLookups = append(elevenLookups, "exists:n"+string(rune('a'+i))+".example.com")
	}
	cases := []struct {
		name    string
		change  func(map[string]fakeAnswer)
		edit    func(*mailHealthIn)
		check   string
		want    string
		verdict string
		records []WebsiteMailRecord
	}{
		{name: "no MX record", change: drop(at("MX", "example.com")), check: "mx", want: "fix:missing", verdict: "spam", records: []WebsiteMailRecord{{"@", "MX", "10 mail.host.test"}}},
		{name: "MX elsewhere", change: set(at("MX", "example.com"), fakeAnswer{names: []string{"10 mx.other.test."}}), check: "mx", want: "fix:elsewhere", verdict: "spam"},
		{name: "MX partly here", change: set(at("MX", "example.com"), fakeAnswer{names: []string{"10 mail.host.test.", "20 mx.other.test."}}), check: "mx", want: "fix:partly", verdict: "spam"},
		{name: "MX says no mail", change: set(at("MX", "example.com"), fakeAnswer{names: []string{"0 ."}}), check: "mx", want: "fix:no_mail", verdict: "spam"},
		{name: "MX in another case", change: set(at("MX", "example.com"), fakeAnswer{names: []string{"5 MAIL.Host.Test."}}), check: "mx", want: "ok", verdict: "ok"},

		{name: "no SPF record", change: spf("site-verification=1"), check: "spf", want: "fix:missing", verdict: "spam", records: []WebsiteMailRecord{{"@", "TXT", testSPF}}},
		{name: "two SPF records", change: spf(testSPF, "v=spf1 include:_spf.provider.test -all"), check: "spf", want: "fix:several", verdict: "spam"},
		{name: "SPF that allows others only", change: spf("v=spf1 ip4:198.51.100.0/24 -all"), check: "spf", want: "fix:not_allowed", verdict: "spam", records: []WebsiteMailRecord{{"@", "TXT", "v=spf1 ip4:198.51.100.0/24 mx -all"}}},
		{name: "SPF that allows this address", change: spf("v=spf1 ip4:203.0.113.10 -all"), check: "spf", want: "ok", verdict: "ok"},
		{name: "SPF that allows its network", change: spf("v=spf1 ip4:203.0.113.0/24 -all"), check: "spf", want: "ok", verdict: "ok"},
		{name: "SPF that names the mail host", change: spf("v=spf1 a:MAIL.host.test -all"), check: "spf", want: "ok", verdict: "ok"},
		{name: "SPF whose a leads here", change: spf("v=spf1 a -all"), check: "spf", want: "ok", verdict: "ok"},
		{name: "SPF through an include", change: spf("v=spf1 include:_spf.provider.test -all"), check: "spf", want: "ok", verdict: "ok"},
		{name: "SPF through a redirect inside the domain", change: spf("v=spf1 redirect=_spf.example.com"), check: "spf", want: "ok", verdict: "ok"},
		{name: "SPF whose include allows others", change: spf("v=spf1 include:_spf.other.test ~all"), check: "spf", want: "fix:not_allowed", verdict: "spam"},
		{name: "SPF that refuses this address first", change: spf("v=spf1 -ip4:203.0.113.10 +all"), check: "spf", want: "fix:not_allowed", verdict: "spam"},
		{name: "SPF that only soft-fails this server", change: spf("v=spf1 ~mx -all"), check: "spf", want: "fix:not_allowed", verdict: "spam"},
		{name: "SPF with more than 10 lookups", change: spf("v=spf1 " + strings.Join(elevenLookups, " ") + " mx -all"), check: "spf", want: "fix:too_many_lookups", verdict: "spam"},
		{name: "SPF that includes a name without one", change: spf("v=spf1 include:nothing.test mx -all"), check: "spf", want: "fix:broken", verdict: "spam"},
		{name: "SPF with a term that is none", change: spf("v=spf1 ip4:not-an-address mx -all"), check: "spf", want: "fix:broken", verdict: "spam"},
		{name: "SPF that allows the mail servers while MX is elsewhere", change: set(at("MX", "example.com"), fakeAnswer{names: []string{"10 mx.other.test."}}), check: "spf", want: "fix:not_allowed:needs_mx", verdict: "spam"},
		{name: "SPF without this server's address", edit: func(in *mailHealthIn) { in.ours = netip.Addr{} }, change: spf("v=spf1 ip4:198.51.100.0/24 -all"), check: "spf", want: "not_checked:no_address", verdict: "unknown"},
		{name: "SPF whose include does not answer", change: func(a map[string]fakeAnswer) {
			spf("v=spf1 include:_spf.provider.test -all")(a)
			a["txt _spf.provider.test."] = fakeAnswer{err: &net.DNSError{Err: "server misbehaving", Name: "_spf.provider.test.", Server: testResolver}}
		}, check: "spf", want: "not_checked:failed", verdict: "unknown"},

		{name: "no DKIM record", change: drop(at("TXT", "sel._domainkey.example.com")), check: "dkim", want: "fix:missing", verdict: "spam", records: []WebsiteMailRecord{{"sel._domainkey", "TXT", testDKIM}}},
		{name: "another DKIM key", change: set(at("TXT", "sel._domainkey.example.com"), fakeAnswer{names: []string{"v=DKIM1; k=ed25519; p=other"}}), check: "dkim", want: "fix:different", verdict: "spam", records: []WebsiteMailRecord{{"sel._domainkey", "TXT", testDKIM}}},
		{name: "the DKIM key with other spacing", change: set(at("TXT", "sel._domainkey.example.com"), fakeAnswer{names: []string{"v=DKIM1;k=ed25519;h=sha256;p= abc"}}), check: "dkim", want: "ok", verdict: "ok"},
		{name: "no DKIM key made yet", edit: func(in *mailHealthIn) {
			in.records = slices.DeleteFunc(emailRecords(), func(r hostaccounts.DNSRecordSet) bool { return isDKIMName(r.Name) })
		}, check: "dkim", want: "not_checked:pending", verdict: "unknown"},

		{name: "no DMARC record", change: drop(at("TXT", "_dmarc.example.com")), check: "dmarc", want: "fix:missing", verdict: "spam", records: []WebsiteMailRecord{{"_dmarc", "TXT", testDMARC}}},
		{name: "DMARC p=none", change: set(at("TXT", "_dmarc.example.com"), fakeAnswer{names: []string{"v=DMARC1; p=none; rua=mailto:x@example.com"}}), check: "dmarc", want: "ok:policy_none", verdict: "ok"},
		{name: "DMARC p=reject", change: set(at("TXT", "_dmarc.example.com"), fakeAnswer{names: []string{"v=DMARC1;p=REJECT"}}), check: "dmarc", want: "ok", verdict: "ok"},
		{name: "two DMARC records", change: set(at("TXT", "_dmarc.example.com"), fakeAnswer{names: []string{testDMARC, "v=DMARC1; p=none"}}), check: "dmarc", want: "fix:several", verdict: "spam"},
		{name: "DMARC without a policy", change: set(at("TXT", "_dmarc.example.com"), fakeAnswer{names: []string{"v=DMARC1; rua=mailto:x@example.com"}}), check: "dmarc", want: "fix:broken", verdict: "spam"},

		{name: "no reverse name", change: drop("ptr " + testAddress), check: "ptr", want: "fix:missing", verdict: "refused", records: []WebsiteMailRecord{{"10.113.0.203.in-addr.arpa", "PTR", "mail.host.test"}}},
		{name: "a reverse name that does not lead back", change: set("at - A mail.host.test.", fakeAnswer{addrs: []string{"198.51.100.99"}}), check: "ptr", want: "fix:not_back", verdict: "refused", records: []WebsiteMailRecord{{"10.113.0.203.in-addr.arpa", "PTR", "mail.host.test"}}},
		{name: "a reverse name that does not exist", change: drop("at - A mail.host.test."), check: "ptr", want: "fix:not_back", verdict: "refused"},
		{name: "another reverse name that leads back", change: func(a map[string]fakeAnswer) {
			a["ptr "+testAddress] = fakeAnswer{names: []string{"vps-1.provider.test."}}
			a["at - A vps-1.provider.test."] = fakeAnswer{addrs: []string{testAddress}}
		}, check: "ptr", want: "ok:other_name", verdict: "ok"},
		{name: "the reverse lookup times out", change: set("ptr "+testAddress, fakeAnswer{err: &net.DNSError{Err: "i/o timeout", Name: testAddress, Server: testResolver, IsTimeout: true}}), check: "ptr", want: "not_checked:timeout", verdict: "unknown"},
		{name: "no address to look up", edit: func(in *mailHealthIn) { in.ours = netip.Addr{} }, check: "ptr", want: "not_checked:no_address", verdict: "unknown"},

		{name: "neither SPF nor DKIM", change: func(a map[string]fakeAnswer) {
			spf()(a)
			delete(a, at("TXT", "sel._domainkey.example.com"))
		}, check: "spf", want: "fix:missing", verdict: "refused"},
	}
	for _, c := range cases {
		answers, in := healthyMail(), mailIn()
		if c.change != nil {
			c.change(answers)
		}
		if c.edit != nil {
			c.edit(&in)
		}
		h := runHealth(t, answers, in)
		got := checkOf(h, c.check)
		if summary(got) != c.want || h.Verdict != c.verdict {
			t.Errorf("%s: %s is %s, verdict %s; want %s, %s (%+v)", c.name, c.check, summary(got), h.Verdict, c.want, c.verdict, got)
			continue
		}
		if c.records != nil && !slices.Equal(got.Records, c.records) {
			t.Errorf("%s: records %+v, want %+v", c.name, got.Records, c.records)
		}
		// The others stay as they were, except where one leads to another.
		for _, other := range h.Checks {
			if other.Check != c.check && other.State == mailFix && c.name != "neither SPF nor DKIM" && !strings.Contains(c.name, "MX") {
				t.Errorf("%s: %s is %s too", c.name, other.Check, summary(other))
			}
		}
		if (h.ToFix == 0) != (c.verdict == "ok" || c.verdict == "unknown") {
			t.Errorf("%s: to_fix %d with %s", c.name, h.ToFix, h.Verdict)
		}
	}
}

// When the domain's name server gives no answer, its records are asked of
// this server's resolver, and the answer says so.
func TestMailHealthFallsBackToTheResolver(t *testing.T) {
	resolver := map[string]fakeAnswer{
		"mx example.com.":                 {names: []string{"10 mail.host.test."}},
		"txt example.com.":                {names: []string{testSPF}},
		"txt sel._domainkey.example.com.": {names: []string{testDKIM}},
		"txt _dmarc.example.com.":         {names: []string{testDMARC}},
		"at - A example.com.":             {addrs: []string{testAddress}},
	}
	cases := []struct {
		name, nameServer, fallback string
		change                     func(map[string]fakeAnswer)
	}{
		{"the name server times out", "ns1.dns.test", "TXT record: lookup example.com. on 198.51.100.53:53: i/o timeout", func(a map[string]fakeAnswer) {
			for key := range maps.Keys(a) {
				if strings.HasPrefix(key, "at "+testNS+" ") {
					a[key] = fakeAnswer{err: nsTimeout}
				}
			}
		}},
		{"the domain has no name server", "", "NS record: example.com has none", func(a map[string]fakeAnswer) { delete(a, "ns example.com.") }},
		{"the name server has a private address", "", "A record of the name server: ns1.dns.test has no public IPv4 address", func(a map[string]fakeAnswer) {
			a["at - A ns1.dns.test."] = fakeAnswer{addrs: []string{"10.0.0.53"}}
			a["at - A ns2.dns.test."] = fakeAnswer{addrs: []string{"127.0.0.1"}}
		}},
	}
	for _, c := range cases {
		answers := healthyMail()
		c.change(answers)
		maps.Copy(answers, resolver)
		h := runHealth(t, answers, mailIn())
		if h.Verdict != mailVerdictOK || h.NameServer != c.nameServer || !strings.Contains(h.Fallback, c.fallback) {
			t.Errorf("%s: %+v", c.name, h)
		}
		for _, kind := range []string{"mx", "spf", "dkim", "dmarc"} {
			if got := checkOf(h, kind); got.Source != mailFromResolver || got.State != mailOK {
				t.Errorf("%s: %+v", c.name, got)
			}
		}
	}
	// A DMARC policy kept by another service (a CNAME record) is followed by
	// the resolver; the rest is the name server's.
	answers := healthyMail()
	answers["at "+testNS+" TXT _dmarc.example.com."] = fakeAnswer{cname: "example.com.dmarc.service.test."}
	answers["txt _dmarc.example.com."] = fakeAnswer{names: []string{"v=DMARC1; p=quarantine"}}
	h := runHealth(t, answers, mailIn())
	if got := checkOf(h, "dmarc"); got.State != mailOK || got.Source != mailFromResolver || checkOf(h, "spf").Source != mailFromNameServer || !strings.Contains(h.Fallback, "is a CNAME record") {
		t.Fatalf("%+v %+v", got, h)
	}
	// Neither answers: the check cannot tell, and says why.
	answers = healthyMail()
	answers["at "+testNS+" TXT _dmarc.example.com."] = fakeAnswer{err: nsTimeout}
	answers["txt _dmarc.example.com."] = fakeAnswer{err: &net.DNSError{Err: "i/o timeout", Name: "_dmarc.example.com.", Server: testResolver, IsTimeout: true}}
	h = runHealth(t, answers, mailIn())
	if got := checkOf(h, "dmarc"); summary(got) != "not_checked:timeout" || !strings.Contains(got.Technical, "i/o timeout") || h.Verdict != mailVerdictUnknown {
		t.Fatalf("%+v %+v", got, h)
	}
	// A customer is not told which resolver this server asks.
	in := mailIn()
	in.admin = false
	if got := checkOf(runHealth(t, answers, in), "dmarc"); strings.Contains(got.Technical, testResolver) || !strings.Contains(got.Technical, "i/o timeout") {
		t.Fatalf("%+v", got)
	}
}

// Nothing else than the website's own names, what their records name and
// this server's address is looked up.
func TestMailHealthLooksUpOnlyItsOwnNames(t *testing.T) {
	lookup := &fakeDNS{answers: healthyMail()}
	checkMailHealth(t.Context(), lookup, mailIn())
	want := []string{
		"at - A mail.host.test.", "at - A ns1.dns.test.",
		// MX twice: for the MX check and for SPF's mx.
		"at 198.51.100.53 MX example.com.", "at 198.51.100.53 MX example.com.", "at 198.51.100.53 TXT _dmarc.example.com.", "at 198.51.100.53 TXT example.com.", "at 198.51.100.53 TXT sel._domainkey.example.com.",
		"ns example.com.", "ptr 203.0.113.10",
	}
	if got := lookup.lookups(); !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}
