// Package adminnote keeps the note an admin writes about a website: who it
// belongs to, what was agreed, what to watch. Only a signed-in admin reads
// it; it is not the reason of a suspension (internal/suspendnote), which the
// website's customer reads. The panel keeps the notes in one private JSON
// file in its own state folder; the Panel helper has no part in it.
package adminnote

import (
	"bytes"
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

// MaxText is the longest note, in letters (Unicode code points), as a person
// counts them; the panel's field counts the same way.
const MaxText = 1000

// fileName is the record's file in the store's folder; maxFileBytes bounds
// what a read takes from it, and a save never writes more: 2000 websites, as
// many as a server holds, with a note of 1000 letters of four bytes each fit.
const (
	fileName     = "notes.json"
	maxFileBytes = 16 << 20
)

// Note is one website's note.
type Note struct {
	Text      string    `json:"text"`
	ChangedAt time.Time `json:"changed_at"`
	// By is the admin's username; empty when the session was opened with the
	// server's access key, which names nobody.
	By string `json:"by,omitempty"`
	// Revision is the store's own count of changes when the note was saved.
	// A change names the one it saw, so two admins never write over each
	// other's words. No note is revision 0.
	Revision uint64 `json:"revision"`
}

// file is the record on disk. Changes only goes up, so a note that was
// removed and written again never has a revision it had before.
type file struct {
	Version int             `json:"version"`
	Changes uint64          `json:"changes"`
	Notes   map[string]Note `json:"notes"`
}

// TextError is a note the store cannot keep, in words a person reads.
type TextError struct{ Why string }

func (e *TextError) Error() string { return e.Why }

var (
	// ErrUnreadable: the file is there but is not a record this package
	// wrote. It is never read as an empty record, and a save does not
	// replace it.
	ErrUnreadable = errors.New("adminnote: the saved notes could not be read")
	// ErrAccount: the website's id is not a hosting account id.
	ErrAccount = errors.New("adminnote: not a hosting account id")
	// ErrStale: the note was changed after the revision the change named.
	ErrStale = errors.New("adminnote: the note changed since it was read")
	// ErrFull: the notes together are larger than the file may be.
	ErrFull = errors.New("adminnote: no room left")
)

var accountID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// Every way a new line is written becomes one line feed, so a note reads the
// same whichever browser it came from.
var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// Clean trims a note and checks it: valid text, lines and tabs but no other
// control character, at most MaxText letters. The panel's website-note.ts
// applies the same rules with the same words. An empty result means no note.
// The note is kept and sent as text; nothing ever reads it as markup.
func Clean(text string) (string, error) {
	if !utf8.ValidString(text) {
		return "", &TextError{"The note is not valid text. Nothing changed."}
	}
	text = strings.TrimSpace(lineBreaks.Replace(text))
	// Only letters nobody can see, such as a zero-width space, is no note.
	if !strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r) }) {
		return "", nil
	}
	if strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return "", &TextError{"The note has a hidden control character. Write it again without it. Nothing changed."}
	}
	if n := utf8.RuneCountInString(text); n > MaxText {
		return "", &TextError{fmt.Sprintf("The note is %d letters long; it can be at most %d. Shorten it. Nothing changed.", n, MaxText)}
	}
	return text, nil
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

// Path is the record's file, for an admin's Technical details.
func (s *Store) Path() string { return filepath.Join(s.dir, fileName) }

// All returns every website's note. A missing file is no notes; a file that
// cannot be read is ErrUnreadable.
func (s *Store) All() (map[string]Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	return v.Notes, err
}

// Set writes a website's note, or removes it when text is empty. The text
// must already be clean (Clean). expected is the revision of the note the
// admin saw, 0 for none; ErrStale leaves everything as it is. It returns the
// note as it is now, and whether there is one. Saving what is there already
// changes nothing.
func (s *Store) Set(id, text, by string, expected uint64, now time.Time) (Note, bool, error) {
	if !accountID.MatchString(id) {
		return Note{}, false, ErrAccount
	}
	if clean, err := Clean(text); err != nil || clean != text {
		return Note{}, false, &TextError{"The note must be trimmed and checked before it is kept."}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return Note{}, false, err
	}
	before, had := v.Notes[id]
	if before.Revision != expected {
		return before, had, ErrStale
	}
	if before.Text == text {
		return before, had, nil
	}
	v.Changes++
	if text == "" {
		delete(v.Notes, id)
		return Note{}, false, s.write(v)
	}
	n := Note{Text: text, ChangedAt: now.UTC().Truncate(time.Second), By: by, Revision: v.Changes}
	v.Notes[id] = n
	return n, true, s.write(v)
}

// Forget drops the note of a website that was deleted. A website without one
// is not an error.
func (s *Store) Forget(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return err
	}
	if _, ok := v.Notes[id]; !ok {
		return nil
	}
	v.Changes++
	delete(v.Notes, id)
	return s.write(v)
}

func (s *Store) read() (file, error) {
	bad := func(format string, args ...any) (file, error) {
		return file{}, fmt.Errorf("%w: %s", ErrUnreadable, fmt.Sprintf(format, args...))
	}
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return bad("%v", err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return file{Version: 1, Notes: map[string]Note{}}, nil
	}
	if err != nil {
		return bad("%v", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return bad("%v", err)
	}
	if len(raw) > maxFileBytes {
		return bad("larger than %d bytes", maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return bad("%v", err)
	}
	if d.More() {
		return bad("more than one JSON value")
	}
	if v.Version != 1 {
		return bad("version %d", v.Version)
	}
	if v.Notes == nil {
		v.Notes = map[string]Note{}
	}
	for id, n := range v.Notes {
		if !accountID.MatchString(id) {
			return bad("%q is not a hosting account id", id)
		}
		if clean, err := Clean(n.Text); err != nil || clean != n.Text || clean == "" {
			return bad("the note kept for %s is not one the panel writes", id)
		}
		if n.Revision == 0 || n.Revision > v.Changes {
			return bad("the note kept for %s has revision %d of %d", id, n.Revision, v.Changes)
		}
	}
	return v, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/plans does.
func (s *Store) write(v file) error {
	v.Version = 1
	var raw bytes.Buffer
	e := json.NewEncoder(&raw)
	// The file is never a page: letters such as < stay one byte each.
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(v); err != nil {
		return err
	}
	if raw.Len() > maxFileBytes {
		return ErrFull
	}
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, fileName+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	err = f.Chmod(0600)
	if err == nil {
		_, err = f.Write(raw.Bytes())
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
