package api

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sifruno/internal/cpsource"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/migrateverify"
	"sifruno/internal/whmsource"
	"sifruno/internal/whmsource/whmtest"
	"sifruno/internal/wizard"
)

var testSourceID = strings.Repeat("e", 32)

// migrationSpy is the broker's migration surface: one old server, whose
// host key the admin confirms, with one account.
type migrationSpy struct {
	logins   *whmsource.Sessions // the panel's, for a test that restarts it
	pinned   bool
	finished int
	via      string
	host     string
	removed  bool
	// accountsErr is what listing the old server's accounts answers.
	accountsErr error
	stale       []hostaccounts.StaleMigrationKey
	cleared     []string
	// uploaded is the last backup file's bytes.
	uploaded string
	// typed is the database a plan was asked to carry, as typed in.
	typed *hostaccounts.TypedDatabase
	// zone is the old DNS zone a plan answers.
	zone string
}

func (m *migrationSpy) view() hostaccounts.Migration {
	v := hostaccounts.Migration{ID: testSourceID, Host: cmp.Or(m.host, "old.example.test"), Port: 22, PublicKey: "restrict ssh-ed25519 AAAA sifruno-migration-" + testSourceID,
		InstallCommand: "echo 'restrict ssh-ed25519 AAAA' >> /root/.ssh/authorized_keys", HostKeys: []hostaccounts.MigrationHostKey{{Type: "ssh-ed25519", Fingerprint: "SHA256:abc"}}}
	if m.pinned {
		v.Pinned = "SHA256:abc"
	}
	v.Via = m.via
	v.ExpiresAt = time.Now().Add(24 * time.Hour)
	return v
}
func (m *migrationSpy) OpenMigration(_ context.Context, in hostaccounts.MigrationOpenInput, _ string) (hostaccounts.Migration, error) {
	if in.Host == "bad host" {
		return hostaccounts.Migration{}, hostaccounts.ErrInvalid
	}
	m.via, m.host = in.Via, in.Host
	return m.view(), nil
}
func (m *migrationSpy) OpenArchiveMigration(_ context.Context, in hostaccounts.MigrationArchiveInput, body io.Reader, _ string) (hostaccounts.Migration, error) {
	data, err := io.ReadAll(body)
	if err != nil || int64(len(data)) != in.Size {
		return hostaccounts.Migration{}, hostaccounts.ErrInvalid
	}
	m.uploaded = string(data)
	if strings.HasPrefix(m.uploaded, "not a backup") {
		return hostaccounts.Migration{}, &hostaccounts.MigrationError{Step: "archive", Detail: "The file is not a cPanel account backup."}
	}
	return hostaccounts.Migration{ID: testSourceID, Via: hostaccounts.ViaArchive, HostKeys: []hostaccounts.MigrationHostKey{}, ExpiresAt: time.Now().Add(24 * time.Hour),
		Archive: &hostaccounts.MigrationArchive{User: "shopone", Domain: "shop.example.test", Databases: []string{"shopone_wp"}, Bytes: in.Size, Home: "/home/shopone"}}, nil
}
func (m *migrationSpy) GetMigration(context.Context, string) (hostaccounts.Migration, error) {
	return m.view(), nil
}
func (m *migrationSpy) PinMigrationHostKey(_ context.Context, _ string, in hostaccounts.MigrationPinInput, _ string) (hostaccounts.Migration, error) {
	if in.Fingerprint != "SHA256:abc" {
		return hostaccounts.Migration{}, &hostaccounts.MigrationError{Step: "host_key"}
	}
	m.pinned = true
	return m.view(), nil
}
func (m *migrationSpy) MigrationAccounts(context.Context, string) ([]cpsource.Account, error) {
	if !m.pinned {
		return nil, &hostaccounts.MigrationError{Step: "host_key", Detail: "not confirmed"}
	}
	if m.accountsErr != nil {
		return nil, m.accountsErr
	}
	return []cpsource.Account{{User: "shopone", Domain: "shop.example.test", DiskUsedMiB: 14}}, nil
}
func (m *migrationSpy) MigrationSites(context.Context, string) ([]hostaccounts.MigrationSite, error) {
	if !m.pinned {
		return nil, &hostaccounts.MigrationError{Step: "host_key", Detail: "not confirmed"}
	}
	return []hostaccounts.MigrationSite{{Domain: "blog.example.test", Server: "nginx", Where: "/etc/nginx/conf.d/blog.conf line 1", DocRoot: "/var/www/blog", Owner: "nginx", Account: "blog", PHP: "8.2", Movable: true}}, nil
}
func (m *migrationSpy) PlanMigration(_ context.Context, _ string, in hostaccounts.MigrationPlanInput, _ string) (hostaccounts.MigrationPlan, error) {
	if in.TypedDatabase != nil {
		typed := *in.TypedDatabase
		m.typed = &typed
	}
	return hostaccounts.MigrationPlan{Username: "shopone", Domain: "shop.example.test", PHPSource: "ea-php83", Tier: "native", DNSZone: m.zone}, nil
}
func (m *migrationSpy) MigrateFiles(context.Context, string, hostaccounts.MigrateFilesInput, string) (hostaccounts.MigrateFilesResult, error) {
	return hostaccounts.MigrateFilesResult{}, nil
}
func (m *migrationSpy) MigrateDatabase(context.Context, string, hostaccounts.MigrateDatabaseInput, string) (hostaccounts.MigrateDatabaseResult, error) {
	return hostaccounts.MigrateDatabaseResult{}, nil
}
func (m *migrationSpy) MigrateCertificate(context.Context, string, hostaccounts.MigrateCertificateInput, string) (hostaccounts.MigrateCertificateResult, error) {
	return hostaccounts.MigrateCertificateResult{}, nil
}
func (m *migrationSpy) SetTemporaryHTTPS(context.Context, string, hostaccounts.TemporaryHTTPSInput, string) (hostaccounts.Account, error) {
	return hostaccounts.Account{}, nil
}
func (m *migrationSpy) FinishMigration(context.Context, string, hostaccounts.MigrationFinishInput, string) (hostaccounts.MigrationFinishResult, error) {
	m.finished++
	return hostaccounts.MigrationFinishResult{RemovedFromSource: !m.removed}, nil
}
func (m *migrationSpy) StaleMigrationKeys(context.Context) ([]hostaccounts.StaleMigrationKey, error) {
	return m.stale, nil
}
func (m *migrationSpy) ClearStaleMigrationKey(_ context.Context, id string, _ hostaccounts.MigrationFinishInput, _ string) error {
	m.cleared = append(m.cleared, id)
	return nil
}
func (m *migrationSpy) SetCron(context.Context, string, hostaccounts.CronInput, string) (hostaccounts.CronResult, error) {
	return hostaccounts.CronResult{}, nil
}
func (m *migrationSpy) SetSiteDomains(context.Context, string, hostaccounts.SiteDomainsInput, string) (hostaccounts.SiteDomainsResult, error) {
	return hostaccounts.SiteDomainsResult{}, nil
}

type hashSpy struct{ wizardDatabaseSpy }

func (hashSpy) CreateUserWithHashStrict(context.Context, string, string, string) error { return nil }

func migrationFixture(t *testing.T) (siteFixture, *wizard.Runner, *migrationSpy) {
	t.Helper()
	f := websiteFixture(t)
	store, err := wizard.OpenStore(filepath.Join(realTempDir(t), "wizard"))
	if err != nil {
		t.Fatal(err)
	}
	broker := &sitesBroker{}
	spy := &migrationSpy{}
	runner := wizard.New(broker, wizardDatabaseSpy{}, store, nil)
	logins := whmsource.NewSessions()
	spy.logins = logins
	runner.EnableMigrations(wizard.MigrationOptions{Broker: spy, Databases: hashSpy{}, Connect: "127.0.0.1:80", Address: "203.0.113.7", WHM: logins,
		Verify: func(context.Context, migrateverify.Options) (migrateverify.Report, error) {
			return migrateverify.Report{CutoverAllowed: true, Verdict: "CUTOVER ALLOWED", Counts: migrateverify.Counts{PagesCompared: 1, PagesPass: 1}}, nil
		}})
	t.Cleanup(runner.Wait)
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, Migrations: spy, MigrationLogins: logins, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, runner, spy
}

func TestMoveAWebsiteHereRoutes(t *testing.T) {
	f, runner, spy := migrationFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	base := "/api/v1/websites/migrations"
	if w := websiteRequest(f.handler, "POST", base+"/sources", map[string]any{"host": "old.example.test", "port": 22}, nil, ""); w.Code != 401 {
		t.Fatalf("without a session: %d", w.Code)
	}
	if w := websiteRequest(f.handler, "POST", base+"/sources", map[string]any{"host": "old.example.test", "port": 22}, cookie, ""); w.Code != 403 {
		t.Fatalf("without CSRF: %d", w.Code)
	}
	if w := websiteRequest(f.handler, "POST", base+"/sources", map[string]any{"host": "old.example.test", "port": 22, "password": "x"}, cookie, csrf); w.Code != 422 {
		t.Fatalf("a password field: %d %s", w.Code, w.Body.String())
	}
	w := websiteRequest(f.handler, "POST", base+"/sources", map[string]any{"host": "old.example.test", "port": 22}, cookie, csrf)
	var opened struct {
		Source MigrationSource `json:"source"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &opened) != nil || opened.Source.ID != testSourceID || !strings.Contains(opened.Source.KeyLine, "sifruno-migration-") || opened.Source.Pinned != "" {
		t.Fatalf("open: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "GET", base+"/sources/"+testSourceID+"/accounts", nil, cookie, ""); w.Code != 422 {
		t.Fatalf("accounts before the fingerprint: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", base+"/sources/"+testSourceID+"/host-key", map[string]any{"fingerprint": "SHA256:zzz"}, cookie, csrf); w.Code != 422 || !strings.Contains(w.Body.String(), "something else answered") {
		t.Fatalf("a wrong fingerprint: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", base+"/sources/"+testSourceID+"/host-key", map[string]any{"fingerprint": "SHA256:abc"}, cookie, csrf); w.Code != 200 || !spy.pinned {
		t.Fatalf("pin: %d %s", w.Code, w.Body.String())
	}
	w = websiteRequest(f.handler, "GET", base+"/sources/"+testSourceID+"/accounts", nil, cookie, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"user":"shopone"`) {
		t.Fatalf("accounts: %d %s", w.Code, w.Body.String())
	}
	w = websiteRequest(f.handler, "POST", base, map[string]any{"source": testSourceID, "username": "shopone"}, cookie, csrf)
	var started websiteJobBody
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &started) != nil || started.Job.Kind != wizard.KindMigration {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	runner.Wait()
	job, _ := runner.Get(started.Job.ID)
	if job.State != wizard.StateSucceeded || job.Migration.Gate != wizard.GateOpen || spy.finished != 1 {
		t.Fatalf("job: %+v %+v", job, job.Error)
	}
	if w := websiteRequest(f.handler, "POST", base+"/"+job.ID+"/accept", map[string]any{"reason": "fine"}, cookie, csrf); w.Code != 409 {
		t.Fatalf("accept with an open gate: %d %s", w.Code, w.Body.String())
	}
	w = websiteRequest(f.handler, "POST", base+"/"+job.ID+"/ready", map[string]any{}, cookie, csrf)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"gate":"ready"`) || !strings.Contains(w.Body.String(), "203.0.113.7") {
		t.Fatalf("ready: %d %s", w.Code, w.Body.String())
	}
	// The moved site is listed as a website of its kind.
	sites := decodeSites(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, "").Body.Bytes())
	if len(sites) != 1 || sites[0].Kind != wizard.KindPHP || sites[0].Domain != "shop.example.test" {
		t.Fatalf("sites: %+v", sites)
	}
	if w := websiteRequest(f.handler, "POST", base+"/"+strings.Repeat("0", 32)+"/verify", map[string]any{}, cookie, csrf); w.Code != 404 {
		t.Fatalf("an unknown job: %d %s", w.Code, w.Body.String())
	}
}

// An API token may not start a migration or read its key: the key signs in
// to another server as root.
func TestMoveAWebsiteHereRefusesAPITokens(t *testing.T) {
	f, _, spy := migrationFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "Billing", "expires_in_days": 30}, cookie, csrf)
	var created struct {
		Token string `json:"token"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil || created.Token == "" {
		t.Fatalf("create token: %d %s", w.Code, w.Body.String())
	}
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/v1/websites/migrations/sources"},
		{"POST", "/api/v1/websites/migrations/whm"},
		{"POST", "/api/v1/websites/migrations/sources/" + testSourceID + "/login"},
		{"GET", "/api/v1/websites/migrations/sources/" + testSourceID},
		{"GET", "/api/v1/websites/migrations/sources/" + testSourceID + "/accounts"},
		{"POST", "/api/v1/websites/migrations"},
		{"POST", "/api/v1/websites/migrations/" + strings.Repeat("0", 32) + "/ready"},
	} {
		var body any
		if c.method == "POST" {
			body = map[string]any{}
		}
		w := clientRequest(f.handler, false, c.method, c.path, created.Token, body)
		if w.Code != 403 || problemError(t, w) != "token_not_allowed" {
			t.Fatalf("%s %s with a token: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
	}
	if spy.pinned || spy.finished != 0 {
		t.Fatal("a token reached the broker")
	}
	// The website jobs a token may read are unchanged.
	if w := clientRequest(f.handler, false, "GET", "/api/v1/websites/jobs", created.Token, nil); w.Code != 200 {
		t.Fatalf("jobs with a token: %d", w.Code)
	}
}

// Key lines a migration could not prove removed are listed with their
// server, and dropped once the admin says they removed them.
func TestStaleMigrationKeys(t *testing.T) {
	f, _, spy := migrationFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	spy.stale = []hostaccounts.StaleMigrationKey{{ID: testSourceID, Host: "old.example.test", Port: 22, Comment: "sifruno-migration-" + testSourceID, Detail: "Remove the line ending in sifruno-migration-" + testSourceID + " from /root/.ssh/authorized_keys on old.example.test (SSH port 22).", At: time.Now().UTC()}}
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/migrations/stale-keys", nil, cookie, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"host":"old.example.test"`) || !strings.Contains(w.Body.String(), `"line":"sifruno-migration-`+testSourceID+`"`) {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/websites/migrations/stale-keys/"+testSourceID+"/cleared", map[string]any{}, cookie, ""); w.Code != 403 {
		t.Fatalf("without CSRF: %d", w.Code)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/websites/migrations/stale-keys/"+testSourceID+"/cleared", map[string]any{}, cookie, csrf); w.Code != 200 || len(spy.cleared) != 1 {
		t.Fatalf("cleared: %d %s", w.Code, w.Body.String())
	}
}

func TestMoveAWebsiteHereUnavailable(t *testing.T) {
	f, _, _ := sitesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "POST", "/api/v1/websites/migrations/sources", map[string]any{"host": "old.example.test", "port": 22}, cookie, csrf); w.Code != 503 {
		t.Fatalf("without the broker's migrations: %d %s", w.Code, w.Body.String())
	}
}

// Each failure of the old server reaches the page as what happened, why
// and the next step for that case; what the old server printed is only
// technical (D-0006). The owner's screen showed cPanel's preload
// protection's raw words and "Fix the value the message names".
func TestMoveAWebsiteHereExplainsEachFailure(t *testing.T) {
	f, _, spy := migrationFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	base := "/api/v1/websites/migrations/sources/" + testSourceID
	if w := websiteRequest(f.handler, "POST", base+"/host-key", map[string]any{"fingerprint": "SHA256:abc"}, cookie, csrf); w.Code != 200 {
		t.Fatalf("pin: %d %s", w.Code, w.Body.String())
	}
	preload := "2026/01/02 03:04:05 LD_Preload detected, refusing to run 2026/01/02 03:04:05 libinjected.so.1 The subprocess reported error number 3 when it ended. at bin/apitool.pl line 369."
	for _, c := range []struct {
		failed           *hostaccounts.MigrationError
		why, next, techn string
	}{
		{&hostaccounts.MigrationError{Step: "cpanel_tool", Output: preload}, "cPanel's own tools on the old server did not answer properly", "Check the old server's security and cPanel (cPanel support can help), or connect with the WHM login, then press Try again.", "LD_Preload detect"},
		{&hostaccounts.MigrationError{Step: "cpanel_output", Detail: "The old server's list of accounts could not be read (whmapi1 listaccts)."}, "injects a preload library", "cPanel support can help", "whmapi1 listaccts"},
		{&hostaccounts.MigrationError{Step: "unreachable", Output: "ssh: connect to host 203.0.113.9 port 22: Connection timed out"}, "could not reach the old server", "firewall", "Connection timed out"},
		{&hostaccounts.MigrationError{Step: "key_refused", Output: "Permission denied (publickey)."}, "did not accept the migration key", "PermitRootLogin", "Permission denied"},
		{&hostaccounts.MigrationError{Step: "host_key_changed", Output: "Host key verification failed."}, "not the one you confirmed", "Stop until you know why", "Host key verification failed"},
		{&hostaccounts.MigrationError{Step: "account_missing", Detail: "The old server has no account named shopone."}, "no account named shopone", "List the old server's accounts again", "step account_missing"},
	} {
		spy.accountsErr = c.failed
		w := websiteRequest(f.handler, "GET", base+"/accounts", nil, cookie, "")
		var problem struct {
			Status    int    `json:"status"`
			Detail    string `json:"detail"`
			Next      string `json:"next"`
			Technical string `json:"technical"`
		}
		if w.Code != 422 || json.Unmarshal(w.Body.Bytes(), &problem) != nil || problem.Status != 422 {
			t.Fatalf("%s: %d %s", c.failed.Step, w.Code, w.Body.String())
		}
		if !strings.Contains(problem.Detail, c.why) || !strings.Contains(problem.Next, c.next) || !strings.Contains(problem.Technical, c.techn) {
			t.Fatalf("%s: %+v", c.failed.Step, problem)
		}
		if c.failed.Output != "" && strings.Contains(problem.Detail+problem.Next, c.failed.Output) {
			t.Fatalf("%s: the old server's words are outside Technical details: %+v", c.failed.Step, problem)
		}
		if strings.Contains(w.Body.String(), "Fix the value") {
			t.Fatalf("%s: the generic next step: %s", c.failed.Step, w.Body.String())
		}
	}
	spy.accountsErr = hostaccounts.ErrNotFound
	if w := websiteRequest(f.handler, "GET", base+"/accounts", nil, cookie, ""); w.Code != 404 || !strings.Contains(w.Body.String(), `"next":"Connect to the old server again."`) {
		t.Fatalf("an ended connection: %d %s", w.Code, w.Body.String())
	}
	// Whoever lost the page of one cannot press Stop there.
	spy.accountsErr = hostaccounts.ErrConflict
	if w := websiteRequest(f.handler, "GET", base+"/accounts", nil, cookie, ""); w.Code != 409 || !strings.Contains(w.Body.String(), "16 at most") || !strings.Contains(w.Body.String(), "One whose page is gone ends by itself after 24 hours.") {
		t.Fatalf("no connection is left: %d %s", w.Code, w.Body.String())
	}
}

// D-0005: connect with the old server's WHM login. A self-signed
// certificate is shown, by its fingerprint, before the login is sent; once
// confirmed, the accounts are listed through WHM and the broker's key is
// added for root with "restrict". The login is never echoed.
func TestConnectWithTheWHMLogin(t *testing.T) {
	f, _, spy := migrationFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	whm := whmtest.New()
	defer whm.Close()
	url := "/api/v1/websites/migrations/whm"
	address := "https://" + whm.Listener.Addr().String()
	body := map[string]any{"address": address, "token": whm.Token}
	if w := websiteRequest(f.handler, "POST", url, body, cookie, ""); w.Code != 403 {
		t.Fatalf("without CSRF: %d", w.Code)
	}
	if w := websiteRequest(f.handler, "POST", url, map[string]any{"address": address, "token": whm.Token, "user": "root"}, cookie, csrf); w.Code != 422 {
		t.Fatalf("an unknown field: %d %s", w.Code, w.Body.String())
	}
	// An untrusted certificate is a step the page expects, not an HTTP
	// error: 200 with the certificate to compare, and no source yet.
	w := websiteRequest(f.handler, "POST", url, body, cookie, csrf)
	var unconfirmed struct {
		ConfirmCertificate bool                  `json:"confirm_certificate"`
		Source             *MigrationSource      `json:"source"`
		Accounts           []MigrationAccount    `json:"accounts"`
		Certificate        whmsource.Certificate `json:"certificate"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &unconfirmed) != nil || !unconfirmed.ConfirmCertificate || unconfirmed.Source != nil || unconfirmed.Accounts == nil || len(unconfirmed.Accounts) != 0 ||
		unconfirmed.Certificate.Fingerprint != whm.Fingerprint() || unconfirmed.Certificate.Trusted {
		t.Fatalf("an untrusted certificate: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), whm.Token) {
		t.Fatal("the login was echoed")
	}
	if len(whm.Headers()) != 0 || spy.via != "" {
		t.Fatal("the login was sent, or a migration opened, before the certificate was confirmed")
	}
	if w = websiteRequest(f.handler, "POST", url, map[string]any{"address": address, "token": "ZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZ", "tls_fingerprint": whm.Fingerprint()}, cookie, csrf); w.Code != 422 || !strings.Contains(w.Body.String(), "refused the login") || strings.Contains(w.Body.String(), "ZZZZZZZZ") {
		t.Fatalf("a wrong token: %d %s", w.Code, w.Body.String())
	}
	if w = websiteRequest(f.handler, "POST", url, map[string]any{"address": "http://" + whm.Listener.Addr().String(), "token": whm.Token}, cookie, csrf); w.Code != 422 || !strings.Contains(w.Body.String(), "must be https") {
		t.Fatalf("plain http: %d %s", w.Code, w.Body.String())
	}
	whm.Broken = "LD_Preload detected, refusing to run"
	if w = websiteRequest(f.handler, "POST", url, map[string]any{"address": address, "token": whm.Token, "tls_fingerprint": whm.Fingerprint()}, cookie, csrf); w.Code != 422 || !strings.Contains(w.Body.String(), "did not answer with the data cPanel documents") {
		t.Fatalf("a WHM that prints no JSON: %d %s", w.Code, w.Body.String())
	}
	whm.Broken = ""
	w = websiteRequest(f.handler, "POST", url, map[string]any{"address": address, "password": whm.Password, "ssh_port": 2222, "tls_fingerprint": whm.Fingerprint()}, cookie, csrf)
	var connected struct {
		ConfirmCertificate bool               `json:"confirm_certificate"`
		Source             MigrationSource    `json:"source"`
		Accounts           []MigrationAccount `json:"accounts"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &connected) != nil || connected.ConfirmCertificate || connected.Source.Via != hostaccounts.ViaWHM || len(connected.Accounts) != 1 || connected.Accounts[0].User != whmtest.User {
		t.Fatalf("connect: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), whm.Password) || strings.Contains(w.Body.String(), whm.Token) {
		t.Fatal("the login was echoed")
	}
	if ok, options := whm.Authorized("ssh-ed25519 AAAA sifruno-migration-" + testSourceID); !ok || options != "restrict" {
		t.Fatalf("the key for root: %v %q", ok, options)
	}
	// The accounts are listed again through WHM, with the login in memory:
	// listaccts, then php_get_vhost_versions for their PHP versions.
	before := len(whm.CallList())
	if w = websiteRequest(f.handler, "GET", "/api/v1/websites/migrations/sources/"+testSourceID+"/accounts", nil, cookie, ""); w.Code != 200 || len(whm.CallList()) != before+2 || !strings.Contains(w.Body.String(), `"php_source":"ea-php82"`) {
		t.Fatalf("accounts through WHM: %d %s", w.Code, w.Body.String())
	}
	// Without the login, or with one WHM takes no more, the answer's code tells
	// the page to ask for the login alone: the connection stays.
	list := "/api/v1/websites/migrations/sources/" + testSourceID + "/accounts"
	signedOut := func(when, why, next string) {
		t.Helper()
		var p struct{ Code, Detail, Next string }
		w := websiteRequest(f.handler, "GET", list, nil, cookie, "")
		if w.Code != 422 || json.Unmarshal(w.Body.Bytes(), &p) != nil || p.Code != "signed_out" || !strings.Contains(p.Detail, why) || !strings.Contains(p.Next, next) || strings.Contains(p.Next, "Stop and remove") {
			t.Fatalf("%s: %d %s", when, w.Code, w.Body.String())
		}
	}
	good := whm.Password
	whm.Password = "changed-there-since"
	signedOut("a login WHM refuses", "refused the login", "then sign in to WHM again")
	whm.Password = good
	spy.logins.Forget(testSourceID)
	signedOut("after a restart", "no longer holds the WHM login", "Sign in to WHM again")
	if w = websiteRequest(f.handler, "POST", "/api/v1/websites/migrations/sources/"+testSourceID+"/login", map[string]any{"password": whm.Password, "port": whm.Address().Port, "tls_fingerprint": whm.Fingerprint()}, cookie, csrf); w.Code != 200 {
		t.Fatalf("sign in again: %d %s", w.Code, w.Body.String())
	}
	if w = websiteRequest(f.handler, "GET", list, nil, cookie, ""); w.Code != 200 || !strings.Contains(w.Body.String(), whmtest.User) {
		t.Fatalf("accounts after signing in again: %d %s", w.Code, w.Body.String())
	}
	// Any other failure asks for no login.
	whm.Broken = "LD_Preload detected, refusing to run"
	if w = websiteRequest(f.handler, "GET", list, nil, cookie, ""); w.Code != 422 || strings.Contains(w.Body.String(), "signed_out") {
		t.Fatalf("a broken WHM: %d %s", w.Code, w.Body.String())
	}
	whm.Broken = ""
	// Stopping removes the key over SSH, then its file through WHM, and
	// forgets the login.
	spy.removed = true
	w = websiteRequest(f.handler, "POST", "/api/v1/websites/migrations/sources/"+testSourceID+"/cancel", map[string]any{}, cookie, csrf)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"removed_from_source":true`) || !strings.Contains(w.Body.String(), "WHM's API removed it") {
		t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
	}
	if ok, _ := whm.Authorized("ssh-ed25519 AAAA sifruno-migration-" + testSourceID); ok {
		t.Fatal("the key stayed")
	}
	if w = websiteRequest(f.handler, "GET", "/api/v1/websites/migrations/sources/"+testSourceID+"/accounts", nil, cookie, ""); w.Code != 422 || !strings.Contains(w.Body.String(), "no longer holds the WHM login") {
		t.Fatalf("after cancel: %d %s", w.Code, w.Body.String())
	}
}
