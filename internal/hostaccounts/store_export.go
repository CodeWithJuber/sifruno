package hostaccounts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
	"sifruno/internal/cpsource"
)

// exportState is the store's part of exports (export.go).
type exportState struct {
	engine exportEngine
	// run lets one export run at a time on the server: each reads a whole
	// site and compresses it.
	run sync.Mutex
	// mu guards the records in exportBucket and running.
	mu      sync.Mutex
	running map[string]*exportProgress
	// now is the clock; tests set their own.
	now func() time.Time
}

func (s *store) exportNow() time.Time {
	if s.exports.now != nil {
		return s.exports.now().UTC()
	}
	return time.Now().UTC()
}

// exportRecords reads every export record; one that does not read back as
// written is reported, never guessed at.
func (s *store) exportRecords() (map[string]exportRecord, error) {
	out := map[string]exportRecord{}
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(exportBucket)
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			var e exportRecord
			if !idPattern.Match(k) || json.Unmarshal(v, &e) != nil || !e.valid() {
				return ErrUnavailable
			}
			out[string(k)] = e
			return nil
		})
	})
	if err != nil {
		return nil, ErrUnavailable
	}
	return out, nil
}

func (s *store) putExport(id string, e exportRecord) error {
	raw, err := json.Marshal(e)
	if err != nil || !e.valid() {
		return ErrUnavailable
	}
	if s.db.Update(func(tx *bolt.Tx) error {
		b, e := tx.CreateBucketIfNotExists(exportBucket)
		if e != nil {
			return e
		}
		return b.Put([]byte(id), raw)
	}) != nil {
		return ErrUnavailable
	}
	return nil
}

func (s *store) dropExport(id string) error {
	if s.db.Update(func(tx *bolt.Tx) error {
		if b := tx.Bucket(exportBucket); b != nil {
			return b.Delete([]byte(id))
		}
		return nil
	}) != nil {
		return ErrUnavailable
	}
	return nil
}

// ExportAccount writes the account's website as its backup file. The
// checks come first and make nothing: the input, the account settled and
// its own (backupReady), the databases its own, a website to export, and
// what only root controls. Then the export's record is written, naming who
// asked and the folder it uses, before anything is made; the databases are
// dumped under the backup lock (their temporary MariaDB users are on the
// backup leftover list), and the files are written outside it. A failure
// removes the folder and the record.
func (s *store) exportAccount(ctx context.Context, id string, in ExportInput, actor string) (ExportStatus, error) {
	if ctx == nil || !validExportInput(in, actor) {
		return ExportStatus{}, ErrInvalid
	}
	if s.exports.engine == nil || s.backup == nil {
		return ExportStatus{}, ErrUnavailable
	}
	r, names, err := s.backupReady(ctx, id)
	if err != nil {
		return ExportStatus{}, err
	}
	dbs, ok := accountDatabases(in.Databases, r.Account.Username, names)
	if !ok {
		return ExportStatus{}, ErrInvalid
	}
	if !r.Web.enabled() {
		return ExportStatus{}, &BackupError{Step: "site", Detail: "This hosting account has no website yet, so there is nothing to export."}
	}
	if s.native.VerifyIdentity(r) != nil {
		return ExportStatus{}, ErrConflict
	}
	jobs, err := s.cronJobs(id, r.Cron)
	if err != nil {
		return ExportStatus{}, ErrRecovery
	}
	aliases := []string{}
	if r.Domains != "" {
		d, ok := decodeSiteDomains(r.Domains)
		if !ok {
			return ExportStatus{}, ErrUnavailable
		}
		aliases = d.Aliases
	}
	if !s.exports.run.TryLock() {
		return ExportStatus{}, ErrConflict
	}
	defer s.exports.run.Unlock()
	work, cancel := backupContext(ctx, exportTimeout)
	defer cancel()
	op, err := randomID()
	if err != nil {
		return ExportStatus{}, err
	}
	started := s.exportNow()
	rec := exportRecord{Op: op, State: ExportRunning, Name: exportName(r.Account.Username), Databases: dbs, Actor: actor, Reason: in.Reason, StartedAt: started}
	p := &exportProgress{step: ExportStepFiles}
	if len(dbs) > 0 {
		p.step = ExportStepDatabases
	}
	// A file made before for the account goes first: one file per account.
	s.exports.mu.Lock()
	err = s.exports.engine.Remove(id)
	if err == nil {
		err = s.putExport(id, rec)
	}
	if err == nil {
		if s.exports.running == nil {
			s.exports.running = map[string]*exportProgress{}
		}
		s.exports.running[id] = p
	}
	s.exports.mu.Unlock()
	if err != nil {
		return ExportStatus{}, ErrUnavailable
	}
	done := false
	defer func() {
		s.exports.mu.Lock()
		defer s.exports.mu.Unlock()
		delete(s.exports.running, id)
		if !done && s.exports.engine.Remove(id) == nil {
			_ = s.dropExport(id)
		}
	}()
	job := exportJob{Record: r, Databases: dbs, Others: names, Cron: jobs, Aliases: aliases, IncludeKey: in.IncludeKey, Now: started}
	users := []cpsource.DatabaseUser{}
	if len(dbs) > 0 {
		if users, err = s.exportDumps(work, job, p); err != nil {
			return ExportStatus{}, err
		}
	}
	p.set(ExportStepFiles)
	size, certificate, err := s.exports.engine.Archive(work, job, users, p)
	if err != nil {
		return ExportStatus{}, err
	}
	rec.State, rec.Size, rec.Certificate, rec.ExpiresAt = ExportReady, size, certificate, s.exportNow().Add(exportLifetime)
	s.exports.mu.Lock()
	err = s.putExport(id, rec)
	s.exports.mu.Unlock()
	if err != nil {
		return ExportStatus{}, err
	}
	done = true
	return exportStatusOf(id, rec, nil), nil
}

// exportDumps runs the database step under the backup lock: its temporary
// MariaDB users and their staging folder are on the backup leftover list,
// which every backup operation cleans first.
func (s *store) exportDumps(ctx context.Context, job exportJob, p *exportProgress) ([]cpsource.DatabaseUser, error) {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	if err := s.cleanBackupLeftovers(ctx); err != nil {
		return nil, err
	}
	op, err := randomID()
	if err != nil {
		return nil, err
	}
	l := backupLeftover{Op: op, Users: map[string]string{}}
	for _, db := range job.Databases {
		if l.Users[db], err = restoreUserName(); err != nil {
			return nil, err
		}
	}
	if err = s.recordLeftover(l); err != nil {
		return nil, err
	}
	defer s.finishLeftover(l)
	return s.exports.engine.Dumps(ctx, job, l, p)
}

func exportStatusOf(id string, rec exportRecord, p *exportProgress) ExportStatus {
	out := ExportStatus{AccountID: id, State: rec.State, Name: rec.Name, Databases: append([]string{}, rec.Databases...), Certificate: rec.Certificate, StartedAt: rec.StartedAt}
	if p != nil {
		out.State = ExportRunning
		out.Step, out.Bytes = p.read()
		out.Certificate = false
		return out
	}
	out.Bytes, out.ExpiresAt = rec.Size, rec.ExpiresAt
	return out
}

// exportStatus answers the account's export: the running one with its
// progress, the finished file, or none. It never waits for a running
// export.
func (s *store) exportStatus(ctx context.Context, id string) (ExportStatus, error) {
	if ctx == nil || !idPattern.MatchString(id) {
		return ExportStatus{}, ErrInvalid
	}
	if s.exports.engine == nil {
		return ExportStatus{}, ErrUnavailable
	}
	if !s.accountIDs()[id] {
		return ExportStatus{}, ErrNotFound
	}
	s.exports.mu.Lock()
	defer s.exports.mu.Unlock()
	items, err := s.exportRecords()
	if err != nil {
		return ExportStatus{}, err
	}
	rec, found := items[id]
	if p := s.exports.running[id]; p != nil && found {
		return exportStatusOf(id, rec, p), nil
	}
	if !found || rec.State != ExportReady || !s.exportNow().Before(rec.ExpiresAt) {
		return ExportStatus{AccountID: id, State: ExportNone, Databases: []string{}}, nil
	}
	return exportStatusOf(id, rec, nil), nil
}

// exportFile opens the account's finished file for its download.
func (s *store) exportFile(ctx context.Context, id string) (ExportStatus, io.ReadCloser, error) {
	status, err := s.exportStatus(ctx, id)
	if err != nil {
		return ExportStatus{}, nil, err
	}
	if status.State != ExportReady {
		return ExportStatus{}, nil, ErrNotFound
	}
	f, size, err := s.exports.engine.Open(id, status.Name)
	if err != nil {
		return ExportStatus{}, nil, err
	}
	if size != status.Bytes {
		f.Close()
		return ExportStatus{}, nil, ErrUnavailable
	}
	return status, f, nil
}

// deleteExport removes the account's finished file, after its download or
// when the person asks; a running export is not stopped (409).
func (s *store) deleteExport(ctx context.Context, id string, in ExportDeleteInput, actor string) (ExportStatus, error) {
	if ctx == nil || !idPattern.MatchString(id) || !validText(in.Reason, 500) || !validText(actor, 120) {
		return ExportStatus{}, ErrInvalid
	}
	if s.exports.engine == nil {
		return ExportStatus{}, ErrUnavailable
	}
	if !s.accountIDs()[id] {
		return ExportStatus{}, ErrNotFound
	}
	s.exports.mu.Lock()
	defer s.exports.mu.Unlock()
	if s.exports.running[id] != nil {
		return ExportStatus{}, ErrConflict
	}
	if err := s.exports.engine.Remove(id); err != nil {
		return ExportStatus{}, err
	}
	if err := s.dropExport(id); err != nil {
		return ExportStatus{}, err
	}
	return ExportStatus{AccountID: id, State: ExportNone, Databases: []string{}}, nil
}

// sweepExports removes every export folder and record that no running
// export holds and no finished, unexpired file of an existing account
// keeps: a running record left by a broker that stopped half way, an
// expired file, a deleted account's file, and a folder no record names. A
// folder that cannot be removed keeps its record for the next sweep.
func (s *store) sweepExports() error {
	if s.exports.engine == nil {
		return nil
	}
	ids := s.accountIDs()
	now := s.exportNow()
	s.exports.mu.Lock()
	defer s.exports.mu.Unlock()
	items, err := s.exportRecords()
	if err != nil {
		return err
	}
	failed := false
	kept := map[string]bool{}
	for id, rec := range items {
		if s.exports.running[id] != nil || (rec.State == ExportReady && now.Before(rec.ExpiresAt) && ids[id]) {
			kept[id] = true
			continue
		}
		if s.exports.engine.Remove(id) != nil || s.dropExport(id) != nil {
			failed = true
		}
	}
	folders, err := s.exports.engine.Folders()
	if err != nil {
		return err
	}
	for _, id := range folders {
		if !kept[id] && s.exports.running[id] == nil && s.exports.engine.Remove(id) != nil {
			failed = true
		}
	}
	if failed {
		return ErrUnavailable
	}
	return nil
}

// expireExports sweeps now and then every interval, so a file nobody
// downloads is gone after its 24 hours even when nothing else runs.
func (s *store) expireExports(ctx context.Context, interval time.Duration) {
	if s.exports.engine == nil {
		return
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if s.sweepExports() != nil {
			fmt.Fprintln(os.Stderr, "sifruno broker: an expired or unfinished website export could not be removed yet; the next sweep tries again")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
