package customerrequests

import (
	"context"
	"fmt"
	"strings"
	"time"

	"sifruno/internal/outmail"
)

// The email to the admins about a new request: to the addresses that get
// alerts by email, at most one an hour. It names the customer, the website
// and what is asked for, and never the customer's own words: an email passes
// through other people's servers, and the page has the text.

const (
	mailEvery = time.Hour
	// tickEvery is how often the loop looks for a request whose email had to
	// wait for the hour, or did not go out.
	tickEvery = 5 * time.Minute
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

// Notifier writes to the admins about new requests.
type Notifier struct {
	Store  *Store
	Mailer Sender
	// Admins answers the addresses that get alerts by email now, none while
	// those are off; Name a customer's name, empty for none; Panel the
	// panel's own address, empty for none.
	Admins func() []string
	Name   func(username string) string
	Panel  func() string
	Log    func(string)
	// Now is for tests.
	Now func() time.Time
}

// Run sends until ctx ends: at once for a new request when the hour allows,
// else when it is over.
func (n *Notifier) Run(ctx context.Context) {
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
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
	now := time.Now()
	if n.Now != nil {
		now = n.Now()
	}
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
