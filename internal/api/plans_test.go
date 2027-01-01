package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/plans"
	"sifruno/internal/wizard"
)

// planBroker is the sites broker with the plan operation and disk use.
type planBroker struct {
	*toolsBroker
	planErr error
	webDone func() // called after a web change
}

func (b *planBroker) SetWeb(ctx context.Context, id string, in hostaccounts.WebInput, actor string) (hostaccounts.WebResult, error) {
	res, err := b.toolsBroker.SetWeb(ctx, id, in, actor)
	if b.webDone != nil {
		b.webDone()
	}
	return res, err
}

func (b *planBroker) SetPlan(ctx context.Context, id string, in hostaccounts.PlanInput, _ string) (hostaccounts.Account, error) {
	if err := cmp.Or(b.planErr, ctx.Err()); err != nil {
		return hostaccounts.Account{}, err
	}
	return b.changed(fmt.Sprintf("plan %s %q %+v rev=%d", id, in.Plan, in.Limits, in.ExpectedRevision), id, in.ExpectedRevision, func(a *hostaccounts.Account) {
		a.Plan = in.Plan
		if in.Limits != (hostaccounts.AccountLimits{}) {
			a.Limits = in.Limits
		}
	})
}

type plansTest struct {
	siteFixture
	runner *wizard.Runner
	broker *planBroker
	store  *plans.Store
	cookie *http.Cookie
	csrf   string
}

func newPlansTest(t *testing.T) plansTest {
	t.Helper()
	f := websiteFixture(t)
	jobs, err := wizard.OpenStore(filepath.Join(realTempDir(t), "wizard"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := plans.Open(filepath.Join(realTempDir(t), "plans"))
	if err != nil {
		t.Fatal(err)
	}
	broker := &planBroker{toolsBroker: &toolsBroker{sitesBroker: &sitesBroker{}}}
	runner := wizard.New(broker, wizardDatabaseSpy{}, jobs, nil)
	t.Cleanup(runner.Wait)
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, Plans: store, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, csrf := websiteSignIn(t, f)
	return plansTest{f, runner, broker, store, cookie, csrf}
}

// site makes a website with the broker's default limits.
func (p plansTest) site(t *testing.T, domain string) string {
	t.Helper()
	id := makeSite(t, p.runner, domain, "8.3").Result.AccountID
	p.broker.change(id, func(a *hostaccounts.Account) {
		a.Plan, a.Limits = "default", hostaccounts.DefaultLimits
	})
	return id
}

func (p plansTest) account(t *testing.T, id string) hostaccounts.Account {
	t.Helper()
	accounts, _ := p.broker.List(context.Background())
	i := slices.IndexFunc(accounts, func(a hostaccounts.Account) bool { return a.ID == id })
	return accounts[i]
}

func (p plansTest) post(path string, body any) *httptest.ResponseRecorder {
	return websiteRequest(p.handler, "POST", path, body, p.cookie, p.csrf)
}

func (p plansTest) list(t *testing.T) PlanList {
	t.Helper()
	w := websiteRequest(p.handler, "GET", plansPath, nil, p.cookie, "")
	var out PlanList
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	return out
}

func planBody(name string, disk, memory int, revision uint64) map[string]any {
	return map[string]any{"name": name, "disk_mib": disk, "processes": 120, "memory_mib": memory, "cpu_percent": 100, "io_mib_per_second": 50, "iops": 2000, "expected_revision": revision}
}

func (p plansTest) plan(t *testing.T, name string, disk, memory int) string {
	t.Helper()
	w := p.post(plansPath, planBody(name, disk, memory, p.list(t).Revision))
	if w.Code != 200 {
		t.Fatalf("create %s: %d %s", name, w.Code, w.Body)
	}
	for _, e := range p.list(t).Plans {
		if e.Name == name {
			return e.ID
		}
	}
	t.Fatal("not listed")
	return ""
}

func (p plansTest) put(t *testing.T, id, plan string) *httptest.ResponseRecorder {
	t.Helper()
	return p.post("/api/v1/websites/sites/"+id+"/plan", map[string]any{"plan": plan, "expected_revision": p.account(t, id).Revision})
}

func TestPlanPutOnAWebsiteAndChanged(t *testing.T) {
	p := newPlansTest(t)
	id := p.site(t, "one.example")
	starter := p.plan(t, "Starter", 2048, 1024)

	w := p.put(t, id, "starter")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"plan":{"id":"`+starter+`","name":"Starter","standing":"same"}`) || !strings.Contains(w.Body.String(), `"quota_mib":2048`) {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	a := p.account(t, id)
	if a.Plan != "Starter" || a.Web.QuotaMiB != 2048 || a.Limits.Processes != 120 {
		t.Fatalf("account %+v", a)
	}

	// Changing the plan changes no website; the list says it has the old
	// limits, and a change by hand says so.
	before := len(p.broker.changes)
	if w := p.post(plansPath+"/"+starter, planBody("Basic", 4096, 2048, 1)); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	got := p.list(t).Plans[0]
	if len(p.broker.changes) != before || got.Name != "Basic" || len(got.Websites) != 1 || got.Websites[0].Standing != "earlier" || got.Websites[0].Limits.DiskMiB != 2048 {
		t.Fatalf("after save: %+v", got)
	}
	p.broker.change(id, func(a *hostaccounts.Account) { a.Limits.MemoryMiB = 3000 })
	if got := p.list(t).Plans[0].Websites[0]; got.Standing != "own" {
		t.Fatalf("by hand: %+v", got)
	}
	if w := p.post(plansPath+"/"+starter, planBody("Basic", 4096, 2048, 1)); w.Code != 409 {
		t.Fatalf("stale save: %d %s", w.Code, w.Body)
	}
}

// The WHMCS module compares a product's plan with these names: after a
// rename the product still has the old one.
func TestWebsitePlanSaysItsFormerNames(t *testing.T) {
	p := newPlansTest(t)
	id := p.site(t, "renamed.example")
	starter := p.plan(t, "Starter", 2048, 1024)
	if w := p.put(t, id, starter); w.Code != 200 || strings.Contains(w.Body.String(), "former_names") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := p.post(plansPath+"/"+starter, planBody("Basic", 2048, 1024, p.list(t).Revision)); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	const want = `"name":"Basic","standing":"same","former_names":["Starter"]`
	if w := websiteRequest(p.handler, "GET", "/api/v1/websites/sites/"+id, nil, p.cookie, ""); w.Code != 200 || !strings.Contains(w.Body.String(), want) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestPlanNeverSetsTheDiskBelowWhatIsUsed(t *testing.T) {
	p := newPlansTest(t)
	id := p.site(t, "full.example")
	p.broker.change(id, func(a *hostaccounts.Account) { a.Web.QuotaMiB = 8192 })
	p.plan(t, "Small", 2048, 1024)
	refused := func(status int, words string) {
		t.Helper()
		before := p.account(t, id)
		w := p.put(t, id, "Small")
		if w.Code != status || !strings.Contains(problemDetail(t, w), words) || p.account(t, id).Revision != before.Revision {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	// No usage: not lowered. Used more than the plan: not lowered.
	refused(503, "did not say how much disk")
	p.broker.usage = []hostaccounts.SiteUsage{{AccountID: id, DiskUsedKiB: 3000 << 10}}
	refused(409, "uses 3000 MB")
	// At the limit, or so close that no whole MiB is left: it could save nothing.
	p.broker.usage[0].DiskUsedKiB = 2047<<10 + 1
	refused(409, "the disk limit of the plan Small is 2 GB")
	p.broker.change(id, func(a *hostaccounts.Account) { a.State = "suspended" })
	refused(409, "suspended")
	p.broker.change(id, func(a *hostaccounts.Account) { a.State = "active" })
	p.broker.usage[0].DiskUsedKiB = 2047 << 10
	if w := p.put(t, id, "Small"); w.Code != 200 || p.account(t, id).Web.QuotaMiB != 2048 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// Once the disk limit is the plan's, no answer may say that nothing changed,
// and only a refusal may say that the rest was not applied.
func TestPlanHalfAppliedSaysSo(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		known  bool
	}{
		{hostaccounts.ErrConflict, 409, true},
		{hostaccounts.ErrInvalid, 422, true},
		{hostaccounts.ErrWebRejected, 422, true},
		{hostaccounts.ErrNotFound, 404, true},
		{hostaccounts.ErrRecovery, 503, false},
		{hostaccounts.ErrUnavailable, 503, false},
	} {
		t.Run(c.err.Error(), func(t *testing.T) {
			p := newPlansTest(t)
			id := p.site(t, "half.example")
			p.plan(t, "Starter", 2048, 1024)
			p.broker.planErr = c.err
			w := p.put(t, id, "Starter")
			words := problemDetail(t, w)
			if w.Code != c.status || !strings.HasPrefix(words, "The disk limit is now 2 GB, as the plan Starter has it") || !strings.Contains(words, "Reload the page") {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if strings.Contains(strings.ToLower(words), "nothing changed") || strings.Contains(words, "was not applied") != c.known || strings.Contains(words, "cannot tell whether the rest") == c.known {
				t.Fatalf("%s", words)
			}
			if a := p.account(t, id); a.Web.QuotaMiB != 2048 || a.Plan != "default" {
				t.Fatalf("account %+v", a)
			}
		})
	}
}

// A browser that gives up after the disk limit changed does not keep the
// website from getting the rest of the plan.
func TestPlanIsFinishedForABrowserThatLeft(t *testing.T) {
	p := newPlansTest(t)
	id := p.site(t, "left.example")
	p.plan(t, "Starter", 2048, 1024)
	ctx, leave := context.WithCancel(context.Background())
	p.broker.webDone = leave
	b, _ := json.Marshal(map[string]any{"plan": "Starter", "expected_revision": p.account(t, id).Revision})
	r := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/websites/sites/"+id+"/plan", strings.NewReader(string(b))).WithContext(ctx)
	r.RemoteAddr = "127.0.0.1:14000"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://127.0.0.1:8080")
	r.Header.Set("X-CSRF-Token", p.csrf)
	r.AddCookie(p.cookie)
	p.handler.ServeHTTP(httptest.NewRecorder(), r)
	if a := p.account(t, id); ctx.Err() == nil || a.Web.QuotaMiB != 2048 || a.Plan != "Starter" {
		t.Fatalf("account %+v", a)
	}
}

// With a damaged plans.json the panel does not know a website's plan, and
// must not read as if it were on none.
func TestDamagedPlansDoNotReadAsCustom(t *testing.T) {
	p := newPlansTest(t)
	on, off := p.site(t, "on.example"), p.site(t, "off.example")
	if w := p.put(t, on, p.plan(t, "Starter", 1024, 1024)); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	unknown := func(id string) (one, listed bool) {
		t.Helper()
		var site Website
		w := websiteRequest(p.handler, "GET", "/api/v1/websites/sites/"+id, nil, p.cookie, "")
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &site) != nil || site.PlanUnknown && site.Plan != nil {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		var all struct{ Sites []Website }
		w = websiteRequest(p.handler, "GET", "/api/v1/websites/sites", nil, p.cookie, "")
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &all) != nil || len(all.Sites) != 2 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return site.PlanUnknown, all.Sites[slices.IndexFunc(all.Sites, func(s Website) bool { return s.AccountID == id })].PlanUnknown
	}
	if one, listed := unknown(on); one || listed {
		t.Fatal("unknown while the plans can be read")
	}
	if err := os.WriteFile(p.store.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if one, listed := unknown(on); !one || !listed {
		t.Fatalf("on a plan: %v %v", one, listed)
	}
	if one, listed := unknown(off); one || listed {
		t.Fatalf("on no plan: %v %v", one, listed)
	}
}

func TestPlanInUseIsNotDeletedUntilTakenOff(t *testing.T) {
	p := newPlansTest(t)
	id := p.site(t, "used.example")
	starter := p.plan(t, "Starter", 1024, 1024)
	if w := p.put(t, id, starter); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	del := func() *httptest.ResponseRecorder {
		return p.post(plansPath+"/"+starter+"/delete", map[string]any{"expected_revision": p.list(t).Revision})
	}
	if w := del(); w.Code != 409 || problemDetail(t, w) != "The plan Starter is in use, so it was not deleted. On it: used.example. Put each website on another plan, or choose Custom (no plan), on its Settings page under Plan, then delete the plan." {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	p.broker.listErr = errors.New("down")
	if w := p.post(plansPath+"/"+starter+"/delete", map[string]any{"expected_revision": 1}); w.Code != 503 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	p.broker.listErr = nil
	limits := p.account(t, id).Limits
	if w := p.put(t, id, ""); w.Code != 200 || strings.Contains(w.Body.String(), `"plan":`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if a := p.account(t, id); a.Plan != "default" || a.Limits != limits {
		t.Fatalf("account %+v", a)
	}
	// A hosting account that is no website has no Settings page to send
	// anyone to.
	other, _ := p.broker.Create(context.Background(), hostaccounts.CreateInput{Username: "other", Domain: "other.example"}, "")
	p.broker.change(other.ID, func(a *hostaccounts.Account) { a.Plan = "Starter" })
	if w := del(); w.Code != 409 || !strings.Contains(problemDetail(t, w), "not websites here: other.example. The panel cannot change their plan") || strings.Contains(problemDetail(t, w), "Settings page") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	p.broker.change(other.ID, func(a *hostaccounts.Account) { a.Plan = "default" })
	if w := del(); w.Code != 200 || len(p.list(t).Plans) != 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestPlanWithNewWebsite(t *testing.T) {
	p := newPlansTest(t)
	p.plan(t, "Starter", 3072, 1024)
	body := map[string]any{"domain": "new.example", "php_version": "8.3", "database": "none", "database_password": "", "plan": "Nothing"}
	w := p.post("/api/v1/websites/php", body)
	if w.Code != 422 || !strings.Contains(problemDetail(t, w), `no plan "Nothing"`) || len(p.runner.List()) != 0 || len(p.broker.accounts) != 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	body["plan"], body["quota_mib"] = "Starter", 1024
	if w := p.post("/api/v1/websites/php", body); w.Code != 422 || !strings.Contains(problemDetail(t, w), "not both") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	delete(body, "quota_mib")
	if w := p.post("/api/v1/websites/php", body); w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	p.runner.Wait()
	accounts, _ := p.broker.List(context.Background())
	if len(accounts) != 1 || accounts[0].Plan != "Starter" || accounts[0].Web.QuotaMiB != 3072 || accounts[0].Limits.Processes != 120 {
		t.Fatalf("%+v %+v", accounts, p.runner.List())
	}
}

// A token lists the plans and puts a website on one; only a signed-in admin
// makes, changes or deletes them. A websites token puts a website on one
// and nothing else here.
func TestPlansAndAPITokens(t *testing.T) {
	p := newPlansTest(t)
	id := p.site(t, "api.example")
	p.plan(t, "Starter", 1024, 1024)
	for _, scope := range []string{"admin", "websites"} {
		w := p.post("/api/v1/session/tokens", map[string]any{"name": scope, "scope": scope})
		var made struct{ Token string }
		if w.Code/100 != 2 || json.Unmarshal(w.Body.Bytes(), &made) != nil {
			t.Fatalf("token: %d %s", w.Code, w.Body)
		}
		call := func(method, path string, body any) int {
			raw, _ := json.Marshal(body)
			r := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, strings.NewReader(string(raw)))
			r.RemoteAddr = "127.0.0.1:14000"
			r.Header.Set("Authorization", "Bearer "+made.Token)
			r.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			p.handler.ServeHTTP(rec, r)
			return rec.Code
		}
		wantList := map[string]int{"admin": 200, "websites": 403}[scope]
		if got := call("GET", plansPath, nil); got != wantList {
			t.Errorf("%s list: %d", scope, got)
		}
		for _, path := range []string{plansPath, plansPath + "/" + p.list(t).Plans[0].ID, plansPath + "/" + p.list(t).Plans[0].ID + "/delete"} {
			if got := call("POST", path, planBody("Other", 1024, 1024, 1)); got != 403 {
				t.Errorf("%s POST %s: %d", scope, path, got)
			}
		}
		if got := call("POST", "/api/v1/websites/sites/"+id+"/plan", map[string]any{"plan": "Starter", "expected_revision": p.account(t, id).Revision}); got != 200 {
			t.Errorf("%s put: %d", scope, got)
		}
	}
	if len(p.list(t).Plans) != 1 {
		t.Fatal("a token changed the plans")
	}
}

func TestPlanThatCannotBePutOnLeavesNoWebsite(t *testing.T) {
	p := newPlansTest(t)
	p.plan(t, "Starter", 1024, 1024)
	p.broker.planErr = hostaccounts.ErrUnavailable
	w := p.post("/api/v1/websites/php", map[string]any{"domain": "no.example", "php_version": "8.3", "database": "none", "database_password": "", "plan": "Starter"})
	if w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	p.runner.Wait()
	job := p.runner.List()[0]
	accounts, _ := p.broker.List(context.Background())
	if job.State != wizard.StateFailed || !strings.Contains(fmt.Sprint(job.Error), "plan Starter could not be put on it") || len(accounts) != 0 {
		t.Fatalf("%+v %+v %+v", job, job.Error, accounts)
	}
}
