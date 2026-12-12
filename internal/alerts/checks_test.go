package alerts

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/serverinfo"
	"sifruno/internal/sitebackups"
	"sifruno/internal/wizard"
)

var now = time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

// fakeMonitor answers a storage reading with one volume at percent, or an
// unavailable one when percent is negative.
type fakeMonitor struct{ percent float64 }

func (m *fakeMonitor) Snapshot(int) serverinfo.Report {
	if m.percent < 0 {
		return serverinfo.Report{Storage: serverinfo.Storage{Availability: serverinfo.Availability{Reason: "stale"}}}
	}
	total, free := uint64(100<<30), uint64((100-m.percent)*(1<<30))
	p := m.percent
	return serverinfo.Report{Storage: serverinfo.Storage{Availability: serverinfo.Availability{Available: true}, Disks: []serverinfo.Disk{
		{ID: "disk-1", Label: "Volume 1", Availability: serverinfo.Availability{Available: true}, TotalBytes: &total, FreeBytes: &free, UsedPercent: &p},
	}}}
}

type fakeWebsites struct {
	sites []Website
	err   error
}

func (f *fakeWebsites) Websites(context.Context) ([]Website, error) { return f.sites, f.err }

type fakeBackups map[string]*sitebackups.BackupResult

func (f fakeBackups) Site(id string) sitebackups.Site { return sitebackups.Site{LastBackup: f[id]} }

func TestDiskCheck(t *testing.T) {
	m := &fakeMonitor{percent: 40}
	c := DiskCheck{Monitor: m}
	if got, err := c.Run(context.Background(), now); err != nil || len(got) != 0 {
		t.Fatalf("40%%: %v %v", got, err)
	}
	m.percent = 84.9
	if got, _ := c.Run(context.Background(), now); len(got) != 0 {
		t.Fatalf("84.9%%: %v", got)
	}
	m.percent = 91.4
	got, err := c.Run(context.Background(), now)
	if err != nil || len(got) != 1 || got[0].Key != "disk:disk-1" || got[0].Title != "Volume 1 is 91% full" || !strings.Contains(got[0].Detail, "8.6 GB of 100.0 GB is free") {
		t.Fatalf("91%%: %+v %v", got, err)
	}
	m.percent = 85
	if got, _ := c.Run(context.Background(), now); len(got) != 1 {
		t.Fatalf("85%%: %v", got)
	}
	m.percent = -1
	if _, err := c.Run(context.Background(), now); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("stale reading: %v", err)
	}
	if _, err := (DiskCheck{}).Run(context.Background(), now); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("no monitor: %v", err)
	}
}

func TestCertificateCheck(t *testing.T) {
	src := &fakeWebsites{sites: []Website{
		{ID: "a1", Domain: "fine.example.com", CertificateEnds: now.Add(60 * 24 * time.Hour)},
		{ID: "a2", Domain: "none.example.com"},
	}}
	c := CertificateCheck{Websites: src}
	if got, err := c.Run(context.Background(), now); err != nil || len(got) != 0 {
		t.Fatalf("nothing: %v %v", got, err)
	}
	src.sites = append(src.sites, Website{ID: "a3", Domain: "soon.example.com", CertificateEnds: now.Add(9*24*time.Hour + time.Hour)})
	got, _ := c.Run(context.Background(), now)
	if len(got) != 1 || got[0].Key != "certificate:a3" || got[0].Website != "a3" || got[0].Title != "The certificate of soon.example.com expires in 10 days" {
		t.Fatalf("one: %+v", got)
	}
	src.sites[2].CertificateEnds = now.Add(-time.Hour)
	if got, _ := c.Run(context.Background(), now); len(got) != 1 || got[0].Title != "The certificate of soon.example.com has expired" {
		t.Fatalf("expired: %+v", got)
	}
	src.sites[2].CertificateEnds = now.Add(89 * 24 * time.Hour)
	if got, _ := c.Run(context.Background(), now); len(got) != 0 {
		t.Fatalf("renewed: %+v", got)
	}
	src.err = errors.New("broker down")
	if _, err := c.Run(context.Background(), now); err == nil {
		t.Fatal("a failing source is not an empty list")
	}
}

func TestBackupCheck(t *testing.T) {
	src := &fakeWebsites{sites: []Website{{ID: "a1", Domain: "shop.example.com"}}}
	backups := fakeBackups{}
	c := BackupCheck{Websites: src, Backups: backups}
	if got, err := c.Run(context.Background(), now); err != nil || len(got) != 0 {
		t.Fatalf("never backed up: %v %v", got, err)
	}
	backups["a1"] = &sitebackups.BackupResult{Status: "succeeded"}
	if got, _ := c.Run(context.Background(), now); len(got) != 0 {
		t.Fatalf("succeeded: %v", got)
	}
	backups["a1"] = &sitebackups.BackupResult{Status: "failed", FinishedAt: now, Message: "The backup storage could not be reached."}
	got, _ := c.Run(context.Background(), now)
	if len(got) != 1 || got[0].Key != "backup:a1" || got[0].Title != "The last backup of shop.example.com failed" || !strings.Contains(got[0].Detail, "could not be reached") {
		t.Fatalf("failed: %+v", got)
	}
	backups["a1"] = &sitebackups.BackupResult{Status: "succeeded"}
	if got, _ := c.Run(context.Background(), now); len(got) != 0 {
		t.Fatalf("cleared: %v", got)
	}
	if _, err := (BackupCheck{Websites: src}).Run(context.Background(), now); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("no backups: %v", err)
	}
}

// The nightly backup backs up a suspended website too (sitebackups'
// liveSites), so a failed backup of one is a finding. Its certificate is
// not renewed on purpose (the account service renews an active website's
// only), so one that is ending is not.
func TestSuspendedWebsiteBackupIsCheckedButNotItsCertificate(t *testing.T) {
	ends := now.Add(time.Hour).Unix()
	src := AccountWebsites{Accounts: fakeAccounts{list: []hostaccounts.Account{
		{ID: "a2", Domain: "two.example.com", State: "suspended", Certificate: hostaccounts.CertificateState{NotAfter: ends}},
	}}, Jobs: fakeJobs{"a2"}}
	backups := fakeBackups{"a2": &sitebackups.BackupResult{Status: "failed", FinishedAt: now, Message: "The backup storage could not be reached."}}
	got, err := BackupCheck{Websites: src, Backups: backups}.Run(context.Background(), now)
	if err != nil || len(got) != 1 || got[0].Key != "backup:a2" || got[0].Title != "The last backup of two.example.com failed" {
		t.Fatalf("a suspended website's failed backup: %+v %v", got, err)
	}
	if got, err := (CertificateCheck{Websites: src}).Run(context.Background(), now); err != nil || len(got) != 0 {
		t.Fatalf("a suspended website's certificate: %+v %v", got, err)
	}
}

type fakeAccounts struct{ list []hostaccounts.Account }

func (f fakeAccounts) List(context.Context) ([]hostaccounts.Account, error) { return f.list, nil }

type fakeJobs []string

func (f fakeJobs) Succeeded() []wizard.Job {
	var out []wizard.Job
	for _, id := range f {
		out = append(out, wizard.Job{Result: &wizard.Result{AccountID: id}})
	}
	return out
}

// fakeJobsWithNil adds a job with no result, as a running one has.
type fakeJobsWithNil fakeJobs

func (f fakeJobsWithNil) Succeeded() []wizard.Job {
	return append(fakeJobs(f).Succeeded(), wizard.Job{})
}

// Only an account a wizard job made, active or suspended, is a website the
// checks see; a suspended one is marked.
func TestAccountWebsites(t *testing.T) {
	ends := now.Add(time.Hour).Unix()
	accounts := fakeAccounts{list: []hostaccounts.Account{
		{ID: "a1", Domain: "one.example.com", State: "active", Certificate: hostaccounts.CertificateState{NotAfter: ends}},
		{ID: "a2", Domain: "two.example.com", State: "suspended"},
		{ID: "a3", Domain: "plain.example.com", State: "active"},
	}}
	got, err := AccountWebsites{Accounts: accounts, Jobs: fakeJobsWithNil{"a1", "a2"}}.Websites(context.Background())
	if err != nil || len(got) != 2 || got[0].ID != "a1" || got[0].Suspended || got[0].CertificateEnds.Unix() != ends || got[1].ID != "a2" || !got[1].Suspended {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := (AccountWebsites{}).Websites(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("not set up: %v", err)
	}
}

func TestMessageText(t *testing.T) {
	a := Finding{Key: "disk:disk-1", Title: "Volume 1 is 91% full"}
	b := Finding{Key: "backup:a1", Title: "The last backup of shop.example.com failed"}
	m := newMessage("host1", []Finding{a}, nil)
	if m.Text != "Sifruno on host1: 1 thing needs attention.\n- Needs attention: Volume 1 is 91% full\nSee them in the panel under Settings, Alerts." || m.Resolved == nil {
		t.Fatalf("%q", m.Text)
	}
	m = newMessage("host1", []Finding{a, b}, []Finding{a})
	if !strings.HasPrefix(m.Text, "Sifruno on host1: 2 things now need attention, and 1 thing no longer does.") || !strings.Contains(m.Text, "- Resolved: Volume 1 is 91% full") {
		t.Fatalf("%q", m.Text)
	}
	many := make([]Finding, 25)
	for i := range many {
		many[i] = a
	}
	if m := newMessage("h", many, nil); !strings.Contains(m.Text, "- and 5 more") || len(m.New) != 25 {
		t.Fatalf("%q", m.Text)
	}
	if m := testMessage("host1"); !strings.HasPrefix(m.Text, "Test alert from Sifruno on host1.") {
		t.Fatalf("%q", m.Text)
	}
}
