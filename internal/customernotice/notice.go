// Package customernotice keeps the one notice an admin writes to every
// customer of this server: maintenance, a holiday, a change of prices. Each
// customer reads it in its own panel until the time it ends or until an
// admin takes it down. The panel keeps it in one private JSON file in its
// own state folder; the Panel helper has no part in it.
package customernotice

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
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/securestate"
)

// MaxText is the longest notice, in letters (Unicode code points), as a
// person counts them; the panel's field counts the same way. MaxAhead is how
// far ahead a notice may end: a year, and the day a leap year adds.
const (
	MaxText  = 1000
	MaxAhead = 366 * 24 * time.Hour
)

// fileName is the record's file in the store's folder; maxFileBytes bounds
// what a read takes from it: 1000 letters of four bytes each fit many times.
const (
	fileName     = "notice.json"
	maxFileBytes = 64 << 10
)

// Notice is the notice as stored. An empty Text is no notice. Revision 0 is
// a record that was never saved; each save, taking the notice down included,
// raises it, and a save names the one it saw.
type Notice struct {
	Text string `json:"text"`
	// Until is when customers stop seeing it; zero: until it is taken down.
	Until     time.Time `json:"until"`
	ChangedAt time.Time `json:"changed_at"`
	// By is the admin's username; empty when the session was opened with the
	// server's access key, which names nobody.
	By       string `json:"by,omitempty"`
	Revision uint64 `json:"revision"`
}

// Shown reports whether customers see the notice at now.
func (n Notice) Shown(now time.Time) bool {
	return n.Text != "" && (n.Until.IsZero() || now.Before(n.Until))
}

// file is the record on disk.
type file struct {
	Version int    `json:"version"`
	Notice  Notice `json:"notice"`
}

// FieldError is a notice the store cannot keep: the field, and why, in words
// a person reads.
type FieldError struct {
	Field string // text or until
	Why   string
}

func (e *FieldError) Error() string { return e.Why }

var (
	// ErrStale: another admin saved the notice after the revision the save
	// named; nothing was changed.
	ErrStale = errors.New("customernotice: the notice changed since it was read")
	// ErrUnreadable: the file is there but is not a record this package
	// wrote. It is never read as no notice, and a save does not replace it.
	ErrUnreadable = errors.New("customernotice: the saved notice could not be read")
)

// Every way a new line is written becomes one line feed, so a notice reads
// the same whichever browser it came from.
var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// Clean trims a notice and checks it: valid text, lines and tabs but no
// other control character, at most MaxText letters. The panel's
// customer-notice.ts applies the same rules with the same words. An empty
// result means no notice. It is kept and sent as text, never as markup.
func Clean(text string) (string, error) {
	if !utf8.ValidString(text) {
		return "", &FieldError{"text", "The notice is not valid text."}
	}
	text = strings.TrimSpace(lineBreaks.Replace(text))
	// Only letters nobody can see, such as a zero-width space, is no notice.
	if !strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r) }) {
		return "", nil
	}
	if strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return "", &FieldError{"text", "The notice has a hidden control character. Write it again without it."}
	}
	if n := utf8.RuneCountInString(text); n > MaxText {
		return "", &FieldError{"text", fmt.Sprintf("The notice is %d letters long; it can be at most %d. Shorten it.", n, MaxText)}
	}
	return text, nil
}

// Store keeps the notice in one file in a private folder. One Store per
// folder: its mutex orders reads and saves within the panel.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open makes or opens the store's private folder (0700). The notice itself
// is read on each Read, so a file that cannot be read does not stop the
// panel from starting: the admin sees the problem on Settings.
func Open(dir string) (*Store, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Path is the notice's file, for an admin's Technical details.
func (s *Store) Path() string { return filepath.Join(s.dir, fileName) }

// Read returns the notice as saved, ended or not. A missing file is an empty
// notice at revision 0; a file that cannot be read is ErrUnreadable.
func (s *Store) Read() (Notice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// Save replaces the notice when expected is the saved revision, and returns
// it at the next one. An empty text takes the notice down, and until is then
// left out. A stale revision is ErrStale; a text or a time the store cannot
// keep is a *FieldError; an unreadable file is ErrUnreadable and stays as it
// is.
func (s *Store) Save(text string, until time.Time, by string, expected uint64, now time.Time) (Notice, error) {
	text, err := Clean(text)
	if err != nil {
		return Notice{}, err
	}
	until = until.UTC().Truncate(time.Second)
	switch {
	case text == "":
		until = time.Time{}
	case until.IsZero():
	case !until.After(now):
		return Notice{}, &FieldError{"until", "The time the notice ends has passed already. Choose a later one."}
	case until.After(now.Add(MaxAhead)):
		return Notice{}, &FieldError{"until", "The notice would end more than a year from now. Choose an earlier time, or let it stay until you take it down."}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.read()
	if err != nil {
		return Notice{}, err
	}
	if current.Revision != expected {
		return current, ErrStale
	}
	next := Notice{Text: text, Until: until, ChangedAt: now.UTC().Truncate(time.Second), By: by, Revision: current.Revision + 1}
	raw, err := json.MarshalIndent(file{Version: 1, Notice: next}, "", "  ")
	if err != nil {
		return Notice{}, err
	}
	if err := s.write(append(raw, '\n')); err != nil {
		return Notice{}, err
	}
	return next, nil
}

func (s *Store) read() (Notice, error) {
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return Notice{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Notice{}, nil
	}
	if err != nil {
		return Notice{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return Notice{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if len(raw) > maxFileBytes {
		return Notice{}, fmt.Errorf("%w: larger than %d bytes", ErrUnreadable, maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return Notice{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if d.More() {
		return Notice{}, fmt.Errorf("%w: more than one JSON value", ErrUnreadable)
	}
	if v.Version != 1 || v.Notice.Revision == 0 {
		return Notice{}, fmt.Errorf("%w: version %d, revision %d", ErrUnreadable, v.Version, v.Notice.Revision)
	}
	if clean, err := Clean(v.Notice.Text); err != nil || clean != v.Notice.Text {
		return Notice{}, fmt.Errorf("%w: its text is not one this panel saves", ErrUnreadable)
	}
	return v.Notice, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/hostcontact does.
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
