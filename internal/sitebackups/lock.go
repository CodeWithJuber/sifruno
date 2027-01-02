package sitebackups

import (
	"context"
	"strings"
	"time"

	"sifruno/internal/hostaccounts"
)

// Storage this server can only add to. The Panel helper checks that it is
// so; the manager has it checked every night and says what was found.

// CheckLock has the Panel helper ask the storage now. A storage that did
// not answer is no error: the status's Lock then says it is not known.
func (m *Manager) CheckLock(ctx context.Context, actor string) (hostaccounts.BackupStatus, error) {
	return m.broker.CheckBackupLock(ctx, hostaccounts.BackupLockInput{Reason: "Check now on the Backup storage page"}, actor)
}

// A nightly check that gave no definite answer is tried again the same
// night, after lockCheckPause and lockCheckTries times in all: a storage
// server may be restarting. The next night starts anew.
const (
	lockCheckTries = 3
	lockCheckPause = 30 * time.Minute
	// lockCheckLimit is a little longer than the helper's own limit.
	lockCheckLimit = 4 * time.Minute
)

// lockCheckWaits says whether tonight's check is to be tried again now.
func (m *Manager) lockCheckWaits(now time.Time, today string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st.LockCheckNight == today && m.st.LockCheckAgain != nil && !now.Before(*m.st.LockCheckAgain)
}

// nightlyLockCheck checks add-only storage once a night, before the backups
// go there, and again later when that gave no answer. It stops no backup:
// one on storage that is not locked is better than none, and the page and
// the security score say what was found. t is nil when the helper does not
// say where backups go, which is no answer either.
func (m *Manager) nightlyLockCheck(ctx context.Context, t *hostaccounts.BackupTarget, now time.Time, today string) {
	again := m.lockCheckWaits(now, today)
	m.mu.Lock()
	first := m.st.LockCheckNight != today
	if t != nil && !t.AppendOnly {
		// Ordinary storage has nothing to check.
		if again {
			m.st.LockCheckAgain = nil
			_ = m.save()
		}
		m.mu.Unlock()
		return
	}
	if !first && !again {
		m.mu.Unlock()
		return
	}
	// Kept before the check: a panel that stops in it tries again, and
	// never more often than this.
	if first {
		m.st.LockCheckNight, m.st.LockCheckTries = today, 0
	}
	m.st.LockCheckTries++
	m.st.LockCheckAgain = nil
	if m.st.LockCheckTries < lockCheckTries {
		next := now.Add(lockCheckPause).UTC()
		m.st.LockCheckAgain = &next
	}
	_ = m.save()
	m.mu.Unlock()
	if t == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, lockCheckLimit)
	defer cancel()
	// The helper keeps the answer. If it did not answer, the last one grows
	// old and is then no longer taken for true.
	status, err := m.broker.CheckBackupLock(ctx, hostaccounts.BackupLockInput{Reason: "Nightly check"}, "scheduler")
	if err != nil || status.Lock == nil || status.Lock.State == hostaccounts.LockUnknown {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.LockCheckNight == today {
		m.st.LockCheckAgain = nil
		_ = m.save()
	}
}

// kindThere is a kind for Explain, of a job that failed on the storage in
// use now. The job's own time may be up, so this has a little of its own.
func (m *Manager) kindThere(kind string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if t := m.target(ctx); t != nil && t.AppendOnly {
		return kind + AddOnly
	}
	return kind
}

// AddOnly after a kind for Explain says that the storage is one this server
// can only add to: reaching it takes more. The kind "storage" is setting it
// up.
const AddOnly = " add-only"

// ExplainLock says what the last check of add-only storage found: what it
// means, why, and what to do next. details are the storage's words.
func ExplainLock(l hostaccounts.BackupLock) (message, details string) {
	details = technical(l.Detail)
	switch l.State {
	case hostaccounts.Locked:
		return "This server tried to delete and to change files there, and the storage server refused. Whoever breaks into this server cannot delete the backups with this server's key.", details
	case hostaccounts.NotLocked:
		return notLockedWhy(l.Why) + " " + notLockedNext(l.Why) + " Then check again.", details
	}
	const again = " The backups themselves go on."
	switch l.Why {
	case "never":
		return "This has not been checked yet, so the panel does not know it. Choose Check now.", details
	case "old":
		return "The last check is more than three days old, so the panel no longer takes it for true. Choose Check now.", details
	case "connect":
		return "The storage server could not be reached for the check, so the panel does not know it. Check that it is running and reachable, then choose Check now.", details
	case "timeout":
		return "The storage server did not answer in time, so the panel does not know it. Choose Check now to try again." + again, details
	case "tools":
		return "The Panel helper could not run ssh or restic for the check, so the panel does not know it. Run the installer again, then choose Check now.", details
	}
	return "The storage server answered the check in a way the panel does not understand, so the panel does not know it. Check that the key's line there is the one the panel shows and that rclone works there, then choose Check now.", details
}

// sifrunoThere is for a storage server whose own SSH settings come before
// the key's line.
const sifrunoThere = "If that server runs Sifruno too, the line alone is not enough: the installation guide, under \"Backups this server cannot delete\", has the rest."

// notLockedNext is what to do on the storage server.
func notLockedNext(why string) string {
	switch why {
	case "home", "folder":
		return "Use a folder that holds only the backups, such as /srv/backups/this-server: not the backup user's home, and no folder above it. Give that folder here, and run the lines the page then shows on the storage server. Backups that are there already can be moved into it."
	case "root":
		return "On the storage server, make a user for the backups alone, with the lines the panel shows, and give that user here."
	}
	next := "On the storage server, put the line the panel shows in place of this server's key in authorized_keys, and take away any other line with that key."
	if why == "sftp" || why == "command" {
		next += " " + sifrunoThere
	}
	return next
}

func notLockedWhy(why string) string {
	switch why {
	case "sftp":
		return "This server's key still opens SFTP on the storage server, and with SFTP every backup can be deleted."
	case "command":
		return "This server's key still runs any command on the storage server, so every backup can be deleted."
	case "deleted":
		return "The storage server let this server delete a file it had made for this check, so it can delete the backups too."
	case "home":
		return "The folder is the backup user's home, or holds it: the storage server showed this server a sign-in file there. This server can add files to the folder, and files added to a home can give it the whole account, so the backups are not safe from it."
	case "folder":
		return "The folder is, or may hold, a user's home or files that other programs read. This server can add files to it, and that can give it the whole account, so the backups there are not safe from it."
	case "root":
		return "The backup user on the storage server is root, which can do everything there, so the backups are not safe from this server."
	case "overwritten":
		return "The storage server let this server write over a file it had made for this check, so it can spoil the backups too."
	}
	return "The storage server did not refuse when this server asked it to delete, so the backups can be deleted from here."
}

// addOnlyStep is stepMessage for what only add-only storage has; ok is
// false for every other step.
func addOnlyStep(step, detail, kind string) (string, bool) {
	switch {
	case step == "not_locked":
		why, _, _ := strings.Cut(detail, ":")
		return "This storage was not saved, because it is not locked. " + notLockedWhy(why) + " " + notLockedNext(why), true
	case step == "locked":
		return "This server can only add to the backup storage, so it removed no old backups. They are removed on the storage server itself: Server > Backups shows the lines for it.", true
	case step == "plain":
		return "The backup storage is an ordinary SFTP one, where this server can delete backups, so there is nothing to check. To change that, choose Change storage and the kind where this server can only add.", true
	case step == "connect" && strings.HasSuffix(kind, AddOnly):
		return "The panel could not open the backup storage, so " + notDone(strings.TrimSuffix(kind, AddOnly)) + ". Check the address, the user and the host key. On the storage server, check that the line for this server's key is in that user's authorized_keys file, that rclone is at /usr/bin/rclone, that the folder exists and belongs to that user, and that the user has a normal shell. " + sifrunoThere + " Technical details has the storage server's own words.", true
	}
	return "", false
}
