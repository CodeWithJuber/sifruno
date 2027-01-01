package owncert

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
	"slices"
	"sync"
	"time"

	"sifruno/internal/securestate"
)

// The store keeps, for each website, the certificates a person installed
// on it, by the leaf's fingerprint. A record names a certificate, never
// holds it or its key. The account broker's record is the authority for
// which certificate is installed (hostaccounts.CertificateState): a
// website uses its own certificate while one of its records has the
// fingerprint of the certificate installed now. So a record written before
// the install, or one whose certificate was replaced since (the panel's
// certificate manager installed a free one after "Go back to a free
// certificate"), marks nothing, and no record can make the panel leave
// alone a certificate the person did not install.

const (
	fileName     = "own-certificates.json"
	maxFileBytes = 4 << 20
	// maxPerSite: the certificate installed now and one being installed.
	maxPerSite = 2
)

// Record is one certificate a person installed, or is installing, on a
// website.
type Record struct {
	Fingerprint string    `json:"fingerprint"`
	Issuer      string    `json:"issuer"`
	Trusted     bool      `json:"trusted"`
	InstalledAt time.Time `json:"installed_at"`
	By          string    `json:"by"`
	// FreeAskedAt is when the person asked to go back to a free
	// certificate; zero while they keep this one. From then on the panel's
	// certificate manager replaces it as soon as it gets a free one.
	FreeAskedAt time.Time `json:"free_asked_at,omitzero"`
}

type file struct {
	Version int                 `json:"version"`
	Sites   map[string][]Record `json:"sites"`
}

var (
	// ErrUnreadable: the file is there but is not one this package wrote.
	// It is never read as empty, and a save does not replace it.
	ErrUnreadable = errors.New("owncert: the record of own certificates could not be read")
	// ErrRecord: the id or the record is not one the store keeps.
	ErrRecord = errors.New("owncert: not a hosting account id or a certificate record")
)

var (
	accountID   = regexp.MustCompile(`^[a-f0-9]{32}$`)
	fingerprint = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func validRecord(r Record) bool {
	return fingerprint.MatchString(r.Fingerprint) && len(r.Issuer) <= 100 && len(r.By) <= 120 && !r.InstalledAt.IsZero()
}

// Store keeps every website's records in one private file. One Store per
// folder: its mutex orders reads and saves within the panel.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open makes or opens the store's private folder (0700). The file is read
// on each call, so one that cannot be read does not stop the panel.
func Open(dir string) (*Store, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Path is the file, for logs.
func (s *Store) Path() string { return filepath.Join(s.dir, fileName) }

// All answers every website's records.
func (s *Store) All() (map[string][]Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// Installed answers the website's record whose certificate is the one
// installed now (installed is its fingerprint), and whether there is one.
func (s *Store) Installed(id, installed string) (Record, bool, error) {
	all, err := s.All()
	if err != nil {
		return Record{}, false, err
	}
	r, ok := Find(all[id], installed)
	return r, ok, nil
}

// Find answers the record of records with the fingerprint installed.
func Find(records []Record, installed string) (Record, bool) {
	if installed == "" {
		return Record{}, false
	}
	i := slices.IndexFunc(records, func(r Record) bool { return r.Fingerprint == installed })
	if i < 0 {
		return Record{}, false
	}
	return records[i], true
}

// Add keeps a record of a certificate about to be installed. It is written
// before the install, so no moment passes in which the certificate is
// installed and not known as the website's own. The record of the
// certificate installed now (installed, its fingerprint; empty for none)
// stays beside it until the install ends (Settle); any other is dropped.
func (s *Store) Add(id, installed string, r Record) error {
	if !accountID.MatchString(id) || !validRecord(r) {
		return ErrRecord
	}
	r.InstalledAt = r.InstalledAt.UTC().Truncate(time.Second)
	return s.change(func(all map[string][]Record) bool {
		kept := []Record{}
		for _, old := range all[id] {
			if old.Fingerprint == installed && old.Fingerprint != r.Fingerprint {
				kept = append(kept, old)
			}
		}
		all[id] = append(kept, r)
		return true
	})
}

// Settle keeps only the website's record of the certificate installed now
// (installed, its fingerprint), once an install has ended: the one just
// installed, or the one that stayed when it was refused. A website whose
// installed certificate has no record loses them all.
func (s *Store) Settle(id, installed string) error {
	return s.change(func(all map[string][]Record) bool {
		records, had := all[id]
		if !had {
			return false
		}
		r, ok := Find(records, installed)
		switch {
		case !ok:
			delete(all, id)
		case len(records) == 1:
			return false
		default:
			all[id] = []Record{r}
		}
		return true
	})
}

// AskFree records that the person asked to go back to a free certificate
// for the website's own certificate installed now, at. It answers
// ErrRecord when the installed certificate is not the website's own.
func (s *Store) AskFree(id, installed string, at time.Time) error {
	found := false
	err := s.change(func(all map[string][]Record) bool {
		records := all[id]
		i := slices.IndexFunc(records, func(r Record) bool { return installed != "" && r.Fingerprint == installed })
		if i < 0 {
			return false
		}
		found = true
		if !records[i].FreeAskedAt.IsZero() {
			return false
		}
		records[i].FreeAskedAt = at.UTC().Truncate(time.Second)
		return true
	})
	if err == nil && !found {
		return ErrRecord
	}
	return err
}

// Forget drops every record of a website, when it is deleted.
func (s *Store) Forget(id string) error {
	return s.change(func(all map[string][]Record) bool {
		if _, ok := all[id]; !ok {
			return false
		}
		delete(all, id)
		return true
	})
}

// change reads the file, lets fn change the records, and writes them when
// fn answers true.
func (s *Store) change(fn func(map[string][]Record) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.read()
	if err != nil {
		return err
	}
	if !fn(all) {
		return nil
	}
	return s.write(all)
}

func (s *Store) read() (map[string][]Record, error) {
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string][]Record{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if len(raw) > maxFileBytes {
		return nil, fmt.Errorf("%w: larger than %d bytes", ErrUnreadable, maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if d.More() || v.Version != 1 {
		return nil, fmt.Errorf("%w: not a version 1 record", ErrUnreadable)
	}
	all := make(map[string][]Record, len(v.Sites))
	for id, records := range v.Sites {
		if !accountID.MatchString(id) || len(records) == 0 || len(records) > maxPerSite {
			return nil, fmt.Errorf("%w: the records of %q are not ones the panel writes", ErrUnreadable, id)
		}
		for _, r := range records {
			if !validRecord(r) {
				return nil, fmt.Errorf("%w: a record of %s is not one the panel writes", ErrUnreadable, id)
			}
		}
		all[id] = records
	}
	return all, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/suspendnote does.
func (s *Store) write(all map[string][]Record) error {
	raw, err := json.MarshalIndent(file{Version: 1, Sites: all}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, fileName+".tmp-"+hex.EncodeToString(suffix))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	err = f.Chmod(0o600)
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
	if runtime.GOOS != "windows" {
		if d, err := os.Open(s.dir); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}
