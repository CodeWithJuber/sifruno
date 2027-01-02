package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/activitylog"
	"sifruno/internal/operator"
)

// customerActivity is the panel with two websites: a reseller (agency) has
// both, its customer bakery has the first and a person, and the admin's own
// customer florist has the other. It keeps both records.
type customerActivity struct {
	activityFixture
	signIns                       *activitylog.Store
	florists                      string
	admin, agency, bakery, person *http.Cookie
	csrf, bakeryCSRF, personCSRF  string
}

func newCustomerActivity(t *testing.T) customerActivity {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	makeSite(t, runner, "flowers.example.com", "8.3")
	dir := filepath.Join(realTempDir(t), "activity")
	store := openActivity(t, dir)
	signIns := openActivity(t, filepath.Join(dir, "sign-ins"))
	o := Options{Operator: f.manager, Accounts: broker, Wizard: runner, Sites: f.store, Trail: f.journal, Activity: store, SignIns: signIns, AllowedOrigins: []string{"http://127.0.0.1:8080"}}
	f.handler = New(o)
	c := customerActivity{activityFixture: activityFixture{f, site, store, dir, o}, signIns: signIns, florists: broker.accounts[1].ID}
	c.admin, c.csrf = websiteSignIn(t, c.siteFixture)
	agencyCSRF := ""
	c.agency, agencyCSRF = customerSession(t, c.siteFixture, c.admin, c.csrf, "agency", loopback(c.siteFixture), c.site.AccountID, c.florists)
	c.ok(t, c.asAdmin("POST", "/api/v1/session/customers/agency/reseller", map[string]int{"customers": 5}))
	c.ok(t, c.asAdmin("POST", "/api/v1/session/customers", map[string]any{"username": "florist", "websites": []string{c.florists}}))
	var login operator.CustomerSetupLink
	w := websiteRequest(c.handler, "POST", "/api/v1/session/my-customers", map[string]any{"username": "bakery", "websites": []string{c.site.AccountID}}, c.agency, agencyCSRF)
	if c.ok(t, w); json.Unmarshal(w.Body.Bytes(), &login) != nil {
		t.Fatal("no link")
	}
	c.bakery, c.bakeryCSRF = setUpFromLink(t, c.handler, login.SetupLink)
	var person operator.PersonSetupLink
	w = c.asAdmin("POST", "/api/v1/session/customers/bakery/people", map[string]string{"username": "bakery.ali", "name": "Ali"})
	if c.ok(t, w); json.Unmarshal(w.Body.Bytes(), &person) != nil {
		t.Fatal("no link")
	}
	c.person, c.personCSRF = setUpFromLink(t, c.handler, person.SetupLink)
	c.store.Sync()
	c.signIns.Sync()
	return c
}

func (c customerActivity) ok(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
	}
}

func (c customerActivity) asAdmin(method, path string, body any) *httptest.ResponseRecorder {
	return websiteRequest(c.handler, method, path, body, c.admin, c.csrf)
}

// What an entry is, in one word each: who and the operation.
func whoDid(items []ActivityEntry) string {
	out := []string{}
	for _, e := range items {
		out = append(out, e.Actor+" "+e.Operation)
	}
	return strings.Join(out, "\n")
}

// The customer's part of the record, from real requests: what its logins did,
// and what others did to them and to the website it has.
func TestActivityOfOneCustomer(t *testing.T) {
	c := newCustomerActivity(t)
	https := map[string]any{"always_https": false, "expected_revision": 1}
	// Its person, and itself, on the website.
	websiteRequest(c.handler, "POST", sitePath(c.site, "always-https"), https, c.person, c.personCSRF)
	websiteRequest(c.handler, "POST", sitePath(c.site, "always-https"), https, c.bakery, c.bakeryCSRF)
	// An admin: as itself on the login and on the website, and viewing as it.
	c.ok(t, c.asAdmin("POST", "/api/v1/session/customers/bakery/profile", map[string]string{"name": "The bakery", "email": ""}))
	c.asAdmin("POST", sitePath(c.site, "state"), map[string]any{"state": "suspended", "expected_revision": 999})
	c.ok(t, c.asAdmin("POST", "/api/v1/session/view-as", map[string]string{"username": "bakery"}))
	c.ok(t, c.asAdmin("POST", "/api/v1/session/view-as/end", map[string]any{}))
	// Nothing to do with it: another customer's login, and another website.
	c.ok(t, c.asAdmin("POST", "/api/v1/session/customers/florist/profile", map[string]string{"name": "Flowers", "email": ""}))
	other := c.site
	other.AccountID = strings.Repeat("f", 32)
	c.asAdmin("POST", sitePath(other, "state"), map[string]any{"state": "suspended", "expected_revision": 1})
	other.AccountID = c.florists
	c.asAdmin("POST", sitePath(other, "state"), map[string]any{"state": "suspended", "expected_revision": 999})
	c.store.Sync()

	want := strings.Join([]string{
		"admin:local-operator as customer:bakery operator-view-as-end",
		"local-operator operator-view-as",
		"local-operator set-website-state",
		"local-operator operator-customer-profile",
		"customer:bakery set-website-always-https",
		"customer:bakery.ali set-website-always-https",
		"local-operator operator-customer-add-person",
		"customer:agency operator-my-customer-create",
	}, "\n")
	got := activityRead(t, c.handler, "?customer=bakery", c.admin)
	if whoDid(got.Items) != want || got.NextCursor != "" {
		t.Fatalf("bakery:\n%s\nwant:\n%s", whoDid(got.Items), want)
	}
	// The reseller has the same website, so what happened there is its too,
	// and what it did itself. What was done to its customer's login is not.
	got = activityRead(t, c.handler, "?customer=agency", c.admin)
	if all := whoDid(got.Items); !strings.Contains(all, "customer:agency operator-my-customer-create") || !strings.Contains(all, "local-operator operator-customer-reseller") ||
		!strings.Contains(all, "customer:bakery.ali set-website-always-https") || strings.Contains(all, "operator-customer-profile") || strings.Contains(all, "add-person") {
		t.Fatalf("agency:\n%s", all)
	}
	if got = activityRead(t, c.handler, "?customer=florist", c.admin); whoDid(got.Items) != "local-operator set-website-state\nlocal-operator operator-customer-profile\nlocal-operator operator-create-customer" {
		t.Fatalf("florist:\n%s", whoDid(got.Items))
	}

	// With failed, limit and the cursor: the same entries, a part at a time.
	var failed []ActivityEntry
	for query, pages := "?customer=bakery&failed=true&limit=1", 0; ; pages++ {
		page := activityRead(t, c.handler, query, c.admin)
		failed = append(failed, page.Items...)
		if len(page.Items) != 1 || pages > 5 {
			t.Fatalf("page %d: %+v", pages, page)
		}
		if page.NextCursor == "" {
			break
		}
		query = "?customer=bakery&failed=true&limit=1&cursor=" + page.NextCursor
	}
	if all := whoDid(failed); !strings.HasPrefix(all, "local-operator set-website-state") || strings.Contains(all, "profile") || len(failed) < 1 {
		t.Fatalf("failed:\n%s", all)
	}

	// Who signed in: its own login and its people, the newest first.
	got = activityRead(t, c.handler, "?customer=bakery&sign_ins=true", c.admin)
	if whoDid(got.Items) != "customer:bakery.ali operator-customer-setup-finish\ncustomer:bakery operator-customer-setup-finish" {
		t.Fatalf("sign-ins:\n%s", whoDid(got.Items))
	}
	if got = activityRead(t, c.handler, "?customer=bakery&sign_ins=true&limit=1", c.admin); len(got.Items) != 1 || got.Items[0].Actor != "customer:bakery.ali" || got.NextCursor == "" {
		t.Fatalf("the last sign-in: %+v", got)
	}
	// Made, and nobody signed in yet.
	if got = activityRead(t, c.handler, "?customer=florist&sign_ins=true", c.admin); len(got.Items) != 0 || got.NextCursor != "" {
		t.Fatalf("florist's sign-ins: %+v", got)
	}

	// A website it no longer has, and with it what others did there, is not
	// its any more, and the one it has now is; what its logins did stays.
	c.ok(t, c.asAdmin("POST", "/api/v1/session/customers/bakery/websites", map[string]any{"websites": []string{c.florists}}))
	c.store.Sync()
	got = activityRead(t, c.handler, "?customer=bakery", c.admin)
	if all := whoDid(got.Items); strings.Count(all, "local-operator set-website-state") != 1 || got.Items[1].IDs["account_id"] != c.florists || !strings.Contains(all, "customer:bakery.ali set-website-always-https") || !strings.HasPrefix(all, "local-operator operator-customer-websites") {
		t.Fatalf("without the website:\n%s", all)
	}
}

// A customer's record starts with its website and its login, and has an admin
// starting to view the panel as it; a refused one names nobody.
func TestActivityOfANewCustomer(t *testing.T) {
	c := newCustomerActivity(t)
	w := c.asAdmin("POST", "/api/v1/websites/php", map[string]any{"domain": "cafe.example.com", "php_version": "8.3", "database": "none"})
	if w.Code != 202 {
		t.Fatalf("New website: %d %s", w.Code, w.Body.String())
	}
	c.options.Wizard.Wait()
	sites := decodeSites(t, c.asAdmin("GET", "/api/v1/websites/sites", nil).Body.Bytes())
	made := slices.IndexFunc(sites, func(s Website) bool { return s.Domain == "cafe.example.com" })
	if made < 0 {
		t.Fatal("the website is not listed")
	}
	cafe := map[string]any{"username": "cafe", "websites": []string{sites[made].AccountID}}
	c.ok(t, c.asAdmin("POST", "/api/v1/session/customers", cafe))
	if w := c.asAdmin("POST", "/api/v1/session/customers", cafe); w.Code != 409 {
		t.Fatalf("the same login again: %d", w.Code)
	}
	if w := c.asAdmin("POST", "/api/v1/session/view-as", map[string]string{"username": "nobody"}); w.Code != 404 {
		t.Fatalf("viewing as nobody: %d", w.Code)
	}
	c.ok(t, c.asAdmin("POST", "/api/v1/session/view-as", map[string]string{"username": "cafe"}))
	c.ok(t, c.asAdmin("POST", "/api/v1/session/view-as/end", map[string]any{}))
	c.store.Sync()
	got := activityRead(t, c.handler, "?customer=cafe", c.admin)
	want := "admin:local-operator as customer:cafe operator-view-as-end\nlocal-operator operator-view-as\nlocal-operator operator-create-customer\nlocal-operator create-php-website"
	if whoDid(got.Items) != want {
		t.Fatalf("got\n%s\nwant\n%s", whoDid(got.Items), want)
	}
	for _, e := range got.Items[1:3] {
		if e.IDs["username"] != "cafe" {
			t.Errorf("%s names %v", e.Operation, e.IDs)
		}
	}
	for _, e := range activityRead(t, c.handler, "?failed=true", c.admin).Items {
		if e.IDs["username"] != "" {
			t.Errorf("a refused %s names %v", e.Operation, e.IDs)
		}
	}
}

// Which entries are about a customer, one kind at a time.
func TestActivityAbout(t *testing.T) {
	made := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	site, gone := strings.Repeat("a", 32), strings.Repeat("b", 32)
	about := activityAbout{logins: map[string]time.Time{"bakery": made, "bakery.ali": made.Add(time.Hour)}, websites: []string{site}, made: map[string]time.Time{"shop.example.com": made}}
	const sites, accounts, logins = "/api/v1/websites/sites/{account_id}/state", "/api/v1/accounts/{id}/state", "/api/v1/session/customers/{username}/state"
	const newSite = "/api/v1/websites/php"
	for _, c := range []struct {
		what            string
		at              time.Duration
		actor, route    string
		ids             map[string]string
		change, signsIn bool
	}{
		{"its own login", 0, "customer:bakery", sites, map[string]string{"account_id": gone}, true, true},
		{"its person", time.Hour, "customer:bakery.ali", sites, nil, true, true},
		{"an earlier login of that name", -time.Second, "customer:bakery", sites, nil, false, false},
		{"before the person was added", time.Minute, "customer:bakery.ali", sites, nil, false, false},
		{"a name that starts the same", 0, "customer:bakery2", sites, nil, false, false},
		{"a person it no longer has", 0, "customer:bakery.eve", sites, nil, false, false},
		{"that person on its website", 0, "customer:bakery.eve", sites, map[string]string{"account_id": site}, true, false},
		{"an admin viewing as it", 0, "admin:root as customer:bakery", sites, nil, true, false},
		{"an admin viewing as another", 0, "admin:bakery as customer:florist", sites, nil, false, false},
		{"an admin on its login", 0, "local-operator", logins, map[string]string{"username": "bakery"}, true, false},
		{"on the earlier login", -time.Hour, "local-operator", logins, map[string]string{"username": "bakery"}, false, false},
		{"a reseller on its login", 0, "customer:agency", "/api/v1/session/my-customers/{username}/state", map[string]string{"username": "bakery"}, true, false},
		{"the same name on an admin", 0, "local-operator", "/api/v1/session/admins/{username}/reset", map[string]string{"username": "bakery"}, false, false},
		{"its website, from before it had a login", -time.Hour, "local-operator", sites, map[string]string{"account_id": site}, true, false},
		{"its website under Hosting accounts", 0, "local-operator", accounts, map[string]string{"id": site}, true, false},
		{"another route's id", 0, "local-operator", "/api/v1/sites/{id}/state", map[string]string{"id": site}, false, false},
		{"the panel's own work on it", 0, "automatic", sites, map[string]string{"account_id": site}, true, false},
		{"a website it does not have", 0, "local-operator", sites, map[string]string{"account_id": gone}, false, false},
		{"a database of its name", 0, "local-operator", "/api/v1/websites/sites/{account_id}/databases", map[string]string{"account_id": gone, "name": "bakery", "user": "bakery"}, false, false},
		{"making its website", time.Second, "local-operator", newSite, map[string]string{"domain": "shop.example.com"}, true, false},
		{"making an earlier website with its domain", -time.Hour, "local-operator", newSite, map[string]string{"domain": "shop.example.com"}, false, false},
		{"making a later website with its domain", time.Hour, "local-operator", newSite, map[string]string{"domain": "shop.example.com"}, false, false},
		{"a billing system making its login", 0, "token:WHMCS", "/api/v1/websites/sites/{account_id}/customer-login", map[string]string{"account_id": gone, "username": "bakery"}, true, false},
		{"making another website", time.Second, "local-operator", newSite, map[string]string{"domain": "flowers.example.com"}, false, false},
		{"a refused one, which has no domain", time.Second, "local-operator", newSite, nil, false, false},
		{"its domain in another change", time.Second, "local-operator", "/api/v1/accounts", map[string]string{"domain": "shop.example.com"}, false, false},
		{"nobody and nothing", 0, "local-operator", "/api/v1/alerts", nil, false, false},
	} {
		e := activitylog.Entry{At: made.Add(c.at), Actor: c.actor, Route: c.route, IDs: c.ids}
		if c.route == newSite {
			e.Operation = "create-php-website"
		}
		if about.change(e) != c.change || about.signIn(e) != c.signsIn {
			t.Errorf("%s: a change %v, want %v; a sign-in %v, want %v", c.what, about.change(e), c.change, about.signIn(e), c.signsIn)
		}
	}
}

// Pages of one customer's entries among many others: each full while there is
// more, none twice and none missing, over both files of the record.
func TestActivityOfOneCustomerPages(t *testing.T) {
	c := newCustomerActivity(t)
	at := time.Now().Add(time.Minute)
	want := []string{}
	for i := 0; i < 620; i++ {
		e := activitylog.Entry{At: at, Actor: "local-operator", Operation: "set-website-state", Method: "POST", Route: "/api/v1/websites/sites/{account_id}/state", Status: 200,
			IDs: map[string]string{"account_id": strings.Repeat("e", 32), "domain": fmt.Sprintf("d%d.example.com", i)}}
		if i%5 == 0 {
			e.IDs["account_id"], e.Status = c.site.AccountID, 409
			want = append([]string{e.IDs["domain"]}, want...)
		}
		c.store.Record(e)
		if i%200 == 0 {
			c.store.Sync()
		}
	}
	c.store.Sync()
	var got []string
	seen := map[uint64]bool{}
	for cursor := ""; ; {
		page := activityRead(t, c.handler, "?customer=bakery&failed=true&limit=50"+cursor, c.admin)
		for _, e := range page.Items {
			if seen[e.ID] {
				t.Fatalf("entry %d twice", e.ID)
			}
			seen[e.ID] = true
			got = append(got, e.IDs["domain"])
		}
		if page.NextCursor == "" {
			break
		}
		if len(page.Items) != 50 {
			t.Fatalf("%d on a page with more after it", len(page.Items))
		}
		cursor = "&cursor=" + page.NextCursor
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("read %d, want %d: %v", len(got), len(want), got)
	}
}

// The parameter opens the record to nobody new, and a name that is not a
// customer's is a clear 404 and goes nowhere else.
func TestActivityOfOneCustomerAdminOnly(t *testing.T) {
	c := newCustomerActivity(t)
	token := createToken(t, c.handler, c.admin, c.csrf, "Billing")
	remote := operator.Remote(c.handler, []string{"panel.example.test"})
	for _, query := range []string{"?customer=bakery", "?customer=bakery&sign_ins=true", "?customer=nobody", "?customer="} {
		for who, cookie := range map[string]*http.Cookie{"the customer itself": c.bakery, "its person": c.person, "its reseller": c.agency} {
			if w := websiteRequest(c.handler, "GET", activityPath+query, nil, cookie, ""); w.Code != 403 || problem(w) != "customer_not_allowed" {
				t.Errorf("%s, %s: %d %s", who, query, w.Code, w.Body.String())
			}
		}
		for _, network := range []bool{false, true} {
			h := c.handler
			if network {
				h = remote
			}
			if w := clientRequest(h, network, "GET", activityPath+query, token.Token, nil); w.Code != 403 || problemError(t, w) != "token_not_allowed" {
				t.Errorf("a token, %s: %d %s", query, w.Code, w.Body.String())
			}
		}
		if w := websiteRequest(c.handler, "GET", activityPath+query, nil, nil, ""); w.Code != 401 {
			t.Errorf("no session, %s: %d", query, w.Code)
		}
	}
	c.ok(t, c.asAdmin("POST", "/api/v1/session/view-as", map[string]string{"username": "bakery"}))
	for _, query := range []string{"?customer=bakery", "?customer=bakery&sign_ins=true"} {
		if w := c.asAdmin("GET", activityPath+query, nil); w.Code != 403 || problem(w) != "customer_not_allowed" {
			t.Errorf("viewing as, %s: %d %s", query, w.Code, w.Body.String())
		}
	}
	c.ok(t, c.asAdmin("POST", "/api/v1/session/view-as/end", map[string]any{}))

	// Nobody of that name, and a person, who is a login of a customer.
	for _, name := range []string{"nobody", "bakery.ali"} {
		for _, more := range []string{"", "&sign_ins=true"} {
			w := c.asAdmin("GET", activityPath+"?customer="+name+more, nil)
			if w.Code != 404 || !strings.Contains(w.Body.String(), "No customer of this server has this username") || strings.Contains(w.Body.String(), name) {
				t.Errorf("%s%s: %d %s", name, more, w.Code, w.Body.String())
			}
		}
	}
	// What no username can be is refused by its form.
	for _, name := range []string{"..%2F..%2Fadmins", "Bakery", "ab", "bakery%0Aroot", "bakery%00", "%2Fetc%2Fpasswd", "customer:bakery", strings.Repeat("a", 33)} {
		if w := c.asAdmin("GET", activityPath+"?customer="+name, nil); w.Code != 422 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	// A bad cursor is still one, and everyone's record is there without the
	// parameter.
	if w := c.asAdmin("GET", activityPath+"?customer=bakery&cursor=x", nil); w.Code != 422 {
		t.Errorf("a bad cursor: %d", w.Code)
	}
	if all := activityRead(t, c.handler, "?customer=", c.admin); len(all.Items) != len(activityRead(t, c.handler, "", c.admin).Items) {
		t.Error("an empty customer is not everyone")
	}
}
