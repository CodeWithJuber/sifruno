package api

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/zonefile"
)

func planOf(t *testing.T, text string, facts dnsImportFacts) []WebsiteDNSImportRecord {
	t.Helper()
	file, err := zonefile.Read(text, facts.domain)
	if err != nil {
		t.Fatal(err)
	}
	return planDNSImport(file, facts)
}

func dnsSet(name, typ string, values ...string) hostaccounts.DNSRecordSet {
	return hostaccounts.DNSRecordSet{Name: name, Type: typ, TTL: 3600, Values: values}
}

// newZone is a zone as enabling it makes it, with more in it.
func newZone(more ...hostaccounts.DNSRecordSet) dnsImportFacts {
	return dnsImportFacts{domain: "example.com", keep: hostaccounts.DNSKeep{Address: "203.0.113.10"},
		zone: append([]hostaccounts.DNSRecordSet{dnsSet("@", "SOA", "ns1.host.test. hostmaster.example.com. 1 2 3 4 5"), dnsSet("@", "NS", "ns1.host.test", "ns2.host.test"),
			dnsSet("@", "A", "203.0.113.10"), dnsSet("www", "A", "203.0.113.10")}, more...)}
}

// line is a row in one line: a tick, what happens, what is written, and why.
func line(r WebsiteDNSImportRecord) string {
	tick := "[ ]"
	if r.Take {
		tick = "[x]"
	}
	return strings.TrimSpace(fmt.Sprintf("%s %s %s %s %s; %s", tick, r.Name, r.Type, r.State, strings.Join(r.After, "|"), r.Note))
}

func rowsOf(rows []WebsiteDNSImportRecord) string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = line(r)
	}
	return strings.Join(out, "\n")
}

// A whole cPanel zone into a new zone here: the website's names stay on
// this server, the mail and the other names stay with the old one, and
// nothing that meant the old server through the domain's name moves unseen.
func TestDNSImportPlanOfACPanelZone(t *testing.T) {
	raw, err := os.ReadFile("../zonefile/testdata/cpanel.db")
	if err != nil {
		t.Fatal(err)
	}
	rows := planOf(t, string(raw), newZone())
	want := strings.Join([]string{
		"[ ] @ SOA left_out ; " + importSOA,
		"[ ] @ NS left_out ; " + importNS,
		"[ ] @ A left_out ; " + importWebsite,
		"[x] @ MX new 0 mail.example.com; " + importMX,
		"[x] mail A new 198.51.100.7; " + importFollows,
		"[ ] www CNAME left_out ; " + importWebsite,
		"[ ] ftp A new 198.51.100.7; " + importCPanel,
		"[x] @ TXT new v=spf1 +a +mx +ip4:198.51.100.7 ~all;",
		"[x] default._domainkey TXT new KEY;",
		"[ ] cpanel A new 198.51.100.7; " + importCPanel,
		"[ ] webdisk A new 198.51.100.7; " + importCPanel,
		"[ ] whm A new 198.51.100.7; " + importCPanel,
		"[ ] webmail A new 198.51.100.7; " + importCPanel,
		"[ ] cpcontacts A new 198.51.100.7; " + importCPanel,
		"[ ] cpcalendars A new 198.51.100.7; " + importCPanel,
		"[ ] autoconfig A new 198.51.100.7; " + importCPanel,
		"[ ] autodiscover A new 198.51.100.7; " + importCPanel,
		"[ ] _autodiscover._tcp SRV left_out ; " + importCPanelSRV,
		"[ ] _caldavs._tcp SRV left_out ; " + importCPanelSRV,
		"[ ] _caldavs._tcp TXT new path=/; " + importCPanel,
		"[ ] _cpanel-dcv-test-record TXT new _cpanel-dcv-test-record=abc; " + importProof,
		"[x] blog A new 198.51.100.7; " + importOldServer,
		"[x] shop CNAME new shops.example.org;",
	}, "\n")
	for i := range rows {
		if rows[i].Name == "default._domainkey" {
			rows[i].After = []string{"KEY"}
		}
	}
	if got := rowsOf(rows); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if mail := rows[4]; !slices.Equal(mail.File, []string{"CNAME example.com"}) || !slices.Equal(rows[3].File, []string{"0 example.com"}) || rows[3].TTL != 14400 {
		t.Errorf("%+v %+v", mail, rows[3])
	}
}

func TestDNSImportPlan(t *testing.T) {
	customer := func(f dnsImportFacts) dnsImportFacts { f.customer = true; return f }
	hosted := func(more ...hostaccounts.DNSRecordSet) dnsImportFacts {
		f := newZone(append([]hostaccounts.DNSRecordSet{dnsSet("@", "MX", "10 mail.host.test"), dnsSet("@", "TXT", "v=spf1 mx -all"), dnsSet("sel._domainkey", "TXT", "v=DKIM1; p=ours")}, more...)...)
		f.hosted, f.mail = true, []hostaccounts.DNSRecordSet{dnsSet("@", "MX", "10 mail.host.test"), dnsSet("@", "TXT", "v=spf1 mx -all"), dnsSet("sel._domainkey", "TXT", "v=DKIM1; p=ours")}
		return f
	}
	aliased := newZone(dnsSet("shop", "A", "203.0.113.10"))
	aliased.keep.Aliases = []string{"shop.example.com", "new.example.com"}
	named := newZone()
	named.keep.Server = []string{"panel.example.com"}
	others := newZone()
	others.others = []string{"client.example.com"}
	proven := hosted()
	proven.zone[slices.IndexFunc(proven.zone, func(s hostaccounts.DNSRecordSet) bool { return s.Name == "@" && s.Type == "TXT" })].Values = []string{"v=spf1 mx -all", "keep=1"}
	const old = "@ A 198.51.100.7\n"
	for name, c := range map[string]struct {
		text  string
		facts dnsImportFacts
		want  []string
	}{
		"mail elsewhere is taken as it is": {old + "@ MX 1 aspmx.l.google.com.\n@ MX 5 alt1.aspmx.l.google.com.\n@ TXT \"v=spf1 include:_spf.google.com ~all\"\n_dmarc TXT \"v=DMARC1; p=none\"\nautodiscover CNAME autodiscover.outlook.com.", newZone(), []string{
			"[ ] @ A left_out ; " + importWebsite, "[x] @ MX new 1 aspmx.l.google.com|5 alt1.aspmx.l.google.com;", "[x] @ TXT new v=spf1 include:_spf.google.com ~all;", "[x] _dmarc TXT new v=DMARC1; p=none;", "[x] autodiscover CNAME new autodiscover.outlook.com;"}},
		"mail at the domain, with no name for it": {old + "@ MX 0 @", newZone(), []string{
			"[ ] @ A left_out ; " + importWebsite, "[x] @ MX new 0 mail.example.com; " + importMX, "[x] mail A new 198.51.100.7; " + importMXName}},
		"mail at www, beside a backup": {old + "www CNAME @\n@ MX 0 www\n@ MX 10 backup.example.net.\nmail A 198.51.100.8", newZone(), []string{
			"[ ] @ A left_out ; " + importWebsite, "[ ] www CNAME left_out ; " + importWebsite, "[x] @ MX new 0 oldmail.example.com|10 backup.example.net; " + importMX, "[x] mail A new 198.51.100.8;", "[x] oldmail A new 198.51.100.7; " + importMXName}},
		"mail is a CNAME of the domain here, the file has its address": {old + "mail A 198.51.100.7\n@ MX 0 @", newZone(dnsSet("mail", "CNAME", "example.com")), []string{
			"[ ] @ A left_out ; " + importWebsite, "[ ] mail A left_out ; " + importCNAMEThere, "[x] @ MX new 0 oldmail.example.com; " + importMX, "[x] oldmail A new 198.51.100.7; " + importMXName}},
		"the same, and the MX record names it": {old + "mail A 198.51.100.7\n@ MX 0 mail", newZone(dnsSet("mail", "CNAME", "EXAMPLE.com")), []string{
			"[ ] @ A left_out ; " + importWebsite, "[ ] mail A left_out ; " + importCNAMEThere, "[x] @ MX new 0 oldmail.example.com; " + importMX, "[x] oldmail A new 198.51.100.7; " + importMXName}},
		"mail is a CNAME of the domain here and in the file": {old + "mail CNAME @\n@ MX 0 @", newZone(dnsSet("mail", "CNAME", "example.com")), []string{
			"[ ] @ A left_out ; " + importWebsite, "[ ] mail A left_out ; " + importCNAMEThere, "[x] @ MX new 0 oldmail.example.com; " + importMX, "[x] oldmail A new 198.51.100.7; " + importMXName}},
		"mail and oldmail are both CNAMEs here": {old + "mail A 198.51.100.7\n@ MX 0 mail", newZone(dnsSet("mail", "CNAME", "example.com"), dnsSet("oldmail", "CNAME", "example.com")), []string{
			"[ ] @ A left_out ; " + importWebsite, "[ ] mail A left_out ; " + importCNAMEThere, "[ ] @ MX new 0 mail.example.com; " + importMXHere}},
		"the domain's old address is not in the file": {"@ MX 0 example.com.\nmail CNAME example.com.\npop CNAME mail\n@ TXT \"v=spf1 a mx ~all\"", newZone(), []string{
			"[ ] @ MX new 0 example.com; " + importMXHere, "[ ] mail CNAME new example.com; " + importFollowsHere, "[ ] pop CNAME new mail.example.com; " + importFollowsHere, "[ ] @ TXT new v=spf1 a mx ~all; " + importSPFHere}},
		"the file is of this server already": {"@ A 203.0.113.10\n@ MX 0 @\nmail CNAME @\n@ TXT \"v=spf1 a mx ~all\"\nwww A 203.0.113.10", newZone(), []string{
			"[ ] @ A same ;", "[ ] @ MX new 0 example.com; " + importMXHere, "[x] mail CNAME new example.com;", "[x] @ TXT new v=spf1 a mx ~all;", "[ ] www A same ;"}},
		"an SPF record that names the old server only through the domain": {old + "@ MX 0 @\nmail A 198.51.100.7\n@ TXT \"v=spf1 a mx include:mail.example.net -all\"\n@ TXT \"other=1\"", newZone(), []string{
			"[ ] @ A left_out ; " + importWebsite, "[x] @ MX new 0 mail.example.com; " + importMX, "[x] mail A new 198.51.100.7; " + importOldServer, "[x] @ TXT new v=spf1 ip4:198.51.100.7 a mx include:mail.example.net -all|other=1; " + importSPF}},
		"an SPF term that allows nobody": {old + "@ TXT \"v=spf1 -a ip4:198.51.100.0/24 -all\"", newZone(), []string{
			"[ ] @ A left_out ; " + importWebsite, "[x] @ TXT new v=spf1 -a ip4:198.51.100.0/24 -all;"}},
		"addresses of the website's names": {"@ AAAA 2001:db8::7\nwww A 198.51.100.7\nshop A 198.51.100.7\nnew A 198.51.100.7\nnew.other A 198.51.100.7", aliased, []string{
			"[ ] @ AAAA left_out ; " + importWebsiteSix, "[ ] www A left_out ; " + importWebsite, "[ ] shop A left_out ; " + importWebsite, "[ ] new A left_out ; " + importWebsite, "[x] new.other A new 198.51.100.7;"}},
		"a name of the website that has no address yet": {"new A 203.0.113.10", aliased, []string{"[x] new A new 203.0.113.10;"}},
		"what a customer may not change": {"panel A 198.51.100.7\n_acme-challenge.panel TXT x\n* A 198.51.100.7\nfree A 198.51.100.7", customer(named), []string{
			"[ ] panel A left_out ; " + importKept, "[ ] _acme-challenge.panel TXT left_out ; " + importKept, "[ ] * A left_out ; " + importKeptAnswer, "[x] free A new 198.51.100.7;"}},
		"and an admin is asked about": {"panel A 198.51.100.7\n* A 198.51.100.7", named, []string{"[ ] panel A new 198.51.100.7; " + importServer, "[ ] * A new 198.51.100.7; " + importAnswer}},
		"names of another website": {"client A 198.51.100.7\nwww.client CNAME client\n* A 198.51.100.7", others, []string{
			"[ ] client A left_out ; " + importNameTaken, "[ ] www.client CNAME left_out ; " + importNameTaken, "[ ] * A left_out ; " + importNameTaken}},
		"what the zone has": {"a A 192.0.2.1\nb A 192.0.2.1\nc A 192.0.2.1\nd CNAME x.example.net.\ne A 192.0.2.1\n@ TXT new=1\n@ TXT old=1\n@ MX 10 mx.example.net.", newZone(
			dnsSet("a", "A", "192.0.2.1"), dnsSet("b", "A", "192.0.2.9"), dnsSet("c", "CNAME", "x.example.net"), dnsSet("d", "A", "192.0.2.1"), dnsSet("e", "TXT", "x"), dnsSet("@", "TXT", "old=1"), dnsSet("@", "MX", "10 MX.example.net")), []string{
			"[ ] a A same ;", "[ ] b A replaces 192.0.2.1; " + importReplaces, "[ ] c A left_out ; " + importCNAMEThere, "[ ] d CNAME left_out ; " + importOthersThere, "[x] e A new 192.0.2.1;", "[x] @ TXT adds old=1|new=1;", "[ ] @ MX same ;"}},
		"an SPF record beside the zone's": {"@ TXT \"v=spf1 include:a.test ~all\"\n@ TXT proof=1", newZone(dnsSet("@", "TXT", "keep=1", "v=spf1 include:b.test ~all")), []string{
			"[ ] @ TXT replaces keep=1|v=spf1 include:a.test ~all|proof=1; " + importReplaces}},
		"a server that takes the domain's mail": {old + "@ MX 0 @\nmail CNAME @\n@ TXT \"v=spf1 a mx ~all\"\n@ TXT proof=1\nsel._domainkey TXT \"v=DKIM1; p=theirs\"\ndefault._domainkey TXT \"v=DKIM1; p=theirs\"\n_dmarc TXT \"v=DMARC1; p=none\"", hosted(), []string{
			"[ ] @ A left_out ; " + importWebsite, "[ ] @ MX left_out ; " + importMXOwn, "[ ] mail A new 198.51.100.7; " + importMailHosted, "[x] @ TXT adds v=spf1 mx -all|proof=1; " + importSPFHosted,
			"[ ] sel._domainkey TXT left_out ; " + importDKIMHosted, "[x] default._domainkey TXT new v=DKIM1; p=theirs;", "[x] _dmarc TXT new v=DMARC1; p=none;"}},
		"only an SPF record, there":                         {"@ TXT \"v=spf1 include:a.test ~all\"", hosted(), []string{"[ ] @ TXT replaces v=spf1 include:a.test ~all; " + importSPFHosted}},
		"an SPF record beside a text that is there already": {"@ TXT \"v=spf1 include:a.test ~all\"\n@ TXT keep=1", proven, []string{"[ ] @ TXT same ; " + importSPFHosted}},
		"the SPF record this server wrote":                  {"@ TXT \"v=spf1 mx -all\"\n@ TXT keep=1", proven, []string{"[ ] @ TXT same ;"}},
		"what no zone here can hold": {"shop NS ns1.example.net.\n@ CAA 0 issue \"ca.test\"\nv CH TXT x\nother.test. A 192.0.2.1\nm\u00fcnchen A 192.0.2.1\na\\.b A 192.0.2.1\nmail.example.com A 192.0.2.1\nq CNAME www.example.com\n@ MX 0 .\nt TXT caf\u00e9\n_sip._tcp SRV 0 5 5060 sip.example.net.", newZone(), []string{
			"[ ] shop NS left_out ; " + importNSBelow, "[ ] @ CAA left_out ; " + importNoType, "[ ] v CH TXT left_out ; " + importNoType, "[ ] other.test A left_out ; " + importOutside, "[ ] m\u00fcnchen A left_out ; " + importName, "[ ] a\\.b A left_out ; " + importName,
			"[ ] mail.example.com A left_out ; " + importDot, "[ ] q CNAME left_out ; " + importDot, "[ ] @ MX left_out ; " + importNoMail, "[ ] t TXT left_out ; " + importText, "[ ] _sip._tcp SRV left_out ; " + importNoType}},
		"a CNAME that shares its name": {old + "a CNAME x.example.net.\na A 192.0.2.1\nmail CNAME @\nmail MX 5 mx.example.net.", newZone(), []string{
			"[ ] @ A left_out ; " + importWebsite, "[ ] a CNAME left_out ; " + importCNAMEFile, "[x] a A new 192.0.2.1;", "[ ] mail CNAME left_out ; " + importCNAMEFile, "[x] mail MX new 5 mx.example.net;"}},
		"CNAMEs in a circle":  {"a CNAME b\nb CNAME a\n@ MX 0 a", newZone(), []string{"[x] a CNAME new b.example.com;", "[x] b CNAME new a.example.com;", "[x] @ MX new 0 a.example.com;"}},
		"wildcards":           {"* A 198.51.100.7\n*.shop TXT x", newZone(), []string{"[x] * A new 198.51.100.7;", "[x] *.shop TXT new x;"}},
		"texts too long here": {`t TXT "` + strings.Repeat("x", 4001) + `"`, newZone(), []string{"[ ] t TXT left_out ; " + importText}},
	} {
		if got, want := rowsOf(planOf(t, c.text, c.facts)), strings.Join(c.want, "\n"); got != want {
			t.Errorf("%s: got\n%s\nwant\n%s\n", name, got, want)
		}
	}
}

func TestDNSImportPlanTimesAndLimits(t *testing.T) {
	rows := planOf(t, "a 1 IN A 192.0.2.1\nb 1w IN A 192.0.2.1\nc 1 IN TXT new", newZone(dnsSet("c", "TXT", "old")))
	if rows[0].TTL != 60 || rows[1].TTL != 86400 || rows[2].TTL != 3600 {
		t.Errorf("%+v", rows)
	}
	var many strings.Builder
	for i := range 101 {
		fmt.Fprintf(&many, "a A 192.0.2.%d\n", i)
	}
	if rows = planOf(t, many.String(), newZone()); rows[0].State != "left_out" || rows[0].Note != importTooLarge {
		t.Errorf("%+v", rows[0])
	}
	// Texts that are too large only together with those there.
	long := func(c string) string { return strings.Repeat(c, 3000) }
	rows = planOf(t, `a TXT "`+long("x")+`"`, newZone(dnsSet("a", "TXT", long("a"), long("b"), long("c"), long("d"), long("e"))))
	if rows[0].State != "left_out" || rows[0].Note != importTooLarge || len(rows[0].Current) != 5 {
		t.Errorf("%s %s", rows[0].State, rows[0].Note)
	}
}

// Whatever a file holds, a ticked row is one the broker's rules take, and no
// row that can be taken gives a website's name another address.
func FuzzDNSImportPlan(f *testing.F) {
	raw, err := os.ReadFile("../zonefile/testdata/cpanel.db")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(string(raw), false, false)
	f.Add("@ A 198.51.100.7\n@ MX 0 @\nmail CNAME @\n* CNAME www\n@ TXT \"v=spf1 a mx:www.example.com ~all\"", true, false)
	f.Add("www CNAME @\n@ CNAME www\na CNAME a\n@ MX 0 a", true, true)
	f.Fuzz(func(t *testing.T, text string, customer, hosted bool) {
		file, err := zonefile.Read(text, "example.com")
		if err != nil {
			return
		}
		facts := newZone(dnsSet("a", "A", "192.0.2.1"), dnsSet("b", "CNAME", "a.example.com"), dnsSet("@", "TXT", "v=spf1 -all"))
		facts.customer, facts.hosted = customer, hosted
		seen := map[string]bool{}
		for _, r := range planDNSImport(file, facts) {
			if r.Take && len(r.After) == 0 || (r.State == "same" || r.State == "left_out") != (len(r.After) == 0) || r.State == "left_out" && r.Note == "" {
				t.Fatalf("%+v", r)
			}
			if len(r.After) == 0 {
				continue
			}
			if key := r.Name + " " + r.Type; seen[key] {
				t.Fatalf("%s twice", key)
			} else {
				seen[key] = true
			}
			if err := hostaccounts.CheckDNSRecordSet("example.com", r.set()); err != nil {
				t.Fatalf("%v: %+v", err, r)
			}
			if hostaccounts.DNSWebsiteAddress("example.com", nil, r.Name, r.Type) {
				t.Fatalf("the website's address: %+v", r)
			}
			if r.Take && r.State == "replaces" {
				t.Fatalf("ticked: %+v", r)
			}
		}
	})
}
