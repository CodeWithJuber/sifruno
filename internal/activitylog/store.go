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
	"sync"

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

	// Owned by the writer goroutine.
	seq     uint64
	lines   int
	failing bool

	dropMu   sync.Mutex
	dropping bool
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
	return &Store{dir: dir, logf: log.New(os.Stderr, "", log.LstdFlags).Printf, perFile: PerFile, queue: make(chan item, QueueSize)}, nil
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
	err := s.append(e)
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

// append writes one line, rotating first when the current file is full.
// Called with files held.
func (s *Store) append(e Entry) error {
	if s.lines >= s.perFile {
		if err := os.Rename(filepath.Join(s.dir, currentFile), filepath.Join(s.dir, previousFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		s.lines = 0
	}
	e.Seq = s.seq + 1
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.dir, currentFile), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	s.seq = e.Seq
	s.lines++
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
			ok := d.Decode(&e) == nil && !d.More() && valid(e)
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
// failed ones when Failed, at most Limit (PageMax when 0 or more).
type Query struct {
	Before uint64
	Failed bool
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
			if ok && (q.Before == 0 || e.Seq < q.Before) && (!q.Failed || e.Failed()) {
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
