package hostaccounts

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Email (issue #158). With --email the installer runs Stalwart, a mail
// server of its own under its own user, whose management port answers on
// loopback only, and only to a caller that shows the client certificate in
// root's /etc/sifruno/mail. The broker is that certificate's and the API
// key's only reader: the panel asks for one of eight operations on one
// account's email, whose domain is always the account's own, never one the
// request names. A mailbox is named by the part before the @ alone. Each
// change is journaled in its own bounded bucket (who, which account, what),
// never with a password; email changes no account record.

const (
	// maxMailboxes bounds one account's mailboxes.
	maxMailboxes = 100
	// Mailbox sizes and an account's allowance (what its mailboxes' sizes
	// may add up to) are in MiB. Every mailbox has a size: Stalwart takes
	// one without as unlimited.
	minMailboxQuotaMB   = 50
	maxMailboxQuotaMB   = 50 << 10
	minEmailAllowanceMB = minMailboxQuotaMB
	maxEmailAllowanceMB = 1 << 20
	// Stalwart's own bounds on a password; it also refuses a guessable one
	// (ErrMailboxPasswordWeak).
	minMailboxPassword = 8
	maxMailboxPassword = 128
	// maxEmailEvents bounds each account's journal; its oldest rows go first.
	maxEmailEvents    = 50
	recentEmailEvents = 10
	// maxEmailReads is how many reads of accounts' email ask Stalwart at
	// once (store.email).
	maxEmailReads = 2
	// maxEmailRecords bounds the DNS records a domain's email needs: MX,
	// SPF, DMARC and its DKIM keys, two of which rotate at a time.
	maxEmailRecords = 12
	// emailResponseBytes is the client's bound on one answer.
	emailResponseBytes = 256 << 10
)

// Mailbox is one mailbox of an account's domain. UsedBytes is what
// Stalwart counts against its size.
type Mailbox struct {
	Name      string    `json:"name"`
	QuotaMB   uint32    `json:"quota_mb"`
	UsedBytes uint64    `json:"used_bytes"`
	CreatedAt time.Time `json:"created_at"`
}

// EmailDomain is an account's email. Available is false when this server
// has no mail server (installed without --email); Hosted says whether
// Stalwart has the account's domain. MailHost is the name mail programs
// and the MX record use. Records are what the domain's DNS must hold for
// its mail to arrive and be trusted, in the form DNSRecordSet has.
// Unanswered says that Stalwart did not answer a read, and that Hosted is
// false by the journal alone, as DNSZone's does.
type EmailDomain struct {
	Available   bool           `json:"available"`
	Domain      string         `json:"domain"`
	Hosted      bool           `json:"hosted"`
	MailHost    string         `json:"mail_host,omitempty"`
	AllowanceMB uint32         `json:"allowance_mb,omitempty"`
	Mailboxes   []Mailbox      `json:"mailboxes"`
	Records     []DNSRecordSet `json:"records"`
	Recent      []EmailEvent   `json:"recent"`
	Unanswered  bool           `json:"unanswered,omitempty"`
}

// EmailEvent is one journal row. Action is "enabled", "disabled",
// "allowance", "mailbox_created", "mailbox_password", "mailbox_quota" or
// "mailbox_deleted"; then "refused" after one Stalwart refused, which
// changed nothing, or "failed" after one it did not confirm, naming the
// mailbox when it was one's. SizeMB is the allowance or the
// mailbox's size after the change.
type EmailEvent struct {
	Sequence   uint64    `json:"sequence"`
	AccountID  string    `json:"account_id"`
	Domain     string    `json:"domain"`
	Action     string    `json:"action"`
	Mailbox    string    `json:"mailbox,omitempty"`
	SizeMB     uint32    `json:"size_mb,omitempty"`
	Actor      string    `json:"actor"`
	RecordedAt time.Time `json:"recorded_at"`
}

// EnableEmailInput makes the account's domain a mail domain of this
// server, with no mailbox yet.
type EnableEmailInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	AllowanceMB      uint32 `json:"allowance_mb"`
}

// EmailAllowanceInput sets what the account's mailboxes may add up to. One
// below what they add up to now is refused (ErrEmailAllowance).
type EmailAllowanceInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	AllowanceMB      uint32 `json:"allowance_mb"`
}

// DisableEmailInput removes the domain from Stalwart with every mailbox
// and message in it. Domain repeats the account's domain, so a request
// made for another account's page is refused.
type DisableEmailInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Domain           string `json:"domain"`
}

// CreateMailboxInput makes a mailbox.
type CreateMailboxInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Name             string `json:"name"`
	Password         string `json:"password"`
	QuotaMB          uint32 `json:"quota_mb"`
}

// MailboxPasswordInput gives a mailbox a new password.
type MailboxPasswordInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Name             string `json:"name"`
	Password         string `json:"password"`
}

// MailboxQuotaInput changes a mailbox's size. One below what it holds now
// is allowed: it then takes no new mail until something is deleted.
type MailboxQuotaInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Name             string `json:"name"`
	QuotaMB          uint32 `json:"quota_mb"`
}

// DeleteMailboxInput removes a mailbox with every message in it.
type DeleteMailboxInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Name             string `json:"name"`
}

// ErrEmailOff: this server has no mail server (no Stalwart API key).
var ErrEmailOff = errors.New("email hosting is not installed")

// ErrEmailNotHosted refuses a mailbox operation while the account's email
// is off.
var ErrEmailNotHosted = fmt.Errorf("%w: email is off for the account's domain", ErrConflict)

// ErrEmailDomainTaken refuses to turn email on for a domain Stalwart
// already has, or that is another account's name.
var ErrEmailDomainTaken = fmt.Errorf("%w: the mail domain is taken", ErrConflict)

// ErrMailboxTaken refuses a second mailbox of one name.
var ErrMailboxTaken = fmt.Errorf("%w: the mailbox exists", ErrConflict)

// ErrMailboxNotFound: the account's domain has no mailbox of that name.
var ErrMailboxNotFound = fmt.Errorf("%w: no such mailbox", ErrNotFound)

// ErrMailboxLimit refuses a mailbox past maxMailboxes.
var ErrMailboxLimit = fmt.Errorf("%w: the account has the most mailboxes it may have", ErrConflict)

// ErrEmailAllowance refuses a mailbox size, or an allowance, with which
// the mailboxes' sizes would add up to more than the allowance.
var ErrEmailAllowance = fmt.Errorf("%w: the mailbox sizes add up to more than the allowance", ErrConflict)

// ErrMailboxPasswordWeak: Stalwart refused the password as easy to guess.
// It is an invalid input too: errors.Is(err, ErrInvalid) holds.
var ErrMailboxPasswordWeak = fmt.Errorf("%w: the mailbox password is easy to guess", ErrInvalid)

// ErrEmailHosted refuses to delete an account whose domain Stalwart still
// has: its mailboxes would outlive it. Turning email off first
// (disableEmail) lets the delete go ahead.
var ErrEmailHosted = fmt.Errorf("%w: the account's email is still hosted", ErrConflict)

// ErrEmailUnchecked refuses to delete an account when Stalwart did not say
// whether it still has the account's domain.
var ErrEmailUnchecked = fmt.Errorf("%w: Stalwart did not say whether the account's email is hosted", ErrUnavailable)

// mailboxNamePattern is a mailbox's name as this panel makes one: lowercase
// letters, digits, dots, hyphens and underscores, starting and ending with
// a letter or digit. A plus sign is left out, since Stalwart delivers
// info+shop@ to info@.
var mailboxNamePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9._-]{0,62}[a-z0-9])?$`)

func validMailboxName(name string) bool {
	return mailboxNamePattern.MatchString(name) && !strings.Contains(name, "..")
}

// validMailboxPassword bounds a password as Stalwart does and refuses
// characters a mail program cannot type or send. It refuses one that begins
// with "$" or "{" too: Stalwart takes a complete hash, such as $6$... or
// {SSHA}..., as the stored form of another password, without looking at how
// easy it is to guess, and calls other values that begin so malformed.
func validMailboxPassword(password string) bool {
	if !utf8.ValidString(password) || len(password) > maxMailboxPassword || utf8.RuneCountInString(password) < minMailboxPassword {
		return false
	}
	if password[0] == '$' || password[0] == '{' {
		return false
	}
	return strings.IndexFunc(password, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func validMailboxQuota(mb uint32) bool { return mb >= minMailboxQuotaMB && mb <= maxMailboxQuotaMB }

func validEmailAllowance(mb uint32) bool {
	return mb >= minEmailAllowanceMB && mb <= maxEmailAllowanceMB
}

var emailActions = map[string]struct{ mailbox, size bool }{
	"enabled": {size: true}, "disabled": {}, "allowance": {size: true},
	"mailbox_created": {mailbox: true, size: true}, "mailbox_password": {mailbox: true},
	"mailbox_quota": {mailbox: true, size: true}, "mailbox_deleted": {mailbox: true},
}

func (e EmailEvent) valid() bool {
	if e.Sequence == 0 || !idPattern.MatchString(e.AccountID) || !validDomain(e.Domain) || !validText(e.Actor, 120) || e.RecordedAt.IsZero() {
		return false
	}
	if e.Action == "failed" || e.Action == "refused" {
		return e.SizeMB == 0 && (e.Mailbox == "" || validMailboxName(e.Mailbox))
	}
	want, ok := emailActions[e.Action]
	return ok && want.size == (e.SizeMB != 0) && want.mailbox == (e.Mailbox != "") && (e.Mailbox == "" || validMailboxName(e.Mailbox))
}
