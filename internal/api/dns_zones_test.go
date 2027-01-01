package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
)

// zonesBroker answers each website with its own zone: zones and errs by
// account, and wait, when set, before every answer. most is how many reads
// ran at the same time.
type zonesBroker struct {
	*sitesBroker
	hostaccounts.DNSService
	zones map[string]hostaccounts.DNSZone
	errs  map[string]error
	wait  func(ctx context.Context)

	mu        sync.Mutex
	now, most int
	reads     int
}

func (b *zonesBroker) DNSZone(ctx context.Context, id string) (hostaccounts.DNSZone, error) {
	b.mu.Lock()
	b.reads++
	b.now++
	b.most = max(b.most, b.now)
	b.mu.Unlock()
	if b.wait != nil {
		b.wait(ctx)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now--
	if err := ctx.Err(); err != nil {
		return hostaccounts.DNSZone{}, err
	}
	return b.zones[id], b.errs[id]
}

const dnsZonesPath = "/api/v1/websites/dns-zones"

func zonesFixture(t *testing.T, domains ...string) (siteFixture, *zonesBroker, map[string]string) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	ids := map[string]string{site.Domain: site.AccountID}
	for _, d := range domains {
		ids[d] = makeSite(t, runner, d, "8.3").Result.AccountID
	}
	b := &zonesBroker{sitesBroker: broker, zones: map[string]hostaccounts.DNSZone{}, errs: map[string]error{}}
	for domain, id := range ids {
		b.zones[id] = hostaccounts.DNSZone{Available: true, Domain: domain}
	}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, ServerAddress: "203.0.113.10", DNSNameservers: []string{"ns1.host.test", "ns2.host.test"},
		SecondNameServerAt: NameServerAt{Name: "ns2.host.test", Address: "203.0.113.20"}, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, b, ids
}

func readZones(t *testing.T, f siteFixture) DNSZoneList {
	t.Helper()
	cookie, _ := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", dnsZonesPath, nil, cookie, "")
	var got DNSZoneList
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return got
}

func hostedZone(domain string, signed bool, sets ...hostaccounts.DNSRecordSet) hostaccounts.DNSZone {
	return hostaccounts.DNSZone{Available: true, Hosted: true, Serial: 7, Domain: domain, Signed: signed, RecordSets: sets}
}

func nsSet(values ...string) hostaccounts.DNSRecordSet {
	return hostaccounts.DNSRecordSet{Name: "@", Type: "NS", TTL: 3600, Values: values}
}

func TestDNSZonesListsEveryWebsitesZone(t *testing.T) {
	f, b, ids := zonesFixture(t, "signed.example", "astray.example", "silent.example", "refused.example")
	b.zones[ids["signed.example"]] = hostedZone("signed.example", true, hostaccounts.DNSRecordSet{Name: "@", Type: "A", TTL: 3600, Values: []string{"203.0.113.10"}}, nsSet("ns2.host.test.", "NS1.host.test."))
	b.zones[ids["astray.example"]] = hostedZone("astray.example", false, nsSet("ns1.other.test.", "ns2.other.test."))
	b.zones[ids["silent.example"]] = hostaccounts.DNSZone{Available: true, Domain: "silent.example", Unanswered: true}
	b.errs[ids["refused.example"]] = hostaccounts.ErrUnavailable
	got := readZones(t, f)
	if !got.Available || !got.Ready || got.NotReady != "" || got.Address != "203.0.113.10" || strings.Join(got.Nameservers, ",") != "ns1.host.test,ns2.host.test" || got.Second == nil || got.Second.Address != "203.0.113.20" {
		t.Fatalf("%+v", got)
	}
	lines := []string{}
	for _, z := range got.Zones {
		if z.AccountID != ids[z.Domain] {
			t.Errorf("%s has account %s, want %s", z.Domain, z.AccountID, ids[z.Domain])
		}
		lines = append(lines, fmt.Sprintf("%s %s %d %t %s", z.Domain, z.State, z.Records, z.Signed, z.Needs))
	}
	want := []string{"astray.example hosted 1 false name_servers", "example.com none 0 false ", "refused.example not_read 0 false ", "signed.example hosted 2 true ", "silent.example not_read 0 false "}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}

func TestDNSZonesOnAServerWithoutDNS(t *testing.T) {
	f, b, ids := zonesFixture(t)
	b.zones[ids["example.com"]] = hostaccounts.DNSZone{Domain: "example.com"}
	if got := readZones(t, f); got.Available || len(got.Zones) != 1 || got.Zones[0].State != "none" {
		t.Fatalf("%+v", got)
	}
}

// A slow DNS server costs the list its wait once, and the websites not
// reached in it are said to be not read, never to have no zone.
func TestDNSZonesAreReadSeveralAtOnceAndWithinALimit(t *testing.T) {
	old := dnsZonesWait
	dnsZonesWait = 200 * time.Millisecond
	t.Cleanup(func() { dnsZonesWait = old })
	domains := []string{}
	for i := range 2 * dnsZonesAtOnce {
		domains = append(domains, fmt.Sprintf("site%d.example", i))
	}
	f, b, _ := zonesFixture(t, domains...)
	b.wait = func(ctx context.Context) { <-ctx.Done() }
	got := readZones(t, f)
	if len(got.Zones) != len(domains)+1 || !got.Available {
		t.Fatalf("%+v", got)
	}
	for _, z := range got.Zones {
		if z.State != "not_read" {
			t.Errorf("%s is %s, want not_read", z.Domain, z.State)
		}
	}
	if b.most != dnsZonesAtOnce || b.reads != dnsZonesAtOnce {
		t.Errorf("%d at the same time and %d in all, want %d of each", b.most, b.reads, dnsZonesAtOnce)
	}
}

func TestDNSZonesWithoutTheOperation(t *testing.T) {
	f, _, _, _, _ := actionsFixture(t)
	cookie, _ := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "GET", dnsZonesPath, nil, cookie, ""); w.Code != 503 || problemDetail(t, w) != dnsNotSetUp {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// Every website's DNS is the admin's alone: no customer, not an admin who
// looks as one, no token and nobody without a session reads it.
func TestDNSZonesAreForAnAdminOnly(t *testing.T) {
	f, b, ids := zonesFixture(t)
	admin, csrf := websiteSignIn(t, f)
	customer, _ := customerSession(t, f, admin, csrf, "alice", loopback(f), ids["example.com"])
	if w := websiteRequest(f.handler, "GET", dnsZonesPath, nil, customer, ""); w.Code != 403 {
		t.Errorf("a customer: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "GET", dnsZonesPath, nil, nil, ""); w.Code != 401 {
		t.Errorf("no session: %d %s", w.Code, w.Body.String())
	}
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "WHMCS", "expires_in_days": 30}, admin, csrf)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil {
		t.Fatalf("token %d %s", w.Code, w.Body.String())
	}
	if w := clientRequest(f.handler, false, "GET", dnsZonesPath, created.Token, nil); w.Code != 403 || problemError(t, w) != "token_not_allowed" {
		t.Errorf("a token: %d %s", w.Code, w.Body.String())
	}
	if b.reads != 0 {
		t.Errorf("%d reads reached the broker", b.reads)
	}
}

func TestDNSZoneNeeds(t *testing.T) {
	a := func(name string, values ...string) hostaccounts.DNSRecordSet {
		return hostaccounts.DNSRecordSet{Name: name, Type: "A", TTL: 3600, Values: values}
	}
	panel := DNSZoneList{Ready: true, Nameservers: []string{"ns1.host.test", "ns2.host.test"}, Address: "203.0.113.10", Second: &NameServerAt{Name: "ns2.host.test", Address: "203.0.113.20"}}
	both := nsSet("ns1.host.test.", "ns2.host.test.")
	for name, c := range map[string]struct {
		zone  hostaccounts.DNSZone
		panel DNSZoneList
		want  string
	}{
		"right":                         {hostedZone("example.com", false, both), panel, ""},
		"one of the two":                {hostedZone("example.com", false, nsSet("ns1.host.test.")), panel, "name_servers"},
		"a third":                       {hostedZone("example.com", false, nsSet("ns1.host.test.", "ns2.host.test.", "ns3.host.test.")), panel, "name_servers"},
		"none at all":                   {hostedZone("example.com", false), panel, "name_servers"},
		"inside, each right":            {hostedZone("host.test", false, both, a("ns1", "203.0.113.10"), a("ns2", "203.0.113.20")), panel, ""},
		"inside, one has no address":    {hostedZone("host.test", false, both, a("ns1", "203.0.113.10")), panel, "name_server_address"},
		"inside, the second leads here": {hostedZone("host.test", false, both, a("ns1", "203.0.113.10"), a("ns2", "203.0.113.10")), panel, "name_server_address"},
		"the panel has none":            {hostedZone("example.com", false, nsSet("ns1.other.test.")), DNSZoneList{}, ""},
	} {
		if got := dnsZoneNeeds(c.zone, c.panel); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
