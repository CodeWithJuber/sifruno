package hostaccounts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
	"sifruno/internal/olsweb"
)

// PHP versions (README, PHP versions). The installer ships one LSPHP; a site
// moved here may need another. The broker installs one version at a time,
// from olsweb.PHPVersions only, with that version's fixed package set,
// through dnf with no shell. Each install is journaled in its own bucket:
// an intent before dnf runs and a result after it, so a person can see who
// installed what and why. An install changes no account, so it is not in
// any account's history.

// PHPInstallInput asks for one PHP version, such as "7.4".
type PHPInstallInput struct {
	Version string `json:"version"`
	Reason  string `json:"reason"`
}

// PHPStatus is what the broker knows about PHP versions: the versions on
// the list whose LSPHP is installed, the list itself (oldest first), the
// version an install is running for, and the newest journal rows, oldest
// first.
type PHPStatus struct {
	Installed   []string   `json:"installed"`
	Installable []string   `json:"installable"`
	Installing  string     `json:"installing,omitempty"`
	Recent      []PHPEvent `json:"recent"`
}

// PHPEvent is one journal row of a PHP install. Status is "intended"
// before dnf runs, then "succeeded" or "failed", or "interrupted" when the
// broker stopped before the result was written. Detail is the end of dnf's
// output for a failure.
type PHPEvent struct {
	Sequence    uint64    `json:"sequence"`
	OperationID string    `json:"operation_id"`
	Version     string    `json:"version"`
	Status      string    `json:"status"`
	Actor       string    `json:"actor"`
	Reason      string    `json:"reason"`
	Detail      string    `json:"detail,omitempty"`
	RecordedAt  time.Time `json:"recorded_at"`
}

// PHPInstallResult is a finished install: the version and every version
// installed now.
type PHPInstallResult struct {
	Version   string   `json:"version"`
	Installed []string `json:"installed"`
}

// PHPInstallError is an install that ran and failed: dnf exited with an
// error, or finished without the version's lsphp in place. Detail is the
// end of dnf's output, printable ASCII only.
type PHPInstallError struct {
	Detail string
}

func (e *PHPInstallError) Error() string { return "php install failed: " + e.Detail }

// ErrPHPMissing refuses a web change to a PHP version whose lsphp is not
// installed on this server. Nothing was journaled or changed.
var ErrPHPMissing = errors.New("php version not installed")

// PHPService lists and installs PHP versions.
type PHPService interface {
	PHPStatus(ctx context.Context) (PHPStatus, error)
	InstallPHP(ctx context.Context, in PHPInstallInput, actor string) (PHPInstallResult, error)
}

// phpSystem is the Linux side of PHP versions; tests use a fake.
type phpSystem interface {
	// InstalledPHP lists the versions on the list whose lsphp binary is a
	// root-owned program that only root can change.
	InstalledPHP() []string
	// InstallPHP runs dnf for the version's fixed packages. On a failure,
	// detail is the end of its output.
	InstallPHP(ctx context.Context, version string) (detail string, err error)
}

const (
	// phpInstallTimeout bounds one install: dnf reads the repositories'
	// metadata, then downloads and installs a dozen packages.
	phpInstallTimeout = 10 * time.Minute
	// maxPHPEvents bounds the journal; the oldest rows go first.
	maxPHPEvents = 64
	// recentPHPEvents is how many rows the status carries.
	recentPHPEvents = 16
	maxPHPDetail    = 512
)

var phpBucket = []byte("hostbroker-php-v1")

// phpExtensions are the packages every version gets besides lsphpXY
// itself, as the installer's LSPHP 8.3 has them: what WordPress and most
// PHP sites need (database, images, multibyte text, XML, the opcode cache,
// international text, zip files, process control, big numbers, PDO).
var phpExtensions = []string{"common", "mysqlnd", "gd", "mbstring", "xml", "opcache", "intl", "zip", "process", "bcmath", "pdo"}

// phpPackages is the fixed package set of a version on the list, or false.
// PHP 7.4 has json as its own package; from 8.0 it is part of PHP.
func phpPackages(version string) ([]string, bool) {
	if !slices.Contains(olsweb.PHPVersions, version) {
		return nil, false
	}
	name := "lsphp" + strings.ReplaceAll(version, ".", "")
	out := []string{name}
	for _, e := range phpExtensions {
		out = append(out, name+"-"+e)
	}
	if version == "7.4" {
		out = append(out, name+"-json")
	}
	return out, true
}

func validPHPInstall(in PHPInstallInput, actor string) bool {
	_, ok := phpPackages(in.Version)
	return ok && validText(in.Reason, 500) && validText(actor, 120)
}

func (e PHPEvent) valid() bool {
	switch e.Status {
	case "intended", "succeeded", "failed", "interrupted":
	default:
		return false
	}
	_, listed := phpPackages(e.Version)
	return e.Sequence > 0 && idPattern.MatchString(e.OperationID) && listed && validText(e.Actor, 120) && validText(e.Reason, 500) &&
		len(e.Detail) <= maxPHPDetail && !e.RecordedAt.IsZero()
}

// phpState is what the store keeps about a running install.
type phpState struct {
	run        sync.Mutex // one install at a time
	mu         sync.Mutex
	installing string
}

func phpKey(sequence uint64) []byte {
	var k [8]byte
	binary.BigEndian.PutUint64(k[:], sequence)
	return k[:]
}

// phpEvents reads the journal, oldest first. A row that does not read back
// as one the broker wrote is ErrUnavailable.
func (s *store) phpEvents() ([]PHPEvent, error) {
	var out []PHPEvent
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(phpBucket)
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			var e PHPEvent
			d := json.NewDecoder(bytes.NewReader(v))
			d.DisallowUnknownFields()
			if len(out) >= maxPHPEvents+1 || d.Decode(&e) != nil || !e.valid() || !bytes.Equal(k, phpKey(e.Sequence)) {
				return ErrUnavailable
			}
			out = append(out, e)
			return nil
		})
	})
	return out, err
}

// appendPHPEvent journals one row after the newest, and drops the oldest
// rows past maxPHPEvents, in one transaction.
func (s *store) appendPHPEvent(e PHPEvent) error {
	e.RecordedAt = time.Now().UTC()
	e.Detail = installDetail([]byte(e.Detail))
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(phpBucket)
		if err != nil {
			return err
		}
		e.Sequence = 1
		if k, _ := b.Cursor().Last(); k != nil {
			if len(k) != 8 {
				return ErrUnavailable
			}
			e.Sequence = binary.BigEndian.Uint64(k) + 1
		}
		if !e.valid() {
			return ErrInvalid
		}
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if err = b.Put(phpKey(e.Sequence), raw); err != nil {
			return err
		}
		var keys [][]byte
		c := b.Cursor()
		for k, _ := c.First(); k != nil; k, _ = c.Next() {
			keys = append(keys, slices.Clone(k))
		}
		for len(keys) > maxPHPEvents {
			if b.Delete(keys[0]) != nil {
				return ErrUnavailable
			}
			keys = keys[1:]
		}
		return nil
	})
}

// reconcilePHPInstalls marks every install whose result was never written
// interrupted: the broker stopped while dnf ran. dnf's own transaction is
// atomic, so what is installed is what the status lists; installing the
// version again finishes it. Nothing waits on it.
func (s *store) reconcilePHPInstalls() error {
	events, err := s.phpEvents()
	if err != nil {
		return err
	}
	open := map[string]PHPEvent{}
	order := []string{}
	for _, e := range events {
		if e.Status == "intended" {
			open[e.OperationID] = e
			order = append(order, e.OperationID)
		} else {
			delete(open, e.OperationID)
		}
	}
	for _, id := range order {
		e, ok := open[id]
		if !ok {
			continue
		}
		e.Status, e.Detail = "interrupted", "The broker stopped before the install finished."
		if err = s.appendPHPEvent(e); err != nil {
			return err
		}
	}
	return nil
}

func (s *store) phpStatus(ctx context.Context) (PHPStatus, error) {
	if ctx == nil {
		return PHPStatus{}, ErrInvalid
	}
	if s.php == nil {
		return PHPStatus{}, ErrUnavailable
	}
	events, err := s.phpEvents()
	if err != nil {
		return PHPStatus{}, err
	}
	if len(events) > recentPHPEvents {
		events = events[len(events)-recentPHPEvents:]
	}
	if events == nil {
		events = []PHPEvent{}
	}
	s.phpRun.mu.Lock()
	installing := s.phpRun.installing
	s.phpRun.mu.Unlock()
	return PHPStatus{Installed: s.installedPHP(), Installable: slices.Clone(olsweb.PHPVersions), Installing: installing, Recent: events}, nil
}

// installedPHP is the native list in the list's order, never nil.
func (s *store) installedPHP() []string {
	have := s.php.InstalledPHP()
	out := []string{}
	for _, v := range olsweb.PHPVersions {
		if slices.Contains(have, v) {
			out = append(out, v)
		}
	}
	return out
}

// installPHP installs one version from the list. The intent is journaled
// before dnf runs and the result after; a version already installed runs
// dnf too, which adds any package of its set that is missing. The install
// does not follow the caller's context: a client that gives up does not
// stop dnf half way, and the result is journaled either way.
func (s *store) installPHP(ctx context.Context, in PHPInstallInput, actor string) (PHPInstallResult, error) {
	if ctx == nil || !validPHPInstall(in, actor) {
		return PHPInstallResult{}, ErrInvalid
	}
	if s.php == nil {
		return PHPInstallResult{}, ErrUnavailable
	}
	if !s.phpRun.run.TryLock() {
		return PHPInstallResult{}, ErrConflict
	}
	defer s.phpRun.run.Unlock()
	id, err := randomID()
	if err != nil {
		return PHPInstallResult{}, err
	}
	intent := PHPEvent{OperationID: id, Version: in.Version, Status: "intended", Actor: actor, Reason: in.Reason}
	if err = s.appendPHPEvent(intent); err != nil {
		return PHPInstallResult{}, ErrUnavailable
	}
	s.phpRun.mu.Lock()
	s.phpRun.installing = in.Version
	s.phpRun.mu.Unlock()
	defer func() {
		s.phpRun.mu.Lock()
		s.phpRun.installing = ""
		s.phpRun.mu.Unlock()
	}()
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), phpInstallTimeout)
	defer cancel()
	detail, err := s.php.InstallPHP(work, in.Version)
	installed := s.installedPHP()
	if err == nil && !slices.Contains(installed, in.Version) {
		err, detail = ErrUnavailable, "dnf finished, but "+olsweb.PHPBinary(in.Version)+" is not a root-owned program."
	}
	result := intent
	result.Status = "succeeded"
	if err != nil {
		result.Status = "failed"
		if errors.Is(err, errCommandStopped) || work.Err() != nil {
			detail = "dnf did not finish within " + phpInstallTimeout.String() + ". " + detail
		}
		result.Detail = detail
	}
	if e := s.appendPHPEvent(result); e != nil {
		return PHPInstallResult{}, ErrUnavailable
	}
	if err != nil {
		return PHPInstallResult{}, &PHPInstallError{Detail: installDetail([]byte(detail))}
	}
	return PHPInstallResult{Version: in.Version, Installed: installed}, nil
}
