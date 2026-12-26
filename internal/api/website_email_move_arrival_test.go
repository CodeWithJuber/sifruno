package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	mdns "github.com/miekg/dns"
	"sifruno/internal/hostaccounts"
)

func arrivalFixture(t *testing.T, address string) (siteFixture, *emailMoveBroker, *fakeDNS, *testClock, Website, *http.Cookie, string) {
	t.Helper()
	dns, clock := fakeLookups(t)
	f, runner, broker, _, site := actionsFixture(t)
	b := &emailMoveBroker{emailBroker: &emailBroker{dnsBroker: &dnsBroker{sitesBroker: broker},
		email: hostaccounts.EmailDomain{Available: true, Domain: "example.com", Hosted: true, MailHost: "mail.host.test", AllowanceMB: 2048, Records: emailRecords()}}}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, ServerAddress: address, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, csrf := websiteSignIn(t, f)
	return f, b, dns, clock, site, cookie, csrf
}

func decodeArrival(t *testing.T, w *httptest.ResponseRecorder) (got WebsiteMailArrival) {
	t.Helper()
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return got
}

// leads is what the answer says of each record: its host, whether that is
// this server's, and where its name leads.
func leads(a WebsiteMailArrival) string {
	out := []string{a.State}
	for _, r := range a.Records {
		line := fmt.Sprintf("%d %s", r.Preference, r.Host)
		if r.Ours {
			line += " ours"
		}
		if r.Address != nil {
			line += " " + r.Address.State
		}
		if r.Local {
			line += " local"
		}
		out = append(out, line)
	}
	if a.Address != nil {
		out = append(out, a.Address.Name+" "+a.Address.State)
	}
	return strings.Join(out, ", ")
}

// Each state, from the records as they are now and from no more than what
// was looked up.
func TestWebsiteMailArrival(t *testing.T) {
	f, _, dns, clock, site, cookie, _ := arrivalFixture(t, "203.0.113.10")
	here, there := fakeAnswer{addrs: []string{"203.0.113.10"}}, fakeAnswer{addrs: []string{"198.51.100.7"}}
	there6 := fakeAnswer{addrs: []string{"2001:db8::7"}}
	mx := func(records ...string) fakeAnswer { return fakeAnswer{names: records} }
	timeout := fakeAnswer{err: &net.DNSError{Err: "i/o timeout", Name: "example.com.", Server: testResolver, IsTimeout: true}}
	for _, c := range []struct {
		name    string
		answers map[string]fakeAnswer
		want    string
		asked   int
	}{
		{"here", map[string]fakeAnswer{"mx example.com.": mx("10 Mail.Host.Test."), "ip4 mail.host.test.": here},
			"here, 10 mail.host.test ours points_here", 2},
		{"here twice", map[string]fakeAnswer{"mx example.com.": mx("20 mail.host.test.", "10 mail.host.test.", "10 mail.host.test."), "ip4 mail.host.test.": here},
			"here, 10 mail.host.test ours points_here, 20 mail.host.test ours points_here", 2},
		// The names are right, and the mail host itself leads elsewhere.
		{"here by name only", map[string]fakeAnswer{"mx example.com.": mx("10 mail.host.test."), "ip4 mail.host.test.": there},
			"here, 10 mail.host.test ours points_elsewhere", 2},
		// The server's hosts file has its own name, and says nothing of others.
		{"here, in the hosts file", map[string]fakeAnswer{"mx example.com.": mx("10 mail.host.test.", "20 mail.host.test."), "ip4 mail.host.test.": {addrs: []string{"127.0.1.1"}}},
			"here, 10 mail.host.test ours not_checked local, 20 mail.host.test ours not_checked local", 2},
		{"here, in the hosts file twice", map[string]fakeAnswer{"mx example.com.": mx("10 mail.host.test."), "ip4 mail.host.test.": {addrs: []string{"127.0.0.1", "203.0.113.10"}}},
			"here, 10 mail.host.test ours not_checked local", 2},
		{"another behind one in the hosts file", map[string]fakeAnswer{"mx example.com.": mx("10 mail.host.test.", "20 old.example.net."), "ip4 mail.host.test.": {addrs: []string{"127.0.1.1"}}, "ip4 old.example.net.": there},
			"partly_here, 10 mail.host.test ours not_checked local, 20 old.example.net points_elsewhere", 4},
		{"another's name in the hosts file", map[string]fakeAnswer{"mx example.com.": mx("0 old.example.net."), "ip4 old.example.net.": {addrs: []string{"127.0.0.1"}}},
			"elsewhere, 0 old.example.net points_elsewhere", 3},
		{"another beside it", map[string]fakeAnswer{"mx example.com.": mx("10 mail.host.test.", "10 old.example.net."), "ip4 mail.host.test.": here, "ip4 old.example.net.": there},
			"partly_here, 10 mail.host.test ours points_here, 10 old.example.net points_elsewhere", 4},
		{"another behind it", map[string]fakeAnswer{"mx example.com.": mx("20 old.example.net.", "10 mail.host.test."), "ip4 mail.host.test.": here, "ip4 old.example.net.": there},
			"partly_here, 10 mail.host.test ours points_here, 20 old.example.net points_elsewhere", 4},
		{"another before it", map[string]fakeAnswer{"mx example.com.": mx("5 old.example.net.", "10 mail.host.test."), "ip4 mail.host.test.": here, "ip4 old.example.net.": there},
			"partly_here, 5 old.example.net points_elsewhere, 10 mail.host.test ours points_here", 4},
		{"elsewhere", map[string]fakeAnswer{"mx example.com.": mx("0 old.example.net."), "ip4 old.example.net.": there},
			"elsewhere, 0 old.example.net points_elsewhere", 3},
		// A cPanel zone names the domain itself, which may lead here by now.
		{"the domain itself", map[string]fakeAnswer{"mx example.com.": mx("0 example.com."), "ip4 example.com.": here},
			"elsewhere, 0 example.com points_here", 3},
		// Its website moved, and the AAAA record beside the A record did not:
		// a sender with IPv6 goes to the old server.
		{"the domain itself, half moved", map[string]fakeAnswer{"mx example.com.": mx("0 example.com."), "ip4 example.com.": here, "ip6 example.com.": there6},
			"elsewhere, 0 example.com partly_here", 3},
		{"the domain itself, half not looked up", map[string]fakeAnswer{"mx example.com.": mx("0 example.com."), "ip4 example.com.": here, "ip6 example.com.": timeout},
			"elsewhere, 0 example.com not_checked", 3},
		{"no record, half moved", map[string]fakeAnswer{"ip4 example.com.": here, "ip6 example.com.": there6}, "no_record, example.com partly_here", 3},
		// This server's own mail host may have an IPv6 address of its own.
		{"here, with an AAAA record", map[string]fakeAnswer{"mx example.com.": mx("10 mail.host.test."), "ip4 mail.host.test.": here, "ip6 mail.host.test.": there6},
			"here, 10 mail.host.test ours points_here", 2},
		{"a name without address", map[string]fakeAnswer{"mx example.com.": mx("0 gone.example.net.")},
			"elsewhere, 0 gone.example.net no_record", 3},
		{"no record, its address is here", map[string]fakeAnswer{"ip4 example.com.": here}, "no_record, example.com points_here", 3},
		{"no record, its address is elsewhere", map[string]fakeAnswer{"ip4 example.com.": there}, "no_record, example.com points_elsewhere", 3},
		{"an answer without an MX record", map[string]fakeAnswer{"mx example.com.": {}, "ip4 example.com.": here}, "no_record, example.com points_here", 3},
		{"no mail", map[string]fakeAnswer{"mx example.com.": mx("0 .")}, "no_mail, 0 .", 1},
		{"no mail beside a server", map[string]fakeAnswer{"mx example.com.": mx("0 .", "10 mail.host.test."), "ip4 mail.host.test.": here},
			"here, 10 mail.host.test ours points_here", 2},
		{"no answer", map[string]fakeAnswer{"mx example.com.": timeout}, "not_checked", 1},
		// One of the records could not be read, so the others prove nothing.
		{"an answer that cannot be read", map[string]fakeAnswer{"mx example.com.": {names: []string{"10 mail.host.test."}, err: &net.DNSError{Err: "DNS response contained records which contain invalid names", Name: "example.com."}}},
			"not_checked, 10 mail.host.test ours", 1},
	} {
		clock.add(time.Minute)
		dns.set(c.answers)
		w := websiteRequest(f.handler, "GET", sitePath(site, "email/move/arrival"), nil, cookie, "")
		got := decodeArrival(t, w)
		if leads(got) != c.want || len(dns.lookups()) != c.asked {
			t.Errorf("%s: %s after %q", c.name, leads(got), dns.lookups())
		}
		if got.MailHost != "mail.host.test" || got.CheckedAt != clock.read().Format(time.RFC3339) || (got.State == "not_checked") != (got.Technical != "" && got.Problem != "") {
			t.Errorf("%s: %s", c.name, w.Body.String())
		}
	}
	// Why it was not looked up, in the resolver's words.
	clock.add(time.Minute)
	dns.set(map[string]fakeAnswer{"mx example.com.": timeout})
	if got := decodeArrival(t, websiteRequest(f.handler, "GET", sitePath(site, "email/move/arrival"), nil, cookie, "")); got.Problem != "timeout" || got.Technical != "MX record: lookup example.com. on 192.0.2.53:53: i/o timeout" {
		t.Errorf("%+v", got)
	}
	clock.add(time.Minute)
	dns.set(map[string]fakeAnswer{"mx example.com.": mx("10 mail.host.test."), "ip4 mail.host.test.": {addrs: []string{"127.0.1.1"}}})
	if got := decodeArrival(t, websiteRequest(f.handler, "GET", sitePath(site, "email/move/arrival"), nil, cookie, "")); got.Records[0].Address.Technical != "On this server mail.host.test has the address 127.0.1.1. A loopback address mostly comes from the server's own hosts file (/etc/hosts) and does not say where other mail servers go." {
		t.Errorf("%+v", got.Records[0].Address)
	}
	// At most 16 are listed, and the state is decided on all of them.
	many := []string{}
	for i := range 20 {
		many = append(many, fmt.Sprintf("%d mail.host.test.", 10+i))
	}
	clock.add(time.Minute)
	dns.set(map[string]fakeAnswer{"mx example.com.": mx(append(many, "90 old.example.net.")...), "ip4 mail.host.test.": here})
	if got := decodeArrival(t, websiteRequest(f.handler, "GET", sitePath(site, "email/move/arrival"), nil, cookie, "")); got.State != "partly_here" || len(got.Records) != 16 {
		t.Errorf("%s", leads(got))
	}
}

// Without a public address there is nothing to compare an address with, and
// the names alone are said.
func TestWebsiteMailArrivalWithoutAPublicAddress(t *testing.T) {
	f, _, dns, clock, site, cookie, _ := arrivalFixture(t, "127.0.0.1")
	for want, answers := range map[string]map[string]fakeAnswer{
		"here, 10 mail.host.test ours": {"mx example.com.": {names: []string{"10 mail.host.test."}}},
		"no_record":                    {},
	} {
		clock.add(time.Minute)
		dns.set(answers)
		if got := decodeArrival(t, websiteRequest(f.handler, "GET", sitePath(site, "email/move/arrival"), nil, cookie, "")); leads(got) != want || len(dns.lookups()) != 1 {
			t.Errorf("%s after %q, want %s", leads(got), dns.lookups(), want)
		}
	}
}

// It has the DNS check's limits, and one website's look is another's no
// hindrance: the time for all its lookups, one at a time, seconds between
// two, and a few at once on the server.
func TestWebsiteMailArrivalIsLimited(t *testing.T) {
	f, _, dns, clock, site, cookie, _ := arrivalFixture(t, "203.0.113.10")
	look := func() *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "GET", sitePath(site, "email/move/arrival"), nil, cookie, "")
	}
	decodeArrival(t, look())
	dns.set(nil)
	if w := look(); w.Code != 429 || problemDetail(t, w) != dnsCheckTooSoon || retryAfterOf(t, w) != "5" || len(dns.lookups()) != 0 {
		t.Fatalf("%d %q %s %q", w.Code, retryAfterOf(t, w), w.Body.String(), dns.lookups())
	}
	clock.add(dnsCheckInterval)
	block, started := make(chan struct{}), make(chan string, 8)
	dns.mu.Lock()
	dns.block, dns.started = block, started
	dns.mu.Unlock()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- look() }()
	<-started
	if w := look(); w.Code != 429 || problemDetail(t, w) != dnsCheckStillOn {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	close(block)
	decodeArrival(t, <-done)
	clock.add(dnsCheckInterval)
	dnsCheckRunning = 0
	if w := look(); w.Code != 429 || problemDetail(t, w) != dnsCheckServerBusy {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	dnsCheckRunning, dnsCheckLimit = 8, 200*time.Millisecond
	dns.mu.Lock()
	dns.block, dns.started = make(chan struct{}), nil // never answers
	dns.mu.Unlock()
	began := time.Now()
	if got := decodeArrival(t, look()); got.State != "not_checked" || got.Problem != "timeout" || time.Since(began) > 3*time.Second {
		t.Fatalf("%s after %v", leads(got), time.Since(began))
	}
}

func TestWebsiteMailArrivalRefusals(t *testing.T) {
	f, b, dns, _, site, cookie, csrf := arrivalFixture(t, "203.0.113.10")
	c := copyFixture{siteFixture: f, t: t, site: site, cookie: cookie, csrf: csrf}
	look := func() *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "GET", sitePath(site, "email/move/arrival"), nil, cookie, "")
	}
	hosted := b.email
	b.email = hostaccounts.EmailDomain{Domain: "example.com"}
	c.refused(look(), 409, "", "This server does not host email.", "install.sh")
	b.email.Available = true
	c.refused(look(), 409, "", "Email is not on for this website.", "turn email on")
	b.email, b.err = hosted, hostaccounts.ErrUnavailable
	c.refused(look(), 503, "", "The mail server or the account service did not answer.", "press Try again")
	b.err = nil
	customer, _ := customerSession(t, f, cookie, csrf, "alice", loopback(f), site.AccountID)
	if w := websiteRequest(f.handler, "GET", sitePath(site, "email/move/arrival"), nil, customer, ""); w.Code != 403 {
		t.Errorf("a customer's: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "GET", sitePath(site, "email/move/arrival"), nil, nil, ""); w.Code != 401 {
		t.Errorf("without a session: %d", w.Code)
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080"+sitePath(site, "email/move/arrival"), nil)
	r.Header.Set("Authorization", "Bearer anything")
	w := httptest.NewRecorder()
	if f.handler.ServeHTTP(w, r); w.Code != 403 {
		t.Errorf("a token's: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "GET", strings.Replace(sitePath(site, "email/move/arrival"), site.AccountID, strings.Repeat("0", 32), 1), nil, cookie, ""); w.Code != 404 {
		t.Errorf("no such website: %d", w.Code)
	}
	if asked := dns.lookups(); len(asked) != 0 {
		t.Errorf("a refusal asked %q", asked)
	}
	// A suspended website's mail arrives somewhere too.
	b.sitesBroker.mu.Lock()
	b.sitesBroker.accounts[0].State = "suspended"
	b.sitesBroker.mu.Unlock()
	decodeArrival(t, look())
}

// Go's own resolver, which asks for the server, gives a null MX record as a
// single dot, and says of a name without MX records, or without any, that it
// was not found.
func TestSystemResolverAsksForMXRecords(t *testing.T) {
	records := map[string][]string{
		"example.com.": {"example.com. 60 IN MX 20 old.example.net.", "example.com. 60 IN MX 10 Mail.Host.Test."},
		"none.test.":   {"none.test. 60 IN MX 0 ."},
		"empty.test.":  nil,
	}
	soa := []string{"test. 60 IN SOA ns.test. host.test. 1 2 3 4 60"}
	server := startDSServer(t, "127.0.0.1:0", func(_ string, q *mdns.Msg) (m *mdns.Msg) {
		// As a resolver says of itself; without it Go takes no "none" from it.
		defer func() { m.RecursionAvailable = true }()
		answer, known := records[q.Question[0].Name]
		if !known {
			return dsAnswer(q, mdns.RcodeNameError, nil, soa)
		}
		if q.Question[0].Qtype != mdns.TypeMX {
			answer = nil
		}
		return dsAnswer(q, mdns.RcodeSuccess, answer, soa)
	})
	lookup := systemDNS{Resolver: &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, "127.0.0.1:"+server.port)
	}}}
	for domain, want := range map[string]string{
		"example.com": "partly_here, 10 mail.host.test ours, 20 old.example.net",
		"none.test":   "no_mail, 0 .",
		"empty.test":  "no_record",
		"gone.test":   "no_record",
	} {
		if got := lookMailArrival(t.Context(), lookup, domain, "mail.host.test.", nil); leads(got) != want {
			t.Errorf("%s: %s %s", domain, leads(got), got.Technical)
		}
	}
}
