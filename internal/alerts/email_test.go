package alerts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sifruno/internal/outmail"
)

type mail struct {
	sent      []outmail.Message
	fail, set bool
	revision  uint64
}

func (m *mail) Account() (uint64, bool, error) { return m.revision, m.set, nil }
func (m *mail) Send(_ context.Context, msg outmail.Message) outmail.Result {
	m.sent = append(m.sent, msg)
	if m.fail {
		return outmail.Result{Reason: "Not sent: the server refused the sign-in.", Technical: "535"}
	}
	return outmail.Result{Delivered: true, Reason: "Sent."}
}

type found struct{ keys []string }

func (*found) Kind() string { return "disk" }
func (f *found) Run(context.Context, time.Time) ([]Finding, error) {
	var out []Finding
	for _, k := range f.keys {
		out = append(out, Finding{Key: k, Kind: "disk", Title: k + " is full", Detail: "Delete files."})
	}
	return out, nil
}

type hook struct{ n int }

func (h *hook) Send(context.Context, string, Message) Result {
	h.n++
	return Result{Reason: "Not delivered."}
}

func TestEmailAlerts(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "alerts")
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	es, err := OpenEmail(dir)
	if err != nil {
		t.Fatal(err)
	}
	address := "https://hooks.example.test/x"
	if _, err := store.SaveSettings(true, &address, 0); err != nil {
		t.Fatal(err)
	}
	check, h, m := &found{[]string{"disk:a"}}, &hook{}, &mail{set: true, revision: 1}
	e := NewEvaluator(store, []Check{check}, h, "host1", nil)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return now }
	e.UseEmail(es, m)
	run := func(after time.Duration) {
		now = now.Add(after)
		e.RunOnce(t.Context())
	}
	run(0)
	if len(m.sent) != 0 || e.EmailOn() {
		t.Fatal("sent while off")
	}
	if _, err := es.SaveSettings(true, []string{"a@example.test", "b@example.test"}, 0); err != nil || !e.EmailOn() {
		t.Fatal(err)
	}
	// The webhook fails; email is told all the same, once.
	run(Interval)
	run(Interval)
	if len(m.sent) != 1 || h.n != 3 || len(m.sent[0].To) != 2 || m.sent[0].Subject != "Sifruno on host1: 1 thing needs attention." || !strings.Contains(m.sent[0].Text, "Delete files.") {
		t.Fatalf("%d %d %+v", len(m.sent), h.n, m.sent)
	}
	run(Interval)
	check.keys = nil
	run(Interval)
	if len(m.sent) != 2 || !strings.Contains(m.sent[1].Subject, "no longer") {
		t.Fatalf("%+v", m.sent)
	}
	// Failing deliveries back off: over a day, not 288 tries.
	m.fail, check.keys = true, []string{"disk:b"}
	for range 288 {
		run(Interval)
	}
	if n := len(m.sent) - 2; n < 20 || n > 30 {
		t.Fatalf("%d tries in a day", n)
	}
	r, _ := es.Read()
	if r.LastDelivery == nil || r.LastDelivery.Delivered || r.LastDelivery.Technical != "535" || len(r.Reported) != 0 {
		t.Fatalf("%+v", r)
	}
	// A saved account is tried at the next check.
	before := len(m.sent)
	m.fail, m.revision = false, 2
	run(Interval)
	r, _ = es.Read()
	if len(m.sent) != before+1 || r.Failures != 0 || len(r.Reported) != 1 {
		t.Fatalf("%d %+v", len(m.sent)-before, r)
	}
	// New addresses are told what needs attention.
	if _, err := es.SaveSettings(true, []string{"c@example.test"}, r.Revision); err != nil {
		t.Fatal(err)
	}
	run(Interval)
	if last := m.sent[len(m.sent)-1]; len(last.To) != 1 || last.To[0] != "c@example.test" {
		t.Fatalf("%+v", last)
	}
	// No account: nothing is tried.
	m.set, check.keys = false, nil
	before = len(m.sent)
	run(Interval)
	if len(m.sent) != before || e.EmailOn() {
		t.Fatal("sent with no account")
	}
}

func TestEmailStoreRefuses(t *testing.T) {
	es, err := OpenEmail(filepath.Join(t.TempDir(), "alerts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range [][]string{{"a"}, {"a@example.test\r\nBcc: x@example.test"}, {"A <a@example.test>"}, {"a@example.test", "A@example.test"},
		{"1@e.test", "2@e.test", "3@e.test", "4@e.test", "5@e.test", "6@e.test"}} {
		if _, err := es.SaveSettings(true, list, 0); !errors.Is(err, ErrRecipients) {
			t.Fatalf("%q: %v", list, err)
		}
	}
	if _, err := es.SaveSettings(true, nil, 0); !errors.Is(err, ErrNoRecipients) {
		t.Fatal(err)
	}
	if _, err := es.SaveSettings(false, nil, 4); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	if err := os.WriteFile(es.Path(), []byte(`{"version":9}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := es.SaveSettings(false, nil, 0); !errors.Is(err, ErrUnreadable) {
		t.Fatal(err)
	}
}
