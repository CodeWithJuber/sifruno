package alerts

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/owncert"
	"sifruno/internal/plans"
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

// ServiceMonitor reads the same cached inventory as Server health.
type ServiceMonitor interface {
	Services() serverinfo.Services
}

type serviceCheck struct {
	monitor             ServiceMonitor
	kind, title, impact string
	units               []string
}

// serviceUnits names the systemd units of each service kind: any of them is
// the service.
var serviceUnits = map[string][]string{
	KindWebService:      {"lshttpd.service", "lsws.service", "openlitespeed.service"},
	KindDatabaseService: {"mariadb.service", "mysqld.service", "mysql.service"},
	KindBrokerService:   {"sifruno-broker.service"},
	KindDNSService:      {"pdns.service"},
	KindMailService:     {"stalwart.service"},
}

// ServiceUnits is the units of one service kind, for the status page
// (internal/statuspage), so that the page and the alerts look at the same.
func ServiceUnits(kind string) []string { return slices.Clone(serviceUnits[kind]) }

// Each service has its own kind so an incomplete inventory keeps only
// that service's previous finding, without delaying other recoveries.
func ServiceChecks(monitor ServiceMonitor) []Check {
	return []Check{
		serviceCheck{monitor, KindWebService, "OpenLiteSpeed has stopped", "Websites may not load.", serviceUnits[KindWebService]},
		serviceCheck{monitor, KindDatabaseService, "MariaDB has stopped", "Websites that use a database may not load.", serviceUnits[KindDatabaseService]},
		serviceCheck{monitor, KindBrokerService, "The Panel helper has stopped", "The panel cannot change hosting accounts or website files.", serviceUnits[KindBrokerService]},
		// Installed only when asked for; without them their units are not in
		// the inventory and the check finds nothing.
		serviceCheck{monitor, KindDNSService, "PowerDNS has stopped", "The domains whose DNS is hosted here cannot be looked up, so their websites and email may not be reached.", serviceUnits[KindDNSService]},
		serviceCheck{monitor, KindMailService, "Stalwart, the mail server, has stopped", "Mailboxes on this server cannot be opened, and new mail waits at its senders.", serviceUnits[KindMailService]},
	}
}

func (c serviceCheck) Kind() string { return c.kind }

func (c serviceCheck) Run(_ context.Context, _ time.Time) ([]Finding, error) {
	if c.monitor == nil {
		return nil, ErrUnavailable
	}
	sample := c.monitor.Services()
	if !sample.Available || sample.Manager != "systemd" {
		return nil, ErrUnavailable
	}
	var stopped string
	for _, unit := range sample.Items {
		if !slices.Contains(c.units, unit.Name) {
			continue
		}
		switch unit.Status {
		case "running":
			return nil, nil
		case "stopped":
			stopped = unit.Name
		}
	}
	if stopped == "" {
		return nil, ErrUnavailable
	}
	return []Finding{{
		Key: c.kind + ":stopped", Kind: c.kind, Title: c.title,
		Detail: c.impact + " Check " + stopped + " in Server health and review its log on the server.",
	}}, nil
}

// ---- Disk -------------------------------------------------------------------

// Monitor is the server monitor's reading (serverinfo.Collector).
type Monitor interface {
	Snapshot(rangeSeconds int) serverinfo.Report
}

// DiskCheck finds each volume that is as full as its limit says, or fuller.
// Limits may be nil: the standard ones.
type DiskCheck struct {
	Monitor Monitor
	Limits  *LimitStore
}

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
	limit := float64(c.Limits.InUse().Disk)
	var out []Finding
	for _, d := range storage.Disks {
		if !d.Available || d.UsedPercent == nil || math.IsNaN(*d.UsedPercent) || *d.UsedPercent < limit {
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
	Suspended         bool
	SiteFolderChanged bool
	// Plan is the name of its plan as the account carries it, which may be
	// one the plan had before; empty or "default" for none.
	Plan string
	// CertificateEnds is when the certificate in force ends; zero when the
	// website has none (no certificate is not this check's finding: the
	// Domains tab says why one is missing).
	CertificateEnds time.Time
	// OwnCertificate: the certificate in force is the website's own,
	// installed on its page, which the panel does not renew
	// (internal/owncert).
	OwnCertificate bool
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
	// Own says which installed certificates are websites' own; nil: none
	// is. One it cannot read marks none, and the alert then says what it
	// says of any certificate.
	Own OwnCertificates
}

// OwnCertificates is the panel's record of websites' own certificates
// (owncert.Store).
type OwnCertificates interface {
	All() (map[string][]owncert.Record, error)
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
	var own map[string][]owncert.Record
	if s.Own != nil {
		own, _ = s.Own.All()
	}
	var out []Website
	for _, a := range accounts {
		if !made[a.ID] || a.State != "active" && a.State != "suspended" {
			continue
		}
		w := Website{ID: a.ID, Domain: a.Domain, Suspended: a.State == "suspended", SiteFolderChanged: a.SiteFolderChanged, Plan: a.Plan}
		if a.Certificate.NotAfter > 0 {
			w.CertificateEnds = time.Unix(a.Certificate.NotAfter, 0).UTC()
			_, w.OwnCertificate = owncert.Find(own[a.ID], a.Certificate.Fingerprint)
		}
		out = append(out, w)
	}
	return out, nil
}

// ---- Certificate ------------------------------------------------------------

// CertificateCheck finds each website whose certificate ends within
// CertificateDays, or has ended, even when renewal is disabled.
type CertificateCheck struct {
	Websites        Websites
	CertificatesOff bool
}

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
			f.Detail = fmt.Sprintf("It ends on %s (UTC).", day)
			if !c.CertificatesOff && !w.OwnCertificate {
				f.Detail += " The panel renews certificates 30 days before they end, so this one is not renewing."
			}
		}
		if w.OwnCertificate {
			f.Detail += " It is the website's own certificate, which the panel does not renew. Get a new one from the certificate provider and install it on the website's Domains and SSL page"
			if c.CertificatesOff {
				f.Detail += "."
			} else {
				f.Detail += ", or go back to a free certificate there."
			}
		} else if c.CertificatesOff {
			f.Detail += " Certificates are not set up on this server, so the panel cannot renew this certificate. Open the website's Domains and SSL page for setup instructions."
		} else if w.SiteFolderChanged {
			f.Detail += " The website's folder, public_html, changed, so the panel cannot install a new certificate. Fix the folder on the website's Settings page."
		} else {
			f.Detail += " Open the website's Domains and SSL page and check that its domains still point at this server."
		}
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

// ServerCopies is the last copy of the server's own settings
// (sitebackups.Manager).
type ServerCopies interface {
	Server() sitebackups.Server
}

// BackupCheck finds each website whose last backup failed, a suspended one
// too: the nightly backup backs it up. It also finds a failed copy of the
// server's own settings, when Copies is set.
type BackupCheck struct {
	Websites Websites
	Backups  Backups
	Copies   ServerCopies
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
			Detail: detail + " Open the website's Backups page to see why, then back it up again.",
		})
	}
	if c.Copies == nil {
		return out, nil
	}
	copies := c.Copies.Server().ServerCopies
	if last := copies.Last; last != nil && last.Status == "failed" {
		detail := fmt.Sprintf("The copy that ended at %s (UTC) failed", last.FinishedAt.UTC().Format("15:04 on 2 January 2006"))
		if m := clip(last.Message, maxMessageBytes); m != "" {
			detail += ": " + m
		} else {
			detail += "."
		}
		if good := copies.LastGood; good != nil {
			detail += fmt.Sprintf(" The last good copy is from %s (UTC).", good.FinishedAt.UTC().Format("15:04 on 2 January 2006"))
		} else {
			detail += " There is no good copy yet."
		}
		out = append(out, Finding{
			Key: KindBackup + ":server", Kind: KindBackup,
			Title:  "The last copy of the server's own settings failed",
			Detail: detail + " Without one, a lost server's customers, sign-ins and settings have to be set up again by hand. Open Server, Backups to see why, put it right, then choose Copy now.",
		})
	}
	return out, nil
}

// ---- Website disk -----------------------------------------------------------

// Usage is every hosting account's disk use against its own limit, in one
// read: the one the Websites list makes (hostaccounts.SiteToolsService).
type Usage interface {
	UsageAll(ctx context.Context) ([]hostaccounts.SiteUsage, error)
}

// WebsiteDiskCheck finds each website the Websites page lists that has used
// the limit's share or more of its own disk limit (near), or all of it
// (full). Near and full each have their own key, so a website that goes on
// to fill is news, and the panel shows a full one as the more urgent. A
// website with no limit (0) is never near, and one the usage read does not
// name is unknown, not near. A suspended website is left out: Files cannot
// delete anything from it, so nothing can be done about its space until it
// is resumed.
type WebsiteDiskCheck struct {
	Websites Websites
	Usage    Usage
	// Seen, when set, is given every website whose use was read each time the
	// check ran, one below the limit too: the email to its customer goes by
	// it (internal/spacemail). A website that is not among them (suspended,
	// not reported) is unknown, not below. It must not block. A run that
	// failed says nothing. It goes by WebsiteDiskNearPercent, whatever Limits
	// says: what a customer is told does not change with the admins' alerts.
	Seen func([]WebsiteSpace)
	// Limits may be nil: the standard ones.
	Limits *LimitStore
}

// WebsiteSpace is a website's disk use as the check found it. The words are
// set only when it is near its limit, or full.
type WebsiteSpace struct {
	ID, Domain string
	// Used and Limit are in words, such as 4.2 GB. Percent is 100 only when
	// it is full.
	Used, Limit string
	Percent     int
	Near, Full  bool
}

// websiteFullKiB: a website is full when less than this is left. The file
// system refuses the write that would pass the limit, so what is used stops
// just short of it. diskFullBytes in web/src/lib/site-tools-api.ts is the
// same.
const websiteFullKiB = 1024

func (WebsiteDiskCheck) Kind() string { return KindWebsiteDisk }

// Files remains an option even at the maximum disk limit.
const websiteDiskNext = " On the website's Settings page, increase the limit under Disk space if available, or delete unneeded files on the Files page."

func (c WebsiteDiskCheck) Run(ctx context.Context, _ time.Time) ([]Finding, error) {
	if c.Websites == nil || c.Usage == nil {
		return nil, ErrUnavailable
	}
	sites, err := c.Websites.Websites(ctx)
	if err != nil {
		return nil, err
	}
	var live []Website
	for _, w := range sites {
		if !w.Suspended {
			live = append(live, w)
		}
	}
	var read []WebsiteSpace
	if len(live) == 0 {
		if c.Seen != nil {
			c.Seen(read)
		}
		return nil, nil
	}
	items, err := c.Usage.UsageAll(ctx)
	if err != nil {
		return nil, err
	}
	usage := make(map[string]hostaccounts.SiteUsage, len(items))
	for _, u := range items {
		usage[u.AccountID] = u
	}
	alertAt := int64(c.Limits.InUse().WebsiteDisk)
	var out []Finding
	for _, w := range live {
		u, ok := usage[w.ID]
		// A limit past what a percentage can be taken of is not one the
		// account service reports; it is skipped, not overflowed.
		if !ok || u.DiskLimitKiB <= 0 || u.DiskLimitKiB > math.MaxInt64/100 || u.DiskUsedKiB < 0 {
			continue
		}
		reached := func(percent int64) bool {
			return u.DiskUsedKiB >= u.DiskLimitKiB || u.DiskUsedKiB*100 >= u.DiskLimitKiB*percent
		}
		near, alert := reached(WebsiteDiskNearPercent), reached(alertAt)
		full := near && u.DiskLimitKiB-u.DiskUsedKiB < websiteFullKiB
		used, limit := size(uint64(u.DiskUsedKiB)<<10), size(uint64(u.DiskLimitKiB)<<10)
		// The percent the website's own page and Home show for it
		// (diskUse in web/src/lib/site-tools-api.ts: rounded, and 100 only
		// when it is full), so the two never disagree about one website.
		percent := 100
		if !full {
			percent = min(99, int(math.Round(float64(u.DiskUsedKiB)/float64(u.DiskLimitKiB)*100)))
		}
		if near {
			read = append(read, WebsiteSpace{ID: w.ID, Domain: w.Domain, Used: used, Limit: limit, Percent: percent, Near: true, Full: full})
		} else {
			read = append(read, WebsiteSpace{ID: w.ID, Domain: w.Domain})
		}
		if !alert && !full {
			continue
		}
		f := Finding{Kind: KindWebsiteDisk, Website: w.ID}
		if full {
			f.Key = KindWebsiteDisk + ":" + w.ID + ":full"
			f.Title = w.Domain + " has used all of its disk space"
			f.Detail = fmt.Sprintf("It uses %s of its %s disk limit, so it cannot take uploads, and new files fail to save.", used, limit) + websiteDiskNext
		} else {
			f.Key = KindWebsiteDisk + ":" + w.ID + ":near"
			f.Title = fmt.Sprintf("%s has used %d%% of its disk space", w.Domain, percent)
			f.Detail = fmt.Sprintf("It uses %s of its %s disk limit. When it is full, it cannot take uploads, and new files fail to save.", used, limit) + websiteDiskNext
		}
		out = append(out, f)
	}
	if c.Seen != nil {
		c.Seen(read)
	}
	return out, nil
}

// ---- Website traffic --------------------------------------------------------

// Plans is the list of plans (plans.Store).
type Plans interface {
	Read() (plans.Saved, error)
}

// WebsiteTrafficCheck finds each website that has served
// the limit's share or more of the traffic its plan names for a month
// (near), or all of it (over). Nothing is cut off: it is for the admins to
// offer a larger plan. The count starts again with each month, and the finding
// goes with it. A suspended website is left out, as it serves nothing. The
// usage is read only when a website's plan names a number.
type WebsiteTrafficCheck struct {
	Websites Websites
	Usage    Usage
	Plans    Plans
	// Limits may be nil: the standard ones.
	Limits *LimitStore
}

func (WebsiteTrafficCheck) Kind() string { return KindWebsiteTraffic }

func (c WebsiteTrafficCheck) Run(ctx context.Context, _ time.Time) ([]Finding, error) {
	if c.Websites == nil || c.Usage == nil || c.Plans == nil {
		return nil, ErrUnavailable
	}
	saved, err := c.Plans.Read()
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(saved.Plans, func(p plans.Plan) bool { return p.Most.TrafficGiB > 0 }) {
		return nil, nil
	}
	sites, err := c.Websites.Websites(ctx)
	if err != nil {
		return nil, err
	}
	type held struct {
		site Website
		plan plans.Plan
	}
	var counted []held
	for _, w := range sites {
		if w.Suspended || w.Plan == "" || w.Plan == "default" {
			continue
		}
		if plan, ok := plans.Named(saved.Plans, w.Plan); ok && plan.Most.TrafficGiB > 0 {
			counted = append(counted, held{w, plan})
		}
	}
	if len(counted) == 0 {
		return nil, nil
	}
	items, err := c.Usage.UsageAll(ctx)
	if err != nil {
		return nil, err
	}
	served := make(map[string]int64, len(items))
	for _, u := range items {
		served[u.AccountID] = u.TrafficBytes
	}
	alertAt := int64(c.Limits.InUse().WebsiteTraffic)
	var out []Finding
	for _, h := range counted {
		// One the read does not name has served nothing that is known.
		bytes, most := served[h.site.ID], int64(h.plan.Most.TrafficGiB)<<30
		if bytes < most/100*alertAt {
			continue
		}
		f := Finding{Kind: KindWebsiteTraffic, Website: h.site.ID}
		what := fmt.Sprintf("It served %s of the %s a month in its plan, %s.", size(uint64(bytes)), size(uint64(most)), h.plan.Name)
		const next = " Nothing is cut off. Put it on a larger plan on its Settings page, or change the number in the plan's form under Customers, Plans."
		if bytes >= most {
			f.Key = KindWebsiteTraffic + ":" + h.site.ID + ":over"
			f.Title = h.site.Domain + " has used all of its plan's traffic for this month"
		} else {
			f.Key = KindWebsiteTraffic + ":" + h.site.ID + ":near"
			// 100% only when it is all used, as on the website's own page.
			f.Title = fmt.Sprintf("%s has used %d%% of its plan's traffic for this month", h.site.Domain, min(99, int(math.Round(float64(bytes)/float64(most)*100))))
		}
		f.Detail = what + next
		out = append(out, f)
	}
	return out, nil
}

// ---- Recovery ---------------------------------------------------------------

// RecoveryCheck finds each hosting account that needs a check. The account
// service lists one as recovery_required while an operation of its own on
// the account is unfinished, or after it found a change to what only root
// controls (the account's user, group or home) that it did not make. The
// check reads the account list itself, so every hosting account on the
// server counts: AccountWebsites leaves these accounts out. Jobs, when set,
// says which accounts are websites (made by a wizard job), so the finding
// names one as a website and links to it.
//
// What one such account holds up is the account service's own rule
// (mutationReady in internal/hostaccounts): while any account has an
// unfinished operation, every operation that changes any account is
// refused. Backups, restore tests and Files check only their own account
// (backupReady, store_files.go), so those of the other accounts go on.
type RecoveryCheck struct {
	Accounts Accounts
	Jobs     Jobs
}

func (RecoveryCheck) Kind() string { return KindRecovery }

// What a recovery finding says it holds up, and why: the operations that
// go through mutationReady, in the panel's words.
const recoveryHolds = "Until it is checked, the server refuses every change to every hosting account. " +
	"New websites and moves, suspending, resuming and deleting, PHP versions and settings, limits, domains and HTTPS, SFTP keys, scheduled jobs, restores and WordPress installs all wait, " +
	".htaccess changes are not applied, and no certificate is installed or renewed. " +
	"The account has a change the account service did not finish, or a change made outside Sifruno."

// The next step, as the panel words it for this state: the website's
// folder notice (folderNotice in web/src/lib/websites-api.ts) and the
// account service's log the API names (websiteRecoveryNote).
const (
	recoveryWebsiteNext = " Backups and Files of the other websites go on; this website's own Files and backups wait too. " +
		"Check the hosting account on the server: journalctl -u sifruno-broker names the operation and the step that stopped. " +
		"If an older version flagged only a changed folder, check that public_html holds the website before choosing Use current public_html on its Settings page."
	recoveryAccountNext = " Backups and Files of the websites go on. " +
		"Check the hosting account on the server: journalctl -u sifruno-broker names the operation and the step that stopped."
)

func (c RecoveryCheck) Run(ctx context.Context, _ time.Time) ([]Finding, error) {
	if c.Accounts == nil {
		return nil, ErrUnavailable
	}
	accounts, err := c.Accounts.List(ctx)
	if homes := (*hostaccounts.HomesError)(nil); errors.As(err, &homes) && homes.Path != "" {
		return []Finding{{
			Key: KindRecovery + ":homes", Kind: KindRecovery,
			Title: homes.Path + " stops every change to every website",
			Detail: homes.Path + " is not the home of a website. The folder it is in may hold websites' homes only, so the server refuses every change, and the panel cannot list the websites, until it is gone. " +
				"The websites themselves keep running. " +
				"On the server, move it somewhere else. If it is the home of another Linux user, give that user a home outside the folder: the installation guide says how, under Set up /home.",
		}}, nil
	}
	if err != nil {
		return nil, err
	}
	websites := map[string]bool{}
	if c.Jobs != nil {
		for _, j := range c.Jobs.Succeeded() {
			if j.Result != nil {
				websites[j.Result.AccountID] = true
			}
		}
	}
	var out []Finding
	for _, a := range accounts {
		if a.State != "recovery_required" {
			continue
		}
		f := Finding{
			Key: KindRecovery + ":" + a.ID, Kind: KindRecovery,
			Title:  fmt.Sprintf("The hosting account of %s needs a check", a.Domain),
			Detail: recoveryHolds + recoveryAccountNext,
		}
		if websites[a.ID] {
			f.Website, f.Detail = a.ID, recoveryHolds+recoveryWebsiteNext
		}
		out = append(out, f)
	}
	return out, nil
}

// ---- Restore test -----------------------------------------------------------

// RestoreTests is the server's last restore test (sitebackups.Manager).
type RestoreTests interface {
	Server() sitebackups.Server
}

// RestoreTestCheck finds the server's last restore test when it failed.
// There is one for the whole server, of whichever website it was: the
// weekly test takes the next website, Test a restore now the one chosen.
// Its key names that website, so a failed test of another website is news,
// and a later test that passes clears it.
type RestoreTestCheck struct{ Tests RestoreTests }

func (RestoreTestCheck) Kind() string { return KindRestoreTest }

// websiteID is a website's id as the account service makes it, the only
// form the panel links to.
var websiteID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// maxMessageBytes bounds the recorded words a finding carries.
const maxMessageBytes = 1000

func (c RestoreTestCheck) Run(_ context.Context, _ time.Time) ([]Finding, error) {
	if c.Tests == nil {
		return nil, ErrUnavailable
	}
	d := c.Tests.Server().LastDrill
	if d == nil || d.Passed {
		return nil, nil
	}
	f := Finding{Key: KindRestoreTest, Kind: KindRestoreTest}
	if websiteID.MatchString(d.AccountID) {
		f.Key, f.Website = KindRestoreTest+":"+d.AccountID, d.AccountID
	}
	domain := d.Domain
	if domain == "" {
		domain = "a website"
	}
	f.Title = "The last restore test failed on " + domain
	detail := "The test"
	if !d.CheckedAt.IsZero() {
		detail += " that ran at " + d.CheckedAt.UTC().Format("15:04 on 2 January 2006") + " (UTC)"
	}
	if m := clip(d.Message, maxMessageBytes); m != "" {
		detail += " failed: " + m
	} else {
		detail += " failed."
	}
	f.Detail = detail + " Until a restore test passes, nobody knows that the backups can bring a website back. Open Server, Backups to see what failed under Last restore test, put it right, then choose Test a restore now."
	return []Finding{f}, nil
}

// clip cuts s to at most n bytes, at a character, and marks the cut.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	end := 0
	for i := range s {
		if i > n {
			break
		}
		end = i
	}
	return s[:end] + "…"
}
