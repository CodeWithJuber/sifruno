package hostaccounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"sifruno/internal/mailcopy"
)

// The broker's side of finishing the move of mailboxes (mailfinish.go). It
// asks the old server nothing.
//
// A mailbox goes from "" to FinishBegun to FinishDone in the record. Between
// the two its key is removed at the mail server, and only then the files. A
// broker that is stopped anywhere in between leaves FinishBegun, and asking
// again does every step once more: each does nothing where it was done.

const (
	// mailLastBatchTimeout bounds asking what became of a last batch. The
	// program looks for it for ten seconds.
	mailLastBatchTimeout = time.Minute
	// emptyListing is how rsync lists a mailbox without mail. The program
	// takes no listing without a line.
	emptyListing = "drwxr-xr-x          4,096 2026/01/01 00:00:00 .\n"
)

// finishMailMove finishes the mailboxes one after the other. All that can be
// refused is refused before the first is begun.
func (s *store) finishMailMove(ctx context.Context, id string, in MailFinishInput, actor string) (_ MailMove, err error) {
	defer func() {
		// What goes wrong with a mailbox names it. This came before the first.
		if err == ErrUnavailable {
			err = ErrMailMoveNotStarted
		}
	}()
	if ctx == nil || !idPattern.MatchString(id) || !validMailFinish(in) || !validText(actor, 120) {
		return MailMove{}, ErrInvalid
	}
	if s.copies.runner == nil {
		return MailMove{}, ErrUnavailable
	}
	ctx, cancel := backupContext(ctx, mailFinishTimeout)
	defer cancel()
	known, move, done, err := s.mailFinishing(ctx, id, in.ExpectedRevision, actor)
	if err != nil {
		return MailMove{}, err
	}
	defer func() { done() }()
	for _, name := range in.Names {
		if i := known.index(name); i < 0 || known.Mailboxes[i].State != MovedReady {
			return MailMove{}, ErrMailCopyNotReady
		}
	}
	if l := s.copies.running(); l != nil && l.account == id && slices.Contains(in.Names, l.name) {
		return MailMove{}, ErrMailCopyBusy
	}
	s.mailMoveForgetGone(known, move)
	asked := move // which mailboxes the names are, by their ids
	for n, name := range in.Names {
		was := asked.index(name)
		if was < 0 {
			continue
		}
		if n > 0 {
			// Every other change of email on this server waits for emailMu, so
			// it is let go between two mailboxes. A mutex goes to one that
			// waits the second time at the latest. What was checked may be
			// different after it.
			done()
			if known, move, done, err = s.mailFinishing(ctx, id, in.ExpectedRevision, actor); err != nil {
				logCopy(id, "go on with the next mailbox", err)
				return MailMove{}, &MailboxError{ErrMailMoveStopped, name}
			}
			s.mailMoveForgetGone(known, move)
		}
		i := move.index(name)
		if i < 0 || move.Mailboxes[i].MailID != asked.Mailboxes[was].MailID {
			continue // deleted meanwhile, and its key with it
		}
		if err := s.finishMailbox(ctx, &move, &move.Mailboxes[i]); err != nil {
			return MailMove{}, &MailboxError{err, name}
		}
	}
	return s.mailMoveView(id, move), nil
}

// mailFinishing begins a change of the record (emailChange), with emailMu held
// until done. known is the record, and move is it without the mailboxes that
// are gone. After an error done does nothing.
func (s *store) mailFinishing(ctx context.Context, id string, revision uint64, actor string) (known, move mailMoveRecord, done func(), err error) {
	// Active: the key of a suspended mailbox cannot remove itself.
	r, _, work, done, err := s.emailChange(ctx, id, revision, true, actor)
	if err != nil {
		return known, move, func() {}, err
	}
	_, accounts, err := s.hostedEmail(work, r.Account.Domain)
	if err == nil {
		if move, err = s.mailMoveOf(id, r.Account.Domain); err != nil {
			logCopy(id, "read the record of the moved mailboxes", err)
			err = ErrMailFinishState
		}
	}
	if err != nil {
		done()
		return known, move, func() {}, err
	}
	known = move
	known.Mailboxes = slices.Clone(move.Mailboxes)
	move.live(accounts)
	return known, move, done, nil
}

// mailMoveForgetGone removes what is kept for the mailboxes that known has and
// move has not. The key of a mailbox that is gone went with it. One of the
// same name is another's, and has none of the move's.
func (s *store) mailMoveForgetGone(known, move mailMoveRecord) {
	for _, e := range known.Mailboxes {
		if move.index(e.Name) < 0 {
			s.mailMoveForget(known.AccountID, known.Domain, e.Name)
		}
	}
}

// finishMailbox ends the move of the mailbox e of the record move, with
// emailMu held.
func (s *store) finishMailbox(ctx context.Context, move *mailMoveRecord, e *mailMoveEntry) error {
	if e.Finish == FinishDone {
		return nil
	}
	e.Finish = FinishBegun
	if s.putMailMove(*move) != nil {
		return ErrMailMoveUnsaved
	}
	// From here on no copy begins (copyOf). One that began since this request
	// looked is ended, as in mailMoveForget.
	if !s.copies.end(move.AccountID, e.Name, CopyAsked) {
		return ErrMailCopyBusy
	}
	folder, err := s.copies.files.FindCopy(move.AccountID, e.Name)
	if err != nil {
		logCopy(move.AccountID, "open a mailbox's folder", err)
		return ErrMailFinishState
	}
	if folder != nil {
		defer folder.dir.Close()
		folder.step = s.copies.step
		if err = s.removeCopyKey(ctx, *move, *e, folder); err != nil {
			logCopy(move.AccountID, "remove a copy key", err)
			return err
		}
		if err = s.forgetCopy(move.AccountID, *e, folder); err != nil {
			logCopy(move.AccountID, "remove what was kept for copying", err)
			return err
		}
	}
	e.Finish = FinishDone
	if s.putMailMove(*move) != nil {
		return ErrMailMoveUnsaved
	}
	return nil
}

// finishDisk is the answer to an error of this server's disk.
func finishDisk(err error) error {
	if errors.Is(err, errKeptUnread) {
		return fmt.Errorf("%w: %w", ErrMailFinishState, err)
	}
	return fmt.Errorf("%w: %w", ErrMailMoveUnsaved, err)
}

// removeCopyKey does what still needs the key, and then has it removed.
// Without its file there is nothing to do: either an earlier try removed the
// key, and the file after it, or the key was never kept, and nobody has it. A
// file without a key in it is none of these.
func (s *store) removeCopyKey(ctx context.Context, move mailMoveRecord, e mailMoveEntry, folder *mailCopyFolder) error {
	var key copyKey
	there, err := folder.load("key", &key)
	if err != nil || there && key.Secret == "" {
		return fmt.Errorf("%w: its key: %w", ErrMailFinishState, cmp.Or(err, errKeptUnread))
	}
	if !there {
		return nil
	}
	if err = s.lastBatch(ctx, move, e, folder); err != nil {
		// The mailbox is finished all the same. The messages of the batch
		// stay among those the report does not count as copied.
		logCopy(move.AccountID, "ask what became of the last messages", err)
	}
	address := e.Name + "@" + move.Domain
	switch err = s.unlearn(ctx, folder, address); {
	case err == nil, err == errKeyRefused:
		// A key that is refused here may be gone or only shut out for now.
		// RemoveCopyKey tells the two apart.
		err = s.mail.RemoveCopyKey(ctx, address, key)
	case !errors.Is(err, ErrUnavailable) && !errors.Is(err, ErrEmailOff): // not the mail server's
		return finishDisk(err)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrMailFinishKey, err)
	}
	return nil
}

// lastBatch asks whether the messages arrived that a copy which was cut off
// left without an answer, as the next copy would, so that they are counted.
// The mailbox here has the answer. The old server is not needed for it.
func (s *store) lastBatch(ctx context.Context, move mailMoveRecord, e mailMoveEntry, folder *mailCopyFolder) error {
	if left, err := folder.has(copyIntent); !left || err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, mailLastBatchTimeout)
	defer cancel()
	live := s.copies.begin(ctx, move.AccountID, e.Name)
	if live == nil {
		return ErrMailCopyBusy // another website's
	}
	defer s.copyEnded(live, false)
	books, err := s.mailCopyBooksOf(move.AccountID, e)
	if books == nil || err != nil {
		return err
	}
	_, pending, err := folder.settle()
	if pending == nil || err != nil {
		return err
	}
	c := &copying{store: s, live: live, domain: move.Domain, box: e, folder: folder, books: *books, listBytes: int64(len(emptyListing))}
	defer folder.clear()
	// One that an earlier broker left could still add.
	if err = errors.Join(s.copies.runner.Stop(ctx), folder.openStage()); err != nil {
		return err
	}
	list, err := folder.staged(mailcopy.ListFile)
	if err != nil {
		return err
	}
	_, err = io.WriteString(list, emptyListing)
	if err = errors.Join(err, list.Close(), c.emptyRound()); err != nil {
		return err
	}
	if _, err = c.add(0, pending); err == nil {
		s.copies.saved(live, true)
	}
	return err
}

// forgetCopy keeps the report of the copy, with all that is counted in it,
// and removes everything else.
func (s *store) forgetCopy(id string, e mailMoveEntry, folder *mailCopyFolder) error {
	books, err := s.mailCopyBooksOf(id, e)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrMailFinishState, err)
	}
	if books != nil {
		err = folder.save(copyBooks, books)
	}
	if err == nil {
		err = folder.keepReport()
	}
	if err != nil {
		return finishDisk(err)
	}
	return nil
}
