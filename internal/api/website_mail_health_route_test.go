package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

func decodeHealth(t *testing.T, body []byte) WebsiteMailHealth {
	t.Helper()
	var keys map[string]json.RawMessage
	var h WebsiteMailHealth
	if json.Unmarshal(body, &keys) != nil || json.Unmarshal(body, &h) != nil {
		t.Fatal(string(body))
	}
	for key := range keys {
		if !slices.Contains([]string{"$schema", "checked_at", "domain", "mail_host", "address", "verdict", "to_fix", "zone", "name_server", "fallback", "checks"}, key) {
			t.Fatalf("key %s in %s", key, body)
		}
	}
	return h
}

// The route: the website's customer and its admin may check, once every few
// seconds; another website answers 404, and a website without email 409.
func TestMailHealthRoute(t *testing.T) {
	lookup, clock := fakeLookups(t)
	lookup.set(healthyMail())
	f, b, site := emailFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, _ := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	path := sitePath(site, "email/health")
	w := websiteRequest(f.handler, "GET", path, nil, cookie, "")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	h := decodeHealth(t, w.Body.Bytes())
	if h.Verdict != mailVerdictOK || h.Zone != "hosted" || h.CheckedAt != "2026-12-11T10:00:00Z" || h.Domain != "example.com" || len(h.Checks) != 5 {
		t.Fatalf("%+v", h)
	}
	// Too soon after: 429, with how long to wait, for the customer and the
	// admin alike.
	for _, who := range []*http.Cookie{cookie, adminCookie} {
		w = websiteRequest(f.handler, "GET", path, nil, who, "")
		if w.Code != 429 || w.Header().Get("Retry-After") != "5" || !strings.Contains(w.Body.String(), mailHealthTooSoon) {
			t.Fatalf("%d %q %s", w.Code, w.Header().Get("Retry-After"), w.Body.String())
		}
	}
	clock.add(3 * time.Second)
	if w = websiteRequest(f.handler, "GET", path, nil, adminCookie, ""); w.Code != 429 || w.Header().Get("Retry-After") != "2" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Retry-After"))
	}
	clock.add(2 * time.Second)
	if w = websiteRequest(f.handler, "GET", path, nil, adminCookie, ""); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	// Another website, real or not, is not found for the customer.
	if w = websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+strings.Repeat("a", 32)+"/email/health", nil, cookie, ""); w.Code != 404 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	// Without email on there is nothing to check; the limit is not used.
	clock.add(time.Minute)
	b.email.Hosted, b.email.Records, b.email.MailHost = false, []hostaccounts.DNSRecordSet{}, ""
	if w = websiteRequest(f.handler, "GET", path, nil, cookie, ""); w.Code != 409 || !strings.Contains(w.Body.String(), mailHealthNotHosted) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	b.email.Available = false
	if w = websiteRequest(f.handler, "GET", path, nil, adminCookie, ""); w.Code != 409 || !strings.Contains(w.Body.String(), mailHealthOff) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	b.err = hostaccounts.ErrUnavailable
	if w = websiteRequest(f.handler, "GET", path, nil, adminCookie, ""); w.Code != 503 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// A check still running is one at a time per website, and the server runs a
// few at once in all.
func TestMailHealthLimiter(t *testing.T) {
	lookup, _ := fakeLookups(t)
	lookup.set(healthyMail())
	lookup.block, lookup.started = make(chan struct{}), make(chan string, 64)
	dnsCheckRunning = 1
	f, _, site := emailFixture(t)
	cookie, _ := websiteSignIn(t, f)
	path := sitePath(site, "email/health")
	done := make(chan int)
	go func() { done <- websiteRequest(f.handler, "GET", path, nil, cookie, "").Code }()
	<-lookup.started
	w := websiteRequest(f.handler, "GET", path, nil, cookie, "")
	if w.Code != 429 || !strings.Contains(w.Body.String(), mailHealthStillOn) || w.Header().Get("Retry-After") != "9" {
		t.Fatalf("%d %q %s", w.Code, w.Header().Get("Retry-After"), w.Body.String())
	}
	close(lookup.block)
	if code := <-done; code != 200 {
		t.Fatal(code)
	}
	// The server's own limit: another website is refused while one runs.
	limits := newDNSCheckLimiter()
	now := time.Now()
	if _, _, ok := limits.start("a", now); !ok {
		t.Fatal("first")
	}
	if wait, why, ok := limits.start("b", now); ok || why != dnsCheckServerBusy || wait != dnsCheckInterval {
		t.Fatal(wait, why, ok)
	}
}
