package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sifruno/internal/activitylog"
	"sifruno/internal/operator"
	"sifruno/internal/serverinfo"
	"sifruno/internal/statuspage"
)

// statusServices is this server's list of services for a test, with what the
// page must never repeat in it, and a count of the times it was read.
type statusServices struct {
	stopped atomic.Value // the unit that is stopped, or ""
	reads   atomic.Int64
}

func (s *statusServices) Services() serverinfo.Services {
	s.reads.Add(1)
	stopped, _ := s.stopped.Load().(string)
	list := serverinfo.Services{Manager: "systemd", SampledAt: time.Now()}
	list.Available = true
	for _, name := range []string{"lshttpd.service", "mariadb.service", "stalwart.service", "pdns.service", "sifruno-broker.service"} {
		status := "running"
		if name == stopped {
			status = "stopped"
		}
		list.Items = append(list.Items, serverinfo.Service{ID: name, Name: name, DisplayName: "OpenLiteSpeed 1.9.6 on panel.example.test 203.0.113.10", Status: status})
	}
	return list
}

type statusRig struct {
	siteFixture
	page     *statuspage.Page
	services *statusServices
	site     Website
	activity *activitylog.Store
	cookie   *http.Cookie
	csrf     string
}

// statusPageRig is the actions fixture's panel with a status page that
// offers every group, off.
func statusPageRig(t *testing.T) *statusRig {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	r := &statusRig{siteFixture: f, services: &statusServices{}, site: site}
	var err error
	r.page, err = statuspage.Open(statuspage.Config{Dir: filepath.Join(realTempDir(t), "status-page"), Groups: statuspage.Offered(true, true, true, true), Monitor: r.services, WebAnswers: func(context.Context) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	r.activity, err = activitylog.Open(filepath.Join(realTempDir(t), "activity"))
	if err != nil {
		t.Fatal(err)
	}
	r.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, StatusPage: r.page, Activity: r.activity, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	r.cookie, r.csrf = websiteSignIn(t, r.siteFixture)
	return r
}

func (r *statusRig) get(t *testing.T) StatusPageSettings {
	t.Helper()
	return readStatusSettings(t, websiteRequest(r.handler, "GET", statusPageSettingsPath, nil, r.cookie, ""))
}

// post makes a change over the saved revision and answers the page after it.
func (r *statusRig) post(t *testing.T, path string, body map[string]any) StatusPageSettings {
	t.Helper()
	body["expected_revision"] = r.get(t).Revision
	return readStatusSettings(t, websiteRequest(r.handler, "POST", path, body, r.cookie, r.csrf))
}

func readStatusSettings(t *testing.T, w *httptest.ResponseRecorder) StatusPageSettings {
	t.Helper()
	var got StatusPageSettings
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return got
}

// statusChanges is one valid body per change, for the message id.
func statusChanges(id string) map[string]map[string]any {
	return map[string]map[string]any{
		statusPageSettingsPath: {"enabled": false, "expected_revision": 2},
		statusPageMessagesPath: {"kind": "problem", "text": "Mine", "expected_revision": 2},
		statusPageUpdatePath:   {"id": id, "text": "Mine", "expected_revision": 2},
		statusPageClosePath:    {"id": id, "expected_revision": 2},
		statusPageRemovePath:   {"id": id, "expected_revision": 2},
	}
}

func TestStatusPageSettings(t *testing.T) {
	r := statusPageRig(t)
	if got := r.get(t); got.Enabled || got.Revision != 0 || len(got.Groups) != 0 || len(got.Messages) != 0 {
		t.Fatalf("at first: %+v", got)
	}
	if got := r.post(t, statusPageSettingsPath, map[string]any{"enabled": true}); !got.Enabled || got.Revision != 1 || len(got.Groups) != 5 || got.Groups[0].State != "unknown" {
		t.Fatalf("on: %+v", got)
	}
	r.page.Look(t.Context())
	if got := r.get(t); got.Groups[0].State != "works" || got.CheckedAt.IsZero() {
		t.Fatalf("looked at: %+v", got)
	}
	at := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }
	got := r.post(t, statusPageMessagesPath, map[string]any{"kind": "maintenance", "text": "New disks.\r\nAll websites stop.", "starts": at(time.Hour), "ends": at(2 * time.Hour)})
	if len(got.Messages) != 1 || got.Messages[0].State != "planned" || got.Messages[0].Texts[0].Text != "New disks.\nAll websites stop." {
		t.Fatalf("written: %+v", got.Messages)
	}
	id, later := got.Messages[0].ID, at(3*time.Hour)
	if got = r.post(t, statusPageUpdatePath, map[string]any{"id": id, "text": "It takes longer.", "ends": later}); len(got.Messages[0].Texts) != 2 || got.Messages[0].Ends.Format(time.RFC3339) != later {
		t.Fatalf("updated: %+v", got.Messages)
	}
	if got = r.post(t, statusPageClosePath, map[string]any{"id": id, "text": "Done."}); got.Messages[0].State != "closed" || len(got.Messages[0].Texts) != 3 {
		t.Fatalf("closed: %+v", got.Messages)
	}
	if got = r.post(t, statusPageRemovePath, map[string]any{"id": id}); len(got.Messages) != 0 {
		t.Fatalf("removed: %+v", got.Messages)
	}
	if got = r.post(t, statusPageSettingsPath, map[string]any{"enabled": false}); got.Enabled || len(got.Groups) != 0 || !got.CheckedAt.IsZero() {
		t.Fatalf("off: %+v", got)
	}

	// Each change is on the Activity page, by what it was and never by what
	// was written.
	r.activity.Sync()
	page, err := r.activity.List(activitylog.Query{})
	if err != nil {
		t.Fatal(err)
	}
	entries := page.Items
	var seen []string
	for _, entry := range entries {
		if strings.Contains(entry.Operation, "status") {
			seen = append(seen, entry.Operation+":"+entry.Variant)
		}
	}
	if got := strings.Join(seen, " "); got != "save-status-page:off remove-status-message: close-status-message: update-status-message: write-status-message:maintenance save-status-page:on" {
		t.Fatalf("activity: %s", got)
	}
	if raw, _ := json.Marshal(entries); strings.Contains(string(raw), "disks") {
		t.Fatal("the activity record has the admin's words")
	}
}

// Nobody but an admin in a session of its own reads the settings or changes
// the page: not a visitor, a customer, an admin viewing as one, a reseller
// or an API token.
func TestStatusPageSettingsAreForAdminsOnly(t *testing.T) {
	r := statusPageRig(t)
	r.post(t, statusPageSettingsPath, map[string]any{"enabled": true})
	id := r.post(t, statusPageMessagesPath, map[string]any{"kind": "problem", "text": "Email is slow."}).Messages[0].ID
	stored, err := os.ReadFile(r.page.Path())
	if err != nil {
		t.Fatal(err)
	}
	remote := operator.Remote(r.handler, []string{"panel.example.test"})
	refusedAll := func(who string, status int, code string, ask func(method, path string, body any) *httptest.ResponseRecorder) {
		t.Helper()
		check := func(method, path string, body any) {
			if w := ask(method, path, body); w.Code != status || problem(w) != code || strings.Contains(w.Body.String(), "slow") {
				t.Errorf("%s: %s %s: %d %s", who, method, path, w.Code, w.Body.String())
			}
		}
		check("GET", statusPageSettingsPath, nil)
		for path, body := range statusChanges(id) {
			check("POST", path, body)
		}
		if now, err := os.ReadFile(r.page.Path()); err != nil || string(now) != string(stored) {
			t.Fatalf("%s changed the page: %s %v", who, now, err)
		}
	}
	refusedAll("a visitor", 401, "unauthorized", func(method, path string, body any) *httptest.ResponseRecorder {
		return websiteRequest(r.handler, method, path, body, nil, "")
	})
	customer, customerCSRF := customerSession(t, r.siteFixture, r.cookie, r.csrf, "alice", loopback(r.siteFixture), r.site.AccountID)
	refusedAll("a customer", 403, "customer_not_allowed", func(method, path string, body any) *httptest.ResponseRecorder {
		return websiteRequest(r.handler, method, path, body, customer, customerCSRF)
	})
	if w := websiteRequest(r.handler, "POST", "/api/v1/session/customers/alice/reseller", map[string]int{"customers": 5}, r.cookie, r.csrf); w.Code != 200 {
		t.Fatalf("make a reseller: %d %s", w.Code, w.Body.String())
	}
	refusedAll("a reseller", 403, "customer_not_allowed", func(method, path string, body any) *httptest.ResponseRecorder {
		return websiteRequest(r.handler, method, path, body, customer, customerCSRF)
	})
	w := websiteRequest(r.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "WHMCS", "expires_in_days": 30}, r.cookie, r.csrf)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil || created.Token == "" {
		t.Fatalf("create token: %d", w.Code)
	}
	for _, network := range []bool{false, true} {
		handler := r.handler
		if network {
			handler = remote
		}
		refusedAll("an API token", 403, "token_not_allowed", func(method, path string, body any) *httptest.ResponseRecorder {
			return clientRequest(handler, network, method, path, created.Token, body)
		})
	}
	if w := websiteRequest(r.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, r.cookie, r.csrf); w.Code != 200 {
		t.Fatalf("view as: %d", w.Code)
	}
	refusedAll("an admin viewing as a customer", 403, "customer_not_allowed", func(method, path string, body any) *httptest.ResponseRecorder {
		return websiteRequest(r.handler, method, path, body, r.cookie, r.csrf)
	})
}

func TestStatusPageSettingsNeedOriginAndCSRF(t *testing.T) {
	r := statusPageRig(t)
	for path, body := range statusChanges("x") {
		if w := websiteRequest(r.handler, "POST", path, body, r.cookie, strings.Repeat("x", 43)); w.Code != 403 || problem(w) != "csrf_invalid" {
			t.Errorf("%s without the page's token: %d %s", path, w.Code, w.Body.String())
		}
		request := httptest.NewRequest("POST", "http://127.0.0.1:8080"+path, strings.NewReader("{}"))
		request.RemoteAddr, request.Header["Origin"], request.Header["Content-Type"], request.Header["X-Csrf-Token"] = "127.0.0.1:14000", []string{"http://evil.example"}, []string{"application/json"}, []string{r.csrf}
		request.AddCookie(r.cookie)
		w := httptest.NewRecorder()
		r.handler.ServeHTTP(w, request)
		if w.Code != 403 || problem(w) != "origin_not_allowed" {
			t.Errorf("%s from another origin: %d %s", path, w.Code, w.Body.String())
		}
		if w := websiteRequest(r.handler, "PUT", path, body, r.cookie, r.csrf); w.Code != 405 {
			t.Errorf("PUT %s: %d", path, w.Code)
		}
	}
	if got := r.get(t); got.Revision != 0 {
		t.Fatalf("changed: %+v", got)
	}
}

func TestStatusPageSettingsRefusals(t *testing.T) {
	r := statusPageRig(t)
	id := r.post(t, statusPageMessagesPath, map[string]any{"kind": "problem", "text": "Email is slow."}).Messages[0].ID
	closed := r.post(t, statusPageMessagesPath, map[string]any{"kind": "problem", "text": "Old."}).Messages[0].ID
	r.post(t, statusPageClosePath, map[string]any{"id": closed})
	at := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }
	before := r.get(t)
	for _, c := range []struct {
		name, path, body string
		status           int
		detail, field    string
	}{
		{"a switch that says nothing", statusPageSettingsPath, `{"expected_revision":3}`, 422, "did not say what it changes", ""},
		{"a switch without a revision", statusPageSettingsPath, `{"enabled":true}`, 422, "did not say what it changes", ""},
		{"a switch that is text", statusPageSettingsPath, `{"enabled":"yes","expected_revision":3}`, 422, "enabled must be true or false.", ""},
		{"an older revision", statusPageSettingsPath, `{"enabled":true,"expected_revision":1}`, 409, "Another admin changed the status page", ""},
		{"no words", statusPageMessagesPath, `{"kind":"problem","text":" ","expected_revision":3}`, 422, "Nothing was written. Write what customers should know. Nothing changed.", "body.text"},
		{"1001 letters", statusPageMessagesPath, `{"kind":"problem","text":"` + strings.Repeat("a", 1001) + `","expected_revision":3}`, 422, "The message is 1001 letters long", "body.text"},
		{"another kind", statusPageMessagesPath, `{"kind":"party","text":"a","expected_revision":3}`, 422, "a problem or planned maintenance", "body.kind"},
		{"a time that is none", statusPageMessagesPath, `{"kind":"maintenance","text":"a","starts":"Friday","ends":"","expected_revision":3}`, 422, "was not a date and time", "body.starts"},
		{"maintenance without an end", statusPageMessagesPath, `{"kind":"maintenance","text":"a","starts":"` + at(time.Hour) + `","expected_revision":3}`, 422, "needs the time it ends", "body.ends"},
		{"markup's own key", statusPageMessagesPath, `{"kind":"problem","text":"a","html":"<b>","expected_revision":3}`, 422, "Send only kind, text and expected_revision, optionally with starts, ends.", ""},
		{"an update of nothing", statusPageUpdatePath, `{"id":"gone","text":"a","expected_revision":3}`, 404, "no longer on the status page", ""},
		{"an update of a closed one", statusPageUpdatePath, `{"id":"` + closed + `","text":"a","expected_revision":3}`, 409, "takes no more updates", ""},
		{"an end for a problem", statusPageUpdatePath, `{"id":"` + id + `","text":"a","ends":"` + at(time.Hour) + `","expected_revision":3}`, 422, "Only maintenance has an end", "body.ends"},
		{"closing twice", statusPageClosePath, `{"id":"` + closed + `","expected_revision":3}`, 409, "takes no more updates", ""},
		{"removing nothing", statusPageRemovePath, `{"id":"gone","expected_revision":3}`, 404, "no longer on the status page", ""},
	} {
		w := websiteRequest(r.handler, "POST", c.path, c.body, r.cookie, r.csrf)
		if w.Code != c.status || !strings.Contains(problemDetail(t, w), c.detail) || (c.field != "" && !strings.Contains(w.Body.String(), `"`+c.field+`"`)) {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body.String())
		}
	}
	if now := r.get(t); now.Revision != before.Revision || len(now.Messages) != 2 {
		t.Fatalf("a refusal changed it: %+v", now)
	}
	// The longest message fits with every letter written as a JSON escape.
	longest := `{"kind":"problem","text":"` + strings.Repeat(`\ud83d\ude00`, 1000) + `","expected_revision":3}`
	if got := readStatusSettings(t, websiteRequest(r.handler, "POST", statusPageMessagesPath, longest, r.cookie, r.csrf)); got.Messages[0].Texts[0].Text != strings.Repeat("😀", 1000) {
		t.Fatal("the longest message did not fit")
	}
}

// Without its folder, or with a damaged file, each route says so and where.
func TestStatusPageSettingsUnavailable(t *testing.T) {
	r := statusPageRig(t)
	without := New(Options{Operator: r.manager, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	if w := websiteRequest(without, "GET", statusPageSettingsPath, nil, r.cookie, ""); w.Code != 503 || !strings.Contains(problemDetail(t, w), "cannot keep a status page") {
		t.Fatalf("no folder: %d %s", w.Code, w.Body.String())
	}
	for path, body := range statusChanges("x") {
		if w := websiteRequest(without, "POST", path, body, r.cookie, r.csrf); w.Code != 503 {
			t.Errorf("no folder, %s: %d", path, w.Code)
		}
	}
	if err := os.WriteFile(r.page.Path(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	damaged, err := statuspage.Open(statuspage.Config{Dir: filepath.Dir(r.page.Path())})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Options{Operator: r.manager, StatusPage: damaged, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	if w := websiteRequest(handler, "GET", statusPageSettingsPath, nil, r.cookie, ""); w.Code != 503 || !strings.Contains(problemDetail(t, w), "is damaged") || !strings.Contains(w.Body.String(), "status-page.json") {
		t.Fatalf("damaged: %d %s", w.Code, w.Body.String())
	}
}
