package alerts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/owncert"
	"sifruno/internal/plans"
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

type serviceMonitor struct{ sample serverinfo.Services }

func (m *serviceMonitor) Services() serverinfo.Services { return m.sample }

func TestServiceAlertsKeepUnknownAndResolveIndependently(t *testing.T) {
	monitor := &serviceMonitor{}
	monitor.sample.Available = true
	monitor.sample.Manager = "systemd"
	store := openStore(t)
	if _, err := store.SaveSettings(true, ptr(secretHook), 0); err != nil {
		t.Fatal(err)
	}
	sender := &recorder{}
	eval := NewEvaluator(store, ServiceChecks(monitor), sender, "host1", nil)
	run := func(items ...serverinfo.Service) {
		monitor.sample.Items = items
		eval.RunOnce(t.Context())
	}
	web := serverinfo.Service{Name: "lshttpd.service", Status: "stopped"}
	db := serverinfo.Service{Name: "mariadb.service", Status: "stopped"}
	run(web, db, serverinfo.Service{Name: "httpd.service", Status: "stopped"})
	if sender.count() != 1 || len(sender.last().New) != 2 {
		t.Fatal("expected only web and database alerts")
	}
	web.Name = "lsws.service"
	db.Status = "pending"
	run(web, db)
	monitor.sample.Available = false
	web.Status = "running"
	run(web)
	if sender.count() != 1 {
		t.Fatal("alias, pending or stale samples changed alerts")
	}
	monitor.sample.Available = true
	run(web, serverinfo.Service{Name: "sifruno-broker.service", Status: "stopped"})
	if sender.count() != 2 || len(sender.last().Resolved) != 1 || sender.last().Resolved[0].Kind != KindWebService ||
		len(sender.last().New) != 1 || sender.last().New[0].Kind != KindBrokerService {
		t.Fatal("expected only web recovery and broker outage; database is missing")
	}
	db.Status = "stopped"
	run(db, serverinfo.Service{Name: "mysqld.service", Status: "running"})
	if sender.count() != 3 || len(sender.last().Resolved) != 1 || sender.last().Resolved[0].Kind != KindDatabaseService {
		t.Fatal("expected database recovery only")
	}
	// The DNS and mail servers are on some servers only: every run above had
	// neither and said nothing of them.
	run(serverinfo.Service{Name: "pdns.service", Status: "stopped"}, serverinfo.Service{Name: "stalwart.service", Status: "stopped"})
	if sender.count() != 4 || len(sender.last().New) != 2 || sender.last().New[0].Kind != KindDNSService || sender.last().New[1].Kind != KindMailService {
		t.Fatalf("expected the DNS and mail servers' alerts: %+v", sender.last())
	}
	run(serverinfo.Service{Name: "pdns.service", Status: "running"}, serverinfo.Service{Name: "stalwart.service", Status: "running"})
	if sender.count() != 5 || len(sender.last().Resolved) != 2 {
		t.Fatalf("expected both to be resolved: %+v", sender.last())
	}
}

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

func TestCertificateCheckAdvice(t *testing.T) {
	src := &fakeWebsites{sites: []Website{
		{ID: "a1", Domain: "soon.example.com", CertificateEnds: now.Add(time.Hour)},
		{ID: "a2", Domain: "expired.example.com", CertificateEnds: now.Add(-time.Hour)},
	}}
	for _, off := range []bool{false, true} {
		check := CertificateCheck{Websites: src, CertificatesOff: off}
		got, err := check.Run(context.Background(), now)
		if err != nil || len(got) != 2 {
			t.Fatalf("certificates off=%t: %+v %v", off, got, err)
		}
		for _, finding := range got {
			detail := finding.Detail
			if !off {
				if !strings.Contains(detail, "check that its domains still point at this server") {
					t.Errorf("missing DNS advice: %s", detail)
				}
				continue
			}
			if !strings.Contains(detail, "Certificates are not set up") || !strings.Contains(detail, "Domains and SSL") {
				t.Errorf("missing setup advice: %s", detail)
			}
			if strings.Contains(detail, "point at this server") || strings.Contains(detail, "30 days") {
				t.Errorf("misleading renewal advice: %s", detail)
			}
		}
	}
}

// A website's own certificate is not the panel's to renew: the alert says
// so, and what the owner can do, in place of the renewal advice.
func TestCertificateCheckOwnCertificateAdvice(t *testing.T) {
	src := AccountWebsites{Accounts: fakeAccounts{list: []hostaccounts.Account{
		{ID: "a1", Domain: "own.example.com", State: "active", Certificate: hostaccounts.CertificateState{NotAfter: now.Add(time.Hour).Unix(), Fingerprint: strings.Repeat("a", 64)}},
		{ID: "a2", Domain: "free.example.com", State: "active", Certificate: hostaccounts.CertificateState{NotAfter: now.Add(time.Hour).Unix(), Fingerprint: strings.Repeat("b", 64)}},
	}}, Jobs: fakeJobs{"a1", "a2"}, Own: fakeOwn{"a1": {{Fingerprint: strings.Repeat("a", 64)}}, "a2": {{Fingerprint: strings.Repeat("c", 64)}}}}
	for _, off := range []bool{false, true} {
		got, err := (CertificateCheck{Websites: src, CertificatesOff: off}).Run(context.Background(), now)
		if err != nil || len(got) != 2 {
			t.Fatalf("certificates off=%t: %+v %v", off, got, err)
		}
		own, free := got[0].Detail, got[1].Detail
		if !strings.Contains(own, "website's own certificate, which the panel does not renew") || strings.Contains(own, "30 days") || strings.Contains(own, "Certificates are not set up") {
			t.Errorf("own, off=%t: %s", off, own)
		}
		if strings.Contains(own, "go back to a free certificate") == off {
			t.Errorf("own, off=%t: %s", off, own)
		}
		// A record of another certificate marks nothing.
		if strings.Contains(free, "own certificate") {
			t.Errorf("free, off=%t: %s", off, free)
		}
	}
}

type fakeOwn map[string][]owncert.Record

func (f fakeOwn) All() (map[string][]owncert.Record, error) { return f, nil }

func TestCertificateCheckChangedFolderAdvice(t *testing.T) {
	src := AccountWebsites{Accounts: fakeAccounts{list: []hostaccounts.Account{
		{ID: "a1", Domain: "soon.example.com", State: "active", SiteFolderChanged: true, Certificate: hostaccounts.CertificateState{NotAfter: now.Add(time.Hour).Unix()}},
		{ID: "a2", Domain: "expired.example.com", State: "active", SiteFolderChanged: true, Certificate: hostaccounts.CertificateState{NotAfter: now.Add(-time.Hour).Unix()}},
	}}, Jobs: fakeJobs{"a1", "a2"}}
	for _, off := range []bool{false, true} {
		got, err := (CertificateCheck{Websites: src, CertificatesOff: off}).Run(context.Background(), now)
		if err != nil || len(got) != 2 {
			t.Fatalf("certificates off=%t: %+v %v", off, got, err)
		}
		for _, finding := range got {
			detail := finding.Detail
			if strings.Contains(detail, "point at this server") {
				t.Errorf("misleading DNS advice: %s", detail)
			}
			if off {
				if !strings.Contains(detail, "Certificates are not set up") || strings.Contains(detail, "Settings") {
					t.Errorf("setup should take precedence: %s", detail)
				}
			} else if !strings.Contains(detail, "public_html") || !strings.Contains(detail, "Settings") {
				t.Errorf("missing folder advice: %s", detail)
			}
		}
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

type fakeServerCopies sitebackups.ServerCopies

func (f *fakeServerCopies) Server() sitebackups.Server {
	return sitebackups.Server{ServerCopies: sitebackups.ServerCopies(*f)}
}

// A failed copy of the server's own settings is a finding until one
// succeeds, beside the websites' own.
func TestServerCopyIsCheckedWithTheBackups(t *testing.T) {
	src := &fakeWebsites{sites: []Website{{ID: "a1", Domain: "shop.example.com"}}}
	copies := &fakeServerCopies{}
	c := BackupCheck{Websites: src, Backups: fakeBackups{"a1": &sitebackups.BackupResult{Status: "failed", FinishedAt: now}}, Copies: copies}
	if got, err := c.Run(context.Background(), now); err != nil || len(got) != 1 {
		t.Fatalf("never copied: %+v %v", got, err)
	}
	copies.Last = &sitebackups.ServerCopy{Status: "failed", FinishedAt: now, Message: "The panel could not reach the backup storage server, so nothing was copied."}
	got, err := c.Run(context.Background(), now)
	if err != nil || len(got) != 2 || got[1].Key != "backup:server" || got[1].Kind != KindBackup || got[1].Website != "" || !strings.Contains(got[1].Detail, "so nothing was copied. There is no good copy yet.") {
		t.Fatalf("failed: %+v %v", got, err)
	}
	copies.LastGood = &sitebackups.ServerCopy{Status: "succeeded", FinishedAt: now.Add(-24 * time.Hour)}
	if got, _ := c.Run(context.Background(), now); len(got) != 2 || !strings.Contains(got[1].Detail, "The last good copy is from ") {
		t.Fatalf("failed after a good one: %+v", got)
	}
	copies.Last = copies.LastGood
	if got, _ := c.Run(context.Background(), now); len(got) != 1 || got[0].Website != "a1" {
		t.Fatalf("cleared: %+v", got)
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

type fakeAccounts struct {
	list []hostaccounts.Account
	err  error
}

func (f fakeAccounts) List(context.Context) ([]hostaccounts.Account, error) { return f.list, f.err }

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

// ---- Website disk, recovery, restore test ---------------------------------------

// site is a website id as the account service makes it: 32 hex characters.
func site(c byte) string { return strings.Repeat(string(c), 32) }

type fakeUsage struct {
	items []hostaccounts.SiteUsage
	err   error
	calls int
}

func (f *fakeUsage) UsageAll(context.Context) ([]hostaccounts.SiteUsage, error) {
	f.calls++
	return f.items, f.err
}

const gibKiB = 1 << 20 // 1 GiB in KiB, the unit the account service counts in

// A website at or past 80% of its own disk limit is near, at 100% full;
// each has its own key, so going from near to full is news. No limit (0)
// is never near; a suspended website is left out; one the usage read does
// not name is unknown, not fine, and not a finding.
func TestWebsiteDiskCheck(t *testing.T) {
	near, full, none, paused, under, edge, brim, stopped, unread := site('a'), site('b'), site('c'), site('d'), site('e'), site('f'), site('8'), site('7'), site('9')
	websites := &fakeWebsites{sites: []Website{
		{ID: near, Domain: "shop.example.com"},
		{ID: full, Domain: "blog.example.com"},
		{ID: none, Domain: "nolimit.example.com"},
		{ID: paused, Domain: "paused.example.com", Suspended: true},
		{ID: under, Domain: "under.example.com"},
		{ID: edge, Domain: "edge.example.com"},
		{ID: brim, Domain: "brim.example.com"},
		{ID: stopped, Domain: "stopped.example.com"},
		{ID: unread, Domain: "unread.example.com"},
	}}
	usage := &fakeUsage{items: []hostaccounts.SiteUsage{
		{AccountID: near, DiskUsedKiB: 870 << 10, DiskLimitKiB: gibKiB},
		{AccountID: full, DiskUsedKiB: gibKiB, DiskLimitKiB: gibKiB},
		{AccountID: none, DiskUsedKiB: 5 * gibKiB, DiskLimitKiB: 0},
		{AccountID: paused, DiskUsedKiB: gibKiB, DiskLimitKiB: gibKiB},
		{AccountID: under, DiskUsedKiB: gibKiB*8/10 - 1, DiskLimitKiB: gibKiB},
		{AccountID: edge, DiskUsedKiB: 800 << 10, DiskLimitKiB: 1000 << 10},
		{AccountID: brim, DiskUsedKiB: gibKiB - 1024, DiskLimitKiB: gibKiB},
		// What a server showed once XFS had refused a write for the limit.
		{AccountID: stopped, DiskUsedKiB: 203924, DiskLimitKiB: 200 << 10},
	}}
	var seen []WebsiteSpace
	runs := 0
	c := WebsiteDiskCheck{Websites: websites, Usage: usage, Seen: func(read []WebsiteSpace) { seen, runs = read, runs+1 }}
	if c.Kind() != KindWebsiteDisk || KindWebsiteDisk != "website-disk" || WebsiteDiskNearPercent != 80 {
		t.Fatalf("kind %q, near %d", c.Kind(), WebsiteDiskNearPercent)
	}
	got, err := c.Run(context.Background(), now)
	if err != nil || len(got) != 5 {
		t.Fatalf("%+v %v", got, err)
	}
	n, f, e, b, s := got[0], got[1], got[2], got[3], got[4]
	const next = " On the website's Settings page, increase the limit under Disk space if available, or delete unneeded files on the Files page."
	if n.Key != "website-disk:"+near+":near" || n.Kind != KindWebsiteDisk || n.Website != near || n.Title != "shop.example.com has used 85% of its disk space" ||
		n.Detail != "It uses 870 MB of its 1.0 GB disk limit. When it is full, it cannot take uploads, and new files fail to save."+next {
		t.Fatalf("near: %+v", n)
	}
	if f.Key != "website-disk:"+full+":full" || f.Website != full || f.Title != "blog.example.com has used all of its disk space" ||
		f.Detail != "It uses 1.0 GB of its 1.0 GB disk limit, so it cannot take uploads, and new files fail to save."+next {
		t.Fatalf("full: %+v", f)
	}
	// Exactly 80% is near; one KiB under it is not (under.example.com).
	if e.Key != "website-disk:"+edge+":near" || e.Title != "edge.example.com has used 80% of its disk space" {
		t.Fatalf("80%%: %+v", e)
	}
	// The percent is the one the website's own page and Home show for it
	// (site-tools-api.ts: rounded, and 100 only when full): 870 MiB of 1 GiB
	// reads 85% above, and 99.9% with 1 MiB left reads 99% here.
	if b.Key != "website-disk:"+brim+":near" || b.Title != "brim.example.com has used 99% of its disk space" {
		t.Fatalf("99.9%%: %+v", b)
	}
	if s.Key != "website-disk:"+stopped+":full" || s.Title != "stopped.example.com has used all of its disk space" {
		t.Fatalf("just short of the limit, where writes stop: %+v", s)
	}
	// Every website that was read goes to whoever writes to the customers: not
	// the one without a limit, the suspended one, nor the one not reported.
	if want := []WebsiteSpace{
		{ID: near, Domain: "shop.example.com", Used: "870 MB", Limit: "1.0 GB", Percent: 85, Near: true},
		{ID: full, Domain: "blog.example.com", Used: "1.0 GB", Limit: "1.0 GB", Percent: 100, Near: true, Full: true},
		{ID: under, Domain: "under.example.com"},
		{ID: edge, Domain: "edge.example.com", Used: "800 MB", Limit: "1000 MB", Percent: 80, Near: true},
		{ID: brim, Domain: "brim.example.com", Used: "1023 MB", Limit: "1.0 GB", Percent: 99, Near: true},
		{ID: stopped, Domain: "stopped.example.com", Used: "199 MB", Limit: "200 MB", Percent: 100, Near: true, Full: true},
	}; runs != 1 || !slices.Equal(seen, want) {
		t.Fatalf("seen in %d runs: %+v", runs, seen)
	}
	// Space freed: nothing.
	usage.items = []hostaccounts.SiteUsage{{AccountID: full, DiskUsedKiB: gibKiB / 2, DiskLimitKiB: gibKiB}}
	if got, err := c.Run(context.Background(), now); err != nil || len(got) != 0 {
		t.Fatalf("freed: %+v %v", got, err)
	}
	if runs != 2 || !slices.Equal(seen, []WebsiteSpace{{ID: full, Domain: "blog.example.com"}}) {
		t.Fatalf("freed, seen in %d runs: %+v", runs, seen)
	}
	// A failing usage read is an error, which keeps the earlier findings.
	usage.err = errors.New("the account service did not answer")
	if _, err := c.Run(context.Background(), now); err == nil || errors.Is(err, ErrUnavailable) {
		t.Fatalf("failing usage: %v", err)
	}
	websites.err, usage.err = errors.New("broker down"), nil
	if _, err := c.Run(context.Background(), now); err == nil {
		t.Fatal("a failing website list is not an empty one")
	}
	if runs != 2 {
		t.Fatal("a run that failed said that no website is near its limit")
	}
	// No live website: the usage is not read at all.
	calls := usage.calls
	websites.err, websites.sites = nil, []Website{{ID: paused, Domain: "paused.example.com", Suspended: true}}
	if got, err := c.Run(context.Background(), now); err != nil || len(got) != 0 || usage.calls != calls {
		t.Fatalf("only a suspended website: %+v %v, %d reads", got, err, usage.calls-calls)
	}
	if runs != 3 || len(seen) != 0 {
		t.Fatalf("only a suspended website, seen in %d runs: %+v", runs, seen)
	}
	for _, unset := range []WebsiteDiskCheck{{}, {Websites: websites}, {Usage: usage}} {
		if _, err := unset.Run(context.Background(), now); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("not set up %+v: %v", unset, err)
		}
	}
}

// A suspended website at its limit is left out: Files cannot delete from
// it, so nothing can be done until it is resumed. The account list is the
// Websites page's (AccountWebsites).
func TestWebsiteDiskCheckLeavesOutASuspendedWebsite(t *testing.T) {
	a, b := site('a'), site('b')
	src := AccountWebsites{Accounts: fakeAccounts{list: []hostaccounts.Account{
		{ID: a, Domain: "live.example.com", State: "active"},
		{ID: b, Domain: "paused.example.com", State: "suspended"},
	}}, Jobs: fakeJobs{a, b}}
	usage := &fakeUsage{items: []hostaccounts.SiteUsage{{AccountID: a, DiskUsedKiB: gibKiB, DiskLimitKiB: gibKiB}, {AccountID: b, DiskUsedKiB: gibKiB, DiskLimitKiB: gibKiB}}}
	got, err := WebsiteDiskCheck{Websites: src, Usage: usage}.Run(context.Background(), now)
	if err != nil || len(got) != 1 || got[0].Website != a {
		t.Fatalf("%+v %v", got, err)
	}
}

// Every hosting account in recovery_required is a finding, read from the
// account list itself: AccountWebsites leaves such accounts out. A website
// (an account a wizard job made) is named as one and linked; another
// hosting account is not. An active or suspended account is not, and a
// partly deleted website has no hosting account left to need a check.
func TestRecoveryCheck(t *testing.T) {
	stuck, fine, paused, plain, gone := site('a'), site('b'), site('c'), site('d'), site('e')
	accounts := fakeAccounts{list: []hostaccounts.Account{
		{ID: stuck, Domain: "shop.example.com", State: "recovery_required"},
		{ID: fine, Domain: "fine.example.com", State: "active"},
		{ID: paused, Domain: "paused.example.com", State: "suspended"},
		{ID: plain, Domain: "plain.example.com", State: "recovery_required"},
	}}
	// gone: a partly deleted website, whose job is kept and account is not.
	c := RecoveryCheck{Accounts: accounts, Jobs: fakeJobs{stuck, fine, paused, gone}}
	if c.Kind() != KindRecovery || KindRecovery != "recovery" {
		t.Fatalf("kind %q", c.Kind())
	}
	got, err := c.Run(context.Background(), now)
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	w, a := got[0], got[1]
	if w.Key != "recovery:"+stuck || w.Kind != KindRecovery || w.Website != stuck || w.Title != "The hosting account of shop.example.com needs a check" {
		t.Fatalf("website: %+v", w)
	}
	for _, want := range []string{
		"Until it is checked, the server refuses every change to every hosting account.",
		"New websites and moves, suspending, resuming and deleting, PHP versions and settings, limits, domains and HTTPS, SFTP keys, scheduled jobs, restores and WordPress installs all wait, .htaccess changes are not applied, and no certificate is installed or renewed.",
		"a change the account service did not finish, or a change made outside Sifruno",
		"Backups and Files of the other websites go on; this website's own Files and backups wait too.",
		"journalctl -u sifruno-broker",
	} {
		if !strings.Contains(w.Detail, want) {
			t.Fatalf("website detail lacks %q: %s", want, w.Detail)
		}
	}
	if !strings.Contains(w.Detail, "older version") || !strings.Contains(w.Detail, "Use current public_html") {
		t.Fatal("folder adoption advice must explain the legacy recovery case")
	}
	if a.Key != "recovery:"+plain || a.Website != "" || a.Title != "The hosting account of plain.example.com needs a check" ||
		!strings.Contains(a.Detail, "refuses every change to every hosting account") || strings.Contains(a.Detail, "public_html") || !strings.Contains(a.Detail, "journalctl -u sifruno-broker") {
		t.Fatalf("account: %+v", a)
	}
	// Checked: nothing.
	accounts.list[0].State, accounts.list[3].State = "active", "suspended"
	if got, err := (RecoveryCheck{Accounts: accounts, Jobs: fakeJobs{stuck}}).Run(context.Background(), now); err != nil || len(got) != 0 {
		t.Fatalf("checked: %+v %v", got, err)
	}
	// Without the jobs, every account is a hosting account: no link.
	accounts.list[0].State = "recovery_required"
	if got, err := (RecoveryCheck{Accounts: accounts}).Run(context.Background(), now); err != nil || len(got) != 1 || got[0].Website != "" {
		t.Fatalf("no jobs: %+v %v", got, err)
	}
	if _, err := (RecoveryCheck{Accounts: fakeAccounts{err: errors.New("broker down")}}).Run(context.Background(), now); err == nil || errors.Is(err, ErrUnavailable) {
		t.Fatalf("a failing list: %v", err)
	}
	if _, err := (RecoveryCheck{Jobs: fakeJobs{stuck}}).Run(context.Background(), now); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("not set up: %v", err)
	}
}

// One folder in /home that is no website's stops the whole server, so it is a
// finding of its own that names the folder. A recovery without a name is
// still only a failed check: it may be over by the next one.
func TestRecoveryCheckNamesAFolderInHome(t *testing.T) {
	stopped := fmt.Errorf("list: %w", &hostaccounts.HomesError{Path: "/home/jane"})
	got, err := (RecoveryCheck{Accounts: fakeAccounts{err: stopped}}).Run(context.Background(), now)
	if err != nil || len(got) != 1 || got[0].Key != "recovery:homes" || got[0].Kind != KindRecovery || got[0].Website != "" ||
		got[0].Title != "/home/jane stops every change to every website" || !strings.Contains(got[0].Detail, "move it somewhere else") {
		t.Fatalf("%+v %v", got, err)
	}
	for _, unnamed := range []error{&hostaccounts.HomesError{}, hostaccounts.ErrRecovery} {
		if got, err := (RecoveryCheck{Accounts: fakeAccounts{err: unnamed}}).Run(context.Background(), now); !errors.Is(err, hostaccounts.ErrRecovery) || got != nil {
			t.Fatalf("%v: %+v %v", unnamed, got, err)
		}
	}
}

type fakeRestoreTests struct{ last *sitebackups.RestoreDrill }

func (f *fakeRestoreTests) Server() sitebackups.Server { return sitebackups.Server{LastDrill: f.last} }

// The server's last restore test, of whichever website it was: one finding
// while it failed, gone once a later one passes.
func TestRestoreTestCheck(t *testing.T) {
	a, b := site('a'), site('b')
	ran := time.Date(2026, 12, 10, 3, 12, 0, 0, time.UTC)
	src := &fakeRestoreTests{}
	c := RestoreTestCheck{Tests: src}
	if c.Kind() != KindRestoreTest || KindRestoreTest != "restore-test" {
		t.Fatalf("kind %q", c.Kind())
	}
	if got, err := c.Run(context.Background(), now); err != nil || len(got) != 0 {
		t.Fatalf("no test yet: %+v %v", got, err)
	}
	src.last = &sitebackups.RestoreDrill{AccountID: a, Domain: "shop.example.com", Passed: true, CheckedAt: ran}
	if got, err := c.Run(context.Background(), now); err != nil || len(got) != 0 {
		t.Fatalf("passed: %+v %v", got, err)
	}
	const why = "The drill could not restore the latest backup. The backup may be damaged or out of reach. Make a new backup and run the drill again; open Technical details for restic's message."
	src.last = &sitebackups.RestoreDrill{AccountID: a, Domain: "shop.example.com", CheckedAt: ran, Message: why, Step: "restore", Detail: "restic: SYNTHETIC"}
	got, err := c.Run(context.Background(), now)
	if err != nil || len(got) != 1 {
		t.Fatalf("failed: %+v %v", got, err)
	}
	f := got[0]
	if f.Key != "restore-test:"+a || f.Kind != KindRestoreTest || f.Website != a || f.Title != "The last restore test failed on shop.example.com" ||
		!strings.HasPrefix(f.Detail, "The test that ran at 03:12 on 10 December 2026 (UTC) failed: "+why) ||
		!strings.Contains(f.Detail, "Until a restore test passes, nobody knows that the backups can bring a website back.") ||
		!strings.Contains(f.Detail, "Open Server, Backups") || !strings.Contains(f.Detail, "Test a restore now") || strings.Contains(f.Detail, "SYNTHETIC") {
		t.Fatalf("failed: %+v", f)
	}
	// Another website's test fails: the finding names it, under its key.
	src.last = &sitebackups.RestoreDrill{AccountID: b, Domain: "blog.example.com", CheckedAt: ran.Add(7 * 24 * time.Hour)}
	if got, _ := c.Run(context.Background(), now); len(got) != 1 || got[0].Key != "restore-test:"+b || !strings.HasPrefix(got[0].Detail, "The test that ran at 03:12 on 17 December 2026 (UTC) failed.") {
		t.Fatalf("another: %+v", got)
	}
	// A later test passes: it clears.
	src.last = &sitebackups.RestoreDrill{AccountID: b, Domain: "blog.example.com", Passed: true, CheckedAt: ran.Add(8 * 24 * time.Hour)}
	if got, _ := c.Run(context.Background(), now); len(got) != 0 {
		t.Fatalf("cleared: %+v", got)
	}
	// A record without a domain or a well-formed id still says something,
	// and a long message is cut.
	src.last = &sitebackups.RestoreDrill{AccountID: "../x", CheckedAt: ran, Message: strings.Repeat("x", 5000)}
	got, _ = c.Run(context.Background(), now)
	if len(got) != 1 || got[0].Title != "The last restore test failed on a website" || got[0].Website != "" || got[0].Key != "restore-test" || len(got[0].Detail) > 1500 {
		t.Fatalf("odd record: %+v", got)
	}
	if _, err := (RestoreTestCheck{}).Run(context.Background(), now); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("not set up: %v", err)
	}
}

type fakePlans struct {
	saved plans.Saved
	err   error
}

func (f fakePlans) Read() (plans.Saved, error) { return f.saved, f.err }

func TestWebsiteTrafficCheck(t *testing.T) {
	const gib = int64(1) << 30
	list := fakePlans{saved: plans.Saved{Plans: []plans.Plan{
		{Name: "Starter", FormerNames: []string{"Small"}, Most: plans.Counts{TrafficGiB: 10}},
		{Name: "Business"},
	}}}
	var sites []Website
	usage := &fakeUsage{}
	for _, w := range []struct {
		id, plan  string
		bytes     int64
		suspended bool
	}{
		{"under", "Starter", 8*gib - gib/100, false},
		{"near", "Starter", 8 * gib, false},
		{"former", "small", 10*gib - 1, false},
		{"over", "Starter", 12 * gib, false},
		{"paused", "Starter", 12 * gib, true},
		{"free", "Business", 900 * gib, false},
		{"custom", "default", 900 * gib, false},
		{"none", "", 900 * gib, false},
		{"gone", "No such plan", 900 * gib, false},
	} {
		sites = append(sites, Website{ID: w.id, Domain: w.id + ".example.com", Plan: w.plan, Suspended: w.suspended})
		usage.items = append(usage.items, hostaccounts.SiteUsage{AccountID: w.id, TrafficBytes: w.bytes})
	}
	sites = append(sites, Website{ID: "unread", Domain: "unread.example.com", Plan: "Starter"})
	c := WebsiteTrafficCheck{Websites: &fakeWebsites{sites: sites}, Usage: usage, Plans: list}
	got, err := c.Run(context.Background(), time.Now())
	if err != nil || len(got) != 3 || c.Kind() != "website-traffic" {
		t.Fatalf("%+v %v", got, err)
	}
	const next = " Nothing is cut off. Put it on a larger plan on its Settings page, or change the number in the plan's form under Customers, Plans."
	if f := got[0]; f.Key != "website-traffic:near:near" || f.Website != "near" || f.Title != "near.example.com has used 80% of its plan's traffic for this month" ||
		f.Detail != "It served 8.0 GB of the 10.0 GB a month in its plan, Starter."+next {
		t.Errorf("near: %+v", f)
	}
	if f := got[1]; f.Key != "website-traffic:former:near" || !strings.Contains(f.Title, " 99% ") {
		t.Errorf("one byte short, on the plan's earlier name: %+v", f)
	}
	if f := got[2]; f.Key != "website-traffic:over:over" || f.Title != "over.example.com has used all of its plan's traffic for this month" {
		t.Errorf("over: %+v", f)
	}

	// Without a plan that names a number nothing else is read.
	c.Plans = fakePlans{saved: plans.Saved{Plans: list.saved.Plans[1:]}}
	c.Websites, c.Usage = &fakeWebsites{err: errors.New("not asked")}, &fakeUsage{err: errors.New("not asked")}
	if got, err := c.Run(context.Background(), time.Now()); err != nil || got != nil {
		t.Errorf("no numbers: %+v %v", got, err)
	}
	// What cannot be read is no good news.
	c = WebsiteTrafficCheck{Websites: &fakeWebsites{sites: sites}, Usage: usage, Plans: fakePlans{err: errors.New("unreadable")}}
	if _, err := c.Run(context.Background(), time.Now()); err == nil {
		t.Error("plans that cannot be read passed for none")
	}
	c.Plans, c.Usage = list, &fakeUsage{err: errors.New("no answer")}
	if _, err := c.Run(context.Background(), time.Now()); err == nil {
		t.Error("use that cannot be read passed for none")
	}
	if _, err := (WebsiteTrafficCheck{}).Run(context.Background(), time.Now()); !errors.Is(err, ErrUnavailable) {
		t.Errorf("without its sources: %v", err)
	}
}
