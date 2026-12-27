//go:build linux

package hostaccounts

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeWebmail struct {
	chain   []byte
	calls   []string // each forgotten address, and what the mail server had then
	seen    func(address string) string
	refuses bool
}

func (f *fakeWebmail) Publish(chain []byte) error {
	if f.refuses {
		return ErrUnavailable
	}
	f.chain = slices.Clone(chain)
	return nil
}

func (f *fakeWebmail) Forget(_ context.Context, address string) error {
	call := address
	if f.seen != nil {
		call += " " + f.seen(address)
	}
	f.calls = append(f.calls, call)
	if f.refuses {
		return ErrUnavailable
	}
	return nil
}

func (f *fakeWebmail) take() string {
	calls := strings.Join(f.calls, ", ")
	f.calls = nil
	return calls
}

// webmailStore is an account with email on, and webmail that notes whether
// the mail server had the mailbox, or the domain, when it was asked.
func webmailStore(t *testing.T) (*store, *fakeWebmail, Account) {
	t.Helper()
	s, _, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 1000)
	f := &fakeWebmail{}
	f.seen = func(address string) string {
		name, domain, _ := strings.Cut(address, "@")
		d, hosted, err := s.mail.Domain(context.Background(), domain)
		if err != nil {
			return "unknown"
		}
		if !hosted {
			return "gone"
		}
		accounts, err := s.mail.Accounts(context.Background(), d.ID)
		if err != nil {
			return "unknown"
		}
		if slices.ContainsFunc(accounts, func(a stalwartAccount) bool { return a.Name == name }) {
			return "there"
		}
		return "gone"
	}
	s.webmail = f
	return s, f, a
}

func TestWebmailForgetsBeforeAMailboxIsMadeAndAfterItIsGone(t *testing.T) {
	ctx := context.Background()
	s, f, a := webmailStore(t)
	createBox(t, s, a, "info", 100)
	if got := f.take(); got != "info@"+a.Domain+" gone" {
		t.Fatalf("made: %s", got)
	}
	if _, err := s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, seen(t, s, a), "info"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if got := f.take(); got != "info@"+a.Domain+" gone" {
		t.Fatalf("deleted: %s", got)
	}
	// A repeat of a deletion whose answer was lost finishes it.
	if _, err := s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, seen(t, s, a), "info"}, "test operator"); err != ErrMailboxNotFound {
		t.Fatal(err)
	}
	if got := f.take(); got != "info@"+a.Domain+" gone" {
		t.Fatalf("deleted again: %s", got)
	}
	createBox(t, s, a, "info", 100)
	f.take()
	if _, err := s.disableEmail(ctx, a.ID, DisableEmailInput{a.Revision, a.Domain}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if got := f.take(); got != "@"+a.Domain+" gone" {
		t.Fatalf("email off: %s", got)
	}
	// A repeat finishes what a broker that stopped left.
	if _, err := s.disableEmail(ctx, a.ID, DisableEmailInput{a.Revision, a.Domain}, "test operator"); err != ErrEmailNotHosted {
		t.Fatal(err)
	}
	if got := f.take(); got != "@"+a.Domain+" gone" {
		t.Fatalf("email off again: %s", got)
	}
	// So does deleting the account, before its domain can be another's.
	if err := s.emailGone(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.take(); got != "@"+a.Domain+" gone" {
		t.Fatalf("account deleted: %s", got)
	}
}

// An account that never had email has nothing in webmail.
func TestWebmailIsNotAskedForAnAccountWithoutEmail(t *testing.T) {
	s, _, a := emailTestStore(t)
	f := &fakeWebmail{}
	s.webmail = f
	if err := s.emailGone(context.Background(), a.ID); err != nil || f.take() != "" {
		t.Fatal(err)
	}
}

// What an earlier owner of the address left must be gone first: otherwise no
// mailbox is made. A deletion is not undone for it.
func TestWebmailThatDoesNotForget(t *testing.T) {
	ctx := context.Background()
	s, f, a := webmailStore(t)
	createBox(t, s, a, "info", 100)
	f.refuses = true
	before := emailActionsOf(t, s, a.ID)
	in := CreateMailboxInput{a.Revision, "sales", testMailPassword, 100}
	if _, err := s.createMailbox(ctx, a.ID, in, "test operator"); err != ErrWebmailData || !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if e, err := s.email(ctx, a.ID); err != nil || len(e.Mailboxes) != 1 || !slices.Equal(before, emailActionsOf(t, s, a.ID)) {
		t.Fatalf("%+v %v", e, err)
	}
	if _, err := s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, seen(t, s, a), "info"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if e, err := s.email(ctx, a.ID); err != nil || len(e.Mailboxes) != 0 {
		t.Fatalf("%+v %v", e, err)
	}
	// Over the broker's own routes the answer keeps its name.
	if _, err := brokerClient(t, s).CreateMailbox(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrWebmailData) {
		t.Fatal(err)
	}
}

func TestWebmailForgetsBeforeAMovedMailbox(t *testing.T) {
	p := moveFixture(t)
	f := &fakeWebmail{refuses: true}
	p.s.webmail = f
	var one *MailboxError
	if _, err := p.bring(keep("info")); !errors.Is(err, ErrWebmailData) || !errors.As(err, &one) || one.Name != "info" {
		t.Fatal(err)
	}
	if p.opens("info", oldPasswordOf("info")) || p.moved(t) != "" {
		t.Fatalf("a mailbox after a refusal: %s", p.moved(t))
	}
	f.refuses, f.calls = false, nil
	if _, err := p.bring(keep("info"), keep("sales")); err != nil || !p.opens("info", oldPasswordOf("info")) {
		t.Fatal(err)
	}
	if got := f.take(); got != "info@fixture.test, sales@fixture.test" {
		t.Fatal(got)
	}
}

// Webmail gets the certificates of the file, never the key, once the mail
// server reads it; the web server restarts for a new one only.
func TestWebmailFollowsTheMailCertificate(t *testing.T) {
	ctx := context.Background()
	old, next := newTestChain(t, "mail.example.com"), newTestChain(t, "mail.example.com")
	tls := &fakeMailTLS{file: mailPair(old, t)}
	s, c := mailCertificateClient(t, tls)
	web := &fakeWebmail{}
	s.webmail = web
	reloads := 0
	var refused error
	f := newWebmailFollower(func(context.Context) error { reloads++; return refused })
	s.webmailWake = f.wake

	for range 2 {
		if err := f.follow(ctx, s); err != nil || reloads != 1 || string(web.chain) != old.certPEM() || bytes.Contains(web.chain, []byte("PRIVATE")) {
			t.Fatalf("%v, %d reloads, webmail has\n%s", err, reloads, web.chain)
		}
	}
	// The mail server did not confirm the new one: it may still show the old.
	tls.failUp = true
	in := next.input(t, 1)
	if res, err := c.SetMailCertificate(ctx, MailCertificateInput{in.CertPEM, in.KeyPEM}, "panel certificates"); err != nil || res.Reloaded {
		t.Fatal(res, err)
	}
	select {
	case <-f.wakeup:
	default:
		t.Fatal("a new certificate wakes nobody")
	}
	if err := f.follow(ctx, s); err == nil || reloads != 1 || string(web.chain) != old.certPEM() {
		t.Fatalf("%v, %d reloads", err, reloads)
	}
	tls.failUp = false
	refused = ErrUnavailable
	if err := f.follow(ctx, s); err == nil || reloads != 2 || string(web.chain) != next.certPEM() {
		t.Fatalf("%v, %d reloads", err, reloads)
	}
	refused = nil
	if err := f.follow(ctx, s); err != nil || reloads != 3 || f.shown != fingerprintOf(next.leaf) {
		t.Fatalf("%v, %d reloads", err, reloads)
	}
	// Without a mail server there is nothing to follow, and nothing to say.
	tls.off = true
	if err := f.follow(ctx, s); err != nil || reloads != 3 {
		t.Fatalf("%v, %d reloads", err, reloads)
	}
}

// A broker that stopped between writing a new certificate and Stalwart's
// answer leaves a mail server that still shows the one before. The next
// broker asks Stalwart first, and webmail keeps the old one until then.
func TestWebmailCertificateAfterARestart(t *testing.T) {
	ctx := context.Background()
	old, next := newTestChain(t, "mail.example.com"), newTestChain(t, "mail.example.com")
	tls := &fakeMailTLS{file: mailPair(next, t), failUp: true}
	web := &fakeWebmail{chain: []byte(old.certPEM())}
	s := &store{webmail: web}
	s.mailTLS.system = tls
	reloads := 0
	f := newWebmailFollower(func(context.Context) error { reloads++; return nil })
	if f.shown = s.webmailStart(); f.shown != fingerprintOf(next.leaf) || tls.reloads != 0 {
		t.Fatalf("%s, Stalwart asked %d times at start", f.shown, tls.reloads)
	}
	if err := f.follow(ctx, s); err == nil || tls.reloads != 1 || string(web.chain) != old.certPEM() {
		t.Fatalf("%v, asked %d times", err, tls.reloads)
	}
	tls.failUp = false
	for range 2 {
		// The web server read the file's certificate at start.
		if err := f.follow(ctx, s); err != nil || tls.reloads != 2 || string(web.chain) != next.certPEM() || reloads != 0 {
			t.Fatalf("%v, asked %d times, %d restarts", err, tls.reloads, reloads)
		}
	}
	// Without a mail server or a certificate there is nothing to say.
	for name, tls := range map[string]*fakeMailTLS{"no mail server": {off: true}, "no certificate": {file: []byte("x")}} {
		s := &store{webmail: web}
		s.mailTLS.system = tls
		if got := s.webmailStart(); got != "" {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestWebmailFollowerTriesAgainAndEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, _ := mailCertificateClient(t, &fakeMailTLS{file: mailPair(newTestChain(t, "mail.example.com"), t)})
	s.webmail = &fakeWebmail{}
	tries := make(chan struct{}, 8)
	f := newWebmailFollower(func(context.Context) error { tries <- struct{}{}; return ErrUnavailable })
	f.retry = time.Millisecond
	ended := make(chan struct{})
	go func() { f.run(ctx, s); close(ended) }()
	for range 2 {
		select {
		case <-tries:
		case <-time.After(10 * time.Second):
			t.Fatal("not tried again")
		}
	}
	cancel()
	for {
		select {
		case <-tries:
		case <-ended:
			return
		case <-time.After(10 * time.Second):
			t.Fatal("it does not end")
		}
	}
}

func TestPublicChain(t *testing.T) {
	c := newTestChain(t, "mail.example.com")
	key := string(pkcs8PEM(t, c.key))
	for name, file := range map[string]string{"key last": c.certPEM() + key, "key first": key + c.certPEM()} {
		if got, err := publicChain([]byte(file)); err != nil || string(got) != c.certPEM() {
			t.Errorf("%s: %v\n%s", name, err, got)
		}
	}
	for name, file := range map[string]string{"a key alone": key, "nothing": "", "no PEM": "certificate"} {
		if got, err := publicChain([]byte(file)); err == nil {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestWebmailAddress(t *testing.T) {
	for _, good := range []string{"info@example.com", "@example.com", "a.b-c_d@shop.example.com"} {
		if !validWebmailAddress(good) {
			t.Errorf("refused %q", good)
		}
	}
	for _, bad := range []string{"", "@", "info", "info@", "Info@example.com", "info@example.com\n@other.test", "info@example.com other", "a@b@example.com", "%@example.com", "--help@example.com\x00"} {
		if validWebmailAddress(bad) {
			t.Errorf("took %q", bad)
		}
	}
}

// Nobody gets a website at the name where people type their mail passwords.
// One that has it keeps it, and can still change its other domains.
func TestWebmailNameIsNoWebsites(t *testing.T) {
	ctx := context.Background()
	s, _ := webStore(t)
	live := liveFixture(t, s)
	if _, err := s.setSiteDomains(ctx, live.Account.ID, domainsInput(live, []string{"mail.example.test"}), "test operator"); err != nil {
		t.Fatal(err)
	}
	s.web = &WebOptions{ServerUser: "nobody", WebmailHost: "mail.example.test"}
	live = recordFor(t, s, live.Account.ID)
	if _, err := s.setSiteDomains(ctx, live.Account.ID, domainsInput(live, []string{"mail.example.test", "shop.example.test"}), "test operator"); err != nil {
		t.Fatalf("a website that has the name: %v", err)
	}
	live = recordFor(t, s, live.Account.ID)
	if _, err := s.setSiteDomains(ctx, live.Account.ID, domainsInput(live, nil), "test operator"); err != nil {
		t.Fatal(err)
	}
	live = recordFor(t, s, live.Account.ID)
	for _, name := range []string{"mail.example.test", "www.mail.example.test"} {
		if _, err := s.setSiteDomains(ctx, live.Account.ID, domainsInput(live, []string{name}), "test operator"); err != ErrMailHostName || !errors.Is(err, ErrConflict) {
			t.Errorf("alias %s: %v", name, err)
		}
		in := CreateInput{Username: "mailacct", Domain: name, Reason: "x"}
		if _, err := s.create(ctx, in, "test operator"); err != ErrMailHostName {
			t.Errorf("create %s: %v", name, err)
		}
		// Over the broker's own routes the answer keeps its name.
		if _, err := brokerClient(t, s).Create(ctx, in, "test operator"); err != ErrMailHostName {
			t.Errorf("create %s, as the panel sees it: %v", name, err)
		}
	}
}
