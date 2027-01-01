package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sifruno/internal/adminnote"
	"sifruno/internal/hostaccounts"
)

// noteFixture is the panel with one website (example.com), a record of
// changes and a store of notes in a temporary state folder.
func noteFixture(t *testing.T) (activityFixture, *adminnote.Store) {
	t.Helper()
	a := newActivityFixture(t)
	store, err := adminnote.Open(filepath.Join(realTempDir(t), "admin-notes"))
	if err != nil {
		t.Fatal(err)
	}
	a.options.Notes = store
	a.handler = New(a.options)
	return a, store
}

func noteBody(text string, seen uint64) map[string]any {
	return map[string]any{"note": text, "expected_note_revision": seen}
}

func savedNote(t *testing.T, w *httptest.ResponseRecorder) WebsiteNoteSaved {
	t.Helper()
	var got WebsiteNoteSaved
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.AccountID == "" {
		t.Fatalf("note answer %d: %s", w.Code, w.Body.String())
	}
	return got
}

// The access key's session becomes the admin's own.
func becomeAdmin(t *testing.T, h http.Handler, cookie *http.Cookie, csrf, username string) {
	t.Helper()
	w := websiteRequest(h, "POST", "/api/v1/session/setup/totp", map[string]string{"username": username}, cookie, csrf)
	var secret struct {
		Secret string `json:"secret"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &secret) != nil {
		t.Fatalf("begin setup: %d", w.Code)
	}
	body := map[string]string{"username": username, "password": "a long enough password", "totp_code": testCode(secret.Secret, time.Now().Unix()/30)}
	if w := websiteRequest(h, "POST", "/api/v1/session/setup/admin", body, cookie, csrf); w.Code != 200 {
		t.Fatalf("finish setup: %d %s", w.Code, w.Body.String())
	}
}

// An admin writes a note, changes it and removes it. The list and the
// website's own read carry it, with who and when, and nothing else of the
// website changes. The record of changes names the job and never the words.
func TestWebsiteNoteIsWrittenChangedAndRemoved(t *testing.T) {
	a, _ := noteFixture(t)
	cookie, csrf := websiteSignIn(t, a.siteFixture)
	path, one := sitePath(a.site, "note"), "/api/v1/websites/sites/"+a.site.AccountID
	read := func() (WebsiteDetail, Website) {
		t.Helper()
		sites := decodeSites(t, websiteRequest(a.handler, "GET", "/api/v1/websites/sites", nil, cookie, "").Body.Bytes())
		if len(sites) != 1 {
			t.Fatalf("list %+v", sites)
		}
		return decodeDetail(t, websiteRequest(a.handler, "GET", one, nil, cookie, "")), sites[0]
	}
	if detail, row := read(); detail.Note != nil || row.Note != nil || detail.NoteUnknown || row.NoteUnknown {
		t.Fatalf("before %+v %+v", detail.Note, row.Note)
	}
	first := savedNote(t, websiteRequest(a.handler, "POST", path, noteBody("  Pays by <b>bank</b> transfer\r\nAsk before an update  ", 0), cookie, csrf))
	if first.Note == nil || first.Note.Text != "Pays by <b>bank</b> transfer\nAsk before an update" || first.Note.ChangedBy != "" || first.Note.Revision == 0 {
		t.Fatalf("first %+v", first.Note)
	}
	if at, err := time.Parse(time.RFC3339, first.Note.ChangedAt); err != nil || time.Since(at) > time.Minute {
		t.Fatalf("changed_at %q", first.Note.ChangedAt)
	}
	detail, row := read()
	if detail.Note == nil || row.Note == nil || *detail.Note != *first.Note || *row.Note != *first.Note {
		t.Fatalf("read %+v %+v", detail.Note, row.Note)
	}
	if detail.Revision != a.site.Revision {
		t.Fatalf("the website's revision moved from %d to %d", a.site.Revision, detail.Revision)
	}

	becomeAdmin(t, a.handler, cookie, csrf, "amina")
	second := savedNote(t, websiteRequest(a.handler, "POST", path, noteBody("Pays by card", first.Note.Revision), cookie, csrf))
	if second.Note == nil || second.Note.Text != "Pays by card" || second.Note.ChangedBy != "amina" || second.Note.Revision == first.Note.Revision {
		t.Fatalf("second %+v", second.Note)
	}
	entry := a.newest(t)
	if entry.Operation != "set-website-note" || entry.Admin != "amina" {
		t.Fatalf("recorded %+v", entry)
	}
	if raw, _ := json.Marshal(a.recorded(t)); strings.Contains(string(raw), "Pays by") {
		t.Fatalf("the record holds the note's words: %s", raw)
	}

	// An older page does not write over the change, nor remove it.
	for _, text := range []string{"Old page", ""} {
		if w := websiteRequest(a.handler, "POST", path, noteBody(text, first.Note.Revision), cookie, csrf); w.Code != 409 || problemDetail(t, w) != noteStale {
			t.Fatalf("stale: %d %s", w.Code, w.Body.String())
		}
	}
	if w := websiteRequest(a.handler, "POST", path, noteBody(" \n ", second.Note.Revision), cookie, csrf); savedNote(t, w).Note != nil || strings.Contains(w.Body.String(), `"note"`) {
		t.Fatalf("removed: %s", w.Body.String())
	}
	if detail, row := read(); detail.Note != nil || row.Note != nil {
		t.Fatalf("after the removal %+v %+v", detail.Note, row.Note)
	}
}

// A refused request changes nothing and says why.
func TestWebsiteNoteRefusals(t *testing.T) {
	a, store := noteFixture(t)
	cookie, csrf := websiteSignIn(t, a.siteFixture)
	path := sitePath(a.site, "note")
	for name, tc := range map[string]struct {
		body   any
		status int
		detail string
	}{
		"too long":          {noteBody(strings.Repeat("a", 1001), 0), 422, "The note is 1001 letters long; it can be at most 1000. Shorten it. Nothing changed."},
		"control character": {noteBody("a\x00b", 0), 422, "The note has a hidden control character. Write it again without it. Nothing changed."},
		"no revision":       {map[string]any{"note": "a"}, 422, noteIncomplete},
		"no note":           {map[string]any{"expected_note_revision": 0}, 422, noteIncomplete},
	} {
		if w := websiteRequest(a.handler, "POST", path, tc.body, cookie, csrf); w.Code != tc.status || problemDetail(t, w) != tc.detail {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	for name, body := range map[string]any{
		"a field too many": map[string]any{"note": "a", "expected_note_revision": 0, "by": "someone"},
		"a number":         map[string]any{"note": 1, "expected_note_revision": 0},
		"a fraction":       map[string]any{"note": "a", "expected_note_revision": 0.5},
		"not valid UTF-8":  "{\"note\":\"a\xff\",\"expected_note_revision\":0}",
		"too large":        noteBody(strings.Repeat("a", maxNoteBody), 0),
	} {
		if w := websiteRequest(a.handler, "POST", path, body, cookie, csrf); w.Code < 400 || w.Code >= 500 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if w := websiteRequest(a.handler, "POST", path, noteBody("a", 0), cookie, ""); w.Code != 403 {
		t.Errorf("without CSRF: %d", w.Code)
	}
	if w := websiteRequest(a.handler, "POST", path, noteBody("a", 0), nil, ""); w.Code != 401 {
		t.Errorf("signed out: %d", w.Code)
	}
	if w := websiteRequest(a.handler, "POST", "/api/v1/websites/sites/"+strings.Repeat("e", 32)+"/note", noteBody("a", 0), cookie, csrf); w.Code != 404 {
		t.Errorf("another website: %d %s", w.Code, w.Body.String())
	}
	if notes, err := store.All(); err != nil || len(notes) != 0 {
		t.Fatalf("kept %+v %v", notes, err)
	}
	// The longest note fits, in letters of four bytes each written as two
	// escapes, which is the longest a request can be.
	longest := `{"note":"` + strings.Repeat(`\ud83d\ude00`, 1000) + `","expected_note_revision":0}`
	if got := savedNote(t, websiteRequest(a.handler, "POST", path, longest, cookie, csrf)); got.Note == nil || got.Note.Text != strings.Repeat("😀", 1000) {
		t.Fatal("the longest note was not kept")
	}
}

// Nobody but an admin in their own session sees a note or writes one: not
// the website's customer, not an admin who views the panel as the customer,
// not a reseller's or a billing system's token of any scope.
func TestOnlyAnAdminsOwnSessionHasNotes(t *testing.T) {
	a, store := noteFixture(t)
	admin, csrf := websiteSignIn(t, a.siteFixture)
	customer, customerCSRF := customerSession(t, a.siteFixture, admin, csrf, "bakery", loopback(a.siteFixture), a.site.AccountID)
	path, one := sitePath(a.site, "note"), "/api/v1/websites/sites/"+a.site.AccountID
	const words = "Owes two months"
	first := savedNote(t, websiteRequest(a.handler, "POST", path, noteBody(words, 0), admin, csrf))
	unseen := func(who string, get func(path string) *httptest.ResponseRecorder) {
		t.Helper()
		for _, p := range []string{"/api/v1/websites/sites", one} {
			if w := get(p); w.Code != 200 || strings.Contains(w.Body.String(), words) || strings.Contains(w.Body.String(), `"note`) {
				t.Errorf("%s, GET %s: %d %s", who, p, w.Code, w.Body.String())
			}
		}
	}
	unseen("customer", func(p string) *httptest.ResponseRecorder {
		return websiteRequest(a.handler, "GET", p, nil, customer, "")
	})
	if w := websiteRequest(a.handler, "POST", path, noteBody("mine", first.Note.Revision), customer, customerCSRF); w.Code != 403 {
		t.Errorf("a customer wrote: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "bakery"}, admin, csrf); w.Code != 200 {
		t.Fatalf("view as: %d", w.Code)
	}
	unseen("an admin viewing as the customer", func(p string) *httptest.ResponseRecorder {
		return websiteRequest(a.handler, "GET", p, nil, admin, "")
	})
	if w := websiteRequest(a.handler, "POST", path, noteBody("mine", first.Note.Revision), admin, csrf); w.Code != 403 {
		t.Errorf("an admin viewing as the customer wrote: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/view-as/end", map[string]string{}, admin, csrf); w.Code != 200 {
		t.Fatalf("view as, end: %d", w.Code)
	}
	for _, scope := range []string{"admin", "websites"} {
		token := createScopedToken(t, a.siteFixture, admin, csrf, scope)
		unseen("token "+scope, func(p string) *httptest.ResponseRecorder {
			return clientRequest(a.handler, false, "GET", p, token, nil)
		})
		if w := clientRequest(a.handler, false, "POST", path, token, noteBody("mine", first.Note.Revision)); w.Code != 403 {
			t.Errorf("token %s wrote: %d %s", scope, w.Code, w.Body.String())
		}
	}
	if notes, err := store.All(); err != nil || len(notes) != 1 || notes[a.site.AccountID].Text != words {
		t.Fatalf("kept %+v %v", notes, err)
	}
}

// A reseller, and the customer it made, never get a note of a website they
// open, nor write one.
func TestResellersHaveNoNotes(t *testing.T) {
	r := newResellerRig(t, 2)
	store, err := adminnote.Open(filepath.Join(realTempDir(t), "admin-notes"))
	if err != nil {
		t.Fatal(err)
	}
	r.options.Notes = store
	r.handler = New(r.options)
	one := "/api/v1/websites/sites/" + r.first
	first := savedNote(t, r.post(r.admin, one+"/note", noteBody("Owes two months", 0)))
	for who, as := range map[string]login{"reseller": r.agency, "the reseller's customer": r.bakery} {
		for _, p := range []string{"/api/v1/websites/sites", one} {
			if w := r.get(as, p); w.Code != 200 || !strings.Contains(w.Body.String(), "agency.example") || strings.Contains(w.Body.String(), `"note`) {
				t.Errorf("%s, GET %s: %d %s", who, p, w.Code, w.Body.String())
			}
		}
		if w := r.post(as, one+"/note", noteBody("mine", first.Note.Revision)); w.Code != 403 {
			t.Errorf("%s wrote: %d %s", who, w.Code, w.Body.String())
		}
	}
}

// A deleted website's note goes with it.
// slowBroker writes the website's note while the broker changes the website.
type slowBroker struct {
	*sitesBroker
	during func()
}

func (b slowBroker) SetState(ctx context.Context, id string, in hostaccounts.StateInput, actor string) (hostaccounts.Account, error) {
	b.during()
	return b.sitesBroker.SetState(ctx, id, in, actor)
}

// A change can take a while, and its answer becomes the row on the screen: a
// note written or removed meanwhile is the one it carries.
func TestAChangeAnswersWithTheNoteAsItIsNow(t *testing.T) {
	a, store := noteFixture(t)
	revision, text := uint64(0), ""
	a.options.Accounts = slowBroker{a.options.Accounts.(*sitesBroker), func() {
		note, _, err := store.Set(a.site.AccountID, text, "", revision, time.Now())
		if err != nil {
			t.Error(err)
		}
		revision = note.Revision
	}}
	a.handler = New(a.options)
	cookie, csrf := websiteSignIn(t, a.siteFixture)
	site := a.site.Revision
	for _, step := range []struct{ state, note string }{{"suspended", "Pays by card"}, {"active", "Pays by bank"}, {"suspended", ""}} {
		text = step.note
		got := decodeDetail(t, websiteRequest(a.handler, "POST", sitePath(a.site, "state"), map[string]any{"state": step.state, "expected_revision": site}, cookie, csrf))
		if site = got.Revision; (got.Note == nil) != (step.note == "") || got.Note != nil && got.Note.Text != step.note {
			t.Fatalf("%+v: %+v", step, got.Note)
		}
	}
}

func TestDeleteRemovesTheNote(t *testing.T) {
	a, store := noteFixture(t)
	cookie, csrf := websiteSignIn(t, a.siteFixture)
	savedNote(t, websiteRequest(a.handler, "POST", sitePath(a.site, "note"), noteBody("Pays by card", 0), cookie, csrf))
	w := websiteRequest(a.handler, "POST", sitePath(a.site, "delete"), map[string]any{"confirm_domain": "example.com", "expected_revision": a.site.Revision}, cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("delete %d %s", w.Code, w.Body.String())
	}
	if notes, err := store.All(); err != nil || len(notes) != 0 {
		t.Fatalf("kept %+v %v", notes, err)
	}
}

// Notes that cannot be read are never shown as none, and never stand in the
// way of the websites; a save says where the file is and leaves it alone.
func TestUnreadableNotesAreSaid(t *testing.T) {
	a, store := noteFixture(t)
	cookie, csrf := websiteSignIn(t, a.siteFixture)
	if err := os.WriteFile(store.Path(), []byte("{damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := decodeDetail(t, websiteRequest(a.handler, "GET", "/api/v1/websites/sites/"+a.site.AccountID, nil, cookie, ""))
	if got.Note != nil || !got.NoteUnknown {
		t.Fatalf("read %+v %v", got.Note, got.NoteUnknown)
	}
	w := websiteRequest(a.handler, "POST", sitePath(a.site, "note"), noteBody("a", 0), cookie, csrf)
	if w.Code != 503 || problemDetail(t, w) != noteUnreadable || !strings.Contains(problemTechnical(t, w), store.Path()) {
		t.Fatalf("save %d %s", w.Code, w.Body.String())
	}
	if raw, err := os.ReadFile(store.Path()); err != nil || string(raw) != "{damaged" {
		t.Fatalf("the file changed: %q %v", raw, err)
	}
	// A panel without the store says so, and its websites have no note.
	a.options.Notes = nil
	a.handler = New(a.options)
	if w := websiteRequest(a.handler, "POST", sitePath(a.site, "note"), noteBody("a", 0), cookie, csrf); w.Code != 503 || problemDetail(t, w) != noteNoStore {
		t.Fatalf("no store: %d %s", w.Code, w.Body.String())
	}
}
