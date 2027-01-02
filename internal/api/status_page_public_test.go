package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/operator"
	"sifruno/internal/statuspage"
)

// visit is a visitor's request over HTTPS from address: no session, no token,
// and as a browser sends a page's own GET, without Origin.
func visit(h http.Handler, method, path, address string, mutate ...func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, remoteOrigin+path, nil)
	r.TLS = &tls.ConnectionState{}
	r.RemoteAddr = address
	for _, m := range mutate {
		m(r)
	}
	w := httptest.NewRecorder()
	operator.Remote(h, []string{"panel.example.test"}).ServeHTTP(w, r)
	return w
}

const visitor = "198.51.100.7:51234"

// While the page is off, or the panel has none, its address answers as one
// that does not exist: the same status, headers and body, whoever asks and
// however, and no service is read for it.
func TestStatusPageOffIsAnUnknownAddress(t *testing.T) {
	r := statusPageRig(t)
	customer, customerCSRF := customerSession(t, r.siteFixture, r.cookie, r.csrf, "alice", loopback(r.siteFixture), r.site.AccountID)
	same := func(name string, ask func(path string) *httptest.ResponseRecorder) {
		t.Helper()
		got, want := ask(statusPagePath), ask("/api/v1/no-such-page")
		if got.Code != want.Code || got.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q, an unknown address %d %q", name, got.Code, got.Body.String(), want.Code, want.Body.String())
		}
		if g, w := headerLines(got.Header()), headerLines(want.Header()); g != w {
			t.Errorf("%s: headers %s, an unknown address %s", name, g, w)
		}
	}
	all := func() {
		t.Helper()
		for _, method := range []string{"GET", "HEAD", "POST", "OPTIONS"} {
			same("a visitor's "+method, func(p string) *httptest.ResponseRecorder { return visit(r.handler, method, p, visitor) })
		}
		same("another website's page", func(p string) *httptest.ResponseRecorder {
			return visit(r.handler, "GET", p, visitor, func(q *http.Request) { q.Header.Set("Origin", "https://evil.example") })
		})
		same("an API token", func(p string) *httptest.ResponseRecorder {
			return visit(r.handler, "GET", p, visitor, func(q *http.Request) { q.Header.Set("Authorization", "Bearer none") })
		})
		same("an admin", func(p string) *httptest.ResponseRecorder {
			return websiteRequest(r.handler, "GET", p, nil, r.cookie, "")
		})
		same("an admin's change", func(p string) *httptest.ResponseRecorder {
			return websiteRequest(r.handler, "POST", p, map[string]any{}, r.cookie, r.csrf)
		})
		same("a customer", func(p string) *httptest.ResponseRecorder {
			return websiteRequest(r.handler, "GET", p, nil, customer, customerCSRF)
		})
	}
	all()
	r.post(t, statusPageSettingsPath, map[string]any{"enabled": true})
	if w := visit(r.handler, "GET", statusPagePath, visitor); w.Code != 200 {
		t.Fatalf("on: %d", w.Code)
	}
	r.post(t, statusPageSettingsPath, map[string]any{"enabled": false})
	all()
	// Off, a flood is not limited either: that would tell it from nothing.
	for range 3 * statusVisitsBurst {
		if w := visit(r.handler, "GET", statusPagePath, visitor); w.Code != 401 {
			t.Fatalf("off: %d", w.Code)
		}
	}
	r.handler = New(Options{Operator: r.manager, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	same("a panel without one", func(p string) *httptest.ResponseRecorder { return visit(r.handler, "GET", p, visitor) })
	if n := r.services.reads.Load(); n != 0 {
		t.Fatalf("%d readings while it was off", n)
	}
}

func headerLines(h http.Header) string {
	var lines []string
	for name, values := range h {
		lines = append(lines, name+": "+strings.Join(values, ", "))
	}
	slices.Sort(lines)
	return strings.Join(lines, "; ")
}

// On, anyone reads it, and it says the groups, their states and the admin's
// words: no other key, and nothing the list of services has in it.
func TestStatusPageTellsOnlyWhatItMay(t *testing.T) {
	r := statusPageRig(t)
	r.post(t, statusPageSettingsPath, map[string]any{"enabled": true})
	words := `<script>alert("x")</script> & a line` + "\nEmail is slow."
	r.post(t, statusPageMessagesPath, map[string]any{"kind": "problem", "text": words})
	r.page.Look(t.Context())
	r.services.stopped.Store("stalwart.service")
	r.page.Look(t.Context())

	w := visit(r.handler, "GET", statusPagePath, visitor)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	body := w.Body.String()
	var got struct {
		CheckedAt time.Time `json:"checked_at"`
		Groups    []struct {
			ID, State string
			Since     time.Time
		}
		Messages []struct {
			Kind, State string
			Texts       []struct {
				At   time.Time
				Text string
			}
		}
	}
	d := json.NewDecoder(strings.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(&got); err != nil {
		t.Fatalf("a key the page does not know: %v in %s", err, body)
	}
	var states []string
	for _, g := range got.Groups {
		states = append(states, g.ID+"="+g.State)
	}
	if s := strings.Join(states, " "); s != "websites=works email=problem databases=works dns=works panel=works" || got.Groups[1].Since.IsZero() || got.CheckedAt.IsZero() {
		t.Fatalf("groups: %s", body)
	}
	if len(got.Messages) != 1 || got.Messages[0].Texts[0].Text != words {
		t.Fatalf("messages: %s", body)
	}
	// As bytes too, the words hold no tag.
	if strings.Contains(body, "<script") {
		t.Fatal("markup is not escaped in the answer")
	}
	for _, secret := range []string{"OpenLiteSpeed", "lshttpd", "stalwart", "mariadb", "pdns", "sifruno", ".service", "systemd", "1.9.6", "example.test", "203.0.113.10", "198.51.100.7", r.site.AccountID, r.site.Domain, "revision", `"id":"` + r.get(t).Messages[0].ID} {
		if secret != "" && strings.Contains(strings.ToLower(body), strings.ToLower(secret)) {
			t.Errorf("the page says %q: %s", secret, body)
		}
	}

	h := w.Header()
	for name, want := range map[string]string{"X-Content-Type-Options": "nosniff", "Cache-Control": "no-store", "Referrer-Policy": "no-referrer"} {
		if h.Get(name) != want {
			t.Errorf("%s: %q", name, h.Get(name))
		}
	}
	if !strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Error("no Content-Security-Policy")
	}
	for name := range h {
		if name == "Set-Cookie" || strings.HasPrefix(name, "Access-Control-") || name == "Server" {
			t.Errorf("the answer has %s", name)
		}
	}

	if w := visit(r.handler, "HEAD", statusPagePath, visitor); w.Code != 200 || w.Body.Len() != 0 {
		t.Errorf("HEAD: %d %q", w.Code, w.Body.String())
	}
	// A session or a token gets the same page, and no more.
	for name, w := range map[string]*httptest.ResponseRecorder{
		"an admin": websiteRequest(r.handler, "GET", statusPagePath, nil, r.cookie, ""),
		"a token":  visit(r.handler, "GET", statusPagePath, visitor, func(q *http.Request) { q.Header.Set("Authorization", "Bearer none") }),
	} {
		if w.Code != 200 || w.Body.String() != body {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	// Anything but reading is refused, and another website cannot read it.
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		if w := visit(r.handler, method, statusPagePath, visitor); w.Code != 401 {
			t.Errorf("%s: %d", method, w.Code)
		}
	}
	for name, set := range map[string]func(*http.Request){
		"another Origin":     func(q *http.Request) { q.Header.Set("Origin", "https://evil.example") },
		"a cross-site fetch": func(q *http.Request) { q.Header.Set("Sec-Fetch-Site", "cross-site") },
	} {
		if w := visit(r.handler, "GET", statusPagePath, visitor, set); w.Code != 403 || strings.Contains(w.Body.String(), "groups") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	// The host's check still comes first.
	q := httptest.NewRequest("GET", "http://other.example.test"+statusPagePath, nil)
	got2 := httptest.NewRecorder()
	r.handler.ServeHTTP(got2, q)
	if got2.Code != 403 {
		t.Errorf("another host name: %d", got2.Code)
	}
	// Nothing else opened with it.
	for _, path := range []string{statusPageSettingsPath, statusPagePath + "/", "/api/v1/services", "/api/v1/customer-notice"} {
		if w := visit(r.handler, "GET", path, visitor); w.Code != 401 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

// A flood reads nothing, and is refused after a while; another address is
// not. An address inside one IPv6 network is the same visitor.
func TestStatusPageFlood(t *testing.T) {
	r := statusPageRig(t)
	r.post(t, statusPageSettingsPath, map[string]any{"enabled": true})
	r.page.Look(t.Context())
	reads := r.services.reads.Load()
	var answered, refused int
	for i := range 20 * statusVisitsBurst {
		address := "[2001:db8:0:1::" + string("0123456789abcdef"[i%16]) + "]:4000"
		switch w := visit(r.handler, "GET", statusPagePath, address); w.Code {
		case 200:
			answered++
		case 429:
			refused++
			if w.Header().Get("Retry-After") != "60" || problem(w) != "too_many_requests" || strings.Contains(w.Body.String(), "groups") {
				t.Fatalf("refused: %v %s", w.Header(), w.Body.String())
			}
		default:
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	if answered < statusVisitsBurst || answered > 4*statusVisitsBurst || refused == 0 {
		t.Fatalf("%d answered, %d refused", answered, refused)
	}
	if now := r.services.reads.Load(); now != reads {
		t.Fatalf("the flood made %d readings", now-reads)
	}
	// 2 of 4096 buckets: another address is almost never in the same one.
	if visit(r.handler, "GET", statusPagePath, "198.51.100.8:1").Code != 200 && visit(r.handler, "GET", statusPagePath, "198.51.100.9:1").Code != 200 {
		t.Fatal("other visitors are refused too")
	}
	// The panel itself is not part of the limit.
	if w := websiteRequest(r.handler, "GET", statusPageSettingsPath, nil, r.cookie, ""); w.Code != 200 {
		t.Fatalf("an admin during it: %d", w.Code)
	}
}

var updateStatusAnswers = flag.Bool("update-status-answers", false, "rewrite "+statusAnswersFile+" from the real handler's answers")

// statusAnswersFile is what the real handler answers, which the panel's own
// reader is tested with (web/src/lib/status-page.test.mjs).
const statusAnswersFile = "testdata/status-page-answers.json"

func TestStatusPageAnswersFile(t *testing.T) {
	r := statusPageRig(t)
	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	page, err := statuspage.Open(statuspage.Config{Dir: filepath.Join(realTempDir(t), "status-page"), Groups: statuspage.Offered(true, true, true, true), Monitor: r.services, WebAnswers: func(context.Context) bool { return true }, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	r.page = page
	r.handler = New(Options{Operator: r.manager, StatusPage: page, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	type answer struct {
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	answers := map[string]answer{}
	keep := func(name string, w *httptest.ResponseRecorder) {
		answers[name] = answer{w.Code, json.RawMessage(w.Body.Bytes())}
	}
	settings := func(name string) {
		keep(name, websiteRequest(r.handler, "GET", statusPageSettingsPath, nil, r.cookie, ""))
	}
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }

	keep("public, off", visit(r.handler, "GET", statusPagePath, visitor))
	settings("settings, never saved")
	r.post(t, statusPageSettingsPath, map[string]any{"enabled": true})
	keep("public, before the first look", visit(r.handler, "GET", statusPagePath, visitor))
	page.Look(t.Context())
	keep("public, all works", visit(r.handler, "GET", statusPagePath, visitor))

	r.post(t, statusPageMessagesPath, map[string]any{"kind": "problem", "text": "Old."})
	r.post(t, statusPageClosePath, map[string]any{"id": r.get(t).Messages[0].ID, "text": "Fixed."})
	now = now.Add(time.Hour)
	r.post(t, statusPageMessagesPath, map[string]any{"kind": "maintenance", "text": "New disks.", "starts": at(24 * time.Hour), "ends": at(26 * time.Hour)})
	r.post(t, statusPageMessagesPath, map[string]any{"kind": "problem", "text": "Email is slow.\n<b>We are on it.</b>"})
	r.services.stopped.Store("stalwart.service")
	page.Look(t.Context())
	keep("public, a problem", visit(r.handler, "GET", statusPagePath, visitor))
	settings("settings, a problem")
	change := func(name, path string, body map[string]any) {
		keep(name, websiteRequest(r.handler, "POST", path, body, r.cookie, r.csrf))
	}
	change("refused, a field", statusPageMessagesPath, map[string]any{"kind": "maintenance", "text": "a", "starts": at(2 * time.Hour), "ends": at(time.Hour), "expected_revision": 5})
	change("refused, stale", statusPageSettingsPath, map[string]any{"enabled": false, "expected_revision": 1})
	change("refused, gone", statusPageRemovePath, map[string]any{"id": "gone", "expected_revision": 5})
	for range statusVisitsBurst + 100 {
		w := visit(r.handler, "GET", statusPagePath, visitor)
		if w.Code != 200 {
			keep("public, too many", w)
		}
	}

	raw, err := json.MarshalIndent(answers, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw) + "\n"
	for i, message := range r.get(t).Messages {
		got = strings.ReplaceAll(got, message.ID, fmt.Sprintf("message-%d", i+1))
	}
	if *updateStatusAnswers {
		if err := os.WriteFile(statusAnswersFile, []byte(got), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if want, err := os.ReadFile(statusAnswersFile); err != nil || string(want) != got {
		t.Fatalf("%s is not what the handler answers (%v). Run: go test ./internal/api -run TestStatusPageAnswersFile -update-status-answers, then node --test web/src/lib/status-page.test.mjs\n%s", statusAnswersFile, err, got)
	}
}
