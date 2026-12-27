package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/wizard"
)

// containerBroker is an account service with one app in a container.
type containerBroker struct {
	*sitesBroker
	now    hostaccounts.Container
	lines  []hostaccounts.ContainerLogLine
	asked  []string
	set    *hostaccounts.ContainerInput
	change *hostaccounts.ContainerChange
	actor  string
	err    error
}

func (b *containerBroker) Container(_ context.Context, id string) (hostaccounts.Container, error) {
	b.now.AccountID = id
	return b.now, nil
}

func (b *containerBroker) ContainerLog(_ context.Context, id string) ([]hostaccounts.ContainerLogLine, error) {
	b.asked = append(b.asked, "log "+id)
	if !b.now.SetUp {
		return nil, hostaccounts.ErrNotFound
	}
	return b.lines, nil
}

func (b *containerBroker) SetContainer(_ context.Context, id string, in hostaccounts.ContainerInput, actor string) (hostaccounts.Container, error) {
	b.asked, b.set, b.actor = append(b.asked, "set "+id), &in, actor
	if b.err != nil {
		return hostaccounts.Container{}, b.err
	}
	b.now.SetUp, b.now.Revision, b.now.Image, b.now.Port, b.now.Command = true, b.now.Revision+1, in.Image, in.Port, in.Command
	b.now.EnvNames = nil
	for _, e := range in.Env {
		b.now.EnvNames = append(b.now.EnvNames, e.Name)
	}
	b.now.Status = hostaccounts.ContainerStatus{State: "running", Since: 1798375360, Listens: true, Ports: []int{in.Port}}
	return b.now, nil
}

func (b *containerBroker) ChangeContainer(_ context.Context, id string, in hostaccounts.ContainerChange, actor string) (hostaccounts.Container, error) {
	b.asked, b.change, b.actor = append(b.asked, in.Action+" "+id), &in, actor
	if b.err != nil {
		return hostaccounts.Container{}, b.err
	}
	b.now.Revision++
	switch in.Action {
	case "stop":
		b.now.Status = hostaccounts.ContainerStatus{State: "stopped"}
	case "start":
		b.now.Status = hostaccounts.ContainerStatus{State: "running"}
	case "remove":
		b.now = hostaccounts.Container{AccountID: id, Offered: b.now.Offered, Revision: b.now.Revision}
	}
	return b.now, nil
}

// containerFixture is the panel with a PHP website and a WordPress one.
func containerFixture(t *testing.T, change func(*Options)) (siteFixture, *containerBroker, Website, Website) {
	t.Helper()
	f, runner, broker, _, wordpress := actionsFixture(t)
	job, err := runner.Start(context.Background(), wizard.Input{Kind: wizard.KindPHP, Domain: "app.example", PHPVersion: "8.3"}, "local-operator")
	if err != nil {
		t.Fatal(err)
	}
	runner.Wait()
	done, _ := runner.Get(job.ID)
	if done.State != wizard.StateSucceeded {
		t.Fatalf("the PHP website: %+v", done)
	}
	c := &containerBroker{sitesBroker: broker, now: hostaccounts.Container{Offered: true}}
	o := Options{Operator: f.manager, Accounts: c, Wizard: runner, AllowedOrigins: []string{"http://127.0.0.1:8080"}}
	if change != nil {
		change(&o)
	}
	f.handler = New(o)
	broker.mu.Lock()
	account := broker.accounts[1]
	broker.mu.Unlock()
	return f, c, website(account, done, nil), wordpress
}

func containerForms(change map[string]any) map[string]any {
	form := map[string]any{"image": "node:24-alpine", "port": 3000, "command": `node "my server.mjs"`, "env": []map[string]string{{"name": "API_KEY", "value": "a very secret word"}}, "expected_revision": 0}
	for k, v := range change {
		form[k] = v
	}
	return form
}

func TestWebsiteContainer(t *testing.T) {
	f, broker, site, wordpress := containerFixture(t, nil)
	cookie, csrf := websiteSignIn(t, f)
	base := sitePath(site, "container")
	decode := func(w *httptest.ResponseRecorder) WebsiteContainer {
		t.Helper()
		var out WebsiteContainer
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("answer %d %s", w.Code, w.Body.String())
		}
		return out
	}
	post := func(path string, body any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", path, body, cookie, csrf)
	}
	if got := decode(websiteRequest(f.handler, "GET", base, nil, cookie, "")); got.SetUp || !got.Offered || !got.Editable || got.EnvNames == nil || got.Status.Ports == nil {
		t.Fatalf("a website without an app: %+v", got)
	}
	if w := websiteRequest(f.handler, "GET", base+"/log", nil, cookie, ""); w.Code != 404 || problemDetail(t, w) != containerNone {
		t.Fatalf("the log of no app: %d %s", w.Code, w.Body.String())
	}

	w := post(base, containerForms(nil))
	got := decode(w)
	if !got.SetUp || got.Revision != 1 || got.Image != "docker.io/library/node:24-alpine" || got.Port != 3000 || got.Command != `node "my server.mjs"` || !slices.Equal(got.EnvNames, []string{"API_KEY"}) || got.Status.State != "running" || got.Status.Since != "2026-12-27T12:42:40Z" {
		t.Fatalf("set up: %+v", got)
	}
	if !slices.Equal(broker.set.Command, []string{"node", "my server.mjs"}) || *broker.set.Env[0].Value != "a very secret word" || broker.actor == "" {
		t.Fatalf("the account service got %+v from %q", broker.set, broker.actor)
	}
	if strings.Contains(w.Body.String(), "secret word") {
		t.Fatal("the answer holds a variable's value")
	}
	// A name without a value keeps the one it has.
	decode(post(base, containerForms(map[string]any{"env": []map[string]string{{"name": "API_KEY"}}, "expected_revision": 1})))
	if broker.set.Env[0].Value != nil {
		t.Fatal("a value that was not sent was made up")
	}

	broker.lines = []hostaccounts.ContainerLogLine{{At: time.Unix(1798375360, 5e8), Text: "listening"}}
	var log WebsiteContainerLog
	if w := websiteRequest(f.handler, "GET", base+"/log", nil, cookie, ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &log) != nil || len(log.Lines) != 1 || log.Lines[0] != (WebsiteContainerLine{At: "2026-12-27T12:42:40Z", Text: "listening"}) {
		t.Fatalf("log %d %s", w.Code, w.Body.String())
	}

	revision := uint64(2)
	for _, action := range []string{"stop", "start", "newest", "remove"} {
		got = decode(post(base+"/"+action, map[string]any{"expected_revision": revision}))
		revision++
		if broker.change.Action != action || got.Revision != revision {
			t.Fatalf("%s: asked %+v, got %+v", action, broker.change, got)
		}
	}
	if got.SetUp {
		t.Fatalf("after Back to PHP: %+v", got)
	}

	if w := post(sitePath(wordpress, "container"), containerForms(map[string]any{"expected_revision": revision})); w.Code != 409 || problemDetail(t, w) != containerWordPress {
		t.Fatalf("on a WordPress website: %d %s", w.Code, w.Body.String())
	}
}

func TestWebsiteContainerRefusals(t *testing.T) {
	f, broker, site, _ := containerFixture(t, nil)
	cookie, csrf := websiteSignIn(t, f)
	base := sitePath(site, "container")
	refused := func(name string, path string, body any, status int, detail string) {
		t.Helper()
		asked := len(broker.asked)
		w := websiteRequest(f.handler, "POST", path, body, cookie, csrf)
		if w.Code != status || !strings.Contains(w.Body.String(), detail) {
			t.Errorf("%s: %d %s, want %d with %q", name, w.Code, w.Body.String(), status, detail)
		}
		if strings.Contains(w.Body.String(), "secret word") {
			t.Errorf("%s: the answer repeats a variable's value: %s", name, w.Body.String())
		}
		if len(broker.asked) != asked {
			t.Errorf("%s reached the account service: %v", name, broker.asked[asked:])
		}
	}
	env := func(rows ...any) map[string]any {
		return containerForms(map[string]any{"env": rows})
	}
	row := func(name, value string) map[string]string {
		return map[string]string{"name": name, "value": value}
	}
	refused("no tag", base, containerForms(map[string]any{"image": "node"}), 422, "Add the version")
	refused("another registry", base, containerForms(map[string]any{"image": "registry.example.com/a:1"}), 422, "docker.io, ghcr.io or quay.io")
	refused("port 0", base, containerForms(map[string]any{"port": 0}), 422, "body.port")
	refused("an open quote", base, containerForms(map[string]any{"command": `node "x`}), 422, "body.command")
	refused("a bad name", base, env(row("a-b", "secret word")), 422, "body.env[0]")
	refused("two lines", base, env(row("A", "secret word\nB=1")), 422, "one line of text")
	refused("PORT", base, env(row("PORT", "secret word")), 422, "PORT from the port above")
	refused("a name twice", base, env(row("A", "secret word"), row("A", "2")), 422, "in the list twice")
	refused("a new name without a value", base, env(map[string]string{"name": "NEW"}), 422, "Enter a value for NEW")
	for name, rows := range map[string]string{
		"a number":     `[{"name":"A","value":5}]`,
		"another key":  `[{"name":"A","value":"secret word","x":"y"}]`,
		"another case": `[{"name":"A","Value":"secret word"}]`,
		"no name":      `[{"value":"secret word"}]`,
		"no object":    `["secret word"]`,
		"too many":     "[" + strings.Repeat(`{"name":"A","value":"secret word"},`, 64) + `{"name":"A"}]`,
	} {
		refused("env with "+name, base, `{"image":"node:24","port":3000,"command":"","expected_revision":0,"env":`+rows+`}`, 422, containerEnvShape)
	}
	refused("a command that is a list", base, containerForms(map[string]any{"command": []string{"node"}}), 422, "command must be text")
	refused("another revision", base, containerForms(map[string]any{"expected_revision": 4}), 409, containerStale)
	refused("stop without an app", base+"/stop", map[string]any{"expected_revision": 0}, 409, containerNone)
	refused("a word too many", base+"/stop", map[string]any{"expected_revision": 0, "force": true}, 422, "Send only expected_revision")

	broker.now.Offered = false
	refused("not turned on", base, containerForms(nil), 409, containerOff)
	broker.now = hostaccounts.Container{Offered: true, SetUp: true, Revision: 1, Working: "set", WorkingImage: "docker.io/library/node:24-alpine"}
	refused("while a change runs", base+"/stop", map[string]any{"expected_revision": 1}, 409, containerWorking)
	broker.now.Working, broker.now.Status.State = "", "running"
	refused("start while it runs", base+"/start", map[string]any{"expected_revision": 1}, 409, containerRunning)
	broker.now.Status.State = "stopped"
	refused("stop while it is stopped", base+"/stop", map[string]any{"expected_revision": 1}, 409, containerStopped)
	// Neither holds for a change that is half done, or for an app that the
	// server does not start any more: both can be asked for again.
	broker.now.Unfinished = "stop"
	if w := websiteRequest(f.handler, "POST", base+"/stop", map[string]any{"expected_revision": 1}, cookie, csrf); w.Code != 200 {
		t.Errorf("a stop that is half done, again: %d %s", w.Code, w.Body.String())
	}
	broker.now = hostaccounts.Container{Offered: true, SetUp: true, Revision: 1, Status: hostaccounts.ContainerStatus{State: "given_up"}}
	if w := websiteRequest(f.handler, "POST", base+"/start", map[string]any{"expected_revision": 1}, cookie, csrf); w.Code != 200 {
		t.Errorf("a start of an app that ended too often: %d %s", w.Code, w.Body.String())
	}
	broker.mu.Lock()
	broker.accounts[1].State = "suspended"
	broker.mu.Unlock()
	refused("suspended", base+"/start", map[string]any{"expected_revision": 1}, 409, containerNotActive)
}

// Each failure says what happened, what the website shows now, and what to
// do next; what Podman or the app said is a technical detail.
func TestWebsiteContainerExplainsFailures(t *testing.T) {
	f, broker, site, _ := containerFixture(t, nil)
	cookie, csrf := websiteSignIn(t, f)
	base := sitePath(site, "container")
	seen := map[string]bool{}
	for step, want := range map[string]string{
		hostaccounts.StepImageMissing:  "docker.io has no image docker.io/library/node:24-alpine",
		hostaccounts.StepImageLimit:    "counts the downloads",
		hostaccounts.StepImageMachine:  "processor",
		hostaccounts.StepImageDownload: "could not be downloaded",
		hostaccounts.StepDiskFull:      "Raise the website's disk limit",
		hostaccounts.StepTime:          "10 minutes",
		hostaccounts.StepStart:         "Check the command",
		hostaccounts.StepEnded:         "ended again by itself",
		hostaccounts.StepPort:          "nothing in it listens on port 3000",
		hostaccounts.StepFolders:       "app-data and .sifruno-container could not be made",
		hostaccounts.StepWeb:           "openlitespeed -t",
	} {
		broker.err = &hostaccounts.ContainerError{Step: step, Detail: "first line\nsecond line"}
		w := websiteRequest(f.handler, "POST", base, containerForms(nil), cookie, csrf)
		p := problemOf(t, w)
		if w.Code != 422 || !strings.Contains(p.Detail, want) || !strings.Contains(p.Detail, "The website still shows its own files.") || seen[p.Detail] {
			t.Errorf("%s: %d %s", step, w.Code, p.Detail)
		}
		if n := len(p.Errors); n != 3 || p.Errors[2].Message != "second line" {
			t.Errorf("%s: technical details %+v", step, p.Errors)
		}
		seen[p.Detail] = true
	}
	broker.err = &hostaccounts.ContainerError{Step: hostaccounts.StepPort, Ports: []int{8080}}
	if w := websiteRequest(f.handler, "POST", base, containerForms(nil), cookie, csrf); !strings.Contains(problemOf(t, w).Detail, "It listens on port 8080. Enter that port") {
		t.Errorf("the port it does listen on: %s", w.Body.String())
	}
	broker.now = hostaccounts.Container{Offered: true, SetUp: true, Revision: 3, Image: "docker.io/library/node:24-alpine", Port: 3000}
	// Each says how things are now: an app that does not run is not shown.
	for _, c := range []struct{ action, state, stays string }{
		{"", "running", "The website still shows the app as it was before."},
		{"", "stopped", "The app stays stopped, with the settings it had."},
		{"", "given_up", "The app keeps the settings it had."},
		{"/start", "stopped", "The app stays stopped."},
		{"/newest", "running", "The website still shows the app with the image it had."},
		{"/newest", "stopped", "The app keeps the image it had, and stays stopped."},
		{"/newest", "failing", "The app keeps the image it had."},
		{"/remove", "running", "The website still shows the app."},
		{"/remove", "stopped", "The app is still set up."},
	} {
		broker.now.Status.State, broker.err = c.state, &hostaccounts.ContainerError{Step: hostaccounts.StepEnded}
		body := map[string]any{"expected_revision": 3}
		if c.action == "" {
			body = containerForms(body)
		}
		if w := websiteRequest(f.handler, "POST", base+c.action, body, cookie, csrf); w.Code != 422 || !strings.Contains(problemOf(t, w).Detail, " "+c.stays+" ") || c.state != "running" && strings.Contains(problemOf(t, w).Detail, "still shows") {
			t.Errorf("%s of a %s app: %d %s", c.action, c.state, w.Code, w.Body.String())
		}
	}
	broker.now.Status.State = "running"
	for step, want := range map[string]struct {
		status int
		detail string
	}{
		hostaccounts.StepLeft:       {409, containerLeft + " The website still shows the app as it was before."},
		hostaccounts.StepUnfinished: {503, containerUnfinished},
	} {
		broker.err = &hostaccounts.ContainerError{Step: step}
		if w := websiteRequest(f.handler, "POST", base, containerForms(map[string]any{"expected_revision": 3}), cookie, csrf); w.Code != want.status || problemDetail(t, w) != want.detail {
			t.Errorf("%s: %d %s", step, w.Code, w.Body.String())
		}
	}
	for err, want := range map[error]struct {
		status int
		detail string
	}{
		hostaccounts.ErrContainersOff: {409, containerOff},
		hostaccounts.ErrUnavailable:   {503, containerNoAnswer},
		hostaccounts.ErrConflict:      {409, websiteBusy},
		hostaccounts.ErrRecovery:      {503, websiteRecovery},
	} {
		broker.err = err
		if w := websiteRequest(f.handler, "POST", base, containerForms(map[string]any{"expected_revision": 3}), cookie, csrf); w.Code != want.status || problemDetail(t, w) != want.detail {
			t.Errorf("%v: %d %s", err, w.Code, w.Body.String())
		}
	}
}

// Only an admin changes an app. Its customer sees how it is and its log, but
// not the command or the names of its variables; anyone else, nothing.
func TestWebsiteContainerAdmission(t *testing.T) {
	f, broker, site, other := containerFixture(t, nil)
	broker.now = hostaccounts.Container{Offered: true, SetUp: true, Revision: 1, Image: "docker.io/library/node:24-alpine", Port: 3000, Command: []string{"node", "private-word"}, EnvNames: []string{"PRIVATE_NAME"}, Status: hostaccounts.ContainerStatus{State: "running"}}
	base := sitePath(site, "container")
	if w := websiteRequest(f.handler, "GET", base, nil, nil, ""); w.Code != 401 {
		t.Fatalf("without a session: %d", w.Code)
	}
	adminCookie, adminCSRF := websiteSignIn(t, f)
	stop := map[string]any{"expected_revision": 1}
	if w := websiteRequest(f.handler, "POST", base+"/stop", stop, adminCookie, ""); w.Code != 403 {
		t.Fatalf("without the CSRF token: %d", w.Code)
	}
	for _, r := range [][2]string{{"PUT", base}, {"DELETE", base}, {"POST", base + "/log"}, {"POST", base + "/other"}} {
		if w := websiteRequest(f.handler, r[0], r[1], map[string]any{}, adminCookie, adminCSRF); w.Code != 405 {
			t.Errorf("%s %s: %d", r[0], r[1], w.Code)
		}
	}
	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	request := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		return remoteRequest(remote, method, path, body, cookie, csrf)
	}
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", request, site.AccountID)
	w := request("GET", base, nil, cookie, "")
	var got WebsiteContainer
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Editable || got.Image == "" || got.Status.State != "running" {
		t.Fatalf("its customer: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "private-word") || strings.Contains(w.Body.String(), "PRIVATE_NAME") {
		t.Errorf("a customer reads the command or a variable's name: %s", w.Body.String())
	}
	if w := request("GET", base+"/log", nil, cookie, ""); w.Code != 200 {
		t.Errorf("its customer's log: %d %s", w.Code, w.Body.String())
	}
	asked := len(broker.asked)
	if w := request("GET", sitePath(other, "container"), nil, cookie, ""); w.Code != 404 {
		t.Errorf("another website: %d", w.Code)
	}
	if w := request("GET", sitePath(other, "container/log"), nil, cookie, ""); w.Code != 404 {
		t.Errorf("another website's log: %d", w.Code)
	}
	for _, rest := range []string{"", "/start", "/stop", "/newest", "/remove"} {
		if w := request("POST", base+rest, stop, cookie, csrf); w.Code != 403 {
			t.Errorf("a customer's %q: %d %s", rest, w.Code, w.Body.String())
		}
	}
	w = websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "Billing", "expires_in_days": 30}, adminCookie, adminCSRF)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil {
		t.Fatalf("token: %d", w.Code)
	}
	for _, r := range [][2]string{{"GET", base}, {"GET", base + "/log"}, {"POST", base}, {"POST", base + "/stop"}} {
		if w := rawRequest(f.handler, r[0], r[1], "application/json", strings.NewReader("{}"), 2, nil, "", created.Token); w.Code != 403 || problemError(t, w) != "token_not_allowed" {
			t.Errorf("a token's %s %s: %d %s", r[0], r[1], w.Code, w.Body.String())
		}
	}
	if len(broker.asked) != asked {
		t.Errorf("a refused request reached the account service: %v", broker.asked[asked:])
	}
}

// The record of changes names the change and the website, and nothing of
// the form.
func TestWebsiteContainerIsRecorded(t *testing.T) {
	store := openActivity(t, filepath.Join(realTempDir(t), "activity"))
	f, broker, site, _ := containerFixture(t, func(o *Options) { o.Activity = store })
	cookie, csrf := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "POST", sitePath(site, "container"), containerForms(nil), cookie, csrf); w.Code != 200 {
		t.Fatalf("set: %d", w.Code)
	}
	broker.err = &hostaccounts.ContainerError{Step: hostaccounts.StepEnded, Detail: "API_KEY a very secret word"}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "container/newest"), map[string]any{"expected_revision": 1}, cookie, csrf); w.Code != 422 {
		t.Fatalf("newest: %d", w.Code)
	}
	entries := activityFixture{store: store}.recorded(t)
	if len(entries) != 2 || entries[1].Operation != "set-website-container" || entries[1].Status != 200 || entries[1].IDs["domain"] != "app.example" || entries[0].Operation != "newest-website-container" || entries[0].Status != 422 {
		t.Fatalf("recorded %+v", entries)
	}
	if raw, _ := json.Marshal(entries); strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "API_KEY") {
		t.Fatalf("the record holds a variable: %s", raw)
	}
}

func TestWebsiteContainerWaits(t *testing.T) {
	base := "/api/v1/websites/sites/" + strings.Repeat("a", 32) + "/container"
	for _, rest := range []string{"", "/start", "/stop", "/newest", "/remove"} {
		if got := containerRouteWait(httptest.NewRequest("POST", base+rest, nil)); got <= hostaccounts.ContainerTime {
			t.Errorf("%q waits %v, less than the account service may take", rest, got)
		}
	}
	if containerRouteWait(httptest.NewRequest("GET", base, nil)) != 0 || containerRouteWait(httptest.NewRequest("POST", base+"/log", nil)) != 0 {
		t.Error("a read is taken for a change")
	}
}
