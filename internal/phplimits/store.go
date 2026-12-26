// Package phplimits keeps how far a customer may change its own website's
// PHP settings: the highest value an admin allows for each of the settings
// a website's page can change. A setting without one is the admin's alone,
// and until an admin saves any, all of them are. The panel keeps it in one
// private JSON file and checks a customer's change against it; the root
// broker, which checks every value itself, has no part in it.
package phplimits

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
	"runtime"
	"strings"
	"sync"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/securestate"
)

// fileName is the record's file in the store's folder; maxFileBytes bounds
// what a read takes from it.
const (
	fileName     = "limits.json"
	maxFileBytes = 4 << 10
)

// Limits is the highest value a customer may set, by the setting's name
// (hostaccounts.PHPSettingNames). A name that is missing is not the
// customer's to change.
type Limits map[string]string

// Saved is the Limits as stored, with the revision a save must name.
// Revision 0 is a record that was never saved.
type Saved struct {
	Limits   Limits
	Revision uint64
}

// file is the record on disk.
type file struct {
	Version  int    `json:"version"`
	Revision uint64 `json:"revision"`
	Limits   Limits `json:"limits"`
}

// ValueError is a limit the record cannot hold, and why, in a sentence.
type ValueError struct {
	Name   string
	Reason string
}

func (e *ValueError) Error() string { return e.Reason }

var (
	// ErrStale: the record was saved by someone else after the revision the
	// save named; nothing was changed.
	ErrStale = errors.New("phplimits: the record changed since it was read")
	// ErrUnreadable: the file is there but is not a record this package
	// wrote. It is never read as a record without limits to change, and a
	// save does not replace it.
	ErrUnreadable = errors.New("phplimits: the saved record could not be read")
)

// check holds each limit to the rules of the setting it is for, as an admin
// may set it on a website with the most memory one can have, and gives the
// record's form: each size's unit upper case, no empty entry. An empty value
// is no limit given, as a missing one is.
func check(in Limits) (Limits, error) {
	out := Limits{}
	settings := []hostaccounts.PHPSettingInput{}
	for _, name := range hostaccounts.PHPSettingNames {
		if value := in[name]; value != "" {
			settings = append(settings, hostaccounts.PHPSettingInput{Name: name, Value: value})
			out[name] = strings.ToUpper(value)
		}
	}
	for name := range in {
		if !hostaccounts.IsPHPSettingName(name) {
			return nil, &ValueError{name, "This is not a PHP setting a website's page can change."}
		}
	}
	if problems := hostaccounts.CheckPHPSettingsInput(settings, hostaccounts.MaxMemoryMiB); len(problems) > 0 {
		// The highest memory here is any website's, not one's.
		p := problems[0]
		return nil, &ValueError{settings[p.Index].Name, strings.Replace(p.Message, " (this website's memory)", "", 1)}
	}
	return out, nil
}

// Store keeps the record in one file in a private folder. One Store per
// folder: its mutex orders reads and saves within the panel.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open makes or opens the store's private folder (0700). The record itself
// is read on each Read, so a file that cannot be read does not stop the
// panel from starting: the admin sees the problem on Settings, and no
// customer changes a PHP setting until it is put right.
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
// record as saved now; a value that cannot be used is a *ValueError; an
// unreadable file is ErrUnreadable and stays as it is.
func (s *Store) Save(l Limits, expected uint64) (Saved, error) {
	limits, err := check(l)
	if err != nil {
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
	next := Saved{Limits: limits, Revision: current.Revision + 1}
	raw, err := json.MarshalIndent(file{Version: 1, Revision: next.Revision, Limits: limits}, "", "  ")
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
		return Saved{Limits: Limits{}}, nil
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
	if v.Version != 1 || v.Revision == 0 || v.Limits == nil {
		return Saved{}, fmt.Errorf("%w: version %d, revision %d", ErrUnreadable, v.Version, v.Revision)
	}
	limits, err := check(v.Limits)
	if err != nil {
		return Saved{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if !maps.Equal(limits, v.Limits) {
		return Saved{}, fmt.Errorf("%w: a limit is not in the form a save writes", ErrUnreadable)
	}
	return Saved{Limits: limits, Revision: v.Revision}, nil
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
