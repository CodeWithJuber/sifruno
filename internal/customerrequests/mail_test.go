package customerrequests

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"sifruno/internal/outmail"
)

type fakeMailer struct {
	sent []outmail.Message
	fail bool
}

func (m *fakeMailer) Send(_ context.Context, msg outmail.Message) outmail.Result {
	m.sent = append(m.sent, msg)
	if m.fail {
		return outmail.Result{Kind: outmail.KindConnect, ForNow: true, Reason: "no connection"}
	}
	return outmail.Result{Delivered: true, Kind: outmail.Sent}
}

func TestOneEmailAnHourWithoutTheText(t *testing.T) {
	s, mailer, at := openStore(t), &fakeMailer{}, now
	to := []string{"admin@example.com"}
	n := &Notifier{Store: s, Mailer: mailer, Admins: func() []string { return to }, Name: func(string) string { return "Alice Ltd" },
		Panel: func() string { return "https://panel.example.com" }, Log: func(string) {}, Now: func() time.Time { return at }}
	tick := func(after time.Duration, want int) []outmail.Message {
		t.Helper()
		at = now.Add(after)
		mailer.sent = nil
		n.tell(context.Background())
		if len(mailer.sent) != want {
			t.Fatalf("after %s: %d emails, want %d", after, len(mailer.sent), want)
		}
		return mailer.sent
	}
	tick(0, 0)
	mustSend(t, s, ask(alice, siteA, KindOther, "my private words"), now)
	first := tick(0, 1)[0]
	for _, want := range []string{"Alice Ltd (alice)", "something else", "example.com", "https://panel.example.com/requests"} {
		if !strings.Contains(first.Text, want) {
			t.Errorf("the email lacks %q:\n%s", want, first.Text)
		}
	}
	if strings.Contains(first.Subject+first.Text, "private") {
		t.Fatalf("the customer's text is in the email:\n%s", first.Text)
	}
	tick(2*time.Hour, 0) // nothing new

	// Two more within the hour: one email, when it is over, says how many wait.
	mustSend(t, s, ask(alice, siteA, KindDisk, ""), now)
	tick(3*time.Hour, 1)
	mustSend(t, s, ask(bob, siteA, KindPHP, ""), now)
	tick(3*time.Hour+59*time.Minute, 0)
	// A restart does not forget the hour.
	again, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	n.Store = again
	tick(3*time.Hour+59*time.Minute, 0)
	if text := tick(4*time.Hour, 1)[0].Text; !strings.Contains(text, "3 requests wait for an answer.") || !strings.Contains(text, "another PHP version") {
		t.Fatalf("the next email:\n%s", text)
	}
	tick(6*time.Hour, 0)

	// A panel without an address of its own names the page only.
	n.Panel = func() string { return "" }
	if text := n.message(ask(alice, siteA, KindDisk, ""), 1, "admin@example.com").Text; !strings.Contains(text, "Open Requests in the panel") {
		t.Fatalf("without an address:\n%s", text)
	}

	// A mail server that does not answer is tried again an hour later.
	mustSend(t, s, ask(bob, siteB, KindEmail, ""), now)
	mailer.fail = true
	tick(7*time.Hour, 1)
	mailer.fail = false
	tick(7*time.Hour+30*time.Minute, 0)
	tick(8*time.Hour, 1)
	tick(10*time.Hour, 0)

	// Alerts by email off: nobody is written to. An answered request waits no more.
	r := mustSend(t, s, ask(bob, siteB, KindDisk, ""), now)
	to = nil
	tick(12*time.Hour, 0)
	to = []string{"admin@example.com"}
	if _, err := s.Answer(r.ID, StateDone, "", "", false, 1, now); err != nil {
		t.Fatal(err)
	}
	tick(13*time.Hour, 0)
}

func TestRunWakesForANewRequest(t *testing.T) {
	s := openStore(t)
	sent := make(chan struct{}, 1)
	n := &Notifier{Store: s, Mailer: senderFunc(func() { sent <- struct{}{} }), Admins: func() []string { return []string{"admin@example.com"} },
		Name: func(string) string { return "" }, Panel: func() string { return "" }, Log: func(string) {}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); n.Run(ctx) }()
	mustSend(t, s, ask(alice, siteA, KindDisk, ""), time.Now())
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatal("no email")
	}
	cancel()
	<-done
}

type senderFunc func()

func (f senderFunc) Send(context.Context, outmail.Message) outmail.Result {
	f()
	return outmail.Result{Delivered: true, Kind: outmail.Sent}
}

// A fault of the account is not tried once for each address, and one address
// that refuses does not hold the others back.
func TestEmailToSeveralAdmins(t *testing.T) {
	for _, c := range []struct {
		refused outmail.Result
		tried   string
		waits   bool
	}{
		{outmail.Result{Kind: outmail.KindSignIn, Account: true}, "a", true},
		{outmail.Result{Kind: outmail.KindConnect, ForNow: true}, "abc", false},
	} {
		s, tried := openStore(t), ""
		n := &Notifier{Store: s, Mailer: toFunc(func(to string) outmail.Result {
			tried += to
			if to == "a" {
				return c.refused
			}
			return outmail.Result{Delivered: true, Kind: outmail.Sent}
		}), Admins: func() []string { return []string{"a", "b", "c"} }, Name: func(string) string { return "" }, Panel: func() string { return "" }, Log: func(string) {}, Now: func() time.Time { return now }}
		r := mustSend(t, s, ask(alice, siteA, KindDisk, ""), now)
		n.tell(context.Background())
		all, err := s.All(now)
		if err != nil || tried != c.tried || all[0].ID != r.ID || all[0].Mailed == c.waits {
			t.Errorf("%+v: tried %q, mailed %v, %v", c.refused, tried, all[0].Mailed, err)
		}
	}
}

type toFunc func(to string) outmail.Result

func (f toFunc) Send(_ context.Context, m outmail.Message) outmail.Result { return f(m.To) }

// An answer is emailed once, to the customer that asked, without anybody's
// words; what does not go out for now is tried again for a day.
func TestACustomerIsToldOfTheAnswer(t *testing.T) {
	s, at := openStore(t), now
	reader, found := Reader{Name: " Alice Ltd ", Address: "alice@bücher.example", SignsIn: true}, true
	var sent []outmail.Message
	result := outmail.Result{Delivered: true, Kind: outmail.Sent}
	n := &Notifier{Store: s, Mailer: messageFunc(func(m outmail.Message) outmail.Result { sent = append(sent, m); return result }), Admins: func() []string { return nil },
		Name: func(string) string { return "" }, Panel: func() string { return "https://panel.example.com/" }, Log: func(string) {}, Now: func() time.Time { return at },
		Reader: func(website string, who Customer) (Reader, bool) {
			return reader, found && website == siteA && who.same(alice)
		}}
	answer := func(kind, state, note string, tell bool) Request {
		t.Helper()
		r := mustSend(t, s, ask(alice, siteA, kind, "my private words"), at)
		done, err := s.Answer(r.ID, state, note, "admin", tell, 1, at)
		if err != nil {
			t.Fatal(err)
		}
		return done
	}
	// round runs the loop once and answers how the request stands.
	round := func(r Request, emails int) Request {
		t.Helper()
		sent = nil
		n.tellCustomers(context.Background())
		if len(sent) != emails {
			t.Fatalf("%d emails, want %d: %+v", len(sent), emails, sent)
		}
		all, err := s.All(at)
		if err != nil {
			t.Fatal(err)
		}
		for _, have := range all {
			if have.ID == r.ID {
				if have.Revision != 2 {
					t.Fatalf("the email changed the revision: %+v", have)
				}
				return have
			}
		}
		t.Fatal("the request is gone")
		return Request{}
	}

	if quiet := answer(KindPHP, StateDone, "", false); round(quiet, 0).Told != "" {
		t.Fatal("told without being asked to")
	}
	first := answer(KindDisk, StateDone, "a private note", true)
	if first.Told != ToldWaiting {
		t.Fatalf("answered: %+v", first)
	}
	if got := round(first, 1); got.Told != ToldSent || got.ToldWhy != "" {
		t.Fatalf("after the email: %+v", got)
	}
	m := sent[0]
	if m.To != "alice@xn--bcher-kva.example" || m.Subject != "Your host answered your request: example.com" {
		t.Fatalf("%+v", m)
	}
	for _, want := range []string{"Hello Alice Ltd,\n", "your request for more disk space about the website example.com. It is done. There is a note", "https://panel.example.com/websites/sites/" + siteA} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("the email lacks %q:\n%s", want, m.Text)
		}
	}
	if strings.Contains(m.Subject+m.Text, "private") {
		t.Fatalf("somebody's words are in the email:\n%s", m.Text)
	}
	round(first, 0)

	// Declined, for something else, by a customer that never signed in.
	reader.SignsIn, reader.Name = false, ""
	round(answer(KindOther, StateDeclined, "", true), 1)
	if text := sent[0].Text; !strings.Contains(text, "Hello alice,") || !strings.Contains(text, "answered your request about the website example.com. It was declined.\n") || strings.Contains(text, "panel.example.com") {
		t.Fatalf("declined:\n%s", text)
	}

	// Not now: again after 5 minutes, then 10, and no longer than a day.
	result = outmail.Result{Kind: outmail.KindConnect, ForNow: true, Reason: "no connection"}
	at = now.Add(2 * Day)
	start, slow := at, answer(KindDisk, StateDone, "", true)
	if got := round(slow, 1); got.Told != ToldWaiting || got.ToldWhy != "no connection" {
		t.Fatalf("not now: %+v", got)
	}
	at = start.Add(4 * time.Minute)
	round(slow, 0)
	at = start.Add(5 * time.Minute)
	round(slow, 1)
	at = start.Add(14 * time.Minute)
	round(slow, 0)
	at = start.Add(Day)
	if got := round(slow, 1); got.Told != ToldFailed || got.ToldWhy != whyTooLong+" no connection" {
		t.Fatalf("after a day: %+v", got)
	}
	round(slow, 0)

	// What is not tried again.
	for _, c := range []struct {
		result outmail.Result
		told   string
	}{
		{outmail.Result{Kind: outmail.KindRecipient, Reason: "refused"}, ToldFailed},
		{outmail.Result{Kind: outmail.KindUnknown, Reason: "no reply"}, ToldUnknown},
	} {
		at, result = at.Add(2*Day), c.result
		r := answer(KindDisk, StateDone, "", true)
		if got := round(r, 1); got.Told != c.told || got.ToldWhy != c.result.Reason {
			t.Errorf("%+v: %+v", c.result, got)
		}
		at = at.Add(time.Hour)
		round(r, 0)
	}
	at = at.Add(2 * Day)
	reader.Address = "анна@example.com"
	if got := round(answer(KindDisk, StateDone, "", true), 0); got.Told != ToldFailed || got.ToldWhy != whyAddress {
		t.Fatalf("an address mail servers do not take: %+v", got)
	}
	found = false
	if got := round(answer(KindDisk, StateDone, "", true), 0); got.Told != ToldFailed || got.ToldWhy != whyNoReader {
		t.Fatalf("nobody to tell: %+v", got)
	}
}

// A fault of the account is not tried once for each customer, and a panel that
// stops while it sends does not send a second one.
func TestTellingStopsWithTheAccountAndThePanel(t *testing.T) {
	s, tried := openStore(t), 0
	log := func(string) {}
	n := &Notifier{Store: s, Reader: func(string, Customer) (Reader, bool) { return Reader{Address: "alice@example.com"}, true }, Panel: func() string { return "" }, Log: log, Now: func() time.Time { return now },
		Mailer: messageFunc(func(outmail.Message) outmail.Result {
			tried++
			return outmail.Result{Kind: outmail.KindSignIn, Account: true, Reason: "wrong password"}
		})}
	for _, kind := range []string{KindDisk, KindEmail} {
		r := mustSend(t, s, ask(alice, siteA, kind, ""), now)
		if _, err := s.Answer(r.ID, StateDone, "", "admin", true, 1, now); err != nil {
			t.Fatal(err)
		}
	}
	n.tellCustomers(context.Background())
	if tried != 1 {
		t.Fatalf("tried %d times", tried)
	}
	n.tries = nil
	n.Mailer = messageFunc(func(outmail.Message) outmail.Result {
		waiting, err := s.toTell()
		if err != nil || len(waiting) != 1 {
			t.Errorf("while one goes out %d wait, %v", len(waiting), err)
		}
		panic("the panel stops")
	})
	func() {
		defer func() { _ = recover() }()
		n.tellCustomers(context.Background())
	}()
	// Until the next start it is on its way, for a reader of the list waiting.
	if all, err := s.All(now); err != nil || all[1].Told != ToldWaiting || all[1].ToldWhy != "wrong password" {
		t.Fatalf("on its way: %+v, %v", all, err)
	}
	if waiting, err := s.toTell(); err != nil || len(waiting) != 1 {
		t.Fatalf("the one on its way would go again: %+v, %v", waiting, err)
	}
	if err := s.settleTold(); err != nil {
		t.Fatal(err)
	}
	all, err := s.All(now)
	if err != nil || all[1].Told != ToldUnknown || all[1].ToldWhy != whyStopped || all[0].Told != ToldWaiting {
		t.Fatalf("after the stop: %+v, %v", all, err)
	}
}

type messageFunc func(outmail.Message) outmail.Result

func (f messageFunc) Send(_ context.Context, m outmail.Message) outmail.Result { return f(m) }

// An outcome that cannot be written, such as on a full disk, is written later:
// the email neither goes twice nor stays on its way without end. An answer from
// long ago, as in an old copy of the panel's files, is not emailed any more.
func TestAnEmailsOutcomeIsNotLost(t *testing.T) {
	s, at, sent := openStore(t), now, 0
	r := mustSend(t, s, ask(alice, siteA, KindDisk, ""), at)
	if _, err := s.Answer(r.ID, StateDone, "", "admin", true, 1, at); err != nil {
		t.Fatal(err)
	}
	// The same answer without the email is another answer.
	if _, err := s.Answer(r.ID, StateDone, "", "admin", false, 1, at); !errors.Is(err, ErrStale) {
		t.Fatalf("the same answer without the email: %v", err)
	}
	var whole []byte
	n := &Notifier{Store: s, Reader: func(string, Customer) (Reader, bool) { return Reader{Address: "alice@example.com"}, true }, Panel: func() string { return "" }, Log: func(string) {}, Now: func() time.Time { return at },
		Mailer: messageFunc(func(outmail.Message) outmail.Result {
			sent++
			// A damaged file is neither read nor written.
			whole, _ = os.ReadFile(s.Path())
			if err := os.WriteFile(s.Path(), []byte("{"), 0o600); err != nil {
				t.Error(err)
			}
			return outmail.Result{Delivered: true, Kind: outmail.Sent}
		})}
	n.tellCustomers(context.Background())
	n.tellCustomers(context.Background())
	if err := os.WriteFile(s.Path(), whole, 0o600); err != nil {
		t.Fatal(err)
	}
	n.tellCustomers(context.Background())
	if all, err := s.All(at); err != nil || sent != 1 || all[0].Told != ToldSent {
		t.Fatalf("%d emails, %+v, %v", sent, all, err)
	}

	old := mustSend(t, s, ask(alice, siteA, KindEmail, ""), at)
	if _, err := s.Answer(old.ID, StateDone, "", "admin", true, 1, at); err != nil {
		t.Fatal(err)
	}
	at = at.Add(3 * Day)
	n.tellCustomers(context.Background())
	if all, err := s.All(at); err != nil || sent != 1 || all[0].Told != ToldFailed || all[0].ToldWhy != whyOld {
		t.Fatalf("%d emails, %+v, %v", sent, all, err)
	}
}
