package api

import (
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"sifruno/internal/activitylog"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/servers"
	"sifruno/internal/suspendnote"
	"sifruno/internal/wizard"
)

// twoPanels is this panel and another one, both real: their own operators,
// handlers and records. The other one is behind a TLS listener, as on a
// network, and has one website, example.com.
type twoPanels struct {
	siteFixture
	t           *testing.T
	cookie      *http.Cookie
	csrf        string
	store       *servers.Store
	activity    *activitylog.Store
	id          string // the other server's, here
	revision    uint64
	other       siteFixture
	otherRunner *wizard.Runner
	otherBroker *sitesBroker
	otherRecord *activitylog.Store
	otherCookie *http.Cookie
	otherCSRF   string
	site        Website
	mu          sync.Mutex
	asked       []string // what the other panel was asked, "METHOD path"
	lose        string   // the end of a path whose answer is lost after it was done
	said        []string // every answer of this panel
}

func newTwoPanels(t *testing.T) *twoPanels {
	t.Helper()
	p := &twoPanels{t: t}
	hostingServicesErr = nil
	hostingServicesNow = hostaccounts.HostServices{Items: []hostaccounts.HostService{{ID: "web", State: "running"}, {ID: "email", State: "failed"}}}
	p.other, p.otherRunner, p.otherBroker, _, p.site = actionsFixture(t)
	notes, err := suspendnote.Open(filepath.Join(realTempDir(t), "notes"))
	if err != nil {
		t.Fatal(err)
	}
	p.otherRecord = openActivity(t, filepath.Join(realTempDir(t), "activity"))
	p.other.handler = New(Options{Operator: p.other.manager, Accounts: p.otherBroker, Wizard: p.otherRunner, SuspendNotes: notes, Activity: p.otherRecord, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	p.otherCookie, p.otherCSRF = websiteSignIn(t, p.other)

	remote := operator.Remote(p.other.handler, []string{"127.0.0.1"})
	listener := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.asked = append(p.asked, r.Method+" "+r.URL.Path)
		lost := p.lose != "" && strings.HasSuffix(r.URL.Path, p.lose)
		p.mu.Unlock()
		if lost {
			// The other panel does the work; its answer never arrives.
			remote.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		}
		remote.ServeHTTP(w, r)
	}))
	t.Cleanup(listener.Close)
	roots := x509.NewCertPool()
	roots.AddCert(listener.Certificate())

	own, runner, broker, _, _ := actionsFixture(t)
	p.siteFixture = own
	if p.store, err = servers.Open(filepath.Join(realTempDir(t), "servers")); err != nil {
		t.Fatal(err)
	}
	p.activity = openActivity(t, filepath.Join(realTempDir(t), "activity"))
	p.handler = New(Options{Operator: p.manager, Accounts: broker, Wizard: runner, Servers: p.store, Activity: p.activity, ServersClient: &servers.Client{TestRoots: roots, TestLoopback: true}, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	p.cookie, p.csrf = websiteSignIn(t, p.siteFixture)
	look := createScopedToken(t, p.other, p.otherCookie, p.otherCSRF, "look")
	var list ServerList
	p.read(p.do("POST", "", map[string]any{"name": "Web two", "address": listener.URL, "token": look, "expected_revision": 0}), 200, &list)
	p.id, p.revision = list.Servers[0].ID, list.Revision
	return p
}

// do asks this panel, under /api/v1/servers.
func (p *twoPanels) do(method, path string, body any) *httptest.ResponseRecorder {
	w := websiteRequest(p.handler, method, serversPath+path, body, p.cookie, p.csrf)
	p.said = append(p.said, w.Body.String())
	return w
}

func (p *twoPanels) read(w *httptest.ResponseRecorder, status int, into any) {
	p.t.Helper()
	if w.Code != status || into != nil && json.Unmarshal(w.Body.Bytes(), into) != nil {
		p.t.Fatalf("answer %d, want %d: %s", w.Code, status, w.Body.String())
	}
}

// manage saves a Websites only token of the other panel and returns it.
func (p *twoPanels) manage() string {
	p.t.Helper()
	token := createScopedToken(p.t, p.other, p.otherCookie, p.otherCSRF, "websites")
	p.read(p.do("POST", "/"+p.id+"/manage", map[string]any{"token": token, "expected_revision": p.revision}), 200, nil)
	return token
}

// sent is what the other panel was asked since the last time.
func (p *twoPanels) sent() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.asked
	p.asked = nil
	return out
}

func (p *twoPanels) loseAnswers(path string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lose = path
}

func (p *twoPanels) site1() string { return "/" + p.id + "/websites/" + p.site.AccountID }

func (p *twoPanels) now() ServerWebsite {
	p.t.Helper()
	var out ServerWebsite
	p.read(p.do("GET", p.site1(), nil), 200, &out)
	return out
}

func entry(t *testing.T, store *activitylog.Store, operation string) activitylog.Entry {
	t.Helper()
	store.Sync()
	page, err := store.List(activitylog.Query{})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(page.Items, func(e activitylog.Entry) bool { return e.Operation == operation })
	if i < 0 {
		t.Fatalf("no %s in the record", operation)
	}
	return page.Items[i]
}

var newWebsite = map[string]any{"domain": "new.example.com", "title": "New", "admin_user": "siteadmin", "admin_email": "me@example.com", "admin_password": wizardPassword, "php_version": "8.3"}

func TestManageWebsitesOnAnotherPanel(t *testing.T) {
	p := newTwoPanels(t)

	// What each server offers, as its services say.
	var readings ServerReadings
	p.read(p.do("GET", "/readings", nil), 200, &readings)
	other := readings.Others[0]
	if other.Reading == nil || other.Reading.Offers == nil || *other.Reading.Offers != (servers.LookOffers{Websites: "on", Email: "stopped", DNS: "off"}) || other.Manage {
		t.Fatalf("%+v", other)
	}
	if readings.This.Offers == nil || *readings.This.Offers != *other.Reading.Offers {
		t.Fatalf("this one: %+v", readings.This.Offers)
	}

	// Without the second token nothing is asked.
	p.sent()
	for _, w := range []*httptest.ResponseRecorder{p.do("GET", p.site1(), nil), p.do("POST", "/"+p.id+"/websites", newWebsite), p.do("GET", "/"+p.id+"/jobs/"+strings.Repeat("a", 32), nil),
		p.do("POST", p.site1()+"/state", map[string]any{"state": "suspended", "domain": "example.com", "expected_revision": 1})} {
		if w.Code != 409 || !strings.Contains(w.Body.String(), "no token for managing") {
			t.Errorf("without a token: %d %s", w.Code, w.Body.String())
		}
	}
	if got := p.sent(); len(got) != 0 {
		t.Fatalf("asked %v", got)
	}

	// Only a Websites only token is taken; nothing is saved otherwise.
	for _, scope := range []string{"look", "websites_sign_in", "admin"} {
		token := scopedToken(t, p.other.handler, p.otherCookie, p.otherCSRF, "Another "+scope, scope).Token
		if w := p.do("POST", "/"+p.id+"/manage", map[string]any{"token": token, "expected_revision": p.revision}); w.Code != 422 || problemError(t, w) != "token_not_taken" || !strings.Contains(w.Body.String(), "body.token") {
			t.Errorf("a %s token: %d %s", scope, w.Code, w.Body.String())
		}
	}
	if w := p.do("POST", "/"+p.id+"/manage", map[string]any{"token": "sfr_" + strings.Repeat("z", 43), "expected_revision": p.revision}); w.Code != 422 {
		t.Errorf("a wrong token: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(p.store.ManagePath()); err == nil {
		t.Fatal("a refused token was saved")
	}
	token := p.manage()
	if got := p.sent(); len(got) != 5 || slices.ContainsFunc(got, func(s string) bool { return s != "GET "+lookPath }) {
		t.Fatalf("checking a token asked %v", got)
	}
	var list ServerList
	p.read(p.do("GET", "", nil), 200, &list)
	if !list.Servers[0].Manage || list.Revision != p.revision {
		t.Fatalf("%+v", list)
	}

	// Suspend, with a reason.
	now := p.now()
	if now.Domain != "example.com" || now.State != "active" || now.Revision == 0 {
		t.Fatalf("%+v", now)
	}
	p.sent()
	suspend := map[string]any{"state": "suspended", "domain": "example.com", "reason": " Invoice 1042 is unpaid ", "expected_revision": now.Revision}
	var after ServerWebsite
	p.read(p.do("POST", p.site1()+"/state", suspend), 200, &after)
	if after.State != "suspended" || after.Reason != "Invoice 1042 is unpaid" || after.Revision == now.Revision {
		t.Fatalf("%+v", after)
	}
	if got := p.sent(); len(got) != 2 || got[0] != "GET /api/v1/websites/sites/"+p.site.AccountID || got[1] != "POST /api/v1/websites/sites/"+p.site.AccountID+"/state" {
		t.Fatalf("a suspend asked %v", got)
	}
	p.read(p.do("GET", "/readings", nil), 200, &readings)
	if got := readings.Others[0]; got.Reading == nil || got.Reading.Websites[0].State != "suspended" || !got.Manage {
		t.Fatalf("the page shows the state from before: %+v", got)
	}
	// Both records name it; neither has a token.
	e := entry(t, p.activity, "set-server-website-state")
	if e.Variant != "suspended" || e.Status != 200 || e.IDs["server"] != "127.0.0.1" || e.IDs["server_domain"] != "example.com" || e.IDs["domain"] != "" || e.IDs["account_id"] != "" {
		t.Errorf("here: %+v", e)
	}
	if e := entry(t, p.otherRecord, "set-website-state"); e.Variant != "suspended" || !e.Token || e.TokenName != "Token websites" || e.IDs["domain"] != "example.com" {
		t.Errorf("there: %+v", e)
	}

	// Pressed again, or for a website that is not the one shown.
	p.sent()
	for name, body := range map[string]map[string]any{
		"again":             suspend,
		"another domain":    {"state": "active", "domain": "shop.example.com", "expected_revision": after.Revision},
		"an old revision":   {"state": "active", "domain": "example.com", "expected_revision": now.Revision + 100},
		"no revision":       {"state": "active", "domain": "example.com"},
		"another state":     {"state": "deleted", "domain": "example.com", "expected_revision": after.Revision},
		"a resume's reason": {"state": "active", "domain": "example.com", "reason": "x", "expected_revision": after.Revision},
		"two lines":         {"state": "suspended", "domain": "example.com", "reason": "a\nb", "expected_revision": after.Revision},
	} {
		if w := p.do("POST", p.site1()+"/state", body); w.Code != 409 && w.Code != 422 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if got := p.sent(); slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "POST") }) {
		t.Errorf("sent %v", got)
	}
	p.read(p.do("POST", p.site1()+"/state", map[string]any{"state": "active", "domain": "example.com", "expected_revision": after.Revision}), 200, &after)
	if after.State != "active" || after.Reason != "" {
		t.Fatalf("resumed: %+v", after)
	}

	// A new website, followed until it is made.
	var job ServerJob
	p.read(p.do("POST", "/"+p.id+"/websites", newWebsite), 200, &job)
	if job.Domain != "new.example.com" || len(job.Steps) != 5 {
		t.Fatalf("%+v", job)
	}
	p.otherRunner.Wait()
	readings = ServerReadings{}
	p.read(p.do("GET", "/readings", nil), 200, &readings)
	if c := readings.Others[0].Creating; c == nil || c.JobID != job.ID || c.Domain != "new.example.com" {
		t.Errorf("a page opened meanwhile: %+v", c)
	}
	p.read(p.do("GET", "/"+p.id+"/jobs/"+job.ID, nil), 200, &job)
	if job.State != "succeeded" || job.WebsiteID == "" || job.Failure != nil {
		t.Fatalf("%+v", job)
	}
	readings = ServerReadings{}
	p.read(p.do("GET", "/readings", nil), 200, &readings)
	if got := readings.Others[0]; got.Creating != nil || len(got.Reading.Websites) != 2 {
		t.Errorf("after it: %+v", got)
	}
	// Again: that server refuses the domain it has.
	if w := p.do("POST", "/"+p.id+"/websites", newWebsite); w.Code != 409 && w.Code != 422 || problemError(t, w) != serverRefused || !strings.Contains(w.Body.String(), "It said") {
		t.Errorf("a second one: %d %s", w.Code, w.Body.String())
	}
	if n := len(p.otherBroker.accounts); n != 2 {
		t.Errorf("%d accounts there", n)
	}
	if w := p.do("POST", "/"+p.id+"/websites", map[string]any{"domain": "not a domain", "title": "x", "admin_user": "u", "admin_email": "me@example.com", "admin_password": wizardPassword, "php_version": "8.3"}); w.Code != 422 || !strings.Contains(w.Body.String(), "body.domain") {
		t.Errorf("a wrong domain: %d %s", w.Code, w.Body.String())
	}

	// Revoked there: it ends here.
	var tokens operator.TokenList
	if w := websiteRequest(p.other.handler, "GET", "/api/v1/session/tokens", nil, p.otherCookie, ""); json.Unmarshal(w.Body.Bytes(), &tokens) != nil {
		t.Fatal(w.Body.String())
	}
	revoked := 0
	for _, v := range tokens.Items {
		if v.Name == "Token websites" {
			if w := websiteRequest(p.other.handler, "POST", "/api/v1/session/tokens/"+v.ID+"/revoke", map[string]any{}, p.otherCookie, p.otherCSRF); w.Code != 200 {
				t.Fatalf("revoke: %d %s", w.Code, w.Body.String())
			}
			revoked++
		}
	}
	p.sent()
	w := p.do("POST", p.site1()+"/state", map[string]any{"state": "suspended", "domain": "example.com", "expected_revision": after.Revision})
	if revoked != 1 || w.Code != 503 || problemError(t, w) != serverNotReached || !strings.Contains(w.Body.String(), "refused the token, so nothing was changed there") {
		t.Errorf("revoked (%d): %d %s", revoked, w.Code, w.Body.String())
	}
	if got := p.sent(); len(got) != 1 {
		t.Errorf("sent %v", got)
	}

	p.read(p.do("POST", "/"+p.id+"/manage/remove", map[string]any{"expected_revision": p.revision}), 200, &list)
	if list.Servers[0].Manage {
		t.Errorf("%+v", list)
	}
	if raw, _ := os.ReadFile(p.store.ManagePath()); len(raw) != 0 {
		t.Error("the removed token is still saved")
	}
	p.activity.Sync()
	record := websiteRequest(p.handler, "GET", activityPath, nil, p.cookie, "").Body.String()
	for _, operation := range []string{"set-server-manage", "remove-server-manage", "create-server-website"} {
		if e := entry(t, p.activity, operation); e.IDs["server"] != "127.0.0.1" {
			t.Errorf("%s: %+v", operation, e)
		}
	}
	for _, body := range append(p.said, record) {
		if strings.Contains(body, token) || strings.Contains(body, "sfr_zz") || strings.Contains(body, wizardPassword) {
			t.Fatalf("a secret is in an answer: %s", body)
		}
	}
}

// The other panel does what it was asked and its answer is lost on the way.
func TestALostAnswerIsNotKnownAndNotSentAgain(t *testing.T) {
	p := newTwoPanels(t)
	p.manage()
	before := p.now()
	p.sent()
	p.loseAnswers("/state")
	suspend := map[string]any{"state": "suspended", "domain": "example.com", "expected_revision": before.Revision}
	w := p.do("POST", p.site1()+"/state", suspend)
	if w.Code != 503 || problemError(t, w) != serverOutcomeUnknown || !strings.Contains(w.Body.String(), "not known whether example.com was suspended") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if got := p.sent(); len(got) != 2 {
		t.Fatalf("sent %v", got)
	}
	if e := entry(t, p.activity, "set-server-website-state"); e.Variant != "suspended-unknown" || e.Status != 503 {
		t.Errorf("%+v", e)
	}
	// Read again, it is what it became; the same press does not do it twice.
	if now := p.now(); now.State != "suspended" {
		t.Fatalf("%+v", now)
	}
	p.sent()
	if w := p.do("POST", p.site1()+"/state", suspend); w.Code != 409 {
		t.Errorf("again: %d %s", w.Code, w.Body.String())
	}
	if got := p.sent(); len(got) != 1 {
		t.Errorf("again, sent %v", got)
	}

	p.loseAnswers("/wordpress")
	w = p.do("POST", "/"+p.id+"/websites", newWebsite)
	if w.Code != 503 || problemError(t, w) != serverOutcomeUnknown || !strings.Contains(w.Body.String(), "new.example.com is being made") || strings.Contains(w.Body.String(), wizardPassword) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if e := entry(t, p.activity, "create-server-website"); e.Variant != "unknown" || e.IDs["server_domain"] != "new.example.com" {
		t.Errorf("%+v", e)
	}
	var readings ServerReadings
	p.read(p.do("GET", "/readings", nil), 200, &readings)
	if c := readings.Others[0].Creating; c == nil || c.Domain != "new.example.com" || c.JobID != "" {
		t.Fatalf("%+v", c)
	}
	// Pressed again at once, or when it is made: one website.
	p.loseAnswers("")
	if w := p.do("POST", "/"+p.id+"/websites", newWebsite); w.Code != 409 && w.Code != 422 || problemError(t, w) != serverRefused {
		t.Errorf("again: %d %s", w.Code, w.Body.String())
	}
	p.otherRunner.Wait()
	var found ServerWebsiteFound
	p.read(p.do("GET", "/"+p.id+"/websites?domain=absent.example.com", nil), 200, &found)
	if found.Website != nil {
		t.Errorf("%+v", found.Website)
	}
	p.read(p.do("GET", "/"+p.id+"/websites?domain=new.example.com", nil), 200, &found)
	if found.Website == nil || found.Website.Domain != "new.example.com" {
		t.Fatal("the website is not found")
	}
	if n := len(p.otherBroker.accounts); n != 2 {
		t.Errorf("%d accounts there", n)
	}
	readings = ServerReadings{}
	p.read(p.do("GET", "/readings", nil), 200, &readings)
	if readings.Others[0].Creating != nil {
		t.Error("it is still followed")
	}

	// The other panel answers that it cannot tell.
	p.otherBroker.mu.Lock()
	p.otherBroker.changeErr = hostaccounts.ErrUnavailable
	p.otherBroker.mu.Unlock()
	now := p.now()
	if w := p.do("POST", p.site1()+"/state", map[string]any{"state": "active", "domain": "example.com", "expected_revision": now.Revision}); w.Code != 503 || problemError(t, w) != serverOutcomeUnknown {
		t.Errorf("no answer from its helper: %d %s", w.Code, w.Body.String())
	}
}

func TestOnlyAnAdminManagesOtherServers(t *testing.T) {
	p := newTwoPanels(t)
	p.manage()
	routes := []struct {
		method, path string
		body         any
	}{
		{"POST", "/" + p.id + "/manage", map[string]any{"token": "x", "expected_revision": p.revision}},
		{"POST", "/" + p.id + "/manage/remove", map[string]any{"expected_revision": p.revision}},
		{"GET", p.site1(), nil},
		{"GET", "/" + p.id + "/websites?domain=example.com", nil},
		{"GET", "/" + p.id + "/jobs/" + strings.Repeat("a", 32), nil},
		{"POST", p.site1() + "/state", map[string]any{"state": "suspended", "domain": "example.com", "expected_revision": 1}},
		{"POST", "/" + p.id + "/websites", newWebsite},
	}
	refused := func(who string, want int, ask func(method, path string, body any) *httptest.ResponseRecorder) {
		t.Helper()
		p.sent()
		for _, r := range routes {
			if w := ask(r.method, serversPath+r.path, r.body); w.Code != want {
				t.Errorf("%s, %s %s: %d %s", who, r.method, r.path, w.Code, w.Body.String())
			}
		}
		if got := p.sent(); len(got) != 0 {
			t.Errorf("%s: the other server was asked %v", who, got)
		}
	}
	refused("nobody", 401, func(method, path string, body any) *httptest.ResponseRecorder {
		return websiteRequest(p.handler, method, path, body, nil, "")
	})
	for _, scope := range []string{"admin", "websites", "websites_sign_in", "look"} {
		token := createScopedToken(t, p.siteFixture, p.cookie, p.csrf, scope)
		refused(scope+" token", 403, func(method, path string, body any) *httptest.ResponseRecorder {
			return clientRequest(p.handler, false, method, path, token, body)
		})
	}
	// A change without the CSRF header, or with a field of its own.
	for _, r := range routes {
		if r.method != "POST" {
			continue
		}
		if w := websiteRequest(p.handler, r.method, serversPath+r.path, r.body, p.cookie, ""); w.Code != 403 {
			t.Errorf("no CSRF, %s: %d", r.path, w.Code)
		}
		body := map[string]any{"path": "/api/v1/websites/sites"}
		for k, v := range r.body.(map[string]any) {
			body[k] = v
		}
		if w := p.do(r.method, r.path, body); w.Code != 400 && w.Code != 422 {
			t.Errorf("another field, %s: %d", r.path, w.Code)
		}
	}
	customer, customerCSRF := customerSession(t, p.siteFixture, p.cookie, p.csrf, "bakery", loopback(p.siteFixture), p.site.AccountID)
	refused("customer", 403, func(method, path string, body any) *httptest.ResponseRecorder {
		return websiteRequest(p.handler, method, path, body, customer, customerCSRF)
	})
	if w := websiteRequest(p.handler, "POST", "/api/v1/session/customers/bakery/reseller", map[string]int{"customers": 5}, p.cookie, p.csrf); w.Code != 200 {
		t.Fatalf("make a reseller: %d %s", w.Code, w.Body.String())
	}
	refused("reseller", 403, func(method, path string, body any) *httptest.ResponseRecorder {
		return websiteRequest(p.handler, method, path, body, customer, customerCSRF)
	})
	if w := websiteRequest(p.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "bakery"}, p.cookie, p.csrf); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body.String())
	}
	refused("viewing as a customer", 403, func(method, path string, body any) *httptest.ResponseRecorder {
		return websiteRequest(p.handler, method, path, body, p.cookie, p.csrf)
	})
}

// An older server: no word of what it offers, and no Websites only answer
// this panel knows.
func TestAnOlderServerAndADamagedFile(t *testing.T) {
	p := newTwoPanels(t)
	p.manage()
	if err := os.WriteFile(p.store.ManagePath(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	var readings ServerReadings
	p.read(p.do("GET", "/readings", nil), 200, &readings)
	if readings.ManageProblem != p.store.ManagePath() || readings.Others[0].Manage || readings.Others[0].Reading == nil {
		t.Errorf("%+v", readings)
	}
	if w := p.do("GET", p.site1(), nil); w.Code != 503 || !strings.Contains(w.Body.String(), "manage.json") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}

	old := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == lookPath && r.Header.Get("Authorization") == "Bearer sfr_"+strings.Repeat("o", 43) {
			_, _ = w.Write([]byte(`{"name":"old","version":"v0.9.7","update":"none","websites_known":true,"website_count":0,"websites":[]}`))
			return
		}
		operator.WriteError(w, 403, "token_not_allowed", "An API token cannot use this part of the panel API.")
	}))
	t.Cleanup(old.Close)
	roots := x509.NewCertPool()
	roots.AddCert(old.Certificate())
	store, err := servers.Open(filepath.Join(realTempDir(t), "servers"))
	if err != nil {
		t.Fatal(err)
	}
	p.store = store
	p.handler = New(Options{Operator: p.manager, Servers: store, ServersClient: &servers.Client{TestRoots: roots, TestLoopback: true}, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	var list ServerList
	p.read(p.do("POST", "", map[string]any{"address": old.URL, "token": "sfr_" + strings.Repeat("o", 43), "expected_revision": 0}), 200, &list)
	w := p.do("GET", "/readings", nil)
	readings = ServerReadings{}
	p.read(w, 200, &readings)
	if got := readings.Others[0].Reading; got == nil || got.Offers != nil || strings.Count(w.Body.String(), `"offers"`) != 1 {
		t.Errorf("%s", w.Body.String())
	}
	if w := p.do("POST", "/"+list.Servers[0].ID+"/manage", map[string]any{"token": "sfr_" + strings.Repeat("p", 43), "expected_revision": 1}); w.Code != 422 || !strings.Contains(w.Body.String(), "older Sifruno") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}
