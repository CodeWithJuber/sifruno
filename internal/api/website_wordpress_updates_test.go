package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitebackups"
)

// wpUpdatesBroker adds the WordPress update check to the sites fake: err is
// its answer when set, and calls records each check it was asked for.
type wpUpdatesBroker struct {
	*sitesBroker
	mu    sync.Mutex
	err   error
	calls []string
}

func (b *wpUpdatesBroker) WordPressUpdates(_ context.Context, id string, in hostaccounts.WordPressUpdatesInput, actor string) (hostaccounts.WordPressUpdates, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, fmt.Sprintf("%s rev=%d actor=%s", id, in.ExpectedRevision, actor))
	if b.err != nil {
		return hostaccounts.WordPressUpdates{}, b.err
	}
	return hostaccounts.WordPressUpdates{Version: "6.7.2",
		Core:    []hostaccounts.WordPressUpdate{{Name: "wordpress", Version: "6.7.2", UpdateVersion: "6.8.1"}},
		Plugins: []hostaccounts.WordPressUpdate{{Name: "akismet", Version: "5.3", UpdateVersion: "5.4"}},
		Themes:  []hostaccounts.WordPressUpdate{}}, nil
}

func wpUpdatesFixture(t *testing.T) (siteFixture, *wpUpdatesBroker, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	b := &wpUpdatesBroker{sitesBroker: broker}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, b, site
}

func TestWebsiteWordPressUpdatesAsksTheBroker(t *testing.T) {
	f, b, site := wpUpdatesFixture(t)
	cookie, _ := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", sitePath(site, "wordpress-updates"), nil, cookie, "")
	var got WebsiteWordPressUpdates
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("check: %d %s", w.Code, w.Body.String())
	}
	if got.AccountID != site.AccountID || got.Version != "6.7.2" || len(got.Core) != 1 || len(got.Plugins) != 1 || got.Themes == nil || got.CheckedAt.IsZero() {
		t.Fatalf("answer %+v", got)
	}
	// The check runs at the website's current revision, for whoever asked.
	if want := fmt.Sprintf("%s rev=%d actor=local-operator", site.AccountID, site.Revision); len(b.calls) != 1 || b.calls[0] != want {
		t.Fatalf("broker calls %q, want %q", b.calls, want)
	}
}

func TestWebsiteWordPressUpdatesSayWhatWentWrong(t *testing.T) {
	f, b, site := wpUpdatesFixture(t)
	cookie, _ := websiteSignIn(t, f)
	path := sitePath(site, "wordpress-updates")
	for name, tc := range map[string]struct {
		err    error
		status int
		words  string
	}{
		"no WordPress":    {hostaccounts.ErrNotWordPress, 409, wordPressUpdatesNotWP},
		"busy":            {hostaccounts.ErrConflict, 409, wordPressUpdatesBusy},
		"WP-CLI failed":   {&hostaccounts.WordPressCheckError{Detail: "Error: could not reach wordpress.org"}, 422, wordPressUpdatesFailed},
		"broker gone":     {hostaccounts.ErrUnavailable, 503, wordPressUpdatesNoAnswer},
		"account removed": {hostaccounts.ErrNotFound, 404, websiteNotFound},
	} {
		b.mu.Lock()
		b.err = tc.err
		b.mu.Unlock()
		w := websiteRequest(f.handler, "GET", path, nil, cookie, "")
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.words) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	// What WP-CLI said is under the technical details, not the sentence.
	b.mu.Lock()
	b.err = &hostaccounts.WordPressCheckError{Detail: "Error: could not reach wordpress.org"}
	b.mu.Unlock()
	if w := websiteRequest(f.handler, "GET", path, nil, cookie, ""); !strings.Contains(w.Body.String(), "WP-CLI: Error: could not reach wordpress.org") {
		t.Fatalf("technical details missing: %s", w.Body.String())
	}
}

func TestWebsiteWordPressUpdatesNeedALiveWebsite(t *testing.T) {
	f, b, site := wpUpdatesFixture(t)
	cookie, _ := websiteSignIn(t, f)
	b.sitesBroker.mu.Lock()
	b.sitesBroker.accounts[0].State = "suspended"
	b.sitesBroker.mu.Unlock()
	if w := websiteRequest(f.handler, "GET", sitePath(site, "wordpress-updates"), nil, cookie, ""); w.Code != 409 || !strings.Contains(w.Body.String(), wordPressUpdatesNotLive) {
		t.Fatalf("suspended: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+strings.Repeat("0", 32)+"/wordpress-updates", nil, cookie, ""); w.Code != 404 {
		t.Fatalf("unknown website: %d", w.Code)
	}
	if len(b.calls) != 0 {
		t.Fatalf("a refused check reached the broker: %q", b.calls)
	}
}

func TestWebsiteWordPressUpdatesWithoutTheOperation(t *testing.T) {
	f, runner, broker, _, site := actionsFixture(t)
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, _ := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "GET", sitePath(site, "wordpress-updates"), nil, cookie, ""); w.Code != 503 || !strings.Contains(w.Body.String(), wordPressUpdatesNotSetUp) {
		t.Fatalf("an older broker: %d %s", w.Code, w.Body.String())
	}
}

// wpUpdateBroker adds the WordPress update to the backups fake.
type wpUpdateBroker struct {
	*backupBroker
	umu     sync.Mutex
	updates []hostaccounts.UpdateWordPressInput
}

func (b *wpUpdateBroker) UpdateWordPress(_ context.Context, _ string, in hostaccounts.UpdateWordPressInput, _ string) (hostaccounts.UpdateWordPressResult, error) {
	b.umu.Lock()
	defer b.umu.Unlock()
	b.updates = append(b.updates, in)
	return hostaccounts.UpdateWordPressResult{Version: "6.8.1"}, nil
}

func TestWebsiteWordPressUpdateBacksUpFirst(t *testing.T) {
	f, runner, broker, databases, site := actionsFixture(t)
	b := &backupBroker{sitesBroker: broker, configured: true}
	wp := &wpUpdateBroker{backupBroker: b}
	m, err := sitebackups.Open(filepath.Join(realTempDir(t), "site-backups.json"), wp, siteRegistry{databases})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Wait)
	// No web server here: the home page answers, before and after.
	m.SetHomeCheck(func(context.Context, string) (int, error) { return 200, nil }, time.Millisecond)
	f.handler = New(Options{Operator: f.manager, Accounts: wp, Wizard: runner, Backups: m, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, csrf := websiteSignIn(t, f)
	path := sitePath(site, "wordpress-updates")
	post := func(body map[string]any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", path, body, cookie, csrf)
	}
	if site.Kind != "wordpress" {
		t.Fatalf("the fixture is not a WordPress website: %s", site.Kind)
	}
	for name, tc := range map[string]struct {
		body map[string]any
		code int
	}{
		"nothing named":  {map[string]any{"expected_revision": site.Revision}, 422},
		"an option":      {map[string]any{"expected_revision": site.Revision, "plugins": []string{"--all"}}, 422},
		"a name twice":   {map[string]any{"expected_revision": site.Revision, "themes": []string{"a", "a"}}, 422},
		"no revision":    {map[string]any{"core": true}, 422},
		"stale revision": {map[string]any{"expected_revision": site.Revision + 1, "core": true}, 409},
		"too many":       {map[string]any{"expected_revision": site.Revision, "plugins": manyNames(101)}, 422},
	} {
		if w := post(tc.body); w.Code != tc.code {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if len(wp.updates) != 0 || len(b.backups) != 0 {
		t.Fatal("a refused update started something")
	}
	w := post(map[string]any{"expected_revision": site.Revision, "core": true, "plugins": []string{"akismet"}})
	var started struct{ Running sitebackups.BackupJob }
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &started) != nil || started.Running.Kind != "update" {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	m.Wait()
	if len(b.backups) != 1 || len(wp.updates) != 1 || wp.updates[0].ExpectedRevision != site.Revision || !wp.updates[0].Core {
		t.Fatalf("backups %v, updates %+v", b.backups, wp.updates)
	}
	got := websiteRequest(f.handler, "GET", sitePath(site, "backups"), nil, cookie, "")
	var view SiteBackups
	if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &view) != nil || view.LastUpdate == nil || view.LastUpdate.Status != "succeeded" || view.LastUpdate.Snapshot == "" || view.LastUpdate.Version != "6.8.1" || !strings.Contains(view.LastUpdate.Message, "answers as it did before") {
		t.Fatalf("the result on the backups view: %d %s", got.Code, got.Body.String())
	}
}

func TestWebsiteWordPressUpdateNeedsStorageAndABroker(t *testing.T) {
	f, b, _, site := backupsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	body := map[string]any{"expected_revision": site.Revision, "core": true}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "wordpress-updates"), body, cookie, csrf); w.Code != 409 {
		t.Fatalf("no backup storage: %d %s", w.Code, w.Body.String())
	}
	b.configured = true
	// The backups fake has no WordPress update: an older broker.
	if w := websiteRequest(f.handler, "POST", sitePath(site, "wordpress-updates"), body, cookie, csrf); w.Code != 503 || len(b.backups) != 0 {
		t.Fatalf("an older broker: %d %s", w.Code, w.Body.String())
	}
}

func manyNames(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("plugin-%d", i)
	}
	return out
}

// The update's body is checked before the handler reads it: exact keys,
// each once, of the right type, within 16 KiB; nothing reaches the broker.
func TestWebsiteWordPressUpdateBodyIsStrict(t *testing.T) {
	f, b, _, site := backupsFixture(t)
	b.configured = true
	cookie, csrf := websiteSignIn(t, f)
	path := sitePath(site, "wordpress-updates")
	rev := fmt.Sprint(site.Revision)
	for name, body := range map[string]string{
		"a key twice":           `{"expected_revision":` + rev + `,"core":true,"core":true}`,
		"another case":          `{"expected_revision":` + rev + `,"Core":true}`,
		"null":                  `{"expected_revision":` + rev + `,"plugins":null}`,
		"an unknown key":        `{"expected_revision":` + rev + `,"core":true,"all":true}`,
		"core as text":          `{"expected_revision":` + rev + `,"core":"yes"}`,
		"names not text":        `{"expected_revision":` + rev + `,"plugins":[1]}`,
		"a fractional revision": `{"expected_revision":1.5,"core":true}`,
		"a revision too long":   `{"expected_revision":123456789012345678901,"core":true}`,
		"no revision":           `{"core":true}`,
		"not an object":         `[]`,
		"too large":             `{"expected_revision":` + rev + `,"plugins":["` + strings.Repeat("a", 17<<10) + `"]}`,
	} {
		if w := websiteRequest(f.handler, "POST", path, body, cookie, csrf); w.Code < 400 || w.Code >= 500 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if len(b.backups) != 0 {
		t.Fatal("a refused body started a backup")
	}
}
