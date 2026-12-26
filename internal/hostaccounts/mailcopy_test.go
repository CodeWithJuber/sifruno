package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// What the client takes for an answer: counts that add up, words it knows,
// names that can be shown.
func TestMailCopyAnswersAreChecked(t *testing.T) {
	at := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	good := MailCopy{State: CopyDone, Found: 10, Copied: 8, NotCopied: 2, StartedAt: at, ChangedAt: at.Add(time.Hour)}
	if !good.valid() || good.Left() != 0 {
		t.Fatal("a finished copy is refused")
	}
	for name, change := range map[string]func(*MailCopy){
		"done with some left":        func(c *MailCopy) { c.Copied = 7 },
		"more than was found":        func(c *MailCopy) { c.Copied = 9 },
		"a negative count":           func(c *MailCopy) { c.NotCopied = -2; c.Copied = 12 },
		"a state nobody knows":       func(c *MailCopy) { c.State = "finished" },
		"a reason without a stop":    func(c *MailCopy) { c.Problem = CopyAsked },
		"a stop without a reason":    func(c *MailCopy) { c.State = CopyStopped },
		"a reason nobody knows":      func(c *MailCopy) { c.State, c.Problem = CopyStopped, "bad luck" },
		"no start":                   func(c *MailCopy) { c.StartedAt = time.Time{} },
		"changed before its start":   func(c *MailCopy) { c.ChangedAt = at.Add(-time.Second) },
		"more than a mailbox's most": func(c *MailCopy) { c.Found, c.Copied = maxCopiedMessages+1, maxCopiedMessages-1 },
	} {
		c := good
		if change(&c); c.valid() {
			t.Errorf("%s: %+v is taken", name, c)
		}
	}
	box := MovedMailbox{Name: "info", State: MovedReady, Password: PasswordOld, Copy: &good}
	unfinished := MovedMailbox{Name: "info", State: MovedMaking, Password: PasswordOld, Copy: &good}
	if !box.valid() || unfinished.valid() {
		t.Error("only a finished mailbox has a copy")
	}

	report := func() MailCopyReport {
		return MailCopyReport{Name: "info", NotCopied: []MailNotCopied{{Folder: "INBOX", Bytes: 60 << 20, Reason: "too_large"}}, Folders: []MailFolderMoved{{Folder: "Entwürfe", Here: "Moved mail", Reason: "too_deep"}}}
	}
	if !report().valid() {
		t.Fatal("a report is refused")
	}
	for name, change := range map[string]func(*MailCopyReport){
		"no list":              func(r *MailCopyReport) { r.NotCopied = nil },
		"too many":             func(r *MailCopyReport) { r.NotCopied = make([]MailNotCopied, maxCopyNotes+1) },
		"a line break":         func(r *MailCopyReport) { r.NotCopied[0].Folder = "INBOX\nX" },
		"no folder":            func(r *MailCopyReport) { r.Folders[0].Here = "" },
		"a sentence as reason": func(r *MailCopyReport) { r.NotCopied[0].Reason = "The server said no" },
	} {
		r := report()
		if change(&r); r.valid() {
			t.Errorf("%s: %+v is taken", name, r)
		}
	}
}

// Both refusals keep their meaning between the broker and the panel, and
// each route takes only its own method and fields.
func TestMailCopyRoutes(t *testing.T) {
	for _, refused := range []error{ErrMailCopyBusy, ErrMailCopyNotReady} {
		w := httptest.NewRecorder()
		writeError(w, refused)
		var body struct{ Error string }
		if json.Unmarshal(w.Body.Bytes(), &body) != nil || w.Code != 409 || !strings.HasPrefix(body.Error, "mail_copy_") {
			t.Errorf("%v: %d %s", refused, w.Code, w.Body)
		}
	}
	id := strings.Repeat("a", 32)
	base := "/v1/accounts/" + id + "/mail-move"
	for path, name := range map[string]string{"/copy": "", "/stop": "", "/report/info": "info", "/report/a.b-c_d": "a.b-c_d"} {
		if m := mailMovePattern.FindStringSubmatch(base + path); m == nil || m[1] != id || m[3] != name {
			t.Errorf("%s: %v", path, m)
		}
	}
	for _, path := range []string{"/report", "/report/", "/report/a/b", "/report/Info", "/copy/", "/stopp"} {
		if mailMovePattern.MatchString(base + path) {
			t.Errorf("%s is a route", path)
		}
	}
	for _, one := range []struct{ method, path, body string }{
		{"GET", "/copy", ""}, {"GET", "/stop", ""}, {"POST", "/report/info", `{"input":{},"actor":"test"}`},
		{"POST", "/copy", `{"input":{"name":"info","key":"x"},"actor":"test"}`}, {"POST", "/stop", `{"input":{"name":"info"},"actor":"test"}`},
		{"GET", "/report/a..b", ""},
	} {
		r := httptest.NewRequest(one.method, base+one.path, strings.NewReader(one.body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		serveMailMove(context.Background(), w, r, &store{})
		if w.Code != http.StatusUnprocessableEntity && w.Code != http.StatusBadRequest {
			t.Errorf("%s %s: %d %s", one.method, one.path, w.Code, w.Body)
		}
	}
	c := &client{}
	if _, err := c.CopyMail(context.Background(), id, MailCopyInput{Migration: id, ExpectedRevision: 1, Name: "../info"}, "test"); !errors.Is(err, ErrInvalid) {
		t.Error(err)
	}
	if _, err := c.MailCopyReport(context.Background(), id, "a/b"); !errors.Is(err, ErrInvalid) {
		t.Error(err)
	}
}
