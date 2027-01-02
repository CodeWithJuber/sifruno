package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/webhooks"
)

// hookAddress is a distinctive synthetic address: no answer and no line of
// Activity may hold it, or its token, ever.
const hookAddress = "https://crm.example.com/in/SYNTHETIC-WEBHOOK-TOKEN"

// toldProgram stands in for the program that is told: it takes the place of
// the network, so the tests send nothing anywhere.
type toldProgram struct {
	mu     sync.Mutex
	bodies []string
	fail   bool
}

func (p *toldProgram) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	p.mu.Lock()
	defer p.mu.Unlock()
	status := 204
	if p.fail {
		status = 500
	}
	p.bodies = append(p.bodies, string(body))
	return &http.Response{StatusCode: status, Body: http.NoBody, Header: http.Header{}, Request: r}, nil
}

func openWebhooks(t *testing.T) (*webhooks.Service, *toldProgram) {
	t.Helper()
	p := &toldProgram{}
	hooks, warning, err := webhooks.Open(filepath.Join(realTempDir(t), "webhooks"), webhooks.Options{Client: &http.Client{Transport: p}})
	if err != nil || warning != nil {
		t.Fatal(warning, err)
	}
	return hooks, p
}

func webhookSave(name string, address *string, events []string, on bool, revision any) map[string]any {
	m := map[string]any{"name": name, "events": events, "on": on, "expected_revision": revision}
	if address != nil {
		m["address"] = *address
	}
	return m
}

func noWebhookAddress(t *testing.T, text string) {
	t.Helper()
	if strings.Contains(text, "SYNTHETIC-WEBHOOK-TOKEN") || strings.Contains(text, "crm.example.com/in") {
		t.Fatalf("it holds the address: %s", text)
	}
}

func readWebhooks(t *testing.T, w *httptest.ResponseRecorder) Webhooks {
	t.Helper()
	noWebhookAddress(t, w.Body.String())
	var got Webhooks
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return got
}

type webhooksRig struct {
	activityFixture
	hooks   *webhooks.Service
	program *toldProgram
	admin   login
}

func newWebhooksRig(t *testing.T) *webhooksRig {
	t.Helper()
	r := &webhooksRig{activityFixture: newActivityFixture(t)}
	r.hooks, r.program = openWebhooks(t)
	r.options.Webhooks = r.hooks
	r.handler = New(r.options)
	r.admin.cookie, r.admin.csrf = websiteSignIn(t, r.siteFixture)
	return r
}

func (r *webhooksRig) ask(as login, method, path string, body any) *httptest.ResponseRecorder {
	return websiteRequest(r.handler, method, path, body, as.cookie, as.csrf)
}

func (r *webhooksRig) add(t *testing.T, revision int) Webhooks {
	t.Helper()
	return readWebhooks(t, r.ask(r.admin, "POST", webhooksPath, webhookSave("Billing", hookPtr(hookAddress), []string{"website.created"}, true, revision)))
}

// webhookCalls are every route, with a body that would work on the address id
// at revision 1.
func webhookCalls(id string) []struct {
	method, path string
	body         any
} {
	one := webhooksPath + "/" + id
	return []struct {
		method, path string
		body         any
	}{
		{"GET", webhooksPath, nil},
		{"POST", webhooksPath, webhookSave("Other", hookPtr("https://other.example.com/x"), []string{"website.deleted"}, true, 1)},
		{"POST", one, webhookSave("Other", nil, []string{"website.deleted"}, false, 1)},
		{"POST", one + "/secret", map[string]any{"expected_revision": 1}},
		{"POST", one + "/test", map[string]any{}},
		{"POST", one + "/remove", map[string]any{"expected_revision": 1}},
	}
}

// untouched: no refused call changed or sent anything.
func (r *webhooksRig) untouched(t *testing.T) {
	t.Helper()
	v, err := r.hooks.View()
	if err != nil || v.Revision != 1 || len(v.Endpoints) != 1 || v.Endpoints[0].Name != "Billing" || !v.Endpoints[0].On || len(v.Deliveries) != 0 || len(r.program.bodies) != 0 {
		t.Fatalf("a refused call changed or sent something: %+v %v", v, err)
	}
}

// An admin adds, changes, tests and removes an address; the answers and
// Activity never hold it, and the secret is in the answer that made it only.
func TestWebhooksAreKeptAndTheAddressAndSecretAreNot(t *testing.T) {
	r := newWebhooksRig(t)
	got := readWebhooks(t, r.ask(r.admin, "GET", webhooksPath, nil))
	if len(got.Webhooks) != 0 || got.Revision != 0 || got.Secret != "" || got.Most != 5 || got.MostWaits != 500 || !slices.Equal(got.Events, webhooks.Events) || !got.QueueSaved {
		t.Fatalf("empty: %+v", got)
	}
	got = r.add(t, 0)
	first := got.Secret
	if len(got.Webhooks) != 1 || got.Webhooks[0].Host != "crm.example.com" || got.Webhooks[0].Name != "Billing" || !got.Webhooks[0].On || got.Revision != 1 || !strings.HasPrefix(first, "whsec_") {
		t.Fatalf("added: %+v", got)
	}
	id := got.Webhooks[0].ID
	one := webhooksPath + "/" + id
	wantEntry(t, r.newest(t), "local-operator", false, "add-webhook", nil, 200)

	got = readWebhooks(t, r.ask(r.admin, "GET", webhooksPath, nil))
	if got.Secret != "" {
		t.Fatal("the secret is answered a second time")
	}
	// Without the address key the saved one stays.
	got = readWebhooks(t, r.ask(r.admin, "POST", one, webhookSave("Invoices", nil, []string{"website.deleted", "website.created"}, false, 1)))
	if w := got.Webhooks[0]; w.Name != "Invoices" || w.On || w.Host != "crm.example.com" || !slices.Equal(w.Events, []string{"website.created", "website.deleted"}) || got.Secret != "" {
		t.Fatalf("changed: %+v", got)
	}
	wantEntry(t, r.newest(t), "local-operator", false, "change-webhook", map[string]string{"webhook_id": id}, 200)

	// A test goes out while it is off too, and says so when it did not arrive.
	got = readWebhooks(t, r.ask(r.admin, "POST", one+"/test", map[string]any{}))
	if len(got.Deliveries) != 1 || got.Deliveries[0].Event != "webhook.test" || !got.Deliveries[0].Delivered || got.Deliveries[0].Status != 204 || got.Deliveries[0].NextTry != nil || got.Secret != "" {
		t.Fatalf("test: %+v", got)
	}
	r.program.fail = true
	got = readWebhooks(t, r.ask(r.admin, "POST", one+"/test", map[string]any{}))
	if len(got.Deliveries) != 2 || got.Deliveries[0].Delivered || got.Deliveries[0].Status != 500 || got.Deliveries[0].Reason == "" {
		t.Fatalf("failed test: %+v", got)
	}
	if e := r.newest(t); e.Operation != "send-test-webhook" || e.Variant != "not-sent" {
		t.Fatalf("the record of a test that did not arrive: %+v", e)
	}
	if len(r.program.bodies) != 2 || !strings.Contains(r.program.bodies[0], `"data":{"test":true}`) {
		t.Fatalf("sent: %q", r.program.bodies)
	}

	got = readWebhooks(t, r.ask(r.admin, "POST", one+"/secret", map[string]any{"expected_revision": 2}))
	if !strings.HasPrefix(got.Secret, "whsec_") || got.Secret == first || got.Webhooks[0].OldSecretUntil == nil {
		t.Fatalf("replaced: %+v", got)
	}
	second := got.Secret
	got = readWebhooks(t, r.ask(r.admin, "POST", one+"/remove", map[string]any{"expected_revision": 3}))
	if len(got.Webhooks) != 0 || len(got.Deliveries) != 0 || got.Secret != "" {
		t.Fatalf("removed: %+v", got)
	}
	record, _ := json.Marshal(r.recorded(t))
	noWebhookAddress(t, string(record))
	if strings.Contains(string(record), "crm.example.com") || strings.Contains(string(record), strings.TrimPrefix(first, "whsec_")) || strings.Contains(string(record), strings.TrimPrefix(second, "whsec_")) {
		t.Fatalf("Activity holds the host or a secret: %s", record)
	}
}

// A customer, an admin viewing as one, an API token and nobody at all are
// refused on every route, on loopback and over HTTPS.
func TestWebhooksAdminOnly(t *testing.T) {
	r := newWebhooksRig(t)
	calls := webhookCalls(r.add(t, 0).Webhooks[0].ID)
	remote := operator.Remote(r.handler, []string{"panel.example.test"})
	over := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		return remoteRequest(remote, method, path, body, cookie, csrf)
	}
	refused := func(who string, code int, words string, ask func(method, path string, body any) *httptest.ResponseRecorder) {
		t.Helper()
		for _, c := range calls {
			w := ask(c.method, c.path, c.body)
			noWebhookAddress(t, w.Body.String())
			if w.Code != code || problem(w) != words || strings.Contains(w.Body.String(), "crm.example.com") {
				t.Fatalf("%s %s %s: %d %s", who, c.method, c.path, w.Code, w.Body)
			}
		}
		r.untouched(t)
	}
	as := func(who login, request func(string, string, any, *http.Cookie, string) *httptest.ResponseRecorder) func(string, string, any) *httptest.ResponseRecorder {
		return func(method, path string, body any) *httptest.ResponseRecorder {
			return request(method, path, body, who.cookie, who.csrf)
		}
	}
	var near, far login
	near.cookie, near.csrf = customerSession(t, r.siteFixture, r.admin.cookie, r.admin.csrf, "alice", loopback(r.siteFixture), r.site.AccountID)
	far.cookie, far.csrf = customerSession(t, r.siteFixture, r.admin.cookie, r.admin.csrf, "bob", over, r.site.AccountID)
	refused("customer", 403, "customer_not_allowed", as(near, loopback(r.siteFixture)))
	refused("customer over HTTPS", 403, "customer_not_allowed", as(far, over))

	token := createToken(t, r.handler, r.admin.cookie, r.admin.csrf, "WHMCS")
	scoped := scopedToken(t, r.handler, r.admin.cookie, r.admin.csrf, "Sign in", "websites_sign_in")
	for _, network := range []bool{false, true} {
		h := r.handler
		if network {
			h = remote
		}
		for secret, words := range map[string]string{token.Token: "token_not_allowed", scoped.Token: "token_scope"} {
			refused(fmt.Sprintf("token, network %v", network), 403, words, func(method, path string, body any) *httptest.ResponseRecorder {
				return clientRequest(h, network, method, path, secret, body)
			})
		}
	}
	refused("nobody", 401, "unauthorized", as(login{}, loopback(r.siteFixture)))

	if w := r.ask(r.admin, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body)
	}
	refused("viewing as", 403, "customer_not_allowed", as(r.admin, loopback(r.siteFixture)))
}

// Each POST needs the session's CSRF header and the panel's origin, and a GET
// of a route that only takes a POST changes nothing.
func TestWebhookPostsNeedOriginAndCSRF(t *testing.T) {
	r := newWebhooksRig(t)
	for _, c := range webhookCalls(r.add(t, 0).Webhooks[0].ID) {
		if c.method != "POST" {
			continue
		}
		for _, csrf := range []string{"", strings.Repeat("x", 43)} {
			if w := websiteRequest(r.handler, "POST", c.path, c.body, r.admin.cookie, csrf); w.Code != 403 || problem(w) != "csrf_invalid" {
				t.Fatalf("%s with CSRF %q: %d %s", c.path, csrf, w.Code, w.Body)
			}
		}
		raw, _ := json.Marshal(c.body)
		q := httptest.NewRequest("POST", "http://127.0.0.1:8080"+c.path, strings.NewReader(string(raw)))
		q.RemoteAddr, q.Header["Origin"], q.Header["Content-Type"], q.Header["X-Csrf-Token"] = "127.0.0.1:14000", []string{"http://evil.example"}, []string{"application/json"}, []string{r.admin.csrf}
		q.AddCookie(r.admin.cookie)
		w := httptest.NewRecorder()
		r.handler.ServeHTTP(w, q)
		if w.Code != 403 || problem(w) != "origin_not_allowed" {
			t.Fatalf("%s from another origin: %d %s", c.path, w.Code, w.Body)
		}
		if w := r.ask(r.admin, "PUT", c.path, c.body); w.Code != 405 {
			t.Fatalf("%s PUT: %d", c.path, w.Code)
		}
	}
	r.untouched(t)
}

// What is refused, and that the refusal repeats neither the address nor
// changes anything.
func TestWebhookSavesThatAreRefused(t *testing.T) {
	r := newWebhooksRig(t)
	one := webhooksPath + "/" + r.add(t, 0).Webhooks[0].ID
	all := []string{"website.created"}
	with := func(body map[string]any, key string, value any) map[string]any {
		if value == nil {
			delete(body, key)
		} else {
			body[key] = value
		}
		return body
	}
	good := func() map[string]any { return webhookSave("Second", hookPtr(hookAddress), all, true, 1) }
	for name, c := range map[string]struct {
		path string
		body any
		code int
		says string
	}{
		"stale addition":      {webhooksPath, with(good(), "expected_revision", 0), 409, webhooksStale},
		"stale change":        {one, with(good(), "expected_revision", 0), 409, webhooksStale},
		"stale removal":       {one + "/remove", map[string]any{"expected_revision": 7}, 409, webhooksStale},
		"stale secret":        {one + "/secret", map[string]any{"expected_revision": 7}, 409, webhooksStale},
		"no revision":         {webhooksPath, with(good(), "expected_revision", nil), 422, webhooksNoRevision},
		"removal without one": {one + "/remove", map[string]any{}, 422, webhooksNoRevision},
		"secret without one":  {one + "/secret", map[string]any{}, 422, webhooksNoRevision},
		"neither on nor off":  {webhooksPath, with(good(), "on", nil), 422, webhookNoState},
		"no name":             {webhooksPath, with(good(), "name", " "), 422, webhookName},
		"a long name":         {webhooksPath, with(good(), "name", strings.Repeat("a", 61)), 422, webhookName},
		"no events":           {webhooksPath, with(good(), "events", []string{}), 422, webhookEvents},
		"an unknown event":    {webhooksPath, with(good(), "events", []string{"webhook.test"}), 422, webhookEvents},
		"no address":          {webhooksPath, with(good(), "address", nil), 422, "The address was not saved"},
		"http":                {webhooksPath, with(good(), "address", "http://crm.example.com/in/SYNTHETIC-WEBHOOK-TOKEN"), 422, "The address was not saved"},
		"a password in it":    {one, with(good(), "address", "https://u:p@crm.example.com/in/SYNTHETIC-WEBHOOK-TOKEN"), 422, "The address was not saved"},
		"an unknown address":  {webhooksPath + "/wh_0000000000000000", good(), 404, webhookGone},
		"a test of none":      {webhooksPath + "/wh_0000000000000000/test", map[string]any{}, 404, webhookGone},
		"a field too many":    {webhooksPath, with(good(), "secret", "whsec_mine"), 422, ""},
		"a test with fields":  {one + "/test", map[string]any{"address": hookAddress}, 422, ""},
	} {
		w := r.ask(r.admin, "POST", c.path, c.body)
		noWebhookAddress(t, w.Body.String())
		if w.Code != c.code || !strings.Contains(problemDetail(t, w), c.says) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	r.untouched(t)
	for i := 1; i < 5; i++ {
		readWebhooks(t, r.ask(r.admin, "POST", webhooksPath, webhookSave("More", hookPtr(hookAddress), all, true, i)))
	}
	if w := r.ask(r.admin, "POST", webhooksPath, webhookSave("Sixth", hookPtr(hookAddress), all, true, 5)); w.Code != 409 || problemDetail(t, w) != webhooksFull {
		t.Fatalf("a sixth: %d %s", w.Code, w.Body)
	}
}

// Without the service the page is told so, and nothing else changes.
func TestWebhooksNotAvailable(t *testing.T) {
	a := newActivityFixture(t)
	cookie, _ := websiteSignIn(t, a.siteFixture)
	if w := websiteRequest(a.handler, "GET", webhooksPath, nil, cookie, ""); w.Code != 503 || problemDetail(t, w) != webhooksUnavailable {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// Every operation of the table is one the panel serves, every event of it can
// be ticked, and each event that can be ticked is sent from somewhere.
func TestEventTableNamesRealOperations(t *testing.T) {
	f := websiteFixture(t)
	h := New(Options{Operator: f.manager, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, _ := websiteSignIn(t, siteFixture{handler: h, manager: f.manager, key: f.key})
	w := websiteRequest(h, "GET", "/openapi.json", nil, cookie, "")
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &spec) != nil {
		t.Fatalf("openapi: %d", w.Code)
	}
	served := map[string]bool{}
	for _, item := range spec.Paths {
		for method, op := range item {
			served[op.OperationID] = served[op.OperationID] || method != "get"
		}
	}
	sent := []string{webhooks.WebsiteCreated, webhooks.BackupFailed, webhooks.RestoreFinished, webhooks.RestoreFailed}
	for operation, rules := range eventTable {
		if !served[operation] {
			t.Errorf("the table has %q, which is no change the panel serves", operation)
		}
		for _, rule := range rules {
			if !slices.Contains(webhooks.Events, rule.event) {
				t.Errorf("%s sends %q, which cannot be ticked", operation, rule.event)
			}
			if website := strings.HasPrefix(rule.event, "website."); website && rule.when != "" && !slices.Contains(activityVariants[operation], rule.when) {
				t.Errorf("%s never notes %q", operation, rule.when)
			}
			sent = append(sent, rule.event)
		}
	}
	for _, event := range webhooks.Events {
		if !slices.Contains(sent, event) {
			t.Errorf("%s can be ticked and is never sent", event)
		}
	}
}

// eventRig is the reseller rig with an address that is told everything.
type eventRig struct {
	*resellerRig
	hooks   *webhooks.Service
	program *toldProgram
}

func newEventRig(t *testing.T) *eventRig {
	t.Helper()
	r := &eventRig{resellerRig: newResellerRig(t, 5)}
	r.hooks, r.program = openWebhooks(t)
	if _, _, err := r.hooks.Add("All", hookAddress, webhooks.Events, true, 0); err != nil {
		t.Fatal(err)
	}
	r.options.Webhooks = r.hooks
	r.handler = New(r.options)
	return r
}

// told answers the events since the last call, as "type data", in the order
// they happened. It sends them to the program, as the panel does.
func (r *eventRig) told(t *testing.T) []string { return toldBy(t, r.hooks, r.program) }

func toldBy(t *testing.T, hooks *webhooks.Service, program *toldProgram) []string {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); hooks.Run(ctx) }()
	for {
		v, err := hooks.View()
		if err != nil {
			t.Fatal(err)
		}
		if v.Endpoints[0].Waiting == 0 {
			break
		}
	}
	stop()
	<-done
	program.mu.Lock()
	defer program.mu.Unlock()
	out := []string{}
	for _, body := range program.bodies {
		var m struct {
			Type      string          `json:"type"`
			Timestamp string          `json:"timestamp"`
			Data      json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal([]byte(body), &m); err != nil || m.Timestamp == "" {
			t.Fatalf("%v: %s", err, body)
		}
		out = append(out, m.Type+" "+string(m.Data))
	}
	program.bodies = nil
	return out
}

func wantTold(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("told\n %s\nwant\n %s", strings.Join(got, "\n "), strings.Join(want, "\n "))
	}
}

func (r *eventRig) must(t *testing.T, as login, path string, body any) {
	t.Helper()
	if w := r.post(as, path, body); w.Code/100 != 2 {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
}

func (r *eventRig) revision(t *testing.T, id string) uint64 {
	t.Helper()
	return accountNow(t.Context(), r.broker, id).Revision
}

// A website's events: made when its job ended and not when it was asked for,
// turned off and on, its plan, deleted; each once, with whose it is and who
// did it, and none when nothing changed or a change was refused.
func TestWebsiteEvents(t *testing.T) {
	r := newEventRig(t)
	token := scopedToken(t, r.handler, r.admin.cookie, r.admin.csrf, "WHMCS", "websites")
	let := r.broker.hold()
	job := startedJob(t, r.post(r.agency, makePHP, r.php("new.example", "customer", "bakery")))
	wantTold(t, r.told(t)) // asked for, not made yet
	let()
	r.runner.Wait()
	id := r.job(t, r.agency, job.ID).Result.AccountID
	site := fmt.Sprintf(`"website":{"id":%q,"domain":"new.example"},"customers":["agency","bakery"]`, id)
	wantTold(t, r.told(t), "website.created {"+site+`,"kind":"php","by":"customer"}`)

	state := func(to string) map[string]any {
		return map[string]any{"state": to, "expected_revision": r.revision(t, id)}
	}
	path := "/api/v1/websites/sites/" + id
	r.must(t, r.admin, path+"/state", state("suspended"))
	r.must(t, r.admin, path+"/state", state("suspended"))
	if w := r.post(r.admin, path+"/state", map[string]any{"state": "active", "expected_revision": 99}); w.Code != 409 {
		t.Fatalf("stale: %d %s", w.Code, w.Body)
	}
	if w := clientRequest(r.handler, false, "POST", path+"/state", token.Token, state("active")); w.Code != 200 {
		t.Fatalf("resume with a token: %d %s", w.Code, w.Body)
	}
	wantTold(t, r.told(t), "website.suspended {"+site+`,"by":"admin"}`, "website.resumed {"+site+`,"by":"api_token"}`)

	plan := func(to string) map[string]any {
		return map[string]any{"plan": to, "expected_revision": r.revision(t, id)}
	}
	r.must(t, r.admin, path+"/plan", plan(r.big))
	r.must(t, r.admin, path+"/plan", plan(r.big))
	r.must(t, r.admin, path+"/plan", plan(""))
	r.must(t, r.admin, path+"/plan", plan(""))
	wantTold(t, r.told(t), "website.plan_changed {"+site+`,"plan":"Big","by":"admin"}`, "website.plan_changed {"+site+`,"by":"admin"}`)

	// The Hosting accounts screen's routes.
	old := func(key, value string) map[string]any {
		return map[string]any{key: value, "expected_revision": r.revision(t, id), "reason": "billing"}
	}
	r.must(t, r.admin, "/api/v1/accounts/"+id+"/state", old("state", "suspended"))
	r.must(t, r.admin, "/api/v1/accounts/"+id+"/state", old("state", "suspended"))
	wantTold(t, r.told(t), "website.suspended {"+site+`,"by":"admin"}`)

	// Whose it was is looked up before it goes.
	r.must(t, r.admin, path+"/delete", map[string]any{"confirm_domain": "new.example", "expected_revision": r.revision(t, id)})
	wantTold(t, r.told(t), "website.deleted {"+site+`,"by":"admin"}`)
}

// A suspension that took although its answer was an error is told, once, and
// one that did not take is not.
func TestSuspensionThatStandsIsTold(t *testing.T) {
	r := newEventRig(t)
	id := makeSite(t, r.runner, "busy.example", "8.3").Result.AccountID
	r.told(t)
	site := fmt.Sprintf(`"website":{"id":%q,"domain":"busy.example"}`, id)
	told := "website.suspended {" + site + `,"by":"admin"}`
	path := "/api/v1/websites/sites/" + id
	refused := func(path string, body map[string]any) {
		t.Helper()
		body["expected_revision"] = r.revision(t, id)
		if w := r.post(r.admin, path, body); w.Code/100 == 2 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	for _, path := range []string{path + "/state", "/api/v1/accounts/" + id + "/state"} {
		suspend := func() map[string]any { return map[string]any{"state": "suspended", "reason": "billing"} }
		if strings.Contains(path, "websites") {
			suspend = func() map[string]any { return map[string]any{"state": "suspended"} }
		}
		r.broker.changeErr = hostaccounts.ErrUnavailable
		refused(path, suspend())
		r.broker.changeErr = nil
		wantTold(t, r.told(t))
		r.broker.stateStands = true
		refused(path, suspend())
		refused(path, suspend())
		r.broker.stateStands = false
		wantTold(t, r.told(t), told)
		r.broker.change(id, func(a *hostaccounts.Account) { a.State = "active" })
	}

	// A delete that is refused twice as busy leaves the website suspended.
	r.broker.busyDeletes = 2
	refused(path+"/delete", map[string]any{"confirm_domain": "busy.example"})
	wantTold(t, r.told(t), told)
	r.broker.busyDeletes = 1
	refused(path+"/delete", map[string]any{"confirm_domain": "busy.example"})
	wantTold(t, r.told(t))
}

// The record of changes keeps no value longer than 128 bytes; a domain may be.
func TestEventOfALongDomain(t *testing.T) {
	r := newEventRig(t)
	id := makeSite(t, r.runner, "long.example", "8.3").Result.AccountID
	r.told(t)
	domain := strings.Repeat(strings.Repeat("a", 50)+".", 4) + "example"
	r.broker.change(id, func(a *hostaccounts.Account) { a.Domain = domain })
	r.must(t, r.admin, "/api/v1/accounts/"+id+"/state", map[string]any{"state": "suspended", "expected_revision": r.revision(t, id), "reason": "billing"})
	wantTold(t, r.told(t), fmt.Sprintf(`website.suspended {"website":{"id":%q,"domain":%q},"by":"admin"}`, id, domain))
}

// A customer's events, from an admin, a reseller and a token; the people a
// customer added are not customers.
func TestCustomerEvents(t *testing.T) {
	r := newEventRig(t)
	const customers, mine = "/api/v1/session/customers", "/api/v1/session/my-customers"
	off, on := map[string]any{"disabled": true}, map[string]any{"disabled": false}
	r.must(t, r.admin, customers, map[string]any{"username": "cafe", "websites": []string{r.others}})
	r.must(t, r.agency, mine, map[string]any{"username": "florist", "websites": []string{r.first}})
	r.must(t, r.admin, customers+"/cafe/people", map[string]string{"username": "cafe.ana", "name": "Ana"})
	r.must(t, r.admin, customers+"/cafe.ana/state", off)
	r.must(t, r.admin, customers+"/cafe.ana/delete", map[string]any{})
	r.must(t, r.admin, customers+"/cafe/state", on)
	r.must(t, r.admin, customers+"/cafe/state", off)
	r.must(t, r.admin, customers+"/cafe/state", off)
	r.must(t, r.admin, customers+"/cafe/state", on)
	r.must(t, r.agency, mine+"/florist/state", off)
	r.must(t, r.agency, mine+"/florist/delete", map[string]any{})
	r.must(t, r.admin, customers+"/cafe/delete", map[string]any{})
	if w := r.post(r.admin, customers+"/cafe/delete", map[string]any{}); w.Code != 404 {
		t.Fatalf("delete one that is gone: %d %s", w.Code, w.Body)
	}
	token := scopedToken(t, r.handler, r.admin.cookie, r.admin.csrf, "WHMCS", "websites_sign_in")
	made := makeSite(t, r.runner, "client.example", "8.3").Result.AccountID
	for range 2 {
		if w := clientRequest(r.handler, false, "POST", "/api/v1/websites/sites/"+made+"/customer-login", token.Token, map[string]any{"username": "whmcs-7"}); w.Code != 200 {
			t.Fatalf("a login for a client: %d %s", w.Code, w.Body)
		}
	}
	wantTold(t, slices.DeleteFunc(r.told(t), func(e string) bool { return strings.HasPrefix(e, "website.") }),
		`customer.created {"customer":"cafe","by":"admin"}`,
		`customer.created {"customer":"florist","by":"customer"}`,
		`customer.turned_off {"customer":"cafe","by":"admin"}`,
		`customer.turned_on {"customer":"cafe","by":"admin"}`,
		`customer.turned_off {"customer":"florist","by":"customer"}`,
		`customer.removed {"customer":"florist","by":"customer"}`,
		`customer.removed {"customer":"cafe","by":"admin"}`,
		`customer.created {"customer":"whmcs-7","by":"api_token"}`)
}

// Only what is ticked is told, and the events need no record of changes.
func TestEventsWithoutARecordOfChanges(t *testing.T) {
	r := newEventRig(t)
	v, _ := r.hooks.View()
	if _, err := r.hooks.Change(v.Endpoints[0].ID, "All", nil, []string{webhooks.CustomerRemoved}, true, v.Revision); err != nil {
		t.Fatal(err)
	}
	r.options.Activity = nil
	r.handler = New(r.options)
	r.must(t, r.admin, "/api/v1/session/customers", map[string]any{"username": "cafe", "websites": []string{r.others}})
	r.must(t, r.admin, "/api/v1/session/customers/cafe/delete", map[string]any{})
	wantTold(t, r.told(t), `customer.removed {"customer":"cafe","by":"admin"}`)
}

// A backup that failed, and how a restore ended. The backup that works and a
// server's own words are not told.
func TestBackupEvents(t *testing.T) {
	f, b, m, runner, site, _ := backupWebsitesFixture(t)
	hooks, program := openWebhooks(t)
	if _, _, err := hooks.Add("All", hookAddress, webhooks.Events, true, 0); err != nil {
		t.Fatal(err)
	}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, Backups: m, Webhooks: hooks, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, csrf := websiteSignIn(t, f)
	token := createToken(t, f.handler, cookie, csrf, "WHMCS")
	b.configured = true
	back := func(code int, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != code {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		m.Wait()
	}
	now := sitePath(site, "backups")
	named := fmt.Sprintf(`"website":{"id":%q,"domain":"example.com"}`, site.AccountID)
	back(202, websiteRequest(f.handler, "POST", now, map[string]any{}, cookie, csrf))
	b.backupErr = &hostaccounts.BackupError{Step: "connect", Detail: "dial tcp 192.0.2.7:22: Connection refused"}
	back(202, clientRequest(f.handler, false, "POST", now, token.Token, map[string]any{}))
	wantTold(t, toldBy(t, hooks, program), "backup.failed {"+named+`,"by":"api_token"}`)

	snap := strings.Repeat("d", 64)
	b.snapshots = []hostaccounts.Snapshot{{ID: snap, Databases: []string{"example_wp"}}}
	back(202, websiteRequest(f.handler, "POST", now+"/restore", map[string]any{"snapshot": snap, "what": "both", "confirm_domain": "example.com", "expected_revision": site.Revision}, cookie, csrf))
	wantTold(t, toldBy(t, hooks, program), "restore.failed {"+named+`,"by":"admin"}`)
}

// The WHM API's account service: what worked is told, as a token's.
func TestEventsOfTheWHMAPI(t *testing.T) {
	f := websiteFixture(t)
	hooks, program := openWebhooks(t)
	if _, _, err := hooks.Add("All", hookAddress, webhooks.Events, true, 0); err != nil {
		t.Fatal(err)
	}
	broker := &planBroker{toolsBroker: &toolsBroker{sitesBroker: &sitesBroker{}}}
	s, ctx := EventAccounts(broker, hooks, f.manager), t.Context()
	a, err := s.Create(ctx, hostaccounts.CreateInput{Username: "shop", Domain: "shop.example"}, "whm-api")
	if err != nil {
		t.Fatal(err)
	}
	do := func(got hostaccounts.Account, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		a = got
	}
	do(s.SetState(ctx, a.ID, hostaccounts.StateInput{State: "suspended", ExpectedRevision: a.Revision}, "whm-api"))
	do(s.SetState(ctx, a.ID, hostaccounts.StateInput{State: "suspended", ExpectedRevision: a.Revision}, "whm-api"))
	do(s.SetState(ctx, a.ID, hostaccounts.StateInput{State: "active", ExpectedRevision: a.Revision}, "whm-api"))
	do(s.SetPlan(ctx, a.ID, hostaccounts.PlanInput{Plan: "gold", ExpectedRevision: a.Revision}, "whm-api"))
	do(s.SetPlan(ctx, a.ID, hostaccounts.PlanInput{Plan: "gold", ExpectedRevision: a.Revision}, "whm-api"))
	if _, err := s.Delete(ctx, a.ID, hostaccounts.DeleteInput{ExpectedRevision: 99}, "whm-api"); err == nil {
		t.Fatal("a stale delete worked")
	}
	do(s.Delete(ctx, a.ID, hostaccounts.DeleteInput{ExpectedRevision: a.Revision}, "whm-api"))
	named := fmt.Sprintf(`"website":{"id":%q,"domain":"shop.example"}`, a.ID)
	b, err := s.Create(ctx, hostaccounts.CreateInput{Username: "busy", Domain: "busy.example"}, "whm-api")
	if err != nil {
		t.Fatal(err)
	}
	broker.stateStands = true
	if _, err := s.SetState(ctx, b.ID, hostaccounts.StateInput{State: "suspended", ExpectedRevision: b.Revision}, "whm-api"); err == nil {
		t.Fatal("the answer was no error")
	}
	busy := fmt.Sprintf(`"website":{"id":%q,"domain":"busy.example"}`, b.ID)
	wantTold(t, toldBy(t, hooks, program),
		"website.created {"+named+`,"kind":"account","by":"api_token"}`,
		"website.suspended {"+named+`,"by":"api_token"}`,
		"website.resumed {"+named+`,"by":"api_token"}`,
		"website.plan_changed {"+named+`,"plan":"gold","by":"api_token"}`,
		"website.deleted {"+named+`,"by":"api_token"}`,
		"website.created {"+busy+`,"kind":"account","by":"api_token"}`,
		"website.suspended {"+busy+`,"by":"api_token"}`)
}

// Who did it, in one of four kinds.
func TestEventBy(t *testing.T) {
	for _, c := range []struct {
		p     operator.Principal
		actor string
		want  string
	}{
		{operator.Principal{}, "local-operator", "admin"},
		{operator.Principal{}, "admin:mary", "admin"},
		{operator.Principal{TokenID: "t1"}, "local-operator", "api_token"},
		{operator.Principal{}, "customer:agency", "customer"},
		{operator.Principal{}, "scheduler", "automatic"},
		{operator.Principal{}, aiAutoActor, "automatic"},
	} {
		if got := eventBy(c.p, c.actor); got != c.want {
			t.Errorf("%+v %q: %s, want %s", c.p, c.actor, got, c.want)
		}
	}
}
