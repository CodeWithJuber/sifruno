package mailmove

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
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/securestate"
)

// What is kept: one file for each website whose old mail is to be copied,
// <account id>.json in the panel's own private folder. A panel that does not
// know the folder starts without it.

const (
	fileVersion  = 1
	maxFileBytes = 64 << 10
	// maxNames is how many mailboxes a website may have (hostaccounts).
	maxNames = 100
	maxActor = 120
)

// saved is a file's content: what was asked for and is not done.
type saved struct {
	Version   int    `json:"version"`
	AccountID string `json:"account_id"`
	// Migration is the connection to the old server, Actor who asked last.
	Migration string    `json:"migration"`
	Actor     string    `json:"actor"`
	AskedAt   time.Time `json:"asked_at"`
	// Names are the mailboxes still to copy, the next one first.
	Names []string `json:"names"`
	// Stopping: Stop was pressed, and the account service has not said yet
	// that nothing runs any more.
	Stopping bool `json:"stopping,omitempty"`
}

var (
	idPattern   = regexp.MustCompile(`^[a-f0-9]{32}$`)
	namePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9._-]{0,62}[a-z0-9])?$`)
)

func validNames(names []string) bool {
	seen := map[string]bool{}
	for _, name := range names {
		if !namePattern.MatchString(name) || seen[name] {
			return false
		}
		seen[name] = true
	}
	return len(names) <= maxNames
}

func (s saved) valid(id string) bool {
	return s.Version == fileVersion && s.AccountID == id && idPattern.MatchString(id) && validNames(s.Names) && !s.AskedAt.IsZero() &&
		s.Actor != "" && len(s.Actor) <= maxActor && (s.Stopping || len(s.Names) > 0 && idPattern.MatchString(s.Migration))
}

func (r *Runner) path(id string) string { return filepath.Join(r.dir, id+".json") }

// load reads every file. One that cannot be read is named in the log and
// left as it is: it is a list of work, which a person can ask for again.
func (r *Runner) load() error {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".json.tmp-") {
			// Cut off while it was written: the file beside it is whole.
			_ = os.Remove(filepath.Join(r.dir, e.Name()))
		}
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !idPattern.MatchString(id) {
			continue
		}
		s, err := read(r.path(id))
		if err == nil && !s.valid(id) {
			err = errors.New("not a file this panel wrote")
		}
		if err != nil {
			r.log(fmt.Sprintf("mail copy: %s could not be read, so its copy does not go on by itself: %v", r.path(id), err))
			continue
		}
		r.jobs[id] = &job{saved: s}
	}
	return nil
}

func read(path string) (saved, error) {
	if err := securestate.CheckPath(path); err != nil {
		return saved{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return saved{}, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return saved{}, err
	}
	if len(raw) > maxFileBytes {
		return saved{}, errors.New("too large")
	}
	var s saved
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return saved{}, err
	}
	return s, nil
}

// save replaces the website's file whole: a new 0600 file beside it, synced,
// then renamed over it. The copy of the panel's state leaves out a name with
// ".tmp-" (panelstate).
func (r *Runner) save(s saved) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	path := r.path(s.AccountID)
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
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	r.syncDir()
	return nil
}

func (r *Runner) erase(id string) error {
	if err := os.Remove(r.path(id)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	r.syncDir()
	return nil
}

func (r *Runner) syncDir() {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(r.dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// copyOf is where the mailbox name of an answer stands.
func copyOf(m hostaccounts.MailMove, name string) (c *hostaccounts.MailCopy, there bool) {
	for _, box := range m.Mailboxes {
		if box.Name == name {
			return box.Copy, true
		}
	}
	return nil, false
}

// running is true while the answer says that a mailbox is being copied.
func running(m hostaccounts.MailMove) bool {
	for _, box := range m.Mailboxes {
		if box.Copy != nil && box.Copy.State == hostaccounts.CopyRunning {
			return true
		}
	}
	return false
}
