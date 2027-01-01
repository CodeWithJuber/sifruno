package spacemail

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/idna"
	"sifruno/internal/alerts"
	"sifruno/internal/hostcontact"
	"sifruno/internal/operator"
	"sifruno/internal/outmail"
	"sifruno/internal/securestate"
)

// A website that goes back and forth over a point does not bring its
// customer an email each time: after one, the next about the same point
// comes only once the website was below it, and no sooner than this.
const (
	nearQuiet = 7 * 24 * time.Hour
	fullQuiet = 24 * time.Hour
)

// maxRound is the most emails one round sends; the rest follow in the next,
// 5 minutes later. Mail services limit how many come at once.
const maxRound = 50

// Mailer sends through the admin's account (*outmail.Mailer).
type Mailer interface {
	Account() (revision uint64, set bool, err error)
	Send(ctx context.Context, m outmail.Message) outmail.Result
}

// Config is what the sender needs. Owners answers who has a website, Panel
// the panel's own address (empty for none), Contact the host's support
// contact.
type Config struct {
	Dir     string
	Mailer  Mailer
	Owners  func(accountID string) []operator.WebsiteOwner
	Panel   func() string
	Contact func() hostcontact.Contact
	Log     func(string)
	// Now is for tests.
	Now func() time.Time
}

// Sender keeps the setting and who was told what, and sends. Use Open.
type Sender struct {
	Config
	dir  string
	wake chan struct{}

	// mu orders reads and saves of the file, and guards seen and known.
	mu    sync.Mutex
	seen  []alerts.WebsiteSpace
	known bool

	// Only the round uses these: the tries in a row that failed, for the
	// account (key "") and for one website and address, and when the next one
	// is due. They hold for one account; a saved one starts them over.
	tries   map[string]try
	account uint64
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
	return &Sender{Config: c, dir: dir, wake: make(chan struct{}, 1), tries: map[string]try{}}, nil
}

// Path is the file that keeps the setting, for an admin's Technical details.
func (s *Sender) Path() string { return s.path() }

// See takes the websites whose disk use was read now, and has Run send what
// is due. It does not wait for that.
func (s *Sender) See(read []alerts.WebsiteSpace) {
	s.mu.Lock()
	s.seen, s.known = slices.Clone(read), true
	s.mu.Unlock()
	s.start()
}

func (s *Sender) start() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run sends what is due each time See or Save says so, until ctx ends.
func (s *Sender) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
			s.round(ctx)
		}
	}
}

// Status is the setting, and what it means now.
type Status struct {
	Enabled  bool
	Revision uint64
	// Known is false until the first check after the panel started. Near is
	// how many websites are near or full, and Reachable how many of them
	// have a customer with an address to write to.
	Known           bool
	Near, Reachable int
	Sent            []Sent
}

func (s *Sender) Status() (Status, error) {
	s.mu.Lock()
	r, err := s.read()
	seen, known := s.seen, s.known
	s.mu.Unlock()
	if err != nil {
		return Status{}, err
	}
	out := Status{Enabled: r.Enabled, Revision: r.Revision, Known: known, Sent: r.Sent}
	for _, w := range seen {
		if !w.Near {
			continue
		}
		out.Near++
		if len(s.Owners(w.ID)) > 0 {
			out.Reachable++
		}
	}
	return out, nil
}

// Save turns the emails on or off when expected is the saved revision. What
// is due is sent at once.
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
	r.Enabled, r.Revision = enabled, r.Revision+1
	for i := range r.Sent {
		r.Sent[i].Again = r.Sent[i].Again && enabled
	}
	if err := s.write(r); err != nil {
		return err
	}
	if s.known {
		s.start()
	}
	return nil
}

// letter is one email that is due.
type letter struct {
	space alerts.WebsiteSpace
	owner operator.WebsiteOwner
}

func keyOf(website, address string) string { return website + " " + strings.ToLower(address) }

func (l letter) key() string { return keyOf(l.space.ID, l.owner.Email) }

// quiet reports whether the last email, at last, is less than d ago. One that
// is ahead of the clock (the clock was set back since) says nothing.
func quiet(last, now time.Time, d time.Duration) bool {
	since := now.Sub(last)
	return since >= 0 && since < d
}

// due reports whether the address is to be told that the website is near, or
// full, through the account as it is saved now.
func (t told) due(full bool, account uint64, now time.Time) bool {
	if t.Refused != 0 && account != 0 && t.Refused != account {
		return true
	}
	if full {
		return t.Full.IsZero() || t.FullOver && !quiet(t.Full, now, fullQuiet)
	}
	return t.Near.IsZero() || t.NearOver && !quiet(t.Near, now, nearQuiet)
}

// sort brings the record up to what was read now, and answers what is due
// through the account as it is saved now (0: none).
func (r *record) sort(read []alerts.WebsiteSpace, owners func(string) []operator.WebsiteOwner, account uint64, now time.Time) []letter {
	space := make(map[string]alerts.WebsiteSpace, len(read))
	for _, w := range read {
		space[w.ID] = w
	}
	of := map[string][]operator.WebsiteOwner{}
	has := func(website, address string) bool {
		if _, ok := of[website]; !ok {
			of[website] = owners(website)
		}
		return slices.ContainsFunc(of[website], func(o operator.WebsiteOwner) bool { return strings.EqualFold(o.Email, address) })
	}
	known := map[string]told{}
	var kept []told
	for _, t := range r.Told {
		// A website that was not read (suspended, or the account service did
		// not report it) is not below anything.
		if w, ok := space[t.Website]; ok {
			t.NearOver = t.NearOver || !w.Near
			t.FullOver = t.FullOver || !w.Full
		}
		// What is remembered of an address that no longer has the website
		// holds for as long as it would keep an email back: a login turned
		// off and on again is not told anew.
		recent := quiet(t.Near, now, nearQuiet) || quiet(t.Full, now, fullQuiet)
		if !recent && (t.NearOver && t.FullOver || !has(t.Website, t.Address)) {
			continue
		}
		kept = append(kept, t)
		known[keyOf(t.Website, t.Address)] = t
	}
	r.Told = kept
	var due []letter
	taken := map[string]bool{}
	for _, w := range read {
		if !w.Near {
			continue
		}
		for _, o := range owners(w.ID) {
			l := letter{w, o}
			if taken[l.key()] {
				continue // two logins of one customer, with one address
			}
			taken[l.key()] = true
			if t, ok := known[l.key()]; !ok || t.due(w.Full, account, now) {
				due = append(due, l)
			}
		}
	}
	// What did not arrive at an address that no longer has the website, such
	// as one that was corrected, needs nobody's look any more.
	r.Sent = slices.DeleteFunc(slices.Clone(r.Sent), func(e Sent) bool {
		return now.Sub(e.At) > keepSent || !e.Delivered && !has(e.Website, e.Address)
	})
	for i, e := range r.Sent {
		r.Sent[i].Again = e.Again && r.Enabled && slices.ContainsFunc(due, func(l letter) bool {
			return l.key() == keyOf(e.Website, e.Address) && l.space.Full == e.Full
		})
	}
	return due
}

// note keeps what telling one address came to, through the account as it is
// saved now.
func (r *record) note(l letter, result outmail.Result, done bool, account uint64, now time.Time) {
	e := Sent{At: now, Website: l.space.ID, Domain: l.space.Domain, Address: l.owner.Email, Full: l.space.Full, Delivered: result.Delivered,
		Unknown: result.Kind == outmail.KindUnknown, Again: !done, Reason: result.Reason, Technical: result.Technical}
	all := append([]Sent{e}, slices.DeleteFunc(r.Sent, func(o Sent) bool {
		return keyOf(o.Website, o.Address) == l.key() && o.Full == e.Full
	})...)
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
		r.Told = append(r.Told, told{Website: l.space.ID, Address: l.owner.Email})
		i = len(r.Told) - 1
	}
	t := &r.Told[i]
	t.Near, t.NearOver, t.Refused = now, false, 0
	if l.space.Full {
		t.Full, t.FullOver = now, false
	}
	if !e.Delivered && !e.Unknown {
		t.Refused = account
	}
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

// keeps reports whether the record can be written. What is sent and not noted
// would be sent again after the next start.
func (s *Sender) keeps() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.read()
	if err != nil {
		return err
	}
	return s.write(r)
}

// round sends what is due now.
func (s *Sender) round(ctx context.Context) {
	s.mu.Lock()
	seen, known := s.seen, s.known
	s.mu.Unlock()
	if !known {
		return
	}
	now := s.Now().UTC()
	account, set, accountErr := s.Mailer.Account()
	if accountErr != nil || !set {
		account, set = 0, false
	}
	var due []letter
	r, err := s.update(func(r *record) { due = r.sort(seen, s.Owners, account, now) })
	if err != nil {
		s.Log("email to customers about disk space: " + err.Error())
		return
	}
	if !r.Enabled || len(due) == 0 {
		return
	}
	if !set {
		return // Settings says so
	}
	if account != s.account {
		s.account, s.tries = account, map[string]try{}
	}
	if s.waits("", now) {
		return
	}
	due = slices.DeleteFunc(due, func(l letter) bool { return s.waits(l.key(), now) })
	if len(due) == 0 {
		return
	}
	if err := s.keeps(); err != nil {
		s.Log("email to customers about disk space: nothing is sent, because what is sent could not be noted: " + err.Error())
		return
	}
	for _, l := range due[:min(len(due), maxRound)] {
		if ctx.Err() != nil {
			return
		}
		// A round of many takes a while: who lost the website meanwhile is
		// not written to about it.
		if !slices.ContainsFunc(s.Owners(l.space.ID), func(o operator.WebsiteOwner) bool { return o.Email == l.owner.Email }) {
			continue
		}
		result, done := s.send(ctx, l)
		if ctx.Err() != nil && !result.Delivered && result.Kind != outmail.KindUnknown {
			return // the panel stops; the next start sends it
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
			failed := s.tries[key].failed + 1
			s.tries[key] = try{failed, s.Now().UTC(), alerts.RetryWait(failed) - time.Minute}
		}
		if !result.Delivered {
			s.Log("email to a customer about disk space: " + result.Reason)
		}
		r, err := s.update(func(r *record) { r.note(l, result, done, account, s.Now().UTC()) })
		if err != nil {
			// Sent but not noted would be sent again in 5 minutes, and then
			// without end. Hold this one back for as long as the panel runs.
			s.tries[l.key()] = try{1, s.Now().UTC(), nearQuiet}
			s.Log("email to customers about disk space: what was sent could not be noted: " + err.Error())
			return
		}
		// What fails before the address is named fails for everyone; and an
		// admin may have turned the emails off meanwhile.
		if result.Account || !r.Enabled {
			return
		}
	}
}

func (s *Sender) waits(key string, now time.Time) bool {
	t, ok := s.tries[key]
	return ok && quiet(t.at, now, t.wait)
}

// send sends one letter. done: it is not to be sent again through this
// account, because it was sent, may have been, or never will be taken.
func (s *Sender) send(ctx context.Context, l letter) (outmail.Result, bool) {
	to, err := plainAddress(l.owner.Email)
	if err != nil {
		return outmail.Result{Kind: outmail.KindRecipient, Reason: "Not sent: the customer's email address cannot be used. Change it on the customer's page.", Technical: err.Error()}, true
	}
	result := s.Mailer.Send(ctx, message(l, to, s.Panel(), s.Contact()))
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

// message is the email, in plain text. It names the website and its disk
// use, and nothing else of the server.
func message(l letter, to, panel string, host hostcontact.Contact) outmail.Message {
	w := l.space
	greeting := l.owner.Name
	if greeting == "" {
		greeting = l.owner.Username
	}
	subject := fmt.Sprintf("%s has used %d%% of its disk space", w.Domain, w.Percent)
	state := fmt.Sprintf("%s uses %s of its %s of disk space (%d%%). When it is full, it cannot take uploads, and new files fail to save.", w.Domain, w.Used, w.Limit, w.Percent)
	if w.Full {
		subject = w.Domain + " has used all of its disk space"
		state = fmt.Sprintf("%s has used all of its disk space: %s of %s. It cannot take uploads, and new files fail to save.", w.Domain, w.Used, w.Limit)
	}
	if len(subject) > 200 { // a domain may have 253 letters
		subject = "Your website's disk space"
	}
	room := "To make room, delete files the website no longer needs."
	if panel != "" && l.owner.SignsIn {
		room += " Your website panel shows how much it uses: " + panel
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
	more := "If it needs more space, ask " + who
	if len(ways) > 0 {
		more += ": " + strings.Join(ways, ", ")
	} else {
		more += "."
	}
	return outmail.Message{To: to, Subject: subject, Text: "Hello " + greeting + ",\n\n" + state + "\n\n" + room + "\n\n" + more + "\n\n" +
		fmt.Sprintf("You get one email when a website has used %d%% of its disk space, and one when it is full.\n", alerts.WebsiteDiskNearPercent)}
}
