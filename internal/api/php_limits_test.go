package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/activitylog"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/olsweb"
	"sifruno/internal/phplimits"
)

// phpLimitsFixture is phpSettingsFixture with a place for the limits: one
// website, moved here with memory_limit and max_execution_time locked, that
// customer alice has.
func phpLimitsFixture(t *testing.T, activity *activitylog.Store) (siteFixture, *phpSettingsBroker, *phplimits.Store, Website) {
	t.Helper()
	store, err := phplimits.Open(filepath.Join(realTempDir(t), "php-limits"))
	if err != nil {
		t.Fatal(err)
	}
	f, broker, site, _ := phpSettingsFixtureWith(t, activity, store)
	return f, broker, store, site
}

func phpLimitsBody(revision any, limits map[string]string) map[string]any {
	body := map[string]any{"expected_revision": revision}
	for _, name := range []string{"memory_limit", "upload_max_filesize", "post_max_size", "max_execution_time", "max_input_time", "max_input_vars"} {
		body[name] = limits[name]
	}
	return body
}

func decodePHPLimits(t *testing.T, w *httptest.ResponseRecorder) PHPLimits {
	t.Helper()
	var out PHPLimits
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("answer %d %s", w.Code, w.Body.String())
	}
	return out
}

// TestPHPLimitsAreAnAdminsToSave: an admin reads and saves them; a wrong
// value, a stale save and a body of another shape change nothing; a
// customer, an admin viewing as one, an API token and no session get none.
func TestPHPLimitsAreAnAdminsToSave(t *testing.T) {
	f, _, store, site := phpLimitsFixture(t, nil)
	cookie, csrf := websiteSignIn(t, f)
	if got := decodePHPLimits(t, websiteRequest(f.handler, "GET", phpLimitsPath, nil, cookie, "")); got != (PHPLimits{}) {
		t.Fatalf("before any save %+v", got)
	}
	limits := map[string]string{"memory_limit": "256m", "upload_max_filesize": "64M", "post_max_size": "64M", "max_input_vars": "5000"}
	got := decodePHPLimits(t, websiteRequest(f.handler, "POST", phpLimitsPath, phpLimitsBody(0, limits), cookie, csrf))
	want := PHPLimits{MemoryLimit: "256M", UploadMaxFilesize: "64M", PostMaxSize: "64M", MaxInputVars: "5000", Revision: 1}
	if got != want {
		t.Fatalf("saved %+v", got)
	}
	if got = decodePHPLimits(t, websiteRequest(f.handler, "GET", phpLimitsPath, nil, cookie, "")); got != want {
		t.Fatalf("read back %+v", got)
	}

	w := websiteRequest(f.handler, "POST", phpLimitsPath, phpLimitsBody(1, map[string]string{"max_execution_time": "0"}), cookie, csrf)
	if p := problemOf(t, w); w.Code != 422 || len(p.Errors) != 1 || p.Errors[0].Location != "body.max_execution_time" || !strings.Contains(p.Detail, "Nothing was saved. Correct it, then save again.") {
		t.Fatalf("a wrong value: %d %+v", w.Code, p)
	}
	if w = websiteRequest(f.handler, "POST", phpLimitsPath, phpLimitsBody(0, nil), cookie, csrf); w.Code != 409 || problemOf(t, w).Detail != phpLimitsStale {
		t.Fatalf("a stale save: %d %s", w.Code, w.Body.String())
	}
	for name, body := range map[string]any{"no revision": map[string]any{"memory_limit": "1G"}, "another field": map[string]any{"memory_limit": "1G", "all": true}, "a number": map[string]any{"memory_limit": 512}} {
		if w = websiteRequest(f.handler, "POST", phpLimitsPath, body, cookie, csrf); w.Code != 422 {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if w = websiteRequest(f.handler, "POST", phpLimitsPath, phpLimitsBody(1, nil), cookie, ""); w.Code != 403 {
		t.Fatalf("without the CSRF header: %d", w.Code)
	}

	customer, customerCSRF := customerSession(t, f, cookie, csrf, "alice", loopback(f), site.AccountID)
	for _, method := range []string{"GET", "POST"} {
		var body any
		if method == "POST" {
			body = phpLimitsBody(1, map[string]string{"memory_limit": "65536M"})
		}
		if w = websiteRequest(f.handler, method, phpLimitsPath, body, customer, customerCSRF); w.Code != 403 || problem(w) != "customer_not_allowed" {
			t.Fatalf("a customer's %s: %d %s", method, w.Code, w.Body.String())
		}
		if w = websiteRequest(f.handler, method, phpLimitsPath, body, nil, ""); w.Code != 401 {
			t.Fatalf("%s without a session: %d", method, w.Code)
		}
	}
	if saved, err := store.Read(); err != nil || saved.Revision != 1 {
		t.Fatalf("after the refusals %+v %v", saved, err)
	}
}

// TestCustomerChangesPHPSettingsWithinTheLimits: a customer changes only
// what an admin allows, no higher than the limit; what the old server locked
// and what the admin set apart from that stays as it is.
func TestCustomerChangesPHPSettingsWithinTheLimits(t *testing.T) {
	f, broker, store, site := phpLimitsFixture(t, nil)
	admin, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, admin, adminCSRF, "alice", loopback(f), site.AccountID)
	path := sitePath(site, "php-settings")
	read := func() WebsitePHPSettings {
		t.Helper()
		return decodePHPSettings(t, websiteRequest(f.handler, "GET", path, nil, cookie, ""))
	}
	limits := uint64(0)
	body := func(revision uint64, settings ...string) map[string]any {
		list := []map[string]string{}
		for _, s := range settings {
			name, value, _ := strings.Cut(s, "=")
			list = append(list, map[string]string{"name": name, "value": value})
		}
		return map[string]any{"settings": list, "expected_revision": revision, "limits_revision": limits}
	}
	post := func(revision uint64, settings ...string) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", path, body(revision, settings...), cookie, csrf)
	}

	// Nothing saved: nothing to change, for a customer only.
	if got := read(); len(got.Editable) != 0 || len(got.Limits) != 0 || len(got.Settings) != 3 {
		t.Fatalf("before any limit %+v", got)
	}
	if w := post(site.Revision, "max_input_vars=3000"); w.Code != 403 || problemOf(t, w).Detail != phpSettingsHostOnly {
		t.Fatalf("a change before any limit: %d %s", w.Code, w.Body.String())
	}
	if _, err := store.Save(phplimits.Limits{"memory_limit": "1G", "upload_max_filesize": "64M", "max_execution_time": "300", "max_input_vars": "5000"}, 0); err != nil {
		t.Fatal(err)
	}
	// memory_limit and max_execution_time are locked by the move.
	got := read()
	if !slices.Equal(got.Editable, []string{"upload_max_filesize", "max_input_vars"}) || fmt.Sprint(got.Limits) != "[{upload_max_filesize 64M} {max_input_vars 5000}]" {
		t.Fatalf("with limits %+v", got)
	}
	if got.LimitsRevision == nil || *got.LimitsRevision != 1 {
		t.Fatalf("the limits' revision %v", got.LimitsRevision)
	}
	if got := decodePHPSettings(t, websiteRequest(f.handler, "GET", path, nil, admin, "")); len(got.Editable) != 6 || len(got.Limits) != 0 || got.LimitsRevision != nil {
		t.Fatalf("the admin's read %+v", got)
	}

	// A form made from other limits, or by another kind of session, left
	// out what it could not change then: nothing is saved from it.
	stale, without := body(site.Revision, "max_input_vars=3000"), body(site.Revision, "max_input_vars=3000")
	delete(without, "limits_revision")
	limits = 1
	now := body(site.Revision, "max_input_vars=3000")
	for name, w := range map[string]*httptest.ResponseRecorder{
		"other limits":          websiteRequest(f.handler, "POST", path, stale, cookie, csrf),
		"an admin's form":       websiteRequest(f.handler, "POST", path, without, cookie, csrf),
		"a customer's by admin": websiteRequest(f.handler, "POST", path, now, admin, adminCSRF),
	} {
		if w.Code != 409 || problemOf(t, w).Detail != phpSettingsOtherLimits {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	now["limits_revision"] = "1"
	if w := websiteRequest(f.handler, "POST", path, now, cookie, csrf); w.Code != 422 || !strings.Contains(w.Body.String(), "limits_revision must be a whole number.") {
		t.Fatalf("a revision that is text: %d %s", w.Code, w.Body.String())
	}

	// Above a limit, not allowed, and out of the setting's own range: each
	// is named, and nothing reaches the account service.
	w := post(site.Revision, "upload_max_filesize=65M", "max_input_vars=5000", "post_max_size=70M", "memory_limit=64M")
	p := problemOf(t, w)
	if w.Code != 422 || len(p.Errors) != 3 || p.Errors[0].Location != "body.settings[0].value" || p.Errors[0].Message != "upload_max_filesize can be at most 64M here. Whoever runs this server can allow more." ||
		p.Errors[1].Location != "body.settings[2].name" || p.Errors[2].Location != "body.settings[3].name" {
		t.Fatalf("outside the limits: %d %+v", w.Code, p)
	}
	if w = post(site.Revision, "max_input_vars=99"); w.Code != 422 || !strings.Contains(problemOf(t, w).Errors[0].Message, "must be from 100 to") {
		t.Fatalf("outside the range: %d %s", w.Code, w.Body.String())
	}
	if len(broker.sets) != 0 {
		t.Fatalf("a refused change reached the account service: %q", broker.sets)
	}

	// Within the limits.
	got = decodePHPSettings(t, post(site.Revision, "upload_max_filesize=64m", "max_input_vars=5000"))
	if got.Revision != site.Revision+1 || !slices.Equal(got.Editable, []string{"upload_max_filesize", "max_input_vars"}) || !strings.Contains(fmt.Sprint(got.Settings), "{upload_max_filesize 64M panel false}") {
		t.Fatalf("changed %+v", got)
	}
	if want := "actor=customer:alice"; !strings.HasSuffix(broker.sets[0], want) {
		t.Fatalf("the change is not the customer's: %q, want %s", broker.sets[0], want)
	}

	// The admin sets two higher than the limit and one the customer has no
	// say in. The customer's next change keeps them, and may send back the
	// value above the limit, but not another one above it.
	broker.mu.Lock()
	broker.panel[site.AccountID] = []olsweb.PHPSetting{{Name: "max_execution_time", Value: "900"}, {Name: "max_input_vars", Value: "20000"}, {Name: "post_max_size", Value: "32M"}}
	broker.sets = nil
	broker.mu.Unlock()
	if w = post(site.Revision+1, "max_input_vars=20001"); w.Code != 422 {
		t.Fatalf("above the limit again: %d", w.Code)
	}
	// post_max_size is the admin's here, so a larger upload is the one refused.
	w = post(site.Revision+1, "upload_max_filesize=64M", "max_input_vars=20000")
	if p = problemOf(t, w); w.Code != 422 || len(p.Errors) != 1 || p.Errors[0].Location != "body.settings[0].value" || p.Errors[0].Message != "upload_max_filesize can be at most post_max_size (32M): a file upload is sent inside a post. Whoever runs this server can raise post_max_size." {
		t.Fatalf("an upload above the admin's post size: %d %+v", w.Code, p)
	}
	if w = post(site.Revision+1, "upload_max_filesize=16M", "max_input_vars=20000"); w.Code != 200 {
		t.Fatalf("keeping a higher value: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(broker.sets[0], "upload_max_filesize=16M,max_input_vars=20000,post_max_size=32M,max_execution_time=900 ") {
		t.Fatalf("the admin's settings were not kept: %q", broker.sets[0])
	}
	// Clearing its own leaves the admin's.
	if w = post(site.Revision + 2); w.Code != 200 || !strings.Contains(broker.sets[1], " post_max_size=32M,max_execution_time=900 ") {
		t.Fatalf("clearing: %d %q", w.Code, broker.sets)
	}

	// The web server's refusal does not send a customer to the server.
	broker.mu.Lock()
	broker.setErr = fmt.Errorf("%w: config test", hostaccounts.ErrWebRejected)
	broker.mu.Unlock()
	if w = post(site.Revision+3, "max_input_vars=3000"); w.Code != 422 || problemOf(t, w).Detail != phpSettingsCustomerNo {
		t.Fatalf("refused by the web server: %d %s", w.Code, w.Body.String())
	}

	// A record that cannot be read allows nothing, and the admin is told
	// where it is.
	if err := os.WriteFile(store.Path(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if got = read(); len(got.Editable) != 0 {
		t.Fatalf("with a damaged record %+v", got)
	}
	if w = post(site.Revision+3, "max_input_vars=3000"); w.Code != 403 {
		t.Fatalf("a change with a damaged record: %d", w.Code)
	}
	if w = websiteRequest(f.handler, "GET", phpLimitsPath, nil, admin, ""); w.Code != 503 || !strings.Contains(w.Body.String(), store.Path()) {
		t.Fatalf("the admin's read of a damaged record: %d %s", w.Code, w.Body.String())
	}
}

// TestCustomerMemoryLimitIsNeverMoreThanTheWebsitesMemory: a limit above
// the website's memory is that memory.
func TestCustomerMemoryLimitIsNeverMoreThanTheWebsitesMemory(t *testing.T) {
	view := WebsitePHPSettings{MemoryLimitMax: "512M"}
	for limit, want := range map[string]string{"1G": "512M", "512M": "512M", "256M": "256M"} {
		got := view.forCustomer(phplimits.Saved{Limits: phplimits.Limits{"memory_limit": limit}})
		if len(got.Limits) != 1 || got.Limits[0].Value != want {
			t.Errorf("%s: %+v", limit, got.Limits)
		}
	}
}

// TestCustomerDoesNotClearASettingPastItsLimit: without a value of its own a
// setting goes back to what the move brought, so a customer clears one only
// when that is within its limit.
func TestCustomerDoesNotClearASettingPastItsLimit(t *testing.T) {
	view := WebsitePHPSettings{Settings: []WebsitePHPSetting{{Name: "max_execution_time", Value: "60", Source: "panel"}, {Name: "max_input_vars", Value: "3000", Source: "panel"}}}.
		forCustomer(phplimits.Saved{Limits: phplimits.Limits{"max_execution_time": "120", "max_input_vars": "5000"}})
	for moved, over := range map[string]bool{"": false, "90": false, "120": false, "121": true, "0": true, "-1": true} {
		before := map[string]string{}
		if moved != "" {
			before["max_execution_time"] = moved
		}
		set, problems := customerPHPSet([]hostaccounts.PHPSettingInput{{Name: "max_input_vars", Value: "4000"}}, view, before)
		if len(set) != 1 || over != (len(problems) == 1) {
			t.Fatalf("back to %q: %v %+v", moved, set, problems)
		}
		if over && (problems[0].Index != -1 || problems[0].Field != "max_execution_time" || !strings.Contains(problems[0].Message, "goes back to "+moved+",")) {
			t.Fatalf("back to %q: %+v", moved, problems[0])
		}
		// Kept or changed, it is no clearing.
		if _, problems = customerPHPSet([]hostaccounts.PHPSettingInput{{Name: "max_execution_time", Value: "100"}}, view, before); len(problems) != 0 {
			t.Fatalf("changed over %q: %+v", moved, problems)
		}
	}
	// Nothing set here: nothing is cleared.
	view.Settings = view.Settings[1:]
	if _, problems := customerPHPSet(nil, view, map[string]string{"max_execution_time": "0"}); len(problems) != 0 {
		t.Fatalf("not set here: %+v", problems)
	}
}

func TestPHPLimitsWithoutAStore(t *testing.T) {
	f, _, _, _ := phpSettingsFixture(t, nil)
	cookie, csrf := websiteSignIn(t, f)
	for method, body := range map[string]any{"GET": nil, "POST": phpLimitsBody(0, nil)} {
		if w := websiteRequest(f.handler, method, phpLimitsPath, body, cookie, csrf); w.Code != 503 || problemOf(t, w).Detail != phpLimitsUnavailable {
			t.Errorf("%s: %d %s", method, w.Code, w.Body.String())
		}
	}
}
