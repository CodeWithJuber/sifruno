package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

// WordPressUpdates of the fake: failure "wp-not-installed" is a site without
// WordPress, "wp-check-fail" a failed WP-CLI step.
func (f *fakeNative) WordPressUpdates(_ context.Context, r record) (WordPressUpdates, error) {
	f.wpChecks++
	switch f.failure {
	case "wp-not-installed":
		return WordPressUpdates{}, ErrNotWordPress
	case "wp-check-fail":
		return WordPressUpdates{}, &WordPressCheckError{Detail: "Error: could not reach wordpress.org"}
	}
	return WordPressUpdates{Version: "6.8.1", Core: []WordPressUpdate{}, Plugins: []WordPressUpdate{{Name: "akismet", Version: "5.3", UpdateVersion: "5.4"}}, Themes: []WordPressUpdate{}}, nil
}

// checkRun answers the check's steps from canned output, by step name.
func checkRun(outputs map[string]string, codes map[string]int) func(wordPressCheckStep) ([]byte, int, []byte, error) {
	return func(st wordPressCheckStep) ([]byte, int, []byte, error) {
		return []byte(outputs[st.name]), codes[st.name], []byte("PHP Warning: in wp-config.php\nError: " + st.name + " failed"), nil
	}
}

var upToDate = map[string]string{"installed": "", "version": "6.8.1\n", "core": "[]", "plugins": "[]", "themes": "[]"}

func TestWordPressCheckReadsWPCLIOutput(t *testing.T) {
	got, err := readWordPressUpdates(checkRun(upToDate, nil))
	if err != nil || got.Version != "6.8.1" || got.Core == nil || got.Plugins == nil || got.Themes == nil || len(got.Core)+len(got.Plugins)+len(got.Themes) != 0 {
		t.Fatalf("an up-to-date site: %+v %v", got, err)
	}
	due := map[string]string{
		"installed": "", "version": "6.7.2",
		"core":    `[{"version":"6.8.1"},{"version":"6.7.3"}]`,
		"plugins": `[{"name":"akismet","version":"5.3","update_version":"5.4"},{"name":"woocommerce","version":"9.1.0","update_version":"9.4.2"}]`,
		"themes":  `[{"name":"twentytwentyfour","version":"1.2","update_version":"1.3"}]`,
	}
	got, err = readWordPressUpdates(checkRun(due, nil))
	if err != nil || len(got.Core) != 2 || got.Core[0] != (WordPressUpdate{"wordpress", "6.7.2", "6.8.1"}) || len(got.Plugins) != 2 || got.Plugins[1].Name != "woocommerce" || len(got.Themes) != 1 {
		t.Fatalf("a site with updates: %+v %v", got, err)
	}
	if !validWordPressUpdates(got) {
		t.Fatal("what the check builds must pass the client's check")
	}
	// The installed version offered again (a language pack) is no update,
	// and empty output after success means none is due.
	again := map[string]string{"installed": "", "version": "6.8.1", "core": `[{"version":"6.8.1"}]`, "plugins": "[]", "themes": "[]"}
	if got, err = readWordPressUpdates(checkRun(again, nil)); err != nil || len(got.Core) != 0 || !validWordPressUpdates(got) {
		t.Fatalf("the installed version offered again: %+v %v", got, err)
	}
	again["core"] = ""
	if got, err = readWordPressUpdates(checkRun(again, nil)); err != nil || got.Core == nil || len(got.Core) != 0 {
		t.Fatalf("empty core output: %+v %v", got, err)
	}
}

// The output comes from a program the tenant's files can change: an entry
// this check does not trust is dropped, and a list it cannot read fails.
func TestWordPressCheckTrustsNoOddEntry(t *testing.T) {
	odd := map[string]string{
		"installed": "", "version": "6.8.1", "core": `[{"version":"<b>7</b>"}]`, "themes": "[]",
		"plugins": `[{"name":"../../etc","version":"1","update_version":"2"},{"name":"ok","version":"1","update_version":"1"},{"name":"Bad Name","version":"1","update_version":"2"},{"name":"x","version":"1; rm","update_version":"2"},{"name":"fine","version":"1.0","update_version":"1.1"}]`,
	}
	got, err := readWordPressUpdates(checkRun(odd, nil))
	if err != nil || len(got.Core) != 0 || len(got.Plugins) != 1 || got.Plugins[0].Name != "fine" {
		t.Fatalf("odd entries: %+v %v", got, err)
	}
	for name, out := range map[string]string{
		"notice before the list": "PHP Notice: x\n[]",
		"an object":              `{"name":"akismet"}`,
		"a number for a version": `[{"name":"a","version":1,"update_version":"2"}]`,
		"text after the list":    `[] trailing`,
		"empty output":           "",
		"too many entries":       "[" + strings.Repeat(`{},`, maxWordPressListItems) + "{}]",
	} {
		bad := map[string]string{}
		for k, v := range upToDate {
			bad[k] = v
		}
		bad["plugins"] = out
		var failed *WordPressCheckError
		if _, err := readWordPressUpdates(checkRun(bad, nil)); !errors.As(err, &failed) {
			t.Errorf("%s: %v, want a check error", name, err)
		}
	}
	bad := map[string]string{"installed": "", "version": "not a version", "core": "[]", "plugins": "[]", "themes": "[]"}
	if _, err := readWordPressUpdates(checkRun(bad, nil)); err == nil {
		t.Fatal("a version that is not one must fail the check")
	}
}

func TestWordPressCheckFailures(t *testing.T) {
	if _, err := readWordPressUpdates(checkRun(upToDate, map[string]int{"installed": 1})); !errors.Is(err, ErrNotWordPress) {
		t.Fatalf("a site without WordPress: %v", err)
	}
	_, err := readWordPressUpdates(checkRun(upToDate, map[string]int{"themes": 1}))
	var failed *WordPressCheckError
	if !errors.As(err, &failed) || !strings.Contains(failed.Detail, "themes failed") || strings.Contains(failed.Detail, "\n") {
		t.Fatalf("a failed step: %v", err)
	}
	stopped := errors.New("stopped")
	calls := 0
	_, err = readWordPressUpdates(func(wordPressCheckStep) ([]byte, int, []byte, error) { calls++; return nil, -1, nil, stopped })
	if !errors.Is(err, stopped) || calls != 1 {
		t.Fatalf("a run that could not start: %v after %d", err, calls)
	}
}

// Every step skips the tenant's plugins and themes, and only the lists ask
// for JSON.
func TestWordPressCheckStepsLoadNoTenantCode(t *testing.T) {
	for _, st := range wordPressCheckSteps() {
		joined := strings.Join(st.args, " ")
		if !strings.Contains(joined, "--skip-plugins") || !strings.Contains(joined, "--skip-themes") {
			t.Errorf("%s loads the tenant's plugins or themes: %s", st.name, joined)
		}
		if json := strings.Contains(joined, "--format=json"); json != (st.name == "core" || st.name == "plugins" || st.name == "themes") {
			t.Errorf("%s: %s", st.name, joined)
		}
	}
}

func TestWordPressCheckNeedsALiveSite(t *testing.T) {
	s, f := webStore(t)
	ctx := context.Background()
	a := createFixture(t, s)
	if _, err := s.wordPressUpdates(ctx, a.ID, WordPressUpdatesInput{ExpectedRevision: a.Revision}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("check before the site is live: %v", err)
	}
	a = liveSite(t, s, a)
	for name, tc := range map[string]struct {
		id       string
		revision uint64
		actor    string
		want     error
	}{
		"stale revision":  {a.ID, a.Revision + 1, "test operator", ErrConflict},
		"no revision":     {a.ID, 0, "test operator", ErrInvalid},
		"bad account id":  {"../" + a.ID, a.Revision, "test operator", ErrInvalid},
		"unknown account": {strings.Repeat("e", 32), a.Revision, "test operator", ErrNotFound},
		"no actor":        {a.ID, a.Revision, "", ErrInvalid},
	} {
		if _, err := s.wordPressUpdates(ctx, tc.id, WordPressUpdatesInput{ExpectedRevision: tc.revision}, tc.actor); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if f.wpChecks != 0 {
		t.Fatal("a refused check reached the native system")
	}
	before := recordFor(t, s, a.ID)
	got, err := s.wordPressUpdates(ctx, a.ID, WordPressUpdatesInput{ExpectedRevision: a.Revision}, "test operator")
	if err != nil || len(got.Plugins) != 1 {
		t.Fatalf("check: %+v %v", got, err)
	}
	if after := recordFor(t, s, a.ID); after != before || len(s.installing) != 0 || f.wpChecks != 1 {
		t.Fatal("a check changed the account record or left it busy")
	}
	// A check never runs beside an install or another check.
	s.installing = map[string]bool{a.ID: true}
	if _, err := s.wordPressUpdates(ctx, a.ID, WordPressUpdatesInput{ExpectedRevision: a.Revision}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("check while busy: %v", err)
	}
}

func TestWordPressCheckHTTPContract(t *testing.T) {
	s, f := webStore(t)
	a := liveSite(t, s, createFixture(t, s))
	h := handler(s)
	post := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+a.ID+"/wordpress-updates", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	body, _ := json.Marshal(map[string]any{"actor": "test operator", "input": WordPressUpdatesInput{ExpectedRevision: a.Revision}})
	// The commands are fixed: a caller cannot add one.
	if rec := post(strings.Replace(string(body), `"expected_revision"`, `"args":["plugin","update","--all"],"expected_revision"`, 1)); rec.Code != 400 {
		t.Fatalf("a caller-chosen command must be refused: %d", rec.Code)
	}
	rec := post(string(body))
	var result WordPressUpdates
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &result) != nil || !validWordPressUpdates(result) {
		t.Fatalf("check over HTTP: %d %s", rec.Code, rec.Body)
	}
	f.failure = "wp-check-fail"
	rec = post(string(body))
	var failure struct{ Error, Detail string }
	if rec.Code != 422 || json.Unmarshal(rec.Body.Bytes(), &failure) != nil || failure.Error != "wordpress_check_failed" || failure.Detail == "" {
		t.Fatalf("failed check over HTTP: %d %s", rec.Code, rec.Body)
	}
	f.failure = "wp-not-installed"
	if rec = post(string(body)); rec.Code != 409 || !strings.Contains(rec.Body.String(), "not_wordpress") {
		t.Fatalf("a site without WordPress over HTTP: %d %s", rec.Code, rec.Body)
	}
}

func TestWordPressCheckClientChecks(t *testing.T) {
	c, ok := NewClient("").(WordPressUpdatesService)
	if !ok {
		t.Fatal("the client has no WordPress update check")
	}
	id := strings.Repeat("a", 32)
	for name, tc := range map[string]struct {
		id       string
		revision uint64
		actor    string
		want     error
	}{
		"bad id":      {"../x", 1, "operator", ErrInvalid},
		"no revision": {id, 0, "operator", ErrInvalid},
		"no actor":    {id, 1, "", ErrInvalid},
		"valid":       {id, 1, "operator", ErrUnavailable},
	} {
		if _, err := c.WordPressUpdates(context.Background(), tc.id, WordPressUpdatesInput{ExpectedRevision: tc.revision}, tc.actor); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	for name, u := range map[string]WordPressUpdates{
		"no version":   {Core: []WordPressUpdate{}, Plugins: []WordPressUpdate{}, Themes: []WordPressUpdate{}},
		"a nil list":   {Version: "6.8", Core: []WordPressUpdate{}, Plugins: []WordPressUpdate{}},
		"an odd name":  {Version: "6.8", Core: []WordPressUpdate{}, Plugins: []WordPressUpdate{{"a/b", "1", "2"}}, Themes: []WordPressUpdate{}},
		"no newer one": {Version: "6.8", Core: []WordPressUpdate{}, Plugins: []WordPressUpdate{{"a", "1", "1"}}, Themes: []WordPressUpdate{}},
	} {
		if validWordPressUpdates(u) {
			t.Errorf("%s passed the client's check", name)
		}
	}
}
