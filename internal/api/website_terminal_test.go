package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/siteterminal"
	"sifruno/internal/termwire"
)

// echoShell shows what is typed, ends when it is typed "bye", and does not take
// "too much". It shows a Resume too.
type echoShell struct {
	show chan []byte
	over chan struct{}
	once sync.Once
}

func (s *echoShell) Next() ([]byte, termwire.End, error) {
	select {
	case b := <-s.show:
		switch string(b) {
		case "bye":
			return nil, termwire.End{Reason: hostaccounts.TerminalExited, Status: 7}, io.EOF
		case "too much":
			return nil, termwire.End{}, hostaccounts.ErrTerminalDropped
		}
		return b, termwire.End{}, nil
	case <-s.over:
		return nil, termwire.End{}, hostaccounts.ErrUnavailable
	}
}
func (s *echoShell) Type(p []byte) error {
	select {
	case s.show <- bytes.Clone(p):
	case <-s.over:
	}
	return nil
}
func (s *echoShell) Resume() error         { return s.Type([]byte("resumed ")) }
func (s *echoShell) Resize(int, int) error { return nil }
func (s *echoShell) Close() error          { s.once.Do(func() { close(s.over) }); return nil }

// terminalBroker opens echo shells.
type terminalBroker struct {
	mu     sync.Mutex
	opened []string
	err    error
	last   *echoShell
}

func (b *terminalBroker) OpenTerminal(_ context.Context, id string, in hostaccounts.TerminalInput, actor string) (hostaccounts.Terminal, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return nil, b.err
	}
	b.opened = append(b.opened, id+" "+actor)
	b.last = &echoShell{show: make(chan []byte, 64), over: make(chan struct{})}
	return b.last, nil
}

func (b *terminalBroker) count() int { b.mu.Lock(); defer b.mu.Unlock(); return len(b.opened) }

type terminalFixture struct {
	activityFixture
	broker *terminalBroker
	hub    *siteterminal.Hub
	state  string
}

// newTerminalFixture is a panel with one website, terminals turned off.
func newTerminalFixture(t *testing.T, origins ...string) terminalFixture {
	t.Helper()
	a := newActivityFixture(t)
	f := terminalFixture{activityFixture: a, broker: &terminalBroker{}, state: filepath.Join(realTempDir(t), "terminals")}
	var err error
	if f.hub, err = siteterminal.Open(siteterminal.Config{Dir: f.state, Terminals: f.broker, Live: a.manager.AdminSessionLives, Ended: RecordTerminalEnd(a.store)}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.hub.Stop)
	f.options.Terminals = f.hub
	f.options.AllowedOrigins = append(f.options.AllowedOrigins, origins...)
	f.handler = New(f.options)
	return f
}

func (f terminalFixture) path(rest string) string { return sitePath(f.site, "terminals") + rest }

func (f terminalFixture) turn(t *testing.T, on bool, revision int, cookie *http.Cookie, csrf string) {
	t.Helper()
	w := websiteRequest(f.handler, "POST", terminalSettingPath, map[string]any{"on": on, "expected_revision": revision}, cookie, csrf)
	var got TerminalSetting
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.On != on || got.Open != 0 {
		t.Fatalf("turn on=%v: %d %s", on, w.Code, w.Body.String())
	}
}

func typed(sequence int, data string) map[string]any {
	return map[string]any{"sequence": sequence, "data": base64.StdEncoding.EncodeToString([]byte(data)), "pressed": true, "resume": false, "columns": 0, "rows": 0}
}

// but is a body with one field changed.
func but(body map[string]any, field string, value any) map[string]any {
	body[field] = value
	return body
}

var terminalSize = map[string]any{"columns": 80, "rows": 24}

// page is a browser with a terminal: requests over a real connection.
type page struct {
	t      *testing.T
	client *http.Client
	origin string
	cookie *http.Cookie
	csrf   string
}

func (p page) send(method, path string, body any) *http.Response {
	p.t.Helper()
	var text []byte
	if body != nil {
		text, _ = json.Marshal(body)
	}
	r, err := http.NewRequest(method, p.origin+path, bytes.NewReader(text))
	if err != nil {
		p.t.Fatal(err)
	}
	r.AddCookie(p.cookie)
	if method != "GET" {
		r.Header.Set("Origin", p.origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", p.csrf)
	}
	response, err := p.client.Do(r)
	if err != nil {
		p.t.Fatal(err)
	}
	return response
}

func (p page) do(method, path string, body any, want int) []byte {
	p.t.Helper()
	response := p.send(method, path, body)
	defer response.Body.Close()
	out, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != want {
		p.t.Fatalf("%s %s: %d %s %v, want %d", method, path, response.StatusCode, out, err, want)
	}
	return out
}

func (p page) open(f terminalFixture) string {
	p.t.Helper()
	var opened TerminalOpened
	if json.Unmarshal(p.do("POST", f.path(""), terminalSize, 200), &opened) != nil || len(opened.ID) != 32 {
		p.t.Fatal("no terminal ID")
	}
	return opened.ID
}

// output is the stream of an open terminal.
type output struct {
	t        *testing.T
	response *http.Response
	frames   *termwire.Reader
}

func (p page) read(f terminalFixture, id string) output {
	p.t.Helper()
	response := p.send("GET", f.path("/"+id+"/output"), nil)
	p.t.Cleanup(func() { response.Body.Close() })
	if response.StatusCode != 200 || response.Header.Get("Content-Type") != "application/octet-stream" || response.Header.Get("Content-Encoding") != "" || response.Header.Get("Cache-Control") != "no-store" {
		p.t.Fatalf("output: %d %v", response.StatusCode, response.Header)
	}
	return output{p.t, response, termwire.NewReader(response.Body, termwire.Alive, termwire.Shown, termwire.Dropped, termwire.Ended, termwire.Quiet)}
}

// want reads up to the text, and end up to the terminal's end.
func (o output) want(text string) {
	o.t.Helper()
	got := ""
	for !strings.Contains(got, text) {
		kind, content, err := o.frames.Next()
		if err != nil || kind == termwire.Ended {
			o.t.Fatalf("after %q: kind %d, %q, %v; want %q", got, kind, content, err, text)
		}
		if kind == termwire.Shown {
			got += string(content)
		}
	}
}

// dropped reads up to the word that a program did not take what was typed.
func (o output) dropped() {
	o.t.Helper()
	for {
		switch kind, content, err := o.frames.Next(); {
		case err != nil || kind == termwire.Ended || len(content) != 0:
			o.t.Fatalf("kind %d, %q, %v; want a drop", kind, content, err)
		case kind == termwire.Dropped:
			return
		}
	}
}

func (o output) end() termwire.End {
	o.t.Helper()
	for {
		kind, content, err := o.frames.Next()
		if err != nil {
			o.t.Fatalf("no reason at the end: %v", err)
		}
		if kind == termwire.Ended {
			end, ok := termwire.DecodeEnd(content)
			if _, _, err := o.frames.Next(); !ok || !errors.Is(err, io.EOF) {
				o.t.Fatalf("the end %q is not the last: %v", content, err)
			}
			return end
		}
	}
}

// TestTerminalStreamsPastTheListenersLimits types and reads over real
// connections of each kind, longer than a listener gives other requests.
func TestTerminalStreamsPastTheListenersLimits(t *testing.T) {
	const limit = 300 * time.Millisecond
	for _, c := range []struct {
		name     string
		tls, two bool
	}{{name: "HTTP/1.1 on loopback"}, {name: "HTTPS, HTTP/1.1", tls: true}, {name: "HTTPS, HTTP/2", tls: true, two: true}} {
		t.Run(c.name, func(t *testing.T) {
			server := httptest.NewUnstartedServer(nil)
			server.Config.ReadHeaderTimeout, server.Config.ReadTimeout, server.Config.WriteTimeout, server.Config.IdleTimeout = limit, limit, limit, limit
			address := server.Listener.Addr().String()
			f := newTerminalFixture(t, "http://"+address)
			server.Config.Handler, server.EnableHTTP2 = f.handler, c.two
			admin, csrf := websiteSignIn(t, f.siteFixture)
			f.turn(t, true, 0, admin, csrf)
			p := page{t: t, client: http.DefaultClient, origin: "http://" + address, cookie: admin, csrf: csrf}
			if c.tls {
				remote := operator.Remote(f.handler, []string{"panel.example.test"})
				server.Config.Handler = remote
				server.StartTLS()
				p.cookie, p.csrf = remoteAdminSignIn(t, f.siteFixture, remote)
				p.origin = remoteOrigin
				roots := x509.NewCertPool()
				roots.AddCert(server.Certificate())
				transport := &http.Transport{ForceAttemptHTTP2: c.two, TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "example.com"},
					DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
						return new(net.Dialer).DialContext(ctx, "tcp", address)
					}}
				defer transport.CloseIdleConnections()
				p.client = &http.Client{Transport: transport}
			} else {
				server.Start()
			}
			defer server.Close()

			id := p.open(f)
			o := p.read(f, id)
			if major := o.response.ProtoMajor; (major == 2) != c.two {
				t.Fatalf("spoke HTTP/%d", major)
			}
			for i := 1; i <= 4; i++ {
				time.Sleep(limit * 6 / 10)
				text := "still here " + string(rune('0'+i))
				p.do("POST", f.path("/"+id+"/input"), typed(i, text), 204)
				o.want(text)
			}
			// The last input's answer was lost: the same again types nothing.
			p.do("POST", f.path("/"+id+"/input"), typed(4, "still here 4"), 204)
			p.do("POST", f.path("/"+id+"/input"), typed(6, "x"), 409)
			// A program that takes nothing: the page is told, and says when what
			// it types is new again.
			p.do("POST", f.path("/"+id+"/input"), typed(5, "too much"), 204)
			o.dropped()
			p.do("POST", f.path("/"+id+"/input"), but(typed(6, "after it"), "resume", true), 204)
			o.want("resumed after it")
			p.do("POST", f.path("/"+id+"/input"), typed(7, "bye"), 204)
			if end := o.end(); end != (termwire.End{Reason: "exited", Status: 7}) {
				t.Fatalf("ended with %+v", end)
			}
			p.do("POST", f.path("/"+id+"/input"), typed(8, "x"), 404)

			// A page that goes away ends its terminal.
			id = p.open(f)
			o = p.read(f, id)
			o.response.Body.Close()
			for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				if _, open, _ := f.hub.Setting(); open == 0 {
					break
				}
				if time.Now().After(end) {
					t.Fatal("the terminal outlived its page")
				}
			}
		})
	}
}

// TestTerminalInputReachesTheHubWhole: what a person pressed keeps the terminal
// open, so a mark that got lost here would end it while someone types.
func TestTerminalInputReachesTheHubWhole(t *testing.T) {
	for _, c := range []struct {
		body TerminalInputBody
		want siteterminal.Input
	}{
		{TerminalInputBody{Sequence: 7, Data: "bHM=", Pressed: true, Columns: 90, Rows: 20}, siteterminal.Input{Sequence: 7, Data: []byte("ls"), Pressed: true, Columns: 90, Rows: 20}},
		{TerminalInputBody{Sequence: 8, Resume: true}, siteterminal.Input{Sequence: 8, Data: []byte{}, Resume: true}},
	} {
		if got, err := terminalInput(c.body); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v became %+v, %v", c.body, got, err)
		}
	}
}

// TestTerminalIsForAnAdminsOwnSignIn: nobody else reaches any of its routes,
// and nothing opens for them.
func TestTerminalIsForAnAdminsOwnSignIn(t *testing.T) {
	f := newTerminalFixture(t)
	admin, csrf := websiteSignIn(t, f.siteFixture)
	f.turn(t, true, 0, admin, csrf)
	token := createToken(t, f.handler, admin, csrf, "Billing")
	customer, customerCSRF := customerSession(t, f.siteFixture, admin, csrf, "bakery", loopback(f.siteFixture), f.site.AccountID)
	var opened TerminalOpened
	if w := websiteRequest(f.handler, "POST", f.path(""), terminalSize, admin, csrf); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &opened) != nil {
		t.Fatalf("open: %d %s", w.Code, w.Body.String())
	}
	shell := f.broker.last
	routes := []struct {
		method, path string
		body         any
	}{
		{"GET", terminalSettingPath, nil}, {"POST", terminalSettingPath, map[string]any{"on": false, "expected_revision": 1}}, {"POST", f.path(""), terminalSize},
		{"GET", f.path("/" + opened.ID + "/output"), nil}, {"POST", f.path("/" + opened.ID + "/input"), typed(1, "rm -r .\r")}, {"POST", f.path("/" + opened.ID + "/close"), struct{}{}},
	}
	second, secondCSRF := websiteSignIn(t, f.siteFixture)
	refused := func(who string, status int, code string, request func(method, path string, body any) *httptest.ResponseRecorder) {
		t.Helper()
		for _, r := range routes {
			if w := request(r.method, r.path, r.body); w.Code != status || problem(w) != code {
				t.Fatalf("%s: %s %s: %d %s", who, r.method, r.path, w.Code, w.Body.String())
			}
		}
	}
	as := func(cookie *http.Cookie, csrf string) func(string, string, any) *httptest.ResponseRecorder {
		return func(method, path string, body any) *httptest.ResponseRecorder {
			return websiteRequest(f.handler, method, path, body, cookie, csrf)
		}
	}
	refused("nobody", 401, "unauthorized", as(nil, ""))
	refused("a customer", 403, "customer_not_allowed", as(customer, customerCSRF))
	for _, network := range []bool{false, true} {
		h := f.handler
		if network {
			h = operator.Remote(f.handler, []string{"panel.example.test"})
		}
		refused("a token", 403, "token_not_allowed", func(method, path string, body any) *httptest.ResponseRecorder {
			return clientRequest(h, network, method, path, token.Token, body)
		})
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "bakery"}, second, secondCSRF); w.Code != 200 {
		t.Fatalf("view as: %d", w.Code)
	}
	refused("an admin viewing as a customer", 403, "customer_not_allowed", as(second, secondCSRF))
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as/end", struct{}{}, second, secondCSRF); w.Code != 200 {
		t.Fatalf("back: %d", w.Code)
	}

	// Without the CSRF header, and from another origin.
	for _, r := range routes {
		if r.method == "GET" {
			continue
		}
		if w := websiteRequest(f.handler, r.method, r.path, r.body, admin, ""); w.Code != 403 || problem(w) != "csrf_invalid" {
			t.Fatalf("%s without CSRF: %d %s", r.path, w.Code, w.Body.String())
		}
		text, _ := json.Marshal(r.body)
		q := httptest.NewRequest(r.method, "http://127.0.0.1:8080"+r.path, bytes.NewReader(text))
		q.RemoteAddr = "127.0.0.1:14000"
		q.Header.Set("Origin", "http://evil.example")
		q.Header.Set("Content-Type", "application/json")
		q.Header.Set("X-CSRF-Token", csrf)
		q.AddCookie(admin)
		w := httptest.NewRecorder()
		if f.handler.ServeHTTP(w, q); w.Code != 403 {
			t.Fatalf("%s from another origin: %d", r.path, w.Code)
		}
	}

	// The same admin in another sign-in: an open terminal is not there.
	for _, r := range routes[3:] {
		if w := websiteRequest(f.handler, r.method, r.path, r.body, second, secondCSRF); w.Code != 404 || !strings.Contains(w.Body.String(), "another sign-in opened it") {
			t.Fatalf("another sign-in: %s %s: %d %s", r.method, r.path, w.Code, w.Body.String())
		}
	}
	// And not on another website.
	other := strings.Replace(f.path("/"+opened.ID+"/input"), f.site.AccountID, strings.Repeat("b", 32), 1)
	if w := websiteRequest(f.handler, "POST", other, typed(1, "x"), admin, csrf); w.Code != 404 {
		t.Fatalf("on another website: %d", w.Code)
	}
	select {
	case got := <-shell.show:
		t.Fatalf("a refused request typed %q", got)
	case <-shell.over:
		t.Fatal("a refused request ended the terminal")
	default:
	}
	if n := f.broker.count(); n != 1 {
		t.Fatalf("%d shells were started", n)
	}
	// Signing out ends it.
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/logout", struct{}{}, admin, csrf); w.Code >= 300 {
		t.Fatalf("sign out: %d", w.Code)
	}
	select {
	case <-shell.over:
	case <-time.After(5 * time.Second):
		t.Fatal("the terminal outlived its sign-in")
	}
	// The API description: each route needs a session, never a token.
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string                `json:"operationId"`
			Security    []map[string][]string `json:"security"`
		}
	}
	if json.Unmarshal(websiteRequest(f.handler, "GET", "/openapi.json", nil, second, "").Body.Bytes(), &spec) != nil {
		t.Fatal("invalid OpenAPI")
	}
	n := 0
	for path, methods := range spec.Paths {
		if !strings.Contains(path, "/terminals") {
			continue
		}
		for method, op := range methods {
			n++
			if op.OperationID == "" || len(op.Security) != 1 || slices.Contains(mapKeys(op.Security[0]), "apiToken") {
				t.Fatalf("%s %s in OpenAPI: %+v", method, path, op)
			}
		}
	}
	if n != len(routes) {
		t.Fatalf("%d terminal routes in OpenAPI, want %d", n, len(routes))
	}
}

func TestTerminalSaysWhyItDoesNotOpen(t *testing.T) {
	f := newTerminalFixture(t)
	admin, csrf := websiteSignIn(t, f.siteFixture)
	open := func(what string, status int, detail string) {
		t.Helper()
		if w := websiteRequest(f.handler, "POST", f.path(""), terminalSize, admin, csrf); w.Code != status || problemOf(t, w).Detail != detail {
			t.Fatalf("%s: %d %s", what, w.Code, w.Body.String())
		}
	}
	open("never turned on", 409, terminalOff)
	if f.broker.count() != 0 {
		t.Fatal("a shell was started while terminals are off")
	}
	f.turn(t, true, 0, admin, csrf)
	for err, want := range map[error]struct {
		status int
		detail string
	}{
		hostaccounts.ErrTerminalLimit: {409, terminalLimit}, hostaccounts.ErrConflict: {409, terminalBusy}, hostaccounts.ErrNotFound: {404, websiteNotFound},
		hostaccounts.ErrRecovery: {503, filesNeedsCheck}, hostaccounts.ErrUnavailable: {503, terminalNoAnswer}, hostaccounts.ErrInvalid: {503, terminalNoAnswer},
	} {
		f.broker.err = err
		open(err.Error(), want.status, want.detail)
	}
	f.broker.err = nil
	for _, size := range []map[string]any{{"columns": 1, "rows": 24}, {"columns": 80, "rows": 501}, {"columns": 1001, "rows": 24}, {}} {
		if w := websiteRequest(f.handler, "POST", f.path(""), size, admin, csrf); w.Code != 422 || problemOf(t, w).Detail != terminalBadSize {
			t.Fatalf("%v: %d %s", size, w.Code, w.Body.String())
		}
	}
	for name, body := range map[string]any{"another field": map[string]any{"columns": 80, "rows": 24, "command": "/bin/sh"}, "a user": map[string]any{"columns": 80, "rows": 24, "user": "root"}, "text": map[string]any{"columns": "80", "rows": 24}} {
		if w := websiteRequest(f.handler, "POST", f.path(""), body, admin, csrf); w.Code != 422 {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	for range siteterminal.PerSignIn {
		if w := websiteRequest(f.handler, "POST", f.path(""), terminalSize, admin, csrf); w.Code != 200 {
			t.Fatalf("open: %d %s", w.Code, w.Body.String())
		}
	}
	open("too many in one sign-in", 409, terminalMany)
	if w := websiteRequest(f.handler, "GET", terminalSettingPath, nil, admin, ""); !strings.Contains(w.Body.String(), `"open":4`) {
		t.Fatalf("the setting: %s", w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", terminalSettingPath, map[string]any{"on": false, "expected_revision": 0}, admin, csrf); w.Code != 409 || problemOf(t, w).Detail != terminalStale {
		t.Fatalf("an old page's save: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", terminalSettingPath, map[string]any{"on": false}, admin, csrf); w.Code != 422 || problemOf(t, w).Detail != terminalNoRevision {
		t.Fatalf("a save without a revision: %d %s", w.Code, w.Body.String())
	}
	f.turn(t, false, 1, admin, csrf)
	open("turned off again", 409, terminalOff)
	f.turn(t, true, 2, admin, csrf)
	b := f.options.Accounts.(*sitesBroker)
	b.mu.Lock()
	b.accounts[0].State = "suspended"
	b.mu.Unlock()
	open("suspended", 409, terminalSuspended)
	if err := os.WriteFile(f.hub.Path(), []byte("not the setting"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := websiteRequest(f.handler, "GET", terminalSettingPath, nil, admin, ""); w.Code != 503 || !strings.Contains(problemOf(t, w).Detail, "is damaged, so no terminal opens") {
		t.Fatalf("a damaged setting: %d %s", w.Code, w.Body.String())
	}

	f.options.Terminals = nil
	f.handler = New(f.options)
	if w := websiteRequest(f.handler, "GET", terminalSettingPath, nil, admin, ""); w.Code != 503 || problemOf(t, w).Detail != terminalNotSetUp {
		t.Fatalf("not set up: %d %s", w.Code, w.Body.String())
	}
}

// TestTerminalKeepsNothingTyped: Activity says who opened a terminal, where,
// and why it ended. A made-up secret that is typed, shown, and sent in requests
// that are refused is in no file, answer or line of the panel's.
func TestTerminalKeepsNothingTyped(t *testing.T) {
	// The panel writes its log lines to the standard error.
	log, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	stderr, stdout := os.Stderr, os.Stdout
	os.Stderr, os.Stdout = log, log
	defer func() { os.Stderr, os.Stdout = stderr, stdout }()

	server := httptest.NewUnstartedServer(nil)
	address := server.Listener.Addr().String()
	f := newTerminalFixture(t, "http://"+address)
	server.Config.Handler = f.handler
	server.Start()
	defer server.Close()
	admin, csrf := websiteSignIn(t, f.siteFixture)
	f.turn(t, true, 0, admin, csrf)
	p := page{t: t, client: http.DefaultClient, origin: "http://" + address, cookie: admin, csrf: csrf}
	secret := "made-up-" + strings.Repeat("Zq7", 5)
	coded := base64.StdEncoding.EncodeToString([]byte(secret))
	var answers []byte
	keep := func(b []byte) { answers = append(answers, b...) }

	id := p.open(f)
	o := p.read(f, id)
	input := f.path("/" + id + "/input")
	keep(p.do("POST", input, typed(1, secret), 204))
	o.want(secret)
	for _, bad := range []struct {
		body   any
		status int
	}{
		{typed(9, secret), 409},
		{but(typed(2, secret), "data", secret+"!"), 422},
		{but(but(typed(2, secret), "columns", 1), "rows", 1), 422},
		{but(typed(2, secret), "more", secret), 422},
		{but(typed(2, secret), "sequence", coded), 422},
		{but(typed(2, secret), "sequence", -1), 422},
		{but(typed(2, secret), "data", []string{coded}), 422},
		{but(typed(2, secret), "pressed", coded), 422},
		{but(typed(2, secret), "resume", 1), 422},
		{but(typed(2, secret), "data", strings.Repeat(coded, 2000)), 413},
		{coded, 400},
	} {
		keep(p.do("POST", input, bad.body, bad.status))
	}
	keep(p.do("POST", f.path("/"+strings.Repeat("0", 32)+"/input"), typed(2, secret), 404))
	keep(p.do("POST", f.path("/"+id+"/close"), struct{}{}, 204))
	if end := o.end(); end.Reason != siteterminal.Closed {
		t.Fatalf("ended with %+v", end)
	}
	keep(p.do("GET", activityPath, nil, 200))

	var got []string
	for _, e := range f.recorded(t) {
		if strings.Contains(e.Operation, "terminal") {
			got = append(got, e.Operation+" "+e.Variant+" "+e.IDs["domain"]+" "+e.IDs["account_id"])
			if !e.AccessKey || e.Actor != "local-operator" || e.Status != 200 {
				t.Errorf("who: %+v", e)
			}
		}
	}
	site := " example.com " + f.site.AccountID
	if want := []string{"close-website-terminal closed" + site, "open-website-terminal " + site, "save-website-terminals on  "}; !slices.Equal(got, want) {
		t.Fatalf("Activity has %q, want %q", got, want)
	}

	files := 0
	check := func(where string, b []byte) {
		if bytes.Contains(b, []byte(secret)) || bytes.Contains(b, []byte(coded)) || bytes.Contains(b, []byte(secret[:12])) {
			t.Errorf("%s holds what was typed", where)
		}
	}
	check("an answer", answers)
	for _, dir := range []string{f.dir, f.state, filepath.Dir(filepath.Dir(f.manager.AccessKeyPath())), filepath.Dir(log.Name())} {
		if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			files++
			b, err := os.ReadFile(path)
			check(path, b)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if files < 5 {
		t.Fatalf("looked at %d files only", files)
	}
}
