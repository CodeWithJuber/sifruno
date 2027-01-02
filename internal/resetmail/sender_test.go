package resetmail

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/hostcontact"
	"sifruno/internal/operator"
	"sifruno/internal/outmail"
)

const link = "https://panel.example.test:2083/new-password#SECRET"

type post struct {
	mu      sync.Mutex
	set     bool
	answers []outmail.Result
	sent    []outmail.Message
}

func (p *post) Account() (uint64, bool, error) { return 1, p.set, nil }
func (p *post) Send(_ context.Context, m outmail.Message) outmail.Result {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, m)
	if len(p.answers) == 0 {
		return outmail.Result{Delivered: true, Kind: outmail.Sent, Reason: "Sent."}
	}
	r := p.answers[0]
	p.answers = p.answers[1:]
	return r
}

type rig struct {
	*Sender
	post  *post
	now   time.Time
	log   []string
	waits chan time.Duration
}

func open(t *testing.T, host hostcontact.Contact) *rig {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &rig{post: &post{set: true}, now: time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC), waits: make(chan time.Duration)}
	var mu sync.Mutex
	f.Sender, err = Open(Config{Dir: filepath.Join(root, "customer-mail"), Mailer: f.post, Contact: func() hostcontact.Contact { return host },
		Log: func(line string) { mu.Lock(); defer mu.Unlock(); f.log = append(f.log, line) }, Now: func() time.Time { return f.now }, Wait: func(d time.Duration) { f.waits <- d }})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *rig) on(t *testing.T) {
	t.Helper()
	if err := f.Save(true, 0); err != nil {
		t.Fatal(err)
	}
}

func (f *rig) status(t *testing.T) Status {
	t.Helper()
	s, err := f.Status()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func reset(f *rig) operator.PasswordReset {
	return operator.PasswordReset{Username: "alice", Name: "Alice Baker", Email: "alice@bakery.example.com", URL: link, ExpiresAt: f.now.Add(time.Hour), Works: func() bool { return true }}
}

func TestItIsOffUntilAnAdminTurnsItOn(t *testing.T) {
	f := open(t, hostcontact.Contact{})
	if s := f.status(t); f.Available() || s.Enabled || s.Revision != 0 {
		t.Fatalf("%+v", s)
	}
	f.on(t)
	if !f.Available() {
		t.Fatal("on, and not available")
	}
	f.post.set = false
	if f.Available() {
		t.Fatal("available without an email account")
	}
	f.post.set = true
	if err := f.Save(false, 0); !errors.Is(err, ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	if err := f.Save(false, 1); err != nil || f.Available() {
		t.Fatalf("off: %v", err)
	}
	if st, err := os.Stat(f.Path()); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	for _, damaged := range []string{"", "not this", `{"version":1,"enabled":true,"revision":0}`, `{"version":2,"enabled":true,"revision":3}`, `{"version":1,"enabled":true,"revision":3,"more":1}`, `{"version":1,"enabled":true,"revision":3}{}`} {
		if err := os.WriteFile(f.Path(), []byte(damaged), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Status(); !errors.Is(err, ErrUnreadable) || f.Available() || !errors.Is(f.Save(true, 2), ErrUnreadable) {
			t.Fatalf("%q was read: %v", damaged, err)
		}
	}
}

func TestTheEmails(t *testing.T) {
	f := open(t, hostcontact.Contact{Name: "Bakery Hosting", Email: "help@host.example.com", Phone: "+44 20 7946 0000"})
	f.on(t)
	f.SendLink(reset(f))
	m := f.post.sent[0]
	if m.To != "alice@bakery.example.com" || m.Subject != "Choose a new password - Bakery Hosting" {
		t.Fatalf("%+v", m)
	}
	for _, want := range []string{"Hello Alice Baker,", "\n" + link + "\n", "only for one hour", "a code from the authenticator app", "Your username is alice.", "Ask Bakery Hosting (help@host.example.com, +44 20 7946 0000)", "your password stays as it is"} {
		if !strings.Contains(m.Text, want) {
			t.Fatalf("the email does not say %q:\n%s", want, m.Text)
		}
	}
	r := reset(f)
	r.Name, r.URL = "", "https://panel.example.test:2083"
	f.SendChanged(r)
	if m := f.post.sent[1]; m.Subject != "Your password was changed - Bakery Hosting" || !strings.Contains(m.Text, "Hello alice,") || !strings.Contains(m.Text, "Sign in here: "+r.URL+"\n") || !strings.Contains(m.Text, "If this was not you, tell Bakery Hosting") {
		t.Fatalf("%+v", m)
	}
	s := f.status(t)
	if len(s.Sent) != 2 || !s.Sent[0].Changed || s.Sent[1].Changed || !s.Sent[1].Delivered || s.Sent[1].Username != "alice" || s.Sent[1].Address != "alice@bakery.example.com" {
		t.Fatalf("%+v", s.Sent)
	}
	plain := open(t, hostcontact.Contact{})
	plain.SendLink(reset(plain))
	if m := plain.post.sent[0]; m.Subject != "Choose a new password" || !strings.Contains(m.Text, "Ask whoever gave you your login for a new setup link") {
		t.Fatalf("%+v", m)
	}
}

// The secret is in the email and nowhere else.
func TestTheLinkIsNeitherLoggedNorKept(t *testing.T) {
	f := open(t, hostcontact.Contact{})
	f.on(t)
	f.post.answers = []outmail.Result{{Kind: outmail.KindRecipient, Reason: "Not sent: the mail server refused the address."}}
	f.SendLink(reset(f))
	f.Skipped("alice", "too many links were asked for")
	s := f.status(t)
	if len(s.Sent) != 1 || s.Sent[0].Delivered || s.Sent[0].Again || len(f.log) != 2 || !strings.Contains(f.log[0], "alice: Not sent") || !strings.Contains(f.log[1], "alice: too many") {
		t.Fatalf("%+v %v", s.Sent, f.log)
	}
	raw, err := os.ReadFile(f.Path())
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range append(f.log, string(raw), s.Sent[0].Reason, s.Sent[0].Technical) {
		if strings.Contains(text, "SECRET") || strings.Contains(text, "new-password") {
			t.Fatalf("the link is in %q", text)
		}
	}
}

// A mail server that refuses for now is asked again while the link works.
func TestARefusalForNowIsTriedAgain(t *testing.T) {
	later := outmail.Result{Kind: outmail.KindRecipient, ForNow: true, Reason: "Not sent: come back later."}
	settled := func(t *testing.T, f *rig) Sent {
		t.Helper()
		for range 200 {
			if s := f.status(t).Sent[0]; !s.Again {
				return s
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("it never ended")
		return Sent{}
	}
	t.Run("until it arrives", func(t *testing.T) {
		f := open(t, hostcontact.Contact{})
		f.on(t)
		f.post.answers = []outmail.Result{later, later}
		f.SendLink(reset(f))
		if s := f.status(t).Sent[0]; !s.Again || s.Delivered {
			t.Fatalf("%+v", s)
		}
		if first, second := <-f.waits, <-f.waits; first != retries[0] || second != retries[1] {
			t.Fatalf("%v %v", first, second)
		}
		if s := settled(t, f); !s.Delivered || len(f.post.sent) != 3 {
			t.Fatalf("%+v, %d tries", s, len(f.post.sent))
		}
	})
	t.Run("and then no more", func(t *testing.T) {
		f := open(t, hostcontact.Contact{})
		f.on(t)
		f.post.answers = []outmail.Result{later, later, later}
		f.SendLink(reset(f))
		<-f.waits
		<-f.waits
		if s := settled(t, f); s.Delivered || len(f.post.sent) != 3 {
			t.Fatalf("%+v, %d tries", s, len(f.post.sent))
		}
	})
	t.Run("not once it is turned off", func(t *testing.T) {
		f := open(t, hostcontact.Contact{})
		f.on(t)
		f.post.answers = []outmail.Result{later}
		f.SendLink(reset(f))
		if err := f.Save(false, 1); err != nil {
			t.Fatal(err)
		}
		<-f.waits
		if s := settled(t, f); s.Delivered || len(f.post.sent) != 1 {
			t.Fatalf("%+v, %d tries", s, len(f.post.sent))
		}
	})
}

// A link that was used, or ended, while the server put it off is not sent.
func TestAnEndedLinkIsNotSentLate(t *testing.T) {
	f := open(t, hostcontact.Contact{})
	f.on(t)
	f.post.answers = []outmail.Result{{Kind: outmail.KindRecipient, ForNow: true, Reason: "Not sent: come back later."}}
	r := reset(f)
	r.Works = func() bool { return false }
	f.SendLink(r)
	<-f.waits
	for range 200 {
		if !f.status(t).Sent[0].Again {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if s := f.status(t).Sent[0]; s.Again || s.Delivered || len(f.post.sent) != 1 {
		t.Fatalf("%+v, %d tries", s, len(f.post.sent))
	}
}

// That the password was changed is told also when the server puts it off and
// the links were turned off meanwhile.
func TestTheChangeIsToldAfterARefusalForNow(t *testing.T) {
	f := open(t, hostcontact.Contact{})
	f.post.answers = []outmail.Result{{Kind: outmail.KindRecipient, ForNow: true, Reason: "Not sent: come back later."}}
	r := reset(f)
	r.URL, r.Works = "https://panel.example.test:2083", nil
	f.SendChanged(r)
	if s := f.status(t).Sent[0]; !s.Again {
		t.Fatalf("%+v", s)
	}
	<-f.waits
	for range 200 {
		if f.status(t).Sent[0].Delivered {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if s := f.status(t).Sent[0]; !s.Delivered || s.Again || len(f.post.sent) != 2 {
		t.Fatalf("%+v, %d tries", s, len(f.post.sent))
	}
}

// Some mail servers quote the address they refuse, whole, encoded or cut.
func TestAQuotedLinkIsTakenOutOfTheReply(t *testing.T) {
	for _, quoted := range []string{link, "panel.example.test:2083/new-password%23SECRET", "https://panel.example.test:2083/new-password#SEC", "SECRET"} {
		f := open(t, hostcontact.Contact{})
		f.post.answers = []outmail.Result{{Kind: outmail.KindMessage, Reason: "Not sent: the server refused the message.", Technical: "end of DATA: 554 blocked address " + quoted}}
		f.SendLink(reset(f))
		if s := f.status(t).Sent[0]; strings.Contains(s.Technical, "SEC") || !strings.Contains(s.Technical, "554 blocked address") || !strings.Contains(s.Technical, "[removed]") {
			t.Fatalf("%q", s.Technical)
		}
	}
}

func TestTheLastEmailsAreKept(t *testing.T) {
	f := open(t, hostcontact.Contact{})
	for range maxSent + 3 {
		f.SendChanged(reset(f))
	}
	r := reset(f)
	r.Email = "no address"
	f.SendChanged(r)
	if s := f.status(t); len(s.Sent) != maxSent || s.Sent[0].Delivered || !strings.Contains(s.Sent[0].Reason, "is not one the panel can send to") || len(f.post.sent) != maxSent+3 {
		t.Fatalf("%d: %+v", len(s.Sent), s.Sent[0])
	}
}
