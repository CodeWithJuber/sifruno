package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/updates"
	"sifruno/internal/version"
)

// The broker fake's updates: sitesBroker answers updateStatus, or
// updateStatusErr, and records each start; updateStartErr is a start's
// answer.
var (
	updateStatus    hostaccounts.UpdateStatus
	updateStatusErr error
	updateStartErr  error
	updateStarts    []string
)

func (b *sitesBroker) UpdateStatus(context.Context) (hostaccounts.UpdateStatus, error) {
	if updateStatusErr != nil {
		return hostaccounts.UpdateStatus{}, updateStatusErr
	}
	return updateStatus, nil
}

func (b *sitesBroker) StartUpdate(_ context.Context, in hostaccounts.UpdateInput, actor string) (hostaccounts.UpdateStatus, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	updateStarts = append(updateStarts, in.Tag+" "+in.Reason+" "+actor)
	if updateStartErr != nil {
		return hostaccounts.UpdateStatus{}, updateStartErr
	}
	updateStatus = hostaccounts.UpdateStatus{State: "running", Tag: in.Tag, Recent: []hostaccounts.UpdateEvent{}}
	return updateStatus, nil
}

// githubStandIn answers the latest-release question with status and, for
// 200, a release with tag.
func githubStandIn(t *testing.T, status int, tag string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		if status == 200 {
			w.Write([]byte(`{"tag_name":"` + tag + `","html_url":"https://github.com/CodeWithJuber/sifruno/releases/tag/` + tag + `","published_at":"2026-12-01T09:30:00Z","draft":false,"prerelease":false}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// githubNoAnswer is a GitHub stand-in that closes each connection before
// it answers, so the panel's request gets no answer. A port listened on and
// then closed would not do: any listener started after it, in this test or
// another package's, may be given the same port and answer.
func githubNoAnswer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// updatesFixture is the actions fixture's panel with a release feed and
// this panel stamped as installed.
func updatesFixture(t *testing.T, installed, feed string) (siteFixture, *sitesBroker, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	before := version.Tag
	version.Tag = installed
	t.Cleanup(func() { version.Tag = before })
	updateStatus, updateStatusErr, updateStartErr, updateStarts = hostaccounts.UpdateStatus{State: "none", Recent: []hostaccounts.UpdateEvent{}}, nil, nil, nil
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, Releases: updates.New(feed, nil), AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, broker, site
}

func readUpdates(t *testing.T, w *httptest.ResponseRecorder) UpdatesReport {
	t.Helper()
	var got UpdatesReport
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return got
}

func TestUpdatesSaysWhatIsInstalledAndWhatIsPublished(t *testing.T) {
	unreachable := githubNoAnswer(t)
	for _, c := range []struct {
		name, installed, feed string
		state, tag            string
		available             bool
	}{
		{"a newer release", "v1.2.3", githubStandIn(t, 200, "v1.3.0"), updates.Found, "v1.3.0", true},
		{"the same release", "v1.3.0", githubStandIn(t, 200, "v1.3.0"), updates.Found, "v1.3.0", false},
		{"an older release", "v1.4.0", githubStandIn(t, 200, "v1.3.0"), updates.Found, "v1.3.0", false},
		{"a development build", "", githubStandIn(t, 200, "v1.3.0"), updates.Found, "v1.3.0", false},
		{"no release published", "v1.2.3", githubStandIn(t, 404, ""), updates.None, "", false},
		{"GitHub's hourly limit", "v1.2.3", githubStandIn(t, 403, ""), updates.Limited, "", false},
		{"GitHub unreachable", "v1.2.3", unreachable, updates.Unreachable, "", false},
	} {
		f, _, _ := updatesFixture(t, c.installed, c.feed)
		cookie, _ := websiteSignIn(t, f)
		got := readUpdates(t, websiteRequest(f.handler, "GET", "/api/v1/updates", nil, cookie, ""))
		wantVersion := c.installed
		if wantVersion == "" {
			wantVersion = version.Current().Version
		}
		if got.Installed.Version != wantVersion || got.Latest == nil || got.Latest.State != c.state || got.Latest.Tag != c.tag ||
			got.UpdateAvailable != c.available || !got.CanUpdate || got.Run != nil || got.RunProblem != "" {
			t.Fatalf("%s: %+v latest %+v", c.name, got, got.Latest)
		}
	}
}

func TestUpdateNowStartsTheLatestReleaseOnly(t *testing.T) {
	f, _, _ := updatesFixture(t, "v1.2.3", githubStandIn(t, 200, "v1.3.0"))
	cookie, csrf := websiteSignIn(t, f)
	for _, c := range []struct {
		body   any
		status int
		detail string
	}{
		{map[string]any{"tag": "latest"}, 422, "tag must be a release tag such as v1.2.3"},
		{map[string]any{}, 422, "tag must be a release tag"},
		{map[string]any{"tag": "v1.2.9"}, 409, "Sifruno v1.2.9 is not the latest release the panel knows of"},
		{map[string]any{"tag": "v1.3.0", "url": "https://evil.example/x.tar.gz"}, 422, "Send only tag and replace_development_build."},
		{map[string]any{"tag": 130}, 422, ""},
		{`{"tag":"v1.3.0","tag":"v1.3.0"}`, 422, "more than once"},
	} {
		w := websiteRequest(f.handler, "POST", "/api/v1/updates", c.body, cookie, csrf)
		if w.Code != c.status || !strings.Contains(w.Body.String(), c.detail) {
			t.Fatalf("%v: %d %s", c.body, w.Code, w.Body.String())
		}
	}
	// Without the CSRF header, or from another origin, nothing starts.
	if w := websiteRequest(f.handler, "POST", "/api/v1/updates", map[string]any{"tag": "v1.3.0"}, cookie, ""); w.Code != 403 {
		t.Fatalf("no CSRF: %d %s", w.Code, w.Body.String())
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/updates", strings.NewReader(`{"tag":"v1.3.0"}`))
	r.RemoteAddr, r.Header["Origin"], r.Header["Content-Type"], r.Header["X-Csrf-Token"] = "127.0.0.1:14000", []string{"http://evil.example"}, []string{"application/json"}, []string{csrf}
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("other origin: %d %s", w.Code, w.Body.String())
	}
	if len(updateStarts) != 0 {
		t.Fatalf("started: %v", updateStarts)
	}
	got := readUpdates(t, websiteRequest(f.handler, "POST", "/api/v1/updates", map[string]any{"tag": "v1.3.0"}, cookie, csrf))
	if got.Run == nil || got.Run.State != "running" || got.Run.Tag != "v1.3.0" || len(updateStarts) != 1 || !strings.HasPrefix(updateStarts[0], "v1.3.0 "+updateReason+" ") {
		t.Fatalf("%+v %v", got.Run, updateStarts)
	}
	// The broker's refusals, in words.
	for _, c := range []struct {
		err       error
		status    int
		detail    string
		technical string
	}{
		{hostaccounts.ErrConflict, 409, "An update is already running on this server", "account service:"},
		{&hostaccounts.UpdateStartError{Detail: "System has not been booted with systemd as init system (PID 1). Can't operate."}, 422, "did not start", "account service: System has not been booted with systemd"},
		{hostaccounts.ErrUpdateNotNewer, 409, "not older than v1.3.0", "account service:"},
		{hostaccounts.ErrUnavailable, 503, "cannot tell whether the update started", "account service:"},
	} {
		updateStartErr = c.err
		w := websiteRequest(f.handler, "POST", "/api/v1/updates", map[string]any{"tag": "v1.3.0"}, cookie, csrf)
		if w.Code != c.status || !strings.Contains(problemDetail(t, w), c.detail) || !strings.HasPrefix(problemTechnical(t, w), c.technical) {
			t.Fatalf("%v: %d %s", c.err, w.Code, w.Body.String())
		}
		if running := strings.Contains(w.Body.String(), `"error":"update_running"`); running != errors.Is(c.err, hostaccounts.ErrConflict) {
			t.Fatalf("%v: only an update that already runs carries update_running: %s", c.err, w.Body.String())
		}
	}
}

func TestUpdateNowRefusesTheReleaseThatIsInstalled(t *testing.T) {
	f, _, _ := updatesFixture(t, "v1.3.0", githubStandIn(t, 200, "v1.3.0"))
	cookie, csrf := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "POST", "/api/v1/updates", map[string]any{"tag": "v1.3.0"}, cookie, csrf); w.Code != 409 || !strings.Contains(problemDetail(t, w), "already runs Sifruno v1.3.0") || len(updateStarts) != 0 {
		t.Fatalf("%d %s %v", w.Code, w.Body.String(), updateStarts)
	}
}

func TestUpdatesShowsTheLastUpdateAndWhatCouldNotBeRead(t *testing.T) {
	f, _, _ := updatesFixture(t, "v1.2.3", githubStandIn(t, 200, "v1.3.0"))
	cookie, _ := websiteSignIn(t, f)
	updateStatus = hostaccounts.UpdateStatus{State: "failed", Tag: "v1.3.0", ExitStatus: 1, Log: "get.sh: There is no release tarball at https://github.com/...", Recent: []hostaccounts.UpdateEvent{}}
	got := readUpdates(t, websiteRequest(f.handler, "GET", "/api/v1/updates", nil, cookie, ""))
	if got.Run == nil || got.Run.State != "failed" || got.Run.ExitStatus != 1 || !strings.Contains(got.Run.Log, "no release tarball") {
		t.Fatalf("%+v", got.Run)
	}
	updateStatusErr = hostaccounts.ErrUnavailable
	got = readUpdates(t, websiteRequest(f.handler, "GET", "/api/v1/updates", nil, cookie, ""))
	if got.Run != nil || !strings.Contains(got.RunProblem, "did not answer") || strings.Contains(got.RunProblem, "account service") || got.Latest.State != updates.Found {
		t.Fatalf("%+v", got)
	}
}

func TestUpdatesAreForAdminsOnly(t *testing.T) {
	f, _, site := updatesFixture(t, "v1.2.3", githubStandIn(t, 200, "v1.3.0"))
	adminCookie, adminCSRF := websiteSignIn(t, f)
	// No session: nothing about the server.
	if w := websiteRequest(f.handler, "GET", "/api/v1/updates", nil, nil, ""); w.Code != 401 {
		t.Fatalf("no session: %d %s", w.Code, w.Body.String())
	}
	// An API token is refused: one that is not accepted at sign-in, as on
	// every API route (a valid one: token_not_allowed, tokens_test.go).
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080/api/v1/updates", nil)
	r.RemoteAddr = "127.0.0.1:14000"
	r.Header.Set("Authorization", "Bearer "+strings.Repeat("a", 40))
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 401 || problem(w) != "invalid_token" {
		t.Fatalf("token: %d %s", w.Code, w.Body.String())
	}
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	for _, method := range []string{"GET", "POST"} {
		var body any
		if method == "POST" {
			body = map[string]any{"tag": "v1.3.0"}
		}
		if w := websiteRequest(f.handler, method, "/api/v1/updates", body, cookie, csrf); w.Code != 403 || problem(w) != "customer_not_allowed" || strings.Contains(w.Body.String(), "v1.2.3") {
			t.Fatalf("customer %s: %d %s", method, w.Code, w.Body.String())
		}
	}
	if len(updateStarts) != 0 {
		t.Fatalf("started: %v", updateStarts)
	}
}

func TestUpdatesWithoutTheAccountServiceOrAFeed(t *testing.T) {
	f := websiteFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	got := readUpdates(t, websiteRequest(f.handler, "GET", "/api/v1/updates", nil, cookie, ""))
	if got.Latest != nil || got.CanUpdate || got.UpdateAvailable || got.RunProblem == "" {
		t.Fatalf("%+v", got)
	}
	w := websiteRequest(f.handler, "POST", "/api/v1/updates", map[string]any{"tag": "v1.3.0"}, cookie, csrf)
	if w.Code != 503 || !strings.Contains(problemDetail(t, w), "cannot update the server") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// A panel started without --accounts-socket has the account client all the
// same (cmd/sifruno), one that answers "not configured" without asking
// anyone: the page says the panel cannot update, and Update now is refused
// as for a panel with no account service at all.
func TestUpdatesWithAnAccountClientThatIsNotConfigured(t *testing.T) {
	f := websiteFixture(t)
	before := version.Tag
	version.Tag = "v1.2.3"
	t.Cleanup(func() { version.Tag = before })
	f.handler = New(Options{Operator: f.manager, Sites: f.store, Trail: f.journal, Accounts: hostaccounts.NewClient(""), Releases: updates.New(githubStandIn(t, 200, "v1.3.0"), nil), AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, csrf := websiteSignIn(t, f)
	got := readUpdates(t, websiteRequest(f.handler, "GET", "/api/v1/updates", nil, cookie, ""))
	if got.CanUpdate || !got.UpdateAvailable || got.Run != nil || !strings.Contains(got.RunProblem, "does not run with the Panel helper here") {
		t.Fatalf("%+v", got)
	}
	w := websiteRequest(f.handler, "POST", "/api/v1/updates", map[string]any{"tag": "v1.3.0"}, cookie, csrf)
	if w.Code != 503 || !strings.Contains(problemDetail(t, w), "cannot update the server") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// A development build is never told a release is an update: its commit
// cannot be ordered against a tag offline. The release is still offered, as
// a separate action.
func TestADevelopmentBuildIsNotToldAReleaseIsAnUpdate(t *testing.T) {
	for _, installed := range []string{"", "not-a-tag"} {
		f, _, _ := updatesFixture(t, installed, githubStandIn(t, 200, "v1.3.0"))
		cookie, _ := websiteSignIn(t, f)
		got := readUpdates(t, websiteRequest(f.handler, "GET", "/api/v1/updates", nil, cookie, ""))
		if got.Installed.Release || got.UpdateAvailable || !got.ReleaseInstallable || got.Latest == nil || got.Latest.Tag != "v1.3.0" {
			t.Fatalf("%q: %+v latest %+v", installed, got, got.Latest)
		}
	}
	// A release install has no such action, and no release found means none to install.
	f, _, _ := updatesFixture(t, "v1.2.3", githubStandIn(t, 200, "v1.3.0"))
	cookie, _ := websiteSignIn(t, f)
	if got := readUpdates(t, websiteRequest(f.handler, "GET", "/api/v1/updates", nil, cookie, "")); got.ReleaseInstallable || !got.UpdateAvailable {
		t.Fatalf("release install: %+v", got)
	}
	f, _, _ = updatesFixture(t, "", githubStandIn(t, 404, ""))
	cookie, _ = websiteSignIn(t, f)
	if got := readUpdates(t, websiteRequest(f.handler, "GET", "/api/v1/updates", nil, cookie, "")); got.ReleaseInstallable || got.UpdateAvailable {
		t.Fatalf("no release: %+v", got)
	}
}

func TestReplacingADevelopmentBuildNeedsTheExplicitField(t *testing.T) {
	commit := version.Commit
	version.Commit = "3f9c2ab"
	t.Cleanup(func() { version.Commit = commit })
	f, _, _ := updatesFixture(t, "", githubStandIn(t, 200, "v1.3.0"))
	cookie, csrf := websiteSignIn(t, f)
	for _, body := range []any{
		map[string]any{"tag": "v1.3.0"},
		map[string]any{"tag": "v1.3.0", "replace_development_build": false},
	} {
		w := websiteRequest(f.handler, "POST", "/api/v1/updates", body, cookie, csrf)
		detail := problemDetail(t, w)
		if w.Code != 409 || !strings.Contains(detail, "This server runs a development build of Sifruno (dev (3f9c2ab))") || !strings.Contains(detail, "cannot tell whether v1.3.0 is newer or older") ||
			!strings.Contains(detail, "nothing was started") || !strings.Contains(detail, "Install v1.3.0 instead") || len(updateStarts) != 0 {
			t.Fatalf("%v: %d %s %v", body, w.Code, w.Body.String(), updateStarts)
		}
	}
	// A value that is not true or false is refused before anything.
	if w := websiteRequest(f.handler, "POST", "/api/v1/updates", map[string]any{"tag": "v1.3.0", "replace_development_build": "yes"}, cookie, csrf); w.Code != 422 || len(updateStarts) != 0 {
		t.Fatalf("not a switch: %d %s", w.Code, w.Body.String())
	}
	// Said explicitly, it starts, and only the latest release as before.
	if w := websiteRequest(f.handler, "POST", "/api/v1/updates", map[string]any{"tag": "v1.2.9", "replace_development_build": true}, cookie, csrf); w.Code != 409 || len(updateStarts) != 0 {
		t.Fatalf("not the latest: %d %s", w.Code, w.Body.String())
	}
	got := readUpdates(t, websiteRequest(f.handler, "POST", "/api/v1/updates", map[string]any{"tag": "v1.3.0", "replace_development_build": true}, cookie, csrf))
	if got.Run == nil || got.Run.State != "running" || got.Run.Tag != "v1.3.0" || len(updateStarts) != 1 || !strings.HasPrefix(updateStarts[0], "v1.3.0 "+updateReason+" ") {
		t.Fatalf("%+v %v", got.Run, updateStarts)
	}
}

// The explicit field changes nothing for a server that runs a release.
func TestReleaseInstallsAreUnchangedByTheDevelopmentBuildField(t *testing.T) {
	f, _, _ := updatesFixture(t, "v1.3.0", githubStandIn(t, 200, "v1.3.0"))
	cookie, csrf := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "POST", "/api/v1/updates", map[string]any{"tag": "v1.3.0", "replace_development_build": true}, cookie, csrf); w.Code != 409 || !strings.Contains(problemDetail(t, w), "already runs Sifruno v1.3.0") || len(updateStarts) != 0 {
		t.Fatalf("%d %s %v", w.Code, w.Body.String(), updateStarts)
	}
	f, _, _ = updatesFixture(t, "v1.2.3", githubStandIn(t, 200, "v1.3.0"))
	cookie, csrf = websiteSignIn(t, f)
	got := readUpdates(t, websiteRequest(f.handler, "POST", "/api/v1/updates", map[string]any{"tag": "v1.3.0"}, cookie, csrf))
	if got.Run == nil || got.Run.State != "running" || len(updateStarts) != 1 {
		t.Fatalf("%+v %v", got.Run, updateStarts)
	}
}

// A build that does not say which version it is is named that way, not as
// "unknown".
func TestAnUnknownBuildIsRefusedInWords(t *testing.T) {
	commit := version.Commit
	version.Commit = ""
	t.Cleanup(func() { version.Commit = commit })
	f, _, _ := updatesFixture(t, "not-a-tag", githubStandIn(t, 200, "v1.3.0"))
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "POST", "/api/v1/updates", map[string]any{"tag": "v1.3.0"}, cookie, csrf)
	detail := problemDetail(t, w)
	t.Logf("installed %q: %s", version.Current().Version, detail)
	if version.Current().Version == "unknown" {
		if w.Code != 409 || !strings.HasPrefix(detail, "This server runs a Sifruno build that does not say which version it is, so Sifruno cannot tell") || strings.Contains(detail, "runs unknown") {
			t.Fatalf("%d %s", w.Code, detail)
		}
	} else if w.Code != 409 || !strings.HasPrefix(detail, "This server runs a development build of Sifruno (dev (") {
		t.Fatalf("%d %s", w.Code, detail)
	}
}
