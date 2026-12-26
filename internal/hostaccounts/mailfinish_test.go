package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMailFinishAnswersAreChecked(t *testing.T) {
	at := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	for finish, want := range map[string]bool{"": true, FinishBegun: true, FinishDone: true, "finished": false} {
		box := MovedMailbox{Name: "info", State: MovedReady, Password: PasswordOld, CopyUntil: &at, Finish: finish}
		if box.valid() != want {
			t.Errorf("finish %q: %v", finish, !want)
		}
		box.State = MovedMaking
		if box.valid() {
			t.Errorf("a mailbox that is being made ends at %v with %q", at, finish)
		}
	}
	if (MovedMailbox{Name: "info", State: MovedReady, Password: PasswordOld, CopyUntil: new(time.Time)}).valid() {
		t.Error("a key without an end is taken")
	}
	copied := MailCopy{State: CopyDone, Added: 12, Later: true, UpTo: &at, StartedAt: at, ChangedAt: at}
	if !copied.valid() {
		t.Error("more were brought than the old server has now, which can be")
	}
	for name, change := range map[string]func(*MailCopy){"fewer than none": func(c *MailCopy) { c.Added = -1 }, "up to no time": func(c *MailCopy) { c.UpTo = new(time.Time) }, "a later one without the time of the first": func(c *MailCopy) { c.UpTo = nil }} {
		c := copied
		if change(&c); c.valid() {
			t.Errorf("%s: %+v is taken", name, c)
		}
	}
	// What slice 2 wrote before there were these.
	var before MailCopy
	if json.Unmarshal([]byte(`{"state":"done","found":2,"copied":2,"not_copied":0,"started_at":"2026-12-26T03:00:00Z","changed_at":"2026-12-26T03:00:00Z"}`), &before) != nil || !before.valid() || before.UpTo != nil || before.Later {
		t.Errorf("%+v", before)
	}
}

func TestMailFinishRequest(t *testing.T) {
	names := func(n int) (out []string) {
		for i := range n {
			out = append(out, fmt.Sprintf("%064d", i))
		}
		return out
	}
	for _, one := range []struct {
		name string
		in   MailFinishInput
		want bool
	}{
		{"one", MailFinishInput{1, names(1)}, true}, {"the most", MailFinishInput{1, names(maxFinish)}, true}, {"too many", MailFinishInput{1, names(maxFinish + 1)}, false},
		{"none", MailFinishInput{1, []string{}}, false}, {"no revision", MailFinishInput{0, names(1)}, false},
		{"one twice", MailFinishInput{1, []string{"info", "info"}}, false}, {"no name", MailFinishInput{1, []string{"../info"}}, false},
	} {
		if validMailFinish(one.in) != one.want {
			t.Errorf("%s: %v", one.name, !one.want)
		}
	}
	raw, err := json.Marshal(migrationBody[MailFinishInput]{MailFinishInput{1 << 60, names(maxFinish)}, strings.Repeat("a", 120)})
	if err != nil || len(raw) > MaxRequestBytes {
		t.Errorf("the largest request has %d bytes, and %d are read (%v)", len(raw), MaxRequestBytes, err)
	}

	id := strings.Repeat("a", 32)
	for _, one := range []struct{ method, body string }{
		{"GET", ""}, {"POST", `{"input":{"expected_revision":1},"actor":"test"}`}, {"POST", `{"input":{"expected_revision":1,"names":["info"],"force":true},"actor":"test"}`},
		{"POST", `{"input":{"expected_revision":1,"names":["a/b"]},"actor":"test"}`},
	} {
		r := httptest.NewRequest(one.method, "/v1/accounts/"+id+"/mail-move/finish", strings.NewReader(one.body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		serveMailMove(context.Background(), w, r, &store{})
		if w.Code != http.StatusUnprocessableEntity && w.Code != http.StatusBadRequest {
			t.Errorf("%s %s: %d %s", one.method, one.body, w.Code, w.Body)
		}
	}
	if _, err := (&client{}).FinishMailMove(context.Background(), id, MailFinishInput{1, []string{"a/b"}}, "test"); !errors.Is(err, ErrInvalid) {
		t.Error(err)
	}

	// A refusal keeps its meaning and the mailbox on the way to the panel,
	// whatever was behind it here.
	for _, one := range []struct {
		err    error
		status int
		code   string
	}{
		{ErrMailFinishKey, 503, "mail_finish_key"}, {ErrMailFinishState, 503, "mail_finish_state"}, {ErrMailMoveUnsaved, 503, "mail_move_unsaved"}, {ErrMailCopyBusy, 409, "mail_copy_busy"},
	} {
		w := httptest.NewRecorder()
		writeError(w, &MailboxError{fmt.Errorf("%w: %w", one.err, ErrEmailOff), "info"})
		var body struct{ Error, Mailbox string }
		if json.Unmarshal(w.Body.Bytes(), &body) != nil || w.Code != one.status || body.Error != one.code || body.Mailbox != "info" {
			t.Errorf("%d %s", w.Code, w.Body)
		}
		c := &client{configured: true, long: &http.Client{Transport: previewRoundTrip(func(*http.Request) (*http.Response, error) { return w.Result(), nil })}}
		_, err := c.FinishMailMove(context.Background(), id, MailFinishInput{1, []string{"info"}}, "test")
		if which := new(MailboxError); !errors.Is(err, one.err) || !errors.As(err, &which) || which.Name != "info" {
			t.Errorf("%s in the panel: %v", one.code, err)
		}
	}
}
