package hostaccounts

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Email (issue #158). With --email the installer runs Stalwart, a mail
// server of its own under its own user, whose management port answers on
// loopback only, and only to a caller that shows the client certificate in
// root's /etc/sifruno/mail. The broker is that certificate's and the API
// keys' only reader: the panel asks for one of fourteen operations on one
// account's email, whose domain is always the account's own, never one the
// request names. A mailbox or a forwarder is named by the part before the @
// alone. Each change is journaled in its own bounded bucket (who, which
// account, what), never with a password or a message's text; email changes
// no account record. Three of the operations, a mailbox's automatic reply
// and spam handling, are in mailsettings.go.
//
// A forwarder is a mailing list in Stalwart: an address without a mailbox,
// whose mail goes to the addresses it names. Stalwart takes mail for one of
// its own domains' addresses as delivered even when a forwarder leads it to
// a mailbox that is not there, and sends nobody a word: so no forwarder is
// saved with such an address, deleting a mailbox takes its address out of
// the website's forwarders first, and every read names the addresses that
// were lost otherwise, by a change to another website's email.
//
// A forwarder never leads to a forwarder. Stalwart would follow a chain of
// them and send one copy for each way through it, and refuse all mail of a
// circle.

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
	// maxForwarders bounds one account's forwarders, and maxForwardTo what
	// one of them names.
	maxForwarders = 50
	maxForwardTo  = 10
	// maxMissing bounds the addresses of a domain that are named by a
	// forwarder and do not exist: any website's customer can name some.
	maxMissing = 100
	// maxMissingOf bounds those that one website's forwarders name.
	maxMissingOf = 20
	// maxNamedBy bounds the websites an answer names for one address.
	maxNamedBy = 10
	// maxEmailEvents bounds each account's journal; its oldest rows go first.
	maxEmailEvents    = 50
	recentEmailEvents = 10
	// maxEmailReads is how many reads of accounts' email ask Stalwart at
	// once (store.email).
	maxEmailReads = 2
	// maxEmailRecords bounds the DNS records a domain's email needs: MX,
	// SPF, DMARC and its DKIM keys, two of which rotate at a time.
	maxEmailRecords = 12
	// emailResponseBytes is the client's bound on one answer: maxForwarders
	// with maxForwardTo long addresses each, maxNamedBy long domains for each
	// mailbox and each missing address, and the rest.
	emailResponseBytes = 1 << 20
)

// Mailbox is one mailbox of an account's domain. UsedBytes is what
// Stalwart counts against its size. NamedBy are the other websites with a
// forwarder to it, which lose that mail when the mailbox is deleted. Reply is
// there while the mailbox answers by itself, or will from a day to come.
type Mailbox struct {
	Name      string    `json:"name"`
	QuotaMB   uint32    `json:"quota_mb"`
	UsedBytes uint64    `json:"used_bytes"`
	CreatedAt time.Time `json:"created_at"`
	NamedBy   *NamedBy  `json:"named_by,omitempty"`

	Reply *MailboxReply `json:"reply,omitempty"`
}

// NamedBy are the websites on this server whose forwarders lead to an
// address: their domains, the first maxNamedBy by name, and how many more
// there are. It is for the administrator: a customer learns at most that
// there is one.
type NamedBy struct {
	Domains []string `json:"domains,omitempty"`
	More    int      `json:"more,omitempty"`
}

// namedBy is nil for no website.
func namedBy(domains []string) *NamedBy {
	if len(domains) == 0 {
		return nil
	}
	n := min(len(domains), maxNamedBy)
	return &NamedBy{domains[:n], len(domains) - n}
}

func (n *NamedBy) valid() bool {
	return n == nil || len(n.Domains) > 0 && len(n.Domains) <= maxNamedBy && n.More >= 0 && !slices.ContainsFunc(n.Domains, func(domain string) bool { return !validDomain(domain) })
}

// MissingAddress is an address of a domain that forwarders name and that does
// not exist. NamedBy are the websites whose forwarders they are, the
// domain's own among them.
type MissingAddress struct {
	Address string   `json:"address"`
	NamedBy *NamedBy `json:"named_by,omitempty"`
}

// Forwarder passes the mail of an address without a mailbox on to other
// addresses, whole and in lower case, sorted. Lost are those of them whose
// domain's email is on this server and that do not exist there: Stalwart
// takes their mail and drops it.
type Forwarder struct {
	Name string   `json:"name"`
	To   []string `json:"to"`
	Lost []string `json:"lost,omitempty"`
}

// EmailDomain is an account's email. Available is false when this server
// has no mail server (installed without --email); Hosted says whether
// Stalwart has the account's domain. MailHost is the name mail programs
// and the MX record use. Records are what the domain's DNS must hold for
// its mail to arrive and be trusted, in the form DNSRecordSet has. CatchAll
// is the whole address that gets the mail for addresses that do not exist,
// empty while that mail is refused. ForwardersOff says that the mail
// server's setup is older than forwarders: the broker's key may not read
// them until the installer has run again (ErrForwardersOff).
// Missing are the domain's own addresses that a forwarder on this server
// names and that do not exist, read while email is off too: turning it on
// makes their mail this server's to lose. Any website's customer can name
// some, so there are at most maxMissingOf of one website and maxMissing in
// all, those the domain's own forwarders name first; MissingMore counts the
// others. An address no mailbox can have is not among them.
// Version stands for the mailboxes' names, the forwarders with their
// addresses and the catch-all: a change made for what a page showed names
// the page's (ErrEmailStale).
// Unanswered says that Stalwart did not answer a read, and that Hosted is
// false by the journal alone, as DNSZone's does.
// SettingsOff says that the broker has no key yet for the mailboxes'
// automatic replies and spam handling (ErrMailSettingsOff), and
// RepliesUnread that Stalwart did not say just now which mailboxes answer by
// themselves. The rest is right in both.
type EmailDomain struct {
	Available   bool           `json:"available"`
	Domain      string         `json:"domain"`
	Hosted      bool           `json:"hosted"`
	MailHost    string         `json:"mail_host,omitempty"`
	AllowanceMB uint32         `json:"allowance_mb,omitempty"`
	Mailboxes   []Mailbox      `json:"mailboxes"`
	Forwarders  []Forwarder    `json:"forwarders"`
	CatchAll    string         `json:"catch_all,omitempty"`
	Records     []DNSRecordSet `json:"records"`
	Recent      []EmailEvent   `json:"recent"`
	Unanswered  bool           `json:"unanswered,omitempty"`

	ForwardersOff bool             `json:"forwarders_off,omitempty"`
	Missing       []MissingAddress `json:"missing,omitempty"`
	MissingMore   int              `json:"missing_more,omitempty"`
	Version       string           `json:"version,omitempty"`
	SettingsOff   bool             `json:"settings_off,omitempty"`
	RepliesUnread bool             `json:"replies_unread,omitempty"`
}

// EmailEvent is one journal row. Action is "enabled", "disabled",
// "allowance", "mailbox_created", "mailbox_password", "mailbox_quota",
// "mailbox_deleted", "forwarder_created", "forwarder_changed",
// "forwarder_deleted", "catch_all_set", "catch_all_off", "reply_on",
// "reply_off" or "spam_set"; then "refused" after one Stalwart refused,
// which changed nothing, or "failed" after one it did not confirm, naming
// the mailbox or forwarder when it was one's.
// Mailbox is that name: the forwarder's own, or the mailbox the catch-all
// leads to. SizeMB is the allowance or the mailbox's size after the change.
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

// DeleteMailboxInput removes a mailbox with every message in it. Its address
// is first taken out of the website's forwarders, one left with no address
// is deleted, and a catch-all that leads to it is turned off.
// ExpectedVersion is the EmailDomain's that the person saw, here and below.
type DeleteMailboxInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedVersion  string `json:"expected_version"`
	Name             string `json:"name"`
}

// ForwarderInput makes a forwarder, or with New false gives the one there
// is other addresses: a new one never takes the place of another that was
// made meanwhile, so it has no ExpectedVersion. To is every address its mail
// goes to.
type ForwarderInput struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	ExpectedVersion  string   `json:"expected_version,omitempty"`
	Name             string   `json:"name"`
	New              bool     `json:"new"`
	To               []string `json:"to"`
}

// DeleteForwarderInput removes a forwarder.
type DeleteForwarderInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedVersion  string `json:"expected_version"`
	Name             string `json:"name"`
}

// CatchAllInput names the mailbox that gets the mail for addresses that do
// not exist; an empty name turns that off.
type CatchAllInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedVersion  string `json:"expected_version"`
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

// ErrMailboxTaken refuses a mailbox or a forwarder under the name of a
// mailbox.
var ErrMailboxTaken = fmt.Errorf("%w: the mailbox exists", ErrConflict)

// ErrForwarderTaken refuses a mailbox or a forwarder under the name of a
// forwarder.
var ErrForwarderTaken = fmt.Errorf("%w: the forwarder exists", ErrConflict)

// ErrForwarderNotFound: the account's domain has no forwarder of that name.
var ErrForwarderNotFound = fmt.Errorf("%w: no such forwarder", ErrNotFound)

// ErrForwarderLimit refuses a forwarder past maxForwarders.
var ErrForwarderLimit = fmt.Errorf("%w: the account has the most forwarders it may have", ErrConflict)

// ErrForwarderNamed refuses a new forwarder whose address a forwarder on
// this server passes mail on to. A mailbox may still have that name.
var ErrForwarderNamed = fmt.Errorf("%w: another forwarder leads to the address", ErrConflict)

// ForwarderNamedError is ErrForwarderNamed with the websites whose forwarders
// lead to the address, for the administrator. They are not in the error's
// text, which a customer may read.
type ForwarderNamedError struct{ By *NamedBy }

func (e *ForwarderNamedError) Error() string { return ErrForwarderNamed.Error() }
func (e *ForwarderNamedError) Unwrap() error { return ErrForwarderNamed }

// ErrForwardTo refuses a forwarder to an address of a domain hosted here
// that does not exist: its mail would be lost without a word. Another
// website's forwarder is refused so too, as if it did not exist, so that
// nobody learns what that website's addresses are.
var ErrForwardTo = fmt.Errorf("%w: an address hosted here does not exist", ErrInvalid)

// ErrForwardToForwarder refuses a forwarder to one of the website's own.
var ErrForwardToForwarder = fmt.Errorf("%w: the address is a forwarder", ErrInvalid)

// ErrForwardRefused: Stalwart does not take an address as one, such as an
// address whose ending (.con) is no domain's.
var ErrForwardRefused = fmt.Errorf("%w: the mail server refused an address", ErrInvalid)

// ForwardAddressError is ErrForwardTo, ErrForwardToForwarder or
// ErrForwardRefused with the address it was for, as the caller gave it. The
// address is not in the error's text, which may be logged.
type ForwardAddressError struct {
	Err     error
	Address string
}

func (e *ForwardAddressError) Error() string { return e.Err.Error() }
func (e *ForwardAddressError) Unwrap() error { return e.Err }

// ErrEmailStale refuses a change made for mailboxes, forwarders or a
// catch-all that have changed since (EmailDomain.Version). Nothing was
// changed.
var ErrEmailStale = fmt.Errorf("%w: the email changed since it was read", ErrConflict)

// ErrForwardersOff: the mail server was set up by a release that had no
// forwarders, and the broker's key may not manage them.
var ErrForwardersOff = fmt.Errorf("%w: the mail server's setup is older than forwarders", ErrConflict)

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

// forwardLocalPattern is the part before the @ as RFC 5321 writes one
// without quotes. Stalwart also takes letters outside ASCII, and then loses
// the mail when the other server does not know them.
var forwardLocalPattern = regexp.MustCompile("^[a-z0-9!#$%&'*+/=?^_`{|}~-]+(?:\\.[a-z0-9!#$%&'*+/=?^_`{|}~-]+)*$")

// validForwardAddress is one whole address a forwarder may name: lower
// case, as Stalwart keeps it, and never one of the panel's own domain.
func validForwardAddress(address string) bool {
	local, domain, ok := strings.Cut(address, "@")
	return ok && len(address) <= 254 && len(local) <= 64 && forwardLocalPattern.MatchString(local) && validDomain(domain) && domain != emailPanelDomain
}

// emailVersionPattern is an EmailDomain's Version.
var emailVersionPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

func validEmailVersion(version string) bool { return emailVersionPattern.MatchString(version) }

// validForwarderVersion: a change of a forwarder names the version it was
// made for, and a new one does not.
func validForwarderVersion(in ForwarderInput) bool {
	return in.New && in.ExpectedVersion == "" || !in.New && validEmailVersion(in.ExpectedVersion)
}

// validForwarder checks a forwarder but for its domain: between one and
// maxForwardTo addresses, each once.
func validForwarder(name string, to []string) bool {
	if !validMailboxName(name) || len(to) == 0 || len(to) > maxForwardTo {
		return false
	}
	seen := map[string]bool{}
	for _, address := range to {
		if !validForwardAddress(address) || seen[address] {
			return false
		}
		seen[address] = true
	}
	return true
}

// emailLocal is the name an address of the domain leads to, "" for an
// address of another domain. Stalwart delivers info+shop@ to info@.
func emailLocal(address, domain string) string {
	local, at, _ := strings.Cut(address, "@")
	if at != domain {
		return ""
	}
	local, _, _ = strings.Cut(local, "+")
	return local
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
	"forwarder_created": {mailbox: true}, "forwarder_changed": {mailbox: true}, "forwarder_deleted": {mailbox: true},
	"catch_all_set": {mailbox: true}, "catch_all_off": {},
	"reply_on": {mailbox: true}, "reply_off": {mailbox: true}, "spam_set": {mailbox: true},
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
