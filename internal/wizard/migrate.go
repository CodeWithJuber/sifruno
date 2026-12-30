package wizard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"sifruno/internal/cpsource"
	"sifruno/internal/dbhost"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/migrateverify"
	"sifruno/internal/plans"
	"sifruno/internal/whmsource"
)

// Migration v1 as a website job (hostaccounts README, Migration): one
// account from a cPanel server, over root SSH, into an account of the same
// name. The broker does every root step; this job orders them, undoes what
// it made when a step fails, compares the copy with the old site, and holds
// the cutover gate. Mail and DNS stay where they are: cutover here means the
// site is marked ready and the panel names the DNS records to change. The
// old DNS zone's text is kept for a person to import from later (zone.go).

// KindMigration is a website moved from another server.
const KindMigration = "migration"

// A migration's own steps; account, web and database are the wizard's.
const (
	StepSource = "source"
	StepPHP    = "php"
	StepFiles  = "files"
	StepCron   = "cron"
	StepVerify = "verify"
	StepKey    = "key"
)

var migrationStepTitles = []stepTitle{
	{StepSource, "Read the website on the old server"},
	{StepPHP, "Install the site's PHP version"},
	{StepAccount, "Create the hosting account"},
	{StepWeb, "Put the site live with PHP"},
	{StepFiles, "Copy the website's files"},
	{StepDatabase, "Copy the databases"},
	{StepCron, "Copy the cron jobs"},
	{StepSSL, "Copy the website's certificate"},
	{StepVerify, "Compare the copy with the old site"},
	{StepKey, "Remove the move key from the old server"},
}

// Gate states. A migration's cutover gate is closed until verify is green
// with nothing left to check, or a person accepts what is red, with a
// reason the activity log keeps; ready is the operator's cutover.
const (
	GateClosed   = "closed"
	GateOpen     = "open"
	GateAccepted = "accepted"
	GateReady    = "ready"
)

// Migration is what a migration job records beyond the steps. It never
// holds a password, a hash or a command from the old server's crontab.
type Migration struct {
	Source     string `json:"source"`
	SourceHost string `json:"source_host"`
	SourceUser string `json:"source_user"`
	// SourceSite is the domain of the website moved from another Linux
	// server; its account here is the job's Username.
	SourceSite string `json:"source_site,omitempty"`
	// Via is "whm" for a move connected with the old server's WHM login,
	// "archive" for a backup file, "server" for another Linux server.
	Via  string `json:"via,omitempty"`
	Tier string `json:"tier,omitempty"`
	// WWW says the old site answered for www.<domain> too, so the DNS
	// records name it.
	WWW       bool   `json:"www,omitempty"`
	PHPSource string `json:"php_source,omitempty"`
	// PHPChoice is what the person chose before the move for a site whose
	// PHP version is not installed here: PHPInstall or PHPNearest; empty in
	// a job saved before it was asked.
	PHPChoice string `json:"php_choice,omitempty"`
	WordPress bool   `json:"wordpress"`
	// Databases and DatabaseUsers are what the job made here, so a delete
	// from the site's page can remove them.
	Databases     []string `json:"databases"`
	DatabaseUsers []string `json:"database_users"`
	// Tables lists the tables whose rows differ between the old server
	// (counted after its dump) and the copy.
	Tables []TableDifference `json:"tables"`
	// Notes are what a person must check; each keeps the gate closed until
	// it is accepted.
	Notes []string `json:"notes"`
	// Converted lists the .htaccess rules converted into the site's web
	// server config (access rules by file, and the root .htaccess's
	// redirects and error pages), and what each became: the plan's, then
	// the copy's.
	Converted []hostaccounts.MigrationFolder `json:"converted"`
	// Probes are the URLs of the converted rules verify checks: 403, 401,
	// 200 for files a closed folder leaves open, and folders open to some
	// addresses only, with their rule.
	Probes   []migrateverify.Probe `json:"probes"`
	Verify   *VerifySummary        `json:"verify,omitempty"`
	Gate     string                `json:"gate"`
	Accepted *Acceptance           `json:"accepted,omitempty"`
	// Address is this server's address for the DNS records and for a
	// person's hosts file while they preview the copy.
	Address    string      `json:"address"`
	DNS        []DNSRecord `json:"dns,omitempty"`
	KeyRemoved bool        `json:"key_removed"`
	Activity   []Activity  `json:"activity"`
	// ClientAddress is the address the old server saw this server come
	// from, learned while the key was there, so a later comparison can still
	// tell what an address-list folder should answer it. Empty when the old
	// server did not say: those folders' checks then fail.
	ClientAddress string `json:"client_address,omitempty"`
	// Certificate says whether the old site's certificate was copied, and
	// until when it is valid, or why not; nil before that step ran.
	Certificate *MigrationCertificate `json:"certificate,omitempty"`
}

// MigrationCertificate is the certificate step's outcome: Copied with the
// certificate's expiry (RFC 3339) and issuer, or Why it was not copied and
// what https does meanwhile, in plain words. It never holds the key. It
// takes no new field: an older panel refuses a job file with one.
type MigrationCertificate struct {
	Copied   bool   `json:"copied"`
	NotAfter string `json:"not_after,omitempty"`
	Issuer   string `json:"issuer,omitempty"`
	Why      string `json:"why,omitempty"`
}

// clone copies the record so callers never share its slices.
func (m *Migration) clone() *Migration {
	c := *m
	if m.Certificate != nil {
		cert := *m.Certificate
		c.Certificate = &cert
	}
	c.Databases = slices.Clone(m.Databases)
	c.DatabaseUsers = slices.Clone(m.DatabaseUsers)
	c.Tables = slices.Clone(m.Tables)
	c.Notes = slices.Clone(m.Notes)
	c.Probes = slices.Clone(m.Probes)
	c.Converted = slices.Clone(m.Converted)
	c.DNS = slices.Clone(m.DNS)
	c.Activity = slices.Clone(m.Activity)
	if m.Verify != nil {
		v := *m.Verify
		v.Lines = slices.Clone(m.Verify.Lines)
		v.Problems = slices.Clone(m.Verify.Problems)
		c.Verify = &v
	}
	if m.Accepted != nil {
		a := *m.Accepted
		c.Accepted = &a
	}
	return &c
}

// TableDifference is one table whose rows differ.
type TableDifference struct {
	Database string `json:"database"`
	Table    string `json:"table"`
	Source   int64  `json:"source"`
	Copy     int64  `json:"copy"`
}

// VerifySummary is the last verify run, reduced for the job record.
type VerifySummary struct {
	Running        bool   `json:"running"`
	Ran            bool   `json:"ran"`
	CutoverAllowed bool   `json:"cutover_allowed"`
	Verdict        string `json:"verdict"`
	PagesCompared  int    `json:"pages_compared"`
	PagesPass      int    `json:"pages_pass"`
	PagesWarn      int    `json:"pages_warn"`
	PagesFail      int    `json:"pages_fail"`
	ProbesPass     int    `json:"probes_pass"`
	ProbesFail     int    `json:"probes_fail"`
	// Of the failed ones, those that did not answer in time: they were not
	// compared, so nothing says that they differ.
	PagesTimedOut  int      `json:"pages_timed_out,omitempty"`
	ProbesTimedOut int      `json:"probes_timed_out,omitempty"`
	Lines          []string `json:"lines"`
	FinishedAt     string   `json:"finished_at"`
	// Problems says in plain words, for each failed check that has such a
	// message, what differs and what to check before accepting it; Lines
	// are the technical detail.
	Problems []string `json:"problems"`
	// Why and Next explain a comparison that found differences or could
	// not run, and say what to do (D-0006); empty when the copy matches.
	Why  string `json:"why,omitempty"`
	Next string `json:"next,omitempty"`
}

// Acceptance is a person's decision to cut over with red lines.
type Acceptance struct {
	Actor  string `json:"actor"`
	At     string `json:"at"`
	Reason string `json:"reason"`
}

// DNSRecord is one record the operator points at this server.
type DNSRecord struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

// Activity is one line of the migration's activity log.
type Activity struct {
	At    string `json:"at"`
	Actor string `json:"actor"`
	What  string `json:"what"`
}

const (
	migrateReason     = "Website migration"
	migrateUndoReason = "Website migration: removed after a later step failed"
	migrationLimit    = 4 * time.Hour // the copy of a large site
	verifyLimit       = 30 * time.Minute
	maxActivity       = 60
	maxVerifyLines    = 40
	maxNotes          = 30
	maxDifferences    = 50
)

// MigrationBroker is the broker's migration surface, cron and PHP
// versions, as the job uses them.
type MigrationBroker interface {
	PHPStatus(context.Context) (hostaccounts.PHPStatus, error)
	InstallPHP(context.Context, hostaccounts.PHPInstallInput, string) (hostaccounts.PHPInstallResult, error)
	GetMigration(context.Context, string) (hostaccounts.Migration, error)
	PlanMigration(context.Context, string, hostaccounts.MigrationPlanInput, string) (hostaccounts.MigrationPlan, error)
	MigrateFiles(context.Context, string, hostaccounts.MigrateFilesInput, string) (hostaccounts.MigrateFilesResult, error)
	MigrateDatabase(context.Context, string, hostaccounts.MigrateDatabaseInput, string) (hostaccounts.MigrateDatabaseResult, error)
	MigrateCertificate(context.Context, string, hostaccounts.MigrateCertificateInput, string) (hostaccounts.MigrateCertificateResult, error)
	SetTemporaryHTTPS(context.Context, string, hostaccounts.TemporaryHTTPSInput, string) (hostaccounts.Account, error)
	FinishMigration(context.Context, string, hostaccounts.MigrationFinishInput, string) (hostaccounts.MigrationFinishResult, error)
	ClearStaleMigrationKey(context.Context, string, hostaccounts.MigrationFinishInput, string) error
	SetCron(context.Context, string, hostaccounts.CronInput, string) (hostaccounts.CronResult, error)
	SetSiteDomains(context.Context, string, hostaccounts.SiteDomainsInput, string) (hostaccounts.SiteDomainsResult, error)
}

// MigrationDatabases makes a moved database user from its password hash.
type MigrationDatabases interface {
	CreateUserWithHashStrict(ctx context.Context, owner, name, hash string) error
}

// Verifier compares the copy with the old site; migrateverify.Run is the
// real one.
type Verifier func(context.Context, migrateverify.Options) (migrateverify.Report, error)

// MigrationOptions turns migrations on.
type MigrationOptions struct {
	Broker    MigrationBroker
	Databases MigrationDatabases
	Verify    Verifier
	// Connect is HOST:PORT where this server's web server answers, for
	// verify's requests to the copy (127.0.0.1:80 on the server itself).
	Connect string
	// Address is this server's public address, for the DNS records.
	Address string
	// WHM holds the WHM logins of moves connected that way, in memory
	// (D-0005): the copy's cPanel answers come through WHM's API, and the
	// key is removed through it when SSH cannot.
	WHM *whmsource.Sessions
}

// EnableMigrations turns migrations on for this runner.
func (r *Runner) EnableMigrations(o MigrationOptions) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.migrations = &o
}

func (r *Runner) migrationOptions() *MigrationOptions {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.migrations
}

var sourceIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

// MigrationInput names the confirmed source and the account to move. For
// another Linux server, Site is the domain of the website to move and
// Username the account name it gets here. PHP is what to do when the
// site's PHP version is not installed here: PHPInstall (also when empty)
// or PHPNearest.
type MigrationInput struct {
	Source   string
	Username string
	Site     string
	PHP      string
	// Database is the database the admin typed in for a website on
	// another Linux server that is not WordPress, or nil. Its password is
	// a credential: the run holds it in memory for the plan and the
	// database's copy only, and it never reaches the job record.
	Database *hostaccounts.TypedDatabase
	// Plan is the named plan the moved website is put on, or nil.
	Plan *Plan
}

// The two answers to a site whose PHP version is not installed here,
// which the move's summary asks before anything is made.
const (
	// PHPInstall installs the site's version through the broker first, so
	// the site keeps it.
	PHPInstall = "install"
	// PHPNearest runs the copy with the nearest installed version
	// (NearestPHP), with a note that the site may not work the same.
	PHPNearest = "nearest"
)

// NearestPHP is the installed version a site that runs want gets when want
// is not installed: the oldest installed one newer than want (code written
// for 8.0 more often runs on 8.1 than on 7.4), else the newest installed
// one older than want; want itself when installed, "" when none is.
// Versions are "X.Y" with one digit each, so they compare as text.
func NearestPHP(want string, installed []string) string {
	if slices.Contains(installed, want) {
		return want
	}
	newer, older := "", ""
	for _, v := range installed {
		switch {
		case v > want && (newer == "" || v < newer):
			newer = v
		case v < want && v > older:
			older = v
		}
	}
	if newer != "" {
		return newer
	}
	return older
}

// StartMigration checks the request, records a migration job and runs it
// in the background. A refusal is a *Refusal.
func (r *Runner) StartMigration(ctx context.Context, in MigrationInput, actor string) (Job, error) {
	o := r.migrationOptions()
	if o == nil {
		return Job{}, refuse(ErrUnavailable, "Moving websites is not set up on this server.")
	}
	switch {
	case !sourceIDPattern.MatchString(in.Source):
		return Job{}, refuse(ErrInvalid, "source must be the old server's migration ID.")
	case !validUsername(in.Username):
		return Job{}, refuse(ErrInvalid, "username must be the old server's account name: 3 to 32 lowercase letters, digits or _, starting with a letter.")
	case !validText(actor, 120):
		return Job{}, refuse(ErrInvalid, "The signed-in admin could not be identified. Sign in again, then try again.")
	case in.PHP != "" && in.PHP != PHPInstall && in.PHP != PHPNearest:
		return Job{}, refuse(ErrInvalid, "php must be install or nearest: what to do when the site's PHP version is not installed on this server.")
	}
	if in.PHP == "" {
		in.PHP = PHPInstall
	}
	key := "migrate:" + in.Username
	if err := r.reserve(key); err != nil {
		return Job{}, err
	}
	reserved := true
	defer func() {
		if reserved {
			r.release(key)
		}
	}()
	source, err := o.Broker.GetMigration(ctx, in.Source)
	switch {
	case errors.Is(err, hostaccounts.ErrNotFound):
		return Job{}, refuse(ErrConflict, "That connection to the old server has ended (it lasts 24 hours). Connect to the old server again.")
	case err != nil:
		return Job{}, refuse(ErrUnavailable, "The Panel helper is not answering, so nothing was moved. Check that it is running, then try again.")
	case source.Pinned == "" && source.Via != hostaccounts.ViaArchive:
		return Job{}, refuse(ErrConflict, "Confirm the old server's fingerprint first, so Sifruno knows it talks to the right server.")
	case source.Via != hostaccounts.ViaServer && in.Database != nil:
		return Job{}, refuse(ErrInvalid, "A database is typed in only for a website on another Linux server; a cPanel account's databases are read from the account.")
	case source.Via == hostaccounts.ViaWHM && !o.WHM.Has(in.Source):
		return Job{}, refuse(ErrConflict, "This panel no longer holds the WHM login for that connection: it keeps it in memory only, and the panel restarted. Sign in to WHM again, then start the move.")
	case source.Via == hostaccounts.ViaServer && !validDomain(in.Site):
		return Job{}, refuse(ErrInvalid, "site must be the domain of the website on the old server, as its web server names it.")
	case source.Via != hostaccounts.ViaServer && in.Site != "":
		return Job{}, refuse(ErrInvalid, "site is only for a website on another Linux server; a cPanel account is named by its user name.")
	}
	accounts, err := r.accounts.List(ctx)
	if err != nil {
		return Job{}, refuse(ErrUnavailable, "The Panel helper is not answering, so nothing was moved. Check that it is running, then try again.")
	}
	if slices.ContainsFunc(accounts, func(a hostaccounts.Account) bool { return a.Username == in.Username }) {
		return Job{}, refuse(ErrConflict, "This server already has an account named %s. The moved site keeps its name, so remove that account first or move another site.", in.Username)
	}
	id, err := newJobID()
	if err != nil {
		return Job{}, refuse(ErrUnavailable, "The panel could not create a job ID, so nothing was moved. Try again.")
	}
	now := time.Now()
	job := newKindJob(id, KindMigration, "", actor, now)
	job.Username = in.Username
	if source.Via == hostaccounts.ViaArchive {
		retitle(&job)
	}
	started := "Started moving the account " + in.Username + " from " + sourceName(source) + "."
	if source.Via == hostaccounts.ViaServer {
		started = "Started moving " + in.Site + " from " + sourceName(source) + " into the account " + in.Username + "."
	}
	job.Migration = &Migration{Source: in.Source, SourceHost: sourceName(source), SourceUser: in.Username, SourceSite: in.Site, Via: source.Via, PHPChoice: in.PHP, Gate: GateClosed, Address: o.Address,
		Databases: []string{}, DatabaseUsers: []string{}, Tables: []TableDifference{}, Notes: []string{}, Probes: []migrateverify.Probe{},
		Activity: []Activity{{At: timestamp(now), Actor: actor, What: started}}}
	if err = r.store.put(job); err != nil {
		r.store.forget(id)
		return Job{}, refuse(ErrUnavailable, "The panel could not save the job record, so nothing was moved. Check the panel's state directory, then try again.")
	}
	r.mu.Lock()
	r.running[key] = id
	r.mu.Unlock()
	reserved = false
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), migrationLimit)
	j := &run{runner: r, job: job.clone(), in: Input{Kind: KindMigration}, actor: actor, migration: &migrationRun{options: o, database: in.Database, named: in.Plan}}
	if in.Database != nil {
		j.secrets = append(j.secrets, in.Database.Password)
	}
	if source.Archive != nil {
		j.migration.renamed = source.Archive.WordPress
		j.migration.panel = source.Archive.Panel
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer cancel()
		defer r.release(key)
		j.executeMigration(runCtx)
	}()
	return job, nil
}

// migrationRun is what a migration job holds while it runs: the plan, with
// the database users' hashes, which never reach the job record.
type migrationRun struct {
	options *MigrationOptions
	// cpanel are WHM's answers for a move connected with the WHM login,
	// nil for one over SSH.
	cpanel *hostaccounts.CPanelAnswers
	// database is the database the admin typed in for a website on another
	// Linux server, nil when none was; the broker proves it the website's
	// for the plan and again for the copy. Its password is dropped when
	// the run ends, and is in no record.
	database *hostaccounts.TypedDatabase
	plan     hostaccounts.MigrationPlan
	// named is the plan the website is put on, or nil.
	named *Plan
	// renamed is the one database a backup file takes under a new name,
	// nil for none.
	renamed *hostaccounts.ArchiveWordPress
	// panel is hostaccounts.MigrationArchive's, "" for another source.
	panel string
	// php is the version the copy runs; installPHP is set when the php
	// step installs it first, nearest when it is the nearest installed
	// version instead of the old site's.
	php        string
	installPHP string
	nearest    bool
	home       string
	madeDBs    []string
	madeUsers  []string
	wordpress  bool
	cronJobs   []hostaccounts.CronJob
	dbDiffers  int
	dbTables   int
	dbRows     int64
}

func (j *run) executeMigration(ctx context.Context) {
	defer func() {
		// The hashes are credentials; drop the run's references when it ends.
		if j.migration != nil {
			j.migration.plan = hostaccounts.MigrationPlan{}
			j.migration.database = nil
		}
		j.secrets = nil
	}()
	steps := []func(context.Context) (string, *stepError){j.migrateSource, j.migratePHP, j.migrateAccount, j.migrateWeb, j.migrateFiles, j.migrateDatabases, j.migrateCron, j.migrateCertificate}
	failed := false
	for i, step := range steps {
		j.begin(i)
		message, failure := step(ctx)
		if failure != nil {
			if ctx.Err() != nil {
				failure.why = "It took longer than the panel waits for a migration (" + migrationLimit.String() + "), so it stopped."
				failure.next = "Check the old server's size and this server's load, then move the website again."
			}
			j.fail(i, failure)
			failed = true
			break
		}
		if message == "" {
			continue // the step recorded its own state
		}
		j.finish(i, message)
	}
	if !failed {
		j.job.State = StateSucceeded
		scheme := "http://"
		if c := j.job.Migration.Certificate; c != nil && c.Copied {
			scheme = "https://"
		}
		j.job.Result = &Result{URL: scheme + j.job.Domain + "/", AccountID: j.accountID}
		if j.migration.wordpress {
			j.job.Result.AdminURL = scheme + j.job.Domain + "/wp-admin/"
		}
		if len(j.job.Migration.Databases) > 0 {
			j.job.Result.Database = j.job.Migration.Databases[0]
		}
		j.touch()
		j.verifyStep(ctx)
	}
	j.removeKey()
}

func (j *run) note(text string) {
	m := j.job.Migration
	if len(m.Notes) < maxNotes && !slices.Contains(m.Notes, text) {
		m.Notes = append(m.Notes, text)
	}
}

// migrationFailure explains a broker migration error.
func (j *run) migrationFailure(err error) *stepError {
	var failed *hostaccounts.MigrationError
	if errors.As(err, &failed) {
		e := ExplainMigration(failed, "move the website again")
		return &stepError{why: e.Why, next: e.Next, technical: scrub(e.Technical, j.secrets...)}
	}
	return j.brokerFailure(err)
}

// MigrationExplanation is a failed migration step in plain words: why it
// happened and the next step for that case. Technical holds the step, and
// what the old server printed, for Technical details only.
type MigrationExplanation struct {
	Why, Next, Technical string
}

// migrationCase is one kind of failure (D-0006). With detail, the broker's
// own words follow why: they name the account, database or file. A cPanel
// tool's words stay under Technical details.
type migrationCase struct {
	why, next string
	detail    bool
	// whole: next already says how to go on, so no "then <again>" follows.
	whole bool
}

// cpanelTools is the case of cPanel's whmapi1 or uapi failing on the old
// server: its preload protection refuses to run when a
// library was preloaded through LD_PRELOAD into processes started over SSH.
var cpanelTools = migrationCase{
	why:  "cPanel's own tools on the old server did not answer properly. This happens when something injects a preload library into them (a security problem on the old server) or when cPanel's files are damaged or being updated.",
	next: "Check the old server's security and cPanel (cPanel support can help), or connect with the WHM login",
}

var migrationCases = map[string]migrationCase{
	"unreachable":      {why: "Sifruno could not reach the old server: nothing answered on its SSH port, or the connection was refused or cut.", next: "Check the old server's address and SSH port, that the server is running, and that its firewall accepts connections from this server"},
	"key_refused":      {why: "The old server did not accept the migration key: the key line is not in root's /root/.ssh/authorized_keys there, or its SSH server does not let root sign in with a key.", next: "Check that the old server's SSH server allows root to sign in with a key (PermitRootLogin prohibit-password or yes), and on the SSH path run the key command again as root there"},
	"host_key_changed": {why: "The old server's SSH host key is not the one you confirmed. The server may have been reinstalled, or another machine is answering at its address.", next: "Stop until you know why. Connect to the old server again and confirm its new fingerprint only if you trust it"},
	"connect":          {why: "Sifruno could not sign in to the old server over SSH.", next: "Open Technical details to see what SSH said, and check the old server's SSH service"},
	"host_key":         {why: "The old server's fingerprint has not been confirmed, so Sifruno has not signed in there.", next: "Confirm the fingerprint first"},
	"cpanel_tool":      cpanelTools,
	"cpanel_output":    cpanelTools,
	"account_missing":  {why: "The old server has no account by that name: it may have been renamed or removed since its accounts were listed.", next: "List the old server's accounts again and choose one that is there", detail: true},
	"source":           {why: "The old server's account cannot be moved as it is.", next: "Fix what the message names on the old server", detail: true},
	"tier":             {why: "The site's .htaccess rules cannot be moved to this server as they are.", next: "Leave the website on the old server for now. If you can change what the message names there, change it, then move the website again.", detail: true, whole: true},
	"space":            {why: "This server does not have room for the copy.", next: "Free space on this server, or move a smaller website first", detail: true},
	"fetch":            {why: "The website's files could not be copied from the old server.", next: "Fix what the message names, or open Technical details to see what rsync said", detail: true},
	"copy":             {why: "The website's files could not be put into the new account.", next: "Open Technical details to see why and fix the cause", detail: true},
	"reload":           {why: "The web server did not reload after the copy.", next: "Check that OpenLiteSpeed runs on this server (systemctl status lsws) and read its error log", detail: true},
	"database":         {why: "A database could not be copied.", next: "Fix what the message names, and check that MariaDB runs on both servers (Technical details has its own message)", detail: true},
	"database_objects": {why: "A database could not be copied.", next: "Leave the website on the old server for now. If the website does not use those objects, remove them on the old server", detail: true},
	"dump":             {why: "A database could not be copied: the old server's dump tool stopped.", next: "Check the database on the old server (Technical details has the dump tool's message)", detail: true},
	"import":           {why: "A database could not be copied: this server could not load the old server's dump.", next: "Open Technical details for MariaDB's message and check that MariaDB runs on this server", detail: true},
	"compare":          {why: "A database could not be copied: its rows could not be counted afterwards.", next: "Check that MariaDB runs on both servers", detail: true},
	"remove_key":       {why: "The move key could not be removed from the old server.", next: "Remove the line ending in sifruno-migration- from /root/.ssh/authorized_keys on the old server", detail: true},
	"archive":          {why: "The backup file could not be used.", next: "Check that it is the whole file of one account: a cPanel full backup (cpmove-USER.tar.gz, USER.tar.gz or backup-..._USER.tar.gz), a DirectAdmin user backup (user.ADMIN.NAME.tar.zst or .tar.gz), a CyberPanel website backup (backup-DOMAIN-DATE.tar.gz) or a Plesk backup of one subscription (backup_DOMAIN_DATE.tar)", detail: true},
	// The file was read, and names why it is not moved.
	"archive_refused": {why: "The backup file could not be used.", next: "Nothing was changed here. Do what the message says, then upload the new backup file.", detail: true, whole: true},
	// Bringing a moved website's mailboxes (internal/hostaccounts/mailmove.go).
	"mail_domain": {why: "The mailboxes could not be listed.", next: "Press Disconnect, then connect to the server that has this domain. If the domain was removed there, its mailboxes are gone too.", detail: true, whole: true},
	"mail_list":   {why: "The mailboxes could not be listed.", next: "Fix what the message names on the old server. A suspended account has to be unsuspended there first", detail: true},
	"mail_file":   {why: "The mailboxes could not be read from this backup file.", next: "Nothing was changed here, and nothing of the file was kept. Choose the right file, then press Upload.", detail: true, whole: true},
	"no_answer":   {why: "The old server did not answer in time.", next: "Check that it is running, that it is not overloaded, and that this server can still reach it"},
	// The WHM login's own failures (internal/whmsource).
	"whm_unreachable": {why: "Sifruno could not reach WHM on the old server: nothing answered at that address and port, or the connection was cut.", next: "Check the WHM address (WHM listens on port 2087), that the old server is running, and that its firewall accepts connections from this server", detail: true},
	"whm_login":       {why: "WHM on the old server refused the login.", next: "Check the API token (in WHM: Development, Manage API Tokens) or root's password, and that it is root's, not a reseller's", detail: true},
	"whm_tls":         {why: "WHM's certificate is not one this server can trust, or it changed since you confirmed it.", next: "Compare the fingerprint with WHM's own certificate (in WHM: Service Configuration, Manage Service SSL Certificates) and confirm it only if it matches; if it changed and you did not change it, stop", detail: true},
	"whm_output":      {why: "WHM on the old server did not answer with the data cPanel documents. This happens when cPanel's files are damaged or being updated, or when something on the old server interferes with cPanel (a security problem).", next: "Check the old server's security and cPanel (cPanel support can help), or use SSH instead", detail: true},
	"whm_failed":      {why: "WHM on the old server could not do a step it was asked.", next: "Open Technical details for WHM's own words, and check that the login is root's", detail: true},
	"whm_session":     {why: "This panel no longer holds the WHM login for this connection: it keeps it in memory only, and the panel restarted.", next: "Press Stop and remove the key, then connect with the WHM login again.", whole: true},
}

// ExplainMigration says what a failed migration step means. again is how
// the person tries again where the failure is shown ("press Try again").
func ExplainMigration(failed *hostaccounts.MigrationError, again string) MigrationExplanation {
	c, known := migrationCases[failed.Step]
	if !known {
		c = migrationCase{why: "A step on the old server failed.", next: "Open Technical details to see why", detail: true}
	}
	why := c.why
	if c.detail && failed.Detail != "" {
		why += " " + failed.Detail
	}
	technical := "step " + failed.Step
	if !c.detail && failed.Detail != "" {
		technical += ": " + failed.Detail
	}
	if failed.Output != "" {
		technical += "; the old server printed: " + failed.Output
	}
	next := c.next + ", then " + again + "."
	if c.whole {
		next = c.next
	}
	return MigrationExplanation{Why: why, Next: next, Technical: technical}
}

// tierCauses says in plain words why a site is not Native. access_control
// is left out: tierRefusal names access rules itself, and only when one is
// the reason (plan.TierAccess).
var tierCauses = map[string]string{
	"not_converted":        "lines OpenLiteSpeed does not act on that this server does not convert",
	"unknown":              "directives this panel does not know",
	"malformed":            "lines it cannot read",
	"unreadable_file":      "files it could not read",
	"oversize_file":        "a file over 1 MB",
	"irregular_file":       "an .htaccess that is not a plain file",
	"symlink_not_followed": "folders reached through links",
	"scan_truncated":       "more files than the check reads",
	"unreadable_dir":       "folders it could not read",
	"home_htaccess":        "an .htaccess in a folder above the website (the home folder, or for DirectAdmin domains/ or the domain's folder)",
}

// tierLinesShown is how many lines a refusal names before "and N more".
const tierLinesShown = 5

// tierRefusal explains a site that is not Native. Only an access rule this
// server cannot convert would leave a folder open on OpenLiteSpeed, so only
// then does the message say so, and the next step is the Compat tier. Any
// other cause names the lines to change on the old server; Technical
// details holds each refused line with its reason.
func tierRefusal(plan hostaccounts.MigrationPlan) *stepError {
	technical := clip("tier " + plan.Tier + "; causes " + strings.Join(plan.TierCauses, ",") + "; " + strings.Join(plan.TierRefusals, " | "))
	lines := strings.Join(plan.TierFix[:min(len(plan.TierFix), tierLinesShown)], ", ")
	if more := len(plan.TierFix) - tierLinesShown; more > 0 {
		lines += fmt.Sprintf(" and %d more", more)
	}
	if plan.TierAccess {
		why := "The site's .htaccess files have access rules this server cannot convert yet"
		if lines != "" {
			why += ": " + lines
		}
		return &stepError{
			why:       why + ". This server's web server, OpenLiteSpeed, ignores access rules in .htaccess, so the folder such a rule protects would open to everyone. Nothing was created here.",
			next:      "Leave this website on the old server for now: it needs the Compat tier (Apache with PHP-FPM), which this server does not offer yet. Technical details says why each rule cannot be converted.",
			technical: technical}
	}
	causes := []string{}
	for _, c := range plan.TierCauses {
		if text, ok := tierCauses[c]; ok {
			causes = append(causes, text)
		}
	}
	if len(causes) == 0 {
		causes = append(causes, "rules OpenLiteSpeed does not act on")
	}
	next := "Fix what the message names on the old server, then move the website again"
	if lines != "" {
		next = "On the old server, remove or change " + lines + " (Technical details says why for each), then move the website again"
	}
	return &stepError{
		why:       "The site's .htaccess files have " + strings.Join(causes, ", ") + ". Moving the website as it is would change what it does. Nothing was created here.",
		next:      next + ". If the website needs those lines, leave it on the old server for now: it needs the Compat tier (Apache with PHP-FPM), which this server does not offer yet.",
		technical: technical}
}

// oldPHPPath is DirectAdmin's /usr/local/phpXY, where a job finds a PHP of
// its own version.
var oldPHPPath = regexp.MustCompile(`/usr/local/php[0-9]{2}/`)

func (j *run) migrateSource(ctx context.Context) (string, *stepError) {
	m, mr := j.job.Migration, j.migration
	if m.Via == hostaccounts.ViaWHM {
		answers, err := mr.options.WHM.Answers(ctx, m.Source, m.SourceUser)
		if err != nil {
			return "", j.migrationFailure(err)
		}
		mr.cpanel = answers
	}
	plan, err := mr.options.Broker.PlanMigration(ctx, m.Source, hostaccounts.MigrationPlanInput{Username: m.SourceUser, Site: m.SourceSite, CPanel: mr.cpanel, TypedDatabase: mr.database, Reason: migrateReason}, j.actor)
	if err != nil {
		return "", j.migrationFailure(err)
	}
	if m.Via == hostaccounts.ViaServer {
		return j.serverSource(ctx, plan)
	}
	mr.plan = plan
	for _, u := range plan.Users {
		if u.Hash != "" {
			j.secrets = append(j.secrets, u.Hash)
		}
	}
	j.job.Domain, j.in.Domain = plan.Domain, plan.Domain
	m.Tier, m.PHPSource, m.WWW = plan.Tier, plan.PHPSource, plan.WWW && !strings.HasPrefix(plan.Domain, "www.")
	j.touch()
	if !validDomain(plan.Domain) || plan.Username != m.SourceUser {
		return "", &stepError{why: "The old server named a domain or account this server cannot take.", next: "Check the account on the old server.", technical: "domain " + clip(plan.Domain)}
	}
	if owner, taken := j.domainOwner(ctx); taken {
		return "", &stepError{why: plan.Domain + " already belongs to the hosting account " + owner + " on this server.", next: "Remove that website first, or move another one."}
	}
	if plan.Tier != "native" {
		return "", tierRefusal(plan)
	}
	if mr.renamed != nil {
		if failure := j.renamedTaken(ctx, mr.renamed, plan.Username); failure != nil {
			return "", failure
		}
	}
	// Each warning names its file and line and says what differs: a
	// header or error text not carried, a lower memory_limit, a .user.ini
	// this server's PHP does not read.
	for _, w := range plan.TierWarnings {
		j.note("Check before cutover: " + w)
	}
	for _, u := range plan.Users {
		if u.Hash == "" {
			return "", &stepError{why: u.Problem, next: "Give the database user " + u.Name + " a new password on the old server with the mysql_native_password method (the MySQL page of the old server's control panel does), update the site's configuration there, then move the website again.", technical: "user " + u.Name + " has no mysql_native_password hash"}
		}
	}
	php, exact := cpsource.PHPVersion(plan.PHPSource)
	// A DirectAdmin backup names no version at all, and a Plesk one not
	// always, which their plans say.
	if !exact && !(m.Via == hostaccounts.ViaArchive && plan.PHPSource == "") {
		j.note(fmt.Sprintf("The old server runs PHP %q; this server offers 7.4 to 8.4, so the copy runs PHP %s. Check the preview for errors.", clip(strings.TrimPrefix(plan.PHPSource, "PHP ")), php))
	}
	if failure := j.decidePHP(ctx, php); failure != nil {
		return "", failure
	}
	want := php
	php = mr.php
	// The plan as the website model: what it does not carry is a note.
	site := cpanelSite(plan, siteSource(m.Via), php, exact)
	for _, item := range site.NotCarried {
		j.note(item.Text)
	}
	for _, line := range plan.Cron {
		job := hostaccounts.CronJob{Schedule: line.Schedule, Command: line.Command}
		if hostaccounts.CronJobProblem(job) != "" {
			j.note("A scheduled job was not copied because this server's job rules refuse it (for example a % in the command). Add it again on the website's Cron jobs tab.")
			continue
		}
		if strings.Contains(line.Command, "/opt/cpanel/") || strings.Contains(line.Command, "/usr/local/cpanel/") || strings.Contains(line.Command, "/usr/local/bin/php") || strings.Contains(line.Command, "/opt/plesk/") || oldPHPPath.MatchString(line.Command) {
			j.note("A scheduled job calls a program path of the old server (such as /usr/local/bin/php, /usr/local/php82, /opt/plesk or /opt/cpanel). It was copied as it is; change the path on the website's Cron jobs tab.")
		}
		mr.cronJobs = append(mr.cronJobs, job)
	}
	m.Probes = probesOf(plan.Probes)
	m.ClientAddress = plan.ClientAddress
	m.Converted = slices.Clone(plan.Converted)
	converted := ""
	if len(plan.Converted) > 0 {
		converted = fmt.Sprintf(" %d .htaccess rule(s) are converted into the web server's config: %s.", len(plan.Converted), folderPaths(plan.Converted))
	}
	return fmt.Sprintf("Found %s: %d database(s), %d scheduled job(s), %s, .htaccess rules OpenLiteSpeed acts on.%s", plan.Domain, len(plan.Databases), len(plan.Cron), phpOfMove(plan.PHPSource, want, exact, php), converted+j.keepZone(ctx)), nil
}

// phpOfMove says which PHP the old site runs and which the copy runs, for
// the source step: one version beside the old server's name for it when
// they are the same, else both, so the copy's version (the nearest
// installed one, or the list's for a version off it) never reads as the
// old site's.
func phpOfMove(source, want string, exact bool, use string) string {
	// A CyberPanel or Plesk backup's source already reads "PHP 8.1".
	named := "PHP " + want
	if source != named {
		named += " (" + source + ")"
	}
	if exact && use == want {
		return named
	}
	old := named
	switch {
	case source == "":
		old = "an unnamed PHP version"
	case !exact:
		old = source
	}
	return old + " on the old site and PHP " + use + " on the copy"
}

func probesOf(in []hostaccounts.MigrationProbe) []migrateverify.Probe {
	out := []migrateverify.Probe{}
	for _, p := range in {
		if len(out) < migrateverify.MaxProbes {
			out = append(out, migrateverify.Probe{Path: p.Path, Kind: migrateverify.ProbeKind(p.Kind), Hosts: p.Hosts, Networks: slices.Clone(p.Networks), Realm: p.Realm})
		}
	}
	return out
}

// folderPaths names converted folders and what they became, for a step
// message.
func folderPaths(folders []hostaccounts.MigrationFolder) string {
	parts := make([]string, 0, len(folders))
	for _, f := range folders {
		parts = append(parts, f.Path+" ("+f.Rule+")")
	}
	return clip(strings.Join(parts, "; "))
}

// mailHostName says why a website cannot have the mail server's own name.
func mailHostName(domain string) string {
	return domain + " is the name of this server's mail server, where people sign in to webmail, so no website here can have it. Nothing was made."
}

func (j *run) migrateAccount(ctx context.Context) (string, *stepError) {
	a, err := j.runner.accounts.Create(ctx, hostaccounts.CreateInput{Username: j.job.Username, Domain: j.job.Domain, Reason: migrateReason}, j.actor)
	if err != nil {
		if errors.Is(err, hostaccounts.ErrMailHostName) {
			return "", &stepError{why: mailHostName(j.job.Domain), next: "Move another website, or leave this one where it is.", technical: j.technical(err)}
		}
		if errors.Is(err, hostaccounts.ErrConflict) {
			return "", &stepError{why: "This server already has an account named " + j.job.Username + " or one for " + j.job.Domain + ".", next: "Remove it first, or move another website.", technical: j.technical(err)}
		}
		if errors.Is(err, hostaccounts.ErrUnavailable) {
			return "", &stepError{why: "The Panel helper did not answer, so the panel cannot tell whether the account was made.", next: checkAccounts(j.job.Domain, j.again()), technical: j.technical(err)}
		}
		return "", j.brokerFailure(err)
	}
	j.accountID, j.revision = a.ID, a.Revision
	j.migration.home = a.Home
	on, failure := j.putOnPlan(ctx, a, j.migration.named)
	if failure != nil {
		return "", failure
	}
	if j.job.Migration.Via == hostaccounts.ViaServer {
		return "Created the hosting account " + a.Username + " for " + j.job.Domain + on + ".", nil
	}
	// CyberPanel has no account name, and Plesk's may hold what a name here
	// may not: the reader made this one.
	if j.migration.panel == hostaccounts.PanelCyberPanel || j.migration.panel == hostaccounts.PanelPlesk {
		return "Created the hosting account " + a.Username + on + ".", nil
	}
	return "Created the hosting account " + a.Username + on + ", the same name as on the old server.", nil
}

// migrationQuota is the old account's quota, or room for twice what it
// uses, within the broker's 64 MiB to 1 TiB.
func migrationQuota(used, limit int64) int {
	q := max(int64(quotaMiB), used*2+256)
	if limit > 0 {
		q = max(limit, used+256)
	}
	return int(min(max(q, 64), 1<<20))
}

// planQuota is the moved website's disk limit: the plan's when what the
// old website uses fits it with room to spare, below the soft limit the
// server keeps under it; else a larger one from migrationQuota, with the
// words that say why it is not the plan's. No plan: migrationQuota.
func planQuota(named *Plan, used, limit int64) (int, string) {
	quota := migrationQuota(used, limit)
	fits := func(disk int) bool { return used < int64(hostaccounts.SoftQuotaMiB(disk)) }
	switch {
	case named == nil:
		return quota, ""
	case int64(named.DiskMiB) >= used+256 && fits(named.DiskMiB):
		return named.DiskMiB, ""
	case !fits(quota):
		// The old server's limit has as little room as the plan's.
		quota = migrationQuota(used, 0)
	}
	return quota, fmt.Sprintf(" The old website uses %s, which the plan %s's %s does not hold with room to spare, so the website's disk limit is larger and it shows as different from its plan.", plans.SizeText(used), named.Name, plans.SizeText(named.DiskMiB))
}

// decidePHP settles the version the copy runs before anything is made:
// want when it is installed here; else what the person chose in the
// move's summary: install it in the php step (PHPInstall), or run the
// nearest installed version, with a note that keeps the gate closed until
// someone accepts it (PHPNearest).
func (j *run) decidePHP(ctx context.Context, want string) *stepError {
	mr := j.migration
	mr.php, mr.installPHP, mr.nearest = want, "", false
	status, err := mr.options.Broker.PHPStatus(ctx)
	if err != nil {
		return &stepError{why: "The Panel helper did not say which PHP versions are installed on this server, so nothing was made.", next: "Check that the Panel helper (sifruno-broker) is running, then move the website again.", technical: j.technical(err)}
	}
	if slices.Contains(status.Installed, want) {
		return nil
	}
	if j.job.Migration.PHPChoice != PHPNearest {
		mr.installPHP = want
		return nil
	}
	use := NearestPHP(want, status.Installed)
	if use == "" {
		return &stepError{why: "No PHP version is installed on this server, so the copy has none to run with. Nothing was made.", next: "Move the website again and choose to install PHP " + want + "."}
	}
	mr.php, mr.nearest = use, true
	j.note(fmt.Sprintf("The old site runs PHP %s, which is not installed here. As chosen before the move, the copy runs PHP %s, the nearest installed version, so the site may not work the same: check every page in the preview before cutover, or install PHP %s on the website's Settings page and change the site to it.", want, use, want))
	return nil
}

// migratePHP installs the site's PHP version through the broker when it
// is not installed and the person chose to keep it. Nothing else is made
// before it, so a failed install leaves nothing to undo.
func (j *run) migratePHP(ctx context.Context) (string, *stepError) {
	mr := j.migration
	if mr.installPHP == "" {
		if mr.nearest {
			j.skip(j.index(StepPHP), "Not installed: as chosen before the move, the copy runs PHP "+mr.php+", the nearest installed version.")
			return "", nil
		}
		return "PHP " + mr.php + " is already installed on this server.", nil
	}
	version := mr.installPHP
	res, err := mr.options.Broker.InstallPHP(ctx, hostaccounts.PHPInstallInput{Version: version, Reason: clip("Move " + j.job.Domain + ", which runs PHP " + version)}, j.actor)
	var failed *hostaccounts.PHPInstallError
	switch {
	case errors.As(err, &failed):
		return "", &stepError{why: "PHP " + version + " could not be installed on this server: its package manager (dnf) failed. Nothing was made.", next: "Open Technical details for dnf's own words, put the cause right (often the server cannot reach its package repositories), then move the website again; or move it again and choose to run the nearest installed PHP version.", technical: clip("dnf: " + failed.Detail)}
	case errors.Is(err, hostaccounts.ErrConflict):
		return "", &stepError{why: "Another PHP version is being installed on this server, and one install runs at a time. Nothing was made.", next: "Wait a few minutes, then move the website again.", technical: j.technical(err)}
	case err != nil:
		return "", &stepError{why: "The Panel helper did not install PHP " + version + ". Nothing was made.", next: "Check that the Panel helper (sifruno-broker) is running, then move the website again.", technical: j.technical(err)}
	}
	return "Installed PHP " + res.Version + " on this server through the Panel helper (LiteSpeed's lsphp" + strings.ReplaceAll(res.Version, ".", "") + " packages), so the site keeps its version.", nil
}

// phpGone is the web step's answer when the version the copy runs is not
// installed (any more): checked before the change, and the broker's own
// refusal reads the same.
func phpGone(version string, technical string) *stepError {
	return &stepError{why: "PHP " + version + " is not installed on this server, so the site was not put live.", next: "Move the website again and choose to install PHP " + version + " first: the move installs it before the site goes live.", technical: technical}
}

func (j *run) migrateWeb(ctx context.Context) (string, *stepError) {
	plan := j.migration.plan
	quota, about := planQuota(j.migration.named, plan.DiskUsedMiB, plan.DiskLimitMiB)
	// Checked again: someone may have removed the version since the
	// summary or the php step, and the site must not go live without it.
	status, err := j.migration.options.Broker.PHPStatus(ctx)
	if err != nil {
		return "", j.brokerFailure(err)
	}
	if !slices.Contains(status.Installed, j.migration.php) {
		return "", phpGone(j.migration.php, "installed: "+strings.Join(status.Installed, ", "))
	}
	res, err := j.runner.accounts.SetWeb(ctx, j.accountID, hostaccounts.WebInput{PHPVersion: j.migration.php, QuotaMiB: quota, ExpectedRevision: j.revision, Reason: migrateReason}, j.actor)
	if err != nil {
		if errors.Is(err, hostaccounts.ErrPHPMissing) {
			return "", phpGone(j.migration.php, j.technical(err))
		}
		if errors.Is(err, hostaccounts.ErrWebRejected) {
			return "", &stepError{why: "The web server's configuration test failed with the new site, so the server kept its old configuration.", next: checkWebServer + ", then move the website again.", technical: j.technical(err)}
		}
		return "", j.brokerFailure(err)
	}
	j.revision = res.Account.Revision
	return fmt.Sprintf("The site is on this server with PHP %s and %s of disk.%s%s Visitors still reach the old server: DNS has not changed.", j.migration.php, plans.SizeText(quota), about, j.keepWWW(ctx)), nil
}

// keepWWW adds www.<domain> to the moved website's Domains, as an Alias,
// when the old site answered for it (Migration.WWW, never for a domain
// that is itself a www. name), and says so for the web step's message.
// OpenLiteSpeed serves the www. name from the site's own vhost, and
// cutover names its DNS record, but a certificate this server gets names
// only the website's domain and its aliases. The site is live with PHP
// first: the broker changes domains of a live site only. A refusal does
// not stop the move; a note keeps the gate closed until a person adds it
// or accepts that it is missing.
func (j *run) keepWWW(ctx context.Context) string {
	if !j.job.Migration.WWW {
		return ""
	}
	www := "www." + j.job.Domain
	res, err := j.migration.options.Broker.SetSiteDomains(ctx, j.accountID, hostaccounts.SiteDomainsInput{Aliases: []string{www}, Redirects: []hostaccounts.SiteRedirect{}, ExpectedRevision: j.revision, Reason: migrateReason}, j.actor)
	if err != nil {
		// The broker may have changed the account after the panel stopped
		// waiting, which moves its revision.
		j.refreshRevision(ctx)
		j.activity(j.actor, clip(www+" was not added to the website's Domains ("+j.technical(err)+")."))
		j.note(www + " was not added to the website's Domains, so the certificate this server gets for the website will not name it and https://" + www + " would show a warning. Add it on the website's Domains and SSL tab before cutover.")
		return ""
	}
	j.revision = res.Account.Revision
	return " It answers for " + www + " too."
}

func (j *run) migrateFiles(ctx context.Context) (string, *stepError) {
	res, err := j.migration.options.Broker.MigrateFiles(ctx, j.accountID, hostaccounts.MigrateFilesInput{Migration: j.job.Migration.Source, ExpectedRevision: j.revision, CPanel: j.migration.cpanel, Reason: migrateReason}, j.actor)
	if err != nil {
		return "", j.migrationFailure(err)
	}
	// Protected folders going live raised the account's revision. Zero is
	// no revision: a broker from before it answered one.
	if res.Revision != 0 {
		j.revision = res.Revision
	}
	j.migration.wordpress = res.WordPress
	j.job.Migration.WordPress = res.WordPress
	protected := ""
	// The copy's conversion is the one in force; it replaces the plan's.
	if res.Probes != nil {
		j.job.Migration.Probes = probesOf(res.Probes)
		j.job.Migration.Converted = slices.Clone(res.Folders)
	}
	if len(res.Folders) > 0 {
		protected = " The converted .htaccess rules went into the web server's config before the files did: " + folderPaths(res.Folders) + "."
	}
	if j.job.Migration.Via == hostaccounts.ViaServer && j.migration.plan.Site != nil {
		return serverFilesMessage(j.migration.plan, res, protected), nil
	}
	if res.WordPress {
		return "Copied the home folder with public_html. It is a WordPress site." + protected, nil
	}
	return "Copied the home folder with public_html. Mail, logs and the old server's settings stayed there." + protected, nil
}

func (j *run) migrateDatabases(ctx context.Context) (string, *stepError) {
	plan, m := j.migration.plan, j.job.Migration
	if len(plan.Databases) == 0 {
		j.skip(j.index(StepDatabase), "The account has no databases.")
		return "", nil
	}
	dbs := j.runner.databases
	owner := j.job.Username
	for _, d := range plan.Databases {
		err := dbs.CreateDatabaseStrict(ctx, owner, d.Name)
		if err == nil || errors.Is(err, dbhost.ErrNotRegistered) {
			j.migration.madeDBs = append(j.migration.madeDBs, d.Name)
			m.Databases = append(m.Databases, d.Name)
		}
		if err != nil {
			return "", j.createFailure(d.Name, err)
		}
	}
	for _, u := range plan.Users {
		err := j.migration.options.Databases.CreateUserWithHashStrict(ctx, owner, u.Name, u.Hash)
		if err == nil || errors.Is(err, dbhost.ErrNotRegistered) {
			j.migration.madeUsers = append(j.migration.madeUsers, u.Name)
			m.DatabaseUsers = append(m.DatabaseUsers, u.Name)
		}
		if err != nil {
			return "", j.createFailure(u.Name, err)
		}
		for _, g := range u.Grants {
			if err = dbs.SetPrivileges(ctx, owner, u.Name, g.Database, g.Privileges); err != nil {
				return "", j.databaseFailure(err)
			}
		}
	}
	j.touch()
	for _, d := range plan.Databases {
		res, err := j.migration.options.Broker.MigrateDatabase(ctx, j.accountID, hostaccounts.MigrateDatabaseInput{Migration: m.Source, Database: d.Name, ExpectedRevision: j.revision, CPanel: j.migration.cpanel, TypedDatabase: j.migration.database, Reason: migrateReason}, j.actor)
		if err != nil {
			return "", j.migrationFailure(err)
		}
		for _, t := range res.Tables {
			j.migration.dbTables++
			if t.Copy > 0 {
				j.migration.dbRows += t.Copy
			}
			if t.Source != t.Copy {
				j.migration.dbDiffers++
				if len(m.Tables) < maxDifferences {
					m.Tables = append(m.Tables, TableDifference{Database: d.Name, Table: clip(t.Table), Source: t.Source, Copy: t.Copy})
				}
			}
		}
	}
	if m.Via == hostaccounts.ViaServer {
		if j.migration.dbDiffers > 0 {
			j.note(fmt.Sprintf("%d table(s) have a different number of rows on the old server than in the copy. The old site may have changed during the copy; check them.", j.migration.dbDiffers))
		}
		if text := j.serverDatabasesMessage(); text != "" {
			return text, nil
		}
	}
	if m.Via == hostaccounts.ViaArchive {
		// A backup file has no live database to count against. Plesk's
		// holds no password that can be read: only the user its
		// wp-config.php names comes along.
		passwords, users := " with the same passwords", " with the same names and users (same passwords)"
		if j.migration.panel == hostaccounts.PanelPlesk {
			passwords, users = "", " with the same names"
		}
		if w := j.migration.renamed; w != nil {
			named := w.Source + " is " + w.Database + " here, with its user " + w.User + ", and wp-config.php names them."
			if w.Source == w.Database {
				named = w.Database + " keeps its name; its user is " + w.User + " here, and wp-config.php names them."
			}
			return clip(fmt.Sprintf("Loaded %d database(s) from the backup file%s: %d tables, %d rows. %s", len(plan.Databases), passwords, j.migration.dbTables, j.migration.dbRows, named)), nil
		}
		return fmt.Sprintf("Loaded %d database(s) from the backup file%s: %d tables, %d rows.", len(plan.Databases), users, j.migration.dbTables, j.migration.dbRows), nil
	}
	if j.migration.dbDiffers > 0 {
		j.note(fmt.Sprintf("%d table(s) have a different number of rows on the old server than in the copy. The old site may have changed during the copy; check them.", j.migration.dbDiffers))
		return fmt.Sprintf("Copied %d database(s) with the same names and users (same passwords), %d tables; %d table(s) differ in rows.", len(plan.Databases), j.migration.dbTables, j.migration.dbDiffers), nil
	}
	return fmt.Sprintf("Copied %d database(s) with the same names and users (same passwords): %d tables, %d rows, every table's rows match.", len(plan.Databases), j.migration.dbTables, j.migration.dbRows), nil
}

func (j *run) migrateCron(ctx context.Context) (string, *stepError) {
	moved := j.job.Migration.Via == hostaccounts.ViaServer && j.serverCron()
	jobs := j.migration.cronJobs
	if len(jobs) == 0 {
		j.skip(j.index(StepCron), "No cron jobs to copy.")
		return "", nil
	}
	res, err := j.migration.options.Broker.SetCron(ctx, j.accountID, hostaccounts.CronInput{Jobs: jobs, ExpectedRevision: j.revision, Reason: migrateReason}, j.actor)
	if err != nil {
		return "", j.brokerFailure(err)
	}
	j.revision = res.Account.Revision
	if moved {
		return clip(fmt.Sprintf("Copied %d scheduled job(s) of %s's crontab; they run as the site's user on this server's clock, and where they named %s they now name %s.", len(jobs), j.job.Migration.SourceUser, j.migration.plan.Site.DocRoot, j.migration.home+"/public_html")), nil
	}
	return fmt.Sprintf("Copied %d scheduled job(s); they run as the site's user on this server's clock.", len(jobs)), nil
}

// migrateCertificate copies the old site's certificate, so the moved site
// answers https here before its DNS changes. It never fails the move: a
// certificate the broker does not copy, or a step that fails, ends the step
// skipped with the reason, the site on temporary https (certificateSkipped),
// and the renewal loop gets a certificate once the domain points here. For a WHM move the
// certificate, with its key, is fetched through WHM for this step alone and
// sent with no other request.
func (j *run) migrateCertificate(ctx context.Context) (string, *stepError) {
	i := j.index(StepSSL)
	m, mr := j.job.Migration, j.migration
	answers := mr.cpanel
	if m.Via == hostaccounts.ViaWHM {
		ssl, err := mr.options.WHM.Certificate(ctx, m.Source, j.job.Domain)
		if err != nil {
			j.certificateSkipped(ctx, i, hostaccounts.MigrateCertificateResult{}, err)
			return "", nil
		}
		defer clear(ssl)
		withSSL := *mr.cpanel
		withSSL.SSL = ssl
		answers = &withSSL
	}
	res, err := mr.options.Broker.MigrateCertificate(ctx, j.accountID, hostaccounts.MigrateCertificateInput{Migration: m.Source, ExpectedRevision: j.revision, CPanel: answers, Reason: migrateReason}, j.actor)
	if err != nil {
		// The broker may have installed it after the panel stopped
		// waiting, which moves the account's revision.
		j.refreshRevision(ctx)
		j.certificateSkipped(ctx, i, res, err)
		return "", nil
	}
	j.revision = res.Revision
	if !res.Copied {
		j.certificateSkipped(ctx, i, res, nil)
		return "", nil
	}
	until := time.Unix(res.Certificate.NotAfter, 0).UTC()
	m.Certificate = &MigrationCertificate{Copied: true, NotAfter: until.Format(time.RFC3339), Issuer: clip(res.Issuer)}
	renewal := " The panel replaces it with a Let's Encrypt certificate before then, once the domain points here."
	if certs := j.runner.certificates; certs != nil {
		certs.Copied(j.accountID, j.job.Domain, until)
	} else {
		renewal = " Certificates are not set up on this server, so it is not renewed here."
	}
	issuer := ""
	if res.Issuer != "" {
		issuer = ", issued by " + res.Issuer
	}
	return clip("Copied the old server's certificate for " + j.job.Domain + issuer + ", valid until " + until.Format(time.DateOnly) + ": the site answers https on this server already." + renewal), nil
}

// What https does for a moved site left without a certificate. The record's
// why ends with one of the two, and the panel looks for them
// (certificateNote in web/src/lib/migration-record.ts): a record from before
// temporary https has neither.
const (
	overTemporaryHTTPS = " https works on this server with a temporary certificate that browsers warn about."
	overPlainHTTP      = " Until the real certificate is installed, the website uses http."
)

// certificateSkipped ends the certificate step without one. It asks the
// broker to answer https for the site with the server's self-signed
// certificate meanwhile, so visitors and proxies that use https still reach
// it when the domain moves, and says why none was copied, what https does
// now and when the real certificate comes. Where the broker does not do
// that, the site stays on http and the words say so. A failure's technical
// words go to the activity log only.
func (j *run) certificateSkipped(ctx context.Context, i int, res hostaccounts.MigrateCertificateResult, err error) {
	var why string
	switch {
	case err != nil:
		f := j.migrationFailure(err)
		why = "The old server's certificate was not copied: " + f.why
		if f.technical != "" {
			j.activity(j.actor, "The old site's certificate was not copied ("+f.technical+").")
		}
	case res.Refused == "no_certificate" && res.Detail != "":
		why = res.Detail
	default:
		why = strings.TrimSpace("The old server's certificate was not copied. " + res.Detail)
	}
	next := " The site uses http on this server until " + j.job.Domain + " points here; then the panel gets it a certificate by itself."
	if j.runner.certificates == nil {
		next = " The site uses http on this server: certificates are not set up here."
	}
	// What the Cutover step repeats after why.
	state := overPlainHTTP
	if _, err := j.migration.options.Broker.SetTemporaryHTTPS(ctx, j.accountID, hostaccounts.TemporaryHTTPSInput{ExpectedRevision: j.revision, Reason: migrateReason}, j.actor); err != nil {
		j.activity(j.actor, "Temporary https was not turned on ("+scrub(err.Error())+").")
	} else {
		state = overTemporaryHTTPS
		next = state + " The real one comes by itself after " + j.job.Domain + " points here."
		if j.runner.certificates == nil {
			next = state + " No real one replaces it, because certificates are not set up here."
		}
	}
	// The reason is cut, never the sentence about https.
	why = cutTo(why, technicalLimit-len(state))
	j.job.Migration.Certificate = &MigrationCertificate{Why: why + state}
	j.skip(i, clip(why+next))
}

// verifyStep compares the copy with the old site. It never undoes the
// copy: a red line is for a person to fix or accept.
func (j *run) verifyStep(ctx context.Context) {
	i := j.index(StepVerify)
	j.begin(i)
	summary := j.runner.runVerify(ctx, j.job)
	j.job.Migration.Verify = &summary
	state, message := StepDone, summary.Verdict
	if !summary.Ran {
		state = StepFailed
	}
	j.job.Migration.Gate = gateFor(j.job.Migration)
	j.end(i, state, message)
}

// runVerify runs one comparison: the old site by its domain, the copy on
// this server with the same Host header (curl --resolve), the closed URLs
// the .htaccess scan found, the folders open to some addresses only with
// the address each site sees verify come from, and WordPress's login and
// admin pages.
func (r *Runner) runVerify(ctx context.Context, job Job) VerifySummary {
	o := r.migrationOptions()
	ctx, cancel := context.WithTimeout(ctx, verifyLimit)
	defer cancel()
	// A copy that answers https with the old site's own certificate is
	// compared over https on both sides, the copy through this server's
	// port 443: its "Always use HTTPS" sends plain http there, which the
	// old site may not do, and the certificate is checked on the way.
	scheme, connect := "http://", o.Connect
	if c := job.Migration.Certificate; c != nil && c.Copied {
		if host, _, err := net.SplitHostPort(o.Connect); err == nil {
			scheme, connect = "https://", net.JoinHostPort(host, "443")
		}
	}
	opts := migrateverify.Options{Old: scheme + job.Domain, New: scheme + job.Domain, NewConnect: connect, Probes: job.Migration.Probes,
		OldClient: job.Migration.ClientAddress, NewClient: copyClient(connect)}
	if job.Migration.WordPress {
		opts.Paths = []string{"/wp-login.php", "/wp-admin/"}
	}
	report, err := o.Verify(ctx, opts)
	now := timestamp(time.Now())
	if err != nil {
		return VerifySummary{Verdict: "The comparison could not run: " + scrub(err.Error()), Problems: []string{}, Lines: []string{}, FinishedAt: now,
			Why:  "The comparison could not load the old site or the copy, so nothing was checked.",
			Next: "Check that " + job.Domain + " still points at the old server and that the web server runs on this server, then press Compare again."}
	}
	s := VerifySummary{Ran: true, CutoverAllowed: report.CutoverAllowed, Verdict: report.Verdict, PagesCompared: report.Counts.PagesCompared, PagesPass: report.Counts.PagesPass,
		PagesWarn: report.Counts.PagesWarn, PagesFail: report.Counts.PagesFail, ProbesPass: report.Counts.ProbesPass, ProbesFail: report.Counts.ProbesFail,
		PagesTimedOut: report.Counts.PagesTimedOut, ProbesTimedOut: report.Counts.ProbesTimedOut, Problems: []string{}, Lines: []string{}, FinishedAt: now}
	// Critical ones first, as in the lines.
	for _, critical := range []bool{true, false} {
		for _, p := range report.Probes {
			if p.Result == migrateverify.Fail && p.Critical == critical && p.Message != "" && len(s.Problems) < maxVerifyLines {
				s.Problems = append(s.Problems, scrub(p.Message))
			}
		}
	}
	if !report.CutoverAllowed {
		// Counts.Warnings holds the page warnings and the report's own (a
		// home page verify does not follow, a page limit reached).
		late := s.PagesTimedOut + s.ProbesTimedOut
		slow := fmt.Sprintf("%d page(s) or closed URL(s) did not answer within %d seconds, on the old site or here, so they were not compared.", late, int(migrateverify.RequestTimeout.Seconds()))
		s.Why = fmt.Sprintf("The copy is not the same as the old site yet: %d page(s) differ, %d to check, %d closed URL(s) answer differently. The old site may have changed during the copy, or part of it did not move.", s.PagesFail-s.PagesTimedOut, report.Counts.Warnings, s.ProbesFail-s.ProbesTimedOut)
		s.Next = "Check each line below and fix it on this server or on the old site, then press Compare again. If a difference is expected, accept the red lines with a reason."
		switch {
		case late > 0 && late == s.PagesFail+s.ProbesFail && report.Counts.Warnings == 0:
			// Nothing is known to differ: a page is often slow the first time
			// after a move, when PHP starts for it.
			s.Why = slow + " No difference was found in the others."
			s.Next = "Press Compare again: the first answers after a move are often the slowest. If the same lines stay, open those pages on both sites to see why they are slow."
		case late > 0:
			s.Why += " " + slow
		}
		// The comparison followed the old home page to https, where a copy on
		// temporary https fails the certificate check, as it should: say that
		// this is why, since comparing again would not change it.
		if c := job.Migration.Certificate; c != nil && !c.Copied && strings.HasSuffix(c.Why, overTemporaryHTTPS) && strings.HasPrefix(report.FollowedOrigin, "https://") {
			s.Why = "The old website sends its visitors to https. This server answers https for the copy with a temporary certificate, which the comparison does not trust, so the pages there could not be compared."
			s.Next = "See the copy before DNS changes through your computer's hosts file, accepting the browser's warning, and check its pages yourself. Then accept the red lines with a reason."
		}
	}
	text := strings.Split(report.Text(), "\n")
	// Where the comparison ran heads the lines when the old home page's
	// redirect moved it from the domain to its www name or to https.
	for _, line := range text {
		if strings.HasPrefix(line, "Compared at: ") {
			s.Lines = append(s.Lines, scrubLine(line))
		}
	}
	for _, line := range text {
		if strings.HasPrefix(line, "CRITICAL ") || strings.HasPrefix(line, "FAIL ") || strings.HasPrefix(line, "WARN ") || strings.HasPrefix(line, "PASS closed URL ") {
			if len(s.Lines) < maxVerifyLines {
				s.Lines = append(s.Lines, scrubLine(line))
			}
		}
	}
	return s
}

// copyClient is the address the copy sees verify come from. Verify
// connects to the copy over loopback (Connect, 127.0.0.1:80 on the server
// itself), and the kernel gives such a connection the loopback address as
// its source. Any other Connect leaves it unknown, so verify fails the
// folders open to some addresses only instead of guessing.
func copyClient(connect string) string {
	host, _, err := net.SplitHostPort(connect)
	if err == nil && (host == "127.0.0.1" || host == "::1") {
		return host
	}
	return ""
}

// gateFor opens the gate only when verify ran green and nothing is left
// to check; an acceptance or a cutover stays as it is.
func gateFor(m *Migration) string {
	if m.Gate == GateAccepted || m.Gate == GateReady {
		return m.Gate
	}
	if m.Verify != nil && m.Verify.Ran && m.Verify.CutoverAllowed && len(m.Notes) == 0 && len(m.Tables) == 0 {
		return GateOpen
	}
	return GateClosed
}

// What a move's record says of the steps the panel was in, or had not
// reached, when it stopped after the copy had ended.
const (
	restartVerdict    = "The comparison did not finish: the panel restarted first."
	restartVerifyWhy  = "The panel stopped before the comparison ended, so the copy has not been compared with the old site."
	restartVerifyNext = "Press Compare again."
	restartKey        = "The panel restarted before it ended the migration, so the key was not removed. The Panel helper ends the migration 24 hours after you connected and removes the line then, or lists it for you to remove."
	restartArchive    = "The panel restarted before it deleted the uploaded backup file. The Panel helper deletes it 24 hours after the upload."
	restartStep       = "The panel restarted before this step finished."
)

// closedAfterRestart closes what a move left open when the panel stopped
// after the copy had ended. A move saves "succeeded" or "failed" first and
// only then compares the copy and removes its key, and Compare again marks
// its comparison as running; a panel that stops in between leaves a step
// running or pending, or a comparison running, in a job whose own state is
// final. Nothing runs those after a restart, so they are closed here as
// not done, with what to do. The job's state, result and error stay as
// they are: the copy is where it was. It reports whether it changed the
// job.
func closedAfterRestart(j Job, now string) (Job, bool) {
	if j.Migration == nil || j.State == StateRunning {
		return j, false
	}
	open := j.Migration.Verify != nil && j.Migration.Verify.Running
	for _, s := range j.Steps {
		open = open || s.State == StepRunning || s.State == StepPending
	}
	if !open {
		return j, false
	}
	j = j.clone()
	m := j.Migration
	// stopped is set when the restart cut a comparison short: the move's
	// own, or one a person asked for with Compare again.
	stopped := m.Verify != nil && m.Verify.Running
	for i := range j.Steps {
		s := &j.Steps[i]
		if s.State != StepRunning && s.State != StepPending {
			continue
		}
		switch s.Name {
		case StepVerify:
			s.Message = restartVerdict
			stopped = true
		case StepKey:
			s.Message = restartArchive
			if m.Via != hostaccounts.ViaArchive {
				// The same line removeKey gives when the key stays.
				s.Message = restartKey + " Remove the line ending in sifruno-migration-" + m.Source + " from /root/.ssh/authorized_keys on " + m.SourceHost + "."
			}
		default:
			s.Message = restartStep
		}
		s.State, s.FinishedAt = StepFailed, now
	}
	if stopped {
		m.Verify = &VerifySummary{Verdict: restartVerdict, Problems: []string{}, Lines: []string{}, FinishedAt: now, Why: restartVerifyWhy, Next: restartVerifyNext}
		m.Gate = gateFor(m)
	}
	j.UpdatedAt = now
	return j, true
}

// removeKey ends the migration at the broker: the key leaves the old
// server and this one, after a success or a failure alike.
func (j *run) removeKey() {
	i := j.index(StepKey)
	j.begin(i)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	m := j.job.Migration
	// Only a removal the old server proved is reported as one; anything
	// else names the line to remove and the server.
	manual := "Remove the line ending in sifruno-migration-" + m.Source + " from /root/.ssh/authorized_keys on " + m.SourceHost + "."
	// SSH removes the key and proves it; for a WHM move, WHM's API deletes
	// its file, and removes the line when SSH could not.
	res, err := j.migration.options.WHM.Finish(ctx, m.Source, j.migration.options.Broker, hostaccounts.MigrationFinishInput{Reason: migrateReason}, j.actor)
	var message string
	switch {
	case m.Via == hostaccounts.ViaArchive && err == nil && res.RemovedFromSource:
		m.KeyRemoved = true
		message = "Deleted the uploaded backup file from this server."
		j.end(i, StepDone, message)
	case m.Via == hostaccounts.ViaArchive:
		// No server holds a key; only the file is left, and it expires.
		message = "The uploaded backup file could not be deleted yet; the Panel helper deletes it 24 hours after the upload."
		j.end(i, StepFailed, message)
	case errors.Is(err, hostaccounts.ErrNotFound):
		message = "The Panel helper no longer knows this migration, so the panel cannot tell whether the old server still has its key line. " + manual
		j.end(i, StepFailed, message)
	case err != nil:
		message = "The Panel helper did not answer, so the key was not removed. It ends the migration 24 hours after you connected and removes the line then, or lists it for you to remove. " + manual
		j.end(i, StepFailed, message+" "+j.technical(err))
	case res.RemovedFromSource:
		m.KeyRemoved = true
		message = "The old server no longer accepts the move key, and this server deleted it."
		if res.Detail != "" {
			// It says how the key went: proved over SSH, or through WHM.
			message = clip(res.Detail + " This server deleted its own copy of the key.")
		}
		j.end(i, StepDone, message)
	default:
		message = "This server deleted the move key, but the old server did not show it gone. " + clip(res.Detail)
		if !strings.Contains(res.Detail, "sifruno-migration-"+m.Source) {
			message += " " + manual
		}
		j.end(i, StepFailed, message)
	}
	j.activity(j.actor, message)
}

func (j *run) activity(actor, what string) {
	addActivity(j.job.Migration, actor, what)
	j.touch()
}

func addActivity(m *Migration, actor, what string) {
	if len(m.Activity) >= maxActivity {
		m.Activity = append(m.Activity[:1], m.Activity[2:]...)
	}
	m.Activity = append(m.Activity, Activity{At: timestamp(time.Now()), Actor: actor, What: clip(what)})
}

// undoMigration drops the databases and users the job made, newest first;
// the hosting account goes in undo.
func (j *run) undoMigration(ctx context.Context) (left, notes []string) {
	mr := j.migration
	owner := j.job.Username
	for k := len(mr.madeUsers) - 1; k >= 0; k-- {
		if err := j.runner.databases.DropUser(ctx, owner, mr.madeUsers[k]); err != nil {
			left = append(left, "the database user "+mr.madeUsers[k])
			notes = append(notes, "undo database user: "+j.technical(err))
		}
	}
	for k := len(mr.madeDBs) - 1; k >= 0; k-- {
		if err := j.runner.databases.DropDatabase(ctx, owner, mr.madeDBs[k]); err != nil {
			left = append(left, "the database "+mr.madeDBs[k])
			notes = append(notes, "undo database: "+j.technical(err))
		}
	}
	if i := j.index(StepDatabase); i >= 0 && j.job.Steps[i].State == StepDone {
		j.job.Steps[i].State, j.job.Steps[i].Message = StepUndone, "Removed after a later step failed."
		if len(left) > 0 {
			j.job.Steps[i].State, j.job.Steps[i].Message = StepDone, "Could not be removed after a later step failed."
		}
	}
	for _, name := range []string{StepFiles, StepCron} {
		if i := j.index(name); i >= 0 && j.job.Steps[i].State == StepDone {
			j.job.Steps[i].State, j.job.Steps[i].Message = StepUndone, "Removed with the hosting account after a later step failed."
		}
	}
	return left, notes
}

// VerifyMigration runs the comparison again, in the background.
func (r *Runner) VerifyMigration(ctx context.Context, id, actor string) (Job, error) {
	job, err := r.changeMigration(id, actor, func(job *Job) error {
		m := job.Migration
		if m.Verify != nil && m.Verify.Running {
			return refuse(ErrConflict, "The comparison is running already. Wait for it to finish.")
		}
		if m.Gate == GateReady {
			return refuse(ErrConflict, "This website is marked ready; DNS may point here already, so the old site cannot be compared any more.")
		}
		m.Verify = &VerifySummary{Running: true, Problems: []string{}, Lines: []string{}}
		addActivity(m, actor, "Asked to compare the copy with the old site again.")
		return nil
	})
	if err != nil {
		return Job{}, err
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		summary := r.runVerify(context.WithoutCancel(ctx), job)
		// The move's run had ended before this comparison was asked for,
		// so the record is changed in one step (see changeMigration). A
		// job the store no longer holds is left alone.
		_, _ = r.store.update(id, func(latest *Job) error {
			if latest.Migration == nil {
				return errNoJob
			}
			latest.Migration.Verify = &summary
			latest.Migration.Gate = gateFor(latest.Migration)
			addActivity(latest.Migration, actor, "The comparison finished: "+summary.Verdict)
			latest.UpdatedAt = timestamp(time.Now())
			return nil
		})
	}()
	return job, nil
}

// AcceptMigration records that a person accepts the red lines and opens
// the gate, with the reason in the activity log.
func (r *Runner) AcceptMigration(ctx context.Context, id, reason, actor string) (Job, error) {
	reason = strings.TrimSpace(reason)
	return r.changeMigration(id, actor, func(job *Job) error {
		m := job.Migration
		switch {
		case !validText(reason, 500):
			return refuse(ErrInvalid, "Write why you accept the red lines, in 1 to 500 characters.")
		case m.Verify == nil || m.Verify.Running:
			return refuse(ErrConflict, "Wait for the comparison to finish first.")
		case !m.Verify.Ran:
			return refuse(ErrConflict, "The comparison did not run, so there is nothing to accept yet. Compare again.")
		case m.Gate != GateClosed:
			return refuse(ErrConflict, "Nothing is waiting for acceptance: the gate is %s.", m.Gate)
		}
		now := timestamp(time.Now())
		m.Accepted = &Acceptance{Actor: actor, At: now, Reason: clip(reason)}
		m.Gate = GateAccepted
		addActivity(m, actor, "Accepted the red lines and opened the cutover gate: "+reason)
		job.UpdatedAt = now
		return nil
	})
}

// ReadyMigration is v1's cutover: the site is marked ready and the job
// names the DNS records to point here. Nothing changes in DNS or mail.
func (r *Runner) ReadyMigration(ctx context.Context, id, actor string) (Job, error) {
	return r.changeMigration(id, actor, func(job *Job) error {
		m := job.Migration
		// A comparison that is running decides the gate when it ends, and
		// a gate marked ready stays ready whatever that comparison finds.
		if m.Verify != nil && m.Verify.Running {
			return refuse(ErrConflict, "The comparison is running, so the website was not marked ready: what it finds decides whether the cutover gate stays open. Wait for it to finish, then mark the website ready.")
		}
		if m.Gate != GateOpen && m.Gate != GateAccepted {
			return refuse(ErrConflict, "The cutover gate is %s. Fix what the comparison found and compare again, or accept the red lines with a reason.", m.Gate)
		}
		if ip := net.ParseIP(m.Address); ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
			return refuse(ErrUnavailable, "This server's public address is not set, so the panel cannot name the DNS records. Start the panel with --dns-ip set to it, then mark the website ready again.")
		}
		m.Gate = GateReady
		// www.<domain> only when the old site answered for it, and never
		// www.www.<domain>.
		m.DNS = []DNSRecord{{Name: job.Domain, Type: dnsType(m.Address), Value: m.Address}}
		names := job.Domain
		if m.WWW && !strings.HasPrefix(job.Domain, "www.") {
			m.DNS = append(m.DNS, DNSRecord{Name: "www." + job.Domain, Type: dnsType(m.Address), Value: m.Address})
			names += " and www." + job.Domain
		}
		addActivity(m, actor, "Marked the website ready for cutover. Point "+names+" at "+m.Address+" after checking where the domain's MX record points, so that email keeps arriving.")
		job.UpdatedAt = timestamp(time.Now())
		return nil
	})
}

func dnsType(address string) string {
	if strings.Contains(address, ":") {
		return "AAAA"
	}
	return "A"
}

// Who writes a move's record, and when.
//
// The move's run (executeMigration) keeps its own copy of the job and
// saves the whole copy at every step (run.touch, Runner.save), from
// StartMigration until it ends. It owns the steps, State, Error, Result,
// Domain and Username, and in Migration what it learns and decides: the
// plan's facts, Databases, DatabaseUsers, Tables, Notes, Converted,
// Probes, Certificate, ClientAddress, KeyRemoved, its own comparison in
// Verify, the Gate that comparison opens or keeps closed (gateFor), and
// its rows in Activity. It saves "succeeded" before its last two steps,
// the comparison and the key's removal, so a record that reads succeeded
// can still have a live run behind it.
//
// A person's actions (Compare again, Accept, Mark ready) own, but only
// once the run has ended: Verify while Compare again runs and when it
// ends, Gate when they accept or mark ready, Accepted, DNS, their rows in
// Activity, and UpdatedAt. While the run is live they are refused, since
// its next save would write its older copy over them. After it has ended,
// each reads, checks and changes the stored record in one step under the
// store's lock (Store.update), so two of them, or one of them and a site
// delete, never drop each other's change.
//
// A site delete (remove.go) owns RemovedAt and DeleteRevision at any time;
// the run's save keeps them (Store.putRun).

// changeMigration applies change to the stored record of the move id once
// the move has copied the website and its run has ended, in one step under
// the store's lock. change's error is the answer, and nothing is changed.
func (r *Runner) changeMigration(id, actor string, change func(*Job) error) (Job, error) {
	if r.migrationOptions() == nil {
		return Job{}, refuse(ErrUnavailable, "Moving websites is not set up on this server.")
	}
	if !ValidID(id) || !validText(actor, 120) {
		return Job{}, refuse(ErrInvalid, "That migration was not found.")
	}
	// Asked before the record is read: once the run has ended it writes
	// the record no more, so the read below sees its last save.
	if r.live(id) {
		return Job{}, refuse(ErrConflict, "The move is still running its own steps, so nothing was changed: it compares the copy itself, and it writes this record until its last step has ended. Wait until every step has ended, then try again.")
	}
	job, err := r.store.update(id, func(job *Job) error {
		if job.Kind != KindMigration || job.Migration == nil {
			return errNoJob
		}
		if job.State != StateSucceeded || job.RemovedAt != "" {
			return refuse(ErrConflict, "This migration did not finish its copy, or its website was removed.")
		}
		return change(job)
	})
	if errors.Is(err, errNoJob) {
		return Job{}, refuse(ErrNotFound, "That migration was not found. The panel keeps the newest 50 jobs.")
	}
	return job, err
}
