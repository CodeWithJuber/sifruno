package cronmail

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/idna"
	"sifruno/internal/alerts"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/hostcontact"
	"sifruno/internal/operator"
	"sifruno/internal/outmail"
	"sifruno/internal/securestate"
)

const (
	// interval is how long after a round the next one starts, and startWait
	// how long after the panel started the first one does.
	interval  = 15 * time.Minute
	startWait = time.Minute
	// maxPause is the longest pause between two websites' reads; with many
	// websites it is shorter, so that a round spreads over half an interval.
	maxPause = 2 * time.Second
	// readShare: after a read comes a pause of at least this many times as
	// long. The Panel helper does one thing at a time, and a read takes it
	// longer the more websites there are.
	readShare   = 4
	readTimeout = 30 * time.Second
	// quietFor: after an email about a website, the next comes no sooner.
	quietFor = 24 * time.Hour
	// maxRound is the most emails one round sends; the rest follow in the
	// next. Mail services limit how many come at once.
	maxRound = 50
)

// Mailer sends through the admin's account (*outmail.Mailer).
type Mailer interface {
	Account() (revision uint64, set bool, err error)
	Send(ctx context.Context, m outmail.Message) outmail.Result
}

// Broker is what is read of the Panel helper: which hosting accounts there
// are, and one website's cron jobs with how their last runs ended.
type Broker interface {
	List(ctx context.Context) ([]hostaccounts.Account, error)
	Cron(ctx context.Context, id string) (hostaccounts.CronResult, error)
}

// Config is what the sender needs. Jobs says which accounts are websites,
// Owners who has one, Panel the panel's own address (empty for none), Contact
// the host's support contact, and NoCronPage whether the customers of a
// website on that plan cannot open its Cron jobs page, or may not.
type Config struct {
	Dir        string
	Mailer     Mailer
	Broker     Broker
	Jobs       alerts.Jobs
	Owners     func(accountID string) []operator.WebsiteOwner
	Panel      func() string
	Contact    func() hostcontact.Contact
	NoCronPage func(plan string) bool
	Log        func(string)
	// Now and Pause are for tests. Pause waits between two websites' reads
	// and answers false when ctx ended.
	Now   func() time.Time
	Pause func(ctx context.Context, d time.Duration) bool
}

// Sender keeps the setting and who was told what, and sends. Use Open.
type Sender struct {
	Config
	dir  string
	wake chan struct{}

	// mu orders reads and saves of the file, and guards unrecorded.
	mu sync.Mutex
	// unrecorded are the websites that the last round left out because no
	// record of how their jobs end is kept.
	unrecorded []Unrecorded

	// Only the round uses these. tries are those in a row that failed, for
	// the account (key "") and for one website and address, and when the next
	// one is due; they hold for one account. empty is the revision at which a
	// website was found without cron jobs: saving jobs raises it, so the
	// website is not read again until then.
	tries   map[string]try
	account uint64
	empty   map[string]uint64
}

type try struct {
	failed int
	at     time.Time
	wait   time.Duration
}

// Open makes or opens the private folder (0700) that keeps the setting. A
// setting that cannot be read does not stop the panel: nothing is sent, and
// the admin sees the problem on Settings.
func Open(c Config) (*Sender, error) {
	dir, err := securestate.Dir(c.Dir)
	if err != nil {
		return nil, err
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Log == nil {
		c.Log = func(string) {}
	}
	if c.NoCronPage == nil {
		c.NoCronPage = func(string) bool { return false }
	}
	if c.Pause == nil {
		c.Pause = pause
	}
	return &Sender{Config: c, dir: dir, wake: make(chan struct{}, 1), tries: map[string]try{}, empty: map[string]uint64{}}, nil
}

func pause(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// Path is the file that keeps the setting, for an admin's Technical details.
func (s *Sender) Path() string { return s.path() }

// Run looks at the websites every interval, and when Save turns the emails
// on, until ctx ends. One round ends before the next starts, so two reads are
// never out at once.
func (s *Sender) Run(ctx context.Context) {
	timer := time.NewTimer(startWait)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-timer.C:
		}
		s.round(ctx)
		timer.Reset(interval)
	}
}

// Status is the setting, how the last emails went, and which websites with
// cron jobs the last look since the panel started left out.
type Status struct {
	Enabled    bool
	Revision   uint64
	Sent       []Sent
	Unrecorded []Unrecorded
}

// Unrecorded is a website with cron jobs whose results are not kept: its
// crontab is from an earlier release until the jobs are saved again, or the
// server cannot keep them.
type Unrecorded struct{ Website, Domain string }

func (s *Sender) Status() (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.read()
	if err != nil {
		return Status{}, err
	}
	status := Status{Enabled: r.Enabled, Revision: r.Revision, Sent: r.Sent}
	if r.Enabled {
		status.Unrecorded = slices.Clone(s.unrecorded)
	}
	return status, nil
}

// Save turns the emails on or off when expected is the saved revision. Turned
// on, every job that fails now counts as new.
func (s *Sender) Save(enabled bool, expected uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.read()
	if err != nil {
		return err
	}
	if r.Revision != expected {
		return ErrStale
	}
	if enabled && !r.Enabled {
		for i := range r.Told {
			r.Told[i].Jobs, r.Told[i].Held, r.Told[i].Refused = nil, nil, 0
		}
	}
	r.Enabled, r.Revision = enabled, r.Revision+1
	for i := range r.Sent {
		r.Sent[i].Again = r.Sent[i].Again && enabled
	}
	if err := s.write(r); err != nil {
		return err
	}
	if enabled {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return nil
}

// update changes the saved record, and writes it only when that changed
// something. A record that was never saved stays so: nothing was turned on.
func (s *Sender) update(change func(*record)) (record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before, err := s.read()
	if err != nil || before.Revision == 0 {
		return before, err
	}
	after := before
	after.Told, after.Sent = slices.Clone(before.Told), slices.Clone(before.Sent)
	change(&after)
	if reflect.DeepEqual(before, after) {
		return after, nil
	}
	return after, s.write(after)
}

// keeps reports whether the record can be written, with room for an email
// about so many jobs. What is sent and not noted would be sent again after the
// next start.
func (s *Sender) keeps(jobs int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.read()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	// A job's hash takes 35 bytes, and what is told and sent of a website
	// beside them less than 4 KiB.
	if len(raw)+4096+40*jobs >= maxFileBytes {
		return errors.New("the file that keeps it is full")
	}
	return s.write(r)
}

const logPrefix = "email to customers about failed cron jobs: "

// quiet reports whether the time last is less than d ago. One that is ahead
// of the clock (the clock was set back since) says nothing.
func quiet(last, now time.Time, d time.Duration) bool {
	since := now.Sub(last)
	return since >= 0 && since < d
}

func (s *Sender) waits(key string) bool {
	t, ok := s.tries[key]
	return ok && quiet(t.at, s.Now().UTC(), t.wait)
}

func keyOf(website, address string) string { return website + " " + strings.ToLower(address) }

func (s *Sender) has(website, address string) bool {
	return slices.ContainsFunc(s.Owners(website), func(o operator.WebsiteOwner) bool { return strings.EqualFold(o.Email, address) })
}

// round reads each website that has somebody to write to, one after the
// other, and sends what is due.
func (s *Sender) round(ctx context.Context) {
	s.mu.Lock()
	r, err := s.read()
	s.mu.Unlock()
	if err != nil {
		s.Log(logPrefix + err.Error())
		return
	}
	if !r.Enabled {
		return
	}
	account, set, err := s.Mailer.Account()
	if err != nil || !set {
		return // Settings says so
	}
	if account != s.account {
		s.account, s.tries = account, map[string]try{}
	}
	if s.waits("") {
		return
	}
	accounts, err := s.Broker.List(ctx)
	if err != nil {
		s.Log(logPrefix + "the websites could not be listed: " + err.Error())
		return
	}
	made := map[string]bool{}
	for _, j := range s.Jobs.Succeeded() {
		if j.Result != nil {
			made[j.Result.AccountID] = true
		}
	}
	exists := map[string]bool{}
	var websites []hostaccounts.Account
	for _, a := range accounts {
		exists[a.ID] = true
		if !made[a.ID] || a.State != "active" || len(s.Owners(a.ID)) == 0 {
			continue
		}
		if revision, ok := s.empty[a.ID]; ok && revision == a.Revision {
			continue
		}
		websites = append(websites, a)
	}
	if err := s.prune(exists); err != nil {
		s.Log(logPrefix + err.Error())
		return
	}
	if len(websites) == 0 {
		return
	}
	between := min(maxPause, interval/2/time.Duration(len(websites)))
	unread, sent := 0, 0
	var unreadWhy error
	var unrecorded []Unrecorded
	var took time.Duration // the last read
	for i, a := range websites {
		if i > 0 && !s.Pause(ctx, max(between, min(readShare*took, readTimeout))) || ctx.Err() != nil {
			return
		}
		// An admin may have turned the emails off meanwhile.
		if status, err := s.Status(); err != nil || !status.Enabled {
			return
		}
		started := s.Now()
		read, cancel := context.WithTimeout(ctx, readTimeout)
		jobs, err := s.Broker.Cron(read, a.ID)
		cancel()
		took = s.Now().Sub(started)
		if err != nil {
			unread, unreadWhy = unread+1, err // what is kept of it stays
			continue
		}
		delete(s.empty, a.ID)
		if len(jobs.Jobs) == 0 {
			s.empty[a.ID] = jobs.Account.Revision
		}
		if jobs.Account.State != "active" {
			continue // suspended meanwhile
		}
		if !jobs.Recorded {
			if len(jobs.Jobs) > 0 {
				unrecorded = append(unrecorded, Unrecorded{a.ID, a.Domain})
			}
			continue
		}
		if !s.website(ctx, a, jobs.Jobs, account, &sent) {
			break
		}
	}
	s.mu.Lock()
	s.unrecorded = unrecorded
	s.mu.Unlock()
	if unread > 0 {
		s.Log(fmt.Sprintf("%sthe cron jobs of %d websites could not be read, and are looked at again next time: %v", logPrefix, unread, unreadWhy))
	}
}

// prune drops what is kept of websites that are gone, and what nobody needs
// any more.
func (s *Sender) prune(exists map[string]bool) error {
	now := s.Now().UTC()
	_, err := s.update(func(r *record) {
		r.Told = slices.DeleteFunc(r.Told, func(t told) bool {
			// A login turned off and on again within a day is not told anew.
			return !exists[t.Website] || !quiet(t.At, now, quietFor) && !s.has(t.Website, t.Address)
		})
		r.Sent = slices.DeleteFunc(r.Sent, func(e Sent) bool {
			return !exists[e.Website] || now.Sub(e.At) > keepSent || !e.Delivered && !s.has(e.Website, e.Address)
		})
	})
	return err
}

// failure is a job whose last finished run failed, as far as an email and the
// record need it: never its command or output.
type failure struct {
	key, schedule, started string
	code                   int
}

// jobKey names a job by what it is. A changed job is another one.
func jobKey(j hostaccounts.CronJob) string {
	sum := sha256.Sum256([]byte(j.Schedule + "\x00" + j.Command))
	return hex.EncodeToString(sum[:16])
}

// letter is one email that is due.
type letter struct {
	website hostaccounts.Account
	owner   operator.WebsiteOwner
	jobs    []failure
}

func (l letter) key() string { return keyOf(l.website.ID, l.owner.Email) }

// website notes how one website's jobs stand and sends what is due. It
// answers false when the round is to stop.
func (s *Sender) website(ctx context.Context, a hostaccounts.Account, jobs []hostaccounts.CronEntry, account uint64, sent *int) bool {
	var failed []failure
	// still: the jobs there are that have not worked since they failed. A
	// run that was stopped, or one still going on, says nothing.
	still := map[string]bool{}
	for _, j := range jobs {
		key := jobKey(j.CronJob)
		worked := j.LastRun != nil && j.LastRun.Result == hostaccounts.CronWorked
		still[key] = !worked
		// Who pressed Run now watches that run, so it is no news by email.
		if j.LastRun != nil && j.LastRun.Result == hostaccounts.CronFailed && !j.LastRun.ByHand && !slices.ContainsFunc(failed, func(f failure) bool { return f.key == key }) {
			failed = append(failed, failure{key, j.Schedule, j.LastRun.Started, j.LastRun.ExitCode})
		}
	}
	owners := s.Owners(a.ID)
	now := s.Now().UTC()
	var due []letter
	r, err := s.update(func(r *record) {
		due = nil
		for i, t := range r.Told {
			if t.Website != a.ID {
				continue
			}
			if t.Refused != 0 && t.Refused != account {
				t.At, t.Held, t.Refused = time.Time{}, nil, 0
			}
			t.Jobs, t.Held = only(t.Jobs, still), only(t.Held, still)
			r.Told[i] = t
		}
		r.Told = slices.DeleteFunc(r.Told, func(t told) bool {
			return t.Website == a.ID && len(t.Jobs) == 0 && len(t.Held) == 0 && !quiet(t.At, now, quietFor)
		})
		taken := map[string]bool{}
		for _, o := range owners {
			l := letter{website: a, owner: o}
			if taken[l.key()] {
				continue // two logins of one customer, with one address
			}
			taken[l.key()] = true
			var last told
			if i := slices.IndexFunc(r.Told, func(t told) bool { return keyOf(t.Website, t.Address) == l.key() }); i >= 0 {
				last = r.Told[i]
			}
			if quiet(last.At, now, quietFor) {
				continue
			}
			news := false
			for _, f := range failed {
				if !slices.Contains(last.Jobs, f.key) {
					l.jobs = append(l.jobs, f)
					news = news || !slices.Contains(last.Held, f.key)
				}
			}
			if news {
				due = append(due, l)
			}
		}
		for i, e := range r.Sent {
			if e.Website == a.ID {
				r.Sent[i].Again = e.Again && slices.ContainsFunc(due, func(l letter) bool { return l.key() == keyOf(e.Website, e.Address) })
			}
		}
	})
	if err != nil {
		s.Log(logPrefix + err.Error())
		return false
	}
	if !r.Enabled {
		return false
	}
	for _, l := range due {
		if ctx.Err() != nil || *sent >= maxRound {
			return false
		}
		// Who lost the website meanwhile is not written to about it.
		if s.waits(l.key()) || !slices.ContainsFunc(s.Owners(a.ID), func(o operator.WebsiteOwner) bool { return o.Email == l.owner.Email }) {
			continue
		}
		if err := s.keeps(len(l.jobs)); err != nil {
			s.Log(logPrefix + "nothing is sent, because what is sent could not be noted: " + err.Error())
			return false
		}
		*sent++
		result, done := s.send(ctx, l)
		if ctx.Err() != nil && !result.Delivered && result.Kind != outmail.KindUnknown {
			return false // the panel stops; the next start sends it
		}
		key := l.key()
		if result.Account {
			key = ""
		}
		if result.Delivered {
			delete(s.tries, "")
		}
		if done {
			delete(s.tries, key)
		} else {
			tried := s.tries[key].failed + 1
			s.tries[key] = try{tried, s.Now().UTC(), alerts.RetryWait(tried) - time.Minute}
		}
		if !result.Delivered {
			s.Log(logPrefix + result.Reason)
		}
		r, err := s.update(func(r *record) { r.note(l, result, done, account, s.Now().UTC()) })
		if err != nil {
			// Sent but not noted would be sent again next round, and then
			// without end. Hold this one back for a week of this run.
			s.tries[l.key()] = try{1, s.Now().UTC(), 7 * 24 * time.Hour}
			s.Log(logPrefix + "what was sent could not be noted: " + err.Error())
			return false
		}
		// What fails before the address is named fails for everyone.
		if result.Account || !r.Enabled {
			return false
		}
	}
	return true
}

// only is a new slice of the keys that still hold.
func only(keys []string, still map[string]bool) []string {
	var kept []string
	for _, key := range keys {
		if still[key] {
			kept = append(kept, key)
		}
	}
	return kept
}

// note keeps what telling one address came to, through the account as it is
// saved now.
func (r *record) note(l letter, result outmail.Result, done bool, account uint64, now time.Time) {
	e := Sent{At: now, Website: l.website.ID, Domain: l.website.Domain, Address: l.owner.Email, Jobs: len(l.jobs), Delivered: result.Delivered,
		Unknown: result.Kind == outmail.KindUnknown, Again: !done, Reason: result.Reason, Technical: result.Technical}
	all := append([]Sent{e}, slices.DeleteFunc(r.Sent, func(o Sent) bool { return keyOf(o.Website, o.Address) == l.key() })...)
	// What arrived does not push out what did not.
	arrived, failed := 0, 0
	r.Sent = slices.DeleteFunc(all, func(o Sent) bool {
		if o.Delivered {
			arrived++
			return arrived > maxSent
		}
		failed++
		return failed > maxFailed
	})
	if !done {
		return
	}
	i := slices.IndexFunc(r.Told, func(t told) bool { return keyOf(t.Website, t.Address) == l.key() })
	if i < 0 {
		r.Told = append(r.Told, told{Website: l.website.ID, Address: l.owner.Email})
		i = len(r.Told) - 1
	}
	t := r.Told[i]
	keys := make([]string, len(l.jobs))
	for j, f := range l.jobs {
		keys[j] = f.key
	}
	if e.Delivered || e.Unknown {
		t.At, t.Refused, t.Jobs, t.Held = now, 0, slices.Concat(t.Jobs, keys), nil
	} else {
		t.At, t.Refused, t.Held = now, account, keys
	}
	r.Told[i] = t
}

// send sends one letter. done: it is not to be sent again through this
// account, because it was sent, may have been, or never will be taken.
func (s *Sender) send(ctx context.Context, l letter) (outmail.Result, bool) {
	to, err := plainAddress(l.owner.Email)
	if err != nil {
		return outmail.Result{Kind: outmail.KindRecipient, Reason: "Not sent: the customer's email address cannot be used. Change it on the customer's page.", Technical: err.Error()}, true
	}
	result := s.Mailer.Send(ctx, message(l, to, s.Panel(), s.Contact(), s.NoCronPage(l.website.Plan)))
	refused := (result.Kind == outmail.KindRecipient || result.Kind == outmail.KindMessage) && !result.ForNow
	return result, result.Delivered || result.Kind == outmail.KindUnknown || refused
}

// plainAddress is the address as mail servers take it: a domain in letters
// other than a to z has such a form (xn--), what is before the @ has none.
func plainAddress(address string) (string, error) {
	local, domain, _ := strings.Cut(address, "@")
	if strings.ContainsFunc(domain, func(r rune) bool { return r > 0x7e }) {
		plain, err := idna.Lookup.ToASCII(domain)
		if err != nil {
			return "", err
		}
		domain = plain
	}
	out := local + "@" + domain
	if !outmail.ValidAddress(out) {
		return "", errors.New("not an address the panel can send to")
	}
	return out, nil
}

// message is the email, in plain text. It names the website and, for each
// job, its schedule, when it ran and its exit code: never the command or what
// it printed.
func message(l letter, to, panel string, host hostcontact.Contact, noPage bool) outmail.Message {
	domain := l.website.Domain
	greeting := l.owner.Name
	if greeting == "" {
		greeting = l.owner.Username
	}
	subject, first := "A cron job of "+domain+" failed", "A cron job of "+domain+" failed:"
	if n := len(l.jobs); n > 1 {
		subject = fmt.Sprintf("%d cron jobs of %s failed", n, domain)
		first = subject + ":"
	}
	if len(subject) > 200 { // a domain may have 253 letters
		subject = "A cron job of your website failed"
	}
	lines := make([]string, len(l.jobs))
	for i, j := range l.jobs {
		lines[i] = fmt.Sprintf("- Schedule %s: exit code %d", j.schedule, j.code)
		if at, err := time.Parse(time.RFC3339, j.started); err == nil {
			lines[i] += ", in the run that started " + at.Format("2 Jan 2006 at 15:04 (UTC-07:00)")
		}
	}
	who, ways := "whoever hosts the website for you", []string{}
	if host.Name != "" {
		who = host.Name
	}
	for _, way := range []string{host.Email, host.Phone, host.URL} {
		if way != "" {
			ways = append(ways, way)
		}
	}
	var page string
	switch {
	case noPage || !l.owner.SignsIn:
		page = "Your host can tell you which command it was and what it printed."
	case panel != "":
		page = "The website's Cron jobs page shows each command and what it printed: " + panel + "/websites/sites/" + l.website.ID + "/cron"
	default:
		page = "The website's Cron jobs page, in your website panel, shows each command and what it printed."
	}
	help := "For help, ask " + who
	if len(ways) > 0 {
		help += ": " + strings.Join(ways, ", ")
	} else {
		help += "."
	}
	return outmail.Message{To: to, Subject: subject, Text: "Hello " + greeting + ",\n\n" + first + "\n\n" + strings.Join(lines, "\n") + "\n\n" +
		page + "\nThe commands and what they printed are left out of this email, because they can hold passwords.\n\n" + help + "\n\n" +
		"You are told of a failing job once, until it has worked again or was changed, and you get at most one such email a day for a website.\n"}
}
