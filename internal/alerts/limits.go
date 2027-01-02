package alerts

// The limits an admin sets: from which share on a volume, a website's disk
// space and a website's traffic for the month need attention. They are kept
// in limits.json, apart from alerts.json, so a panel from before it reads
// that as it always did. The email to a customer about disk space
// (internal/spacemail) and the website's own page stay at
// WebsiteDiskNearPercent, whatever is set here.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"sifruno/internal/securestate"
)

// The limits are whole percents from MinLimit to MaxLimit. A full website,
// or one that used all its traffic, is a finding at every limit.
const (
	MinLimit = 50
	MaxLimit = 99
)

const (
	limitsFileName = "limits.json"
	maxLimitsBytes = 4096
)

// Limits are the three limits, in percent.
type Limits struct {
	Disk           int `json:"disk"`
	WebsiteDisk    int `json:"website_disk"`
	WebsiteTraffic int `json:"website_traffic"`
}

// StandardLimits are the limits until an admin sets others.
func StandardLimits() Limits {
	return Limits{Disk: DiskFullPercent, WebsiteDisk: WebsiteDiskNearPercent, WebsiteTraffic: WebsiteTrafficNearPercent}
}

// LimitError names the limit that is not one that can be set.
type LimitError struct{ Field string }

func (e *LimitError) Error() string {
	return fmt.Sprintf("alerts: %s is not a whole percent from %d to %d", e.Field, MinLimit, MaxLimit)
}

func (l Limits) check() error {
	for _, v := range []struct {
		field string
		value int
	}{{"disk", l.Disk}, {"website_disk", l.WebsiteDisk}, {"website_traffic", l.WebsiteTraffic}} {
		if v.value < MinLimit || v.value > MaxLimit {
			return &LimitError{v.field}
		}
	}
	return nil
}

// LimitRecord is what is saved. Revision counts the saves; 0 is none yet.
type LimitRecord struct {
	Limits
	Revision uint64 `json:"revision"`
}

type limitsFile struct {
	Version int `json:"version"`
	LimitRecord
}

// LimitStore keeps the limits in one 0600 file in the alerts folder.
type LimitStore struct {
	dir string
	mu  sync.Mutex
}

// OpenLimits opens the limits in the alerts folder.
func OpenLimits(dir string) (*LimitStore, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	return &LimitStore{dir: dir}, nil
}

// Path is the file, for an admin's Technical details.
func (s *LimitStore) Path() string { return filepath.Join(s.dir, limitsFileName) }

// Read returns what is saved; a missing file is the standard limits.
func (s *LimitStore) Read() (LimitRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// InUse are the limits the checks go by: the standard ones too when there is
// no store, and while the file cannot be read, so a damaged file never
// silences an alert. Settings says so.
func (s *LimitStore) InUse() Limits {
	if s == nil {
		return StandardLimits()
	}
	r, err := s.Read()
	if err != nil {
		return StandardLimits()
	}
	return r.Limits
}

// Save sets the limits if expected is the saved revision (ErrStale when not).
func (s *LimitStore) Save(l Limits, expected uint64) (LimitRecord, error) {
	if err := l.check(); err != nil {
		return LimitRecord{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.read()
	if err != nil {
		return LimitRecord{}, err
	}
	if r.Revision != expected {
		return r, ErrStale
	}
	r = LimitRecord{Limits: l, Revision: r.Revision + 1}
	raw, err := json.Marshal(limitsFile{Version: 1, LimitRecord: r})
	if err != nil {
		return LimitRecord{}, err
	}
	if err := replaceFile(s.dir, s.Path(), append(raw, '\n')); err != nil {
		return LimitRecord{}, err
	}
	return r, nil
}

func (s *LimitStore) read() (LimitRecord, error) {
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return LimitRecord{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return LimitRecord{Limits: StandardLimits()}, nil
	}
	if err != nil {
		return LimitRecord{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxLimitsBytes+1))
	if err != nil {
		return LimitRecord{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	var v limitsFile
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if len(raw) > maxLimitsBytes || d.Decode(&v) != nil || d.More() || v.Version != 1 || v.Revision == 0 || v.check() != nil {
		return LimitRecord{}, fmt.Errorf("%w: not limits the panel wrote", ErrUnreadable)
	}
	return v.LimitRecord, nil
}
