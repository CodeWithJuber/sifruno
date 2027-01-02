// Package outmail sends email through an account the admin enters: one SMTP
// server, a user name and a password. It knows nothing about what is sent;
// the alerts (internal/alerts) are its first user.
//
// The settings are one private file (0600, in a 0700 folder). The password
// is in it and nowhere else: View has no field for it, and nothing here puts
// it in an error, a log line or a result.
package outmail

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"
	"sifruno/internal/securestate"
)

// How the connection is encrypted. There is no plain-text choice.
const (
	SecurityTLS      = "tls"      // TLS from the first byte (port 465)
	SecurityStartTLS = "starttls" // STARTTLS before anything else (port 587)
)

const (
	fileName     = "settings.json"
	maxFileBytes = 64 << 10
)

// Settings is the saved account. Server "" means none is saved.
type Settings struct {
	Server      string `json:"server"`
	Port        int    `json:"port"`
	Security    string `json:"security"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	FromName    string `json:"from_name"`
	FromAddress string `json:"from_address"`
	// Revision counts the saves; a save must name it.
	Revision uint64 `json:"revision"`
}

// View is what may be shown: everything but the password.
type View struct {
	Server, Security, Username, FromName, FromAddress string
	Port                                              int
	PasswordSaved                                     bool
	Revision                                          uint64
}

// Set reports whether an account is saved.
func (s Settings) Set() bool { return s.Server != "" }

// View is the settings without the password.
func (s Settings) View() View {
	return View{Server: s.Server, Port: s.Port, Security: s.Security, Username: s.Username, FromName: s.FromName, FromAddress: s.FromAddress, PasswordSaved: s.Password != "", Revision: s.Revision}
}

var (
	// ErrStale: the settings were saved after the revision the save named.
	ErrStale = errors.New("outmail: the settings changed since they were read")
	// ErrUnreadable: the file is there but is not one this package wrote.
	// It is never read as empty, and nothing replaces it.
	ErrUnreadable = errors.New("outmail: the saved settings could not be read")
)

// FieldError says which field cannot be saved and why, as a sentence that
// follows the field's name. It never holds the value.
type FieldError struct{ Field, Reason string }

func (e *FieldError) Error() string { return e.Field + " " + e.Reason }

func field(name, reason string) error { return &FieldError{name, reason} }

// Change is a save. Password nil keeps the saved one, which is only allowed
// while the server name and the user name stay as they are: otherwise whoever
// reaches the page could have the saved password sent to a server of theirs.
type Change struct {
	Server, Security, Username, FromName, FromAddress string
	Port                                              int
	Password                                          *string
}

// oneLine reports text without control characters or line separators.
func oneLine(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	})
}

func validHost(s string) bool {
	if net.ParseIP(s) != nil {
		return true
	}
	if s == "" || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(s, "."), ".") {
		if label == "" || len(label) > 63 || strings.ContainsFunc(label, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_')
		}) {
			return false
		}
	}
	return true
}

// ValidAddress reports whether s is one bare email address the panel can
// send to or from: ASCII, no name, no angle brackets, no line breaks.
func ValidAddress(s string) bool {
	if len(s) > 254 || !oneLine(s) || strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII || r == ' ' || r == '<' || r == '>' }) {
		return false
	}
	a, err := mail.ParseAddress(s)
	return err == nil && a.Name == "" && a.Address == s
}

// PlainAddress is the address as mail servers take it: a domain in letters
// other than a to z has such a form (xn--), what is before the @ has none.
func PlainAddress(address string) (string, error) {
	local, domain, _ := strings.Cut(address, "@")
	if strings.ContainsFunc(domain, func(r rune) bool { return r > unicode.MaxASCII }) {
		plain, err := idna.Lookup.ToASCII(domain)
		if err != nil {
			return "", err
		}
		domain = plain
	}
	out := local + "@" + domain
	if !ValidAddress(out) {
		return "", errors.New("not an address the panel can send to")
	}
	return out, nil
}

// settingsOf checks a change and makes the settings it asks for, taking the
// password from saved when the change may keep it.
func settingsOf(c Change, saved Settings) (Settings, error) {
	s := Settings{Server: strings.ToLower(c.Server), Port: c.Port, Security: c.Security, Username: c.Username, FromName: c.FromName, FromAddress: c.FromAddress}
	switch {
	case !validHost(s.Server):
		return s, field("server", "must be a host name, such as smtp.example.com, or an IP address.")
	case s.Port < 1 || s.Port > 65535:
		return s, field("port", "must be a number from 1 to 65535.")
	case s.Security != SecurityTLS && s.Security != SecurityStartTLS:
		return s, field("security", "must be TLS from the start or STARTTLS.")
	case s.Username == "" || len(s.Username) > 320 || !oneLine(s.Username):
		return s, field("username", "must be one line of at most 320 characters.")
	case utf8.RuneCountInString(s.FromName) > 100 || !oneLine(s.FromName):
		return s, field("from_name", "must be one line of at most 100 characters.")
	case !ValidAddress(s.FromAddress):
		return s, field("from_address", "must be one email address, such as panel@example.com.")
	}
	if c.Password != nil {
		s.Password = *c.Password
		if s.Password == "" || len(s.Password) > 1024 || !utf8.ValidString(s.Password) || strings.ContainsAny(s.Password, "\x00\r\n") {
			return s, field("password", "must be one line of at most 1024 bytes.")
		}
		return s, nil
	}
	if !saved.Set() || saved.Password == "" {
		return s, field("password", "is needed: none is saved.")
	}
	if s.Server != saved.Server || s.Username != saved.Username {
		return s, field("password", "is needed again, because the server name or the user name changed.")
	}
	s.Password = saved.Password
	return s, nil
}

type file struct {
	Version int `json:"version"`
	Settings
}

// Store keeps the settings in one file. One Store per folder.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open makes or opens the store's private folder. The file is read on each
// Read, so a damaged one does not stop the panel from starting.
func Open(dir string) (*Store, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Path is the settings file, for an admin's Technical details.
func (s *Store) Path() string { return filepath.Join(s.dir, fileName) }

// Read returns the settings; a missing file is none saved, revision 0.
func (s *Store) Read() (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// Save writes the change if expected is the saved revision.
func (s *Store) Save(c Change, expected uint64) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, err := s.read()
	if err != nil {
		return Settings{}, err
	}
	if saved.Revision != expected {
		return saved, ErrStale
	}
	next, err := settingsOf(c, saved)
	if err != nil {
		return saved, err
	}
	next.Revision = saved.Revision + 1
	return next, s.write(next)
}

// Remove forgets the account, the password with it.
func (s *Store) Remove(expected uint64) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, err := s.read()
	if err != nil {
		return Settings{}, err
	}
	if saved.Revision != expected {
		return saved, ErrStale
	}
	next := Settings{Revision: saved.Revision + 1}
	return next, s.write(next)
}

func (s *Store) read() (Settings, error) {
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return Settings{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return Settings{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	// The reasons below quote nothing from the file.
	if len(raw) > maxFileBytes || d.Decode(&v) != nil || d.More() {
		return Settings{}, fmt.Errorf("%w: not the panel's JSON", ErrUnreadable)
	}
	if v.Version != 1 {
		return Settings{}, fmt.Errorf("%w: version %d", ErrUnreadable, v.Version)
	}
	if v.Set() {
		c := Change{Server: v.Server, Port: v.Port, Security: v.Security, Username: v.Username, FromName: v.FromName, FromAddress: v.FromAddress, Password: &v.Password}
		if _, err := settingsOf(c, Settings{}); err != nil {
			return Settings{}, fmt.Errorf("%w: a saved field is not one the panel writes", ErrUnreadable)
		}
	}
	return v.Settings, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one.
func (s *Store) write(v Settings) error {
	raw, err := json.Marshal(file{Version: 1, Settings: v})
	if err != nil {
		return err
	}
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := path + ".tmp-" + hex.EncodeToString(suffix)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = f.Chmod(0600)
	if err == nil {
		_, err = f.Write(append(raw, '\n'))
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
	if runtime.GOOS != "windows" {
		if d, err := os.Open(s.dir); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}
