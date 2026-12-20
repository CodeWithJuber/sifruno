package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"sifruno/internal/hostaccounts"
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
