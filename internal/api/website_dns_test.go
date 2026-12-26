package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
)

// dnsBroker adds the broker's DNS operations to the sites fake: one zone,
// err the answer of the next operation when set (of a change only, with
// changesOnly), calls each one asked.
type dnsBroker struct {
	*sitesBroker
	mu    sync.Mutex
	err   error
	zone  hostaccounts.DNSZone
	calls []string

	changesOnly bool
}

func (b *dnsBroker) answer(call string) (hostaccounts.DNSZone, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, call)
	if b.err != nil && !(b.changesOnly && strings.HasPrefix(call, "read ")) {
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
	customer := ""
	if in.Customer || in.PanelHosts != nil || in.Nameservers != nil || in.Address != "" {
		customer = fmt.Sprintf(" customer=%t panel=%s ns=%s addr=%s", in.Customer, strings.Join(in.PanelHosts, ","), strings.Join(in.Nameservers, ","), in.Address)
	}
	return b.answer(fmt.Sprintf("set %s rev=%d serial=%d %s %s ttl=%d %s%s actor=%s", id, in.ExpectedRevision, in.ExpectedSerial, in.Name, in.Type, in.TTL, strings.Join(in.Values, "|"), customer, actor))
}

func (b *dnsBroker) SetDNSNameservers(_ context.Context, id string, in hostaccounts.DNSNameserversInput, actor string) (hostaccounts.DNSZone, error) {
	return b.answer(fmt.Sprintf("nameservers %s rev=%d serial=%d ns=%s addr=%s actor=%s", id, in.ExpectedRevision, in.ExpectedSerial, strings.Join(in.Nameservers, ","), in.Address, actor))
}

func (b *dnsBroker) SignDNS(_ context.Context, id string, in hostaccounts.SignDNSInput, actor string) (hostaccounts.DNSZone, error) {
	return b.answer(fmt.Sprintf("sign %s rev=%d serial=%d actor=%s", id, in.ExpectedRevision, in.ExpectedSerial, actor))
}

func (b *dnsBroker) UnsignDNS(_ context.Context, id string, in hostaccounts.UnsignDNSInput, actor string) (hostaccounts.DNSZone, error) {
	return b.answer(fmt.Sprintf("unsign %s rev=%d serial=%d actor=%s", id, in.ExpectedRevision, in.ExpectedSerial, actor))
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

// An admin signs a live website's zone, with the serial the page showed.
func TestWebsiteDNSSign(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	b.zone.Hosted, b.zone.Serial, b.zone.Signed, b.zone.Keys = true, 8, true, []hostaccounts.DNSKey{labKey}
	send := func(body string) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", sitePath(site, "dns/sign"), body, cookie, csrf)
	}
	for body, status := range map[string]int{
		fmt.Sprintf(`{"expected_revision":%d}`, site.Revision):                                                    422,
		fmt.Sprintf(`{"expected_revision":%d,"expected_serial":4294967296}`, site.Revision):                       422,
		fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7,"algorithm":"rsasha1"}`, site.Revision):          422,
		fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7,"confirm_domain":"example.com"}`, site.Revision): 422,
		fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision+1):                              409,
	} {
		if w := send(body); w.Code != status {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	if len(b.calls) != 0 {
		t.Fatalf("a refused request reached the broker: %q", b.calls)
	}
	body := fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision)
	var got WebsiteDNS
	if w := send(body); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Signed || got.Serial != 8 || len(got.Keys) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if want := fmt.Sprintf("sign %s rev=%d serial=7 actor=local-operator", site.AccountID, site.Revision); len(b.calls) != 1 || b.calls[0] != want {
		t.Fatalf("%q, want %q", b.calls, want)
	}
	b.err = hostaccounts.ErrConflict
	if w := send(body); w.Code != 409 || problemDetail(t, w) != dnsStale {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	b.err = hostaccounts.ErrUnavailable
	if w := send(body); w.Code != 503 || problemDetail(t, w) != dnsNotConfirmed {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	b.err = nil
	b.sitesBroker.mu.Lock()
	b.sitesBroker.accounts[0].State = "suspended"
	b.sitesBroker.mu.Unlock()
	if w := send(body); w.Code != 409 || problemDetail(t, w) != dnsSignNotLive {
		t.Fatalf("suspended: %d %s", w.Code, w.Body.String())
	}
}

// A signed zone's DS record and DNSKEY are read by an admin and a customer
// alike; a zone that is not signed has neither.
func TestWebsiteDNSShowsTheDSRecordOfASignedZone(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	b.zone.Hosted, b.zone.Serial = true, 7
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, _ := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	for _, who := range []*http.Cookie{adminCookie, cookie} {
		b.zone.Signed, b.zone.Keys = false, nil
		w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, who, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"signed":false,"keys":[]`) {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		b.zone.Signed, b.zone.Keys = true, []hostaccounts.DNSKey{labKey, {KeyTag: 1, Algorithm: 250, Flags: 257, PublicKey: "AAAA", Digest: strings.Repeat("0", 64)}}
		var got WebsiteDNS
		if w = websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, who, ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Signed || len(got.Keys) != 2 {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		if want := (WebsiteDNSKey{KeyTag: 46288, Algorithm: 13, AlgorithmName: "ECDSAP256SHA256", DigestType: 2, Digest: labKey.Digest, Flags: 257, PublicKey: labKey.PublicKey}); got.Keys[0] != want {
			t.Fatalf("%+v", got.Keys[0])
		}
		if got.Keys[1].AlgorithmName != "algorithm 250" {
			t.Fatalf("%+v", got.Keys[1])
		}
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
		"read " + site.AccountID,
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
		"record kept by the host":       {fmt.Errorf("broker: %w", hostaccounts.ErrDNSNameKept), "dns/records", set, 409, dnsNameKept},
		"end not confirmed":             {hostaccounts.ErrUnavailable, "dns/disable", serial, 503, dnsNotConfirmed},
	} {
		b.mu.Lock()
		b.err, b.changesOnly = tc.err, true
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
	b.err, b.changesOnly = hostaccounts.ErrUnavailable, true
	for path, body := range map[string]string{
		"dns/enable":      fmt.Sprintf(`{"expected_revision":%d}`, site.Revision),
		"dns/records":     fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1,"name":"a","type":"A"}`, site.Revision),
		"dns/nameservers": fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1}`, site.Revision),
		"dns/unsign":      fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1}`, site.Revision),
		"dns/disable":     fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1}`, site.Revision),
	} {
		w := websiteRequest(f.handler, "POST", sitePath(site, path), body, cookie, csrf)
		if detail := problemDetail(t, w); w.Code != 503 || strings.Contains(detail, "nothing") || !strings.Contains(detail, "cannot tell whether") || !strings.Contains(detail, "Reload the page to see the zone") {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	b.changesOnly = false
	if w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, cookie, ""); w.Code != 503 || problemDetail(t, w) != dnsNoAnswer || strings.Contains(dnsNoAnswer, "changed") {
		t.Fatalf("read: %d %s", w.Code, w.Body.String())
	}
}

// What a customer reads of a zone: the rows the host keeps, by the broker's
// own rule, and neither the panel's settings nor who else changed it.
func TestCustomerDNSMarksWhatTheHostKeeps(t *testing.T) {
	set := func(name, typ, value string) WebsiteDNSRecordSet {
		return WebsiteDNSRecordSet{DNSRecordSet: hostaccounts.DNSRecordSet{Name: name, Type: typ, TTL: 3600, Values: []string{value}}}
	}
	recent := []hostaccounts.DNSEvent{{Sequence: 1, Actor: "local-operator"}, {Sequence: 2, Actor: "customer:alice"}, {Sequence: 3, Actor: "customer:bob"}, {Sequence: 4, Actor: "admin:root as customer:alice"}}
	body := WebsiteDNS{Domain: "example.com", Hosted: true, Recent: recent, Nameservers: []string{"ns1.host.test", "ns2.host.test"}, Address: "203.0.113.10", Ready: true, RecordSets: []WebsiteDNSRecordSet{
		set("@", "A", "203.0.113.10"), set("@", "MX", "10 mail.example.net"), set("@", "NS", "ns1.example.com"), set("@", "SOA", "ns1.example.com. hostmaster.example.com. 1 2 3 4 5"),
		set("www", "A", "203.0.113.10"), set("shop", "A", "203.0.113.10"), set("ns1", "A", "203.0.113.10"), set("panel", "A", "203.0.113.10"), set("blog", "A", "192.0.2.1"), set("*", "A", "203.0.113.10"),
	}}
	account := hostaccounts.Account{Domain: "example.com", SiteDomains: &hostaccounts.SiteDomainsSummary{Aliases: []string{"shop.example.com", "late.example.com"}}}
	got := customerDNS(body, account, []string{"panel.example.com"}, "alice")
	kept := []string{}
	for _, s := range got.RecordSets {
		kept = append(kept, s.Name+" "+s.Type+"="+s.Kept)
	}
	if want := "@ A=website,@ MX=,@ NS=server,@ SOA=server,www A=website,shop A=website,ns1 A=server,panel A=server,blog A=,* A=answer"; strings.Join(kept, ",") != want {
		t.Errorf("kept %q, want %q", strings.Join(kept, ","), want)
	}
	actors := []string{}
	for _, e := range got.Recent {
		actors = append(actors, e.Actor)
	}
	if strings.Join(actors, ",") != "host,you,customer,host" || recent[0].Actor != "local-operator" {
		t.Errorf("actors %q", actors)
	}
	if len(got.Nameservers) != 0 || got.Nameservers == nil || got.Address != "" || got.Ready || got.NotReady != "" {
		t.Errorf("the panel's settings were told: %+v", got)
	}
}

// One change at a time, and dnsChangeCount within dnsChangeWindow; the
// website's oldest one leaving the window lets the next in.
func TestDNSChangeLimiter(t *testing.T) {
	l := &dnsChangeLimiter{running: map[string]bool{}, began: map[string][]time.Time{}}
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	for i := 0; i < dnsChangeCount; i++ {
		if _, why, ok := l.start("a", now.Add(time.Duration(i)*time.Second)); !ok {
			t.Fatalf("change %d: %s", i, why)
		}
		if _, why, ok := l.start("a", now); ok || why != dnsChangeStillOn {
			t.Fatalf("a second change at once: %t %q", ok, why)
		}
		l.done("a")
	}
	at := now.Add(time.Minute)
	if wait, why, ok := l.start("a", at); ok || why != dnsTooManyChanges || wait != dnsChangeWindow-time.Minute {
		t.Fatalf("%v %q %t", wait, why, ok)
	}
	if _, _, ok := l.start("b", at); !ok {
		t.Fatal("another website was held back")
	}
	if _, _, ok := l.start("a", now.Add(dnsChangeWindow)); !ok {
		t.Fatal("the window never passes")
	}
	l.done("a")
	if _, _, ok := l.start("c", now.Add(3*dnsChangeWindow)); !ok || len(l.began) != 1 {
		t.Fatalf("websites long done are still remembered: %d", len(l.began))
	}
}

// An admin's own changes carry no customer flag and are not limited.
func TestAdminDNSChangesAreNotACustomers(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	for i := 0; i <= dnsChangeCount; i++ {
		body := fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1,"name":"www","type":"A","ttl":300,"values":["192.0.2.1"]}`, site.Revision)
		if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/records"), body, cookie, csrf); w.Code != 200 {
			t.Fatalf("change %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	if last := b.calls[len(b.calls)-1]; strings.Contains(last, "customer=") {
		t.Fatalf("%q", last)
	}
	for _, field := range []string{`"customer":false`, `"panel_hosts":[]`} {
		body := fmt.Sprintf(`{"expected_revision":%d,"expected_serial":1,"name":"www","type":"A",%s}`, site.Revision, field)
		if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/records"), body, cookie, csrf); w.Code != 422 {
			t.Fatalf("%s: %d %s", field, w.Code, w.Body.String())
		}
	}
}

// A customer reads its own website's zone and changes its records; the
// broker is told whose change it is, and the panel's name in the zone. An
// admin viewing as the customer is held to the same, and stays the actor.
func TestCustomerChangesItsOwnDNSRecords(t *testing.T) {
	f, runner, broker, _, site := actionsFixture(t)
	other := makeSite(t, runner, "other.example", "8.3")
	b := &dnsBroker{sitesBroker: broker, zone: hostaccounts.DNSZone{Available: true, Hosted: true, Serial: 7, Domain: "example.com",
		RecordSets: []hostaccounts.DNSRecordSet{{Name: "@", Type: "A", TTL: 3600, Values: []string{"203.0.113.10"}}, {Name: "blog", Type: "A", TTL: 3600, Values: []string{"192.0.2.1"}},
			{Name: "panel", Type: "A", TTL: 3600, Values: []string{"203.0.113.10"}}, {Name: "ns1", Type: "A", TTL: 3600, Values: []string{"203.0.113.10"}}, {Name: "ns2", Type: "A", TTL: 3600, Values: []string{"192.0.2.1"}}},
		Recent: []hostaccounts.DNSEvent{{Sequence: 1, AccountID: site.AccountID, Domain: "example.com", Action: "enabled", Actor: "local-operator"}}}}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, ServerAddress: "203.0.113.10", DNSNameservers: []string{"ns1.example.com", "ns2.host.test"}, PanelHosts: []string{"panel.example.com", "panel.example.org"}, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)

	w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, cookie, "")
	var got WebsiteDNS
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Hosted || got.RecordSets[0].Kept != "website" || got.RecordSets[1].Kept != "" || got.Recent[0].Actor != "host" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	// The panel's own name, and the name servers it is set to though the zone
	// does not name them, are the host's: no control for them is shown.
	kept := []string{}
	for _, set := range got.RecordSets {
		kept = append(kept, set.Name+"="+set.Kept)
	}
	if want := "@=website,blog=,panel=server,ns1=server,ns2="; strings.Join(kept, ",") != want {
		t.Errorf("kept %q, want %q", strings.Join(kept, ","), want)
	}
	for _, own := range []string{"ns2.host.test", "ns1.example.com", "local-operator", "--dns", "panel.example.com"} {
		if strings.Contains(w.Body.String(), own) {
			t.Errorf("a customer reads %q: %s", own, w.Body.String())
		}
	}
	record := fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7,"name":"@","type":"TXT","ttl":300,"values":["v=spf1 -all"]}`, site.Revision)
	if w = websiteRequest(f.handler, "POST", sitePath(site, "dns/records"), record, cookie, csrf); w.Code != 200 || !strings.Contains(w.Body.String(), `"kept":"website"`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	want := fmt.Sprintf("set %s rev=%d serial=7 @ TXT ttl=300 v=spf1 -all customer=true panel=panel.example.com ns=ns1.example.com addr=203.0.113.10 actor=", site.AccountID, site.Revision)
	if last := b.calls[len(b.calls)-1]; last != want+"customer:alice" {
		t.Fatalf("%q, want %q", last, want+"customer:alice")
	}
	// The request cannot say it is an admin's, and the rest is the admin's.
	asked := len(b.calls)
	if w = websiteRequest(f.handler, "POST", sitePath(site, "dns/records"), strings.Replace(record, `"name"`, `"customer":false,"name"`, 1), cookie, csrf); w.Code != 422 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"dns/enable", "dns/nameservers", "dns/sign", "dns/unsign", "dns/disable"} {
		if w = websiteRequest(f.handler, "POST", sitePath(site, path), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision), cookie, csrf); w.Code != 403 || problem(w) != "customer_not_allowed" {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	for _, send := range []func() int{
		func() int {
			return websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+other.Result.AccountID+"/dns", nil, cookie, "").Code
		},
		func() int {
			return websiteRequest(f.handler, "POST", "/api/v1/websites/sites/"+other.Result.AccountID+"/dns/records", record, cookie, csrf).Code
		},
	} {
		if code := send(); code != 404 {
			t.Fatalf("another customer's zone: %d", code)
		}
	}
	if len(b.calls) != asked {
		t.Fatalf("a refused request reached the broker: %q", b.calls[asked:])
	}
	// The broker's refusal in words a customer can use: what the record is,
	// and what it can do instead.
	b.err = hostaccounts.ErrDNSNameKept
	for change, want := range map[string]string{
		`"name":"@","type":"TXT"`: dnsNameKept, `"name":"ns1","type":"A"`: dnsNameKept, `"name":"www","type":"TXT"`: dnsNameKept,
		`"name":"@","type":"A"`: dnsAddressKept, `"name":"www","type":"CNAME"`: dnsAddressKept, `"name":"*","type":"A"`: dnsWildcardKept, `"name":"*.shop","type":"TXT"`: dnsWildcardKept,
	} {
		if w = websiteRequest(f.handler, "POST", sitePath(site, "dns/records"), strings.Replace(record, `"name":"@","type":"TXT"`, change, 1), cookie, csrf); w.Code != 409 || problemDetail(t, w) != want {
			t.Fatalf("%s: %d %s", change, w.Code, w.Body.String())
		}
	}
	b.err = nil

	// An admin viewing as the customer: held to the same, and named as itself.
	if w = websiteRequest(f.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body.String())
	}
	if w = websiteRequest(f.handler, "POST", sitePath(site, "dns/records"), record, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if last := b.calls[len(b.calls)-1]; last != want+"admin:local-operator as customer:alice" {
		t.Fatalf("%q", last)
	}
	if w = websiteRequest(f.handler, "POST", sitePath(site, "dns/disable"), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision), adminCookie, adminCSRF); w.Code != 403 {
		t.Fatalf("turning off while viewing as a customer: %d", w.Code)
	}
}

// What the panel sends with a customer's change is what the broker takes: a
// name server or an address it would refuse is left out, since it would
// refuse every change that carries one.
func TestCustomerDNSChangeCarriesOnlyWhatTheBrokerTakes(t *testing.T) {
	names := []string{"ns1.example.com", "ns2.example.com"}
	for want, given := range map[string][]string{
		"ns1.example.com,ns2.example.com": names, "ns1.example.com": {"ns1.example.com", "ns1.example.com"}, "ns2.example.com": {"NS1.example.com", "ns2.example.com"}, "": {"ns1.host.test", "example.com.evil.test"},
	} {
		if got := strings.Join(dnsZoneNameservers(given, "example.com"), ","); got != want {
			t.Errorf("%q: %q, want %q", given, got, want)
		}
	}
	if names[0] != "ns1.example.com" || names[1] != "ns2.example.com" {
		t.Errorf("the panel's own option was changed: %q", names)
	}
	for _, address := range []string{"127.0.0.1", "10.0.0.5", "2001:db8::1", ""} {
		if got := dnsCustomerAddress(address); got != "" {
			t.Errorf("%q: %q", address, got)
		}
	}
	if dnsCustomerAddress("203.0.113.10") != "203.0.113.10" {
		t.Error("the server's public address was left out")
	}
}

// While PowerDNS does not answer, a customer whose website has no zone here
// sees none, as always; an admin is told that the DNS server is silent.
func TestWebsiteDNSWithoutAZoneWhileTheDNSServerIsSilent(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	b.zone.Unanswered = true
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, _ := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	var got WebsiteDNS
	if w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, cookie, ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Hosted || len(got.RecordSets) != 0 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, adminCookie, ""); w.Code != 503 || problemDetail(t, w) != dnsNoAnswer {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	// A zone that may be there is never answered as absent.
	b.err = hostaccounts.ErrUnavailable
	if w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, cookie, ""); w.Code != 503 || problemDetail(t, w) != dnsNoAnswer {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// A customer's read marks every row of its zone and has no limit of its
// own, so a full zone must cost it about what it costs an admin.
func TestCustomerReadOfAFullZoneIsCheap(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	b.zone.Hosted, b.zone.Serial = true, 7
	for i := range 500 {
		b.zone.RecordSets = append(b.zone.RecordSets, hostaccounts.DNSRecordSet{Name: fmt.Sprintf("r%03d%s", i, strings.Repeat(".a", 108)), Type: "A", TTL: 300, Values: []string{"192.0.2.1"}})
	}
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, _ := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	began := time.Now()
	w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, cookie, "")
	if took := time.Since(began); w.Code != 200 || took > time.Second {
		t.Fatalf("%d after %v", w.Code, took)
	}
}

// A customer cannot rewrite its zone in a loop: dnsChangeCount changes, then
// 429 with the seconds to wait, whether or not the broker took them.
func TestCustomerDNSChangesAreLimited(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	now := time.Now()
	saved := dnsChangeNow
	dnsChangeNow = func() time.Time { return now }
	defer func() { dnsChangeNow = saved }()
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	record := fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7,"name":"a","type":"A"}`, site.Revision)
	send := func() *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", sitePath(site, "dns/records"), record, cookie, csrf)
	}
	b.err = hostaccounts.ErrConflict
	for i := 0; i < dnsChangeCount; i++ {
		if w := send(); w.Code != 409 {
			t.Fatalf("change %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	b.err = nil
	w := send()
	if w.Code != 429 || w.Header().Get("Retry-After") != "600" || problemDetail(t, w) != dnsTooManyChanges || len(b.calls) != dnsChangeCount {
		t.Fatalf("%d %q %s, %d calls", w.Code, w.Header().Get("Retry-After"), w.Body.String(), len(b.calls))
	}
	// The admin is not held back, and the customer's turn comes again.
	if w = websiteRequest(f.handler, "POST", sitePath(site, "dns/records"), record, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("admin: %d %s", w.Code, w.Body.String())
	}
	now = now.Add(dnsChangeWindow)
	if w = send(); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// The zone read's and the record change's sentences are read by customers
// too: the rules of TestCustomerProblemSentencesUsePlainWords.
func TestCustomerDNSSentencesUsePlainWords(t *testing.T) {
	internal := regexp.MustCompile(`(?i)account service|\bbroker\b|hostbroker|journalctl|install\.sh|\binstaller\b|(^|\s)--[a-z]|\bpdns\b|\bpowerdns\b|\bresolver\b`)
	words := regexp.MustCompile(`(?i)\bsites?('s)?\b|scheduled jobs?|sftp keys?|\bexports?\b|\brepositor(y|ies)\b|\bsnapshots?\b`)
	adminStep := regexp.MustCompile(`(?i)resume it|updating sifruno|turn that on|can check it|can change this one`)
	host := regexp.MustCompile(`(?i)whoever runs this server`)
	sentenceEnd := regexp.MustCompile(`[.!?]\s+`)
	for name, text := range map[string]string{
		"dnsNotSetUp": dnsNotSetUp, "dnsOff": dnsOff, "dnsNoAnswer": dnsNoAnswer, "dnsRefused": dnsRefused, "dnsGone": dnsGone, "dnsStale": dnsStale, "dnsNoSerial": dnsNoSerial,
		"dnsRecordsNotLive": dnsRecordsNotLive, "dnsNameTaken": dnsNameTaken, "dnsNameKept": dnsNameKept, "dnsAddressKept": dnsAddressKept, "dnsWildcardKept": dnsWildcardKept, "dnsCNAMEAlone": dnsCNAMEAlone, "dnsBadRecord": dnsBadRecord,
		"dnsSetTooLarge": dnsSetTooLarge, "dnsNotConfirmed": dnsNotConfirmed, "dnsChangeStillOn": dnsChangeStillOn, "dnsTooManyChanges": dnsTooManyChanges,
		"dnsImportNoText": dnsImportNoText, "dnsImportEmpty": dnsImportEmpty, "dnsImportTooLarge": dnsImportTooLarge, "dnsImportTooMany": dnsImportTooMany, "dnsImportDirective": dnsImportDirective, "dnsImportNoMail": dnsImportNoMail,
		"dnsImportNoneTaken": dnsImportNoneTaken, "dnsImportMoved": dnsImportMoved, "dnsImportFull": dnsImportFull, "dnsImportOtherZone": dnsImportOtherZone("other.test", "example.com"), "dnsImportUnnamed": dnsImportUnnamed("mail.example.com", "MX of example.com"),
		"importOutside": importOutside, "importSOA": importSOA, "importNS": importNS, "importNSBelow": importNSBelow, "importNoType": importNoType, "importCPanelSRV": importCPanelSRV, "importCPanel": importCPanel, "importProof": importProof,
		"importName": importName, "importDot": importDot, "importNoMail": importNoMail, "importText": importText, "importValue": importValue, "importTooLarge": importTooLarge, "importCNAMEFile": importCNAMEFile, "importCNAMEThere": importCNAMEThere,
		"importOthersThere": importOthersThere, "importNameTaken": importNameTaken, "importWebsite": importWebsite, "importWebsiteSix": importWebsiteSix, "importKept": importKept, "importKeptAnswer": importKeptAnswer,
		"importReplaces": importReplaces, "importOldServer": importOldServer, "importFollows": importFollows, "importFollowsHere": importFollowsHere, "importMX": importMX, "importMXHere": importMXHere, "importMXName": importMXName, "importMXHosted": importMXHosted, "importMXOwn": importMXOwn,
		"importSPF": importSPF, "importSPFHere": importSPFHere, "importSPFHosted": importSPFHosted, "importDKIMHosted": importDKIMHosted, "importMailHosted": importMailHosted,
	} {
		if m := internal.FindString(text); m != "" {
			t.Errorf("%s names %q, which belongs under Technical details: %q", name, m, text)
		}
		if m := words.FindString(text); m != "" {
			t.Errorf("%s says %q where the glossary has another word: %q", name, m, text)
		}
		parts := sentenceEnd.Split(text, -1)
		if host.MatchString(parts[0]) || !strings.HasSuffix(text, ".") {
			t.Errorf("%s: %q", name, text)
		}
		for _, s := range parts {
			if m := adminStep.FindString(s); m != "" && !host.MatchString(s) {
				t.Errorf("%s tells every reader %q: %q", name, m, text)
			}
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
	for _, call := range []struct{ method, path string }{{"GET", "dns"}, {"POST", "dns/enable"}, {"POST", "dns/records"}, {"GET", "dns/import/old"}, {"POST", "dns/import/preview"}, {"POST", "dns/import"}, {"POST", "dns/nameservers"}, {"POST", "dns/sign"}, {"POST", "dns/unsign"}, {"POST", "dns/disable"}} {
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
