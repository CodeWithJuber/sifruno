package customerrequests

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"sifruno/internal/outmail"
)

// Resellers writes to a reseller that a customer of its own asks for
// something: one email an hour at most, with how many wait and never the
// customer's words, as Notifier does for the admins. The customer itself gets
// no email about the answer: this server does not write to a reseller's
// customers.
type Resellers struct {
	Store  *Store
	Mailer Sender
	// Reseller answers where an email to this reseller goes, with no address
	// when it has none or its sign-in is off; not found when it is no
	// reseller's login any more, so its requests go.
	Reseller func(host Customer) (Reader, bool)
	// Name answers a customer's name, empty for none; Panel the panel's own
	// address, empty for none.
	Name  func(username string) string
	Panel func() string
	// On says whether an account for outgoing email is saved.
	On  func() bool
	Log func(string)
	// Now is for tests.
	Now func() time.Time
	// last is when each reseller's last email was tried. The requests keep it
	// too, for after a restart, but one that is withdrawn or whose website is
	// deleted takes it along.
	last map[Customer]time.Time
}

// Run looks at once, on each new request, and every few minutes for one whose
// email had to wait for the hour. It returns when ctx ends.
func (n *Resellers) Run(ctx context.Context) {
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
		n.round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-n.Store.wake:
		}
	}
}

func (n *Resellers) round(ctx context.Context) {
	if err := n.Store.Keep(func(host Customer) bool { _, found := n.Reseller(host); return found }); err != nil {
		n.Log("requests to resellers: no email was sent: " + err.Error())
		return
	}
	if !n.On() {
		return
	}
	now := time.Now()
	if n.Now != nil {
		now = n.Now()
	}
	due, err := n.Store.claimResellers(now, func(host Customer) bool {
		to, found := n.Reseller(host)
		return found && to.Address != "" && !withinHour(n.last[key(host)], now)
	})
	if err != nil {
		n.Log("requests to resellers: no email was sent: " + err.Error())
		return
	}
	if n.last == nil {
		n.last = map[Customer]time.Time{}
	}
	maps.DeleteFunc(n.last, func(_ Customer, at time.Time) bool { return !withinHour(at, now) })
	for _, d := range due {
		n.last[key(d.newest.Host)] = now
	}
	for _, d := range due {
		if ctx.Err() != nil {
			return
		}
		to, found := n.Reseller(d.newest.Host)
		address, err := outmail.PlainAddress(to.Address)
		if !found || err != nil {
			n.Log("requests to resellers: an email to a reseller did not go out: the address on its login cannot be used")
			continue
		}
		to.Address = address
		result := n.Mailer.Send(ctx, n.message(d.newest, len(d.open), to))
		if !result.Delivered && result.Kind != outmail.KindUnknown {
			// The next hour tries again.
			n.Log("requests to resellers: an email to a reseller did not go out: " + result.Reason)
			if result.Account {
				return
			}
			continue
		}
		if err := n.Store.mailed(d.open); err != nil {
			n.Log("requests to resellers: " + err.Error())
			return
		}
	}
}

// key is the login as a map's key: two times are equal there only in one zone
// and without a monotonic reading.
func key(c Customer) Customer {
	return Customer{Username: c.Username, Since: c.Since.Round(0).UTC()}
}

// withinHour says whether an email tried at at keeps the next one waiting. A
// time ahead of now is a clock that was put back.
func withinHour(at, now time.Time) bool {
	since := now.Sub(at)
	return !at.IsZero() && since >= 0 && since < mailEvery
}

// resellerDue is one reseller's email: its newest request that no email
// counted, and every open one.
type resellerDue struct {
	newest Request
	open   []string
}

// claimResellers answers the resellers an email is due to now, and notes the
// try, so that a failure or a restart sends no second one within the hour.
func (s *Store) claimResellers(now time.Time, reads func(host Customer) bool) ([]resellerDue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return nil, err
	}
	var due []resellerDue
	var hosts []Customer
	for _, r := range v.Requests {
		if slices.ContainsFunc(hosts, r.Host.same) {
			continue
		}
		hosts = append(hosts, r.Host)
		var d resellerDue
		wait := false
		for _, r := range v.Requests {
			if !r.Host.same(hosts[len(hosts)-1]) {
				continue
			}
			if withinHour(r.MailedAt, now) {
				wait = true
			}
			if r.State != StateOpen {
				continue
			}
			d.open = append(d.open, r.ID)
			if !r.Mailed {
				d.newest = r
			}
		}
		if !wait && d.newest.ID != "" && reads(r.Host) {
			due = append(due, d)
		}
	}
	if len(due) == 0 {
		return nil, nil
	}
	for i := range v.Requests {
		if slices.ContainsFunc(due, func(d resellerDue) bool { return slices.Contains(d.open, v.Requests[i].ID) }) {
			v.Requests[i].MailedAt = now.UTC().Truncate(time.Second)
		}
	}
	return due, s.write(v)
}

func (n *Resellers) message(r Request, waiting int, to Reader) outmail.Message {
	who := r.Customer.Username
	if name := n.Name(r.Customer.Username); name != "" && name != who {
		who = name + " (" + who + ")"
	}
	hello := strings.TrimSpace(to.Name)
	if hello == "" {
		hello = r.Host.Username
	}
	subject := "Your customer asks for " + asksFor[r.Kind] + ": " + r.Domain
	if len(subject) > 200 { // a domain may have 253 letters
		subject = "Your customer asks for " + asksFor[r.Kind]
	}
	wait := "It is the only request that waits for your answer."
	if waiting > 1 {
		wait = fmt.Sprintf("%d requests wait for your answer.", waiting)
	}
	where := "Open Requests in the panel to read and answer it."
	if p := strings.TrimRight(n.Panel(), "/"); p != "" && to.SignsIn {
		where = "Read and answer it on the page Requests in the panel: " + p + "/requests"
	}
	text := "Hello " + hello + ",\n\n" + who + " asks for " + asksFor[r.Kind] + " for the website " + r.Domain + ". " + wait + "\n\n" + where + "\n\n" +
		"You get this email because you have customers of your own in the panel. At most one an hour is sent about their requests.\n"
	return outmail.Message{To: to.Address, Subject: subject, Text: text}
}
