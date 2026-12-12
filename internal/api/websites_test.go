package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"sifruno/internal/acme"
	"sifruno/internal/dbhost"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitebackups"
	"sifruno/internal/wizard"
)

// sitesBroker is one fake broker for both sides of the join: the wizard
// creates accounts through it, and the panel lists them. It provisions
// nothing.
type sitesBroker struct {
	mu       sync.Mutex
	next     int
	accounts []hostaccounts.Account
	listErr  error
	lists    int
	// changes records every SetWeb, SetState and Delete; changeErr, when
	// set, is their answer, and nothing changes. busyDeletes is how many
	// deletes, in turn, the broker refuses as busy, changing nothing.
	changes     []string
	changeErr   error
	busyDeletes int
}

// changed applies one change to an account at its revision, as the broker
// does: the revision must match and moves on.
func (b *sitesBroker) changed(call, id string, revision uint64, edit func(*hostaccounts.Account)) (hostaccounts.Account, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.changes = append(b.changes, call)
	if b.changeErr != nil {
		return hostaccounts.Account{}, b.changeErr
	}
	i := slices.IndexFunc(b.accounts, func(a hostaccounts.Account) bool { return a.ID == id })
	if i < 0 {
		return hostaccounts.Account{}, hostaccounts.ErrNotFound
	}
	if b.accounts[i].Revision != revision {
		return hostaccounts.Account{}, hostaccounts.ErrConflict
	}
	edit(&b.accounts[i])
	b.accounts[i].Revision++
	return b.accounts[i], nil
}

func (b *sitesBroker) List(context.Context) ([]hostaccounts.Account, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lists++
	if b.listErr != nil {
		return nil, b.listErr
	}
	return slices.Clone(b.accounts), nil
}
func (b *sitesBroker) Create(_ context.Context, in hostaccounts.CreateInput, _ string) (hostaccounts.Account, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.next++
	a := hostaccounts.Account{ID: fmt.Sprintf("acc%029x", b.next), Username: in.Username, Domain: in.Domain, State: "active", Revision: 1}
	b.accounts = append(b.accounts, a)
	return a, nil
}
func (b *sitesBroker) Delete(_ context.Context, id string, in hostaccounts.DeleteInput, actor string) (hostaccounts.Account, error) {
	call := fmt.Sprintf("delete %s rev=%d reason=%q actor=%s", id, in.ExpectedRevision, in.Reason, actor)
	b.mu.Lock()
	if b.busyDeletes > 0 {
		b.busyDeletes--
		b.changes = append(b.changes, call)
		b.mu.Unlock()
		return hostaccounts.Account{}, hostaccounts.ErrDeleteBusy
	}
	b.mu.Unlock()
	a, err := b.changed(call, id, in.ExpectedRevision, func(*hostaccounts.Account) {})
	if err != nil {
		return hostaccounts.Account{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.accounts = slices.DeleteFunc(b.accounts, func(x hostaccounts.Account) bool { return x.ID == id })
	return a, nil
}

// SetWeb keeps the settings on the account, where the list reports them.
func (b *sitesBroker) SetWeb(_ context.Context, id string, in hostaccounts.WebInput, actor string) (hostaccounts.WebResult, error) {
	web := hostaccounts.WebState{PHPVersion: in.PHPVersion, QuotaMiB: in.QuotaMiB}
	a, err := b.changed(fmt.Sprintf("web %s php=%s quota=%d rev=%d reason=%q actor=%s", id, in.PHPVersion, in.QuotaMiB, in.ExpectedRevision, in.Reason, actor), id, in.ExpectedRevision, func(a *hostaccounts.Account) { a.Web = web })
	if err != nil {
		return hostaccounts.WebResult{}, err
	}
	return hostaccounts.WebResult{Account: a, Web: web}, nil
}
func (b *sitesBroker) InstallWordPress(context.Context, string, hostaccounts.WordPressInput, string) (hostaccounts.WordPressResult, error) {
	return hostaccounts.WordPressResult{Version: "7.1.5"}, nil
}
func (b *sitesBroker) Capability(context.Context) (hostaccounts.Capability, error) {
	return hostaccounts.Capability{Available: true}, nil
}
func (b *sitesBroker) SetState(_ context.Context, id string, in hostaccounts.StateInput, actor string) (hostaccounts.Account, error) {
	return b.changed(fmt.Sprintf("state %s %s rev=%d reason=%q actor=%s", id, in.State, in.ExpectedRevision, in.Reason, actor), id, in.ExpectedRevision, func(a *hostaccounts.Account) { a.State = in.State })
}
func (b *sitesBroker) SetPlan(context.Context, string, hostaccounts.PlanInput, string) (hostaccounts.Account, error) {
	return hostaccounts.Account{}, errors.New("not used")
}

// change edits the broker's record of one account, as a later operation
// (suspension, a certificate) would.
func (b *sitesBroker) change(id string, edit func(*hostaccounts.Account)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.accounts {
		if b.accounts[i].ID == id {
			edit(&b.accounts[i])
		}
	}
}

func sitesFixture(t *testing.T) (siteFixture, *wizard.Runner, *sitesBroker) {
	t.Helper()
	f := websiteFixture(t)
	store, err := wizard.OpenStore(filepath.Join(realTempDir(t), "wizard"))
	if err != nil {
		t.Fatal(err)
	}
	broker := &sitesBroker{}
	runner := wizard.New(broker, wizardDatabaseSpy{}, store, nil)
	t.Cleanup(runner.Wait)
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, runner, broker
}

func makeSite(t *testing.T, runner *wizard.Runner, domain, php string) wizard.Job {
	t.Helper()
	job, err := runner.Start(context.Background(), wizard.Input{Domain: domain, Title: "My site", AdminUser: "siteadmin", AdminEmail: "me@example.com", AdminPassword: wizardPassword, PHPVersion: php}, "local-operator")
	if err != nil {
		t.Fatal(err)
	}
	runner.Wait()
	done, ok := runner.Get(job.ID)
	if !ok || done.State != wizard.StateSucceeded {
		t.Fatalf("job for %s: %+v", domain, done)
	}
	return done
}

func decodeSites(t *testing.T, body []byte) []Website {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || len(withoutSchema(raw)) != 1 || raw["sites"] == nil {
		t.Fatalf("list body %s", body)
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw["sites"], &items); err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		checkWebsiteShape(t, item)
	}
	var sites []Website
	if err := json.Unmarshal(raw["sites"], &sites); err != nil {
		t.Fatal(err)
	}
	return sites
}

// checkWebsiteShape compares one entry's keys with the contract, exactly:
// the list's entry, plus more for the one-site read (php_versions).
func checkWebsiteShape(t *testing.T, item map[string]json.RawMessage, more ...string) {
	t.Helper()
	delete(item, "$schema")
	// usage is there in the list when the account service reports it, with
	// exactly its five keys.
	if raw, ok := item["usage"]; ok {
		var usage map[string]json.RawMessage
		if json.Unmarshal(raw, &usage) != nil || len(usage) != 5 || usage["disk_used_bytes"] == nil || usage["disk_limit_bytes"] == nil || usage["traffic_month"] == nil || usage["traffic_bytes"] == nil || usage["traffic_complete"] == nil {
			t.Fatalf("usage %s", raw)
		}
		delete(item, "usage")
	}
	// limits are there when the account service reports them, with exactly
	// their three whole numbers.
	if raw, ok := item["limits"]; ok {
		var limits map[string]json.Number
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.UseNumber()
		if dec.Decode(&limits) != nil || len(limits) != 3 {
			t.Fatalf("limits %s", raw)
		}
		for _, key := range []string{"processes", "memory_mib", "cpu_percent"} {
			if _, err := limits[key].Int64(); err != nil {
				t.Fatalf("limits.%s %s", key, raw)
			}
		}
		delete(item, "limits")
	}
	// access_rules are there in a site's read once the account service has
	// checked its .htaccess files, with exactly their three keys.
	if raw, ok := item["access_rules"]; ok {
		var access map[string]json.RawMessage
		if json.Unmarshal(raw, &access) != nil || len(access) != 3 || access["changed_at"] == nil || access["applied"] == nil || access["not_applied"] == nil {
			t.Fatalf("access_rules %s", raw)
		}
		delete(item, "access_rules")
	}
	// suspension is there while the site is suspended and the panel kept
	// a record of it: the reason and the time, and who for an admin.
	if raw, ok := item["suspension"]; ok {
		var suspension map[string]any
		if json.Unmarshal(raw, &suspension) != nil || (len(suspension) != 2 && !(len(suspension) == 3 && suspension["suspended_by"] != nil)) {
			t.Fatalf("suspension %s", raw)
		}
		if _, ok := suspension["reason"].(string); !ok {
			t.Fatalf("suspension.reason %s", raw)
		}
		if at, ok := suspension["suspended_at"].(string); !ok || at == "" {
			t.Fatalf("suspension.suspended_at %s", raw)
		}
		delete(item, "suspension")
	}
	// point_to is there in a site's read when the panel has a public
	// address, with exactly its two keys.
	if raw, ok := item["point_to"]; ok {
		var to map[string]string
		if json.Unmarshal(raw, &to) != nil || len(to) != 2 || (to["type"] != "A" && to["type"] != "AAAA") || to["address"] == "" {
			t.Fatalf("point_to %s", raw)
		}
		delete(item, "point_to")
	}
	// last_backup is in the list when the panel has a record of the
	// website's last backup: the record's keys, the optional ones only
	// when they are set.
	if raw, ok := item["last_backup"]; ok {
		var last map[string]json.RawMessage
		if json.Unmarshal(raw, &last) != nil {
			t.Fatalf("last_backup %s", raw)
		}
		for _, key := range []string{"kind", "status", "started_at", "finished_at", "actor", "message"} {
			if last[key] == nil {
				t.Fatalf("last_backup lacks %s: %s", key, raw)
			}
			delete(last, key)
		}
		for key := range last {
			if !slices.Contains([]string{"snapshot", "what", "step", "detail"}, key) {
				t.Fatalf("last_backup has %s: %s", key, raw)
			}
		}
		delete(item, "last_backup")
	}
	// waits_first_nightly is in the list where last_backup can be (the
	// panel runs with backups, and the website is not partly deleted): a
	// boolean.
	if raw, ok := item["waits_first_nightly"]; ok {
		if string(raw) != "true" && string(raw) != "false" {
			t.Fatalf("waits_first_nightly %s", raw)
		}
		delete(item, "waits_first_nightly")
	}
	// suspension_warning is in the state action's answer only, when a
	// reason could not be kept.
	if raw, ok := item["suspension_warning"]; ok {
		var warning string
		if json.Unmarshal(raw, &warning) != nil || warning == "" {
			t.Fatalf("suspension_warning %s", raw)
		}
		delete(item, "suspension_warning")
	}
	keys := slices.Sorted(func(yield func(string) bool) {
		for k := range item {
			if !yield(k) {
				return
			}
		}
	})
	// The one-site read also lists the site's redirects and the PHP
	// versions this server can install.
	if slices.Contains(more, "php_versions") {
		more = append(more, "redirects", "php_installable")
	}
	want := slices.Sorted(slices.Values(append([]string{"account_id", "admin_url", "aliases", "always_https", "created_at", "domain", "https", "kind", "php_version", "redirect_count", "revision", "site_folder_changed", "state", "url", "username", "wordpress_version"}, more...)))
	if !slices.Equal(keys, want) {
		t.Fatalf("website keys %q", keys)
	}
	var https map[string]any
	if err := json.Unmarshal(item["https"], &https); err != nil || len(https) != 2 && !(len(https) == 3 && https["source"] == "copied") {
		t.Fatalf("https %s", item["https"])
	}
	if _, ok := https["on"].(bool); !ok {
		t.Fatalf("https.on %s", item["https"])
	}
	if _, ok := https["not_after"].(string); !ok {
		t.Fatalf("https.not_after %s", item["https"])
	}
}

func TestWebsitesListJoinsBrokerAndJobs(t *testing.T) {
	f, runner, broker := sitesFixture(t)
	first := makeSite(t, runner, "first.example", "8.2")
	second := makeSite(t, runner, "second.example", "8.3")
	third := makeSite(t, runner, "third.example", "8.4")
	// An account the wizard did not make is not a website here.
	broker.mu.Lock()
	broker.accounts = append(broker.accounts, hostaccounts.Account{ID: strings.Repeat("e", 32), Username: "manual", Domain: "manual.example", State: "active", Revision: 1})
	broker.mu.Unlock()
	// The broker is the authority for state, certificate and domain.
	notAfter := time.Date(2027, 2, 21, 12, 30, 0, 0, time.UTC)
	broker.change(second.Result.AccountID, func(a *hostaccounts.Account) {
		a.Certificate = hostaccounts.CertificateState{NotAfter: notAfter.Unix(), Fingerprint: strings.Repeat("f", 64)}
	})
	// Its owner turned Always use HTTPS off; the second keeps the default.
	broker.change(first.Result.AccountID, func(a *hostaccounts.Account) { a.State, a.PlainHTTP = "suspended", true })
	// Deleted on the broker: gone from the list.
	broker.mu.Lock()
	broker.accounts = slices.DeleteFunc(broker.accounts, func(a hostaccounts.Account) bool { return a.ID == third.Result.AccountID })
	broker.mu.Unlock()

	cookie, _ := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, "")
	if w.Code != 200 {
		t.Fatalf("list status %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), wizardPassword) {
		t.Fatal("password in the list")
	}
	sites := decodeSites(t, w.Body.Bytes())
	if len(sites) != 2 || sites[0].AccountID != second.Result.AccountID || sites[1].AccountID != first.Result.AccountID {
		t.Fatalf("sites %+v", sites)
	}
	want := Website{AccountID: second.Result.AccountID, Username: "second", Domain: "second.example", Kind: "wordpress", State: "active",
		HTTPS: WebsiteHTTPS{On: true, NotAfter: "2027-02-21T12:30:00Z"}, AlwaysHTTPS: true, PHPVersion: "8.3", WordPressVersion: "7.1.5",
		URL: "http://second.example/", AdminURL: "http://second.example/wp-admin/", CreatedAt: second.CreatedAt, Revision: 2, Aliases: []WebsiteDomain{}}
	if !reflect.DeepEqual(sites[0], want) {
		t.Fatalf("second site %+v\nwant %+v", sites[0], want)
	}
	if s := sites[1]; s.State != "suspended" || s.HTTPS != (WebsiteHTTPS{}) || s.AlwaysHTTPS || s.PHPVersion != "8.2" || s.Username != "first" {
		t.Fatalf("first site %+v", s)
	}
	if !strings.Contains(w.Body.String(), `"https":{"on":false,"not_after":""}`) {
		t.Fatalf("http site's https is not off and empty: %s", w.Body.String())
	}

	// One site, the same entry.
	w = websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+second.Result.AccountID, nil, cookie, "")
	var one map[string]json.RawMessage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &one) != nil {
		t.Fatalf("one site %d: %s", w.Code, w.Body.String())
	}
	checkWebsiteShape(t, one, "php_versions")
	var got Website
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("one site %+v", got)
	}
	// Deleted, not made by the wizard, unknown, or not an ID: 404.
	for _, id := range []string{third.Result.AccountID, strings.Repeat("e", 32), strings.Repeat("0", 32), "not-an-id", strings.ToUpper(second.Result.AccountID)} {
		w = websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+id, nil, cookie, "")
		if w.Code != 404 || !strings.HasPrefix(problemDetail(t, w), "That website was not found.") {
			t.Fatalf("GET %s: %d %s", id, w.Code, w.Body.String())
		}
	}
}

func TestWebsitesListIsEmptyWithoutSites(t *testing.T) {
	f, _, _ := sitesFixture(t)
	cookie, _ := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"sites":[]`) {
		t.Fatalf("empty list %d: %s", w.Code, w.Body.String())
	}
}

func TestWebsitesListAdmission(t *testing.T) {
	f, runner, broker := sitesFixture(t)
	site := makeSite(t, runner, "example.com", "8.3")
	before := broker.lists
	for _, path := range []string{"/api/v1/websites/sites", "/api/v1/websites/sites/" + site.Result.AccountID} {
		if w := websiteRequest(f.handler, "GET", path, nil, nil, ""); w.Code != 401 {
			t.Fatalf("unauthenticated %s: %d", path, w.Code)
		}
	}
	if broker.lists != before {
		t.Fatal("an unauthenticated read reached the broker")
	}
	cookie, csrf := websiteSignIn(t, f)
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		if w := websiteRequest(f.handler, method, "/api/v1/websites/sites", `{}`, cookie, csrf); w.Code != 405 {
			t.Fatalf("%s status %d", method, w.Code)
		}
	}
	// A page on another origin cannot read the list, even with the cookie.
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080/api/v1/websites/sites", nil)
	r.RemoteAddr = "127.0.0.1:14000"
	r.Header.Set("Origin", "http://other.example")
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 || strings.Contains(w.Body.String(), "example.com") {
		t.Fatalf("cross-origin read %d: %s", w.Code, w.Body.String())
	}
	if w = websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, ""); w.Code != 200 {
		t.Fatalf("same-origin read %d", w.Code)
	}
}

func TestWebsitesListNotAvailable(t *testing.T) {
	f, runner, broker := sitesFixture(t)
	site := makeSite(t, runner, "example.com", "8.3")
	cookie, _ := websiteSignIn(t, f)
	paths := []string{"/api/v1/websites/sites", "/api/v1/websites/sites/" + site.Result.AccountID}

	broker.mu.Lock()
	broker.listErr = hostaccounts.ErrUnavailable
	broker.mu.Unlock()
	for _, path := range paths {
		w := websiteRequest(f.handler, "GET", path, nil, cookie, "")
		if w.Code != 503 || problemDetail(t, w) != websitesNoBroker {
			t.Fatalf("broker down %s: %d %s", path, w.Code, w.Body.String())
		}
	}

	// A broker that answers but refuses (it waits for a check) is not one
	// that did not answer: the list says which, so the admin looks in the
	// right place.
	broker.mu.Lock()
	broker.listErr = hostaccounts.ErrRecovery
	broker.mu.Unlock()
	for _, path := range paths {
		w := websiteRequest(f.handler, "GET", path, nil, cookie, "")
		if w.Code != 503 || problemDetail(t, w) != websitesListRecovery {
			t.Fatalf("broker refusing %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	broker.mu.Lock()
	broker.listErr = nil
	broker.mu.Unlock()

	for name, options := range map[string]Options{
		"no wizard": {Operator: f.manager, Accounts: broker},
		"no broker": {Operator: f.manager, Wizard: runner},
	} {
		h := New(Options{Operator: options.Operator, Accounts: options.Accounts, Wizard: options.Wizard, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
		for _, path := range paths {
			w := websiteRequest(h, "GET", path, nil, cookie, "")
			if w.Code != 503 || problemDetail(t, w) != websitesNotSetUp {
				t.Fatalf("%s %s: %d %s", name, path, w.Code, w.Body.String())
			}
		}
	}
}

// A site shows its hosting account's limits as the broker reports them,
// read only; without them (a broker before limits) the key is left out.
func TestWebsiteShowsAccountLimits(t *testing.T) {
	f, runner, broker := sitesFixture(t)
	limited := makeSite(t, runner, "limited.example", "8.3")
	plain := makeSite(t, runner, "plain.example", "8.3")
	broker.change(limited.Result.AccountID, func(a *hostaccounts.Account) {
		a.Limits = hostaccounts.AccountLimits{Processes: 100, MemoryMiB: 1024, CPUPercent: 100}
	})
	cookie, _ := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+limited.Result.AccountID, nil, cookie, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"limits":{"processes":100,"memory_mib":1024,"cpu_percent":100}`) {
		t.Fatalf("site with limits %d: %s", w.Code, w.Body.String())
	}
	var got Website
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Limits == nil || *got.Limits != (WebsiteLimits{Processes: 100, MemoryMiB: 1024, CPUPercent: 100}) {
		t.Fatalf("decoded %+v", got)
	}
	w = websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+plain.Result.AccountID, nil, cookie, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), `"limits"`) {
		t.Fatalf("site without limits %d: %s", w.Code, w.Body.String())
	}
	w = websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, "")
	if sites := decodeSites(t, w.Body.Bytes()); len(sites) != 2 {
		t.Fatalf("list %+v", sites)
	}
}

// The problem sentences a customer's routes can answer (the ownWebsite and
// ownWebsites classes of customer_routes.go) are read first by a customer
// as well as an admin. So none names the panel's internal parts (the
// account service, the broker, a log command, an installer flag): those go
// under Technical details, in errors[0]. None tells everyone to take a step
// only an admin can take; such a step is handed to "whoever runs this
// server", which the panel words as the customer's host, and never in the
// first sentence. And the words are the glossary's: Website, Cron job, SSH
// key, cPanel backup file (not export), Backup and Backup storage (not
// snapshot or repository). They include a website's domains, redirects and
// Always use HTTPS, its cPanel backup file, and why its backups could not
// be listed (snapshots_error, from sitebackups.Explain).
func TestCustomerProblemSentencesUsePlainWords(t *testing.T) {
	detail := func(err error) string {
		var m *huma.ErrorModel
		if !errors.As(err, &m) {
			t.Fatalf("not a problem: %v", err)
		}
		return m.Detail
	}
	sentences := map[string]string{
		"websitesNotSetUp": websitesNotSetUp, "websitesNoBroker": websitesNoBroker, "websitesListRecovery": websitesListRecovery,
		"websiteNotFound": websiteNotFound, "websiteStale": websiteStale, "websitePartly": websitePartly, "websiteRecovery": websiteRecovery,
		"sftpKeysMissing": sftpKeysMissing, "sftpKeysDamaged": sftpKeysDamaged, "sftpKeysNotWritten": sftpKeysNotWritten, "sftpKeysLimit": sftpKeysLimit,
		"siteToolsMissing": siteToolsMissing, "siteToolsNoAnswer": siteToolsNoAnswer, "cronDamaged": cronDamaged, "cronNotWritten": cronNotWritten,
		"cronTooMany": cronTooMany, "siteLogKinds": siteLogKinds,
		"filesNotSetUp": filesNotSetUp, "filesSuspended": filesSuspended, "filesBadPath": filesBadPath, "filesSiteFolder": filesSiteFolder, "filesLsns": filesLsns,
		"filesTooLargeText": filesTooLargeText, "filesTooLargeUp": filesTooLargeUp, "filesUploadNeeds": filesUploadNeeds, "filesChanged": filesChanged,
		"filesBusy": filesBusy, "filesNotAnswered": filesNotAnswered, "filesReadFailed": filesReadFailed, "filesNeedsCheck": filesNeedsCheck, "filesRefusedByAcct": filesRefusedByAcct,
		"databasesNotSetUp": databasesNotSetUp, "databasesNoBroker": databasesNoBroker, "databaseSiteNotFound": databaseSiteNotFound, "databaseOwnerUnknown": databaseOwnerUnknown,
		"databaseNotFound": databaseNotFound, "databaseUserNotFound": databaseUserNotFound, "databaseServerDown": databaseServerDown, "databaseRefused": databaseRefused,
		"phpMyAdminNotSetUp": phpMyAdminNotSetUp, "phpMyAdminNoData": phpMyAdminNoData, "phpMyAdminTooMany": phpMyAdminTooMany, "phpMyAdminRecord": phpMyAdminRecord,
		"phpMyAdminTooManyForSite": phpMyAdminTooManyForSite, "phpMyAdminTooManyForActor": phpMyAdminTooManyForActor,
		"backupsNotSetUp": backupsNotSetUp, "backupsNoAnswer": backupsNoAnswer,
		"domainsNotSetUp": domainsNotSetUp, "domainsNotActive": domainsNotActive, "domainsUnreadable": domainsUnreadable, "mainDomainKept": mainDomainKept("example.com"),
		"domainForm": domainForm, "redirectPathForm": redirectPathForm, "redirectTargetForm": redirectTargetForm, "redirectDomainTo": redirectDomainTo, "redirectLoop": redirectLoop,
		"alwaysHTTPSNotSetUp": alwaysHTTPSNotSetUp, "alwaysHTTPSNotActive": alwaysHTTPSNotActive, "panelHostTaken": panelHostTaken,
		"exportNotSetUp": exportNotSetUp, "exportNoAnswer": exportNoAnswer, "exportBusy": exportBusy, "exportRunning": exportRunning, "exportNoFile": exportNoFile,
		"exportNoDBList": exportNoDBList, "exportUnread": exportUnread, "exportDatabase": exportDatabase, "exportRefused": exportRefused, "exportUnfinish": exportUnfinish,
	}
	for code, known := range fileErrorText {
		sentences["fileErrorText "+code] = known.detail
	}
	// What the shared mappings answer for each of the account service's errors.
	for _, err := range []error{hostaccounts.ErrConflict, hostaccounts.ErrNotFound, hostaccounts.ErrInvalid, hostaccounts.ErrRecovery, hostaccounts.ErrUnavailable, errors.New("no answer")} {
		sentences["websiteChangeError "+err.Error()] = detail(websiteChangeError(err, ""))
		sentences["websiteFileError read "+err.Error()] = detail(websiteFileError(err, false))
		sentences["websiteFileError write "+err.Error()] = detail(websiteFileError(err, true))
		sentences["siteToolsReadError keys "+err.Error()] = detail(siteToolsReadError(err, sftpKeysDamaged))
		sentences["siteToolsReadError cron "+err.Error()] = detail(siteToolsReadError(err, cronDamaged))
		sentences["websitesListFailed "+err.Error()] = detail(websitesListFailed(err))
		sentences["exportProblem "+err.Error()] = exportProblem(err).Message
		sentences["exportStartError "+err.Error()] = detail(exportStartError(err))
	}
	// Why a website's backups could not be listed: the reason both readers
	// see on its Backups tab, for each answer the broker can give.
	listErrors := []error{hostaccounts.ErrConflict, hostaccounts.ErrNotFound, hostaccounts.ErrInvalid, hostaccounts.ErrRecovery, hostaccounts.ErrUnavailable, errors.New("context deadline exceeded")}
	for _, step := range []string{"target", "connect", "password", "repository", "space", "snapshot", "database", "backup", "check", ""} {
		listErrors = append(listErrors, &hostaccounts.BackupError{Step: step, Detail: "restic: Fatal: unable to open repository at sftp:backup@backup.example.com:/srv/backups"})
	}
	for _, err := range listErrors {
		reason, _ := sitebackups.ExplainList(err)
		message, _, _ := sitebackups.Explain(err, "list")
		if reason != message {
			t.Errorf("list %v: ExplainList %q, Explain %q", err, reason, message)
		}
		sentences["sitebackups list "+err.Error()] = reason
	}
	sentences["databaseCreateFailure removed"] = detail(databaseCreateFailure("database", "shop_db", true, dbhost.ErrNotRegistered))
	sentences["databaseCreateFailure kept"] = detail(databaseCreateFailure("database user", "shop_u", false, dbhost.ErrNotRegistered))
	sentences["databaseFailure down"] = detail(databaseFailure(dbhost.ErrUnavailable))

	internal := regexp.MustCompile(`(?i)account service|\bbroker\b|hostbroker|journalctl|install\.sh|\binstaller\b|(^|\s)--[a-z]|\brestic\b|\bmariadb\b|\bregistry\b`)
	adminStep := regexp.MustCompile(`(?i)check its log|update and restart|restart the|resume the website|resume it|delete the website|raise the website's quota|check the sifruno services|state (directory|folder) can be written|check that [a-z ]+ is running|settings tab|under backups|set it up|run the installer|free up disk space|check the storage server`)
	words := regexp.MustCompile(`(?i)\bsites?('s)?\b|scheduled jobs?|sftp keys?|\bexports?\b|\brepositor(y|ies)\b|\bsnapshots?\b|\bdrills?\b`)
	host := regexp.MustCompile(`(?i)whoever runs this server`)
	sentenceEnd := regexp.MustCompile(`[.!?]\s+`)
	for name, text := range sentences {
		if text == "" {
			t.Errorf("%s: empty", name)
			continue
		}
		if m := internal.FindString(text); m != "" {
			t.Errorf("%s names %q, which belongs under Technical details: %q", name, m, text)
		}
		if m := words.FindString(text); m != "" {
			t.Errorf("%s says %q where the glossary has another word: %q", name, m, text)
		}
		parts := sentenceEnd.Split(text, -1)
		if host.MatchString(parts[0]) {
			t.Errorf("%s hands over to the host in its first sentence: %q", name, text)
		}
		for _, s := range parts {
			if m := adminStep.FindString(s); m != "" && !host.MatchString(s) {
				t.Errorf("%s tells every reader %q, a step only an admin can take: %q", name, m, text)
			}
		}
	}
}

// Resuming a website asks for its certificate at once, in the background,
// as a domain change does: the renewal check skips a suspended website and
// may be 12 hours away, so one resumed with 10 days left would show "not
// renewed" that long. A suspend asks for nothing, nor does a resume of a
// website already active, nor one of a website the web server does not
// serve (its PHP is off or its site folder changed): the account service
// would refuse its certificate, and the renewal check asks once it is
// served.
func TestResumingAWebsiteAsksForItsCertificate(t *testing.T) {
	f, runner, broker, _, site := actionsFixture(t)
	certs := &certificatesFake{waiting: map[string][]string{}, done: make(chan struct{}, 10)}
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, Certificates: certs, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	notAfter := time.Now().Add(10 * 24 * time.Hour).Truncate(time.Second)
	broker.change(site.AccountID, func(a *hostaccounts.Account) {
		a.Certificate = hostaccounts.CertificateState{NotAfter: notAfter.Unix(), Fingerprint: strings.Repeat("ab", 32), Names: "example.com,www.example.com"}
		a.SiteDomains = &hostaccounts.SiteDomainsSummary{Aliases: []string{"www.example.com"}}
	})
	cookie, csrf := websiteSignIn(t, f)
	revision := site.Revision
	state := func(to string) {
		t.Helper()
		got := decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "state"), map[string]any{"state": to, "expected_revision": revision}, cookie, csrf))
		if got.State != to {
			t.Fatalf("state %q after asking for %q", got.State, to)
		}
		revision = got.Revision
	}
	refreshes := func() []acme.Site {
		certs.mu.Lock()
		defer certs.mu.Unlock()
		return slices.Clone(certs.refreshed)
	}
	none := func(what string) {
		t.Helper()
		select {
		case <-certs.done:
			t.Fatalf("%s asked for a certificate: %+v", what, refreshes())
		case <-time.After(200 * time.Millisecond):
		}
	}

	state("suspended")
	none("a suspend")
	state("active")
	s := certs.last(t)
	if s.AccountID != site.AccountID || s.Domain != "example.com" || !s.Active || !s.Live || s.Revision != revision || !s.NotAfter.Equal(notAfter) || !slices.Equal(s.Aliases, []string{"www.example.com"}) || !slices.Equal(s.Covered, []string{"example.com", "www.example.com"}) {
		t.Fatalf("refresh %+v", s)
	}
	none("the same resume a second time")
	state("active")
	none("a resume of an active website")

	// Not served once resumed: nothing is asked for.
	for name, edit := range map[string]func(*hostaccounts.Account){
		"its site folder changed": func(a *hostaccounts.Account) { a.SiteFolderChanged = true },
		"its PHP is off":          func(a *hostaccounts.Account) { a.Web = hostaccounts.WebState{} },
	} {
		broker.change(site.AccountID, edit)
		state("suspended")
		state("active")
		none("a resume of a website whose " + name)
		broker.change(site.AccountID, func(a *hostaccounts.Account) {
			a.SiteFolderChanged, a.Web = false, hostaccounts.WebState{PHPVersion: "8.3"}
		})
	}
	if got := refreshes(); len(got) != 1 {
		t.Fatalf("refreshes %+v", got)
	}
}

// TestWebsitesListCarriesTheLastBackup: each entry of the list carries the
// website's last backup from the panel's own record, the same words its
// Backups tab gives, so a customer's Home names a failed one without a read
// of each website's backups. The list asks the account service for neither
// the backup status nor the backups in the storage: that is a restic run
// over SSH for each website. Here the backup tools cannot run (restic
// missing, or not the version the panel was built for), so the backup ends
// as failed, as the nightly one does then.
func TestWebsitesListCarriesTheLastBackup(t *testing.T) {
	f, b, m, site := backupsFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	b.configured = true
	b.backupErr = hostaccounts.ErrUnavailable
	backUp := func() {
		t.Helper()
		if w := websiteRequest(f.handler, "POST", sitePath(site, "backups"), map[string]any{}, adminCookie, adminCSRF); w.Code != 202 {
			t.Fatalf("back up now %d: %s", w.Code, w.Body)
		}
		m.Wait()
	}
	// Before any backup has ended there is nothing to carry.
	if sites := decodeSites(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, adminCookie, "").Body.Bytes()); len(sites) != 1 || sites[0].LastBackup != nil {
		t.Fatalf("no backup yet %+v", sites)
	}
	backUp()
	cookie, _ := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	b.bmu.Lock()
	b.statuses, b.lists = 0, 0
	b.bmu.Unlock()
	list := func(who string, cookie *http.Cookie) *sitebackups.BackupResult {
		t.Helper()
		w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, "")
		if w.Code != 200 {
			t.Fatalf("%s list %d: %s", who, w.Code, w.Body)
		}
		if !strings.Contains(w.Body.String(), `"last_backup":{"kind":"backup","status":`) {
			t.Fatalf("%s list has no last_backup: %s", who, w.Body)
		}
		sites := decodeSites(t, w.Body.Bytes())
		if len(sites) != 1 || sites[0].AccountID != site.AccountID || sites[0].LastBackup == nil {
			t.Fatalf("%s sites %+v", who, sites)
		}
		return sites[0].LastBackup
	}
	for _, who := range []struct {
		name   string
		cookie *http.Cookie
	}{{"customer", cookie}, {"admin", adminCookie}} {
		got := list(who.name, who.cookie)
		if got.Status != "failed" || got.Message != "The server's backup tools could not run, so nothing was backed up." || got.Actor != "local-operator" || got.FinishedAt.IsZero() {
			t.Fatalf("%s: last backup %+v", who.name, got)
		}
		plainForBoth(t, who.name, got.Message)
		if !strings.Contains(got.Detail, "run the installer again") {
			t.Fatalf("%s: Technical details lack the admin's step: %q", who.name, got.Detail)
		}
	}
	b.bmu.Lock()
	statuses, lists := b.statuses, b.lists
	b.bmu.Unlock()
	if statuses != 0 || lists != 0 {
		t.Fatalf("the list asked the account service for the backup status %d times and for the backups %d times", statuses, lists)
	}
	// A backup that worked is the last one now.
	b.backupErr = nil
	backUp()
	if got := list("customer", cookie); got.Status != "succeeded" || got.Message != "The site and its databases were backed up." || got.Detail != "" {
		t.Fatalf("after a backup that worked %+v", got)
	}
}
