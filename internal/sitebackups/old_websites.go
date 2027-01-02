package sitebackups

import (
	"context"
	"sort"
	"strings"

	"sifruno/internal/hostaccounts"
)

// Backups made by another server, or of a website deleted here. An admin
// opens the storage with its saved password and restores one of its
// websites into one made again here. Everything in this file is the
// admin's alone: the list names other people's websites.

// OpenTarget points backups at storage that already holds backups made
// with another password, the one given. Like SetTarget, the next night then
// backs up the sites. The password only passes through to the account
// service, which keeps it: the manager's file and results never hold it.
func (m *Manager) OpenTarget(ctx context.Context, in hostaccounts.BackupOpenInput, actor string) (hostaccounts.BackupStatus, error) {
	before := m.target(ctx)
	status, err := m.broker.OpenBackupTarget(ctx, in, actor)
	if err == nil {
		// With another password the same folder holds other backups.
		m.storageSetUp(in.Replace || !samePlace(before, status.Target))
	}
	return status, err
}

// OldWebsites lists the storage's backups of websites whose hosting account
// is not on this server.
func (m *Manager) OldWebsites(ctx context.Context) ([]hostaccounts.OldWebsite, error) {
	return m.broker.OldWebsites(ctx)
}

// MissingDatabasesError names the databases the website needs before the
// backup can go into it, as they would be called here.
type MissingDatabasesError struct{ Names []string }

func (e *MissingDatabasesError) Error() string {
	return "the website has no database for the backup's: " + strings.Join(e.Names, ", ")
}

// oldDatabases pairs each database of the backup with the website's one of
// the same name after the user name; one database on each side is a pair
// whatever its name is. missing names those the website has no database
// for: the restore waits until they are made, so no part of the backup is
// left out in silence.
func oldDatabases(from hostaccounts.OldWebsite, snap hostaccounts.Snapshot, a hostaccounts.Account, own []string) (pairs []hostaccounts.OldDatabase, missing []string) {
	pairs = []hostaccounts.OldDatabase{}
	if len(snap.Databases) == 1 && len(own) == 1 {
		return append(pairs, hostaccounts.OldDatabase{From: snap.Databases[0], To: own[0]}), nil
	}
	here := map[string]bool{}
	for _, db := range own {
		here[db] = true
	}
	for _, db := range snap.Databases {
		name := a.Username + "_" + strings.TrimPrefix(db, from.Username+"_")
		if here[name] {
			pairs = append(pairs, hostaccounts.OldDatabase{From: db, To: name})
		} else {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	return pairs, missing
}

// RestoreOld starts a restore of another website's backup, one that is not
// on this server, into this one: its files and every database it holds.
func (m *Manager) RestoreOld(ctx context.Context, a hostaccounts.Account, from hostaccounts.OldWebsite, snap hostaccounts.Snapshot, actor string) (BackupJob, error) {
	own, err := m.siteDatabases(ctx, a.Username)
	if err != nil {
		return BackupJob{}, &registryError{err}
	}
	pairs, missing := oldDatabases(from, snap, a, own)
	if len(missing) > 0 {
		return BackupJob{}, &MissingDatabasesError{missing}
	}
	in := hostaccounts.OldRestoreInput{ExpectedRevision: a.Revision, AccountID: from.AccountID, Snapshot: snap.ID, Databases: pairs, Reason: "Restored from an old website's backup on the Backup storage page"}
	started, err := m.begin(a.ID, "restore", actor)
	if err != nil {
		return BackupJob{}, err
	}
	what := "files"
	if len(pairs) > 0 {
		what = "both"
	}
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		result := BackupResult{Kind: "restore", StartedAt: started.StartedAt, Actor: actor, Snapshot: snap.ID, What: what, Old: true}
		var got hostaccounts.OldRestoreResult
		err := m.inTurn(context.Background(), func() (err error) {
			got, err = m.broker.RestoreOldWebsite(context.Background(), a.ID, in, actor)
			return err
		})
		result.FinishedAt = m.now().UTC()
		if err != nil {
			result.Status = "failed"
			result.Message, result.Step, result.Detail = Explain(err, m.kindThere("restore"))
		} else {
			result.Status = "succeeded"
			result.Message = restoredOldMessage(what, got.Config)
		}
		live := m.liveAfterRestore(context.Background(), a.ID, result)
		m.end(a.ID, func(st *state) {
			s := m.site(st, a.ID)
			s.LastRestore = &result
			live(s)
		})
		m.tell(context.Background(), a, result)
	}()
	return started, nil
}

// restoredOldMessage says what came back and what is still to do. The
// website's customer reads it on the Backups page too.
func restoredOldMessage(what, config string) string {
	const kept = " Files that were already here and are not in the backup were kept."
	if what == "files" {
		return "The website's files were restored from its old backup, which holds no database." + kept
	}
	done := "The website's files and database were restored from its old backup."
	switch config {
	case hostaccounts.ConfigWordPress:
		return done + " WordPress was connected to the database here." + kept
	case hostaccounts.ConfigUnread:
		return done + kept + " WordPress still has the old server's database settings: put this website's database name, user and password into wp-config.php."
	}
	return done + kept + " If the website uses the database, put its name, user and password here into the website's own settings."
}
