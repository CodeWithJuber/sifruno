package spacemail

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sifruno/internal/alerts"
	"sifruno/internal/hostcontact"
	"sifruno/internal/operator"
	"sifruno/internal/outmail"
)

const (
	site  = "host-0123456789abcdef0123456789abcdef"
	other = "host-fedcba9876543210fedcba9876543210"
)

// post is the mail account: what it is told to answer, and what it was sent.
type post struct {
	account uint64
	unset   bool
	answer  outmail.Result
	sent    []outmail.Message
}

var delivered = outmail.Result{Delivered: true, Kind: outmail.Sent, Reason: "Sent."}

func (p *post) Account() (uint64, bool, error) { return p.account, !p.unset, nil }
func (p *post) Send(_ context.Context, m outmail.Message) outmail.Result {
	p.sent = append(p.sent, m)
	return p.answer
}

type fixture struct {
	*Sender
	t      *testing.T
	post   *post
	owners map[string][]operator.WebsiteOwner
	now    time.Time
	dir    string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, post: &post{account: 1, answer: delivered}, now: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC), dir: filepath.Join(dir, "customer-mail"),
		owners: map[string][]operator.WebsiteOwner{site: {{Username: "anna", Name: "Anna Example", Email: "anna@example.com", SignsIn: true}}}}
	f.open()
	return f
}

func (f *fixture) open() {
	f.t.Helper()
	s, err := Open(Config{Dir: f.dir, Mailer: f.post, Owners: func(id string) []operator.WebsiteOwner { return f.owners[id] },
		Panel: func() string { return "https://panel.example.com" },
		Contact: func() hostcontact.Contact {
			return hostcontact.Contact{Name: "Example Hosting", Email: "help@example.com"}
		},
		Now: func() time.Time { return f.now }})
	if err != nil {
		f.t.Fatal(err)
	}
	f.Sender = s
}

func (f *fixture) on() {
	f.t.Helper()
	s, err := f.Status()
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.Save(true, s.Revision); err != nil {
		f.t.Fatal(err)
	}
}

func near(id string) alerts.WebsiteSpace {
	return alerts.WebsiteSpace{ID: id, Domain: "shop.example.com", Used: "4.2 GB", Limit: "5.0 GB", Percent: 83, Near: true}
}

func full(id string) alerts.WebsiteSpace {
	return alerts.WebsiteSpace{ID: id, Domain: "shop.example.com", Used: "5.0 GB", Limit: "5.0 GB", Percent: 100, Near: true, Full: true}
}

// roomy is a website that was read and is below both points.
func roomy(id string) alerts.WebsiteSpace {
	return alerts.WebsiteSpace{ID: id, Domain: "shop.example.com"}
}

// after moves the clock, runs a check that found these websites, and answers
// how many emails went out.
func (f *fixture) after(d time.Duration, found ...alerts.WebsiteSpace) int {
	f.t.Helper()
	f.now = f.now.Add(d)
	before := len(f.post.sent)
	f.See(found)
	f.round(context.Background())
	return len(f.post.sent) - before
}

func (f *fixture) expect(what string, got, want int) {
	f.t.Helper()
	if got != want {
		f.t.Fatalf("%s: %d emails, want %d", what, got, want)
	}
}

func TestOffUntilAnAdminTurnsItOn(t *testing.T) {
	f := newFixture(t)
	f.expect("never saved", f.after(0, full(site)), 0)
	if _, err := os.Stat(f.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a file was written without a save: %v", err)
	}
	s, err := f.Status()
	if err != nil || s.Enabled || !s.Known || s.Near != 1 || s.Reachable != 1 {
		t.Fatalf("%+v %v", s, err)
	}
	f.on()
	f.expect("on", f.after(0, full(site)), 1)
	if err := f.Save(false, 0); !errors.Is(err, ErrStale) {
		t.Fatalf("a save over a newer one: %v", err)
	}
	if err := f.Save(false, 1); err != nil {
		t.Fatal(err)
	}
	f.expect("off again", f.after(0, near(other)), 0)
}

func TestOneEmailForEachPoint(t *testing.T) {
	f := newFixture(t)
	f.on()
	f.expect("near", f.after(0, near(site)), 1)
	f.expect("still near", f.after(5*time.Minute, near(site)), 0)
	f.expect("near for weeks", f.after(30*24*time.Hour, near(site)), 0)
	f.expect("full", f.after(time.Hour, full(site)), 1)
	f.expect("still full", f.after(48*time.Hour, full(site)), 0)
	f.expect("back to near, which it was told", f.after(time.Hour, near(site)), 0)
	f.expect("full again after a day", f.after(24*time.Hour, full(site)), 1)
	f.expect("down and full again the same day", f.after(time.Hour, roomy(site)), 0)
	f.expect("the same day", f.after(time.Hour, full(site)), 0)
	f.expect("the next day", f.after(24*time.Hour, full(site)), 1)
	// Well below for a week: near is news again.
	f.expect("below", f.after(time.Hour, roomy(site)), 0)
	f.expect("near within the week", f.after(3*24*time.Hour, near(site)), 0)
	f.expect("near after it", f.after(4*24*time.Hour, near(site)), 1)
	// Nothing is kept of a website that is fine.
	f.after(8*24*time.Hour, roomy(site))
	if r, err := f.read(); err != nil || len(r.Told) != 0 {
		t.Fatalf("kept: %+v %v", r.Told, err)
	}
}

func TestARestartForgetsNothing(t *testing.T) {
	f := newFixture(t)
	f.on()
	f.expect("near", f.after(0, near(site)), 1)
	f.open()
	if s, _ := f.Status(); s.Known || !s.Enabled {
		t.Fatalf("before the first check: %+v", s)
	}
	f.round(context.Background())
	if len(f.post.sent) != 1 {
		t.Fatal("sent before a check ran")
	}
	f.expect("after a restart", f.after(time.Minute, near(site)), 0)
}

func TestEachAddressIsToldOfItsOwn(t *testing.T) {
	f := newFixture(t)
	f.owners[site] = append(f.owners[site], operator.WebsiteOwner{Username: "ben", Email: "ben@example.com"}, operator.WebsiteOwner{Username: "anna2", Email: "Anna@example.com"})
	f.on()
	f.expect("two addresses, one of them twice", f.after(0, near(site), near(other)), 2)
	// The website goes to another customer, who knows nothing of it.
	f.owners[site] = []operator.WebsiteOwner{{Username: "carl", Email: "carl@example.com"}}
	f.expect("a new customer", f.after(time.Hour, near(site)), 1)
	// It comes back within the week, or a login is turned off and on: they
	// were told.
	f.owners[site] = []operator.WebsiteOwner{{Username: "anna", Email: "anna@example.com"}, {Username: "carl", Email: "carl@example.com"}}
	f.expect("back to the first one", f.after(24*time.Hour, near(site)), 0)
	f.expect("who keeps it is not told for being kept", f.after(30*24*time.Hour, near(site)), 0)
	f.owners[site] = f.owners[site][1:]
	f.after(time.Hour, near(site))
	r, err := f.read()
	if err != nil || len(r.Told) != 1 || r.Told[0].Address != "carl@example.com" {
		t.Fatalf("who no longer has the website is still kept: %+v %v", r.Told, err)
	}
}

// A website that a check did not read is not one that went below.
func TestWhatIsNotReadIsNotBelow(t *testing.T) {
	f := newFixture(t)
	f.on()
	f.expect("full", f.after(0, full(site)), 1)
	for day := range 10 {
		f.expect("left out of one check a day", f.after(time.Hour), 0)
		if n := f.after(23*time.Hour, full(site)); n != 0 {
			t.Fatalf("day %d: %d emails about a website that was full all the time", day, n)
		}
	}
	f.expect("below", f.after(time.Hour, roomy(site)), 0)
	f.expect("full again", f.after(time.Hour, full(site)), 1)
}

func TestWhatFailsIsTriedAgain(t *testing.T) {
	f := newFixture(t)
	f.owners[other] = []operator.WebsiteOwner{{Username: "ben", Email: "ben@example.com"}}
	f.on()
	f.post.answer = outmail.Result{Kind: outmail.KindSignIn, Account: true, Reason: "Not sent: the server refused the sign-in."}
	f.expect("a wrong password is tried once, not once for each customer", f.after(0, near(site), near(other)), 1)
	s, _ := f.Status()
	if len(s.Sent) != 1 || s.Sent[0].Delivered || !s.Sent[0].Again || s.Sent[0].Domain != "shop.example.com" {
		t.Fatalf("%+v", s.Sent)
	}
	f.expect("again at the next check", f.after(5*time.Minute, near(site), near(other)), 1)
	f.expect("then later", f.after(5*time.Minute, near(site), near(other)), 0)
	// The admin saves the right password: no more waiting.
	f.post.account, f.post.answer = 2, delivered
	f.expect("a saved account", f.after(5*time.Minute, near(site), near(other)), 2)
	if s, _ = f.Status(); len(s.Sent) != 2 || !s.Sent[0].Delivered || !s.Sent[1].Delivered || s.Sent[0].Again {
		t.Fatalf("%+v", s.Sent)
	}

	// For now, for one address: the others get theirs.
	f = newFixture(t)
	f.on()
	f.post.answer = outmail.Result{Kind: outmail.KindRecipient, ForNow: true, Reason: "Not sent: for now."}
	f.expect("for now", f.after(0, near(site)), 1)
	f.post.answer = delivered
	f.expect("tried again", f.after(5*time.Minute, near(site)), 1)

	// It went below before the next try: nothing is tried any more.
	f = newFixture(t)
	f.on()
	f.post.answer = outmail.Result{Kind: outmail.KindRecipient, ForNow: true}
	f.after(0, near(site))
	f.after(5*time.Minute, roomy(site))
	if s, _ = f.Status(); len(s.Sent) != 1 || s.Sent[0].Again {
		t.Fatalf("%+v", s.Sent)
	}

	// A clock that is set back does not stop the tries.
	f = newFixture(t)
	f.on()
	f.post.answer = outmail.Result{Kind: outmail.KindRecipient, ForNow: true}
	f.after(0, near(site))
	f.expect("a year back", f.after(-365*24*time.Hour, near(site)), 1)
}

// What an account was refused for, such as every address at once, another
// account or a corrected one is not.
func TestARefusalHoldsForItsAccount(t *testing.T) {
	f := newFixture(t)
	f.on()
	f.post.answer = outmail.Result{Kind: outmail.KindRecipient, Reason: "Not sent: relaying denied."}
	f.expect("refused", f.after(0, near(site)), 1)
	f.expect("not tried through the same account", f.after(30*24*time.Hour, near(site)), 0)
	f.post.account, f.post.unset = 2, true
	f.expect("no account", f.after(time.Hour, near(site)), 0)
	f.post.unset, f.post.answer = false, delivered
	f.expect("the account saved again", f.after(time.Hour, near(site)), 1)
	f.expect("and told now", f.after(time.Hour, near(site)), 0)
	f.post.account = 3
	f.expect("one that arrived is not sent again through another account", f.after(time.Hour, near(site)), 0)
}

// The panel stops while the mail server still looks at a message: it may
// have arrived, so the next start must not send it again.
func TestAStopWhileAMessageIsHandedOver(t *testing.T) {
	for kind, want := range map[string]int{outmail.KindUnknown: 0, outmail.KindConnect: 1} {
		f := newFixture(t)
		f.on()
		ctx, stop := context.WithCancel(context.Background())
		mailer := f.Mailer
		f.post.answer = outmail.Result{Kind: kind}
		f.Mailer = breaking{mailer, stop}
		f.See([]alerts.WebsiteSpace{near(site)})
		f.round(ctx)
		f.post.answer = delivered
		f.open()
		f.expect("after the next start", f.after(time.Hour, near(site)), want)
	}
}

// A customer who loses the website during a round is not written to.
func TestWhoLostTheWebsiteMeanwhile(t *testing.T) {
	f := newFixture(t)
	f.owners[other] = []operator.WebsiteOwner{{Username: "ben", Email: "ben@example.com"}}
	f.on()
	f.Mailer = breaking{f.Mailer, func() { f.owners[other] = nil }}
	f.expect("the second one is gone", f.after(0, near(site), near(other)), 1)
}

func TestWhatIsNotSentAgain(t *testing.T) {
	for name, answer := range map[string]outmail.Result{
		"the address is refused for good": {Kind: outmail.KindRecipient, Reason: "Not sent: refused."},
		"never answered for":              {Kind: outmail.KindUnknown, Reason: "It may have arrived."},
	} {
		f := newFixture(t)
		f.on()
		f.post.answer = answer
		f.expect(name, f.after(0, near(site)), 1)
		f.expect(name+": again", f.after(time.Hour, near(site)), 0)
		s, _ := f.Status()
		if len(s.Sent) != 1 || s.Sent[0].Again || s.Sent[0].Delivered || s.Sent[0].Unknown != (answer.Kind == outmail.KindUnknown) {
			t.Fatalf("%s: %+v", name, s.Sent)
		}
		// Another address is another matter, and the old one is over.
		f.owners[site][0].Email = "office@example.com"
		f.expect(name+": a corrected address", f.after(time.Hour, near(site)), 1)
		if s, _ = f.Status(); len(s.Sent) != 1 || s.Sent[0].Address != "office@example.com" {
			t.Fatalf("%s: the old address is still listed: %+v", name, s.Sent)
		}
	}
	f := newFixture(t)
	f.owners[site][0].Email = "анна@example.com"
	f.on()
	f.expect("an address the panel cannot send to", f.after(0, near(site)), 0)
	if s, _ := f.Status(); len(s.Sent) != 1 || s.Sent[0].Again || !strings.Contains(s.Sent[0].Reason, "customer's page") {
		t.Fatalf("%+v", s.Sent)
	}
	f.post.unset = true
	f.expect("no account", f.after(0, near(other)), 0)
}

// A full disk must not end in an email every 5 minutes.
func TestWhatCannotBeNotedIsNotSentWithoutEnd(t *testing.T) {
	if os.Getuid() == 0 && os.Getenv("CI") == "" {
		// root writes into any folder; the file is made unreadable instead.
		t.Log("as root: with a damaged file")
	}
	f := newFixture(t)
	f.on()
	mailer := f.Mailer
	f.Mailer = breaking{mailer, func() { _ = os.WriteFile(f.Path(), []byte("{"), 0600) }}
	f.expect("the send", f.after(0, near(site)), 1)
	f.Mailer = mailer
	if _, err := f.Status(); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("a damaged file: %v", err)
	}
	f.expect("a damaged file sends nothing", f.after(time.Hour, near(site)), 0)
	if err := f.Save(true, 0); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("a save over a damaged file: %v", err)
	}
	_ = os.Remove(f.Path())
	if err := f.Save(true, 0); err != nil {
		t.Fatal(err)
	}
	f.expect("held back while the panel runs", f.after(time.Hour, near(site)), 0)

	// Nor in one at every start: what cannot be noted is not sent at all.
	f = newFixture(t)
	f.on()
	f.expect("below", f.after(0, roomy(site)), 0)
	aside := f.dir + "-aside"
	if err := os.Rename(f.dir, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(aside, f.dir); err != nil {
		t.Fatal(err)
	}
	f.expect("a folder the panel does not write into", f.after(time.Hour, near(site)), 0)
}

type breaking struct {
	Mailer
	then func()
}

func (b breaking) Send(ctx context.Context, m outmail.Message) outmail.Result {
	r := b.Mailer.Send(ctx, m)
	b.then()
	return r
}

func TestTheWords(t *testing.T) {
	f := newFixture(t)
	f.on()
	f.after(0, near(site))
	m := f.post.sent[0]
	if m.To != "anna@example.com" || m.Subject != "shop.example.com has used 83% of its disk space" {
		t.Fatalf("%+v", m)
	}
	want := `Hello Anna Example,

shop.example.com uses 4.2 GB of its 5.0 GB of disk space (83%). When it is full, it cannot take uploads, and new files fail to save.

To make room, delete files the website no longer needs. Your website panel shows how much it uses: https://panel.example.com

If it needs more space, ask Example Hosting: help@example.com

You get one email when a website has used 80% of its disk space, and one when it is full.
`
	if m.Text != want {
		t.Fatalf("%s", m.Text)
	}
	f.after(0, full(site))
	if m = f.post.sent[1]; m.Subject != "shop.example.com has used all of its disk space" || !strings.Contains(m.Text, "shop.example.com has used all of its disk space: 5.0 GB of 5.0 GB. It cannot take uploads") {
		t.Fatalf("%+v", m)
	}
	// No name, no contact, no login that is set up, and a very long domain.
	long := near(site)
	long.Domain = strings.Repeat("a", 240) + ".example"
	m = message(letter{long, operator.WebsiteOwner{Username: "ben"}}, "ben@example.com", "https://panel.example.com", hostcontact.Contact{})
	if len(m.Subject) > 200 || !strings.HasPrefix(m.Text, "Hello ben,\n") || strings.Contains(m.Text, "panel.example.com") || !strings.Contains(m.Text, "ask whoever hosts the website for you.\n") {
		t.Fatalf("%+v", m)
	}
}

func TestAddresses(t *testing.T) {
	for in, want := range map[string]string{"anna@example.com": "anna@example.com", "anna@bücher.example": "anna@xn--bcher-kva.example", "анна@example.com": "", "a b@example.com": "", "anna@exa<mple": ""} {
		if got, err := plainAddress(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
}

// A great many websites at once, as when the emails are first turned on.
func TestARoundHasAnEnd(t *testing.T) {
	f := newFixture(t)
	f.on()
	var all []alerts.WebsiteSpace
	for i := range maxRound + 10 {
		id := "host-" + strings.Repeat("0", 29) + string(rune('a'+i/26)) + string(rune('a'+i%26)) + "0"
		f.owners[id] = f.owners[site]
		all = append(all, near(id))
	}
	f.expect("the first round", f.after(0, all...), maxRound)
	f.expect("the next", f.after(5*time.Minute, all...), 10)
	f.expect("and then none", f.after(5*time.Minute, all...), 0)
	if s, _ := f.Status(); len(s.Sent) != maxSent || s.Near != maxRound+10 {
		t.Fatalf("%d kept, %d near", len(s.Sent), s.Near)
	}

	// What arrives does not push out what did not.
	f = newFixture(t)
	for _, w := range all {
		f.owners[w.ID] = f.owners[site]
	}
	f.on()
	f.post.answer = outmail.Result{Kind: outmail.KindRecipient, Reason: "Not sent: refused."}
	f.expect("refused", f.after(0, all[:30]...), 30)
	f.post.answer = delivered
	f.expect("taken", f.after(time.Hour, all...), 30)
	s, _ := f.Status()
	failed := 0
	for _, e := range s.Sent {
		if !e.Delivered {
			failed++
		}
	}
	if failed != 30 || len(s.Sent) != 30+maxSent {
		t.Fatalf("%d of %d did not arrive", failed, len(s.Sent))
	}
}

func TestRunSendsWhenItIsToldTo(t *testing.T) {
	f := newFixture(t)
	f.on()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	sent := make(chan struct{}, 1)
	f.Mailer = breaking{f.Mailer, func() { sent <- struct{}{} }}
	go func() { defer close(done); f.Run(ctx) }()
	f.See([]alerts.WebsiteSpace{near(site)})
	select {
	case <-sent:
	case <-time.After(10 * time.Second):
		t.Fatal("nothing was sent")
	}
	stop()
	<-done
}
