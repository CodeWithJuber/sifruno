package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/activitylog"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/wizard"
)

// wpLoginBroker adds the WordPress sign-in to the sites fake. people are the
// website's WordPress administrators; err is its answer when set.
type wpLoginBroker struct {
	*sitesBroker
	runner *wizard.Runner
	mu     sync.Mutex
	err    error
	site   string
	people []hostaccounts.WordPressAdministrator
	calls  []string
	sums   []string
	// meanwhile runs once in the next call, before it answers.
	meanwhile func()
}

func (b *wpLoginBroker) WordPressLogin(_ context.Context, id string, in hostaccounts.WordPressLoginInput, actor string) (hostaccounts.WordPressLogin, error) {
	if meanwhile := b.meanwhile; meanwhile != nil {
		b.meanwhile = nil
		meanwhile()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, fmt.Sprintf("%s rev=%d user=%d actor=%s", id, in.ExpectedRevision, in.UserID, actor))
	b.sums = append(b.sums, in.SecretSHA256)
	if b.err != nil {
		return hostaccounts.WordPressLogin{}, b.err
	}
	if in.UserID == 0 && len(b.people) > 1 {
		return hostaccounts.WordPressLogin{Administrators: b.people, More: true}, nil
	}
	i := max(0, slices.IndexFunc(b.people, func(a hostaccounts.WordPressAdministrator) bool { return a.ID == in.UserID }))
	return hostaccounts.WordPressLogin{URL: b.site + "/sifruno-login-" + strings.Repeat("ab", 16) + ".php", EndsAt: time.Date(2027, 1, 1, 10, 1, 0, 0, time.UTC), User: b.people[i]}, nil
}

func wpLoginFixture(t *testing.T) (siteFixture, *wpLoginBroker, *activitylog.Store, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	b := &wpLoginBroker{sitesBroker: broker, runner: runner, site: "https://example.com", people: []hostaccounts.WordPressAdministrator{{ID: 7, Login: "ada"}}}
	record, err := activitylog.Open(filepath.Join(realTempDir(t), "activity"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(record.Sync)
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, Activity: record, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, b, record, site
}

// second makes another website and answers its ID.
func (b *wpLoginBroker) second(t *testing.T) string {
	t.Helper()
	makeSite(t, b.runner, "other.example", "8.3")
	b.sitesBroker.mu.Lock()
	defer b.sitesBroker.mu.Unlock()
	return b.sitesBroker.accounts[1].ID
}

func TestOpenWordPressAdmin(t *testing.T) {
	f, b, _, site := wpLoginFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	path := sitePath(site, "wordpress-login")
	open := func(body any) (WebsiteWordPressLogin, *httptest.ResponseRecorder) {
		t.Helper()
		w := websiteRequest(f.handler, "POST", path, body, cookie, csrf)
		var got WebsiteWordPressLogin
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("open: %d %s", w.Code, w.Body)
		}
		return got, w
	}
	got, w := open(map[string]any{})
	address, secret, _ := strings.Cut(got.URL, "#")
	if address != "https://example.com/sifruno-login-"+strings.Repeat("ab", 16)+".php" || len(secret) != 43 || got.Login != "ada" || got.LinkExpiresAt == nil || got.Administrators != nil || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("answer %s", w.Body)
	}
	// The broker gets the hash of the secret, at the website's revision.
	sum := sha256.Sum256([]byte(secret))
	if want := fmt.Sprintf("%s rev=%d user=0 actor=local-operator", site.AccountID, site.Revision); b.calls[0] != want || b.sums[0] != hex.EncodeToString(sum[:]) {
		t.Fatalf("broker calls %q %q, want %q", b.calls, b.sums, want)
	}
	if again, _ := open(map[string]any{}); again.URL == got.URL {
		t.Fatal("two presses gave the same secret")
	}
	// Several administrators: who they are, and no link, until one is chosen.
	b.people = append(b.people, hostaccounts.WordPressAdministrator{ID: 9, Login: "bo b"})
	if got, w := open(map[string]any{}); got.URL != "" || len(got.Administrators) != 2 || got.Administrators[1].Login != "bo b" || !got.MoreAdministrators || strings.Contains(w.Body.String(), "link_expires_at") {
		t.Fatalf("a choice: %s", w.Body)
	}
	if got, _ := open(map[string]any{"user_id": 9}); got.Login != "bo b" || got.URL == "" {
		t.Fatalf("the one chosen: %+v", got)
	}
	// The admission every change has, and only its own key.
	before := len(b.calls)
	for _, tc := range []struct {
		name string
		csrf string
		body any
		code int
	}{
		{"no CSRF", "", map[string]any{}, 403},
		{"another field", csrf, map[string]any{"url": "https://other.test"}, 422},
		{"a user's name", csrf, map[string]any{"user_id": "ada"}, 422},
		{"a negative id", csrf, map[string]any{"user_id": -1}, 422},
		{"not JSON", csrf, "user_id=9", 400},
	} {
		if w := websiteRequest(f.handler, "POST", path, tc.body, cookie, tc.csrf); w.Code != tc.code {
			t.Errorf("%s: %d %s", tc.name, w.Code, w.Body)
		}
	}
	if w := websiteRequest(f.handler, "POST", path, map[string]any{}, nil, ""); w.Code != 401 {
		t.Errorf("no session: %d", w.Code)
	}
	if len(b.calls) != before {
		t.Fatalf("a refused request reached the broker: %q", b.calls)
	}
}

func TestOpenWordPressAdminSaysWhatWentWrong(t *testing.T) {
	f, b, _, site := wpLoginFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	path := sitePath(site, "wordpress-login")
	failed := func(reason, detail string) error {
		return &hostaccounts.WordPressLoginError{Reason: reason, Detail: detail}
	}
	for name, tc := range map[string]struct {
		err       error
		status    int
		words     string
		technical string
	}{
		"no WordPress":    {hostaccounts.ErrNotWordPress, 409, wordPressLoginNotWP, ""},
		"busy":            {hostaccounts.ErrConflict, 409, wordPressLoginBusy, "account service"},
		"broker gone":     {hostaccounts.ErrUnavailable, 503, wordPressLoginNoAnswer, "account service"},
		"account removed": {hostaccounts.ErrNotFound, 404, websiteNotFound, "account service"},
		"needs a check":   {hostaccounts.ErrRecovery, 503, websiteRecovery, "account service"},
		"a container":     {failed("container", ""), 409, wordPressLoginContainer, ""},
		"cannot start":    {failed("start", "Error: no_such()"), 422, wordPressLoginStart, "WordPress: Error: no_such()"},
		"slow":            {failed("slow", ""), 504, wordPressLoginSlow, ""},
		"another address": {failed("address", "https://other.test"), 409, wordPressLoginAddress, "https://other.test"},
		"nobody":          {failed("nobody", ""), 409, wordPressLoginNobody, ""},
		"not one of them": {failed("user", ""), 409, wordPressLoginUser, ""},
		"no folder":       {failed("file", "not_a_folder"), 409, wordPressLoginFile, "not_a_folder"},
		"a full quota":    {failed("file", "quota"), 409, wordPressLoginFull, "quota"},
		"a full disk":     {failed("file", "no_space"), 409, wordPressLoginFull, "no_space"},
		"too many":        {failed("waiting", ""), 429, wordPressLoginWaiting, ""},
		"a new reason":    {failed("later", ""), 503, wordPressLoginNoAnswer, "account service"},
	} {
		b.err = tc.err
		w := websiteRequest(f.handler, "POST", path, map[string]any{}, cookie, csrf)
		detail, technical := problemTexts(t, w)
		if w.Code != tc.status || detail != tc.words || !strings.Contains(strings.Join(technical, "\n"), tc.technical) || tc.technical == "" && len(technical) != 0 || strings.Contains(detail, "broker") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	b.err = nil
	// An answer that leads anywhere else is not passed on, and no secret is.
	for _, elsewhere := range []string{"https://other.test", "https://example.com.other.test", "https://example.com:8443", "https://ada@example.com", "ftp://example.com", "https://example.com/x", "https://www.www.example.com", "https://wwwexample.com", "https://blog.example.com"} {
		b.site = elsewhere
		if w := websiteRequest(f.handler, "POST", path, map[string]any{}, cookie, csrf); w.Code != 503 || strings.Contains(w.Body.String(), "#") {
			t.Errorf("%s: %d %s", elsewhere, w.Code, w.Body)
		}
	}
	// The www. form of the website's name is its own, listed or not.
	b.site = "https://WWW.example.com"
	if w := websiteRequest(f.handler, "POST", path, map[string]any{}, cookie, csrf); w.Code != 200 || !strings.Contains(w.Body.String(), `"https://WWW.example.com/sifruno-login-`) {
		t.Errorf("the www. form: %d %s", w.Code, w.Body)
	}
	before := len(b.calls)
	b.sitesBroker.mu.Lock()
	b.sitesBroker.accounts[0].State = "suspended"
	b.sitesBroker.mu.Unlock()
	if w := websiteRequest(f.handler, "POST", path, map[string]any{}, cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), wordPressLoginNotLive) {
		t.Errorf("suspended: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/websites/sites/"+strings.Repeat("0", 32)+"/wordpress-login", map[string]any{}, cookie, csrf); w.Code != 404 {
		t.Errorf("an unknown website: %d", w.Code)
	}
	if len(b.calls) != before {
		t.Errorf("a refused request reached the broker: %q", b.calls[before:])
	}
	// A panel helper from before this operation.
	f, _, _, _, site = actionsFixture(t)
	cookie, csrf = websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "POST", sitePath(site, "wordpress-login"), map[string]any{}, cookie, csrf); w.Code != 503 || !strings.Contains(w.Body.String(), wordPressLoginNotSetUp) {
		t.Errorf("an older helper: %d %s", w.Code, w.Body)
	}
}

func TestWhoMayOpenWordPressAdmin(t *testing.T) {
	f, b, record, site := wpLoginFixture(t)
	admin, csrf := websiteSignIn(t, f)
	elsewhere := b.second(t)
	path := sitePath(site, "wordpress-login")
	owner, ownerCSRF := customerSession(t, f, admin, csrf, "alice", loopback(f), site.AccountID)
	other, otherCSRF := customerSession(t, f, admin, csrf, "mallory", loopback(f), elsewhere)

	if w := websiteRequest(f.handler, "POST", path, map[string]any{}, other, otherCSRF); w.Code != 404 {
		t.Errorf("a customer of another website: %d %s", w.Code, w.Body)
	}
	// An API token is for a program, and a sign-in for a person.
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "WHMCS", "expires_in_days": 30}, admin, csrf)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil {
		t.Fatalf("create token: %d %s", w.Code, w.Body)
	}
	if w := clientRequest(f.handler, false, "POST", path, created.Token, map[string]any{}); w.Code != 403 || problemError(t, w) != "token_not_allowed" {
		t.Errorf("a token: %d %s", w.Code, w.Body)
	}
	if len(b.calls) != 0 {
		t.Fatalf("somebody who may not reached the broker: %q", b.calls)
	}
	w = websiteRequest(f.handler, "POST", path, map[string]any{}, owner, ownerCSRF)
	if w.Code != 200 || !strings.HasSuffix(b.calls[0], "actor=customer:alice") {
		t.Fatalf("its customer: %d %s %q", w.Code, w.Body, b.calls)
	}
	var got WebsiteWordPressLogin
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	_, secret, _ := strings.Cut(got.URL, "#")
	b.people = append(b.people, hostaccounts.WordPressAdministrator{ID: 9, Login: "bo b"})
	for _, body := range []map[string]any{{}, {"user_id": 9}} {
		if w := websiteRequest(f.handler, "POST", path, body, admin, csrf); w.Code != 200 {
			t.Fatalf("an admin: %d %s", w.Code, w.Body)
		}
	}
	// The record: who, which website, signed in as whom; never the secret.
	record.Sync()
	w = websiteRequest(f.handler, "GET", activityPath, nil, admin, "")
	var page ActivityPage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil {
		t.Fatalf("the record: %d %s", w.Code, w.Body)
	}
	raw := w.Body.String()
	entries := []string{}
	for _, e := range page.Items {
		if e.Operation == "open-website-wordpress" && e.Status == 200 {
			entries = append(entries, fmt.Sprintf("%s %s %s %s %s", e.Actor, e.Variant, e.IDs["domain"], e.IDs["wordpress_user"], e.IDs["wordpress_user_id"]))
		}
	}
	if want := []string{"local-operator  example.com  9", "local-operator choice example.com  ", "customer:alice  example.com ada 7"}; !slices.Equal(entries, want) || strings.Contains(raw, secret) || strings.Contains(raw, b.sums[0]) || secret == "" {
		t.Errorf("the record: %q\n%s", entries, raw)
	}

	// The login is turned off while WordPress is being asked: no link.
	b.people = b.people[:1]
	b.meanwhile = func() {
		if w := websiteRequest(f.handler, "POST", "/api/v1/session/customers/alice/state", map[string]bool{"disabled": true}, admin, csrf); w.Code != 200 {
			t.Errorf("turn off: %d %s", w.Code, w.Body)
		}
	}
	if w := websiteRequest(f.handler, "POST", path, map[string]any{}, owner, ownerCSRF); w.Code != 403 || strings.Contains(w.Body.String(), "#") || !strings.Contains(w.Body.String(), wordPressLoginEnded) {
		t.Errorf("turned off meanwhile: %d %s", w.Code, w.Body)
	}
}

// A reseller opens it for its customers' websites, as they do themselves, and
// for no other.
func TestAResellerOpensWordPressAdminForItsCustomers(t *testing.T) {
	f, b, _, site := wpLoginFixture(t)
	admin, csrf := websiteSignIn(t, f)
	elsewhere := b.second(t)
	agency, agencyCSRF := customerSession(t, f, admin, csrf, "agency", loopback(f), site.AccountID)
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/customers/agency/reseller", map[string]int{"customers": 5}, admin, csrf); w.Code != 200 {
		t.Fatalf("the grant: %d %s", w.Code, w.Body)
	}
	w := websiteRequest(f.handler, "POST", "/api/v1/session/my-customers", map[string]any{"username": "bakery", "websites": []string{site.AccountID}}, agency, agencyCSRF)
	var made operator.CustomerSetupLink
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &made) != nil {
		t.Fatalf("the reseller's customer: %d %s", w.Code, w.Body)
	}
	bakery, bakeryCSRF := setUpFromLink(t, f.handler, made.SetupLink)
	for name, as := range map[string]struct {
		cookie *http.Cookie
		csrf   string
	}{"agency": {agency, agencyCSRF}, "bakery": {bakery, bakeryCSRF}} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "wordpress-login"), map[string]any{}, as.cookie, as.csrf); w.Code != 200 || !strings.HasSuffix(b.calls[len(b.calls)-1], "actor=customer:"+name) {
			t.Errorf("%s: %d %s %q", name, w.Code, w.Body, b.calls)
		}
		if w := websiteRequest(f.handler, "POST", "/api/v1/websites/sites/"+elsewhere+"/wordpress-login", map[string]any{}, as.cookie, as.csrf); w.Code != 404 {
			t.Errorf("%s, another's website: %d %s", name, w.Code, w.Body)
		}
	}
	if len(b.calls) != 2 {
		t.Errorf("broker calls %q", b.calls)
	}
}

// A plan can be without it: for the website's customer and for an admin who
// looks at the panel as that customer, not for the admin.
func TestAPlanWithoutWordPressAdmin(t *testing.T) {
	c := newPlanToolsCustomer(t)
	c.without(t, "wordpress")
	path := "/api/v1/websites/sites/" + c.less + "/wordpress-login"
	if code, body := c.ask("POST", path, map[string]any{}); !planRefused(code, body) {
		t.Errorf("its customer: %d %s", code, body)
	}
	if code, body := c.ask("POST", strings.Replace(path, c.less, c.all, 1), map[string]any{}); planRefused(code, body) {
		t.Errorf("a plan with it: %d %s", code, body)
	}
	if w := c.post(path, map[string]any{}); planRefused(w.Code, w.Body.String()) {
		t.Errorf("an admin: %d %s", w.Code, w.Body)
	}
	if w := c.post("/api/v1/session/view-as", map[string]string{"username": "alice"}); w.Code != http.StatusOK {
		t.Fatalf("view as: %d %s", w.Code, w.Body)
	}
	if w := c.post(path, map[string]any{}); !planRefused(w.Code, w.Body.String()) {
		t.Errorf("viewing as the customer: %d %s", w.Code, w.Body)
	}
}
