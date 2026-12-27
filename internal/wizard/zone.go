package wizard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"sifruno/internal/cpsource"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/securestate"
	"sifruno/internal/sitemodel"
)

// The old server's DNS zone of a moved website (issue #159). A move from
// cPanel keeps the zone file it read as text, in a private file of its own
// beside the job file, for as long as the job names a website: jobs.json
// takes no new field, since an older panel refuses a file with one. No
// record is written from it here. The website's DNS section offers it, and
// a person takes over what they tick (internal/api, website_dns_import.go).

const (
	zoneDir    = "zones"
	zoneSuffix = ".zone"

	// zoneKept ends the source step's words when the zone is kept.
	zoneKept = " The old DNS zone's records are kept too: take over the ones you need on the website's Domains and SSL page, if this server is to host the domain's DNS."

	// zoneNone ends them when the backup file never held one.
	zoneNone = " The backup file holds no DNS zone for this domain."
)

// keepZone keeps the zone the plan or WHM gave with the job, and answers
// what the step says of it. One that could not be had or saved is a note,
// but a backup file that never held one is not: the website moves all the
// same.
func (j *run) keepZone(ctx context.Context) string {
	m, mr := j.job.Migration, j.migration
	text := mr.plan.DNSZone
	if m.Via == hostaccounts.ViaWHM {
		var err error
		if text, err = mr.options.WHM.Zone(ctx, m.Source, mr.plan.Domain); err != nil {
			j.note(cpsource.ZoneNotKept(cpsource.ZoneFailure(err)))
			return ""
		}
	}
	if text == "" {
		if slices.ContainsFunc(mr.plan.NotCarried, func(i sitemodel.Item) bool { return i.Part == "info" && i.Text == cpsource.ZoneNone }) {
			return zoneNone
		}
		return "" // a note of the plan says why
	}
	if err := j.runner.store.keepZone(j.job.ID, text); err != nil {
		fmt.Fprintf(logOutput, "website job %s: saving the old DNS zone failed: %v\n", j.job.ID, err)
		j.note(cpsource.ZoneNotKept("this server could not save them"))
		return ""
	}
	return zoneKept
}

// zoneJob is the newest job that moved a website into this account with
// this domain.
func (r *Runner) zoneJob(accountID, domain string) (Job, bool) {
	for _, j := range r.store.sites() {
		if j.Kind == KindMigration && j.Result.AccountID == accountID {
			return j, j.Domain == domain
		}
	}
	return Job{}, false
}

// CPanelSource says whether the website was moved here from cPanel, and from
// which server: "" when that is not known, as with a backup file.
func (r *Runner) CPanelSource(accountID, domain string) (host string, moved bool) {
	j, ok := r.zoneJob(accountID, domain)
	if !ok || j.Migration == nil {
		return "", false
	}
	switch j.Migration.Via {
	case "", hostaccounts.ViaWHM:
		return j.Migration.SourceHost, true
	case hostaccounts.ViaArchive:
		// A cPanel file only: the Email page would offer mailboxes with
		// their old passwords and ask for a cPanel login.
		if j.Migration.SourceHost != hostaccounts.ArchivePanels[""] {
			break
		}
		return "", true
	}
	return "", false
}

// OldZoneAt is when the move that made this website read its domain's DNS
// zone on the old server, RFC 3339, or "" when none is kept.
func (r *Runner) OldZoneAt(accountID, domain string) string {
	j, ok := r.zoneJob(accountID, domain)
	if !ok {
		return ""
	}
	if info, err := os.Lstat(r.store.zonePath(j.ID)); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return j.CreatedAt
}

// OldZone is that zone file's text, or "" when none is kept.
func (r *Runner) OldZone(accountID, domain string) (string, error) {
	j, ok := r.zoneJob(accountID, domain)
	if !ok {
		return "", nil
	}
	return r.store.zone(j.ID)
}

func (s *Store) zonePath(id string) string { return filepath.Join(s.dir, zoneDir, id+zoneSuffix) }

// keepZone saves the zone file read for a job.
func (s *Store) keepZone(id, text string) error {
	if !ValidID(id) || len(text) > cpsource.MaxZone {
		return errors.New("not a zone file this store keeps")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.zonePath(id)
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), storeDirMode); err != nil {
		return err
	}
	return replaceFile(path, []byte(text))
}

// zone reads the zone file kept for a job; "" when there is none.
func (s *Store) zone(id string) (string, error) {
	if !ValidID(id) {
		return "", nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.zonePath(id)
	if err := securestate.CheckPath(path); err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, cpsource.MaxZone+1))
	if err != nil {
		return "", err
	}
	return cpsource.ZoneText(raw)
}

// sweepZonesLocked deletes the zone files whose job no longer stands for a
// website: the move failed, the website was deleted, or the job was dropped.
func (s *Store) sweepZonesLocked() {
	dir := filepath.Join(s.dir, zoneDir)
	items, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	for _, item := range items {
		id, _ := strings.CutSuffix(item.Name(), zoneSuffix)
		if slices.ContainsFunc(s.jobs, func(j Job) bool { return j.ID == id && (j.State == StateRunning || j.namesSite()) }) {
			continue
		}
		if e := os.Remove(filepath.Join(dir, item.Name())); e != nil && err == nil {
			err = e
		}
	}
	if err != nil {
		fmt.Fprintf(logOutput, "website jobs: an old DNS zone could not be deleted: %v\n", err)
	}
}
