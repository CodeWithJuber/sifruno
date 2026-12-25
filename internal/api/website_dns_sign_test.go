package api

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

// problemField is where the first error of a refusal points, and its words.
func problemField(t *testing.T, w *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var p struct {
		Errors []struct{ Location, Message string }
	}
	if json.Unmarshal(w.Body.Bytes(), &p) != nil || len(p.Errors) == 0 {
		return "", ""
	}
	return p.Errors[0].Location, p.Errors[0].Message
}

// A signed zone loses its keys only when the domain has no DS record, or an
// admin typed the domain. Stopping and turning DNS hosting off ask the same.
func TestStoppingASignedZoneLooksForTheDSRecordFirst(t *testing.T) {
	f, b, dns, clock, site := zoneCheckFixture(t)
	b.zone.Signed, b.zone.Keys = true, []hostaccounts.DNSKey{labKey}
	cookie, csrf := websiteSignIn(t, f)
	for _, change := range []struct{ path, call string }{
		{"dns/unsign", "unsign"}, {"dns/disable", "disable"},
	} {
		send := func(more string) *httptest.ResponseRecorder {
			clock.add(time.Minute)
			b.calls = nil
			dns.set(dns.answers)
			return websiteRequest(f.handler, "POST", sitePath(site, change.path), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7%s}`, site.Revision, more), cookie, csrf)
		}
		read, done := "read "+site.AccountID, fmt.Sprintf("%s %s rev=%d serial=7 actor=local-operator", change.call, site.AccountID, site.Revision)
		for name, tc := range map[string]struct {
			ds        fakeAnswer
			says      []string
			technical string
		}{
			"its own":                 {fakeAnswer{ds: []string{labDS}, ttl: 7200}, []string{"has the DS record of this zone's key", "Remove the DS record at the domain's registrar first", "wait 2 hours"}, "DS records at the registrar: " + labDS},
			"its own, time not known": {fakeAnswer{ds: []string{labDS}}, []string{"has the DS record of this zone's key", "wait two days"}, labDS},
			"another's":               {fakeAnswer{ds: []string{"12345 13 2 " + strings.Repeat("AB", 32)}, ttl: 3600}, []string{"not one of this zone's keys", "The name servers that the domain uses now decide what to do", "If they are this server's", "wait 1 hour,", "If they are another DNS host's", "ask that host whether the DS record is its own"}, "12345 13 2 " + strings.Repeat("ab", 32)},
			"SERVFAIL":                {fakeAnswer{err: &net.DNSError{Err: "SERVFAIL", Name: "example.com.", Server: testResolver}}, []string{"could not find out whether", "wait two days"}, "DS record: "},
			"no answer in time":       {fakeAnswer{err: &net.DNSError{Err: "i/o timeout", Name: "example.com.", Server: testResolver, IsTimeout: true}}, []string{"could not find out whether"}, "DS record: "},
			"no proof of none":        {fakeAnswer{err: &net.DNSError{Err: errDSNoProof, Name: "example.com."}}, []string{"could not find out whether"}, errDSNoProof},
		} {
			dns.set(map[string]fakeAnswer{"ds example.com.": tc.ds})
			w := send("")
			location, technical := problemField(t, w)
			if w.Code != 409 || location != "body.confirm_domain" || !strings.Contains(technical, tc.technical) || !strings.Contains(problemDetail(t, w), "nothing was changed") {
				t.Fatalf("%s, %s: %d %s", change.path, name, w.Code, w.Body.String())
			}
			for _, words := range tc.says {
				if !strings.Contains(problemDetail(t, w), words) {
					t.Errorf("%s, %s: no %q in %q", change.path, name, words, problemDetail(t, w))
				}
			}
			if !slices.Equal(b.calls, []string{read}) || !slices.Equal(dns.lookups(), []string{"ds example.com."}) {
				t.Fatalf("%s, %s: broker %q, DNS %q", change.path, name, b.calls, dns.lookups())
			}
			// Another domain does not confirm it, this one does, with no look.
			w = send(`,"confirm_domain":"example.org"`)
			if location, _ := problemField(t, w); w.Code != 422 || location != "body.confirm_domain" || len(b.calls) != 0 {
				t.Fatalf("%s, %s: %d %s %q", change.path, name, w.Code, w.Body.String(), b.calls)
			}
			if w = send(`,"confirm_domain":"example.com"`); w.Code != 200 || !slices.Equal(b.calls, []string{done}) || len(dns.lookups()) != 0 {
				t.Fatalf("%s, %s: %d %s %q", change.path, name, w.Code, w.Body.String(), b.calls)
			}
		}
		dns.set(map[string]fakeAnswer{"ds example.com.": {}})
		if w := send(""); w.Code != 200 || !slices.Equal(b.calls, []string{read, done}) || !slices.Equal(dns.lookups(), []string{"ds example.com."}) {
			t.Fatalf("%s with no DS record: %d %s %q", change.path, w.Code, w.Body.String(), b.calls)
		}
		// Straight after a look the next one waits, and nothing is changed.
		b.calls = nil
		w := websiteRequest(f.handler, "POST", sitePath(site, change.path), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision), cookie, csrf)
		if w.Code != 429 || w.Header().Get("Retry-After") != "5" || problemDetail(t, w) != dnsStopTooSoon || !slices.Equal(b.calls, []string{read}) {
			t.Fatalf("%s straight again: %d %s %q", change.path, w.Code, w.Body.String(), b.calls)
		}
		// PowerDNS does not say whether the zone is signed: nothing is asked
		// of DNS, and nothing is changed.
		b.err = hostaccounts.ErrUnavailable
		if w := send(""); w.Code != 503 || problemDetail(t, w) != dnsStopNoAnswer || !slices.Equal(b.calls, []string{read}) || len(dns.lookups()) != 0 {
			t.Fatalf("%s: %d %s", change.path, w.Code, w.Body.String())
		}
		b.err = nil
		// The page's zone is not the one here now, or it is not signed: the
		// broker decides, and no DNS is asked.
		for _, zone := range []struct {
			signed bool
			serial uint32
		}{{true, 8}, {false, 7}} {
			b.zone.Signed, b.zone.Serial = zone.signed, zone.serial
			if w := send(""); w.Code != 200 || !slices.Equal(b.calls, []string{read, done}) || len(dns.lookups()) != 0 {
				t.Fatalf("%s: %d %q %q", change.path, w.Code, b.calls, dns.lookups())
			}
		}
		b.zone.Signed, b.zone.Serial = true, 7
	}
}

// The check is open to the website's customer, the look before stopping only
// to an admin: a customer who keeps checking, at the website's limit and at
// the server's, does not keep an admin from stopping, nor the other way round.
func TestACustomersChecksDoNotKeepAnAdminFromStopping(t *testing.T) {
	f, b, dns, clock, site := zoneCheckFixture(t)
	b.zone.Signed, b.zone.Keys = true, []hostaccounts.DNSKey{labKey}
	dnsCheckRunning = 1
	admin, adminCSRF := websiteSignIn(t, f)
	customer, customerCSRF := customerSession(t, f, admin, adminCSRF, "alice", loopback(f), site.AccountID)
	check := func() *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, customer, "")
	}
	for _, change := range []string{"unsign", "disable"} {
		stop := func(cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
			return websiteRequest(f.handler, "POST", sitePath(site, "dns/"+change), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision), cookie, csrf)
		}
		clock.add(time.Minute)
		dns.set(map[string]fakeAnswer{"ds example.com.": {}})
		b.calls = nil
		// A customer's try is refused before it reaches the admin's limit.
		if w := stop(customer, customerCSRF); w.Code != 403 || len(b.calls) != 0 || len(dns.lookups()) != 0 {
			t.Fatalf("%s by a customer: %d %s", change, w.Code, w.Body.String())
		}
		// The customer's check is still running, and it is all the server
		// runs of those at once.
		block, started, done := make(chan struct{}), make(chan string, 16), make(chan *httptest.ResponseRecorder, 1)
		dns.mu.Lock()
		dns.block, dns.started = block, started
		dns.mu.Unlock()
		go func() { done <- check() }()
		for <-started != "ds example.com." {
		}
		dns.mu.Lock()
		dns.block, dns.started = nil, nil
		dns.mu.Unlock()
		if w := check(); w.Code != 429 {
			t.Fatalf("a second check: %d", w.Code)
		}
		if w := stop(admin, adminCSRF); w.Code != 200 {
			t.Fatalf("%s during a check: %d %s", change, w.Code, w.Body.String())
		}
		close(block)
		if w := <-done; w.Code != 200 {
			t.Fatalf("the check: %d %s", w.Code, w.Body.String())
		}
		// Straight after a check, too.
		clock.add(time.Minute)
		if w := check(); w.Code != 200 {
			t.Fatalf("a check: %d %s", w.Code, w.Body.String())
		}
		if w := stop(admin, adminCSRF); w.Code != 200 {
			t.Fatalf("%s after a check: %d %s", change, w.Code, w.Body.String())
		}
		clock.add(dnsCheckInterval)
		if w := stop(admin, adminCSRF); w.Code != 200 {
			t.Fatalf("%s: %d %s", change, w.Code, w.Body.String())
		}
		if w := check(); w.Code != 200 {
			t.Fatalf("a check after %s: %d %s", change, w.Code, w.Body.String())
		}
	}
}

// An account service older than the panel answers not_found to a change it
// does not know, as it does when the zone is gone. The panel tells one from
// the other by reading the zone again.
func TestAnOlderAccountServiceIsNotAZoneThatIsGone(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	b.err, b.changesOnly = hostaccounts.ErrNotFound, true
	for _, change := range []string{"sign", "unsign", "nameservers"} {
		send := func() *httptest.ResponseRecorder {
			return websiteRequest(f.handler, "POST", sitePath(site, "dns/"+change), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision), cookie, csrf)
		}
		b.zone.Hosted = true
		w := send()
		if _, technical := problemField(t, w); w.Code != 503 || problemDetail(t, w) != dnsOlderService || technical != dnsOlderServiceNote.Error() {
			t.Fatalf("%s: %d %s", change, w.Code, w.Body.String())
		}
		b.zone.Hosted = false
		if w := send(); w.Code != 409 || problemDetail(t, w) != dnsGone {
			t.Fatalf("%s, zone gone: %d %s", change, w.Code, w.Body.String())
		}
	}
	// It does not answer the second time either: the zone may be gone.
	b.changesOnly = false
	if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/sign"), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision), cookie, csrf); w.Code != 409 || problemDetail(t, w) != dnsGone {
		t.Fatalf("no zone read: %d %s", w.Code, w.Body.String())
	}
}

func TestWebsiteDNSUnsignBody(t *testing.T) {
	f, b, site := dnsFixture(t, "203.0.113.10")
	cookie, csrf := websiteSignIn(t, f)
	for body, status := range map[string]int{
		fmt.Sprintf(`{"expected_revision":%d}`, site.Revision):                                           422,
		fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7,"confirm_domain":true}`, site.Revision): 422,
		fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7,"force":true}`, site.Revision):          422,
		fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision+1):                     409,
	} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/unsign"), body, cookie, csrf); w.Code != status {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	if len(b.calls) != 0 {
		t.Fatalf("%q", b.calls)
	}
}

// The descriptions say when the DS record goes to the registrar, and that a
// look which finds none proves nothing.
func TestOpenAPIDescribesDNSSigning(t *testing.T) {
	f, _, _ := dnsFixture(t, "203.0.113.10")
	cookie, _ := websiteSignIn(t, f)
	var spec struct {
		Paths map[string]map[string]struct{ Description string }
	}
	if w := websiteRequest(f.handler, "GET", "/openapi.json", nil, cookie, ""); json.Unmarshal(w.Body.Bytes(), &spec) != nil {
		t.Fatalf("openapi: %d", w.Code)
	}
	for path, words := range map[string]string{
		"/sign":    "two days after the last of these two: the domain's name servers were changed to this server's, and the zone was signed.",
		"/unsign":  dnsLookIsNoProof,
		"/disable": dnsLookIsNoProof,
	} {
		if got := spec.Paths[dnsRoute+path]["post"].Description; !strings.Contains(got, words) {
			t.Errorf("%s: %q", path, got)
		}
	}
}

func TestDSKept(t *testing.T) {
	for ttl, want := range map[uint32]string{0: "two days", 1: "1 minute", 60: "1 minute", 61: "2 minutes", 3540: "59 minutes", 3541: "1 hour", 3600: "1 hour", 3601: "2 hours", 86400: "24 hours", 1<<32 - 1: "1193047 hours"} {
		if got := dsKept(ttl); got != want {
			t.Errorf("%d: %q, want %q", ttl, got, want)
		}
	}
}

// Only an admin reads these, and they name no internal part.
func TestDNSSigningSentencesUsePlainWords(t *testing.T) {
	internal := regexp.MustCompile(`(?i)account service|\bbroker\b|journalctl|install\.sh|(^|\s)--[a-z]|\bpdns\b|\bpowerdns\b|\bresolvers?\b|servfail|cryptokey`)
	for _, text := range []string{
		dnsSignNotLive, dnsStopNoAnswer, dnsStopTooSoon, dnsStopBusy,
		dnsStopWords(&WebsiteDNSDS{State: dnsDSFits, TTL: 86400}), dnsStopWords(&WebsiteDNSDS{State: dnsDSDoesNotFit}), dnsStopWords(&WebsiteDNSDS{State: dnsNotChecked}),
	} {
		if m := internal.FindString(text); m != "" || !strings.HasSuffix(text, ".") {
			t.Errorf("%q says %q", text, m)
		}
	}
}
