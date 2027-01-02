package api

import (
	"context"
	"encoding/json"
	"maps"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/dbhost"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitebackups"
)

// backupBroker adds the broker's backup operations to the sites fake.
type backupBroker struct {
	fileLists    []hostaccounts.BackupFilesInput
	fileRestores []hostaccounts.RestoreFileInput
	filesErr     error
	*sitesBroker
	bmu        sync.Mutex
	configured bool
	password   string
	saved      bool
	targetErr  error
	targets    []hostaccounts.BackupTargetInput
	snapshots  []hostaccounts.Snapshot
	listErr    error
	backups    []hostaccounts.BackupInput
	backupErr  error // answered by BackupAccount when set
	restores   []hostaccounts.RestoreInput
	gate       chan struct{}
	// restic counts the calls that run restic on the storage: list, back
	// up, restore, drill and prune.
	restic int
	// statuses and lists count BackupStatus and ListBackups: a read that
	// must not ask the broker for the backups leaves them as they were.
	statuses  int
	statusErr error // answered by BackupStatus when set
	lists     int
	// Opening storage with a saved password, and old websites' backups.
	opened      []hostaccounts.BackupOpenInput
	openErr     error
	old         []hostaccounts.OldWebsite
	oldErr      error
	oldRestores []hostaccounts.OldRestoreInput
	// A server copy waits for copyGate, when set, then answers copyErr.
	copyGate chan struct{}
	copyErr  error
	// lock is what a check of add-only storage finds.
	lock    *hostaccounts.BackupLock
	lockErr error
	checks  int
}

// packedState stands in for the panel's own state (panelstate.State).
type packedState struct{}

func (packedState) Pack() error   { return nil }
func (packedState) Remove() error { return nil }

func (b *backupBroker) BackupStatus(context.Context) (hostaccounts.BackupStatus, error) {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.statuses++
	if b.statusErr != nil {
		return hostaccounts.BackupStatus{}, b.statusErr
	}
	return b.status(), nil
}
func (b *backupBroker) status() hostaccounts.BackupStatus {
	s := hostaccounts.BackupStatus{Ready: true, PublicKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl sifruno-backup", Configured: b.configured}
	if b.configured {
		s.Target = &hostaccounts.BackupTarget{Host: "backup.example.test", Port: 22, User: "sifbackup", Path: "/srv/restic", HostKeys: []string{"ssh-ed25519 AAAA"}}
	}
	if b.lock != nil && s.Target != nil {
		s.Target.AppendOnly, s.Lock = true, b.lock
	}
	s.PasswordSaved = b.saved
	return s
}
func (b *backupBroker) CheckBackupLock(context.Context, hostaccounts.BackupLockInput, string) (hostaccounts.BackupStatus, error) {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.checks++
	return b.status(), b.lockErr
}
func (b *backupBroker) SetBackupTarget(_ context.Context, in hostaccounts.BackupTargetInput, _ string) (hostaccounts.BackupTargetResult, error) {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.targets = append(b.targets, in)
	if b.targetErr != nil {
		return hostaccounts.BackupTargetResult{}, b.targetErr
	}
	b.configured = true
	res := hostaccounts.BackupTargetResult{Initialized: true, Status: hostaccounts.BackupStatus{Ready: true, Configured: true, PasswordSaved: b.saved, Target: &hostaccounts.BackupTarget{Host: in.Host, Port: in.Port, User: in.User, Path: in.Path, AppendOnly: in.AppendOnly, HostKeys: []string{"ssh-ed25519 AAAA"}}}}
	if !b.saved {
		res.Password = b.password
	}
	if in.AppendOnly {
		res.Status.Lock = b.lock
	}
	return res, nil
}

func (b *backupBroker) OpenBackupTarget(_ context.Context, in hostaccounts.BackupOpenInput, _ string) (hostaccounts.BackupStatus, error) {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.opened = append(b.opened, in)
	if b.openErr != nil {
		return hostaccounts.BackupStatus{}, b.openErr
	}
	b.configured, b.saved = true, true
	return b.status(), nil
}
func (b *backupBroker) OldWebsites(context.Context) ([]hostaccounts.OldWebsite, error) {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.restic++
	return slices.Clone(b.old), b.oldErr
}
func (b *backupBroker) RestoreOldWebsite(_ context.Context, _ string, in hostaccounts.OldRestoreInput, _ string) (hostaccounts.OldRestoreResult, error) {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.restic++
	b.oldRestores = append(b.oldRestores, in)
	return hostaccounts.OldRestoreResult{Snapshot: in.Snapshot, Databases: in.Databases, Config: hostaccounts.ConfigWordPress}, nil
}

// The broker's two steps: the password until the admin confirms saving it.
func (b *backupBroker) ShowBackupPassword(context.Context, hostaccounts.BackupPasswordInput, string) (hostaccounts.BackupPassword, error) {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	switch {
	case !b.configured:
		return hostaccounts.BackupPassword{}, &hostaccounts.BackupError{Step: "target", Detail: "no backup storage is set up"}
	case b.saved:
		return hostaccounts.BackupPassword{}, hostaccounts.ErrConflict
	}
	return hostaccounts.BackupPassword{Password: b.password}, nil
}
func (b *backupBroker) ConfirmBackupPassword(context.Context, hostaccounts.BackupPasswordInput, string) (hostaccounts.BackupStatus, error) {
	b.bmu.Lock()
	if !b.configured {
		b.bmu.Unlock()
		return hostaccounts.BackupStatus{}, &hostaccounts.BackupError{Step: "target", Detail: "no backup storage is set up"}
	}
	b.saved = true
	b.bmu.Unlock()
	return b.BackupStatus(context.Background())
}
func (b *backupBroker) BackupAccount(_ context.Context, _ string, in hostaccounts.BackupInput, _ string) (hostaccounts.Snapshot, error) {
	if b.gate != nil {
		<-b.gate
	}
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.restic++
	b.backups = append(b.backups, in)
	if b.backupErr != nil {
		return hostaccounts.Snapshot{}, b.backupErr
	}
	return hostaccounts.Snapshot{ID: strings.Repeat("e", 64)}, nil
}
func (b *backupBroker) ListBackups(context.Context, string) ([]hostaccounts.Snapshot, error) {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.restic++
	b.lists++
	if b.listErr != nil {
		return nil, b.listErr
	}
	return slices.Clone(b.snapshots), nil
}
func (b *backupBroker) RestoreAccount(_ context.Context, _ string, in hostaccounts.RestoreInput, _ string) (hostaccounts.RestoreResult, error) {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.restic++
	b.restores = append(b.restores, in)
	return hostaccounts.RestoreResult{}, &hostaccounts.BackupError{Step: "import", Detail: "ERROR 1064 (42000) at line 3"}
}
func (b *backupBroker) DrillAccount(_ context.Context, id string, _ hostaccounts.DrillInput, _ string) (hostaccounts.DrillResult, error) {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.restic++
	return hostaccounts.DrillResult{AccountID: id, Passed: true, CheckedAt: time.Now(), Files: 4}, nil
}
func (b *backupBroker) PruneBackups(context.Context, hostaccounts.PruneInput, string) (hostaccounts.PruneResult, error) {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.restic++
	return hostaccounts.PruneResult{}, nil
}
func (b *backupBroker) BackupServer(context.Context, hostaccounts.ServerCopyInput, string) (hostaccounts.ServerCopy, error) {
	if b.copyGate != nil {
		<-b.copyGate
	}
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.restic++
	return hostaccounts.ServerCopy{ID: strings.Repeat("c", 64), Bytes: 4096, ThisServer: true}, b.copyErr
}

// siteRegistry reads the wizard fake's databases as dbhost's registry.
type siteRegistry struct{ d *sitesDatabases }

func (r siteRegistry) ListDatabases(_ context.Context, owner string) ([]dbhost.Database, error) {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(r.d.databases), func(x dbhost.Database) bool { return x.Owner != owner }), nil
}

func backupsFixture(t *testing.T) (siteFixture, *backupBroker, *sitebackups.Manager, Website) {
	t.Helper()
	f, runner, broker, databases, site := actionsFixture(t)
	b := &backupBroker{sitesBroker: broker, password: "repository-password-shown-once-0123456789ab"}
	m, err := sitebackups.Open(filepath.Join(realTempDir(t), "site-backups.json"), b, siteRegistry{databases})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Wait)
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, Backups: m, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, b, m, site
}

func storageBody() map[string]any {
	return map[string]any{"host": "backup.example.test", "port": 22, "user": "sifbackup", "path": "/srv/restic", "known_hosts": "# backup.example.test:22 SSH-2.0-OpenSSH_8.7\nbackup.example.test ssh-ed25519 AAAA\n"}
}

func TestBackupStorageKeepsThePasswordUntilSaved(t *testing.T) {
	f, b, _, _ := backupsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/backup-storage", nil, cookie, "")
	var storage BackupStorage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &storage) != nil || storage.Configured || !strings.HasPrefix(storage.PublicKey, "ssh-ed25519 ") || storage.NightlyAt != "02:30" {
		t.Fatalf("storage before a target %d: %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage", storageBody(), cookie, ""); w.Code != 403 || len(b.targets) != 0 {
		t.Fatalf("a save without CSRF: %d", w.Code)
	}
	extra := storageBody()
	extra["command"] = "x"
	if w := websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage", extra, cookie, csrf); w.Code != 422 || len(b.targets) != 0 {
		t.Fatalf("an unknown field: %d %s", w.Code, w.Body)
	}
	text := storageBody()
	text["port"] = "22"
	if w := websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage", text, cookie, csrf); w.Code != 422 || len(b.targets) != 0 {
		t.Fatalf("a port as text: %d %s", w.Code, w.Body)
	}
	w = websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage", storageBody(), cookie, csrf)
	var saved BackupStorageSaved
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil || saved.Password != "repository-password-shown-once-0123456789ab" || !saved.Configured || saved.Target.Host != "backup.example.test" {
		t.Fatalf("first save %d: %s", w.Code, w.Body)
	}
	if got := b.targets[0]; got.Port != 22 || !strings.Contains(got.KnownHosts, "\n") || got.Reason == "" {
		t.Fatalf("target sent %+v", got)
	}
	// Not confirmed yet: a second save shows it again, the page read never
	// carries it, and a signed-in admin can show it again.
	w = websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage", storageBody(), cookie, csrf)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "repository-password-shown-once") {
		t.Fatalf("second save before the confirmation %d: %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/backup-storage", nil, cookie, ""); strings.Contains(w.Body.String(), "repository-password") || !strings.Contains(w.Body.String(), `"password_saved":false`) {
		t.Fatalf("the page read carries a password: %s", w.Body)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage/password", map[string]any{}, cookie, ""); w.Code != 403 {
		t.Fatalf("the password without CSRF: %d", w.Code)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage/password", map[string]any{"show": true}, cookie, csrf); w.Code != 422 {
		t.Fatalf("the password with a body: %d %s", w.Code, w.Body)
	}
	w = websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage/password", map[string]any{}, cookie, csrf)
	var shown BackupStoragePassword
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &shown) != nil || shown.Password != "repository-password-shown-once-0123456789ab" {
		t.Fatalf("the password again %d: %s", w.Code, w.Body)
	}
	w = websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage/password-saved", map[string]any{}, cookie, csrf)
	var confirmed BackupStorage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &confirmed) != nil || !confirmed.PasswordSaved || strings.Contains(w.Body.String(), "repository-password") {
		t.Fatalf("confirm %d: %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage/password", map[string]any{}, cookie, csrf); w.Code != 409 || problemDetail(t, w) != backupPasswordGone {
		t.Fatalf("the password after the confirmation %d: %s", w.Code, w.Body)
	}
	w = websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage", storageBody(), cookie, csrf)
	if w.Code != 200 || strings.Contains(w.Body.String(), "repository-password") || !strings.Contains(w.Body.String(), `"password_saved":true`) {
		t.Fatalf("a save after the confirmation %d: %s", w.Code, w.Body)
	}
	b.targetErr = &hostaccounts.BackupError{Step: "connect", Detail: "Host key verification failed."}
	w = websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage", storageBody(), cookie, csrf)
	detail, technical := problemTexts(t, w)
	if w.Code != 422 || !strings.Contains(detail, "could not reach the backup storage server") || !slices.Contains(technical, "step: connect") || !slices.Contains(technical, "Host key verification failed.") {
		t.Fatalf("refused target %d: %s", w.Code, w.Body)
	}
	b.targetErr = hostaccounts.ErrConflict
	if w := websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage", storageBody(), cookie, csrf); w.Code != 409 || problemDetail(t, w) != backupStorageBusy {
		t.Fatalf("a target change during a backup %d: %s", w.Code, w.Body)
	}
	b.targetErr = hostaccounts.ErrInvalid
	w = websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage", storageBody(), cookie, csrf)
	if detail, _ := problemTexts(t, w); w.Code != 422 || detail != backupStorageRule {
		t.Fatalf("invalid target %d: %s", w.Code, w.Body)
	}
}

func TestSiteBackupsBackUpNowAndList(t *testing.T) {
	f, b, m, site := backupsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	path := "/api/v1/websites/sites/" + site.AccountID + "/backups"
	if w := websiteRequest(f.handler, "POST", path, map[string]any{}, cookie, csrf); w.Code != 409 || problemDetail(t, w) != backupsNoStorage {
		t.Fatalf("back up without storage %d: %s", w.Code, w.Body)
	}
	b.configured = true
	b.snapshots = []hostaccounts.Snapshot{{ID: strings.Repeat("d", 64), Time: time.Date(2026, 11, 23, 2, 30, 0, 0, time.UTC), Bytes: 2048, Files: 10, Databases: []string{"example_wp"}}}
	b.gate = make(chan struct{})
	w := websiteRequest(f.handler, "POST", path, map[string]any{}, cookie, csrf)
	if w.Code != 202 || !strings.Contains(w.Body.String(), `"kind":"backup"`) {
		t.Fatalf("back up now %d: %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", path, map[string]any{}, cookie, csrf); w.Code != 409 || problemDetail(t, w) != backupsBusy {
		t.Fatalf("a second job %d: %s", w.Code, w.Body)
	}
	var running SiteBackups
	if w := websiteRequest(f.handler, "GET", path, nil, cookie, ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &running) != nil || running.Running == nil || running.Running.Kind != "backup" {
		t.Fatalf("while running %d: %s", w.Code, w.Body)
	}
	close(b.gate)
	m.Wait()
	var got SiteBackups
	w = websiteRequest(f.handler, "GET", path, nil, cookie, "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("list %d: %s", w.Code, w.Body)
	}
	if !got.Configured || got.Running != nil || got.LastBackup == nil || got.LastBackup.Status != "succeeded" || len(got.Snapshots) != 1 || got.Domain != "example.com" || got.Revision != site.Revision {
		t.Fatalf("site backups %+v", got)
	}
	// The site's own registry databases were named, nothing else.
	if len(b.backups) != 1 || !slices.Equal(b.backups[0].Databases, []string{"example_wp"}) {
		t.Fatalf("backup input %+v", b.backups)
	}
	if w := websiteRequest(f.handler, "POST", path+"/drill", map[string]any{}, cookie, csrf); w.Code != 202 {
		t.Fatalf("drill now %d: %s", w.Code, w.Body)
	}
	m.Wait()
	if w := websiteRequest(f.handler, "GET", path, nil, cookie, ""); !strings.Contains(w.Body.String(), `"last_drill":{"account_id":"`+site.AccountID) {
		t.Fatalf("drill result %s", w.Body)
	}
	// A test of another website is not in this one's answer.
	b.sitesBroker.mu.Lock()
	second := b.sitesBroker.accounts[0]
	b.sitesBroker.mu.Unlock()
	second.ID = strings.Repeat("e", 32)
	if _, err := m.DrillNow(second, "admin"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if drill := m.Server().LastDrill; drill == nil || drill.AccountID != second.ID {
		t.Fatalf("the server's last restore test %+v", drill)
	}
	if w := websiteRequest(f.handler, "GET", path, nil, cookie, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"last_drill":null`) {
		t.Fatalf("another website's answer: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+strings.Repeat("f", 32)+"/backups", nil, cookie, ""); w.Code != 404 {
		t.Fatalf("an unknown site %d", w.Code)
	}
}

func TestSiteBackupRestoreNeedsTheTypedDomain(t *testing.T) {
	f, b, m, site := backupsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	b.configured = true
	snap := strings.Repeat("d", 64)
	b.snapshots = []hostaccounts.Snapshot{{ID: snap, Databases: []string{"example_wp"}}}
	path := "/api/v1/websites/sites/" + site.AccountID + "/backups/restore"
	body := func(what, domain string, revision uint64, id string) map[string]any {
		return map[string]any{"snapshot": id, "what": what, "confirm_domain": domain, "expected_revision": revision}
	}
	for name, c := range map[string]struct {
		body map[string]any
		code int
	}{
		"wrong domain":     {body("both", "example.org", site.Revision, snap), 422},
		"domain in caps":   {body("both", "EXAMPLE.COM", site.Revision, snap), 422},
		"unknown what":     {body("everything", "example.com", site.Revision, snap), 422},
		"stale revision":   {body("both", "example.com", site.Revision+1, snap), 409},
		"short snapshot":   {body("both", "example.com", site.Revision, "dddddddd"), 422},
		"unknown snapshot": {body("both", "example.com", site.Revision, strings.Repeat("c", 64)), 404},
	} {
		if w := websiteRequest(f.handler, "POST", path, c.body, cookie, csrf); w.Code != c.code {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if len(b.restores) != 0 {
		t.Fatal("a refused restore reached the broker")
	}
	w := websiteRequest(f.handler, "POST", path, body("both", "example.com", site.Revision, snap), cookie, csrf)
	if w.Code != 202 {
		t.Fatalf("restore %d: %s", w.Code, w.Body)
	}
	m.Wait()
	if in := b.restores[0]; !in.Files || !slices.Equal(in.Databases, []string{"example_wp"}) || in.ExpectedRevision != site.Revision || in.Snapshot != snap {
		t.Fatalf("restore input %+v", in)
	}
	var got SiteBackups
	w = websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID+"/backups", nil, cookie, "")
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.LastRestore == nil || got.LastRestore.Status != "failed" || got.LastRestore.Step != "import" || !strings.Contains(got.LastRestore.Message, "may be partly restored") {
		t.Fatalf("failed restore %s", w.Body)
	}
	b.snapshots = []hostaccounts.Snapshot{{ID: snap, Databases: []string{"example_old"}}}
	if w := websiteRequest(f.handler, "POST", path, body("database", "example.com", site.Revision, snap), cookie, csrf); w.Code != 422 || !strings.Contains(problemDetail(t, w), "none of this site's current databases") {
		t.Fatalf("a backup without the site's database %d: %s", w.Code, w.Body)
	}
}

// The website's own customer restores it: only its own website, with the
// domain typed, a backup of the website as it is made first, and not while
// the website is suspended. An admin's restore makes no backup first, and
// an admin viewing as the customer restores as the customer does.
func TestCustomerRestoresItsOwnWebsite(t *testing.T) {
	f, b, m, site := backupsFixture(t)
	admin, adminCSRF := websiteSignIn(t, f)
	b.configured = true
	snap := strings.Repeat("d", 64)
	b.snapshots = []hostaccounts.Snapshot{{ID: snap, Databases: []string{"example_wp"}}}
	path := sitePath(site, "backups/restore")
	body := map[string]any{"snapshot": snap, "what": "both", "confirm_domain": "example.com", "expected_revision": site.Revision}
	cookie, csrf := customerSession(t, f, admin, adminCSRF, "bakery", loopback(f), site.AccountID)

	// Another customer's website answers as one that does not exist:
	// TestEveryRouteHoldsACustomerToTheTable.
	if w := websiteRequest(f.handler, "POST", "/api/v1/websites/sites/"+strings.Repeat("f", 32)+"/backups/restore", body, cookie, csrf); w.Code != 404 || problem(w) != "website_not_found" {
		t.Fatalf("a website that is not its own: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", path, body, cookie, ""); w.Code != 403 {
		t.Fatalf("without CSRF: %d %s", w.Code, w.Body)
	}
	for _, closed := range []string{"backups", "backups/drill"} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, closed), map[string]any{}, cookie, csrf); w.Code != 403 || problem(w) != "customer_not_allowed" {
			t.Fatalf("%s stays the admin's: %d %s", closed, w.Code, w.Body)
		}
	}
	wrong := maps.Clone(body)
	wrong["confirm_domain"] = "example.org"
	if w := websiteRequest(f.handler, "POST", path, wrong, cookie, csrf); w.Code != 422 {
		t.Fatalf("another domain typed: %d %s", w.Code, w.Body)
	}
	b.sitesBroker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "suspended" })
	if w := websiteRequest(f.handler, "POST", path, body, cookie, csrf); w.Code != 409 || problemDetail(t, w) != backupsSuspended {
		t.Fatalf("while it is suspended: %d %s", w.Code, w.Body)
	}
	var got SiteBackups
	if w := websiteRequest(f.handler, "GET", sitePath(site, "backups"), nil, cookie, ""); json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Suspended {
		t.Fatalf("the answer does not say it is suspended: %s", w.Body)
	}
	if len(b.backups) != 0 || len(b.restores) != 0 {
		t.Fatalf("a refused restore reached the broker: %d backups, %d restores", len(b.backups), len(b.restores))
	}
	// The admin may restore a suspended website.
	if w := websiteRequest(f.handler, "POST", path, body, admin, adminCSRF); w.Code != 202 {
		t.Fatalf("the admin's restore: %d %s", w.Code, w.Body)
	}
	m.Wait()
	if len(b.backups) != 0 || len(b.restores) != 1 {
		t.Fatalf("the admin's restore: %d backups, %d restores", len(b.backups), len(b.restores))
	}
	b.sitesBroker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "active" })
	// The admin's page may ask for the backup first; the field is true or
	// false, nothing else.
	first := maps.Clone(body)
	first["backup_first"] = "yes"
	if w := websiteRequest(f.handler, "POST", path, first, admin, adminCSRF); w.Code != 422 {
		t.Fatalf("backup_first as text: %d %s", w.Code, w.Body)
	}
	first["backup_first"] = true
	if w := websiteRequest(f.handler, "POST", path, first, admin, adminCSRF); w.Code != 202 {
		t.Fatalf("the admin's restore with a backup first: %d %s", w.Code, w.Body)
	}
	m.Wait()
	if len(b.backups) != 1 || len(b.restores) != 2 {
		t.Fatalf("the admin's restore with a backup first: %d backups, %d restores", len(b.backups), len(b.restores))
	}
	b.backups, b.restores = nil, b.restores[:1]

	// A customer's restore makes it whatever the page sent.
	first["backup_first"] = false
	if w := websiteRequest(f.handler, "POST", path, first, cookie, csrf); w.Code != 202 {
		t.Fatalf("the customer's restore: %d %s", w.Code, w.Body)
	}
	m.Wait()
	if len(b.backups) != 1 || !slices.Equal(b.backups[0].Databases, []string{"example_wp"}) || len(b.restores) != 2 || b.restores[1].Snapshot != snap {
		t.Fatalf("the customer's restore: backups %+v, restores %+v", b.backups, b.restores)
	}
	if r := m.Site(site.AccountID).LastRestore; r == nil || r.Actor != "customer:bakery" || r.Before == "" {
		t.Fatalf("its record %+v", r)
	}
	// An admin viewing as the customer has the customer's way.
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "bakery"}, admin, adminCSRF); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", path, body, admin, adminCSRF); w.Code != 202 {
		t.Fatalf("viewing as the customer: %d %s", w.Code, w.Body)
	}
	m.Wait()
	if len(b.backups) != 2 {
		t.Fatalf("viewing as the customer made no backup first: %d", len(b.backups))
	}

	// What a customer reads names no storage address and no admin's step.
	b.configured = false
	if w := websiteRequest(f.handler, "POST", path, body, cookie, csrf); w.Code != 409 || problemDetail(t, w) != backupsNoneYet {
		t.Fatalf("without storage: %d %s", w.Code, w.Body)
	}
	plainForBoth(t, "without storage", backupsNoneYet)
	b.configured = true
	b.listErr = &hostaccounts.BackupError{Step: "connect", Detail: "ssh: connect to host backup.example.com port 22: Connection refused"}
	w := websiteRequest(f.handler, "POST", path, body, cookie, csrf)
	if w.Code != 503 || problemDetail(t, w) != "The backup storage server could not be reached, so the backups cannot be listed. Nothing was restored." {
		t.Fatalf("a list that fails: %d %s", w.Code, w.Body)
	}
	plainForBoth(t, "a list that fails", problemDetail(t, w))
}

func TestBackupsNotSetUp(t *testing.T) {
	f, _, _, _, site := actionsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/websites/backup-storage"},
		{"GET", "/api/v1/websites/sites/" + site.AccountID + "/backups"},
		{"POST", "/api/v1/websites/sites/" + site.AccountID + "/backups"},
	} {
		var body any
		if c.method == "POST" {
			body = map[string]any{}
		}
		if w := websiteRequest(f.handler, c.method, c.path, body, cookie, csrf); w.Code != 503 || problemDetail(t, w) != backupsNotSetUp {
			t.Errorf("%s %s: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
}

// A list that fails gives the plain reason in snapshots_error, which both
// readers see, and the step, the admin's step and the account service's
// words in snapshots_error_technical, which the panel shows under Technical
// details. A list that works sends no technical part.
// deadlineRecorder keeps the last deadline an answer was given.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	until time.Time
}

func (w *deadlineRecorder) SetWriteDeadline(until time.Time) error {
	w.until = until
	return nil
}

// An answer that waits for the storage's list may be written for longer
// than the list may take: a slow storage's answer must not be cut off.
func TestBackupListsOutliveTheStorage(t *testing.T) {
	f, _, _, site := backupsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	const storage = "/api/v1/websites/backup-storage"
	for _, c := range []struct {
		method, path string
		slow         bool
	}{
		{"GET", storage + "/old-websites", true},
		{"GET", sitePath(site, "backups"), true},
		{"POST", storage + "/old-websites/restore", true},
		{"POST", sitePath(site, "backups/restore"), true},
		{"GET", storage, false},
		{"POST", sitePath(site, "backups/drill"), false},
	} {
		r := httptest.NewRequest(c.method, "http://127.0.0.1:8080"+c.path, strings.NewReader("{}"))
		r.RemoteAddr = "127.0.0.1:14000"
		r.Header.Set("Origin", "http://127.0.0.1:8080")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", csrf)
		r.AddCookie(cookie)
		w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		from := time.Now()
		f.handler.ServeHTTP(w, r)
		if got := w.until.Sub(from); got < 50*time.Second || (got > backupListWait+30*time.Second) != c.slow {
			t.Errorf("%s %s may be written for %v", c.method, c.path, got)
		}
	}
}

func TestSiteBackupsListFailureKeepsItsTechnicalPart(t *testing.T) {
	f, b, _, site := backupsFixture(t)
	cookie, _ := websiteSignIn(t, f)
	path := "/api/v1/websites/sites/" + site.AccountID + "/backups"
	b.configured = true
	if w := websiteRequest(f.handler, "GET", path, nil, cookie, ""); w.Code != 200 || strings.Contains(w.Body.String(), "snapshots_error_technical") {
		t.Fatalf("a working list %d: %s", w.Code, w.Body)
	}
	b.listErr = &hostaccounts.BackupError{Step: "connect", Detail: "ssh: connect to host backup.example.com port 22: Connection refused"}
	var got SiteBackups
	w := websiteRequest(f.handler, "GET", path, nil, cookie, "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("a failed list %d: %s", w.Code, w.Body)
	}
	if got.SnapshotsError != "The backup storage server could not be reached, so the backups cannot be listed." {
		t.Fatalf("reason %q", got.SnapshotsError)
	}
	for _, want := range []string{"step: connect", "host key under Backups", "Connection refused"} {
		if !strings.Contains(got.SnapshotsErrorTechnical, want) {
			t.Fatalf("technical part lacks %q: %q", want, got.SnapshotsErrorTechnical)
		}
	}
}

// A failed backup or restore on a website's Backups page: its customer reads
// the message as well as an admin, so it says what happened and why in
// plain words; the step, the admin's step and the account service's own
// words are under detail, which the panel shows as Technical details.
func TestSiteBackupFailuresArePlainForBothReaders(t *testing.T) {
	f, b, m, site := backupsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	path := "/api/v1/websites/sites/" + site.AccountID + "/backups"
	b.configured = true
	snap := strings.Repeat("d", 64)
	b.snapshots = []hostaccounts.Snapshot{{ID: snap, Databases: []string{"example_wp"}}}
	b.backupErr = &hostaccounts.BackupError{Step: "connect", Detail: "ssh: connect to host backup.example.com port 22: Connection refused Fatal: unable to open repository at sftp:sifbackup@backup.example.com:/srv/restic"}
	if w := websiteRequest(f.handler, "POST", path, map[string]any{}, cookie, csrf); w.Code != 202 {
		t.Fatalf("back up now %d: %s", w.Code, w.Body)
	}
	m.Wait()
	if w := websiteRequest(f.handler, "POST", path+"/restore", map[string]any{"snapshot": snap, "what": "both", "confirm_domain": "example.com", "expected_revision": site.Revision}, cookie, csrf); w.Code != 202 {
		t.Fatalf("restore %d: %s", w.Code, w.Body)
	}
	m.Wait()
	var got SiteBackups
	w := websiteRequest(f.handler, "GET", path, nil, cookie, "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.LastBackup == nil || got.LastRestore == nil {
		t.Fatalf("site backups %d: %s", w.Code, w.Body)
	}
	for _, c := range []struct {
		name    string
		got     *sitebackups.BackupResult
		message string
		step    string
		details []string
	}{
		{"backup", got.LastBackup, "The backup storage server could not be reached, so nothing was backed up.", "connect", []string{"host key under Backups", "Connection refused", "unable to open repository"}},
		{"restore", got.LastRestore, "The database could not be loaded from the backup, so it may be partly restored.", "import", []string{"restore the database again", "ERROR 1064 (42000) at line 3"}},
	} {
		if c.got.Status != "failed" || c.got.Message != c.message || c.got.Step != c.step {
			t.Errorf("%s: %+v", c.name, c.got)
		}
		plainForBoth(t, c.name, c.got.Message)
		for _, want := range c.details {
			if !strings.Contains(c.got.Detail, want) {
				t.Errorf("%s: Technical details lack %q: %q", c.name, want, c.got.Detail)
			}
		}
	}
	// What the job recorded is kept as it was: the panel words it as it
	// answers.
	if kept := m.Site(site.AccountID).LastBackup; kept == nil || !strings.Contains(kept.Message, "host key") {
		t.Fatalf("the recorded backup changed: %+v", kept)
	}
}

// A copy of the server's own settings is the admin's to start, one at a
// time, and only its result is ever answered.
func TestServerCopyIsStartedByAnAdmin(t *testing.T) {
	const path = "/api/v1/websites/backup-storage/server-copy"
	f, b, m, _ := backupsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	if err := m.SetServerState(packedState{}); err != nil {
		t.Fatal(err)
	}
	if w := websiteRequest(f.handler, "POST", path, map[string]any{}, cookie, csrf); w.Code != 409 || problemDetail(t, w) != backupsNoStorage || b.restic != 0 {
		t.Fatalf("with no storage: %d %s", w.Code, w.Body)
	}
	b.configured = true
	if w := websiteRequest(f.handler, "POST", path, map[string]any{}, cookie, ""); w.Code != 403 {
		t.Fatalf("without CSRF: %d", w.Code)
	}
	if w := websiteRequest(f.handler, "POST", path, map[string]any{"path": "/etc"}, cookie, csrf); w.Code != 422 {
		t.Fatalf("with a body: %d %s", w.Code, w.Body)
	}
	b.copyGate = make(chan struct{})
	w := websiteRequest(f.handler, "POST", path, map[string]any{}, cookie, csrf)
	var got BackupStorage
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.ServerCopies.RunningSince == nil || got.ServerCopies.Last != nil {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(f.handler, "POST", path, map[string]any{}, cookie, csrf); w.Code != 409 || problemDetail(t, w) != serverCopyBusy {
		t.Fatalf("a second one: %d %s", w.Code, w.Body)
	}
	close(b.copyGate)
	m.Wait()
	w = websiteRequest(f.handler, "GET", "/api/v1/websites/backup-storage", nil, cookie, "")
	got = BackupStorage{}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.ServerCopies.RunningSince != nil || got.ServerCopies.Last == nil || got.ServerCopies.Last.Status != "succeeded" || got.ServerCopies.LastGood.Bytes != 4096 {
		t.Fatalf("after it: %d %s", w.Code, w.Body)
	}
}

// The Backups page takes a list only, so a website with none answers [].
func TestWebsiteWithoutBackupsAnswersAnEmptyList(t *testing.T) {
	f, b, _, site := backupsFixture(t)
	b.configured, b.snapshots = true, nil // storage set up, never backed up
	cookie, _ := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID+"/backups", nil, cookie, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"snapshots":[]`) {
		t.Fatal(w.Code, w.Body.String())
	}
}
