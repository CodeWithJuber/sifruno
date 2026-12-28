package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func (f *fakeNative) UpdateWordPress(_ context.Context, r record, in UpdateWordPressInput) (UpdateWordPressResult, error) {
	f.wpUpdates++
	f.wpUpdated = in
	switch f.failure {
	case "wp-not-installed":
		return UpdateWordPressResult{}, ErrNotWordPress
	case "wp-update-fail":
		return UpdateWordPressResult{}, &WordPressUpdateError{Step: "plugins", Detail: "Error: Only updated 1 of 2 plugins."}
	}
	return UpdateWordPressResult{Version: "6.8.1"}, nil
}

// manyPlugins is n distinct valid plugin names.
func manyPlugins(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("plugin-%d", i)
	}
	return out
}

var everything = UpdateWordPressInput{ExpectedRevision: 1, Core: true, Plugins: []string{"akismet", "woocommerce"}, Themes: []string{"twentytwentyfour"}}

func TestWordPressUpdateStepsAreFixed(t *testing.T) {
	names := func(in UpdateWordPressInput) (out []string) {
		for _, st := range wordPressUpdateSteps(in) {
			out = append(out, st.name)
			joined := strings.Join(st.args, " ")
			if !strings.Contains(joined, "--skip-plugins") || !strings.Contains(joined, "--skip-themes") {
				t.Errorf("%s loads the tenant's plugins or themes: %s", st.name, joined)
			}
		}
		return out
	}
	if got := names(everything); !slices.Equal(got, wordPressUpdateStepNames) {
		t.Fatalf("every part: %v", got)
	}
	if got := names(UpdateWordPressInput{Plugins: []string{"akismet"}}); !slices.Equal(got, []string{"installed", "plugins", "version"}) {
		t.Fatalf("one plugin: %v", got)
	}
	for _, st := range wordPressUpdateSteps(everything) {
		switch st.name {
		case "core":
			if !slices.Equal(st.args[:2], []string{"core", "update"}) {
				t.Errorf("core: %v", st.args)
			}
		case "database":
			if !slices.Equal(st.args[:2], []string{"core", "update-db"}) {
				t.Errorf("database: %v", st.args)
			}
		case "plugins":
			if !slices.Equal(st.args[:4], []string{"plugin", "update", "akismet", "woocommerce"}) || !slices.Contains(st.args, "--include-vcs") || slices.Contains(st.args, "--all") {
				t.Errorf("plugins: %v", st.args)
			}
		case "themes":
			if !slices.Equal(st.args[:3], []string{"theme", "update", "twentytwentyfour"}) || !slices.Contains(st.args, "--include-vcs") {
				t.Errorf("themes: %v", st.args)
			}
		}
	}
}

func TestWordPressUpdateRefusesOddInput(t *testing.T) {
	for name, in := range map[string]UpdateWordPressInput{
		"nothing":          {ExpectedRevision: 1},
		"an option":        {ExpectedRevision: 1, Plugins: []string{"--all"}},
		"a path":           {ExpectedRevision: 1, Plugins: []string{"../wp-config"}},
		"a capital":        {ExpectedRevision: 1, Themes: []string{"Twenty"}},
		"an empty name":    {ExpectedRevision: 1, Themes: []string{""}},
		"a name twice":     {ExpectedRevision: 1, Plugins: []string{"akismet", "akismet"}},
		"a shell metachar": {ExpectedRevision: 1, Plugins: []string{"a;rm"}},
		"too many":         {ExpectedRevision: 1, Plugins: manyPlugins(maxWordPressUpdateNames), Themes: []string{"one-more"}},
	} {
		if validUpdateWordPress(in) {
			t.Errorf("%s passed", name)
		}
	}
	if !validUpdateWordPress(everything) || !validUpdateWordPress(UpdateWordPressInput{Core: true}) || !validUpdateWordPress(UpdateWordPressInput{Plugins: manyPlugins(maxWordPressUpdateNames)}) {
		t.Fatal("a valid update was refused")
	}
}

func TestWordPressUpdateRunsTheSteps(t *testing.T) {
	var ran []string
	run := func(codes map[string]int) func(wordPressCheckStep) ([]byte, int, []byte, error) {
		ran = nil
		return func(st wordPressCheckStep) ([]byte, int, []byte, error) {
			ran = append(ran, st.name)
			out := ""
			if st.name == "version" {
				out = "6.8.1\n"
			}
			return []byte(out), codes[st.name], []byte("PHP Warning: in wp-config.php\nError: " + st.name + " failed"), nil
		}
	}
	got, err := runWordPressUpdate(everything, run(nil))
	if err != nil || got.Version != "6.8.1" || !slices.Equal(ran, wordPressUpdateStepNames) {
		t.Fatalf("an update: %+v %v %v", got, err, ran)
	}
	if _, err := runWordPressUpdate(everything, run(map[string]int{"installed": 1})); !errors.Is(err, ErrNotWordPress) || len(ran) != 1 {
		t.Fatalf("a site without WordPress: %v %v", err, ran)
	}
	_, err = runWordPressUpdate(everything, run(map[string]int{"plugins": 1}))
	var failed *WordPressUpdateError
	if !errors.As(err, &failed) || failed.Step != "plugins" || !strings.Contains(failed.Detail, "plugins failed") || strings.Contains(failed.Detail, "\n") {
		t.Fatalf("a failed step: %v", err)
	}
	// It stops there: the themes are not touched after a failed plugin.
	if !slices.Equal(ran, []string{"installed", "core", "database", "plugins"}) {
		t.Fatalf("steps after a failure: %v", ran)
	}
	// A step stopped partway is reported by name: it may be half done.
	stopped := errors.New("stopped")
	_, err = runWordPressUpdate(everything, func(st wordPressCheckStep) ([]byte, int, []byte, error) {
		if st.name == "core" {
			return nil, -1, nil, stopped
		}
		return nil, 0, nil, nil
	})
	if !errors.As(err, &failed) || failed.Step != "core" {
		t.Fatalf("a stopped step: %v", err)
	}
	// A run that could not start the first, read-only step is not a step.
	if _, err = runWordPressUpdate(everything, func(wordPressCheckStep) ([]byte, int, []byte, error) { return nil, -1, nil, stopped }); !errors.Is(err, stopped) {
		t.Fatalf("a check that could not start: %v", err)
	}
	// Every part updated, but the version unreadable: done, version unknown.
	got, err = runWordPressUpdate(everything, run(map[string]int{"version": 1}))
	if err != nil || got.Version != "" {
		t.Fatalf("an unreadable version: %+v %v", got, err)
	}
}

func TestWordPressUpdateNeedsALiveSite(t *testing.T) {
	s, f := webStore(t)
	ctx := context.Background()
	a := createFixture(t, s)
	in := everything
	in.ExpectedRevision = a.Revision
	if _, err := s.updateWordPress(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("update before the site is live: %v", err)
	}
	a = liveSite(t, s, a)
	in.ExpectedRevision = a.Revision
	bad := in
	bad.Plugins = []string{"--all"}
	for name, tc := range map[string]struct {
		id    string
		in    UpdateWordPressInput
		actor string
		want  error
	}{
		"stale revision": {a.ID, UpdateWordPressInput{ExpectedRevision: a.Revision + 1, Core: true}, "test operator", ErrConflict},
		"no revision":    {a.ID, UpdateWordPressInput{Core: true}, "test operator", ErrInvalid},
		"nothing named":  {a.ID, UpdateWordPressInput{ExpectedRevision: a.Revision}, "test operator", ErrInvalid},
		"an option":      {a.ID, bad, "test operator", ErrInvalid},
		"bad account id": {"../" + a.ID, in, "test operator", ErrInvalid},
		"no actor":       {a.ID, in, "", ErrInvalid},
	} {
		if _, err := s.updateWordPress(ctx, tc.id, tc.in, tc.actor); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if f.wpUpdates != 0 {
		t.Fatal("a refused update reached the native system")
	}
	before := recordFor(t, s, a.ID)
	got, err := s.updateWordPress(ctx, a.ID, in, "test operator")
	if err != nil || got.Version != "6.8.1" || !slices.Equal(f.wpUpdated.Plugins, in.Plugins) {
		t.Fatalf("update: %+v %v", got, err)
	}
	if after := recordFor(t, s, a.ID); after != before || len(s.installing) != 0 || f.wpUpdates != 1 {
		t.Fatal("an update changed the account record or left it busy")
	}
	// A failed update leaves the account free too.
	f.failure = "wp-update-fail"
	if _, err := s.updateWordPress(ctx, a.ID, in, "test operator"); err == nil || len(s.installing) != 0 {
		t.Fatalf("a failed update: %v, busy %v", err, s.installing)
	}
	f.failure = ""
	s.installing = map[string]bool{a.ID: true}
	if _, err := s.updateWordPress(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("update while busy: %v", err)
	}
}

func TestWordPressUpdateHTTPContract(t *testing.T) {
	s, f := webStore(t)
	a := liveSite(t, s, createFixture(t, s))
	h := handler(s)
	post := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+a.ID+"/wordpress-update", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	in := everything
	in.ExpectedRevision = a.Revision
	body, _ := json.Marshal(map[string]any{"actor": "test operator", "input": in})
	if rec := post(strings.Replace(string(body), `"expected_revision"`, `"args":["eval","phpinfo();"],"expected_revision"`, 1)); rec.Code != 400 {
		t.Fatalf("a caller-chosen command must be refused: %d", rec.Code)
	}
	rec := post(string(body))
	var result UpdateWordPressResult
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &result) != nil || result.Version != "6.8.1" {
		t.Fatalf("update over HTTP: %d %s", rec.Code, rec.Body)
	}
	// The largest update the broker takes fits in its request limit.
	most := UpdateWordPressInput{ExpectedRevision: a.Revision, Core: true}
	for _, name := range manyPlugins(maxWordPressUpdateNames) {
		most.Plugins = append(most.Plugins, name+strings.Repeat("x", 100-len(name)))
	}
	largest, _ := json.Marshal(map[string]any{"actor": strings.Repeat("o", 120), "input": most})
	if rec := post(string(largest)); rec.Code != 200 {
		t.Fatalf("the largest update (%d bytes): %d %s", len(largest), rec.Code, rec.Body)
	}
	// Only core: the lists left out are not sent as null.
	coreOnly, _ := json.Marshal(map[string]any{"actor": "test operator", "input": UpdateWordPressInput{ExpectedRevision: a.Revision, Core: true}})
	if rec := post(string(coreOnly)); rec.Code != 200 || strings.Contains(string(coreOnly), "null") {
		t.Fatalf("a core-only update %s: %d %s", coreOnly, rec.Code, rec.Body)
	}
	f.failure = "wp-update-fail"
	rec = post(string(body))
	var failure struct{ Error, Step, Detail string }
	if rec.Code != 422 || json.Unmarshal(rec.Body.Bytes(), &failure) != nil || failure.Error != "wordpress_update_failed" || failure.Step != "plugins" || failure.Detail == "" {
		t.Fatalf("failed update over HTTP: %d %s", rec.Code, rec.Body)
	}
	f.failure = "wp-not-installed"
	if rec = post(string(body)); rec.Code != 409 || !strings.Contains(rec.Body.String(), "not_wordpress") {
		t.Fatalf("a site without WordPress over HTTP: %d %s", rec.Code, rec.Body)
	}
}

func TestWordPressUpdateClientChecks(t *testing.T) {
	c, ok := NewClient("").(UpdateWordPressService)
	if !ok {
		t.Fatal("the client has no WordPress update")
	}
	id := strings.Repeat("a", 32)
	for name, tc := range map[string]struct {
		id    string
		in    UpdateWordPressInput
		actor string
		want  error
	}{
		"bad id":      {"../x", everything, "operator", ErrInvalid},
		"no revision": {id, UpdateWordPressInput{Core: true}, "operator", ErrInvalid},
		"no actor":    {id, everything, "", ErrInvalid},
		"an option":   {id, UpdateWordPressInput{ExpectedRevision: 1, Themes: []string{"-x"}}, "operator", ErrInvalid},
		"valid":       {id, everything, "operator", ErrUnavailable},
	} {
		if _, err := c.UpdateWordPress(context.Background(), tc.id, tc.in, tc.actor); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if validWordPressUpdateStep("rm") || validWordPressUpdateStep("installed") || !validWordPressUpdateStep("themes") {
		t.Fatal("the client's step check")
	}
}
