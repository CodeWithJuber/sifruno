package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/gitpreviews"
	"sifruno/internal/operator"
)

func previewsFixture(t *testing.T, address, websites string) *gitpreviews.Runner {
	t.Helper()
	dir := filepath.Join(realTempDir(t), "git-previews")
	c := gitpreviews.Config{Dir: dir, Address: address}
	r, err := gitpreviews.Open(c)
	if err == nil && websites != "" {
		if err = os.WriteFile(filepath.Join(dir, "previews.json"), []byte(`{"version":1,"websites":{`+websites+`}}`), 0o600); err == nil {
			r, err = gitpreviews.Open(c)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestWebsiteGitPreviewsSwitch(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	post := func(action string, body any) (*httptest.ResponseRecorder, WebsiteGitPreviews) {
		t.Helper()
		w := websiteRequest(f.handler, "POST", sitePath(site, "git/"+action), body, cookie, csrf)
		var out WebsiteGit
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w, out.Previews
	}
	on := map[string]any{"on": true}
	if w, p := post("connect", gitForm()); w.Code != 200 || p.Available || p.Unavailable != gitPreviewsOff || p.List == nil {
		t.Fatalf("a panel without the list: %d %+v", w.Code, p)
	}
	if w, _ := post("previews", on); w.Code != 503 || problemDetail(t, w) != gitPreviewsOff {
		t.Fatalf("a panel without the list: %d %s", w.Code, w.Body.String())
	}
	broker.options.GitPreviews = previewsFixture(t, "127.0.0.1", "")
	f.handler = New(broker.options)
	if w, _ := post("previews", on); w.Code != 503 || problemDetail(t, w) != gitPreviewsNoAddress {
		t.Fatalf("a server without an address: %d %s", w.Code, w.Body.String())
	}
	broker.options.GitPreviews = previewsFixture(t, "203.0.113.9", "")
	f.handler = New(broker.options)
	if w, p := post("previews", on); w.Code != 200 || !p.Available || !p.On || p.User != "preview" || len(p.Password) != 20 || p.Minutes != 5 || p.Days != 14 || p.Most != 3 {
		t.Fatalf("on: %d %s", w.Code, w.Body.String())
	}
	if w, p := post("previews", map[string]any{"on": false}); w.Code != 200 || p.On || p.Password != "" {
		t.Fatalf("off: %d %s", w.Code, w.Body.String())
	}
	for _, body := range []string{`{"on":"yes"}`, `{"on":1}`, `{"on":true,"most":9}`} {
		w := rawRequest(f.handler, "POST", sitePath(site, "git/previews"), "application/json", strings.NewReader(body), int64(len(body)), cookie, csrf, "")
		if w.Code != 422 && w.Code != 400 {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if w, _ := post("disconnect", map[string]any{}); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w, _ := post("previews", on); w.Code != 409 || !strings.Contains(problemDetail(t, w), "No repository is set") {
		t.Fatalf("without a repository: %d %s", w.Code, w.Body.String())
	}
}

// What the page gets for each state of a preview.
func TestWebsiteGitPreviewsList(t *testing.T) {
	_, broker, site := filesFixture(t)
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	row := func(n, rest string) string {
		return `{"number":` + n + `,"branch":"b` + n + `","username":"pv0000000` + n + `","domain":"pr` + n + `-abcdef.203-0-113-9.sslip.io","commit":"` + b + `","moved":"2026-12-26T10:00:00Z"` + rest + `}`
	}
	live := `,"live":"` + b + `","subject":"New menu","updated":"2026-12-26T11:00:00Z"`
	o := broker.options
	o.GitPreviews = previewsFixture(t, "203.0.113.9", `"`+site.AccountID+`":{"domain":"example.com","since":"2026-12-26T10:00:00Z","user":"preview","password":"abcdefghjkmnpqrstuvw","previews":[`+strings.Join([]string{
		row("1", ""),
		row("2", live+`,"secure":true`),
		row("3", `,"live":"`+a+`","updated":"2026-12-26T11:00:00Z"`),
		row("4", `,"problem":{"code":"too_large","since":"2026-12-26T11:00:00Z"}`),
		row("5", live+`,"suspended":true`),
		row("6", live+`,"removing":"gone"`),
	}, ",")+`]}`)
	p := webGitPreviews(o, site.AccountID, true)
	states := []string{}
	for _, r := range p.List {
		states = append(states, r.State)
	}
	if !slices.Equal(states, []string{"removing", "suspended", "failed", "updating", "ready", "making"}) {
		t.Fatalf("states %v", states)
	}
	if got := p.List[4]; got.URL != "https://pr2-abcdef.203-0-113-9.sslip.io/" || got.Subject != "New menu" || got.Live != b || got.Problem != nil {
		t.Fatalf("%+v", got)
	}
	if got := p.List[2]; got.Problem == nil || !strings.Contains(got.Problem.Detail, "512 MB") || !strings.HasPrefix(got.URL, "http://") {
		t.Fatalf("%+v", got.Problem)
	}
	if p := webGitPreviews(o, site.AccountID, false); p.On || p.Password != "" || len(p.List) != 6 {
		t.Fatalf("disconnected, while they are being removed: %+v", p)
	}
}

// What the page is told when there is no preview to show, or not a new one.
func TestWebsiteGitPreviewsThatAreNotThere(t *testing.T) {
	_, broker, site := filesFixture(t)
	c := strings.Repeat("a", 40)
	o := broker.options
	saved := `"` + site.AccountID + `":{"domain":"example.com","since":"2026-12-26T10:00:00Z","user":"preview","password":"abcdefghjkmnpqrstuvw","ended":{` +
		`"old":{"number":4,"commit":"` + c + `","why":"age"},"gone":{"number":9,"commit":"` + c + `","why":"hand"}}}`
	o.GitPreviews = previewsFixture(t, "192.168.1.9", saved)
	p := webGitPreviews(o, site.AccountID, true)
	want := []WebsiteGitEnded{{WebsiteGitPull{9, "gone"}, "hand"}, {WebsiteGitPull{4, "old"}, "age"}}
	if !slices.Equal(p.Ended, want) || !p.Private || p.Daily != 10 || p.Until != "" {
		t.Fatalf("%+v", p)
	}
	o.GitPreviews = previewsFixture(t, "203.0.113.9", saved)
	if p := webGitPreviews(o, site.AccountID, true); p.Private {
		t.Fatal("a public address is called private")
	}
	if p := webGitPreviews(o, site.AccountID, false); len(p.Ended) != 0 {
		t.Fatalf("disconnected: %+v", p.Ended)
	}
}

// A deploy's own words are not said of a preview.
func TestWebsiteGitPreviewProblemWords(t *testing.T) {
	codes := []string{"busy", "server", "old_helper", "rejected", "not_saved", "unheard_of"}
	for code := range gitErrorText {
		codes = append(codes, code)
	}
	for _, code := range codes {
		p := webGitPreviewProblem(&gitpreviews.Problem{Code: code, Detail: "git: no"})
		if p.Detail == "" || strings.Contains(p.Detail, "was deployed") || strings.Contains(p.Detail, "deploy again") || strings.Contains(p.Detail, "  ") {
			t.Errorf("%s: %q, %q", code, p.Detail, p.Technical)
		}
	}
	for code, want := range map[string]string{"git_own_branch": "removed no preview", "git_too_many_refs": "branches and pull requests"} {
		if p := webGitPreviewProblem(&gitpreviews.Problem{Code: code}); !strings.Contains(p.Detail, want) {
			t.Errorf("%s: %q", code, p.Detail)
		}
	}
}

// A customer sees the previews of its website and the password that opens
// them. Only an admin turns them on or off.
func TestWebsiteGitPreviewsAdmission(t *testing.T) {
	f, broker, site := filesFixture(t)
	runner := previewsFixture(t, "203.0.113.9", "")
	broker.options.GitPreviews, broker.options.ServerAddress = runner, "203.0.113.9"
	f.handler = New(broker.options)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "POST", sitePath(site, "git/connect"), gitForm(), adminCookie, adminCSRF); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "git/previews"), map[string]any{"on": true}, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatal(w.Code)
	}
	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	request := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		return remoteRequest(remote, method, path, body, cookie, csrf)
	}
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", request, site.AccountID)
	var seen WebsiteGit
	w := request("GET", sitePath(site, "git"), nil, cookie, "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &seen) != nil || !seen.Previews.On || seen.Previews.Password == "" {
		t.Fatalf("a customer's look: %d %s", w.Code, w.Body.String())
	}
	// An account the lost list knew is named to an admin, and only there.
	broker.mu.Lock()
	lost := broker.accounts[0]
	lost.ID, lost.Username, lost.Domain = strings.Repeat("d", 32), "pv01234567", "pr3-abcdef.203-0-113-9.sslip.io"
	broker.accounts = append(broker.accounts, lost)
	broker.mu.Unlock()
	for _, off := range []bool{false, true} {
		if off { // also when the list cannot be read at all
			broker.options.GitPreviews = nil
			f.handler = New(broker.options)
		}
		w = websiteRequest(f.handler, "GET", sitePath(site, "git"), nil, adminCookie, "")
		if json.Unmarshal(w.Body.Bytes(), &seen) != nil || !slices.Equal(seen.Previews.Unknown, []string{lost.Domain}) {
			t.Fatalf("an admin's look: %d %s", w.Code, w.Body.String())
		}
	}
	w = request("GET", sitePath(site, "git"), nil, cookie, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), lost.Domain) {
		t.Fatalf("a customer's look: %d %s", w.Code, w.Body.String())
	}
	for _, on := range []bool{true, false} {
		if w := request("POST", sitePath(site, "git/previews"), map[string]any{"on": on}, cookie, csrf); w.Code != 403 {
			t.Errorf("a customer turns previews %v: %d", on, w.Code)
		}
	}
	if !runner.Get(site.AccountID).On {
		t.Error("a customer turned previews off")
	}
}
