package acme

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"sifruno/internal/securestate"
)

const (
	recordsFile     = "certificates.json"
	recordsVersion  = 1
	maxRecordsBytes = 4 << 20
	privateFileMode = 0o600
	// holdsFile keeps the aliases left out of the sites' certificates
	// (aliasHold), and the sites whose refused Refresh the loop is to ask
	// again (record.Again), beside recordsFile, not in it: versions 0.1.0 and 0.2.0
	// read recordsFile refusing any field they do not know, and would set
	// the whole list aside.
	holdsFile    = "certificates-left-out.json"
	holdsVersion = 1
)

// record is one site the panel has tried to get a certificate for.
// NotAfter is zero until a certificate is installed.
type record struct {
	AccountID   string    `json:"account_id"`
	Domain      string    `json:"domain"`
	NotAfter    time.Time `json:"not_after"`
	LastAttempt time.Time `json:"last_attempt"`
	LastResult  string    `json:"last_result"`
	// Waiting are the site's aliases its last look left out of the
	// certificate because they did not reach this server.
	Waiting []string `json:"waiting,omitempty"`
	// Copied says the installed certificate, valid until NotAfter, is the
	// one copied from the site's old server when it moved here; the next
	// certificate the panel installs clears it.
	Copied bool `json:"copied,omitempty"`
	// Hold are the site's aliases left out of its certificate for a while;
	// it is saved in holdsFile, never in recordsFile.
	Hold aliasHold `json:"-"`
	// Again says a Refresh was refused as too soon and the renewal loop is
	// to ask when its wait is over. It is saved in holdsFile, never in
	// recordsFile.
	Again bool `json:"-"`
}

// aliasHold is a site's aliases the panel leaves out of its certificate
// for a while, because an order that named them failed: a CAA record for
// another authority, a name the authority refuses, a domain whose
// validation fails. Until then the site's certificate is asked for without
// them, so they do not fail an order at every look. It stands only while
// the site's domain and aliases are those it was made for.
type aliasHold struct {
	AccountID string `json:"account_id"`
	Domain    string `json:"domain"`
	// Aliases are the aliases left out, in the site's order.
	Aliases []string `json:"aliases"`
	// SiteAliases are all of the site's aliases when it was made, sorted.
	SiteAliases []string `json:"site_aliases"`
	// Reason is what stopped the order (ReasonOf), At when.
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	// Until: from then all of the site's domains are asked for again.
	Until time.Time `json:"until"`
}

// held reports whether h leaves any alias out.
func (h aliasHold) held() bool {
	return len(h.Aliases) > 0 && !h.Until.IsZero()
}

type holdsData struct {
	Version int         `json:"version"`
	Sites   []aliasHold `json:"sites"`
	// Again are the accounts of the records with Again set. A version
	// before 0.9.13 ignores it, and drops it when it writes the file.
	Again []string `json:"again,omitempty"`
}

type recordsData struct {
	Version int      `json:"version"`
	Sites   []record `json:"sites"`
}

// records is the panel's own small list of the certificates it got, in one
// private file replaced atomically on every change. Memory is the authority
// while the panel runs: a failed write is logged and the next write saves
// everything.
type records struct {
	path string
	log  io.Writer
	mu   sync.Mutex
	list []record
	// holdsPath is holdsFile; savedHolds what it holds, as written last,
	// so it is written only when a hold changes.
	holdsPath  string
	savedHolds []byte
}

// openRecords reads the list. A file that cannot be used is renamed to
// certificates.json.corrupt-<UTC time>, one line names it, and the list
// starts empty: the sites are found again when the wizard or a person adds
// them.
func openRecords(dir string, log io.Writer) (*records, error) {
	r := &records{path: filepath.Join(dir, recordsFile), holdsPath: filepath.Join(dir, holdsFile), log: log}
	if err := securestate.CheckPath(r.path); err != nil {
		return nil, err
	}
	if err := r.load(); err != nil {
		return nil, err
	}
	r.loadHolds()
	return r, nil
}

// load reads recordsFile into the list.
func (r *records) load() error {
	raw, err := readPrivate(r.path, maxRecordsBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var data recordsData
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(&data) != nil || dec.More() || data.Version != recordsVersion {
			err = errors.New("not a version 1 certificate list")
		}
	}
	if err != nil {
		aside := r.path + ".corrupt-" + time.Now().UTC().Format("20060102T150405Z")
		// CheckPath refused a symlink, so this changes the file itself.
		rerr := os.Chmod(r.path, privateFileMode)
		if rerr == nil {
			rerr = os.Rename(r.path, aside)
		}
		if rerr != nil {
			return fmt.Errorf("acme: %s could not be used (%v), and moving it aside failed: %w", r.path, err, rerr)
		}
		fmt.Fprintf(r.log, "acme: %s could not be used (%v); moved it to %s and started with no certificates on record\n", r.path, err, aside)
		return nil
	}
	r.list = data.Sites
	return nil
}

// loadHolds reads holdsFile onto the records of the same account and
// domain. The file is a hint: without it, as an older panel leaves the
// state, or with one that cannot be used, each site's aliases are asked for
// again at its next look, which costs at most one failed order per site. An
// unusable file is said once and replaced at the next change. Fields a
// newer panel added are ignored.
func (r *records) loadHolds() {
	r.savedHolds = r.holdsJSON()
	raw, err := readPrivate(r.holdsPath, maxRecordsBytes)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var data holdsData
	if err == nil {
		if err = json.Unmarshal(raw, &data); err == nil && data.Version != holdsVersion {
			err = fmt.Errorf("not a version %d list", holdsVersion)
		}
	}
	if err != nil {
		fmt.Fprintf(r.log, "acme: %s could not be used (%v); each site's aliases are asked for again at its next look, and the file is replaced at the next change\n", r.holdsPath, err)
		r.savedHolds = nil
		return
	}
	for _, h := range data.Sites {
		for i := range r.list {
			if h.held() && r.list[i].AccountID == h.AccountID && r.list[i].Domain == h.Domain {
				r.list[i].Hold = h
			}
		}
	}
	// The last attempt is in recordsFile, so a wait that is over by now asks
	// once, at the first check after the start.
	for i := range r.list {
		r.list[i].Again = slices.Contains(data.Again, r.list[i].AccountID)
	}
	r.savedHolds = r.holdsJSON()
}

// holdsJSON is holdsFile's content for the list as it is.
func (r *records) holdsJSON() []byte {
	holds, again := []aliasHold{}, []string(nil)
	for _, x := range r.list {
		if x.Again {
			again = append(again, x.AccountID)
		}
		if x.Hold.held() {
			holds = append(holds, x.Hold)
		}
	}
	raw, _ := json.Marshal(holdsData{Version: holdsVersion, Sites: holds, Again: again})
	return append(raw, '\n')
}

func (r *records) get(accountID string) (record, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, x := range r.list {
		if x.AccountID == accountID {
			return x, true
		}
	}
	return record{}, false
}

func (r *records) all() []record {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]record(nil), r.list...)
}

// change applies fn to the account's record, making it first if need be,
// and saves the list.
func (r *records) change(accountID string, fn func(*record)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := -1
	for k := range r.list {
		if r.list[k].AccountID == accountID {
			i = k
			break
		}
	}
	if i < 0 {
		r.list = append(r.list, record{AccountID: accountID})
		i = len(r.list) - 1
	}
	fn(&r.list[i])
	r.saveLocked()
}

// attempt records a new attempt before it starts, so a panel that stops
// mid-way does not try again at once.
func (r *records) attempt(accountID, domain string, now time.Time) {
	r.change(accountID, func(x *record) {
		if x.Domain != domain {
			x.NotAfter, x.Hold = time.Time{}, aliasHold{}
		}
		x.Domain, x.LastAttempt, x.LastResult, x.Again = domain, now.UTC(), "trying", false
	})
}

// waiting records the site's aliases that did not reach this server, and
// saves the list only when that changed.
func (r *records) waiting(accountID, domain string, waiting []string) {
	if x, ok := r.get(accountID); ok && x.Domain == domain && slices.Equal(x.Waiting, waiting) {
		return
	}
	r.change(accountID, func(x *record) {
		if x.Domain != domain {
			x.Domain, x.NotAfter, x.Hold = domain, time.Time{}, aliasHold{}
		}
		x.Waiting = slices.Clone(waiting)
		if len(x.Waiting) == 0 {
			x.Waiting = nil
		}
	})
}

// again sets or clears record.Again, and saves holdsFile when that changed it.
func (r *records) again(accountID string, on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.list {
		if r.list[i].AccountID == accountID {
			r.list[i].Again = on
		}
	}
	r.saveHoldsLocked()
}

// hold records the aliases left out of the site's certificate (aliasHold).
func (r *records) hold(accountID string, h aliasHold) {
	r.change(accountID, func(x *record) { x.Hold = h })
}

// release ends the site's hold, when it has one.
func (r *records) release(accountID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.list {
		if r.list[i].AccountID == accountID && r.list[i].Hold.held() {
			r.list[i].Hold = aliasHold{}
			r.saveLocked()
			return
		}
	}
}

func (r *records) failed(accountID string, err error) {
	result := "failed"
	// ErrNotNow comes with ErrInstall, so it is looked for first.
	for _, kind := range []error{ErrValidation, ErrRateLimited, ErrNotNow, ErrInstall, ErrAuthority} {
		if errors.Is(err, kind) {
			result = kind.Error()
			break
		}
	}
	r.change(accountID, func(x *record) { x.LastResult = result })
}

func (r *records) installed(accountID string, notAfter time.Time) {
	r.change(accountID, func(x *record) { x.NotAfter, x.LastResult, x.Copied = notAfter.UTC(), "installed", false })
}

// copied records a certificate copied from the site's old server, valid
// until notAfter, as the one installed for domain.
func (r *records) copied(accountID, domain string, notAfter time.Time) {
	r.change(accountID, func(x *record) {
		if x.Domain != domain {
			x.Waiting, x.Hold = nil, aliasHold{}
		}
		x.Domain, x.NotAfter, x.LastResult, x.Copied = domain, notAfter.UTC(), "copied", true
	})
}

func (r *records) forget(accountID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.list {
		if r.list[i].AccountID == accountID {
			r.list = append(r.list[:i], r.list[i+1:]...)
			r.saveLocked()
			return
		}
	}
}

func (r *records) saveLocked() {
	list := r.list
	if list == nil {
		list = []record{}
	}
	raw, err := json.Marshal(recordsData{Version: recordsVersion, Sites: list})
	if err == nil {
		err = writePrivate(r.path, append(raw, '\n'))
	}
	if err != nil {
		fmt.Fprintf(r.log, "acme: saving %s failed: %v\n", r.path, err)
	}
	// The holds after the list: a panel stopped between the two writes
	// keeps the holds from before this change, which end within a day.
	r.saveHoldsLocked()
}

// saveHoldsLocked writes holdsFile when its content changed.
func (r *records) saveHoldsLocked() {
	if holds := r.holdsJSON(); !bytes.Equal(holds, r.savedHolds) {
		if err := writePrivate(r.holdsPath, holds); err != nil {
			fmt.Fprintf(r.log, "acme: saving %s failed: %v\n", r.holdsPath, err)
			return
		}
		r.savedHolds = holds
	}
}

// privateDir makes dir (0700) and checks that it is a real directory
// reached without symlinks.
func privateDir(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err = securestate.CheckPath(dir); err != nil {
		return "", err
	}
	if err = os.MkdirAll(dir, stateDirMode); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("acme: the state directory must be a real directory")
	}
	return dir, os.Chmod(dir, stateDirMode)
}

// readPrivate reads a private file of at most limit bytes and refuses one
// that others can read or write.
func readPrivate(path string, limit int64) ([]byte, error) {
	if err := securestate.CheckPath(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("acme: %s must be a regular file with mode 0600, not %v", path, info.Mode())
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("acme: %s is larger than %d bytes", path, limit)
	}
	return raw, nil
}

// writePrivate replaces path atomically with a 0600 file: a temporary file in
// the same directory, synced, renamed over the old one, then the directory
// synced.
func writePrivate(path string, data []byte) error {
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return err
	}
	name := f.Name()
	err = f.Chmod(privateFileMode)
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		_ = os.Remove(name)
		return err
	}
	if runtime.GOOS != "windows" {
		if d, derr := os.Open(dir); derr == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}
