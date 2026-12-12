package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitebackups"
	"sifruno/internal/wizard"
)

// backupWebsitesFixture is backupsFixture with the wizard, so a test can
// make more websites, and the database server, so a test can leave one
// partly deleted.
func backupWebsitesFixture(t *testing.T) (siteFixture, *backupBroker, *sitebackups.Manager, *wizard.Runner, Website, *sitesDatabases) {
	t.Helper()
	f, runner, broker, databases, site := actionsFixture(t)
	b := &backupBroker{sitesBroker: broker, password: "repository-password-shown-once-0123456789ab"}
	m, err := sitebackups.Open(filepath.Join(realTempDir(t), "site-backups.json"), b, siteRegistry{databases})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Wait)
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, Backups: m, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, b, m, runner, site, databases
}

// backupStorageWebsites is the Backup storage page's list of websites.
func backupStorageWebsites(t *testing.T, f siteFixture, cookie *http.Cookie) []WebsiteLastBackup {
	t.Helper()
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/backup-storage", nil, cookie, "")
	var got BackupStorage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.WebsitesError != "" {
		t.Fatalf("storage %d: %s", w.Code, w.Body)
	}
	return got.Websites
}

// listedWebsites is the Websites list, by account.
func listedWebsites(t *testing.T, f siteFixture, cookie *http.Cookie) map[string]Website {
	t.Helper()
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, "")
	if w.Code != 200 {
		t.Fatalf("websites %d: %s", w.Code, w.Body)
	}
	out := map[string]Website{}
	for _, site := range decodeSites(t, w.Body.Bytes()) {
		out[site.AccountID] = site
	}
	return out
}

// setAccountState puts a hosting account in a state, as the account
// service would after a suspend or an unfinished change.
func setAccountState(b *backupBroker, id, state string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.accounts {
		if b.accounts[i].ID == id {
			b.accounts[i].State = state
		}
	}
}

// The words an admin's next step keeps out: the internal names go under
// Technical details, and the glossary's words replace the retired ones.
var backupNextInternal = regexp.MustCompile(`(?i)account service|\bbroker\b|journalctl|\brestic\b|\bmariadb\b|\bregistry\b|\bsites?('s)?\b|\brepositor(y|ies)\b|\bsnapshots?\b`)

// The Backups page reads every website's last backup in its one read of the
// backup storage: a failed one with its plain reason, the admin's next step
// and Technical details, failed first; a website never backed up; one that
// succeeded. All of it comes from the panel's records: the read runs no
// restic on the storage.
func TestBackupStorageListsEachWebsitesLastBackup(t *testing.T) {
	f, b, m, runner, shop, _ := backupWebsitesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	b.configured = true
	site := func(domain string) Website {
		job := makeSite(t, runner, domain, "8.3")
		return Website{AccountID: job.Result.AccountID, Domain: domain}
	}
	beta, fresh, ok := site("beta.example.com"), site("new.example.com"), site("ok.example.com")
	backUp := func(w Website, err error) {
		t.Helper()
		b.bmu.Lock()
		b.backupErr = err
		b.bmu.Unlock()
		if got := websiteRequest(f.handler, "POST", "/api/v1/websites/sites/"+w.AccountID+"/backups", map[string]any{}, cookie, csrf); got.Code != 202 {
			t.Fatalf("back up %s: %d %s", w.Domain, got.Code, got.Body)
		}
		m.Wait()
	}
	backUp(shop, &hostaccounts.BackupError{Step: "connect", Detail: "ssh: connect to host backup.example.com port 22: Connection refused"})
	backUp(beta, &hostaccounts.BackupError{Step: "space", Detail: "The server has less than 2.0 GiB of disk free, which must stay free for the server itself, so nothing was backed up. Free up disk space on the server, then try again."})
	backUp(ok, nil)

	b.bmu.Lock()
	b.restic = 0
	b.bmu.Unlock()
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/backup-storage", nil, cookie, "")
	var got BackupStorage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("storage %d: %s", w.Code, w.Body)
	}
	if b.restic != 0 {
		t.Fatalf("the read ran restic on the storage %d times", b.restic)
	}
	if got.WebsitesError != "" || got.WebsitesErrorTechnical != "" || strings.Contains(w.Body.String(), "websites_error_technical") {
		t.Fatalf("a read that worked has a websites error: %s", w.Body)
	}
	order := []string{}
	for _, item := range got.Websites {
		order = append(order, item.Domain+":"+item.Status)
	}
	if want := []string{"beta.example.com:failed", "example.com:failed", "new.example.com:never", "ok.example.com:succeeded"}; !slices.Equal(order, want) {
		t.Fatalf("websites %v, want %v", order, want)
	}
	failed, space, never, succeeded := got.Websites[1], got.Websites[0], got.Websites[2], got.Websites[3]
	if failed.AccountID != shop.AccountID || never.AccountID != fresh.AccountID || succeeded.AccountID != ok.AccountID || space.AccountID != beta.AccountID {
		t.Fatalf("account ids %+v", got.Websites)
	}
	if failed.Reason != "The backup storage server could not be reached, so nothing was backed up." || failed.FinishedAt == nil || failed.FinishedAt.IsZero() || failed.Actor == "" {
		t.Fatalf("failed backup %+v", failed)
	}
	if failed.Next != "Check the storage server's address, user and host key on this page, and that this server's backup key is installed for that user, then back up the website again." {
		t.Fatalf("next step %q", failed.Next)
	}
	for _, want := range []string{"step: connect", "host key under Backups", "Connection refused"} {
		if !strings.Contains(failed.Technical, want) {
			t.Fatalf("Technical details lack %q: %q", want, failed.Technical)
		}
	}
	if space.Reason != "There is not enough free disk space on this server, so nothing was backed up." || space.Next != "Free up disk space on this server, then back up the website again." || !strings.Contains(space.Technical, "step: space") {
		t.Fatalf("failed for space %+v", space)
	}
	for _, item := range []WebsiteLastBackup{failed, space} {
		plainForBoth(t, item.Domain+" reason", item.Reason)
		if m := backupNextInternal.FindString(item.Next); m != "" {
			t.Errorf("%s: the next step names %q: %q", item.Domain, m, item.Next)
		}
	}
	if never.FinishedAt != nil || never.Actor != "" || never.Reason != "" || never.Next != "" || never.Technical != "" {
		t.Fatalf("never backed up %+v", never)
	}
	// Each carries its hosting account's state and when it was made, as the
	// Websites list sends them.
	listed := listedWebsites(t, f, cookie)
	for _, item := range got.Websites {
		site := listed[item.AccountID]
		if item.State != "active" || item.State != site.State || item.CreatedAt == "" || item.CreatedAt != site.CreatedAt {
			t.Errorf("%s: state %q created_at %q; the Websites list has %q %q", item.Domain, item.State, item.CreatedAt, site.State, site.CreatedAt)
		}
		if _, err := time.Parse(time.RFC3339, item.CreatedAt); err != nil {
			t.Errorf("%s: created_at %q is not RFC 3339", item.Domain, item.CreatedAt)
		}
	}
	if job := newestJob(runner, fresh.AccountID); job.CreatedAt == "" || never.CreatedAt != job.CreatedAt {
		t.Fatalf("created_at %q is not the New website job's", never.CreatedAt)
	}
	if !strings.Contains(w.Body.String(), `"account_id":"`+fresh.AccountID+`","domain":"new.example.com","state":"active","nightly":true,"created_at":"`+never.CreatedAt+`","status":"never","finished_at":null`) {
		t.Fatalf("a website never backed up is not sent with its state, whether the nightly backup takes it, when it was made and a null time: %s", w.Body)
	}
	if succeeded.FinishedAt == nil || succeeded.Reason != "" || succeeded.Next != "" || succeeded.Technical != "" {
		t.Fatalf("succeeded %+v", succeeded)
	}
	// The record itself is kept as the job wrote it.
	if kept := m.Site(shop.AccountID).LastBackup; kept == nil || kept.Message == failed.Reason {
		t.Fatalf("the record was changed: %+v", kept)
	}
	// The answer to a password confirmation, which the page shows next, has
	// the same list.
	w = websiteRequest(f.handler, "POST", "/api/v1/websites/backup-storage/password-saved", map[string]any{}, cookie, csrf)
	var confirmed BackupStorage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &confirmed) != nil || len(confirmed.Websites) != 4 || confirmed.Websites[0].Status != "failed" {
		t.Fatalf("confirm %d: %s", w.Code, w.Body)
	}
}

// newestJob is the newest succeeded New website job that made the account,
// the one the Websites list takes.
func newestJob(runner *wizard.Runner, accountID string) wizard.Job {
	for _, j := range runner.Succeeded() {
		if j.Result != nil && j.Result.AccountID == accountID {
			return j
		}
	}
	return wizard.Job{}
}

// Each website carries its hosting account's state, so the page can tell
// the websites the nightly backup takes (active and suspended: liveSites in
// internal/sitebackups) from one that waits for a check, which the nightly
// backup skips and Back up now refuses. A partly deleted website, which the
// Websites list still lists, is left out: its hosting account is gone, so
// there is nothing to back up (Back up now answers 409). The order is the
// last backup's, whatever the state.
func TestBackupStorageListSaysEachWebsitesState(t *testing.T) {
	f, b, m, runner, _, databases := backupWebsitesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	b.configured = true
	site := func(domain string) Website {
		job := makeSite(t, runner, domain, "8.3")
		return Website{AccountID: job.Result.AccountID, Domain: domain}
	}
	paused, repair, gone := site("paused.example.com"), site("repair.example.com"), site("gone.example.com")
	// The website that needs a check was backed up before it did; the
	// suspended one failed.
	for _, c := range []struct {
		w   Website
		err error
	}{{repair, nil}, {paused, &hostaccounts.BackupError{Step: "space", Detail: "The server has less than 2.0 GiB of disk free."}}} {
		b.bmu.Lock()
		b.backupErr = c.err
		b.bmu.Unlock()
		if got := websiteRequest(f.handler, "POST", "/api/v1/websites/sites/"+c.w.AccountID+"/backups", map[string]any{}, cookie, csrf); got.Code != 202 {
			t.Fatalf("back up %s: %d %s", c.w.Domain, got.Code, got.Body)
		}
		m.Wait()
	}
	// The delete removes the hosting account, then the database server
	// refuses: the website is partly deleted. (It runs first: no delete
	// starts while a hosting account waits for a check.)
	databases.mu.Lock()
	databases.dropErr = errors.New("ERROR 1010: database directory not empty")
	databases.mu.Unlock()
	revision := listedWebsites(t, f, cookie)[gone.AccountID].Revision
	if w := websiteRequest(f.handler, "POST", "/api/v1/websites/sites/"+gone.AccountID+"/delete", map[string]any{"confirm_domain": gone.Domain, "expected_revision": revision}, cookie, csrf); w.Code != 503 {
		t.Fatalf("delete %d: %s", w.Code, w.Body)
	}
	setAccountState(b, paused.AccountID, "suspended")
	setAccountState(b, repair.AccountID, "recovery_required")

	listed := listedWebsites(t, f, cookie)
	if listed[gone.AccountID].State != "partly_deleted" {
		t.Fatalf("the Websites list does not list the partly deleted website: %+v", listed[gone.AccountID])
	}
	got := backupStorageWebsites(t, f, cookie)
	order := []string{}
	for _, item := range got {
		order = append(order, item.Domain+":"+item.Status+":"+item.State)
		if site := listed[item.AccountID]; item.State != site.State || item.CreatedAt != site.CreatedAt || item.CreatedAt == "" {
			t.Errorf("%s: state %q created_at %q; the Websites list has %q %q", item.Domain, item.State, item.CreatedAt, site.State, site.CreatedAt)
		}
	}
	want := []string{"paused.example.com:failed:suspended", "example.com:never:active", "repair.example.com:succeeded:recovery_required"}
	if !slices.Equal(order, want) {
		t.Fatalf("websites %v, want %v", order, want)
	}
	// Back up now refuses the website that needs a check and the partly
	// deleted one, as the list says.
	for _, c := range []struct {
		w    Website
		code int
	}{{repair, 503}, {gone, 409}} {
		if w := websiteRequest(f.handler, "POST", "/api/v1/websites/sites/"+c.w.AccountID+"/backups", map[string]any{}, cookie, csrf); w.Code != c.code {
			t.Errorf("back up %s: %d, want %d: %s", c.w.Domain, w.Code, c.code, w.Body)
		}
	}
}

// clearPHPVersion leaves a hosting account without the PHP version the
// account service reports for it.
func clearPHPVersion(b *backupBroker, id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.accounts {
		if b.accounts[i].ID == id {
			b.accounts[i].Web.PHPVersion = ""
		}
	}
}

// Each website says whether the nightly backup takes it, by the rule the
// nightly run itself uses (sitebackups.TakesNightly): active or suspended,
// with the PHP version the account service reports. The page no longer
// works it out from the state. A night then backs up exactly those.
func TestBackupStorageListSaysWhichWebsitesTheNightlyTakes(t *testing.T) {
	f, b, m, runner, shop, _ := backupWebsitesFixture(t)
	cookie, _ := websiteSignIn(t, f)
	b.configured = true
	site := func(domain string) string { return makeSite(t, runner, domain, "8.3").Result.AccountID }
	paused, repair, nophp := site("paused.example.com"), site("repair.example.com"), site("nophp.example.com")
	setAccountState(b, paused, "suspended")
	setAccountState(b, repair, "recovery_required")
	clearPHPVersion(b, nophp)
	want := map[string]bool{shop.AccountID: true, paused: true, repair: false, nophp: false}
	got := backupStorageWebsites(t, f, cookie)
	if len(got) != len(want) {
		t.Fatalf("websites %+v", got)
	}
	for _, item := range got {
		if item.Nightly != want[item.AccountID] {
			t.Errorf("%s (%s): nightly %v, want %v", item.Domain, item.State, item.Nightly, want[item.AccountID])
		}
	}
	// The nightly run backs up the websites the list says it takes, and no
	// other.
	day := time.Now().AddDate(0, 0, -1)
	m.RunDue(context.Background(), time.Date(day.Year(), day.Month(), day.Day(), 3, 0, 0, 0, time.Local))
	for id, takes := range want {
		last := m.Site(id).LastBackup
		if backedUp := last != nil && last.Actor == "scheduler"; backedUp != takes {
			t.Errorf("%s: backed up by the night %v, the list says %v", id, backedUp, takes)
		}
	}
}

// Both backup answers, the Backups page's and a website's own, say when
// the last nightly backup that ended began, so the panel can tell a website
// waiting for its first nightly backup from one the nightly backup did not
// take: null before any nightly backup has ended with backup storage set
// up (a night without storage backs up nothing), then that night's nightly
// time in the server's timezone, RFC 3339 like created_at.
func TestBackupAnswersSayWhenTheLastNightlyBegan(t *testing.T) {
	f, b, m, runner, shop, _ := backupWebsitesFixture(t)
	cookie, _ := websiteSignIn(t, f)
	read := func() (BackupStorage, SiteBackups, string) {
		t.Helper()
		w := websiteRequest(f.handler, "GET", "/api/v1/websites/backup-storage", nil, cookie, "")
		var storage BackupStorage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &storage) != nil {
			t.Fatalf("storage %d: %s", w.Code, w.Body)
		}
		raw := w.Body.String()
		w = websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+shop.AccountID+"/backups", nil, cookie, "")
		var site SiteBackups
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &site) != nil {
			t.Fatalf("website backups %d: %s", w.Code, w.Body)
		}
		return storage, site, raw + "\n" + w.Body.String()
	}
	// night is a night some days ago: when the panel runs it, and when it
	// began, on the server's clock (the manager's zone is the server's).
	night := func(daysAgo int) (run, began time.Time) {
		d := time.Now().In(time.Local).AddDate(0, 0, -daysAgo)
		return time.Date(d.Year(), d.Month(), d.Day(), 3, 0, 0, 0, time.Local), time.Date(d.Year(), d.Month(), d.Day(), sitebackups.NightlyHour, sitebackups.NightlyMinute, 0, 0, time.Local)
	}
	if storage, site, raw := read(); storage.LastNightlyStartedAt != nil || site.LastNightlyStartedAt != nil || strings.Count(raw, `"last_nightly_started_at":null`) != 2 {
		t.Fatalf("before any nightly backup: %s", raw)
	}
	// A night without backup storage: nothing is backed up, and it does not
	// count.
	run, _ := night(2)
	m.RunDue(context.Background(), run)
	if storage, site, raw := read(); storage.LastNightlyStartedAt != nil || site.LastNightlyStartedAt != nil || len(b.backups) != 0 {
		t.Fatalf("after a night without backup storage: %s", raw)
	}
	// Backup storage set up: the next night backs up the websites and ends.
	b.configured = true
	run, began := night(1)
	m.RunDue(context.Background(), run)
	storage, site, raw := read()
	want := began.UTC().Format(time.RFC3339)
	if storage.LastNightlyStartedAt == nil || !storage.LastNightlyStartedAt.Equal(began) || site.LastNightlyStartedAt == nil || !site.LastNightlyStartedAt.Equal(began) || strings.Count(raw, `"last_nightly_started_at":"`+want+`"`) != 2 {
		t.Fatalf("after a nightly backup that began %s: %s", want, raw)
	}
	if site.LastBackup == nil || site.LastBackup.Actor != "scheduler" {
		t.Fatalf("the night did not back up the website: %+v", site.LastBackup)
	}
	// A website made since has no backup yet, and the nightly backup takes
	// it: it was made after the last nightly began, so the panel counts it as
	// waiting for its first nightly backup.
	fresh := makeSite(t, runner, "fresh.example.com", "8.3").Result.AccountID
	found := false
	for _, item := range backupStorageWebsites(t, f, cookie) {
		if item.AccountID != fresh {
			continue
		}
		found = true
		made, err := time.Parse(time.RFC3339, item.CreatedAt)
		if item.Status != "never" || !item.Nightly || err != nil || !made.After(began) {
			t.Fatalf("the website made after the night: %+v (made %v, the night began %v)", item, made, began)
		}
	}
	if !found {
		t.Fatal("the website made after the night is not listed")
	}
}

// When the websites cannot be read the page still has its storage, and says
// why it cannot name the failed backups.
func TestBackupStorageSaysWhyItCannotListTheWebsites(t *testing.T) {
	f, b, _, _, _, _ := backupWebsitesFixture(t)
	cookie, _ := websiteSignIn(t, f)
	b.configured = true
	for _, c := range []struct {
		err       error
		reason    string
		technical string
	}{
		{hostaccounts.ErrRecovery, backupWebsitesRecovery, "journalctl -u sifruno-broker"},
		{errors.New("dial unix /run/sifruno/broker.sock: connect: no such file or directory"), backupWebsitesUnread, "no such file or directory"},
	} {
		b.mu.Lock()
		b.sitesBroker.listErr = c.err // the account list; b.listErr is the backups list
		b.mu.Unlock()
		w := websiteRequest(f.handler, "GET", "/api/v1/websites/backup-storage", nil, cookie, "")
		var got BackupStorage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Configured || got.Target == nil {
			t.Fatalf("%v: storage %d: %s", c.err, w.Code, w.Body)
		}
		if got.Websites == nil || len(got.Websites) != 0 || got.WebsitesError != c.reason || !strings.Contains(got.WebsitesErrorTechnical, c.technical) || !strings.Contains(w.Body.String(), `"websites":[]`) {
			t.Fatalf("%v: %s", c.err, w.Body)
		}
		plainForBoth(t, "websites_error", got.WebsitesError)
	}
}

// heldList is the account service while it holds its store for a change
// (a web server change can hold it for minutes): a list waits until its
// caller stops waiting. It gives up by itself after 15 seconds, so a read
// with no deadline of its own fails this test instead of hanging it.
type heldList struct{ *backupBroker }

func (h heldList) List(ctx context.Context) ([]hostaccounts.Account, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(15 * time.Second):
		return nil, errors.New("held for 15 seconds")
	}
}

// A slow list of the websites does not hold up the Backup storage page,
// which the panel waits for 30 seconds: the storage comes within 10, with
// why the websites are missing and what to do.
func TestBackupStorageAnswersWhileTheWebsitesListIsSlow(t *testing.T) {
	f, b, m, runner, _, _ := backupWebsitesFixture(t)
	f.handler = New(Options{Operator: f.manager, Accounts: heldList{b}, Wizard: runner, Backups: m, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, _ := websiteSignIn(t, f)
	b.configured = true
	start := time.Now()
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/backup-storage", nil, cookie, "")
	took := time.Since(start)
	var got BackupStorage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Configured || got.Target == nil || got.NightlyAt != "02:30" {
		t.Fatalf("storage %d after %s: %s", w.Code, took, w.Body)
	}
	if took >= 10*time.Second {
		t.Fatalf("the page waited %s for the websites; it must answer within 10s", took.Round(time.Millisecond))
	}
	if got.Websites == nil || len(got.Websites) != 0 || got.WebsitesError != backupWebsitesSlow || !strings.Contains(got.WebsitesErrorTechnical, "no list within 5s") {
		t.Fatalf("a slow list after %s: %s", took, w.Body)
	}
	plainForBoth(t, "websites_error", got.WebsitesError)
}

// Every step a backup records has a next step for the admin, in plain
// words: a fix and then the backup again.
func TestBackupNextStepForEveryStep(t *testing.T) {
	for _, c := range []struct{ step, detail, want string }{
		{"target", "no backup storage is set up", "Set up backup storage on this page"},
		{"password", "The storage path already holds a backup repository that this server's password does not open.", "empty folder"},
		{"repository", "Fatal: unable to open config file", "backup folder on the storage server"},
		{"backup", "Fatal: unable to save snapshot", "answers and has free space"},
		{"snapshot", "Fatal: unable to list", "storage server answers"},
		{"database", "The database example_wp does not exist.", "names the database"},
		{"database", "mariadb: Can't connect to local server", "database server is running"},
		{"dump", "The dump of the database example_wp grew past 4.0 GiB, the most a backup takes of one database, so it was stopped and nothing was backed up.", "Make that database smaller"},
		{"dump", "mariadb-dump: Got error: 2002", "database server is running"},
		{"registry", "dial unix: no such file", "database server is running"},
		{"", "account service: " + hostaccounts.ErrConflict.Error(), "Wait a few minutes"},
		{"", "account service: " + hostaccounts.ErrRecovery.Error(), "unfinished change"},
		{"", "account service: " + hostaccounts.ErrUnavailable.Error(), "Run the installer again"},
		{"", "account service: " + hostaccounts.ErrInvalid.Error(), "same version"},
		{"", "account service: " + hostaccounts.ErrNotFound.Error(), "may have been deleted"},
		{"", "context deadline exceeded", "Back up the website again"},
		{"later", "a step this panel does not know", "Back up the website again"},
	} {
		got := backupNextStep(c.step, c.detail)
		if !strings.Contains(got, c.want) || !strings.HasSuffix(got, ".") {
			t.Errorf("%s %q: %q, want it to hold %q", c.step, c.detail, got, c.want)
		}
		if m := backupNextInternal.FindString(got); m != "" {
			t.Errorf("%s: the next step names %q: %q", c.step, m, got)
		}
	}
}

// The OpenAPI document describes the list as the server sends it.
func TestBackupStorageSpecDescribesTheWebsites(t *testing.T) {
	f := websiteFixture(t)
	w := websiteRequest(f.handler, "GET", "/openapi.json", nil, nil, "")
	var spec struct {
		Components struct {
			Schemas map[string]struct {
				Required             []string                  `json:"required"`
				AdditionalProperties *bool                     `json:"additionalProperties"`
				Properties           map[string]map[string]any `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &spec) != nil {
		t.Fatal("OpenAPI unavailable")
	}
	storage := spec.Components.Schemas["BackupStorage"]
	for _, field := range []string{"websites", "websites_error"} {
		if !slices.Contains(storage.Required, field) || storage.Properties[field]["description"] == "" {
			t.Errorf("BackupStorage.%s: not required or no doc: %v", field, storage.Properties[field])
		}
	}
	if list := storage.Properties["websites"]; list["type"] != "array" || list["items"].(map[string]any)["$ref"] != "#/components/schemas/WebsiteLastBackup" {
		t.Errorf("websites is not a list of WebsiteLastBackup: %v", list)
	}
	if slices.Contains(storage.Required, "websites_error_technical") || storage.Properties["websites_error_technical"] == nil {
		t.Error("websites_error_technical is optional")
	}
	item := spec.Components.Schemas["WebsiteLastBackup"]
	fields := []string{"account_id", "domain", "state", "nightly", "created_at", "status", "finished_at", "actor", "reason", "next", "technical"}
	keys := []string{}
	for key := range item.Properties {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	required := slices.Sorted(slices.Values(item.Required))
	want := slices.Sorted(slices.Values(fields))
	if item.AdditionalProperties == nil || *item.AdditionalProperties || !slices.Equal(keys, want) || !slices.Equal(required, want) {
		t.Fatalf("WebsiteLastBackup is not exact: %v %v", keys, item.Required)
	}
	for _, field := range []string{"account_id", "state", "nightly", "created_at", "status", "finished_at", "actor", "reason", "next", "technical"} {
		if item.Properties[field]["description"] == nil {
			t.Errorf("WebsiteLastBackup.%s has no doc", field)
		}
	}
	if status := item.Properties["status"]["enum"]; !slices.Equal(anyStrings(status), []string{"failed", "succeeded", "never"}) {
		t.Errorf("status enum %v", status)
	}
	if finished := item.Properties["finished_at"]; finished["format"] != "date-time" || !slices.Equal(anyStrings(finished["type"]), []string{"string", "null"}) {
		t.Errorf("finished_at %v", finished)
	}
	// state and created_at are the Websites list's, described as it does.
	for _, field := range []string{"state", "created_at"} {
		if got, want := item.Properties[field]["type"], spec.Components.Schemas["Website"].Properties[field]["type"]; got != "string" || got != want {
			t.Errorf("%s type %v, the Websites list's %v", field, got, want)
		}
	}
	if doc, _ := item.Properties["state"]["description"].(string); !strings.Contains(doc, "recovery_required") || !strings.Contains(doc, "partly deleted") {
		t.Errorf("state doc %q does not say which states come and that a partly deleted website is left out", doc)
	}
	if nightly := item.Properties["nightly"]; nightly["type"] != "boolean" || !strings.Contains(fmt.Sprint(nightly["description"]), "PHP version") {
		t.Errorf("nightly %v", nightly)
	}
	// Both backup answers say when the last nightly backup that ended began:
	// a time, or null before any.
	for _, name := range []string{"BackupStorage", "SiteBackups"} {
		schema := spec.Components.Schemas[name]
		started := schema.Properties["last_nightly_started_at"]
		if !slices.Contains(schema.Required, "last_nightly_started_at") || started["format"] != "date-time" || !slices.Equal(anyStrings(started["type"]), []string{"string", "null"}) || !strings.Contains(fmt.Sprint(started["description"]), "Null") {
			t.Errorf("%s.last_nightly_started_at %v (required %v)", name, started, schema.Required)
		}
	}
}

func anyStrings(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	for _, item := range list {
		s, _ := item.(string)
		out = append(out, s)
	}
	return out
}
