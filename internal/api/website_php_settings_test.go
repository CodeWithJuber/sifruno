package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/activitylog"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/olsweb"
	"sifruno/internal/phplimits"
)

// phpSettingsBroker adds the PHP settings operation to the domains fake:
// each account's moved settings, the panel's set as the broker records it,
// and its memory.
type phpSettingsBroker struct {
	*domainsBroker
	mu     sync.Mutex
	moved  map[string][]olsweb.PHPSetting
	panel  map[string][]olsweb.PHPSetting
	memory int
	// readErr fails every read; once readFrom changes have been asked
	// for (0: never), every read fails too. setErr is the change's answer,
	// and nothing changes.
	readErr, setErr error
	readFrom        int
	sets            []string
}

func (b *phpSettingsBroker) PHPSettings(_ context.Context, id string) (hostaccounts.PHPSettingsView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.readErr != nil || (b.readFrom > 0 && len(b.sets) >= b.readFrom) {
		return hostaccounts.PHPSettingsView{}, errors.Join(hostaccounts.ErrUnavailable, b.readErr)
	}
	accounts, _ := b.List(context.Background())
	for _, a := range accounts {
		if a.ID == id {
			moved, panel := b.moved[id], b.panel[id]
			if moved == nil {
				moved = []olsweb.PHPSetting{}
			}
			if panel == nil {
				panel = []olsweb.PHPSetting{}
			}
			return hostaccounts.PHPSettingsView{AccountID: id, Revision: a.Revision, MemoryMiB: b.memory, Moved: moved, Panel: panel}, nil
		}
	}
	return hostaccounts.PHPSettingsView{}, hostaccounts.ErrNotFound
}

func (b *phpSettingsBroker) SetPHPSettings(_ context.Context, id string, in hostaccounts.PHPSettingsInput, actor string) (hostaccounts.Account, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var parts []string
	for _, s := range in.Settings {
		parts = append(parts, s.Name+"="+s.Value)
	}
	b.sets = append(b.sets, fmt.Sprintf("php_settings %s %s rev=%d reason=%q actor=%s", id, strings.Join(parts, ","), in.ExpectedRevision, in.Reason, actor))
	if b.setErr != nil {
		return hostaccounts.Account{}, b.setErr
	}
	if len(hostaccounts.CheckPHPSettingsInput(in.Settings, b.memory)) != 0 {
		return hostaccounts.Account{}, hostaccounts.ErrInvalid
	}
	a, err := b.changed("php_settings", id, in.ExpectedRevision, func(*hostaccounts.Account) {})
	if err != nil {
		return hostaccounts.Account{}, err
	}
	next := []olsweb.PHPSetting{}
	for _, s := range in.Settings {
		next = append(next, olsweb.PHPSetting{Name: s.Name, Value: strings.ToUpper(s.Value)})
	}
	slices.SortFunc(next, func(x, y olsweb.PHPSetting) int { return strings.Compare(x.Name, y.Name) })
	b.panel[id] = next
	return a, nil
}

// phpSettingsFixture is the panel with two websites (example.com, and
// other.example for another customer), example.com moved here with three
// settings, one of them locked, and 512 MiB of memory.
func phpSettingsFixture(t *testing.T, activity *activitylog.Store) (siteFixture, *phpSettingsBroker, Website, Website) {
	t.Helper()
	return phpSettingsFixtureWith(t, activity, nil)
}

// phpSettingsFixtureWith also gives the panel a record of how far customers
// may change PHP settings.
func phpSettingsFixtureWith(t *testing.T, activity *activitylog.Store, limits *phplimits.Store) (siteFixture, *phpSettingsBroker, Website, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	other := makeSite(t, runner, "other.example", "8.3")
	p := &phpSettingsBroker{domainsBroker: &domainsBroker{sitesBroker: broker}, memory: 512, panel: map[string][]olsweb.PHPSetting{}, moved: map[string][]olsweb.PHPSetting{
		site.AccountID: {{Name: "display_errors", Value: "off", Flag: true}, {Name: "max_execution_time", Value: "90", Admin: true}, {Name: "memory_limit", Value: "2G", Admin: true}},
	}}
	o := Options{Operator: f.manager, Accounts: p, Wizard: runner, PHPLimits: limits, AllowedOrigins: []string{"http://127.0.0.1:8080"}}
	if activity != nil {
		o.Activity = activity
	}
	f.handler = New(o)
	broker.mu.Lock()
	broker.changes = nil
	otherAccount := broker.accounts[1]
	broker.mu.Unlock()
	return f, p, site, website(otherAccount, other, nil)
}

func decodePHPSettings(t *testing.T, w *httptest.ResponseRecorder) WebsitePHPSettings {
	t.Helper()
	var out WebsitePHPSettings
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("answer %d %s", w.Code, w.Body.String())
	}
	return out
}

// problemOf reads a Huma problem: its detail and each error's location,
// message and value.
func problemOf(t *testing.T, w *httptest.ResponseRecorder) huma.ErrorModel {
	t.Helper()
	var p huma.ErrorModel
	if json.Unmarshal(w.Body.Bytes(), &p) != nil {
		t.Fatalf("not a problem: %d %s", w.Code, w.Body.String())
	}
	return p
}

func TestWebsitePHPSettingsReadAndChange(t *testing.T) {
	f, broker, site, _ := phpSettingsFixture(t, nil)
	cookie, csrf := websiteSignIn(t, f)
	path := sitePath(site, "php-settings")

	got := decodePHPSettings(t, websiteRequest(f.handler, "GET", path, nil, cookie, ""))
	want := WebsitePHPSettings{AccountID: site.AccountID, Revision: site.Revision, MemoryLimitMax: "512M", Editable: hostaccounts.PHPSettingNames, Settings: []WebsitePHPSetting{
		{Name: "display_errors", Value: "off", Source: "move"},
		{Name: "max_execution_time", Value: "90", Source: "move", Locked: true},
		// The move's 2G is more than the website's memory: it gets 512M.
		{Name: "memory_limit", Value: "512M", Source: "move", Locked: true},
	}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("read\n%+v\nwant\n%+v", got, want)
	}

	w := websiteRequest(f.handler, "POST", path, map[string]any{"settings": []map[string]string{
		{"name": "memory_limit", "value": "256m"}, {"name": "max_execution_time", "value": "120"}, {"name": "upload_max_filesize", "value": "64M"},
	}, "expected_revision": site.Revision}, cookie, csrf)
	got = decodePHPSettings(t, w)
	want = WebsitePHPSettings{AccountID: site.AccountID, Revision: site.Revision + 1, MemoryLimitMax: "512M", Editable: hostaccounts.PHPSettingNames, Settings: []WebsitePHPSetting{
		{Name: "display_errors", Value: "off", Source: "move"},
		{Name: "max_execution_time", Value: "120", Source: "panel", Locked: true},
		{Name: "memory_limit", Value: "256M", Source: "panel", Locked: true},
		{Name: "upload_max_filesize", Value: "64M", Source: "panel"},
	}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("after the change\n%+v\nwant\n%+v", got, want)
	}
	wantSet := fmt.Sprintf(`php_settings %s memory_limit=256m,max_execution_time=120,upload_max_filesize=64M rev=%d reason="PHP settings changed on the website's page" actor=local-operator`, site.AccountID, site.Revision)
	if !slices.Equal(broker.sets, []string{wantSet}) {
		t.Fatalf("broker sets %q", broker.sets)
	}
	// The site entry moved on with it.
	if detail := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, "")); detail.Revision != site.Revision+1 {
		t.Fatalf("entry revision %d", detail.Revision)
	}

	// An empty list clears the panel's set: the move's settings are back.
	got = decodePHPSettings(t, websiteRequest(f.handler, "POST", path, map[string]any{"settings": []any{}, "expected_revision": site.Revision + 1}, cookie, csrf))
	if got.Revision != site.Revision+2 || len(got.Settings) != 3 || got.Settings[2] != (WebsitePHPSetting{Name: "memory_limit", Value: "512M", Source: "move", Locked: true}) {
		t.Fatalf("cleared %+v", got)
	}

	// When the read after the change does not answer, the answer is the set
	// just sent, as the account service records it.
	broker.mu.Lock()
	broker.readFrom = len(broker.sets) + 1
	broker.mu.Unlock()
	got = decodePHPSettings(t, websiteRequest(f.handler, "POST", path, map[string]any{"settings": []map[string]string{{"name": "max_input_vars", "value": "3000"}, {"name": "post_max_size", "value": "96m"}}, "expected_revision": site.Revision + 2}, cookie, csrf))
	if got.Revision != site.Revision+3 || len(got.Settings) != 5 || got.Settings[3] != (WebsitePHPSetting{Name: "memory_limit", Value: "512M", Source: "move", Locked: true}) || got.Settings[4] != (WebsitePHPSetting{Name: "post_max_size", Value: "96M", Source: "panel"}) {
		t.Fatalf("answer without the read %+v", got)
	}
}

// TestWebsitePHPSettingsSayWhatIsWrong: a set with wrong values is refused
// before the account service sees it, with one line for each wrong entry:
// where it is, what was sent and what it must be.
func TestWebsitePHPSettingsSayWhatIsWrong(t *testing.T) {
	f, broker, site, _ := phpSettingsFixture(t, nil)
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "POST", sitePath(site, "php-settings"), map[string]any{"settings": []map[string]string{
		{"name": "memory_limit", "value": "1G"}, {"name": "max_input_vars", "value": "3000"}, {"name": "open_basedir", "value": "/"},
	}, "expected_revision": site.Revision}, cookie, csrf)
	if w.Code != 422 {
		t.Fatalf("two wrong entries: %d %s", w.Code, w.Body.String())
	}
	p := problemOf(t, w)
	if p.Detail != "The PHP settings were not saved: 2 of them are not values this website can use. Correct them, then save again." || len(p.Errors) != 2 {
		t.Fatalf("problem %+v", p)
	}
	if e := p.Errors[0]; e.Location != "body.settings[0].value" || e.Value != "1G" || e.Message != "memory_limit must be from 32M to 512M (this website's memory)." {
		t.Fatalf("first %+v", e)
	}
	if e := p.Errors[1]; e.Location != "body.settings[2].name" || e.Value != "open_basedir" || !strings.HasPrefix(e.Message, "This is not a PHP setting the website's page can change.") {
		t.Fatalf("second %+v", e)
	}
	w = websiteRequest(f.handler, "POST", sitePath(site, "php-settings"), map[string]any{"settings": []map[string]string{
		{"name": "upload_max_filesize", "value": "64M"}, {"name": "post_max_size", "value": "32M"},
	}, "expected_revision": site.Revision}, cookie, csrf)
	if p := problemOf(t, w); w.Code != 422 || len(p.Errors) != 1 || p.Errors[0].Location != "body.settings[1].value" || !strings.HasPrefix(p.Detail, "The PHP settings were not saved: one of them") {
		t.Fatalf("post below upload: %d %+v", w.Code, p)
	}
	if len(broker.sets) != 0 {
		t.Fatalf("a wrong set reached the account service: %q", broker.sets)
	}
}

func TestWebsitePHPSettingsRefusals(t *testing.T) {
	f, broker, site, _ := phpSettingsFixture(t, nil)
	cookie, csrf := websiteSignIn(t, f)
	path := sitePath(site, "php-settings")
	good := []map[string]string{{"name": "max_input_vars", "value": "3000"}}
	post := func(body any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", path, body, cookie, csrf)
	}
	detail := func(w *httptest.ResponseRecorder) string { return problemOf(t, w).Detail }

	// The body's shape, before anything else.
	for name, body := range map[string]any{
		"an unknown field":     map[string]any{"settings": good, "expected_revision": site.Revision, "reason": "x"},
		"settings left out":    map[string]any{"expected_revision": site.Revision},
		"revision left out":    map[string]any{"settings": good},
		"settings as object":   map[string]any{"settings": good[0], "expected_revision": site.Revision},
		"a value as a number":  map[string]any{"settings": []map[string]any{{"name": "max_input_vars", "value": 3000}}, "expected_revision": site.Revision},
		"an entry key in case": map[string]any{"settings": []map[string]string{{"Name": "max_input_vars", "value": "3000"}}, "expected_revision": site.Revision},
		"an entry's own key":   map[string]any{"settings": []map[string]any{{"name": "max_input_vars", "value": "3000", "locked": "no"}}, "expected_revision": site.Revision},
		"a revision as text":   map[string]any{"settings": good, "expected_revision": fmt.Sprint(site.Revision)},
		"seven entries":        map[string]any{"settings": slices.Repeat(good, 7), "expected_revision": site.Revision},
		"a key twice":          fmt.Sprintf(`{"settings":[],"settings":[],"expected_revision":%d}`, site.Revision),
	} {
		if w := post(body); w.Code != 422 || problem(w) != "invalid_request" {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if w := websiteRequest(f.handler, "POST", path, "settings=", cookie, csrf); w.Code != 400 {
		t.Errorf("not JSON: %d", w.Code)
	}
	if w := post(map[string]any{"settings": good, "expected_revision": 0}); w.Code != 422 || detail(w) != websiteNoRevision {
		t.Errorf("no revision: %d %s", w.Code, w.Body.String())
	}
	if w := post(map[string]any{"settings": good, "expected_revision": site.Revision + 1}); w.Code != 409 || detail(w) != websiteStale {
		t.Errorf("stale: %d %s", w.Code, w.Body.String())
	}
	// The web server's config test refused the set: nothing changed, and
	// the admin's step is handed to whoever runs this server.
	broker.setErr = fmt.Errorf("%w: config test", hostaccounts.ErrWebRejected)
	if w := post(map[string]any{"settings": good, "expected_revision": site.Revision}); w.Code != 422 || detail(w) != phpSettingsRejected || !strings.Contains(w.Body.String(), "account service: ") {
		t.Errorf("rejected: %d %s", w.Code, w.Body.String())
	}
	broker.setErr = fmt.Errorf("%w: busy", hostaccounts.ErrConflict)
	if w := post(map[string]any{"settings": good, "expected_revision": site.Revision}); w.Code != 409 || detail(w) != websiteBusy {
		t.Errorf("busy: %d %s", w.Code, w.Body.String())
	}
	broker.setErr = nil
	// The account service does not answer the read.
	broker.readErr = errors.New("no answer")
	if w := post(map[string]any{"settings": good, "expected_revision": site.Revision}); w.Code != 503 || detail(w) != phpSettingsUnchecked {
		t.Errorf("unread before a change: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "GET", path, nil, cookie, ""); w.Code != 503 || detail(w) != phpSettingsUnreadable {
		t.Errorf("unread: %d %s", w.Code, w.Body.String())
	}
	broker.readErr = hostaccounts.ErrRecovery
	if w := websiteRequest(f.handler, "GET", path, nil, cookie, ""); w.Code != 503 || detail(w) != phpSettingsRecovery {
		t.Errorf("recovery on read: %d %s", w.Code, w.Body.String())
	}
	broker.readErr = nil
	// A suspended website, and one with an unfinished change.
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "suspended" })
	if w := post(map[string]any{"settings": good, "expected_revision": site.Revision}); w.Code != 409 || detail(w) != phpSettingsNotActive {
		t.Errorf("suspended: %d %s", w.Code, w.Body.String())
	}
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "recovery_required" })
	if w := post(map[string]any{"settings": good, "expected_revision": site.Revision}); w.Code != 503 || detail(w) != websiteRecovery {
		t.Errorf("recovery required: %d %s", w.Code, w.Body.String())
	}
	if len(broker.sets) != 2 {
		t.Fatalf("only the two answered changes reach the account service: %q", broker.sets)
	}
	// A missing website.
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+strings.Repeat("d", 32)+"/php-settings", nil, cookie, ""); w.Code != 404 {
		t.Errorf("missing: %d", w.Code)
	}
}

// TestWebsitePHPSettingsNotSetUp: an account service without the operation
// answers 503 for both routes, saying so.
func TestWebsitePHPSettingsNotSetUp(t *testing.T) {
	f, _, _, site, _ := domainsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	for _, w := range []*httptest.ResponseRecorder{
		websiteRequest(f.handler, "GET", sitePath(site, "php-settings"), nil, cookie, ""),
		websiteRequest(f.handler, "POST", sitePath(site, "php-settings"), map[string]any{"settings": []any{}, "expected_revision": site.Revision}, cookie, csrf),
	} {
		if p := problemOf(t, w); w.Code != 503 || p.Detail != phpSettingsNotSetUp || len(p.Errors) != 1 || !strings.Contains(p.Errors[0].Message, "sifruno-broker") {
			t.Errorf("not set up: %d %s", w.Code, w.Body.String())
		}
	}
}

// TestWebsitePHPSettingsForACustomer: a customer reads its own website's
// settings; without limits an admin saved (php_limits_test.go), changing
// them is refused (403); another customer's website answers as a missing one
// does.
func TestWebsitePHPSettingsForACustomer(t *testing.T) {
	f, broker, site, other := phpSettingsFixture(t, nil)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	if got := decodePHPSettings(t, websiteRequest(f.handler, "GET", sitePath(site, "php-settings"), nil, cookie, "")); got.AccountID != site.AccountID || len(got.Settings) != 3 {
		t.Fatalf("own read %+v", got)
	}
	w := websiteRequest(f.handler, "POST", sitePath(site, "php-settings"), map[string]any{"settings": []map[string]string{{"name": "max_input_vars", "value": "3000"}}, "expected_revision": site.Revision}, cookie, csrf)
	if w.Code != 403 || problemOf(t, w).Detail != phpSettingsHostOnly || len(broker.sets) != 0 {
		t.Fatalf("a customer's change: %d %s", w.Code, w.Body.String())
	}
	theirs := websiteRequest(f.handler, "GET", sitePath(other, "php-settings"), nil, cookie, "")
	nobody := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+strings.Repeat("d", 32)+"/php-settings", nil, cookie, "")
	if theirs.Code != 404 || problem(theirs) != "website_not_found" || theirs.Body.String() != nobody.Body.String() {
		t.Fatalf("another customer's website: %d %s / %d %s", theirs.Code, theirs.Body.String(), nobody.Code, nobody.Body.String())
	}
}

// TestWebsitePHPSettingsInTheAPIDescription: both routes are described,
// with their operation ids, and the change's body names its three fields.
func TestWebsitePHPSettingsInTheAPIDescription(t *testing.T) {
	f, _, _, _ := phpSettingsFixture(t, nil)
	cookie, _ := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", "/openapi.json", nil, cookie, "")
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Properties map[string]any `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &spec) != nil {
		t.Fatalf("openapi: %d", w.Code)
	}
	route := spec.Paths["/api/v1/websites/sites/{account_id}/php-settings"]
	if route["get"].OperationID != "get-website-php-settings" || route["post"].OperationID != "set-website-php-settings" {
		t.Fatalf("operations %+v", route)
	}
	body := spec.Components.Schemas["WebsitePHPSettingsBody"].Properties
	answer := spec.Components.Schemas["WebsitePHPSettings"].Properties
	delete(body, "$schema")
	if len(body) != 3 || body["settings"] == nil || body["expected_revision"] == nil || body["limits_revision"] == nil || answer["limits_revision"] == nil || answer["memory_limit_max"] == nil || answer["editable"] == nil {
		t.Fatalf("schemas body %v answer %v", body, answer)
	}
}

// TestWebsitePHPSettingsChangeIsRecorded: each change is on the Activity
// page with the website's domain.
func TestWebsitePHPSettingsChangeIsRecorded(t *testing.T) {
	store := openActivity(t, filepath.Join(realTempDir(t), "activity"))
	f, _, site, _ := phpSettingsFixture(t, store)
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "POST", sitePath(site, "php-settings"), map[string]any{"settings": []map[string]string{{"name": "max_input_vars", "value": "3000"}}, "expected_revision": site.Revision}, cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("change: %d %s", w.Code, w.Body.String())
	}
	store.Sync()
	page, err := store.List(activitylog.Query{})
	if err != nil || len(page.Items) == 0 {
		t.Fatalf("activity %v %+v", err, page)
	}
	wantEntry(t, page.Items[0], "local-operator", false, "set-website-php-settings", map[string]string{"account_id": site.AccountID, "domain": "example.com"}, 200)
	// A refused change is recorded as refused.
	websiteRequest(f.handler, "POST", sitePath(site, "php-settings"), map[string]any{"settings": []map[string]string{{"name": "max_input_vars", "value": "1"}}, "expected_revision": site.Revision + 1}, cookie, csrf)
	store.Sync()
	page, _ = store.List(activitylog.Query{})
	wantEntry(t, page.Items[0], "local-operator", false, "set-website-php-settings", map[string]string{"account_id": site.AccountID, "domain": "example.com"}, 422)
}

// TestPHPSettingsSentencesUsePlainWords holds the GET's sentences, which a
// customer reads too, to TestCustomerProblemSentencesUsePlainWords's rules:
// no internal part named, the glossary's words, and a step only an admin
// can take handed to whoever runs this server, never in the first sentence.
func TestPHPSettingsSentencesUsePlainWords(t *testing.T) {
	sentences := map[string]string{
		"phpSettingsNotSetUp": phpSettingsNotSetUp, "phpSettingsNotActive": phpSettingsNotActive, "phpSettingsUnreadable": phpSettingsUnreadable,
		"phpSettingsUnchecked": phpSettingsUnchecked, "phpSettingsRecovery": phpSettingsRecovery, "phpSettingsRejected": phpSettingsRejected,
		"phpSettingsWrong 1": phpSettingsWrong(1), "phpSettingsWrong 2": phpSettingsWrong(2),
		"phpSettingsHostOnly": phpSettingsHostOnly, "phpSettingsCustomerNo": phpSettingsCustomerNo,
		"phpSettingsBodyShape": phpSettingsBodyShape, "phpSettingsBodyNeeds": phpSettingsBodyNeeds, "phpSettingsBodyUnknown": phpSettingsBodyUnknown,
		"phpSettingsOtherLimits": phpSettingsOtherLimits,
	}
	for _, p := range hostaccounts.CheckPHPSettingsInput([]hostaccounts.PHPSettingInput{{Name: "x", Value: "1"}, {Name: "memory_limit", Value: "0"}, {Name: "upload_max_filesize", Value: "64M"}, {Name: "post_max_size", Value: "1M"}, {Name: "max_input_time", Value: "0"}, {Name: "max_input_vars", Value: "0"}, {Name: "max_input_vars", Value: "1"}}, 512) {
		sentences[fmt.Sprintf("problem %d", p.Index)] = p.Message
	}
	view := WebsitePHPSettings{Limits: []WebsitePHPLimit{{Name: "upload_max_filesize", Value: "64M"}, {Name: "max_execution_time", Value: "120"}}, Settings: []WebsitePHPSetting{{Name: "post_max_size", Value: "32M", Source: "panel"}, {Name: "max_execution_time", Value: "60", Source: "panel"}}}
	_, problems := customerPHPSet([]hostaccounts.PHPSettingInput{{Name: "upload_max_filesize", Value: "65M"}, {Name: "max_input_vars", Value: "3000"}}, view, map[string]string{"max_execution_time": "600"})
	set, _ := customerPHPSet([]hostaccounts.PHPSettingInput{{Name: "upload_max_filesize", Value: "64M"}}, view, nil)
	for i, p := range append(problems, keptPHPProblems(set, 1, 512)...) {
		sentences[fmt.Sprintf("customer problem %d", i)] = p.Message
	}
	internal := regexp.MustCompile(`(?i)account service|\bbroker\b|hostbroker|journalctl|install\.sh|\binstaller\b|(^|\s)--[a-z]|\brestic\b|\bmariadb\b|\bregistry\b`)
	adminStep := regexp.MustCompile(`(?i)check its log|update and restart|restart the|resume the website|resume it|delete the website|raise the website's quota|check the sifruno services|state (directory|folder) can be written|check that [a-z ]+ is running|settings tab|under backups|set it up|run the installer|free up disk space|check the storage server`)
	words := regexp.MustCompile(`(?i)\bsites?('s)?\b|scheduled jobs?|sftp keys?|\bexports?\b|\brepositor(y|ies)\b|\bsnapshots?\b|\bdrills?\b`)
	host := regexp.MustCompile(`(?i)whoever runs this server`)
	sentenceEnd := regexp.MustCompile(`[.!?]\s+`)
	if len(sentences) != 24 {
		t.Fatalf("%d sentences", len(sentences))
	}
	for name, text := range sentences {
		if m := internal.FindString(text); m != "" {
			t.Errorf("%s names %q: %q", name, m, text)
		}
		if m := words.FindString(text); m != "" {
			t.Errorf("%s says %q: %q", name, m, text)
		}
		parts := sentenceEnd.Split(text, -1)
		if host.MatchString(parts[0]) {
			t.Errorf("%s hands over to the host in its first sentence: %q", name, text)
		}
		for _, s := range parts {
			if m := adminStep.FindString(s); m != "" && !host.MatchString(s) {
				t.Errorf("%s tells every reader %q: %q", name, m, text)
			}
		}
	}
}
