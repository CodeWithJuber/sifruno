package hostaccounts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

// fakeDNS is PowerDNS for tests: zones by name, a serial PowerDNS bumps on
// every change (soa_edit_api DEFAULT), and off when no key is installed.
// Signing is as PowerDNS 5.1.8 does it, measured on one: see SignZone.
type fakeDNS struct {
	mu        sync.Mutex
	off       bool
	zones     map[string]pdnsZone
	keys      map[string][]pdnsKey
	made      int
	patches   int
	signs     int
	failPatch error
	failZone  error
	failSign  error
	failKeys  error
	// transfers lists the zones Transfer was called for; failTransfer
	// fails it for one zone ("*": every zone).
	transfers    []string
	failTransfer string
}

func (f *fakeDNS) Transfer(_ context.Context, name, kind, catalog string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	z, ok := f.zones[name]
	if !ok || f.failTransfer == name || f.failTransfer == "*" {
		return ErrUnavailable
	}
	f.transfers = append(f.transfers, name)
	z.Kind, z.TransferKeys = kind, []string{dnsTransferKey}
	if catalog != "" {
		z.Catalog = catalog
	}
	f.zones[name] = z
	return nil
}

func (f *fakeDNS) Zones(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.off {
		return nil, ErrDNSOff
	}
	var names []string
	for n := range f.zones {
		names = append(names, n)
	}
	return names, nil
}

func (f *fakeDNS) Zone(_ context.Context, name string) (pdnsZone, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.off {
		return pdnsZone{}, false, ErrDNSOff
	}
	if f.failZone != nil {
		return pdnsZone{}, false, f.failZone
	}
	z, ok := f.zones[name]
	return z, ok, nil
}

func (f *fakeDNS) CreateZone(_ context.Context, z pdnsZone) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.off {
		return ErrDNSOff
	}
	if _, ok := f.zones[z.Name]; ok {
		return ErrDNSZoneTaken
	}
	z.Serial = 2026122001
	for i := range z.RRSets {
		z.RRSets[i].ChangeType = ""
	}
	f.zones[z.Name] = z
	return nil
}

func (f *fakeDNS) PatchZone(_ context.Context, name string, sets []pdnsRRSet) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	z, ok := f.zones[name]
	if !ok {
		return ErrUnavailable
	}
	if f.failPatch != nil {
		return f.failPatch
	}
	f.patches++
	for _, set := range sets {
		z.RRSets = slices.DeleteFunc(slices.Clone(z.RRSets), func(o pdnsRRSet) bool { return o.Name == set.Name && o.Type == set.Type })
		if set.ChangeType == "REPLACE" {
			set.ChangeType = ""
			z.RRSets = append(z.RRSets, set)
		}
	}
	z.Serial++
	f.zones[name] = z
	return nil
}

func (f *fakeDNS) DeleteZone(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.zones, name)
	delete(f.keys, name)
	return nil
}

// SignZone raises the serial whatever it changes. Signing adds a new key
// unless one signs already, and leaves an inactive one beside it. Stopping
// deletes every key when one signs, and nothing when none does. No record
// set comes or goes.
func (f *fakeDNS) SignZone(_ context.Context, name string, sign bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	z, ok := f.zones[name]
	if !ok {
		return ErrUnavailable
	}
	if f.failSign != nil {
		return f.failSign
	}
	f.signs++
	signs := slices.ContainsFunc(f.keys[name], func(k pdnsKey) bool { return k.Active })
	switch {
	case sign && !signs:
		if f.keys == nil {
			f.keys = map[string][]pdnsKey{}
		}
		f.made++
		f.keys[name] = append(f.keys[name], testKey(f.made))
	case !sign && signs:
		delete(f.keys, name)
	}
	z.DNSSEC = slices.ContainsFunc(f.keys[name], func(k pdnsKey) bool { return k.Active })
	z.Serial++
	f.zones[name] = z
	return nil
}

func (f *fakeDNS) Keys(_ context.Context, name string) ([]pdnsKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failKeys != nil {
		return nil, f.failKeys
	}
	return slices.Clone(f.keys[name]), nil
}

// testKey is the nth key PowerDNS makes: a CSK of ECDSA P-256, in its form.
func testKey(n int) pdnsKey {
	key := bytes.Repeat([]byte{byte(n)}, 64)
	digest := func(size int) string { return strings.Repeat(fmt.Sprintf("%02x", n), size) }
	return pdnsKey{KeyType: "csk", Active: true, Published: true, DNSKey: "257 3 13 " + base64.StdEncoding.EncodeToString(key),
		DS: []string{fmt.Sprintf("%d 13 2 %s", 50000+n, digest(32)), fmt.Sprintf("%d 13 4 %s", 50000+n, digest(48))}}
}

func dnsStore(t *testing.T) (*store, *fakeDNS, Account) {
	t.Helper()
	s, _, _ := setupStore(t)
	f := &fakeDNS{zones: map[string]pdnsZone{}}
	s.dns = f
	return s, f, createFixture(t, s)
}

var testNameservers = []string{"ns1.host.test", "ns2.host.test"}

func enableFixture(t *testing.T, s *store, a Account) DNSZone {
	t.Helper()
	z, err := s.enableDNS(context.Background(), a.ID, EnableDNSInput{ExpectedRevision: a.Revision, Nameservers: testNameservers, Address: "203.0.113.10"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	return z
}

func TestDNSContentIsWrittenByTheBroker(t *testing.T) {
	long := strings.Repeat("a", 300)
	good := map[[2]string]string{
		{"A", "192.0.2.1"}:                    "192.0.2.1",
		{"AAAA", "2001:db8::1"}:               "2001:db8::1",
		{"CNAME", "shop.example.net"}:         "shop.example.net.",
		{"MX", "10 mail.example.net"}:         "10 mail.example.net.",
		{"TXT", "v=spf1 -all"}:                `"v=spf1 -all"`,
		{"TXT", `say "hi" \ bye`}:             `"say \"hi\" \\ bye"`,
		{"TXT", long}:                         `"` + long[:255] + `" "` + long[255:] + `"`,
		{"MX", "0 _mx.example.net"}:           "0 _mx.example.net.",
		{"CNAME", "x._domainkey.example.net"}: "x._domainkey.example.net.",
	}
	for in, want := range good {
		got, ok := dnsContent(in[0], in[1])
		if !ok || got != want {
			t.Fatalf("%v: %q %v", in, got, ok)
		}
		if back := dnsValue(in[0], got); back != in[1] {
			t.Fatalf("%v read back as %q", in, back)
		}
	}
	for _, in := range [][2]string{
		{"A", "2001:db8::1"}, {"A", "192.0.2.01"}, {"A", "::ffff:192.0.2.1"}, {"AAAA", "192.0.2.1"}, {"AAAA", "::ffff:192.0.2.1"},
		{"A", "host.example"}, {"CNAME", "localhost"}, {"CNAME", "shop.example.net."}, {"CNAME", "Shop.example.net"},
		{"CNAME", "a..b"}, {"MX", "mail.example.net"}, {"MX", "010 mail.example.net"}, {"MX", "65536 mail.example.net"},
		{"MX", "-1 mail.example.net"}, {"CNAME", "1.2.3.4"}, {"MX", "10 mail.example.123"}, {"MX", "10  mail.example.net"}, {"TXT", ""}, {"TXT", "line\nbreak"}, {"TXT", "é"},
		{"TXT", strings.Repeat("a", maxDNSText+1)}, {"SRV", "0 0 1 x.example"}, {"NS", "ns.example.net"},
	} {
		if got, ok := dnsContent(in[0], in[1]); ok {
			t.Fatalf("%v accepted as %q", in, got)
		}
	}
	for _, bad := range []string{`abc`, `"abc`, `"abc\`, `"\999"`, ` "a"`} {
		if got, ok := dnsTXTText(bad); ok {
			t.Fatalf("%q read as %q", bad, got)
		}
	}
	if got, ok := dnsTXTText(`"a\032b" "c"`); !ok || got != "a b"+"c" {
		t.Fatalf("%q %v", got, ok)
	}
}

func TestDNSNamesStayInsideTheZone(t *testing.T) {
	for name, want := range map[string]string{"@": "fixture.test.", "www": "www.fixture.test.", "_dmarc": "_dmarc.fixture.test.",
		"*": "*.fixture.test.", "*.shop": "*.shop.fixture.test.", "x._domainkey": "x._domainkey.fixture.test."} {
		got, ok := dnsAbsolute(name, "fixture.test")
		if !ok || got != want {
			t.Fatalf("%q: %q %v", name, got, ok)
		}
		if back, ok := dnsRelative(got, "fixture.test"); !ok || back != name {
			t.Fatalf("%q read back as %q", got, back)
		}
	}
	for _, name := range []string{"", ".", "www.", ".www", "WWW", "a..b", "shop.*", "**", "-a", "a-", "a b", "fixture.test.", "@.www", strings.Repeat("a", 64)} {
		if got, ok := dnsAbsolute(name, "fixture.test"); ok {
			t.Fatalf("%q accepted as %q", name, got)
		}
	}
	if _, ok := dnsRelative("other.test.", "fixture.test"); ok {
		t.Fatal("a name outside the zone read as inside it")
	}
	if _, ok := dnsRelative("evilfixture.test.", "fixture.test"); ok {
		t.Fatal("a name ending in the domain without a dot read as inside it")
	}
}

func TestEnableDNSTakesOnlyAPublicAddressAndTwoNameservers(t *testing.T) {
	ok := EnableDNSInput{ExpectedRevision: 1, Nameservers: testNameservers, Address: "203.0.113.10"}
	if !validEnableDNS(ok, "admin") {
		t.Fatal("refused a good input")
	}
	for _, addr := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.1", "172.16.0.1", "169.254.1.1", "0.0.0.0", "224.0.0.1", "255.255.255.255", "2001:db8::1", "203.0.113.010", "",
		"100.64.0.1", "100.127.255.254", "240.0.0.1", "0.1.2.3", "198.18.0.1", "198.19.255.1", "192.0.0.1", "::ffff:8.8.8.8"} {
		in := ok
		in.Address = addr
		if validEnableDNS(in, "admin") {
			t.Fatalf("%q accepted", addr)
		}
	}
	for _, ns := range [][]string{nil, {"ns1.host.test"}, {"ns1.host.test", "ns1.host.test"}, {"ns1.host.test", "ns2"}, {"a.test", "b.test", "c.test"}} {
		in := ok
		in.Nameservers = ns
		if validEnableDNS(in, "admin") {
			t.Fatalf("%q accepted", ns)
		}
	}
	if in := ok; validEnableDNS(EnableDNSInput{Nameservers: in.Nameservers, Address: in.Address}, "admin") || validEnableDNS(ok, "") {
		t.Fatal("no revision or no actor accepted")
	}
}

func TestDNSRecordsChangeChecksEveryField(t *testing.T) {
	base := DNSRecordsInput{ExpectedRevision: 1, ExpectedSerial: 5, Name: "www", Type: "A", TTL: 300, Values: []string{"192.0.2.1", "192.0.2.2"}}
	set, ok := dnsRecordsChange(base, "admin", "fixture.test")
	if !ok || set.Name != "www.fixture.test." || set.ChangeType != "REPLACE" || len(set.Records) != 2 || set.TTL != 300 {
		t.Fatalf("%+v %v", set, ok)
	}
	del := base
	del.TTL, del.Values = 0, nil
	if set, ok = dnsRecordsChange(del, "admin", "fixture.test"); !ok || set.ChangeType != "DELETE" || set.Records == nil {
		t.Fatalf("%+v %v", set, ok)
	}
	bad := []func(*DNSRecordsInput){
		func(in *DNSRecordsInput) { in.ExpectedSerial = 0 },
		func(in *DNSRecordsInput) { in.ExpectedRevision = 0 },
		func(in *DNSRecordsInput) { in.Type = "NS" },
		func(in *DNSRecordsInput) { in.Type = "SOA" },
		func(in *DNSRecordsInput) { in.TTL = 59 },
		func(in *DNSRecordsInput) { in.TTL = 86401 },
		func(in *DNSRecordsInput) { in.Values = []string{"192.0.2.1", "192.0.2.1"} },
		func(in *DNSRecordsInput) { in.Name = "a..b" },
		func(in *DNSRecordsInput) { in.Type, in.Name, in.Values = "CNAME", "@", []string{"x.example.net"} },
		func(in *DNSRecordsInput) { in.Type, in.Values = "CNAME", []string{"x.example.net", "y.example.net"} },
		func(in *DNSRecordsInput) { in.Values, in.TTL = nil, 300 },
		func(in *DNSRecordsInput) { in.Values = make([]string, maxDNSValues+1) },
	}
	for i, change := range bad {
		in := base
		in.Values = slices.Clone(base.Values)
		change(&in)
		if _, ok := dnsRecordsChange(in, "admin", "fixture.test"); ok {
			t.Fatalf("case %d accepted: %+v", i, in)
		}
	}
}

func TestListenerUIDsReadTheKernelTable(t *testing.T) {
	table := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:4685 00000000:0000 0A 00000000:00000000 00:00000000 00000000   990        0 1 1 0000000000000000 100 0 0 10 0
   1: 0100007F:D431 0100007F:4685 01 00000000:00000000 00:00000000 00000000  1000        0 2 1 0000000000000000 20 4 30 10 -1
   2: 00000000:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 3 1 0000000000000000 100 0 0 10 0
   3: 00000000:4686 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1001        0 4 1 0000000000000000 100 0 0 10 0
   4: 0100007F:4685 0100007F:D431 01 00000000:00000000 00:00000000 00000000   990        0 6 1 0000000000000000 20 4 30 10 -1
`
	uids, err := listenerUIDs([]byte(table), pdnsAPIPort)
	if err != nil || !slices.Equal(uids, []int{990}) {
		t.Fatalf("%v %v", uids, err)
	}
	if peers, err := peerUIDs([]byte(table), pdnsAPIPort, 0xD431); err != nil || !slices.Equal(peers, []int{990}) {
		t.Fatalf("%v %v", peers, err)
	}
	if peers, _ := peerUIDs([]byte(table), pdnsAPIPort, 0xD432); len(peers) != 0 {
		t.Fatalf("%v", peers)
	}
	if apiOwned(uids, 990) != nil || apiOwned(uids, 991) == nil || apiOwned(nil, 990) == nil || apiOwned([]int{990, 1000}, 990) == nil {
		t.Fatal("the owner check does not hold")
	}
	squatter := table + "   5: 00000000:4685 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 5 1 0000000000000000 100 0 0 10 0\n"
	if uids, _ := listenerUIDs([]byte(squatter), pdnsAPIPort); apiOwned(uids, 990) == nil {
		t.Fatalf("a squatter on 0.0.0.0 passed: %v", uids)
	}
	for _, bad := range []string{"", "garbage", "  sl  local_address\n 0: short line\n", "  sl  local_address rem st a b c uid\n 0: 0100007F:4685 0:0 0A x x x nope\n",
		"  sl  local_address rem st a b c uid\n 0: 0100007F:14685 00000000:0000 0A x x x 0\n"} {
		if _, err := listenerUIDs([]byte(bad), pdnsAPIPort); err == nil {
			t.Fatalf("%q read", bad)
		}
	}
}

func TestDNSZoneLifecycle(t *testing.T) {
	s, f, a := dnsStore(t)
	ctx := context.Background()
	z, err := s.dnsZone(ctx, a.ID)
	if err != nil || !z.Available || z.Hosted || z.Domain != "fixture.test" || len(z.RecordSets) != 0 {
		t.Fatalf("%+v %v", z, err)
	}
	z = enableFixture(t, s, a)
	got := map[string][]string{}
	for _, set := range z.RecordSets {
		got[set.Name+" "+set.Type] = set.Values
	}
	if !z.Hosted || z.Serial == 0 || len(got) != 4 || !slices.Equal(got["@ NS"], testNameservers) || !slices.Equal(got["@ A"], []string{"203.0.113.10"}) ||
		!slices.Equal(got["www A"], []string{"203.0.113.10"}) || !strings.HasPrefix(got["@ SOA"][0], "ns1.host.test. hostmaster.fixture.test. ") {
		t.Fatalf("%+v", z)
	}
	if fz := f.zones["fixture.test."]; fz.Kind != "Native" || fz.SOAEditAPI != "DEFAULT" {
		t.Fatalf("%+v", fz)
	}
	if _, err = s.enableDNS(ctx, a.ID, EnableDNSInput{ExpectedRevision: a.Revision, Nameservers: testNameservers, Address: "203.0.113.10"}, "test operator"); !errors.Is(err, ErrDNSZoneTaken) {
		t.Fatal(err)
	}
	set := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: "_dmarc", Type: "TXT", TTL: 300, Values: []string{"v=DMARC1; p=none"}}
	z2, err := s.setDNSRecords(ctx, a.ID, set, "test operator")
	if err != nil || z2.Serial != z.Serial+1 || !slices.ContainsFunc(z2.RecordSets, func(r DNSRecordSet) bool {
		return r.Name == "_dmarc" && r.Type == "TXT" && slices.Equal(r.Values, set.Values)
	}) {
		t.Fatalf("%+v %v", z2, err)
	}
	// The serial the caller saw is gone: a second change from that view is refused.
	if _, err = s.setDNSRecords(ctx, a.ID, set, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	cname := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z2.Serial, Name: "www", Type: "CNAME", TTL: 300, Values: []string{"shop.example.net"}}
	if _, err = s.setDNSRecords(ctx, a.ID, cname, "test operator"); !errors.Is(err, ErrDNSNameTaken) {
		t.Fatal(err)
	}
	beside := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z2.Serial, Name: "www", Type: "A"}
	z3, err := s.setDNSRecords(ctx, a.ID, beside, "test operator")
	if err != nil || slices.ContainsFunc(z3.RecordSets, func(r DNSRecordSet) bool { return r.Name == "www" }) {
		t.Fatalf("%+v %v", z3, err)
	}
	cname.ExpectedSerial = z3.Serial
	if z3, err = s.setDNSRecords(ctx, a.ID, cname, "test operator"); err != nil {
		t.Fatal(err)
	}
	stale := DNSRecordsInput{ExpectedRevision: a.Revision + 1, ExpectedSerial: z3.Serial, Name: "x", Type: "A", TTL: 300, Values: []string{"192.0.2.1"}}
	if _, err = s.setDNSRecords(ctx, a.ID, stale, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err = s.disableDNS(ctx, a.ID, DisableDNSInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	off, err := s.disableDNS(ctx, a.ID, DisableDNSInput{ExpectedRevision: a.Revision, ExpectedSerial: z3.Serial}, "test operator")
	if err != nil || off.Hosted || len(f.zones) != 0 {
		t.Fatalf("%+v %v", off, err)
	}
	var actions []string
	for _, e := range off.Recent {
		actions = append(actions, e.Action+" "+e.Name+" "+e.Type)
	}
	want := []string{"enabled  ", "set _dmarc TXT", "set www A", "set www CNAME", "disabled  "}
	if !slices.Equal(actions, want) || off.Recent[0].Actor != "test operator" {
		t.Fatalf("%q", actions)
	}
	if _, err = s.setDNSRecords(ctx, a.ID, DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: 1, Name: "x", Type: "A", TTL: 300, Values: []string{"192.0.2.1"}}, "test operator"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

// dnsLiveStore is dnsStore with a live website that also has aliases.
func dnsLiveStore(t *testing.T, aliases ...string) (*store, *fakeDNS, Account) {
	t.Helper()
	s, _ := webStore(t)
	f := &fakeDNS{zones: map[string]pdnsZone{}}
	s.dns = f
	live := liveFixture(t, s)
	got, err := s.setSiteDomains(context.Background(), live.Account.ID, domainsInput(live, aliases), "test operator")
	if err != nil {
		t.Fatal(err)
	}
	return s, f, got.Account
}

// setNames are the names of a zone's sets of one type.
func setNames(z DNSZone, typ string) []string {
	names := []string{}
	for _, set := range z.RecordSets {
		if set.Type == typ {
			names = append(names, set.Name)
		}
	}
	return names
}

// The names that already work here point at the server from the zone's
// start: moving a domain's DNS to it breaks none of them. A name outside
// the zone gets nothing.
func TestNewZoneCarriesTheNamesThatAlreadyWork(t *testing.T) {
	s, f, a := dnsLiveStore(t, "www.fixture.test", "shop.fixture.test", "fixture.example", "a.b.fixture.test")
	in := EnableDNSInput{ExpectedRevision: a.Revision, Nameservers: []string{"ns1.fixture.test", "ns2.host.test"}, Address: "203.0.113.10",
		PanelHosts: []string{"panel.fixture.test", "shop.fixture.test"}}
	z, err := s.enableDNS(context.Background(), a.ID, in, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := setNames(z, "A"), []string{"@", "a.b", "ns1", "panel", "shop", "www"}; !slices.Equal(got, want) {
		t.Fatalf("A records for %q, want %q", got, want)
	}
	for _, set := range f.zones["fixture.test."].RRSets {
		if set.Type == "A" && (set.TTL != dnsDefaultTTL || len(set.Records) != 1 || set.Records[0].Content != "203.0.113.10") {
			t.Fatalf("%+v", set)
		}
	}
	if len(z.RecordSets) != 8 {
		t.Fatalf("%+v", z.RecordSets)
	}
}

// A new zone never starts with a name of another account: the zone that
// would hold one is refused, whoever else names it.
func TestNewZoneRefusesAPanelNameOfAnotherAccount(t *testing.T) {
	s, f, a := dnsStore(t)
	if _, err := s.create(context.Background(), CreateInput{Username: "panelacct", Domain: "panel.fixture.test", Reason: "Synthetic"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	in := EnableDNSInput{ExpectedRevision: a.Revision, Nameservers: testNameservers, Address: "203.0.113.10", PanelHosts: []string{"panel.fixture.test"}}
	if _, err := s.enableDNS(context.Background(), a.ID, in, "test operator"); !errors.Is(err, ErrDNSZoneTaken) || len(f.zones) != 0 {
		t.Fatalf("%v %v", err, f.zones)
	}
}

// The panel's names come typed, bounded and inside the zone, or not at all.
func TestEnableDNSChecksThePanelsNames(t *testing.T) {
	s, f, a := dnsStore(t)
	many := []string{}
	for i := 0; i <= maxDNSPanelHosts; i++ {
		many = append(many, fmt.Sprintf("p%d.fixture.test", i))
	}
	for name, hosts := range map[string][]string{
		"outside the zone": {"panel.host.test"}, "ends in the domain without a dot": {"evilfixture.test"}, "above the zone": {"test"},
		"a wildcard": {"*.fixture.test"}, "a final dot": {"panel.fixture.test."}, "upper case": {"Panel.fixture.test"}, "an address": {"203.0.113.10"},
		"twice": {"panel.fixture.test", "panel.fixture.test"}, "too many": many, "empty": {""},
	} {
		in := EnableDNSInput{ExpectedRevision: a.Revision, Nameservers: testNameservers, Address: "203.0.113.10", PanelHosts: hosts}
		if _, err := s.enableDNS(context.Background(), a.ID, in, "test operator"); !errors.Is(err, ErrInvalid) || len(f.zones) != 0 {
			t.Fatalf("%s: %v, %d zones", name, err, len(f.zones))
		}
	}
	in := EnableDNSInput{ExpectedRevision: a.Revision, Nameservers: testNameservers, Address: "203.0.113.10", PanelHosts: many[:maxDNSPanelHosts]}
	if z, err := s.enableDNS(context.Background(), a.ID, in, "test operator"); err != nil || len(setNames(z, "A")) != maxDNSPanelHosts+2 {
		t.Fatalf("%v %+v", err, z)
	}
}

func TestEnableDNSRefusesAZoneAroundOrInsideAnother(t *testing.T) {
	ctx := context.Background()
	in := func(a Account) EnableDNSInput {
		return EnableDNSInput{ExpectedRevision: a.Revision, Nameservers: testNameservers, Address: "203.0.113.10"}
	}
	for _, hosted := range []string{"test.", "blog.fixture.test."} {
		s, f, a := dnsStore(t)
		f.zones[hosted] = pdnsZone{Name: hosted, Serial: 1}
		if _, err := s.enableDNS(ctx, a.ID, in(a), "test operator"); !errors.Is(err, ErrDNSZoneTaken) {
			t.Fatalf("%s: %v", hosted, err)
		}
		if len(f.zones) != 1 {
			t.Fatalf("%s: a zone was made", hosted)
		}
	}
	// Another account's domain inside this one's: its names stay its own.
	s, f, a := dnsStore(t)
	other, err := s.create(ctx, CreateInput{Username: "shopacct", Domain: "shop.fixture.test", Reason: "Synthetic"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.enableDNS(ctx, a.ID, in(a), "test operator"); !errors.Is(err, ErrDNSZoneTaken) {
		t.Fatal(err)
	}
	if _, err = s.enableDNS(ctx, other.ID, in(other), "test operator"); err != nil || len(f.zones) != 1 {
		t.Fatalf("%v %v", err, f.zones)
	}
	if _, err = s.enableDNS(ctx, a.ID, in(a), "test operator"); !errors.Is(err, ErrDNSZoneTaken) {
		t.Fatal(err)
	}
}

func TestDNSOffWithoutPowerDNS(t *testing.T) {
	s, f, a := dnsStore(t)
	f.off = true
	z, err := s.dnsZone(context.Background(), a.ID)
	if err != nil || z.Available || z.Hosted || z.Domain != a.Domain {
		t.Fatalf("%+v %v", z, err)
	}
	if _, err = s.enableDNS(context.Background(), a.ID, EnableDNSInput{ExpectedRevision: a.Revision, Nameservers: testNameservers, Address: "203.0.113.10"}, "admin"); !errors.Is(err, ErrDNSOff) {
		t.Fatal(err)
	}
	s.dns = nil
	if _, err = s.dnsZone(context.Background(), a.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err = s.dnsZone(context.Background(), strings.Repeat("0", 32)); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

// While PowerDNS does not answer, an account that never had a zone, or
// whose zone was turned off, is answered so from its journal; one that may
// have a zone is not guessed at. The client takes the answer as it is.
func TestDNSZoneWhilePowerDNSDoesNotAnswer(t *testing.T) {
	ctx := context.Background()
	s, f, a := dnsStore(t)
	h := handler(s)
	c := &client{configured: true, slow: &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result(), nil
	})}}
	down := func() (DNSZone, error) {
		f.failZone = ErrUnavailable
		defer func() { f.failZone = nil }()
		return c.DNSZone(ctx, a.ID)
	}
	if z, err := down(); err != nil || !z.Unanswered || !z.Available || z.Hosted || z.Domain != a.Domain || len(z.Recent) != 0 {
		t.Fatalf("never hosted: %+v %v", z, err)
	}
	if z, err := c.DNSZone(ctx, a.ID); err != nil || z.Unanswered {
		t.Fatalf("PowerDNS answers: %+v %v", z, err)
	}
	z := enableFixture(t, s, a)
	if z, err := down(); !errors.Is(err, ErrUnavailable) || z.Domain != "" {
		t.Fatalf("hosted: %+v %v", z, err)
	}
	if _, err := s.disableDNS(ctx, a.ID, DisableDNSInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if z, err := down(); err != nil || !z.Unanswered || z.Hosted || len(z.Recent) != 2 {
		t.Fatalf("turned off: %+v %v", z, err)
	}
	if err := s.appendDNSEvent(DNSEvent{AccountID: a.ID, Domain: a.Domain, Action: "failed", Actor: "test operator"}); err != nil {
		t.Fatal(err)
	}
	if _, err := down(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a removal PowerDNS did not confirm: %v", err)
	}
	if _, err := checkedDNSZone(DNSZone{Available: true, Domain: a.Domain, Hosted: true, Serial: 1, RecordSets: []DNSRecordSet{}, Recent: []DNSEvent{}, Unanswered: true}, a.ID); err == nil {
		t.Fatal("the client took a hosted zone that PowerDNS did not answer for")
	}
}

func TestDNSRoutes(t *testing.T) {
	s, _, a := dnsStore(t)
	h := handler(s)
	call := func(method, path, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://unix"+path, strings.NewReader(payload))
		req.Host = "unix"
		if payload != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	base := "/v1/accounts/" + a.ID + "/dns"
	var z DNSZone
	if rec := call("GET", base, ""); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &z) != nil || !z.Available || z.Hosted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := call("GET", "/v1/accounts/"+strings.Repeat("0", 32)+"/dns", ""); rec.Code != 404 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for _, body := range []string{
		`{"input":{"expected_revision":1,"nameservers":["ns1.host.test","ns2.host.test"],"address":"127.0.0.1"},"actor":"admin"}`,
		`{"input":{"expected_revision":1,"nameservers":["ns1.host.test","ns2.host.test"],"address":"203.0.113.10","zone":"other.test"},"actor":"admin"}`,
		`{"input":{"expected_revision":1,"nameservers":"ns1.host.test","address":"203.0.113.10"},"actor":"admin"}`,
	} {
		if rec := call("POST", base+"/enable", body); rec.Code != 400 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	rec := call("POST", base+"/enable", `{"input":{"expected_revision":1,"nameservers":["ns1.host.test","ns2.host.test"],"address":"203.0.113.10","panel_hosts":["panel.fixture.test"]},"actor":"admin"}`)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &z) != nil || !z.Hosted || !slices.Contains(setNames(z, "A"), "panel") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec = call("POST", base+"/enable", `{"input":{"expected_revision":1,"nameservers":["ns1.host.test","ns2.host.test"],"address":"203.0.113.10"},"actor":"admin"}`); rec.Code != 409 || !strings.Contains(rec.Body.String(), "dns_zone_taken") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec = call("POST", base+"/records", `{"input":{"expected_revision":1,"expected_serial":1,"name":"www","type":"A","ttl":300,"values":["192.0.2.1"],"domain":"other.test"},"actor":"admin"}`); rec.Code != 400 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	body, _ := json.Marshal(map[string]any{"input": DNSRecordsInput{ExpectedRevision: 1, ExpectedSerial: z.Serial, Name: "www", Type: "CNAME", TTL: 300, Values: []string{"x.example.net"}}, "actor": "admin"})
	if rec = call("POST", base+"/records", string(body)); rec.Code != 409 || !strings.Contains(rec.Body.String(), "dns_name_taken") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec = call("POST", base+"/nameservers", `{"input":{"expected_revision":1,"expected_serial":1,"nameservers":["ns1.host.test","ns2.host.test"],"address":"203.0.113.10","domain":"other.test"},"actor":"admin"}`); rec.Code != 400 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	body, _ = json.Marshal(map[string]any{"input": DNSNameserversInput{ExpectedRevision: 1, ExpectedSerial: z.Serial, Nameservers: []string{"ns3.host.test", "ns4.host.test"}, Address: "203.0.113.10"}, "actor": "admin"})
	if rec = call("POST", base+"/nameservers", string(body)); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &z) != nil || !slices.Equal(setValues(z, "@", "NS"), []string{"ns3.host.test", "ns4.host.test"}) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for _, change := range []struct {
		path   string
		signed bool
	}{{"/sign", true}, {"/unsign", false}} {
		if rec = call("POST", base+change.path, `{"input":{"expected_revision":1,"expected_serial":1,"zone":"other.test"},"actor":"admin"}`); rec.Code != 400 {
			t.Fatalf("%s: %d %s", change.path, rec.Code, rec.Body)
		}
		if rec = call("POST", base+change.path, `{"input":{"expected_revision":1,"expected_serial":1},"actor":"admin"}`); rec.Code != 409 {
			t.Fatalf("%s with an old serial: %d %s", change.path, rec.Code, rec.Body)
		}
		body, _ = json.Marshal(map[string]any{"input": SignDNSInput{ExpectedRevision: 1, ExpectedSerial: z.Serial}, "actor": "admin"})
		z = DNSZone{}
		if rec = call("POST", base+change.path, string(body)); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &z) != nil || z.Signed != change.signed || (len(z.Keys) == 1) != change.signed {
			t.Fatalf("%s: %d %s", change.path, rec.Code, rec.Body)
		}
		if _, err := checkedDNSZone(z, a.ID); err != nil {
			t.Fatalf("the client refused the broker's answer: %v", err)
		}
	}
	body, _ = json.Marshal(map[string]any{"input": DisableDNSInput{ExpectedRevision: 1, ExpectedSerial: z.Serial}, "actor": "admin"})
	z = DNSZone{}
	if rec = call("POST", base+"/disable", string(body)); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &z) != nil || z.Hosted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if _, err := checkedDNSZone(z, a.ID); err != nil {
		t.Fatalf("the client refused the broker's answer: %v", err)
	}
	if _, err := checkedDNSZone(z, strings.Repeat("0", 32)); err == nil {
		t.Fatal("the client kept journal rows of another account")
	}
}

func TestDNSNeverAnswersForAnotherAccountsNames(t *testing.T) {
	ctx := context.Background()
	s, f, a := dnsStore(t)
	z := enableFixture(t, s, a)
	// An account made after the zone, inside it: its names stay its own.
	if _, err := s.create(ctx, CreateInput{Username: "shopacct", Domain: "shop.fixture.test", Reason: "Synthetic"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shop", "www.shop", "x.shop", "*.shop", "*"} {
		in := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: name, Type: "A", TTL: 300, Values: []string{"192.0.2.66"}}
		if _, err := s.setDNSRecords(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrDNSZoneTaken) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"@", "www", "blog", "*.blog", "shopx", "*.www"} {
		in := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: name, Type: "A", TTL: 300, Values: []string{"192.0.2.1"}}
		var err error
		if z, err = s.setDNSRecords(ctx, a.ID, in, "test operator"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	del := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: "shop", Type: "A"}
	if _, err := s.setDNSRecords(ctx, a.ID, del, "test operator"); err != nil {
		t.Fatalf("removing a set refused: %v", err)
	}
	if f.patches != 7 {
		t.Fatalf("%d patches", f.patches)
	}
}

func TestOtherAccountNamesCountAliasesAndRedirects(t *testing.T) {
	domains := encodeSiteDomains(SiteDomains{Aliases: []string{"alias.test"}, Redirects: []SiteRedirect{{Domain: "old.test", Target: "https://alias.test/", Status: 301}}})
	next := encodeSiteDomains(SiteDomains{Aliases: []string{"coming.test"}, Redirects: []SiteRedirect{}})
	other := record{Account: Account{ID: strings.Repeat("b", 32), Domain: "other.test"}, Domains: domains, DomainsNext: next, Pending: &pending{Action: "domains"}}
	names := otherAccountNames([]record{other, {Account: Account{ID: strings.Repeat("a", 32), Domain: "mine.test"}}}, strings.Repeat("a", 32))
	slices.Sort(names)
	if !slices.Equal(names, []string{"alias.test", "coming.test", "old.test", "other.test"}) {
		t.Fatalf("%q", names)
	}
	for _, zone := range []string{"alias.test", "test", "old.test", "coming.test"} {
		if !dnsZoneTaken(zone+".", nil, zone, strings.Repeat("a", 32), []record{other}) {
			t.Fatalf("%s not taken", zone)
		}
	}
	if dnsZoneTaken("mine.test.", nil, "mine.test", strings.Repeat("a", 32), []record{other}) {
		t.Fatal("an unrelated zone was taken")
	}
}

func TestDNSZoneSizeIsBounded(t *testing.T) {
	ctx := context.Background()
	s, _, a := dnsStore(t)
	z := enableFixture(t, s, a)
	// Worst case: long names, and text of the characters JSON escapes.
	text := strings.Repeat(`<"&\`, maxDNSText/4)
	label := strings.Repeat("n", 60)
	refused := false
	for i := 0; i < maxDNSRecordSets && !refused; i++ {
		name := fmt.Sprintf("%s.%s.%s.t%d", label, label, label, i)
		in := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: name, Type: "TXT", TTL: 300, Values: []string{text[:1000] + fmt.Sprint(i)}}
		next, err := s.setDNSRecords(ctx, a.ID, in, "test operator")
		switch {
		case errors.Is(err, ErrInvalid):
			refused = true
		case err != nil:
			t.Fatal(err)
		default:
			z = next
		}
	}
	if !refused {
		t.Fatal("a zone grew past maxDNSZoneJSON")
	}
	// Fill the recent journal with rows of a full request's worth of values.
	for i := 0; i < recentDNSEvents; i++ {
		e := DNSEvent{AccountID: a.ID, Domain: a.Domain, Action: "set", Name: "big", Type: "TXT", Values: []string{text, text, text, text}, Actor: "test operator"}
		if err := s.appendDNSEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	full, err := s.dnsZone(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	var size dnsByteCount
	if err = encodeDNS(&size, full); err != nil || int(size) > dnsResponseBytes {
		t.Fatalf("the fullest answer is %d bytes, over the client's %d", size, dnsResponseBytes)
	}
	t.Logf("fullest answer: %d bytes of %d, %d record sets", size, dnsResponseBytes, len(full.RecordSets))
	// A smaller set in place of one still fits.
	in := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: "@", Type: "A", TTL: 300, Values: []string{"203.0.113.11"}}
	if _, err = s.setDNSRecords(ctx, a.ID, in, "test operator"); err != nil {
		t.Fatal(err)
	}
}

// One set stays far inside the 65,535 bytes a DNS answer can carry: the
// largest that fits is saved, one byte more has its own refusal, and the
// zone is not touched. Removing a set never meets the bound.
func TestDNSRecordSetSizeIsBounded(t *testing.T) {
	ctx := context.Background()
	s, f, a := dnsStore(t)
	z := enableFixture(t, s, a)
	texts := func(sizes ...int) []string {
		var out []string
		for i, n := range sizes {
			out = append(out, string(rune('a'+i))+strings.Repeat("x", n-1))
		}
		return out
	}
	// 4 x (12 + 4000 + 16) = 16112 bytes, and 272 more is the bound:
	// 12 + 258 + 2.
	full := texts(4000, 4000, 4000, 4000, 258)
	if got := dnsSetBytes("TXT", full); got != maxDNSSetBytes {
		t.Fatalf("the full set is %d bytes, not %d", got, maxDNSSetBytes)
	}
	set := func(typ string, values []string) DNSRecordsInput {
		return DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: "big", Type: typ, TTL: 300, Values: values}
	}
	hosts := []string{}
	for i := 0; i < maxDNSValues; i++ {
		hosts = append(hosts, fmt.Sprintf("%d %s.%s.%s.m%d.example.net", i, strings.Repeat("a", 60), strings.Repeat("b", 60), strings.Repeat("c", 60), i))
	}
	for name, in := range map[string]DNSRecordsInput{"TXT": set("TXT", texts(4000, 4000, 4000, 4000, 259)), "MX": set("MX", hosts)} {
		if _, err := s.setDNSRecords(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrDNSSetTooLarge) || !errors.Is(err, ErrInvalid) || f.patches != 0 {
			t.Fatalf("%s: %v, %d patches", name, err, f.patches)
		}
	}
	z, err := s.setDNSRecords(ctx, a.ID, set("TXT", full), "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.setDNSRecords(ctx, a.ID, DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: "big", Type: "TXT"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	// A hundred addresses, the most a set may have, always fit.
	if got := dnsSetBytes("AAAA", make([]string, maxDNSValues)); got > maxDNSSetBytes {
		t.Fatalf("%d IPv6 addresses are %d bytes", maxDNSValues, got)
	}
}

// The refusal keeps its own code through the socket and the client, which
// asks the broker nothing for a set it would refuse.
func TestDNSRecordSetTooLargeThroughTheClient(t *testing.T) {
	s, _, a := dnsStore(t)
	z := enableFixture(t, s, a)
	in := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: "big", Type: "TXT", TTL: 300}
	for i := 0; i < 5; i++ {
		in.Values = append(in.Values, fmt.Sprint(i)+strings.Repeat("x", 3999))
	}
	body, _ := json.Marshal(map[string]any{"input": in, "actor": "admin"})
	req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+a.ID+"/dns/records", strings.NewReader(string(body)))
	req.Host = "unix"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler(s).ServeHTTP(rec, req)
	if rec.Code != 422 || strings.TrimSpace(rec.Body.String()) != `{"error":"dns_set_too_large"}` {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	asked := 0
	c := &client{configured: true, slow: &http.Client{Transport: previewRoundTrip(func(*http.Request) (*http.Response, error) {
		asked++
		w := httptest.NewRecorder()
		w.WriteHeader(422)
		w.WriteString(`{"error":"dns_set_too_large"}`)
		return w.Result(), nil
	})}}
	if _, err := c.SetDNSRecords(context.Background(), a.ID, in, "admin"); !errors.Is(err, ErrDNSSetTooLarge) || asked != 0 {
		t.Fatalf("%v, asked %d", err, asked)
	}
	in.Values = in.Values[:1]
	if _, err := c.SetDNSRecords(context.Background(), a.ID, in, "admin"); !errors.Is(err, ErrDNSSetTooLarge) || asked != 1 {
		t.Fatalf("%v, asked %d", err, asked)
	}
	// A full set of the characters JSON writes longest fits in a request.
	h := handler(s)
	c.slow = &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result(), nil
	})}
	in.Values = nil
	for i := 0; i < 4; i++ {
		in.Values = append(in.Values, fmt.Sprint(i)+strings.Repeat("<", 3999))
	}
	if z, err := c.SetDNSRecords(context.Background(), a.ID, in, "admin"); err != nil || !slices.ContainsFunc(z.RecordSets, func(set DNSRecordSet) bool { return set.Name == "big" && len(set.Values) == 4 }) {
		t.Fatalf("%v", err)
	}
}

func setValues(z DNSZone, name, typ string) []string {
	for _, set := range z.RecordSets {
		if set.Name == name && set.Type == typ {
			return set.Values
		}
	}
	return nil
}

// A zone made with other name servers is repaired in place: the NS set, the
// SOA's first name server and nothing else of it, and an address for the
// name server inside the zone that has none. Every other record stays, and
// doing it again changes nothing.
func TestSetDNSNameserversRepairsOnlyThoseRecords(t *testing.T) {
	ctx := context.Background()
	s, f, a := dnsStore(t)
	z := enableFixture(t, s, a)
	z, err := s.setDNSRecords(ctx, a.ID, DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: "ns2", Type: "A", TTL: 300, Values: []string{"203.0.113.99"}}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	fz := f.zones["fixture.test."]
	for i, set := range fz.RRSets {
		switch set.Type {
		case "SOA":
			fz.RRSets[i].TTL = 1800
			fz.RRSets[i].Records = []pdnsRecord{{Content: "ns1.host.test. dns.host.test. 2026122002 7200 1800 1209600 600"}}
		case "NS":
			fz.RRSets[i].TTL = 900
		}
	}
	before := dnsRecordSets(fz, "fixture.test")
	in := DNSNameserversInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Nameservers: []string{"ns1.fixture.test", "ns2.fixture.test"}, Address: "203.0.113.10"}
	got, err := s.setDNSNameservers(ctx, a.ID, in, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if got.Serial != z.Serial+1 || !slices.Equal(setValues(got, "@", "NS"), in.Nameservers) || !slices.Equal(setValues(got, "ns1", "A"), []string{"203.0.113.10"}) ||
		!slices.Equal(setValues(got, "@", "SOA"), []string{"ns1.fixture.test. dns.host.test. 2026122002 7200 1800 1209600 600"}) {
		t.Fatalf("%+v", got)
	}
	rest := func(sets []DNSRecordSet) string {
		var out []string
		for _, set := range sets {
			switch {
			case set.Name == "ns1": // the one added
			case set.Type == "NS" || set.Type == "SOA":
				out = append(out, fmt.Sprint(set.Type, set.TTL))
			default: // ns2's own address stays, though it is not this server's
				out = append(out, fmt.Sprint(set))
			}
		}
		return strings.Join(out, "\n")
	}
	if rest(before) != rest(got.RecordSets) {
		t.Fatalf("other records changed:\n%s\nwere\n%s", rest(got.RecordSets), rest(before))
	}
	last := got.Recent[len(got.Recent)-1]
	if last.Action != "nameservers" || !slices.Equal(last.Values, in.Nameservers) || last.Actor != "test operator" {
		t.Fatalf("%+v", last)
	}
	if _, err = checkedDNSZone(got, a.ID); err != nil {
		t.Fatal("the client refused the broker's answer")
	}
	// The serial the caller saw is gone.
	if _, err = s.setDNSNameservers(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	patches := f.patches
	in.ExpectedSerial = got.Serial
	again, err := s.setDNSNameservers(ctx, a.ID, in, "test operator")
	if err != nil || again.Serial != got.Serial || f.patches != patches || len(again.Recent) != len(got.Recent) {
		t.Fatalf("a zone that names them already was changed: %+v %v, %d patches", again, err, f.patches)
	}
}

func TestSetDNSNameserversRefusals(t *testing.T) {
	ctx := context.Background()
	s, f, a := dnsStore(t)
	good := DNSNameserversInput{ExpectedRevision: a.Revision, ExpectedSerial: 1, Nameservers: []string{"ns1.fixture.test", "ns2.fixture.test"}, Address: "203.0.113.10"}
	if _, err := s.setDNSNameservers(ctx, a.ID, good, "test operator"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no zone: %v", err)
	}
	z := enableFixture(t, s, a)
	good.ExpectedSerial = z.Serial
	for name, change := range map[string]func(*DNSNameserversInput){
		"no serial": func(in *DNSNameserversInput) { in.ExpectedSerial = 0 }, "no revision": func(in *DNSNameserversInput) { in.ExpectedRevision = 0 },
		"one name server": func(in *DNSNameserversInput) { in.Nameservers = in.Nameservers[:1] }, "the same twice": func(in *DNSNameserversInput) { in.Nameservers = []string{"ns1.a.test", "ns1.a.test"} },
		"a loopback address": func(in *DNSNameserversInput) { in.Address = "127.0.0.1" }, "a name server with a final dot": func(in *DNSNameserversInput) { in.Nameservers = []string{"ns1.a.test.", "ns2.a.test"} },
	} {
		in := good
		change(&in)
		if _, err := s.setDNSNameservers(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// A CNAME at a name server's name: no address can stand beside it.
	fz := f.zones["fixture.test."]
	kept := slices.Clone(fz.RRSets)
	fz.RRSets = append(slices.Clone(kept), pdnsRRSet{Name: "ns1.fixture.test.", Type: "CNAME", TTL: 300, Records: []pdnsRecord{{Content: "x.example.net."}}})
	f.zones["fixture.test."] = fz
	if _, err := s.setDNSNameservers(ctx, a.ID, good, "test operator"); !errors.Is(err, ErrDNSNameTaken) {
		t.Fatalf("CNAME: %v", err)
	}
	// An SOA the broker did not write is not taken apart.
	fz.RRSets = slices.Clone(kept)
	for i := range fz.RRSets {
		if fz.RRSets[i].Type == "SOA" {
			fz.RRSets[i].Records = []pdnsRecord{{Content: "ns1.host.test. hostmaster"}}
		}
	}
	f.zones["fixture.test."] = fz
	if _, err := s.setDNSNameservers(ctx, a.ID, good, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SOA: %v", err)
	}
	// A zone with no room for the addresses stays whole.
	fz.RRSets = slices.Clone(kept)
	for i := len(fz.RRSets); i < maxDNSRecordSets; i++ {
		fz.RRSets = append(fz.RRSets, pdnsRRSet{Name: fmt.Sprintf("t%d.fixture.test.", i), Type: "A", TTL: 300, Records: []pdnsRecord{{Content: "192.0.2.1"}}})
	}
	f.zones["fixture.test."] = fz
	if _, err := s.setDNSNameservers(ctx, a.ID, good, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("full zone: %v", err)
	}
	fz.RRSets = kept
	f.zones["fixture.test."] = fz
	// The name of another account made after the zone stays its own.
	if _, err := s.create(ctx, CreateInput{Username: "nsacct", Domain: "ns1.fixture.test", Reason: "Synthetic"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.setDNSNameservers(ctx, a.ID, good, "test operator"); !errors.Is(err, ErrDNSZoneTaken) {
		t.Fatalf("another account's name: %v", err)
	}
	if f.patches != 0 {
		t.Fatalf("%d patches", f.patches)
	}
	// Outside the zone they need no address here; one PowerDNS does not
	// confirm is journaled as such.
	good.Nameservers = []string{"ns3.host.test", "ns4.host.test"}
	f.failPatch = ErrUnavailable
	if _, err := s.setDNSNameservers(ctx, a.ID, good, "test operator"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	events, err := s.dnsEvents(a.ID)
	if err != nil || len(events) != 3 || events[1].Action != "nameservers" || events[2].Action != "failed" || events[2].Name != "" {
		t.Fatalf("%+v %v", events, err)
	}
}

// A suspended website's zone still answers for its domain, so its name
// servers can be put right.
func TestSetDNSNameserversForASuspendedAccount(t *testing.T) {
	ctx := context.Background()
	s, _, a := dnsStore(t)
	z := enableFixture(t, s, a)
	a, err := s.setState(ctx, a.ID, StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "Pause"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.setDNSNameservers(ctx, a.ID, DNSNameserversInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Nameservers: []string{"ns3.host.test", "ns4.host.test"}, Address: "203.0.113.10"}, "test operator")
	if err != nil || !slices.Equal(setValues(got, "@", "NS"), []string{"ns3.host.test", "ns4.host.test"}) || len(setNames(got, "A")) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestDNSAnswersEscapeOnlyWhatJSONNeeds(t *testing.T) {
	var b strings.Builder
	if err := encodeDNS(&b, DNSRecordSet{Name: "@", Type: "TXT", TTL: 60, Values: []string{`<&>"\`}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `"<&>\"\\"`) {
		t.Fatal(b.String())
	}
}

func TestDNSJournalComesFirst(t *testing.T) {
	ctx := context.Background()
	s, f, a := dnsStore(t)
	z := enableFixture(t, s, a)
	f.failPatch = ErrUnavailable
	in := DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: "www", Type: "A", TTL: 300, Values: []string{"192.0.2.9"}}
	if _, err := s.setDNSRecords(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	f.failPatch = nil
	events, err := s.dnsEvents(a.ID)
	if err != nil || len(events) != 3 || events[1].Action != "set" || events[2].Action != "failed" || events[2].Name != "www" || events[2].Type != "A" {
		t.Fatalf("%+v %v", events, err)
	}
	// A journal that cannot be written stops the change before PowerDNS.
	err = s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(dnsBucket).Put([]byte(a.ID+"/short"), []byte("{}")) })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.setDNSRecords(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrUnavailable) || f.patches != 0 {
		t.Fatalf("%v, %d patches", err, f.patches)
	}
}

func TestDNSJournalIsBoundedPerAccount(t *testing.T) {
	ctx := context.Background()
	s, _, a := dnsStore(t)
	other, err := s.create(ctx, CreateInput{Username: "otheracct", Domain: "other.test", Reason: "Synthetic"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.appendDNSEvent(DNSEvent{AccountID: other.ID, Domain: other.Domain, Action: "enabled", Actor: "them"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxDNSEvents+20; i++ {
		if err = s.appendDNSEvent(DNSEvent{AccountID: a.ID, Domain: a.Domain, Action: "set", Name: "www", Type: "A", Actor: "me"}); err != nil {
			t.Fatal(err)
		}
	}
	theirs, err := s.dnsEvents(other.ID)
	if err != nil || len(theirs) != 1 || theirs[0].Actor != "them" {
		t.Fatalf("another account's rows went: %+v %v", theirs, err)
	}
	mine, err := s.dnsEvents(a.ID)
	if err != nil || len(mine) != recentDNSEvents || mine[len(mine)-1].Sequence != maxDNSEvents+20 {
		t.Fatalf("%d %v", len(mine), err)
	}
	kept := 0
	err = s.db.View(func(tx *bolt.Tx) error {
		c := tx.Bucket(dnsBucket).Cursor()
		for k, _ := c.Seek([]byte(a.ID + "/")); k != nil && strings.HasPrefix(string(k), a.ID+"/"); k, _ = c.Next() {
			kept++
		}
		return nil
	})
	if err != nil || kept != maxDNSEvents {
		t.Fatalf("%d rows kept", kept)
	}
}

func TestDNSNameAboveTheZoneTakesNothing(t *testing.T) {
	ctx := context.Background()
	s, _, _ := dnsStore(t) // fixture.test, an account above this one's domain
	sub, err := s.create(ctx, CreateInput{Username: "subacct", Domain: "a.fixture.test", Reason: "Synthetic"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	z, err := s.enableDNS(ctx, sub.ID, EnableDNSInput{ExpectedRevision: sub.Revision, Nameservers: testNameservers, Address: "203.0.113.10"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"@", "www", "*", "mail"} {
		in := DNSRecordsInput{ExpectedRevision: sub.Revision, ExpectedSerial: z.Serial, Name: name, Type: "A", TTL: 300, Values: []string{"192.0.2.7"}}
		if z, err = s.setDNSRecords(ctx, sub.ID, in, "test operator"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestDeleteRefusedWhileTheZoneIsHosted(t *testing.T) {
	s, f, a := dnsStore(t)
	ctx := context.Background()
	z := enableFixture(t, s, a)
	before := recordFor(t, s, a.ID)
	del := DeleteInput{ExpectedRevision: a.Revision, Reason: "Remove"}
	unchanged := func(name string) {
		t.Helper()
		if after := recordFor(t, s, a.ID); after.HistorySequence != before.HistorySequence || after.Pending != nil || after.Account.Revision != a.Revision {
			t.Fatalf("%s: %+v", name, after)
		}
	}
	if _, err := s.delete(ctx, a.ID, del, "test operator"); !errors.Is(err, ErrDNSZoneHosted) {
		t.Fatal(err)
	}
	unchanged("hosted")
	// PowerDNS that does not answer leaves the account too: its zone may
	// still be there.
	f.failZone = ErrUnavailable
	if _, err := s.delete(ctx, a.ID, del, "test operator"); !errors.Is(err, ErrDNSUnchecked) {
		t.Fatal(err)
	}
	unchanged("unchecked")
	f.failZone = nil
	if _, err := s.disableDNS(ctx, a.ID, DisableDNSInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.delete(ctx, a.ID, del, "test operator"); err != nil {
		t.Fatal(err)
	}
}

// A delete PowerDNS cannot answer for goes ahead when the account never
// had a zone change journaled (as a create's rollback), since zones are made
// journal first; with any row it is refused.
func TestDeleteWithPowerDNSDownNeedsAnEmptyDNSJournal(t *testing.T) {
	s, f, a := dnsStore(t)
	f.failZone = ErrUnavailable
	if _, err := s.delete(context.Background(), a.ID, DeleteInput{ExpectedRevision: a.Revision, Reason: "Undo create"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	s, f, a = dnsStore(t)
	z := enableFixture(t, s, a)
	if _, err := s.disableDNS(context.Background(), a.ID, DisableDNSInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial}, "test operator"); err != nil {
		t.Fatal(err)
	}
	f.failZone = ErrUnavailable
	if _, err := s.delete(context.Background(), a.ID, DeleteInput{ExpectedRevision: a.Revision, Reason: "Remove"}, "test operator"); !errors.Is(err, ErrDNSUnchecked) {
		t.Fatal(err)
	}
	if _, err := s.delete(nil, a.ID, DeleteInput{ExpectedRevision: a.Revision, Reason: "Remove"}, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

// Both refusals reach the panel as their own answers: 409 dns_zone_hosted
// and 503 dns_unchecked on the socket, ErrDNSZoneHosted (a conflict) and
// ErrDNSUnchecked (unavailable) from the client.
func TestDeleteRefusalsKeepTheirCodesThroughTheClient(t *testing.T) {
	s, f, a := dnsStore(t)
	enableFixture(t, s, a)
	h := handler(s)
	var answers []string
	c := &client{configured: true, slow: &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		answers = append(answers, fmt.Sprintf("%d %s", w.Code, strings.TrimSpace(w.Body.String())))
		return w.Result(), nil
	})}}
	remove := func() error {
		_, err := c.Delete(context.Background(), a.ID, DeleteInput{ExpectedRevision: a.Revision, Reason: "Remove"}, "test operator")
		return err
	}
	if err := remove(); !errors.Is(err, ErrDNSZoneHosted) || !errors.Is(err, ErrConflict) || answers[0] != `409 {"error":"dns_zone_hosted"}` {
		t.Fatalf("%v %q", err, answers)
	}
	f.failZone = ErrUnavailable
	if err := remove(); !errors.Is(err, ErrDNSUnchecked) || !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrConflict) || answers[1] != `503 {"error":"dns_unchecked"}` {
		t.Fatalf("%v %q", err, answers)
	}
}

func TestDeleteGoesAheadWithoutDNSHosting(t *testing.T) {
	for name, off := range map[string]func(*store, *fakeDNS){
		"no PowerDNS": func(s *store, _ *fakeDNS) { s.dns = nil },
		"no API key":  func(_ *store, f *fakeDNS) { f.off = true },
	} {
		s, f, a := dnsStore(t)
		off(s, f)
		if _, err := s.delete(context.Background(), a.ID, DeleteInput{ExpectedRevision: a.Revision, Reason: "Remove"}, "test operator"); err != nil {
			t.Fatal(name, err)
		}
	}
}

// A zone change waits for dnsMu before it reads the account, as delete
// does, so it sees the account as it is once its turn comes: a delete (or
// any change) that ran meanwhile is not missed.
func TestZoneChangesReadTheAccountAfterTheirTurn(t *testing.T) {
	s, f, a := dnsStore(t)
	ctx := context.Background()
	s.dnsMu.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := s.enableDNS(ctx, a.ID, EnableDNSInput{ExpectedRevision: a.Revision, Nameservers: testNameservers, Address: "203.0.113.10"}, "test operator")
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if _, err := s.setState(ctx, a.ID, StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "Pause"}, "test operator"); err != nil {
		s.dnsMu.Unlock()
		t.Fatal(err)
	}
	s.dnsMu.Unlock()
	if err := <-done; !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if len(f.zones) != 0 {
		t.Fatalf("%v", f.zones)
	}
}
