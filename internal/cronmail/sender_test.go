package cronmail

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"path/filepath"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/hostcontact"
	"sifruno/internal/operator"
	"sifruno/internal/outmail"
	"sifruno/internal/wizard"
)

const (
	site  = "0123456789abcdef0123456789abcdef"
	other = "fedcba9876543210fedcba9876543210"

	secretCommand = "curl https://example.com/run?token=s3cret-command"
	secretOutput  = "password=s3cret-output"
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

// broker stands in for the Panel helper.
type broker struct {
	accounts []hostaccounts.Account
	cron     map[string]*hostaccounts.CronResult
	fail     map[string]bool
	reads    []string
	out, max int
	// during is run while a read is on its way.
	during func()
}

func (b *broker) List(context.Context) ([]hostaccounts.Account, error) { return b.accounts, nil }

func (b *broker) Cron(_ context.Context, id string) (hostaccounts.CronResult, error) {
	b.out++
	b.max = max(b.max, b.out)
	defer func() { b.out-- }()
	b.reads = append(b.reads, id)
	if b.during != nil {
		b.during()
	}
	if b.fail[id] {
		return hostaccounts.CronResult{}, hostaccounts.ErrUnavailable
	}
	return *b.cron[id], nil
}

type jobs []string

func (j jobs) Succeeded() []wizard.Job {
	var out []wizard.Job
	for _, id := range j {
		out = append(out, wizard.Job{Result: &wizard.Result{AccountID: id}})
	}
	return out
}

type fixture struct {
	*Sender
	t      *testing.T
	post   *post
	broker *broker
	owners map[string][]operator.WebsiteOwner
	made   jobs
	now    time.Time
	dir    string
	noPage bool
	pauses []time.Duration
	logged []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, post: &post{account: 1, answer: delivered}, now: time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC), dir: filepath.Join(dir, "customer-mail"),
		made:   jobs{site},
		broker: &broker{cron: map[string]*hostaccounts.CronResult{}, fail: map[string]bool{}},
		owners: map[string][]operator.WebsiteOwner{site: {{Username: "anna", Name: "Anna Example", Email: "anna@example.com", SignsIn: true}}}}
	f.website(site, "shop.example.com")
	f.open()
	return f
}

func (f *fixture) website(id, domain string) {
	a := hostaccounts.Account{ID: id, Domain: domain, State: "active", Revision: 3}
	f.broker.accounts = append(f.broker.accounts, a)
	f.broker.cron[id] = &hostaccounts.CronResult{Account: a, Recorded: true}
}

func (f *fixture) open() {
	f.t.Helper()
	s, err := Open(Config{Dir: f.dir, Mailer: f.post, Broker: f.broker, Jobs: &f.made,
		Owners: func(id string) []operator.WebsiteOwner { return f.owners[id] },
		Panel:  func() string { return "https://panel.example.com" },
		Contact: func() hostcontact.Contact {
			return hostcontact.Contact{Name: "Example Hosting", Email: "help@example.com"}
		},
		NoCronPage: func(string) bool { return f.noPage },
		Log:        func(line string) { f.logged = append(f.logged, line) },
		Now:        func() time.Time { return f.now },
		Pause: func(_ context.Context, d time.Duration) bool {
			f.pauses = append(f.pauses, d)
			return true
		}})
	if err != nil {
		f.t.Fatal(err)
	}
	f.Sender = s
}

func (f *fixture) turn(on bool) {
	f.t.Helper()
	s, err := f.Status()
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.Save(on, s.Revision); err != nil {
		f.t.Fatal(err)
	}
}

// job is one whose last run ended as result says; "" for none yet.
func job(schedule, command, result string) hostaccounts.CronEntry {
	j := hostaccounts.CronEntry{CronJob: hostaccounts.CronJob{Schedule: schedule, Command: command}}
	if result != "" {
		j.LastRun = &hostaccounts.CronRun{Result: result, Started: "2027-01-02T03:00:00+01:00"}
		if result == hostaccounts.CronFailed {
			j.LastRun.ExitCode, j.LastRun.Output = 2, secretOutput
		}
	}
	return j
}

func failing(schedule string) hostaccounts.CronEntry {
	return job(schedule, secretCommand, hostaccounts.CronFailed)
}

func working(schedule string) hostaccounts.CronEntry {
	return job(schedule, secretCommand, hostaccounts.CronWorked)
}

// after moves the clock, has the website report these jobs, runs a round and
// answers how many emails went out.
func (f *fixture) after(d time.Duration, jobs ...hostaccounts.CronEntry) int {
	f.t.Helper()
	f.now = f.now.Add(d)
	f.broker.cron[site].Jobs = jobs
	// Saving jobs raises the revision.
	f.broker.accounts[0].Revision++
	f.broker.cron[site].Account.Revision = f.broker.accounts[0].Revision
	return f.run()
}

func (f *fixture) run() int {
	f.t.Helper()
	before := len(f.post.sent)
	f.round(context.Background())
	return len(f.post.sent) - before
}

func (f *fixture) expect(what string, got, want int) {
	f.t.Helper()
	if got != want {
		f.t.Fatalf("%s: %d emails, want %d (log: %q)", what, got, want, f.logged)
	}
}

func (f *fixture) last() outmail.Message { return f.post.sent[len(f.post.sent)-1] }

const day = 25 * time.Hour

func TestOffUntilAnAdminTurnsItOn(t *testing.T) {
	f := newFixture(t)
	f.expect("never saved", f.after(0, failing("0 3 * * *")), 0)
	if _, err := os.Stat(f.Path()); !errors.Is(err, os.ErrNotExist) || len(f.broker.reads) != 0 {
		t.Fatalf("something was done without a save: %v, %v", err, f.broker.reads)
	}
	f.turn(true)
	f.expect("turned on: a job that fails already is new", f.run(), 1)
}

func TestTheEmailNamesEachFailedJobAndNeverItsCommandOrOutput(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	f.expect("two of three failed", f.after(0, failing("0 3 * * *"), working("1 * * * *"), failing("*/5 * * * *")), 1)
	m := f.last()
	if m.To != "anna@example.com" || m.Subject != "2 cron jobs of shop.example.com failed" {
		t.Fatalf("%q %q", m.To, m.Subject)
	}
	for _, want := range []string{"Hello Anna Example,", "- Schedule 0 3 * * *: exit code 2, in the run that started 2 Jan 2027 at 03:00 (UTC+01:00)", "- Schedule */5 * * * *:",
		"https://panel.example.com/websites/sites/" + site + "/cron", "can hold passwords", "For help, ask Example Hosting: help@example.com"} {
		if !strings.Contains(m.Text, want) {
			t.Fatalf("the email lacks %q:\n%s", want, m.Text)
		}
	}
	if strings.Contains(m.Text, "1 * * * *") {
		t.Fatalf("a job that worked is named:\n%s", m.Text)
	}
	raw, err := os.ReadFile(f.Path())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"s3cret", "curl"} {
		if strings.Contains(m.Subject+m.Text, secret) || strings.Contains(string(raw), secret) {
			t.Fatalf("%q is in the email or the file:\n%s\n%s", secret, m.Text, raw)
		}
	}
	if info, err := os.Stat(f.Path()); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}
}

func TestWhereTheCustomerCannotOpenThePageNoAddressIsGiven(t *testing.T) {
	for name, c := range map[string]struct {
		noPage, signsIn bool
		want            string
	}{"the plan is without cron jobs": {true, true, "Your host can tell you which command"}, "the login is not set up": {false, false, "Your host can tell you which command"}} {
		f := newFixture(t)
		f.noPage = c.noPage
		f.owners[site][0].SignsIn = c.signsIn
		f.turn(true)
		f.expect(name, f.after(0, failing("0 3 * * *")), 1)
		if text := f.last().Text; !strings.Contains(text, c.want) || strings.Contains(text, "panel.example.com") {
			t.Fatalf("%s:\n%s", name, text)
		}
	}
}

func TestAJobIsToldOfOnceUntilItWorkedOrChanged(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	f.expect("failed", f.after(0, failing("0 3 * * *")), 1)
	f.expect("failed again the next day", f.after(day, failing("0 3 * * *")), 0)
	f.expect("then stopped by a restart", f.after(day, job("0 3 * * *", secretCommand, hostaccounts.CronStopped)), 0)
	f.expect("and failed again", f.after(day, failing("0 3 * * *")), 0)
	f.expect("worked", f.after(day, working("0 3 * * *")), 0)
	f.expect("and failed anew", f.after(day, failing("0 3 * * *")), 1)
	f.expect("changed, and still failing", f.after(day, job("0 3 * * *", "true", hostaccounts.CronFailed)), 1)
	f.expect("removed", f.after(day), 0)
	f.expect("added again", f.after(day, failing("0 3 * * *")), 1)
}

func TestAStoppedRunAndARunNotYetKnownBringNoEmail(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	f.expect("stopped", f.after(0, job("0 3 * * *", "true", hostaccounts.CronStopped), job("1 3 * * *", "true", "")), 0)
}

// A run that Run now started is watched by who pressed it: no email, and the
// job's next failed run by its schedule is told of.
func TestAFailedRunNowBringsNoEmail(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	byHand := failing("0 3 * * *")
	byHand.LastRun.ByHand = true
	f.expect("run by hand", f.after(0, byHand), 0)
	f.expect("then by its schedule", f.after(day, failing("0 3 * * *")), 1)
}

func TestOneEmailADayForAWebsite(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	f.expect("the first", f.after(0, failing("0 3 * * *")), 1)
	f.expect("another job an hour later", f.after(time.Hour, failing("0 3 * * *"), failing("5 3 * * *")), 0)
	f.expect("and a third, short of a day", f.after(22*time.Hour, failing("0 3 * * *"), failing("5 3 * * *"), failing("10 3 * * *")), 0)
	f.expect("after a day", f.after(2*time.Hour, failing("0 3 * * *"), failing("5 3 * * *"), failing("10 3 * * *")), 1)
	if text := f.last().Text; strings.Contains(text, "- Schedule 0 3 * * *") || !strings.Contains(text, "- Schedule 5 3 * * *") || !strings.Contains(text, "- Schedule 10 3 * * *") {
		t.Fatalf("only what began to fail since is named:\n%s", text)
	}
}

func TestSuspendedAndUnrecordedWebsitesAreLeftOut(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	f.expect("failed", f.after(0, failing("0 3 * * *")), 1)
	f.broker.accounts[0].State = "suspended"
	reads := len(f.broker.reads)
	f.expect("suspended", f.after(day, failing("0 3 * * *"), failing("5 3 * * *")), 0)
	if len(f.broker.reads) != reads {
		t.Fatal("a suspended website was read")
	}
	f.broker.accounts[0].State = "active"
	f.broker.cron[site].Recorded = false
	f.expect("results not kept", f.after(day, failing("5 3 * * *")), 0)
	if s, _ := f.Status(); !slices.Equal(s.Unrecorded, []Unrecorded{{site, "shop.example.com"}}) {
		t.Fatalf("the website left out is not named: %+v", s.Unrecorded)
	}
	f.broker.cron[site].Recorded = true
	f.expect("kept again: the first job is still told of", f.after(day, failing("0 3 * * *")), 0)
	if s, _ := f.Status(); len(s.Unrecorded) != 0 {
		t.Fatalf("named although its results are kept: %+v", s.Unrecorded)
	}
}

func TestAFailedReadKeepsWhatIsKnownAndIsTriedAgain(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	f.expect("failed", f.after(0, failing("0 3 * * *")), 1)
	f.broker.fail[site] = true
	f.expect("not read", f.after(day), 0)
	if !slices.ContainsFunc(f.logged, func(l string) bool { return strings.Contains(l, "could not be read") }) {
		t.Fatalf("nothing was logged: %q", f.logged)
	}
	f.broker.fail[site] = false
	f.expect("read again: still told of", f.after(day, failing("0 3 * * *")), 0)
}

func TestWhatWasToldOutlivesAPanelRestart(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	f.expect("failed", f.after(0, failing("0 3 * * *")), 1)
	f.open()
	f.expect("after a restart", f.after(day, failing("0 3 * * *")), 0)
}

func TestOffAndOnAgainTellsOfWhatFailsButNotWithinADay(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	f.expect("failed", f.after(0, failing("0 3 * * *")), 1)
	f.turn(false)
	f.expect("off", f.after(day, failing("0 3 * * *")), 0)
	f.turn(true)
	f.expect("on again", f.run(), 1)
	f.turn(false)
	f.turn(true)
	f.expect("on again within a day", f.run(), 0)
}

func TestOnlyTheWebsitesOwnCustomersAreWrittenTo(t *testing.T) {
	f := newFixture(t)
	f.website(other, "other.example.com")
	f.made = append(f.made, other)
	f.owners[other] = []operator.WebsiteOwner{{Username: "ben", Email: "ben@example.com"}}
	f.broker.cron[other].Jobs = []hostaccounts.CronEntry{failing("7 7 * * *")}
	f.turn(true)
	f.expect("both", f.after(0, failing("0 3 * * *")), 2)
	for _, m := range f.post.sent {
		foreign := "other.example.com"
		if m.To == "ben@example.com" {
			foreign = "shop.example.com"
		}
		if strings.Contains(m.Subject+m.Text, foreign) {
			t.Fatalf("%s was told of %s", m.To, foreign)
		}
	}
	// Nobody to write to, not a website of the wizard's: not read.
	f.owners[other] = nil
	f.made = nil
	reads := len(f.broker.reads)
	f.after(day, failing("0 3 * * *"))
	if len(f.broker.reads) != reads {
		t.Fatalf("read without need: %v", f.broker.reads[reads:])
	}
}

func TestWhatIsKeptOfAGoneWebsiteIsDropped(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	f.expect("failed", f.after(0, failing("0 3 * * *")), 1)
	f.broker.accounts = nil
	f.run()
	raw, err := os.ReadFile(f.Path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), site) {
		t.Fatalf("still kept:\n%s", raw)
	}
}

func TestAFailedSendIsTriedLaterAndARefusedAddressOnlyOnce(t *testing.T) {
	f := newFixture(t)
	f.post.answer = outmail.Result{Kind: outmail.KindRecipient, ForNow: true, Reason: "Not sent: later."}
	f.turn(true)
	f.expect("the server says later", f.after(0, failing("0 3 * * *")), 1)
	f.expect("at once again", f.run(), 0)
	if s, _ := f.Status(); len(s.Sent) != 1 || !s.Sent[0].Again || s.Sent[0].Jobs != 1 {
		t.Fatalf("%+v", s.Sent)
	}
	f.post.answer = delivered
	f.expect("a quarter of an hour later", f.after(15*time.Minute, failing("0 3 * * *")), 1)
	if s, _ := f.Status(); len(s.Sent) != 1 || !s.Sent[0].Delivered {
		t.Fatalf("%+v", s.Sent)
	}

	f = newFixture(t)
	f.post.answer = outmail.Result{Kind: outmail.KindRecipient, Reason: "Not sent: no such user."}
	f.turn(true)
	f.expect("refused for good", f.after(0, failing("0 3 * * *")), 1)
	f.expect("not again", f.after(day, failing("0 3 * * *")), 0)
	f.post.account = 2
	f.expect("another account may take it", f.after(time.Hour, failing("0 3 * * *")), 1)
}

func TestAJobOfARefusedEmailIsNamedInTheNextOne(t *testing.T) {
	refused := outmail.Result{Kind: outmail.KindRecipient, Reason: "Not sent: mailbox full."}
	first, second, third := failing("0 3 * * *"), failing("5 3 * * *"), failing("10 3 * * *")
	f := newFixture(t)
	f.turn(true)
	f.expect("the first arrives", f.after(0, first), 1)
	f.post.answer = refused
	f.expect("the second is refused", f.after(day, first, second), 1)
	f.expect("alone it brings no other try", f.after(day, first, second), 0)
	f.post.answer = delivered
	f.expect("a third job fails", f.after(day, first, second, third), 1)
	if text := f.last().Text; strings.Contains(text, "- Schedule 0 3 * * *") || !strings.Contains(text, "- Schedule 5 3 * * *") || !strings.Contains(text, "- Schedule 10 3 * * *") {
		t.Fatalf("the two it was not told of are named:\n%s", text)
	}
	f.expect("and then all are told of", f.after(day, first, second, third), 0)

	// The account saved again: only what was refused is new.
	f = newFixture(t)
	f.turn(true)
	f.expect("the first arrives", f.after(0, first), 1)
	f.post.answer = refused
	f.expect("the second is refused", f.after(day, first, second), 1)
	f.post.account, f.post.answer = 2, delivered
	f.expect("through another account", f.after(time.Hour, first, second), 1)
	if text := f.last().Text; strings.Contains(text, "- Schedule 0 3 * * *") || !strings.Contains(text, "- Schedule 5 3 * * *") {
		t.Fatalf("only the refused one is named:\n%s", text)
	}
}

func TestNothingIsSentThatCouldNotBeNoted(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	r, err := f.read()
	if err != nil {
		t.Fatal(err)
	}
	// Another address's jobs fill the file, but for less than one more email.
	r.Told = append(r.Told, told{Website: site, Address: "anna@example.com", At: f.now.Add(-day), Jobs: []string{strings.Repeat("x", maxFileBytes-3000)}})
	if err := f.write(r); err != nil {
		t.Fatal(err)
	}
	if err := f.keeps(1); err == nil {
		t.Fatal("a file without room passes")
	}
	r.Told = nil
	if err := f.write(r); err != nil {
		t.Fatal(err)
	}
	if err := f.keeps(50); err != nil {
		t.Fatal(err)
	}
}

func TestAnAccountThatFailsStopsTheRoundAndBacksOff(t *testing.T) {
	f := newFixture(t)
	f.website(other, "other.example.com")
	f.made = append(f.made, other)
	f.owners[other] = f.owners[site]
	f.broker.cron[other].Jobs = []hostaccounts.CronEntry{failing("7 7 * * *")}
	f.post.answer = outmail.Result{Account: true, Reason: "Not sent: wrong password."}
	f.turn(true)
	f.expect("one try, not one a website", f.after(0, failing("0 3 * * *")), 1)
	reads := len(f.broker.reads)
	f.expect("waiting", f.run(), 0)
	if len(f.broker.reads) != reads {
		t.Fatal("websites were read while nothing can be sent")
	}
	f.post.answer = delivered
	f.now = f.now.Add(15 * time.Minute)
	f.expect("later", f.run(), 2)
}

func TestWithoutAnEmailAccountNothingIsReadOrSent(t *testing.T) {
	f := newFixture(t)
	f.post.unset = true
	f.turn(true)
	f.expect("no account", f.after(0, failing("0 3 * * *")), 0)
	if len(f.broker.reads) != 0 {
		t.Fatal("read")
	}
}

func TestAnUnreadableFileSendsNothingAndSaysSo(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	if err := os.WriteFile(f.Path(), []byte("not this"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.expect("damaged", f.after(0, failing("0 3 * * *")), 0)
	if len(f.logged) != 1 || !strings.Contains(f.logged[0], "could not be read") {
		t.Fatalf("%q", f.logged)
	}
	if err := f.Save(false, 1); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("%v", err)
	}
}

func TestAWebsiteWithoutJobsIsReadOnceUntilItsJobsAreSaved(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	f.run()
	f.run()
	if len(f.broker.reads) != 1 {
		t.Fatalf("%v", f.broker.reads)
	}
	f.expect("jobs were saved", f.after(0, failing("0 3 * * *")), 1)
	if len(f.broker.reads) != 2 {
		t.Fatalf("%v", f.broker.reads)
	}
}

func TestReadsAreOneAtATimeAndSpreadOut(t *testing.T) {
	f := newFixture(t)
	for i := range 199 {
		id := fmt.Sprintf("%032x", i+1)
		f.website(id, fmt.Sprintf("w%d.example.com", i))
		f.made = append(f.made, id)
		f.owners[id] = f.owners[site]
	}
	f.turn(true)
	f.after(0, working("0 3 * * *"))
	if len(f.broker.reads) != 200 || f.broker.max != 1 || len(f.pauses) != 199 || f.pauses[0] != 2*time.Second {
		t.Fatalf("%d reads, %d at once, %d pauses, %v", len(f.broker.reads), f.broker.max, len(f.pauses), f.pauses[:1])
	}
}

func TestASlowReadIsFollowedByALongerPause(t *testing.T) {
	f := newFixture(t)
	for i := range 2 {
		id := fmt.Sprintf("%032x", i+1)
		f.website(id, fmt.Sprintf("w%d.example.com", i))
		f.made = append(f.made, id)
		f.owners[id] = f.owners[site]
	}
	f.turn(true)
	took := []time.Duration{3 * time.Second, time.Millisecond, 0}
	f.broker.during = func() { f.now, took = f.now.Add(took[0]), took[1:] }
	f.run()
	if !slices.Equal(f.pauses, []time.Duration{12 * time.Second, 2 * time.Second}) {
		t.Fatalf("%v", f.pauses)
	}
}

func TestSavingOverANewerSettingIsRefused(t *testing.T) {
	f := newFixture(t)
	f.turn(true)
	if err := f.Save(false, 0); !errors.Is(err, ErrStale) {
		t.Fatalf("%v", err)
	}
}
