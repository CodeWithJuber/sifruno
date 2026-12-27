// Package aihelp asks a language model to explain a website's error log, for
// an admin who turned that on. It connects to one service the admin names,
// Claude or one that speaks the OpenAI chat format: when an admin presses a
// button, and by itself only for the websites where an admin let AI help
// raise PHP limits (internal/aiauto). The text it sends is made by the panel
// (internal/logclean); this package runs nothing and changes nothing.
//
// The settings are one private file (0600, in a 0700 folder). The key is in
// it and nowhere else: View has no field for it, and nothing here puts it in
// an error, a log line or a result.
package aihelp

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/securestate"
)

// The kinds of service.
const (
	KindClaude = "claude" // Claude (Anthropic), at its one address
	KindOther  = "other"  // another service that speaks the OpenAI chat format
)

const (
	claudeURL    = "https://api.anthropic.com"
	fileName     = "settings.json"
	maxFileBytes = 64 << 10
)

// Settings is what is saved. Kind "" means AI help is off.
type Settings struct {
	Kind string `json:"kind"`
	// Address is the other service's base URL; "" for Claude.
	Address string `json:"address"`
	Key     string `json:"key"`
	Model   string `json:"model"`
	// Revision counts the saves; a save must name it.
	Revision uint64 `json:"revision"`
}

// On reports whether AI help is turned on.
func (s Settings) On() bool { return s.Kind != "" }

// View is what may be shown: everything but the key.
type View struct {
	Kind, Address, Model string
	KeySaved             bool
	Revision             uint64
}

// View is the settings without the key.
func (s Settings) View() View {
	return View{Kind: s.Kind, Address: s.Address, Model: s.Model, KeySaved: s.Key != "", Revision: s.Revision}
}

// Service is the service's name as a person reads it.
func (s Settings) Service() string {
	if s.Kind == KindClaude {
		return "Claude (Anthropic)"
	}
	return s.Host()
}

// Host is the host the text goes to, with its port when the address has one.
func (s Settings) Host() string {
	u, err := url.Parse(s.base())
	if err != nil {
		return ""
	}
	return u.Host
}

// Local reports whether the text stays on this server: the address is
// loopback.
func (s Settings) Local() bool {
	u, err := url.Parse(s.base())
	if err != nil {
		return false
	}
	return loopbackName(u.Hostname())
}

func (s Settings) base() string {
	if s.Kind == KindClaude {
		return claudeURL
	}
	return s.Address
}

func loopbackName(host string) bool {
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// Change is a save, or what "Load models" is asked with. Key nil keeps the
// saved one.
type Change struct {
	Kind, Address, Model string
	Key                  *string
}

// FieldError is a change that cannot be saved; Reason follows the field's
// name in a sentence.
type FieldError struct{ Field, Reason string }

func (e *FieldError) Error() string { return "aihelp: " + e.Field + " " + e.Reason }

func field(name, reason string) error { return &FieldError{name, reason} }

var (
	// ErrStale: the settings were saved after the caller read them.
	ErrStale = errors.New("aihelp: the settings changed since they were read")
	// ErrUnreadable: the file is there and is not one the panel wrote. It is
	// never read as AI help being off.
	ErrUnreadable = errors.New("aihelp: the settings file cannot be read")
)

// address checks the other service's base URL and writes it one way: no
// trailing slash, and without the /v1 the paths start with.
func address(raw string) (string, error) {
	bad := field("address", "must be a web address, such as https://ai.example.com or http://127.0.0.1:11434.")
	raw = strings.TrimSpace(raw)
	if len(raw) > 500 || strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r > unicode.MaxASCII }) {
		return "", bad
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") || u.RawPath != "" {
		return "", bad
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", bad
		}
	}
	if u.Scheme == "http" && !loopbackName(u.Hostname()) {
		return "", field("address", "must start with https://. Plain http is only for a service on this server itself, such as http://127.0.0.1:11434.")
	}
	path := strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/v1")
	return u.Scheme + "://" + strings.ToLower(u.Host) + strings.TrimRight(path, "/"), nil
}

// connection checks where a change connects and with which key, taking the
// saved key only for the same service at the same address: otherwise whoever
// reaches the page could have it sent to a server of theirs.
func connection(c Change, saved Settings) (Settings, error) {
	s := Settings{Kind: c.Kind}
	switch c.Kind {
	case KindClaude:
	case KindOther:
		var err error
		if s.Address, err = address(c.Address); err != nil {
			return s, err
		}
	default:
		return s, field("kind", "must be Claude or another service.")
	}
	if c.Key != nil {
		s.Key = *c.Key
		if len(s.Key) > 1024 || strings.ContainsFunc(s.Key, func(r rune) bool { return r <= ' ' || r >= 0x7f }) {
			return s, field("key", "must be the key alone, without spaces or line breaks.")
		}
	} else if saved.On() && saved.Kind == s.Kind && saved.Address == s.Address {
		s.Key = saved.Key
	} else if saved.Key != "" {
		if s.Kind == KindClaude {
			return s, field("key", "is needed again, because the service changed.")
		}
		return s, field("key", "is needed again, because the service or its address changed. If the new one needs none, save it with an empty key.")
	}
	if s.Kind == KindClaude && s.Key == "" {
		return s, field("key", "is needed for Claude.")
	}
	return s, nil
}

func settingsOf(c Change, saved Settings) (Settings, error) {
	s, err := connection(c, saved)
	if err != nil {
		return s, err
	}
	s.Model = c.Model
	if !validModel(s.Model) {
		return s, field("model", "must be picked from the list: press Load models.")
	}
	return s, nil
}

func validModel(id string) bool {
	return id != "" && len(id) <= 200 && utf8.ValidString(id) && !strings.ContainsFunc(id, func(r rune) bool { return !unicode.IsGraphic(r) })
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

// Read returns the settings; a missing file is off, revision 0.
func (s *Store) Read() (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// Connection is the settings a change would connect with, saving nothing:
// what "Load models" uses.
func (s *Store) Connection(c Change) (Settings, error) {
	saved, err := s.Read()
	if err != nil {
		return Settings{}, err
	}
	return connection(c, saved)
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

// TurnOff forgets the service and its key.
func (s *Store) TurnOff(expected uint64) (Settings, error) {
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
	if err := s.write(next); err != nil {
		return saved, err
	}
	// A write that was cut off may have left a file with the key beside it.
	left, _ := filepath.Glob(s.Path() + ".tmp-*")
	for _, path := range left {
		_ = os.Remove(path)
	}
	return next, nil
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
	if v.On() {
		c := Change{Kind: v.Kind, Address: v.Address, Model: v.Model, Key: &v.Key}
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
