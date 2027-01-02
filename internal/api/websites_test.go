package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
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
	"sifruno/internal/migrateverify"
	"sifruno/internal/sitebackups"
	"sifruno/internal/whmsource"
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
	// stateStands: a change of state takes, and is answered as unavailable.
	stateStands bool
	// hold, when set before the first request, keeps Create waiting until it
	// is closed.
	hold chan struct{}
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
	if b.hold != nil {
		<-b.hold
	}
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
	a, err := b.changed(fmt.Sprintf("state %s %s rev=%d reason=%q actor=%s", id, in.State, in.ExpectedRevision, in.Reason, actor), id, in.ExpectedRevision, func(a *hostaccounts.Account) { a.State = in.State })
	if err == nil && b.stateStands {
		return hostaccounts.Account{}, hostaccounts.ErrUnavailable
	}
	return a, err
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
	// their whole numbers: three, or five with the disk limits.
	if raw, ok := item["limits"]; ok {
		var limits map[string]json.Number
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.UseNumber()
		if dec.Decode(&limits) != nil || len(limits) != 3 && len(limits) != 5 {
			t.Fatalf("limits %s", raw)
		}
		keys := []string{"processes", "memory_mib", "cpu_percent", "io_mib_per_second", "iops"}
		for _, key := range keys[:len(limits)] {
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
	// note is there for an admin's own session while the site has one: the
	// text, when and its revision, and who unless it was the access key.
	if raw, ok := item["note"]; ok {
		var note map[string]any
		if json.Unmarshal(raw, &note) != nil || (len(note) != 3 && !(len(note) == 4 && note["changed_by"] != nil)) || note["changed_at"] == "" {
			t.Fatalf("note %s", raw)
		}
		if text, ok := note["text"].(string); !ok || text == "" {
			t.Fatalf("note.text %s", raw)
		}
		if revision, ok := note["revision"].(float64); !ok || revision < 1 {
			t.Fatalf("note.revision %s", raw)
		}
		delete(item, "note")
	}
	// note_unknown is there, and true, only when the notes were not readable.
	if raw, ok := item["note_unknown"]; ok {
		if string(raw) != "true" {
			t.Fatalf("note_unknown %s", raw)
		}
		delete(item, "note_unknown")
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
	// move is in the list, for an admin, when the website was moved here:
	// exactly the move's ID, where it is and its Cutover gate.
	if raw, ok := item["move"]; ok {
		var move map[string]string
		if json.Unmarshal(raw, &move) != nil || len(move) != 3 || !wizard.ValidID(move["job_id"]) ||
			!slices.Contains([]string{"comparing", "finishing", "copied", "ready"}, move["state"]) ||
			!slices.Contains([]string{wizard.GateClosed, wizard.GateOpen, wizard.GateAccepted, wizard.GateReady}, move["gate"]) {
			t.Fatalf("move %s", raw)
		}
		delete(item, "move")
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
		more = append(more, "redirects", "php_installable", "quota_mib")
	}
	want := slices.Sorted(slices.Values(append([]string{"account_id", "admin_url", "aliases", "always_https", "certificates_set_up", "created_at", "domain", "https", "kind", "php_version", "redirect_count", "revision", "site_folder_changed", "state", "url", "username", "wordpress_version"}, more...)))
	if !slices.Equal(keys, want) {
		t.Fatalf("website keys %q", keys)
	}
	var https map[string]any
	if err := json.Unmarshal(item["https"], &https); err != nil || len(https) != 2 && !(len(https) == 3 && (https["source"] == "copied" || https["temporary"] == true)) && !(len(https) == 4 && https["source"] == "own" && https["own"] != nil) {
		t.Fatalf("https %s", item["https"])
	}
	if _, ok := https["on"].(bool); !ok {
		t.Fatalf("https.on %s", item["https"])
	}
	if _, ok := https["not_after"].(string); !ok {
		t.Fatalf("https.not_after %s", item["https"])
	}
}

func TestWebsiteDiskIncreaseKeepsPHP(t *testing.T) {
	f, _, broker, _, site := actionsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	path := "/api/v1/websites/sites/" + site.AccountID
	before := decodeDetail(t, websiteRequest(f.handler, "GET", path, nil, cookie, ""))
	body := map[string]any{"quota_mib": 1048576, "expected_revision": site.Revision}
	got := decodeDetail(t, websiteRequest(f.handler, "POST", path+"/disk", body, cookie, csrf))
	before.QuotaMiB, before.Revision = 1048576, site.Revision+1
	if !reflect.DeepEqual(got, before) {
		t.Fatalf("updated detail %+v, want %+v", got, before)
	}
	if read := decodeDetail(t, websiteRequest(f.handler, "GET", path, nil, cookie, "")); !reflect.DeepEqual(read, got) {
		t.Fatalf("read after increase %+v", read)
	}
	if w := websiteRequest(f.handler, "POST", path+"/disk", body, cookie, csrf); w.Code != 409 || problemDetail(t, w) != websiteStale {
		t.Fatalf("stale request: %d %s", w.Code, w.Body)
	}
	want := fmt.Sprintf(`web %s php=8.3 quota=1048576 rev=%d reason="Disk quota increased on the website's page" actor=local-operator`, site.AccountID, site.Revision)
	if !slices.Equal(broker.changes, []string{want}) {
		t.Fatalf("broker changes %q", broker.changes)
	}
}

func TestWebsiteDiskRefusesInvalidChanges(t *testing.T) {
	f, _, broker, _, site := actionsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	for _, body := range []map[string]any{
		{"quota_mib": 63, "expected_revision": site.Revision},
		{"quota_mib": 1048577, "expected_revision": site.Revision},
		{"quota_mib": 64, "expected_revision": site.Revision},
		{"quota_mib": 1024, "expected_revision": site.Revision},
		{"quota_mib": 2048, "expected_revision": 0},
		{"quota_mib": 2048.5, "expected_revision": site.Revision},
		{"quota_mib": 2048, "expected_revision": site.Revision, "php_version": "8.2"},
	} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "disk"), body, cookie, csrf); w.Code != 422 {
			t.Errorf("%v: %d %s", body, w.Code, w.Body)
		}
	}
	if len(broker.changes) != 0 {
		t.Fatalf("unexpected changes %q", broker.changes)
	}
}

func TestWebsiteDiskRequiresActiveConfiguredSite(t *testing.T) {
	f, _, broker, _, site := actionsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	body := map[string]any{"quota_mib": 2048, "expected_revision": site.Revision}
	for _, test := range []struct {
		state, php    string
		quota, status int
	}{
		{"suspended", "8.3", 1024, 409},
		{"recovery_required", "8.3", 1024, 503},
		{"active", "", 1024, 503},
		{"active", "9.9", 1024, 503},
		{"active", "8.3", 63, 503},
		{"active", "8.3", 0, 503},
	} {
		broker.change(site.AccountID, func(account *hostaccounts.Account) {
			account.State = test.state
			account.Web = hostaccounts.WebState{PHPVersion: test.php, QuotaMiB: test.quota}
		})
		if w := websiteRequest(f.handler, "POST", sitePath(site, "disk"), body, cookie, csrf); w.Code != test.status {
			t.Fatalf("%+v: %d %s", test, w.Code, w.Body)
		}
	}
	if got := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, "")); got.QuotaMiB != 0 || len(broker.changes) != 0 {
		t.Fatalf("quota %d, changes %q", got.QuotaMiB, broker.changes)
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
	if string(one["quota_mib"]) != "1024" {
		t.Fatalf("disk quota %s", one["quota_mib"])
	}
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

func TestIncreaseWebsiteDiskDoesNotOverwriteConcurrentPHPChange(t *testing.T) {
	_, _, broker, _, site := actionsFixture(t)
	accounts, err := broker.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	broker.change(site.AccountID, func(account *hostaccounts.Account) {
		account.Web.PHPVersion = "8.2"
		account.Revision++
	})
	body := WebsiteDiskBody{QuotaMiB: 2048, ExpectedRevision: site.Revision}
	if _, err := increaseWebsiteDisk(t.Context(), Options{Accounts: broker}, accounts[0], body); err == nil {
		t.Fatal("accepted a revision that changed before SetWeb")
	}
	after, err := broker.List(t.Context())
	if err != nil || after[0].Web.PHPVersion != "8.2" || after[0].Web.QuotaMiB != 1024 || after[0].Revision != site.Revision+1 {
		t.Fatalf("after concurrent change: %+v, %v", after, err)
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
	// One that was at other work until the time was over has no fault to look for.
	broker.mu.Lock()
	broker.listErr = hostaccounts.ErrBusy
	broker.mu.Unlock()
	for _, path := range paths {
		w := websiteRequest(f.handler, "GET", path, nil, cookie, "")
		if w.Code != 503 || problemDetail(t, w) != websiteServerBusy || strings.Contains(w.Body.String(), "journalctl") {
			t.Fatalf("busy broker %s: %d %s", path, w.Code, w.Body.String())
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
	// The disk limits are there when the broker reports them.
	broker.change(limited.Result.AccountID, func(a *hostaccounts.Account) { a.Limits = hostaccounts.DefaultLimits })
	w = websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+limited.Result.AccountID, nil, cookie, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"limits":{"processes":100,"memory_mib":1024,"cpu_percent":100,"io_mib_per_second":50,"iops":2000}`) {
		t.Fatalf("site with disk limits %d: %s", w.Code, w.Body.String())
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
		"cronTooMany": cronTooMany, "siteLogKinds": siteLogKinds, "usageHistoryMissing": usageHistoryMissing, "usageHistoryUnread": usageHistoryUnread,
		"resourceUseMissing": resourceUseMissing,
		"filesNotSetUp":      filesNotSetUp, "filesSuspended": filesSuspended, "filesBadPath": filesBadPath, "filesSiteFolder": filesSiteFolder, "filesLsns": filesLsns,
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
	for _, err := range []error{hostaccounts.ErrConflict, hostaccounts.ErrNotFound, hostaccounts.ErrInvalid, hostaccounts.ErrRecovery, hostaccounts.ErrBusy, hostaccounts.ErrUnavailable, errors.New("no answer")} {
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
	// see on its Backups page, for each answer the broker can give.
	listErrors := []error{hostaccounts.ErrConflict, hostaccounts.ErrNotFound, hostaccounts.ErrInvalid, hostaccounts.ErrRecovery, hostaccounts.ErrBusy, hostaccounts.ErrUnavailable, errors.New("context deadline exceeded")}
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
	sentences["databaseCreateFailure removed"] = detail(databaseCreateFailure(context.Background(), "database", "shop_db", true, dbhost.ErrNotRegistered))
	sentences["databaseCreateFailure kept"] = detail(databaseCreateFailure(context.Background(), "database user", "shop_u", false, dbhost.ErrNotRegistered))
	sentences["databaseFailure down"] = detail(databaseFailure(context.Background(), dbhost.ErrUnavailable))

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
// Backups page gives, so a customer's Home names a failed one without a read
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
		t.Fatalf("the list asked the Panel helper for the backup status %d times and for the backups %d times", statuses, lists)
	}
	// A backup that worked is the last one now.
	b.backupErr = nil
	backUp()
	if got := list("customer", cookie); got.Status != "succeeded" || got.Message != "The site and its databases were backed up." || got.Detail != "" {
		t.Fatalf("after a backup that worked %+v", got)
	}
}

// heldMoves is the old server's migration surface for a move whose
// comparison and last step wait until the test lets them go, so the list
// can be read while the move compares and while it finishes.
type heldMoves struct {
	*migrationSpy
	finishing chan struct{} // the key step asks the old server to remove the key
	letFinish chan struct{}
	// ended is closed when the test ends, so a test that failed while a
	// step waits does not keep the runner waiting.
	ended chan struct{}
}

func (h *heldMoves) FinishMigration(ctx context.Context, id string, in hostaccounts.MigrationFinishInput, actor string) (hostaccounts.MigrationFinishResult, error) {
	h.hold(h.finishing, h.letFinish)
	return h.migrationSpy.FinishMigration(ctx, id, in, actor)
}

// hold says a step started and waits until the test lets it end, or ends.
func (h *heldMoves) hold(started, let chan struct{}) {
	select {
	case started <- struct{}{}:
	case <-h.ended:
		return
	}
	select {
	case <-let:
	case <-h.ended:
	}
}

// heldMoveFixture is migrationFixture with a comparison that waits: compared
// says it started, letCompare lets it end green.
func heldMoveFixture(t *testing.T) (siteFixture, *wizard.Runner, *heldMoves, chan struct{}, chan struct{}) {
	t.Helper()
	f := websiteFixture(t)
	store, err := wizard.OpenStore(filepath.Join(realTempDir(t), "wizard"))
	if err != nil {
		t.Fatal(err)
	}
	broker := &sitesBroker{}
	held := &heldMoves{migrationSpy: &migrationSpy{}, finishing: make(chan struct{}), letFinish: make(chan struct{}), ended: make(chan struct{})}
	compared, letCompare := make(chan struct{}), make(chan struct{})
	runner := wizard.New(broker, wizardDatabaseSpy{}, store, nil)
	logins := whmsource.NewSessions()
	runner.EnableMigrations(wizard.MigrationOptions{Broker: held, Databases: hashSpy{}, Connect: "127.0.0.1:80", Address: "203.0.113.7", WHM: logins,
		Verify: func(context.Context, migrateverify.Options) (migrateverify.Report, error) {
			held.hold(compared, letCompare)
			return migrateverify.Report{CutoverAllowed: true, Verdict: "CUTOVER ALLOWED", Counts: migrateverify.Counts{PagesCompared: 1, PagesPass: 1}}, nil
		}})
	// Cleanups run last first: the held steps are let go, then the runner ends.
	t.Cleanup(runner.Wait)
	t.Cleanup(func() { close(held.ended) })
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, Migrations: held.migrationSpy, MigrationLogins: logins, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, runner, held, compared, letCompare
}

// listedMoves reads the Websites list and gives each row's move by its
// hosting account, nil for a row without one.
func listedMoves(t *testing.T, f siteFixture, cookie *http.Cookie) map[string]map[string]string {
	t.Helper()
	w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, "")
	if w.Code != 200 {
		t.Fatalf("list %d: %s", w.Code, w.Body.String())
	}
	decodeSites(t, w.Body.Bytes())
	var body struct {
		Sites []map[string]json.RawMessage `json:"sites"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]string{}
	for _, site := range body.Sites {
		var id string
		_ = json.Unmarshal(site["account_id"], &id)
		var move map[string]string
		if raw, ok := site["move"]; ok {
			if err := json.Unmarshal(raw, &move); err != nil {
				t.Fatalf("move %s", raw)
			}
		}
		out[id] = move
	}
	return out
}

// TestWebsitesListCarriesTheMoveThatMadeIt: a website moved here carries
// its move, read from the move's own record (the job that made the
// website), so the Websites list can mark it and link to the move however
// many websites were made since. GET /api/v1/websites/jobs answers only
// the newest 20; the moved website keeps its move. A customer's session,
// and an admin's viewing as a customer, never gets it: the move and its
// page are the admin's (customer_routes.go: the jobs and every migration
// route are adminOnly).
func TestWebsitesListCarriesTheMoveThatMadeIt(t *testing.T) {
	f, runner, held, compared, letCompare := heldMoveFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	base := "/api/v1/websites/migrations"
	if w := websiteRequest(f.handler, "POST", base+"/sources", map[string]any{"host": "old.example.test", "port": 22}, cookie, csrf); w.Code != 200 {
		t.Fatalf("open: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", base+"/sources/"+testSourceID+"/host-key", map[string]any{"fingerprint": "SHA256:abc"}, cookie, csrf); w.Code != 200 {
		t.Fatalf("pin: %d %s", w.Code, w.Body.String())
	}
	w := websiteRequest(f.handler, "POST", base, map[string]any{"source": testSourceID, "username": "shopone"}, cookie, csrf)
	var started websiteJobBody
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &started) != nil {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	id := started.Job.ID
	// A step that never comes fails the test instead of keeping it waiting.
	reached := func(step chan struct{}, what string) {
		t.Helper()
		select {
		case <-step:
		case <-time.After(time.Minute):
			job, _ := runner.Get(id)
			t.Fatalf("the move did not reach %s: %+v %+v", what, job.Steps, job.Error)
		}
	}
	want := func(when string, state, gate string) string {
		t.Helper()
		moves := listedMoves(t, f, cookie)
		if len(moves) == 0 {
			t.Fatalf("%s: no website listed", when)
		}
		for account, move := range moves {
			if job, _ := runner.Get(id); job.Result != nil && job.Result.AccountID == account {
				if !reflect.DeepEqual(move, map[string]string{"job_id": id, "state": state, "gate": gate}) {
					t.Fatalf("%s: move %v, want %s with gate %s", when, move, state, gate)
				}
				return account
			}
		}
		t.Fatalf("%s: the moved website is not listed: %v", when, moves)
		return ""
	}

	// Copied, and compared with the old site: the server saved "succeeded"
	// first (migrate.go), so the website is listed while it compares.
	reached(compared, "its comparison")
	want("comparing", "comparing", wizard.GateClosed)
	letCompare <- struct{}{}
	// Its last step removes the move's key from the old server.
	reached(held.finishing, "its last step")
	want("finishing", "finishing", wizard.GateOpen)
	held.letFinish <- struct{}{}
	runner.Wait()
	moved := want("copied", "copied", wizard.GateOpen)

	// Twenty-one websites made since: the jobs list no longer names the
	// move, and the moved website still carries it. The others carry none.
	for i := 1; i <= 21; i++ {
		makeSite(t, runner, fmt.Sprintf("later%d.example", i), "8.3")
	}
	w = websiteRequest(f.handler, "GET", "/api/v1/websites/jobs", nil, cookie, "")
	var listed websiteJobListBody
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &listed) != nil || len(listed.Jobs) != 20 || strings.Contains(w.Body.String(), id) {
		t.Fatalf("jobs: %d, %d jobs, names the move: %v", w.Code, len(listed.Jobs), strings.Contains(w.Body.String(), id))
	}
	moves := listedMoves(t, f, cookie)
	if len(moves) != 22 {
		t.Fatalf("listed %d websites", len(moves))
	}
	for account, move := range moves {
		if account != moved && move != nil {
			t.Fatalf("a website made with New website carries a move: %v", move)
		}
	}
	want("older than the jobs list", "copied", wizard.GateOpen)

	// Compared again: an older move is compared like any other.
	if w := websiteRequest(f.handler, "POST", base+"/"+id+"/verify", map[string]any{}, cookie, csrf); w.Code >= 300 {
		t.Fatalf("compare again: %d %s", w.Code, w.Body.String())
	}
	reached(compared, "its second comparison")
	want("compared again", "comparing", wizard.GateOpen)
	letCompare <- struct{}{}
	runner.Wait()
	want("compared again, ended", "copied", wizard.GateOpen)

	// The customer of the moved website, and the admin viewing as them, get
	// the website without its move.
	customer, _ := customerSession(t, f, cookie, csrf, "alice", loopback(f), moved)
	if got := listedMoves(t, f, customer); len(got) != 1 || got[moved] != nil {
		t.Fatalf("customer: %v", got)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as", map[string]string{"username": "alice"}, cookie, csrf); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body.String())
	}
	if got := listedMoves(t, f, cookie); len(got) != 1 || got[moved] != nil {
		t.Fatalf("viewing as: %v", got)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/view-as/end", map[string]string{}, cookie, csrf); w.Code != 200 {
		t.Fatalf("end view as: %d", w.Code)
	}

	// Marked ready for Cutover: only the DNS change is left.
	if w := websiteRequest(f.handler, "POST", base+"/"+id+"/ready", map[string]any{}, cookie, csrf); w.Code != 200 {
		t.Fatalf("ready: %d %s", w.Code, w.Body.String())
	}
	want("ready", "ready", wizard.GateReady)
	// The one-site read is the website's page: it reads the move itself.
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+moved, nil, cookie, ""); w.Code != 200 || strings.Contains(w.Body.String(), `"move"`) {
		t.Fatalf("one site: %d %s", w.Code, w.Body.String())
	}
}

// moveSteps are a move's ten steps, each in the state given by name, done
// otherwise.
func moveSteps(states map[string]string) []wizard.Step {
	names := []string{wizard.StepSource, wizard.StepPHP, wizard.StepAccount, wizard.StepWeb, wizard.StepFiles, wizard.StepDatabase, wizard.StepCron, wizard.StepSSL, wizard.StepVerify, wizard.StepKey}
	steps := make([]wizard.Step, len(names))
	for i, name := range names {
		state := wizard.StepDone
		if s, ok := states[name]; ok {
			state = s
		}
		steps[i] = wizard.Step{Name: name, Title: name, State: state}
	}
	return steps
}

// TestWebsitesListMoveFromTheStoredRecord: the move a website carries is
// read from the record the panel keeps (jobs.json), for every gate, and
// after a panel restart cut a comparison and the last step short (job.go
// closedAfterRestart: they are no longer running). A partly deleted
// website, a website made with New website and a move whose record has no
// move details carry none; a website deleted since is not listed.
func TestWebsitesListMoveFromTheStoredRecord(t *testing.T) {
	f := websiteFixture(t)
	dir := filepath.Join(realTempDir(t), "wizard")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	account := func(n int) string { return fmt.Sprintf("%032x", n) }
	at := func(n int) string { return time.Date(2026, 12, 1, 10, n, 0, 0, time.UTC).Format(time.RFC3339) }
	verified := func(allowed bool) *wizard.VerifySummary {
		return &wizard.VerifySummary{Ran: true, CutoverAllowed: allowed, Verdict: "CUTOVER ALLOWED", Lines: []string{}, Problems: []string{}}
	}
	move := func(n int, gate string, verify *wizard.VerifySummary, steps map[string]string) wizard.Job {
		domain := fmt.Sprintf("moved%d.example", n)
		return wizard.Job{ID: fmt.Sprintf("%032x", 0xa00+n), Kind: wizard.KindMigration, Domain: domain, Username: fmt.Sprintf("moved%d", n), State: wizard.StateSucceeded,
			Steps: moveSteps(steps), Result: &wizard.Result{URL: "https://" + domain + "/", AccountID: account(n)}, Actor: "local-operator", CreatedAt: at(n), UpdatedAt: at(n),
			Migration: &wizard.Migration{Source: strings.Repeat("e", 32), SourceHost: "old.example.test", SourceUser: fmt.Sprintf("moved%d", n), Databases: []string{}, DatabaseUsers: []string{},
				Tables: []wizard.TableDifference{}, Notes: []string{}, Converted: []hostaccounts.MigrationFolder{}, Probes: []migrateverify.Probe{}, Verify: verify, Gate: gate, Activity: []wizard.Activity{}}}
	}
	wordpressSteps := []wizard.Step{{Name: "account", State: "done"}, {Name: "web", State: "done"}, {Name: "ssl", State: "done"}, {Name: "database", State: "done"}, {Name: "wordpress", State: "done"}}
	made := wizard.Job{ID: fmt.Sprintf("%032x", 0xb01), Kind: wizard.KindWordPress, Domain: "made.example", Username: "made", State: wizard.StateSucceeded, Steps: wordpressSteps,
		Result: &wizard.Result{URL: "https://made.example/", AdminURL: "https://made.example/wp-admin/", WordPressVersion: "6.9", AccountID: account(1)}, Actor: "local-operator", CreatedAt: at(1), UpdatedAt: at(1)}
	closed := move(2, wizard.GateClosed, verified(false), nil)
	accepted := move(3, wizard.GateAccepted, verified(false), nil)
	ready := move(4, wizard.GateReady, verified(true), nil)
	// Saved while the comparison and the last step ran; the panel stopped.
	cut := move(5, wizard.GateClosed, &wizard.VerifySummary{Running: true, Lines: []string{}, Problems: []string{}}, map[string]string{wizard.StepVerify: wizard.StepRunning, wizard.StepKey: wizard.StepPending})
	partly := move(6, wizard.GateOpen, verified(true), nil)
	partly.DeleteRevision = 4
	removed := move(7, wizard.GateOpen, verified(true), nil)
	removed.RemovedAt = at(30)
	bare := move(8, wizard.GateOpen, verified(true), nil)
	bare.Migration = nil
	raw, err := json.Marshal(map[string]any{"version": 1, "jobs": []wizard.Job{made, closed, accepted, ready, cut, partly, removed, bare}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "jobs.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := wizard.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	broker := &sitesBroker{}
	// The partly deleted website's and the deleted website's hosting accounts are gone.
	for _, n := range []int{1, 2, 3, 4, 5, 8} {
		broker.accounts = append(broker.accounts, hostaccounts.Account{ID: account(n), Username: fmt.Sprintf("site%d", n), Domain: fmt.Sprintf("moved%d.example", n), State: "active", Revision: 2})
	}
	runner := wizard.New(broker, wizardDatabaseSpy{}, store, nil)
	t.Cleanup(runner.Wait)
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, _ := websiteSignIn(t, f)

	moves := listedMoves(t, f, cookie)
	wantMove := func(job wizard.Job, state, gate string) map[string]string {
		return map[string]string{"job_id": job.ID, "state": state, "gate": gate}
	}
	want := map[string]map[string]string{
		account(1): nil,
		account(2): wantMove(closed, "copied", wizard.GateClosed),
		account(3): wantMove(accepted, "copied", wizard.GateAccepted),
		account(4): wantMove(ready, "ready", wizard.GateReady),
		// A comparison the restart cut short did not run: nothing is running.
		account(5): wantMove(cut, "copied", wizard.GateClosed),
		account(6): nil,
		account(8): nil,
	}
	if !reflect.DeepEqual(moves, want) {
		t.Fatalf("moves %v\nwant %v", moves, want)
	}
}

// TestWebsiteMoveFollowsTheMovePage: where a move is, in the order the
// Move page reads its job (move-history.ts moveLine, move-queue.ts
// holdsSlot), including the moment between the end of the comparison and
// the start of the last step, which the live move passes too fast to read.
func TestWebsiteMoveFollowsTheMovePage(t *testing.T) {
	id := strings.Repeat("c", 32)
	job := func(gate string, verify *wizard.VerifySummary, steps map[string]string) wizard.Job {
		return wizard.Job{ID: id, Kind: wizard.KindMigration, State: wizard.StateSucceeded, Steps: moveSteps(steps), Migration: &wizard.Migration{Gate: gate, Verify: verify}}
	}
	ran := &wizard.VerifySummary{Ran: true, CutoverAllowed: true}
	for _, tc := range []struct {
		name string
		job  wizard.Job
		want string
	}{
		{"its own comparison", job(wizard.GateClosed, nil, map[string]string{wizard.StepVerify: wizard.StepRunning, wizard.StepKey: wizard.StepPending}), "comparing"},
		{"compared again", job(wizard.GateOpen, &wizard.VerifySummary{Running: true}, nil), "comparing"},
		{"compared, the last step not begun", job(wizard.GateOpen, ran, map[string]string{wizard.StepKey: wizard.StepPending}), "finishing"},
		{"the last step runs", job(wizard.GateOpen, ran, map[string]string{wizard.StepKey: wizard.StepRunning}), "finishing"},
		{"the last step failed: the key stays, the move is copied", job(wizard.GateOpen, ran, map[string]string{wizard.StepKey: wizard.StepFailed}), "copied"},
		{"the comparison could not run", job(wizard.GateClosed, &wizard.VerifySummary{}, map[string]string{wizard.StepVerify: wizard.StepFailed}), "copied"},
		{"accepted", job(wizard.GateAccepted, ran, nil), "copied"},
		{"marked ready", job(wizard.GateReady, ran, nil), "ready"},
	} {
		got := websiteMove(tc.job)
		if got == nil || *got != (WebsiteMove{JobID: id, State: tc.want, Gate: tc.job.Migration.Gate}) {
			t.Errorf("%s: %+v, want %s", tc.name, got, tc.want)
		}
	}
	made := wizard.Job{ID: id, Kind: wizard.KindWordPress, State: wizard.StateSucceeded}
	bare := job(wizard.GateOpen, ran, nil)
	bare.Migration = nil
	if websiteMove(made) != nil || websiteMove(bare) != nil {
		t.Error("a website made with New website, or a move without its record, carries a move")
	}
}

// A refused configuration test is put back before anyone reads about it, and
// OpenLiteSpeed's test mode deletes its own log, so error.log has nothing: the
// step is to run the test, as the wizard says.
func TestARejectedWebConfigPointsAtTheConfigTest(t *testing.T) {
	if !strings.Contains(phpSettingsRejected, "/usr/local/lsws/bin/openlitespeed -t") || strings.Contains(phpSettingsRejected, "error.log") {
		t.Errorf("phpSettingsRejected: %s", phpSettingsRejected)
	}
}

// Sentences only an admin reads give the step itself, not "ask whoever runs
// this server", which is the reader.
func TestAdminOnlySentencesDoNotSendTheAdminToSomeoneElse(t *testing.T) {
	for name, s := range map[string]string{
		"websiteReasonNoStore": websiteReasonNoStore, "websiteReasonNotKept": websiteReasonNotKept(false), "websiteFolderNeedsCheck": websiteFolderNeedsCheck,
		"phpSettingsRejected": phpSettingsRejected, "sftpKeysDamagedAdmin": sftpKeysDamagedAdmin, "exportNoDBAdmin": exportNoDBAdmin,
	} {
		if strings.Contains(strings.ToLower(s), "whoever runs") {
			t.Errorf("%s: %s", name, s)
		}
	}
	for _, step := range []string{"database", "dump", "space", "files", "other"} {
		for _, detail := range []string{"mariadb: error", "The database is too large."} {
			p := exportStepProblem(step, detail)
			if strings.Contains(p.Next, "whoever runs") && (p.adminNext == "" || strings.Contains(p.adminNext, "whoever runs")) {
				t.Errorf("%s: no step for an admin: %+v", step, p)
			}
		}
	}
	for _, err := range []error{hostaccounts.ErrRecovery, errors.New("lost")} {
		if p := exportProblem(err); p.adminNext == "" || strings.Contains(p.adminNext, "whoever runs") {
			t.Errorf("%v: no step for an admin: %+v", err, p)
		}
	}
}
