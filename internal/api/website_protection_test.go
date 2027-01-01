package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"sifruno/internal/activitylog"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/wizard"
)

const typedPassword = "correct horse 7"

// protectionBroker adds the protection operation to sitesBroker: one view
// for each website and the changes it was asked for. refuse answers the next
// changes.
type protectionBroker struct {
	*sitesBroker
	mu     sync.Mutex
	views  map[string]hostaccounts.ProtectionView
	asked  []hostaccounts.ProtectionInput
	actors []string
	refuse error
	read   error
}

func (b *protectionBroker) Protection(_ context.Context, id string) (hostaccounts.ProtectionView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.read != nil {
		return hostaccounts.ProtectionView{}, b.read
	}
	accounts, _ := b.List(context.Background())
	for _, a := range accounts {
		if a.ID == id {
			v := b.views[id]
			v.AccountID, v.Revision = id, a.Revision
			return v, nil
		}
	}
	return hostaccounts.ProtectionView{}, hostaccounts.ErrNotFound
}

func (b *protectionBroker) ChangeProtection(_ context.Context, id string, in hostaccounts.ProtectionInput, actor string) (hostaccounts.Account, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked, b.actors = append(b.asked, in), append(b.actors, actor)
	if b.refuse != nil {
		return hostaccounts.Account{}, b.refuse
	}
	v := b.views[id]
	switch in.Change {
	case hostaccounts.ProtectFolder:
		v.Folders = append(v.Folders, hostaccounts.ProtectedFolder{Path: in.Folder, Users: []string{in.User}})
	case hostaccounts.BlockAddress:
		v.Blocked = append(v.Blocked, hostaccounts.BlockedNetwork{Address: in.Address, Note: in.Note})
	}
	b.views[id] = v
	return b.changed("protection "+in.Change, id, in.ExpectedRevision, func(*hostaccounts.Account) {})
}

// protectionFixture is a panel whose server has the public address
// 203.0.113.50, with the record of changes on.
func protectionFixture(t *testing.T) (siteFixture, *protectionBroker, *wizard.Runner, *activitylog.Store, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	record := openActivity(t, filepath.Join(realTempDir(t), "activity"))
	b := &protectionBroker{sitesBroker: broker, views: map[string]hostaccounts.ProtectionView{}}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, Activity: record, ServerAddress: "203.0.113.50", AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, b, runner, record, site
}

func protectionAnswer(t *testing.T, w *httptest.ResponseRecorder) WebsiteProtection {
	t.Helper()
	var got WebsiteProtection
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("answer %d: %s", w.Code, w.Body)
	}
	return got
}

// fieldProblems are the fields a refused change names.
func fieldProblems(t *testing.T, w *httptest.ResponseRecorder) (detail string, fields []string) {
	t.Helper()
	var p struct {
		Detail string `json:"detail"`
		Errors []struct {
			Location string `json:"location"`
			Value    any    `json:"value"`
		} `json:"errors"`
	}
	if json.Unmarshal(w.Body.Bytes(), &p) != nil {
		t.Fatalf("answer %d: %s", w.Code, w.Body)
	}
	for _, e := range p.Errors {
		if e.Value != nil {
			t.Fatalf("a value is sent back: %s", w.Body)
		}
		fields = append(fields, e.Location)
	}
	return p.Detail, fields
}

// TestWebsiteProtectionChanges: what was typed goes to the account service in
// its one form, the answer is the new list, and the password is in no answer
// and not in the record of changes.
func TestWebsiteProtectionChanges(t *testing.T) {
	f, b, _, record, site := protectionFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	b.views[site.AccountID] = hostaccounts.ProtectionView{FoldersLeft: 30, UsersLeft: 64, BlockedLeft: 64,
		FileRules: []hostaccounts.FileRule{{Path: "/old/", Rule: "asks for a password", Source: "move"}}}
	got := protectionAnswer(t, websiteRequest(f.handler, "GET", sitePath(site, "protection"), nil, cookie, ""))
	if got.Folders == nil || got.Blocked == nil || len(got.FileRules) != 1 || got.FileRules[0].Source != "move" || got.YourAddress != "" || got.Revision != site.Revision || got.FoldersLeft != 30 {
		t.Fatalf("read %+v", got)
	}
	post := func(body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		body["expected_revision"] = got.Revision
		w := websiteRequest(f.handler, "POST", sitePath(site, "protection"), body, cookie, csrf)
		if strings.Contains(w.Body.String(), typedPassword) {
			t.Fatalf("the password comes back: %s", w.Body)
		}
		return w
	}
	got = protectionAnswer(t, post(map[string]any{"change": "protect_folder", "folder": " members", "user": " anna ", "password": typedPassword}))
	if len(got.Folders) != 1 || got.Folders[0].Path != "/members/" || !slices.Equal(got.Folders[0].Users, []string{"anna"}) || got.Revision != site.Revision+1 {
		t.Fatalf("protect %+v", got)
	}
	got = protectionAnswer(t, post(map[string]any{"change": "block_address", "address": "198.51.100.9", "note": " Spam "}))
	if len(got.Blocked) != 1 || got.Blocked[0] != (WebsiteBlockedAddress{Address: "198.51.100.9", Note: "Spam"}) {
		t.Fatalf("block %+v", got)
	}
	want := []hostaccounts.ProtectionInput{
		{Change: "protect_folder", Folder: "/members/", User: "anna", Password: typedPassword, ExpectedRevision: site.Revision, Reason: "Folder protected with a password on the website's page"},
		{Change: "block_address", Address: "198.51.100.9/32", Note: "Spam", ExpectedRevision: site.Revision + 1, Reason: "Address blocked on the website's page"},
	}
	if !slices.Equal(b.asked, want) || b.actors[0] != "local-operator" {
		t.Fatalf("asked %+v by %q", b.asked, b.actors)
	}
	// Each change has its own word in the record (activityVariants).
	for change := range protectionReasons {
		if !slices.Contains(activityVariants["change-website-protection"], strings.ReplaceAll(change, "_", "-")) {
			t.Errorf("%s has no word in the record of changes", change)
		}
	}
	record.Sync()
	page, err := record.List(activitylog.Query{})
	if err != nil {
		t.Fatal(err)
	}
	all, _ := json.Marshal(page.Items)
	if strings.Contains(string(all), typedPassword) || page.Items[1].Operation != "change-website-protection" || page.Items[1].Variant != "protect-folder" || page.Items[0].Variant != "block-address" || page.Items[0].IDs["domain"] != "example.com" {
		t.Fatalf("recorded %s", all)
	}
}

// TestWebsiteProtectionNamesTheField: each wrong field is named with what it
// must be, before the account service is asked.
func TestWebsiteProtectionNamesTheField(t *testing.T) {
	f, b, _, _, site := protectionFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	good := map[string]any{"change": "protect_folder", "folder": "members", "user": "anna", "password": typedPassword, "expected_revision": site.Revision}
	with := func(over map[string]any) map[string]any {
		body := map[string]any{}
		for k, v := range good {
			body[k] = v
		}
		for k, v := range over {
			if v == nil {
				delete(body, k)
			} else {
				body[k] = v
			}
		}
		return body
	}
	block := map[string]any{"change": "block_address", "folder": nil, "user": nil, "password": nil}
	for name, tc := range map[string]struct {
		body   map[string]any
		fields []string
	}{
		"path up":        {with(map[string]any{"folder": "../etc"}), []string{"body.folder"}},
		"everything":     {with(map[string]any{"folder": "/"}), []string{"body.folder"}},
		"percent":        {with(map[string]any{"folder": "%6dembers"}), []string{"body.folder"}},
		"all three":      {with(map[string]any{"folder": "/", "user": "a b", "password": "short"}), []string{"body.folder", "body.user", "body.password"}},
		"no password":    {with(map[string]any{"password": nil}), []string{"body.password"}},
		"unknown change": {with(map[string]any{"change": "delete"}), []string{"body.change"}},
		"too much":       {with(map[string]any{"change": "unprotect_folder"}), []string{"body.user", "body.password"}},
		"every address":  {with(map[string]any{"change": "block_address", "folder": nil, "user": nil, "password": nil, "address": "0.0.0.0/0"}), []string{"body.address"}},
		"IPv6":           {with(map[string]any{"change": "block_address", "folder": nil, "user": nil, "password": nil, "address": "2001:db8::1"}), []string{"body.address"}},
		"no address":     {with(block), []string{"body.address"}},
	} {
		w := websiteRequest(f.handler, "POST", sitePath(site, "protection"), tc.body, cookie, csrf)
		if _, fields := fieldProblems(t, w); w.Code != 422 || !slices.Equal(fields, tc.fields) || strings.Contains(w.Body.String(), typedPassword) || strings.Contains(w.Body.String(), `"short"`) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	// The strict body rule: an unknown field, one twice, another type.
	rev := fmt.Sprint(site.Revision)
	for name, body := range map[string]string{
		"unknown":  `{"change":"unprotect_folder","folder":"members","hash":"x","expected_revision":` + rev + `}`,
		"twice":    `{"change":"unprotect_folder","folder":"members","folder":"x","expected_revision":` + rev + `}`,
		"a number": `{"change":"protect_folder","folder":"members","user":"anna","password":12345678,"expected_revision":` + rev + `}`,
		"a text":   `{"change":"block_address","address":"198.51.100.9","confirm_own_address":"yes","expected_revision":` + rev + `}`,
	} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "protection"), body, cookie, csrf); w.Code != 422 || strings.Contains(w.Body.String(), "12345678") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "protection"), with(map[string]any{"expected_revision": site.Revision + 1}), cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), websiteStale) {
		t.Errorf("stale: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "protection"), with(map[string]any{"change": "block_address", "folder": nil, "user": nil, "password": nil, "address": "203.0.113.0/24"}), cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), "203.0.113.50, an address of this server") {
		t.Errorf("the server's public address: %d %s", w.Code, w.Body)
	}
	if len(b.asked) != 0 {
		t.Fatalf("the account service was asked: %+v", b.asked)
	}
}

// TestWebsiteProtectionRefusals: each reason the account service gives has a
// sentence and the field it is about, and every other failure its answer.
func TestWebsiteProtectionRefusals(t *testing.T) {
	f, b, _, _, site := protectionFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	body := map[string]any{"change": "add_user", "folder": "members", "user": "anna", "password": typedPassword, "expected_revision": site.Revision}
	for code, field := range map[string]string{
		hostaccounts.RefusedNoFolder: "folder", hostaccounts.RefusedFolderLink: "folder", hostaccounts.RefusedNotFolder: "folder", hostaccounts.RefusedFolderLocked: "folder",
		hostaccounts.RefusedProtected: "folder", hostaccounts.RefusedInside: "folder", hostaccounts.RefusedAround: "folder", hostaccounts.RefusedClosed: "folder",
		hostaccounts.RefusedFoldersFull: "folder", hostaccounts.RefusedUsersFull: "user", hostaccounts.RefusedNotProtected: "folder", hostaccounts.RefusedUserTaken: "user",
		hostaccounts.RefusedNoUser: "user", hostaccounts.RefusedLastUser: "user", hostaccounts.RefusedContainer: "folder", hostaccounts.RefusedServerAddress: "address",
		hostaccounts.RefusedBlocked: "address", hostaccounts.RefusedNotBlocked: "address", hostaccounts.RefusedBlockedFull: "address",
	} {
		b.refuse = &hostaccounts.ProtectionError{Code: code, At: "/other/"}
		w := websiteRequest(f.handler, "POST", sitePath(site, "protection"), body, cookie, csrf)
		if detail, fields := fieldProblems(t, w); w.Code != 409 || len(detail) < 40 || !slices.Equal(fields, []string{"body." + field}) {
			t.Errorf("%s: %d %s", code, w.Code, w.Body)
		}
	}
	for want, err := range map[int]error{422: hostaccounts.ErrWebRejected, 409: hostaccounts.ErrConflict, 503: hostaccounts.ErrRecovery, 404: hostaccounts.ErrNotFound} {
		b.refuse = err
		if w := websiteRequest(f.handler, "POST", sitePath(site, "protection"), body, cookie, csrf); w.Code != want {
			t.Errorf("%v: %d %s", err, w.Code, w.Body)
		}
	}
	b.refuse, b.read = nil, errors.New("gone")
	if w := websiteRequest(f.handler, "POST", sitePath(site, "protection"), body, cookie, csrf); w.Code != 503 || !strings.Contains(w.Body.String(), "The change was saved") {
		t.Errorf("saved, not read: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "GET", sitePath(site, "protection"), nil, cookie, ""); w.Code != 503 {
		t.Errorf("read: %d", w.Code)
	}
}

// TestWebsiteProtectionAsksBeforeLockingYouOut: from another machine, the
// address the request comes from is shown and blocked only when confirmed.
// The customer here is the website's own, over the panel's public listener.
func TestWebsiteProtectionAsksBeforeLockingYouOut(t *testing.T) {
	f, b, _, _, site := protectionFixture(t)
	admin, adminCSRF := websiteSignIn(t, f)
	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	over := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		return remoteRequest(remote, method, path, body, cookie, csrf)
	}
	cookie, csrf := customerSession(t, f, admin, adminCSRF, "anna", over, site.AccountID)
	if got := protectionAnswer(t, over("GET", sitePath(site, "protection"), nil, cookie, "")); got.YourAddress != "198.51.100.7" {
		t.Fatalf("your address %q", got.YourAddress)
	}
	for _, address := range []string{"198.51.100.7", "198.51.100.0/24"} {
		body := map[string]any{"change": "block_address", "address": address, "expected_revision": site.Revision}
		w := over("POST", sitePath(site, "protection"), body, cookie, csrf)
		if detail, fields := fieldProblems(t, w); w.Code != 409 || !slices.Equal(fields, []string{"body.confirm_own_address"}) || !strings.Contains(detail, "198.51.100.7") || len(b.asked) != 0 {
			t.Fatalf("%s: %d %s", address, w.Code, w.Body)
		}
	}
	w := over("POST", sitePath(site, "protection"), map[string]any{"change": "block_address", "address": "198.51.100.7", "confirm_own_address": true, "expected_revision": site.Revision}, cookie, csrf)
	if got := protectionAnswer(t, w); len(got.Blocked) != 1 || b.actors[0] != "customer:anna" {
		t.Fatalf("confirmed %+v by %q", got, b.actors)
	}
	// Which address is the server's own, a customer is not told: neither the
	// public one, known here, nor one the account service finds.
	w = over("POST", sitePath(site, "protection"), map[string]any{"change": "block_address", "address": "203.0.113.0/24", "expected_revision": site.Revision + 1}, cookie, csrf)
	b.refuse = &hostaccounts.ProtectionError{Code: hostaccounts.RefusedServerAddress, At: "192.0.2.77"}
	found := over("POST", sitePath(site, "protection"), map[string]any{"change": "block_address", "address": "192.0.2.0/24", "expected_revision": site.Revision + 1}, cookie, csrf)
	for _, w := range []*httptest.ResponseRecorder{w, found} {
		if detail, fields := fieldProblems(t, w); w.Code != 409 || !slices.Equal(fields, []string{"body.address"}) || !strings.Contains(detail, "block one of this server's own addresses.") || strings.Contains(w.Body.String(), "203.0.113.50") || strings.Contains(w.Body.String(), "192.0.2.77") {
			t.Fatalf("the server's own address: %d %s", w.Code, w.Body)
		}
	}
	b.refuse = nil
	// Over IPv6 there is no address to compare.
	six := func(r *http.Request) { r.RemoteAddr = "[2001:db8::7]:51234" }
	if got := protectionAnswer(t, remoteRequest(remote, "GET", sitePath(site, "protection"), nil, cookie, "", six)); got.YourAddress != "" {
		t.Fatalf("your address over IPv6 %q", got.YourAddress)
	}
}

// TestWebsiteProtectionOfAnotherCustomer: a customer reaches its own website
// only, and nobody without a session or the CSRF token.
func TestWebsiteProtectionOfAnotherCustomer(t *testing.T) {
	f, b, runner, _, site := protectionFixture(t)
	admin, adminCSRF := websiteSignIn(t, f)
	job := makeSite(t, runner, "other.example", "8.3")
	cookie, csrf := customerSession(t, f, admin, adminCSRF, "anna", loopback(f), job.Result.AccountID)
	body := map[string]any{"change": "unprotect_folder", "folder": "members", "expected_revision": site.Revision}
	for _, method := range []string{"GET", "POST"} {
		if w := websiteRequest(f.handler, method, sitePath(site, "protection"), body, cookie, csrf); w.Code != 404 {
			t.Errorf("%s of another's website: %d %s", method, w.Code, w.Body)
		}
		if w := websiteRequest(f.handler, method, sitePath(site, "protection"), body, nil, ""); w.Code != 401 {
			t.Errorf("%s signed out: %d", method, w.Code)
		}
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "protection"), body, admin, ""); w.Code != 403 {
		t.Errorf("without CSRF: %d", w.Code)
	}
	if len(b.asked) != 0 {
		t.Fatalf("the account service was asked: %+v", b.asked)
	}
}

// TestWebsiteProtectionFollowsThePlan: a plan without Domains is without it.
func TestWebsiteProtectionFollowsThePlan(t *testing.T) {
	c := newPlanToolsCustomer(t)
	c.without(t, "domains")
	for _, method := range []string{"GET", "POST"} {
		at := "/api/v1/websites/sites/" + c.less + "/protection"
		if code, body := c.ask(method, at, map[string]any{}); !planRefused(code, body) {
			t.Errorf("%s on a plan without domains: %d %s", method, code, body)
		}
		if code, body := c.ask(method, strings.Replace(at, c.less, c.all, 1), map[string]any{}); planRefused(code, body) {
			t.Errorf("%s on a full plan: %d %s", method, code, body)
		}
	}
}

// TestWebsiteProtectionWhenItCannotChange: suspended, or an account service
// from before this.
func TestWebsiteProtectionWhenItCannotChange(t *testing.T) {
	f, b, _, _, site := protectionFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	b.sitesBroker.mu.Lock()
	b.accounts[0].State = "suspended"
	b.sitesBroker.mu.Unlock()
	body := map[string]any{"change": "unprotect_folder", "folder": "members", "expected_revision": site.Revision}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "protection"), body, cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), "suspended") || len(b.asked) != 0 {
		t.Fatalf("suspended: %d %s", w.Code, w.Body)
	}
	old, _, _, _, site := actionsFixture(t)
	cookie, _ = websiteSignIn(t, old)
	if w := websiteRequest(old.handler, "GET", sitePath(site, "protection"), nil, cookie, ""); w.Code != 503 || !strings.Contains(w.Body.String(), "sifruno-broker") {
		t.Fatalf("no operation: %d %s", w.Code, w.Body)
	}
}
