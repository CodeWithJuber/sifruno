// Package activitylog keeps the panel's record of changes: who changed
// what, and when. The Activity page shows it to an admin. The panel keeps
// it in its own state folder.
//
// The record is two files of JSON lines in one folder (0700), each file
// 0600: the current one, and the one before it. Entries are only ever
// appended. When the current file holds PerFile entries it becomes the
// previous file, and the previous file's entries are deleted, so the
// record keeps between PerFile and 2*PerFile of the newest entries. A line
// that cannot be read (a crash in the middle of a write, an edit by hand)
// is skipped; it never stops the panel from starting or the rest from
// being read.
//
// It is a record for the admin, not a tamper-proof log: whoever is root on
// the server, or runs as the panel's user, can change or delete it.
//
// Sign-ins have a store of their own (the panel opens one below the other's
// folder), so however many there are, they push no change out.
//
// Two rules keep one busy login from pushing everyone else's changes out:
//
//   - Repeats are one line. A change that is the same as the last line of
//     the current file (same actor, token, operation, method, route, ids,
//     variant and status), within RunMax of when that line's run began,
//     rewrites that line in place with Count one higher and At the newest;
//     Since keeps when the run began and Seq does not change, so a cursor
//     stays valid. A restart or a rotation starts a new run.
//   - A customer's login has a budget: Burst lines at once, one more every
//     Refill. A change past it is not written but counted, and the next
//     line written for that login carries the count (Skipped). A repeat
//     folded into the last line costs nothing. An admin, an API token and
//     an admin viewing as a customer have no budget.
//
// Recording never waits for the disk and never fails the change it
// records: Record puts the entry on a queue of QueueSize and returns, and
// one writer goroutine per store appends them. A full queue drops the
// entry; a write that fails loses its entry. Each is reported once on
// stderr, and again only after recording has worked in between.
package activitylog

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"sifruno/internal/securestate"
)

const (
	currentFile  = "activity.jsonl"
	previousFile = "activity.1.jsonl"
	// PerFile is how many entries a file holds before it is rotated.
	PerFile = 5000
	// QueueSize is how many entries can wait for the writer.
	QueueSize = 1024
	// PageMax is the most entries one List answers.
	PageMax = 200
	// maxLine is the longest line read back; a longer one is damaged.
	maxLine = 16 << 10
	// RunMax is how long after a run of repeats began a repeat still
	// folds into it.
	RunMax = time.Hour
	// Burst is how many lines a customer's login can write at once, and
	// Refill how often it may write one more. At one a minute, a login
	// that makes different changes as fast as it can needs more than three
	// days to push PerFile lines of other people's changes out.
	Burst  = 300
	Refill = time.Minute
	// maxBudgets bounds how many logins' budgets are kept in memory.
	maxBudgets = 4096
	// customerActor starts the actor of a customer's own session.
	customerActor = "customer:"
)

// Store is the panel's record of changes, kept in one folder of the panel's
// state.
type Store struct {
	dir string
	// logf reports a failure on stderr; tests replace it.
	logf func(format string, args ...any)
	// perFile is PerFile; tests make it smaller.
	perFile int

	start sync.Once
	queue chan item

	// files guards the two files against a rotation while they are read.
	files sync.RWMutex

	// now is the clock budgets refill by; tests replace it.
	now func() time.Time
	// writeAt rewrites the last line; tests replace it to make it fail.
	writeAt func(f *os.File, b []byte, off int64) (int, error)

	// Owned by the writer goroutine, used under files.
	seq     uint64
	lines   int
	failing bool
	// last is the current file's last line when this store wrote it: at
	// offset lastAt, and the file ended at end. lastOK is false when there
	// is no such line to fold into (after a start, a rotation, a failure).
	last   Entry
	lastAt int64
	end    int64
	lastOK bool
	// mend is set after a write that may have been cut short: the next
	// append first ends the file's last line.
	mend    bool
	budgets map[string]*budget

	dropMu   sync.Mutex
	dropping bool
}

// budget is one customer login's: lines it may write now, when it last
// refilled, and changes not written since its last line.
type budget struct {
	lines   int
	at      time.Time
	skipped int
}

// item is an entry to write, or (done set) a marker Sync waits for.
type item struct {
	entry Entry
	done  chan struct{}
}

// Open prepares the store in dir and makes the folder when it is missing,
// private to the panel's user (securestate.Dir). It reads nothing: a
// damaged record cannot stop the panel from starting.
func Open(dir string) (*Store, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir, logf: log.New(os.Stderr, "", log.LstdFlags).Printf, perFile: PerFile, queue: make(chan item, QueueSize),
		now: time.Now, writeAt: (*os.File).WriteAt, budgets: map[string]*budget{}}, nil
}

// Record queues one entry and returns at once. It never blocks: when the
// queue is full the entry is dropped and that is reported once.
func (s *Store) Record(e Entry) {
	if s == nil {
		return
	}
	s.start.Do(s.run)
	select {
	case s.queue <- item{entry: Clean(e)}:
		s.dropMu.Lock()
		s.dropping = false
		s.dropMu.Unlock()
	default:
		s.dropMu.Lock()
		first := !s.dropping
		s.dropping = true
		s.dropMu.Unlock()
		if first {
			s.logf("activity record: a change was not recorded: %d changes were already waiting to be written to %s", QueueSize, s.dir)
		}
	}
}

// Sync waits until every entry recorded before it has been written, or
// has failed to be.
func (s *Store) Sync() {
	if s == nil {
		return
	}
	s.start.Do(s.run)
	done := make(chan struct{})
	s.queue <- item{done: done}
	<-done
}

// run starts the one writer. It reads where the record stands first, on
// its own goroutine, so no request waits for that either.
func (s *Store) run() {
	go func() {
		s.prepare()
		for it := range s.queue {
			if it.done != nil {
				close(it.done)
				continue
			}
			s.write(it.entry)
		}
	}()
}

// prepare reads where the record stands: the last Seq in either file and
// how many lines the current one holds. A current file that does not end
// with a line break (a write cut short) gets one, so the next entry starts
// its own line.
func (s *Store) prepare() {
	s.files.Lock()
	defer s.files.Unlock()
	for _, name := range []string{previousFile, currentFile} {
		lines := 0
		_ = s.scan(name, func(e Entry, ok bool) {
			lines++
			if ok && e.Seq > s.seq {
				s.seq = e.Seq
			}
		})
		if name == currentFile {
			s.lines = lines
		}
	}
	if f, err := os.OpenFile(filepath.Join(s.dir, currentFile), os.O_RDWR, 0); err == nil {
		_ = f.Chmod(0o600)
		if info, err := f.Stat(); err == nil && info.Size() > 0 {
			last := make([]byte, 1)
			if _, err := f.ReadAt(last, info.Size()-1); err == nil && last[0] != '\n' {
				_, _ = f.Seek(0, io.SeekEnd)
				_, _ = f.Write([]byte("\n"))
			}
		}
		_ = f.Close()
	}
	_ = os.Chmod(filepath.Join(s.dir, previousFile), 0o600)
}

func (s *Store) write(e Entry) {
	s.files.Lock()
	err := s.place(e)
	s.files.Unlock()
	if err != nil {
		if !s.failing {
			s.logf("activity record: a change was not recorded: %v. Changes still work; they are recorded again once the panel can write to %s", err, s.dir)
		}
		s.failing = true
		return
	}
	s.failing = false
}

// place writes one entry: folded into the last line when it repeats it,
// else appended when its login's budget allows, else counted. Called with
// files held.
func (s *Store) place(e Entry) error {
	b := s.budget(e.Actor)
	if s.lastOK && same(s.last, e) && !e.At.Before(s.last.First()) && e.At.Sub(s.last.First()) < RunMax {
		folded, err := s.fold(e, b)
		if folded || err != nil {
			return err
		}
	}
	if b != nil {
		if b.lines < 1 {
			b.skipped++
			return nil
		}
		e.Skipped = b.skipped
	}
	if err := s.append(e); err != nil {
		return err
	}
	if b != nil {
		b.lines--
		b.skipped = 0
	}
	return nil
}

// fold rewrites the last line as one more of its run: Count up, At the
// newest, Since when the run began, and any changes the login had not
// listed added to Skipped. It reports false, with no error, when the file
// is not as this store left it; then the entry is appended instead.
//
// The new line is written over the old one, then the file is cut to its
// end. When that fails the old line is written back if it can be; if not,
// a rewrite cut short leaves a damaged line, which reading skips. Either
// way mend is set, so the next append starts on a line of its own.
func (s *Store) fold(e Entry, b *budget) (bool, error) {
	f, err := os.OpenFile(filepath.Join(s.dir, currentFile), os.O_RDWR, 0)
	if err != nil {
		s.lastOK = false
		return false, nil
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || info.Size() != s.end {
		s.lastOK = false
		return false, nil
	}
	next := s.last
	next.Count, next.Since, next.At = next.Times()+1, next.First(), e.At
	if b != nil {
		next.Skipped += b.skipped
	}
	line, err := json.Marshal(toLine(next))
	if err != nil {
		return false, err
	}
	line = append(line, '\n')
	if _, err = s.writeAt(f, line, s.lastAt); err == nil {
		err = f.Truncate(s.lastAt + int64(len(line)))
	}
	if err != nil {
		// Put the old line back when that still works, so only this
		// repeat is lost; either way the next append starts a new line.
		if old, merr := json.Marshal(toLine(s.last)); merr == nil {
			if _, werr := s.writeAt(f, append(old, '\n'), s.lastAt); werr == nil {
				_ = f.Truncate(s.end)
			}
		}
		s.lastOK, s.mend = false, true
		return false, err
	}
	s.last, s.end = next, s.lastAt+int64(len(line))
	if b != nil {
		b.skipped = 0
	}
	return true, nil
}

// budget is the login's budget, refilled to now; nil when the actor has
// none (anyone but a customer's own session). Budgets that are full with
// nothing skipped carry no state and are let go when there are too many.
func (s *Store) budget(actor string) *budget {
	if !strings.HasPrefix(actor, customerActor) {
		return nil
	}
	now := s.now()
	if b := s.budgets[actor]; b != nil {
		b.refill(now)
		return b
	}
	if len(s.budgets) >= maxBudgets {
		for name, b := range s.budgets {
			if b.refill(now); b.lines >= Burst && b.skipped == 0 {
				delete(s.budgets, name)
			}
		}
		// Still full: let go of budgets that owe no count. Those logins
		// start again with a full budget, which costs only some lines.
		for name, b := range s.budgets {
			if len(s.budgets) < maxBudgets {
				break
			}
			if b.skipped == 0 {
				delete(s.budgets, name)
			}
		}
	}
	b := &budget{lines: Burst, at: now}
	s.budgets[actor] = b
	return b
}

func (b *budget) refill(now time.Time) {
	if b.lines >= Burst || now.Before(b.at) {
		if b.lines >= Burst {
			b.at = now
		}
		return
	}
	n := int(now.Sub(b.at) / Refill)
	b.lines = min(Burst, b.lines+n)
	b.at = b.at.Add(time.Duration(n) * Refill)
}

// append writes one line, rotating first when the current file is full.
// Called with files held.
func (s *Store) append(e Entry) error {
	if s.lines >= s.perFile {
		if err := os.Rename(filepath.Join(s.dir, currentFile), filepath.Join(s.dir, previousFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		s.lines, s.lastOK = 0, false
	}
	e.Seq = s.seq + 1
	line, err := json.Marshal(toLine(e))
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.dir, currentFile), os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		s.lastOK = false
		return err
	}
	defer f.Close()
	s.lastOK = false
	info, err := f.Stat()
	if err != nil {
		return err
	}
	at := info.Size()
	if s.mend && at > 0 {
		end := make([]byte, 1)
		if _, err := f.ReadAt(end, at-1); err != nil {
			return err
		}
		if end[0] != '\n' {
			if _, err := f.Write([]byte("\n")); err != nil {
				return err
			}
			at++
		}
	}
	s.mend = false
	if _, err := f.Write(append(line, '\n')); err != nil {
		s.mend = true
		return err
	}
	if err := f.Close(); err != nil {
		s.mend = true
		return err
	}
	s.seq = e.Seq
	s.lines++
	s.last, s.lastAt, s.end, s.lastOK = e, at, at+int64(len(line))+1, true
	return nil
}

// scan calls each with every line of a file: the entry and whether it was
// readable. A missing file has no lines.
func (s *Store) scan(name string, each func(Entry, bool)) error {
	f, err := os.Open(filepath.Join(s.dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, maxLine)
	for {
		line, err := r.ReadSlice('\n')
		long := errors.Is(err, bufio.ErrBufferFull)
		for errors.Is(err, bufio.ErrBufferFull) {
			_, err = r.ReadSlice('\n')
		}
		if line = bytes.TrimSpace(line); long {
			each(Entry{}, false)
		} else if len(line) > 0 {
			var e Entry
			d := json.NewDecoder(bytes.NewReader(line))
			d.DisallowUnknownFields()
			ok := d.Decode(&e) == nil && !d.More()
			if ok {
				e, ok = fromLine(e)
			}
			ok = ok && valid(e)
			each(e, ok)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Query asks for one page: entries older than Before (all when 0), only
// failed ones when Failed, only those Match says yes to when it is set, at
// most Limit (PageMax when 0 or more). However few entries a Match finds, one
// List reads the two files once: at most 2*PerFile lines, so that is the most
// it is asked. It is asked while the files are held, so it must be quick and
// must not call the store.
type Query struct {
	Before uint64
	Failed bool
	Match  func(Entry) bool
	Limit  int
}

// Page is a page of entries, newest first. Next is the Before of the page
// after it, 0 when there is none.
type Page struct {
	Items []Entry
	Next  uint64
}

// List reads a page, newest first. Damaged lines are skipped. An error is
// a file that exists and cannot be read.
func (s *Store) List(q Query) (Page, error) {
	if q.Limit <= 0 || q.Limit > PageMax {
		q.Limit = PageMax
	}
	var all []Entry
	s.files.RLock()
	defer s.files.RUnlock()
	for _, name := range []string{previousFile, currentFile} {
		if err := s.scan(name, func(e Entry, ok bool) {
			if ok && (q.Before == 0 || e.Seq < q.Before) && (!q.Failed || e.Failed()) && (q.Match == nil || q.Match(e)) {
				all = append(all, e)
			}
		}); err != nil {
			return Page{}, err
		}
	}
	slices.SortStableFunc(all, func(a, b Entry) int {
		switch {
		case a.Seq > b.Seq:
			return -1
		case a.Seq < b.Seq:
			return 1
		}
		return 0
	})
	all = slices.CompactFunc(all, func(a, b Entry) bool { return a.Seq == b.Seq })
	page := Page{Items: all}
	if len(all) > q.Limit {
		page.Items = all[:q.Limit]
		page.Next = page.Items[q.Limit-1].Seq
	}
	if page.Items == nil {
		page.Items = []Entry{}
	}
	return page, nil
}
