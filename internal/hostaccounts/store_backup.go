package hostaccounts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"sort"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Backups are not written to the accounts' operation journal. A journal
// holds 256 rows per account, about 127 operations, and a nightly backup
// would fill it in four months. A backup and a drill change no account and
// no tenant file; a restore changes only the tenant's own files and
// databases, with the tenant's rights, as a WordPress install does, and the
// panel's job log records who asked. What a restore or drill leaves behind
// as root (its staging folder and its temporary MariaDB user) is recorded
// here before it is made and removed afterwards; whatever an interruption
// left is removed before the next backup operation runs.
var backupBucket = []byte("hostbroker-backup-v1")

const maxBackupLeftovers = 32

// backupEngine runs restic and the database tools. The Linux engine is the
// real one; tests use a fake.
type backupEngine interface {
	// Status makes the broker's key pair and repository password if they
	// do not exist yet, and returns the public key; ready says restic
	// matches its pin and the tools it needs are in place.
	Status(ctx context.Context) (publicKey string, ready bool, err error)
	// Password reads the repository password, to show it until the admin
	// confirms it is saved.
	Password() (string, error)
	// SetTarget opens the target's repository with the broker's password,
	// or makes one there, before the target's host keys replace the old. An
	// append-only target is checked too, and refused when it is not locked.
	SetTarget(ctx context.Context, t BackupTarget) (initialized bool, lock *BackupLock, err error)
	// OpenTarget proves with a read-only call that the password opens the
	// target's repository, then makes it and the target's host keys the
	// broker's own. It never makes a repository.
	OpenTarget(ctx context.Context, t BackupTarget, password string) (*BackupLock, error)
	// CheckLock asks an append-only target for what it must refuse, and
	// Stored reads how much it holds, nil when that could not be read.
	CheckLock(ctx context.Context, t BackupTarget) BackupLock
	Stored(ctx context.Context, t BackupTarget) *BackupStored
	Backup(ctx context.Context, t BackupTarget, r record, dbs []string) (Snapshot, error)
	Snapshots(ctx context.Context, t BackupTarget, r record) ([]Snapshot, error)
	// OldWebsites lists the storage's backups of accounts not here.
	OldWebsites(ctx context.Context, t BackupTarget, here []string) ([]OldWebsite, error)
	Restore(ctx context.Context, t BackupTarget, r record, others []string, in RestoreInput, old *oldBackup, l backupLeftover) (string, error)
	// ListFiles lists one folder of the account's own snapshot.
	ListFiles(ctx context.Context, t BackupTarget, r record, in BackupFilesInput) (BackupFiles, error)
	// RestoreFile restores one file or folder of it; place does the site's
	// side.
	RestoreFile(ctx context.Context, t BackupTarget, r record, in RestoreFileInput, place itemPlace, l backupLeftover) (RestoreFileResult, error)
	Drill(ctx context.Context, t BackupTarget, r record, l backupLeftover, now time.Time) (DrillResult, error)
	Prune(ctx context.Context, t BackupTarget, keep []string) (PruneResult, error)
	// BackupServer copies the panel's packed state and the broker's own.
	BackupServer(ctx context.Context, t BackupTarget, state serverState) (ServerCopy, error)
	// Cleanup drops the leftover's temporary MariaDB users, takes its
	// temporary password off the account's own, and removes its staging
	// folder; it must be safe to repeat.
	Cleanup(ctx context.Context, l backupLeftover) error
	// SweepDumps removes the database dumps and the server copy an
	// interrupted backup left in the broker's state. Called at start, before any backup runs.
	SweepDumps() error
}

// storedTarget is the configured target and whether the admin confirmed
// saving the repository password. Until then the panel may ask for the
// password again. The key is password_shown because a broker before the
// confirmation step showed the password once and set it then; such a
// broker's password counts as saved.
type storedTarget struct {
	Target        BackupTarget `json:"target"`
	PasswordSaved bool         `json:"password_shown"`
	Actor         string       `json:"actor"`
	Reason        string       `json:"reason"`
	UpdatedAt     time.Time    `json:"updated_at"`
	// Lock is the last check of an append-only target.
	Lock *BackupLock `json:"lock,omitempty"`
}

// backupLeftover names one restore's or drill's root-side state: its
// staging folder (Op), the temporary MariaDB users, one per database, and
// SignIn, the hash of the password the account's own database users may
// sign in with too while their views, triggers, routines and events are
// made. The password itself, secret, is kept in memory only.
type backupLeftover struct {
	Op     string            `json:"op"`
	Users  map[string]string `json:"users,omitempty"`
	SignIn string            `json:"sign_in,omitempty"`
	secret string
}

func (l backupLeftover) valid() bool {
	if !idPattern.MatchString(l.Op) || len(l.Users) > maxBackupDatabases || l.SignIn != "" && !nativeHashPattern.MatchString(l.SignIn) {
		return false
	}
	for db, user := range l.Users {
		if !restoreUserPattern.MatchString(user) || !validDatabaseName(db) {
			return false
		}
	}
	return true
}

func (s *store) readBackup(key string, out any) (bool, error) {
	found := false
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(backupBucket)
		if b == nil {
			return nil
		}
		raw := b.Get([]byte(key))
		if raw == nil {
			return nil
		}
		found = true
		return json.Unmarshal(raw, out)
	})
	if err != nil {
		return false, ErrUnavailable
	}
	return found, nil
}

func (s *store) writeBackup(key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return ErrUnavailable
	}
	if s.db.Update(func(tx *bolt.Tx) error {
		b, e := tx.CreateBucketIfNotExists(backupBucket)
		if e != nil {
			return e
		}
		return b.Put([]byte(key), raw)
	}) != nil {
		return ErrUnavailable
	}
	return nil
}

func (s *store) target() (storedTarget, bool, error) {
	var t storedTarget
	found, err := s.readBackup("target", &t)
	if err != nil || found && !validStoredTarget(t.Target) {
		return storedTarget{}, false, ErrUnavailable
	}
	return t, found, nil
}

// updateTarget changes the stored target in one transaction, so a target
// change and a confirmation that the password is saved cannot undo each
// other.
func (s *store) updateTarget(change func(cur storedTarget, found bool) (storedTarget, error)) (storedTarget, error) {
	var out storedTarget
	err := s.db.Update(func(tx *bolt.Tx) error {
		b, e := tx.CreateBucketIfNotExists(backupBucket)
		if e != nil {
			return ErrUnavailable
		}
		var cur storedTarget
		found := false
		if raw := b.Get([]byte("target")); raw != nil {
			if json.Unmarshal(raw, &cur) != nil || !validStoredTarget(cur.Target) {
				return ErrUnavailable
			}
			found = true
		}
		next, e := change(cur, found)
		if e != nil {
			return e
		}
		raw, e := json.Marshal(next)
		if e != nil {
			return ErrUnavailable
		}
		out = next
		return b.Put([]byte("target"), raw)
	})
	var failed *BackupError
	if err != nil && !errors.As(err, &failed) && !errors.Is(err, ErrConflict) {
		return storedTarget{}, ErrUnavailable
	}
	return out, err
}

func (s *store) leftovers() ([]backupLeftover, error) {
	var items []backupLeftover
	if _, err := s.readBackup("leftovers", &items); err != nil || len(items) > maxBackupLeftovers {
		return nil, ErrUnavailable
	}
	for _, l := range items {
		if !l.valid() {
			return nil, ErrUnavailable
		}
	}
	return items, nil
}

// cleanBackupLeftovers removes what earlier restores and drills left; one
// that still cannot be removed stays listed for the next run.
func (s *store) cleanBackupLeftovers(ctx context.Context) error {
	items, err := s.leftovers()
	if err != nil {
		return err
	}
	kept := []backupLeftover{}
	for _, l := range items {
		if s.backup.Cleanup(ctx, l) != nil {
			kept = append(kept, l)
		}
	}
	s.sweepWordPressLive()
	if len(kept) == len(items) {
		return nil
	}
	return s.writeBackup("leftovers", kept)
}

// cleanBackupLeftoversAtStart runs once before the broker's socket accepts
// requests. A broker stopped mid-restore leaves the staging folder, which
// holds the temporary MariaDB user's option file with its password, and
// that user. It answers an error when anything is still left, such as a
// user that could not be dropped because MariaDB is not running yet; the
// broker starts anyway, and each backup operation tries again first.
func (s *store) cleanBackupLeftoversAtStart(ctx context.Context) error {
	if s.backup == nil {
		return nil
	}
	s.backupMu.Lock()
	defer s.keepBackupLockAtStart()
	// A broker stopped mid-dump leaves up to the dump cap per database in its
	// state, which otherwise stays until that account's next backup.
	dumpsErr := s.backup.SweepDumps()
	if err := s.cleanBackupLeftovers(ctx); err != nil {
		return err
	}
	if dumpsErr != nil {
		return dumpsErr
	}
	items, err := s.leftovers()
	if err != nil {
		return err
	}
	if len(items) > 0 {
		return ErrUnavailable
	}
	return nil
}

// recordLeftover lists a restore's or drill's root-side state before any of
// it is made.
func (s *store) recordLeftover(l backupLeftover) error {
	items, err := s.leftovers()
	if err != nil {
		return err
	}
	if len(items) >= maxBackupLeftovers {
		return ErrUnavailable
	}
	return s.writeBackup("leftovers", append(items, l))
}

// finishLeftover removes the state and then its entry; if the removal
// fails, the entry stays for the next run.
func (s *store) finishLeftover(l backupLeftover) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if s.backup.Cleanup(ctx, l) != nil {
		return
	}
	items, err := s.leftovers()
	if err != nil {
		return
	}
	kept := []backupLeftover{}
	for _, item := range items {
		if item.Op != l.Op {
			kept = append(kept, item)
		}
	}
	_ = s.writeBackup("leftovers", kept)
}

func restoreUserName() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", ErrUnavailable
	}
	return "sifruno_rst_" + hex.EncodeToString(b[:]), nil
}

// backupReady looks the account up under the broker lock; the backup,
// list or drill itself runs outside it. They change no account, so another
// account's unfinished operation does not stop them: only this account
// must have none.
func (s *store) backupReady(ctx context.Context, id string) (record, []string, error) {
	if snapshotReentry(ctx, s) {
		return record{}, nil, ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !idPattern.MatchString(id) {
		return record{}, nil, ErrInvalid
	}
	if s.backup == nil {
		return record{}, nil, ErrUnavailable
	}
	if ctx.Err() != nil || s.healthy() != nil {
		return record{}, nil, ErrUnavailable
	}
	if err := s.refreshed(ctx); err != nil {
		return record{}, nil, err
	}
	items, err := s.records()
	if err != nil {
		return record{}, nil, err
	}
	names := make([]string, 0, len(items))
	for _, r := range items {
		names = append(names, r.Account.Username)
	}
	for _, r := range items {
		if r.Account.ID != id {
			continue
		}
		if r.Pending != nil || r.Account.State == "recovery_required" {
			return record{}, nil, recovery("backup", r, "the account's unfinished operation", errHoldsEveryChange)
		}
		return r, names, nil
	}
	return record{}, nil, ErrNotFound
}

// backupKey makes the key pair and password the first time and reads the
// public key. It has its own lock, so the status never waits for a backup
// that may run for hours.
func (s *store) backupKey(ctx context.Context) (string, bool, error) {
	s.backupKeyMu.Lock()
	defer s.backupKeyMu.Unlock()
	return s.backup.Status(ctx)
}

func (s *store) configuredTarget() (BackupTarget, error) {
	t, found, err := s.target()
	if err != nil {
		return BackupTarget{}, err
	}
	if !found {
		return BackupTarget{}, &BackupError{Step: "target", Detail: "no backup storage is set up"}
	}
	return t.Target, nil
}

func backupContext(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), limit)
}

func (s *store) backupStatus(ctx context.Context) (BackupStatus, error) {
	if ctx == nil {
		return BackupStatus{}, ErrInvalid
	}
	if s.backup == nil {
		return BackupStatus{}, ErrUnavailable
	}
	key, ready, err := s.backupKey(ctx)
	if err != nil {
		return BackupStatus{}, err
	}
	t, found, err := s.target()
	if err != nil {
		return BackupStatus{}, err
	}
	status := BackupStatus{Ready: ready, PublicKey: key, Configured: found, PasswordSaved: found && t.PasswordSaved}
	if found {
		target := t.Target
		status.Target = &target
		status.Lock = t.lockNow(time.Now())
	}
	return status, nil
}

// showBackupPassword reads the repository password again, only while a
// target is set and the admin has not confirmed saving it. It does not
// wait for a running backup. The password stays in the broker's root-only
// file; this answer is its only copy outside it.
func (s *store) showBackupPassword(ctx context.Context, in BackupPasswordInput, actor string) (BackupPassword, error) {
	if ctx == nil || !validText(in.Reason, 500) || !validText(actor, 120) {
		return BackupPassword{}, ErrInvalid
	}
	if s.backup == nil {
		return BackupPassword{}, ErrUnavailable
	}
	t, found, err := s.target()
	if err != nil {
		return BackupPassword{}, err
	}
	if !found {
		return BackupPassword{}, &BackupError{Step: "target", Detail: "no backup storage is set up"}
	}
	if t.PasswordSaved {
		return BackupPassword{}, ErrConflict
	}
	s.backupKeyMu.Lock()
	defer s.backupKeyMu.Unlock()
	password, err := s.backup.Password()
	if err != nil {
		return BackupPassword{}, err
	}
	return BackupPassword{Password: password}, nil
}

// confirmBackupPassword records that the admin saved the repository
// password: from then on no answer carries it. Confirming twice is fine.
func (s *store) confirmBackupPassword(ctx context.Context, in BackupPasswordInput, actor string) (BackupStatus, error) {
	if ctx == nil || !validText(in.Reason, 500) || !validText(actor, 120) {
		return BackupStatus{}, ErrInvalid
	}
	if s.backup == nil {
		return BackupStatus{}, ErrUnavailable
	}
	_, err := s.updateTarget(func(cur storedTarget, found bool) (storedTarget, error) {
		if !found {
			return storedTarget{}, &BackupError{Step: "target", Detail: "no backup storage is set up"}
		}
		cur.PasswordSaved = true
		return cur, nil
	})
	if err != nil {
		return BackupStatus{}, err
	}
	return s.backupStatus(ctx)
}

func (s *store) setBackupTarget(ctx context.Context, in BackupTargetInput, actor string) (BackupTargetResult, error) {
	if ctx == nil {
		return BackupTargetResult{}, ErrInvalid
	}
	t, ok := validBackupTarget(in, actor)
	if !ok {
		return BackupTargetResult{}, ErrInvalid
	}
	if s.backup == nil {
		return BackupTargetResult{}, ErrUnavailable
	}
	if err := addOnlyRefused(t); err != nil {
		return BackupTargetResult{}, err
	}
	// A target change does not wait behind a running backup: it would apply
	// long after the caller gave up, with the password shown to no one.
	if !s.backupMu.TryLock() {
		return BackupTargetResult{}, ErrConflict
	}
	defer s.backupMu.Unlock()
	work, cancel := backupContext(ctx, backupTargetTimeout)
	defer cancel()
	if _, _, err := s.backupKey(work); err != nil {
		return BackupTargetResult{}, err
	}
	if err := s.cleanBackupLeftovers(work); err != nil {
		return BackupTargetResult{}, err
	}
	initialized, lock, err := s.backup.SetTarget(work, t)
	if err != nil {
		return BackupTargetResult{}, err
	}
	// The storage's host keys are in place: it is saved before anything
	// else is asked of it. Writing this answer does not count as the admin having the password:
	// a dropped answer would lose it. It stays available until the admin
	// confirms saving it, which a target change keeps.
	saved, err := s.updateTarget(func(cur storedTarget, found bool) (storedTarget, error) {
		return storedTarget{Target: t, PasswordSaved: found && cur.PasswordSaved, Actor: actor, Reason: in.Reason, UpdatedAt: time.Now().UTC(), Lock: lock.afterTarget(cur, t)}, nil
	})
	if err != nil {
		return BackupTargetResult{}, err
	}
	result := BackupTargetResult{Initialized: initialized}
	if !saved.PasswordSaved {
		if result.Password, err = s.backup.Password(); err != nil {
			return BackupTargetResult{}, err
		}
	}
	saved = s.measure(work, saved)
	key, ready, err := s.backupKey(work)
	if err != nil {
		return BackupTargetResult{}, err
	}
	result.Status = BackupStatus{Ready: ready, PublicKey: key, Configured: true, Target: &t, PasswordSaved: saved.PasswordSaved, Lock: saved.lockNow(time.Now())}
	return result, nil
}

// openBackupTarget takes back a repository made with another password: the
// one this server had before it was rebuilt. The password must open it
// before anything is saved, and a password in use is replaced only when the
// admin asks for that and has saved it, since the broker keeps no copy.
func (s *store) openBackupTarget(ctx context.Context, in BackupOpenInput, actor string) (BackupStatus, error) {
	if ctx == nil {
		return BackupStatus{}, ErrInvalid
	}
	t, ok := validBackupOpen(in, actor)
	if !ok {
		return BackupStatus{}, ErrInvalid
	}
	if s.backup == nil {
		return BackupStatus{}, ErrUnavailable
	}
	if err := addOnlyRefused(t); err != nil {
		return BackupStatus{}, err
	}
	// Nothing may run restic while its password changes.
	if !s.backupMu.TryLock() {
		return BackupStatus{}, ErrConflict
	}
	defer s.backupMu.Unlock()
	work, cancel := backupContext(ctx, backupTargetTimeout)
	defer cancel()
	if _, _, err := s.backupKey(work); err != nil {
		return BackupStatus{}, err
	}
	if err := s.cleanBackupLeftovers(work); err != nil {
		return BackupStatus{}, err
	}
	old, found, err := s.target()
	if err != nil {
		return BackupStatus{}, err
	}
	if found {
		own, err := s.backup.Password()
		if err != nil {
			return BackupStatus{}, err
		}
		if own != in.Password {
			where := old.Target.User + "@" + old.Target.Host + ":" + old.Target.Path
			if !old.PasswordSaved {
				return BackupStatus{}, &BackupError{Step: "in_use", Detail: "Backup storage is already set up (" + where + ") with another password, and nobody has confirmed saving that password. Save it first: without it the backups made there cannot be opened again."}
			}
			if !in.Replace {
				return BackupStatus{}, &BackupError{Step: "in_use", Detail: "Backup storage is already set up (" + where + ") with another password. Confirm that this server should use the other storage from now on: it keeps no copy of the present password."}
			}
		}
	}
	// The status makes the password file when there is none; it waits here
	// rather than find it half changed.
	s.backupKeyMu.Lock()
	lock, err := s.backup.OpenTarget(work, t, in.Password)
	s.backupKeyMu.Unlock()
	if err != nil {
		return BackupStatus{}, err
	}
	// The password and the host keys are in place: saved first, as above.
	saved, err := s.updateTarget(func(cur storedTarget, _ bool) (storedTarget, error) {
		return storedTarget{Target: t, PasswordSaved: true, Actor: actor, Reason: in.Reason, UpdatedAt: time.Now().UTC(), Lock: lock.afterTarget(cur, t)}, nil
	})
	if err != nil {
		return BackupStatus{}, err
	}
	s.measure(work, saved)
	return s.backupStatus(work)
}

// addOnlyRefused is the refusal of a target that this server can never be
// held to only adding to.
func addOnlyRefused(t BackupTarget) error {
	if !t.AppendOnly {
		return nil
	}
	if why, detail := addOnlyProblem(t); why != "" {
		return notLocked(BackupLock{Why: why, Detail: detail})
	}
	return nil
}

// measure adds to a target that was just saved how much the storage holds,
// and answers the target as it is then. The target counts as changed without
// it: the nightly check reads it again.
func (s *store) measure(ctx context.Context, saved storedTarget) storedTarget {
	if saved.Lock == nil {
		return saved
	}
	// A slow storage leaves the answer the time it needs.
	if end, ok := ctx.Deadline(); ok && time.Until(end) <= storedTimeout+15*time.Second {
		return saved
	}
	stored := s.backup.Stored(ctx, saved.Target)
	if stored == nil {
		return saved
	}
	measured, err := s.updateTarget(func(cur storedTarget, found bool) (storedTarget, error) {
		if !found || cur.Lock == nil || !sameTarget(cur.Target, saved.Target) {
			return storedTarget{}, ErrConflict
		}
		lock := *cur.Lock
		lock.Stored = stored
		cur.Lock = &lock
		return cur, nil
	})
	if err != nil {
		return saved
	}
	return measured
}

// checkBackupLock asks the append-only storage again for what it must
// refuse, and keeps the answer, whatever it is. It does not wait for a
// running backup, which it does not disturb: it names no file of a backup.
func (s *store) checkBackupLock(ctx context.Context, in BackupLockInput, actor string) (BackupStatus, error) {
	if ctx == nil || !validText(in.Reason, 500) || !validText(actor, 120) {
		return BackupStatus{}, ErrInvalid
	}
	if s.backup == nil {
		return BackupStatus{}, ErrUnavailable
	}
	if !s.backupLockMu.TryLock() {
		return BackupStatus{}, ErrConflict
	}
	defer s.backupLockMu.Unlock()
	t, err := s.configuredTarget()
	if err != nil {
		return BackupStatus{}, err
	}
	if !t.AppendOnly {
		return BackupStatus{}, &BackupError{Step: "plain", Detail: "the backup storage is an SFTP one, where this server can delete"}
	}
	work, cancel := backupContext(ctx, backupTargetTimeout)
	defer cancel()
	lock := s.backup.CheckLock(work, t)
	if lock.Why != "connect" && lock.Why != "timeout" && lock.Why != "tools" {
		lock.Stored = s.backup.Stored(work, t)
	}
	if _, err = s.updateTarget(func(cur storedTarget, found bool) (storedTarget, error) {
		// The storage was changed meanwhile: the answer is about another one.
		if !found || !sameTarget(cur.Target, t) {
			return storedTarget{}, ErrConflict
		}
		cur.Lock = lock.after(cur.Lock)
		return cur, nil
	}); err != nil {
		return BackupStatus{}, err
	}
	return s.backupStatus(work)
}

func (s *store) backupAccount(ctx context.Context, id string, in BackupInput, actor string) (Snapshot, error) {
	if ctx == nil {
		return Snapshot{}, ErrInvalid
	}
	if !validBackupInput(in, actor) {
		return Snapshot{}, ErrInvalid
	}
	r, names, err := s.backupReady(ctx, id)
	if err != nil {
		return Snapshot{}, err
	}
	dbs, ok := accountDatabases(in.Databases, r.Account.Username, names)
	if !ok {
		return Snapshot{}, ErrInvalid
	}
	if r.Account.State == "recovery_required" || s.native.VerifyIdentity(r) != nil {
		return Snapshot{}, ErrConflict
	}
	// Before it waits, for a plain answer, and again once nothing can close it.
	if err = s.refuseClosed(ctx, r); err != nil {
		return Snapshot{}, err
	}
	release, err := s.takeBackupLock(ctx, "")
	if err != nil {
		return Snapshot{}, err
	}
	defer release()
	work, cancel := backupContext(ctx, backupTimeout)
	defer cancel()
	if err = s.refuseClosed(work, r); err != nil {
		return Snapshot{}, err
	}
	t, err := s.configuredTarget()
	if err != nil {
		return Snapshot{}, err
	}
	if err = s.cleanBackupLeftovers(work); err != nil {
		return Snapshot{}, err
	}
	return s.backup.Backup(work, t, r, dbs)
}

// listBackups does not wait for a running backup: restic lists without a
// lock.
func (s *store) listBackups(ctx context.Context, id string) ([]Snapshot, error) {
	if ctx == nil {
		return nil, ErrInvalid
	}
	r, _, err := s.backupReady(ctx, id)
	if err != nil {
		return nil, err
	}
	t, err := s.configuredTarget()
	if err != nil {
		return nil, err
	}
	work, cancel := backupContext(ctx, backupListTimeout)
	defer cancel()
	return s.backup.Snapshots(work, t, r)
}

func (s *store) restoreAccount(ctx context.Context, id string, in RestoreInput, actor string) (RestoreResult, error) {
	if ctx == nil {
		return RestoreResult{}, ErrInvalid
	}
	if !validRestoreInput(in, actor) {
		return RestoreResult{}, ErrInvalid
	}
	dbs, _, err := s.restoreInto(ctx, id, in, nil)
	if err != nil {
		return RestoreResult{}, err
	}
	return RestoreResult{Snapshot: in.Snapshot, Files: in.Files, Databases: dbs}, nil
}

// oldWebsites lists the backups in the storage whose account is not on this
// server. It does not wait for a running backup.
func (s *store) oldWebsites(ctx context.Context) ([]OldWebsite, error) {
	if ctx == nil {
		return nil, ErrInvalid
	}
	here, err := s.accountsHere(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.configuredTarget()
	if err != nil {
		return nil, err
	}
	work, cancel := backupContext(ctx, backupListTimeout)
	defer cancel()
	return s.backup.OldWebsites(work, t, here)
}

// accountsHere are the IDs of the accounts on this server, an error rather
// than a shorter list when one cannot be read.
func (s *store) accountsHere(ctx context.Context) ([]string, error) {
	if snapshotReentry(ctx, s) {
		return nil, ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.backup == nil || ctx.Err() != nil || s.healthy() != nil {
		return nil, ErrUnavailable
	}
	items, err := s.records()
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(items))
	for _, r := range items {
		ids = append(ids, r.Account.ID)
	}
	return ids, nil
}

// restoreOldWebsite restores a former account's snapshot into the account.
// The snapshot of an account that is on this server is refused: its backups
// go back into its own website only.
func (s *store) restoreOldWebsite(ctx context.Context, id string, in OldRestoreInput, actor string) (OldRestoreResult, error) {
	if ctx == nil || !validOldRestore(in, actor) {
		return OldRestoreResult{}, ErrInvalid
	}
	here, err := s.accountsHere(ctx)
	if err != nil {
		return OldRestoreResult{}, err
	}
	if slices.Contains(here, in.AccountID) {
		return OldRestoreResult{}, ErrConflict
	}
	old := &oldBackup{account: in.AccountID, names: map[string]string{}}
	own := RestoreInput{ExpectedRevision: in.ExpectedRevision, Snapshot: in.Snapshot, Files: true, Databases: []string{}, Reason: in.Reason}
	for _, d := range in.Databases {
		old.names[d.To] = d.From
		own.Databases = append(own.Databases, d.To)
	}
	_, config, err := s.restoreInto(ctx, id, own, old)
	if err != nil {
		return OldRestoreResult{}, err
	}
	if in.Databases == nil {
		in.Databases = []OldDatabase{}
	}
	return OldRestoreResult{Snapshot: in.Snapshot, Databases: in.Databases, Config: config}, nil
}

// restoreInto restores a snapshot into the account, its own or, with old, a
// former account's, and answers the databases it loaded.
func (s *store) restoreInto(ctx context.Context, id string, in RestoreInput, old *oldBackup) ([]string, string, error) {
	r, dbs, names, err := s.beginRestore(ctx, id, in)
	if err != nil {
		return nil, "", err
	}
	defer s.endInstall(id)
	in.Databases = dbs
	// A website that stopped halfway on its way to its test copy's content has
	// the lock kept for it: this is a way back too.
	release, err := s.takeBackupLock(ctx, id)
	if err != nil {
		return nil, "", err
	}
	defer release()
	if in.Files && old == nil {
		if in.clear, err = s.clearClosed(ctx, r); err != nil {
			return nil, "", err
		}
	}
	config, files, err := s.restoreLocked(ctx, r, names, in, old)
	if err != nil {
		if files {
			s.restoredWordPressLive(ctx, r, true, nil, true)
		}
		return nil, "", err
	}
	s.restoredWordPressLive(ctx, r, in.Files, dbs, false)
	return dbs, config, nil
}

// restoreLocked is the restore of an account that beginRestore holds, with
// backupMu taken. in.Databases are the full names. files: they are in the home,
// also when a database failed after them.
func (s *store) restoreLocked(ctx context.Context, r record, names []string, in RestoreInput, old *oldBackup) (config string, files bool, err error) {
	work, cancel := backupContext(ctx, backupTimeout)
	defer cancel()
	t, err := s.configuredTarget()
	if err != nil {
		return "", false, err
	}
	if err = s.cleanBackupLeftovers(work); err != nil {
		return "", false, err
	}
	op, err := randomID()
	if err != nil {
		return "", false, err
	}
	l := backupLeftover{Op: op, Users: map[string]string{}}
	for _, db := range in.Databases {
		if l.Users[db], err = restoreUserName(); err != nil {
			return "", false, err
		}
	}
	if len(in.Databases) > 0 {
		if l.secret, err = randomID(); err != nil {
			return "", false, err
		}
		l.SignIn = nativePasswordHash(l.secret)
	}
	if err = s.recordLeftover(l); err != nil {
		return "", false, err
	}
	defer s.finishLeftover(l)
	stop, start := s.appAside(ctx, r)
	in.beforeCopy = stop
	in.copied = func() { files = true }
	config, err = s.backup.Restore(work, t, r, names, in, old, l)
	// Also when it failed: a part may have been restored by then.
	s.emptySiteCache(ctx, "restore", r)
	start()
	// The copy into the home gives it the staged folder's mode and, with
	// it, that folder's ACL, which has no entry for the web server: a live
	// site would answer 403 until its access is granted again. The grant
	// works on held handles and checks the recorded identities.
	if files && r.Web.enabled() {
		if failed := s.native.GrantWebAccess(work, r); failed != nil {
			logFailure("restore", r.Account.ID, "grant web access", failed)
			err = alsoFailed(err, &BackupError{Step: "copy", Detail: "The files were restored, but the web server's access to the site's folders could not be set again, so the site may answer 403. Change the site's PHP version and back (that sets it again), or check the Panel helper's log (journalctl -u sifruno-broker)."})
		}
	}
	return config, files, err
}

// beginRestore checks the account under the broker lock, answers it with
// the databases to restore and every account's user name, and marks it busy:
// the copy and the import run as the site user, so a delete, suspend, web
// change or WordPress install waits (409) until the restore ends.
func (s *store) beginRestore(ctx context.Context, id string, in RestoreInput) (record, []string, []string, error) {
	if snapshotReentry(ctx, s) {
		return record{}, nil, nil, ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !idPattern.MatchString(id) {
		return record{}, nil, nil, ErrInvalid
	}
	if s.backup == nil {
		return record{}, nil, nil, ErrUnavailable
	}
	items, err := s.mutationReady(ctx)
	if err != nil {
		return record{}, nil, nil, err
	}
	names := make([]string, 0, len(items))
	for _, r := range items {
		names = append(names, r.Account.Username)
	}
	for _, r := range items {
		if r.Account.ID != id {
			continue
		}
		dbs, ok := accountDatabases(in.Databases, r.Account.Username, names)
		if !ok {
			return record{}, nil, nil, ErrInvalid
		}
		if r.Account.Revision != in.ExpectedRevision || r.Account.State != "active" && r.Account.State != "suspended" || s.installing[id] {
			return record{}, nil, nil, ErrConflict
		}
		if s.native.Verify(ctx, r) != nil {
			return record{}, nil, nil, ErrConflict
		}
		if s.installing == nil {
			s.installing = map[string]bool{}
		}
		s.installing[id] = true
		return r, dbs, names, nil
	}
	return record{}, nil, nil, ErrNotFound
}

// drillAccount restores the account's latest snapshot into a root-only
// staging folder, compares it with the snapshot and checks part of the
// repository. It never touches the account. A drill that cannot run, or
// finds a difference, answers Passed false with the step.
func (s *store) drillAccount(ctx context.Context, id string, in DrillInput, actor string) (DrillResult, error) {
	if ctx == nil {
		return DrillResult{}, ErrInvalid
	}
	if !validText(in.Reason, 500) || !validText(actor, 120) {
		return DrillResult{}, ErrInvalid
	}
	r, _, err := s.backupReady(ctx, id)
	if err != nil {
		return DrillResult{}, err
	}
	release, err := s.takeBackupLock(ctx, "")
	if err != nil {
		return DrillResult{}, err
	}
	defer release()
	work, cancel := backupContext(ctx, backupTimeout)
	defer cancel()
	now := time.Now().UTC()
	failed := func(err error) (DrillResult, error) {
		var step *BackupError
		if !errors.As(err, &step) {
			return DrillResult{}, err
		}
		return DrillResult{AccountID: id, CheckedAt: now, Subset: drillSubset(now), Step: step.Step, Detail: step.Detail}, nil
	}
	t, err := s.configuredTarget()
	if err != nil {
		return failed(err)
	}
	if err = s.cleanBackupLeftovers(work); err != nil {
		return DrillResult{}, err
	}
	op, err := randomID()
	if err != nil {
		return DrillResult{}, err
	}
	l := backupLeftover{Op: op}
	if err = s.recordLeftover(l); err != nil {
		return DrillResult{}, err
	}
	defer s.finishLeftover(l)
	result, err := s.backup.Drill(work, t, r, l, now)
	if err != nil {
		return failed(err)
	}
	return result, nil
}

func (s *store) pruneBackups(ctx context.Context, in PruneInput, actor string) (PruneResult, error) {
	if ctx == nil {
		return PruneResult{}, ErrInvalid
	}
	if !validText(in.Reason, 500) || !validText(actor, 120) {
		return PruneResult{}, ErrInvalid
	}
	if s.backup == nil {
		return PruneResult{}, ErrUnavailable
	}
	release, err := s.takeBackupLock(ctx, "")
	if err != nil {
		return PruneResult{}, err
	}
	defer release()
	work, cancel := backupContext(ctx, backupTimeout)
	defer cancel()
	t, err := s.configuredTarget()
	if err != nil {
		return PruneResult{}, err
	}
	if t.AppendOnly {
		return PruneResult{}, &BackupError{Step: "locked", Detail: "this server can only add to the backup storage; old backups are removed on the storage server itself"}
	}
	if err = s.cleanBackupLeftovers(work); err != nil {
		return PruneResult{}, err
	}
	keep, err := s.wordPressLiveNeeds()
	if err != nil {
		return PruneResult{}, err
	}
	return s.backup.Prune(work, t, keep)
}

// backupServer copies the panel's and the broker's state to the storage.
func (s *store) backupServer(ctx context.Context, in ServerCopyInput, actor string) (ServerCopy, error) {
	if ctx == nil || !validServerCopy(in, actor) {
		return ServerCopy{}, ErrInvalid
	}
	if s.backup == nil {
		return ServerCopy{}, ErrUnavailable
	}
	release, err := s.takeBackupLock(ctx, "")
	if err != nil {
		return ServerCopy{}, err
	}
	defer release()
	work, cancel := backupContext(ctx, backupTimeout)
	defer cancel()
	t, err := s.configuredTarget()
	if err != nil {
		return ServerCopy{}, err
	}
	if err = s.cleanBackupLeftovers(work); err != nil {
		return ServerCopy{}, err
	}
	accounts, err := s.serverCopyAccounts(work)
	if err != nil {
		return ServerCopy{}, err
	}
	return s.backup.BackupServer(work, t, serverState{panelUID: s.opts.ControllerUID, accounts: accounts,
		broker: func(take func(io.WriterTo, int64) error) error {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.healthy() != nil {
				return ErrUnavailable
			}
			return s.db.View(func(tx *bolt.Tx) error { return take(tx, tx.Size()) })
		}})
}

// serverCopyAccounts writes down every website, by user name, for the admin
// who makes them again on a new server.
func (s *store) serverCopyAccounts(ctx context.Context) ([]byte, error) {
	if snapshotReentry(ctx, s) {
		return nil, ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || s.healthy() != nil {
		return nil, ErrUnavailable
	}
	items, err := s.records()
	if err != nil {
		return nil, err
	}
	out := make([]serverCopyAccount, 0, len(items))
	for _, r := range items {
		a := serverCopyAccount{Username: r.Account.Username, Domain: r.Account.Domain, State: r.Account.State, Plan: r.Account.Plan, Limits: limitsOf(r.Account),
			PHPVersion: r.Web.PHPVersion, QuotaMiB: r.Web.QuotaMiB, PlainHTTP: r.Account.PlainHTTP, SSHKeys: splitSSHKeys(r.SSHKeys)}
		if d, ok := decodeSiteDomains(r.Domains); ok {
			a.Aliases, a.Redirects = d.Aliases, d.Redirects
		}
		own := recordOwnProtection(r)
		a.Protected, a.Blocked = own.names(), own.Blocked
		if a.Cron, err = s.cronJobs(r.Account.ID, r.Cron); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Username < out[j].Username })
	return json.MarshalIndent(out, "", "  ")
}
