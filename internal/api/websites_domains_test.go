package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/acme"
	"sifruno/internal/hostaccounts"
)

// domainsBroker adds the domains operation to sitesBroker, keeping each
// account's set as the broker would and its summary on the listed account.
type domainsBroker struct {
	*sitesBroker
	mu   sync.Mutex
	sets map[string]hostaccounts.SiteDomains
	// readErr fails the read of a site's set.
	readErr error
	// webmailHost is the name the broker keeps for webmail.
	webmailHost string
}

func (b *domainsBroker) SiteDomains(_ context.Context, id string) (hostaccounts.SiteDomainsResult, error) {
	if b.readErr != nil {
		return hostaccounts.SiteDomainsResult{}, b.readErr
	}
	accounts, _ := b.List(context.Background())
	for _, a := range accounts {
		if a.ID == id {
			b.mu.Lock()
			defer b.mu.Unlock()
			set, ok := b.sets[id]
			if !ok {
				set = hostaccounts.SiteDomains{Aliases: []string{}, Redirects: []hostaccounts.SiteRedirect{}}
			}
			return hostaccounts.SiteDomainsResult{Account: a, Domains: set}, nil
		}
	}
	return hostaccounts.SiteDomainsResult{}, hostaccounts.ErrNotFound
}

func (b *domainsBroker) SetSiteDomains(_ context.Context, id string, in hostaccounts.SiteDomainsInput, actor string) (hostaccounts.SiteDomainsResult, error) {
	accounts, _ := b.List(context.Background())
	for _, a := range accounts {
		for _, alias := range in.Aliases {
			if a.ID != id && sameHost(a, alias) {
				return hostaccounts.SiteDomainsResult{}, hostaccounts.ErrDomainTaken
			}
			if alias == b.webmailHost {
				return hostaccounts.SiteDomainsResult{}, hostaccounts.ErrMailHostName
			}
		}
	}
	set := hostaccounts.SiteDomains{Aliases: slices.Sorted(slices.Values(in.Aliases)), Redirects: slices.Clone(in.Redirects)}
	routes := []string{}
	for _, r := range set.Redirects {
		routes = append(routes, fmt.Sprintf("%s%s>%s:%d", r.Domain, r.Path, r.Target, r.Status))
	}
	call := fmt.Sprintf("domains %s aliases=%s redirects=%s rev=%d reason=%q actor=%s", id, strings.Join(set.Aliases, ","), strings.Join(routes, ","), in.ExpectedRevision, in.Reason, actor)
	a, err := b.changed(call, id, in.ExpectedRevision, func(a *hostaccounts.Account) {
		a.SiteDomains = &hostaccounts.SiteDomainsSummary{Aliases: set.Aliases, Redirects: len(set.Redirects)}
	})
	if err != nil {
		return hostaccounts.SiteDomainsResult{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sets == nil {
		b.sets = map[string]hostaccounts.SiteDomains{}
	}
	b.sets[id] = set
	return hostaccounts.SiteDomainsResult{Account: a, Domains: set}, nil
}

// SetAlwaysHTTPS turns the account's PlainHTTP over as the broker does: an
// unchanged setting changes nothing, a change moves the revision.
func (b *domainsBroker) SetAlwaysHTTPS(_ context.Context, id string, in hostaccounts.AlwaysHTTPSInput, actor string) (hostaccounts.Account, error) {
	if in.AlwaysHTTPS == nil {
		return hostaccounts.Account{}, hostaccounts.ErrInvalid
	}
	call := fmt.Sprintf("https %s always=%v rev=%d reason=%q actor=%s", id, *in.AlwaysHTTPS, in.ExpectedRevision, in.Reason, actor)
	accounts, _ := b.List(context.Background())
	for _, a := range accounts {
		if a.ID == id && a.Revision == in.ExpectedRevision && a.PlainHTTP == !*in.AlwaysHTTPS && b.changeErr == nil {
			b.sitesBroker.mu.Lock()
			b.changes = append(b.changes, call)
			b.sitesBroker.mu.Unlock()
			return a, nil
		}
	}
	return b.changed(call, id, in.ExpectedRevision, func(a *hostaccounts.Account) { a.PlainHTTP = !*in.AlwaysHTTPS })
}

type certificatesFake struct {
	mu        sync.Mutex
	refreshed []acme.Site
	waiting   map[string][]string
	copied    map[string]time.Time
	done      chan struct{}
}

func (c *certificatesFake) CopiedUntil(id string) (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	until, ok := c.copied[id]
	return until, ok
}

func (c *certificatesFake) Refresh(_ context.Context, s acme.Site) error {
	c.mu.Lock()
	c.refreshed = append(c.refreshed, s)
	c.mu.Unlock()
	c.done <- struct{}{}
	return nil
}

func (c *certificatesFake) Waiting(id string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.waiting[id]
}

func (c *certificatesFake) last(t *testing.T) acme.Site {
	t.Helper()
	select {
	case <-c.done:
	case <-time.After(5 * time.Second):
		t.Fatal("no certificate refresh after a domain change")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.refreshed[len(c.refreshed)-1]
}

func domainsFixture(t *testing.T) (siteFixture, *domainsBroker, *certificatesFake, Website, Website) {
	t.Helper()
	return domainsFixtureAt(t, "")
}

// domainsFixtureAt is domainsFixture with the panel's --dns-ip set to
// address.
func domainsFixtureAt(t *testing.T, address string) (siteFixture, *domainsBroker, *certificatesFake, Website, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	other := makeSite(t, runner, "other.example", "8.3")
	d := &domainsBroker{sitesBroker: broker}
	certs := &certificatesFake{waiting: map[string][]string{}, done: make(chan struct{}, 10)}
	f.handler = New(Options{Operator: f.manager, Accounts: d, Wizard: runner, Certificates: certs, PanelHosts: []string{"panel.example.org"}, ServerAddress: address, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	broker.mu.Lock()
	broker.changes = nil
	otherAccount := broker.accounts[1]
	broker.mu.Unlock()
	return f, d, certs, site, website(otherAccount, other, nil)
}

func TestWebsiteDomainAddAndRemove(t *testing.T) {
	f, broker, certs, site, other := domainsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	post := func(action string, body map[string]any) WebsiteDetail {
		t.Helper()
		return decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, action), body, cookie, csrf))
	}
	got := post("domain-add", map[string]any{"domain": " WWW.Example.com ", "expected_revision": site.Revision})
	if len(got.Aliases) != 1 || got.Aliases[0] != (WebsiteDomain{Name: "www.example.com", HTTPS: "pending"}) || got.Revision != site.Revision+1 || len(got.Redirects) != 0 {
		t.Fatalf("after adding %+v", got)
	}
	want := fmt.Sprintf(`domains %s aliases=www.example.com redirects= rev=%d reason="Domain www.example.com added on the website's page" actor=local-operator`, site.AccountID, site.Revision)
	if !slices.Equal(broker.changes, []string{want}) {
		t.Fatalf("broker changes %q", broker.changes)
	}
	// HTTPS for the new set is asked for in the background.
	if s := certs.last(t); s.AccountID != site.AccountID || s.Domain != "example.com" || !slices.Equal(s.Aliases, []string{"www.example.com"}) || s.Revision != got.Revision || !s.Active {
		t.Fatalf("refresh %+v", s)
	}
	site = got.Website

	// The list and the read show the aliases, with what covers each.
	broker.change(site.AccountID, func(a *hostaccounts.Account) {
		a.Certificate = hostaccounts.CertificateState{NotAfter: 1803311049, Fingerprint: strings.Repeat("ab", 32), Names: "example.com,www.example.com"}
	})
	got = post("domain-add", map[string]any{"domain": "nodns.example.com", "expected_revision": site.Revision})
	certs.last(t)
	certs.mu.Lock()
	certs.waiting[site.AccountID] = []string{"nodns.example.com"}
	certs.mu.Unlock()
	sites := decodeSites(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, "").Body.Bytes())
	i := slices.IndexFunc(sites, func(s Website) bool { return s.AccountID == site.AccountID })
	if i < 0 || !slices.Equal(sites[i].Aliases, []WebsiteDomain{{Name: "nodns.example.com", HTTPS: "waiting_for_dns"}, {Name: "www.example.com", HTTPS: "on"}}) || sites[i].RedirectCount != 0 {
		t.Fatalf("listed %+v", sites)
	}
	site = got.Website

	// Refused by the panel, before the broker is asked to change anything.
	before := len(broker.changes)
	for name, tc := range map[string]struct {
		domain string
		status int
		detail string
	}{
		"not a domain":        {"not a domain", 422, domainForm},
		"one label":           {"localhost", 422, domainForm},
		"an IP address":       {"192.0.2.1", 422, domainForm},
		"a wildcard":          {"*.example.com", 422, domainForm},
		"www.www":             {"www.www.example.com", 422, domainForm},
		"a newline":           {"shop.example.com\nlistener x {", 422, domainForm},
		"the main domain":     {"example.com", 422, "example.com is already this website's main domain."},
		"already an alias":    {"www.example.com", 422, "www.example.com is already a domain of this website."},
		"the panel's address": {"panel.example.org", 422, panelHostTaken},
		"the panel's www":     {"www.panel.example.org", 422, panelHostTaken},
	} {
		w := websiteRequest(f.handler, "POST", sitePath(site, "domain-add"), map[string]any{"domain": tc.domain, "expected_revision": site.Revision}, cookie, csrf)
		if w.Code != tc.status || problemDetail(t, w) != tc.detail {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if len(broker.changes) != before {
		t.Fatalf("a refusal reached the broker: %q", broker.changes[before:])
	}
	// Another website's domain, or its www. form: the broker refuses, and
	// the panel names the site that has it.
	for taken, detail := range map[string]string{
		"other.example":     "other.example already belongs to another website on this server. A domain can belong to one website only: remove it there first.",
		"www.other.example": "www.other.example already belongs to another website on this server, other.example. A domain can belong to one website only: remove it there first.",
	} {
		w := websiteRequest(f.handler, "POST", sitePath(site, "domain-add"), map[string]any{"domain": taken, "expected_revision": site.Revision}, cookie, csrf)
		if w.Code != 409 || problemDetail(t, w) != detail || !strings.HasPrefix(problemTechnical(t, w), "account service: ") {
			t.Errorf("%s: %d %s", taken, w.Code, w.Body.String())
		}
	}
	_ = other
	// The mail server's name, which this panel was not told and the broker
	// was.
	broker.webmailHost = "mail.example.org"
	w := websiteRequest(f.handler, "POST", sitePath(site, "domain-add"), map[string]any{"domain": "mail.example.org", "expected_revision": site.Revision}, cookie, csrf)
	if w.Code != 422 || problemDetail(t, w) != panelHostTaken {
		t.Errorf("the mail server's name: %d %s", w.Code, w.Body.String())
	}
	// A stale page changes nothing.
	w = websiteRequest(f.handler, "POST", sitePath(site, "domain-add"), map[string]any{"domain": "shop.example.com", "expected_revision": site.Revision - 1}, cookie, csrf)
	if w.Code != 409 || problemDetail(t, w) != websiteStale {
		t.Fatalf("stale: %d %s", w.Code, w.Body.String())
	}

	// Removing a domain takes its whole-domain redirect with it.
	got = post("redirect-add", map[string]any{"from": "www.example.com", "to": "https://example.com/", "status": 301, "expected_revision": site.Revision})
	if !slices.Equal(got.Redirects, []WebsiteRedirect{{From: "www.example.com", To: "https://example.com", Status: 301}}) || got.RedirectCount != 1 {
		t.Fatalf("domain redirect %+v", got.Redirects)
	}
	site = got.Website
	got = post("domain-remove", map[string]any{"domain": "www.example.com", "expected_revision": site.Revision})
	if !slices.Equal(got.Aliases, []WebsiteDomain{{Name: "nodns.example.com", HTTPS: "waiting_for_dns"}}) || len(got.Redirects) != 0 || got.RedirectCount != 0 {
		t.Fatalf("after removing %+v", got)
	}
	certs.last(t)
	site = got.Website
	for name, tc := range map[string]struct {
		domain string
		status int
		detail string
	}{
		// The main domain goes only with the website, which the admin
		// deletes: the reason says so without telling a customer to.
		"the main domain":    {"example.com", 422, mainDomainKept("example.com")},
		"not a domain of it": {"www.example.com", 409, "www.example.com is not a domain of this website. Reload the page to see its domains."},
		"another's domain":   {"other.example", 409, "other.example is not a domain of this website. Reload the page to see its domains."},
	} {
		w := websiteRequest(f.handler, "POST", sitePath(site, "domain-remove"), map[string]any{"domain": tc.domain, "expected_revision": site.Revision}, cookie, csrf)
		if w.Code != tc.status || problemDetail(t, w) != tc.detail {
			t.Errorf("remove %s: %d %s", name, w.Code, w.Body.String())
		}
	}
}

func TestWebsiteRedirects(t *testing.T) {
	f, broker, certs, site, _ := domainsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	post := func(action string, body map[string]any) WebsiteDetail {
		t.Helper()
		return decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, action), body, cookie, csrf))
	}
	got := post("domain-add", map[string]any{"domain": "www.example.com", "expected_revision": site.Revision})
	certs.last(t)
	site = got.Website
	got = post("redirect-add", map[string]any{"from": "/old-page", "to": "https://example.com/new-page?from=old&x=1", "status": 301, "expected_revision": site.Revision})
	if !slices.Equal(got.Redirects, []WebsiteRedirect{{From: "/old-page", To: "https://example.com/new-page?from=old&x=1", Status: 301}}) {
		t.Fatalf("path redirect %+v", got.Redirects)
	}
	site = got.Website
	// A redirect needs no new certificate.
	select {
	case <-certs.done:
		t.Fatal("a redirect asked for a certificate")
	default:
	}
	got = post("redirect-add", map[string]any{"from": "www.example.com", "to": "https://example.com", "status": 302, "expected_revision": site.Revision})
	site = got.Website
	if len(got.Redirects) != 2 {
		t.Fatalf("redirects %+v", got.Redirects)
	}
	// The site's read lists them; the list counts them.
	one := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, ""))
	if len(one.Redirects) != 2 || one.RedirectCount != 2 {
		t.Fatalf("read %+v", one)
	}
	broker.readErr = hostaccounts.ErrUnavailable
	one = decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, ""))
	if len(one.Redirects) != 0 || one.RedirectCount != 2 {
		t.Fatalf("read without the broker's redirects %+v", one)
	}
	broker.readErr = nil

	before := len(broker.changes)
	for name, tc := range map[string]struct {
		from, to string
		status   any
		code     int
		detail   string
	}{
		"a newline in the address": {"/a", "https://example.com/\nRewriteRule .* - [F]", 301, 422, redirectTargetForm},
		"flags in the address":     {"/a", "https://example.com/ [R=302,L]", 301, 422, redirectTargetForm},
		"a back-reference":         {"/a", "https://example.com/$1", 301, 422, redirectTargetForm},
		"a server variable":        {"/a", "https://example.com/%{HTTP_COOKIE}", 301, 422, redirectTargetForm},
		"the end of the rules":     {"/a", "https://example.com/\n  END_rules\n}", 301, 422, redirectTargetForm},
		"a javascript address":     {"/a", "javascript:alert(1)", 301, 422, redirectTargetForm},
		"a relative address":       {"/a", "/b", 301, 422, redirectTargetForm},
		"a quote":                  {"/a", `https://example.com/"x`, 301, 422, redirectTargetForm},
		"a pattern as the path":    {"/a.*", "https://example.org/", 301, 422, redirectPathForm},
		"a space in the path":      {"/a b", "https://example.org/", 301, 422, redirectPathForm},
		"the challenge path":       {"/.well-known/acme-challenge/x", "https://example.org/", 301, 422, redirectPathForm},
		"a newline in the path":    {"/a\nRewriteRule", "https://example.org/", 301, 422, redirectPathForm},
		"a path twice":             {"/old-page", "https://example.org/", 301, 422, "There is already a redirect from /old-page. Remove it first to change where it goes."},
		"a domain with a path":     {"example.com", "https://example.org/start", 301, 422, redirectDomainTo},
		"a domain twice":           {"www.example.com", "https://example.org", 301, 422, "www.example.com is already redirected. Remove that redirect first to change where it goes."},
		"a domain not of the site": {"other.example", "https://example.org", 301, 422, "other.example is not a path or a domain of this website. A path starts with /; to redirect another domain, add it to the website first."},
		"a loop":                   {"example.com", "https://www.example.com", 301, 422, redirectLoop},
		"to the same path":         {"/a", "https://www.example.com/a", 301, 422, redirectLoop},
		"status 307":               {"/a", "https://example.org/", 307, 422, "status must be 301 (moved for good) or 302 (moved for now)."},
		"status as text":           {"/a", "https://example.org/", "301", 422, "status must be a whole number."},
	} {
		w := websiteRequest(f.handler, "POST", sitePath(site, "redirect-add"), map[string]any{"from": tc.from, "to": tc.to, "status": tc.status, "expected_revision": site.Revision}, cookie, csrf)
		if w.Code != tc.code || problemDetail(t, w) != tc.detail {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	// Keys the form does not use are refused before anything is read.
	w := websiteRequest(f.handler, "POST", sitePath(site, "redirect-add"), map[string]any{"from": "/a", "to": "https://example.org/", "status": 301, "flags": "L", "expected_revision": site.Revision}, cookie, csrf)
	if w.Code != 422 || !strings.Contains(problemDetail(t, w), "Send only from, to, status and expected_revision") {
		t.Fatalf("extra key: %d %s", w.Code, w.Body.String())
	}
	if len(broker.changes) != before {
		t.Fatalf("a refusal reached the broker: %q", broker.changes[before:])
	}

	got = post("redirect-remove", map[string]any{"from": "/old-page", "expected_revision": site.Revision})
	if !slices.Equal(got.Redirects, []WebsiteRedirect{{From: "www.example.com", To: "https://example.com", Status: 302}}) {
		t.Fatalf("after removing %+v", got.Redirects)
	}
	site = got.Website
	w = websiteRequest(f.handler, "POST", sitePath(site, "redirect-remove"), map[string]any{"from": "/old-page", "expected_revision": site.Revision}, cookie, csrf)
	if w.Code != 409 || problemDetail(t, w) != "This website has no redirect from /old-page. Reload the page to see its redirects." {
		t.Fatalf("removing twice: %d %s", w.Code, w.Body.String())
	}

	// A suspended site keeps its domains and redirects as they are. The
	// reason hands resuming to the admin's side; the admin's own step, the
	// Settings tab, is under Technical details.
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "suspended" })
	w = websiteRequest(f.handler, "POST", sitePath(site, "redirect-add"), map[string]any{"from": "/b", "to": "https://example.org/", "status": 301, "expected_revision": site.Revision}, cookie, csrf)
	if w.Code != 409 || problemDetail(t, w) != domainsNotActive || !strings.Contains(problemTechnical(t, w), "Settings tab") {
		t.Fatalf("suspended: %d %s", w.Code, w.Body.String())
	}
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "recovery_required" })
	w = websiteRequest(f.handler, "POST", sitePath(site, "redirect-add"), map[string]any{"from": "/b", "to": "https://example.org/", "status": 301, "expected_revision": site.Revision}, cookie, csrf)
	if w.Code != 503 || problemDetail(t, w) != websiteRecovery || !strings.Contains(problemTechnical(t, w), "journalctl -u sifruno-broker") {
		t.Fatalf("recovery required: %d %s", w.Code, w.Body.String())
	}
	// The broker's config test is the judge: a refusal is a plain error.
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "active" })
	broker.changeErr = hostaccounts.ErrWebRejected
	w = websiteRequest(f.handler, "POST", sitePath(site, "redirect-add"), map[string]any{"from": "/b", "to": "https://example.org/", "status": 301, "expected_revision": site.Revision}, cookie, csrf)
	if w.Code != 422 || !strings.HasPrefix(problemDetail(t, w), "The web server's configuration test failed with this change, so nothing changed.") {
		t.Fatalf("rejected: %d %s", w.Code, w.Body.String())
	}
}

// Without the domains operation the routes say so, and change nothing.
// The site's page says where its certificate came from while it is the one
// copied from the old server when the site moved here, and nothing once
// another is installed.
func TestWebsiteSaysTheCertificateWasCopied(t *testing.T) {
	f, broker, certs, site, _ := domainsFixture(t)
	cookie, _ := websiteSignIn(t, f)
	read := func() WebsiteDetail {
		t.Helper()
		return decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, ""))
	}
	until := time.Unix(1803311049, 0)
	broker.change(site.AccountID, func(a *hostaccounts.Account) {
		a.Certificate = hostaccounts.CertificateState{NotAfter: until.Unix(), Fingerprint: strings.Repeat("ab", 32), Names: "example.com,mail.example.com,www.example.com"}
	})
	if got := read(); got.HTTPS.Source != "" {
		t.Fatalf("a certificate the panel does not know as copied: %+v", got.HTTPS)
	}
	certs.mu.Lock()
	certs.copied = map[string]time.Time{site.AccountID: until}
	certs.mu.Unlock()
	if got := read(); got.HTTPS != (WebsiteHTTPS{On: true, NotAfter: "2027-02-22T15:44:09Z", Source: "copied"}) {
		t.Fatalf("copied: %+v", got.HTTPS)
	}
	// Another certificate is installed since: it is not the copied one.
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.Certificate.NotAfter = until.Unix() + 86400 })
	if got := read(); got.HTTPS.Source != "" {
		t.Fatalf("another certificate: %+v", got.HTTPS)
	}
}

// A website on temporary https is not on https: the page says so apart from
// "on".
func TestWebsiteSaysItsHTTPSIsTemporary(t *testing.T) {
	f, broker, _, site, _ := domainsFixture(t)
	cookie, _ := websiteSignIn(t, f)
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.TemporaryHTTPS = true })
	got := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, ""))
	if got.HTTPS != (WebsiteHTTPS{Temporary: true}) {
		t.Fatalf("temporary: %+v", got.HTTPS)
	}
}

func TestWebsiteDomainsNeedTheOperation(t *testing.T) {
	f, _, broker, _, site := actionsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "POST", sitePath(site, "domain-add"), map[string]any{"domain": "www.example.com", "expected_revision": site.Revision}, cookie, csrf)
	// The reason in plain words; the admin's step, to update and restart
	// the account service, under Technical details.
	if w.Code != 503 || problemDetail(t, w) != domainsNotSetUp || !strings.Contains(problemTechnical(t, w), "restart the account service") || len(broker.changes) != 0 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	// Without a session nothing is read.
	w = websiteRequest(f.handler, "POST", sitePath(site, "domain-add"), map[string]any{"domain": "www.example.com", "expected_revision": site.Revision}, nil, "")
	if w.Code != 401 {
		t.Fatalf("no session: %d", w.Code)
	}
}

// "Always use HTTPS" on the site's page: on by default, turned off and on
// again through the account service, and refused before the broker is
// asked when the request or the site is not right.
func TestWebsiteAlwaysHTTPS(t *testing.T) {
	f, broker, _, site, _ := domainsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	set := func(body any) *httptest.ResponseRecorder {
		t.Helper()
		return websiteRequest(f.handler, "POST", sitePath(site, "always-https"), body, cookie, csrf)
	}
	read := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, ""))
	if !read.AlwaysHTTPS || read.HTTPS.On {
		t.Fatalf("a new site without a certificate: %+v", read.Website)
	}

	// Off, then on again; each is the broker's change, at the page's revision.
	got := decodeDetail(t, set(map[string]any{"always_https": false, "expected_revision": site.Revision}))
	if got.AlwaysHTTPS || got.Revision != site.Revision+1 || got.AccountID != site.AccountID {
		t.Fatalf("after turning it off %+v", got.Website)
	}
	want := fmt.Sprintf(`https %s always=false rev=%d reason="Always use HTTPS: off, set on the website's page" actor=local-operator`, site.AccountID, site.Revision)
	if !slices.Equal(broker.changes, []string{want}) {
		t.Fatalf("broker changes %q", broker.changes)
	}
	sites := decodeSites(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, "").Body.Bytes())
	if i := slices.IndexFunc(sites, func(s Website) bool { return s.AccountID == site.AccountID }); i < 0 || sites[i].AlwaysHTTPS {
		t.Fatalf("listed %+v", sites)
	}
	site = got.Website
	// It is kept without a certificate too; the page says when it applies.
	got = decodeDetail(t, set(map[string]any{"always_https": true, "expected_revision": site.Revision}))
	if !got.AlwaysHTTPS || got.Revision != site.Revision+1 {
		t.Fatalf("after turning it on %+v", got.Website)
	}
	if last := broker.changes[len(broker.changes)-1]; !strings.Contains(last, `always=true`) || !strings.Contains(last, `reason="Always use HTTPS: on, set on the website's page"`) {
		t.Fatalf("broker change %q", last)
	}
	site = got.Website
	// An unchanged setting is the broker's to answer: nothing moves.
	got = decodeDetail(t, set(map[string]any{"always_https": true, "expected_revision": site.Revision}))
	if !got.AlwaysHTTPS || got.Revision != site.Revision {
		t.Fatalf("unchanged %+v", got.Website)
	}

	// Refused by the panel, before the broker is asked.
	before := len(broker.changes)
	only := "The request has a field this form does not use. Send only always_https and expected_revision."
	for name, tc := range map[string]struct {
		body   string
		code   int
		detail string
	}{
		"text, not true or false": {`{"always_https":"false","expected_revision":REV}`, 422, alwaysHTTPSForm},
		"a number":                {`{"always_https":0,"expected_revision":REV}`, 422, alwaysHTTPSForm},
		"null":                    {`{"always_https":null,"expected_revision":REV}`, 422, alwaysHTTPSForm},
		"left out":                {`{"expected_revision":REV}`, 422, alwaysHTTPSForm},
		"another key":             {`{"always_https":false,"expected_revision":REV,"reason":"x"}`, 422, only},
		"a key in another case":   {`{"Always_HTTPS":false,"expected_revision":REV}`, 422, only},
		"a key twice":             {`{"always_https":false,"always_https":true,"expected_revision":REV}`, 422, "The request has the field always_https more than once."},
		"no revision":             {`{"always_https":false,"expected_revision":0}`, 422, websiteNoRevision},
		"a stale page":            {`{"always_https":false,"expected_revision":1}`, 409, websiteStale},
	} {
		w := set(strings.ReplaceAll(tc.body, "REV", fmt.Sprint(site.Revision)))
		if w.Code != tc.code || problemDetail(t, w) != tc.detail {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if len(broker.changes) != before {
		t.Fatalf("a refusal reached the broker: %q", broker.changes[before:])
	}

	// A suspended site keeps its setting; one waiting for a check says so.
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "suspended" })
	if w := set(map[string]any{"always_https": false, "expected_revision": site.Revision}); w.Code != 409 || problemDetail(t, w) != alwaysHTTPSNotActive || !strings.Contains(problemTechnical(t, w), "Settings tab") {
		t.Fatalf("suspended: %d %s", w.Code, w.Body.String())
	}
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "recovery_required" })
	if w := set(map[string]any{"always_https": false, "expected_revision": site.Revision}); w.Code != 503 || problemDetail(t, w) != websiteRecovery || !strings.Contains(problemTechnical(t, w), "journalctl -u sifruno-broker") {
		t.Fatalf("recovery required: %d %s", w.Code, w.Body.String())
	}
	if len(broker.changes) != before {
		t.Fatalf("a refusal reached the broker: %q", broker.changes[before:])
	}
	// The broker's config test is the judge: a refusal is a plain error.
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "active" })
	broker.changeErr = hostaccounts.ErrWebRejected
	w := set(map[string]any{"always_https": false, "expected_revision": site.Revision})
	if w.Code != 422 || !strings.HasPrefix(problemDetail(t, w), "The web server's configuration test failed with this change, so nothing changed.") || !strings.HasPrefix(problemTechnical(t, w), "account service: ") {
		t.Fatalf("rejected: %d %s", w.Code, w.Body.String())
	}
	broker.changeErr = hostaccounts.ErrConflict
	if w := set(map[string]any{"always_https": false, "expected_revision": site.Revision}); w.Code != 409 || problemDetail(t, w) != websiteBusy {
		t.Fatalf("busy: %d %s", w.Code, w.Body.String())
	}
}

// accessBroker adds the access-rules read to domainsBroker.
type accessBroker struct {
	*domainsBroker
	rules hostaccounts.SiteAccessRules
	err   error
}

func (b *accessBroker) SiteAccessRules(_ context.Context, id string) (hostaccounts.SiteAccessRules, error) {
	return b.rules, b.err
}

// TestWebsiteReadShowsItsAccessRules: the site's page reads the access
// rules its .htaccess files give it, and leaves them out when the account
// service has not checked the site or does not answer; a change's answer
// carries them too.
func TestWebsiteReadShowsItsAccessRules(t *testing.T) {
	f, runner, broker, _, site := actionsFixture(t)
	b := &accessBroker{domainsBroker: &domainsBroker{sitesBroker: broker}}
	certs := &certificatesFake{waiting: map[string][]string{}, done: make(chan struct{}, 10)}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, Certificates: certs, PanelHosts: []string{"panel.example.org"}, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, csrf := websiteSignIn(t, f)
	read := func() WebsiteDetail {
		return decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, ""))
	}
	if got := read(); got.AccessRules != nil {
		t.Fatalf("before a check %+v", got.AccessRules)
	}
	b.rules = hostaccounts.SiteAccessRules{
		ChangedAt:  time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC),
		Applied:    []hostaccounts.MigrationFolder{{File: "public_html/wp-content/plugins/akismet/.htaccess", Path: "/wp-content/plugins/akismet/", Rule: "closed to everyone (403)"}},
		NotApplied: []hostaccounts.AccessNote{{File: "public_html/wp-content/plugins/odd/.htaccess", Line: 2, Directive: "Frobnicate on", Reason: "a directive this panel does not know"}},
	}
	got := read()
	want := &WebsiteAccessRules{
		ChangedAt:  "2026-12-02T10:00:00Z",
		Applied:    []WebsiteAccessRule{{File: "public_html/wp-content/plugins/akismet/.htaccess", Path: "/wp-content/plugins/akismet/", Rule: "closed to everyone (403)"}},
		NotApplied: []WebsiteAccessNote{{File: "public_html/wp-content/plugins/odd/.htaccess", Line: 2, Directive: "Frobnicate on", Reason: "a directive this panel does not know"}},
	}
	if !reflect.DeepEqual(got.AccessRules, want) {
		t.Fatalf("read %+v", got.AccessRules)
	}
	changed := decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "domain-add"), map[string]any{"domain": "www.example.com", "expected_revision": site.Revision}, cookie, csrf))
	if !reflect.DeepEqual(changed.AccessRules, want) {
		t.Fatalf("change %+v", changed.AccessRules)
	}
	b.err = hostaccounts.ErrUnavailable
	if got := read(); got.AccessRules != nil {
		t.Fatalf("without an answer %+v", got.AccessRules)
	}
}

// Without the operation the route says so, and changes nothing.
func TestWebsiteAlwaysHTTPSNeedsTheOperation(t *testing.T) {
	f, _, broker, _, site := actionsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "POST", sitePath(site, "always-https"), map[string]any{"always_https": false, "expected_revision": site.Revision}, cookie, csrf)
	if w.Code != 503 || problemDetail(t, w) != alwaysHTTPSNotSetUp || !strings.Contains(problemTechnical(t, w), "restart the account service") || len(broker.changes) != 0 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	// Without a session nothing is read.
	if w := websiteRequest(f.handler, "POST", sitePath(site, "always-https"), map[string]any{"always_https": false, "expected_revision": site.Revision}, nil, ""); w.Code != 401 {
		t.Fatalf("no session: %d", w.Code)
	}
}

// The address a website's domains point at is offered only when visitors
// can reach it: the dev default and the installer's refusals give none.
func TestWebsitePointTo(t *testing.T) {
	for _, c := range []struct{ in, kind, address string }{
		{"203.0.113.10", "A", "203.0.113.10"},
		{" 198.51.100.7 ", "A", "198.51.100.7"},
		{"::ffff:203.0.113.10", "A", "203.0.113.10"},
		{"2001:db8::10", "AAAA", "2001:db8::10"},
		{"2001:DB8:0:0::10", "AAAA", "2001:db8::10"},
		{"100.63.255.1", "A", "100.63.255.1"},
		{"100.128.0.1", "A", "100.128.0.1"},
		{"223.255.255.1", "A", "223.255.255.1"},
	} {
		got := websitePointTo(c.in)
		if got == nil || got.Type != c.kind || got.Address != c.address {
			t.Errorf("websitePointTo(%q) = %+v, want %s %s", c.in, got, c.kind, c.address)
		}
	}
	for _, in := range []string{
		"", "not-an-address", "203.0.113", "203.0.113.010",
		"127.0.0.1", "127.8.8.8", "::1", // loopback (127.0.0.1 is the dev default)
		"0.0.0.0", "::", "0.1.2.3", // unspecified, "this network"
		"10.0.0.5", "172.16.0.1", "172.31.255.254", "192.168.1.10", "fd00::1", "fc12::1", // private
		"169.254.1.1", "fe80::1", "fe80::1%eth0", // link-local, a zone
		"100.64.0.1", "100.127.255.254", // shared (carrier NAT)
		"224.0.0.1", "240.0.0.1", "255.255.255.255", "ff02::1", // multicast, reserved, broadcast
		"::ffff:10.0.0.5", "::ffff:127.0.0.1",
	} {
		if got := websitePointTo(in); got != nil {
			t.Errorf("websitePointTo(%q) = %+v, want none", in, got)
		}
	}
}

// A website's read names the record its domains need when the panel has a
// public address, for an admin and for the website's own customer, and a
// change's answer keeps it. With the dev default or another address
// visitors cannot reach, the field is left out.
func TestWebsiteReadNamesWhereItsDomainsPoint(t *testing.T) {
	for _, c := range []struct {
		address string
		want    *WebsitePointTo
	}{
		{"203.0.113.10", &WebsitePointTo{Type: "A", Address: "203.0.113.10"}},
		{"2001:db8::10", &WebsitePointTo{Type: "AAAA", Address: "2001:db8::10"}},
		{"127.0.0.1", nil},
		{"10.0.0.5", nil},
		{"0.0.0.0", nil},
		{"", nil},
	} {
		t.Run(c.address, func(t *testing.T) {
			f, _, _, site, _ := domainsFixtureAt(t, c.address)
			cookie, csrf := websiteSignIn(t, f)
			check := func(who string, w *httptest.ResponseRecorder) {
				t.Helper()
				got := decodeDetail(t, w)
				if !reflect.DeepEqual(got.PointTo, c.want) {
					t.Fatalf("%s: point_to %+v, want %+v", who, got.PointTo, c.want)
				}
				if c.want == nil && strings.Contains(w.Body.String(), `"point_to"`) {
					t.Fatalf("%s: point_to is in the answer: %s", who, w.Body.String())
				}
			}
			path := "/api/v1/websites/sites/" + site.AccountID
			check("admin", websiteRequest(f.handler, "GET", path, nil, cookie, ""))
			customer, _ := customerSession(t, f, cookie, csrf, "bakery", loopback(f), site.AccountID)
			check("customer", websiteRequest(f.handler, "GET", path, nil, customer, ""))
			check("domain change", websiteRequest(f.handler, "POST", sitePath(site, "domain-add"), map[string]any{"domain": "www.example.com", "expected_revision": site.Revision}, cookie, csrf))
		})
	}
}

// certificatesFixture is domainsFixture with or without a certificate
// manager: a server installed without --acme-email has none.
func certificatesFixture(t *testing.T, setUp bool) (siteFixture, *sitesDatabases, Website) {
	t.Helper()
	f, runner, broker, databases, site := actionsFixture(t)
	o := Options{Operator: f.manager, Accounts: &domainsBroker{sitesBroker: broker}, Wizard: runner, AllowedOrigins: []string{"http://127.0.0.1:8080"}}
	if setUp {
		o.Certificates = &certificatesFake{waiting: map[string][]string{}, done: make(chan struct{}, 10)}
	}
	f.handler = New(o)
	broker.mu.Lock()
	broker.changes = nil
	broker.mu.Unlock()
	return f, databases, site
}

// The list and the read say whether this server gets and renews websites'
// certificates, the same for every website and for a customer as for an
// admin, so a website with no other domain is told certificates are not set
// up as well as one whose aliases say off.
func TestWebsitesSayWhetherCertificatesAreSetUp(t *testing.T) {
	for _, setUp := range []bool{true, false} {
		t.Run(fmt.Sprintf("set up %t", setUp), func(t *testing.T) {
			f, databases, site := certificatesFixture(t, setUp)
			cookie, csrf := websiteSignIn(t, f)
			customer, _ := customerSession(t, f, cookie, csrf, "bakery", loopback(f), site.AccountID)
			want := fmt.Sprintf(`"certificates_set_up":%t`, setUp)
			read := func(who string, session *http.Cookie) {
				t.Helper()
				w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, session, "")
				if got := decodeDetail(t, w); got.CertificatesSetUp != setUp || !strings.Contains(w.Body.String(), want) {
					t.Fatalf("%s read: %s", who, w.Body.String())
				}
				list := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, session, "")
				sites := decodeSites(t, list.Body.Bytes())
				if len(sites) == 0 || strings.Count(list.Body.String(), want) != len(sites) {
					t.Fatalf("%s list: %s", who, list.Body.String())
				}
			}
			read("admin", cookie)
			read("customer", customer)
			// A website with no other domain says it too: aliases alone
			// cannot.
			if len(site.Aliases) != 0 {
				t.Fatalf("aliases %+v", site.Aliases)
			}

			// A change's answer is the read.
			changed := decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "domain-add"), map[string]any{"domain": "www.example.com", "expected_revision": site.Revision}, cookie, csrf))
			off := "off"
			if setUp {
				off = "pending"
			}
			if changed.CertificatesSetUp != setUp || len(changed.Aliases) != 1 || changed.Aliases[0].HTTPS != off {
				t.Fatalf("domain change %+v", changed)
			}

			// A partly deleted website, which has no hosting account left,
			// still says what this server does.
			databases.dropErr = errors.New("ERROR 1010: database directory not empty")
			if w := websiteRequest(f.handler, "POST", sitePath(site, "delete"), map[string]any{"confirm_domain": "example.com", "expected_revision": changed.Revision}, cookie, csrf); w.Code != 503 {
				t.Fatalf("delete %d: %s", w.Code, w.Body.String())
			}
			databases.dropErr = nil
			partly := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, ""))
			if partly.State != "partly_deleted" || partly.CertificatesSetUp != setUp {
				t.Fatalf("partly deleted %+v", partly)
			}
			list := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, "")
			if sites := decodeSites(t, list.Body.Bytes()); len(sites) != 1 || sites[0].State != "partly_deleted" || sites[0].CertificatesSetUp != setUp {
				t.Fatalf("list with a partly deleted website: %s", list.Body.String())
			}
		})
	}
}
