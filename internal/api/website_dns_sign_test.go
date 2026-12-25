package api

import (
	"encoding/json"
	"fmt"
	"net"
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
			"another's":               {fakeAnswer{ds: []string{"12345 13 2 " + strings.Repeat("AB", 32)}, ttl: 3600}, []string{"not one of this zone's keys", "that record is for the other host: leave it", "wait 1 hour,"}, "12345 13 2 " + strings.Repeat("ab", 32)},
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
		// So does the page's own check, which shares the limit.
		if w := websiteRequest(f.handler, "GET", dnsCheckPath(site), nil, cookie, ""); w.Code != 429 {
			t.Fatalf("a check straight after: %d", w.Code)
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
