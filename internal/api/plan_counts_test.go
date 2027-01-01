package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/plans"
)

// countsBroker has email, domains and databases on one website.
type countsBroker struct {
	*emailBroker
	domains *domainsBroker
}

func (b countsBroker) SiteDomains(ctx context.Context, id string) (hostaccounts.SiteDomainsResult, error) {
	return b.domains.SiteDomains(ctx, id)
}

func (b countsBroker) SetSiteDomains(ctx context.Context, id string, in hostaccounts.SiteDomainsInput, actor string) (hostaccounts.SiteDomainsResult, error) {
	return b.domains.SetSiteDomains(ctx, id, in, actor)
}

type countsTest struct {
	siteFixture
	broker                  countsBroker
	db                      *fakeDatabases
	store                   *plans.Store
	site                    Website
	admin, customer         *http.Cookie
	adminCSRF, customerCSRF string
}

func newCountsTest(t *testing.T) countsTest {
	t.Helper()
	store, err := plans.Open(filepath.Join(realTempDir(t), "plans"))
	if err != nil {
		t.Fatal(err)
	}
	c := countsTest{db: newFakeDatabases(), store: store}
	f, email, site := emailFixtureOptions(t, nil, func(o *Options) {
		c.broker = countsBroker{o.Accounts.(*emailBroker), &domainsBroker{sitesBroker: o.Accounts.(*emailBroker).sitesBroker}}
		o.Accounts, o.Databases, o.Plans = c.broker, c.db, store
	})
	c.siteFixture, c.site = f, site
	email.change(site.AccountID, func(a *hostaccounts.Account) { a.Username, a.Plan = "alpha", "Small" })
	c.db.seed("alpha", "alpha_wp")
	c.admin, c.adminCSRF = websiteSignIn(t, f)
	c.customer, c.customerCSRF = customerSession(t, f, c.admin, c.adminCSRF, "alice", loopback(f), site.AccountID)
	return c
}

// plan saves the plan Small with these numbers.
func (c countsTest) plan(t *testing.T, mailboxes, databases, domains int) {
	t.Helper()
	saved, err := c.store.Read()
	if err != nil {
		t.Fatal(err)
	}
	path, body := plansPath, planBody("Small", 1024, 1024, saved.Revision)
	if len(saved.Plans) > 0 {
		path += "/" + saved.Plans[0].ID
	}
	body["max_mailboxes"], body["max_databases"], body["max_domains"] = mailboxes, databases, domains
	if w := websiteRequest(c.handler, "POST", path, body, c.admin, c.adminCSRF); w.Code != 200 {
		t.Fatalf("save the plan: %d %s", w.Code, w.Body)
	}
}

// add asks for one more of a thing and answers the status and the words.
func (c countsTest) add(thing, name string, cookie *http.Cookie, csrf string) (int, string) {
	accounts, _ := c.broker.List(context.Background())
	revision := accounts[0].Revision
	var path string
	var body map[string]any
	switch thing {
	case "mailbox":
		path, body = "email/mailboxes", map[string]any{"name": name, "password": "a long enough password", "quota_mb": 100, "expected_revision": revision}
	case "database":
		path, body = "databases", map[string]any{"name_suffix": name}
	case "domain":
		path, body = "domain-add", map[string]any{"domain": name + ".example.com", "expected_revision": revision}
	}
	w := websiteRequest(c.handler, "POST", sitePath(c.site, path), body, cookie, csrf)
	var problem struct{ Detail string }
	_ = json.Unmarshal(w.Body.Bytes(), &problem)
	return w.Code, problem.Detail
}

func TestPlanCountsStopACustomerAndNobodyElse(t *testing.T) {
	c := newCountsTest(t)
	full := func(has string) string {
		return "This website's plan allows " + has + ", so nothing was added. Remove one you do not need, or ask your host for a larger plan."
	}
	words := map[string]string{
		"mailbox":  full("1 mailbox, and it has 1"),
		"database": full("1 database, and it has 1"),
		"domain":   full("1 extra domain, and it has 1"),
	}
	c.plan(t, 1, 1, 1)
	if code, said := c.add("domain", "first", c.customer, c.customerCSRF); code != 200 {
		t.Fatalf("the first domain: %d %s", code, said)
	}
	for thing, want := range words {
		if code, said := c.add(thing, "more", c.customer, c.customerCSRF); code != 409 || said != want {
			t.Errorf("%s: %d %q", thing, code, said)
		}
	}
	if len(c.db.databases) != 1 || strings.Contains(fmt.Sprint(c.broker.asked), "create") {
		t.Errorf("a refused addition reached the server: %v, %v", c.db.calls, c.broker.asked)
	}
	// The same domain with "www." is no second one.
	if code, said := c.add("domain", "www.first", c.customer, c.customerCSRF); code != 200 {
		t.Errorf("www of a domain it has: %d %s", code, said)
	}
	// An admin is not held to them, and the customer then sees what there is.
	for thing := range words {
		if code, said := c.add(thing, "byadmin", c.admin, c.adminCSRF); code >= 300 {
			t.Errorf("admin, %s: %d %s", thing, code, said)
		}
	}
	if code, said := c.add("database", "again", c.customer, c.customerCSRF); code != 409 || said != full("1 database, and it has 2") {
		t.Errorf("over the plan: %d %q", code, said)
	}
	// A larger plan counts at once, and a plan without numbers holds nobody.
	c.plan(t, 2, 3, 3)
	for thing := range words {
		if code, said := c.add(thing, "room", c.customer, c.customerCSRF); code >= 300 {
			t.Errorf("with room, %s: %d %s", thing, code, said)
		}
	}
	c.plan(t, 0, 0, 0)
	for thing := range words {
		if code, said := c.add(thing, "free", c.customer, c.customerCSRF); code >= 300 {
			t.Errorf("no number, %s: %d %s", thing, code, said)
		}
	}
	c.plan(t, 1, 1, 1)
	for _, plan := range []string{"", "default", "Not a plan here"} {
		c.broker.change(c.site.AccountID, func(a *hostaccounts.Account) { a.Plan = plan })
		if code, said := c.add("database", fmt.Sprintf("none%d", len(plan)), c.customer, c.customerCSRF); code != 201 {
			t.Errorf("on %q: %d %s", plan, code, said)
		}
	}
}

func TestExtraDomains(t *testing.T) {
	for _, c := range []struct {
		main    string
		aliases []string
		want    int
	}{
		{"example.com", nil, 0},
		{"example.com", []string{"www.example.com"}, 0},
		{"www.example.com", []string{"example.com"}, 0},
		{"example.com", []string{"www.example.com", "shop.example.com", "example.net", "www.example.net"}, 2},
		{"example.com", []string{"www.example.org"}, 1},
	} {
		if got := extraDomains(c.main, c.aliases); got != c.want {
			t.Errorf("%s with %v: %d, want %d", c.main, c.aliases, got, c.want)
		}
	}
}

// When the plans cannot be read, nobody knows whether there is room.
func TestPlanCountsThatCannotBeRead(t *testing.T) {
	c := newCountsTest(t)
	c.plan(t, 5, 5, 5)
	if err := os.WriteFile(c.store.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The customer's own routes are refused by the plan's tools before that.
	account, _ := c.broker.List(context.Background())
	err := planRoom(context.Background(), Options{Plans: c.store}, account[0], planDatabases, func() (int, error) { return 0, nil })
	if err == nil || err.Error() != planToolUnknown {
		t.Fatalf("damaged plans: %v", err)
	}
	if code, _ := c.add("database", "more", c.customer, c.customerCSRF); code != 503 {
		t.Errorf("customer: %d", code)
	}
	if code, said := c.add("database", "more", c.admin, c.adminCSRF); code != 201 {
		t.Errorf("admin: %d %s", code, said)
	}
}

// Two databases asked for at once do not both take the last place.
func TestPlanCountsHoldAtOnce(t *testing.T) {
	c := newCountsTest(t)
	c.plan(t, 0, 4, 0)
	var wait sync.WaitGroup
	for i := range 12 {
		wait.Go(func() { c.add("database", fmt.Sprintf("at%d", i), c.customer, c.customerCSRF) })
	}
	wait.Wait()
	if len(c.db.databases) != 4 {
		t.Errorf("%d databases on a plan of 4", len(c.db.databases))
	}
}

func TestPlanCountsInTheAnswers(t *testing.T) {
	c := newCountsTest(t)
	list := func() PlanEntry {
		t.Helper()
		w := websiteRequest(c.handler, "GET", plansPath, nil, c.admin, "")
		var out PlanList
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Plans) != 1 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return out.Plans[0]
	}
	c.plan(t, 5, 0, 3)
	if got := list(); got.MaxMailboxes != 5 || got.MaxDatabases != 0 || got.MaxDomains != 3 {
		t.Fatalf("%+v", got)
	}
	for name, cookie := range map[string]*http.Cookie{"admin": c.admin, "customer": c.customer} {
		w := websiteRequest(c.handler, "GET", "/api/v1/websites/sites/"+c.site.AccountID, nil, cookie, "")
		var site Website
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &site) != nil || site.Plan == nil || site.Plan.MaxMailboxes != 5 || site.Plan.MaxDatabases != 0 || site.Plan.MaxDomains != 3 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	// What a save leaves out stays; 0 takes one away; nothing else is a number.
	save := func(field string, value any) int {
		saved, _ := c.store.Read()
		body := planBody("Small", 1024, 1024, saved.Revision)
		if field != "" {
			body[field] = value
		}
		return websiteRequest(c.handler, "POST", plansPath+"/"+saved.Plans[0].ID, body, c.admin, c.adminCSRF).Code
	}
	if code := save("", nil); code != 200 || list().MaxMailboxes != 5 || list().MaxDomains != 3 {
		t.Errorf("a save without numbers: %d %+v", code, list())
	}
	if code := save("traffic_gib", 50); code != 200 || list().TrafficGiB != 50 || list().MaxMailboxes != 5 {
		t.Errorf("the traffic a month: %d %+v", code, list())
	}
	if w := websiteRequest(c.handler, "GET", "/api/v1/websites/sites/"+c.site.AccountID, nil, c.customer, ""); !strings.Contains(w.Body.String(), `"traffic_gib":50`) {
		t.Errorf("the customer is not told the traffic: %s", w.Body)
	}
	if code := save("traffic_gib", 1<<20+1); code != 422 || list().TrafficGiB != 50 {
		t.Errorf("too much traffic: %d %+v", code, list())
	}
	if code := save("max_domains", 0); code != 200 || list().MaxMailboxes != 5 || list().MaxDomains != 0 {
		t.Errorf("a save of one number: %d %+v", code, list())
	}
	for _, bad := range []any{-1, 1001, 1.5, "5", nil, true} {
		if code := save("max_mailboxes", bad); code != 422 || list().MaxMailboxes != 5 {
			t.Errorf("%v: %d %+v", bad, code, list())
		}
	}
}
