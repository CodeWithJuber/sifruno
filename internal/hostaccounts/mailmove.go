package hostaccounts

import (
	"fmt"
	"io"
	"slices"
	"time"
	"unicode/utf8"

	"sifruno/internal/cpsource"
)

// Moving an account's mailboxes from the cPanel server its website came
// from. A look reads, through a migration (migrate.go), which addresses of the
// account's own domain the old server has; bringing them makes mailboxes here
// with the passwords people already have. Their mail is
// copied afterwards (mailcopy.go), and once new mail arrives here the move of
// each is finished (mailfinish.go). The old server is only read.
//
// What cPanel says is asked over the migration's root SSH. For one that was
// connected with the old server's WHM login the broker runs no cPanel tool
// (D-0005): the panel asks WHM and hands on its answers (CPanelAnswers), for a
// look and again for each request that brings mailboxes. The files, those with
// the passwords and the mail, are read over SSH both ways.
//
// A password comes along as the hash the old server keeps, which is a
// credential. It is in the broker's memory during one request, on its way
// from the SSH connection into a request to the mail server on this machine:
// never in an argument, a file, a log, an error, a journal or an answer. The
// caller hears only that the old password can come along. Who has only a
// backup file of the old server moves its mailboxes from that (mailfile.go);
// the hashes in it are the one exception, and stay in a file until that
// migration ends.
//
// Stalwart takes a text it does not know as a hash as the password itself.
// So a hash must have one of the forms it was seen to know
// (cpsource.PasswordHash), and after one is set, the hash's text must not
// open the mailbox; a mailbox it opens gets a random password at once.
//
// A password is set only in a mailbox this move made: the record keeps
// Stalwart's id of each, which a mailbox made later under the same name does
// not have.

const (
	// maxBring bounds the mailboxes one request brings.
	maxBring = 20
	// mailMoveSourceTimeout bounds what one request reads of the old server.
	mailMoveSourceTimeout = 2 * time.Minute
	// mailMoveTimeout bounds a whole look or request that brings mailboxes.
	// It is their own: those of a broker's request (requestTime, http.go) are too
	// short for a slow old server.
	mailMoveTimeout = mailMoveSourceTimeout + 5*time.Minute
	// mailMoveCheckTimeout is how long reading the record waits for the mail
	// server's word on which of its mailboxes are there.
	mailMoveCheckTimeout = 5 * time.Second
	// MaxMailMoveRequest is the size of a request that brings mailboxes:
	// maxBring of them, each with a new password of maxMailboxPassword
	// characters that JSON writes with six (<).
	MaxMailMoveRequest = 32 << 10
	// maxMailLookAnswers and maxMailBringAnswers are the sizes of the two
	// requests with WHM's answers: seven and two, each as long as a command's
	// output may be.
	maxMailLookAnswers  = 7*cpsource.MaxOutput + MaxMailMoveRequest
	maxMailBringAnswers = 2*cpsource.MaxOutput + MaxMailMoveRequest
	// maxMailMoveAnswer is the client's bound on a look: cpsource.MaxMailboxes
	// addresses, and cpsource.MaxForwards forwarders to maxForwardTo long
	// ones each.
	maxMailMoveAnswer = 16 << 20
)

// The states of a mailbox a move made. making: the broker is at it, or was
// stopped in the middle. needs_password: it was not finished, and the broker
// cannot tell which password it has.
const (
	MovedMaking        = "making"
	MovedReady         = "ready"
	MovedNeedsPassword = "needs_password"
)

// Which password a mailbox gets or got.
const (
	PasswordOld = "old"
	PasswordNew = "new"
)

// Why a mailbox needs a password: making it was cut off, or the mail server
// did not take the old server's hash as one.
const (
	MovedInterrupted = "interrupted"
	MovedHashRefused = "hash_refused"
)

// MailMove is which of the domain's mailboxes a move made here. SourceHost
// is the old server they came from last, absent when it was a backup file.
type MailMove struct {
	Domain     string         `json:"domain"`
	SourceHost string         `json:"source_host,omitempty"`
	Mailboxes  []MovedMailbox `json:"mailboxes"`
}

// MovedMailbox is one of them. Again: it is not finished, and may be brought
// again, which sets its password anew. Copy is how far its old mail is
// (mailcopy.go), nil when no copy was begun. Old mail can be copied until
// CopyUntil, when the key for it ends; it is absent when that is not known.
// Finish is FinishBegun or FinishDone once the move of a ready one was asked
// to end (mailfinish.go).
type MovedMailbox struct {
	Name      string     `json:"name"`
	State     string     `json:"state"`
	Password  string     `json:"password"`
	Problem   string     `json:"problem,omitempty"`
	Again     bool       `json:"again,omitempty"`
	Copy      *MailCopy  `json:"copy,omitempty"`
	CopyUntil *time.Time `json:"copy_until,omitempty"`
	Finish    string     `json:"finish,omitempty"`
}

// The Status of an address of the old server: whether it can be brought.
// Free: nothing here has it. Unfinished: a move made it here and may bring it
// again. Moved: a move brought it. Mailbox and forwarder: something else here
// has it. Name: this server does not make a mailbox of that name.
const (
	OldMailboxFree       = "free"
	OldMailboxUnfinished = "unfinished"
	OldMailboxMoved      = "moved"
	OldMailboxTaken      = "mailbox"
	OldMailboxForwarder  = "forwarder"
	OldMailboxName       = "name"
)

// OldMailbox is one address of the domain on the old server. QuotaBytes 0 is
// no limit; SizeMB is the size proposed for it here. Password is PasswordOld
// when that can come along. Problem is why an unfinished one is not finished,
// as MovedMailbox's. Suspended: nobody can sign in to it on the old server.
// Format is "mdbox" when it is kept in a form Sifruno cannot read,
// and "both" when there is mail of both forms. Missing is how many of its
// messages a backup file names without their text (cpmove.MailBox).
type OldMailbox struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	UsedBytes  uint64 `json:"used_bytes"`
	QuotaBytes uint64 `json:"quota_bytes"`
	SizeMB     uint32 `json:"size_mb"`
	Password   string `json:"password"`
	Problem    string `json:"problem,omitempty"`
	Suspended  bool   `json:"suspended,omitempty"`
	Format     string `json:"format,omitempty"`
	Missing    int    `json:"missing,omitempty"`
}

// OldMailDomain is another domain of the old account with mailboxes, which
// do not come along.
type OldMailDomain struct {
	Domain    string `json:"domain"`
	Mailboxes int    `json:"mailboxes"`
}

// MailMoveLook is what the old server has. PasswordsUnread: the file with the
// password hashes could not be read, so that every mailbox needs a new
// password. AccountBytes is what the old account's own mailbox holds, which
// cPanel lists without an address and which does not come along. Forwarding is
// where the domain's other addresses lead there (mailforwards.go); a broker
// older than it leaves it out.
type MailMoveLook struct {
	Domain          string          `json:"domain"`
	SourceHost      string          `json:"source_host"` // "" for a backup file
	SourceUser      string          `json:"source_user"`
	Mailboxes       []OldMailbox    `json:"mailboxes"`
	Others          []OldMailDomain `json:"others"`
	AccountBytes    uint64          `json:"account_bytes"`
	PasswordsUnread bool            `json:"passwords_unread"`
	Forwarding      *OldForwarding  `json:"forwarding,omitempty"`
	File            *MailMoveFile   `json:"file,omitempty"`
}

// MailMoveFile is set for a look into a backup file (mailfile.go). Newest is
// the date of the newest message in it, of all mailboxes: mail that came later
// is not in the file. LeftOut is as MigrationMailFile's.
type MailMoveFile struct {
	Newest  *time.Time `json:"newest,omitempty"`
	LeftOut int        `json:"left_out,omitempty"`
}

// MailMoveLookInput asks for a look through the open migration Migration, one
// to a cPanel server or a backup file with this domain's mail. CPanel is what WHM says of the domain, for a migration
// with the WHM login and for no other.
type MailMoveLookInput struct {
	Migration        string         `json:"migration"`
	ExpectedRevision uint64         `json:"expected_revision"`
	CPanel           *CPanelAnswers `json:"cpanel,omitempty"`
}

// MailMoveInput brings mailboxes, all of them or, when one is refused before
// the first is made, none. CPanel is as in a look, asked again.
type MailMoveInput struct {
	Migration        string         `json:"migration"`
	ExpectedRevision uint64         `json:"expected_revision"`
	Mailboxes        []BringMailbox `json:"mailboxes"`
	CPanel           *CPanelAnswers `json:"cpanel,omitempty"`
}

// BringMailbox is one address to make here. NewPassword goes with
// PasswordNew alone.
type BringMailbox struct {
	Name        string `json:"name"`
	SizeMB      uint32 `json:"size_mb"`
	Password    string `json:"password"`
	NewPassword string `json:"new_password,omitempty"`
}

// ErrMailMoveEnded: the connection to the old server has ended, a day after
// it was made or because it was closed.
var ErrMailMoveEnded = fmt.Errorf("%w: the connection to the old server has ended", ErrConflict)

// ErrMailMoveChanged: the old server no longer has the address, or its old
// password cannot come along, or no longer.
var ErrMailMoveChanged = fmt.Errorf("%w: the old server's mailboxes changed since the look", ErrConflict)

// ErrMailMoveNotStarted: the mail server or the broker's own state did not
// answer before the first mailbox was made. Nothing was changed.
var ErrMailMoveNotStarted = fmt.Errorf("%w: no mailbox was begun", ErrUnavailable)

// ErrMailMoveUnsaved: this server could not write what the move keeps, most
// often because its disk is full, while a mailbox was being made. Those before
// it are here.
var ErrMailMoveUnsaved = fmt.Errorf("%w: what a mailbox move keeps could not be saved", ErrUnavailable)

// ErrMailMoveStopped: the mail server stopped answering while a mailbox was
// being made. Those before it are here. For Finish see mailfinish.go.
var ErrMailMoveStopped = fmt.Errorf("%w: a mailbox was not finished", ErrUnavailable)

// MailboxError is the refusal of one of several mailboxes, Name. The name is
// not in the error's text.
type MailboxError struct {
	Err  error
	Name string
}

func (e *MailboxError) Error() string { return e.Err.Error() }
func (e *MailboxError) Unwrap() error { return e.Err }

// copyKey is an app password that adds old mail to one mailbox, and nothing
// else: its id, and the secret, which is a credential. It is made while the
// mailbox still has a password the broker knows, since only the mailbox
// itself can make one. Until is when the mail server ends it, zero in a file
// that was written before there was this field.
type copyKey struct {
	ID     string    `json:"id"`
	Secret string    `json:"secret"`
	Until  time.Time `json:"until,omitzero"`
}

// Format keeps the secret out of every fmt verb.
func (copyKey) Format(f fmt.State, _ rune) { io.WriteString(f, "(a copy key)") }

func validMailMoveLook(in MailMoveLookInput) bool {
	return idPattern.MatchString(in.Migration) && in.ExpectedRevision > 0
}

func validMailMove(in MailMoveInput) bool {
	if !idPattern.MatchString(in.Migration) || in.ExpectedRevision == 0 || len(in.Mailboxes) == 0 || len(in.Mailboxes) > maxBring {
		return false
	}
	seen := map[string]bool{}
	for _, b := range in.Mailboxes {
		if !validMailboxName(b.Name) || seen[b.Name] || !validMailboxQuota(b.SizeMB) {
			return false
		}
		seen[b.Name] = true
		switch b.Password {
		case PasswordOld:
			if b.NewPassword != "" {
				return false
			}
		case PasswordNew:
			if !validMailboxPassword(b.NewPassword) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

var movedProblems = []string{"", MovedInterrupted, MovedHashRefused}

func (m MovedMailbox) valid() bool {
	return validMailboxName(m.Name) && slices.Contains([]string{MovedMaking, MovedReady, MovedNeedsPassword}, m.State) &&
		slices.Contains([]string{PasswordOld, PasswordNew}, m.Password) && slices.Contains(movedProblems, m.Problem) &&
		(m.State == MovedNeedsPassword) == (m.Problem != "") && !(m.State == MovedReady && m.Again) &&
		(m.Copy == nil || m.State == MovedReady && m.Copy.valid()) &&
		(m.CopyUntil == nil || m.State == MovedReady && !m.CopyUntil.IsZero()) &&
		(m.Finish == "" || m.State == MovedReady && (m.Finish == FinishBegun || m.Finish == FinishDone))
}

func (m MailMove) valid() bool {
	return validDomain(m.Domain) && m.Mailboxes != nil && len(m.Mailboxes) <= maxMailboxes && len(m.SourceHost) <= 253 &&
		!slices.ContainsFunc(m.Mailboxes, func(b MovedMailbox) bool { return !b.valid() })
}

func (l MailMoveLook) valid() bool {
	statuses := []string{OldMailboxFree, OldMailboxUnfinished, OldMailboxMoved, OldMailboxTaken, OldMailboxForwarder, OldMailboxName}
	return validDomain(l.Domain) && (l.SourceHost != "") == (l.File == nil) && cpsource.UserPattern.MatchString(l.SourceUser) && l.Mailboxes != nil && l.Others != nil &&
		!slices.ContainsFunc(l.Mailboxes, func(b OldMailbox) bool {
			return b.Name == "" || len(b.Name) > 256 || !utf8.ValidString(b.Name) || !slices.Contains(statuses, b.Status) || (b.Status != OldMailboxName) != validMailboxName(b.Name) ||
				!validMailboxQuota(b.SizeMB) || b.Password != PasswordOld && b.Password != PasswordNew || !slices.Contains(movedProblems, b.Problem) || b.Problem != "" && b.Status != OldMailboxUnfinished || b.Format != "" && b.Format != "mdbox" && b.Format != "both" || b.Missing < 0
		}) &&
		!slices.ContainsFunc(l.Others, func(d OldMailDomain) bool { return !validDomain(d.Domain) || d.Mailboxes < 1 }) && l.Forwarding.valid()
}

// movedSizeMB is the size proposed for a mailbox here: the old one, but room
// for what it holds and a quarter more. One without a limit on the old
// server gets half as much again as it holds, at least 1 GiB.
func movedSizeMB(quota, used uint64) uint32 {
	size := max(quota, used+used/4, 100*bytesPerMiB)
	if quota == 0 {
		size = max(used+used/2, 1<<30)
	}
	return uint32(min(max(sizeMB(size), minMailboxQuotaMB), maxMailboxQuotaMB))
}

// mailMoveFiles keeps the copy keys on this server's disk (mailmove_linux.go).
type mailMoveFiles interface {
	SaveKey(accountID, name string, key copyKey) error
	// Forget removes what is kept for one mailbox, or with name "" for all
	// the account's.
	Forget(accountID, name string) error
}
