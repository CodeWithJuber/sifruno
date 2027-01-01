package hostaccounts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
	"sifruno/internal/version"
)

// Updates (README, Updates). The panel's admin updates the server to one
// Sifruno release, named by its tag. The broker checks the tag and starts
// the updater the installer put in place, in a transient systemd unit of
// its own, then returns: the release's install.sh restarts the broker and
// the panel, and the updater outlives both. The updater keeps its status
// and its log in updateStateDir; the status read reports from them and
// from the unit. Each start is journaled in its own bucket (who, which
// tag, why); an update changes no account, so it is in no account's
// history.

const (
	// updaterPath is scripts/install/sifruno-update as install.sh installs
	// it; it runs updateGetPath, the get.sh of the same release.
	updaterPath   = "/usr/local/lib/sifruno/bin/sifruno-update"
	updateGetPath = "/usr/local/lib/sifruno/bin/get.sh"
	// updateUnit is the only unit the operation starts or reads. systemd
	// refuses a second unit of the same name while one runs.
	updateUnit = "sifruno-update.service"
	// updateStateDir holds the updater's status and update.log (root's,
	// 0700, made by install.sh and the updater).
	updateStateDir = "/var/lib/sifruno-update"
	// updateStartTimeout bounds systemd-run, which returns once the
	// updater has started; the update itself has an hour (updateRunArgs).
	updateStartTimeout = 30 * time.Second
	// maxUpdateEvents bounds the journal; the oldest rows go first.
	maxUpdateEvents    = 32
	recentUpdateEvents = 8
	// maxUpdateStatusFile and updateLogTail bound what is read of the
	// updater's files; updateLogLines and maxUpdateLog bound the log's end
	// that the status carries.
	maxUpdateStatusFile = 1 << 10
	updateLogTail       = 16 << 10
	updateLogLines      = 40
	maxUpdateLog        = 8 << 10
)

// UpdateInput asks for one Sifruno release by its tag, vMAJOR.MINOR.PATCH.
// The tag, not "latest": the broker starts exactly the release the admin
// confirmed, which a release published in between cannot change.
type UpdateInput struct {
	Tag    string `json:"tag"`
	Reason string `json:"reason"`
}

// UpdateStatus is the running or last update. State is "none" (none has
// run here), "running", "succeeded", "failed" (ExitStatus is the
// updater's), or "interrupted": the updater stopped without writing its
// result, because the server restarted or its hour ran out. Log is the end
// of the updater's log for that run, printable ASCII lines. Recent is the
// newest journal rows, oldest first.
type UpdateStatus struct {
	State      string        `json:"state"`
	Tag        string        `json:"tag,omitempty"`
	StartedAt  time.Time     `json:"started_at,omitzero"`
	FinishedAt time.Time     `json:"finished_at,omitzero"`
	ExitStatus int           `json:"exit_status,omitempty"`
	Log        string        `json:"log,omitempty"`
	Recent     []UpdateEvent `json:"recent"`
}

// UpdateEvent is one journal row: "requested" before systemd-run runs, and
// "not_started" with the end of its output when it fails.
type UpdateEvent struct {
	Sequence    uint64    `json:"sequence"`
	OperationID string    `json:"operation_id"`
	Tag         string    `json:"tag"`
	Status      string    `json:"status"`
	Actor       string    `json:"actor"`
	Reason      string    `json:"reason"`
	Detail      string    `json:"detail,omitempty"`
	RecordedAt  time.Time `json:"recorded_at"`
}

// UpdateStartError is an update that did not start: an updater program
// failed its check, or systemd-run failed. Detail is printable ASCII.
type UpdateStartError struct {
	Detail string
}

func (e *UpdateStartError) Error() string { return "update not started: " + e.Detail }

// ErrUpdateNotNewer refuses a release that is not newer than the release
// the broker is: the operation never installs an older one.
var ErrUpdateNotNewer = errors.New("release not newer than the installed one")

// UpdateService reads the update status and starts an update.
type UpdateService interface {
	UpdateStatus(ctx context.Context) (UpdateStatus, error)
	StartUpdate(ctx context.Context, in UpdateInput, actor string) (UpdateStatus, error)
}

// updateSystem is the Linux side of updates; tests use a fake.
type updateSystem interface {
	// UpdateRunning reports whether updateUnit is active.
	UpdateRunning(ctx context.Context) (bool, error)
	// UpdateFiles reads the updater's status file and the end of its log,
	// each nil when it is not there.
	UpdateFiles() (status, log []byte, err error)
	// StartUpdate starts the updater for tag in updateUnit. On a failure,
	// detail says why.
	StartUpdate(ctx context.Context, tag string) (detail string, err error)
}

var updateBucket = []byte("hostbroker-update-v1")

// installedRelease is the release this broker is, or "" for a build that
// is no release (version.Current); a test replaces it.
var installedRelease = func() string {
	if v := version.Current(); v.Release {
		return v.Version
	}
	return ""
}

func validUpdate(in UpdateInput, actor string) bool {
	return version.IsRelease(in.Tag) && validText(in.Reason, 500) && validText(actor, 120)
}

// updateRunArgs is systemd-run's whole argument list: the fixed unit, run
// as a service whose start waits for the updater's exec, removed once it
// ends (also after a failure), stopped after an hour, and the updater with
// the tag. No other argument is possible.
func updateRunArgs(tag string) ([]string, bool) {
	if !version.IsRelease(tag) {
		return nil, false
	}
	return []string{"--quiet", "--no-ask-password", "--collect", "--unit=" + updateUnit, "--description=Sifruno update",
		"--property=Type=exec", "--property=RuntimeMaxSec=1h", "--", updaterPath, tag}, true
}

// updateUnitActive reads systemctl's ActiveState of the unit: running or
// not, and false for a state systemd does not document for a service.
func updateUnitActive(state string) (running, ok bool) {
	switch state {
	case "active", "activating", "deactivating", "reloading", "refreshing":
		return true, true
	case "inactive", "failed":
		return false, true
	}
	return false, false
}

// updateFile is the updater's status file (scripts/install/sifruno-update).
type updateFile struct {
	state, tag         string
	started, finished  time.Time
	exit               int
	hasFinish, hasExit bool
}

// parseUpdateFile reads the status file strictly: the keys the updater
// writes, each once, with the values it writes.
func parseUpdateFile(b []byte) (updateFile, error) {
	var f updateFile
	if len(b) > maxUpdateStatusFile || !bytes.HasSuffix(b, []byte("\n")) {
		return f, ErrUnavailable
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok || seen[key] {
			return f, ErrUnavailable
		}
		seen[key] = true
		var err error
		switch key {
		case "state":
			if value != "running" && value != "succeeded" && value != "failed" {
				return f, ErrUnavailable
			}
			f.state = value
		case "tag":
			if !version.IsRelease(value) {
				return f, ErrUnavailable
			}
			f.tag = value
		case "started":
			f.started, err = time.Parse(time.RFC3339, value)
		case "finished":
			f.finished, err = time.Parse(time.RFC3339, value)
			f.hasFinish = true
		case "exit":
			f.exit, err = strconv.Atoi(value)
			if err == nil && (f.exit < 0 || f.exit > 255 || strconv.Itoa(f.exit) != value) {
				err = ErrUnavailable
			}
			f.hasExit = true
		default:
			return f, ErrUnavailable
		}
		if err != nil {
			return f, ErrUnavailable
		}
	}
	finished := f.state != "running"
	if f.state == "" || f.tag == "" || f.started.IsZero() || f.hasFinish != finished || f.hasExit != finished ||
		f.state == "succeeded" && f.exit != 0 || f.state == "failed" && f.exit == 0 {
		return f, ErrUnavailable
	}
	return f, nil
}

// updateLogEnd is the end of the updater's log: its last updateLogLines
// whole lines, printable ASCII only (a tab is a space; a terminal's colour
// sequence and other bytes go), at most maxUpdateLog bytes.
func updateLogEnd(b []byte) string {
	clean := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == 0x1b && i+1 < len(b) && b[i+1] == '[':
			// ESC [ parameters, then one final byte from @ to ~.
			for i += 2; i < len(b) && (b[i] < 0x40 || b[i] > 0x7e); i++ {
			}
		case c == '\n' || c >= 0x20 && c < 0x7f:
			clean = append(clean, c)
		case c == '\t':
			clean = append(clean, ' ')
		}
	}
	lines := strings.Split(strings.TrimRight(string(clean), "\n "), "\n")
	if len(lines) > updateLogLines {
		lines = lines[len(lines)-updateLogLines:]
	}
	text := strings.Join(lines, "\n")
	if len(text) > maxUpdateLog {
		text = text[len(text)-maxUpdateLog:]
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		}
	}
	return text
}

// deriveUpdateStatus puts the unit's state, the updater's files and the
// journal together. While the unit runs, the tag is the status file's if
// it says running, else the newest request's (the file is written a
// moment after the updater starts).
func deriveUpdateStatus(running bool, status, log []byte, events []UpdateEvent) (UpdateStatus, error) {
	out := UpdateStatus{State: "none", Recent: events}
	if len(out.Recent) > recentUpdateEvents {
		out.Recent = out.Recent[len(out.Recent)-recentUpdateEvents:]
	}
	if out.Recent == nil {
		out.Recent = []UpdateEvent{}
	}
	var f updateFile
	if status != nil {
		var err error
		if f, err = parseUpdateFile(status); err != nil {
			return UpdateStatus{}, err
		}
		out.Log = updateLogEnd(log)
	}
	switch {
	case running && f.state == "running":
		out.State, out.Tag, out.StartedAt = "running", f.tag, f.started
	case running:
		out.State, out.Log = "running", ""
		for i := len(events) - 1; i >= 0; i-- {
			if events[i].Status == "requested" {
				out.Tag, out.StartedAt = events[i].Tag, events[i].RecordedAt
				break
			}
		}
	case f.state == "running":
		out.State, out.Tag, out.StartedAt = "interrupted", f.tag, f.started
	case f.state != "":
		out.State, out.Tag, out.StartedAt, out.FinishedAt, out.ExitStatus = f.state, f.tag, f.started, f.finished, f.exit
	}
	return out, nil
}

func (e UpdateEvent) valid() bool {
	return e.Sequence > 0 && idPattern.MatchString(e.OperationID) && version.IsRelease(e.Tag) &&
		(e.Status == "requested" || e.Status == "not_started") && validText(e.Actor, 120) && validText(e.Reason, 500) &&
		len(e.Detail) <= maxPHPDetail && !e.RecordedAt.IsZero()
}

// updateEvents reads the journal, oldest first. A row that does not read
// back as one the broker wrote is ErrUnavailable. Rows are keyed as the PHP
// journal's are (phpKey: the sequence, 8 bytes big-endian).
func (s *store) updateEvents() ([]UpdateEvent, error) {
	var out []UpdateEvent
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(updateBucket)
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			var e UpdateEvent
			d := json.NewDecoder(bytes.NewReader(v))
			d.DisallowUnknownFields()
			if len(out) >= maxUpdateEvents+1 || d.Decode(&e) != nil || !e.valid() || !bytes.Equal(k, phpKey(e.Sequence)) {
				return ErrUnavailable
			}
			out = append(out, e)
			return nil
		})
	})
	return out, err
}

// appendUpdateEvent journals one row after the newest, and drops the
// oldest rows past maxUpdateEvents, in one transaction.
func (s *store) appendUpdateEvent(e UpdateEvent) error {
	e.RecordedAt = time.Now().UTC()
	e.Detail = installDetail([]byte(e.Detail))
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(updateBucket)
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
		for len(keys) > maxUpdateEvents {
			if b.Delete(keys[0]) != nil {
				return ErrUnavailable
			}
			keys = keys[1:]
		}
		return nil
	})
}

func (s *store) updateStatus(ctx context.Context) (UpdateStatus, error) {
	if ctx == nil {
		return UpdateStatus{}, ErrInvalid
	}
	if s.update == nil {
		return UpdateStatus{}, ErrUnavailable
	}
	// The panel only learns that there is no answer; the broker's log says
	// which of the three could not be read.
	unread := func(what string) (UpdateStatus, error) {
		fmt.Fprintln(os.Stderr, "sifruno broker: the panel asked how an update goes, and "+what+" could not be read")
		return UpdateStatus{}, ErrUnavailable
	}
	events, err := s.updateEvents()
	if err != nil {
		return unread("the record of the updates started from the panel")
	}
	reading, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	running, err := s.update.UpdateRunning(reading)
	if err != nil {
		return unread("the state of " + updateUnit + " in systemd")
	}
	status, log, err := s.update.UpdateFiles()
	if err != nil {
		return unread("the status file or the log in " + updateStateDir)
	}
	out, err := deriveUpdateStatus(running, status, log, events)
	if err != nil {
		return unread("the status file in " + updateStateDir)
	}
	return out, nil
}

// startUpdate starts the updater for one release, newer than this broker's
// own when the broker is a release. The request is journaled before
// systemd-run runs; one start runs at a time, and none while the unit
// runs (409 conflict). Starting does not follow the caller's context, so
// a client that gives up does not leave the journal without its result.
func (s *store) startUpdate(ctx context.Context, in UpdateInput, actor string) (UpdateStatus, error) {
	if ctx == nil || !validUpdate(in, actor) {
		return UpdateStatus{}, ErrInvalid
	}
	if s.update == nil {
		return UpdateStatus{}, ErrUnavailable
	}
	if mine := installedRelease(); mine != "" {
		if order, ok := version.Compare(in.Tag, mine); !ok || order <= 0 {
			return UpdateStatus{}, ErrUpdateNotNewer
		}
	}
	if !s.updateRun.TryLock() {
		return UpdateStatus{}, ErrConflict
	}
	defer s.updateRun.Unlock()
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), updateStartTimeout)
	defer cancel()
	running, err := s.update.UpdateRunning(work)
	if err != nil {
		return UpdateStatus{}, ErrUnavailable
	}
	if running {
		return UpdateStatus{}, ErrConflict
	}
	id, err := randomID()
	if err != nil {
		return UpdateStatus{}, err
	}
	request := UpdateEvent{OperationID: id, Tag: in.Tag, Status: "requested", Actor: actor, Reason: in.Reason}
	if err = s.appendUpdateEvent(request); err != nil {
		return UpdateStatus{}, ErrUnavailable
	}
	if detail, err := s.update.StartUpdate(work, in.Tag); err != nil {
		if detail == "" {
			detail = "systemd-run did not start " + updateUnit + "."
		}
		failed := request
		failed.Status, failed.Detail = "not_started", detail
		if s.appendUpdateEvent(failed) != nil {
			return UpdateStatus{}, ErrUnavailable
		}
		return UpdateStatus{}, &UpdateStartError{Detail: installDetail([]byte(detail))}
	}
	return s.updateStatus(context.WithoutCancel(ctx))
}
