package wizard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"sifruno/internal/acme"
	"sifruno/internal/cpsource"
	"sifruno/internal/dbhost"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/migrateverify"
	"sifruno/internal/whmsource"
	"sifruno/internal/whmsource/whmtest"
)

const testHash = "*0A0A0A0A0A0A0A0A0A0A0A0A0A0A0A0A0A0A0A0A"

var sourceID = strings.Repeat("c", 32)

// fakeMigrationBroker is the broker's migration surface with a cPanel
// account behind it.
type fakeMigrationBroker struct {
	mu       sync.Mutex
	order    *journal
	plan     hostaccounts.MigrationPlan
	planErr  error
	filesErr error
	// filesResult is what MigrateFiles answers besides WordPress.
	filesResult hostaccounts.MigrateFilesResult
	dbErr       error
	tables      []hostaccounts.MigrationTable
	pinned      bool
	finished    int
	cron        []hostaccounts.CronJob
	accounts    *fakeAccounts
	removedOK   bool
	finishErr   error
	detail      string
	// via is the source's way in; cpanel counts the steps that carried
	// WHM's answers, cleared the stale lines taken off the list.
	via     string
	archive *hostaccounts.MigrationArchive
	cpanel  []string
	cleared int
	// certificate is what MigrateCertificate answers (no certificate on
	// the old server unless a test sets one), certErr its failure, and
	// withSSL the steps whose WHM answers carried the site's certificate.
	certificate hostaccounts.MigrateCertificateResult
	certErr     error
	// temporary lists the sites SetTemporaryHTTPS was asked for, and
	// temporaryErr is its failure.
	temporary    []string
	temporaryErr error
	withSSL      []string
	// typed lists the steps that carried a typed database, as "step name
	// user password".
	typed []string
	// PHP versions (migrate_php_test.go).
	phpInstalled []string
	phpFail      string
	phpVanish    bool
	phpReasons   []string
	// domains are the sets SetSiteDomains was asked for, domainsErr its
	// failure.
	domains    []hostaccounts.SiteDomainsInput
	domainsErr error
}

func (f *fakeMigrationBroker) SetSiteDomains(_ context.Context, id string, in hostaccounts.SiteDomainsInput, _ string) (hostaccounts.SiteDomainsResult, error) {
	f.order.add(fmt.Sprintf("domains %s %s rev=%d", id[28:], strings.Join(in.Aliases, ","), in.ExpectedRevision))
	f.mu.Lock()
	f.domains = append(f.domains, in)
	f.mu.Unlock()
	if f.domainsErr != nil {
		return hostaccounts.SiteDomainsResult{}, f.domainsErr
	}
	if in.Aliases == nil || in.Redirects == nil || in.Reason == "" {
		return hostaccounts.SiteDomainsResult{}, hostaccounts.ErrInvalid
	}
	if err := f.revision(id, in.ExpectedRevision, true); err != nil {
		return hostaccounts.SiteDomainsResult{}, err
	}
	f.accounts.mu.Lock()
	defer f.accounts.mu.Unlock()
	for _, a := range f.accounts.accounts {
		if a.ID == id {
			return hostaccounts.SiteDomainsResult{Account: a, Domains: hostaccounts.SiteDomains{Aliases: in.Aliases, Redirects: in.Redirects}}, nil
		}
	}
	return hostaccounts.SiteDomainsResult{}, hostaccounts.ErrNotFound
}

func (f *fakeMigrationBroker) ClearStaleMigrationKey(context.Context, string, hostaccounts.MigrationFinishInput, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleared++
	return nil
}

func (f *fakeMigrationBroker) sawCPanel(step string, a *hostaccounts.CPanelAnswers) {
	if a != nil {
		f.mu.Lock()
		f.cpanel = append(f.cpanel, step)
		if len(a.SSL) > 0 {
			f.withSSL = append(f.withSSL, step)
		}
		f.mu.Unlock()
	}
}

func (f *fakeMigrationBroker) sawTyped(step string, d *hostaccounts.TypedDatabase) {
	if d != nil {
		f.mu.Lock()
		f.typed = append(f.typed, step+" "+d.Name+" "+d.User+" "+d.Password)
		f.mu.Unlock()
	}
}

func (f *fakeMigrationBroker) MigrateCertificate(_ context.Context, id string, in hostaccounts.MigrateCertificateInput, _ string) (hostaccounts.MigrateCertificateResult, error) {
	f.order.add(fmt.Sprintf("certificate %s rev=%d", id[28:], in.ExpectedRevision))
	f.sawCPanel("certificate", in.CPanel)
	if f.certErr != nil {
		return hostaccounts.MigrateCertificateResult{}, f.certErr
	}
	res := f.certificate
	if !res.Copied && res.Refused == "" {
		res.Refused, res.Detail = "no_certificate", "The old server has no certificate for shop.example.test."
	}
	if err := f.revision(id, in.ExpectedRevision, res.Copied); err != nil {
		return hostaccounts.MigrateCertificateResult{}, err
	}
	res.Revision = in.ExpectedRevision
	if res.Copied {
		res.Revision++
	}
	return res, nil
}

func (f *fakeMigrationBroker) SetTemporaryHTTPS(_ context.Context, id string, in hostaccounts.TemporaryHTTPSInput, _ string) (hostaccounts.Account, error) {
	f.temporary = append(f.temporary, fmt.Sprintf("%s rev=%d", id[28:], in.ExpectedRevision))
	if f.temporaryErr != nil {
		return hostaccounts.Account{}, f.temporaryErr
	}
	return hostaccounts.Account{ID: id, TemporaryHTTPS: true}, f.revision(id, in.ExpectedRevision, false)
}

func (f *fakeMigrationBroker) GetMigration(_ context.Context, id string) (hostaccounts.Migration, error) {
	if id != sourceID {
		return hostaccounts.Migration{}, hostaccounts.ErrNotFound
	}
	m := hostaccounts.Migration{ID: id, Host: "old.example.test", Port: 22, Via: f.via, Archive: f.archive, PublicKey: "restrict ssh-ed25519 AAAA sifruno-migration-" + id}
	if f.pinned {
		m.Pinned = "SHA256:abc"
	}
	return m, nil
}
func (f *fakeMigrationBroker) PlanMigration(_ context.Context, id string, in hostaccounts.MigrationPlanInput, _ string) (hostaccounts.MigrationPlan, error) {
	f.order.add("plan " + in.Username)
	f.sawCPanel("plan", in.CPanel)
	f.sawTyped("plan", in.TypedDatabase)
	return f.plan, f.planErr
}

// revision checks an expected revision as the broker does, and raises it
// when the operation changes the account.
func (f *fakeMigrationBroker) revision(id string, expected uint64, raise bool) error {
	f.accounts.mu.Lock()
	defer f.accounts.mu.Unlock()
	for i := range f.accounts.accounts {
		if f.accounts.accounts[i].ID == id {
			if f.accounts.accounts[i].Revision != expected {
				return hostaccounts.ErrConflict
			}
			if raise {
				f.accounts.accounts[i].Revision++
			}
			return nil
		}
	}
	return hostaccounts.ErrNotFound
}
func (f *fakeMigrationBroker) MigrateFiles(_ context.Context, id string, in hostaccounts.MigrateFilesInput, _ string) (hostaccounts.MigrateFilesResult, error) {
	f.order.add(fmt.Sprintf("files %s rev=%d", id[28:], in.ExpectedRevision))
	f.sawCPanel("files", in.CPanel)
	if f.filesErr != nil {
		return hostaccounts.MigrateFilesResult{}, f.filesErr
	}
	res := f.filesResult
	res.WordPress = true
	// Protected folders go live as a journaled change of the account.
	if err := f.revision(id, in.ExpectedRevision, len(res.Folders) > 0); err != nil {
		return hostaccounts.MigrateFilesResult{}, err
	}
	res.Revision = in.ExpectedRevision
	if len(res.Folders) > 0 {
		res.Revision++
	}
	return res, nil
}
func (f *fakeMigrationBroker) MigrateDatabase(_ context.Context, id string, in hostaccounts.MigrateDatabaseInput, _ string) (hostaccounts.MigrateDatabaseResult, error) {
	f.order.add("copy-db " + in.Database)
	f.sawCPanel("database", in.CPanel)
	f.sawTyped("database", in.TypedDatabase)
	if f.dbErr != nil {
		return hostaccounts.MigrateDatabaseResult{}, f.dbErr
	}
	if err := f.revision(id, in.ExpectedRevision, false); err != nil {
		return hostaccounts.MigrateDatabaseResult{}, err
	}
	tables := f.tables
	if tables == nil {
		tables = []hostaccounts.MigrationTable{{Table: "wp_posts", Source: 3, Copy: 3}}
	}
	return hostaccounts.MigrateDatabaseResult{Database: in.Database, Tables: tables}, nil
}
func (f *fakeMigrationBroker) FinishMigration(context.Context, string, hostaccounts.MigrationFinishInput, string) (hostaccounts.MigrationFinishResult, error) {
	f.order.add("finish")
	f.mu.Lock()
	f.finished++
	f.mu.Unlock()
	return hostaccounts.MigrationFinishResult{RemovedFromSource: f.removedOK, Detail: f.detail}, f.finishErr
}
func (f *fakeMigrationBroker) SetCron(_ context.Context, id string, in hostaccounts.CronInput, _ string) (hostaccounts.CronResult, error) {
	f.order.add(fmt.Sprintf("cron %s %d", id[28:], len(in.Jobs)))
	f.cron = in.Jobs
	f.accounts.mu.Lock()
	defer f.accounts.mu.Unlock()
	for i := range f.accounts.accounts {
		if f.accounts.accounts[i].ID == id {
			if f.accounts.accounts[i].Revision != in.ExpectedRevision {
				return hostaccounts.CronResult{}, hostaccounts.ErrConflict
			}
			f.accounts.accounts[i].Revision++
			return hostaccounts.CronResult{Account: f.accounts.accounts[i]}, nil
		}
	}
	return hostaccounts.CronResult{}, hostaccounts.ErrNotFound
}

type hashDatabases struct{ *fakeDatabases }

func (h hashDatabases) CreateUserWithHashStrict(_ context.Context, owner, name, hash string) error {
	h.record("create-user-hash " + owner + " " + name)
	if hash != testHash {
		return errors.New("wrong hash")
	}
	return h.create("user", name)
}

func migrationPlan() hostaccounts.MigrationPlan {
	return hostaccounts.MigrationPlan{
		Username: "shopone", Domain: "shop.example.test", WWW: true, PHPSource: "ea-php81", DiskUsedMiB: 40, Tier: "native",
		Databases: []cpsource.Database{{Name: "shopone_wp", Users: []string{"shopone_wpu"}}},
		Users:     []cpsource.DatabaseUser{{Name: "shopone_wpu", Hash: testHash, Grants: []cpsource.Grant{{Database: "shopone_wp", Privileges: []string{"ALL PRIVILEGES"}}}}},
		Cron:      []cpsource.CronLine{{Schedule: "*/15 * * * *", Command: "php /home/shopone/public_html/wp-cron.php"}},
		Probes:    []hostaccounts.MigrationProbe{{Path: "/private/", Kind: "deny"}},
	}
}

type migrationFixture struct {
	fixture
	broker  *fakeMigrationBroker
	verify  []migrateverify.Options
	verdict migrateverify.Report
}

func newMigrationFixture(t *testing.T) *migrationFixture {
	f := &migrationFixture{fixture: newFixture(t)}
	f.broker = &fakeMigrationBroker{order: f.order, plan: migrationPlan(), pinned: true, accounts: f.acc, removedOK: true}
	f.verdict = migrateverify.Report{CutoverAllowed: true, Verdict: "CUTOVER ALLOWED: every compared page and closed URL matches the old site", Counts: migrateverify.Counts{PagesCompared: 5, PagesPass: 5, ProbesPass: 1}}
	f.runner.EnableMigrations(MigrationOptions{Broker: f.broker, Databases: hashDatabases{f.dbs}, Connect: "127.0.0.1:80", Address: "203.0.113.7",
		Verify: func(_ context.Context, o migrateverify.Options) (migrateverify.Report, error) {
			f.verify = append(f.verify, o)
			return f.verdict, nil
		}})
	return f
}

func (f *migrationFixture) migrate(t *testing.T) Job {
	t.Helper()
	job, err := f.runner.StartMigration(context.Background(), MigrationInput{Source: sourceID, Username: "shopone"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	done, ok := f.runner.Get(job.ID)
	if !ok {
		t.Fatal("job lost")
	}
	return done
}

func TestMigrationCopiesInOrderAndOpensTheGate(t *testing.T) {
	f := newMigrationFixture(t)
	job := f.migrate(t)
	if job.State != StateSucceeded || job.Domain != "shop.example.test" || job.Result.AccountID == "" || job.Result.AdminURL != "http://shop.example.test/wp-admin/" {
		t.Fatalf("job: %+v %+v", job, job.Error)
	}
	m := job.Migration
	if m.Gate != GateOpen || !m.KeyRemoved || !m.WordPress || !slices.Equal(m.Databases, []string{"shopone_wp"}) || !slices.Equal(m.DatabaseUsers, []string{"shopone_wpu"}) {
		t.Fatalf("migration: %+v", m)
	}
	// The old server has no certificate here: that step alone is skipped.
	for _, s := range job.Steps {
		if s.State != StepDone && !(s.Name == StepSSL && s.State == StepSkipped) {
			t.Errorf("step %s: %s %s", s.Name, s.State, s.Message)
		}
	}
	// StartMigration lists accounts, the source step lists them again for
	// the domain, then every step in order (the live site gets its www.
	// form as an alias), and the key goes last.
	want := []string{"list", "plan shopone", "list", "create shopone", "web 0001 php=8.1 quota=1024 rev=1 reason=Website migration", "domains 0001 www.shop.example.test rev=2", "files 0001 rev=3", "create-db shopone shopone_wp", "create-user-hash shopone shopone_wpu", "grant shopone shopone_wpu shopone_wp", "copy-db shopone_wp", "cron 0001 1", "certificate 0001 rev=4", "finish"}
	if !slices.Equal(f.order.all, want) {
		t.Fatalf("order\n got %q\nwant %q", f.order.all, want)
	}
	if len(f.verify) != 1 || f.verify[0].New != "http://shop.example.test" || f.verify[0].NewConnect != "127.0.0.1:80" || len(f.verify[0].Probes) != 1 || !slices.Contains(f.verify[0].Paths, "/wp-login.php") {
		t.Fatalf("verify: %+v", f.verify)
	}
	// The job record never holds the hash.
	raw, _ := os.ReadFile(filepath.Join(f.dir, "jobs.json"))
	if strings.Contains(string(raw), testHash) || !strings.Contains(string(raw), `"gate":"open"`) {
		t.Fatalf("job file: %s", raw)
	}
	ready, err := f.runner.ReadyMigration(context.Background(), job.ID, "test operator")
	if err != nil || ready.Migration.Gate != GateReady || len(ready.Migration.DNS) != 2 || ready.Migration.DNS[0] != (DNSRecord{Name: "shop.example.test", Type: "A", Value: "203.0.113.7"}) {
		t.Fatalf("ready: %+v %v", ready.Migration, err)
	}
}

// MadeWith is told of a website that is there, once, when its job has the
// account; of one whose job failed it is told nothing.
func TestMadeWithIsToldOfWebsitesThatAreThere(t *testing.T) {
	f := newMigrationFixture(t)
	var told []Job
	f.runner.MadeWith(func(_ context.Context, j Job) { told = append(told, j) })
	job := f.migrate(t)
	if len(told) != 1 || told[0].ID != job.ID || told[0].Kind != KindMigration || told[0].Result == nil || told[0].Result.AccountID != job.Result.AccountID || told[0].State != StateSucceeded {
		t.Fatalf("told %+v", told)
	}
	told = nil
	failing := newMigrationFixture(t)
	failing.runner.MadeWith(func(_ context.Context, j Job) { told = append(told, j) })
	failing.broker.filesErr = errors.New("no")
	if job := failing.migrate(t); job.State != StateFailed || len(told) != 0 {
		t.Fatalf("a failed move: %s, told %+v", job.State, told)
	}
}

// The DNS records name www.<domain> only when the old site answered for it.
func TestReadyNamesWWWOnlyWhenTheOldSiteHadIt(t *testing.T) {
	for _, c := range []struct {
		domain string
		www    bool
		want   int
	}{{"shop.example.test", true, 2}, {"blog.shop.example.test", false, 1}, {"www.shop.example.test", true, 1}} {
		f := newMigrationFixture(t)
		f.broker.plan.Domain, f.broker.plan.WWW = c.domain, c.www
		job := f.migrate(t)
		ready, err := f.runner.ReadyMigration(context.Background(), job.ID, "test operator")
		if err != nil || len(ready.Migration.DNS) != c.want || slices.ContainsFunc(ready.Migration.DNS, func(r DNSRecord) bool { return strings.HasPrefix(r.Name, "www.www.") }) {
			t.Errorf("%s: %+v %v", c.domain, ready.Migration, err)
		}
	}
}

// TestConvertedSiteMigratesWithItsProbes: a site whose access rules were
// converted is Native; the copy's conversion replaces the plan's, and verify
// gets its 403, 401 and 200 probes.
func TestConvertedSiteMigratesWithItsProbes(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.plan.Converted = []hostaccounts.MigrationFolder{{File: "wp-content/plugins/akismet/.htaccess", Path: "/wp-content/plugins/akismet/", Rule: "closed to everyone (403)"}}
	f.broker.plan.Probes = []hostaccounts.MigrationProbe{{Path: "/wp-content/plugins/akismet/", Kind: "deny"}}
	f.broker.filesResult = hostaccounts.MigrateFilesResult{
		Folders: []hostaccounts.MigrationFolder{
			{File: "members/.htaccess", Path: "/members/", Rule: "password"},
			{File: "wp-content/plugins/akismet/.htaccess", Path: "/wp-content/plugins/akismet/", Rule: "closed to everyone (403)"},
		},
		Probes: []hostaccounts.MigrationProbe{{Path: "/members/", Kind: "auth"}, {Path: "/wp-content/plugins/akismet/", Kind: "deny"}, {Path: "/wp-content/plugins/akismet/_inc/akismet.css", Kind: "allow"}},
	}
	job := f.migrate(t)
	if job.State != StateSucceeded {
		t.Fatalf("job: %+v %+v", job.State, job.Error)
	}
	if !strings.Contains(job.Steps[0].Message, "/wp-content/plugins/akismet/ (closed to everyone (403))") {
		t.Fatalf("source step: %q", job.Steps[0].Message)
	}
	if i := slices.IndexFunc(job.Steps, func(s Step) bool { return s.Name == StepFiles }); !strings.Contains(job.Steps[i].Message, "/members/ (password)") {
		t.Fatalf("files step: %q", job.Steps[i].Message)
	}
	want := []migrateverify.Probe{{Path: "/members/", Kind: migrateverify.ProbeAuth}, {Path: "/wp-content/plugins/akismet/", Kind: migrateverify.ProbeDeny}, {Path: "/wp-content/plugins/akismet/_inc/akismet.css", Kind: migrateverify.ProbeAllow}}
	if len(f.verify) != 1 || !reflect.DeepEqual(f.verify[0].Probes, want) || len(job.Migration.Converted) != 2 {
		t.Fatalf("verify %+v converted %+v", f.verify, job.Migration.Converted)
	}
}

// TestAddressListFoldersGoToVerifyWithBothAddresses: a folder open to some
// addresses only reaches verify with its rule, the address the old server
// saw this server come from, and the copy's own (the loopback address verify
// connects from), on the first run and on a later one, after the key is gone.
func TestAddressListFoldersGoToVerifyWithBothAddresses(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.plan.ClientAddress = "198.51.100.9"
	lobby := hostaccounts.MigrationProbe{Path: "/lobby/", Kind: "hosts", Hosts: "except", Networks: []string{"127.0.0.2/32"}}
	f.broker.filesResult = hostaccounts.MigrateFilesResult{
		Folders: []hostaccounts.MigrationFolder{{File: "lobby/.htaccess", Path: "/lobby/", Rule: "closed to 127.0.0.2/32"}},
		Probes:  []hostaccounts.MigrationProbe{lobby},
	}
	// A failed check's plain message goes to the person, critical ones
	// first; the technical lines stay apart.
	f.verdict = migrateverify.Report{Verdict: "CUTOVER LOCKED: 3 failed check(s)", Counts: migrateverify.Counts{PagesCompared: 5, PagesPass: 5, ProbesFail: 3}, Probes: []migrateverify.ProbeResult{
		{Path: "/lobby/", Kind: migrateverify.ProbeHosts, Result: migrateverify.Fail, Code: migrateverify.CodeClientUnknown, Reason: "technical", Message: "/lobby/ is closed to some addresses. Check /lobby/ from an address it allows, then accept."},
		{Path: "/office/", Kind: migrateverify.ProbeHosts, Result: migrateverify.Fail, Code: migrateverify.CodeNewOpen, Critical: true, Reason: "technical", Message: "/office/ is open only to some addresses. Accept only if it is closed."},
		{Path: "/private/", Kind: migrateverify.ProbeAuth, Result: migrateverify.Fail, Code: migrateverify.CodeNewDiffers, Reason: "status 401 → 403"},
	}}
	job := f.migrate(t)
	if job.State != StateSucceeded {
		t.Fatalf("job: %+v %+v", job.State, job.Error)
	}
	v := job.Migration.Verify
	if job.Migration.Gate != GateClosed || !slices.Equal(v.Problems, []string{f.verdict.Probes[1].Message, f.verdict.Probes[0].Message}) || len(v.Lines) != 3 {
		t.Fatalf("gate %s verify %+v", job.Migration.Gate, v)
	}
	want := []migrateverify.Probe{{Path: "/lobby/", Kind: migrateverify.ProbeHosts, Hosts: migrateverify.HostsExcept, Networks: []string{"127.0.0.2/32"}}}
	if len(f.verify) != 1 || !reflect.DeepEqual(f.verify[0].Probes, want) || f.verify[0].OldClient != "198.51.100.9" || f.verify[0].NewClient != "127.0.0.1" {
		t.Fatalf("verify %+v", f.verify)
	}
	if _, err := f.runner.VerifyMigration(context.Background(), job.ID, "test operator"); err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	if len(f.verify) != 2 || f.verify[1].OldClient != "198.51.100.9" || f.verify[1].NewClient != "127.0.0.1" {
		t.Fatalf("verify again %+v", f.verify)
	}
}

func TestCompatSiteIsRefusedBeforeAnythingIsMade(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.plan.Tier, f.broker.plan.TierCauses = "compat", []string{"access_control"}
	f.broker.plan.TierRefusals = []string{"staff/.htaccess line 2 (Satisfy Any): Satisfy is not one of the converted directives"}
	f.broker.plan.TierAccess, f.broker.plan.TierFix = true, []string{"staff/.htaccess line 2 (Satisfy Any)"}
	job := f.migrate(t)
	if job.State != StateFailed || job.Error.Step != StepSource || !strings.Contains(job.Error.Why, "access rules this server cannot convert yet: staff/.htaccess line 2 (Satisfy Any)") ||
		!strings.Contains(job.Error.Why, "would open to everyone") || !strings.Contains(job.Error.Next, "it needs the Compat tier (Apache with PHP-FPM), which this server does not offer yet") || !strings.Contains(job.Error.Technical, "staff/.htaccess line 2 (Satisfy Any): Satisfy") {
		t.Fatalf("job: %+v %+v", job.State, job.Error)
	}
	for _, call := range f.order.all {
		if strings.HasPrefix(call, "create") || strings.HasPrefix(call, "web") || strings.HasPrefix(call, "files") {
			t.Fatalf("%q ran for a Compat site", call)
		}
	}
	if f.broker.finished != 1 {
		t.Fatal("the key was not removed after the refusal")
	}
	if job.Steps[len(job.Steps)-1].State != StepDone {
		t.Fatalf("key step: %+v", job.Steps[len(job.Steps)-1])
	}
}

// TestNotConvertedLinesNameWhatToChange: a site refused for lines that are
// not access rules says so without claiming a folder would open, and the
// next step names the lines to change on the old server.
func TestNotConvertedLinesNameWhatToChange(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.plan.Tier, f.broker.plan.TierCauses = "compat", []string{"unknown", "not_converted"}
	f.broker.plan.TierRefusals = []string{".htaccess line 40 (Header set X-Robots-Tag noindex): OLS ignores this", "tools/.htaccess line 2 (SifrunoUnknown On): a directive this panel does not know"}
	f.broker.plan.TierFix = []string{".htaccess line 40 (Header set X-Robots-Tag noindex)", "tools/.htaccess line 2 (SifrunoUnknown On)"}
	job := f.migrate(t)
	e := job.Error
	if job.State != StateFailed || e.Step != StepSource || strings.Contains(e.Why, "protect") || strings.Contains(e.Why, "open to everyone") ||
		!strings.Contains(e.Why, "directives this panel does not know") || !strings.Contains(e.Why, "lines OpenLiteSpeed does not act on that this server does not convert") ||
		!strings.Contains(e.Next, "On the old server, remove or change .htaccess line 40 (Header set X-Robots-Tag noindex), tools/.htaccess line 2 (SifrunoUnknown On)") ||
		!strings.Contains(e.Next, "it needs the Compat tier (Apache with PHP-FPM), which this server does not offer yet") || !strings.Contains(e.Technical, "tools/.htaccess line 2 (SifrunoUnknown On): a directive this panel does not know") {
		t.Fatalf("job: %+v %+v", job.State, e)
	}
	if slices.ContainsFunc(f.order.all, func(call string) bool { return strings.HasPrefix(call, "create") }) {
		t.Fatalf("an account was created: %q", f.order.all)
	}
}

// TestTierWarningsKeepTheGateClosed: what the copy will not do as the old
// server did (here a .user.ini's auto_prepend_file) is shown as a note,
// which keeps the cutover gate closed until a person accepts it.
func TestTierWarningsKeepTheGateClosed(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.plan.TierWarnings = []string{".user.ini line 2 (auto_prepend_file): the old server's PHP ran a file before every script"}
	job := f.migrate(t)
	m := job.Migration
	if job.State != StateSucceeded || m.Gate != GateClosed || !slices.Contains(m.Notes, "Check before cutover: .user.ini line 2 (auto_prepend_file): the old server's PHP ran a file before every script") {
		t.Fatalf("job: %+v %+v", job.State, m)
	}
}

func TestFailedMigrationUndoesWhatItMade(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.dbErr = &hostaccounts.MigrationError{Step: "import", Detail: "ERROR 1064 at line 3"}
	job := f.migrate(t)
	if job.State != StateFailed || job.Error.Step != StepDatabase || !strings.Contains(job.Error.Why, "A database could not be copied") {
		t.Fatalf("job: %+v %+v", job.State, job.Error)
	}
	for _, want := range []string{"drop-user shopone shopone_wpu", "drop-db shopone shopone_wp"} {
		if !slices.Contains(f.order.all, want) {
			t.Fatalf("undo lacks %q: %q", want, f.order.all)
		}
	}
	if !slices.ContainsFunc(f.order.all, func(s string) bool { return strings.HasPrefix(s, "delete ") }) || len(f.acc.accounts) != 0 {
		t.Fatalf("the account was not removed: %q", f.order.all)
	}
	if f.order.all[len(f.order.all)-1] != "finish" {
		t.Fatalf("the key must go after the undo: %q", f.order.all)
	}
	states := map[string]string{}
	for _, s := range job.Steps {
		states[s.Name] = s.State
	}
	if states[StepAccount] != StepUndone || states[StepFiles] != StepUndone || states[StepCron] != StepSkipped || states[StepKey] != StepDone {
		t.Fatalf("states %v", states)
	}
	raw, _ := json.Marshal(job)
	if strings.Contains(string(raw), testHash) {
		t.Fatal("the hash reached the job")
	}
}

// A web server that could not reload after the copy is named as such, not
// as a copy that failed.
func TestFailedReloadSaysTheFilesAreInPlace(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.filesErr = &hostaccounts.MigrationError{Step: "reload", Detail: "The files are in place, but the web server could not reload to read the site's .htaccess rules, so its rewrites are not in force."}
	job := f.migrate(t)
	if job.State != StateFailed || job.Error.Step != StepFiles || strings.Contains(job.Error.Why, "could not be copied") || !strings.Contains(job.Error.Why, "could not reload") || !strings.Contains(job.Error.Next, "systemctl status lsws") {
		t.Fatalf("job: %+v %+v", job.State, job.Error)
	}
}

func TestRedLinesKeepTheGateClosedUntilAccepted(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.plan.PHPSource = "ea-php56"
	f.verdict = migrateverify.Report{Verdict: "CUTOVER LOCKED: 1 failed check(s)", Counts: migrateverify.Counts{PagesCompared: 3, PagesFail: 1},
		Pages: []migrateverify.PageResult{{Path: "/shop/", Result: migrateverify.Fail, Reason: "status 200 on the old site, 500 on the new"}}}
	job := f.migrate(t)
	m := job.Migration
	if job.State != StateSucceeded || m.Gate != GateClosed || len(m.Notes) == 0 || !strings.Contains(m.Notes[0], "7.4") || len(m.Verify.Lines) == 0 {
		t.Fatalf("job: %+v %+v", job.State, m)
	}
	if _, err := f.runner.ReadyMigration(context.Background(), job.ID, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("ready with a closed gate: %v", err)
	}
	if _, err := f.runner.AcceptMigration(context.Background(), job.ID, "  ", "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an empty reason: %v", err)
	}
	accepted, err := f.runner.AcceptMigration(context.Background(), job.ID, "The shop page error is a known plugin issue", "test operator")
	if err != nil || accepted.Migration.Gate != GateAccepted || accepted.Migration.Accepted.Reason == "" {
		t.Fatalf("accept: %+v %v", accepted.Migration, err)
	}
	last := accepted.Migration.Activity[len(accepted.Migration.Activity)-1]
	if last.Actor != "test operator" || !strings.Contains(last.What, "known plugin issue") {
		t.Fatalf("activity: %+v", last)
	}
	if _, err := f.runner.ReadyMigration(context.Background(), accepted.ID, "test operator"); err != nil {
		t.Fatal(err)
	}
}

func TestASlowPageIsNotCalledDifferent(t *testing.T) {
	f := newMigrationFixture(t)
	slow := migrateverify.PageResult{Path: "/", Result: migrateverify.Fail, Reason: "new site request failed: net/http: timeout awaiting response headers", New: migrateverify.Response{TimedOut: true}}
	f.verdict = migrateverify.Report{Verdict: "CUTOVER LOCKED: 2 failed check(s)", Pages: []migrateverify.PageResult{slow, slow},
		Counts: migrateverify.Counts{PagesCompared: 3, PagesPass: 3, PagesFail: 2, PagesTimedOut: 2}}
	v := f.migrate(t).Migration.Verify
	if v.CutoverAllowed || strings.Contains(v.Why, "not the same") || !strings.Contains(v.Why, "2 page(s) or closed URL(s) did not answer in time") || !strings.HasSuffix(v.Why, "in the others.") || !strings.HasPrefix(v.Next, "Press Compare again") {
		t.Fatalf("only slow pages: %+v", v)
	}
	f = newMigrationFixture(t)
	f.verdict = migrateverify.Report{Verdict: "CUTOVER LOCKED: 2 failed check(s)", Pages: []migrateverify.PageResult{slow, {Path: "/shop/", Result: migrateverify.Fail, Reason: "status 200 → 500"}},
		Counts: migrateverify.Counts{PagesCompared: 3, PagesPass: 2, PagesFail: 2, PagesTimedOut: 1}}
	v = f.migrate(t).Migration.Verify
	if !strings.Contains(v.Why, "not the same as the old site yet: 1 page(s) differ") || !strings.HasSuffix(v.Why, "so they were not compared.") || !strings.HasPrefix(v.Next, "Check each line") {
		t.Fatalf("a slow page beside a different one: %+v", v)
	}
	f = newMigrationFixture(t)
	f.verdict = migrateverify.Report{Verdict: "CUTOVER LOCKED: 2 failed check(s)", Pages: []migrateverify.PageResult{slow, slow}, Counts: migrateverify.Counts{PagesFail: 2, PagesTimedOut: 2}}
	if v = f.migrate(t).Migration.Verify; strings.Contains(v.Why, "in the others") {
		t.Fatalf("nothing was compared: %+v", v)
	}
}

// 0.9.4 and earlier set a job file with a field they do not know aside and
// start with no websites, so going back to one of them would lose the list.
// Something new goes into a file beside it, as appsFile does.
func TestAnOlderPanelReadsTheMovesInTheJobFile(t *testing.T) {
	names := func(v any) string {
		var out []string
		for i, r := 0, reflect.TypeOf(v); i < r.NumField(); i++ {
			name, _, _ := strings.Cut(r.Field(i).Tag.Get("json"), ",")
			out = append(out, name)
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		record any
		known  string
	}{
		{VerifySummary{}, "running ran cutover_allowed verdict pages_compared pages_pass pages_warn pages_fail probes_pass probes_fail lines finished_at problems why next"},
		{MigrationCertificate{}, "copied not_after issuer why"},
		{Migration{}, "source source_host source_user source_site via tier www php_source php_choice wordpress databases database_users tables notes converted probes verify gate accepted address dns key_removed activity client_address certificate"},
	} {
		if got := names(c.record); got != c.known {
			t.Errorf("%T in the job file has other fields than 0.9.4 knows:\n%s\n%s", c.record, got, c.known)
		}
	}
}

func TestStartMigrationNeedsAConfirmedSource(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.pinned = false
	if _, err := f.runner.StartMigration(context.Background(), MigrationInput{Source: sourceID, Username: "shopone"}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("an unconfirmed host key: %v", err)
	}
	f.broker.pinned = true
	for _, in := range []MigrationInput{{Source: "x", Username: "shopone"}, {Source: sourceID, Username: "Shop"}, {Source: sourceID, Username: "root"}} {
		if _, err := f.runner.StartMigration(context.Background(), in, "test operator"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: %v", in, err)
		}
	}
	f.acc.accounts = append(f.acc.accounts, hostaccounts.Account{ID: strings.Repeat("9", 32), Username: "shopone", Domain: "other.test", Revision: 1})
	if _, err := f.runner.StartMigration(context.Background(), MigrationInput{Source: sourceID, Username: "shopone"}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a name in use: %v", err)
	}
	none := newFixture(t)
	if _, err := none.runner.StartMigration(context.Background(), MigrationInput{Source: sourceID, Username: "shopone"}, "test operator"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("migrations off: %v", err)
	}
}

// A migration job survives the store's own checks when the panel restarts.
func TestMigrationJobsReadBack(t *testing.T) {
	f := newMigrationFixture(t)
	job := f.migrate(t)
	store, err := OpenStore(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	again, ok := store.Get(job.ID)
	if !ok || again.Migration == nil || again.Migration.Gate != GateOpen || len(store.sites()) != 1 {
		t.Fatalf("read back: %+v", again)
	}
}

// A moved website's delete takes the databases and users it made, with the
// old server's names, not <user>_wp.
func TestDeletingAMovedSiteTakesItsDatabases(t *testing.T) {
	f := newMigrationFixture(t)
	job := f.migrate(t)
	f.dbs.existing = []dbhost.Database{{Name: "shopone_wp", Owner: "shopone"}}
	f.dbs.users = []dbhost.User{{Name: "shopone_wpu", Owner: "shopone"}}
	a := f.acc.accounts[0]
	got, err := f.runner.RemoveSite(context.Background(), job.Result.AccountID, "shop.example.test", a.Revision, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"the database user shopone_wpu", "the database shopone_wp"} {
		if !slices.Contains(got.Removed, want) {
			t.Fatalf("removed %q", got.Removed)
		}
	}
}

// The key step reports a removal only when the old server proved it; any
// other answer names the line and the server, in the step and the
// activity log alike.
func TestKeyStepNeverClaimsARemovalItDidNotSee(t *testing.T) {
	line := "sifruno-migration-" + sourceID + " from /root/.ssh/authorized_keys on old.example.test"
	for name, setup := range map[string]func(*fakeMigrationBroker){
		"refused": func(b *fakeMigrationBroker) {
			b.removedOK, b.detail = false, "The old server did not remove the key: sed: Permission denied."
		},
		"not found": func(b *fakeMigrationBroker) { b.removedOK, b.finishErr = false, hostaccounts.ErrNotFound },
		"no answer": func(b *fakeMigrationBroker) { b.removedOK, b.finishErr = false, hostaccounts.ErrUnavailable },
	} {
		t.Run(name, func(t *testing.T) {
			f := newMigrationFixture(t)
			setup(f.broker)
			job := f.migrate(t)
			key := job.Steps[len(job.Steps)-1]
			last := job.Migration.Activity[len(job.Migration.Activity)-1].What
			if key.State != StepFailed || !strings.Contains(key.Message, line) || job.Migration.KeyRemoved || !strings.Contains(last, line) {
				t.Fatalf("key step %+v, activity %q", key, last)
			}
			if strings.Contains(strings.ToLower(last), "was removed") {
				t.Fatalf("the activity log claims a removal: %q", last)
			}
		})
	}
}

// A removal the old server proved is reported as the broker saw it: the
// key is gone from root's authorized_keys there.
func TestKeyStepSaysWhatTheOldServerShowed(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.detail = "The old server removed the move key: root's authorized_keys there no longer holds it."
	job := f.migrate(t)
	key := job.Steps[len(job.Steps)-1]
	if key.State != StepDone || !job.Migration.KeyRemoved || key.Message != f.broker.detail+" This server deleted its own copy of the key." {
		t.Fatalf("key step: %+v", key)
	}
}

func TestMigrationQuota(t *testing.T) {
	for _, c := range []struct {
		used, limit int64
		want        int
	}{{40, 0, 1024}, {900, 0, 2056}, {40, 500, 500}, {900, 500, 1156}, {0, 10, 256}, {0, 2 << 20, 1 << 20}} {
		if got := migrationQuota(c.used, c.limit); got != c.want {
			t.Errorf("%d/%d: %d", c.used, c.limit, got)
		}
	}
}

// Every failure of a move says why and what to do for that case, and the
// old server's own words stay in Technical details (D-0006).
func TestMigrationFailuresSayWhatToDo(t *testing.T) {
	preload := "2026/01/02 03:04:05 LD_Preload detected, refusing to run 2026/01/02 03:04:05 libinjected.so.1 The subprocess reported error number 3 when it ended. at bin/apitool.pl line 369."
	for _, c := range []struct {
		name            string
		plan, files, db error
		why, next, tech string
	}{
		{name: "unreachable", plan: &hostaccounts.MigrationError{Step: "unreachable", Output: "ssh: connect to host 203.0.113.9 port 22: No route to host"},
			why: "Sifruno could not reach the old server", next: "firewall accepts connections from this server, then move the website again.", tech: "No route to host"},
		{name: "key refused", plan: &hostaccounts.MigrationError{Step: "key_refused", Output: "root@203.0.113.9: Permission denied (publickey)."},
			why: "did not accept the migration key", next: "PermitRootLogin prohibit-password or yes", tech: "Permission denied"},
		{name: "host key changed", plan: &hostaccounts.MigrationError{Step: "host_key_changed", Output: "Host key verification failed."},
			why: "SSH host key is not the one you confirmed", next: "Stop until you know why", tech: "Host key verification failed"},
		{name: "cPanel tool", plan: &hostaccounts.MigrationError{Step: "cpanel_tool", Output: preload},
			why:  "cPanel's own tools on the old server did not answer properly. This happens when something injects a preload library into them (a security problem on the old server) or when cPanel's files are damaged or being updated.",
			next: "Check the old server's security and cPanel (cPanel support can help), or connect with the WHM login, then move the website again.", tech: "LD_Preload detect"},
		{name: "cPanel output", plan: &hostaccounts.MigrationError{Step: "cpanel_output", Detail: "The old server's details of the site could not be read (whmapi1 domainuserdata)."},
			why: "did not answer properly", next: "cPanel support can help", tech: "whmapi1 domainuserdata"},
		{name: "account missing", plan: &hostaccounts.MigrationError{Step: "account_missing", Detail: "The old server has no account named shopone."},
			why: "The old server has no account named shopone.", next: "List the old server's accounts again", tech: "step account_missing"},
		{name: "no room here", files: &hostaccounts.MigrationError{Step: "space", Detail: "The copy needs about 3.0 GiB, but only 1.0 GiB is free on this server beyond the 2.0 GiB it keeps free."},
			why: "This server does not have room for the copy. The copy needs about 3.0 GiB", next: "Free space on this server", tech: "step space"},
		{name: "database", db: &hostaccounts.MigrationError{Step: "dump", Output: "mysqldump: Got error: 1045: Access denied for user 'root'@'localhost'"},
			why: "A database could not be copied: the old server's dump tool stopped.", next: "Check the database on the old server", tech: "Access denied for user"},
		{name: "database objects", db: &hostaccounts.MigrationError{Step: "database_objects", Detail: "The database shopone_wp on the old server has views and triggers. This version does not copy them: they run as a named MariaDB user, and it copies tables and rows only."},
			why:  "A database could not be copied. The database shopone_wp on the old server has views and triggers.",
			next: "Leave the website on the old server for now. If the website does not use those objects, remove them on the old server, then move the website again.", tech: "step database_objects"},
		{name: "rules", files: &hostaccounts.MigrationError{Step: "tier", Detail: "The site's .htaccess files could not be scanned."},
			why:  "The site's .htaccess rules cannot be moved to this server as they are. The site's .htaccess files could not be scanned.",
			next: "Leave the website on the old server for now. If you can change what the message names there, change it, then move the website again.", tech: "step tier"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newMigrationFixture(t)
			f.broker.planErr, f.broker.filesErr, f.broker.dbErr = c.plan, c.files, c.db
			job := f.migrate(t)
			e := job.Error
			if job.State != StateFailed || e == nil || !strings.Contains(e.Why, c.why) || !strings.Contains(e.Next, c.next) || !strings.Contains(e.Technical, c.tech) {
				t.Fatalf("%+v", e)
			}
			var failed *hostaccounts.MigrationError
			for _, err := range []error{c.plan, c.files, c.db} {
				if errors.As(err, &failed) && failed.Output != "" && strings.Contains(e.Why+e.Next, failed.Output) {
					t.Fatalf("the old server's words are outside Technical details: %+v", e)
				}
			}
			if strings.Contains(e.Next, "Fix the value") || strings.Contains(e.Why, "The old server's answer could not be used") {
				t.Fatalf("a generic text: %+v", e)
			}
		})
	}
}

// A move's failures say to move the website again, never to create it, and
// name the menu as it is.
func TestMoveFailuresSayToMoveAgain(t *testing.T) {
	for _, c := range []struct {
		answer error
		next   string
	}{
		{hostaccounts.ErrUnavailable, "Open Hosting accounts (under More). If an account for shop.example.test is listed, remove it, then move the website again."},
		{hostaccounts.ErrRecovery, "Open Hosting accounts (under More) to see the account it stopped on, and the Panel helper's log (journalctl -u sifruno-broker) for why. Put it right, then move the website again."},
		{hostaccounts.ErrInvalid, "Check the details you entered, then move the website again."},
	} {
		f := newMigrationFixture(t)
		f.acc.createFn = func(context.Context) error { return c.answer }
		e := f.migrate(t).Error
		if e == nil || e.Next != c.next {
			t.Fatalf("%v: %+v", c.answer, e)
		}
	}
}

// The mail server's own name is no website's: a move and the wizard say so,
// and do not try other account names.
func TestTheMailServersNameIsNoWebsites(t *testing.T) {
	refuse := func(context.Context) error { return hostaccounts.ErrMailHostName }
	m := newMigrationFixture(t)
	m.acc.createFn = refuse
	e := m.migrate(t).Error
	if e == nil || !strings.HasPrefix(e.Why, "shop.example.test is the name of this server's mail server") || !strings.HasPrefix(e.Next, "Move another website") {
		t.Fatalf("a move: %+v", e)
	}
	f := newFixture(t)
	f.acc.createFn = refuse
	e = f.runJob(t, input("example.com")).Error
	if e == nil || !strings.HasPrefix(e.Why, "example.com is the name of this server's mail server") || e.Next != "Use another domain for the website." {
		t.Fatalf("the wizard: %+v", e)
	}
	if n := strings.Count(strings.Join(f.acc.calls, ","), "create "); n != 1 {
		t.Fatalf("%d tries: %q", n, f.acc.calls)
	}
}

// A comparison that finds differences says so in plain words, with the
// next step; one that matches says nothing more.
func TestVerifyDifferencesSayWhatToDo(t *testing.T) {
	f := newMigrationFixture(t)
	f.verdict = migrateverify.Report{Verdict: "CUTOVER LOCKED: 1 failed check(s)", Counts: migrateverify.Counts{PagesCompared: 3, PagesFail: 1, ProbesFail: 1}}
	job := f.migrate(t)
	v := job.Migration.Verify
	if v == nil || !strings.Contains(v.Why, "1 page(s) differ") || !strings.Contains(v.Why, "1 closed URL(s)") || !strings.Contains(v.Next, "press Compare again") || !strings.Contains(v.Next, "accept the red lines") {
		t.Fatalf("verify: %+v", v)
	}
	// A warning about the whole comparison, not about one page, is one to
	// check as well: the Why does not say "0 to check" beside a locked gate.
	f = newMigrationFixture(t)
	const home = "the old site's home page redirects to https://www.shop.example.test/, which verify does not follow, so the pages there were not compared"
	f.verdict = migrateverify.Report{Verdict: "CUTOVER LOCKED: 1 warning(s) to review", Counts: migrateverify.Counts{PagesCompared: 1, PagesPass: 1, Warnings: 1}, Warnings: []string{home}}
	if v = f.migrate(t).Migration.Verify; v.CutoverAllowed || !strings.Contains(v.Why, "0 page(s) differ, 1 to check, 0 closed URL(s)") || !slices.Contains(v.Lines, "WARN "+home) {
		t.Fatalf("a report warning: %+v", v)
	}
	// A comparison the old home page's redirect moved to another address
	// says where it ran, ahead of the lines found there.
	f = newMigrationFixture(t)
	const at = "Compared at: https://www.shop.example.test, where the old site's home page redirects; new site connecting to 127.0.0.1:443"
	f.verdict = migrateverify.Report{Verdict: "CUTOVER LOCKED: 1 failed check(s)", NewConnect: "127.0.0.1:80", FollowedOrigin: "https://www.shop.example.test", FollowedConnect: "127.0.0.1:443",
		Counts: migrateverify.Counts{PagesCompared: 2, PagesPass: 1, PagesFail: 1}, Pages: []migrateverify.PageResult{{Path: "/about/", Result: migrateverify.Fail, Reason: "title differs"}}}
	if v = f.migrate(t).Migration.Verify; len(v.Lines) != 2 || v.Lines[0] != at || v.Lines[1] != "FAIL page /about/: title differs" {
		t.Fatalf("a followed comparison's lines: %q", v.Lines)
	}
	f = newMigrationFixture(t)
	if v = f.migrate(t).Migration.Verify; v.Why != "" || v.Next != "" {
		t.Fatalf("a matching copy: %+v", v)
	}
}

// #52: the comparison lines keep the site's own words, in any script, and
// verify's arrow, but no character that could reorder or hide the line.
func TestVerifyLinesKeepTheSiteWords(t *testing.T) {
	f := newMigrationFixture(t)
	f.verdict = migrateverify.Report{Verdict: "CUTOVER LOCKED: 3 failed check(s)", Counts: migrateverify.Counts{PagesCompared: 3, PagesFail: 3}, Pages: []migrateverify.PageResult{
		{Path: "/", Result: migrateverify.Fail, Reason: `title differs: "Магазин — Café" → "Магазин – Café"`},
		{Path: "/about/", Result: migrateverify.Fail, Reason: "status 200 → 404"},
		{Path: "/spoof/", Result: migrateverify.Fail, Reason: "title differs: \"a\u202egnp.exe\u2066x\u200fy\x1b[2J\tz\u00a0w\xff\" → \"b\""},
	}}
	want := []string{
		`FAIL page /: title differs: "Магазин — Café" → "Магазин – Café"`,
		"FAIL page /about/: status 200 → 404",
		`FAIL page /spoof/: title differs: "agnp.exexy[2J z w" → "b"`,
	}
	if v := f.migrate(t).Migration.Verify; !slices.Equal(v.Lines, want) {
		t.Fatalf("lines:\n%q\nwant\n%q", v.Lines, want)
	}
}

// A long reason in another language is cut between two characters, in the
// step's message and in the move's record.
func TestLongCertificateReasonIsCutBetweenCharacters(t *testing.T) {
	for _, start := range []string{"", "x"} { // "é" is two bytes: one of the two cuts lands inside it
		f := newMigrationFixture(t)
		withCertificates(t, f.fixture, fakeIssuer{}, fakeInstaller{acc: f.acc})
		f.broker.certificate = hostaccounts.MigrateCertificateResult{Refused: "unusable", Detail: start + strings.Repeat("é", 400)}
		job := f.migrate(t)
		message := job.Steps[slices.IndexFunc(job.Steps, func(s Step) bool { return s.Name == StepSSL })].Message
		for _, text := range []string{message, job.Migration.Certificate.Why} {
			if strings.ContainsRune(text, utf8.RuneError) || len(text) > technicalLimit || len(text) < technicalLimit-1 || !strings.HasSuffix(strings.TrimSpace(text), "é"+overTemporaryHTTPS) {
				t.Errorf("start %q: %d bytes, %q", start, len(text), text)
			}
		}
	}
}

func TestScrubLineClipsBetweenCharacters(t *testing.T) {
	long := strings.Repeat("é", technicalLimit) // two bytes each
	got := scrubLine(long)
	if len(got) > technicalLimit || !utf8.ValidString(got) || got != strings.Repeat("é", technicalLimit/2) {
		t.Fatalf("clipped to %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
	odd := "x" + long
	if got = scrubLine(odd); len(got) != technicalLimit-1 || !utf8.ValidString(got) {
		t.Fatalf("an odd cut: %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
	if got = scrubLine("  a \n\n b\u3000c  "); got != "a b c" {
		t.Fatalf("white space: %q", got)
	}
}

// whmFixture is a move connected with the old server's WHM login: the fake
// WHM holds the broker's key, and the panel holds the login in memory.
func whmFixture(t *testing.T) (*migrationFixture, *whmtest.Server, *whmsource.Sessions) {
	t.Helper()
	whm := whmtest.New()
	t.Cleanup(whm.Close)
	c, err := whmsource.New(whm.Address(), whmsource.Login{Token: whm.Token}, whm.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	line := "restrict ssh-ed25519 AAAA sifruno-migration-" + sourceID
	if err = c.AuthorizeKey(context.Background(), line, sourceID); err != nil {
		t.Fatal(err)
	}
	logins := whmsource.NewSessions()
	logins.Put(sourceID, c, line, time.Now().Add(time.Hour))
	f := newMigrationFixture(t)
	f.broker.via = hostaccounts.ViaWHM
	o := *f.runner.migrationOptions()
	o.WHM = logins
	f.runner.EnableMigrations(o)
	return f, whm, logins
}

// D-0005: on the WHM path every step that asks cPanel carries WHM's own
// answers, fetched through its API; the key is removed over SSH, and WHM's
// API deletes its file; the login is then forgotten.
func TestWHMMoveAsksCPanelThroughWHM(t *testing.T) {
	f, whm, logins := whmFixture(t)
	job := f.migrate(t)
	if job.State != StateSucceeded || job.Migration.Via != hostaccounts.ViaWHM || !job.Migration.KeyRemoved {
		t.Fatalf("job: %+v %+v", job.Migration, job.Error)
	}
	if !slices.Equal(f.broker.cpanel, []string{"plan", "files", "database", "certificate"}) {
		t.Fatalf("steps with WHM's answers: %q", f.broker.cpanel)
	}
	// The site's certificate, with its key, goes to the broker with the
	// certificate step alone.
	if !slices.Equal(f.broker.withSSL, []string{"certificate"}) {
		t.Fatalf("steps that carried the certificate: %q", f.broker.withSSL)
	}
	calls := strings.Join(whm.CallList(), ",")
	for _, want := range []string{"listaccts", "domainuserdata", "php_get_vhost_versions", "uapi_cpanel", "fetch_vhost_ssl_components", "deletesshkey", "listsshkeys"} {
		if !strings.Contains(calls, want) {
			t.Fatalf("WHM was not asked %s: %s", want, calls)
		}
	}
	if ok, _ := whm.Authorized("ssh-ed25519 AAAA sifruno-migration-" + sourceID); ok || logins.Has(sourceID) {
		t.Fatal("the key or the login stayed")
	}
	key := job.Steps[len(job.Steps)-1]
	if key.State != StepDone || !strings.Contains(key.Message, "WHM's API also deleted the key's file") {
		t.Fatalf("key step: %+v", key)
	}
}

// When SSH cannot remove the key, WHM's API removes it, and the step says
// plainly that it is gone and how.
func TestWHMRemovesTheKeyWhenSSHCannot(t *testing.T) {
	f, whm, _ := whmFixture(t)
	f.broker.removedOK, f.broker.detail = false, "The old server did not remove the key: Connection refused."
	job := f.migrate(t)
	key := job.Steps[len(job.Steps)-1]
	if !job.Migration.KeyRemoved || key.State != StepDone || !strings.Contains(key.Message, "WHM's API removed it") || f.broker.cleared != 1 {
		t.Fatalf("key step: %+v removed=%v cleared=%d", key, job.Migration.KeyRemoved, f.broker.cleared)
	}
	if ok, _ := whm.Authorized("ssh-ed25519 AAAA sifruno-migration-" + sourceID); ok {
		t.Fatal("the key is still authorized")
	}
}

// A WHM that answers with something other than its JSON stops the move with
// its own explanation, and the old server's words stay technical.
func TestWHMMoveWithABrokenWHM(t *testing.T) {
	f, whm, _ := whmFixture(t)
	whm.Broken = "LD_Preload detected, refusing to run"
	job := f.migrate(t)
	if job.State != StateFailed || !strings.Contains(job.Error.Why, "did not answer with the data cPanel documents") || strings.Contains(job.Error.Why+job.Error.Next, "LD_Preload") || !strings.Contains(job.Error.Technical, "LD_Preload") {
		t.Fatalf("job: %+v", job.Error)
	}
	if len(f.broker.cpanel) != 0 {
		t.Fatalf("the broker was asked without WHM's answers: %q", f.broker.cpanel)
	}
}

// A panel that restarted no longer holds the login: the move is refused
// before anything is made.
func TestWHMMoveNeedsTheLoginInMemory(t *testing.T) {
	f, _, logins := whmFixture(t)
	logins.Forget(sourceID)
	_, err := f.runner.StartMigration(context.Background(), MigrationInput{Source: sourceID, Username: "shopone"}, "test operator")
	var refusal *Refusal
	if !errors.As(err, &refusal) || !errors.Is(err, ErrConflict) || !strings.Contains(refusal.Detail, "Sign in to WHM again, then start the move.") {
		t.Fatalf("%v", err)
	}
}

// The old site's certificate is copied after the scheduled jobs: the site
// answers https here at once, the certificate manager records where it
// came from, and the copy is compared with the old site over https on both
// sides, the copy through this server's port 443.
func TestMigrationCopiesTheOldSitesCertificate(t *testing.T) {
	f := newMigrationFixture(t)
	withCertificates(t, f.fixture, fakeIssuer{}, fakeInstaller{acc: f.acc})
	until := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	f.broker.certificate = hostaccounts.MigrateCertificateResult{Copied: true, Issuer: "Old CA",
		Certificate: hostaccounts.CertificateState{NotAfter: until.Unix(), Fingerprint: strings.Repeat("ab", 32), Names: "shop.example.test,www.shop.example.test"}}
	job := f.migrate(t)
	if job.State != StateSucceeded {
		t.Fatalf("job: %s %+v", job.State, job.Error)
	}
	i := slices.IndexFunc(job.Steps, func(s Step) bool { return s.Name == StepSSL })
	if i < 1 || job.Steps[i-1].Name != StepCron || job.Steps[i+1].Name != StepVerify || job.Steps[i].Title != "Copy the website's certificate" {
		t.Fatalf("steps: %s", stepStates(job))
	}
	want := "Copied the old server's certificate for shop.example.test, issued by Old CA, valid until 2027-03-01: the site answers https on this server already. The panel replaces it with a Let's Encrypt certificate before then, once the domain points here."
	if job.Steps[i].State != StepDone || job.Steps[i].Message != want {
		t.Fatalf("step: %+v", job.Steps[i])
	}
	if c := job.Migration.Certificate; c == nil || !c.Copied || c.NotAfter != "2027-03-01T12:00:00Z" || c.Issuer != "Old CA" || c.Why != "" {
		t.Fatalf("record: %+v", c)
	}
	if got, ok := f.runner.certificates.(*acme.Manager).CopiedUntil(job.Result.AccountID); !ok || !got.Equal(until) {
		t.Fatalf("not recorded as copied: %v %v", got, ok)
	}
	if job.Result.URL != "https://shop.example.test/" || job.Result.AdminURL != "https://shop.example.test/wp-admin/" {
		t.Fatalf("result: %+v", job.Result)
	}
	if !slices.Contains(f.order.all, "certificate 0001 rev=4") {
		t.Fatalf("order %q", f.order.all)
	}
	https := func(o migrateverify.Options) bool {
		return o.Old == "https://shop.example.test" && o.New == "https://shop.example.test" && o.NewConnect == "127.0.0.1:443" && o.NewClient == "127.0.0.1" && !o.InsecureNewTLS
	}
	if len(f.verify) != 1 || !https(f.verify[0]) {
		t.Fatalf("verify: %+v", f.verify)
	}
	if _, err := f.runner.VerifyMigration(context.Background(), job.ID, "test operator"); err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	if len(f.verify) != 2 || !https(f.verify[1]) {
		t.Fatalf("a later comparison: %+v", f.verify)
	}
}

// A certificate that cannot be copied leaves the site on temporary https and
// the move goes on: the step says why, and that the real certificate follows
// once the domain points here; the old server's own words stay in the
// activity log. Where the broker does not turn it on, the words say http.
func TestMigrationGoesOnWithoutTheCertificate(t *testing.T) {
	follows := " https works on this server with a temporary certificate that browsers warn about. The real one comes by itself after shop.example.test points here."
	overHTTP := " The site uses http on this server until shop.example.test points here; then the panel gets it a certificate by itself."
	for _, c := range []struct {
		name    string
		result  hostaccounts.MigrateCertificateResult
		err     error
		certs   bool
		message string
		log     string
		refused error
	}{
		{name: "expired", certs: true, result: hostaccounts.MigrateCertificateResult{Refused: "expired", Detail: "It expired on 2026-10-01."},
			message: "The old server's certificate was not copied. It expired on 2026-10-01." + follows},
		{name: "none", certs: true, message: "The old server has no certificate for shop.example.test." + follows},
		{name: "certificates off", result: hostaccounts.MigrateCertificateResult{Refused: "self_signed", Detail: "It is self-signed, so visitors' browsers would warn about it."},
			message: "The old server's certificate was not copied. It is self-signed, so visitors' browsers would warn about it. https works on this server with a temporary certificate that browsers warn about. No real one replaces it, because certificates are not set up here."},
		{name: "no temporary https", certs: true, refused: hostaccounts.ErrNotFound, message: "The old server has no certificate for shop.example.test." + overHTTP, log: "Temporary https was not turned on"},
		{name: "a long reason", certs: true, result: hostaccounts.MigrateCertificateResult{Refused: "unusable", Detail: strings.Repeat("x", 600)},
			message: ("The old server's certificate was not copied. " + strings.Repeat("x", 600))[:technicalLimit-len(overTemporaryHTTPS)] + overTemporaryHTTPS},
		{name: "a failing cPanel tool", certs: true, err: &hostaccounts.MigrationError{Step: "cpanel_tool", Output: "whmapi1: refused to run"},
			message: "The old server's certificate was not copied: " + cpanelTools.why + follows, log: "whmapi1: refused to run"},
	} {
		f := newMigrationFixture(t)
		if c.certs {
			withCertificates(t, f.fixture, fakeIssuer{}, fakeInstaller{acc: f.acc})
		}
		f.broker.certificate, f.broker.certErr = c.result, c.err
		f.broker.temporaryErr = c.refused
		job := f.migrate(t)
		i := slices.IndexFunc(job.Steps, func(s Step) bool { return s.Name == StepSSL })
		if job.State != StateSucceeded || job.Steps[i].State != StepSkipped || job.Steps[i].Message != c.message {
			t.Errorf("%s: %s %+v", c.name, job.State, job.Steps[i])
			continue
		}
		if m := job.Migration; m.Certificate == nil || m.Certificate.Copied || m.Certificate.Why == "" || strings.Contains(m.Certificate.Why, "refused to run") {
			t.Errorf("%s: record %+v", c.name, m.Certificate)
		}
		if !slices.Equal(f.broker.temporary, []string{"0001 rev=4"}) {
			t.Errorf("%s: temporary https asked for %q", c.name, f.broker.temporary)
		}
		state := " https works on this server with a temporary certificate that browsers warn about."
		if c.refused != nil {
			state = " Until the real certificate is installed, the website uses http."
		}
		if why := job.Migration.Certificate; why != nil && !strings.HasSuffix(why.Why, state) {
			t.Errorf("%s: record says %q", c.name, why.Why)
		}
		if job.Result.URL != "http://shop.example.test/" || len(f.verify) != 1 || f.verify[0].New != "http://shop.example.test" || f.verify[0].NewConnect != "127.0.0.1:80" {
			t.Errorf("%s: result %+v verify %+v", c.name, job.Result, f.verify)
		}
		if c.log != "" && !slices.ContainsFunc(job.Migration.Activity, func(a Activity) bool { return strings.Contains(a.What, c.log) }) {
			t.Errorf("%s: activity %+v", c.name, job.Migration.Activity)
		}
	}
}

// The old home page sends visitors to https, where the copy answers with the
// temporary certificate the comparison does not trust: the result says that
// this is why, and what to do, and only then.
func TestMigrationComparisonExplainsTemporaryHTTPS(t *testing.T) {
	for _, c := range []struct {
		name, followed string
		refused        error
		explained      bool
	}{
		{name: "followed to https", followed: "https://shop.example.test", explained: true},
		{name: "compared over http"},
		{name: "followed to www", followed: "http://www.shop.example.test"},
		{name: "no temporary https", followed: "https://shop.example.test", refused: hostaccounts.ErrNotFound},
	} {
		f := newMigrationFixture(t)
		f.broker.temporaryErr = c.refused
		f.verdict = migrateverify.Report{FollowedOrigin: c.followed, Verdict: "CUTOVER BLOCKED", Counts: migrateverify.Counts{PagesCompared: 2, PagesFail: 2}}
		job := f.migrate(t)
		v := job.Migration.Verify
		if v == nil || v.Why == "" || v.Next == "" || strings.Contains(v.Why, "temporary certificate") != c.explained || job.Migration.Gate != GateClosed {
			t.Errorf("%s: verify %+v gate %s", c.name, v, job.Migration.Gate)
		}
	}
}

// A moved website keeps www.<domain> in its Domains, as an Alias, whenever
// the old site answered for it, from every Source: OpenLiteSpeed serves
// www. from the site's own vhost, and Cutover names its DNS record, but the
// Let's Encrypt certificate names only the Main domain and the Aliases.
func TestMovedWebsiteKeepsItsWWWForm(t *testing.T) {
	for _, via := range []string{"", hostaccounts.ViaWHM, hostaccounts.ViaArchive, hostaccounts.ViaServer} {
		var f *migrationFixture
		if via == hostaccounts.ViaWHM {
			f, _, _ = whmFixture(t)
		} else {
			f = newMigrationFixture(t)
		}
		var job Job
		switch via {
		case hostaccounts.ViaServer:
			var err error
			if job, err = f.migrateServer(t, "blog.example.test"); err != nil {
				t.Fatal(err)
			}
		case hostaccounts.ViaArchive:
			f.broker.via, f.broker.pinned = hostaccounts.ViaArchive, false
			job = f.migrate(t)
		default:
			job = f.migrate(t)
		}
		if job.State != StateSucceeded {
			t.Fatalf("via %q: %+v %+v", via, job, job.Error)
		}
		www := "www." + job.Domain
		if len(f.broker.domains) != 1 || !slices.Equal(f.broker.domains[0].Aliases, []string{www}) || len(f.broker.domains[0].Redirects) != 0 {
			t.Fatalf("via %q: domains %+v", via, f.broker.domains)
		}
		// After the site is live with PHP, before its files arrive.
		web := slices.IndexFunc(f.order.all, func(c string) bool { return strings.HasPrefix(c, "web 0001 ") })
		domains := slices.Index(f.order.all, "domains 0001 "+www+" rev=2")
		if web < 0 || domains != web+1 || f.order.all[domains+1] != "files 0001 rev=3" {
			t.Fatalf("via %q: order %q", via, f.order.all)
		}
		var message string
		for _, s := range job.Steps {
			if s.Name == StepWeb {
				message = s.Message
			}
		}
		if !strings.Contains(message, "It answers for "+www+" too.") {
			t.Fatalf("via %q: web step %q", via, message)
		}
	}
	// Not for a site that did not answer for www., nor for a domain that
	// is itself a www. name.
	for _, c := range []struct {
		domain string
		www    bool
	}{{"shop.example.test", false}, {"www.shop.example.test", true}} {
		f := newMigrationFixture(t)
		f.broker.plan.Domain, f.broker.plan.WWW = c.domain, c.www
		if job := f.migrate(t); job.State != StateSucceeded || len(f.broker.domains) != 0 {
			t.Errorf("%s www=%v: %s, domains %+v", c.domain, c.www, job.State, f.broker.domains)
		}
	}
	// A refused change does not stop the move: a note says what to do
	// before cutover, and keeps the gate closed until a person accepts it.
	f := newMigrationFixture(t)
	f.broker.domainsErr = hostaccounts.ErrDomainTaken
	job := f.migrate(t)
	if job.State != StateSucceeded || job.Migration.Gate != GateClosed ||
		!slices.ContainsFunc(job.Migration.Notes, func(n string) bool {
			return strings.Contains(n, "www.shop.example.test was not added to the website's Domains") && strings.Contains(n, "Domains and SSL page")
		}) {
		t.Fatalf("refused: %s gate %s notes %q", job.State, job.Migration.Gate, job.Migration.Notes)
	}
}

// A move onto a server without the old site's PHP version must name a way on
// that exists on a fresh server: the move form's own choice to install the
// version first, not a website's Settings page, which a server with no
// website does not have.
func TestPHPGoneNamesTheMoveFormsInstallChoice(t *testing.T) {
	e := phpGone("8.1", "installed: 8.3")
	if strings.Contains(e.next, "Settings page") {
		t.Fatalf("next points to a page a fresh server lacks: %q", e.next)
	}
	if !strings.Contains(e.next, "choose to install PHP 8.1") {
		t.Fatalf("next does not name the move's install choice: %q", e.next)
	}
}

// A move saves "succeeded" or "failed" and only then compares the copy and
// removes its key, so a panel that stops in between leaves those steps
// open in a job no restart used to touch.
func TestRestartClosesAMoveStoppedInItsLastSteps(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "wizard")
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	at := func(j Job, name string) int {
		t.Helper()
		for i, s := range j.Steps {
			if s.Name == name {
				return i
			}
		}
		t.Fatalf("no step %q", name)
		return -1
	}
	move := func(letter, state, via string, edit func(*Job)) Job {
		j := newKindJob(strings.Repeat(letter, 32), KindMigration, letter+".example", "local-operator", old)
		j.State = state
		for i := range j.Steps {
			j.Steps[i].State = StepDone
		}
		j.Migration = &Migration{Source: strings.Repeat("5", 32), SourceHost: "old.example.net", SourceUser: "olduser", Via: via, Gate: GateClosed,
			Databases: []string{}, DatabaseUsers: []string{}, Tables: []TableDifference{}, Notes: []string{}, Probes: []migrateverify.Probe{}, Activity: []Activity{}}
		if state == StateSucceeded {
			j.Result = &Result{URL: "http://" + j.Domain + "/"}
		}
		edit(&j)
		return j
	}
	step := func(j *Job, name, state string) { j.Steps[at(*j, name)].State = state }
	green := func() *VerifySummary {
		return &VerifySummary{Ran: true, CutoverAllowed: true, Verdict: "The copy matches the old site.", Problems: []string{}, Lines: []string{}, FinishedAt: timestamp(old)}
	}
	comparing := move("a", StateSucceeded, hostaccounts.ViaWHM, func(j *Job) { step(j, StepVerify, StepRunning); step(j, StepKey, StepPending) })
	notCompared := move("b", StateSucceeded, hostaccounts.ViaWHM, func(j *Job) { step(j, StepVerify, StepPending); step(j, StepKey, StepPending) })
	removing := move("c", StateSucceeded, hostaccounts.ViaWHM, func(j *Job) {
		j.Migration.Verify, j.Migration.Gate = green(), GateOpen
		step(j, StepKey, StepRunning)
	})
	failed := move("d", StateFailed, hostaccounts.ViaServer, func(j *Job) {
		step(j, StepFiles, StepFailed)
		for _, name := range []string{StepDatabase, StepCron, StepSSL, StepVerify} {
			step(j, name, StepSkipped)
		}
		step(j, StepKey, StepRunning)
		j.Error = &Failure{Step: StepFiles, What: "The files were not copied.", Why: "why", Next: "next"}
	})
	archive := move("e", StateSucceeded, hostaccounts.ViaArchive, func(j *Job) {
		j.Migration.Verify, j.Migration.Gate = green(), GateOpen
		step(j, StepKey, StepPending)
	})
	again := move("f", StateSucceeded, hostaccounts.ViaWHM, func(j *Job) {
		j.Migration.Verify, j.Migration.Gate, j.Migration.KeyRemoved = &VerifySummary{Running: true, Problems: []string{}, Lines: []string{}}, GateOpen, true
	})
	accepted := move("0", StateSucceeded, hostaccounts.ViaWHM, func(j *Job) {
		j.Migration.Verify, j.Migration.Gate, j.Migration.KeyRemoved = &VerifySummary{Running: true, Problems: []string{}, Lines: []string{}}, GateAccepted, true
	})
	whole := move("1", StateSucceeded, hostaccounts.ViaWHM, func(j *Job) {
		j.Migration.Verify, j.Migration.Gate, j.Migration.KeyRemoved = green(), GateOpen, true
	})
	// A website made here, not moved: its record has no such steps.
	made := newJob(strings.Repeat("2", 32), "made.example", "local-operator", old)
	made.State = StateSucceeded
	for _, j := range []Job{comparing, notCompared, removing, failed, archive, again, accepted, whole, made} {
		if err = store.put(j); err != nil {
			t.Fatal(err)
		}
	}
	const (
		copied  = "source=done php=done account=done web=done files=done database=done cron=done ssl=done "
		keyLine = " Remove the line ending in sifruno-migration-55555555555555555555555555555555 from /root/.ssh/authorized_keys on old.example.net."
	)
	get := func(j Job) Job {
		t.Helper()
		got, ok := store.Get(j.ID)
		if !ok {
			t.Fatalf("job %s is gone", j.ID)
		}
		return got
	}
	message := func(j Job, name string) string { return j.Steps[at(j, name)].Message }
	stopped := func(j Job) bool {
		v := j.Migration.Verify
		return v != nil && !v.Running && !v.Ran && v.Verdict == restartVerdict && v.Why == restartVerifyWhy && v.Next == "Press Compare again." && v.FinishedAt != "" && v.Problems != nil && v.Lines != nil
	}
	var first string
	for round := range 2 { // the second open reads what the first one saved, and changes nothing
		if store, err = OpenStore(dir); err != nil {
			t.Fatal(err)
		}
		for _, j := range []Job{comparing, notCompared} {
			got := get(j)
			if got.State != StateSucceeded || got.Error != nil || got.Result == nil || got.Result.URL != j.Result.URL {
				t.Fatalf("%s: the move's own outcome changed: %+v", j.Domain, got)
			}
			if stepStates(got) != copied+"verify=failed key=failed" || message(got, StepVerify) != restartVerdict || message(got, StepKey) != restartKey+keyLine {
				t.Fatalf("%s: %s / %q / %q", j.Domain, stepStates(got), message(got, StepVerify), message(got, StepKey))
			}
			if !stopped(got) || got.Migration.Gate != GateClosed || got.Migration.KeyRemoved || got.UpdatedAt == j.UpdatedAt {
				t.Fatalf("%s: %+v %+v", j.Domain, got.Migration.Verify, got.Migration)
			}
			if ended := got.Steps[at(got, StepKey)].FinishedAt; ended == "" || ended != got.UpdatedAt {
				t.Fatalf("%s: the key step ended at %q, the job changed at %q", j.Domain, ended, got.UpdatedAt)
			}
		}
		// The comparison had ended green; only the key step was open.
		got := get(removing)
		if stepStates(got) != copied+"verify=done key=failed" || message(got, StepKey) != restartKey+keyLine || got.Migration.Gate != GateOpen || !got.Migration.Verify.Ran || got.Migration.Verify.Verdict != "The copy matches the old site." {
			t.Fatalf("removing: %s / %q / %+v", stepStates(got), message(got, StepKey), got.Migration)
		}
		// A failed move was removing its key: no comparison is invented for it.
		got = get(failed)
		if got.State != StateFailed || got.Error == nil || got.Error.Step != StepFiles || got.Error.What != "The files were not copied." || got.Migration.Verify != nil {
			t.Fatalf("failed: %+v %+v %+v", got, got.Error, got.Migration.Verify)
		}
		if stepStates(got) != "source=done php=done account=done web=done files=failed database=skipped cron=skipped ssl=skipped verify=skipped key=failed" || message(got, StepKey) != restartKey+keyLine {
			t.Fatalf("failed: %s / %q", stepStates(got), message(got, StepKey))
		}
		// An uploaded backup has no key on any server, only a file here.
		got = get(archive)
		if stepStates(got) != copied+"verify=done key=failed" || message(got, StepKey) != restartArchive || strings.Contains(message(got, StepKey), "authorized_keys") {
			t.Fatalf("archive: %s / %q", stepStates(got), message(got, StepKey))
		}
		// Compare again was running: it can be pressed again, and a gate
		// that stood open on the comparison it replaced is closed.
		got = get(again)
		if !stopped(got) || got.Migration.Gate != GateClosed || stepStates(got) != copied+"verify=done key=done" || !got.Migration.KeyRemoved {
			t.Fatalf("again: %+v %+v %s", got.Migration.Verify, got.Migration, stepStates(got))
		}
		// What a person accepted stays accepted.
		got = get(accepted)
		if !stopped(got) || got.Migration.Gate != GateAccepted {
			t.Fatalf("accepted: %+v %s", got.Migration.Verify, got.Migration.Gate)
		}
		// Nothing was open in these two.
		got = get(whole)
		if got.UpdatedAt != whole.UpdatedAt || stepStates(got) != copied+"verify=done key=done" || got.Migration.Gate != GateOpen || !got.Migration.Verify.Ran {
			t.Fatalf("whole: %+v %s", got, stepStates(got))
		}
		got = get(made)
		if got.UpdatedAt != made.UpdatedAt || got.State != StateSucceeded || stepStates(got) != stepStates(made) {
			t.Fatalf("made: %+v %s", got, stepStates(got))
		}
		raw, rerr := os.ReadFile(filepath.Join(dir, storeFile))
		if rerr != nil {
			t.Fatal(rerr)
		}
		if round == 0 {
			first = string(raw)
		} else if string(raw) != first {
			t.Fatal("the second open changed the job file")
		}
	}
	// With the comparison closed, Compare again is accepted, not refused
	// as "running already".
	if v := get(again).Migration.Verify; v.Running {
		t.Fatal("the comparison still counts as running")
	}
}

// livePause holds a move's run in its last steps, so a test can act while
// the run is live without sleeping. A held comparison waits until its
// release is closed; the key step, when held, waits at the broker.
type livePause struct {
	// compared gets each comparison's number, from 0, as it starts: the
	// move's own first, then those Compare again starts.
	compared chan int
	release  map[int]chan struct{}
	// keyAt gets a value when the key step reaches the broker; closing key
	// lets it go on.
	keyAt chan struct{}
	key   chan struct{}
	// stop is closed when the test ends, so nothing is left waiting.
	stop chan struct{}
}

// pausedBroker is the fixture's broker with its FinishMigration held.
type pausedBroker struct {
	*fakeMigrationBroker
	p *livePause
}

func (b *pausedBroker) FinishMigration(ctx context.Context, id string, in hostaccounts.MigrationFinishInput, actor string) (hostaccounts.MigrationFinishResult, error) {
	b.p.keyAt <- struct{}{}
	select {
	case <-b.p.key:
	case <-b.p.stop:
	}
	return b.fakeMigrationBroker.FinishMigration(ctx, id, in, actor)
}

// pauseMove holds the comparisons numbered in hold and, with holdKey, the
// key step. It must be called before the move starts. A comparison answers
// the fixture's verdict as it is when the comparison starts.
func pauseMove(t *testing.T, f *migrationFixture, holdKey bool, hold ...int) *livePause {
	t.Helper()
	p := &livePause{compared: make(chan int, 16), release: map[int]chan struct{}{}, keyAt: make(chan struct{}, 1), key: make(chan struct{}), stop: make(chan struct{})}
	for _, n := range hold {
		p.release[n] = make(chan struct{})
	}
	var mu sync.Mutex
	calls := 0
	o := *f.runner.migrationOptions()
	if holdKey {
		o.Broker = &pausedBroker{fakeMigrationBroker: f.broker, p: p}
	}
	o.Verify = func(context.Context, migrateverify.Options) (migrateverify.Report, error) {
		mu.Lock()
		n, report := calls, f.verdict
		calls++
		mu.Unlock()
		p.compared <- n
		if wait, ok := p.release[n]; ok {
			select {
			case <-wait:
			case <-p.stop:
			}
		}
		return report, nil
	}
	f.runner.EnableMigrations(o)
	t.Cleanup(func() {
		close(p.stop)
		f.runner.Wait()
	})
	return p
}

// startMove starts the fixture's move and returns its job ID.
func startMove(t *testing.T, f *migrationFixture) string {
	t.Helper()
	job, err := f.runner.StartMigration(context.Background(), MigrationInput{Source: sourceID, Username: "shopone"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	return job.ID
}

func (f *migrationFixture) job(t *testing.T, id string) Job {
	t.Helper()
	j, ok := f.runner.Get(id)
	if !ok || j.Migration == nil {
		t.Fatalf("job %s is gone", id)
	}
	return j
}

// activityOf lists the activity rows that start with prefix.
func activityOf(j Job, prefix string) []Activity {
	var rows []Activity
	for _, a := range j.Migration.Activity {
		if strings.HasPrefix(a.What, prefix) {
			rows = append(rows, a)
		}
	}
	return rows
}

const (
	askedToCompare = "Asked to compare the copy with the old site again."
	markedReady    = "Marked the website ready for cutover."
	acceptedLines  = "Accepted the red lines and opened the cutover gate"
	finishedLive   = "The move is still running"
)

// refusedWhileLive checks an admin action the move refused because its own
// run was still saving the record.
func refusedWhileLive(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), finishedLive) || !strings.Contains(err.Error(), "nothing was changed") || !strings.Contains(err.Error(), "then try again") {
		t.Fatalf("%s while the move was live: %v", what, err)
	}
}

// ownStepsKept checks that the move's own last steps reached the record.
func ownStepsKept(t *testing.T, j Job) {
	t.Helper()
	if j.State != StateSucceeded || !strings.HasSuffix(stepStates(j), "verify=done key=done") || !j.Migration.KeyRemoved || j.Migration.Verify == nil || !j.Migration.Verify.Ran || j.Migration.Verify.Running {
		t.Fatalf("the move's own steps were lost: %s %+v %+v", stepStates(j), j.Migration.Verify, j.Migration)
	}
	if last := j.Migration.Activity[len(j.Migration.Activity)-1].What; !strings.Contains(last, "no longer accepts the move key") {
		t.Fatalf("the key step's activity row was lost: %q", last)
	}
}

// A move saves "succeeded" before it compares the copy and removes its
// key, and the page offers its actions from then on. Every save of the run
// writes the run's own copy of the record, so an admin's change saved in
// between, answered 200, used to be dropped by the run's next save. Each
// case first checks that nothing answered as done was lost, then that the
// action was refused while the run was live (the guard), that the run's
// own steps reached the record, and that the action works once the run
// has ended.
func TestAdminActionsDuringTheMovesLastStepsAreNeverLost(t *testing.T) {
	t.Run("mark ready while the key is removed", func(t *testing.T) {
		f := newMigrationFixture(t)
		p := pauseMove(t, f, true)
		id := startMove(t, f)
		<-p.keyAt // compared green: the gate is open, the key step runs
		if g := f.job(t, id).Migration.Gate; g != GateOpen {
			t.Fatalf("gate during the key step: %s", g)
		}
		ready, err := f.runner.ReadyMigration(context.Background(), id, "test operator")
		close(p.key)
		f.runner.Wait()
		got := f.job(t, id)
		if err == nil && (got.Migration.Gate != GateReady || !slices.Equal(got.Migration.DNS, ready.Migration.DNS) || len(activityOf(got, markedReady)) != 1) {
			t.Fatalf("lost update: Mark ready answered gate %s with %d DNS records while the move removed its key, but the move's next save dropped it: the record says gate %s, DNS %v, %d ready rows in its activity",
				ready.Migration.Gate, len(ready.Migration.DNS), got.Migration.Gate, got.Migration.DNS, len(activityOf(got, markedReady)))
		}
		refusedWhileLive(t, "Mark ready", err)
		if got.Migration.Gate != GateOpen || len(got.Migration.DNS) != 0 || len(activityOf(got, markedReady)) != 0 {
			t.Fatalf("a refused Mark ready changed the record: %+v", got.Migration)
		}
		ownStepsKept(t, got)
		// Once the move has ended, the same action is taken and kept.
		if _, err = f.runner.ReadyMigration(context.Background(), id, "test operator"); err != nil {
			t.Fatalf("Mark ready after the move ended: %v", err)
		}
		if got = f.job(t, id); got.Migration.Gate != GateReady || len(got.Migration.DNS) != 2 || len(activityOf(got, markedReady)) != 1 {
			t.Fatalf("after the move ended: %+v", got.Migration)
		}
	})

	t.Run("accept the red lines while the key is removed", func(t *testing.T) {
		f := newMigrationFixture(t)
		f.verdict = migrateverify.Report{Verdict: "CUTOVER LOCKED: 1 failed check(s)", Counts: migrateverify.Counts{PagesCompared: 3, PagesFail: 1}}
		p := pauseMove(t, f, true)
		id := startMove(t, f)
		<-p.keyAt // compared red: the gate is closed, the key step runs
		if m := f.job(t, id).Migration; m.Gate != GateClosed || m.Verify == nil || !m.Verify.Ran {
			t.Fatalf("during the key step: %+v", m)
		}
		accepted, err := f.runner.AcceptMigration(context.Background(), id, "The shop page error is a known plugin issue", "test operator")
		close(p.key)
		f.runner.Wait()
		got := f.job(t, id)
		if err == nil && (got.Migration.Gate != GateAccepted || got.Migration.Accepted == nil || len(activityOf(got, acceptedLines)) != 1) {
			t.Fatalf("lost update: Accept answered gate %s, accepted by %q, while the move removed its key, but the move's next save dropped it: the record says gate %s, accepted %+v, %d acceptance rows in its activity",
				accepted.Migration.Gate, accepted.Migration.Accepted.Actor, got.Migration.Gate, got.Migration.Accepted, len(activityOf(got, acceptedLines)))
		}
		refusedWhileLive(t, "Accept", err)
		if got.Migration.Gate != GateClosed || got.Migration.Accepted != nil || len(activityOf(got, acceptedLines)) != 0 {
			t.Fatalf("a refused Accept changed the record: %+v", got.Migration)
		}
		ownStepsKept(t, got)
		if _, err = f.runner.AcceptMigration(context.Background(), id, "The shop page error is a known plugin issue", "test operator"); err != nil {
			t.Fatalf("Accept after the move ended: %v", err)
		}
		if got = f.job(t, id); got.Migration.Gate != GateAccepted || got.Migration.Accepted == nil || len(activityOf(got, acceptedLines)) != 1 {
			t.Fatalf("after the move ended: %+v", got.Migration)
		}
	})

	t.Run("compare again during the move's own comparison", func(t *testing.T) {
		f := newMigrationFixture(t)
		p := pauseMove(t, f, true, 0, 1)
		id := startMove(t, f)
		if n := <-p.compared; n != 0 {
			t.Fatalf("comparison %d", n)
		}
		// The record says succeeded, with no comparison yet: the page
		// offers Compare again.
		if got := f.job(t, id); got.State != StateSucceeded || got.Migration.Verify != nil {
			t.Fatalf("during the move's comparison: %s %+v", got.State, got.Migration.Verify)
		}
		_, err := f.runner.VerifyMigration(context.Background(), id, "test operator")
		if err == nil {
			if n := <-p.compared; n != 1 { // the second comparison is held
				t.Fatalf("comparison %d", n)
			}
		}
		close(p.release[0])
		<-p.keyAt // the move saved the end of its comparison and began the key step
		got := f.job(t, id)
		// A second comparison, if one started, still runs, so the record
		// must still say so.
		if err == nil && (got.Migration.Verify == nil || !got.Migration.Verify.Running || len(activityOf(got, askedToCompare)) != 1) {
			t.Fatalf("lost update: Compare again answered 200 and its comparison still runs, but the move's next save dropped it: the record says running=%v, %d \"asked to compare\" rows in its activity",
				got.Migration.Verify != nil && got.Migration.Verify.Running, len(activityOf(got, askedToCompare)))
		}
		refusedWhileLive(t, "Compare again", err)
		if len(activityOf(got, askedToCompare)) != 0 {
			t.Fatalf("a refused Compare again changed the record: %+v", got.Migration.Activity)
		}
		close(p.release[1])
		close(p.key)
		f.runner.Wait()
		got = f.job(t, id)
		ownStepsKept(t, got)
		// Once the move has ended, Compare again runs and is kept.
		if _, err = f.runner.VerifyMigration(context.Background(), id, "test operator"); err != nil {
			t.Fatalf("Compare again after the move ended: %v", err)
		}
		f.runner.Wait()
		got = f.job(t, id)
		if len(activityOf(got, askedToCompare)) != 1 || len(activityOf(got, "The comparison finished: ")) != 1 || got.Migration.Verify.Running || got.Migration.Gate != GateOpen {
			t.Fatalf("after the move ended: %+v %+v", got.Migration.Verify, got.Migration.Activity)
		}
	})

	t.Run("delete the site while the key is removed", func(t *testing.T) {
		f := newMigrationFixture(t)
		p := pauseMove(t, f, true)
		id := startMove(t, f)
		<-p.keyAt
		live := f.job(t, id)
		a := f.acc.accounts[0]
		if _, err := f.runner.RemoveSite(context.Background(), live.Result.AccountID, "shop.example.test", a.Revision, "test operator"); err != nil {
			t.Fatal(err)
		}
		if got := f.job(t, id); got.RemovedAt == "" || got.DeleteRevision != a.Revision {
			t.Fatalf("the delete did not mark the job: %+v", got)
		}
		close(p.key)
		f.runner.Wait()
		got := f.job(t, id)
		listed := slices.ContainsFunc(f.runner.Succeeded(), func(j Job) bool { return j.ID == id })
		if got.RemovedAt == "" || got.DeleteRevision != a.Revision || listed {
			t.Fatalf("lost update: the site was deleted while the move removed its key, but the move's next save dropped the delete's marks: removed_at %q, delete_revision %d, listed in Websites %v",
				got.RemovedAt, got.DeleteRevision, listed)
		}
		ownStepsKept(t, got)
	})
}

// Mark ready waits for a running comparison: the comparison decides the
// gate, and a gate marked ready stays ready whatever it finds.
func TestMarkReadyWaitsForARunningComparison(t *testing.T) {
	f := newMigrationFixture(t)
	p := pauseMove(t, f, false, 1)
	id := startMove(t, f)
	f.runner.Wait()
	if g := f.job(t, id).Migration.Gate; g != GateOpen {
		t.Fatalf("gate: %s", g)
	}
	// The second comparison finds a difference.
	f.verdict = migrateverify.Report{Verdict: "CUTOVER LOCKED: 1 failed check(s)", Counts: migrateverify.Counts{PagesCompared: 3, PagesFail: 1}}
	if _, err := f.runner.VerifyMigration(context.Background(), id, "test operator"); err != nil {
		t.Fatal(err)
	}
	<-p.compared // the move's own
	<-p.compared // Compare again's, held
	_, err := f.runner.ReadyMigration(context.Background(), id, "test operator")
	close(p.release[1])
	f.runner.Wait()
	got := f.job(t, id)
	if err == nil || got.Migration.Gate == GateReady {
		t.Fatalf("marked ready while a comparison ran (%v): the gate is %s over the verdict %q", err, got.Migration.Gate, got.Migration.Verify.Verdict)
	}
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "comparison is running") || !strings.Contains(err.Error(), "Wait for it to finish") {
		t.Fatalf("refusal: %v", err)
	}
	if got.Migration.Gate != GateClosed || len(activityOf(got, markedReady)) != 0 {
		t.Fatalf("after the comparison: %+v", got.Migration)
	}
}

// Compare again checks and records a running comparison in one step, so
// presses that arrive together start one comparison.
func TestCompareAgainStartsOneComparisonAtATime(t *testing.T) {
	f := newMigrationFixture(t)
	p := pauseMove(t, f, false, 1, 2, 3, 4, 5, 6, 7, 8)
	id := startMove(t, f)
	f.runner.Wait()
	<-p.compared // the move's own
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() { _, errs[i] = f.runner.VerifyMigration(context.Background(), id, "test operator") })
	}
	wg.Wait()
	started := 0
	for _, err := range errs {
		switch {
		case err == nil:
			started++
		case !errors.Is(err, ErrConflict):
			t.Fatalf("Compare again: %v", err)
		}
	}
	if started != 1 {
		t.Fatalf("%d of 8 presses started a comparison", started)
	}
	for n := 1; n <= 8; n++ {
		close(p.release[n])
	}
	f.runner.Wait()
	got := f.job(t, id)
	if len(activityOf(got, askedToCompare)) != 1 || len(activityOf(got, "The comparison finished: ")) != 1 {
		t.Fatalf("activity: %+v", got.Migration.Activity)
	}
}

// CyberPanel has no account name of the old server's to keep, and Plesk's may
// not be one this server takes.
func TestMoveClaimsNoOldAccountName(t *testing.T) {
	for panel, same := range map[string]bool{"": true, hostaccounts.PanelDirectAdmin: true, hostaccounts.PanelCyberPanel: false, hostaccounts.PanelPlesk: false} {
		f := newMigrationFixture(t)
		f.broker.via, f.broker.pinned = hostaccounts.ViaArchive, false
		f.broker.archive = &hostaccounts.MigrationArchive{User: "shopone", Domain: "shop.example.test", Panel: panel}
		job := f.migrate(t)
		var message string
		for _, s := range job.Steps {
			if s.Name == StepAccount {
				message = s.Message
			}
		}
		if job.State != StateSucceeded || !strings.HasPrefix(message, "Created the hosting account shopone") || strings.Contains(message, "same name as on the old server") != same {
			t.Errorf("panel %q: %s %q", panel, job.State, message)
		}
	}
}

// A backup that was read and is refused says why; the file is not doubted.
func TestRefusedBackupGivesNoAdviceAboutTheFile(t *testing.T) {
	got := ExplainMigration(&hostaccounts.MigrationError{Step: "archive_refused", Detail: "The reason."}, "press Upload")
	if got.Why != "The backup file could not be used. The reason." || strings.Contains(got.Next, "whole file") || !strings.Contains(got.Next, "Do what the message says") {
		t.Fatalf("%+v", got)
	}
}
