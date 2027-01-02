package alerts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/outmail"
)

// mail is a mailer that keeps what it is given and answers for each address,
// or for all of them.
type mail struct {
	sent     []outmail.Message
	set      bool
	revision uint64
	all      *outmail.Result
	answers  map[string]outmail.Result
}

func (m *mail) Account() (uint64, bool, error) { return m.revision, m.set, nil }
func (m *mail) Send(_ context.Context, msg outmail.Message) outmail.Result {
	m.sent = append(m.sent, msg)
	if m.all != nil {
		return *m.all
	}
	if r, ok := m.answers[msg.To]; ok {
		return r
	}
	return outmail.Result{Delivered: true, Kind: outmail.Sent, Reason: "Sent."}
}

// to empties what was sent and answers who it went to, in order.
func (m *mail) to() string {
	var list []string
	for _, msg := range m.sent {
		list = append(list, strings.TrimSuffix(msg.To, "@example.test"))
	}
	m.sent = nil
	return strings.Join(list, " ")
}

var (
	refusedSignIn = outmail.Result{Kind: outmail.KindSignIn, Account: true, Reason: "Not sent: the server refused the sign-in.", Technical: "535"}
	refusedNow    = outmail.Result{Kind: outmail.KindRecipient, ForNow: true, Reason: "Not sent: for now.", Technical: "450"}
	refusedGood   = outmail.Result{Kind: outmail.KindRecipient, Reason: "Not sent: no such address.", Technical: "550"}
	unanswered    = outmail.Result{Kind: outmail.KindUnknown, Reason: "It may or may not have arrived."}
)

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

// emailRun is an evaluator with one check, a mailer and a clock of its own.
type emailRun struct {
	*Evaluator
	t     *testing.T
	check *found
	mail  *mail
	clock time.Time
	logs  []string
}

func newEmailRun(t *testing.T, addresses ...string) *emailRun {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "alerts")
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	es, err := OpenEmail(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := &emailRun{t: t, check: &found{}, mail: &mail{set: true, revision: 1, answers: map[string]outmail.Result{}}, clock: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	r.Evaluator = NewEvaluator(store, []Check{r.check}, &hook{}, "host1", func(line string) { r.logs = append(r.logs, line) })
	r.Evaluator.now = func() time.Time { return r.clock }
	r.UseEmail(es, r.mail)
	if len(addresses) > 0 {
		r.save(addresses...)
	}
	return r
}

func (r *emailRun) save(addresses ...string) {
	r.t.Helper()
	for i := range addresses {
		addresses[i] += "@example.test"
	}
	if _, err := r.email.SaveSettings(true, addresses, r.record().Revision); err != nil {
		r.t.Fatal(err)
	}
}

func (r *emailRun) record() EmailRecord {
	r.t.Helper()
	v, err := r.email.Read()
	if err != nil {
		r.t.Fatal(err)
	}
	return v
}

// after runs the checks once, that much later, and answers who was written to.
func (r *emailRun) after(d time.Duration) string {
	r.clock = r.clock.Add(d)
	r.RunOnce(r.t.Context())
	return r.mail.to()
}

// want fails unless the check that much later writes to exactly these.
func (r *emailRun) want(what string, d time.Duration, to string) {
	r.t.Helper()
	if got := r.after(d); got != to {
		r.t.Fatalf("%s: written to %q, not %q", what, got, to)
	}
}

func (r *emailRun) next(want ...string) {
	r.t.Helper()
	if got := r.EmailNext(r.record()); !slices.Equal(got, want) {
		r.t.Fatalf("next: %q, not %q", got, want)
	}
}

func TestEmailAlerts(t *testing.T) {
	r := newEmailRun(t)
	h := &hook{}
	r.send = h
	address := "https://hooks.example.test/x"
	if _, err := r.store.SaveSettings(true, &address, 0); err != nil {
		t.Fatal(err)
	}
	r.check.keys = []string{"disk:a"}
	r.want("off", 0, "")
	if r.EmailOn() {
		t.Fatal("on while off")
	}
	r.save("a", "b")
	if !r.EmailOn() {
		t.Fatal("not on")
	}
	// The webhook fails; email is told all the same, once, each address in a
	// message of its own.
	r.clock = r.clock.Add(Interval)
	r.RunOnce(t.Context())
	if len(r.mail.sent) != 2 || r.mail.sent[0].Subject != "Sifruno on host1: 1 thing needs attention." || !strings.Contains(r.mail.sent[1].Text, "Delete files.") {
		t.Fatalf("%+v", r.mail.sent)
	}
	if got := r.mail.to(); got != "a b" {
		t.Fatal(got)
	}
	r.want("told", Interval, "")
	if h.n != 3 {
		t.Fatalf("%d posts", h.n)
	}
	r.check.keys = nil
	r.RunOnce(t.Context())
	if len(r.mail.sent) != 2 || !strings.Contains(r.mail.sent[1].Text, "Resolved: disk:a is full") {
		t.Fatalf("%+v", r.mail.sent)
	}
	r.mail.to()
	// Failing deliveries back off: over a day, not 288 tries, and a wrong
	// password goes out once a try, not once an address.
	r.mail.all, r.check.keys = &refusedSignIn, []string{"disk:b"}
	n := 0
	for range 288 {
		n += len(strings.Fields(r.after(Interval)))
	}
	if n < 20 || n > 30 {
		t.Fatalf("%d tries in a day", n)
	}
	for _, reader := range r.record().Readers {
		if reader.Last == nil || reader.Last.Delivered || reader.Last.Technical != "535" || len(reader.Reported) != 0 {
			t.Fatalf("%+v", reader)
		}
	}
	r.next(NextAgain, NextAgain)
	// A saved account is tried at the next check.
	r.mail.all, r.mail.revision = nil, 2
	r.want("a saved account", Interval, "a b")
	if reader := r.record().Readers[0]; reader.Failures != 0 || len(reader.Reported) != 1 || !reader.Last.Delivered {
		t.Fatalf("%+v", reader)
	}
	r.next("", "")
	// No account: nothing is tried.
	r.mail.set, r.check.keys = false, nil
	r.want("no account", Interval, "")
	if r.EmailOn() {
		t.Fatal("on with no account")
	}
}

// Each address is told once, whatever the others' mail service says.
func TestEmailAddressesAreToldApart(t *testing.T) {
	r := newEmailRun(t, "a", "b", "c")
	r.mail.answers["b@example.test"], r.mail.answers["c@example.test"] = refusedNow, refusedGood
	r.check.keys = []string{"disk:a"}
	r.want("the first try", 0, "a b c")
	r.next("", NextAgain, NextRefused)
	if len(r.logs) != 2 {
		t.Fatalf("logged %q", r.logs)
	}
	// b, refused for now, is tried again as any failure is; c, refused for
	// good, is not.
	r.want("5 minutes", Interval, "b")
	r.want("10 minutes", Interval, "")
	r.want("15 minutes", Interval, "b")
	// Something new reaches everyone, and tells c what it never heard; b
	// still waits its turn.
	r.check.keys = []string{"disk:a", "disk:b"}
	r.RunOnce(t.Context())
	if len(r.mail.sent) != 2 || strings.Contains(r.mail.sent[0].Text, "disk:a") || !strings.Contains(r.mail.sent[1].Text, "disk:a") {
		t.Fatalf("%+v", r.mail.sent)
	}
	r.mail.to()
	r.mail.answers = nil
	r.want("b's turn", 20*time.Minute, "b")
	r.next("", "", NextRefused)
	// Once the finding is over there is nothing left to tell c.
	r.check.keys = nil
	r.want("over", Interval, "a b")
	r.next("", "", "")
	// The same finding again is another one, and c is tried.
	r.check.keys = []string{"disk:a"}
	r.want("back", Interval, "a b c")
	r.next("", "", "")
}

// What was refused for good is tried again once the account or the addresses
// are saved.
func TestEmailRefusedIsTriedAfterASave(t *testing.T) {
	for name, save := range map[string]func(*emailRun){
		"the account":   func(r *emailRun) { r.mail.revision++ },
		"the addresses": func(r *emailRun) { r.save("a") },
	} {
		r := newEmailRun(t, "a")
		r.mail.answers["a@example.test"] = refusedGood
		r.check.keys = []string{"disk:a"}
		r.want(name, 0, "a")
		r.want(name, 24*time.Hour, "")
		r.next(NextRefused)
		save(r)
		r.next(NextAgain)
		r.want(name, Interval, "a")
	}
}

// A message that was handed over and never answered for goes out once more,
// and no further, also with a failure of another kind between the two.
func TestEmailUnansweredIsSentOnceMore(t *testing.T) {
	r := newEmailRun(t, "a", "b")
	r.mail.answers["a@example.test"] = unanswered
	r.check.keys = []string{"disk:a"}
	r.want("first", 0, "a b")
	if last := r.record().Readers[0].Last; last.Delivered || !last.Unknown {
		t.Fatalf("%+v", last)
	}
	r.next(NextAgain, "")
	r.mail.all = &refusedSignIn
	r.want("the sign-in fails", Interval, "a")
	r.mail.all = nil
	r.want("once more", 10*time.Minute, "a")
	r.next("", "")
	n := 0
	for range 288 {
		n += len(r.after(Interval))
	}
	if n != 0 {
		t.Fatal("sent a third time")
	}
	// It is known to have been told: only the end of it follows.
	r.check.keys = nil
	r.want("over", Interval, "a b")
}

// A failure recorded while the clock was ahead does not hold email back
// until that time comes.
func TestEmailIsTriedAfterTheClockWasSetBack(t *testing.T) {
	r := newEmailRun(t, "a")
	r.mail.all = &refusedSignIn
	r.check.keys = []string{"disk:a"}
	r.want("the clock is a year ahead", 365*24*time.Hour, "a")
	r.mail.all = nil
	r.want("set back", -365*24*time.Hour, "a")
}

// A change of the list tells only who is new.
func TestEmailListChangesTellOnlyTheNew(t *testing.T) {
	r := newEmailRun(t, "a", "b", "c")
	r.check.keys = []string{"disk:a"}
	r.want("first", 0, "a b c")
	r.save("c", "a")
	r.want("one removed, the rest reordered", Interval, "")
	r.save("A", "c", "d")
	r.want("one new, one spelled in capitals", Interval, "d")
	if got := r.record().Addresses(); got[0] != "A@example.test" {
		t.Fatal(got)
	}
	// Removed and named again: told what needs attention.
	r.save("d")
	r.save("d", "c")
	r.want("named again", Interval, "c")
}

// savesWhileSending changes the list while the first message is on its way.
type savesWhileSending struct {
	*mail
	save func()
}

func (m *savesWhileSending) Send(ctx context.Context, msg outmail.Message) outmail.Result {
	if m.save != nil {
		m.save()
		m.save = nil
	}
	return m.mail.Send(ctx, msg)
}

func TestEmailSavedWhileSending(t *testing.T) {
	r := newEmailRun(t, "a", "b")
	r.mail.answers["b@example.test"] = refusedNow
	r.mailer = &savesWhileSending{r.mail, func() { r.save("b", "a", "c") }}
	r.check.keys = []string{"disk:a"}
	r.want("the old list", 0, "a b")
	// a was told; b and c are left for the next check.
	if got := r.record().Readers; got[0].Failures != 0 || len(got[1].Reported) != 1 || got[2].Last != nil {
		t.Fatalf("%+v", got)
	}
	r.want("the new list", time.Minute, "b c")
}

// stoppedWhileSending ends the run while the first message is on its way.
type stoppedWhileSending struct {
	*mail
	stop func()
}

func (m *stoppedWhileSending) Send(ctx context.Context, msg outmail.Message) outmail.Result {
	m.stop()
	return m.mail.Send(ctx, msg)
}

type stoppedHook struct{ stop func() }

func (h *stoppedHook) Send(context.Context, string, Message) Result {
	h.stop()
	return Result{Reason: "Not delivered: the connection to the receiver failed."}
}

// A panel that is restarted in the middle of a message does not take that for
// a fault of the mail server or the webhook, nor wait after it.
func TestAStoppedPanelTellsItAtTheNextStart(t *testing.T) {
	r := newEmailRun(t, "a", "b")
	broken := outmail.Result{Kind: outmail.KindConversation, Account: true, Reason: "Not sent: the conversation broke off."}
	r.mail.all = &broken
	ctx, stop := context.WithCancel(t.Context())
	r.mailer = &stoppedWhileSending{r.mail, stop}
	r.check.keys = []string{"disk:a"}
	r.RunOnce(ctx)
	if got := r.mail.to(); got != "a" {
		t.Fatalf("written to %q", got)
	}
	if got := r.record().Readers; got[0].Last != nil || got[0].Failures != 0 || len(r.logs) != 0 {
		t.Fatalf("%+v %q", got, r.logs)
	}
	r.mail.all, r.mailer = nil, r.mail
	r.want("the next start", time.Minute, "a b")

	// What may have arrived is kept, also then.
	r.check.keys = []string{"disk:a", "disk:b"}
	r.mail.all = &unanswered
	ctx, stop = context.WithCancel(t.Context())
	r.mailer = &stoppedWhileSending{r.mail, stop}
	r.RunOnce(ctx)
	if got := r.record().Readers; got[0].Last == nil || !got[0].Last.Unknown {
		t.Fatalf("%+v", got[0].Last)
	}

	w := newEmailRun(t)
	if _, err := w.store.update(func(r *Record) error { r.Enabled, r.Webhook = true, "https://hook.example.test/x"; return nil }); err != nil {
		t.Fatal(err)
	}
	ctx, stop = context.WithCancel(t.Context())
	w.send = &stoppedHook{stop}
	w.check.keys = []string{"disk:a"}
	w.RunOnce(ctx)
	if got, err := w.store.Read(); err != nil || got.LastDelivery != nil || len(got.Reported) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

// The file the first version of this kept: one state for all addresses.
func TestEmailReadsTheFirstVersionsFile(t *testing.T) {
	r := newEmailRun(t)
	at := r.clock.Add(-Interval)
	old := `{"version":1,"enabled":true,"recipients":["a@example.test","b@example.test"],"revision":4,` +
		`"reported":[{"key":"disk:a","kind":"disk","title":"disk:a is full","detail":"Delete files.","since":"2025-12-31T00:00:00Z"}],` +
		`"last_delivery":{"at":"` + at.Format(time.RFC3339) + `","delivered":false,"reason":"Not sent.","technical":"535"},"failures":3,"failed_account":1}` + "\n"
	if err := os.WriteFile(r.email.Path(), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	v := r.record()
	if !v.Enabled || v.Revision != 4 || !slices.Equal(v.Addresses(), []string{"a@example.test", "b@example.test"}) || len(v.Readers[1].Reported) != 1 || v.Readers[1].Last.Technical != "535" {
		t.Fatalf("%+v", v)
	}
	r.check.keys = []string{"disk:a", "disk:b"}
	r.want("its wait is kept", 0, "")
	r.clock = r.clock.Add(15 * time.Minute)
	r.RunOnce(t.Context())
	if len(r.mail.sent) != 2 || strings.Contains(r.mail.sent[0].Text, "disk:a") {
		t.Fatalf("%+v", r.mail.sent)
	}
	raw, err := os.ReadFile(r.email.Path())
	if err != nil || !strings.HasPrefix(string(raw), `{"version":2,`) || strings.Contains(string(raw), "recipients") || strings.Contains(string(raw), "Delete files.") {
		t.Fatalf("%s %v", raw, err)
	}
	if v := r.record(); v.Revision != 4 || len(v.Readers[0].Reported) != 2 {
		t.Fatalf("%+v", v)
	}
}

// Five addresses keep what they were told of 2,000 websites with three
// problems each.
func TestEmailRecordAtWebsiteCapacity(t *testing.T) {
	r := newEmailRun(t, "a", "b", "c", "d", "e")
	var all []Finding
	for i := range 6000 {
		id := fmt.Sprintf("%032x", i)
		all = append(all, Finding{Key: KindCertificate + ":" + id, Kind: KindCertificate, Title: "The certificate of shop-" + id[24:] + ".example.com ends in 5 days", Detail: strings.Repeat("Words. ", 60), Since: r.clock.Add(time.Nanosecond), Website: id})
	}
	r.tellEmail(t.Context(), all)
	if got := r.mail.to(); got != "a b c d e" || len(r.logs) != 0 {
		t.Fatalf("%q %q", got, r.logs)
	}
	for _, reader := range r.record().Readers {
		if len(reader.Reported) != len(all) {
			t.Fatalf("%d", len(reader.Reported))
		}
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
	for _, bad := range []string{`{"version":9}`, `{}`, `{"version":1,"recipients":["a"]}`, `{"version":2,"readers":[{"address":"a"}]}`, `{"version":2,"extra":1}`} {
		if err := os.WriteFile(es.Path(), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := es.SaveSettings(false, nil, 0); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("%s: %v", bad, err)
		}
	}
}
