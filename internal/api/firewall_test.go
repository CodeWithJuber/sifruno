package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

// firewallBroker adds the firewall to sitesBroker: one server setting, one
// per website, and the events it answers.
type firewallBroker struct {
	*sitesBroker
	mu      sync.Mutex
	server  hostaccounts.Firewall
	sites   map[string]hostaccounts.SiteFirewall
	asked   []hostaccounts.FirewallInput
	siteIn  []hostaccounts.SiteFirewallInput
	actors  []string
	events  hostaccounts.FirewallEvents
	eventOf []string // the website each events read was for, "" for all
}

func (b *firewallBroker) Firewall(context.Context) (hostaccounts.Firewall, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.server, nil
}

func (b *firewallBroker) SetFirewall(_ context.Context, in hostaccounts.FirewallInput, actor string) (hostaccounts.Firewall, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked, b.actors = append(b.asked, in), append(b.actors, actor)
	if in.ExpectedRevision != b.server.Revision {
		return hostaccounts.Firewall{}, hostaccounts.ErrConflict
	}
	b.server.Enabled, b.server.Mode = *in.Enabled, in.Mode
	if in.CustomersMayChange != nil {
		b.server.CustomersMayChange = *in.CustomersMayChange
	}
	b.server.Revision++
	return b.server, nil
}

func (b *firewallBroker) FirewallEvents(context.Context) (hostaccounts.FirewallEvents, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.eventOf = append(b.eventOf, "")
	return b.events, nil
}

func (b *firewallBroker) SiteFirewall(_ context.Context, id string) (hostaccounts.SiteFirewall, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f, ok := b.sites[id]
	if !ok {
		f = hostaccounts.SiteFirewall{RulesOff: []int{}, Revision: 1}
	}
	return f, nil
}

func (b *firewallBroker) SetSiteFirewall(_ context.Context, id string, in hostaccounts.SiteFirewallInput, actor string) (hostaccounts.SiteFirewall, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.siteIn, b.actors = append(b.siteIn, in), append(b.actors, actor)
	f := hostaccounts.SiteFirewall{Off: *in.Off, RulesOff: slices.Sorted(slices.Values(in.RulesOff)), WordPress: *in.WordPress, Revision: in.ExpectedRevision + 1}
	b.sites[id] = f
	return f, nil
}

func (b *firewallBroker) SiteFirewallEvents(_ context.Context, id string) (hostaccounts.FirewallEvents, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.eventOf = append(b.eventOf, id)
	return b.events, nil
}

func firewallFixture(t *testing.T) (siteFixture, *firewallBroker, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	b := &firewallBroker{sitesBroker: broker, sites: map[string]hostaccounts.SiteFirewall{},
		server: hostaccounts.Firewall{Offered: true, Ready: true, Mode: "detect", RuleSet: hostaccounts.FirewallRuleSet, CustomersMayChange: true, Revision: 1}}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, b, site
}

func decodeAs[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("answer %d: %s", w.Code, w.Body)
	}
	return out
}

func TestFirewallServerSettingFromThePanel(t *testing.T) {
	f, b, site := firewallFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	got := decodeAs[FirewallReport](t, websiteRequest(f.handler, "GET", firewallPath, nil, cookie, ""))
	if got.Enabled || got.Mode != "detect" || got.Revision != 1 || !got.Offered {
		t.Fatalf("%+v", got)
	}
	got = decodeAs[FirewallReport](t, websiteRequest(f.handler, "POST", firewallPath, map[string]any{"enabled": true, "mode": "block", "expected_revision": 1}, cookie, csrf))
	if !got.Enabled || got.Mode != "block" || got.Revision != 2 {
		t.Fatalf("%+v", got)
	}
	// Turning it on names the WordPress websites, for their exclusions.
	if len(b.asked) != 1 || !slices.Equal(b.asked[0].WordPressSites, []string{site.AccountID}) || b.asked[0].Reason != firewallReason || b.actors[0] != "local-operator" {
		t.Fatalf("asked %+v by %v", b.asked, b.actors)
	}
	for name, body := range map[string]any{
		"a mode of no list": map[string]any{"enabled": true, "mode": "On", "expected_revision": 2},
		"no revision":       map[string]any{"enabled": true, "mode": "block", "expected_revision": 0},
		"a switch as text":  map[string]any{"enabled": "yes", "mode": "block", "expected_revision": 2},
		"an unknown field":  map[string]any{"enabled": true, "mode": "block", "expected_revision": 2, "paranoia": 4},
	} {
		if w := websiteRequest(f.handler, "POST", firewallPath, body, cookie, csrf); w.Code != 422 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if w := websiteRequest(f.handler, "POST", firewallPath, map[string]any{"enabled": false, "mode": "block", "expected_revision": 1}, cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), "Reload the page") {
		t.Fatalf("stale: %d %s", w.Code, w.Body)
	}
	if len(b.asked) != 2 {
		t.Fatalf("a refused form reached the Panel helper: %+v", b.asked)
	}
}

func TestFirewallWebsiteSettingFromThePanel(t *testing.T) {
	f, b, site := firewallFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	got := decodeAs[SiteFirewallReport](t, websiteRequest(f.handler, "GET", sitePath(site, "firewall"), nil, cookie, ""))
	if got.Off || got.Revision != 1 || got.RulesOff == nil || got.ServerEnabled {
		t.Fatalf("%+v", got)
	}
	// On, with its files gone: the website's page can say so.
	b.mu.Lock()
	b.server.Enabled, b.server.Ready = true, false
	b.mu.Unlock()
	if got := decodeAs[SiteFirewallReport](t, websiteRequest(f.handler, "GET", sitePath(site, "firewall"), nil, cookie, "")); !got.ServerEnabled || got.ServerReady {
		t.Fatalf("not ready: %+v", got)
	}
	b.mu.Lock()
	b.server.Enabled, b.server.Ready = false, true
	b.mu.Unlock()
	got = decodeAs[SiteFirewallReport](t, websiteRequest(f.handler, "POST", sitePath(site, "firewall"), map[string]any{"off": false, "rules_off": []int{942100, 920420}, "wordpress": true, "expected_revision": 1}, cookie, csrf))
	if !slices.Equal(got.RulesOff, []int{920420, 942100}) || !got.WordPress || got.Revision != 2 {
		t.Fatalf("%+v", got)
	}
	// Left out, WordPress stays as it is.
	got = decodeAs[SiteFirewallReport](t, websiteRequest(f.handler, "POST", sitePath(site, "firewall"), map[string]any{"off": true, "rules_off": []int{}, "expected_revision": 2}, cookie, csrf))
	if !got.Off || !got.WordPress {
		t.Fatalf("%+v", got)
	}
	for name, rules := range map[string]any{
		"the score rule": []int{949110},
		"twice":          []int{942100, 942100},
		"as text":        []string{"942100"},
		"not a list":     942100,
		"a fraction":     []float64{942100.5},
	} {
		w := websiteRequest(f.handler, "POST", sitePath(site, "firewall"), map[string]any{"off": false, "rules_off": rules, "expected_revision": 3}, cookie, csrf)
		if w.Code != 422 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if len(b.siteIn) != 2 || b.siteIn[1].Reason != siteFirewallWhy {
		t.Fatalf("asked %+v", b.siteIn)
	}
}

func TestFirewallEventsNameTheWebsite(t *testing.T) {
	f, b, site := firewallFixture(t)
	cookie, _ := websiteSignIn(t, f)
	at := time.Date(2027, 1, 1, 11, 0, 0, 0, time.UTC)
	b.events = hostaccounts.FirewallEvents{Items: []hostaccounts.FirewallEvent{
		{At: at, Host: "www." + site.Domain, Address: "198.51.100.7", Method: "POST", URI: "/wp-login.php", Status: 403, ID: "1.2",
			Rules: []hostaccounts.FirewallRule{{ID: 949110, Message: "Inbound Anomaly Score Exceeded (Total Score: 5)"}, {ID: 942100, Message: "SQL Injection Attack Detected via libinjection", Data: "Matched Data: s&sos"}}},
		{At: at, Host: "elsewhere.test", Address: "198.51.100.8", Method: "GET", URI: "/", Status: 200, Detected: true, ID: "1.3", Rules: []hostaccounts.FirewallRule{{ID: 930100, Message: "Path Traversal Attack (/../ or /.../)"}}},
		{At: at, Host: site.Domain, Address: "198.51.100.9", Detected: true, ID: "1.4", Rules: []hostaccounts.FirewallRule{}, Summary: true},
	}}
	got := decodeAs[FirewallEventsReport](t, websiteRequest(f.handler, "GET", firewallEventsPath, nil, cookie, ""))
	if len(got.Items) != 3 {
		t.Fatalf("%+v", got)
	}
	first := got.Items[0]
	if first.Website != site.Domain || first.AccountID != site.AccountID || !first.Blocked || first.RuleID != 942100 || first.Message != "SQL Injection Attack Detected via libinjection" || len(first.Rules) != 2 || first.Rules[1].Matched == "" {
		t.Fatalf("first %+v", first)
	}
	if second := got.Items[1]; second.Website != "" || second.Blocked || second.RuleID != 930100 {
		t.Fatalf("second %+v", second)
	}
	// Too many matches: no rule, no status, said so.
	if third := got.Items[2]; !third.Summary || third.RuleID != 0 || third.Status != 0 || len(third.Rules) != 0 || third.Website != site.Domain {
		t.Fatalf("third %+v", third)
	}
}

// A customer reaches its own website's firewall only, and never the
// server's setting or every website's matched requests.
func TestFirewallForACustomer(t *testing.T) {
	f, b, site := firewallFixture(t)
	admin, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, admin, adminCSRF, "anna", loopback(f), site.AccountID)
	got := decodeAs[SiteFirewallReport](t, websiteRequest(f.handler, "POST", sitePath(site, "firewall"), map[string]any{"off": false, "rules_off": []int{941100}, "expected_revision": 1}, cookie, csrf))
	if !slices.Equal(got.RulesOff, []int{941100}) || b.actors[0] != "customer:anna" {
		t.Fatalf("%+v by %v", got, b.actors)
	}
	if w := websiteRequest(f.handler, "GET", sitePath(site, "firewall/events"), nil, cookie, ""); w.Code != 200 || !slices.Equal(b.eventOf, []string{site.AccountID}) {
		t.Fatalf("own events: %d %s %v", w.Code, w.Body, b.eventOf)
	}
	for _, c := range []struct{ method, path string }{{"GET", firewallPath}, {"POST", firewallPath}, {"GET", firewallEventsPath}} {
		if w := websiteRequest(f.handler, c.method, c.path, map[string]any{"enabled": false, "mode": "detect", "expected_revision": 1}, cookie, csrf); w.Code != 403 {
			t.Errorf("%s %s: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	other := Website{AccountID: strings.Repeat("e", 32)}
	for _, method := range []string{"GET", "POST"} {
		if w := websiteRequest(f.handler, method, sitePath(other, "firewall"), map[string]any{"off": true, "rules_off": []int{}, "expected_revision": 1}, cookie, csrf); w.Code != 404 {
			t.Errorf("%s of another's website: %d", method, w.Code)
		}
	}
	if len(b.asked) != 0 || len(b.siteIn) != 1 || len(b.eventOf) != 1 {
		t.Fatalf("the Panel helper was asked %+v %+v %v", b.asked, b.siteIn, b.eventOf)
	}
}

// The admin's setting "Customers may change the firewall on their
// websites": off, a customer reads the setting and the events but changes
// nothing, with a plain 403; the admin still changes it.
func TestFirewallCustomersLocked(t *testing.T) {
	f, b, site := firewallFixture(t)
	admin, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, admin, adminCSRF, "anna", loopback(f), site.AccountID)
	if got := decodeAs[SiteFirewallReport](t, websiteRequest(f.handler, "GET", sitePath(site, "firewall"), nil, cookie, "")); !got.CanChange {
		t.Fatalf("customers may change it by default: %+v", got)
	}
	server := decodeAs[FirewallReport](t, websiteRequest(f.handler, "POST", firewallPath, map[string]any{"enabled": false, "mode": "detect", "customers_may_change": false, "expected_revision": 1}, admin, adminCSRF))
	if server.CustomersMayChange || b.asked[0].CustomersMayChange == nil || *b.asked[0].CustomersMayChange {
		t.Fatalf("locked: %+v %+v", server, b.asked)
	}
	if got := decodeAs[SiteFirewallReport](t, websiteRequest(f.handler, "GET", sitePath(site, "firewall"), nil, cookie, "")); got.CanChange {
		t.Fatalf("the customer's report: %+v", got)
	}
	w := websiteRequest(f.handler, "POST", sitePath(site, "firewall"), map[string]any{"off": true, "rules_off": []int{}, "expected_revision": 1}, cookie, csrf)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "Only an admin of this server can change the firewall on a website now, so nothing was changed.") || len(b.siteIn) != 0 {
		t.Fatalf("a customer's change: %d %s %+v", w.Code, w.Body, b.siteIn)
	}
	if w := websiteRequest(f.handler, "GET", sitePath(site, "firewall/events"), nil, cookie, ""); w.Code != 200 {
		t.Fatalf("the customer's events: %d %s", w.Code, w.Body)
	}
	// The admin: always.
	if got := decodeAs[SiteFirewallReport](t, websiteRequest(f.handler, "GET", sitePath(site, "firewall"), nil, admin, "")); !got.CanChange {
		t.Fatalf("the admin's report: %+v", got)
	}
	if got := decodeAs[SiteFirewallReport](t, websiteRequest(f.handler, "POST", sitePath(site, "firewall"), map[string]any{"off": true, "rules_off": []int{}, "expected_revision": 1}, admin, adminCSRF)); !got.Off || len(b.siteIn) != 1 {
		t.Fatalf("the admin's change: %+v", got)
	}
	// Left out, the setting stays as it is; turned on again, the customer
	// may change it.
	decodeAs[FirewallReport](t, websiteRequest(f.handler, "POST", firewallPath, map[string]any{"enabled": false, "mode": "block", "expected_revision": 2}, admin, adminCSRF))
	if b.asked[1].CustomersMayChange != nil || b.server.CustomersMayChange {
		t.Fatalf("left out: %+v", b.asked[1])
	}
	decodeAs[FirewallReport](t, websiteRequest(f.handler, "POST", firewallPath, map[string]any{"enabled": false, "mode": "block", "customers_may_change": true, "expected_revision": 3}, admin, adminCSRF))
	if got := decodeAs[SiteFirewallReport](t, websiteRequest(f.handler, "POST", sitePath(site, "firewall"), map[string]any{"off": false, "rules_off": []int{}, "expected_revision": 2}, cookie, csrf)); got.Off || !got.CanChange {
		t.Fatalf("unlocked: %+v", got)
	}
}
