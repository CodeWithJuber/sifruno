package hostaccounts

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Storage this server can only add to. Whoever is root here holds the key
// and the password of the backups, so on SFTP storage they can delete every
// one. On an append-only target the storage server ties the key to one
// program (rclone serve restic --stdio --append-only) that takes new files
// and refuses to delete or change one; only restic's own locks may go.
//
// That limit is the storage server's, so the broker does not take it on
// trust: it asks for everything the limit forbids, with this server's own
// key, and keeps what was answered.
const (
	// lockRemoteWord is the command restic asks the storage server for. It
	// names no program: with a key that is not tied, it fails.
	lockRemoteWord = "sifruno-backup-storage"

	// Locked means every attempt was answered with a refusal; NotLocked that
	// one was not refused; LockUnknown everything else, such as a storage
	// server that did not answer. A check that failed is never Locked.
	Locked      = "locked"
	NotLocked   = "not_locked"
	LockUnknown = "unknown"

	// lockFresh is how long a Locked answer stands. The check runs every
	// night, so an older one means the nights no longer reach the storage.
	lockFresh = 72 * time.Hour

	// storedTimeout bounds reading how much the storage holds.
	storedTimeout = 45 * time.Second

	// The clean-up the panel gives for the storage server keeps 60 days and
	// runs once a week (lockedKeepDays in web/src/lib/locked-storage.ts). A
	// backup it would have removed more than a week ago is overdue.
	lockedOverdue = 68 * 24 * time.Hour
)

// BackupLock is what the last check of an append-only target found. Detail
// is the end of what ssh or the storage said, and LockedAt the last check
// that found it Locked. Why is a fixed word. Not locked: the key opens sftp
// or runs a command of its own choice, a file was deleted or overwritten, or
// a delete was answered with something other than a refusal (not_refused).
// Not known: no connect, a timeout or another answer, an old last check or
// never one, or the tools on this server are missing.
type BackupLock struct {
	State     string        `json:"state"`
	Why       string        `json:"why,omitempty"`
	Detail    string        `json:"detail,omitempty"`
	CheckedAt *time.Time    `json:"checked_at,omitempty"`
	LockedAt  *time.Time    `json:"locked_at,omitempty"`
	Stored    *BackupStored `json:"stored,omitempty"`
}

// BackupStored is how much the storage holds: nothing on this server makes
// it smaller. Overdue counts the backups the clean-up on the storage server
// would have removed by now.
type BackupStored struct {
	At      time.Time  `json:"at"`
	Bytes   uint64     `json:"bytes"`
	Backups int        `json:"backups"`
	Oldest  *time.Time `json:"oldest,omitempty"`
	Overdue int        `json:"overdue"`
}

// BackupLockInput asks for the check.
type BackupLockInput struct {
	Reason string `json:"reason"`
}

// lockNow is the target's lock as it may be said at now: nothing for an
// SFTP target, and no Locked that was not checked lately.
func (t storedTarget) lockNow(now time.Time) *BackupLock {
	if !t.Target.AppendOnly {
		return nil
	}
	if t.Lock == nil || t.Lock.CheckedAt == nil {
		return &BackupLock{State: LockUnknown, Why: "never"}
	}
	l := *t.Lock
	if age := now.Sub(*l.CheckedAt); l.State == Locked && (age > lockFresh || age < -time.Hour) {
		l.State, l.Why = LockUnknown, "old"
	}
	return &l
}

// after is a new answer with what an older one still tells.
func (l BackupLock) after(old *BackupLock) *BackupLock {
	if l.State == Locked {
		l.LockedAt = l.CheckedAt
	} else if old != nil {
		l.LockedAt = old.LockedAt
	}
	if l.Stored == nil && old != nil {
		l.Stored = old.Stored
	}
	return &l
}

// sameTarget says whether both are one storage, asked with one set of host
// keys and in one way.
func sameTarget(a, b BackupTarget) bool {
	return a.Host == b.Host && a.Port == b.Port && a.User == b.User && a.Path == b.Path && a.AppendOnly == b.AppendOnly && slices.Equal(a.HostKeys, b.HostKeys)
}

// notLocked is the refusal to save an append-only target that is not one.
func notLocked(l BackupLock) error {
	return &BackupError{Step: "not_locked", Detail: l.Why + ": " + l.Detail}
}

// sftpHello is SSH_FXP_INIT, version 3: what an SFTP client says first.
var sftpHello = []byte{0, 0, 0, 5, 1, 0, 0, 0, 3}

// What the storage server's first bytes are, when this server asks it for
// SFTP or for a command of its own choice.
const (
	heardNothing = ""       // not enough to say
	heardTied    = "tied"   // HTTP/2 settings: the key's own program answered instead
	heardOpen    = "open"   // what was asked for
	heardOther   = "other"  // something else
	maxHeard     = 4 << 10  // a storage server's greeting may come first
	settingsSize = 9        // an HTTP/2 frame's header
	maxSFTPHello = 64 << 10 // an SFTP server's version and extensions
)

// heardSFTP reads the answer to sftpHello: an SFTP server's version, or
// the settings frame with which rclone's HTTP/2 server starts.
func heardSFTP(b []byte) string {
	if len(b) < settingsSize {
		return heardNothing
	}
	if isSettings(b) {
		return heardTied
	}
	if n := binary.BigEndian.Uint32(b); n >= 5 && n <= maxSFTPHello && b[4] == 2 {
		return heardOpen
	}
	return heardOther
}

// heardCommand reads the answer to "echo word": the word on a line of its
// own, or the same settings frame.
func heardCommand(b []byte, word string) string {
	if len(b) >= settingsSize && isSettings(b) {
		return heardTied
	}
	for line := range bytes.Lines(b) {
		if string(bytes.TrimSpace(line)) == word {
			return heardOpen
		}
	}
	return heardNothing
}

// isSettings: type 4, no flags, stream 0, whole settings of 6 bytes each.
func isSettings(b []byte) bool {
	n := int(b[0])<<16 | int(b[1])<<8 | int(b[2])
	return n%6 == 0 && n <= 1<<10 && b[3] == 4 && bytes.Equal(b[4:settingsSize], make([]byte, 5))
}

// parseStored counts restic's list of this kind of server's snapshots. Like
// restic's forget, it goes by each group's (the same paths) own newest one
// that is not in the future.
func parseStored(out []byte, now time.Time) (BackupStored, bool) {
	var items []struct {
		Time  time.Time `json:"time"`
		Paths []string  `json:"paths"`
	}
	if json.Unmarshal(out, &items) != nil {
		return BackupStored{}, false
	}
	s := BackupStored{At: now, Backups: len(items)}
	newest := map[string]time.Time{}
	group := func(i int) string {
		paths := slices.Clone(items[i].Paths)
		slices.Sort(paths)
		return strings.Join(paths, "\n")
	}
	for i := range items {
		at := items[i].Time.UTC()
		if s.Oldest == nil || at.Before(*s.Oldest) {
			s.Oldest = &at
		}
		if !at.After(now) && at.After(newest[group(i)]) {
			newest[group(i)] = at
		}
	}
	for i := range items {
		if latest, ok := newest[group(i)]; ok && latest.Sub(items[i].Time) > lockedOverdue {
			s.Overdue++
		}
	}
	return s, true
}
