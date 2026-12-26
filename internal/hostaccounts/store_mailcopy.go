package hostaccounts

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"sifruno/internal/cpsource"
	"sifruno/internal/mailcopy"
)

// The broker's side of copying a mailbox's old mail (mailcopy.go). A copy
// goes in passes: list the old mailbox, then in rounds choose what is not
// here yet, fetch it into the stage, and add it to the mailbox. It is done
// when a listing made after the last round brings nothing more.
//
// The broker opens no message and no name from the old server: that is what
// the program sifruno-mailcopy is for (internal/mailcopy). What the broker
// writes down is in mailCopyFolder.
//
// While mail is copied the broker holds none of the store's locks. Whoever
// suspends or deletes the account, deletes the mailbox or turns email off
// ends the copy (mailCopies.end) and may hold them, so a copy takes none but
// one: migrateMu, for a moment, when a copy from a backup file fails
// (migrationEnded). Whoever ends a copy and waits for it must not hold that.

const (
	// mailCopyAddress is where the mail server takes messages.
	mailCopyAddress = "127.0.0.1:993"
	// maxCopyPasses bounds the listings of one request: a mailbox that gets
	// new mail all the time pauses instead of being copied for ever.
	maxCopyPasses = 5
	// mailCopyGrace is how long a copy that was asked to stop has for the
	// messages on their way, before the program is ended.
	mailCopyGrace = 6 * time.Second
	// mailCopyEndTimeout is how long a change that ends a copy waits for it.
	mailCopyEndTimeout = 10 * time.Second
	// mailCopyChooseTimeout bounds one look at a listing.
	mailCopyChooseTimeout = 5 * time.Minute
	// mailCopyTidyTimeout bounds removing the training samples.
	mailCopyTidyTimeout = 10 * time.Second
)

// mailCopyBusyRead is how long a read waits for the mail server while mail is
// copied, which may keep it busy.
const mailCopyBusyRead = 500 * time.Millisecond

// copyStops says which Problem the page shows for each reason of the program
// sifruno-mailcopy to end early. CopyFailed is for what only a fault in our
// own code or a broken server explains; the log has the program's word.
var copyStops = map[string]string{
	mailcopy.Asked:            CopyAsked,
	mailcopy.MailboxFull:      CopyMailboxFull,
	mailcopy.KeyRefused:       CopyNoKey,
	mailcopy.CertificateEnded: CopyCertificate,
	mailcopy.CertificateWrong: CopyCertificate,
	mailcopy.NoConnection:     CopyMailServer,
	mailcopy.ServerBusy:       CopyMailServer,
	mailcopy.ServerRefuses:    CopyMailRefused,
	mailcopy.NoFolder:         CopyMailRefused,
	mailcopy.ServerUnknown:    CopyFailed,
	mailcopy.ListTooLong:      CopyTooMany,
	mailcopy.KeptTooLong:      CopyTooMany,
	mailcopy.ListUnreadable:   CopyFailed,
	mailcopy.RoundUnreadable:  CopyFailed,
}

// mailCopies is the copying of old mail on this server.
type mailCopies struct {
	files   mailMoveDir
	runner  mailCopyRunner // nil: off; the broker always sets it
	address string
	time    time.Duration           // MailCopyTime, or shorter in a test
	step    func(name string) error // mailCopyFolder.step

	mu   sync.Mutex
	live *liveCopy
	// lost is the last copy whose end is not on the disk, because the disk
	// did not take it.
	lost *liveCopy
	// skipped says that the follower left something because a copy ran.
	skipped bool
}

// liveCopy is the one copy that runs, or tidying up after one.
type liveCopy struct {
	account, name string
	ctx           context.Context // ends when the copy is to end at once
	cancel        context.CancelCauseFunc
	asked         chan struct{} // closed when it is to end after its batch
	ended         chan struct{}

	mu    sync.Mutex
	books *mailCopyBooks // nil until it began
}

// copyStop is a Problem as the error, or the cause, that ends a copy.
type copyStop string

func (p copyStop) Error() string { return "the copy stops: " + string(p) }

// errCopyPause: the request's time is over.
var errCopyPause = errors.New("the time of this request is over")

// begin takes the one place for a copy on this server.
func (c *mailCopies) begin(ctx context.Context, id, name string) *liveCopy {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live != nil {
		return nil
	}
	l := &liveCopy{account: id, name: name, asked: make(chan struct{}), ended: make(chan struct{})}
	l.ctx, l.cancel = context.WithCancelCause(ctx)
	c.live = l
	return l
}

// saved notes whether the end of the copy is on the disk.
func (c *mailCopies) saved(l *liveCopy, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !ok {
		c.lost = l
	} else if c.lost != nil && c.lost.account == l.account && c.lost.name == l.name {
		c.lost = nil
	}
}

// finish gives the place free. It says whether the follower waits for it.
func (c *mailCopies) finish(l *liveCopy) (skipped bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.live, skipped, c.skipped = nil, c.skipped, false
	l.cancel(nil)
	close(l.ended)
	return skipped
}

func (c *mailCopies) running() *liveCopy {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.live
}

// ask has the account's copy end after the batch in the air, or after
// mailCopyGrace. It answers nil when none runs.
func (c *mailCopies) ask(id string) *liveCopy {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live == nil || c.live.account != id {
		return nil
	}
	l := c.live
	select {
	case <-l.asked:
	default:
		close(l.asked)
		time.AfterFunc(mailCopyGrace, func() { l.cancel(copyStop(CopyAsked)) })
	}
	return l
}

// end ends a copy at once, for problem, and waits until it has: that of the
// mailbox name, with "" any of the account's, and with id "" any at all. It
// says whether none of these runs any more.
func (c *mailCopies) end(id, name, problem string) bool {
	l := c.running()
	if l == nil || id != "" && l.account != id || name != "" && l.name != name {
		return true
	}
	l.cancel(copyStop(problem))
	select {
	case <-l.ended:
		return true
	case <-time.After(mailCopyEndTimeout):
		logCopy(l.account, "end the copy for "+problem, errCopyRuns)
		return false
	}
}

// view is how far the copy is, for a mailbox whose id is mailID.
func (l *liveCopy) view(mailID string) *mailCopyBooks {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.books == nil || l.books.MailID != mailID {
		return nil
	}
	b := l.books.clone()
	return &b
}

func (b mailCopyBooks) clone() mailCopyBooks {
	b.NotCopied, b.Folders = slices.Clone(b.NotCopied), slices.Clone(b.Folders)
	return b
}

// logCopy says in the log why a copy went wrong. No error that comes here
// has a name, an address or a word of the mail.
func logCopy(account, step string, cause error) {
	recoveryLogMu.Lock()
	defer recoveryLogMu.Unlock()
	fmt.Fprintf(recoveryLog, "sifruno broker: mail copy: account=%s step=%q error=%q\n", account, step, cause.Error())
}

// ---- Reading ----------------------------------------------------------------

// mailCopyBooksOf reads how far the copy of a mailbox is, nil when its mail
// was never copied.
func (s *store) mailCopyBooksOf(id string, e mailMoveEntry) (*mailCopyBooks, error) {
	s.copies.mu.Lock()
	live, lost := s.copies.live, s.copies.lost
	s.copies.mu.Unlock()
	for _, l := range []*liveCopy{live, lost} {
		if l != nil && l.account == id && l.name == e.Name {
			if b := l.view(e.MailID); b != nil {
				return b, nil
			}
		}
	}
	folder, err := s.copies.files.FindCopy(id, e.Name)
	if folder == nil || err != nil {
		return nil, err
	}
	defer folder.dir.Close()
	b, ok, err := folder.books()
	if !ok || err != nil || b.MailID != e.MailID {
		return nil, err
	}
	b.interrupted()
	return &b, nil
}

// interrupted puts right a state that a broker which stopped left: no copy
// runs, whatever the disk says.
func (b *mailCopyBooks) interrupted() {
	if b.Copy.State == CopyRunning {
		b.Copy.State, b.Copy.Problem = CopyStopped, CopyInterrupted
	}
}

// mailMoveView is the record as MailMove answers it, with the copies.
func (s *store) mailMoveView(id string, r mailMoveRecord) MailMove {
	out := r.view()
	for i, e := range r.Mailboxes {
		if e.State != MovedReady || s.copies.runner == nil {
			continue
		}
		b, err := s.mailCopyBooksOf(id, e)
		if err != nil {
			logCopy(id, "read how far a copy is", err)
		} else if b != nil {
			out.Mailboxes[i].Copy = &b.Copy
		}
		if e.Finish == "" {
			out.Mailboxes[i].CopyUntil = s.mailCopyUntil(id, e.Name)
		}
	}
	return out
}

// mailCopyUntil is when the mailbox's copy key ends, nil when that is not
// known.
func (s *store) mailCopyUntil(id, name string) *time.Time {
	folder, err := s.copies.files.FindCopy(id, name)
	if folder == nil || err != nil {
		return nil
	}
	defer folder.dir.Close()
	key, err := folder.key()
	if err != nil || key.Until.IsZero() {
		return nil
	}
	return &key.Until
}

func (s *store) mailCopyRuns() bool { return s.copies.running() != nil }

func (s *store) mailCopyReport(ctx context.Context, id, name string) (MailCopyReport, error) {
	if ctx == nil || !validMailboxName(name) {
		return MailCopyReport{}, ErrInvalid
	}
	if s.copies.runner == nil {
		return MailCopyReport{}, ErrUnavailable
	}
	r, _, err := s.dnsAccount(ctx, id, 0, false, false)
	if err != nil {
		return MailCopyReport{}, err
	}
	move, err := s.mailMoveOf(id, r.Account.Domain)
	if err != nil {
		return MailCopyReport{}, ErrUnavailable
	}
	i := move.index(name)
	if i < 0 {
		return MailCopyReport{}, ErrNotFound
	}
	b, err := s.mailCopyBooksOf(id, move.Mailboxes[i])
	if err != nil {
		return MailCopyReport{}, ErrUnavailable
	}
	out := MailCopyReport{Name: name, NotCopied: []MailNotCopied{}, Folders: []MailFolderMoved{}}
	if b != nil {
		for _, n := range slices.Concat(b.NotCopied, b.Earlier.NotCopied) {
			if len(out.NotCopied) < maxCopyNotes {
				out.NotCopied = append(out.NotCopied, n.MailNotCopied)
			}
		}
		out.Folders, out.Unfetched = append(out.Folders, b.Folders...), b.Unfetched+b.Earlier.Unfetched
	}
	return out, nil
}

// ---- Stopping ---------------------------------------------------------------

func (s *store) stopMailCopy(ctx context.Context, id, actor string) (MailMove, error) {
	if ctx == nil || !idPattern.MatchString(id) || !validText(actor, 120) {
		return MailMove{}, ErrInvalid
	}
	if s.copies.runner == nil {
		return MailMove{}, ErrUnavailable
	}
	if l := s.copies.ask(id); l != nil {
		select {
		case <-l.ended:
		case <-ctx.Done():
		case <-time.After(mailCopyStopTimeout):
		}
	}
	return s.mailMove(ctx, id)
}

// ---- After a broker that stopped --------------------------------------------

// mailCopiesAtStart ends what an earlier broker left running, empties every
// stage and says of the copies that were cut off that they were.
func (s *store) mailCopiesAtStart(ctx context.Context) error {
	err := s.copies.runner.Stop(ctx)
	all, e := s.copies.files.Copies()
	err = errors.Join(err, e)
	for _, one := range all {
		folder, e := s.copies.files.FindCopy(one[0], one[1])
		if e != nil || folder == nil {
			err = errors.Join(err, e)
			continue
		}
		err = errors.Join(err, folder.clear(), folder.dir.Close())
	}
	return err
}

// mailCopyFollow takes back what the account's copies taught the spam filter
// where they could not do it themselves (emailFollower). While a copy runs it
// leaves that for later.
func (s *store) mailCopyFollow(ctx context.Context, id string) error {
	if s.copies.runner == nil {
		return nil
	}
	r, _, err := s.dnsAccount(ctx, id, 0, false, false)
	if err != nil {
		return nil
	}
	move, err := s.mailMoveOf(id, r.Account.Domain)
	if err != nil {
		return err
	}
	for _, e := range move.Mailboxes {
		folder, one := s.copies.files.FindCopy(id, e.Name)
		if folder == nil {
			err = errors.Join(err, one)
			continue
		}
		one = func() error {
			defer folder.dir.Close()
			if left, err := folder.has(copySamples); !left || err != nil {
				return err
			}
			l := s.copies.begin(ctx, id, e.Name)
			if l == nil {
				s.copies.mu.Lock()
				s.copies.skipped = true
				s.copies.mu.Unlock()
				return nil
			}
			defer s.copies.finish(l)
			err := s.unlearn(ctx, folder, e.Name+"@"+r.Account.Domain)
			if err == errKeyRefused {
				// The account is suspended, or the key has ended.
				return nil
			}
			return err
		}()
		err = errors.Join(err, one)
	}
	return err
}

// unlearn removes the training samples that the mailbox got since the copy
// noted those it had.
func (s *store) unlearn(ctx context.Context, folder *mailCopyFolder, address string) error {
	var samples mailCopySamples
	there, err := folder.load(copySamples, &samples)
	if errors.Is(err, ErrUnavailable) {
		// Without the list of before nobody can tell which are the copy's.
		return folder.remove(copySamples)
	}
	if !there || err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mailCopyTidyTimeout)
	defer cancel()
	key, err := folder.key()
	if err != nil {
		return err
	}
	if key.Secret == "" {
		return errKeyRefused
	}
	now, err := s.mail.TrainingSamples(ctx, address, key)
	if err != nil {
		return err
	}
	before := make(map[string]bool, len(samples.Before))
	for _, id := range samples.Before {
		before[id] = true
	}
	now = slices.DeleteFunc(now, func(id string) bool { return before[id] })
	if err = s.mail.ForgetTrainingSamples(ctx, address, key, now); err != nil {
		return err
	}
	return folder.remove(copySamples)
}

// ---- Copying ----------------------------------------------------------------

func (s *store) copyMail(ctx context.Context, id string, in MailCopyInput, actor string) (MailMove, error) {
	if ctx == nil || !validMailCopy(in) || !validText(actor, 120) {
		return MailMove{}, ErrInvalid
	}
	if s.copies.runner == nil {
		return MailMove{}, ErrUnavailable
	}
	ctx, cancel := backupContext(ctx, mailCopyTimeout)
	defer cancel()
	// Whoever deletes the mailbox removes it from the record, and then ends
	// its copy (mailMoveForget). Since this one reads the record only once it
	// can be ended, none goes on after a delete.
	live := s.copies.begin(ctx, id, in.Name)
	if live == nil {
		return MailMove{}, ErrMailCopyBusy
	}
	c, move, err := s.copyOf(live, in)
	if err != nil {
		s.copyEnded(live, false)
		if errors.As(context.Cause(live.ctx), new(copyStop)) {
			err = ErrMailCopyNotReady // or not any more
		}
		return MailMove{}, err
	}
	c.actor = actor
	c.pause = time.Now().Add(s.copies.time)
	c.run()

	out, err := s.mailMove(ctx, id)
	if err != nil {
		out = move.view()
	}
	// The answer says how the copy ended also when the mailbox went.
	copied := c.box.view()
	copied.Copy = &c.books.Copy
	n := slices.IndexFunc(out.Mailboxes, func(b MovedMailbox) bool { return b.Name == in.Name })
	if n < 0 {
		out.Mailboxes = append(out.Mailboxes, copied)
	} else {
		copied.CopyUntil, copied.Finish = out.Mailboxes[n].CopyUntil, out.Mailboxes[n].Finish
		out.Mailboxes[n] = copied
	}
	return out, nil
}

// copyOf is the copy that in asks for, and the record it is in.
func (s *store) copyOf(live *liveCopy, in MailCopyInput) (*copying, mailMoveRecord, error) {
	var none mailMoveRecord
	r, m, err := s.mailMoveReady(live.ctx, live.account, in.ExpectedRevision)
	if err != nil {
		return nil, none, err
	}
	move, err := s.mailMoveOf(live.account, r.Account.Domain)
	if err != nil {
		return nil, none, ErrUnavailable
	}
	move.live(m.accounts)
	i := move.index(in.Name)
	if i < 0 || move.Mailboxes[i].State != MovedReady || move.Mailboxes[i].Finish != "" {
		return nil, none, ErrMailCopyNotReady
	}
	old, err := s.mailMigration(in.Migration, r.Account.Domain)
	if err != nil {
		return nil, none, err
	}
	var file *mailFile
	if old.Via == ViaMailFile {
		read, err := s.migrate.ReadMailFile(old)
		if err != nil {
			return nil, none, err
		}
		file = &read
	}
	return &copying{store: s, live: live, domain: r.Account.Domain, box: move.Mailboxes[i], migration: old, file: file, user: move.SourceUser, home: move.SourceHome}, move, nil
}

// copyEnded gives the place free, and wakes the follower when it left
// something for later or when the copy did.
func (s *store) copyEnded(l *liveCopy, left bool) {
	if skipped := s.copies.finish(l); (left || skipped) && s.emailWake != nil {
		s.emailWake()
	}
}

// copying is one request's copy of one mailbox. It is mailcopy.Disk for its
// runs of "add".
type copying struct {
	store     *store
	live      *liveCopy
	domain    string
	box       mailMoveEntry
	actor     string
	migration migrationRecord
	file      *mailFile // of a backup file, nil for a server
	user      string    // the old account and its home as the mailbox came along
	home      string
	old       oldMailbox
	folder    *mailCopyFolder
	pause     time.Time // when this request's time is over

	// books are as live.books, which a GET reads while they change here.
	books     mailCopyBooks
	asked     time.Time // when the last listing was asked for
	before    time.Time // and the one before it
	listBytes int64
	whole     bool     // nothing moved on the old server while it listed
	missed    []string // the IDs of the first messages that it listed and did not hand over
	learned   bool     // the training samples from before are noted
}

func (c *copying) address() string { return c.box.Name + "@" + c.domain }

// run copies, and leaves how it ended in the books.
func (c *copying) run() {
	now := time.Now().UTC()
	c.books = mailCopyBooks{MailID: c.box.MailID, Actor: c.actor, Copy: MailCopy{State: CopyRunning, LastFromFile: c.file != nil, StartedAt: now, ChangedAt: now}}
	err := c.open()
	if err == nil {
		err = c.passes()
	}
	state, problem := c.how(err)
	end := func(b *mailCopyBooks) {
		b.Copy.State, b.Copy.Problem = state, problem
		if state == CopyDone {
			// What the old server lists and twice did not hand over.
			b.Unfetched = b.Copy.Left()
			b.Copy.NotCopied += b.Unfetched
			b.Missed = c.missed[:min(len(c.missed), b.Unfetched, maxCopyNotes)]
			b.Copy.FromFile, b.Copy.Newest = c.file != nil, c.newest()
			if c.file == nil {
				// passes ends with two listings at the least. A backup file says
				// nothing of the mail that came after it was made.
				b.Copy.UpTo = new(c.before)
			}
		}
	}
	saved, left := false, false
	if c.folder != nil {
		err = c.save(end)
		if saved = err == nil; !saved {
			logCopy(c.live.account, "write how the copy ended", err)
			if state != CopyStopped {
				state, problem = CopyStopped, CopyUnsaved
			}
		}
		if err = c.folder.clear(); err != nil {
			logCopy(c.live.account, "empty the stage", err)
		}
		left, _ = c.folder.has(copySamples)
		c.folder.dir.Close()
	}
	if !saved {
		c.show(end)
	}
	c.store.copies.saved(c.live, saved)
	c.store.copyEnded(c.live, left)
}

// how says what ended the copy: what ended it from outside before what went
// wrong because of that.
func (c *copying) how(err error) (state, problem string) {
	var stop copyStop
	var program *mailcopy.Stop
	var old *MigrationError
	switch {
	case err == nil:
		return CopyDone, ""
	case errors.As(context.Cause(c.live.ctx), &stop):
		return CopyStopped, string(stop)
	case c.wasAsked():
		return CopyStopped, CopyAsked
	case errors.Is(err, errCopyPause), c.live.ctx.Err() != nil:
		return CopyPaused, ""
	case errors.As(err, &stop):
		return CopyStopped, string(stop)
	case errors.As(err, &program) && program.Reason == mailcopy.Asked:
		// The time was over between two batches (Stopped).
		return CopyPaused, ""
	case errors.As(err, &program):
		problem = copyStops[program.Reason]
		if problem == "" {
			problem = CopyFailed
		}
		if problem == CopyFailed {
			logCopy(c.live.account, "copy", program)
		}
		// The mailbox may have gone, or been shut, just then.
		if errors.As(c.still(), &stop) {
			problem = string(stop)
		}
		return CopyStopped, problem
	case c.file == nil && (errors.As(err, &old) || errors.Is(err, errMailTime)):
		return CopyStopped, c.lostOld()
	case errors.Is(err, errMailTooLong):
		return CopyStopped, CopyTooMany
	case errors.Is(err, errMailRoom):
		return CopyStopped, CopyDiskFull
	case time.Now().After(c.pause) && (errors.Is(err, mailcopy.ErrEnded) || errors.Is(err, context.DeadlineExceeded)):
		return CopyPaused, ""
	}
	if errors.Is(err, ErrUnavailable) && c.migrationEnded() {
		// Its key and folder went with it.
		return CopyStopped, CopyConnectionEnded
	}
	logCopy(c.live.account, "copy", err)
	return CopyStopped, CopyFailed
}

func (c *copying) migrationEnded() bool {
	if c.file != nil {
		// What was unpacked goes before the record of it does, with
		// migrateMu held for so long.
		c.store.migrateMu.Lock()
		defer c.store.migrateMu.Unlock()
	}
	_, err := c.store.migration(c.migration.ID, false)
	return errors.Is(err, ErrNotFound)
}

func (c *copying) lostOld() string {
	if c.migrationEnded() {
		return CopyConnectionEnded
	}
	return CopyOldServer
}

func (c *copying) wasAsked() bool {
	select {
	case <-c.live.asked:
		return true
	default:
		return false
	}
}

// until is a context that ends when the copy is to end, also softly: for
// what can be cut off anywhere.
func (c *copying) until() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(c.live.ctx)
	go func() {
		select {
		case <-c.live.asked:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// goOn says whether the copy may begin another step.
func (c *copying) goOn() error {
	if c.live.ctx.Err() != nil || c.wasAsked() || time.Until(c.pause) < c.reserve()*7/6 {
		return errCopyPause
	}
	return nil
}

// reserve is what a round's fetch leaves of the time to add what it brought.
func (c *copying) reserve() time.Duration { return c.store.copies.time / 7 }

// ---- The books ----

// show changes the books as a GET sees them.
func (c *copying) show(change func(*mailCopyBooks)) {
	b := c.books.clone()
	change(&b)
	b.Copy.ChangedAt = time.Now().UTC()
	if b.Copy.ChangedAt.Before(b.Copy.StartedAt) {
		b.Copy.ChangedAt = b.Copy.StartedAt // the clock was set back
	}
	c.books = b
	shown := b.clone()
	c.live.mu.Lock()
	c.live.books = &shown
	c.live.mu.Unlock()
}

// save changes the books on the disk and shows them.
func (c *copying) save(change func(*mailCopyBooks)) error {
	b := c.books
	c.show(change)
	if err := c.folder.save(copyBooks, c.books); err != nil {
		c.books = b
		return err
	}
	return nil
}

// kept turns the error of a write into the copy's problem.
func (c *copying) kept(step string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.ENOSPC), errors.Is(err, unix.EDQUOT):
		return copyStop(CopyDiskFull)
	}
	logCopy(c.live.account, step, err)
	return copyStop(CopyUnsaved)
}

// open reads what earlier copies of this mailbox left, settles it, and
// finds the mailbox on the old server.
func (c *copying) open() (err error) {
	if c.folder, err = c.store.copies.files.FindCopy(c.live.account, c.box.Name); err != nil {
		return c.kept("open the mailbox's folder", err)
	}
	if c.folder == nil {
		return copyStop(CopyNoKey) // which it always holds
	}
	c.folder.step = c.store.copies.step
	books, ok, err := c.folder.books()
	if err != nil {
		return c.kept("read the books", err)
	}
	if !ok || books.MailID != c.box.MailID {
		// The kept list without its books, or of another mailbox that had
		// this name: a message too many is less than one lost.
		if err = c.folder.forget(); err != nil {
			return c.kept("remove the books of another mailbox", err)
		}
		books = c.books
	}
	books.Actor, books.Copy.LastFromFile = c.actor, c.file != nil
	if books.Copy.State == CopyDone {
		// From here on, so also when this copy cannot write that it began and
		// ends as CopyStopped, which the next one goes on from.
		books.Copy.Added, books.Copy.Later = 0, true
	}
	c.books = books
	size, _, err := c.folder.settle()
	if err != nil {
		return c.kept("settle the kept list", err)
	}
	if err = c.save(func(b *mailCopyBooks) {
		b.KeptBytes, b.Copy.State, b.Copy.Problem = size, CopyRunning, ""
		if !b.Copy.Later && b.Copy.UpTo == nil {
			// None was done before, so this one says nothing wrong of what is here.
			b.Copy.FromFile, b.Copy.Newest = c.file != nil, c.newest()
		}
	}); err != nil {
		return c.kept("write the books", err)
	}
	if err = c.still(); err != nil {
		return err
	}
	// One that an earlier broker or a stuck systemd left could still add.
	if err = c.store.copies.runner.Stop(c.live.ctx); err != nil {
		return err
	}
	if err = c.unlearn(); err != nil {
		return err
	}
	return c.source()
}

// newest is the date of the newest message that the backup file has of the
// mailbox, nil for a copy over a connection.
func (c *copying) newest() *time.Time {
	if c.file == nil {
		return nil
	}
	return newest(c.file.box(c.box.Name))
}

// ---- What is checked again and again ----

// still says why the copy may not go on: the account and the mailbox can
// change while it runs. The mailbox is known by its id: another one of the
// same name is another person's.
func (c *copying) still() error {
	accounts, err := c.store.records()
	if err != nil {
		return copyStop(CopyFailed)
	}
	i := slices.IndexFunc(accounts, func(r record) bool { return r.Account.ID == c.live.account })
	if i < 0 || accounts[i].Account.State != "active" || accounts[i].Account.Domain != c.domain {
		return copyStop(CopyEmailOff)
	}
	ctx, cancel := context.WithTimeout(c.live.ctx, stalwartTimeout)
	defer cancel()
	_, boxes, err := c.store.hostedEmail(ctx, c.domain)
	switch {
	case errors.Is(err, ErrEmailOff), errors.Is(err, ErrEmailNotHosted):
		return copyStop(CopyEmailOff)
	case err != nil:
		return copyStop(CopyMailServer)
	}
	i = slices.IndexFunc(boxes, func(a stalwartAccount) bool { return a.ID == c.box.MailID && a.Name == c.box.Name })
	switch {
	case i < 0:
		return copyStop(CopyMailboxGone)
	case boxes[i].Suspended:
		return copyStop(CopyEmailOff)
	}
	return nil
}

// source finds the mailbox on the old server and the form it is kept in. Over
// SSH cPanel is asked again whose the domain is. With the WHM login nobody is
// asked: what WHM said when the mailbox was brought, or at the last look since,
// has to do, and leads to this domain's mail or to none.
func (c *copying) source() error {
	if c.file != nil {
		box := c.file.box(c.box.Name)
		return c.found(oldMailbox{user: c.file.User, home: c.file.Home, domain: c.domain, name: box.Name}, box.Maildir, box.Mdbox)
	}
	ctx, cancel := c.until()
	defer cancel()
	ctx, stop := context.WithTimeout(ctx, mailMoveSourceTimeout)
	defer stop()
	user, home := c.user, c.home
	if c.migration.Via != ViaWHM {
		var err error
		user, home, err = c.store.oldOwner(ctx, c.migration, c.domain, nil)
		if errors.Is(err, cpsource.ErrNoDomain) {
			return copyStop(CopyOldMailbox)
		}
		if err != nil {
			return oldTrouble(err)
		}
	} else if home == "" {
		// Brought before the home was kept: the next look finds it.
		return copyStop(CopyOldMailbox)
	}
	command, err := cpsource.MailFormsCommand(user, home, c.domain)
	if err != nil {
		return oldTrouble(err)
	}
	raw, _, err := c.store.oldMailFile(ctx, c.migration, command)
	if err != nil {
		return oldTrouble(err)
	}
	maildir, mdbox := cpsource.ParseMailForms(raw, home, c.domain)
	return c.found(oldMailbox{user: user, home: home, domain: c.domain, name: c.box.Name}, maildir[c.box.Name], mdbox[c.box.Name])
}

func (c *copying) found(old oldMailbox, maildir, mdbox bool) error {
	switch {
	case maildir && mdbox:
		return copyStop(CopyBothForms)
	case mdbox:
		return copyStop(CopyMdbox)
	case !maildir:
		return copyStop(CopyOldMailbox)
	}
	c.old = old
	return nil
}

// oldTrouble is an error of the old server also when only the time ran out.
func oldTrouble(err error) error {
	var known *MigrationError
	if errors.As(err, &known) {
		return err
	}
	return errMailTime
}

// server is the mail server, with the key and the certificate it has now.
func (c *copying) server() (mailcopy.Server, error) {
	key, err := c.folder.key()
	if err != nil {
		return mailcopy.Server{}, c.kept("read the copy key", err)
	}
	if key.Secret == "" {
		return mailcopy.Server{}, copyStop(CopyNoKey)
	}
	// It is loaded first when the mail server did not take the last change.
	in, err := c.store.mailCertificate(c.live.ctx)
	if err != nil || !in.Available {
		return mailcopy.Server{}, copyStop(CopyCertificate)
	}
	raw, err := c.store.mailTLS.system.Read()
	defer clear(raw)
	if err != nil {
		return mailcopy.Server{}, copyStop(CopyCertificate)
	}
	leaf, err := mailcopy.Certificate(raw)
	if err != nil {
		return mailcopy.Server{}, copyStop(CopyCertificate)
	}
	return mailcopy.Server{Address: c.store.copies.address, Host: in.Host, User: c.address(), Key: key.Secret, Certificate: leaf}, nil
}

// ---- Passes and rounds ----

// passes copies until a listing brings nothing new. It is never the first
// one: a message that is opened or gets a flag while rsync reads the folders
// moves, and can be missed without a word. The next listing has it. In a backup
// file nothing moves: one listing is enough when all that it names came.
func (c *copying) passes() error {
	idle := 0
	for n := range maxCopyPasses {
		took, missing, err := c.pass()
		if err != nil || c.file != nil && missing == 0 {
			return err
		}
		if took > 0 {
			idle = 0
			continue
		}
		// A message that is listed and not handed over, or gone when rsync
		// came to it, may be on the move too. After two listings it is not.
		if idle++; idle == 2 || n > 0 && missing == 0 && c.whole {
			return nil
		}
	}
	return errCopyPause
}

// pass brings what one listing of the old mailbox has and this one has not.
func (c *copying) pass() (took, missing int, err error) {
	c.missed = nil
	if err = c.goOn(); err != nil {
		return 0, 0, err
	}
	if err = c.list(); err != nil {
		return 0, 0, err
	}
	// A batch an earlier run left without an answer comes first: whether it
	// arrived decides what there is to choose.
	_, pending, err := c.folder.intent()
	if err != nil {
		return 0, 0, c.kept("read the intent", err)
	}
	if pending != nil {
		if err = c.emptyRound(); err != nil {
			return 0, 0, err
		}
		if _, err = c.add(0, pending); err != nil {
			return 0, 0, err
		}
	}
	// A backup file that lacks a message says nothing of it. What a server
	// lists is all that there is.
	after, first, earlier := mailcopy.Place{}, true, mailCopyEarlier{}
	if c.file != nil {
		earlier = c.books.before(c.migration.ID)
	}
	for {
		chosen, notes, err := c.choose(after, earlier.ids())
		if err != nil {
			return took, missing, err
		}
		if first {
			if err = c.count(chosen, notes, earlier); err != nil {
				return took, missing, err
			}
			first, earlier = false, mailCopyEarlier{}
		}
		if chosen.Messages == 0 {
			return took, missing, nil
		}
		if err = c.goOn(); err != nil {
			return took, missing, err
		}
		added, err := c.round(chosen)
		took += added.Copied + added.Moved
		missing += added.Missing
		if len(c.missed) < maxCopyNotes {
			c.missed = append(c.missed, added.Missed...)
		}
		if err != nil {
			return took, missing, err
		}
		if chosen.Left == 0 {
			return took, missing, nil
		}
		after = chosen.Next
	}
}

// list has rsync write the list of the old mailbox into a new stage.
func (c *copying) list() error {
	if err := c.folder.openStage(); err != nil {
		return c.kept("make the stage", err)
	}
	list, err := c.folder.staged(mailcopy.ListFile)
	if err != nil {
		return c.kept("make the stage", err)
	}
	defer list.Close()
	ctx, cancel := c.until()
	defer cancel()
	limit := min(mailListTimeout, max(time.Until(c.pause), time.Second))
	c.before, c.asked = c.asked, time.Now().UTC()
	if c.whole, err = c.store.migrate.ListMail(ctx, c.migration, c.old, list, c.folder.stage(), limit); err != nil {
		return c.tooSlow(err, limit)
	}
	info, err := list.Stat()
	if err != nil {
		return c.kept("read the list's size", err)
	}
	c.listBytes = info.Size()
	return nil
}

// tooSlow is the error of the old server that took longer than limit. When
// that was short, because the request's time is nearly over, the next request
// gives it more.
func (c *copying) tooSlow(err error, limit time.Duration) error {
	if errors.Is(err, errMailTime) && limit < c.store.copies.time/4 {
		return errCopyPause
	}
	return err
}

// choose picks the next round into the stage. earlier are the IDs of messages
// that another source could not deliver.
func (c *copying) choose(after mailcopy.Place, earlier []string) (chosen mailcopy.Chosen, notes []mailCopyNote, err error) {
	file, err := c.folder.staged(mailcopy.RoundFile)
	if err != nil {
		return chosen, nil, c.kept("write the round", err)
	}
	defer file.Close()
	round := bufio.NewWriter(file)
	ctx, cancel := c.until()
	defer cancel()
	err = c.store.copies.runner.Run(ctx, c.folder.stage(), c.limit(mailCopyChooseTimeout), func(in io.WriteCloser, out io.Reader) error {
		run := mailcopy.ChooseRun{ListBytes: c.listBytes, KeptBytes: c.books.KeptBytes, After: after, Earlier: earlier}
		var err error
		chosen, err = mailcopy.Choose(in, out, run, round, func(n mailcopy.NotCopied) error {
			notes = append(notes, copyNote(n))
			return nil
		})
		return err
	})
	if err == nil {
		err = c.kept("write the round", round.Flush())
	}
	return chosen, notes, err
}

// limit is how long a run of the program may take, most at the most: a
// little longer than this request, whose last batch needs its answer.
func (c *copying) limit(most time.Duration) time.Duration {
	return min(most, max(time.Until(c.pause), 0)+2*time.Minute)
}

func (c *copying) emptyRound() error {
	file, err := c.folder.staged(mailcopy.RoundFile)
	if err == nil {
		err = file.Close()
	}
	return c.kept("write the round", err)
}

// count begins the counts anew from what a listing says, and from what of
// earlier it leaves open.
func (c *copying) count(chosen mailcopy.Chosen, notes []mailCopyNote, earlier mailCopyEarlier) error {
	unfit := 0
	for _, n := range chosen.Unfit {
		unfit += n
	}
	if c.books.Source != c.migration.ID {
		// Those that no list names: as many as this source has of them too can
		// be the same ones.
		earlier.More = max(0, earlier.More-(unfit-len(notes)))
	}
	earlier = earlier.left(chosen.Apart, notes)
	more := min(earlier.count(), maxCopiedMessages-chosen.Total)
	return c.kept("write the books", c.save(func(b *mailCopyBooks) {
		b.Copy.Found, b.Copy.Copied, b.Copy.NotCopied = chosen.Total+more, chosen.Here, unfit+more
		b.NotCopied, b.Unfetched, b.Missed = notes, 0, nil
		b.Source, b.Earlier = c.migration.ID, earlier
	}))
}

// round fetches and adds what was chosen. What a fetch that broke off
// brought is added all the same, unless the copy is to end, the disk is full,
// or the old server sent more than it had listed.
func (c *copying) round(chosen mailcopy.Chosen) (added mailcopy.Added, err error) {
	files, err := c.folder.emptyFiles()
	if err != nil {
		return added, c.kept("empty the stage", err)
	}
	ctx, cancel := c.until()
	limit := max(time.Until(c.pause)-c.reserve(), time.Second)
	fetched := c.store.migrate.FetchMail(ctx, c.migration, c.old, filepath.Join(c.folder.stage(), mailcopy.RoundFile), files, uint64(chosen.Bytes), limit)
	fetched = c.tooSlow(fetched, limit)
	ended := ctx.Err() != nil
	cancel()
	if fetched != nil && (ended || errors.Is(fetched, errMailRoom) || errors.Is(fetched, errMailMore)) {
		return added, fetched
	}
	added, err = c.add(chosen.Messages, nil)
	_, e := c.folder.emptyFiles()
	switch {
	case err != nil:
		return added, err
	case errors.Is(fetched, errMailTime) && added.Copied+added.Moved > 0:
		return added, errCopyPause
	case fetched != nil:
		return added, fetched
	}
	return added, c.kept("empty the stage", e)
}

// add runs the program on the round in the stage, or on none to settle a
// batch without an answer.
func (c *copying) add(messages int, pending *mailcopy.Intent) (added mailcopy.Added, err error) {
	if err = c.still(); err != nil {
		return added, err
	}
	server, err := c.server()
	if err != nil {
		return added, err
	}
	before := c.books.Copy
	err = c.store.copies.runner.Run(c.live.ctx, c.folder.stage(), c.limit(mailCopyTimeout), func(in io.WriteCloser, out io.Reader) error {
		run := mailcopy.AddRun{Server: server, ListBytes: c.listBytes, KeptBytes: c.books.KeptBytes, Messages: messages, Pending: pending}
		var err error
		added, err = mailcopy.Add(in, out, run, c)
		return err
	})
	refused := 0
	for _, n := range added.NotCopied {
		refused += n
	}
	saved := c.kept("write the books", c.save(func(b *mailCopyBooks) {
		b.Copy.NotCopied = before.NotCopied
		b.Copy.NotCopied += min(refused, b.Copy.Left())
		b.add(added.Same)
	}))
	learned := error(nil)
	if !added.Unanswered {
		learned = c.unlearn()
	} // or later: the batch may still arrive
	if err = cmp.Or(err, learned, saved); err != nil {
		return added, err
	}
	return added, c.still()
}

// unlearn takes back what mail that went to Junk taught the spam filter of
// the whole server.
func (c *copying) unlearn() error {
	c.learned = false
	return c.answered(c.store.unlearn(c.live.ctx, c.folder, c.address()))
}

// answered turns an error of a call with the copy key, or of the note that
// goes with it, into the copy's problem.
func (c *copying) answered(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errKeyRefused):
		if e := c.still(); e != nil {
			return e
		}
		return copyStop(CopyNoKey)
	case errors.Is(err, ErrEmailOff):
		return copyStop(CopyEmailOff)
	case errors.Is(err, ErrUnavailable):
		return copyStop(CopyMailServer)
	}
	return c.kept("note or remove the training samples", err)
}

// ---- mailcopy.Disk ----

func (c *copying) Stopped() bool {
	return c.wasAsked() || c.live.ctx.Err() != nil || time.Now().After(c.pause)
}

func (c *copying) Announce(batch mailcopy.Intent) error {
	if batch.Junk && !c.learned {
		if err := c.learning(); err != nil {
			return err
		}
	}
	return c.kept("write the intent", c.folder.announce(batch, c.books.KeptBytes))
}

// learning notes what the spam filter has of the mailbox before mail goes
// to its Junk folder.
func (c *copying) learning() error {
	key, err := c.folder.key()
	if err != nil {
		return c.kept("read the copy key", err)
	}
	ctx, cancel := context.WithTimeout(c.live.ctx, mailCopyTidyTimeout)
	defer cancel()
	ids, err := c.store.mail.TrainingSamples(ctx, c.address(), key)
	if err == nil {
		err = c.folder.save(copySamples, mailCopySamples{Before: ids})
	}
	c.learned = err == nil
	return c.answered(err)
}

func (c *copying) Keep(records []byte) error {
	size, err := c.folder.keep(c.books.KeptBytes, records)
	if size > c.books.KeptBytes {
		here, added, _ := countKept(strings.NewReader(string(records)))
		c.show(func(b *mailCopyBooks) {
			b.KeptBytes = size
			b.add(here)
			b.Copy.Added += added
		})
	}
	return c.kept("write the kept list", err)
}

func (c *copying) Doubtful(n int) error {
	return c.kept("write the books", c.save(func(b *mailCopyBooks) { b.Copy.Doubled += n }))
}

func (c *copying) NotCopied(n mailcopy.NotCopied) error {
	return c.kept("write the books", c.save(func(b *mailCopyBooks) {
		b.Copy.NotCopied += min(1, b.Copy.Left())
		if len(b.NotCopied) < maxCopyNotes {
			b.NotCopied = append(b.NotCopied, copyNote(n))
		}
	}))
}

func (c *copying) Folder(n mailcopy.FolderNote) error {
	note := MailFolderMoved{Folder: n.Folder, Here: n.Here, Reason: n.Reason}
	i := slices.IndexFunc(c.books.Folders, func(f MailFolderMoved) bool { return f.Folder == note.Folder })
	if i >= 0 && c.books.Folders[i] == note || i < 0 && len(c.books.Folders) == maxCopyNotes {
		return nil
	}
	return c.kept("write the books", c.save(func(b *mailCopyBooks) {
		if i >= 0 {
			b.Folders[i] = note
		} else {
			b.Folders = append(b.Folders, note)
		}
	}))
}

func copyNote(n mailcopy.NotCopied) mailCopyNote {
	out := mailCopyNote{ID: n.ID, MailNotCopied: MailNotCopied{Folder: n.Folder, Bytes: uint64(n.Size), Reason: n.Reason}}
	if n.Date > 0 {
		at := time.Unix(n.Date, 0).UTC()
		out.Date = &at
	}
	return out
}
