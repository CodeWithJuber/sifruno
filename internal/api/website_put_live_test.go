package api

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitebackups"
)

// liveBroker is the backup broker that can also put a test copy live.
type liveBroker struct {
	*backupBroker
	fills  []string // "live from copy, files or both, as actor"
	fillEr error
	undoEr error
	left   bool // closed, because it was not put back
	open   bool // or open with a part of its copy
	kept   int  // how often it was said to stay
	hold   chan struct{}
}

func (b *liveBroker) CheckWordPressLive(context.Context, string, hostaccounts.WordPressLiveCheckInput, string) (hostaccounts.WordPressLiveCheck, error) {
	return hostaccounts.WordPressLiveCheck{}, nil
}

func (b *liveBroker) PutWordPressLive(_ context.Context, id string, in hostaccounts.WordPressLiveInput, actor string) (hostaccounts.WordPressLiveResult, error) {
	what := "both"
	if in.FilesOnly {
		what = "files"
	}
	b.bmu.Lock()
	b.fills = append(b.fills, id+" from "+in.Source+", "+what+", as "+actor)
	b.bmu.Unlock()
	if b.hold != nil {
		<-b.hold
	}
	return hostaccounts.WordPressLiveResult{Version: "7.1.5"}, b.fillEr
}

func (b *liveBroker) UndoWordPressLive(context.Context, string, hostaccounts.WordPressLiveUndoInput, string) (hostaccounts.WordPressLiveUndoResult, error) {
	b.left = b.undoEr != nil
	return hostaccounts.WordPressLiveUndoResult{Restored: true}, b.undoEr
}

func (b *liveBroker) WordPressLiveState(_ context.Context, _ string, in hostaccounts.WordPressLiveStateInput, _ string) (hostaccounts.WordPressLiveState, error) {
	if b.open && in.Keep {
		b.kept++
		return hostaccounts.WordPressLiveState{State: hostaccounts.LiveKept, Replaced: true}, nil
	}
	if b.open {
		return hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, SeenOpen: true, Replaced: true, Files: true, Database: true}, nil
	}
	if b.left {
		return hostaccounts.WordPressLiveState{State: hostaccounts.LiveFilling, Closed: true, Replaced: true}, nil
	}
	return hostaccounts.WordPressLiveState{State: hostaccounts.LiveDone, Replaced: true, Result: &hostaccounts.WordPressLiveResult{Version: "7.1.5"}}, nil
}

// liveRig is the reseller's panel with backups set up and a test copy of the
// reseller's website.
type liveRig struct {
	*resellerRig
	b            *liveBroker
	m            *sitebackups.Manager
	live, copied Website
}

func newLiveRig(t *testing.T) *liveRig {
	t.Helper()
	r := &liveRig{resellerRig: newResellerRig(t, 3)}
	r.b = &liveBroker{backupBroker: &backupBroker{sitesBroker: r.broker.planBroker.toolsBroker.sitesBroker, configured: true}}
	var err error
	if r.m, err = sitebackups.Open(filepath.Join(realTempDir(t), "site-backups.json"), r.b, siteRegistry{&sitesDatabases{}}); err != nil {
		t.Fatal(err)
	}
	r.m.SetHomeCheck(func(context.Context, string) (int, error) { return 200, nil }, time.Millisecond)
	r.m.SetLiveWaits(time.Microsecond)
	t.Cleanup(r.m.Wait)
	r.options.Backups = r.m
	r.handler = New(r.options)
	source, _ := r.site(t, r.admin, "agency.example")
	startedJob(t, r.copies(r.admin, r.first, source.Revision, "test.agency.example"))
	r.runner.Wait()
	r.read(t)
	return r
}

func (r *liveRig) read(t *testing.T) {
	t.Helper()
	r.live, _ = r.site(t, r.admin, "agency.example")
	r.copied, _ = r.site(t, r.admin, "test.agency.example")
}

func putLivePath(id string) string { return "/api/v1/websites/sites/" + id + "/put-live" }

func (r *liveRig) body(change map[string]any) map[string]any {
	body := map[string]any{"copy_account_id": r.copied.AccountID, "what": "both", "confirm_domain": "agency.example", "expected_revision": r.live.Revision, "expected_copy_revision": r.copied.Revision}
	maps.Copy(body, change)
	return body
}

func (r *liveRig) put(as login, change map[string]any) *httptest.ResponseRecorder {
	return r.post(as, putLivePath(r.first), r.body(change))
}

func (r *liveRig) state(t *testing.T, as login) WebsitePutLive {
	t.Helper()
	w := r.get(as, putLivePath(r.first))
	var out WebsitePutLive
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("read: %d %s", w.Code, w.Body)
	}
	return out
}

// Who has both websites puts the copy live: an admin, the reseller, and its
// customer. It is on record with both names.
func TestPutWebsiteCopyLive(t *testing.T) {
	r := newLiveRig(t)
	if got := r.state(t, r.bakery); !got.Configured || got.Running != nil || got.Last != nil {
		t.Fatalf("before: %+v", got)
	}
	for _, tc := range []struct {
		as    login
		actor string
		what  string
	}{{r.admin, "operator:local-operator", "both"}, {r.agency, "customer:agency", "files"}, {r.bakery, "customer:bakery", "both"}} {
		w := r.put(tc.as, map[string]any{"what": tc.what})
		var out websitePutLiveStarted
		if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Running.What != tc.what || out.Running.CopyDomain != "test.agency.example" {
			t.Fatalf("%s: %d %s", tc.actor, w.Code, w.Body)
		}
		r.m.Wait()
		if got := r.b.fills[len(r.b.fills)-1]; !strings.HasPrefix(got, r.first+" from "+r.copied.AccountID+", "+tc.what+", as ") || !strings.HasSuffix(got, tc.actor[strings.Index(tc.actor, ":")+1:]) {
			t.Errorf("%s: %s", tc.actor, got)
		}
		got := r.state(t, tc.as)
		if got.Running != nil || got.Last == nil || got.Last.Status != "succeeded" || got.Last.Website != sitebackups.LivePut || got.Last.Snapshot == "" || got.Last.CopyDomain != "test.agency.example" {
			t.Errorf("%s: %+v", tc.actor, got.Last)
		}
	}
	e := activityFixture{siteFixture: r.siteFixture, store: r.activity}.newest(t)
	wantEntry(t, e, "customer:bakery", false, "put-website-copy-live", map[string]string{"account_id": r.first, "domain": "agency.example", "copy_domain": "test.agency.example"}, 202)
	if e.Variant != "both" {
		t.Errorf("variant %q", e.Variant)
	}
}

// Every refusal leaves the live website alone.
func TestPutWebsiteCopyLiveRefused(t *testing.T) {
	r := newLiveRig(t)
	gone := strings.Repeat("e", 32)
	refused := func(name string, w *httptest.ResponseRecorder, code int, says string) {
		t.Helper()
		if _, detail := refusal(t, w); w.Code != code || !strings.Contains(detail, says) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	rivals, _ := r.site(t, r.admin, "shop.rival.example")
	refused("no pair", r.put(r.admin, map[string]any{"copy_account_id": r.others, "expected_copy_revision": rivals.Revision}), 409, putLiveNoPair)
	refused("itself", r.put(r.admin, map[string]any{"copy_account_id": r.first, "expected_copy_revision": r.live.Revision}), 409, putLiveNoPair)
	refused("the wrong way round", r.post(r.admin, putLivePath(r.copied.AccountID), r.body(map[string]any{"copy_account_id": r.first, "confirm_domain": "test.agency.example", "expected_revision": r.copied.Revision, "expected_copy_revision": r.live.Revision})), 409, putLiveNoPair)
	refused("no such copy", r.put(r.admin, map[string]any{"copy_account_id": gone}), 404, "not found")
	refused("no id", r.put(r.admin, map[string]any{"copy_account_id": "../x"}), 404, "not found")
	refused("another choice", r.put(r.admin, map[string]any{"what": "database"}), 422, putLiveWhat)
	refused("another domain typed", r.put(r.admin, map[string]any{"confirm_domain": "test.agency.example"}), 422, "agency.example, exactly")
	refused("no revision", r.put(r.admin, map[string]any{"expected_revision": 0}), 422, "expected_revision")
	refused("no revision of the copy", r.put(r.admin, map[string]any{"expected_copy_revision": 0}), 422, "expected_revision")
	refused("an old revision", r.put(r.admin, map[string]any{"expected_revision": r.live.Revision + 1}), 409, websiteStale)
	refused("an old revision of the copy", r.put(r.admin, map[string]any{"expected_copy_revision": r.copied.Revision + 1}), 409, putLiveCopyStale)
	refused("a field too many", r.put(r.admin, map[string]any{"snapshot": "x"}), 422, "Send only")

	// Who has one of the two, or none.
	refused("none of them", r.put(r.rival, nil), 404, "not found")
	give := func(ids ...string) {
		t.Helper()
		if w := r.post(r.admin, "/api/v1/session/customers/rival/websites", map[string]any{"websites": ids}); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	give(r.others, r.copied.AccountID)
	refused("the copy alone", r.put(r.rival, nil), 404, "not found")
	give(r.others, r.first)
	theirs, none := r.put(r.rival, nil), r.put(r.rival, map[string]any{"copy_account_id": gone})
	refused("the live website alone", theirs, 404, "not found")
	if theirs.Body.String() != none.Body.String() {
		t.Errorf("another's copy answers %s, none %s", theirs.Body, none.Body)
	}

	// Either of the two is not whole and live.
	for name, id := range map[string]string{"agency.example": r.first, "test.agency.example": r.copied.AccountID} {
		for state, code := range map[string]int{"suspended": 409, "recovery_required": 503, "creating": 409} {
			r.b.change(id, func(a *hostaccounts.Account) { a.State = state })
			says := name + " is"
			if state == "recovery_required" {
				says = "unfinished change"
			}
			refused(name+" "+state, r.put(r.admin, nil), code, says)
			refused(name+" "+state+", its customer", r.put(r.bakery, nil), code, says)
		}
		r.b.change(id, func(a *hostaccounts.Account) { a.State = "active" })
	}

	// No way back, so nothing starts.
	r.b.configured = false
	refused("no storage", r.put(r.admin, nil), 409, "Set it up under Backups")
	refused("no storage, a customer", r.put(r.bakery, nil), 409, "Ask whoever runs this server")
	if r.state(t, r.bakery).Configured {
		t.Error("the page is not told")
	}
	r.b.configured, r.b.statusErr = true, errors.New("socket closed")
	refused("no answer about it", r.put(r.admin, nil), 503, putLiveNotStarted)
	r.b.statusErr = nil

	if len(r.b.fills) != 0 || len(r.b.backups) != 0 {
		t.Fatalf("a refusal started something: %v %v", r.b.fills, r.b.backups)
	}

	// Busy, either of them.
	r.b.hold = make(chan struct{})
	if w := r.put(r.admin, nil); w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	refused("a second time", r.put(r.admin, nil), 409, putLiveBusy)
	w := r.post(r.admin, "/api/v1/websites/sites/"+r.copied.AccountID+"/backups", map[string]any{})
	refused("a backup of the copy meanwhile", w, 409, backupsBusy)
	if got := r.state(t, r.bakery); got.Running == nil || got.Running.CopyDomain != "test.agency.example" {
		t.Errorf("while it runs: %+v", got.Running)
	}
	if got := r.state(t, r.rival); got.Running == nil || got.Running.CopyDomain != "" || got.Running.Copy != "" {
		t.Errorf("who has not the copy learns its name: %+v", got.Running)
	}
	close(r.b.hold)
	r.m.Wait()
	r.b.hold = nil
	if got := r.state(t, r.rival).Last; got == nil || got.CopyDomain != "" || strings.Contains(got.Message+got.Next+got.Detail, "test.agency.example") || !strings.Contains(got.Message, "the test copy") {
		t.Errorf("after it: %+v", got)
	}
}

// A website that could not be put back says so, to its customer too, and no
// other copy starts.
func TestPutWebsiteCopyLiveLeftClosed(t *testing.T) {
	r := newLiveRig(t)
	r.b.fillEr, r.b.undoEr = &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyFiles}, &hostaccounts.BackupError{Step: "space", Detail: "disk full"}
	if w := r.put(r.admin, nil); w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r.m.Wait()
	got := r.state(t, r.bakery).Last
	if got == nil || got.Website != sitebackups.LiveClosed || got.Snapshot == "" || !got.PutBack || !strings.Contains(got.Next, got.Snapshot[:8]) {
		t.Fatalf("%+v", got)
	}
	if w := r.put(r.admin, nil); w.Code != 409 || !strings.Contains(w.Body.String(), "was not put back") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// Whoever has it asks for it again, once the cause is gone.
	undo := putLivePath(r.first) + "-undo"
	body := func(change map[string]any) map[string]any {
		out := map[string]any{"confirm_domain": "agency.example", "expected_revision": r.live.Revision, "expected_website": "closed"}
		maps.Copy(out, change)
		return out
	}
	for name, tc := range map[string]struct {
		change map[string]any
		status int
		says   string
	}{
		"another domain":       {map[string]any{"confirm_domain": "test.agency.example"}, 422, "exactly to confirm"},
		"an older page":        {map[string]any{"expected_revision": r.live.Revision + 7}, 409, "Reload"},
		"seen as open":         {map[string]any{"expected_website": "live"}, 409, "opened or closed"},
		"without the revision": {map[string]any{"expected_revision": 0}, 422, ""},
	} {
		if w := r.post(r.bakery, undo, body(tc.change)); w.Code != tc.status || !strings.Contains(w.Body.String(), tc.says) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	token := createToken(t, r.handler, r.admin.cookie, r.admin.csrf, "Script").Token
	if w := clientRequest(r.handler, false, "POST", undo, token, body(nil)); w.Code != 403 || problem(w) != "token_not_allowed" {
		t.Errorf("with a token: %d %s", w.Code, w.Body)
	}
	if w := r.post(r.bakery, putLivePath(r.copied.AccountID)+"-undo", map[string]any{"confirm_domain": "test.agency.example", "expected_revision": r.copied.Revision, "expected_website": "closed"}); w.Code != 409 || !strings.Contains(w.Body.String(), "nothing to put back") {
		t.Errorf("one that is whole: %d %s", w.Code, w.Body)
	}
	r.b.undoEr = nil
	w := r.post(r.bakery, undo, body(nil))
	var out websitePutLiveStarted
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Running.Phase != sitebackups.LiveRestoring {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r.m.Wait()
	if got = r.state(t, r.bakery).Last; got == nil || got.Website != sitebackups.LiveRestored || got.PutBack {
		t.Fatalf("%+v", got)
	}
	e := activityFixture{siteFixture: r.siteFixture, store: r.activity}.newest(t)
	wantEntry(t, e, "customer:bakery", false, "put-website-back", map[string]string{"account_id": r.first, "domain": "agency.example"}, 202)
}

// An open website that was not put back can be said to stay as it is, by whoever
// may put it back. That is on record under its own words.
func TestKeepAWebsiteAsItIs(t *testing.T) {
	r := newLiveRig(t)
	r.b.fillEr, r.b.undoEr = &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyFiles}, &hostaccounts.BackupError{Step: "space", Detail: "disk full"}
	if w := r.put(r.admin, nil); w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r.m.Wait()
	undo := putLivePath(r.first) + "-undo"
	keep := func(as login, seen, domain string) *httptest.ResponseRecorder {
		return r.post(as, undo, map[string]any{"confirm_domain": domain, "expected_revision": r.live.Revision, "expected_website": seen, "keep": true})
	}
	for name, w := range map[string]*httptest.ResponseRecorder{"a closed one": keep(r.bakery, "closed", "agency.example"), "one that is closed by now": keep(r.bakery, "live", "agency.example")} {
		if w.Code != 409 || !strings.Contains(w.Body.String(), "opened or closed") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	r.b.open = true
	if w := keep(r.bakery, "live", "test.agency.example"); w.Code != 422 {
		t.Errorf("another domain: %d %s", w.Code, w.Body)
	}
	if w := keep(r.rival, "live", "agency.example"); w.Code != 404 {
		t.Errorf("another customer: %d %s", w.Code, w.Body)
	}
	if r.b.kept != 0 {
		t.Fatal("a refusal kept it")
	}
	if w := keep(r.bakery, "live", "agency.example"); w.Code != 202 || !strings.Contains(w.Body.String(), `"running":null`) || r.b.kept != 1 {
		t.Fatalf("%d %s, kept %d times", w.Code, w.Body, r.b.kept)
	}
	e := activityFixture{siteFixture: r.siteFixture, store: r.activity}.newest(t)
	wantEntry(t, e, "customer:bakery", false, "put-website-back", map[string]string{"account_id": r.first, "domain": "agency.example"}, 202)
	if e.Variant != "keep" {
		t.Errorf("variant %q", e.Variant)
	}
	if got := r.state(t, r.bakery).Last; got == nil || got.PutBack || got.NoWayBack || !strings.Contains(got.Message, "stays as it is now") {
		t.Errorf("%+v", got)
	}
	if w := keep(r.bakery, "live", "agency.example"); w.Code != 409 || !strings.Contains(w.Body.String(), "nothing to put back") {
		t.Errorf("a second time: %d %s", w.Code, w.Body)
	}
	if w := r.put(r.admin, nil); w.Code != 202 {
		t.Errorf("another copy: %d %s", w.Code, w.Body)
	}
	r.m.Wait()
}

// An API token puts nothing live: it may not restore a website either.
func TestPutWebsiteCopyLiveNotForATokenOrAPlanWithout(t *testing.T) {
	r := newLiveRig(t)
	token := createToken(t, r.handler, r.admin.cookie, r.admin.csrf, "Script").Token
	for _, method := range []string{"GET", "POST"} {
		if w := clientRequest(r.handler, false, method, putLivePath(r.first), token, r.body(nil)); w.Code != 403 || problem(w) != "token_not_allowed" {
			t.Errorf("%s with a token: %d %s", method, w.Code, w.Body)
		}
	}
	saved, err := r.plans.Read()
	if err != nil {
		t.Fatal(err)
	}
	body := planBody("Plain", 2048, 1024, saved.Revision)
	body["tools_off"] = []string{"backups"}
	if w := r.post(r.admin, plansPath, body); w.Code != 200 {
		t.Fatalf("plan: %d %s", w.Code, w.Body)
	}
	r.b.change(r.first, func(a *hostaccounts.Account) { a.Plan = "Plain" })
	if w := r.put(r.bakery, nil); w.Code != 403 || problem(w) != "not_in_plan" {
		t.Errorf("a plan without backups: %d %s", w.Code, w.Body)
	}
	if w := r.get(r.bakery, putLivePath(r.first)); w.Code != 200 {
		t.Errorf("how it went: %d %s", w.Code, w.Body)
	}
	if len(r.b.fills) != 0 {
		t.Fatal(r.b.fills)
	}
}
