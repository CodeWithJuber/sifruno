package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/activitylog"
	"sifruno/internal/gitauto"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/sitefiles"
)

func gitForm() map[string]any {
	return map[string]any{"url": "git@github.com:owner/site.git", "branch": "main", "folder": "", "into": "public_html"}
}

func TestWebsiteGit(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	base := sitePath(site, "git")
	get := func() WebsiteGit {
		t.Helper()
		var out WebsiteGit
		if w := websiteRequest(f.handler, "GET", base, nil, cookie, ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("status %d %s", w.Code, w.Body.String())
		}
		return out
	}
	post := func(action string, body any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", base+"/"+action, body, cookie, csrf)
	}
	if got := get(); got.Connected || got.PublicKey != "" || got.Last != nil {
		t.Fatalf("a website without Git: %+v", got)
	}
	if w := post("deploy", map[string]any{"replace": ""}); w.Code != 409 || !strings.Contains(problemDetail(t, w), "No repository is set") {
		t.Fatalf("a deploy without settings: %d %s", w.Code, w.Body.String())
	}
	var saved WebsiteGit
	if w := post("connect", gitForm()); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil {
		t.Fatalf("connect %d %s", w.Code, w.Body.String())
	}
	if !saved.Connected || saved.Source != (WebsiteGitSource{URL: "git@github.com:owner/site.git", Branch: "main", Into: "public_html"}) || !strings.HasPrefix(saved.PublicKey, "ssh-ed25519 ") || !strings.HasPrefix(saved.HostKey, "SHA256:") {
		t.Fatalf("connected %+v", saved)
	}
	if got := get(); got.PublicKey != saved.PublicKey {
		t.Fatalf("the key changed: %+v", got)
	}

	broker.gitRun = &sitefiles.GitRun{Commit: strings.Repeat("a", 40), Placed: true, Added: 2, Submodules: 1}
	w := post("deploy", map[string]any{"replace": ""})
	var done WebsiteGitDeployed
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &done) != nil || !done.Run.Placed || done.Run.Added != 2 || done.Run.Submodules != 1 || done.Git.Last == nil || done.Git.Last.Files != 2 || done.Git.Last.Source.Into != "public_html" {
		t.Fatalf("deploy %d %s", w.Code, w.Body.String())
	}
	// No name is an empty list, not null, for the page.
	if !strings.Contains(w.Body.String(), `"taken_names":[]`) || !strings.Contains(w.Body.String(), `"edited_names":[]`) {
		t.Fatalf("the lists of names: %s", w.Body.String())
	}
	// Stopped: the question comes along, and its answer goes to the server.
	broker.gitRun = &sitefiles.GitRun{Commit: strings.Repeat("b", 40), Taken: 1, TakenNames: []string{"index.php"}, Question: strings.Repeat("c", 64)}
	done = WebsiteGitDeployed{}
	if w := post("deploy", map[string]any{"replace": strings.Repeat("d", 64)}); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &done) != nil || done.Run.Placed || done.Run.Question != strings.Repeat("c", 64) || broker.gitInput.Replace != strings.Repeat("d", 64) {
		t.Fatalf("a deploy that stopped: %d %s, asked %+v", w.Code, w.Body.String(), broker.gitInput)
	}
	// Git wants the transport's name in small letters.
	upper := gitForm()
	upper["url"] = "HTTPS://github.com/Owner/Site"
	if w := post("connect", upper); w.Code != 200 || get().Source.URL != "https://github.com/Owner/Site" {
		t.Fatalf("an address in capitals: %d %s", w.Code, w.Body.String())
	}
	if w := post("disconnect", map[string]any{}); w.Code != 200 || get().Connected {
		t.Fatalf("disconnect %d %s", w.Code, w.Body.String())
	}
}

// Automatic deploys: the switch, what the page is told of the last look, and
// what a deploy by hand, new settings and a disconnect change.
func TestWebsiteGitAutomatic(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	post := func(action string, body any) (*httptest.ResponseRecorder, WebsiteGitAuto) {
		t.Helper()
		w := websiteRequest(f.handler, "POST", sitePath(site, "git/"+action), body, cookie, csrf)
		var out struct {
			Automatic WebsiteGitAuto `json:"automatic"`
			Git       WebsiteGit     `json:"git"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if action == "deploy" {
			return w, out.Git.Automatic
		}
		return w, out.Automatic
	}
	on := map[string]any{"on": true}
	if w, auto := post("connect", gitForm()); w.Code != 200 || auto.Available || auto.On {
		t.Fatalf("a panel without the list: %d %+v", w.Code, auto)
	}
	if w, _ := post("automatic", on); w.Code != 503 || problemDetail(t, w) != gitAutoOff {
		t.Fatalf("a panel without the list: %d %s", w.Code, w.Body.String())
	}

	open := func() *gitauto.Runner {
		t.Helper()
		runner, err := gitauto.Open(gitauto.Config{Dir: filepath.Join(realTempDir(t), "git-deploys"), Files: broker})
		if err != nil {
			t.Fatal(err)
		}
		return runner
	}
	runner := open()
	broker.options.GitAuto = runner
	f.handler = New(broker.options)
	if w, _ := post("disconnect", map[string]any{}); w.Code != 200 {
		t.Fatalf("disconnect: %d", w.Code)
	}
	if w, _ := post("automatic", on); w.Code != 409 || !strings.Contains(problemDetail(t, w), "No repository is set") {
		t.Fatalf("without settings: %d %s", w.Code, w.Body.String())
	}
	if w, auto := post("connect", gitForm()); w.Code != 200 || !auto.Available || auto.On || auto.Minutes != 5 {
		t.Fatalf("connected: %d %+v", w.Code, auto)
	}
	if w, auto := post("automatic", on); w.Code != 200 || !auto.On || auto.Checked != "" || auto.Waiting != nil || auto.Problem != nil {
		t.Fatalf("on: %d %s", w.Code, w.Body.String())
	}
	broker.gitRun = &sitefiles.GitRun{Commit: strings.Repeat("b", 40), Edited: 1, EditedNames: []string{"index.php"}, Question: strings.Repeat("c", 64)}
	if w, auto := post("deploy", map[string]any{"replace": ""}); w.Code != 200 || auto.Waiting == nil || auto.Waiting.Commit != strings.Repeat("b", 40) || auto.Waiting.Edited != 1 || auto.Checked == "" {
		t.Fatalf("a deploy by hand that stopped: %d %s", w.Code, w.Body.String())
	}
	broker.gitRun = &sitefiles.GitRun{Commit: strings.Repeat("a", 40), Placed: true, Edited: 1, EditedNames: []string{"index.php"}}
	if w, auto := post("deploy", map[string]any{"replace": strings.Repeat("c", 64)}); w.Code != 200 || auto.Waiting != nil || !auto.On {
		t.Fatalf("answered by hand: %d %s", w.Code, w.Body.String())
	}
	if got, _, _ := runner.Get(site.AccountID); got.Seen != strings.Repeat("a", 40) || got.Domain != "example.com" {
		t.Fatalf("after a deploy by hand: %+v", got)
	}
	other := gitForm()
	other["branch"] = "next"
	if w, auto := post("connect", other); w.Code != 200 || !auto.On {
		t.Fatalf("new settings: %d %+v", w.Code, auto)
	}
	if got, _, _ := runner.Get(site.AccountID); got.Seen != "" {
		t.Fatalf("new settings: %+v", got)
	}
	if w, auto := post("automatic", map[string]any{"on": false}); w.Code != 200 || auto.On {
		t.Fatalf("off: %d %+v", w.Code, auto)
	}
	if w, _ := post("automatic", on); w.Code != 200 {
		t.Fatalf("on again: %d", w.Code)
	}
	if w, _ := post("disconnect", map[string]any{}); w.Code != 200 {
		t.Fatalf("disconnect: %d", w.Code)
	}
	if _, _, still := runner.Get(site.AccountID); still {
		t.Error("a disconnected website still deploys by itself")
	}
}

// What the panel says of a look that failed is what a deploy by hand says.
func TestWebsiteGitAutomaticProblem(t *testing.T) {
	_, broker, site := filesFixture(t)
	dir := filepath.Join(realTempDir(t), "git-deploys")
	if _, err := gitauto.Open(gitauto.Config{Dir: dir, Files: broker}); err != nil {
		t.Fatal(err)
	}
	saved := `{"version":1,"websites":{"` + site.AccountID + `":{"domain":"example.com","since":"2026-12-26T10:00:00Z","problem":{"code":"git_key_refused","detail":"Permission denied (publickey).","since":"2026-12-26T11:00:00Z"}}}}`
	if err := os.WriteFile(filepath.Join(dir, "websites.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	runner, err := gitauto.Open(gitauto.Config{Dir: dir, Files: broker})
	if err != nil {
		t.Fatal(err)
	}
	auto := webGitAuto(Options{GitAuto: runner}, site.AccountID, true)
	want := WebsiteGitProblem{Detail: gitErrorText[sitefiles.ErrGitKeyRefused].detail, Technical: "Permission denied (publickey).", Since: "2026-12-26T11:00:00Z"}
	if !auto.On || auto.Problem == nil || *auto.Problem != want {
		t.Fatalf("%+v", auto.Problem)
	}
}

func TestRecordAutomaticDeploy(t *testing.T) {
	store, err := activitylog.Open(filepath.Join(realTempDir(t), "activity"))
	if err != nil {
		t.Fatal(err)
	}
	record := RecordAutomaticDeploy(store)
	record(strings.Repeat("a", 32), "example.com", true)
	record(strings.Repeat("a", 32), "example.com", false)
	store.Sync()
	page, err := store.List(activitylog.Query{Limit: 10})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("%+v %v", page, err)
	}
	for i, variant := range []string{"stopped", ""} {
		e := page.Items[i]
		if e.Actor != "automatic" || e.Operation != "deploy-website-git" || e.Variant != variant || e.IDs["domain"] != "example.com" {
			t.Errorf("%+v", e)
		}
	}
}

// The settings' own refusals do not speak of a deploy.
func TestWebsiteGitSettingsRefusals(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	for code, known := range gitSettingsText {
		broker.fileErr = &hostaccounts.FileError{Code: code}
		for _, w := range []*httptest.ResponseRecorder{
			websiteRequest(f.handler, "GET", sitePath(site, "git"), nil, cookie, ""),
			websiteRequest(f.handler, "POST", sitePath(site, "git/connect"), gitForm(), cookie, csrf),
			websiteRequest(f.handler, "POST", sitePath(site, "git/disconnect"), map[string]any{}, cookie, csrf),
		} {
			if w.Code != known.status || problemDetail(t, w) != known.detail {
				t.Errorf("%s: %d %s", code, w.Code, w.Body.String())
			}
		}
	}
}

func TestWebsiteGitForm(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	with := func(name string, value any) map[string]any {
		b := gitForm()
		b[name] = value
		return b
	}
	for _, bad := range []struct {
		body map[string]any
		want string
	}{
		{with("url", ""), gitBadURL}, {with("url", "https://user:secret@github.com/a/b"), gitBadURL}, {with("url", "file:///etc"), gitBadURL}, {with("url", "ext::sh -c id"), gitBadURL},
		{with("branch", ""), gitBadBranch}, {with("branch", "--upload-pack=id"), gitBadBranch},
		{with("folder", "../x"), gitBadFolder}, {with("folder", ".git"), gitBadFolder},
		{with("into", ""), gitBadInto}, {with("into", ".lsns/tmp"), gitBadInto}, {with("into", ".sifruno-git"), gitBadInto}, {with("into", "/public_html"), gitBadInto},
	} {
		w := websiteRequest(f.handler, "POST", sitePath(site, "git/connect"), bad.body, cookie, csrf)
		if w.Code != 422 || problemDetail(t, w) != bad.want {
			t.Errorf("%v: %d %s", bad.body, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "secret") {
			t.Error("a password in the address came back")
		}
	}
	for _, bad := range []struct{ action, body string }{
		{"connect", `{"url":"https://github.com/a/b","branch":"main","folder":"","into":"public_html","key":"x"}`},
		{"connect", `{"url":["https://github.com/a/b"],"branch":"main","folder":"","into":"public_html"}`},
		{"deploy", `{"overwrite":true}`}, {"deploy", `{"replace":true}`}, {"deploy", `{"replace":"yes"}`}, {"deploy", `{"replace":"","url":"https://github.com/a/b"}`},
		{"automatic", `{"on":"true"}`}, {"automatic", `{"on":true,"minutes":1}`},
		{"disconnect", `{"path":"x"}`}, {"deploy", `[]`},
	} {
		w := rawRequest(f.handler, "POST", sitePath(site, "git/"+bad.action), "application/json", strings.NewReader(bad.body), int64(len(bad.body)), cookie, csrf, "")
		if w.Code != 422 && w.Code != 400 {
			t.Errorf("%s %s: %d %s", bad.action, bad.body, w.Code, w.Body.String())
		}
	}
	if len(broker.calls) != 0 {
		t.Fatalf("a refused form reached the Panel helper: %v", broker.calls)
	}
}

func TestWebsiteGitExplainsRefusals(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	deploy := func() *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", sitePath(site, "git/deploy"), map[string]any{"replace": ""}, cookie, csrf)
	}
	for code, known := range gitErrorText {
		broker.fileErr = &hostaccounts.FileError{Code: code}
		if w := deploy(); w.Code != known.status || problemDetail(t, w) != known.detail {
			t.Errorf("%s: %d %s", code, w.Code, w.Body.String())
		}
		if !sitefiles.ErrorCode(code) {
			t.Errorf("%s is no code of the helper", code)
		}
	}
	broker.fileErr = &hostaccounts.FileError{Code: sitefiles.ErrIsAFolder, Detail: "assets/data"}
	if w := deploy(); !strings.HasSuffix(problemDetail(t, w), " It is assets/data.") {
		t.Errorf("a folder in the way is not named: %s", w.Body.String())
	}
	broker.fileErr = &hostaccounts.FileError{Code: sitefiles.ErrGitFailed, Detail: "fatal: something <new>"}
	var p struct {
		Detail string `json:"detail"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if w := deploy(); json.Unmarshal(w.Body.Bytes(), &p) != nil || strings.Contains(p.Detail, "fatal") || len(p.Errors) != 2 || p.Errors[1].Message != "git: fatal: something <new>" {
		t.Errorf("what git said: %+v", p)
	}
	for err, want := range map[error]struct {
		status int
		text   string
	}{
		hostaccounts.ErrConflict:    {409, gitBusy},
		hostaccounts.ErrUnavailable: {503, gitNoAnswer},
		hostaccounts.ErrRecovery:    {503, filesNeedsCheck},
	} {
		broker.fileErr = err
		if w := deploy(); w.Code != want.status || problemDetail(t, w) != want.text {
			t.Errorf("%v: %d %s", err, w.Code, w.Body.String())
		}
	}
	broker.fileErr = hostaccounts.ErrUnavailable
	if w := websiteRequest(f.handler, "GET", sitePath(site, "git"), nil, cookie, ""); w.Code != 503 || problemDetail(t, w) != filesReadFailed {
		t.Errorf("a status without an answer: %d %s", w.Code, w.Body.String())
	}
	broker.fileErr = nil

	// Suspended: the settings can be looked at, and nothing is changed.
	broker.mu.Lock()
	broker.accounts[0].State = "suspended"
	broker.mu.Unlock()
	if w := websiteRequest(f.handler, "GET", sitePath(site, "git"), nil, cookie, ""); w.Code != 200 {
		t.Errorf("the status of a suspended website: %d %s", w.Code, w.Body.String())
	}
	calls := len(broker.calls)
	for action, body := range map[string]any{"connect": gitForm(), "deploy": map[string]any{"replace": strings.Repeat("c", 64)}, "automatic": map[string]any{"on": true}, "previews": map[string]any{"on": true}, "disconnect": map[string]any{}} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "git/"+action), body, cookie, csrf); w.Code != 409 || problemDetail(t, w) != gitSuspended {
			t.Errorf("%s on a suspended website: %d %s", action, w.Code, w.Body.String())
		}
	}
	if len(broker.calls) != calls {
		t.Error("a change on a suspended website reached the Panel helper")
	}
}

// A customer reaches its own website's Git settings and gets the same answer
// for another customer's website as for one that does not exist. An API
// token reaches none of them.
func TestWebsiteGitAdmission(t *testing.T) {
	f, broker, site := filesFixture(t)
	if w := websiteRequest(f.handler, "GET", sitePath(site, "git"), nil, nil, ""); w.Code != 401 {
		t.Fatalf("without a session: %d", w.Code)
	}
	adminCookie, adminCSRF := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "POST", sitePath(site, "git/deploy"), map[string]any{"replace": ""}, adminCookie, ""); w.Code != 403 {
		t.Fatalf("without the CSRF token: %d", w.Code)
	}
	for _, method := range []string{"PUT", "DELETE", "PATCH"} {
		if w := websiteRequest(f.handler, method, sitePath(site, "git/deploy"), map[string]any{}, adminCookie, adminCSRF); w.Code != 405 {
			t.Errorf("%s: %d", method, w.Code)
		}
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "git/other"), map[string]any{}, adminCookie, adminCSRF); w.Code != 405 {
		t.Errorf("an unknown action: %d", w.Code)
	}
	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	request := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		return remoteRequest(remote, method, path, body, cookie, csrf)
	}
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", request, site.AccountID)
	if w := request("POST", sitePath(site, "git/connect"), gitForm(), cookie, csrf); w.Code != 200 {
		t.Fatalf("a customer's own website: %d %s", w.Code, w.Body.String())
	}
	if !slices.ContainsFunc(broker.calls, func(c string) bool { return strings.HasPrefix(c, "git_connect") && strings.Contains(c, "alice") }) {
		t.Errorf("the Panel helper was not told who: %v", broker.calls)
	}
	missing := Website{AccountID: strings.Repeat("d", 32)}
	calls := len(broker.calls)
	for _, r := range []struct {
		method, rest string
		body         any
	}{{"GET", "git", nil}, {"POST", "git/connect", gitForm()}, {"POST", "git/deploy", map[string]any{"replace": strings.Repeat("c", 64)}}, {"POST", "git/automatic", map[string]any{"on": true}}, {"POST", "git/disconnect", map[string]any{}}} {
		if w := request(r.method, sitePath(missing, r.rest), r.body, cookie, csrf); w.Code != 404 {
			t.Errorf("%s %s of a website that is not the customer's: %d", r.method, r.rest, w.Code)
		}
	}
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "Billing", "expires_in_days": 30}, adminCookie, adminCSRF)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil {
		t.Fatalf("token: %d %s", w.Code, w.Body.String())
	}
	if w := rawRequest(f.handler, "GET", sitePath(site, "git"), "", nil, 0, nil, "", created.Token); w.Code != 403 || problemError(t, w) != "token_not_allowed" {
		t.Errorf("a token reads the settings: %d %s", w.Code, w.Body.String())
	}
	for _, action := range []string{"connect", "deploy", "automatic", "previews", "disconnect"} {
		if w := rawRequest(f.handler, "POST", sitePath(site, "git/"+action), "application/json", strings.NewReader("{}"), 2, nil, "", created.Token); w.Code != 403 || problemError(t, w) != "token_not_allowed" {
			t.Errorf("a token's %s: %d %s", action, w.Code, w.Body.String())
		}
	}
	if len(broker.calls) != calls {
		t.Errorf("a refused request reached the Panel helper: %v", broker.calls[calls:])
	}
}

func TestWebsiteGitWaits(t *testing.T) {
	id := strings.Repeat("a", 32)
	for target, want := range map[string]any{
		"POST /api/v1/websites/sites/" + id + "/git/deploy":  transfer,
		"POST /api/v1/websites/sites/" + id + "/git/connect": filesWait,
		"GET /api/v1/websites/sites/" + id + "/git":          filesWait,
	} {
		method, path, _ := strings.Cut(target, " ")
		if got := gitRouteWait(httptest.NewRequest(method, path, nil)); got != want {
			t.Errorf("%s waits %v, want %v", target, got, want)
		}
	}
	if gitRouteWait(httptest.NewRequest("POST", "/api/v1/websites/sites/"+id+"/files/save", nil)) != 0 {
		t.Error("another route is taken for a Git one")
	}
	if errors.Is(websiteGitError(hostaccounts.ErrNotFound, true), hostaccounts.ErrNotFound) {
		t.Error("the Panel helper's error goes out as it is")
	}
}
