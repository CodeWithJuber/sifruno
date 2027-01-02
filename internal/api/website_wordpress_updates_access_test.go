package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/activitylog"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/sitebackups"
	"sifruno/internal/wizard"
)

// Who may check a website's WordPress for updates and install them, and how
// often a customer may.

// wpCustomerBroker checks, backs up and updates. A check waits for gate when
// it is set, and takes what takes does.
type wpCustomerBroker struct {
	*wpUpdateBroker
	runner *wizard.Runner
	cmu    sync.Mutex
	gate   chan struct{}
	began  chan struct{}
	checks []string
	takes  func() error
}

func (b *wpCustomerBroker) WordPressUpdates(ctx context.Context, id string, _ hostaccounts.WordPressUpdatesInput, actor string) (hostaccounts.WordPressUpdates, error) {
	b.cmu.Lock()
	b.checks = append(b.checks, id+" "+actor)
	gate, began, takes := b.gate, b.began, b.takes
	b.cmu.Unlock()
	if takes != nil {
		if err := takes(); err != nil {
			return hostaccounts.WordPressUpdates{}, err
		}
	}
	if gate != nil {
		began <- struct{}{}
		select {
		case <-gate:
		case <-ctx.Done():
			return hostaccounts.WordPressUpdates{}, ctx.Err()
		}
	}
	return hostaccounts.WordPressUpdates{Version: "6.7.2", Core: []hostaccounts.WordPressUpdate{}, Themes: []hostaccounts.WordPressUpdate{},
		Plugins: []hostaccounts.WordPressUpdate{{Name: "akismet", Version: "5.3", UpdateVersion: "5.4"}}}, nil
}

// wpAccess is a server with two WordPress websites, example.com (site) and
// other.example (elsewhere), backup storage, and a record of who did what.
type wpAccess struct {
	siteFixture
	b               *wpCustomerBroker
	m               *sitebackups.Manager
	record          *activitylog.Store
	clock           *testClock
	site, elsewhere Website
	admin           *http.Cookie
	csrf            string
}

func newWPAccess(t *testing.T) *wpAccess {
	t.Helper()
	_, clock := fakeLookups(t)
	f, runner, broker, databases, site := actionsFixture(t)
	b := &wpCustomerBroker{wpUpdateBroker: &wpUpdateBroker{backupBroker: &backupBroker{sitesBroker: broker, configured: true}}, runner: runner}
	m, err := sitebackups.Open(filepath.Join(realTempDir(t), "site-backups.json"), b, siteRegistry{databases})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Wait)
	m.SetHomeCheck(func(context.Context, string) (int, error) { return 200, nil }, time.Millisecond)
	record, err := activitylog.Open(filepath.Join(realTempDir(t), "activity"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(record.Sync)
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, Backups: m, Activity: record, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	a := &wpAccess{siteFixture: f, b: b, m: m, record: record, clock: clock, site: site}
	makeSite(t, runner, "other.example", "8.3")
	a.admin, a.csrf = websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, a.admin, "")
	var list struct{ Sites []Website }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil {
		t.Fatalf("websites: %d %s", w.Code, w.Body)
	}
	i := slices.IndexFunc(list.Sites, func(s Website) bool { return s.Domain == "other.example" })
	if i < 0 {
		t.Fatalf("no second website: %s", w.Body)
	}
	a.elsewhere = list.Sites[i]
	return a
}

// wpCaller asks as one session or token.
type wpCaller func(method, path string, body any) *httptest.ResponseRecorder

func (a *wpAccess) as(cookie *http.Cookie, csrf string) wpCaller {
	return func(method, path string, body any) *httptest.ResponseRecorder {
		if method == http.MethodGet {
			return websiteRequest(a.handler, method, path, nil, cookie, "")
		}
		return websiteRequest(a.handler, method, path, body, cookie, csrf)
	}
}

func (a *wpAccess) customer(t *testing.T, name string, websites ...string) wpCaller {
	t.Helper()
	return a.as(customerSession(t, a.siteFixture, a.admin, a.csrf, name, loopback(a.siteFixture), websites...))
}

// person adds one to the customer and signs it in.
func (a *wpAccess) person(t *testing.T, customer, username string) wpCaller {
	t.Helper()
	w := websiteRequest(a.handler, "POST", "/api/v1/session/customers/"+customer+"/people", map[string]string{"username": username, "name": "Ali"}, a.admin, a.csrf)
	var made operator.PersonSetupLink
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &made) != nil {
		t.Fatalf("add a person: %d %s", w.Code, w.Body)
	}
	return a.as(setUpFromLink(t, a.handler, made.SetupLink))
}

// check asks for the updates, a while after any check before it.
func (a *wpAccess) check(ask wpCaller, site Website) *httptest.ResponseRecorder {
	a.clock.add(time.Minute)
	return ask("GET", sitePath(site, "wordpress-updates"), nil)
}

// update starts "Update all" and waits for its end.
func (a *wpAccess) update(ask wpCaller, site Website) *httptest.ResponseRecorder {
	w := ask("POST", sitePath(site, "wordpress-updates"), map[string]any{"expected_revision": site.Revision, "plugins": []string{"akismet"}})
	a.m.Wait()
	return w
}

func TestWhoMayUpdateWordPress(t *testing.T) {
	defer func(n int) { wordPressUpdatesADay = n }(wordPressUpdatesADay)
	wordPressUpdatesADay = 4 // one for each customer's session below
	a := newWPAccess(t)
	alice := a.customer(t, "alice", a.site.AccountID)
	mallory := a.customer(t, "mallory", a.elsewhere.AccountID)
	agency := a.customer(t, "agency", a.site.AccountID)
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/customers/agency/reseller", map[string]int{"customers": 5}, a.admin, a.csrf); w.Code != 200 {
		t.Fatalf("the grant: %d %s", w.Code, w.Body)
	}
	w := agency("POST", "/api/v1/session/my-customers", map[string]any{"username": "bakery", "websites": []string{a.site.AccountID}})
	var made operator.CustomerSetupLink
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &made) != nil {
		t.Fatalf("the reseller's customer: %d %s", w.Code, w.Body)
	}
	bakery := a.as(setUpFromLink(t, a.handler, made.SetupLink))
	resells := a.customer(t, "resells", a.elsewhere.AccountID)
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/customers/resells/reseller", map[string]int{"customers": 5}, a.admin, a.csrf); w.Code != 200 {
		t.Fatalf("the other grant: %d %s", w.Code, w.Body)
	}
	// An admin in a session of its own, which looks at the panel as alice.
	viewing, viewingCSRF := websiteSignIn(t, a.siteFixture)
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, viewing, viewingCSRF); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body)
	}
	token := func(scope string) wpCaller {
		made := createScopedToken(t, a.siteFixture, a.admin, a.csrf, scope)
		return func(method, path string, body any) *httptest.ResponseRecorder {
			return clientRequest(a.handler, false, method, path, made, body)
		}
	}
	for _, tc := range []struct {
		name        string
		ask         wpCaller
		read, start int
		actor       string
	}{
		{"an admin", a.as(a.admin, a.csrf), 200, 202, "local-operator"},
		{"an admin viewing as its customer", a.as(viewing, viewingCSRF), 200, 202, "admin:local-operator as customer:alice"},
		{"its customer", alice, 200, 202, "customer:alice"},
		{"a person of its customer", a.person(t, "alice", "alice.ali"), 200, 202, "customer:alice.ali"},
		{"a customer without it", mallory, 404, 404, ""},
		{"a person of a customer without it", a.person(t, "mallory", "mallory.eve"), 404, 404, ""},
		{"the reseller who has it", agency, 200, 202, "customer:agency"},
		{"that reseller's customer", bakery, 200, 202, "customer:bakery"},
		{"a reseller without it", resells, 404, 404, ""},
		// API tokens are as they were: the admin's may, a billing system's
		// may not, and one that only looks starts nothing.
		{"an admin's token", token("admin"), 200, 202, "local-operator"},
		{"a token for websites", token("websites"), 403, 403, ""},
		{"a token for websites and sign-in", token("websites_sign_in"), 403, 403, ""},
		{"a token that only looks", token("look"), 403, 403, ""},
		{"nobody", a.as(nil, ""), 401, 401, ""},
	} {
		checks, backups, updates := len(a.b.checks), len(a.b.backups), len(a.b.updates)
		if w := a.check(tc.ask, a.site); w.Code != tc.read {
			t.Errorf("%s, check: %d, want %d: %s", tc.name, w.Code, tc.read, w.Body)
		}
		w := a.update(tc.ask, a.site)
		if w.Code != tc.start {
			t.Errorf("%s, update: %d, want %d: %s", tc.name, w.Code, tc.start, w.Body)
		}
		if tc.start != 202 {
			if len(a.b.checks) != checks || len(a.b.backups) != backups || len(a.b.updates) != updates {
				t.Errorf("%s was refused and something ran", tc.name)
			}
			continue
		}
		// The backup is made first, whoever asked, and the record says who.
		last := a.m.Site(a.site.AccountID).LastUpdate
		if len(a.b.backups) != backups+1 || len(a.b.updates) != updates+1 || last == nil || last.Status != "succeeded" || last.Snapshot == "" {
			t.Errorf("%s: %d backups, %d updates, %+v", tc.name, len(a.b.backups)-backups, len(a.b.updates)-updates, last)
			continue
		}
		if last.Actor != tc.actor || !strings.HasSuffix(a.b.checks[len(a.b.checks)-1], last.Actor) {
			t.Errorf("%s: recorded as %q, checked as %q, want %q", tc.name, last.Actor, a.b.checks[len(a.b.checks)-1], tc.actor)
		}
	}

	// Somebody else's website answers as one that does not exist.
	gone := a.site
	gone.AccountID = strings.Repeat("0", 32)
	for name, ask := range map[string]func(wpCaller, Website) *httptest.ResponseRecorder{"check": a.check, "update": a.update} {
		theirs, none := ask(mallory, a.site), ask(mallory, gone)
		if theirs.Code != 404 || none.Code != 404 || theirs.Body.String() != none.Body.String() {
			t.Errorf("%s: another's %d %s, none %d %s", name, theirs.Code, theirs.Body, none.Code, none.Body)
		}
	}

	// Activity, newest first: who started an update of which website.
	a.record.Sync()
	w = websiteRequest(a.handler, "GET", activityPath, nil, a.admin, "")
	var page ActivityPage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil {
		t.Fatalf("the record: %d %s", w.Code, w.Body)
	}
	var who []string
	for _, e := range page.Items {
		if e.Operation == "update-website-wordpress" && e.Status == 202 {
			if e.IDs["domain"] != a.site.Domain && e.IDs["account_id"] != a.site.AccountID {
				t.Errorf("names no website: %+v", e)
			}
			who = append(who, e.Actor)
		}
	}
	for _, want := range []string{"customer:alice", "customer:alice.ali", "customer:agency", "customer:bakery", "local-operator"} {
		if !slices.Contains(who, want) {
			t.Errorf("Activity has no update by %s: %q", want, who)
		}
	}
	if len(who) != 7 {
		t.Errorf("Activity has %d updates, want 7: %q", len(who), who)
	}

	// A login that is turned off does nothing, and is asked to sign in.
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/customers/alice/state", map[string]bool{"disabled": true}, a.admin, a.csrf); w.Code != 200 {
		t.Fatalf("turn off: %d %s", w.Code, w.Body)
	}
	updates := len(a.b.updates)
	if r, s := a.check(alice, a.site), a.update(alice, a.site); r.Code != 401 || s.Code != 401 || len(a.b.updates) != updates {
		t.Errorf("turned off: check %d %s, update %d %s", r.Code, r.Body, s.Code, s.Body)
	}
}

// What a customer reads when it cannot be done says so, and names its host
// where only the admin can act.
func TestACustomerReadsWhyWordPressWasNotUpdated(t *testing.T) {
	a := newWPAccess(t)
	alice := a.customer(t, "alice", a.site.AccountID)

	a.b.configured = false
	if w := a.update(alice, a.site); w.Code != 409 || problemDetail(t, w) != wordPressUpdateNoBackup || len(a.b.updates) != 0 {
		t.Errorf("no backup storage: %d %s", w.Code, w.Body)
	}
	if w := a.update(a.as(a.admin, a.csrf), a.site); w.Code != 409 || problemDetail(t, w) != backupsNoStorage || len(a.b.updates) != 0 {
		t.Errorf("no backup storage, an admin: %d %s", w.Code, w.Body)
	}
	a.b.configured = true

	// A backup that fails stops the update, and the page says why.
	a.b.backupErr = &hostaccounts.BackupError{Step: "connect", Detail: "ssh: connect to host backup.example.com port 22: Connection refused"}
	if w := a.update(alice, a.site); w.Code != 202 || len(a.b.updates) != 0 {
		t.Fatalf("a backup that fails: %d %s, %d updates", w.Code, w.Body, len(a.b.updates))
	}
	w := alice("GET", sitePath(a.site, "backups"), nil)
	var view SiteBackups
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil || view.LastUpdate == nil {
		t.Fatalf("the result: %d %s", w.Code, w.Body)
	}
	if want := "Nothing was updated, because the backup before the update failed. The backup storage server could not be reached, so nothing was backed up."; view.LastUpdate.Message != want || view.LastUpdate.Status != "failed" || view.LastUpdate.Snapshot != "" {
		t.Errorf("the result: %+v", view.LastUpdate)
	}
	plainForBoth(t, "the result", view.LastUpdate.Message)
	a.b.backupErr = nil

	// A suspended website is neither checked nor updated.
	checks := len(a.b.checks)
	a.b.sitesBroker.mu.Lock()
	a.b.sitesBroker.accounts[0].State = "suspended"
	a.b.sitesBroker.mu.Unlock()
	for name, w := range map[string]*httptest.ResponseRecorder{"check": a.check(alice, a.site), "update": a.update(alice, a.site)} {
		if w.Code != 409 || problemDetail(t, w) != wordPressUpdatesNotLive {
			t.Errorf("suspended, %s: %d %s", name, w.Code, w.Body)
		}
	}
	if len(a.b.checks) != checks || len(a.b.updates) != 0 {
		t.Error("a suspended website's WordPress ran")
	}

	for name, words := range map[string]string{
		"no check yet": wordPressUpdatesNotSetUp, "no WordPress": wordPressUpdatesNotWP, "not live": wordPressUpdatesNotLive, "busy": wordPressUpdatesBusy,
		"failed": wordPressUpdatesFailed, "no answer": wordPressUpdatesNoAnswer, "still on": wordPressUpdatesStillOn, "too soon": wordPressUpdatesTooSoon,
		"rest": fmt.Sprintf(wordPressUpdatesRest, "12 minutes"), "not listed": wordPressUpdateNotListed, "too often": fmt.Sprintf(wordPressUpdateTooOften, 3, "5 hours"),
		"in turn": wordPressUpdatesInTurn, "no update yet": wordPressUpdateNotSetUp, "no backup": wordPressUpdateNoBackup, "slot": wordPressUpdateBusySlot,
		"nothing": wordPressUpdateNothing, "bad name": wordPressUpdateBadName, "too many": wordPressUpdateTooMany, "other kind": wordPressUpdateNotWP,
	} {
		plainForBoth(t, name, words)
	}
}

// One customer has one check at a time over all its websites and a few
// seconds between two, and the server runs a few for customers at once. A
// check goes on in the website also when the page that asked has gone, so it
// counts until it ends. An admin's checks are not counted.
func TestACustomersUpdateChecksAreLimited(t *testing.T) {
	a := newWPAccess(t)
	alice := a.customer(t, "alice", a.site.AccountID, a.elsewhere.AccountID)
	ali := a.person(t, "alice", "alice.ali")
	bob := a.customer(t, "bob", a.elsewhere.AccountID)
	admin := a.as(a.admin, a.csrf)
	ask := func(as wpCaller, site Website) *httptest.ResponseRecorder {
		return as("GET", sitePath(site, "wordpress-updates"), nil)
	}
	refused := func(name string, w *httptest.ResponseRecorder, words string) {
		t.Helper()
		if w.Code != 429 || problemDetail(t, w) != words || w.Header().Get("Retry-After") == "" {
			t.Errorf("%s: %d %q %s", name, w.Code, w.Header().Get("Retry-After"), w.Body)
		}
	}

	if w := ask(alice, a.site); w.Code != 200 {
		t.Fatalf("the first: %d %s", w.Code, w.Body)
	}
	refused("again at once", ask(alice, a.site), wordPressUpdatesTooSoon)
	refused("her other website", ask(alice, a.elsewhere), wordPressUpdatesTooSoon)
	refused("a person of hers", ask(ali, a.site), wordPressUpdatesTooSoon)
	for range 2 {
		if w := ask(admin, a.site); w.Code != 200 {
			t.Errorf("an admin: %d %s", w.Code, w.Body)
		}
	}
	a.clock.add(dnsCheckInterval)

	// While one runs, and the page that asked for it is gone.
	gate := make(chan struct{})
	a.b.cmu.Lock()
	a.b.gate, a.b.began = gate, make(chan struct{}, 4)
	a.b.cmu.Unlock()
	var running sync.WaitGroup
	hold := func(name string, site Website, cookie *http.Cookie) context.CancelFunc {
		ctx, leave := context.WithCancel(t.Context())
		r := httptest.NewRequest("GET", "http://127.0.0.1:8080"+sitePath(site, "wordpress-updates"), nil).WithContext(ctx)
		r.RemoteAddr = "127.0.0.1:14000"
		r.AddCookie(cookie)
		running.Go(func() {
			w := httptest.NewRecorder()
			a.handler.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Errorf("%s: %d %s", name, w.Code, w.Body)
			}
		})
		<-a.b.began
		return leave
	}
	carol, _ := customerSession(t, a.siteFixture, a.admin, a.csrf, "carol", loopback(a.siteFixture), a.site.AccountID, a.elsewhere.AccountID)
	leave := hold("carol", a.site, carol)
	a.b.cmu.Lock()
	a.b.gate = nil // only hers waits
	a.b.cmu.Unlock()
	leave()
	a.clock.add(time.Minute)
	refused("the page has gone", ask(a.as(carol, ""), a.elsewhere), wordPressUpdatesStillOn)
	dnsCheckRunning = 1
	refused("the server's turn", ask(bob, a.elsewhere), wordPressUpdatesInTurn)
	close(gate)
	running.Wait()
	if w := ask(bob, a.elsewhere); w.Code != 200 {
		t.Errorf("after it: %d %s", w.Code, w.Body)
	}

	// Installing them has the website's one place for a job.
	a.b.backupBroker.gate = make(chan struct{})
	start := func(as wpCaller, site Website) *httptest.ResponseRecorder {
		return as("POST", sitePath(site, "wordpress-updates"), map[string]any{"expected_revision": site.Revision, "plugins": []string{"akismet"}})
	}
	if w := start(alice, a.site); w.Code != 202 {
		t.Fatalf("the first update: %d %s", w.Code, w.Body)
	}
	for name, as := range map[string]wpCaller{"again": alice, "a person": ali, "an admin": admin} {
		if w := start(as, a.site); w.Code != 409 || problemDetail(t, w) != wordPressUpdateBusySlot {
			t.Errorf("%s while it runs: %d %s", name, w.Code, w.Body)
		}
	}
	close(a.b.backupBroker.gate)
	a.m.Wait()
	if len(a.b.updates) != 1 {
		t.Errorf("%d updates ran", len(a.b.updates))
	}
}

// Each update keeps a full backup for a week, so a website's customers, the
// people on their logins and its reseller together start a few a day. One
// whose backup failed is not counted; an admin's are not limited.
func TestAWebsitesUpdatesAreFewADay(t *testing.T) {
	a := newWPAccess(t)
	alice := a.customer(t, "alice", a.site.AccountID, a.elsewhere.AccountID)
	ali := a.person(t, "alice", "alice.ali")
	bob := a.customer(t, "bob", a.site.AccountID)
	viewing, viewingCSRF := websiteSignIn(t, a.siteFixture)
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, viewing, viewingCSRF); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body)
	}
	a.b.backupErr = &hostaccounts.BackupError{Step: "connect", Detail: "no answer"}
	for range wordPressUpdatesADay + 1 {
		if w := a.update(alice, a.site); w.Code != 202 {
			t.Fatalf("its backup failed: %d %s", w.Code, w.Body)
		}
	}
	a.b.backupErr = nil
	for i, as := range []wpCaller{alice, ali, bob} {
		if w := a.update(as, a.site); w.Code != 202 {
			t.Fatalf("update %d: %d %s", i+1, w.Code, w.Body)
		}
	}
	backups := len(a.b.backups)
	for name, as := range map[string]wpCaller{"its customer": alice, "a person": ali, "its other customer": bob} {
		w := a.update(as, a.site)
		if want := fmt.Sprintf(wordPressUpdateTooOften, 3, "24 hours"); w.Code != 429 || problemDetail(t, w) != want || w.Header().Get("Retry-After") == "" {
			t.Errorf("%s: %d %q %s", name, w.Code, w.Header().Get("Retry-After"), w.Body)
		}
	}
	if len(a.b.backups) != backups {
		t.Error("a refused update made a backup")
	}
	for name, as := range map[string]wpCaller{"an admin": a.as(a.admin, a.csrf), "an admin viewing as its customer": a.as(viewing, viewingCSRF)} {
		if w := a.update(as, a.site); w.Code != 202 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if w := a.update(alice, a.elsewhere); w.Code != 202 {
		t.Errorf("her other website: %d %s", w.Code, w.Body)
	}
}

// After a check, its website's customers may update what it listed and
// nothing else; without one the server has nothing to compare with.
func TestACustomerUpdatesWhatTheCheckListed(t *testing.T) {
	a := newWPAccess(t)
	alice, admin := a.customer(t, "alice", a.site.AccountID, a.elsewhere.AccountID), a.as(a.admin, a.csrf)
	start := func(as wpCaller, site Website, body map[string]any) *httptest.ResponseRecorder {
		body["expected_revision"] = site.Revision
		w := as("POST", sitePath(site, "wordpress-updates"), body)
		a.m.Wait()
		return w
	}
	if w := a.check(alice, a.site); w.Code != 200 {
		t.Fatalf("the check: %d %s", w.Code, w.Body)
	}
	for name, body := range map[string]map[string]any{
		"another plugin": {"plugins": []string{"akismet", "no-such-plugin"}}, "a theme": {"themes": []string{"akismet"}}, "WordPress itself": {"core": true, "plugins": []string{"akismet"}},
	} {
		if w := start(alice, a.site, body); w.Code != 422 || problemDetail(t, w) != wordPressUpdateNotListed {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if len(a.b.backups) != 0 {
		t.Fatal("a refused update made a backup")
	}
	for name, w := range map[string]*httptest.ResponseRecorder{
		"what it listed":        start(alice, a.site, map[string]any{"plugins": []string{"akismet"}}),
		"an admin":              start(admin, a.site, map[string]any{"themes": []string{"twentytwentyfive"}}),
		"a website not checked": start(alice, a.elsewhere, map[string]any{"core": true}),
	} {
		if w.Code != 202 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}

// While a job has the website's backup slot, a check would hold the website
// when the update comes to its own part.
func TestNoUpdateCheckWhileAJobRuns(t *testing.T) {
	a := newWPAccess(t)
	alice, admin := a.customer(t, "alice", a.site.AccountID, a.elsewhere.AccountID), a.as(a.admin, a.csrf)
	a.b.backupBroker.gate = make(chan struct{})
	if w := alice("POST", sitePath(a.site, "wordpress-updates"), map[string]any{"expected_revision": a.site.Revision, "plugins": []string{"akismet"}}); w.Code != 202 {
		t.Fatalf("the update: %d %s", w.Code, w.Body)
	}
	for name, as := range map[string]wpCaller{"its customer": alice, "an admin": admin} {
		if w := a.check(as, a.site); w.Code != 409 || problemDetail(t, w) != wordPressUpdatesBusy {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	// A refused check is none: her next one does not wait for it.
	if w := alice("GET", sitePath(a.elsewhere, "wordpress-updates"), nil); w.Code != 200 || len(a.b.checks) != 1 {
		t.Errorf("her other website: %d %s, checks %q", w.Code, w.Body, a.b.checks)
	}
	close(a.b.backupBroker.gate)
	a.m.Wait()
	if w := a.check(alice, a.site); w.Code != 200 {
		t.Errorf("after it: %d %s", w.Code, w.Body)
	}
}

// A check holds the website, so its customers cannot run long ones back to
// back to keep it from being suspended or changed.
func TestAWebsiteRestsAfterALongCheck(t *testing.T) {
	a := newWPAccess(t)
	alice := a.customer(t, "alice", a.site.AccountID, a.elsewhere.AccountID)
	bob := a.customer(t, "bob", a.site.AccountID)
	ask := func(as wpCaller, site Website) *httptest.ResponseRecorder {
		return as("GET", sitePath(site, "wordpress-updates"), nil)
	}
	// Three minutes, then WP-CLI is stopped at the limit.
	a.b.takes = func() error { a.clock.add(3 * time.Minute); return errors.New("stopped") }
	if w := ask(alice, a.site); w.Code != 503 {
		t.Fatalf("a check that was stopped: %d %s", w.Code, w.Body)
	}
	a.b.takes = nil
	a.clock.add(time.Minute)
	checks := len(a.b.checks)
	for name, as := range map[string]wpCaller{"its customer": alice, "its other customer": bob} {
		if w := ask(as, a.site); w.Code != 429 || problemDetail(t, w) != fmt.Sprintf(wordPressUpdatesRest, "11 minutes") || w.Header().Get("Retry-After") != "660" {
			t.Errorf("%s: %d %q %s", name, w.Code, w.Header().Get("Retry-After"), w.Body)
		}
	}
	if len(a.b.checks) != checks {
		t.Error("a refused check ran")
	}
	if w := ask(alice, a.elsewhere); w.Code != 200 {
		t.Errorf("her other website: %d %s", w.Code, w.Body)
	}
	if w := ask(a.as(a.admin, a.csrf), a.site); w.Code != 200 {
		t.Errorf("an admin: %d %s", w.Code, w.Body)
	}
	a.clock.add(11 * time.Minute)
	if w := ask(alice, a.site); w.Code != 200 {
		t.Errorf("when it has rested: %d %s", w.Code, w.Body)
	}
}

func TestWaitWords(t *testing.T) {
	for wait, want := range map[time.Duration]string{
		time.Second: "1 minute", time.Minute: "1 minute", 61 * time.Second: "2 minutes", 59 * time.Minute: "59 minutes",
		59*time.Minute + time.Second: "1 hour", 61 * time.Minute: "2 hours", 24*time.Hour - time.Second: "24 hours",
	} {
		if got := waitWords(wait); got != want {
			t.Errorf("%s: %q, want %q", wait, got, want)
		}
	}
}

// A plan can be without it, by itself: for the website's customer and for an
// admin who looks at the panel as that customer, not for the admin. A plan
// saved before this tool was there has it.
func TestAPlanWithoutWordPressUpdates(t *testing.T) {
	c := newPlanToolsCustomer(t)
	path := "/api/v1/websites/sites/" + c.less + "/wordpress-updates"
	body := map[string]any{"expected_revision": 1, "core": true}
	both := func(name string, want bool, ask func(method string) (int, string)) {
		t.Helper()
		for _, method := range []string{"GET", "POST"} {
			if code, answer := ask(method); planRefused(code, answer) != want {
				t.Errorf("%s, %s: refused for the plan %t, want %t: %d %s", name, method, !want, want, code, answer)
			}
		}
	}
	customer := func(method string) (int, string) { return c.ask(method, path, body) }
	admin := func(method string) (int, string) {
		w := websiteRequest(c.handler, method, path, body, c.cookie, c.csrf)
		return w.Code, w.Body.String()
	}
	// The plan as older versions left it: other tools off, this one unnamed.
	both("a plan from before", false, customer)
	c.without(t, "wordpress", "backups")
	both("without the sign-in and Backups", false, customer)
	c.without(t, "wordpress_updates")
	both("its customer", true, customer)
	both("an admin", false, admin)
	if code, answer := c.ask("POST", "/api/v1/websites/sites/"+c.less+"/wordpress-login", map[string]any{}); planRefused(code, answer) {
		t.Errorf("the sign-in went with it: %d %s", code, answer)
	}
	if w := c.post("/api/v1/session/view-as", map[string]string{"username": "alice"}); w.Code != http.StatusOK {
		t.Fatalf("view as: %d %s", w.Code, w.Body)
	}
	both("viewing as the customer", true, admin)
	if code, answer := c.ask("GET", strings.Replace(path, c.less, c.all, 1), nil); planRefused(code, answer) {
		t.Errorf("a plan with it: %d %s", code, answer)
	}
}
