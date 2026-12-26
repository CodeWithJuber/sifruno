package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/suspendnote"
	"sifruno/internal/wizard"
)

// suspendNoteFixture is the actions fixture's panel with a suspension
// reason store in a temporary state folder.
func suspendNoteFixture(t *testing.T) (siteFixture, *wizard.Runner, *sitesBroker, *suspendnote.Store, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	store, err := suspendnote.Open(filepath.Join(realTempDir(t), "suspend-notes"))
	if err != nil {
		t.Fatal(err)
	}
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, SuspendNotes: store, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, runner, broker, store, site
}

func stateBody(state string, revision uint64, reason ...string) map[string]any {
	body := map[string]any{"state": state, "expected_revision": revision}
	if len(reason) > 0 {
		body["reason"] = reason[0]
	}
	return body
}

// noNote fails unless the store keeps nothing for the site.
func noNote(t *testing.T, store *suspendnote.Store, id string) {
	t.Helper()
	if n, ok, err := store.Get(id); ok || err != nil {
		t.Fatalf("note kept: %+v %v", n, err)
	}
}

// Suspended with a reason: the reason is trimmed and kept with the time and
// who; the answer, a later read and the list all carry it. The account
// service gets its own internal reason, never the customer's.
func TestSuspendWithAReasonIsKeptAndShown(t *testing.T) {
	f, _, broker, store, site := suspendNoteFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	before := time.Now().Add(-time.Second)
	got := decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", site.Revision, "  Invoice 1042 is unpaid <b>now</b> "), cookie, csrf))
	if got.State != "suspended" || got.Suspension == nil || got.Suspension.Reason != "Invoice 1042 is unpaid <b>now</b>" || got.Suspension.SuspendedBy != "local-operator" || got.SuspensionWarning != "" {
		t.Fatalf("answer %+v %+v", got, got.Suspension)
	}
	at, err := time.Parse(time.RFC3339, got.Suspension.SuspendedAt)
	if err != nil || at.Before(before.Truncate(time.Second)) || at.After(time.Now()) {
		t.Fatalf("suspended_at %q", got.Suspension.SuspendedAt)
	}
	want := fmt.Sprintf(`state %s suspended rev=%d reason="Suspended on the website's page" actor=local-operator`, site.AccountID, site.Revision)
	if !slices.Equal(broker.changes, []string{want}) {
		t.Fatalf("the account service got %q", broker.changes)
	}
	n, ok, err := store.Get(site.AccountID)
	if err != nil || !ok || n.Reason != "Invoice 1042 is unpaid <b>now</b>" || n.By != "local-operator" || n.Revision != got.Revision {
		t.Fatalf("kept %+v %v %v", n, ok, err)
	}
	one := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, ""))
	if one.Suspension == nil || *one.Suspension != *got.Suspension || one.SuspensionWarning != "" {
		t.Fatalf("read %+v", one.Suspension)
	}
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, "")
	list := decodeSites(t, w.Body.Bytes())
	if len(list) != 1 || list[0].Suspension == nil || *list[0].Suspension != *got.Suspension {
		t.Fatalf("list %s", w.Body.String())
	}
	// The reason goes out as a JSON string, never as a page: the panel
	// draws it as text.
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content type %q", ct)
	}
}

// Without a reason the suspension works as before; the time is still kept
// and the reason is empty.
func TestSuspendWithoutAReason(t *testing.T) {
	f, _, _, store, site := suspendNoteFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", site.Revision), cookie, csrf)
	got := decodeDetail(t, w)
	if got.State != "suspended" || got.Suspension == nil || got.Suspension.Reason != "" || !strings.Contains(w.Body.String(), `"reason":""`) {
		t.Fatalf("answer %s", w.Body.String())
	}
	if n, ok, _ := store.Get(site.AccountID); !ok || n.Reason != "" {
		t.Fatalf("kept %+v", n)
	}
}

// Applying the suspension again without a reason key keeps the reason; with
// one replaces it; with an empty one removes it. Since when stays. Resuming
// removes the note.
func TestSuspendAgainKeepsReplacesOrClearsTheReason(t *testing.T) {
	f, _, broker, store, site := suspendNoteFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	post := func(body map[string]any) WebsiteDetail {
		t.Helper()
		return decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "state"), body, cookie, csrf))
	}
	first := post(stateBody("suspended", site.Revision, "Invoice 1042 is unpaid"))
	since := first.Suspension.SuspendedAt
	kept := post(stateBody("suspended", first.Revision))
	if kept.Suspension == nil || kept.Suspension.Reason != "Invoice 1042 is unpaid" || kept.Suspension.SuspendedAt != since {
		t.Fatalf("again without a reason %+v", kept.Suspension)
	}
	replaced := post(stateBody("suspended", kept.Revision, "Abuse report 77"))
	if replaced.Suspension == nil || replaced.Suspension.Reason != "Abuse report 77" || replaced.Suspension.SuspendedAt != since {
		t.Fatalf("again with a reason %+v", replaced.Suspension)
	}
	cleared := post(stateBody("suspended", replaced.Revision, "   "))
	if cleared.Suspension == nil || cleared.Suspension.Reason != "" || cleared.Suspension.SuspendedAt != since {
		t.Fatalf("again with an empty reason %+v", cleared.Suspension)
	}
	// Each was a suspension applied again, journaled with the internal text.
	for _, change := range broker.changes[1:] {
		if !strings.Contains(change, `reason="Suspension applied again on the website's page"`) {
			t.Fatalf("broker changes %q", broker.changes)
		}
	}
	resumed := post(stateBody("active", cleared.Revision))
	if resumed.State != "active" || resumed.Suspension != nil {
		t.Fatalf("resumed %+v", resumed)
	}
	noNote(t, store, site.AccountID)
	// Suspended again later: a new suspension, with no old reason.
	again := post(stateBody("suspended", resumed.Revision))
	if again.Suspension == nil || again.Suspension.Reason != "" {
		t.Fatalf("a new suspension %+v", again.Suspension)
	}
}

// A reason the panel cannot keep is refused before anything changes: the
// site stays live and nothing is kept.
func TestSuspendReasonRefusals(t *testing.T) {
	f, _, broker, store, site := suspendNoteFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	for name, tc := range map[string]struct {
		body   any
		status int
		detail string
	}{
		"201 letters":       {stateBody("suspended", site.Revision, strings.Repeat("é", 201)), 422, "The reason is 201 letters long; it can be at most 200. Shorten it. Nothing changed."},
		"a line break":      {stateBody("suspended", site.Revision, "Unpaid\ninvoice"), 422, "The reason has a line break. Write it on one line. Nothing changed."},
		"a line separator":  {stateBody("suspended", site.Revision, "Unpaid invoice"), 422, "The reason has a line break. Write it on one line. Nothing changed."},
		"a control char":    {stateBody("suspended", site.Revision, "Unpaid\x07"), 422, "The reason has a control character, such as a tab. Remove it. Nothing changed."},
		"a reason to live":  {stateBody("active", site.Revision, "Paid"), 422, websiteReasonOnResume},
		"an empty to live":  {stateBody("active", site.Revision, ""), 422, websiteReasonOnResume},
		"a reason not text": {fmt.Sprintf(`{"state":"suspended","expected_revision":%d,"reason":1042}`, site.Revision), 422, "reason must be text."},
		"a null reason":     {fmt.Sprintf(`{"state":"suspended","expected_revision":%d,"reason":null}`, site.Revision), 422, "reason must be text."},
		"an unknown key":    {fmt.Sprintf(`{"state":"suspended","expected_revision":%d,"note":"x"}`, site.Revision), 422, "The request has a field this form does not use. Send only state, expected_revision and reason."},
	} {
		w := websiteRequest(f.handler, "POST", sitePath(site, "state"), tc.body, cookie, csrf)
		if w.Code != tc.status || problemDetail(t, w) != tc.detail {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if len(broker.changes) != 0 {
		t.Fatalf("a refused request reached the account service: %q", broker.changes)
	}
	if one := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, "")); one.State != "active" || one.Suspension != nil {
		t.Fatalf("after refusals %+v", one)
	}
	noNote(t, store, site.AccountID)
}

// A stale revision changes nothing and keeps the old reason; so does an
// account service that refuses the suspension. A first suspend it refuses
// keeps no reason.
func TestSuspendReasonOnlyAfterTheAccountServiceSuspends(t *testing.T) {
	f, _, broker, store, site := suspendNoteFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	broker.changeErr = hostaccounts.ErrWebRejected
	w := websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", site.Revision, "Invoice 1042 is unpaid"), cookie, csrf)
	if w.Code != 422 || !strings.Contains(problemDetail(t, w), "the site was not suspended") {
		t.Fatalf("refused: %d %s", w.Code, w.Body.String())
	}
	noNote(t, store, site.AccountID)
	broker.changeErr = nil

	first := decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", site.Revision, "Invoice 1042 is unpaid"), cookie, csrf))
	kept, _, _ := store.Get(site.AccountID)
	w = websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", site.Revision, "From an old tab"), cookie, csrf)
	if w.Code != 409 || problemDetail(t, w) != websiteStale {
		t.Fatalf("stale: %d %s", w.Code, w.Body.String())
	}
	broker.changeErr = hostaccounts.ErrConflict
	w = websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", first.Revision, "While busy"), cookie, csrf)
	if w.Code != 409 || problemDetail(t, w) != websiteBusy {
		t.Fatalf("busy: %d %s", w.Code, w.Body.String())
	}
	broker.changeErr = nil
	if now, _, _ := store.Get(site.AccountID); now != kept {
		t.Fatalf("the reason changed: %+v", now)
	}
}

// Without a store a suspension without a reason works as before; one with
// a reason is refused with 503 and changes nothing.
func TestSuspendReasonWithoutAStore(t *testing.T) {
	f, _, broker, _, site := actionsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", site.Revision, "Invoice 1042 is unpaid"), cookie, csrf)
	if w.Code != 503 || problemDetail(t, w) != websiteReasonNoStore || len(broker.changes) != 0 {
		t.Fatalf("with a reason: %d %s %q", w.Code, w.Body.String(), broker.changes)
	}
	got := decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", site.Revision), cookie, csrf))
	if got.State != "suspended" || got.Suspension != nil {
		t.Fatalf("without a reason %+v", got)
	}
}

// A damaged notes file is never overwritten. The suspension still happens
// and its answer says so, with a warning that the reason was not kept; the
// reads show no reason and do not fail.
func TestSuspendReasonWithADamagedFile(t *testing.T) {
	f, _, _, store, site := suspendNoteFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	if err := os.WriteFile(store.Path(), []byte("{damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	got := decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", site.Revision, "Invoice 1042 is unpaid"), cookie, csrf))
	if got.State != "suspended" || got.Suspension != nil || !strings.HasPrefix(got.SuspensionWarning, "The website is suspended, but the panel could not keep the reason you gave, so its customer sees no reason.") {
		t.Fatalf("answer %+v", got)
	}
	if strings.Contains(got.SuspensionWarning, "not suspended") {
		t.Fatalf("the warning says it was not suspended: %q", got.SuspensionWarning)
	}
	one := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, ""))
	if one.State != "suspended" || one.Suspension != nil || one.SuspensionWarning != "" {
		t.Fatalf("read %+v", one)
	}
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, ""); w.Code != 200 {
		t.Fatalf("list %d", w.Code)
	}
	// Resuming works too and leaves the file as it is.
	if resumed := decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("active", got.Revision), cookie, csrf)); resumed.State != "active" {
		t.Fatalf("resume %+v", resumed)
	}
	if raw, _ := os.ReadFile(store.Path()); string(raw) != "{damaged" {
		t.Fatalf("overwritten: %q", raw)
	}
}

// A reason whose save fails when an older one is still kept says the
// customer still sees the older one.
func TestSuspendReasonNotKeptOverAnOlderOne(t *testing.T) {
	if got := websiteReasonNotKept(true); !strings.Contains(got, "so its customer still sees the reason given before") || !strings.HasPrefix(got, "The website is suspended") {
		t.Fatal(got)
	}
}

// Deleting the website removes its note.
func TestDeleteRemovesTheSuspensionReason(t *testing.T) {
	f, _, _, store, site := suspendNoteFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	got := decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", site.Revision, "Invoice 1042 is unpaid"), cookie, csrf))
	w := websiteRequest(f.handler, "POST", sitePath(site, "delete"), map[string]any{"confirm_domain": "example.com", "expected_revision": got.Revision}, cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("delete %d %s", w.Code, w.Body.String())
	}
	noNote(t, store, site.AccountID)
}

// Resumed elsewhere (the Hosting accounts screen, a billing script on the
// accounts API): the next read finds the site live at a newer revision and
// removes the note, so a later suspension never shows the old reason. A
// note for a hosting account that is no longer a website is never shown.
func TestSuspendReasonForgottenWhenResumedElsewhere(t *testing.T) {
	f, _, broker, store, site := suspendNoteFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", site.Revision, "Invoice 1042 is unpaid"), cookie, csrf))
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "active"; a.Revision++ })
	if one := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, "")); one.Suspension != nil {
		t.Fatalf("live %+v", one.Suspension)
	}
	noNote(t, store, site.AccountID)
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "suspended"; a.Revision++ })
	if one := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, "")); one.Suspension != nil {
		t.Fatalf("suspended elsewhere shows %+v", one.Suspension)
	}
	// A note left for an account that is gone is not listed anywhere.
	if err := store.Put(strings.Repeat("e", 32), suspendnote.Note{Reason: "Orphan", Revision: 1}); err != nil {
		t.Fatal(err)
	}
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, ""); strings.Contains(w.Body.String(), "Orphan") {
		t.Fatalf("orphan shown: %s", w.Body.String())
	}
}

// The Hosting accounts screen changes the state on its own route, which
// takes no reason for the customer. Resumed and suspended again there, with
// no read of the website in between, the reason kept before is gone: it
// belonged to a suspension that has ended.
func TestSuspendReasonForgottenOnTheAccountsRoute(t *testing.T) {
	f, _, _, store, site := suspendNoteFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	got := decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", site.Revision, "Invoice 1042 is unpaid"), cookie, csrf))
	revision := got.Revision
	for _, state := range []string{"active", "suspended"} {
		w := websiteRequest(f.handler, "POST", "/api/v1/accounts/"+site.AccountID+"/state", map[string]any{"state": state, "expected_revision": revision, "reason": "billing"}, cookie, csrf)
		if w.Code != 200 {
			t.Fatalf("%s on the accounts route: %d %s", state, w.Code, w.Body.String())
		}
		var account hostaccounts.Account
		if err := json.Unmarshal(w.Body.Bytes(), &account); err != nil {
			t.Fatal(err)
		}
		revision = account.Revision
		noNote(t, store, site.AccountID)
	}
	if one := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, "")); one.State != "suspended" || one.Suspension != nil {
		t.Fatalf("suspended on the accounts route shows %q %+v", one.State, one.Suspension)
	}
}

// A customer reads its own website's reason, without who suspended it, and
// never another website's: not in the list, not by its address. It cannot
// suspend or change a reason; neither can an admin viewing as it.
func TestCustomerSeesOnlyItsOwnSuspensionReason(t *testing.T) {
	f, runner, broker, store, site := suspendNoteFixture(t)
	other := makeSite(t, runner, "other.example", "8.3")
	otherSite := Website{AccountID: other.Result.AccountID}
	adminCookie, adminCSRF := websiteSignIn(t, f)
	mine := decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", site.Revision, "Invoice 1042 is unpaid"), adminCookie, adminCSRF))
	broker.mu.Lock()
	otherRevision := broker.accounts[slices.IndexFunc(broker.accounts, func(a hostaccounts.Account) bool { return a.ID == other.Result.AccountID })].Revision
	broker.mu.Unlock()
	decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(otherSite, "state"), stateBody("suspended", otherRevision, "Secret reason of another customer"), adminCookie, adminCSRF))

	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	reads := func(label string, request func(method, path string, body any) *httptest.ResponseRecorder) {
		t.Helper()
		w := request("GET", "/api/v1/websites/sites", nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), "Secret reason") || strings.Contains(w.Body.String(), "suspended_by") || strings.Contains(w.Body.String(), "local-operator") {
			t.Fatalf("%s list: %d %s", label, w.Code, w.Body.String())
		}
		list := decodeSites(t, w.Body.Bytes())
		if len(list) != 1 || list[0].AccountID != site.AccountID || list[0].Suspension == nil || list[0].Suspension.Reason != "Invoice 1042 is unpaid" || list[0].Suspension.SuspendedAt != mine.Suspension.SuspendedAt {
			t.Fatalf("%s list %+v", label, list)
		}
		one := decodeDetail(t, request("GET", "/api/v1/websites/sites/"+site.AccountID, nil))
		if one.Suspension == nil || one.Suspension.Reason != "Invoice 1042 is unpaid" || one.Suspension.SuspendedBy != "" {
			t.Fatalf("%s own read %+v", label, one.Suspension)
		}
		w = request("GET", "/api/v1/websites/sites/"+other.Result.AccountID, nil)
		if w.Code != 404 || strings.Contains(w.Body.String(), "Secret reason") {
			t.Fatalf("%s other read: %d %s", label, w.Code, w.Body.String())
		}
		for _, body := range []map[string]any{stateBody("suspended", mine.Revision, "Mine now"), stateBody("suspended", mine.Revision, ""), stateBody("active", mine.Revision)} {
			if w := request("POST", sitePath(site, "state"), body); w.Code != 403 || problem(w) != "customer_not_allowed" {
				t.Fatalf("%s changes the state: %d %s", label, w.Code, w.Body.String())
			}
		}
	}
	reads("customer", func(method, path string, body any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, method, path, body, cookie, csrf)
	})
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body.String())
	}
	reads("viewing as", func(method, path string, body any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, method, path, body, adminCookie, adminCSRF)
	})
	if n, _, _ := store.Get(site.AccountID); n.Reason != "Invoice 1042 is unpaid" {
		t.Fatalf("a refused change touched the reason: %+v", n)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as/end", map[string]string{}, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("end view as: %d", w.Code)
	}
	// The admin's own view names who suspended it.
	if one := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, adminCookie, "")); one.Suspension == nil || one.Suspension.SuspendedBy != "local-operator" {
		t.Fatalf("admin read %+v", one.Suspension)
	}
}

// Without a session nothing is read or kept; a change without the CSRF
// header or from another origin is refused and keeps nothing. An API token
// (a billing module) may suspend with a reason; the operator's journal names
// a token's change as the local operator, and so does the note.
func TestSuspendReasonAdmission(t *testing.T) {
	f, _, broker, store, site := suspendNoteFixture(t)
	body := stateBody("suspended", site.Revision, "Invoice 1042 is unpaid")
	if w := websiteRequest(f.handler, "POST", sitePath(site, "state"), body, nil, ""); w.Code != 401 {
		t.Fatalf("no session: %d", w.Code)
	}
	cookie, csrf := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "POST", sitePath(site, "state"), body, cookie, ""); w.Code != 403 || problem(w) != "csrf_invalid" {
		t.Fatalf("no CSRF: %d %s", w.Code, w.Body.String())
	}
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "http://127.0.0.1:8080"+sitePath(site, "state"), strings.NewReader(string(raw)))
	r.RemoteAddr, r.Header["Origin"], r.Header["Content-Type"], r.Header["X-Csrf-Token"] = "127.0.0.1:14000", []string{"http://evil.example"}, []string{"application/json"}, []string{csrf}
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 || problem(w) != "origin_not_allowed" {
		t.Fatalf("other origin: %d %s", w.Code, w.Body.String())
	}
	if len(broker.changes) != 0 {
		t.Fatalf("a refused request reached the account service: %q", broker.changes)
	}
	noNote(t, store, site.AccountID)

	w = websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "Billing", "expires_in_days": 30}, cookie, csrf)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil || created.Token == "" {
		t.Fatalf("create token: %d", w.Code)
	}
	w = clientRequest(f.handler, false, "POST", sitePath(site, "state"), created.Token, body)
	got := decodeDetail(t, w)
	if got.State != "suspended" || got.Suspension == nil || got.Suspension.Reason != "Invoice 1042 is unpaid" || got.Suspension.SuspendedBy != "local-operator" {
		t.Fatalf("token suspend %+v", got.Suspension)
	}
}

// mailPendingBroker answers each state change as the broker does while the
// mail server is stopped.
type mailPendingBroker struct{ *sitesBroker }

func (b mailPendingBroker) SetState(ctx context.Context, id string, in hostaccounts.StateInput, actor string) (hostaccounts.Account, error) {
	a, err := b.sitesBroker.SetState(ctx, id, in, actor)
	a.MailboxesPending = err == nil
	return a, err
}

// A suspend whose mailboxes do not follow yet is a suspend: its reason is
// kept, and the answer says what may still happen.
func TestSuspendWithTheMailServerStopped(t *testing.T) {
	f, runner, broker, store, site := suspendNoteFixture(t)
	f.handler = New(Options{Operator: f.manager, Accounts: mailPendingBroker{broker}, Wizard: runner, SuspendNotes: store, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, csrf := websiteSignIn(t, f)
	got := decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("suspended", site.Revision, "Invoice 12 is unpaid"), cookie, csrf))
	if got.State != "suspended" || got.Suspension == nil || got.Suspension.Reason != "Invoice 12 is unpaid" || got.SuspensionWarning != websiteMailboxesPending["suspended"] {
		t.Fatalf("answer %+v %+v", got, got.Suspension)
	}
	got = decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "state"), stateBody("active", got.Revision), cookie, csrf))
	if got.State != "active" || got.SuspensionWarning != websiteMailboxesPending["active"] {
		t.Fatalf("answer %+v", got)
	}
}
