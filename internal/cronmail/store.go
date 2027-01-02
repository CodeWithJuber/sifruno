// Package cronmail writes to a customer when a cron job of their website
// fails: one email for each website, naming the jobs that began to fail. It
// is off until an admin turns it on, and sends through the admin's email
// account (internal/outmail).
//
// How a job's last run ended is what the website itself reports (the Cron
// jobs page reads the same). An email names a job by its schedule, when it ran
// and its exit code, never by its command or what it printed: both can hold
// passwords. What is kept on disk names a job by a hash of the two.
//
// The file is beside the one of the disk space emails (internal/spacemail),
// so that whatever saves and brings back that folder carries it too.
package cronmail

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
	"time"

	"sifruno/internal/securestate"
)

const (
	fileName = "cron.json"
	// Each of the server's 2000 websites at most, with its 50 jobs for one
	// address, fits.
	maxFileBytes = 4 << 20
	// What was sent is kept for the admin to look up, for keepSent: the last
	// maxSent that arrived, and the last maxFailed that did not.
	maxSent   = 20
	maxFailed = 100
	keepSent  = 30 * 24 * time.Hour
)

var (
	// ErrStale: another admin saved after the revision the save named;
	// nothing was changed.
	ErrStale = errors.New("cronmail: the setting changed since it was read")
	// ErrUnreadable: the file is there but is not one this package wrote. It
	// is never read as off and unsaved, and nothing is sent or replaced.
	ErrUnreadable = errors.New("cronmail: the saved setting could not be read")
)

// Sent is how the last email about one website to one address went.
type Sent struct {
	At      time.Time `json:"at"`
	Website string    `json:"website"`
	Domain  string    `json:"domain"`
	Address string    `json:"address"`
	// Jobs is how many failed cron jobs it named.
	Jobs      int  `json:"jobs"`
	Delivered bool `json:"delivered"`
	// Unknown: handed over and never answered for, so it may have arrived.
	// It is not sent again.
	Unknown bool `json:"unknown"`
	// Again: it did not go out, and the panel tries again by itself.
	Again     bool   `json:"again"`
	Reason    string `json:"reason"`
	Technical string `json:"technical"`
}

// told is what one address knows about one website.
type told struct {
	Website string `json:"website"`
	Address string `json:"address"`
	// At is when it was last written to about the website.
	At time.Time `json:"at"`
	// Jobs are the failing jobs it was told of and that have not worked
	// since, each by the hash of its schedule and command.
	Jobs []string `json:"jobs"`
	// Held are the failing jobs of an email that was refused for good, by the
	// same hash. It was not told of them: the next email names them too, but
	// they alone bring none through the same account.
	Held []string `json:"held,omitempty"`
	// Refused is the revision of the email account through which the last one
	// was refused for good; 0 when it was not. Another account, or the same
	// one saved again, may be taken, so the address is then told after all.
	Refused uint64 `json:"refused,omitempty"`
}

// record is everything kept. Revision counts the admin's saves only.
type record struct {
	Enabled  bool   `json:"enabled"`
	Revision uint64 `json:"revision"`
	Told     []told `json:"told"`
	Sent     []Sent `json:"sent"`
}

type file struct {
	Version int `json:"version"`
	record
}

func (s *Sender) path() string { return filepath.Join(s.dir, fileName) }

// read returns the record; a missing file is an empty one. Called with s.mu
// held.
func (s *Sender) read() (record, error) {
	path := s.path()
	if err := securestate.CheckPath(path); err != nil {
		return record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return record{}, nil
	}
	if err != nil {
		return record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if len(raw) > maxFileBytes {
		return record{}, fmt.Errorf("%w: larger than %d bytes", ErrUnreadable, maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if d.More() {
		return record{}, fmt.Errorf("%w: more than one JSON value", ErrUnreadable)
	}
	if v.Version != 1 || v.Revision == 0 {
		return record{}, fmt.Errorf("%w: version %d, revision %d", ErrUnreadable, v.Version, v.Revision)
	}
	return v.record, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/spacemail does. A record
// too large to be read again is not written. Called with s.mu held.
func (s *Sender) write(r record) error {
	raw, err := json.Marshal(file{Version: 1, record: r})
	if err != nil {
		return err
	}
	if len(raw) >= maxFileBytes {
		return fmt.Errorf("cronmail: the record would be larger than %d bytes", maxFileBytes)
	}
	path := s.path()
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
