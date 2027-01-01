package api

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sifruno/internal/customernotice"
	"sifruno/internal/operator"
)

// customerNoticeFixture is the actions fixture's panel (an account service
// with a website, so a customer can be given a login) with a notice store in
// a temporary state folder.
func customerNoticeFixture(t *testing.T) (siteFixture, *customernotice.Store, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	store, err := customernotice.Open(filepath.Join(realTempDir(t), "customer-notice"))
	if err != nil {
		t.Fatal(err)
	}
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, CustomerNotice: store, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, store, site
}

func readCustomerNotice(t *testing.T, w *httptest.ResponseRecorder) CustomerNotice {
	t.Helper()
	var got CustomerNotice
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return got
}

func customerNoticeSave(text, until string, revision any) map[string]any {
	return map[string]any{"text": text, "until": until, "expected_revision": revision}
}

// An admin writes a notice, and a customer reads it: without the name of
// the admin and without the revision, which are the admins' own. A
// customer's session cannot write one, nor can an admin viewing as the
// customer, who sees what the customer sees. Taken down, it is gone for both.
func TestCustomerNoticeIsReadByCustomersAndWrittenByAdmins(t *testing.T) {
	f, store, site := customerNoticeFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	get := func() CustomerNotice {
		return readCustomerNotice(t, websiteRequest(f.handler, "GET", customerNoticePath, nil, adminCookie, ""))
	}
	if got := get(); got != (CustomerNotice{}) {
		t.Fatalf("none yet: %+v", got)
	}
	until := time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)
	saved := readCustomerNotice(t, websiteRequest(f.handler, "POST", customerNoticePath, customerNoticeSave(" Maintenance on Friday.\r\nYour websites stay online. ", until, 0), adminCookie, adminCSRF))
	if saved.Text != "Maintenance on Friday.\nYour websites stay online." || saved.Until != until || !saved.Shown || saved.ChangedAt == "" || saved.Revision != 1 {
		t.Fatalf("save answered %+v", saved)
	}
	if got := get(); got != saved {
		t.Fatalf("read after save %+v", got)
	}
	want := CustomerNotice{Text: saved.Text, Until: until, Shown: true, ChangedAt: saved.ChangedAt}
	stored, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}

	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	w := websiteRequest(f.handler, "GET", customerNoticePath, nil, cookie, "")
	if got := readCustomerNotice(t, w); got != want || strings.Contains(w.Body.String(), "changed_by") {
		t.Fatalf("customer reads %s", w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", customerNoticePath, customerNoticeSave("Mine now", "", 1), cookie, csrf); w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("customer writes: %d %s", w.Code, w.Body.String())
	}
	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	if w := remoteRequest(remote, "POST", customerNoticePath, customerNoticeSave("Mine now", "", 1), cookie, csrf); w.Code == 200 {
		t.Fatalf("customer over HTTPS writes: %d", w.Code)
	}

	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body.String())
	}
	if got := get(); got != want {
		t.Fatalf("viewing as reads %+v", got)
	}
	if w := websiteRequest(f.handler, "POST", customerNoticePath, customerNoticeSave("While viewing", "", 1), adminCookie, adminCSRF); w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("viewing as writes: %d %s", w.Code, w.Body.String())
	}
	if now, err := store.Read(); err != nil || now != stored {
		t.Fatalf("changed by somebody who may not: %+v %v", now, err)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as/end", map[string]string{}, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("end view as: %d", w.Code)
	}

	if got := readCustomerNotice(t, websiteRequest(f.handler, "POST", customerNoticePath, customerNoticeSave("", "", 1), adminCookie, adminCSRF)); got != (CustomerNotice{Revision: 2}) {
		t.Fatalf("taken down: %+v", got)
	}
	if got := readCustomerNotice(t, websiteRequest(f.handler, "GET", customerNoticePath, nil, cookie, "")); got != (CustomerNotice{}) {
		t.Fatalf("customer after it was taken down: %+v", got)
	}
}

// A notice that has ended is no notice for a customer, not even its words;
// an admin still sees it, and that it has ended.
func TestCustomerNoticeThatEnded(t *testing.T) {
	f, store, site := customerNoticeFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, _ := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	written := time.Now().Add(-2 * time.Hour)
	if _, err := store.Save("Maintenance now.", written.Add(time.Hour), "zubair", 0, written); err != nil {
		t.Fatal(err)
	}
	w := websiteRequest(f.handler, "GET", customerNoticePath, nil, cookie, "")
	if got := readCustomerNotice(t, w); got != (CustomerNotice{}) || strings.Contains(w.Body.String(), "Maintenance") {
		t.Fatalf("customer: %s", w.Body.String())
	}
	got := readCustomerNotice(t, websiteRequest(f.handler, "GET", customerNoticePath, nil, adminCookie, ""))
	if got.Text != "Maintenance now." || got.Shown || got.ChangedBy != "zubair" || got.Revision != 1 || got.Until == "" {
		t.Fatalf("admin: %+v", got)
	}
}

// Without a session neither route answers; an API token is refused on both,
// as it is on the host's contact.
func TestCustomerNoticeNeedsASessionAndRefusesTokens(t *testing.T) {
	f, store, _ := customerNoticeFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	stored, err := store.Save("Maintenance on Friday.", time.Time{}, "", 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "WHMCS", "expires_in_days": 30}, adminCookie, adminCSRF)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil || created.Token == "" {
		t.Fatalf("create token: %d", w.Code)
	}
	if w := clientRequest(f.handler, false, "GET", "/api/v1/server", created.Token, nil); w.Code != 200 {
		t.Fatalf("token on a token route: %d", w.Code)
	}
	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	for _, method := range []string{"GET", "POST"} {
		var body any
		if method == "POST" {
			body = customerNoticeSave("From nobody", "", 1)
		}
		if w := websiteRequest(f.handler, method, customerNoticePath, body, nil, ""); w.Code != 401 || strings.Contains(w.Body.String(), "Maintenance") {
			t.Fatalf("no session %s: %d %s", method, w.Code, w.Body.String())
		}
		for _, network := range []bool{false, true} {
			handler := f.handler
			if network {
				handler = remote
			}
			if w := clientRequest(handler, network, method, customerNoticePath, created.Token, body); w.Code != 403 || problem(w) != "token_not_allowed" || strings.Contains(w.Body.String(), "Maintenance") {
				t.Fatalf("token network=%v %s: %d %s", network, method, w.Code, w.Body.String())
			}
		}
	}
	if now, err := store.Read(); err != nil || now != stored {
		t.Fatalf("changed: %+v %v", now, err)
	}
}

// What a save refuses, in which words and for which field; nothing changes.
func TestCustomerNoticeSaveRefusals(t *testing.T) {
	f, store, _ := customerNoticeFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	stored, err := store.Save("As it is.", time.Time{}, "", 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	at := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }
	for _, c := range []struct {
		name   string
		body   any
		status int
		detail string
		field  string
	}{
		{"1001 letters", customerNoticeSave(strings.Repeat("a", 1001), "", 1), 422, "The notice is 1001 letters long; it can be at most 1000. Shorten it. Nothing changed.", "body.text"},
		{"a hidden control character", customerNoticeSave("a\x07b", "", 1), 422, "hidden control character", "body.text"},
		{"an end that has passed", customerNoticeSave("Closed.", at(-time.Hour), 1), 422, "has passed already", "body.until"},
		{"an end in two years", customerNoticeSave("Closed.", at(2*365*24*time.Hour), 1), 422, "more than a year from now", "body.until"},
		{"an end that is no time", customerNoticeSave("Closed.", "Friday", 1), 422, "was not a date and time", "body.until"},
		{"an end at the zero time", customerNoticeSave("Closed.", "0001-01-01T00:00:00Z", 1), 422, "was not a date and time", "body.until"},
		{"an older revision", customerNoticeSave("From an old tab", "", 0), 409, "Another admin changed the notice", ""},
		{"no revision", `{"text":"a","until":""}`, 422, "did not say what the notice is", ""},
		{"no text", `{"until":"","expected_revision":1}`, 422, "did not say what the notice is", ""},
		{"a key the form does not use", `{"text":"a","expected_revision":1,"html":"x"}`, 422, "Send only text, until and expected_revision.", ""},
		{"a text that is not text", `{"text":5,"expected_revision":1}`, 422, "text must be text.", ""},
	} {
		w := websiteRequest(f.handler, "POST", customerNoticePath, c.body, cookie, csrf)
		if w.Code != c.status || !strings.Contains(problemDetail(t, w), c.detail) || (c.field != "" && !strings.Contains(w.Body.String(), `"`+c.field+`"`)) {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body.String())
		}
		if now, err := store.Read(); err != nil || now != stored {
			t.Fatalf("%s changed it: %+v %v", c.name, now, err)
		}
	}
	// The longest notice fits, with every letter written as a JSON escape.
	longest := `{"text":"` + strings.Repeat(`\ud83d\ude00`, 1000) + `","until":"","expected_revision":1}`
	if got := readCustomerNotice(t, websiteRequest(f.handler, "POST", customerNoticePath, longest, cookie, csrf)); got.Text != strings.Repeat("😀", 1000) {
		t.Fatalf("longest: %d letters", len([]rune(got.Text)))
	}
}

func TestCustomerNoticeSaveNeedsOriginAndCSRF(t *testing.T) {
	f, store, _ := customerNoticeFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	body := `{"text":"Evil","until":"","expected_revision":0}`
	for _, wrong := range []string{"", strings.Repeat("x", 43)} {
		if w := websiteRequest(f.handler, "POST", customerNoticePath, body, cookie, wrong); w.Code != 403 || problem(w) != "csrf_invalid" {
			t.Fatalf("CSRF %q: %d %s", wrong, w.Code, w.Body.String())
		}
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1:8080"+customerNoticePath, strings.NewReader(body))
	r.RemoteAddr, r.Header["Origin"], r.Header["Content-Type"], r.Header["X-Csrf-Token"] = "127.0.0.1:14000", []string{"http://evil.example"}, []string{"application/json"}, []string{csrf}
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 || problem(w) != "origin_not_allowed" {
		t.Fatalf("other origin: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "PUT", customerNoticePath, body, cookie, csrf); w.Code != 405 {
		t.Fatalf("PUT: %d", w.Code)
	}
	if now, err := store.Read(); err != nil || now != (customernotice.Notice{}) {
		t.Fatalf("changed: %+v %v", now, err)
	}
}

// Without the store both routes answer 503. A damaged file is a problem an
// admin sees with its path; a customer is told only that the notice could
// not be read. A save does not write over it.
func TestCustomerNoticeWithoutAStoreOrWithADamagedFile(t *testing.T) {
	bare := websiteFixture(t)
	bareCookie, bareCSRF := websiteSignIn(t, bare)
	if w := websiteRequest(bare.handler, "GET", customerNoticePath, nil, bareCookie, ""); w.Code != 503 || problemDetail(t, w) != customerNoticeUnavailable {
		t.Fatalf("no store, GET: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(bare.handler, "POST", customerNoticePath, customerNoticeSave("a", "", 0), bareCookie, bareCSRF); w.Code != 503 || problemDetail(t, w) != customerNoticeUnavailable {
		t.Fatalf("no store, POST: %d %s", w.Code, w.Body.String())
	}

	f, store, site := customerNoticeFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	customerCookie, _ := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	if err := os.WriteFile(store.Path(), []byte("{damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	w := websiteRequest(f.handler, "GET", customerNoticePath, nil, adminCookie, "")
	if w.Code != 503 || problemDetail(t, w) != customerNoticeUnreadable || !strings.HasPrefix(problemTechnical(t, w), store.Path()+": ") {
		t.Fatalf("admin: %d %s", w.Code, w.Body.String())
	}
	w = websiteRequest(f.handler, "GET", customerNoticePath, nil, customerCookie, "")
	if w.Code != 503 || strings.Contains(w.Body.String(), "customer-notice/") || strings.Contains(w.Body.String(), store.Path()) {
		t.Fatalf("customer: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", customerNoticePath, customerNoticeSave("New.", "", 0), adminCookie, adminCSRF); w.Code != 503 || problemDetail(t, w) != customerNoticeUnreadable {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if raw, _ := os.ReadFile(store.Path()); string(raw) != "{damaged" {
		t.Fatalf("overwritten: %q", raw)
	}
}
