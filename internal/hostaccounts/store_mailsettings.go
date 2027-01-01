package hostaccounts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

// The broker's side of a mailbox's automatic reply and spam handling
// (mailsettings.go): reading them, and the two changes, which run as the
// other email changes do, one at a time (emailMu), for a mailbox that
// Stalwart says is the account's own domain's.

// stalwartReply is an automatic reply as Stalwart has it; From and To are
// zero for none.
type stalwartReply struct {
	On            bool
	From, To      time.Time
	Subject, Text string
}

// stalwartSettings is what a mailbox does by itself as Stalwart has it.
// Inbox says that a rule of this panel's puts spam in the inbox, and
// InboxRules are the ids of all with that rule's name; OtherRules counts
// the rest. Never and Always are each sender's id.
type stalwartSettings struct {
	Reply         stalwartReply
	Inbox         bool
	InboxRules    []string
	OtherRules    int
	Never, Always map[string]string
}

// spamChange is what one change of the spam handling removes, by id, and
// adds.
type spamChange struct {
	RemoveNever, AddNever, RemoveAlways, AddAlways, RemoveRules []string
	Inbox                                                       bool
}

// panelSenders are the senders of a list that this panel can show and set,
// sorted, and how many others there are: written in another form, or past
// maxSenders. The others stay whatever is changed here.
func panelSenders(list map[string]string) ([]string, int) {
	out := []string{}
	for sender := range list {
		if validSender(sender) {
			out = append(out, sender)
		}
	}
	slices.Sort(out)
	out = out[:min(len(out), maxSenders)]
	return out, len(list) - len(out)
}

// handling is the spam handling as a page shows it, and how much there is
// that it does not show.
func (m stalwartSettings) handling() (SpamHandling, int) {
	never, others := panelSenders(m.Never)
	always, more := panelSenders(m.Always)
	h := SpamHandling{SpamToJunk, never, always}
	if m.Inbox {
		h.Folder = SpamToInbox
	}
	return h, others + more + m.OtherRules
}

// change is what makes the spam handling h, and whether that is anything.
func (m stalwartSettings) change(h SpamHandling) (spamChange, bool) {
	now, _ := m.handling()
	var c spamChange
	diff := func(ids map[string]string, have, want []string) (remove, add []string) {
		for _, sender := range have {
			if !slices.Contains(want, sender) {
				remove = append(remove, ids[sender])
			}
		}
		for _, sender := range want {
			if !slices.Contains(have, sender) {
				add = append(add, sender)
			}
		}
		return remove, add
	}
	c.RemoveNever, c.AddNever = diff(m.Never, now.Never, h.Never)
	c.RemoveAlways, c.AddAlways = diff(m.Always, now.Always, h.Always)
	if h.Folder != now.Folder {
		c.RemoveRules, c.Inbox = m.InboxRules, h.Folder == SpamToInbox
	}
	return c, c.Inbox || len(c.RemoveNever)+len(c.AddNever)+len(c.RemoveAlways)+len(c.AddAlways)+len(c.RemoveRules) > 0
}

// replyShown is a reply as a page shows it.
func replyShown(r stalwartReply, loc *time.Location) AutomaticReply {
	return AutomaticReply{On: r.On, Subject: r.Subject, Text: strings.ReplaceAll(r.Text, "\r\n", "\n"), FirstDay: dayOf(r.From, loc), LastDay: dayOf(r.To, loc)}
}

// replyListed is what the list of mailboxes says of a reply: nil when it is
// off or over.
func replyListed(r stalwartReply, now time.Time, loc *time.Location) *MailboxReply {
	if !r.On || !r.To.IsZero() && r.To.Before(now) {
		return nil
	}
	out := MailboxReply{Until: dayOf(r.To, loc)}
	if r.From.After(now) {
		out.From = dayOf(r.From, loc)
	}
	return &out
}

// mailReplies adds to the mailboxes which of them answer by themselves.
// That it could not be read never fails the page: off says that the server
// has no key for it yet, unread that Stalwart did not answer now.
func (s *store) mailReplies(ctx context.Context, boxes []stalwartAccount, shown []Mailbox) (off, unread bool) {
	ids := make([]string, len(shown))
	for i := range shown {
		ids[i] = boxes[i].ID
	}
	replies, err := s.mail.Replies(ctx, ids)
	if errors.Is(err, ErrMailSettingsOff) {
		return true, false
	}
	if err != nil {
		return false, true
	}
	now := time.Now()
	for i := range shown {
		shown[i].Reply = replyListed(replies[ids[i]], now, time.Local)
	}
	return false, false
}

// mailSettings reads one mailbox's settings. It waits for its turn as every
// read of Stalwart does (store.email).
func (s *store) mailSettings(ctx context.Context, id, name string) (MailboxSettings, error) {
	if ctx == nil || !validMailboxName(name) {
		return MailboxSettings{}, ErrInvalid
	}
	if s.mail == nil {
		return MailboxSettings{}, ErrUnavailable
	}
	select {
	case s.emailReads <- struct{}{}:
		defer func() { <-s.emailReads }()
	case <-ctx.Done():
		return MailboxSettings{}, ErrUnavailable
	}
	r, _, err := s.dnsAccount(ctx, id, 0, false, false)
	if err != nil {
		return MailboxSettings{}, err
	}
	box, _, err := s.hostedMailbox(ctx, r.Account.Domain, name)
	if err != nil {
		return MailboxSettings{}, err
	}
	out, _, err := s.readMailSettings(ctx, r.Account.Domain, box)
	return out, err
}

func (s *store) readMailSettings(ctx context.Context, domain string, box stalwartAccount) (MailboxSettings, stalwartSettings, error) {
	m, err := s.mail.MailSettings(ctx, box.ID)
	if err != nil {
		return MailboxSettings{}, stalwartSettings{}, emailError(err)
	}
	now := time.Now()
	out := MailboxSettings{Domain: domain, Name: box.Name, Reply: replyShown(m.Reply, time.Local), Today: dayOf(now, time.Local), Timezone: ZoneName(time.Local, now)}
	out.Spam, out.Others = m.handling()
	out.Version = mailSettingsVersion(out.Reply, out.Spam)
	return out, m, nil
}

// mailSettingsChange runs one change of a mailbox's settings: the mailbox
// found in the account's own domain, and its settings still those that the
// page showed (ErrEmailStale). change gives the journal's word for what it
// is about to do and how; a nil one has nothing to do. The answer is read
// from Stalwart after it, and one that does not show what was asked, by
// shows, is ErrUnavailable.
func (s *store) mailSettingsChange(ctx context.Context, id string, revision uint64, version, name, actor string,
	change func(ctx context.Context, accountID string, now MailboxSettings, has stalwartSettings) (action string, do func() error, err error), shows func(MailboxSettings) bool) (MailboxSettings, error) {
	r, _, work, done, err := s.emailChange(ctx, id, revision, true, actor)
	if err != nil {
		return MailboxSettings{}, err
	}
	defer done()
	domain := r.Account.Domain
	box, _, err := s.hostedMailbox(work, domain, name)
	if err != nil {
		return MailboxSettings{}, err
	}
	now, has, err := s.readMailSettings(work, domain, box)
	if err != nil {
		return MailboxSettings{}, err
	}
	if version != now.Version {
		return MailboxSettings{}, ErrEmailStale
	}
	action, do, err := change(work, box.ID, now, has)
	if err != nil || do == nil {
		return now, err
	}
	if err = s.emailJournaled(EmailEvent{AccountID: id, Domain: domain, Action: action, Mailbox: name, Actor: actor}, do); err != nil {
		return MailboxSettings{}, err
	}
	out, _, err := s.readMailSettings(work, domain, box)
	if err != nil || !shows(out) {
		// Something was changed, so whatever the read says, it is no refusal.
		return MailboxSettings{}, ErrUnavailable
	}
	return out, nil
}

// setReply turns a mailbox's automatic reply on or off.
func (s *store) setReply(ctx context.Context, id string, in ReplyInput, actor string) (MailboxSettings, error) {
	if !in.valid() {
		return MailboxSettings{}, ErrInvalid
	}
	want := AutomaticReply{true, in.Subject, in.Text, in.FirstDay, in.LastDay}
	return s.mailSettingsChange(ctx, id, in.ExpectedRevision, in.ExpectedVersion, in.Name, actor,
		func(ctx context.Context, accountID string, now MailboxSettings, _ stalwartSettings) (string, func() error, error) {
			if !in.On {
				if !now.Reply.On {
					return "", nil, nil
				}
				return "reply_off", func() error { return s.mail.SetReply(ctx, accountID, stalwartReply{}) }, nil
			}
			// Days are text of one form, so their order is the calendar's.
			if in.LastDay != "" && (in.LastDay < in.FirstDay || in.LastDay < now.Today) {
				return "", nil, ErrReplyDays
			}
			if now.Reply == want {
				return "", nil, nil
			}
			reply := stalwartReply{On: true, Subject: in.Subject, Text: replyTextBytes(in.Text)}
			reply.From, reply.To = replyTimes(in.FirstDay, in.LastDay, time.Local)
			return "reply_on", func() error { return s.mail.SetReply(ctx, accountID, reply) }, nil
		},
		func(m MailboxSettings) bool { return !in.On && !m.Reply.On || in.On && m.Reply == want })
}

// setSpam sets a mailbox's spam handling.
func (s *store) setSpam(ctx context.Context, id string, in SpamInput, actor string) (MailboxSettings, error) {
	want, ok := in.handling()
	if !ok {
		return MailboxSettings{}, ErrInvalid
	}
	slices.Sort(want.Never)
	slices.Sort(want.Always)
	return s.mailSettingsChange(ctx, id, in.ExpectedRevision, in.ExpectedVersion, in.Name, actor,
		func(ctx context.Context, accountID string, _ MailboxSettings, has stalwartSettings) (string, func() error, error) {
			change, needed := has.change(want)
			if !needed {
				return "", nil, nil
			}
			return "spam_set", func() error { return s.mail.SetSpam(ctx, accountID, change) }, nil
		},
		func(m MailboxSettings) bool {
			return m.Spam.Folder == want.Folder && slices.Equal(m.Spam.Never, want.Never) && slices.Equal(m.Spam.Always, want.Always)
		})
}
