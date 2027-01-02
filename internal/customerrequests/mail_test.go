package customerrequests

import (
	"context"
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
	if _, err := s.Answer(r.ID, StateDone, "", "", 1, now); err != nil {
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
