package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// The mail queue (README, Mail queue): the messages that wait in Stalwart
// to leave this server. The panel's admin sees who each is from and to,
// which website sent it and what kept it here, tries some again at once, or
// removes them. There are three operations: a list, a retry and a removal.
// The two changes name messages by Stalwart's own ids, as the list gave
// them and never more than maxQueueChange at a time; no request names a
// field, a filter or a method of Stalwart's. A message's text and subject
// are never asked for: the list is made of its envelope alone.
//
// The queue is the whole server's, so these are no account's operations. Each
// change is journaled in a bucket of its own.

const (
	// maxQueueRead bounds the messages one list reads. Stalwart's queue may
	// hold 100,000; the list says when it did not see them all.
	maxQueueRead = 2000
	// stalwartQueueGet is how many of them one request asks for: each may
	// have a hundred recipients with an error for each.
	stalwartQueueGet = 50
	// maxQueuePage bounds a page of the list, and maxQueueSenders the
	// senders it counts.
	maxQueuePage    = 100
	maxQueueSenders = 10
	// maxQueueTo bounds the recipients shown of one message.
	maxQueueTo = 10
	// maxQueueChange bounds the messages one change names: what Stalwart
	// takes in one call.
	maxQueueChange = 500
	// maxQueueAddress bounds an address, and maxQueueText what another
	// server answered, in bytes.
	maxQueueAddress = 320
	maxQueueText    = 500
	// maxQueueRequest holds maxQueueChange ids; maxQueueAnswer a page whose
	// every text is at its longest and escaped.
	maxQueueRequest = 32 << 10
	maxQueueAnswer  = maxQueuePage*(maxQueueTo+1)*6*(maxQueueText+maxQueueAddress+512) + 64<<10
	// maxQueueEvents bounds the journal; the oldest rows go first.
	maxQueueEvents = 200
	// noQueueSender is how Stalwart writes an empty sender: a notice of the
	// mail server's own, such as "could not be delivered".
	noQueueSender = "<>"
)

// ErrMailQueueOld: the mail server was set up by a release without the mail
// queue, and the broker's key may not read it until the installer has run
// again. Nothing was changed.
var ErrMailQueueOld = fmt.Errorf("%w: the mail server's setup is older than the mail queue", ErrConflict)

// queueIDPattern is a queued message's id as Stalwart writes one: a 64-bit
// number in its own 32 letters and digits.
var queueIDPattern = regexp.MustCompile(`^[a-z0-9]{1,13}$`)

// MailQueueInput asks for one page. Sender, when given, is one envelope
// sender of the list, "<>" for the mail server's own notices.
type MailQueueInput struct {
	Sender string `json:"sender"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

// MailQueueChangeInput names the messages to try again or to remove.
type MailQueueChangeInput struct {
	IDs []string `json:"ids"`
}

// MailQueue is one page of the queue, the longest waiting first. Available
// is false on a server without a mail server. Total is how many messages
// wait, and Read how many of them this list looked at, those due first;
// Senders are counted over those. Matching is how many of the messages
// looked at are the sender's that was asked for, all of them without one,
// and IDs are the first maxQueueChange of these.
type MailQueue struct {
	Available bool               `json:"available"`
	Total     int                `json:"total"`
	Read      int                `json:"read"`
	Matching  int                `json:"matching"`
	Senders   []MailQueueSender  `json:"senders"`
	Messages  []MailQueueMessage `json:"messages"`
	IDs       []string           `json:"ids"`
}

// MailQueueOwner is who a message is from on this server. Kind is "mailbox"
// (a mailbox signed in and sent it), "forwarder" (it came from outside to a
// forwarder that leads outside), "notice" (the mail server wrote it) or
// "other". AccountID and Website are the website's, and Name the mailbox or
// the forwarder; all three are empty when it is no website's here.
type MailQueueOwner struct {
	Kind      string `json:"kind"`
	AccountID string `json:"account_id,omitempty"`
	Website   string `json:"website,omitempty"`
	Name      string `json:"name,omitempty"`
}

// MailQueueSender is one envelope sender with what waits from it.
type MailQueueSender struct {
	Sender     string         `json:"sender"`
	Owner      MailQueueOwner `json:"owner"`
	Messages   int            `json:"messages"`
	Recipients int            `json:"recipients"`
	Bytes      uint64         `json:"bytes"`
	Oldest     time.Time      `json:"oldest"`
}

// MailQueueMessage is one message that waits. To are the recipients that
// have not got it, at most maxQueueTo, and ToMore how many more there are;
// Delivered counts those that have. Attempts is the most any of them had.
type MailQueueMessage struct {
	ID        string               `json:"id"`
	Sender    string               `json:"sender"`
	Owner     MailQueueOwner       `json:"owner"`
	Bytes     uint64               `json:"bytes"`
	Since     time.Time            `json:"since"`
	NextTry   time.Time            `json:"next_try,omitzero"`
	Attempts  int                  `json:"attempts"`
	To        []MailQueueRecipient `json:"to"`
	ToMore    int                  `json:"to_more,omitempty"`
	Delivered int                  `json:"delivered,omitempty"`
}

// MailQueueRecipient is one recipient. Why is "" before the first try, or
// one of mailQueueReasons. GaveUp says that no further try is made. Server,
// Code, Enhanced and Answer are what came back: the other server's own
// words, or the mail server's about a connection that failed.
type MailQueueRecipient struct {
	Address  string    `json:"address"`
	Attempts int       `json:"attempts"`
	NextTry  time.Time `json:"next_try,omitzero"`
	GaveUp   bool      `json:"gave_up,omitempty"`
	Why      string    `json:"why,omitempty"`
	Server   string    `json:"server,omitempty"`
	Code     int       `json:"code,omitempty"`
	Enhanced string    `json:"enhanced,omitempty"`
	Answer   string    `json:"answer,omitempty"`
}

// MailQueueChange is how a change ended: Done messages were changed, Gone
// were not in the queue any more, and Failed were left as they are.
type MailQueueChange struct {
	Done   int `json:"done"`
	Gone   int `json:"gone"`
	Failed int `json:"failed"`
}

// MailQueueEvent is one journal row: "requested" before the change, then
// "done", or "failed" when Stalwart stopped answering. The counts are
// MailQueueChange's, zero in the first.
type MailQueueEvent struct {
	Sequence    uint64    `json:"sequence"`
	OperationID string    `json:"operation_id"`
	Action      string    `json:"action"`
	Status      string    `json:"status"`
	Actor       string    `json:"actor"`
	Messages    int       `json:"messages"`
	Done        int       `json:"done"`
	Gone        int       `json:"gone"`
	Failed      int       `json:"failed"`
	RecordedAt  time.Time `json:"recorded_at"`
}

// MailQueueService is the broker's mail queue surface.
type MailQueueService interface {
	MailQueue(ctx context.Context, in MailQueueInput) (MailQueue, error)
	RetryQueued(ctx context.Context, in MailQueueChangeInput, actor string) (MailQueueChange, error)
	RemoveQueued(ctx context.Context, in MailQueueChangeInput, actor string) (MailQueueChange, error)
}

// mailQueueReasons are the kinds of reason, by Stalwart's words for them.
var mailQueueReasons = map[string]string{
	"dnsError":           "dns",
	"unexpectedResponse": "answer",
	"connectionError":    "connection",
	"io":                 "connection",
	"tlsError":           "encryption",
	"daneError":          "encryption",
	"mtaStsError":        "encryption",
	"encryptionError":    "encryption",
	"rateLimited":        "limit",
	"concurrencyLimited": "busy",
}

func mailQueueReason(stalwart string) string {
	if why := mailQueueReasons[stalwart]; why != "" {
		return why
	}
	return "other"
}

var mailQueueEnhanced = regexp.MustCompile(`^[245]\.[0-9]{1,3}\.[0-9]{1,3}$`)

func validQueueSender(sender string) bool {
	return sender != "" && len(sender) <= maxQueueAddress && sender == shownText(sender, maxQueueAddress)
}

func validMailQueue(in MailQueueInput) bool {
	return (in.Sender == "" || validQueueSender(in.Sender)) && in.Offset >= 0 && in.Offset <= maxQueueRead && in.Limit >= 1 && in.Limit <= maxQueuePage
}

// validQueueChange: at least one id and at most maxQueueChange, each of the
// pattern and each once.
func validQueueChange(in MailQueueChangeInput, actor string) bool {
	if len(in.IDs) == 0 || len(in.IDs) > maxQueueChange || !validText(actor, 120) {
		return false
	}
	seen := make(map[string]bool, len(in.IDs))
	for _, id := range in.IDs {
		if !queueIDPattern.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// shownText makes a text another server sent fit to show: one line of valid
// UTF-8 without a control character, at most limit bytes.
func shownText(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n':
			return ' '
		case r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0:
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
	if len(s) <= limit {
		return s
	}
	s = s[:limit-len("…")]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…"
}

// shownAddress is an address as the list shows it, never empty: whoever wrote
// it, it must not keep the rest of the list from being read.
func shownAddress(s string) string {
	if s = shownText(s, maxQueueAddress); s == "" {
		return "?"
	}
	return s
}

func (o MailQueueOwner) valid() bool {
	if !slices.Contains([]string{"mailbox", "forwarder", "notice", "other"}, o.Kind) {
		return false
	}
	if o.AccountID == "" {
		return o.Website == "" && o.Name == ""
	}
	return idPattern.MatchString(o.AccountID) && validDomain(o.Website) && (o.Name == "" || validMailboxName(o.Name))
}

func (r MailQueueRecipient) valid() bool {
	shown := func(s string, limit int) bool { return s == shownText(s, limit) }
	return r.Address != "" && shown(r.Address, maxQueueAddress) && r.Attempts >= 0 && (r.Why == "" || r.Why == "other" || slices.Contains(mailQueueReasonWords(), r.Why)) &&
		shown(r.Server, maxQueueAddress) && (r.Code == 0 || r.Code >= 100 && r.Code <= 599) && (r.Enhanced == "" || mailQueueEnhanced.MatchString(r.Enhanced)) && shown(r.Answer, maxQueueText)
}

func mailQueueReasonWords() []string {
	var out []string
	for _, word := range mailQueueReasons {
		out = append(out, word)
	}
	return out
}

// validMailQueueAnswer and validMailQueueChange check what the broker says
// before the panel uses it.
func validMailQueueAnswer(q MailQueue, in MailQueueInput) bool {
	if q.Senders == nil || q.Messages == nil || q.IDs == nil || q.Total < q.Read || q.Read < q.Matching || q.Read > maxQueueRead || q.Matching < len(q.IDs) ||
		len(q.Senders) > maxQueueSenders || len(q.Messages) > in.Limit || len(q.IDs) > maxQueueChange || !q.Available && q.Total != 0 {
		return false
	}
	if slices.ContainsFunc(q.IDs, func(id string) bool { return !queueIDPattern.MatchString(id) }) ||
		slices.ContainsFunc(q.Senders, func(s MailQueueSender) bool {
			return !validQueueSender(s.Sender) || !s.Owner.valid() || s.Messages < 1 || s.Recipients < 0
		}) {
		return false
	}
	return !slices.ContainsFunc(q.Messages, func(m MailQueueMessage) bool {
		return !queueIDPattern.MatchString(m.ID) || !validQueueSender(m.Sender) || !m.Owner.valid() || m.Attempts < 0 || m.To == nil || len(m.To) > maxQueueTo || m.ToMore < 0 || m.Delivered < 0 ||
			slices.ContainsFunc(m.To, func(r MailQueueRecipient) bool { return !r.valid() })
	})
}

func validMailQueueChange(c MailQueueChange, asked int) bool {
	return c.Done >= 0 && c.Gone >= 0 && c.Failed >= 0 && c.Done+c.Gone+c.Failed == asked
}

func (e MailQueueEvent) valid() bool {
	if e.Sequence == 0 || !idPattern.MatchString(e.OperationID) || e.Action != "retry" && e.Action != "remove" || !validText(e.Actor, 120) ||
		e.Messages < 1 || e.Messages > maxQueueChange || e.RecordedAt.IsZero() {
		return false
	}
	ended := MailQueueChange{e.Done, e.Gone, e.Failed}
	if e.Status == "requested" {
		return ended == MailQueueChange{}
	}
	return (e.Status == "done" || e.Status == "failed") && validMailQueueChange(ended, e.Messages)
}

// stalwartQueued is one queued message as Stalwart's view of it has it
// (mailqueue_linux.go).
type stalwartQueued struct {
	ID, Sender string
	Size       uint64
	CreatedAt  time.Time
	// Flags say how it came: "authenticated", "dsn", ...
	Flags map[string]bool
	To    []stalwartQueuedTo
}

type stalwartQueuedTo struct {
	Address string
	// Asked is the address the message was sent to, when a forwarder turned
	// it into Address.
	Asked   string
	Retries uint64
	Due     time.Time
	// Status is "Scheduled", "Completed", "TemporaryFailure" or
	// "PermanentFailure".
	Status                            string
	Error, Server, Enhanced, Answered string
	Code                              uint64
}

// queueOwner says whose a message is. An address in an envelope proves
// nothing by itself: a mailbox is named only for a message that came from a
// signed-in mailbox, which Stalwart lets write as itself alone, and a
// forwarder only by the address Stalwart noted as it passed the mail on.
func queueOwner(m stalwartQueued, websites map[string]string) MailQueueOwner {
	owner := func(kind, address string) (MailQueueOwner, bool) {
		local, domain, _ := strings.Cut(strings.ToLower(address), "@")
		id := websites[domain]
		if id == "" {
			return MailQueueOwner{Kind: kind}, false
		}
		local, _, _ = strings.Cut(local, "+")
		if !validMailboxName(local) {
			local = ""
		}
		return MailQueueOwner{Kind: kind, AccountID: id, Website: domain, Name: local}, true
	}
	if m.Sender == noQueueSender || m.Flags["dsn"] || m.Flags["report"] {
		return MailQueueOwner{Kind: "notice"}
	}
	if m.Flags["authenticated"] {
		out, _ := owner("mailbox", m.Sender)
		return out
	}
	for _, to := range m.To {
		if to.Asked != "" && !strings.EqualFold(to.Asked, to.Address) {
			if out, found := owner("forwarder", to.Asked); found {
				return out
			}
		}
	}
	return MailQueueOwner{Kind: "other"}
}

func queueCount(n uint64) int { return int(min(n, math.MaxInt32)) }

// queueMessage is the message as the list shows it. Recipients that have it
// are counted only.
func queueMessage(m stalwartQueued, websites map[string]string) MailQueueMessage {
	out := MailQueueMessage{ID: m.ID, Sender: shownAddress(m.Sender), Owner: queueOwner(m, websites), Bytes: m.Size, Since: m.CreatedAt.UTC(), To: []MailQueueRecipient{}}
	for _, to := range m.To {
		if to.Status == "Completed" {
			out.Delivered++
			continue
		}
		r := MailQueueRecipient{Address: shownAddress(to.Address), Attempts: queueCount(to.Retries), GaveUp: to.Status == "PermanentFailure"}
		if !r.GaveUp {
			r.NextTry = to.Due.UTC()
			if out.NextTry.IsZero() || r.NextTry.Before(out.NextTry) {
				out.NextTry = r.NextTry
			}
		}
		if to.Status != "Scheduled" {
			r.Why, r.Server, r.Answer = mailQueueReason(to.Error), shownText(to.Server, maxQueueAddress), shownText(to.Answered, maxQueueText)
			if to.Code >= 100 && to.Code <= 599 {
				r.Code = int(to.Code)
			}
			if mailQueueEnhanced.MatchString(to.Enhanced) {
				r.Enhanced = to.Enhanced
			}
		}
		out.Attempts = max(out.Attempts, r.Attempts)
		if len(out.To) == maxQueueTo {
			out.ToMore++
			continue
		}
		out.To = append(out.To, r)
	}
	return out
}

// queueSenders counts the senders, the one with the most messages first.
func queueSenders(messages []MailQueueMessage) []MailQueueSender {
	at := map[string]int{}
	out := []MailQueueSender{}
	for _, m := range messages {
		i, seen := at[m.Sender]
		if !seen {
			i = len(out)
			at[m.Sender] = i
			out = append(out, MailQueueSender{Sender: m.Sender, Owner: m.Owner, Oldest: m.Since})
		}
		s := &out[i]
		s.Messages++
		s.Recipients += len(m.To) + m.ToMore
		s.Bytes += m.Bytes
		if m.Since.Before(s.Oldest) {
			s.Oldest = m.Since
		}
		// A mailbox that signed in says more than a message that only
		// carries its address.
		if m.Owner.Kind == "mailbox" && s.Owner.Kind != "mailbox" {
			s.Owner = m.Owner
		}
	}
	slices.SortStableFunc(out, func(a, b MailQueueSender) int {
		if a.Messages != b.Messages {
			return b.Messages - a.Messages
		}
		if a.Recipients != b.Recipients {
			return b.Recipients - a.Recipients
		}
		return strings.Compare(a.Sender, b.Sender)
	})
	return out[:min(len(out), maxQueueSenders)]
}

// mailQueueError keeps the errors a caller acts on.
func mailQueueError(err error) error {
	if errors.Is(err, ErrEmailOff) || errors.Is(err, ErrMailQueueOld) {
		return err
	}
	return ErrUnavailable
}
