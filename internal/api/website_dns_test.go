package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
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
	panel := ""
	if in.PanelHosts != nil {
		panel = " panel=" + strings.Join(in.PanelHosts, ",")
	}
	return b.answer(fmt.Sprintf("enable %s rev=%d ns=%s addr=%s%s actor=%s", id, in.ExpectedRevision, strings.Join(in.Nameservers, ","), in.Address, panel, actor))
}

func (b *dnsBroker) SetDNSRecords(_ context.Context, id string, in hostaccounts.DNSRecordsInput, actor string) (hostaccounts.DNSZone, error) {
	return b.answer(fmt.Sprintf("set %s rev=%d serial=%d %s %s ttl=%d %s actor=%s", id, in.ExpectedRevision, in.ExpectedSerial, in.Name, in.Type, in.TTL, strings.Join(in.Values, "|"), actor))
}

func (b *dnsBroker) SetDNSNameservers(_ context.Context, id string, in hostaccounts.DNSNameserversInput, actor string) (hostaccounts.DNSZone, error) {
	return b.answer(fmt.Sprintf("nameservers %s rev=%d serial=%d ns=%s addr=%s actor=%s", id, in.ExpectedRevision, in.ExpectedSerial, strings.Join(in.Nameservers, ","), in.Address, actor))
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

// The panel's own names inside the domain go to the broker, so the panel
// stays reachable once the zone answers; its other names and its IP address
// do not.
func TestWebsiteDNSEnableSendsThePanelsNamesInTheZone(t *testing.T) {
	f, runner, broker, _, site := actionsFixture(t)
	b := &dnsBroker{sitesBroker: broker, zone: hostaccounts.DNSZone{Available: true, Domain: "example.com", RecordSets: []hostaccounts.DNSRecordSet{}, Recent: []hostaccounts.DNSEvent{}}}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, ServerAddress: "203.0.113.10", DNSNameservers: []string{"ns1.example.com", "ns2.example.com"},
		PanelHosts: []string{"203.0.113.10", "panel.example.com", "panel.host.test", "evilexample.com"}, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, csrf := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/enable"), fmt.Sprintf(`{"expected_revision":%d}`, site.Revision), cookie, csrf); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if want := fmt.Sprintf("enable %s rev=%d ns=ns1.example.com,ns2.example.com addr=203.0.113.10 panel=panel.example.com actor=local-operator", site.AccountID, site.Revision); len(b.calls) != 1 || b.calls[0] != want {
		t.Fatalf("%q, want %q", b.calls, want)
	}
}

// A panel left on the installer's loopback default says what to set, and
// asks the broker nothing.
func TestWebsiteDNSEnableNeedsAPublicAddress(t *testing.T) {
	// The same rule as the broker's (hostaccounts.ValidDNSZoneAddress), so
	// the button is never on for an address the broker refuses.
	for _, address := range []string{"127.0.0.1", "10.0.0.5", "100.64.1.1", "", "2001:db8::1", "240.0.0.1", "198.18.0.1", "192.0.0.9", "0.1.2.3", "::ffff:8.8.8.8", "203.0.113.010"} {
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

// Repairing the zone's name servers takes them and the address from the
// panel's flags, as turning hosting on does, and names the serial; a panel
// without them asks the broker nothing.
func TestWebsiteDNSNameserversComeFromThePanel(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	path := sitePath(site, "dns/nameservers")
	for name, body := range map[string]string{
		"names in the request": fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7,"nameservers":["ns1.evil.test","ns2.evil.test"]}`, site.Revision),
		"no serial":            fmt.Sprintf(`{"expected_revision":%d}`, site.Revision),
		"an oversized serial":  fmt.Sprintf(`{"expected_revision":%d,"expected_serial":4294967296}`, site.Revision),
	} {
		if w := websiteRequest(f.handler, "POST", path, body, cookie, csrf); w.Code != 422 {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	body := fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision)
	if w := websiteRequest(f.handler, "POST", path, body, cookie, csrf); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if want := fmt.Sprintf("nameservers %s rev=%d serial=7 ns=ns1.host.test,ns2.host.test addr=203.0.113.10 actor=local-operator", site.AccountID, site.Revision); len(b.calls) != 1 || b.calls[0] != want {
		t.Fatalf("%q, want %q", b.calls, want)
	}
	f, b, site = dnsFixture(t, "127.0.0.1")
	cookie, csrf = websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/nameservers"), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision), cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), "--dns-ip") || len(b.calls) != 0 {
		t.Fatalf("%d %s %q", w.Code, w.Body.String(), b.calls)
	}
}

func TestWebsiteDNSSaysWhatWentWrong(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	set := fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1,"name":"www","type":"CNAME","ttl":300,"values":["shop.example.net"]}`, site.Revision)
	enable := fmt.Sprintf(`{"expected_revision":%d}`, site.Revision)
	serial := fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1}`, site.Revision)
	for name, tc := range map[string]struct {
		err        error
		path, body string
		status     int
		words      string
	}{
		"no DNS hosting":                {hostaccounts.ErrDNSOff, "dns/enable", enable, 409, dnsOff},
		"zone taken":                    {hostaccounts.ErrDNSZoneTaken, "dns/enable", enable, 409, dnsZoneTaken},
		"name of another":               {hostaccounts.ErrDNSZoneTaken, "dns/records", set, 409, dnsNameTaken},
		"CNAME not alone":               {hostaccounts.ErrDNSNameTaken, "dns/records", set, 409, dnsCNAMEAlone},
		"serial moved on":               {hostaccounts.ErrConflict, "dns/records", set, 409, dnsStale},
		"zone gone":                     {hostaccounts.ErrNotFound, "dns/records", set, 409, dnsGone},
		"record refused":                {hostaccounts.ErrInvalid, "dns/records", set, 422, dnsBadRecord},
		"set too large":                 {hostaccounts.ErrDNSSetTooLarge, "dns/records", set, 422, dnsSetTooLarge},
		"start refused":                 {hostaccounts.ErrInvalid, "dns/enable", enable, 422, dnsBadStart},
		"name server's name of another": {hostaccounts.ErrDNSZoneTaken, "dns/nameservers", serial, 409, dnsNSTaken},
		"CNAME at a name server":        {hostaccounts.ErrDNSNameTaken, "dns/nameservers", serial, 409, dnsNSCNAME},
		"name servers refused":          {hostaccounts.ErrInvalid, "dns/nameservers", serial, 422, dnsNSRefused},
		"record not confirmed":          {hostaccounts.ErrUnavailable, "dns/records", set, 503, dnsNotConfirmed},
		"zone not confirmed":            {hostaccounts.ErrUnavailable, "dns/enable", enable, 503, dnsNotConfirmed},
		"name servers not confirmed":    {hostaccounts.ErrUnavailable, "dns/nameservers", serial, 503, dnsNotConfirmed},
		"end not confirmed":             {hostaccounts.ErrUnavailable, "dns/disable", serial, 503, dnsNotConfirmed},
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

// A change that was not confirmed may have been made: the answer never says
// that nothing changed, and sends the person to look first. A read that
// fails says only that nothing is shown.
func TestWebsiteDNSNeverSaysAnUnconfirmedChangeChangedNothing(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	b.err = hostaccounts.ErrUnavailable
	for path, body := range map[string]string{
		"dns/enable":      fmt.Sprintf(`{"expected_revision":%d}`, site.Revision),
		"dns/records":     fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1,"name":"a","type":"A"}`, site.Revision),
		"dns/nameservers": fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1}`, site.Revision),
		"dns/disable":     fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1}`, site.Revision),
	} {
		w := websiteRequest(f.handler, "POST", sitePath(site, path), body, cookie, csrf)
		if detail := problemDetail(t, w); w.Code != 503 || strings.Contains(detail, "nothing") || !strings.Contains(detail, "cannot tell whether") || !strings.Contains(detail, "Reload the page to see the zone") {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	if w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, cookie, ""); w.Code != 503 || problemDetail(t, w) != dnsNoAnswer || strings.Contains(dnsNoAnswer, "changed") {
		t.Fatalf("read: %d %s", w.Code, w.Body.String())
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

// A change without the zone's serial, or with a number too large for it,
// is refused before the broker is asked, in words that say what happened;
// the refusal does not repeat the request.
func TestWebsiteDNSRefusesAMissingOrOversizedSerial(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	for path, body := range map[string]string{
		"dns/records": fmt.Sprintf(`{"expected_revision":%d,"name":"a","type":"A","ttl":300,"values":["192.0.2.1"]}`, site.Revision),
		"dns/disable": fmt.Sprintf(`{"expected_revision":%d}`, site.Revision),
	} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, path), body, cookie, csrf); w.Code != 422 || !strings.Contains(w.Body.String(), dnsNoSerial) {
			t.Fatalf("%s without a serial: %d %s", path, w.Code, w.Body.String())
		}
	}
	for _, field := range []string{`"expected_serial":4294967296,"ttl":300`, `"expected_serial":1,"ttl":99999999999`} {
		body := fmt.Sprintf(`{"expected_revision":%d,%s,"name":"_x","type":"TXT","values":["private words"]}`, site.Revision, field)
		w := websiteRequest(f.handler, "POST", sitePath(site, "dns/records"), body, cookie, csrf)
		if w.Code != 422 || strings.Contains(w.Body.String(), "private words") {
			t.Fatalf("%s: %d %s", field, w.Code, w.Body.String())
		}
	}
	disable := fmt.Sprintf(`{"expected_revision":%d,"expected_serial":4294967296}`, site.Revision)
	if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/disable"), disable, cookie, csrf); w.Code != 422 || !strings.Contains(w.Body.String(), "32 bits") {
		t.Fatalf("disable with an oversized serial: %d %s", w.Code, w.Body.String())
	}
	if len(b.calls) != 0 {
		t.Fatalf("refused requests reached the broker: %q", b.calls)
	}
}

// A panel without its own name servers answers an empty list, never null,
// and why DNS hosting cannot be turned on; a hosted zone still shows its own.
func TestWebsiteDNSWithoutNameServersOfItsOwn(t *testing.T) {
	f, runner, broker, _, site := actionsFixture(t)
	b := &dnsBroker{sitesBroker: broker, zone: hostaccounts.DNSZone{Available: true, Domain: "example.com", Hosted: true, Serial: 5, Recent: []hostaccounts.DNSEvent{},
		RecordSets: []hostaccounts.DNSRecordSet{{Name: "@", Type: "NS", TTL: 3600, Values: []string{"ns1.old.test", "ns2.old.test"}}}}}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, ServerAddress: "203.0.113.10", AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, cookie, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"nameservers":[]`) || !strings.Contains(w.Body.String(), `"ready":false`) || !strings.Contains(w.Body.String(), "--dns-ns1") || !strings.Contains(w.Body.String(), "ns1.old.test") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/enable"), fmt.Sprintf(`{"expected_revision":%d}`, site.Revision), cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), dnsNoNameserver) || len(b.calls) != 1 {
		t.Fatalf("%d %s %q", w.Code, w.Body.String(), b.calls)
	}
}

// Name servers the broker would refuse keep the button off, with the reason.
func TestWebsiteDNSNameServersAsTheBrokerTakesThem(t *testing.T) {
	for _, ns := range [][]string{{"NS1.host.test", "ns2.host.test"}, {"ns1", "ns2.host.test"}, {"ns1.host.test.", "ns2.host.test"}, {"ns1.host.test", "ns1.host.test"}, {"ns1.host.test"}} {
		f, runner, broker, _, site := actionsFixture(t)
		b := &dnsBroker{sitesBroker: broker, zone: hostaccounts.DNSZone{Available: true, Domain: "example.com", RecordSets: []hostaccounts.DNSRecordSet{}, Recent: []hostaccounts.DNSEvent{}}}
		f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, ServerAddress: "203.0.113.10", DNSNameservers: ns, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
		cookie, _ := websiteSignIn(t, f)
		var got WebsiteDNS
		w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, cookie, "")
		if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Ready || got.NotReady != dnsNoNameserver {
			t.Fatalf("%q: %s", ns, w.Body.String())
		}
	}
}

// The broker changes records only while the account is active, so a
// suspended website's change is refused with that reason, not as a stale
// zone. Turning hosting off still works.
func TestWebsiteDNSRecordsWaitForALiveWebsite(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	b.sitesBroker.mu.Lock()
	for i := range b.sitesBroker.accounts {
		if b.sitesBroker.accounts[i].ID == site.AccountID {
			b.sitesBroker.accounts[i].State = "suspended"
		}
	}
	b.sitesBroker.mu.Unlock()
	set := fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1,"name":"a","type":"A","ttl":300,"values":["192.0.2.1"]}`, site.Revision)
	if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/records"), set, cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), dnsRecordsNotLive) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/disable"), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1}`, site.Revision), cookie, csrf); w.Code != 200 {
		t.Fatalf("disable: %d %s", w.Code, w.Body.String())
	}
}

// An API token reaches neither the zone nor its changes: a token needs no
// Origin or CSRF, and a billing system never changes a zone.
func TestWebsiteDNSRefusesAnAPIToken(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "WHMCS", "expires_in_days": 30}, cookie, csrf)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil {
		t.Fatalf("token %d %s", w.Code, w.Body.String())
	}
	revision := map[string]any{"expected_revision": site.Revision, "expected_serial": 1}
	for _, call := range []struct{ method, path string }{{"GET", "dns"}, {"POST", "dns/enable"}, {"POST", "dns/records"}, {"POST", "dns/nameservers"}, {"POST", "dns/disable"}} {
		var body any
		if call.method == "POST" {
			body = revision
		}
		if w := clientRequest(f.handler, false, call.method, sitePath(site, call.path), created.Token, body); w.Code != 403 || problemError(t, w) != "token_not_allowed" {
			t.Fatalf("%s %s by an API token: %d %s", call.method, call.path, w.Code, w.Body.String())
		}
	}
	if len(b.calls) != 0 {
		t.Fatalf("a token's request reached the broker: %q", b.calls)
	}
	// The same token still reaches what it is for.
	if w := clientRequest(f.handler, false, "GET", "/api/v1/websites/sites/"+site.AccountID, created.Token, nil); w.Code != 200 {
		t.Fatalf("website read by the token: %d %s", w.Code, w.Body.String())
	}
}
