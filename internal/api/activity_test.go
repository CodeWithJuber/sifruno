package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"sifruno/internal/activitylog"
	"sifruno/internal/operator"
)

// activityFixture is the panel with one website (example.com), the older
// static sites, and a record of changes.
type activityFixture struct {
	siteFixture
	site    Website
	store   *activitylog.Store
	dir     string
	options Options
}

// openActivity opens a record in dir, below a folder the test made before.
// The record is written in the background, so the test waits for the last
// line before that folder is deleted.
func openActivity(t *testing.T, dir string) *activitylog.Store {
	t.Helper()
	store, err := activitylog.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Sync)
	return store
}

func newActivityFixture(t *testing.T) activityFixture {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	dir := filepath.Join(realTempDir(t), "activity")
	store := openActivity(t, dir)
	o := Options{Operator: f.manager, Accounts: broker, Wizard: runner, Sites: f.store, Trail: f.journal, Activity: store, AllowedOrigins: []string{"http://127.0.0.1:8080"}}
	f.handler = New(o)
	return activityFixture{f, site, store, dir, o}
}

// recorded is every entry, newest first, once the writer has caught up.
func (a activityFixture) recorded(t *testing.T) []activitylog.Entry {
	t.Helper()
	a.store.Sync()
	page, err := a.store.List(activitylog.Query{})
	if err != nil {
		t.Fatal(err)
	}
	return page.Items
}

func (a activityFixture) newest(t *testing.T) activitylog.Entry {
	t.Helper()
	all := a.recorded(t)
	if len(all) == 0 {
		t.Fatal("nothing recorded")
	}
	return all[0]
}

func wantEntry(t *testing.T, e activitylog.Entry, actor string, token bool, operation string, ids map[string]string, status int) {
	t.Helper()
	if e.Actor != actor || e.Token != token || e.Operation != operation || e.Status != status || len(e.IDs) != len(ids) {
		t.Fatalf("entry %+v, want %s token=%v %s %v %d", e, actor, token, operation, ids, status)
	}
	for k, v := range ids {
		if e.IDs[k] != v {
			t.Fatalf("entry ids %v, want %v", e.IDs, ids)
		}
	}
}

func createToken(t *testing.T, h http.Handler, cookie *http.Cookie, csrf, name string) operator.CreatedToken {
	t.Helper()
	w := websiteRequest(h, "POST", "/api/v1/session/tokens", map[string]any{"name": name, "expires_in_days": 30}, cookie, csrf)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil {
		t.Fatalf("create token: %d %s", w.Code, w.Body.String())
	}
	return created
}

// Each kind of principal's change is recorded with its actor, the route's
// operation, the ids in the address and the status answered.
func TestActivityRecordsWhoChangedWhat(t *testing.T) {
	a := newActivityFixture(t)
	site := a.site
	cookie, csrf := websiteSignIn(t, a.siteFixture)

	// An admin suspends the website.
	w := websiteRequest(a.handler, "POST", sitePath(site, "state"), map[string]any{"state": "suspended", "expected_revision": site.Revision}, cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("suspend: %d %s", w.Code, w.Body.String())
	}
	// The handler adds what the address does not say: the website's domain
	// as the server has it, and which of the two the change was.
	named := map[string]string{"account_id": site.AccountID, "domain": "example.com"}
	wantEntry(t, a.newest(t), "local-operator", false, "set-website-state", named, 200)
	if e := a.newest(t); e.Method != "POST" || e.Route != "/api/v1/websites/sites/{account_id}/state" || e.Variant != "suspended" {
		t.Fatalf("route %+v", e)
	}
	// A change the handler refuses (a stale revision) is recorded as such.
	w = websiteRequest(a.handler, "POST", sitePath(site, "state"), map[string]any{"state": "active", "expected_revision": site.Revision}, cookie, csrf)
	wantEntry(t, a.newest(t), "local-operator", false, "set-website-state", named, w.Code)
	if e := a.newest(t); w.Code < 400 || e.Variant != "active" {
		t.Fatalf("stale revision answered %d, recorded %+v", w.Code, e)
	}

	// Creating a customer login, a session route (internal/operator).
	customerCookie, customerCSRF := customerSession(t, a.siteFixture, cookie, csrf, "bakery", loopback(a.siteFixture), site.AccountID)
	var created activitylog.Entry
	for _, e := range a.recorded(t) {
		if e.Operation == "operator-create-customer" {
			created = e
		}
		if strings.HasPrefix(e.Route, "/api/v1/session/customer-setup") {
			t.Fatalf("a setup from a link was recorded: %+v", e)
		}
	}
	wantEntry(t, created, "local-operator", false, "operator-create-customer", map[string]string{"username": "bakery"}, 200)

	// The customer changes its own website.
	detail := decodeDetail(t, websiteRequest(a.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, ""))
	w = websiteRequest(a.handler, "POST", sitePath(site, "always-https"), map[string]any{"always_https": false, "expected_revision": detail.Revision}, customerCookie, customerCSRF)
	wantEntry(t, a.newest(t), "customer:bakery", false, "set-website-always-https", named, w.Code)
	// The fixture's stand-in account service cannot make this change
	// (503); the entry carries whatever was answered.
	if w.Code == 401 || w.Code == 403 || w.Code == 404 {
		t.Fatalf("customer change refused: %d %s", w.Code, w.Body.String())
	}
	// A change the customer table refuses is recorded, by the customer.
	w = websiteRequest(a.handler, "POST", sitePath(site, "state"), map[string]any{"state": "active", "expected_revision": 1}, customerCookie, customerCSRF)
	if w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("customer suspend: %d %s", w.Code, w.Body.String())
	}
	// It never reached the handler, so nothing was added to the address's id.
	wantEntry(t, a.newest(t), "customer:bakery", false, "set-website-state", map[string]string{"account_id": site.AccountID}, 403)
	if e := a.newest(t); e.Variant != "" {
		t.Fatalf("a refused change has a variant: %+v", e)
	}
	// So is one on a website that is not the customer's (404).
	other := strings.Repeat("b", 32)
	w = websiteRequest(a.handler, "POST", "/api/v1/websites/sites/"+other+"/always-https", map[string]any{"always_https": true, "expected_revision": 1}, customerCookie, customerCSRF)
	wantEntry(t, a.newest(t), "customer:bakery", false, "set-website-always-https", map[string]string{"account_id": other}, 404)

	// An admin viewing as the customer: the change is the admin's.
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "bakery"}, cookie, csrf); w.Code != 200 {
		t.Fatalf("view as: %d", w.Code)
	}
	wantEntry(t, a.newest(t), "local-operator", false, "operator-view-as", map[string]string{"username": "bakery"}, 200)
	detail = decodeDetail(t, websiteRequest(a.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, ""))
	w = websiteRequest(a.handler, "POST", sitePath(site, "always-https"), map[string]any{"always_https": true, "expected_revision": detail.Revision}, cookie, csrf)
	wantEntry(t, a.newest(t), "admin:local-operator as customer:bakery", false, "set-website-always-https", named, w.Code)
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/view-as/end", map[string]string{}, cookie, csrf); w.Code != 200 {
		t.Fatalf("view as end: %d", w.Code)
	}
	wantEntry(t, a.newest(t), "admin:local-operator as customer:bakery", false, "operator-view-as-end", nil, 200)

	// An API token: recorded as a token, never any part of it.
	token := createToken(t, a.handler, cookie, csrf, "Billing")
	w = clientRequest(a.handler, false, "POST", "/api/v1/sites", token.Token, map[string]string{"name": "Made by token", "domain": "token.example.com"})
	if w.Code != 200 {
		t.Fatalf("token change: %d %s", w.Code, w.Body.String())
	}
	wantEntry(t, a.newest(t), "local-operator", true, "create-site", map[string]string{"domain": "token.example.com"}, 200)
	// A wrong token is no principal: no entry.
	before := len(a.recorded(t))
	clientRequest(a.handler, false, "POST", "/api/v1/sites", "sfr_"+strings.Repeat("Z", 43), map[string]string{"name": "x", "domain": "x.example.com"})

	// No session, a GET, and a change refused before anyone is known
	// (another origin) leave nothing.
	websiteRequest(a.handler, "POST", sitePath(site, "state"), map[string]any{"state": "active", "expected_revision": 1}, nil, "")
	websiteRequest(a.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, "")
	websiteRequest(a.handler, "GET", "/api/v1/websites/sites", nil, customerCookie, "")
	wrongOrigin := httptest.NewRequest("POST", "http://127.0.0.1:8080"+sitePath(site, "state"), strings.NewReader(`{}`))
	wrongOrigin.RemoteAddr = "127.0.0.1:14000"
	wrongOrigin.Header.Set("Origin", "http://evil.example")
	wrongOrigin.AddCookie(cookie)
	wrongOrigin.Header.Set("X-CSRF-Token", csrf)
	a.handler.ServeHTTP(httptest.NewRecorder(), wrongOrigin)
	// A change to a route that does not exist is not one either.
	websiteRequest(a.handler, "POST", "/api/v1/no-such-route", map[string]string{}, cookie, csrf)
	if after := a.recorded(t); len(after) != before {
		t.Fatalf("recorded without a principal or a change: %+v", after[:len(after)-before])
	}

	// Signing out is recorded; signing in is not.
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/logout", map[string]string{}, cookie, csrf); w.Code != 200 {
		t.Fatalf("logout: %d %s", w.Code, w.Body.String())
	}
	wantEntry(t, a.newest(t), "local-operator", false, "operator-logout", nil, 200)
	websiteSignIn(t, a.siteFixture)
	if e := a.newest(t); e.Operation != "operator-logout" {
		t.Fatalf("sign-in recorded: %+v", e)
	}
	// Removing the customer login names it.
	cookie, csrf = websiteSignIn(t, a.siteFixture)
	w = websiteRequest(a.handler, "POST", "/api/v1/session/customers/bakery/delete", map[string]string{}, cookie, csrf)
	wantEntry(t, a.newest(t), "local-operator", false, "operator-delete-customer", map[string]string{"username": "bakery"}, w.Code)
}

// Who signed in goes to a record of its own, with how and from which
// address: only a sign-in that worked, and nothing of what was typed.
func TestSignInsHaveARecordOfTheirOwn(t *testing.T) {
	a := newActivityFixture(t)
	dir := filepath.Join(a.dir, "sign-ins")
	store := openActivity(t, dir)
	o := a.options
	o.SignIns = store
	a.handler = New(o)
	recorded := func() []activitylog.Entry {
		t.Helper()
		store.Sync()
		page, err := store.List(activitylog.Query{})
		if err != nil {
			t.Fatal(err)
		}
		return page.Items
	}

	cookie, csrf := websiteSignIn(t, a.siteFixture)
	all := recorded()
	if len(all) != 1 {
		t.Fatalf("recorded %+v", all)
	}
	wantEntry(t, all[0], "local-operator", false, "operator-login", nil, 200)
	if !all[0].AccessKey || all[0].Admin != "" || all[0].Address != "127.0.0.1" {
		t.Fatalf("who and from where: %+v", all[0])
	}

	// A refused one is not kept, whatever session it carries, and neither
	// is a look at the state of the sign-in.
	wrong := strings.Repeat("Q", 43)
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/login", map[string]string{"access_key": wrong}, cookie, csrf); w.Code != 401 {
		t.Fatalf("wrong key: %d", w.Code)
	}
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/customer-setup/begin", map[string]string{"token": wrong}, cookie, csrf); w.Code == 200 {
		t.Fatal("a made-up setup link works")
	}
	websiteRequest(a.handler, "GET", "/api/v1/session", nil, cookie, "")
	if got := recorded(); len(got) != 1 {
		t.Fatalf("recorded %+v", got)
	}

	// A customer's setup from its link signs it in; the first step does not.
	remote := operator.Remote(a.handler, []string{"panel.example.test"})
	request := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		return remoteRequest(remote, method, path, body, cookie, csrf)
	}
	customerCookie, _ := customerSession(t, a.siteFixture, cookie, csrf, "bakery", request, a.site.AccountID)
	all = recorded()
	if len(all) != 2 {
		t.Fatalf("recorded %+v", all)
	}
	wantEntry(t, all[0], "customer:bakery", false, "operator-customer-setup-finish", nil, 200)
	if all[0].Address != "198.51.100.7" || all[0].AccessKey {
		t.Fatalf("who and from where: %+v", all[0])
	}
	// The session in the request is not who signed in.
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/login", map[string]string{"access_key": a.key}, customerCookie, ""); w.Code != 200 {
		t.Fatalf("sign in over a customer's session: %d %s", w.Code, w.Body.String())
	}
	if e := recorded()[0]; e.Actor != "local-operator" || !e.AccessKey {
		t.Fatalf("who: %+v", e)
	}
	cookie, csrf = websiteSignIn(t, a.siteFixture)

	// The changes have none of them, and the sign-ins no change.
	for _, e := range a.recorded(t) {
		if !sessionActs(strings.ReplaceAll(e.Route, "{username}", "x")) || e.Address != "" {
			t.Fatalf("a sign-in among the changes: %+v", e)
		}
	}
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/customers/bakery/state", map[string]any{"disabled": true}, cookie, csrf); w.Code != 200 {
		t.Fatalf("turn off: %d %s", w.Code, w.Body.String())
	}
	if e := recorded()[0]; e.Operation != "operator-login" {
		t.Fatalf("a change among the sign-ins: %+v", e)
	}

	// The same route reads both, for an admin alone.
	var page, changes ActivityPage
	w := websiteRequest(a.handler, "GET", activityPath+"?sign_ins=true", nil, cookie, "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Items) != len(recorded()) {
		t.Fatalf("read: %d %s", w.Code, w.Body.String())
	}
	if first := page.Items[len(page.Items)-1]; first.Address != "127.0.0.1" || first.Operation != "operator-login" || !first.AccessKey {
		t.Fatalf("read %+v", first)
	}
	a.recorded(t) // the change is on disk
	w = websiteRequest(a.handler, "GET", activityPath, nil, cookie, "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &changes) != nil || len(changes.Items) == 0 || changes.Items[0].Operation != "operator-customer-state" || changes.Items[0].Address != "" {
		t.Fatalf("changes: %d %s", w.Code, w.Body.String())
	}
	customerCookie, _ = customerSession(t, a.siteFixture, cookie, csrf, "florist", request, a.site.AccountID)
	if w := websiteRequest(a.handler, "GET", activityPath+"?sign_ins=true", nil, customerCookie, ""); w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("customer: %d %s", w.Code, w.Body.String())
	}
	off := New(a.options)
	if w := websiteRequest(off, "GET", activityPath+"?sign_ins=true", nil, cookie, ""); w.Code != 503 {
		t.Fatalf("no store: %d", w.Code)
	}

	// The file holds nothing that was typed or handed out.
	store.Sync()
	raw, err := os.ReadFile(filepath.Join(dir, "activity.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for name, secret := range map[string]string{"access key": a.key, "wrong key": wrong, "password": customerTestPassword, "cookie": cookie.Value, "CSRF": csrf} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("the record holds the %s", name)
		}
	}
}

// No body, query string or header of a change reaches the record, nor any
// part of a token, cookie or CSRF value.
func TestActivityKeepsNoBodiesQueriesOrHeaders(t *testing.T) {
	a := newActivityFixture(t)
	site := a.site
	cookie, csrf := websiteSignIn(t, a.siteFixture)
	token := createToken(t, a.handler, cookie, csrf, "MarkerToken")
	const marker = "ZZMARKER"
	send := func(method, path string, body any, withToken bool) {
		var text string
		b, _ := json.Marshal(body)
		text = string(b)
		r := httptest.NewRequest(method, "http://127.0.0.1:8080"+path+"?q="+marker+"query&path="+marker+"/private/index.php", strings.NewReader(text))
		r.RemoteAddr = "127.0.0.1:14000"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Note", marker+"header")
		if withToken {
			r.Header.Set("Authorization", "Bearer "+token.Token)
		} else {
			r.Header.Set("Origin", "http://127.0.0.1:8080")
			r.AddCookie(cookie)
			r.Header.Set("X-CSRF-Token", csrf)
		}
		a.handler.ServeHTTP(httptest.NewRecorder(), r)
	}
	send("POST", sitePath(site, "state"), map[string]any{"state": "suspended", "expected_revision": site.Revision, "reason": marker + "reason"}, false)
	send("POST", sitePath(site, "files/save"), map[string]any{"path": marker + "/wp-config.php", "content": marker + "content", "expected_modified": "x"}, false)
	send("POST", sitePath(site, "databases/users"), map[string]any{"name": "shop", "password": marker + "password"}, false)
	send("POST", "/api/v1/alerts", map[string]any{"enabled": true, "webhook": "https://hooks.example.test/" + marker + "hook", "expected_revision": 0}, false)
	send("POST", "/api/v1/session/customers", map[string]any{"username": "marked", "websites": []string{site.AccountID}, "note": marker + "customer"}, false)
	send("POST", "/api/v1/session/password", map[string]any{"current_password": marker + "old", "new_password": marker + "new"}, false)
	send("POST", "/api/v1/sites", map[string]any{"name": marker + "name", "domain": "marker.example.com"}, true)
	entries := a.recorded(t)
	if len(entries) < 7 {
		t.Fatalf("recorded %d of 7 changes", len(entries))
	}
	var all strings.Builder
	files, _ := os.ReadDir(a.dir)
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".jsonl") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(a.dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
	}
	text := all.String()
	cookieValue := cookie.Value
	for _, secret := range []string{marker, token.Token, token.Token[:10], cookieValue, csrf, "wp-config", "private"} {
		if secret != "" && strings.Contains(text, secret) {
			t.Fatalf("the record holds %q:\n%s", secret, text)
		}
	}
}

func activityRead(t *testing.T, h http.Handler, query string, cookie *http.Cookie) ActivityPage {
	t.Helper()
	w := websiteRequest(h, "GET", activityPath+query, nil, cookie, "")
	var page ActivityPage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil {
		t.Fatalf("read %s: %d %s", query, w.Code, w.Body.String())
	}
	return page
}

// Only an admin's own session reads the record.
func TestActivityRouteAdminOnly(t *testing.T) {
	a := newActivityFixture(t)
	site := a.site
	cookie, csrf := websiteSignIn(t, a.siteFixture)
	// Three changes that are not repeats of the one before (a repeat folds
	// into it): stale, on an unknown website, stale again.
	gone := site
	gone.AccountID = strings.Repeat("f", len(site.AccountID))
	for _, s := range []Website{site, gone, site} {
		websiteRequest(a.handler, "POST", sitePath(s, "state"), map[string]any{"state": "suspended", "expected_revision": 999}, cookie, csrf)
	}
	a.store.Sync()
	page := activityRead(t, a.handler, "", cookie)
	if len(page.Items) != 3 || page.NextCursor != "" || page.Items[0].ID != 3 || page.Items[0].IDs["account_id"] != site.AccountID || page.Items[0].Operation != "set-website-state" {
		t.Fatalf("admin read: %+v", page)
	}
	if failed := activityRead(t, a.handler, "?failed=true", cookie); len(failed.Items) != 3 {
		t.Fatalf("failed: %+v", failed)
	}
	if older := activityRead(t, a.handler, "?cursor=2", cookie); len(older.Items) != 1 || older.Items[0].ID != 1 {
		t.Fatalf("older: %+v", older)
	}
	for _, bad := range []string{"?cursor=abc", "?cursor=0", "?cursor=-1", "?cursor=" + strings.Repeat("9", 30)} {
		if w := websiteRequest(a.handler, "GET", activityPath+bad, nil, cookie, ""); w.Code != 422 {
			t.Fatalf("%s: %d", bad, w.Code)
		}
	}
	// No change to the record goes through the API.
	if w := websiteRequest(a.handler, "POST", activityPath, map[string]string{}, cookie, csrf); w.Code != 405 {
		t.Fatalf("POST: %d", w.Code)
	}

	// No session: 401.
	if w := websiteRequest(a.handler, "GET", activityPath, nil, nil, ""); w.Code != 401 {
		t.Fatalf("no session: %d %s", w.Code, w.Body.String())
	}
	// Another origin: 403.
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080"+activityPath, nil)
	r.RemoteAddr = "127.0.0.1:14000"
	r.Header.Set("Origin", "http://evil.example")
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	a.handler.ServeHTTP(w, r)
	if w.Code != 403 || problem(w) != "origin_not_allowed" {
		t.Fatalf("other origin: %d %s", w.Code, w.Body.String())
	}
	// An API token: 403, on loopback and over HTTPS.
	token := createToken(t, a.handler, cookie, csrf, "Billing")
	for _, network := range []bool{false, true} {
		h := a.handler
		if network {
			h = operator.Remote(a.handler, []string{"panel.example.test"})
		}
		if w := clientRequest(h, network, "GET", activityPath, token.Token, nil); w.Code != 403 || problemError(t, w) != "token_not_allowed" {
			t.Fatalf("token network=%v: %d %s", network, w.Code, w.Body.String())
		}
	}
	// A customer, on loopback and over HTTPS, and an admin viewing as one.
	customerCookie, _ := customerSession(t, a.siteFixture, cookie, csrf, "bakery", loopback(a.siteFixture), site.AccountID)
	if w := websiteRequest(a.handler, "GET", activityPath, nil, customerCookie, ""); w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("customer: %d %s", w.Code, w.Body.String())
	}
	remote := operator.Remote(a.handler, []string{"panel.example.test"})
	request := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		return remoteRequest(remote, method, path, body, cookie, csrf)
	}
	remoteCookie, _ := customerSession(t, a.siteFixture, cookie, csrf, "remote", request, site.AccountID)
	if w := request("GET", activityPath, nil, remoteCookie, ""); w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("customer over HTTPS: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "bakery"}, cookie, csrf); w.Code != 200 {
		t.Fatalf("view as: %d", w.Code)
	}
	if w := websiteRequest(a.handler, "GET", activityPath, nil, cookie, ""); w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("viewing as: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/view-as/end", map[string]string{}, cookie, csrf); w.Code != 200 {
		t.Fatalf("view as end: %d", w.Code)
	}
	if strings.Contains(strings.Join(customerAllowedRoutes(), "\n"), activityPath) {
		t.Fatal("the customer table lets a customer read the record")
	}

	// No store: 503 for the admin, and nothing else changes.
	o := a.options
	o.Activity = nil
	off := New(o)
	if w := websiteRequest(off, "GET", activityPath, nil, cookie, ""); w.Code != 503 {
		t.Fatalf("no store: %d", w.Code)
	}
	if w := websiteRequest(off, "GET", activityPath, nil, nil, ""); w.Code != 401 {
		t.Fatalf("no store, no session: %d", w.Code)
	}
}

// Recording changes no answer: the same requests answer the same with the
// record and without it.
func TestActivityChangesNoAnswer(t *testing.T) {
	a := newActivityFixture(t)
	site := a.site
	cookie, csrf := websiteSignIn(t, a.siteFixture)
	o := a.options
	o.Activity = nil
	off := New(o)
	customerCookie, customerCSRF := customerSession(t, a.siteFixture, cookie, csrf, "bakery", loopback(a.siteFixture), site.AccountID)
	cases := []struct {
		method, path string
		body         any
		cookie       *http.Cookie
		csrf         string
	}{
		{"POST", sitePath(site, "state"), map[string]any{"state": "suspended", "expected_revision": 999}, cookie, csrf},
		{"POST", sitePath(site, "state"), map[string]any{"state": "suspended", "expected_revision": 1}, customerCookie, customerCSRF},
		{"POST", sitePath(site, "state"), map[string]any{"state": "suspended", "expected_revision": 1}, nil, ""},
		{"POST", sitePath(site, "state"), map[string]any{"state": "suspended", "expected_revision": 1}, cookie, ""},
		{"POST", sitePath(site, "state"), `{broken`, cookie, csrf},
		{"POST", "/api/v1/no-such-route", map[string]string{}, cookie, csrf},
		{"POST", "/api/v1/session/customers/nobody/delete", map[string]string{}, cookie, csrf},
		{"GET", "/api/v1/websites/sites/" + site.AccountID, nil, cookie, ""},
	}
	for _, c := range cases {
		on, offw := websiteRequest(a.handler, c.method, c.path, c.body, c.cookie, c.csrf), websiteRequest(off, c.method, c.path, c.body, c.cookie, c.csrf)
		if on.Code != offw.Code || on.Body.String() != offw.Body.String() || !slices.Equal(headerNames(on), headerNames(offw)) {
			t.Fatalf("%s %s: with the record %d %s, without %d %s", c.method, c.path, on.Code, on.Body.String(), offw.Code, offw.Body.String())
		}
	}
}

func headerNames(w *httptest.ResponseRecorder) []string {
	var names []string
	for k := range w.Header() {
		names = append(names, k)
	}
	slices.Sort(names)
	return names
}

// Every change the panel serves has a sentence on the Activity page
// (web/src/lib/activity-words.ts), so a new route cannot be added without
// one, and the table names no operation that does not exist. The page
// still shows an unknown operation by its method and path.
func TestActivityWordsCoverEveryChange(t *testing.T) {
	f := websiteFixture(t)
	h, mux := build(Options{Operator: f.manager, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, _ := websiteSignIn(t, siteFixture{handler: h, manager: f.manager, key: f.key})
	// The operation ids as Huma registered them: the API description.
	w := websiteRequest(h, "GET", "/openapi.json", nil, cookie, "")
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &spec) != nil {
		t.Fatalf("openapi: %d", w.Code)
	}
	var ops []string
	for _, pattern := range mux.patterns {
		method, route, ok := strings.Cut(pattern, " ")
		if !ok || method == "GET" || method == "HEAD" || !strings.HasPrefix(route, "/api/") {
			continue
		}
		// As activityRecorder names it.
		op := spec.Paths[route][strings.ToLower(method)].OperationID
		if op == "" {
			op = method + " " + route
		}
		if !slices.Contains(ops, op) {
			ops = append(ops, op)
		}
	}
	raw, err := os.ReadFile("../../web/src/lib/activity-words.ts")
	if err != nil {
		t.Fatal(err)
	}
	start, end := strings.Index(string(raw), "// words:start"), strings.Index(string(raw), "// words:end")
	if start < 0 || end < start {
		t.Fatal("activity-words.ts has no words:start ... words:end table")
	}
	keys := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s*"([^"]+)":\s*"`).FindAllStringSubmatch(string(raw[start:end]), -1) {
		keys[m[1]] = true
	}
	var missing, stale []string
	// And one for each variant a handler may note ("operation:variant").
	want := slices.Clone(ops)
	for op, words := range activityVariants {
		if !slices.Contains(ops, op) {
			t.Errorf("activityVariants lists %q, which is no change route", op)
		}
		for _, word := range words {
			if activitylog.CleanVariant(word) != word {
				t.Errorf("activityVariants: %q is not a word the record keeps", word)
			}
			want = append(want, op+":"+word)
		}
	}
	for _, op := range want {
		if !keys[op] {
			missing = append(missing, op)
		}
	}
	for key := range keys {
		if !slices.Contains(want, key) {
			stale = append(stale, key)
		}
	}
	slices.Sort(missing)
	slices.Sort(stale)
	if len(missing) > 0 || len(stale) > 0 {
		t.Fatalf("activity-words.ts: no sentence for %q; sentences for operations that do not exist %q", missing, stale)
	}
	if len(ops) < 90 {
		t.Fatalf("only %d operations found", len(ops))
	}
	t.Logf("%d operations, each with a sentence", len(ops))
}

// A change's handler can add an id its address does not hold and a variant
// word; the recorder keeps them as the record allows.
func TestActivityHandlerNotes(t *testing.T) {
	store := openActivity(t, filepath.Join(realTempDir(t), "activity"))
	mux := newRouteMux()
	a := humago.New(mux, huma.DefaultConfig("test", "0"))
	type stateIn struct {
		AccountID string `path:"account_id"`
		Body      struct {
			State string `json:"state"`
		}
	}
	huma.Register(a, huma.Operation{OperationID: "set-website-state", Method: "POST", Path: "/api/v1/websites/sites/{account_id}/state"},
		func(ctx context.Context, in *stateIn) (*struct{}, error) {
			noteActivityVariant(ctx, in.Body.State)
			// The address's id wins over one a handler notes by its name.
			noteActivityID(ctx, "account_id", "someoneelse")
			return nil, nil
		})
	huma.Register(a, huma.Operation{OperationID: "create-database", Method: "POST", Path: "/api/v1/databases"},
		func(ctx context.Context, _ *struct{}) (*struct{}, error) {
			noteActivityID(ctx, "name", "shop_db")
			noteActivityID(ctx, "account_id", "acc00000000000000000000000000001")
			// Not kept: a value the record does not keep, a bad name, a
			// token, and a variant this operation does not list.
			noteActivityID(ctx, "path", "/home/shop/secret.txt")
			noteActivityID(ctx, "bad name", "x")
			noteActivityID(ctx, "token", "sfr_"+strings.Repeat("a", 32))
			noteActivityVariant(ctx, "suspended")
			return nil, nil
		})
	rec := &activityRecorder{store: store, mux: mux, api: a}
	serve := func(method, path, body string) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w, r, done := rec.watch(httptest.NewRecorder(), r)
		defer done()
		noteActivity(r, operator.Principal{Actor: "local-operator"})
		mux.ServeHTTP(w, r)
	}
	serve("POST", "/api/v1/websites/sites/acc00000000000000000000000000002/state", `{"state":"suspended"}`)
	serve("POST", "/api/v1/websites/sites/acc00000000000000000000000000002/state", `{"state":"active"}`)
	serve("POST", "/api/v1/websites/sites/acc00000000000000000000000000002/state", `{"state":"deleted"}`)
	serve("POST", "/api/v1/databases", `{}`)
	// Outside a recorded change the notes do nothing.
	noteActivityID(context.Background(), "name", "x")
	noteActivityVariant(context.Background(), "active")
	store.Sync()
	page, _ := store.List(activitylog.Query{})
	if len(page.Items) != 4 {
		t.Fatalf("%+v", page.Items)
	}
	db, other, active, suspended := page.Items[0], page.Items[1], page.Items[2], page.Items[3]
	if suspended.Variant != "suspended" || active.Variant != "active" || other.Variant != "" || suspended.IDs["account_id"] != "acc00000000000000000000000000002" {
		t.Fatalf("variants: %+v %+v %+v", suspended, active, other)
	}
	want := map[string]string{"name": "shop_db", "account_id": "acc00000000000000000000000000001"}
	if db.Operation != "create-database" || db.Variant != "" || len(db.IDs) != 2 || db.IDs["name"] != want["name"] || db.IDs["account_id"] != want["account_id"] {
		t.Fatalf("create: %+v", db)
	}
}

// The Hosting accounts screen's own state route says which of the two it
// was and names the account's domain; a change that failed names nothing
// the handler did not get from the account service.
func TestActivityAccountStateIsNamed(t *testing.T) {
	a := newActivityFixture(t)
	cookie, csrf := websiteSignIn(t, a.siteFixture)
	path := "/api/v1/accounts/" + a.site.AccountID + "/state"
	w := websiteRequest(a.handler, "POST", path, map[string]any{"state": "suspended", "expected_revision": a.site.Revision, "reason": "billing"}, cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("suspend: %d %s", w.Code, w.Body.String())
	}
	e := a.newest(t)
	wantEntry(t, e, "local-operator", false, "set-account-state", map[string]string{"id": a.site.AccountID, "domain": "example.com"}, 200)
	if e.Variant != "suspended" {
		t.Fatalf("variant %+v", e)
	}
	// A stale revision: refused by the account service, so no domain.
	w = websiteRequest(a.handler, "POST", path, map[string]any{"state": "active", "expected_revision": a.site.Revision, "reason": "billing"}, cookie, csrf)
	e = a.newest(t)
	wantEntry(t, e, "local-operator", false, "set-account-state", map[string]string{"id": a.site.AccountID}, w.Code)
	if w.Code < 400 || e.Variant != "active" {
		t.Fatalf("stale: %d %+v", w.Code, e)
	}
}

// The read route answers count, since, variant and skipped, and limit.
func TestActivityReadCountAndLimit(t *testing.T) {
	a := newActivityFixture(t)
	cookie, csrf := websiteSignIn(t, a.siteFixture)
	for i := 0; i < 4; i++ {
		websiteRequest(a.handler, "POST", sitePath(a.site, "state"), map[string]any{"state": "suspended", "expected_revision": 999}, cookie, csrf)
	}
	a.store.Sync()
	page := activityRead(t, a.handler, "", cookie)
	if len(page.Items) != 1 || page.Items[0].Count != 4 || page.Items[0].Since.After(page.Items[0].At) || page.Items[0].Variant != "suspended" || page.Items[0].IDs["domain"] != "example.com" || page.Items[0].Skipped != 0 {
		t.Fatalf("repeats: %+v", page)
	}
	// Different changes, to page through.
	for i := 0; i < 60; i++ {
		other := a.site
		other.AccountID = fmt.Sprintf("acc%029d", i+100)
		websiteRequest(a.handler, "POST", sitePath(other, "state"), map[string]any{"state": "active"}, cookie, csrf)
	}
	a.store.Sync()
	if got := activityRead(t, a.handler, "", cookie); len(got.Items) != 50 || got.NextCursor == "" || got.Items[0].Count != 1 || !got.Items[0].Since.Equal(got.Items[0].At) {
		t.Fatalf("default limit: %d next %q", len(got.Items), got.NextCursor)
	}
	if got := activityRead(t, a.handler, "?limit=7", cookie); len(got.Items) != 7 {
		t.Fatalf("limit 7: %d", len(got.Items))
	}
	if got := activityRead(t, a.handler, "?limit=200", cookie); len(got.Items) != 61 || got.NextCursor != "" {
		t.Fatalf("limit 200: %d", len(got.Items))
	}
	for _, bad := range []string{"?limit=0", "?limit=201", "?limit=-3", "?limit=abc"} {
		if w := websiteRequest(a.handler, "GET", activityPath+bad, nil, cookie, ""); w.Code != 422 {
			t.Fatalf("%s: %d", bad, w.Code)
		}
	}
}

// The line for a deleted website is the one that has to name it: nothing
// else does once it is gone. The name is the server's, never the typed one.
func TestActivityNamesADeletedWebsite(t *testing.T) {
	a := newActivityFixture(t)
	cookie, csrf := websiteSignIn(t, a.siteFixture)
	named := map[string]string{"account_id": a.site.AccountID, "domain": "example.com"}
	remove := func(domain string) int {
		return websiteRequest(a.handler, "POST", sitePath(a.site, "delete"), map[string]any{"confirm_domain": domain, "expected_revision": a.site.Revision}, cookie, csrf).Code
	}
	if code := remove("typed.example.net"); code != 422 {
		t.Fatalf("a wrong domain: HTTP %d", code)
	}
	wantEntry(t, a.newest(t), "local-operator", false, "delete-website", named, 422)
	if code := remove("example.com"); code != 200 {
		t.Fatalf("delete: HTTP %d", code)
	}
	wantEntry(t, a.newest(t), "local-operator", false, "delete-website", named, 200)
}
