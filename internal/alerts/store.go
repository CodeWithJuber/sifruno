package alerts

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
	"time"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/securestate"
)

// MaxWebhook is the longest webhook address, in bytes.
const MaxWebhook = 2048

// Allow both current and reported findings for 2,000 websites, each
// with simultaneous disk, certificate and backup problems.
const (
	fileName     = "alerts.json"
	maxFileBytes = 16 << 20
)

// Delivery is the outcome of the last message sent, a test or not. Reason
// is the panel's own words, never the receiver's answer or the address.
type Delivery struct {
	At        time.Time `json:"at"`
	Test      bool      `json:"test"`
	Delivered bool      `json:"delivered"`
	Status    int       `json:"status"`
	Reason    string    `json:"reason"`
}

// Record is everything the store keeps.
type Record struct {
	// Enabled and Webhook are the admin's settings; Revision counts their
	// saves (an evaluation does not change it), and a save must name it.
	Enabled  bool   `json:"enabled"`
	Webhook  string `json:"webhook"`
	Revision uint64 `json:"revision"`
	// Current is what the last evaluation found, at CheckedAt.
	Current   []Finding `json:"current"`
	CheckedAt time.Time `json:"checked_at"`
	// Reported is what the last delivered message left the receiver
	// knowing: a delivery that fails leaves it, so the next run tries again.
	Reported     []Finding `json:"reported"`
	LastDelivery *Delivery `json:"last_delivery"`
}

// WebhookHost is the saved address's host name, which the panel may show;
// "" when none is saved.
func (r Record) WebhookHost() string {
	if r.Webhook == "" {
		return ""
	}
	u, err := url.Parse(r.Webhook)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

type file struct {
	Version int `json:"version"`
	Record
}

var (
	// ErrStale: the settings were saved by someone else after the revision
	// the save named; nothing was changed.
	ErrStale = errors.New("alerts: the settings changed since they were read")
	// ErrUnreadable: the file is there but is not a record this package
	// wrote. It is never read as empty, and nothing replaces it.
	ErrUnreadable = errors.New("alerts: the saved record could not be read")
	// ErrWebhook: the address is not one the panel sends to. Its text never
	// holds the address.
	ErrWebhook = errors.New("the address must be a whole https:// address, such as https://hooks.example.com/services/…, without a user name or password, spaces or line breaks, and at most 2048 characters")
)

// ValidWebhook checks the address's shape as the host contact's support
// page is checked: an absolute https:// address with a host and no user
// name or password; no control characters, spaces or backslashes.
func ValidWebhook(s string) error {
	if !utf8.ValidString(s) || len(s) > MaxWebhook || !strings.HasPrefix(s, "https://") || strings.ContainsAny(s, "\\") || strings.ContainsFunc(s, unicode.IsSpace) || strings.ContainsFunc(s, unicode.IsControl) {
		return ErrWebhook
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Hostname() == "" {
		return ErrWebhook
	}
	return nil
}

// Store keeps the record in one 0600 file in a private (0700) folder. One
// Store per folder: its mutex orders reads and writes within the panel.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open makes or opens the store's private folder. The record is read on
// each Read, so a damaged file does not stop the panel from starting.
func Open(dir string) (*Store, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Path is the record's file, for an admin's Technical details.
func (s *Store) Path() string { return filepath.Join(s.dir, fileName) }

// Read returns the record; a missing file is an empty record (off, no
// address, revision 0).
func (s *Store) Read() (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// SaveSettings sets on/off and, when webhook is not nil, the address (""
// removes it), if expected is the saved revision. It answers the record at
// the next revision; a stale revision is ErrStale with the record as it is.
// A changed address forgets what was reported: the new receiver has been
// told nothing, so the next run tells it everything that needs attention.
func (s *Store) SaveSettings(enabled bool, webhook *string, expected uint64) (Record, error) {
	if webhook != nil && *webhook != "" {
		if err := ValidWebhook(*webhook); err != nil {
			return Record{}, err
		}
	}
	return s.update(func(r *Record) error {
		if r.Revision != expected {
			return ErrStale
		}
		r.Enabled = enabled
		if webhook != nil {
			if *webhook != r.Webhook {
				r.Reported = nil
			}
			r.Webhook = *webhook
		}
		r.Revision++
		return nil
	})
}

// update reads, changes and writes the record under the lock. A change that
// fails writes nothing and answers the record as read.
func (s *Store) update(change func(*Record) error) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.read()
	if err != nil {
		return Record{}, err
	}
	before := r
	if err := change(&r); err != nil {
		return before, err
	}
	raw, err := json.Marshal(file{Version: 1, Record: r})
	if err != nil {
		return Record{}, err
	}
	if err := s.write(append(raw, '\n')); err != nil {
		return Record{}, err
	}
	return r, nil
}

func (s *Store) read() (Record, error) {
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, nil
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
	// The decoder's errors quote no values, so the address is not in them.
	if err := d.Decode(&v); err != nil {
		return Record{}, fmt.Errorf("%w: not the panel's JSON", ErrUnreadable)
	}
	if d.More() {
		return Record{}, fmt.Errorf("%w: more than one JSON value", ErrUnreadable)
	}
	if v.Version != 1 {
		return Record{}, fmt.Errorf("%w: version %d", ErrUnreadable, v.Version)
	}
	if v.Webhook != "" && ValidWebhook(v.Webhook) != nil {
		return Record{}, fmt.Errorf("%w: the saved address is not a whole https:// address", ErrUnreadable)
	}
	return v.Record, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/hostcontact does.
func (s *Store) write(raw []byte) error {
	if len(raw) > maxFileBytes {
		return fmt.Errorf("alerts: record exceeds %d bytes; previous record kept", maxFileBytes)
	}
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
