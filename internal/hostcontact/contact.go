// Package hostcontact keeps the host's own name and support contact: the
// business that runs this server, as its customers know it. An admin sets it
// on the panel's Settings page and every customer sees it where the panel
// says "your host". The panel keeps it in one private JSON file; the root
// broker has no part in it.
package hostcontact

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/securestate"
)

// The longest each field may be, in bytes.
const (
	MaxName  = 80
	MaxEmail = 254
	MaxPhone = 40
	MaxURL   = 2048
)

// fileName is the record's file in the store's folder; maxFileBytes bounds
// what a read takes from it.
const (
	fileName     = "contact.json"
	maxFileBytes = 16 << 10
)

// Contact is the host's name and support contact. Every field is optional;
// an empty Contact means nothing is set.
type Contact struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Phone string `json:"phone"`
	URL   string `json:"url"`
}

// Saved is the Contact as stored, with the revision a save must name.
// Revision 0 is a record that was never saved.
type Saved struct {
	Contact
	Revision uint64 `json:"revision"`
}

// file is the record on disk.
type file struct {
	Version  int     `json:"version"`
	Revision uint64  `json:"revision"`
	Contact  Contact `json:"contact"`
}

// FieldError is a field the record cannot hold, and why, in words a person
// reads after the field's label.
type FieldError struct {
	Field  string // name, email, phone or url
	Reason string
}

func (e *FieldError) Error() string { return e.Field + " " + e.Reason }

var (
	// ErrStale: the record was saved by someone else after the revision the
	// save named; nothing was changed.
	ErrStale = errors.New("hostcontact: the record changed since it was read")
	// ErrUnreadable: the file is there but is not a record this package
	// wrote. It is never read as an empty record, and a save does not
	// replace it.
	ErrUnreadable = errors.New("hostcontact: the saved record could not be read")
)

// Validate checks every field: valid UTF-8, no control characters, no space
// at either end, within its length, and its own shape. The server refuses
// rather than repairs; the panel trims before it sends.
func Validate(c Contact) error {
	for _, f := range []struct {
		name, value string
		max         int
		shape       func(string) string
	}{
		{"name", c.Name, MaxName, nil},
		{"email", c.Email, MaxEmail, emailShape},
		{"phone", c.Phone, MaxPhone, phoneShape},
		{"url", c.URL, MaxURL, urlShape},
	} {
		if f.value == "" {
			continue
		}
		switch {
		case !utf8.ValidString(f.value):
			return &FieldError{f.name, "is not valid text."}
		case strings.ContainsFunc(f.value, unicode.IsControl):
			return &FieldError{f.name, "has a control character, such as a line break or a tab."}
		case strings.TrimSpace(f.value) != f.value:
			return &FieldError{f.name, "starts or ends with a space."}
		case len(f.value) > f.max:
			return &FieldError{f.name, fmt.Sprintf("is longer than %d bytes.", f.max)}
		}
		if f.shape != nil {
			if why := f.shape(f.value); why != "" {
				return &FieldError{f.name, why}
			}
		}
	}
	return nil
}

// emailShape is a plain, strict check: one @ with text on each side, and no
// spaces. Whether the address receives mail is the host's to know.
func emailShape(s string) string {
	local, domain, found := strings.Cut(s, "@")
	if !found || local == "" || domain == "" || strings.Contains(domain, "@") || strings.ContainsFunc(s, unicode.IsSpace) {
		return "must be one email address, such as support@example.com."
	}
	return ""
}

// phoneShape allows digits, spaces and + - ( ) . with at least one digit.
func phoneShape(s string) string {
	digit := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r == ' ' || r == '+' || r == '-' || r == '(' || r == ')' || r == '.':
		default:
			return "may hold only digits, spaces and + - ( ) ."
		}
	}
	if !digit {
		return "must have at least one digit."
	}
	return ""
}

// urlShape takes only an absolute https:// address with a host and no user
// name or password: a customer opens it from the panel, so nothing else
// (http:, javascript:, data:, a relative address) may become a link.
// Backslashes and spaces are refused because browsers read them differently
// from Go.
func urlShape(s string) string {
	const why = "must be a whole https:// address, such as https://example.com/support, without a user name or password."
	if !strings.HasPrefix(s, "https://") || strings.ContainsAny(s, "\\") || strings.ContainsFunc(s, unicode.IsSpace) {
		return why
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Hostname() == "" {
		return why
	}
	return ""
}

// Store keeps the record in one file in a private folder. One Store per
// folder: its mutex orders reads and saves within the panel.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open makes or opens the store's private folder (0700). The record itself
// is read on each Read, so a file that cannot be read does not stop the
// panel from starting: the admin sees the problem on Settings.
func Open(dir string) (*Store, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Read returns the saved record. A missing file is an empty record at
// revision 0; a file that cannot be read is ErrUnreadable.
func (s *Store) Read() (Saved, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// Save replaces the record when expected is the saved revision, and
// returns it at the next revision. A stale revision is ErrStale with the
// record as saved now; an invalid field is a *FieldError; an unreadable
// file is ErrUnreadable and stays as it is.
func (s *Store) Save(c Contact, expected uint64) (Saved, error) {
	if err := Validate(c); err != nil {
		return Saved{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.read()
	if err != nil {
		return Saved{}, err
	}
	if current.Revision != expected {
		return current, ErrStale
	}
	next := Saved{Contact: c, Revision: current.Revision + 1}
	raw, err := json.MarshalIndent(file{Version: 1, Revision: next.Revision, Contact: c}, "", "  ")
	if err != nil {
		return Saved{}, err
	}
	if err := s.write(append(raw, '\n')); err != nil {
		return Saved{}, err
	}
	return next, nil
}

// Path is the record's file, for an admin's Technical details.
func (s *Store) Path() string { return filepath.Join(s.dir, fileName) }

func (s *Store) read() (Saved, error) {
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return Saved{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Saved{}, nil
	}
	if err != nil {
		return Saved{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return Saved{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if len(raw) > maxFileBytes {
		return Saved{}, fmt.Errorf("%w: larger than %d bytes", ErrUnreadable, maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return Saved{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if d.More() {
		return Saved{}, fmt.Errorf("%w: more than one JSON value", ErrUnreadable)
	}
	if v.Version != 1 || v.Revision == 0 {
		return Saved{}, fmt.Errorf("%w: version %d, revision %d", ErrUnreadable, v.Version, v.Revision)
	}
	if err := Validate(v.Contact); err != nil {
		return Saved{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	return Saved{Contact: v.Contact, Revision: v.Revision}, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/operator does.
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
