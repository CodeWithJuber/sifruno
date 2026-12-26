package hostaccounts

import (
	"fmt"
	"regexp"
	"slices"
	"time"
	"unicode"
	"unicode/utf8"
)

// Copying the old mail of a mailbox that a move made here (mailmove.go),
// from the cPanel server its website came from, or from a backup file of it
// (mailfile.go). One request copies one
// mailbox, for at most MailCopyTime; the caller asks again while the answer
// says that it paused. One copy runs at a time on the whole server.
//
// A copy adds what the old server has and this mailbox was not given before.
// It changes and deletes nothing on either side, so it can be cut off
// anywhere and asked for again.

const (
	// MailCopyTime is how long one request copies before it pauses.
	MailCopyTime = 20 * time.Minute
	// mailCopyTimeout bounds the whole request: the copy, the end of its
	// last batch, and what is tidied up afterwards.
	mailCopyTimeout = MailCopyTime + 5*time.Minute
	// mailCopyStopTimeout is how long StopMailCopy waits for the copy to end.
	mailCopyStopTimeout = 30 * time.Second
	// maxCopyNotes bounds the messages and the folders a report names. More
	// are only counted.
	maxCopyNotes = 100
	// maxCopiedMessages bounds what one old mailbox may hold.
	maxCopiedMessages = 500_000
)

// The State of a mailbox's copy.
const (
	// CopyRunning: messages are being copied now.
	CopyRunning = "running"
	// CopyPaused: the request's time was over. Asking again goes on.
	CopyPaused = "paused"
	// CopyStopped: it ended before its work was done, for the reason in
	// Problem. Asking again goes on once that is dealt with.
	CopyStopped = "stopped"
	// CopyDone: every message the old server listed at the end is here or
	// counted in NotCopied.
	CopyDone = "done"
)

// Why a copy stopped.
const (
	CopyAsked           = "asked"            // someone pressed Stop
	CopyInterrupted     = "interrupted"      // the account service was restarted
	CopyConnectionEnded = "connection_ended" // the connection to the old server was closed or ran out
	CopyOldServer       = "old_server"       // the old server does not answer, or refused
	CopyOldMailbox      = "old_mailbox"      // no mail folder for this mailbox was found on the old server
	CopyMailServer      = "mail_server"      // the mail server here does not answer
	CopyMailRefused     = "mail_refused"     // the mail server here takes no message at all
	CopyCertificate     = "certificate"      // the mail server's certificate has run out, or is another one
	CopyMailboxFull     = "mailbox_full"
	CopyNoKey           = "no_key"       // the key for adding old mail is gone, ended or refused
	CopyMdbox           = "mdbox"        // the old server keeps the mailbox in a form that cannot be read
	CopyBothForms       = "both_forms"   // it has mail in both forms, and nothing says which counts
	CopyTooMany         = "too_many"     // more than maxCopiedMessages
	CopyDiskFull        = "disk_full"    // this server has no room for the next messages
	CopyUnsaved         = "unsaved"      // this server could not write what the copy keeps
	CopyEmailOff        = "email_off"    // email was turned off, or the website suspended or deleted
	CopyMailboxGone     = "mailbox_gone" // the mailbox was deleted meanwhile
	CopyFailed          = "failed"       // anything else; the account service's log says what
)

var copyProblems = []string{CopyAsked, CopyInterrupted, CopyConnectionEnded, CopyOldServer, CopyOldMailbox, CopyMailServer, CopyMailRefused, CopyCertificate,
	CopyMailboxFull, CopyNoKey, CopyMdbox, CopyBothForms, CopyTooMany, CopyDiskFull, CopyUnsaved, CopyEmailOff, CopyMailboxGone, CopyFailed}

// MailCopy is how far a mailbox's copy is. A mailbox whose mail was never
// copied has none.
type MailCopy struct {
	State   string `json:"state"`
	Problem string `json:"problem,omitempty"` // with CopyStopped alone
	// Found is how many messages the old server listed last, Copied how many
	// of them are here, NotCopied how many cannot be. The rest is still to
	// come. All are 0 until the old server's first list was read. The list of a
	// backup file proves nothing about a message that it lacks: one that an
	// earlier source could not deliver stays in Found and NotCopied then, until
	// it is here or a server is asked again.
	Found     int `json:"found"`
	Copied    int `json:"copied"`
	NotCopied int `json:"not_copied"`
	// Doubled is how many messages may be here twice, after a cut at which
	// nothing told whether they had arrived.
	Doubled int `json:"doubled,omitempty"`
	// Added is how many messages were brought here since the copy was last
	// CopyDone, and stays when it is again: what "copy again" brought. The
	// first time it is all of them. One that left the old server since is
	// counted here and no longer in Copied.
	Added int `json:"added"`
	// Later: the copy had been CopyDone before the one that Added is about,
	// so that Added is what is new since then. It is false for the first copy,
	// however many requests that takes, and in a record from before there was
	// this field. The counts do not tell: all that the old server lists now
	// can be new, and the first copy counts a message that is there twice once
	// in Added.
	Later bool `json:"later"`
	// UpTo is absent until the copy was CopyDone once. All mail that had
	// arrived on the old server before UpTo is here or was counted in
	// NotCopied. It is when the listing before the last one was asked for: one
	// listing can miss a message that moves just then, and the next has it.
	// Later copies move it only when they are done.
	UpTo *time.Time `json:"up_to,omitempty"`
	// LastFromFile: the last copy, or the one that is on, is from a backup file
	// (mailfile.go), which is then what "the old server" above means; it leaves
	// UpTo as it was.
	LastFromFile bool `json:"last_from_file,omitempty"`
	// FromFile and Newest say the same of what is here: the last copy that was
	// CopyDone was from a backup file, and that is the date of the newest
	// message it has for this mailbox, absent when it has none. Mail that came
	// later is not in the file, which stays true while a later copy over a
	// connection is on or fails. Before one was CopyDone they are of the last.
	FromFile bool       `json:"from_file,omitempty"`
	Newest   *time.Time `json:"newest,omitempty"`
	// StartedAt is when the first copy began, ChangedAt when anything above
	// last changed.
	StartedAt time.Time `json:"started_at"`
	ChangedAt time.Time `json:"changed_at"`
}

// Left is how many messages are still to come.
func (c MailCopy) Left() int { return c.Found - c.Copied - c.NotCopied }

// MailCopyInput copies the mailbox Name through the open migration
// Migration, one to a cPanel server or a backup file with this domain's mail.
// The mailbox must be one the move finished.
type MailCopyInput struct {
	Migration        string `json:"migration"`
	ExpectedRevision uint64 `json:"expected_revision"`
	Name             string `json:"name"`
}

// MailCopyReport names what of one mailbox was not copied or is not where it
// was: the first maxCopyNotes of each.
type MailCopyReport struct {
	Name      string            `json:"name"`
	NotCopied []MailNotCopied   `json:"not_copied"`
	Folders   []MailFolderMoved `json:"folders"`
	// Unfetched is how many messages the old server lists but did not hand
	// over, twice in a row. They count as not copied, and which they are is
	// not known here.
	Unfetched int `json:"unfetched,omitempty"`
}

// MailNotCopied is a message that stays on the old server. It has no sender
// and no subject. Date is absent when it is not known. Reason is one of
// mailcopy's words for it (too_large, unreadable, refused and others): a
// caller that does not know the word says that the message was not copied.
type MailNotCopied struct {
	Folder string     `json:"folder"`
	Date   *time.Time `json:"date,omitempty"`
	Bytes  uint64     `json:"bytes"`
	Reason string     `json:"reason"`
}

// MailFolderMoved is a folder of the old server whose mail is in the folder
// Here instead of one of its own name, for one of mailcopy's reasons.
type MailFolderMoved struct {
	Folder string `json:"folder"`
	Here   string `json:"here"`
	Reason string `json:"reason"`
}

// ErrMailCopyBusy: another mailbox's mail is being copied on this server.
// Nothing was begun.
var ErrMailCopyBusy = fmt.Errorf("%w: another mailbox is being copied", ErrConflict)

// ErrMailCopyNotReady: the mailbox is none that a move made here to the end,
// or its move was finished (mailfinish.go), so there is no key to add its old
// mail with. Nothing was begun.
var ErrMailCopyNotReady = fmt.Errorf("%w: the mailbox is not one a move finished", ErrConflict)

func validMailCopy(in MailCopyInput) bool {
	return idPattern.MatchString(in.Migration) && in.ExpectedRevision > 0 && validMailboxName(in.Name)
}

func (c MailCopy) valid() bool {
	return slices.Contains([]string{CopyRunning, CopyPaused, CopyStopped, CopyDone}, c.State) &&
		(c.State == CopyStopped) == (c.Problem != "") && (c.Problem == "" || slices.Contains(copyProblems, c.Problem)) &&
		c.Found >= 0 && c.Found <= maxCopiedMessages && c.Copied >= 0 && c.NotCopied >= 0 && c.Left() >= 0 && (c.State != CopyDone || c.Left() == 0) &&
		c.Doubled >= 0 && c.Added >= 0 && (c.UpTo == nil || !c.UpTo.IsZero()) && (!c.Later || c.State != CopyDone || c.UpTo != nil || c.FromFile) && (c.Newest == nil || c.FromFile && !c.Newest.IsZero()) && !c.StartedAt.IsZero() && !c.ChangedAt.Before(c.StartedAt)
}

var copyReasonPattern = regexp.MustCompile(`^[a-z][a-z_]{0,39}$`)

func (r MailCopyReport) valid() bool {
	// A folder's name is the old server's, made fit to be shown.
	shown := func(name string) bool {
		return name != "" && len(name) <= 256 && utf8.ValidString(name) && !slices.ContainsFunc([]rune(name), unicode.IsControl)
	}
	return validMailboxName(r.Name) && r.NotCopied != nil && r.Folders != nil && r.Unfetched >= 0 && len(r.NotCopied) <= maxCopyNotes && len(r.Folders) <= maxCopyNotes &&
		!slices.ContainsFunc(r.NotCopied, func(m MailNotCopied) bool { return !shown(m.Folder) || !copyReasonPattern.MatchString(m.Reason) }) &&
		!slices.ContainsFunc(r.Folders, func(f MailFolderMoved) bool {
			return !shown(f.Folder) || !shown(f.Here) || !copyReasonPattern.MatchString(f.Reason)
		})
}
