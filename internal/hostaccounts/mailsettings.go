package hostaccounts

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// What one mailbox does by itself: an automatic reply, and what happens to
// mail that looks like spam. Stalwart keeps both, in the mailbox's own
// account, and does both: its VacationResponse (RFC 8621, section 8) answers
// each sender once in 30 days, and never a list, a bounce, another automatic
// reply or a message that looks like spam. It remembers a sender for the
// script it answered him with, and both settings are parts of that one
// script: after a change of either he gets the reply again. The panel keeps
// no copy, so every read is Stalwart's own word.
//
// The broker's API key may not touch them: to Stalwart they are the
// mailbox's own, and only a key that may act for other accounts
// ("impersonate") reaches them. That is a second key with a role of its own
// (stalwart-setup.py), which these operations use and no other, and for
// which no other key is ever tried (stalwartJMAP.settings). It is used only
// while Exchange is off in Stalwart (stalwartJMAP.exchangeOff).
//
// What a customer types is data on the whole way: JSON to Stalwart, which
// writes the reply's text as base64 and escapes its subject (headSubject).
// Nothing here writes Sieve, the language Stalwart runs them in.
//
// A mailbox has one active Sieve script. Stalwart puts these settings in a
// script of its own, and makes that the active one as soon as there is
// something in it: one the mailbox's owner made would stop then, and stay
// there stopped. This installation opens no port to make one.

const (
	// Stalwart takes a subject under 512 bytes, and gets one that is not
	// plain ASCII as encoded words (headSubject). Each of these is 72 bytes
	// for at least 42 of the subject's, so 294 bytes are at most seven of
	// them, 510 with the spaces between. 120 characters are more than that
	// only in a script such as Chinese, which has 98.
	maxReplySubject      = 120
	maxReplySubjectBytes = 294
	// It takes a text under 2048, its line ends two bytes each.
	maxReplyText = 2047
	// maxSenders bounds each of the two lists; Stalwart takes 1024.
	maxSenders = 100
	// maxMailSettingsRequest holds two full lists of the longest addresses,
	// with each character of a name written as six bytes; the answer is that
	// and the reply.
	maxMailSettingsRequest = 128 << 10
	maxMailSettingsAnswer  = 256 << 10
)

// Where mail that looks like spam goes. Refusing it is not among them:
// Stalwart has taken a message in before a mailbox's rules run, and then
// drops most of what they refuse without a word to the sender.
const (
	SpamToJunk  = "junk"
	SpamToInbox = "inbox"
)

// MailboxSettings is one mailbox's automatic reply and spam handling, as
// Stalwart has them. Today and Timezone are the server's: the reply's days
// begin and end there. Others counts the rules and senders of the mailbox
// that this panel did not make; they stay as they are. Version stands for
// the reply and the spam handling, as EmailDomain's does for the domain.
type MailboxSettings struct {
	Domain   string         `json:"domain"`
	Name     string         `json:"name"`
	Reply    AutomaticReply `json:"reply"`
	Spam     SpamHandling   `json:"spam"`
	Others   int            `json:"others,omitempty"`
	Today    string         `json:"today"`
	Timezone string         `json:"timezone"`
	Version  string         `json:"version"`
}

// AutomaticReply is the answer a mailbox gives by itself. Off, it may still
// have the subject and the text of the last one. FirstDay and LastDay are
// whole days (2006-01-02), each empty for none.
type AutomaticReply struct {
	On       bool   `json:"on"`
	Subject  string `json:"subject,omitempty"`
	Text     string `json:"text,omitempty"`
	FirstDay string `json:"first_day,omitempty"`
	LastDay  string `json:"last_day,omitempty"`
}

// SpamHandling is where mail that looks like spam goes, and the senders
// whose mail never does or always does: whole addresses, and @domain for
// everyone at a domain and its subdomains. Never counts only for a sender
// who is proven to be who he says he is (DMARC). An address on either list
// counts before a domain on either; of two domains that fit, Never's does.
type SpamHandling struct {
	Folder string   `json:"folder"`
	Never  []string `json:"never"`
	Always []string `json:"always"`
}

// MailboxReply is what a list of mailboxes says of a reply that is on and
// has not ended: From is its first day while that is to come, and Until its
// last, empty for none.
type MailboxReply struct {
	From  string `json:"from,omitempty"`
	Until string `json:"until,omitempty"`
}

// ReplyInput turns a mailbox's automatic reply on with all it says, or with
// On false off, and then nothing else is given: the text stays for the next
// time.
type ReplyInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedVersion  string `json:"expected_version"`
	Name             string `json:"name"`
	On               bool   `json:"on"`
	Subject          string `json:"subject,omitempty"`
	Text             string `json:"text,omitempty"`
	FirstDay         string `json:"first_day,omitempty"`
	LastDay          string `json:"last_day,omitempty"`
}

// SpamInput sets a mailbox's spam handling, both lists whole.
type SpamInput struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	ExpectedVersion  string   `json:"expected_version"`
	Name             string   `json:"name"`
	Folder           string   `json:"folder"`
	Never            []string `json:"never"`
	Always           []string `json:"always"`
}

// ErrMailSettingsOff: the mail server was set up by a release that had no
// automatic replies and spam settings, so the broker has no key for them, or
// Stalwart no longer knows that key. The installer makes one.
var ErrMailSettingsOff = fmt.Errorf("%w: the mail server's setup is older than automatic replies and spam settings", ErrConflict)

// ErrExchangeOn: someone turned Exchange on in the mail server, and while it
// is, the broker does not use its key for these settings
// (stalwartJMAP.exchangeOff). The installer turns it off again.
var ErrExchangeOn = fmt.Errorf("%w: Exchange is on in the mail server, and the key for automatic replies and spam settings is used only while it is off", ErrConflict)

// ErrReplyDays refuses a reply whose last day is before its first or before
// today.
var ErrReplyDays = fmt.Errorf("%w: the automatic reply would end before it begins", ErrInvalid)

// replyDay is a day as the inputs and answers write one.
const replyDay = "2006-01-02"

// validReplyDay is a day of this century, or none.
func validReplyDay(day string) bool {
	if day == "" {
		return true
	}
	t, err := time.Parse(replyDay, day)
	return err == nil && t.Year() >= 2000 && t.Year() < 2100
}

// replyTextBytes is the text as Stalwart gets it, with the line ends of a
// message.
func replyTextBytes(text string) string { return strings.ReplaceAll(text, "\n", "\r\n") }

// validReplyText is a text a person typed: not empty, and no control
// character but a line's end and a tab.
func validReplyText(text string) bool {
	return utf8.ValidString(text) && strings.TrimSpace(text) != "" && len(replyTextBytes(text)) <= maxReplyText &&
		!strings.ContainsFunc(text, func(c rune) bool { return unicode.IsControl(c) && c != '\n' && c != '\t' })
}

func validReplySubject(subject string) bool {
	return validText(subject, maxReplySubjectBytes) && utf8.RuneCountInString(subject) <= maxReplySubject
}

// headSubject is a subject as the head of a message may have it. Stalwart
// puts there what it gets, and a mail server that knows only ASCII would get
// the letters of any other script raw. So these go as encoded words (RFC
// 2047), which every mail program reads, and so does a subject that has the
// beginning of such a word in it: a mail program would read a part of it as
// one.
func headSubject(subject string) string {
	if !strings.Contains(subject, "=?") && !strings.ContainsFunc(subject, func(c rune) bool { return c > '~' }) {
		return subject
	}
	var words []string
	for rest := subject; rest != ""; {
		// 45 bytes are 60 in base64, and a word may be 75 long. A letter is
		// never parted.
		end := min(len(rest), 45)
		for end < len(rest) && !utf8.RuneStart(rest[end]) {
			end--
		}
		words = append(words, "=?utf-8?B?"+base64.StdEncoding.EncodeToString([]byte(rest[:end]))+"?=")
		rest = rest[end:]
	}
	return strings.Join(words, " ")
}

// typedSubject is the subject that headSubject was given: what a mail
// program shows for it. One whose encoding is not known stays as it is.
func typedSubject(subject string) string {
	if typed, err := new(mime.WordDecoder).DecodeHeader(subject); err == nil {
		return typed
	}
	return subject
}

func (in ReplyInput) valid() bool {
	if !validMailboxName(in.Name) || !validEmailVersion(in.ExpectedVersion) {
		return false
	}
	if !in.On {
		return in.Subject == "" && in.Text == "" && in.FirstDay == "" && in.LastDay == ""
	}
	return validReplySubject(in.Subject) && validReplyText(in.Text) && validReplyDay(in.FirstDay) && validReplyDay(in.LastDay)
}

// validSender is a whole address, or @domain for all of a domain's, in the
// lower case Stalwart keeps them in and in ASCII, as a message's From line
// has them. In an address no character stands for others, as Stalwart
// compares it whole. So one with a star is refused: an address may have one,
// but whoever types it means a pattern, and that would match nobody.
func validSender(sender string) bool {
	if domain, whole := strings.CutPrefix(sender, "@"); whole {
		return validDomain(domain)
	}
	return !strings.Contains(sender, "*") && validForwardAddress(sender)
}

func validSenders(list []string) bool {
	if list == nil || len(list) > maxSenders || slices.ContainsFunc(list, func(s string) bool { return !validSender(s) }) {
		return false
	}
	sorted := slices.Sorted(slices.Values(list))
	return len(slices.Compact(sorted)) == len(list)
}

func (h SpamHandling) valid() bool {
	return (h.Folder == SpamToJunk || h.Folder == SpamToInbox) && validSenders(h.Never) && validSenders(h.Always)
}

// handling is the input's own part. A sender on both lists is refused:
// whoever wrote that meant one of them.
func (in SpamInput) handling() (SpamHandling, bool) {
	h := SpamHandling{in.Folder, in.Never, in.Always}
	ok := validMailboxName(in.Name) && validEmailVersion(in.ExpectedVersion) && h.valid() &&
		!slices.ContainsFunc(h.Never, func(s string) bool { return slices.Contains(h.Always, s) })
	return h, ok
}

// replyTimes are the moments a reply begins and ends at, zero for none: the
// first day's first second and the last day's last one, in loc.
func replyTimes(firstDay, lastDay string, loc *time.Location) (from, to time.Time) {
	if first, err := time.Parse(replyDay, firstDay); err == nil {
		from = dayStart(first, loc)
	}
	if last, err := time.Parse(replyDay, lastDay); err == nil {
		to = dayStart(last.AddDate(0, 0, 1), loc).Add(-time.Second)
	}
	return from, to
}

// dayStart is the first moment of a day in loc. Where the clocks go forward
// at midnight the day has no 0:00, and Go may give an hour before its start.
func dayStart(day time.Time, loc *time.Location) time.Time {
	t := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	if t.Day() != day.Day() {
		t = t.Add(time.Hour)
	}
	return t.UTC()
}

// dayOf is the day t falls on in loc, "" for none and for one that no reply
// made here has.
func dayOf(t time.Time, loc *time.Location) string {
	day := t.In(loc).Format(replyDay)
	if t.IsZero() || !validReplyDay(day) {
		return ""
	}
	return day
}

// mailSettingsVersion is MailboxSettings' Version.
func mailSettingsVersion(reply AutomaticReply, spam SpamHandling) string {
	raw, _ := json.Marshal(struct {
		Reply AutomaticReply
		Spam  SpamHandling
	}{reply, spam})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

// ZoneName names the server's time zone: Go calls the system's "Local", so
// its name comes from TZ or from the /etc/localtime link, else the zone's
// abbreviation and offset.
func ZoneName(loc *time.Location, now time.Time) string {
	if loc != time.Local {
		return loc.String()
	}
	if tz := strings.TrimPrefix(os.Getenv("TZ"), ":"); tz != "" && !strings.HasPrefix(tz, "/") {
		return tz
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(target, "zoneinfo/"); ok && name != "" {
			return name
		}
	}
	return now.In(loc).Format("MST (UTC-07:00)")
}
