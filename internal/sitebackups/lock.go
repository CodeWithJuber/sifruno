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

// nightlyLockCheck checks add-only storage once a night, before the backups
// go there. It stops none of them: a backup on storage that is not locked is
// better than none, and the page and the security score say what was found.
func (m *Manager) nightlyLockCheck(ctx context.Context, t *hostaccounts.BackupTarget, today string) {
	if t == nil || !t.AppendOnly {
		return
	}
	m.mu.Lock()
	done := m.st.LockCheckNight == today
	if !done {
		m.st.LockCheckNight = today
		_ = m.save()
	}
	m.mu.Unlock()
	if done {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, lockCheckLimit)
	defer cancel()
	// The helper keeps the answer. If it did not answer, the last one grows
	// old and is then no longer taken for true.
	_, _ = m.broker.CheckBackupLock(ctx, hostaccounts.BackupLockInput{Reason: "Nightly check"}, "scheduler")
}

// lockCheckLimit is a little longer than the helper's own limit.
const lockCheckLimit = 4 * time.Minute

// AddOnly after a kind for Explain says that the storage being set up or
// opened is one this server can only add to: reaching it takes more.
const AddOnly = " add-only"

// ExplainLock says what the last check of add-only storage found: what it
// means, why, and what to do next. details are the storage's words.
func ExplainLock(l hostaccounts.BackupLock) (message, details string) {
	details = technical(l.Detail)
	switch l.State {
	case hostaccounts.Locked:
		return "This server tried to delete and to change files there, and the storage server refused. Whoever breaks into this server cannot delete the backups with this server's key.", details
	case hostaccounts.NotLocked:
		return notLockedWhy(l.Why) + " " + notLockedNext, details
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

const notLockedNext = "On the storage server, put the line the panel shows in place of this server's key in authorized_keys, and take away any other line with that key. Then check again."

func notLockedWhy(why string) string {
	switch why {
	case "sftp":
		return "This server's key still opens SFTP on the storage server, and with SFTP every backup can be deleted."
	case "command":
		return "This server's key still runs any command on the storage server, so every backup can be deleted."
	case "deleted":
		return "The storage server let this server delete a file it had made for this check, so it can delete the backups too."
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
		return "This storage was not saved, because it is not locked. " + notLockedWhy(why) + " " + notLockedNext, true
	case step == "locked":
		return "This server can only add to the backup storage, so it removed no old backups. They are removed on the storage server itself: Server > Backups shows the lines for it.", true
	case step == "plain":
		return "The backup storage is an ordinary SFTP one, where this server can delete backups, so there is nothing to check. To change that, choose Change storage and the kind where this server can only add.", true
	case step == "connect" && strings.HasSuffix(kind, AddOnly):
		return "The panel could not open the backup storage, so nothing changed. Check the address, the user and the host key. On the storage server, check that the line for this server's key is in that user's authorized_keys file, that rclone is at /usr/bin/rclone, that the folder exists and belongs to that user, and that the user has a normal shell. Technical details has the storage server's own words.", true
	}
	return "", false
}
