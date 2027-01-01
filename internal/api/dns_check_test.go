package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	mdns "github.com/miekg/dns"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
)

// No test in this package asks the network: a check made without a test's
// own resolver is refused here, so it shows as not_checked.
func init() {
	dnsLookup = &fakeDNS{refuse: true}
}

// fakeDNS answers lookups from a table, keyed "ip4 example.com." or, for
// name servers, "ns example.com.", for MX records "mx example.com." and for
// DS records "ds example.com.", and records each one asked. A name not in
// the table does not exist. While block is set, every lookup waits for it to
// close, or gives up when the check's time is up, as Go's resolver does.
type fakeDNS struct {
	mu      sync.Mutex
	answers map[string]fakeAnswer
	asked   []string
	block   chan struct{}
	started chan string
	refuse  bool
}

// names are an NS answer's, or an MX answer's as "10 mail.example.com.",
// given beside err as LookupNS and LookupMX may; ds are a DS answer's
// records, as a zone file writes them, and ttl their time to live.
type fakeAnswer struct {
	addrs []string
	names []string
	cname string
	ds    []string
	ttl   uint32
	err   error
}

const testResolver = "192.0.2.53:53"

func (f *fakeDNS) answer(ctx context.Context, kind, host string) (fakeAnswer, error) {
	f.mu.Lock()
	f.asked = append(f.asked, kind+" "+host)
	answer, known := f.answers[kind+" "+host]
	block, started, refuse := f.block, f.started, f.refuse
	f.mu.Unlock()
	if refuse {
		return fakeAnswer{}, errors.New("tests do not ask the network")
	}
	if started != nil {
		started <- kind + " " + host
	}
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return fakeAnswer{}, &net.DNSError{Err: "i/o timeout", Name: host, Server: testResolver, IsTimeout: true}
		}
	}
	if !known {
		return fakeAnswer{}, &net.DNSError{Err: "no such host", Name: host, Server: testResolver, IsNotFound: true}
	}
	return answer, answer.err
}

func (f *fakeDNS) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	answer, err := f.answer(ctx, network, host)
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range answer.addrs {
		out = append(out, netip.MustParseAddr(a))
	}
	return out, nil
}

func (f *fakeDNS) LookupNS(ctx context.Context, name string) ([]*net.NS, error) {
	answer, err := f.answer(ctx, "ns", name)
	var out []*net.NS
	for _, n := range answer.names {
		out = append(out, &net.NS{Host: n})
	}
	return out, err
}

func (f *fakeDNS) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	answer, err := f.answer(ctx, "mx", name)
	var out []*net.MX
	for _, n := range answer.names {
		var r net.MX
		if _, scanErr := fmt.Sscan(n, &r.Pref, &r.Host); scanErr != nil {
			panic(scanErr)
		}
		out = append(out, &r)
	}
	return out, err
}

func (f *fakeDNS) LookupDS(ctx context.Context, name string) (dsRecords, error) {
	answer, err := f.answer(ctx, "ds", name)
	if dnsProblem(err) == "" {
		err = nil
	}
	out := dsRecords{ttl: answer.ttl}
	for _, text := range answer.ds {
		rr, parseErr := mdns.NewRR(name + " 3600 IN DS " + text)
		if parseErr != nil {
			panic(parseErr)
		}
		out.records = append(out.records, rr.(*mdns.DS))
	}
	return out, err
}

// LookupTXT answers "txt example.com." from names, one TXT record each.
func (f *fakeDNS) LookupTXT(ctx context.Context, name string) ([]string, error) {
	answer, err := f.answer(ctx, "txt", name)
	return answer.names, err
}

// LookupAddr answers "ptr 203.0.113.10" from names.
func (f *fakeDNS) LookupAddr(ctx context.Context, addr string) ([]string, error) {
	answer, err := f.answer(ctx, "ptr", addr)
	return answer.names, err
}

// LookupAt answers "at 192.0.2.1 TXT example.com." for a name server, and
// "at - A ns1.example.net." for this server's resolvers: A records from
// addrs, TXT records from names, one each, MX records from names as
// "10 mail.example.com.", and the name as a CNAME record to cname.
func (f *fakeDNS) LookupAt(ctx context.Context, at netip.Addr, name string, qtype uint16) ([]mdns.RR, error) {
	server := "-"
	if at.IsValid() {
		server = at.String()
	}
	answer, err := f.answer(ctx, "at "+server+" "+mdns.TypeToString[qtype], name)
	header := func(t uint16) mdns.RR_Header {
		return mdns.RR_Header{Name: name, Rrtype: t, Class: mdns.ClassINET, Ttl: 300}
	}
	var out []mdns.RR
	if answer.cname != "" {
		out = append(out, &mdns.CNAME{Hdr: header(mdns.TypeCNAME), Target: answer.cname})
	}
	for _, a := range answer.addrs {
		out = append(out, &mdns.A{Hdr: header(mdns.TypeA), A: net.ParseIP(a)})
	}
	for _, n := range answer.names {
		switch qtype {
		case mdns.TypeTXT:
			out = append(out, &mdns.TXT{Hdr: header(mdns.TypeTXT), Txt: []string{n}})
		case mdns.TypeMX:
			r := &mdns.MX{Hdr: header(mdns.TypeMX)}
			if _, scanErr := fmt.Sscan(n, &r.Preference, &r.Mx); scanErr != nil {
				panic(scanErr)
			}
			out = append(out, r)
		case mdns.TypePTR:
			out = append(out, &mdns.PTR{Hdr: header(mdns.TypePTR), Ptr: n})
		}
	}
	return out, err
}

func (f *fakeDNS) set(answers map[string]fakeAnswer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers, f.asked = answers, nil
}

func (f *fakeDNS) lookups() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := slices.Clone(f.asked)
	slices.Sort(out)
	return out
}

// testClock is the limits' clock, moved by hand.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) read() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fakeLookups puts the test's resolver and clock in place of the server's,
// until the test ends.
func fakeLookups(t *testing.T) (*fakeDNS, *testClock) {
	t.Helper()
	dns := &fakeDNS{answers: map[string]fakeAnswer{}}
	clock := &testClock{now: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)}
	oldLookup, oldNow, oldLimit, oldInterval, oldRunning := dnsLookup, dnsCheckNow, dnsCheckLimit, dnsCheckInterval, dnsCheckRunning
	t.Cleanup(func() {
		dnsLookup, dnsCheckNow, dnsCheckLimit, dnsCheckInterval, dnsCheckRunning = oldLookup, oldNow, oldLimit, oldInterval, oldRunning
	})
	dnsLookup, dnsCheckNow = dns, clock.read
	return dns, clock
}

// dnsCheckFixture is domainsFixtureAt with the test's resolver and clock,
// and the databases fake for a partly deleted website: example.com (the
// first website) and other.example, with --dns-ip address.
func dnsCheckFixture(t *testing.T, address string) (siteFixture, *domainsBroker, *sitesDatabases, *fakeDNS, *testClock, Website, Website) {
	t.Helper()
	dns, clock := fakeLookups(t)
	f, runner, broker, databases, site := actionsFixture(t)
	other := makeSite(t, runner, "other.example", "8.3")
	d := &domainsBroker{sitesBroker: broker}
	f.handler = New(Options{Operator: f.manager, Accounts: d, Wizard: runner, ServerAddress: address, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	broker.mu.Lock()
	broker.changes = nil
	otherAccount := broker.accounts[1]
	broker.mu.Unlock()
	return f, d, databases, dns, clock, site, website(otherAccount, other, nil)
}

func dnsCheckPath(site Website) string { return sitePath(site, "dns-check") }

// decodeDNSCheck reads a check's answer and holds it to the contract:
// exactly its keys, and each name's.
func decodeDNSCheck(t *testing.T, w *httptest.ResponseRecorder) WebsiteDNSCheck {
	t.Helper()
	var raw map[string]json.RawMessage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &raw) != nil {
		t.Fatalf("dns check %d: %s", w.Code, w.Body.String())
	}
	want := []string{"checked_at", "names", "point_to"}
	if raw["name_servers"] != nil {
		want = []string{"checked_at", "ds", "name_servers", "names", "point_to"}
	}
	if keys := slices.Sorted(maps.Keys(withoutSchema(raw))); !slices.Equal(keys, want) {
		t.Fatalf("dns check keys %v", keys)
	}
	var names []map[string]json.RawMessage
	if err := json.Unmarshal(raw["names"], &names); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		keys := slices.Sorted(maps.Keys(n))
		want := []string{"addresses", "name", "state"}
		if string(n["state"]) == `"not_checked"` {
			want = []string{"addresses", "name", "problem", "state", "technical"}
		}
		if !slices.Equal(keys, want) {
			t.Fatalf("name keys %v, want %v: %s", keys, want, w.Body.String())
		}
	}
	var got WebsiteDNSCheck
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// addAlias gives the website another domain through its page, as an admin.
func addAlias(t *testing.T, f siteFixture, broker *domainsBroker, site Website, domain string, cookie *http.Cookie, csrf string) {
	t.Helper()
	accounts, _ := broker.List(t.Context())
	revision := uint64(0)
	for _, a := range accounts {
		if a.ID == site.AccountID {
			revision = a.Revision
		}
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "domain-add"), map[string]any{"domain": domain, "expected_revision": revision}, cookie, csrf); w.Code != 200 {
		t.Fatalf("add %s: %d %s", domain, w.Code, w.Body.String())
	}
}

var notFound = &net.DNSError{Err: "no such host", Name: "x.", Server: testResolver, IsNotFound: true}

// For each name the Main domain's card lists, the check says whether it
// points here, partly here, somewhere else (with the addresses), has no
// record, or could not be checked (why, with the resolver's words), and
// when it was checked.
func TestDNSCheckSaysWhereEachNamePoints(t *testing.T) {
	f, broker, _, dns, clock, site, _ := dnsCheckFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	addAlias(t, f, broker, site, "www.example.com", cookie, csrf)
	addAlias(t, f, broker, site, "shop.example.net", cookie, csrf)
	v4 := WebsitePointTo{Type: "A", Address: "203.0.113.10"}
	twenty := []string{}
	for i := 20; i > 0; i-- {
		twenty = append(twenty, fmt.Sprintf("198.51.100.%d", i), fmt.Sprintf("198.51.100.%d", i))
	}
	for _, c := range []struct {
		name    string
		answers map[string]fakeAnswer
		want    []WebsiteDNSName
	}{
		{"both here", map[string]fakeAnswer{
			"ip4 example.com.": {addrs: []string{"203.0.113.10"}}, "ip4 www.example.com.": {addrs: []string{"203.0.113.10"}},
		}, []WebsiteDNSName{
			{Name: "example.com", State: "points_here", Addresses: []string{"203.0.113.10"}},
			{Name: "www.example.com", State: "points_here", Addresses: []string{"203.0.113.10"}},
		}},
		{"one elsewhere, with where", map[string]fakeAnswer{
			"ip4 example.com.": {addrs: []string{"203.0.113.10"}}, "ip4 www.example.com.": {addrs: []string{"198.51.100.7", "198.51.100.8"}},
		}, []WebsiteDNSName{
			{Name: "example.com", State: "points_here", Addresses: []string{"203.0.113.10"}},
			{Name: "www.example.com", State: "points_elsewhere", Addresses: []string{"198.51.100.7", "198.51.100.8"}},
		}},
		{"here and an AAAA elsewhere", map[string]fakeAnswer{
			"ip4 example.com.": {addrs: []string{"203.0.113.10"}}, "ip6 example.com.": {addrs: []string{"2001:db8::99"}},
			"ip4 www.example.com.": {addrs: []string{"198.51.100.7", "203.0.113.10"}},
		}, []WebsiteDNSName{
			{Name: "example.com", State: "partly_here", Addresses: []string{"203.0.113.10", "2001:db8::99"}},
			{Name: "www.example.com", State: "partly_here", Addresses: []string{"198.51.100.7", "203.0.113.10"}},
		}},
		{"no record yet", map[string]fakeAnswer{
			"ip4 www.example.com.": {err: notFound},
		}, []WebsiteDNSName{
			{Name: "example.com", State: "no_record", Addresses: []string{}},
			{Name: "www.example.com", State: "no_record", Addresses: []string{}},
		}},
		{"an IPv4 address as the resolver may give it", map[string]fakeAnswer{
			"ip4 example.com.": {addrs: []string{"::ffff:203.0.113.10"}}, "ip4 www.example.com.": {addrs: []string{"::ffff:198.51.100.7"}},
		}, []WebsiteDNSName{
			{Name: "example.com", State: "points_here", Addresses: []string{"203.0.113.10"}},
			{Name: "www.example.com", State: "points_elsewhere", Addresses: []string{"198.51.100.7"}},
		}},
		{"a timeout and a failure", map[string]fakeAnswer{
			"ip4 example.com.":     {addrs: []string{"203.0.113.10"}},
			"ip6 example.com.":     {err: &net.DNSError{Err: "i/o timeout", Name: "example.com.", Server: testResolver, IsTimeout: true}},
			"ip4 www.example.com.": {err: &net.DNSError{Err: "server misbehaving", Name: "www.example.com.", Server: testResolver, IsTemporary: true}},
		}, []WebsiteDNSName{
			{Name: "example.com", State: "not_checked", Addresses: []string{"203.0.113.10"}, Problem: "timeout", Technical: "AAAA record: lookup example.com. on 192.0.2.53:53: i/o timeout"},
			{Name: "www.example.com", State: "not_checked", Addresses: []string{}, Problem: "failed", Technical: "A record: lookup www.example.com. on 192.0.2.53:53: server misbehaving"},
		}},
		{"many addresses: sorted, once each, at most 16", map[string]fakeAnswer{
			"ip4 example.com.": {addrs: twenty}, "ip6 example.com.": {addrs: []string{"2001:db8::1"}},
		}, []WebsiteDNSName{
			{Name: "example.com", State: "points_elsewhere", Addresses: []string{"198.51.100.1", "198.51.100.2", "198.51.100.3", "198.51.100.4", "198.51.100.5", "198.51.100.6", "198.51.100.7", "198.51.100.8", "198.51.100.9", "198.51.100.10", "198.51.100.11", "198.51.100.12", "198.51.100.13", "198.51.100.14", "198.51.100.15", "198.51.100.16"}},
			{Name: "www.example.com", State: "no_record", Addresses: []string{}},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dns.set(c.answers)
			clock.add(time.Minute)
			got := decodeDNSCheck(t, websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, cookie, ""))
			if got.CheckedAt != clock.read().Format(time.RFC3339) || got.PointTo != v4 {
				t.Fatalf("checked_at %q point_to %+v", got.CheckedAt, got.PointTo)
			}
			if !reflect.DeepEqual(got.Names, c.want) {
				t.Fatalf("names\n got %+v\nwant %+v", got.Names, c.want)
			}
			// Only the website's domain and its www, each for A and AAAA,
			// asked as rooted names; never its other domain.
			if asked := dns.lookups(); !slices.Equal(asked, []string{"ip4 example.com.", "ip4 www.example.com.", "ip6 example.com.", "ip6 www.example.com."}) {
				t.Fatalf("asked %q", asked)
			}
		})
	}

	// With an IPv6 address, the AAAA record is the one that points here.
	f6, _, _, dns6, _, site6, _ := dnsCheckFixture(t, "2001:db8::10")
	cookie6, _ := websiteSignIn(t, f6)
	dns6.set(map[string]fakeAnswer{"ip6 example.com.": {addrs: []string{"2001:DB8:0::10"}}})
	got := decodeDNSCheck(t, websiteRequest(f6.handler, "GET", dnsCheckPath(site6), nil, cookie6, ""))
	if want := []WebsiteDNSName{{Name: "example.com", State: "points_here", Addresses: []string{"2001:db8::10"}}}; !reflect.DeepEqual(got.Names, want) || got.PointTo != (WebsitePointTo{Type: "AAAA", Address: "2001:db8::10"}) {
		t.Fatalf("IPv6: %+v", got)
	}
}

// The check looks up the website's own names only: www only while it is
// one of the website's domains, and nothing the request names.
func TestDNSCheckLooksUpOnlyTheWebsitesOwnNames(t *testing.T) {
	f, broker, _, dns, clock, site, _ := dnsCheckFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	addAlias(t, f, broker, site, "shop.example.net", cookie, csrf)
	for _, path := range []string{dnsCheckPath(site), dnsCheckPath(site) + "?name=evil.example.net&domain=www.example.net&host=203.0.113.99"} {
		dns.set(map[string]fakeAnswer{"ip4 example.com.": {addrs: []string{"203.0.113.10"}}})
		clock.add(time.Minute)
		got := decodeDNSCheck(t, websiteRequest(f.handler, "GET", path, nil, cookie, ""))
		if len(got.Names) != 1 || got.Names[0].Name != "example.com" || got.Names[0].State != "points_here" {
			t.Fatalf("%s: %+v", path, got.Names)
		}
		if asked := dns.lookups(); !slices.Equal(asked, []string{"ip4 example.com.", "ip6 example.com."}) {
			t.Fatalf("%s asked %q", path, asked)
		}
	}
	for _, c := range []struct {
		domain  string
		aliases []string
		want    []string
	}{
		{"example.com", nil, []string{"example.com"}},
		{"example.com", []string{"shop.example.net", "www.example.com"}, []string{"example.com", "www.example.com"}},
		{"example.com", []string{"www.example.net"}, []string{"example.com"}},
		{"www.example.com", []string{"example.com"}, []string{"www.example.com"}},
	} {
		s := Website{Domain: c.domain}
		for _, a := range c.aliases {
			s.Aliases = append(s.Aliases, WebsiteDomain{Name: a})
		}
		if got := dnsCheckNames(s); !slices.Equal(got, c.want) {
			t.Errorf("%s %v: %v, want %v", c.domain, c.aliases, got, c.want)
		}
	}
}

// Without a public address there is nothing to compare with, and a partly
// deleted website has no domain to check: both refused, nothing looked up.
func TestDNSCheckNeedsAPublicAddressAndAWebsite(t *testing.T) {
	for _, address := range []string{"", "127.0.0.1", "10.0.0.5", "0.0.0.0"} {
		f, _, _, dns, _, site, _ := dnsCheckFixture(t, address)
		cookie, _ := websiteSignIn(t, f)
		w := websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, cookie, "")
		if w.Code != 409 || problemDetail(t, w) != dnsCheckNoAddress || !strings.Contains(problemTechnical(t, w), "--dns-ip") {
			t.Fatalf("address %q: %d %s", address, w.Code, w.Body.String())
		}
		if asked := dns.lookups(); len(asked) != 0 {
			t.Fatalf("address %q asked %q", address, asked)
		}
	}

	f, _, databases, dns, _, site, _ := dnsCheckFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "GET", dnsCheckPath(Website{AccountID: strings.Repeat("d", 32)}), nil, cookie, ""); w.Code != 404 || problemDetail(t, w) != websiteNotFound {
		t.Fatalf("no such website: %d %s", w.Code, w.Body.String())
	}
	databases.dropErr = errors.New("ERROR 1010: database directory not empty")
	if w := websiteRequest(f.handler, "POST", sitePath(site, "delete"), map[string]any{"confirm_domain": "example.com", "expected_revision": site.Revision}, cookie, csrf); w.Code != 503 {
		t.Fatalf("stopped delete: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, cookie, ""); w.Code != 409 || problemDetail(t, w) != websitePartly {
		t.Fatalf("partly deleted: %d %s", w.Code, w.Body.String())
	}
	if asked := dns.lookups(); len(asked) != 0 {
		t.Fatalf("asked %q", asked)
	}
}

func retryAfterOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	return w.Header().Get("Retry-After")
}

// A website has one check at a time and 5 seconds between them, and the
// server a few checks at once: otherwise 429 with Retry-After, and nothing
// is looked up.
func TestDNSCheckIsLimited(t *testing.T) {
	f, _, _, dns, clock, site, other := dnsCheckFixture(t, "203.0.113.10")
	cookie, _ := websiteSignIn(t, f)
	check := func(s Website) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "GET", dnsCheckPath(s), nil, cookie, "")
	}
	if w := check(site); w.Code != 200 {
		t.Fatalf("first: %d %s", w.Code, w.Body.String())
	}
	dns.set(nil)
	for _, c := range []struct {
		after time.Duration
		retry string
	}{{0, "5"}, {4 * time.Second, "1"}, {900 * time.Millisecond, "1"}} {
		clock.add(c.after)
		w := check(site)
		if w.Code != 429 || problemDetail(t, w) != dnsCheckTooSoon || retryAfterOf(t, w) != c.retry {
			t.Fatalf("after %v: %d %q %s", c.after, w.Code, retryAfterOf(t, w), w.Body.String())
		}
	}
	if asked := dns.lookups(); len(asked) != 0 {
		t.Fatalf("a refused check asked %q", asked)
	}
	// Another website is not held back by this one.
	if w := check(other); w.Code != 200 {
		t.Fatalf("other website: %d %s", w.Code, w.Body.String())
	}
	clock.add(100 * time.Millisecond)
	if w := check(site); w.Code != 200 {
		t.Fatalf("5 seconds later: %d %s", w.Code, w.Body.String())
	}

	// While a check runs, the same website waits; with room for one check
	// on the server, so does every other.
	clock.add(time.Minute)
	block, started := make(chan struct{}), make(chan string, 8)
	dns.mu.Lock()
	dns.block, dns.started = block, started
	dns.mu.Unlock()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- check(site) }()
	<-started
	if w := check(site); w.Code != 429 || problemDetail(t, w) != dnsCheckStillOn || retryAfterOf(t, w) != "9" {
		t.Fatalf("while running: %d %q %s", w.Code, retryAfterOf(t, w), w.Body.String())
	}
	dnsCheckRunning = 1
	if w := check(other); w.Code != 429 || problemDetail(t, w) != dnsCheckServerBusy || retryAfterOf(t, w) != "5" {
		t.Fatalf("server busy: %d %q %s", w.Code, retryAfterOf(t, w), w.Body.String())
	}
	close(block)
	if w := <-done; w.Code != 200 {
		t.Fatalf("the running check: %d %s", w.Code, w.Body.String())
	}
	dns.mu.Lock()
	dns.block, dns.started = nil, nil
	dns.mu.Unlock()
	if w := check(other); w.Code != 200 {
		t.Fatalf("after it ended: %d %s", w.Code, w.Body.String())
	}
}

// A check takes a few seconds at most: a resolver that does not answer
// gives not_checked, timeout, within the limit.
func TestDNSCheckEndsInAFewSeconds(t *testing.T) {
	f, broker, _, dns, _, site, _ := dnsCheckFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	addAlias(t, f, broker, site, "www.example.com", cookie, csrf)
	dnsCheckLimit = 300 * time.Millisecond
	dns.mu.Lock()
	dns.block = make(chan struct{}) // never answers
	dns.mu.Unlock()
	start := time.Now()
	got := decodeDNSCheck(t, websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, cookie, ""))
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("the check took %v", took)
	}
	for _, n := range got.Names {
		if n.State != "not_checked" || n.Problem != "timeout" || len(n.Addresses) != 0 || n.Technical != "A record: lookup "+n.Name+". on 192.0.2.53:53: i/o timeout; AAAA record: lookup "+n.Name+". on 192.0.2.53:53: i/o timeout" {
			t.Fatalf("%+v", n)
		}
	}
	if len(got.Names) != 2 {
		t.Fatalf("names %+v", got.Names)
	}
}

// A customer checks its own website, on the server and over HTTPS, and is
// not told which resolver the server asked; another website, real or not,
// gets one answer, and nothing is looked up for it.
func TestDNSCheckForACustomer(t *testing.T) {
	f, _, _, dns, clock, site, other := dnsCheckFixture(t, "203.0.113.10")
	adminCookie, adminCSRF := websiteSignIn(t, f)
	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	request := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		return remoteRequest(remote, method, path, body, cookie, csrf)
	}
	cookie, _ := customerSession(t, f, adminCookie, adminCSRF, "bakery", request, site.AccountID)
	dns.set(map[string]fakeAnswer{
		"ip4 example.com.": {addrs: []string{"203.0.113.10"}},
		"ip6 example.com.": {err: &net.DNSError{Err: "server misbehaving", Name: "example.com.", Server: testResolver, IsTemporary: true}},
	})
	for _, send := range []func(string) *httptest.ResponseRecorder{
		func(path string) *httptest.ResponseRecorder { return request("GET", path, nil, cookie, "") },
		func(path string) *httptest.ResponseRecorder {
			return websiteRequest(f.handler, "GET", path, nil, cookie, "")
		},
	} {
		clock.add(time.Minute)
		got := decodeDNSCheck(t, send(dnsCheckPath(site)))
		want := []WebsiteDNSName{{Name: "example.com", State: "not_checked", Addresses: []string{"203.0.113.10"}, Problem: "failed", Technical: "AAAA record: lookup example.com.: server misbehaving"}}
		if !reflect.DeepEqual(got.Names, want) {
			t.Fatalf("customer: %+v", got.Names)
		}
		dns.set(dns.answers)
		theirs, nobody := send(dnsCheckPath(other)), send(dnsCheckPath(Website{AccountID: strings.Repeat("d", 32)}))
		if theirs.Code != 404 || problem(theirs) != "website_not_found" || theirs.Body.String() != nobody.Body.String() {
			t.Fatalf("another website: %d %s", theirs.Code, theirs.Body.String())
		}
		if asked := dns.lookups(); len(asked) != 0 {
			t.Fatalf("another website asked %q", asked)
		}
	}
	// The admin is told which resolver.
	clock.add(time.Minute)
	got := decodeDNSCheck(t, websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, adminCookie, ""))
	if got.Names[0].Technical != "AAAA record: lookup example.com. on 192.0.2.53:53: server misbehaving" {
		t.Fatalf("admin technical %q", got.Names[0].Technical)
	}
	// No session, no check.
	if w := websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, nil, ""); w.Code != 401 {
		t.Fatalf("no session: %d", w.Code)
	}
}

// zoneCheckFixture is a server that hosts example.com's zone, which names
// ns1 and ns2 of host.test, with the test's resolver and clock.
func zoneCheckFixture(t *testing.T) (siteFixture, *dnsBroker, *fakeDNS, *testClock, Website) {
	t.Helper()
	dns, clock := fakeLookups(t)
	f, runner, broker, _, site := actionsFixture(t)
	b := &dnsBroker{sitesBroker: broker, zone: hostaccounts.DNSZone{Available: true, Hosted: true, Serial: 7, Domain: "example.com", RecordSets: []hostaccounts.DNSRecordSet{
		{Name: "@", Type: "A", TTL: 3600, Values: []string{"203.0.113.10"}},
		{Name: "@", Type: "NS", TTL: 3600, Values: []string{"ns2.host.test", "NS1.host.test"}},
		{Name: "sub", Type: "NS", TTL: 3600, Values: []string{"ns9.example.net"}},
	}}}
	// The panel's own options name others: only the zone's count.
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, ServerAddress: "203.0.113.10", DNSNameservers: []string{"ns1.new.test", "ns2.new.test"}, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, b, dns, clock, site
}

// While the zone is hosted here, the check says whether the domain has the
// zone's own name servers, and whether each of those leads to this server.
func TestDNSCheckSaysWhetherTheRegistrarPointsHere(t *testing.T) {
	f, _, dns, clock, site := zoneCheckFixture(t)
	cookie, _ := websiteSignIn(t, f)
	here := fakeAnswer{addrs: []string{"203.0.113.10"}}
	base := map[string]fakeAnswer{"ip4 example.com.": here, "ip4 ns1.host.test.": here, "ip4 ns2.host.test.": here}
	expected := []string{"ns1.host.test", "ns2.host.test"}
	both := []WebsiteDNSName{{Name: "ns1.host.test", State: "points_here", Addresses: []string{"203.0.113.10"}}, {Name: "ns2.host.test", State: "points_here", Addresses: []string{"203.0.113.10"}}}
	twenty, sixteen := []string{}, []string{}
	for i := range 20 {
		twenty = append(twenty, fmt.Sprintf("n%02d.old.example.", 19-i))
		if i < 16 {
			sixteen = append(sixteen, fmt.Sprintf("n%02d.old.example", i))
		}
	}
	for _, c := range []struct {
		name string
		more map[string]fakeAnswer
		want WebsiteDNSNameServers
	}{
		{"exactly the zone's, in any order and case", map[string]fakeAnswer{"ns example.com.": {names: []string{"NS2.Host.Test.", "ns1.host.test."}}},
			WebsiteDNSNameServers{State: "points_here", Found: expected, Addresses: both}},
		{"one of them and another", map[string]fakeAnswer{"ns example.com.": {names: []string{"ns1.host.test.", "ns1.old.example."}}},
			WebsiteDNSNameServers{State: "partly_here", Found: []string{"ns1.host.test", "ns1.old.example"}, Addresses: both}},
		{"one of them only", map[string]fakeAnswer{"ns example.com.": {names: []string{"ns2.host.test."}}},
			WebsiteDNSNameServers{State: "partly_here", Found: []string{"ns2.host.test"}, Addresses: both}},
		{"others, the list cut at 16", map[string]fakeAnswer{"ns example.com.": {names: append(twenty, "n00.old.example.")}},
			WebsiteDNSNameServers{State: "points_elsewhere", Found: sixteen, Addresses: both}},
		{"none", nil, WebsiteDNSNameServers{State: "no_record", Found: []string{}, Addresses: both}},
		{"a timeout", map[string]fakeAnswer{"ns example.com.": {err: &net.DNSError{Err: "i/o timeout", Name: "example.com.", Server: testResolver, IsTimeout: true}}},
			WebsiteDNSNameServers{State: "not_checked", Found: []string{}, Addresses: both, Problem: "timeout", Technical: "NS record: lookup example.com. on 192.0.2.53:53: i/o timeout"}},
		{"names beside one that cannot be read", map[string]fakeAnswer{"ns example.com.": {names: []string{"ns1.host.test.", "ns2.host.test."}, err: &net.DNSError{Err: "DNS response contained records which contain invalid names", Name: "example.com."}}},
			WebsiteDNSNameServers{State: "not_checked", Found: expected, Addresses: both, Problem: "failed", Technical: "NS record: lookup example.com.: DNS response contained records which contain invalid names"}},
		{"name servers that do not lead here", map[string]fakeAnswer{"ns example.com.": {names: []string{"ns1.host.test.", "ns2.host.test."}}, "ip4 ns1.host.test.": {addrs: []string{"198.51.100.7"}}, "ip4 ns2.host.test.": {err: notFound}},
			WebsiteDNSNameServers{State: "points_here", Found: expected, Addresses: []WebsiteDNSName{{Name: "ns1.host.test", State: "points_elsewhere", Addresses: []string{"198.51.100.7"}}, {Name: "ns2.host.test", State: "no_record", Addresses: []string{}}}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			answers := maps.Clone(base)
			maps.Copy(answers, c.more)
			dns.set(answers)
			clock.add(time.Minute)
			got := decodeDNSCheck(t, websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, cookie, ""))
			c.want.Expected = expected
			if got.NameServers == nil || !reflect.DeepEqual(*got.NameServers, c.want) {
				t.Fatalf("name servers\n got %+v\nwant %+v", got.NameServers, c.want)
			}
			if len(got.Names) != 1 || got.Names[0].State != "points_here" {
				t.Fatalf("names %+v", got.Names)
			}
			// The domain's name servers and the zone's own names, nothing else.
			if asked := dns.lookups(); !slices.Equal(asked, []string{"ds example.com.", "ip4 example.com.", "ip4 ns1.host.test.", "ip4 ns2.host.test.", "ip6 example.com.", "ns example.com."}) {
				t.Fatalf("asked %q", asked)
			}
		})
	}
}

// Without a zone here, or when nobody says in time whether there is one, no
// name server is asked for and the rest of the check stands.
func TestDNSCheckSkipsNameServersWithoutAZoneHere(t *testing.T) {
	f, b, dns, clock, site := zoneCheckFixture(t)
	cookie, _ := websiteSignIn(t, f)
	hosted := b.zone
	for name, arrange := range map[string]func(){
		"not hosted":        func() { b.zone.Hosted, b.zone.RecordSets = false, nil },
		"no DNS here":       func() { b.zone = hostaccounts.DNSZone{Domain: "example.com"} },
		"no answer":         func() { b.err = hostaccounts.ErrUnavailable },
		"no NS in the zone": func() { b.zone.RecordSets = hosted.RecordSets[:1] },
	} {
		b.zone, b.err = hosted, nil
		arrange()
		dns.set(map[string]fakeAnswer{"ip4 example.com.": {addrs: []string{"203.0.113.10"}}})
		clock.add(time.Minute)
		got := decodeDNSCheck(t, websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, cookie, ""))
		if got.NameServers != nil || got.DS != nil || len(got.Names) != 1 || got.Names[0].State != "points_here" {
			t.Fatalf("%s: %+v", name, got)
		}
		if asked := dns.lookups(); !slices.Equal(asked, []string{"ip4 example.com.", "ip6 example.com."}) {
			t.Fatalf("%s asked %q", name, asked)
		}
	}
}

// The name servers share the check's time: a resolver that does not answer
// ends it within the limit, and a customer is not told which resolver.
func TestDNSCheckOfNameServersEndsInAFewSecondsForACustomer(t *testing.T) {
	f, _, dns, _, site := zoneCheckFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, _ := customerSession(t, f, adminCookie, adminCSRF, "bakery", loopback(f), site.AccountID)
	dnsCheckLimit = 300 * time.Millisecond
	dns.mu.Lock()
	dns.block = make(chan struct{}) // never answers
	dns.mu.Unlock()
	start := time.Now()
	w := websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, cookie, "")
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("the check took %v", took)
	}
	check := decodeDNSCheck(t, w)
	if want := (WebsiteDNSDS{State: "not_checked", Found: []WebsiteDNSDSRecord{}, Problem: "timeout", Technical: "DS record: lookup example.com.: i/o timeout"}); check.DS == nil || !reflect.DeepEqual(*check.DS, want) {
		t.Fatalf("DS %+v", check.DS)
	}
	got := check.NameServers
	if got == nil || got.State != "not_checked" || got.Problem != "timeout" || got.Technical != "NS record: lookup example.com.: i/o timeout" || len(got.Addresses) != 2 || got.Addresses[0].State != "not_checked" {
		t.Fatalf("%+v", got)
	}
	if strings.Contains(w.Body.String(), "192.0.2.53") {
		t.Fatalf("a customer reads the resolver: %s", w.Body.String())
	}
}

// A DS record at the registrar that does not belong to the zone here breaks
// the domain, also while the zone is not signed, so the check says so: which
// ones there are, whether one fits, and how long they are kept.
func TestDNSCheckSaysWhatDSRecordTheRegistrarHas(t *testing.T) {
	f, b, dns, clock, site := zoneCheckFixture(t)
	cookie, _ := websiteSignIn(t, f)
	const old = "12345 13 2 2D711642B726B04401627CA9FBAC32F5C8530FB1903CC4DB02258717921A4881"
	digest := "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881"
	for _, c := range []struct {
		name   string
		answer *fakeAnswer
		want   WebsiteDNSDS
	}{
		{"none", nil, WebsiteDNSDS{State: "none", Found: []WebsiteDNSDSRecord{}}},
		{"the old host's, on a zone that is not signed", &fakeAnswer{ds: []string{old}, ttl: 86400},
			WebsiteDNSDS{State: "does_not_fit", TTL: 86400, Found: []WebsiteDNSDSRecord{{KeyTag: 12345, Algorithm: 13, DigestType: 2, Digest: digest}}}},
		{"two, without their time", &fakeAnswer{ds: []string{old, "7 8 1 0000000000000000000000000000000000000001"}},
			WebsiteDNSDS{State: "does_not_fit", Found: []WebsiteDNSDSRecord{{KeyTag: 12345, Algorithm: 13, DigestType: 2, Digest: digest}, {KeyTag: 7, Algorithm: 8, DigestType: 1, Digest: "0000000000000000000000000000000000000001", Ignored: true}}}},
		{"a failure", &fakeAnswer{err: &net.DNSError{Err: "SERVFAIL", Name: "example.com.", Server: testResolver}},
			WebsiteDNSDS{State: "not_checked", Found: []WebsiteDNSDSRecord{}, Problem: "failed", Technical: "DS record: lookup example.com. on 192.0.2.53:53: SERVFAIL"}},
	} {
		answers := map[string]fakeAnswer{}
		if c.answer != nil {
			answers["ds example.com."] = *c.answer
		}
		dns.set(answers)
		clock.add(time.Minute)
		got := decodeDNSCheck(t, websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, cookie, ""))
		if got.DS == nil || !reflect.DeepEqual(*got.DS, c.want) {
			t.Fatalf("%s:\n got %+v\nwant %+v", c.name, got.DS, c.want)
		}
	}

	// Once the zone is signed, the DS record of its own key fits, whatever
	// digest it was made with, and one that fits is enough. SHA-1 does not
	// count beside a stronger digest (RFC 4509), and what decides is first.
	b.zone.Signed, b.zone.Keys = true, []hostaccounts.DNSKey{labKey}
	const oldSHA1 = "12345 13 1 0000000000000000000000000000000000000001"
	for _, c := range []struct {
		name, state string
		ds          []string
		found       []string
	}{
		{"SHA-256", "fits", []string{labDS}, []string{"46288/2 fits"}},
		{"SHA-384", "fits", []string{labDS384}, []string{"46288/4 fits"}},
		{"SHA-1 alone", "fits", []string{labDS1}, []string{"46288/1 fits"}},
		{"with the old host's", "fits", []string{old, labDS}, []string{"46288/2 fits", "12345/2"}},
		{"the old host's alone", "does_not_fit", []string{old}, []string{"12345/2"}},
		{"the right number, another digest", "does_not_fit", []string{"46288 13 2 2D711642B726B04401627CA9FBAC32F5C8530FB1903CC4DB02258717921A4881"}, []string{"46288/2"}},
		{"SHA-1 fits, SHA-256 does not", "does_not_fit", []string{labDS1, old}, []string{"12345/2", "46288/1 fits ignored"}},
		{"SHA-1 fits, SHA-384 does not", "does_not_fit", []string{labDS1, strings.Replace(labDS384, " c4", " d4", 1)}, []string{"46288/4", "46288/1 fits ignored"}},
		{"the key's own in SHA-1 and SHA-256", "fits", []string{labDS1, labDS}, []string{"46288/2 fits", "46288/1 fits ignored"}},
		{"SHA-256 fits, SHA-1 does not", "fits", []string{oldSHA1, labDS}, []string{"46288/2 fits", "12345/1 ignored"}},
		{"two in SHA-1", "fits", []string{oldSHA1, labDS1}, []string{"46288/1 fits", "12345/1"}},
		{"none", "none", nil, nil},
	} {
		dns.set(map[string]fakeAnswer{"ds example.com.": {ds: c.ds}})
		clock.add(time.Minute)
		got := decodeDNSCheck(t, websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, cookie, "")).DS
		var found []string
		for _, r := range got.Found {
			words := fmt.Sprintf("%d/%d", r.KeyTag, r.DigestType)
			if r.Fits {
				words += " fits"
			}
			if r.Ignored {
				words += " ignored"
			}
			found = append(found, words)
		}
		if got.State != c.state || !slices.Equal(found, c.found) {
			t.Errorf("%s: %s %q", c.name, got.State, found)
		}
	}
}

// labKey is a key a real PowerDNS 5.1.8 made for example.com, and labDS and
// labDS384 the DS records it gave for it. labDS1 is the same key's in SHA-1,
// which PowerDNS no longer gives, worked out by hand (RFC 4034, 5.1.4).
const (
	labDS    = "46288 13 2 c2a774fc67f167b0e8d9df2fa46095ff819b462cfe856355726f0b2503cc2cb3"
	labDS1   = "46288 13 1 2a68e51755b4c3beee57b5a25b85c3a475c59c74"
	labDS384 = "46288 13 4 c427a7fb25b2ee1e1ec1972dd091fc0f03248f18c04da7e71fa4cb042b3d3239b1c0bc1ef76cac8f1b7593d24ace3536"
)

var labKey = hostaccounts.DNSKey{KeyTag: 46288, Algorithm: 13, Flags: 257, Digest: strings.Fields(labDS)[3],
	PublicKey: "44AwtOe3b6DLzWmVxdKq8iXCDaP2SqFB4FJzytUgl3L1Bld6XiZI9+x9YyyCz2dpK71BiO2SXmYdiZU/kRPozA=="}

// The check only reads: a change method is refused before any handler,
// and a check changes nothing in the account service.
func TestDNSCheckOnlyReads(t *testing.T) {
	f, broker, _, dns, _, site, _ := dnsCheckFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		if w := websiteRequest(f.handler, method, dnsCheckPath(site), map[string]any{}, cookie, csrf); w.Code != 405 {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body.String())
		}
	}
	if asked := dns.lookups(); len(asked) != 0 {
		t.Fatalf("asked %q", asked)
	}
	if w := websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, cookie, ""); w.Code != 200 {
		t.Fatalf("check: %d", w.Code)
	}
	broker.mu.Lock()
	defer broker.mu.Unlock()
	if len(broker.changes) != 0 {
		t.Fatalf("a check changed %q", broker.changes)
	}
}

// The API description names the check, its answer and its refusals.
func TestOpenAPIDescribesTheDNSCheck(t *testing.T) {
	f, _, _, _, _, _, _ := dnsCheckFixture(t, "203.0.113.10")
	cookie, _ := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", "/openapi.json", nil, cookie, "")
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			Summary     string `json:"summary"`
			Responses   map[string]struct {
				Content map[string]struct{ Schema map[string]any }
			}
		} `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Properties map[string]map[string]any
				Required   []string
			}
		}
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &spec) != nil {
		t.Fatalf("openapi: %d", w.Code)
	}
	op, ok := spec.Paths["/api/v1/websites/sites/{account_id}/dns-check"]["get"]
	if !ok || op.OperationID != "check-website-dns" || !strings.Contains(op.Summary, "What DNS says now") {
		t.Fatalf("operation %+v", op)
	}
	if ref := op.Responses["200"].Content["application/json"].Schema["$ref"]; ref != "#/components/schemas/WebsiteDNSCheck" {
		t.Fatalf("answer schema %v", ref)
	}
	name := spec.Components.Schemas["WebsiteDNSName"]
	if fmt.Sprint(name.Properties["state"]["enum"]) != "[points_here partly_here points_elsewhere no_record not_checked]" || fmt.Sprint(name.Properties["problem"]["enum"]) != "[timeout failed]" {
		t.Fatalf("name schema %+v", name.Properties)
	}
	if ds := spec.Components.Schemas["WebsiteDNSDS"]; fmt.Sprint(ds.Properties["state"]["enum"]) != "[none fits does_not_fit not_checked]" || slices.Contains(ds.Required, "ttl") || !slices.Contains(ds.Required, "found") {
		t.Fatalf("DS schema %+v", ds)
	}
	if slices.Contains(name.Required, "problem") || slices.Contains(name.Required, "technical") || !slices.Contains(name.Required, "addresses") {
		t.Fatalf("required %v", name.Required)
	}
}

// The check's refusals are read by customers too: plain words, the
// glossary's, no part of the server by name, and a step only an admin can
// take handed to "whoever runs this server" (the panel says the host),
// never in the first sentence. The rules of
// TestCustomerProblemSentencesUsePlainWords.
func TestDNSCheckSentencesUsePlainWords(t *testing.T) {
	internal := regexp.MustCompile(`(?i)account service|\bbroker\b|hostbroker|journalctl|install\.sh|\binstaller\b|(^|\s)--[a-z]|\brestic\b|\bmariadb\b|\bregistry\b|\bresolver\b|\bnxdomain\b|\bservfail\b`)
	words := regexp.MustCompile(`(?i)\bsites?('s)?\b|scheduled jobs?|sftp keys?|\bexports?\b|\brepositor(y|ies)\b|\bsnapshots?\b|\bdrills?\b`)
	host := regexp.MustCompile(`(?i)whoever runs this server`)
	sentenceEnd := regexp.MustCompile(`[.!?]\s+`)
	for name, text := range map[string]string{"dnsCheckNoAddress": dnsCheckNoAddress, "dnsCheckTooSoon": dnsCheckTooSoon, "dnsCheckStillOn": dnsCheckStillOn, "dnsCheckServerBusy": dnsCheckServerBusy} {
		if m := internal.FindString(text); m != "" {
			t.Errorf("%s names %q, which belongs under Technical details: %q", name, m, text)
		}
		if m := words.FindString(text); m != "" {
			t.Errorf("%s says %q where the glossary has another word: %q", name, m, text)
		}
		if parts := sentenceEnd.Split(text, -1); host.MatchString(parts[0]) {
			t.Errorf("%s hands over to the host in its first sentence: %q", name, text)
		}
		if !strings.HasSuffix(text, ".") {
			t.Errorf("%s: %q", name, text)
		}
	}
}

// secondLookup gives each name one A record and no name servers.
type secondLookup map[string]string

func (l secondLookup) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr(l[host])}, nil
}
func (secondLookup) LookupNS(context.Context, string) ([]*net.NS, error) { return nil, nil }
func (secondLookup) LookupMX(context.Context, string) ([]*net.MX, error) { return nil, nil }
func (secondLookup) LookupDS(context.Context, string) (dsRecords, error) {
	return dsRecords{}, nil
}
func (secondLookup) LookupTXT(context.Context, string) ([]string, error)  { return nil, nil }
func (secondLookup) LookupAddr(context.Context, string) ([]string, error) { return nil, nil }
func (secondLookup) LookupAt(context.Context, netip.Addr, string, uint16) ([]mdns.RR, error) {
	return nil, nil
}

// The second name server's name is compared with that server's address.
func TestDNSCheckComparesTheSecondNameServerWithItsOwnAddress(t *testing.T) {
	lookup := secondLookup{"ns1.host.test.": "203.0.113.10", "ns2.host.test.": "198.51.100.20"}
	pointTo := *websitePointTo("203.0.113.10")
	names := []string{"ns1.host.test", "ns2.host.test"}
	got := checkNameServers(t.Context(), lookup, "host.test", names, pointTo, NameServerAt{Name: names[1], Address: "198.51.100.20"}, true)
	if len(got.Addresses) != 2 || got.Addresses[0].State != dnsPointsHere || got.Addresses[0].PointTo != "" || got.Addresses[1].State != dnsPointsHere || got.Addresses[1].PointTo != "198.51.100.20" {
		t.Fatalf("%+v", got.Addresses)
	}
	// Without a second name server every name is compared with this server.
	if got = checkNameServers(t.Context(), lookup, "host.test", names, pointTo, NameServerAt{}, true); got.Addresses[1].State != dnsPointsElsewhere || got.Addresses[1].PointTo != "" {
		t.Fatalf("%+v", got.Addresses)
	}
}
