package customerrequests

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"sifruno/internal/alerts"
	"sifruno/internal/outmail"
)

// Two kinds of email. One tells a customer that its request was answered, when
// the admin who answers wants that (Request.Told): once, to the address on the
// customer's login. It says what was asked for and how it was answered, never
// what anybody wrote: that is in the panel, behind the sign-in.
//
// The other tells the admins about a new request: to the addresses that get
// alerts by email, at most one an hour. It names the customer, the website
// and what is asked for, and never the customer's own words: an email passes
// through other people's servers, and the page has the text.

const (
	mailEvery = time.Hour
	// tickEvery is how often the loop looks for a request whose email had to
	// wait for the hour, or did not go out.
	tickEvery = 5 * time.Minute
	// tellFor is how long an email to a customer is tried again when it did
	// not go out for now.
	tellFor = Day
)

// asksFor is each kind after "asks for".
var asksFor = map[string]string{
	KindDisk:  "more disk space",
	KindEmail: "more mailboxes or mailbox space",
	KindPHP:   "another PHP version",
	KindOther: "something else",
}

// Sender sends through the admin's account (*outmail.Mailer).
type Sender interface {
	Send(ctx context.Context, m outmail.Message) outmail.Result
}

// Reader is the customer an answer is emailed to.
type Reader struct {
	Name, Address string
	// SignsIn: setup is done, so the panel's address is of use to it.
	SignsIn bool
}

// Notifier writes to the admins about new requests, and to customers about
// answers.
type Notifier struct {
	Store  *Store
	Mailer Sender
	// Admins answers the addresses that get alerts by email now, none while
	// those are off; Name a customer's name, empty for none; Panel the
	// panel's own address, empty for none.
	Admins func() []string
	Name   func(username string) string
	Panel  func() string
	// Reader answers where an email to the customer about the website goes;
	// none when it has no address, or can no longer read the answer.
	Reader func(website string, who Customer) (Reader, bool)
	Log    func(string)
	// Now is for tests.
	Now func() time.Time
	// tries is when each answer whose email did not go out is tried next, and
	// how often it was. A restart tries at once.
	tries map[string]try
	// settled: what was on its way when the panel last stopped is noted.
	settled bool
	// unsaved is how emails went whose outcome could not be written, such as
	// on a full disk.
	unsaved map[string]outcome
}

type outcome struct{ told, why string }

type try struct {
	failed int
	next   time.Time
}

// Run sends until ctx ends: about an answer at once, and about a new request
// at once when the hour allows, else when it is over.
func (n *Notifier) Run(ctx context.Context) {
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
		n.tellCustomers(ctx)
		n.tell(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-n.Store.wake:
		}
	}
}

// tell sends one email when a request waits that no email counted yet and the
// last one is an hour old. The time is written down before the email goes, so
// neither a restart nor a mail server that refuses makes a second one.
func (n *Notifier) tell(ctx context.Context) {
	now := n.now()
	to := n.Admins()
	if len(to) == 0 || ctx.Err() != nil {
		return
	}
	newest, open, err := n.Store.claimMail(now)
	if err != nil {
		n.Log("customer requests: no email was sent: " + err.Error())
		return
	}
	if len(open) == 0 {
		return
	}
	sent := false
	for _, address := range to {
		result := n.Mailer.Send(ctx, n.message(newest, len(open), address))
		if result.Delivered || result.Kind == outmail.KindUnknown {
			sent = true
			continue
		}
		n.Log("customer requests: an email to an admin did not go out: " + result.Reason)
		if result.Account {
			// The account or the server is at fault: it is not tried once for
			// each address.
			break
		}
	}
	// When nobody got one, the next hour tries again. One address that refused
	// while another took it waits for the next new request.
	if !sent {
		return
	}
	if err := n.Store.mailed(open); err != nil {
		n.Log("customer requests: " + err.Error())
	}
}

func (n *Notifier) now() time.Time {
	if n.Now != nil {
		return n.Now()
	}
	return time.Now()
}

const (
	whyNoReader = "The customer has no email address on its login, its sign-in is off, or it can no longer open this website."
	whyAddress  = "The email address on the customer's login cannot be used. Change it on the customer's page."
	whyStopped  = "The panel stopped while the email was being sent."
	whyTooLong  = "The panel tried for a day."
	whyOld      = "More than a day had passed since the answer before the panel could send it."
)

// tellCustomers emails the customers whose request was answered and who are to
// be told. An email that did not go out for now is tried again later, for a
// day after the answer.
func (n *Notifier) tellCustomers(ctx context.Context) {
	now := n.now()
	if !n.settled {
		if err := n.Store.settleTold(); err != nil {
			n.Log("customer requests: no answer was emailed: " + err.Error())
			return
		}
		n.settled = true
	}
	for id, o := range n.unsaved {
		if err := n.Store.told(id, o.told, o.why); err != nil {
			n.Log("customer requests: no answer was emailed: " + err.Error())
			return
		}
		delete(n.unsaved, id)
	}
	waiting, err := n.Store.toTell()
	if err != nil {
		n.Log("customer requests: no answer was emailed: " + err.Error())
		return
	}
	if n.tries == nil {
		n.tries, n.unsaved = map[string]try{}, map[string]outcome{}
	}
	for id := range n.tries {
		if !slices.ContainsFunc(waiting, func(r Request) bool { return r.ID == id }) {
			delete(n.tries, id)
		}
	}
	for _, r := range waiting {
		if ctx.Err() != nil {
			return
		}
		last := n.tries[r.ID]
		if now.Before(last.next) {
			continue
		}
		var told, why string
		var account bool
		switch age := now.Sub(r.ClosedAt); {
		case age >= tellFor+alerts.RetryWait(100):
			// The panel was off for long, or its files are an old copy.
			told, why = ToldFailed, whyOld
		default:
			told, why, account = n.tellCustomer(ctx, r)
			if told == ToldWaiting && age >= tellFor {
				told, why = ToldFailed, whyTooLong+" "+why
			}
		}
		if told == ToldWaiting {
			last.failed++
			last.next = now.Add(alerts.RetryWait(last.failed))
			n.tries[r.ID] = last
		}
		if told != ToldSent {
			n.Log("customer requests: an email to a customer about an answer: " + told + ": " + why)
		}
		if err := n.Store.told(r.ID, told, why); err != nil {
			n.unsaved[r.ID] = outcome{told, why}
			n.Log("customer requests: " + err.Error())
			return
		}
		if account {
			// The account or the server is at fault: the others would fail
			// the same.
			return
		}
	}
}

// tellCustomer sends one email. It is noted as on its way before it goes, so
// that a panel that stops meanwhile sends no second one (settleTold).
func (n *Notifier) tellCustomer(ctx context.Context, r Request) (told, why string, account bool) {
	to, found := n.Reader(r.Website, r.Customer)
	if !found {
		return ToldFailed, whyNoReader, false
	}
	address, err := outmail.PlainAddress(to.Address)
	if err != nil {
		return ToldFailed, whyAddress, false
	}
	if err := n.Store.told(r.ID, toldSending, r.ToldWhy); err != nil {
		return ToldWaiting, err.Error(), true
	}
	to.Address = address
	result := n.Mailer.Send(ctx, n.answerMessage(r, to))
	switch {
	case result.Delivered:
		return ToldSent, "", false
	case result.Kind == outmail.KindUnknown:
		return ToldUnknown, result.Reason, result.Account
	case (result.Kind == outmail.KindRecipient || result.Kind == outmail.KindMessage) && !result.ForNow:
		return ToldFailed, result.Reason, false
	}
	return ToldWaiting, result.Reason, result.Account
}

// toTell answers the requests whose customer is still to be told, the ones
// answered first on top.
func (s *Store) toTell() ([]Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return nil, err
	}
	waiting := slices.DeleteFunc(v.Requests, func(r Request) bool { return r.Told != ToldWaiting })
	slices.SortStableFunc(waiting, func(a, b Request) int { return a.ClosedAt.Compare(b.ClosedAt) })
	return waiting, nil
}

// settleTold notes, when the loop starts, that nobody knows of the emails that
// were on their way when the panel stopped.
func (s *Store) settleTold() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return err
	}
	changed := false
	for i := range v.Requests {
		if r := &v.Requests[i]; r.Told == toldSending {
			r.Told, r.ToldWhy, changed = ToldUnknown, whyStopped, true
		}
	}
	if !changed {
		return nil
	}
	return s.write(v)
}

// told notes how the email went. A request that is gone meanwhile, with its
// website, needs no note. The revision stays: the answer is the same.
func (s *Store) told(id, told, why string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(v.Requests, func(r Request) bool { return r.ID == id })
	if i < 0 || v.Requests[i].Told == told && v.Requests[i].ToldWhy == why {
		return nil
	}
	v.Requests[i].Told, v.Requests[i].ToldWhy = told, why
	return s.write(v)
}

// answerMessage is the email to the customer, in plain text.
func (n *Notifier) answerMessage(r Request, to Reader) outmail.Message {
	name := strings.TrimSpace(to.Name)
	if name == "" {
		name = r.Customer.Username
	}
	subject := "Your host answered your request: " + r.Domain
	if len(subject) > 200 { // a domain may have 253 letters
		subject = "Your host answered your request"
	}
	asked := "your request"
	if r.Kind != KindOther {
		asked += " for " + asksFor[r.Kind]
	}
	answer := "It is done."
	if r.State == StateDeclined {
		answer = "It was declined."
	}
	if r.Note != "" {
		answer += " There is a note for you with the answer."
	}
	where := "You find the answer on the website's Overview in your website panel."
	if p := strings.TrimRight(n.Panel(), "/"); p != "" && to.SignsIn {
		where = "Read the answer on the website's Overview in your website panel: " + p + "/websites/sites/" + r.Website
	}
	text := "Hello " + name + ",\n\nYour host answered " + asked + " about the website " + r.Domain + ". " + answer + "\n\n" + where + "\n\n" +
		"You get this email because you asked your host for something from the panel.\n"
	return outmail.Message{To: to.Address, Subject: subject, Text: text}
}

// claimMail answers the newest request no email counted yet and the ids of
// all open ones, and writes down that an email goes out now. No ids: nothing
// is to be sent now.
func (s *Store) claimMail(now time.Time) (Request, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return Request{}, nil, err
	}
	// A time ahead of now is a clock that was put back.
	if since := now.Sub(v.LastMail); since >= 0 && since < mailEvery {
		return Request{}, nil, nil
	}
	var newest Request
	var open []string
	for _, r := range v.Requests {
		if r.State != StateOpen {
			continue
		}
		open = append(open, r.ID)
		if !r.Mailed {
			newest = r
		}
	}
	if newest.ID == "" {
		return Request{}, nil, nil
	}
	v.LastMail = now.UTC().Truncate(time.Second)
	return newest, open, s.write(v)
}

// mailed marks the requests an email counted.
func (s *Store) mailed(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return err
	}
	counted := map[string]bool{}
	for _, id := range ids {
		counted[id] = true
	}
	for i := range v.Requests {
		v.Requests[i].Mailed = v.Requests[i].Mailed || counted[v.Requests[i].ID]
	}
	return s.write(v)
}

// message is the email, in plain text.
func (n *Notifier) message(r Request, waiting int, to string) outmail.Message {
	who := r.Customer.Username
	if name := n.Name(r.Customer.Username); name != "" && name != who {
		who = name + " (" + who + ")"
	}
	subject := "A customer asks for " + asksFor[r.Kind] + ": " + r.Domain
	if len(subject) > 200 {
		subject = "A customer asks for " + asksFor[r.Kind]
	}
	wait := "It is the only request that waits for an answer."
	if waiting > 1 {
		wait = fmt.Sprintf("%d requests wait for an answer.", waiting)
	}
	where := "Open Requests in the panel to read and answer it."
	if p := strings.TrimRight(n.Panel(), "/"); p != "" {
		where = "Read and answer it on the page Requests in the panel: " + p + "/requests"
	}
	text := "Hello,\n\n" + who + " asks for " + asksFor[r.Kind] + " for the website " + r.Domain + ". " + wait + "\n\n" + where + "\n\n" +
		"You get this email because alerts by email are on. At most one an hour is sent about requests.\n"
	return outmail.Message{To: to, Subject: subject, Text: text}
}
