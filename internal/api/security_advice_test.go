package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"sifruno/internal/activitylog"
	"sifruno/internal/alerts"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/malwareweekly"
	"sifruno/internal/operator"
	"sifruno/internal/outmail"
	"sifruno/internal/panelcert"
	"sifruno/internal/securityadvice"
	"sifruno/internal/sitebackups"
	"sifruno/internal/updates"
	"sifruno/internal/version"
	"sifruno/internal/wizard"
)

// adviceBroker is the malware broker with the web application firewall and
// each read's own way to fail or never answer.
type adviceBroker struct {
	*malwareBroker
	hostaccounts.FirewallService
	web        hostaccounts.Firewall
	webErr     error
	scannerErr error
	websiteErr map[string]error
	hang       chan struct{} // when set, the firewall and sign-in blocking never answer, whatever ctx says
}

func (b *adviceBroker) SecurityState(ctx context.Context) (hostaccounts.SecurityState, error) {
	if b.hang != nil {
		<-b.hang
	}
	return b.malwareBroker.SecurityState(ctx)
}
func (b *adviceBroker) Firewall(context.Context) (hostaccounts.Firewall, error) {
	return b.web, b.webErr
}
func (b *adviceBroker) MalwareScanner(ctx context.Context) (hostaccounts.MalwareScanner, error) {
	if b.scannerErr != nil {
		return hostaccounts.MalwareScanner{}, b.scannerErr
	}
	return b.malwareBroker.MalwareScanner(ctx)
}
func (b *adviceBroker) WebsiteMalware(ctx context.Context, id string) (hostaccounts.WebsiteMalware, error) {
	if err := b.websiteErr[id]; err != nil {
		return hostaccounts.WebsiteMalware{}, err
	}
	return b.malwareBroker.WebsiteMalware(ctx, id)
}

type adviceRig struct {
	siteFixture
	options  Options
	broker   *adviceBroker
	storage  *backupBroker
	runner   *wizard.Runner
	record   *activitylog.Store
	site     Website
	cookie   *http.Cookie
	csrf     string
	releases *httptest.Server
	asked    *int // questions to the release feed
}

// adviceFixture is a panel on which every check is good.
func adviceFixture(t *testing.T) *adviceRig {
	t.Helper()
	securityFixture(t)
	old := version.Tag
	version.Tag = "v1.4.0"
	t.Cleanup(func() { version.Tag = old; securityErr = nil })
	f, runner, sites, databases, site := actionsFixture(t)
	dir := realTempDir(t)
	open := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	weekly, err := malwareweekly.Open(malwareweekly.Config{Dir: filepath.Join(dir, "weekly")})
	open(err)
	_, err = weekly.Save(true, 0)
	open(err)
	alertStore, err := alerts.Open(filepath.Join(dir, "alerts"))
	open(err)
	emails, err := alerts.OpenEmail(filepath.Join(dir, "alerts"))
	open(err)
	_, err = emails.SaveSettings(true, []string{"owner@example.com"}, 0)
	open(err)
	accounts, err := outmail.Open(filepath.Join(dir, "outmail"))
	open(err)
	password := mailSecret
	_, err = accounts.Save(outmail.Change{Server: "smtp.example.com", Port: 587, Security: "starttls", Username: "panel@example.com", Password: &password, FromName: "Panel", FromAddress: "panel@example.com"}, 0)
	open(err)
	mailer := outmail.NewMailer(accounts)
	evaluator := alerts.NewEvaluator(alertStore, nil, &alertsSent{}, "host1", nil)
	evaluator.UseEmail(emails, mailer)
	store, err := securityadvice.Open(filepath.Join(dir, "security-advice"))
	open(err)
	storage := &backupBroker{sitesBroker: sites, configured: true}
	backups, err := sitebackups.Open(filepath.Join(dir, "site-backups.json"), storage, siteRegistry{databases})
	open(err)
	t.Cleanup(backups.Wait)
	asked := 0
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.Write([]byte(`{"tag_name":"v1.4.0","published_at":"2026-12-01T09:30:00Z","html_url":"x"}`))
	}))
	t.Cleanup(releases.Close)
	feed := updates.New(releases.URL, nil)
	feed.Latest(context.Background(), false)
	address := panelHTTPS("panel.example.com")
	address.LetsEncrypt = &panelLetsEncryptFake{status: panelcert.Status{Names: []string{"panel.example.com"}, ForFirstName: true, NotAfter: time.Now().Add(60 * 24 * time.Hour)}}

	webServerIs(t, "1.9.6\n")
	b := &adviceBroker{web: hostaccounts.Firewall{Offered: true, Ready: true, Enabled: true, Mode: "block", Revision: 1}, websiteErr: map[string]error{},
		malwareBroker: &malwareBroker{sitesBroker: sites, scanner: hostaccounts.MalwareScanner{Installed: true, Signatures: true, SignaturesAt: time.Now().Add(-20 * time.Hour)}, views: map[string]hostaccounts.WebsiteMalware{
			site.AccountID: {AccountID: site.AccountID, Ready: true, Scan: &hostaccounts.MalwareScan{State: "done", FinishedAt: time.Now().Add(-8 * 24 * time.Hour), Findings: []hostaccounts.MalwareFinding{{Path: "public_html/checked.php", State: "kept"}}}},
		}}}
	sites.change(site.AccountID, func(a *hostaccounts.Account) { a.Certificate.NotAfter = time.Now().Add(60 * 24 * time.Hour).Unix() })
	account := sites.accounts[slices.IndexFunc(sites.accounts, func(a hostaccounts.Account) bool { return a.ID == site.AccountID })]
	if _, err := backups.BackUpNow(t.Context(), account, "local-operator"); err != nil {
		t.Fatal(err)
	}
	backups.Wait()
	record := openActivity(t, filepath.Join(dir, "activity"))
	rig := &adviceRig{siteFixture: f, broker: b, storage: storage, runner: runner, record: record, site: site, releases: releases, asked: &asked}
	rig.options = Options{Operator: f.manager, Accounts: b, Wizard: runner, Activity: record, MalwareWeekly: weekly, Alerts: evaluator, Outmail: mailer, Backups: backups,
		Releases: feed, PanelAddress: &address, SecurityAdvice: store, AllowedOrigins: []string{"http://127.0.0.1:8080"}}
	rig.handler = New(rig.options)
	rig.cookie, rig.csrf = websiteSignIn(t, rig.siteFixture)
	return rig
}

// webServerIs puts text where OpenLiteSpeed's package has its version; none
// with "".
func webServerIs(t *testing.T, text string) {
	t.Helper()
	old := webServerVersion
	t.Cleanup(func() { webServerVersion = old })
	webServerVersion = filepath.Join(realTempDir(t), "VERSION")
	if text == "" {
		return
	}
	if err := os.WriteFile(webServerVersion, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}

func (r *adviceRig) read(t *testing.T) SecurityAdvice {
	t.Helper()
	return readAdvice(t, websiteRequest(r.handler, "GET", securityAdvicePath, nil, r.cookie, ""))
}

// readAdvice also checks that the answer names no address, account or secret
// of the server: the fixture has each of these somewhere.
func readAdvice(t *testing.T, w *httptest.ResponseRecorder) SecurityAdvice {
	t.Helper()
	var got SecurityAdvice
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, secret := range []string{mailSecret, "smtp.example.com", "panel@example.com", "owner@example.com", "backup.example.test", "198.51.100.7", "203.0.113.", "192.0.2.1", "panel.example.com", "sfr_", "checked.php", alertsHook} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("the answer holds %q: %s", secret, w.Body)
		}
	}
	return got
}

func (a SecurityAdvice) check(t *testing.T, id string) SecurityAdviceCheck {
	t.Helper()
	i := slices.IndexFunc(a.Checks, func(c SecurityAdviceCheck) bool { return c.ID == id })
	if i < 0 {
		t.Fatalf("no check %s in %+v", id, a.Checks)
	}
	return a.Checks[i]
}

// Every check is good but the one for admins: the fixture's panel has only
// its access key.
func TestSecurityAdviceReadsEverySource(t *testing.T) {
	r := adviceFixture(t)
	got := r.read(t)
	if got.Good != len(securityadvice.IDs)-1 || got.Counted != len(securityadvice.IDs) || got.Unknown != 0 || len(got.Checks) != len(securityadvice.IDs) || got.Revision != 0 || got.AsideProblem != "" || got.CheckedAt.IsZero() {
		t.Fatalf("%+v", got)
	}
	for id, code := range map[string]string{
		securityadvice.Admins: "no_admin", securityadvice.Firewall: "on", securityadvice.SignInBlocking: "on", securityadvice.MalwareFound: "nothing_found", securityadvice.PHPVersions: "supported", securityadvice.WebServer: "fixed",
		securityadvice.Updates: "newest", securityadvice.WebFirewall: "blocks", securityadvice.WebsiteCertificates: "in_place", securityadvice.PanelCertificate: "trusted", securityadvice.Backups: "recent",
		securityadvice.MalwareScanner: "weekly", securityadvice.APITokens: "none", securityadvice.Alerts: "email",
	} {
		if c := got.check(t, id); c.Code != code || c.Technical != "" || c.Websites == nil || c.Aside != nil {
			t.Errorf("%s: %+v, want %s", id, c, code)
		}
	}
	if got.Checks[0].ID != securityadvice.Admins {
		t.Errorf("the bad check is not first: %+v", got.Checks[0])
	}
	if *r.asked != 1 {
		t.Errorf("the release feed was asked %d times: the page may not ask again", *r.asked)
	}
}

// Storage that was found not locked needs work until a check finds it
// locked: one that did not get through says nothing new.
func TestSecurityAdviceKeepsNotLocked(t *testing.T) {
	r := adviceFixture(t)
	at := time.Now().UTC()
	before := at.Add(-24 * time.Hour)
	for _, c := range []struct {
		lock hostaccounts.BackupLock
		code string
	}{
		{hostaccounts.BackupLock{State: hostaccounts.NotLocked, Why: "deleted", CheckedAt: &at, NotLockedAt: &at}, "not_locked"},
		{hostaccounts.BackupLock{State: hostaccounts.LockUnknown, Why: "timeout", CheckedAt: &at, NotLockedAt: &before}, "not_locked"},
		{hostaccounts.BackupLock{State: hostaccounts.LockUnknown, Why: "timeout", CheckedAt: &at, LockedAt: &before}, "recent"},
		{hostaccounts.BackupLock{State: hostaccounts.Locked, CheckedAt: &at, LockedAt: &at}, "recent"},
	} {
		r.storage.lock = &c.lock
		if got := r.read(t).check(t, securityadvice.Backups); got.Code != c.code {
			t.Errorf("%+v: %s, want %s", c.lock, got.Code, c.code)
		}
	}
}

// Each source changed to what makes its check bad.
func TestSecurityAdviceSaysWhatNeedsWork(t *testing.T) {
	r := adviceFixture(t)
	second := makeSite(t, r.runner, "zweite.example", "8.2")
	id := second.Result.AccountID
	securityNow.Firewall.Running = false
	securityNow.Blocking.On = false
	r.broker.web.Mode = "detect"
	r.broker.scanner.Signatures = false
	r.broker.views[id] = hostaccounts.WebsiteMalware{AccountID: id, Scan: &hostaccounts.MalwareScan{State: "done", Findings: []hostaccounts.MalwareFinding{{Path: "public_html/x.php", State: "found"}, {Path: "public_html/y.php", State: "quarantined"}}}}
	r.broker.sitesBroker.change(id, func(a *hostaccounts.Account) { a.Web.PHPVersion = "7.4" })
	r.storage.configured = false
	r.options.PanelAddress.LetsEncrypt = nil
	version.Tag = "v1.3.0"
	webServerIs(t, "1.9.2\n")
	email, err := r.options.Alerts.Email().Read()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.options.Alerts.Email().SaveSettings(false, nil, email.Revision); err != nil {
		t.Fatal(err)
	}
	got := r.read(t)
	for id, code := range map[string]string{
		securityadvice.Firewall: "off", securityadvice.SignInBlocking: "off", securityadvice.MalwareFound: "found", securityadvice.PHPVersions: "ended", securityadvice.WebServer: "old", securityadvice.Updates: "newer",
		securityadvice.WebFirewall: "detects_only", securityadvice.WebsiteCertificates: "missing", securityadvice.PanelCertificate: "self_signed", securityadvice.Backups: "no_storage",
		securityadvice.MalwareScanner: "no_signatures", securityadvice.Alerts: "off",
	} {
		if c := got.check(t, id); c.State != "bad" || c.Code != code {
			t.Errorf("%s: %+v, want %s", id, c, code)
		}
	}
	want := []SecurityAdviceWebsite{{AccountID: id, Domain: "zweite.example"}}
	for _, check := range []string{securityadvice.MalwareFound, securityadvice.PHPVersions, securityadvice.WebsiteCertificates} {
		if c := got.check(t, check); c.Count != 1 || c.Total != 2 || !slices.Equal(c.Websites, want) {
			t.Errorf("%s names %+v", check, c)
		}
	}
	if got.check(t, securityadvice.PHPVersions).Version != "7.4" || got.check(t, securityadvice.Updates).Version != "v1.4.0" || got.check(t, securityadvice.WebServer).Version != "1.9.2" {
		t.Errorf("versions: %+v %+v", got.check(t, securityadvice.PHPVersions), got.check(t, securityadvice.Updates))
	}
	// A suspended website's certificate is left to end, so it is not counted.
	r.broker.sitesBroker.change(id, func(a *hostaccounts.Account) { a.State = "suspended" })
	if c := r.read(t).check(t, securityadvice.WebsiteCertificates); c.State != "good" || c.Total != 1 {
		t.Errorf("with the website suspended: %+v", c)
	}
}

// Every source failing, or not there at all: no check is good, none counts,
// and the page still answers.
func TestSecurityAdviceNeverCallsTheUnreadGood(t *testing.T) {
	r := adviceFixture(t)
	webServerIs(t, "")
	r.handler = New(Options{Operator: r.manager, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	got := r.read(t)
	if got.Good != 1 || got.Counted != 2 || got.Unknown != len(securityadvice.IDs)-2 || got.AsideProblem == "" {
		t.Fatalf("a panel without its parts: %+v", got)
	}
	for _, c := range got.Checks {
		if c.ID != securityadvice.Admins && c.ID != securityadvice.APITokens && (c.State != "unknown" || c.Code != securityadvice.Unread || c.Technical == "") {
			t.Errorf("without its source: %+v", c)
		}
	}

	failed := errors.New("socket closed")
	securityErr, r.broker.webErr, r.broker.scannerErr, r.storage.statusErr = failed, failed, failed, failed
	r.broker.sitesBroker.listErr = failed
	for _, path := range []string{r.options.Alerts.Store().Path(), r.options.Alerts.Email().Path()} {
		if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r.options.Operator, r.options.PanelAddress, r.options.Releases = nil, nil, updates.New(r.releases.URL, nil)
	for _, c := range adviceChecks(context.Background(), r.options, time.Now()) {
		want := securityadvice.Unread
		if c.ID == securityadvice.Updates {
			want = "not_asked"
		}
		if c.State != securityadvice.Unknown || c.Code != want {
			t.Errorf("with its source failing: %+v", c)
		}
	}
	if *r.asked != 1 {
		t.Errorf("the release feed was asked %d times", *r.asked)
	}
}

// One website that does not answer leaves the check unknown; a file found on
// another still shows.
func TestSecurityAdviceMalwareWithAWebsiteUnread(t *testing.T) {
	r := adviceFixture(t)
	second := makeSite(t, r.runner, "zweite.example", "8.3").Result.AccountID
	if c := r.read(t).check(t, securityadvice.MalwareFound); c.State != "unknown" || c.Code != "not_scanned" || c.Count != 1 {
		t.Errorf("a website never scanned: %+v", c)
	}
	for name, scan := range map[string]hostaccounts.MalwareScan{"running": {State: "running"}, "failed": {State: "failed"}, "incomplete": {State: "done", FinishedAt: time.Now(), Incomplete: true}} {
		r.broker.views[second] = hostaccounts.WebsiteMalware{Scan: &scan}
		if c := r.read(t).check(t, securityadvice.MalwareFound); c.State != "unknown" || c.Code != "not_scanned" {
			t.Errorf("a scan that is %s: %+v", name, c)
		}
	}
	r.broker.websiteErr[second] = errors.New("busy")
	if c := r.read(t).check(t, securityadvice.MalwareFound); c.State != "unknown" || c.Code != "some_unread" || c.Technical == "" {
		t.Errorf("a website that did not answer: %+v", c)
	}
	r.broker.views[r.site.AccountID].Scan.Findings[0].State = "found"
	if c := r.read(t).check(t, securityadvice.MalwareFound); c.State != "bad" || c.Count != 1 || c.Websites[0].AccountID != r.site.AccountID {
		t.Errorf("found beside one unread: %+v", c)
	}
}

// Files the last finished scan found count while a newer scan waits, runs or
// failed. A scan that is long past, and signatures that no longer change,
// vouch for nothing.
func TestSecurityAdviceMalwareKnownAndLongPast(t *testing.T) {
	r := adviceFixture(t)
	scan, scanner := r.broker.views[r.site.AccountID].Scan, &r.broker.scanner
	for _, state := range []string{"queued", "running", "failed", "interrupted"} {
		scan.State, scan.Findings[0].State = state, "found"
		if c := r.read(t).check(t, securityadvice.MalwareFound); c.State != "bad" || c.Code != "found" || c.Count != 1 {
			t.Errorf("a file known, the next scan %s: %+v", state, c)
		}
		scan.Findings[0].State = "quarantined"
		if c := r.read(t).check(t, securityadvice.MalwareFound); c.State != "unknown" || c.Code != "not_scanned" {
			t.Errorf("the file in quarantine, the next scan %s: %+v", state, c)
		}
	}
	scan.State, scan.FinishedAt = "done", time.Now().Add(-15*24*time.Hour)
	if c := r.read(t).check(t, securityadvice.MalwareFound); c.State != "unknown" || c.Code != "not_scanned" || c.Count != 1 {
		t.Errorf("a clean scan of 15 days ago: %+v", c)
	}
	scan.Findings[0].State = "found"
	if c := r.read(t).check(t, securityadvice.MalwareFound); c.State != "bad" {
		t.Errorf("a file found 15 days ago: %+v", c)
	}
	scanner.SignaturesAt = time.Now().Add(-8 * 24 * time.Hour)
	if c := r.read(t).check(t, securityadvice.MalwareScanner); c.State != "bad" || c.Code != "old_signatures" {
		t.Errorf("signatures of 8 days ago: %+v", c)
	}
}

// A website that waits for a check of its own is none of those a check can
// speak for, so "every website" is not said.
func TestSecurityAdviceNamesWebsitesThatNeedACheck(t *testing.T) {
	r := adviceFixture(t)
	id := makeSite(t, r.runner, "zweite.example", "8.3").Result.AccountID
	r.broker.sitesBroker.change(id, func(a *hostaccounts.Account) { a.State = "recovery_required" })
	got := r.read(t)
	want := []SecurityAdviceWebsite{{AccountID: id, Domain: "zweite.example"}}
	for check, code := range map[string]string{securityadvice.PHPVersions: "needs_check", securityadvice.WebsiteCertificates: "needs_check", securityadvice.Backups: "needs_check", securityadvice.MalwareFound: "not_scanned"} {
		if c := got.check(t, check); c.State != "unknown" || c.Code != code || c.Count != 1 || c.Total != 2 || !slices.Equal(c.Websites, want) {
			t.Errorf("%s: %+v", check, c)
		}
	}
	// What is wrong on another website still shows.
	r.broker.sitesBroker.change(r.site.AccountID, func(a *hostaccounts.Account) { a.Web.PHPVersion = "7.4" })
	if c := r.read(t).check(t, securityadvice.PHPVersions); c.State != "bad" || c.Count != 1 || c.Total != 2 {
		t.Errorf("beside an old PHP version: %+v", c)
	}
}

// An alert that was handed over and never answered for may not have arrived.
func TestSecurityAdviceAnAlertNobodyConfirmed(t *testing.T) {
	r := adviceFixture(t)
	emails := r.options.Alerts.Email()
	last := func(d alerts.EmailDelivery) SecurityAdviceCheck {
		t.Helper()
		record, err := emails.Read()
		if err != nil {
			t.Fatal(err)
		}
		d.At = time.Now().UTC()
		record.Readers[0].Last = &d
		raw, err := json.Marshal(struct {
			Version int `json:"version"`
			alerts.EmailRecord
		}{2, record})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(emails.Path(), raw, 0600); err != nil {
			t.Fatal(err)
		}
		return r.read(t).check(t, securityadvice.Alerts)
	}
	if c := last(alerts.EmailDelivery{Unknown: true}); c.State != "unknown" || c.Code != "not_confirmed" {
		t.Errorf("no answer: %+v", c)
	}
	if c := last(alerts.EmailDelivery{Delivered: true}); c.State != "good" || c.Code != "email" {
		t.Errorf("delivered: %+v", c)
	}
	if c := last(alerts.EmailDelivery{}); c.State != "bad" || c.Code != "not_delivered" {
		t.Errorf("refused: %+v", c)
	}
}

// The page refuses an answer with a longer one (web/src/lib/security-advice.ts).
func TestSecurityAdviceClipsTechnicalDetails(t *testing.T) {
	r := adviceFixture(t)
	r.broker.scannerErr = errors.New("a" + strings.Repeat("\u00e9", 9000))
	if c := r.read(t).check(t, securityadvice.MalwareScanner); c.Technical == "" || len(c.Technical) > 2100 || !utf8.ValidString(c.Technical) || strings.ContainsRune(c.Technical, utf8.RuneError) {
		t.Errorf("%d bytes", len(c.Technical))
	}
}

// A source that never answers, whatever its context says, holds nothing up.
func TestSecurityAdviceDoesNotWaitForASlowSource(t *testing.T) {
	r := adviceFixture(t)
	old := adviceWait
	adviceWait = 300 * time.Millisecond
	r.broker.hang = make(chan struct{})
	t.Cleanup(func() { adviceWait = old; close(r.broker.hang) })
	began := time.Now()
	got := r.read(t)
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("it took %s", took)
	}
	for _, id := range []string{securityadvice.Firewall, securityadvice.SignInBlocking} {
		if c := got.check(t, id); c.State != "unknown" || c.Code != securityadvice.Unread || !strings.Contains(c.Technical, "no answer within") {
			t.Errorf("%+v", c)
		}
	}
	if got.Unknown != 2 || got.check(t, securityadvice.WebFirewall).State != "good" {
		t.Errorf("the others: %+v", got)
	}
	if c := boundedCheck(context.Background(), "x", func(context.Context) (securityadvice.Check, error) { panic("sfr_secret") }); c.State != securityadvice.Unknown || strings.Contains(c.Technical, "secret") {
		t.Errorf("a check that panics: %+v", c)
	}
}

func TestSecurityAdviceSetAsideAndBack(t *testing.T) {
	r := adviceFixture(t)
	post := func(path string, body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		return websiteRequest(r.handler, "POST", path, body, r.cookie, r.csrf)
	}
	got := readAdvice(t, post(securityAdviceDismissPath, map[string]any{"check": "admins", "reason": " Only I have the key. ", "expected_revision": 0}))
	c := got.check(t, securityadvice.Admins)
	if got.Good != got.Counted || got.Counted != len(securityadvice.IDs)-1 || got.Revision != 1 || c.State != "bad" || c.Aside == nil || c.Aside.Reason != "Only I have the key." || c.Aside.By != "" || c.Aside.At.IsZero() {
		t.Fatalf("%+v", got)
	}
	a := activityFixture{siteFixture: r.siteFixture, site: r.site, store: r.record}
	wantEntry(t, a.newest(t), "local-operator", false, "dismiss-security-check", map[string]string{"check": "admins"}, 200)
	if raw, _ := json.Marshal(a.newest(t)); strings.Contains(string(raw), "Only I have") {
		t.Errorf("the record holds the reason: %s", raw)
	}

	for name, x := range map[string]struct {
		path   string
		body   map[string]any
		status int
	}{
		"stale":           {securityAdviceDismissPath, map[string]any{"check": "alerts", "reason": "x", "expected_revision": 0}, 409},
		"stale, back":     {securityAdviceBringBackPath, map[string]any{"check": "admins", "expected_revision": 0}, 409},
		"no reason":       {securityAdviceDismissPath, map[string]any{"check": "alerts", "reason": " ", "expected_revision": 1}, 422},
		"no revision":     {securityAdviceDismissPath, map[string]any{"check": "alerts", "reason": "x"}, 422},
		"no such check":   {securityAdviceDismissPath, map[string]any{"check": "nothing", "reason": "x", "expected_revision": 1}, 404},
		"not set aside":   {securityAdviceBringBackPath, map[string]any{"check": "alerts", "expected_revision": 1}, 404},
		"another field":   {securityAdviceBringBackPath, map[string]any{"check": "admins", "expected_revision": 1, "by": "x"}, 422},
		"a number a word": {securityAdviceBringBackPath, map[string]any{"check": "admins", "expected_revision": "1"}, 422},
	} {
		if w := post(x.path, x.body); w.Code != x.status {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if got := r.read(t); got.Revision != 1 {
		t.Fatalf("a refused change was kept: %+v", got)
	}

	back := readAdvice(t, post(securityAdviceBringBackPath, map[string]any{"check": "admins", "expected_revision": 1}))
	if back.Revision != 2 || back.Counted != len(securityadvice.IDs) || back.check(t, securityadvice.Admins).Aside != nil {
		t.Fatalf("%+v", back)
	}
	wantEntry(t, a.newest(t), "local-operator", false, "bring-back-security-check", map[string]string{"check": "admins"}, 200)

	// A damaged file: every check counts, the page says so, nothing is
	// written over it.
	if err := os.WriteFile(r.options.SecurityAdvice.Path(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	damaged := r.read(t)
	if damaged.AsideProblem != adviceUnreadable || !strings.Contains(damaged.AsideDetail, "aside.json") || damaged.Counted != len(securityadvice.IDs) {
		t.Fatalf("%+v", damaged)
	}
	if w := post(securityAdviceDismissPath, map[string]any{"check": "admins", "reason": "x", "expected_revision": 0}); w.Code != 503 {
		t.Errorf("over a damaged file: %d %s", w.Code, w.Body)
	}
}

// Nobody, a customer, a reseller, an admin viewing as a customer, and an API
// token of any scope are refused on each route.
func TestSecurityAdviceIsForAdminsOnly(t *testing.T) {
	r := adviceFixture(t)
	customer, customerCSRF := customerSession(t, r.siteFixture, r.cookie, r.csrf, "alice", loopback(r.siteFixture), r.site.AccountID)
	reseller, resellerCSRF := customerSession(t, r.siteFixture, r.cookie, r.csrf, "agency", loopback(r.siteFixture), r.site.AccountID)
	if w := websiteRequest(r.handler, "POST", "/api/v1/session/customers/agency/reseller", map[string]int{"customers": 5}, r.cookie, r.csrf); w.Code != 200 {
		t.Fatalf("the grant: %d %s", w.Code, w.Body)
	}
	tokens := map[string]string{}
	for _, scope := range []string{"admin", "websites", "websites_sign_in", "look"} {
		w := websiteRequest(r.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": scope, "expires_in_days": 30, "scope": scope}, r.cookie, r.csrf)
		var made operator.CreatedToken
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &made) != nil {
			t.Fatalf("token %s: %d %s", scope, w.Code, w.Body)
		}
		tokens[scope] = made.Token
	}
	calls := []struct {
		method, path string
		body         map[string]any
	}{
		{"GET", securityAdvicePath, nil},
		{"POST", securityAdviceDismissPath, map[string]any{"check": "alerts", "reason": "x", "expected_revision": 0}},
		{"POST", securityAdviceBringBackPath, map[string]any{"check": "alerts", "expected_revision": 0}},
	}
	refused := func(who string, w *httptest.ResponseRecorder, status int, code string) {
		t.Helper()
		if w.Code != status || code != "" && problem(w) != code || strings.Contains(w.Body.String(), `"checks"`) {
			t.Errorf("%s: %d %s", who, w.Code, w.Body)
		}
	}
	each := func(who string, cookie *http.Cookie, csrf string, status int, code string) {
		t.Helper()
		for _, c := range calls {
			refused(who+" "+c.method+" "+c.path, websiteRequest(r.handler, c.method, c.path, c.body, cookie, csrf), status, code)
		}
	}
	each("nobody", nil, "", 401, "")
	each("a customer", customer, customerCSRF, 403, "customer_not_allowed")
	each("a reseller", reseller, resellerCSRF, 403, "customer_not_allowed")
	for scope, token := range tokens {
		for _, c := range calls {
			raw, _ := json.Marshal(c.body)
			q := httptest.NewRequest(c.method, "http://127.0.0.1:8080"+c.path, strings.NewReader(string(raw)))
			q.RemoteAddr = "127.0.0.1:14000"
			q.Header.Set("Content-Type", "application/json")
			q.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			r.handler.ServeHTTP(w, q)
			refused("token "+scope+" "+c.path, w, 403, "")
		}
	}
	for _, c := range calls[1:] {
		refused("no CSRF "+c.path, websiteRequest(r.handler, c.method, c.path, c.body, r.cookie, ""), 403, "")
	}
	if w := websiteRequest(r.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, r.cookie, r.csrf); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body)
	}
	each("an admin viewing as a customer", r.cookie, r.csrf, 403, "")
	if w := websiteRequest(r.handler, "POST", "/api/v1/session/view-as/end", map[string]string{}, r.cookie, r.csrf); w.Code != 200 {
		t.Fatalf("back: %d %s", w.Code, w.Body)
	}
	if got := r.read(t); got.Revision != 0 {
		t.Fatalf("a refused change was kept: %+v", got)
	}
}
