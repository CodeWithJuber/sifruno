package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"sifruno/internal/hostaccounts"
)

// dnsBroker adds the broker's DNS operations to the sites fake: one zone,
// err the answer of the next operation when set, calls each one asked.
type dnsBroker struct {
	*sitesBroker
	mu    sync.Mutex
	err   error
	zone  hostaccounts.DNSZone
	calls []string
}

func (b *dnsBroker) answer(call string) (hostaccounts.DNSZone, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, call)
	if b.err != nil {
		return hostaccounts.DNSZone{}, b.err
	}
	return b.zone, nil
}

func (b *dnsBroker) DNSZone(_ context.Context, id string) (hostaccounts.DNSZone, error) {
	return b.answer("read " + id)
}

func (b *dnsBroker) EnableDNS(_ context.Context, id string, in hostaccounts.EnableDNSInput, actor string) (hostaccounts.DNSZone, error) {
	return b.answer(fmt.Sprintf("enable %s rev=%d ns=%s addr=%s actor=%s", id, in.ExpectedRevision, strings.Join(in.Nameservers, ","), in.Address, actor))
}

func (b *dnsBroker) SetDNSRecords(_ context.Context, id string, in hostaccounts.DNSRecordsInput, actor string) (hostaccounts.DNSZone, error) {
	return b.answer(fmt.Sprintf("set %s rev=%d serial=%d %s %s ttl=%d %s actor=%s", id, in.ExpectedRevision, in.ExpectedSerial, in.Name, in.Type, in.TTL, strings.Join(in.Values, "|"), actor))
}

func (b *dnsBroker) DisableDNS(_ context.Context, id string, in hostaccounts.DisableDNSInput, actor string) (hostaccounts.DNSZone, error) {
	return b.answer(fmt.Sprintf("disable %s rev=%d serial=%d actor=%s", id, in.ExpectedRevision, in.ExpectedSerial, actor))
}

func dnsFixture(t *testing.T, address string) (siteFixture, *dnsBroker, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	b := &dnsBroker{sitesBroker: broker, zone: hostaccounts.DNSZone{Available: true, Domain: "example.com", RecordSets: []hostaccounts.DNSRecordSet{}, Recent: []hostaccounts.DNSEvent{}}}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, ServerAddress: address, DNSNameservers: []string{"ns1.host.test", "ns2.host.test"}, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, b, site
}

func TestWebsiteDNSReadsTheZoneAndWhatANewOneUses(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, _ := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, cookie, "")
	var got WebsiteDNS
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if got.AccountID != site.AccountID || got.Revision != site.Revision || !got.Available || got.Hosted || !got.Ready || got.NotReady != "" ||
		got.Address != "203.0.113.10" || strings.Join(got.Nameservers, ",") != "ns1.host.test,ns2.host.test" || got.RecordSets == nil || got.Recent == nil {
		t.Fatalf("%+v", got)
	}
	if len(b.calls) != 1 || b.calls[0] != "read "+site.AccountID {
		t.Fatalf("%q", b.calls)
	}
}

// The name servers and address come from the panel's flags, never from the
// request: a body that names them is refused before the broker is asked.
func TestWebsiteDNSEnableUsesThePanelsNameServersAndAddress(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	path := sitePath(site, "dns/enable")
	if w := websiteRequest(f.handler, "POST", path, fmt.Sprintf(`{"expected_revision":%d,"address":"198.51.100.7"}`, site.Revision), cookie, csrf); w.Code != 422 {
		t.Fatalf("extra field: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", path, fmt.Sprintf(`{"expected_revision":%d}`, site.Revision+1), cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), websiteStale) {
		t.Fatalf("stale: %d %s", w.Code, w.Body.String())
	}
	if len(b.calls) != 0 {
		t.Fatalf("refused requests reached the broker: %q", b.calls)
	}
	b.zone.Hosted, b.zone.Serial = true, 2026122001
	w := websiteRequest(f.handler, "POST", path, fmt.Sprintf(`{"expected_revision":%d}`, site.Revision), cookie, csrf)
	var got WebsiteDNS
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Hosted || got.Serial != 2026122001 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if want := fmt.Sprintf("enable %s rev=%d ns=ns1.host.test,ns2.host.test addr=203.0.113.10 actor=local-operator", site.AccountID, site.Revision); len(b.calls) != 1 || b.calls[0] != want {
		t.Fatalf("%q, want %q", b.calls, want)
	}
}

// A panel left on the installer's loopback default says what to set, and
// asks the broker nothing.
func TestWebsiteDNSEnableNeedsAPublicAddress(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "10.0.0.5", "100.64.1.1", "", "2001:db8::1"} {
		f, b, site := dnsFixture(t, address)
		cookie, csrf := websiteSignIn(t, f)
		w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, cookie, "")
		var got WebsiteDNS
		if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Ready || got.NotReady != dnsNoAddress {
			t.Fatalf("%q: %s", address, w.Body.String())
		}
		if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/enable"), fmt.Sprintf(`{"expected_revision":%d}`, site.Revision), cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), "--dns-ip") {
			t.Fatalf("%q: %d %s", address, w.Code, w.Body.String())
		}
		if len(b.calls) != 1 {
			t.Fatalf("%q: %q", address, b.calls)
		}
	}
}

func TestWebsiteDNSRecordsAndDisableNameTheSerial(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	set := fmt.Sprintf(`{"expected_revision":%d,"expected_serial":2026122001,"name":"_dmarc","type":"TXT","ttl":300,"values":["v=DMARC1; p=none"]}`, site.Revision)
	if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/records"), set, cookie, csrf); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	for name, body := range map[string]string{
		"values not a list": fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1,"name":"a","type":"A","ttl":300,"values":"192.0.2.1"}`, site.Revision),
		"another field":     fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1,"name":"a","type":"A","zone":"other.test"}`, site.Revision),
		"no serial":         fmt.Sprintf(`{"expected_revision":%d,"name":"a","type":"A"}`, site.Revision),
		"ttl as text":       fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1,"name":"a","type":"A","ttl":"300"}`, site.Revision),
	} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/records"), body, cookie, csrf); w.Code != 422 {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/disable"), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":2026122002}`, site.Revision), cookie, csrf); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	want := []string{
		fmt.Sprintf("set %s rev=%d serial=2026122001 _dmarc TXT ttl=300 v=DMARC1; p=none actor=local-operator", site.AccountID, site.Revision),
		fmt.Sprintf("disable %s rev=%d serial=2026122002 actor=local-operator", site.AccountID, site.Revision),
	}
	if strings.Join(b.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("%q", b.calls)
	}
}

func TestWebsiteDNSSaysWhatWentWrong(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	set := fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1,"name":"www","type":"CNAME","ttl":300,"values":["shop.example.net"]}`, site.Revision)
	enable := fmt.Sprintf(`{"expected_revision":%d}`, site.Revision)
	for name, tc := range map[string]struct {
		err        error
		path, body string
		status     int
		words      string
	}{
		"no DNS hosting":  {hostaccounts.ErrDNSOff, "dns/enable", enable, 409, dnsOff},
		"zone taken":      {hostaccounts.ErrDNSZoneTaken, "dns/enable", enable, 409, dnsZoneTaken},
		"name of another": {hostaccounts.ErrDNSZoneTaken, "dns/records", set, 409, dnsNameTaken},
		"CNAME not alone": {hostaccounts.ErrDNSNameTaken, "dns/records", set, 409, dnsCNAMEAlone},
		"serial moved on": {hostaccounts.ErrConflict, "dns/records", set, 409, dnsStale},
		"zone gone":       {hostaccounts.ErrNotFound, "dns/records", set, 409, dnsGone},
		"record refused":  {hostaccounts.ErrInvalid, "dns/records", set, 422, dnsBadRecord},
		"PowerDNS silent": {hostaccounts.ErrUnavailable, "dns/records", set, 503, dnsNoAnswer},
	} {
		b.mu.Lock()
		b.err = tc.err
		b.mu.Unlock()
		w := websiteRequest(f.handler, "POST", sitePath(site, tc.path), tc.body, cookie, csrf)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.words) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
}

func TestWebsiteDNSWithoutTheOperation(t *testing.T) {
	f, runner, broker, _, site := actionsFixture(t)
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, _ := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, cookie, ""); w.Code != 503 || !strings.Contains(w.Body.String(), dnsNotSetUp) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
