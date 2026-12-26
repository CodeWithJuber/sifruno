package hostaccounts

import (
	"fmt"
	"time"
)

// Finishing the move of mailboxes (mailmove.go, mailcopy.go), once the
// domain's new mail arrives here: the keys that can add old mail to them go,
// and with them what this server keeps to copy only what is new. The
// mailboxes, their mail and their passwords stay as they are, and so does
// the report of what was not copied, until the mailbox goes. No old mail can
// be copied into a finished mailbox any more.
//
// A key is a credential of the mailbox. It counts as removed only when the
// mail server says that it does not open anything: an answer that does not
// come leaves the mailbox at FinishBegun, which the page shows, and asking
// again goes on.

const (
	// maxFinish bounds the mailboxes one request finishes.
	maxFinish = 100
	// mailFinishTimeout bounds such a request: a few calls to the mail
	// server on this machine for each.
	mailFinishTimeout = 5 * time.Minute
)

// How far the end of a mailbox's move is, "" when nobody asked for it.
const (
	// FinishBegun: it was asked for and is not over. Nothing is copied any
	// more, but the key may still add mail. Asking again goes on.
	FinishBegun = "begun"
	// FinishDone: the key is gone, and so is what was kept for copying.
	FinishDone = "done"
)

// MailFinishInput finishes the mailboxes Names, each one a move brought
// here. One that is finished already stays so.
type MailFinishInput struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	Names            []string `json:"names"`
}

// The errors of a Finish name the mailbox (MailboxError) once one was begun:
// it is at FinishBegun, and those before it are finished. Without a name
// nothing was begun. That goes for ErrMailCopyBusy too, which names a mailbox
// whose copy began just before and did not end when it was asked to.
// ErrMailMoveStopped names one that this request did not begin: what was
// checked before the first mailbox no longer held when its turn came.
var (
	// ErrMailFinishKey: the mail server did not say that a mailbox's key is
	// gone, or did not take back what the copy taught the spam filter, which
	// needs the key.
	ErrMailFinishKey = fmt.Errorf("%w: a copy key was not removed", ErrUnavailable)
	// ErrMailFinishState: this server cannot read what it keeps for the move,
	// the record of the website's mailboxes or a mailbox's files. Without the
	// file of a key nobody here can ask whether the key is gone. It ends 30
	// days after it was made.
	ErrMailFinishState = fmt.Errorf("%w: what is kept of a mailbox move cannot be read", ErrUnavailable)
)

func validMailFinish(in MailFinishInput) bool {
	if in.ExpectedRevision == 0 || len(in.Names) == 0 || len(in.Names) > maxFinish {
		return false
	}
	seen := map[string]bool{}
	for _, name := range in.Names {
		if !validMailboxName(name) || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}
