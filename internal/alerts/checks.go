package alerts

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/serverinfo"
	"sifruno/internal/sitebackups"
	"sifruno/internal/wizard"
)

// Check is one check on the fixed list. Run answers what needs attention
// now, or an error when its source cannot be read; the evaluator then keeps
// the check's earlier findings rather than clearing them.
type Check interface {
	Kind() string
	Run(ctx context.Context, now time.Time) ([]Finding, error)
}

// ErrUnavailable: the check's source is not set up on this panel (a nil
// option), or not ready yet.
var ErrUnavailable = errors.New("alerts: the check's source is unavailable")

// ---- Disk -------------------------------------------------------------------

// Monitor is the server monitor's reading (serverinfo.Collector).
type Monitor interface {
	Snapshot(rangeSeconds int) serverinfo.Report
}

// DiskCheck finds each volume DiskFullPercent or more full.
type DiskCheck struct{ Monitor Monitor }

func (DiskCheck) Kind() string { return KindDisk }

func (c DiskCheck) Run(_ context.Context, _ time.Time) ([]Finding, error) {
	if c.Monitor == nil {
		return nil, ErrUnavailable
	}
	// A stale or failed sample says Available false: unknown, not fine.
	storage := c.Monitor.Snapshot(5).Storage
	if !storage.Available {
		return nil, ErrUnavailable
	}
	var out []Finding
	for _, d := range storage.Disks {
		if !d.Available || d.UsedPercent == nil || math.IsNaN(*d.UsedPercent) || *d.UsedPercent < DiskFullPercent {
			continue
		}
		percent := int(math.Floor(*d.UsedPercent))
		detail := "When it is full, websites cannot save uploads and backups fail."
		if d.FreeBytes != nil && d.TotalBytes != nil {
			detail = fmt.Sprintf("%s of %s is free. %s", size(*d.FreeBytes), size(*d.TotalBytes), detail)
		}
		out = append(out, Finding{
			Key: KindDisk + ":" + d.ID, Kind: KindDisk,
			Title:  fmt.Sprintf("%s is %d%% full", d.Label, percent),
			Detail: detail + " Delete files or old backups you no longer need, or add space to the server.",
		})
	}
	return out, nil
}

// size is a byte count in the units a person reads.
func size(n uint64) string {
	const gib = 1 << 30
	if n >= gib {
		return fmt.Sprintf("%.1f GB", float64(n)/gib)
	}
	return fmt.Sprintf("%d MB", n>>20)
}

// ---- Websites ---------------------------------------------------------------

// Website is what the website checks need to know about one website.
type Website struct {
	ID     string
	Domain string
	// Suspended: its certificate is not renewed on purpose (the account
	// service renews an active website's only), but the nightly backup
	// still backs it up (sitebackups' liveSites).
	Suspended bool
	// CertificateEnds is when the certificate in force ends; zero when the
	// website has none (no certificate is not this check's finding: the
	// Domains tab says why one is missing).
	CertificateEnds time.Time
}

// Websites lists the live websites.
type Websites interface {
	Websites(ctx context.Context) ([]Website, error)
}

// Accounts is the account list the Websites page reads (hostaccounts.Service).
type Accounts interface {
	List(ctx context.Context) ([]hostaccounts.Account, error)
}

// Jobs are the websites the New website wizard made (wizard.Runner).
type Jobs interface {
	Succeeded() []wizard.Job
}

// AccountWebsites lists the websites as the Websites page does: a hosting
// account a kept wizard job made, active or suspended. A suspended website
// is still backed up each night; only its certificate is left to end.
type AccountWebsites struct {
	Accounts Accounts
	Jobs     Jobs
}

func (s AccountWebsites) Websites(ctx context.Context) ([]Website, error) {
	if s.Accounts == nil || s.Jobs == nil {
		return nil, ErrUnavailable
	}
	accounts, err := s.Accounts.List(ctx)
	if err != nil {
		return nil, err
	}
	made := map[string]bool{}
	for _, j := range s.Jobs.Succeeded() {
		if j.Result != nil {
			made[j.Result.AccountID] = true
		}
	}
	var out []Website
	for _, a := range accounts {
		if !made[a.ID] || a.State != "active" && a.State != "suspended" {
			continue
		}
		w := Website{ID: a.ID, Domain: a.Domain, Suspended: a.State == "suspended"}
		if a.Certificate.NotAfter > 0 {
			w.CertificateEnds = time.Unix(a.Certificate.NotAfter, 0).UTC()
		}
		out = append(out, w)
	}
	return out, nil
}

// ---- Certificate ------------------------------------------------------------

// CertificateCheck finds each website whose certificate ends within
// CertificateDays, or has ended. The panel renews 30 days before the end,
// so one this close is one that is not renewing.
type CertificateCheck struct{ Websites Websites }

func (CertificateCheck) Kind() string { return KindCertificate }

func (c CertificateCheck) Run(ctx context.Context, now time.Time) ([]Finding, error) {
	if c.Websites == nil {
		return nil, ErrUnavailable
	}
	sites, err := c.Websites.Websites(ctx)
	if err != nil {
		return nil, err
	}
	var out []Finding
	for _, w := range sites {
		if w.Suspended || w.CertificateEnds.IsZero() || w.CertificateEnds.Sub(now) > CertificateDays*24*time.Hour {
			continue
		}
		day := w.CertificateEnds.Format("2 January 2006")
		f := Finding{Key: KindCertificate + ":" + w.ID, Kind: KindCertificate, Website: w.ID}
		if !w.CertificateEnds.After(now) {
			f.Title = fmt.Sprintf("The certificate of %s has expired", w.Domain)
			f.Detail = fmt.Sprintf("It ended on %s (UTC), so visitors get a security warning or plain http://.", day)
		} else {
			left := int(math.Ceil(w.CertificateEnds.Sub(now).Hours() / 24))
			f.Title = fmt.Sprintf("The certificate of %s expires in %d %s", w.Domain, left, plural(left, "day", "days"))
			f.Detail = fmt.Sprintf("It ends on %s (UTC). The panel renews certificates 30 days before they end, so this one is not renewing.", day)
		}
		f.Detail += " Open the website's Domains and SSL tab and check that its domains still point at this server."
		out = append(out, f)
	}
	return out, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// ---- Backup -----------------------------------------------------------------

// Backups are each website's last backup results (sitebackups.Manager).
type Backups interface {
	Site(id string) sitebackups.Site
}

// BackupCheck finds each website whose last backup failed, a suspended one
// too: the nightly backup backs it up.
type BackupCheck struct {
	Websites Websites
	Backups  Backups
}

func (BackupCheck) Kind() string { return KindBackup }

func (c BackupCheck) Run(ctx context.Context, _ time.Time) ([]Finding, error) {
	if c.Websites == nil || c.Backups == nil {
		return nil, ErrUnavailable
	}
	sites, err := c.Websites.Websites(ctx)
	if err != nil {
		return nil, err
	}
	var out []Finding
	for _, w := range sites {
		last := c.Backups.Site(w.ID).LastBackup
		if last == nil || last.Status != "failed" {
			continue
		}
		detail := fmt.Sprintf("The backup that ended at %s (UTC) failed", last.FinishedAt.UTC().Format("15:04 on 2 January 2006"))
		if last.Message != "" {
			detail += ": " + last.Message
		} else {
			detail += "."
		}
		out = append(out, Finding{
			Key: KindBackup + ":" + w.ID, Kind: KindBackup, Website: w.ID,
			Title:  fmt.Sprintf("The last backup of %s failed", w.Domain),
			Detail: detail + " Open the website's Backups tab to see why, then back it up again.",
		})
	}
	return out, nil
}
