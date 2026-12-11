// Package suspendnote keeps, for each suspended website, the reason the
// admin gave when suspending it, when it was suspended and by whom. The
// website's customer is shown that reason. The panel keeps it in one
// private JSON file in its own state folder; the account service has no
// part in it, and its own journal reason is a different, internal text.
package suspendnote

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/securestate"
)

// MaxReason is the longest reason, in letters (Unicode code points), as a
// person counts them; the panel's field counts the same way.
const MaxReason = 200

// fileName is the record's file in the store's folder; maxFileBytes bounds
// what a read takes from it: 2000 websites with a reason at its limit fit.
const (
	fileName     = "notes.json"
	maxFileBytes = 4 << 20
)

// Note is one suspended website's record. Reason may be empty: the website
// was suspended without one, and the time and the person are still kept.
type Note struct {
	Reason      string    `json:"reason"`
	SuspendedAt time.Time `json:"suspended_at"`
	By          string    `json:"by"`
	// Revision is the hosting account's revision the suspension left it at.
	// A later read that finds the website live at a newer revision knows it
	// was resumed since, wherever that happened.
	Revision uint64 `json:"revision"`
}

// file is the record on disk.
type file struct {
	Version int             `json:"version"`
	Notes   map[string]Note `json:"notes"`
}

// ReasonError is a reason the store cannot keep, in words a person reads.
type ReasonError struct{ Why string }

func (e *ReasonError) Error() string { return e.Why }

var (
	// ErrUnreadable: the file is there but is not a record this package
	// wrote. It is never read as an empty record, and a save does not
	// replace it.
	ErrUnreadable = errors.New("suspendnote: the saved reasons could not be read")
	// ErrAccount: the website's id is not a hosting account id.
	ErrAccount = errors.New("suspendnote: not a hosting account id")
)

var accountID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// isLineBreak is every character that starts a new line: line feed,
// carriage return, vertical tab, form feed, next line, and the Unicode line
// and paragraph separators.
func isLineBreak(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

// CleanReason trims a reason and checks it: valid text on one line, no
// control character, at most MaxReason letters. The panel's suspend-reason.ts
// applies the same rules with the same words. An empty result means no
// reason. The reason is kept and sent as text; nothing ever reads it as
// markup.
func CleanReason(reason string) (string, error) {
	if !utf8.ValidString(reason) {
		return "", &ReasonError{"The reason is not valid text. Nothing changed."}
	}
	reason = strings.TrimSpace(reason)
	switch {
	case strings.ContainsFunc(reason, isLineBreak):
		return "", &ReasonError{"The reason has a line break. Write it on one line. Nothing changed."}
	case strings.ContainsFunc(reason, unicode.IsControl):
		return "", &ReasonError{"The reason has a control character, such as a tab. Remove it. Nothing changed."}
	}
	if n := utf8.RuneCountInString(reason); n > MaxReason {
		return "", &ReasonError{fmt.Sprintf("The reason is %d letters long; it can be at most %d. Shorten it. Nothing changed.", n, MaxReason)}
	}
	return reason, nil
}

// Store keeps every website's note in one file in a private folder. One
// Store per folder: its mutex orders reads and saves within the panel.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open makes or opens the store's private folder (0700). The file itself is
// read on each call, so a file that cannot be read does not stop the panel
// from starting.
func Open(dir string) (*Store, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Path is the record's file, for logs.
func (s *Store) Path() string { return filepath.Join(s.dir, fileName) }

// All returns every website's note. A missing file is no notes; a file that
// cannot be read is ErrUnreadable.
func (s *Store) All() (map[string]Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// Get returns one website's note, and whether there is one.
func (s *Store) Get(id string) (Note, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	notes, err := s.read()
	if err != nil {
		return Note{}, false, err
	}
	n, ok := notes[id]
	return n, ok, nil
}

// Put keeps a website's note, replacing the one it had. The reason must
// already be clean (CleanReason). An unreadable file is ErrUnreadable and
// stays as it is.
func (s *Store) Put(id string, n Note) error {
	if !accountID.MatchString(id) {
		return ErrAccount
	}
	if clean, err := CleanReason(n.Reason); err != nil || clean != n.Reason {
		return &ReasonError{"The reason must be trimmed and checked before it is kept."}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	notes, err := s.read()
	if err != nil {
		return err
	}
	n.SuspendedAt = n.SuspendedAt.UTC().Truncate(time.Second)
	notes[id] = n
	return s.write(notes)
}

// Remove forgets a website's note. A website without one is not an error.
func (s *Store) Remove(id string) error {
	return s.remove(id, func(Note) bool { return true })
}

// RemoveIf forgets a website's note only while it is still the one given,
// so a read that saw an older note never removes one saved since.
func (s *Store) RemoveIf(id string, seen Note) error {
	return s.remove(id, func(n Note) bool {
		return n.Revision == seen.Revision && n.Reason == seen.Reason && n.By == seen.By && n.SuspendedAt.Equal(seen.SuspendedAt)
	})
}

func (s *Store) remove(id string, match func(Note) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	notes, err := s.read()
	if err != nil {
		return err
	}
	if n, ok := notes[id]; !ok || !match(n) {
		return nil
	}
	delete(notes, id)
	return s.write(notes)
}

func (s *Store) read() (map[string]Note, error) {
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]Note{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if len(raw) > maxFileBytes {
		return nil, fmt.Errorf("%w: larger than %d bytes", ErrUnreadable, maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if d.More() {
		return nil, fmt.Errorf("%w: more than one JSON value", ErrUnreadable)
	}
	if v.Version != 1 {
		return nil, fmt.Errorf("%w: version %d", ErrUnreadable, v.Version)
	}
	notes := make(map[string]Note, len(v.Notes))
	for id, n := range v.Notes {
		if !accountID.MatchString(id) {
			return nil, fmt.Errorf("%w: %q is not a hosting account id", ErrUnreadable, id)
		}
		if clean, err := CleanReason(n.Reason); err != nil || clean != n.Reason {
			return nil, fmt.Errorf("%w: the reason kept for %s is not one the panel writes", ErrUnreadable, id)
		}
		notes[id] = n
	}
	return notes, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/hostcontact does.
func (s *Store) write(notes map[string]Note) error {
	raw, err := json.MarshalIndent(file{Version: 1, Notes: notes}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, fileName+".tmp-"+hex.EncodeToString(suffix))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = f.Chmod(0600)
	if err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDir(s.dir)
	return nil
}

// syncDir makes the rename durable where the platform allows it.
func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}
