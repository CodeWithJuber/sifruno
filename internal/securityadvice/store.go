package securityadvice

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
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

// MaxReason is the longest reason, in letters (Unicode code points).
const MaxReason = 300

// fileName is the record's file in the store's folder; maxFileBytes bounds
// what a read takes from it, and maxAside how many checks it may hold: more
// than there are, since a check this release does not know stays in it.
const (
	fileName     = "aside.json"
	maxFileBytes = 256 << 10
	maxAside     = 64
)

// Aside is a check an admin set aside, and why.
type Aside struct {
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	// By is the admin's username; empty when the session was opened with the
	// server's access key, which names nobody.
	By string `json:"by,omitempty"`
}

// Record is every check that is set aside, by its ID. Revision 0 was never
// saved; each change raises it, and a change names the one it saw.
type Record struct {
	Revision uint64           `json:"revision"`
	Checks   map[string]Aside `json:"checks"`
}

type file struct {
	Version int    `json:"version"`
	Record  Record `json:"record"`
}

// ReasonError is a reason the store cannot keep, in words a person reads.
type ReasonError struct{ Why string }

func (e *ReasonError) Error() string { return e.Why }

var (
	// ErrStale: another admin changed the record since the revision named.
	ErrStale = errors.New("securityadvice: the checks set aside changed since they were read")
	// ErrUnreadable: the file is there but is not a record this package
	// wrote. It is never read as nothing set aside without saying so, and a
	// change does not replace it.
	ErrUnreadable = errors.New("securityadvice: the checks set aside could not be read")
	// ErrCheck: the name is not one a check has.
	ErrCheck = errors.New("securityadvice: no such check")
)

var idPattern = regexp.MustCompile(`^[a-z][a-z_]{1,39}$`)

// CleanReason puts a reason on one line, trims it and checks it. It is kept
// and sent as text, never as markup. The panel's security-advice.ts applies
// the same rules.
func CleanReason(text string) (string, error) {
	if !utf8.ValidString(text) {
		return "", &ReasonError{"The reason is not valid text."}
	}
	text = strings.Join(strings.Fields(text), " ")
	if !strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r) }) {
		return "", &ReasonError{"Write a reason first, so the next admin knows why the check was set aside."}
	}
	if strings.ContainsFunc(text, unicode.IsControl) {
		return "", &ReasonError{"The reason has a hidden control character. Write it again without it."}
	}
	if n := utf8.RuneCountInString(text); n > MaxReason {
		return "", &ReasonError{fmt.Sprintf("The reason is %d letters long; it can be at most %d. Shorten it.", n, MaxReason)}
	}
	return text, nil
}

// Store keeps the record in one file in a private folder, as
// internal/customernotice keeps its own.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open makes or opens the store's private folder (0700). The record is read
// on each Read, so a damaged file does not stop the panel from starting.
func Open(dir string) (*Store, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Path is the record's file, for an admin's Technical details.
func (s *Store) Path() string { return filepath.Join(s.dir, fileName) }

// Read returns what is set aside; nothing at revision 0 when the file is not
// there yet.
func (s *Store) Read() (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// SetAside keeps a check out of the score, with why. Again for the same
// check replaces the reason.
func (s *Store) SetAside(id, reason, by string, expected uint64, now time.Time) (Record, error) {
	reason, err := CleanReason(reason)
	if err != nil {
		return Record{}, err
	}
	if !idPattern.MatchString(id) {
		return Record{}, ErrCheck
	}
	return s.change(expected, func(checks map[string]Aside) error {
		if _, there := checks[id]; !there && len(checks) >= maxAside {
			return ErrCheck
		}
		checks[id] = Aside{Reason: reason, At: now.UTC().Truncate(time.Second), By: by}
		return nil
	})
}

// BringBack counts a check again. One that is not set aside is ErrCheck.
func (s *Store) BringBack(id string, expected uint64) (Record, error) {
	return s.change(expected, func(checks map[string]Aside) error {
		if _, there := checks[id]; !there {
			return ErrCheck
		}
		delete(checks, id)
		return nil
	})
}

func (s *Store) change(expected uint64, edit func(map[string]Aside) error) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.read()
	if err != nil {
		return Record{}, err
	}
	if current.Revision != expected {
		return current, ErrStale
	}
	next := Record{Revision: current.Revision + 1, Checks: maps.Clone(current.Checks)}
	if err := edit(next.Checks); err != nil {
		return current, err
	}
	raw, err := json.MarshalIndent(file{Version: 1, Record: next}, "", "  ")
	if err != nil {
		return Record{}, err
	}
	if err := s.write(append(raw, '\n')); err != nil {
		return Record{}, err
	}
	return next, nil
}

func (s *Store) read() (Record, error) {
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Record{Checks: map[string]Aside{}}, nil
	}
	if err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if len(raw) > maxFileBytes {
		return Record{}, fmt.Errorf("%w: larger than %d bytes", ErrUnreadable, maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if d.More() {
		return Record{}, fmt.Errorf("%w: more than one JSON value", ErrUnreadable)
	}
	if v.Version != 1 || v.Record.Revision == 0 || v.Record.Checks == nil || len(v.Record.Checks) > maxAside {
		return Record{}, fmt.Errorf("%w: version %d, revision %d, %d checks", ErrUnreadable, v.Version, v.Record.Revision, len(v.Record.Checks))
	}
	for id, a := range v.Record.Checks {
		if clean, err := CleanReason(a.Reason); !idPattern.MatchString(id) || err != nil || clean != a.Reason || a.At.IsZero() {
			return Record{}, fmt.Errorf("%w: it has a check this panel does not save", ErrUnreadable)
		}
	}
	return v.Record, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/customernotice does.
func (s *Store) write(raw []byte) error {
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
