package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"sifruno/internal/activitylog"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/plans"
	"sifruno/internal/wizard"
)

const (
	makePHP        = "/api/v1/websites/php"
	makeWordPress  = "/api/v1/websites/wordpress"
	websiteJobs    = "/api/v1/websites/jobs"
	allowanceRoute = "/api/v1/websites/allowance"
	resellerGrant  = "/api/v1/session/customers/agency/reseller"
)

// heldBroker makes PHP websites and test copies that wait for release, when it
// is set.
type heldBroker struct {
	*planBroker
	mu      sync.Mutex
	release chan struct{}
}

func (b *heldBroker) InstallPlaceholder(ctx context.Context, id string, in hostaccounts.PlaceholderInput, actor string) (hostaccounts.PlaceholderResult, error) {
	b.wait()
	return b.planBroker.InstallPlaceholder(ctx, id, in, actor)
}

func (b *heldBroker) wait() {
	b.mu.Lock()
	release := b.release
	b.mu.Unlock()
	if release != nil {
		<-release
	}
}

// hold makes the next websites wait until the function it answers is called.
func (b *heldBroker) hold() (let func()) {
	release := make(chan struct{})
	b.mu.Lock()
	b.release = release
	b.mu.Unlock()
	return sync.OnceFunc(func() {
		b.mu.Lock()
		b.release = nil
		b.mu.Unlock()
		close(release)
	})
}

type login struct {
	cookie *http.Cookie
	csrf   string
}

// resellerRig is a panel with a reseller, agency, that has first and may make
// websites on the small plan; its customer bakery has first too. rival is
// another customer, with a website the reseller must not reach into.
type resellerRig struct {
	siteFixture
	options               Options
	broker                *heldBroker
	runner                *wizard.Runner
	jobs                  string
	plans                 *plans.Store
	activity              *activitylog.Store
	first, others         string
	small, big            string
	admin, agency, bakery login
	rival                 login
}

func newResellerRig(t *testing.T, websites int) *resellerRig {
	t.Helper()
	f := websiteFixture(t)
	dir := realTempDir(t)
	old := phpRoot
	phpRoot = filepath.Join(dir, "lsws")
	t.Cleanup(func() { phpRoot = old })
	for _, v := range []string{"82", "83"} {
		bin := filepath.Join(phpRoot, "lsphp"+v, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bin, "lsphp"), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r := &resellerRig{siteFixture: f, jobs: filepath.Join(dir, "wizard"), activity: openActivity(t, filepath.Join(dir, "activity"))}
	store, err := wizard.OpenStore(r.jobs)
	if err != nil {
		t.Fatal(err)
	}
	if r.plans, err = plans.Open(filepath.Join(dir, "plans")); err != nil {
		t.Fatal(err)
	}
	r.broker = &heldBroker{planBroker: &planBroker{toolsBroker: &toolsBroker{sitesBroker: &sitesBroker{}}}}
	r.runner = wizard.New(r.broker, wizardDatabaseSpy{}, store, nil)
	t.Cleanup(func() { r.runner.Wait() })
	r.options = Options{Operator: f.manager, Accounts: r.broker, Wizard: r.runner, Plans: r.plans, Sites: f.store, Trail: f.journal, Activity: r.activity,
		PanelHosts: []string{"panel.host.example"}, MailHost: "mail.host.example", AllowedOrigins: []string{"http://127.0.0.1:8080"}}
	r.handler = New(r.options)
	r.first = makeSite(t, r.runner, "agency.example", "8.3").Result.AccountID
	r.others = makeSite(t, r.runner, "shop.rival.example", "8.3").Result.AccountID

	r.admin.cookie, r.admin.csrf = websiteSignIn(t, r.siteFixture)
	for i, name := range []string{"Small", "Big"} {
		if w := r.post(r.admin, plansPath, planBody(name, 2048*(i+1), 1024, uint64(i))); w.Code != 200 {
			t.Fatalf("plan %s: %d %s", name, w.Code, w.Body)
		}
	}
	saved, err := r.plans.Read()
	if err != nil || len(saved.Plans) != 2 {
		t.Fatalf("plans: %+v %v", saved, err)
	}
	for _, p := range saved.Plans {
		if p.Name == "Small" {
			r.small = p.ID
		} else {
			r.big = p.ID
		}
	}
	r.agency.cookie, r.agency.csrf = customerSession(t, r.siteFixture, r.admin.cookie, r.admin.csrf, "agency", loopback(r.siteFixture), r.first)
	r.rival.cookie, r.rival.csrf = customerSession(t, r.siteFixture, r.admin.cookie, r.admin.csrf, "rival", loopback(r.siteFixture), r.others)
	r.grant(t, websites, r.small)
	w := r.post(r.agency, "/api/v1/session/my-customers", map[string]any{"username": "bakery", "websites": []string{r.first}})
	var made operator.CustomerSetupLink
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &made) != nil {
		t.Fatalf("the reseller's customer: %d %s", w.Code, w.Body)
	}
	r.bakery.cookie, r.bakery.csrf = setUpFromLink(t, r.handler, made.SetupLink)
	return r
}

func (r *resellerRig) grant(t *testing.T, websites int, plans ...string) {
	t.Helper()
	if w := r.post(r.admin, resellerGrant, map[string]any{"customers": 5, "websites": websites, "plans": plans}); w.Code != 200 {
		t.Fatalf("the grant: %d %s", w.Code, w.Body)
	}
}

func (r *resellerRig) post(as login, path string, body any) *httptest.ResponseRecorder {
	return websiteRequest(r.handler, "POST", path, body, as.cookie, as.csrf)
}

func (r *resellerRig) get(as login, path string) *httptest.ResponseRecorder {
	return websiteRequest(r.handler, "GET", path, nil, as.cookie, "")
}

// php is a reseller's request for an empty PHP website.
func (r *resellerRig) php(domain string, change ...any) map[string]any {
	body := map[string]any{"domain": domain, "php_version": "8.3", "database": "none", "plan": r.small}
	for i := 0; i+1 < len(change); i += 2 {
		if change[i+1] == nil {
			delete(body, change[i].(string))
		} else {
			body[change[i].(string)] = change[i+1]
		}
	}
	return body
}

// made starts one and waits for it.
func (r *resellerRig) made(t *testing.T, as login, body map[string]any) wizard.Job {
	t.Helper()
	job := startedJob(t, r.post(as, makePHP, body))
	r.runner.Wait()
	return r.job(t, as, job.ID)
}

func startedJob(t *testing.T, w *httptest.ResponseRecorder) wizard.Job {
	t.Helper()
	var out websiteJobBody
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Job.ID == "" {
		t.Fatalf("not started: %d %s", w.Code, w.Body)
	}
	return out.Job
}

func (r *resellerRig) job(t *testing.T, as login, id string) wizard.Job {
	t.Helper()
	w := r.get(as, websiteJobs+"/"+id)
	var out websiteJobBody
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("job %s: %d %s", id, w.Code, w.Body)
	}
	return out.Job
}

// domains are the websites the login's list shows.
func (r *resellerRig) domains(t *testing.T, as login) []string {
	t.Helper()
	w := r.get(as, "/api/v1/websites/sites")
	var list struct {
		Sites []Website `json:"sites"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil {
		t.Fatalf("websites: %d %s", w.Code, w.Body)
	}
	out := []string{}
	for _, s := range list.Sites {
		out = append(out, s.Domain)
	}
	slices.Sort(out)
	return out
}

// refusal is a problem's words and the field it names.
func refusal(t *testing.T, w *httptest.ResponseRecorder) (field, detail string) {
	t.Helper()
	var p struct {
		Detail string `json:"detail"`
		Errors []struct {
			Location string `json:"location"`
		} `json:"errors"`
	}
	if json.Unmarshal(w.Body.Bytes(), &p) != nil {
		t.Fatalf("not a problem: %d %s", w.Code, w.Body)
	}
	if len(p.Errors) == 1 {
		field = strings.TrimPrefix(p.Errors[0].Location, "body.")
	}
	return field, p.Detail
}

// The whole of it: the reseller asks for a website for its customer, follows
// it, and has it on its list and that customer's when it is ready, under its
// plan's limits. Nobody else reads the job.
func TestAResellerMakesAWebsiteForItsCustomer(t *testing.T) {
	r := newResellerRig(t, 3)
	let := r.broker.hold()
	defer let()
	job := startedJob(t, r.post(r.agency, makePHP, r.php("new.example", "customer", "bakery")))
	if job.State != wizard.StateRunning || job.For == nil || job.For.Login != "agency" || job.For.Customer != "bakery" || job.For.Since != "" || job.Actor != "customer:agency" {
		t.Fatalf("the job: %+v %+v", job, job.For)
	}
	wantEntry(t, activityFixture{siteFixture: r.siteFixture, store: r.activity}.newest(t), "customer:agency", false, "create-php-website", map[string]string{"domain": "new.example"}, 202)
	if got := r.domains(t, r.agency); !slices.Equal(got, []string{"agency.example"}) {
		t.Fatalf("while it is made its list has %v", got)
	}
	var allowance WebsiteAllowance
	if w := r.get(r.agency, allowanceRoute); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &allowance) != nil || allowance != (WebsiteAllowance{Most: 3, Has: 1, Making: 1}) {
		t.Fatalf("its number: %d %s", w.Code, w.Body)
	}
	// Another job's ID answers as one that does not exist does, also for
	// another reseller.
	if w := r.post(r.admin, "/api/v1/session/customers/rival/reseller", map[string]any{"customers": 1, "websites": 2, "plans": []string{r.big}}); w.Code != 200 {
		t.Fatalf("a second reseller: %d %s", w.Code, w.Body)
	}
	theirs, none := r.get(r.rival, websiteJobs+"/"+job.ID), r.get(r.rival, websiteJobs+"/"+strings.Repeat("e", 32))
	if theirs.Code != 404 || theirs.Body.String() != none.Body.String() {
		t.Fatalf("another's job: %d %s, none: %s", theirs.Code, theirs.Body, none.Body)
	}
	if w := r.get(r.rival, websiteJobs); w.Code != 200 || strings.Contains(w.Body.String(), job.ID) {
		t.Fatalf("another's list of jobs: %d %s", w.Code, w.Body)
	}
	if w := r.get(r.agency, websiteJobs); w.Code != 200 || !strings.Contains(w.Body.String(), job.ID) || strings.Contains(w.Body.String(), "rival") {
		t.Fatalf("its own list of jobs: %d %s", w.Code, w.Body)
	}
	// Its customer reads none of it, and the customer's turn at a website is
	// not the reseller's to give: it cannot start one.
	for _, path := range []string{websiteJobs + "/" + job.ID, websiteJobs, plansPath, phpInstallPath, allowanceRoute} {
		if w := r.get(r.bakery, path); w.Code != 403 || problem(w) != "customer_not_allowed" {
			t.Fatalf("the customer reads %s: %d %s", path, w.Code, w.Body)
		}
	}
	let()
	r.runner.Wait()

	done := r.job(t, r.agency, job.ID)
	if done.State != wizard.StateSucceeded || done.Result == nil || done.For.Given != wizard.GivenCustomer {
		t.Fatalf("ready: %+v %+v", done, done.For)
	}
	for who, as := range map[string]login{"the reseller": r.agency, "its customer": r.bakery} {
		if got := r.domains(t, as); !slices.Equal(got, []string{"agency.example", "new.example"}) {
			t.Fatalf("%s has %v", who, got)
		}
		if w := r.get(as, "/api/v1/websites/sites/"+done.Result.AccountID); w.Code != 200 {
			t.Fatalf("%s opens it: %d %s", who, w.Code, w.Body)
		}
	}
	if got := r.domains(t, r.rival); !slices.Equal(got, []string{"shop.rival.example"}) {
		t.Fatalf("another has %v", got)
	}
	accounts, _ := r.broker.List(context.Background())
	i := slices.IndexFunc(accounts, func(a hostaccounts.Account) bool { return a.ID == done.Result.AccountID })
	if a := accounts[i]; a.Plan != "Small" || a.Limits.Processes != 120 || a.Limits.MemoryMiB != 1024 || !slices.ContainsFunc(r.broker.changes, func(c string) bool { return strings.Contains(c, a.ID) && strings.Contains(c, "2048") }) {
		t.Fatalf("its limits: %+v, asked %q", a, r.broker.changes)
	}
	// The admin reads whose it is; for one it made itself nobody is named.
	if w := r.get(r.admin, websiteJobs+"/"+job.ID); w.Code != 200 || !strings.Contains(w.Body.String(), `"login":"agency"`) {
		t.Fatalf("the admin reads: %d %s", w.Code, w.Body)
	}

	// Without a customer it is on the reseller's list alone.
	if own := r.made(t, r.agency, r.php("own.example")); own.State != wizard.StateSucceeded || own.For.Given != wizard.GivenReseller {
		t.Fatalf("for itself: %+v %+v", own, own.For)
	}
	if got := r.domains(t, r.bakery); slices.Contains(got, "own.example") {
		t.Fatalf("its customer has %v", got)
	}
	// That was its third: it has what an admin allowed.
	w := r.post(r.agency, makePHP, r.php("fourth.example"))
	if _, detail := refusal(t, w); w.Code != 409 || !strings.Contains(detail, "You have 3 websites, and your host lets you have 3 in all") {
		t.Fatalf("a fourth: %d %s", w.Code, detail)
	}
	// WordPress counts the same.
	w = r.post(r.agency, makeWordPress, map[string]any{"domain": "fourth.example", "title": "Shop", "admin_user": "shopadmin", "admin_email": "me@example.com", "admin_password": wizardPassword, "php_version": "8.3", "plan": r.small})
	if _, detail := refusal(t, w); w.Code != 409 || !strings.Contains(detail, "You have 3 websites") {
		t.Fatalf("a fourth, WordPress: %d %s", w.Code, detail)
	}
	r.grant(t, 4, r.small)
	job = startedJob(t, r.post(r.agency, makeWordPress, map[string]any{"domain": "fourth.example", "title": "Shop", "admin_user": "shopadmin", "admin_email": "me@example.com", "admin_password": wizardPassword, "php_version": "8.3", "plan": r.small, "customer": "bakery"}))
	r.runner.Wait()
	if done = r.job(t, r.agency, job.ID); done.State != wizard.StateSucceeded || done.Kind != wizard.KindWordPress {
		t.Fatalf("WordPress: %+v", done)
	}
	// Lowered below what it has: it keeps them and makes no more.
	r.grant(t, 1, r.small)
	if got := r.domains(t, r.agency); len(got) != 4 {
		t.Fatalf("after its number went down it has %v", got)
	}
	if w := r.post(r.agency, makePHP, r.php("fifth.example")); w.Code != 409 {
		t.Fatalf("a fifth: %d %s", w.Code, w.Body)
	}
}

// A plan without databases makes a PHP website without one; WordPress keeps
// its own.
func TestAResellersPlanWithoutDatabases(t *testing.T) {
	r := newResellerRig(t, 5)
	saved, err := r.plans.Read()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(saved.Plans, func(p plans.Plan) bool { return p.ID == r.small })
	small := saved.Plans[i]
	if _, _, err := r.plans.Update(small.ID, small.Name, small.Limits, &[]string{plans.ToolDatabases}, plans.CountsChange{}, saved.Revision); err != nil {
		t.Fatal(err)
	}
	w := r.post(r.agency, makePHP, r.php("new.example", "database", "create", "database_password", "a long database password"))
	if field, detail := refusal(t, w); w.Code != 422 || field != "database" || !strings.Contains(detail, "does not include databases") {
		t.Fatalf("a database: %d at %q: %s", w.Code, field, w.Body)
	}
	if done := r.made(t, r.agency, r.php("new.example")); done.State != wizard.StateSucceeded {
		t.Fatalf("without one: %+v", done)
	}
	job := startedJob(t, r.post(r.agency, makeWordPress, map[string]any{"domain": "blog.example", "title": "Blog", "admin_user": "blogadmin", "admin_email": "me@example.com", "admin_password": wizardPassword, "php_version": "8.3", "plan": r.small}))
	r.runner.Wait()
	if done := r.job(t, r.agency, job.ID); done.State != wizard.StateSucceeded {
		t.Fatalf("WordPress: %+v", done)
	}
}

// What a reseller may not ask, each with its words at its field. Nothing of
// it starts, and no refusal names anybody else.
func TestWhatAResellerMayNotAskOfTheWizard(t *testing.T) {
	r := newResellerRig(t, 5)
	for name, c := range map[string]struct {
		body          any
		status        int
		field, detail string
	}{
		"the other plan":                       {r.php("new.example", "plan", r.big), 422, "plan", "This plan is not one of yours"},
		"a plan by name":                       {r.php("new.example", "plan", "Small"), 422, "plan", "not one of yours"},
		"no plan":                              {r.php("new.example", "plan", nil), 422, "plan", "Choose one of your plans"},
		"an empty plan":                        {r.php("new.example", "plan", ""), 422, "plan", "Choose one of your plans"},
		"its own disk limit":                   {r.php("new.example", "plan", nil, "quota_mib", 4096), 422, "plan", "Choose one of your plans"},
		"a plan and a disk limit":              {r.php("new.example", "quota_mib", 4096), 422, "", ""},
		"a limit nobody sends":                 {r.php("new.example", "memory_mib", 4096), 422, "", ""},
		"a PHP version that is not here":       {r.php("new.example", "php_version", "8.1"), 422, "php_version", "not on this server"},
		"a customer that is not its own":       {r.php("new.example", "customer", "rival"), 422, "customer", "That customer is not on your list"},
		"a customer that does not exist":       {r.php("new.example", "customer", "nobody"), 422, "customer", "That customer is not on your list"},
		"itself as the customer":               {r.php("new.example", "customer", "agency"), 422, "customer", "That customer is not on your list"},
		"a domain it has":                      {r.php("agency.example"), 409, "domain", "You have a website with the domain agency.example already"},
		"another's domain":                     {r.php("shop.rival.example"), 409, "domain", "cannot be used for a website of yours"},
		"a domain under another's":             {r.php("a.shop.rival.example"), 409, "domain", "cannot be used for a website of yours"},
		"a domain above another's":             {r.php("rival.example"), 409, "domain", "cannot be used for a website of yours"},
		"the panel's own name":                 {r.php("panel.host.example"), 422, "domain", "This server uses this name itself"},
		"a name above the mail server's":       {r.php("host.example"), 409, "domain", "cannot be used for a website of yours"},
		"a public suffix":                      {r.php("co.uk"), 409, "domain", "cannot be used for a website of yours"},
		"a domain that is none":                {r.php("Not A Domain"), 422, "domain", "domain must be"},
		"a name for a login that was not made": {r.php("new.example", "for", "bakery"), 422, "", ""},
	} {
		w := r.post(r.agency, makePHP, c.body)
		field, detail := refusal(t, w)
		if w.Code != c.status || field != c.field || !strings.Contains(detail, c.detail) {
			t.Errorf("%s: %d at %q: %s", name, w.Code, field, w.Body)
		}
		if text := strings.ReplaceAll(w.Body.String(), "shop.rival.example", ""); strings.Contains(strings.ReplaceAll(text, "rival.example", ""), "rival") || strings.Contains(text, "Big") {
			t.Errorf("%s: names another: %s", name, w.Body)
		}
	}
	// One under its own website is its own to use.
	if job := r.made(t, r.agency, r.php("blog.agency.example")); job.State != wizard.StateSucceeded {
		t.Fatalf("under its own domain: %+v", job)
	}
	if n := len(r.runner.List()); n != 3 {
		t.Fatalf("%d jobs: a refused one was recorded", n)
	}

	// The plan goes: it is no longer offered, and not accepted either.
	saved, _ := r.plans.Read()
	if w := r.post(r.admin, plansPath+"/"+r.small+"/delete", map[string]any{"expected_revision": saved.Revision}); w.Code != 409 {
		t.Fatalf("a plan with a website on it: %d %s", w.Code, w.Body)
	}
	r.grant(t, 5, r.big, r.small)
	if _, err := r.plans.Delete(r.big, saved.Revision); err != nil {
		t.Fatal(err)
	}
	if w := r.post(r.agency, makePHP, r.php("new.example", "plan", r.big)); w.Code != 422 || !strings.Contains(w.Body.String(), "no longer has this plan") {
		t.Fatalf("a plan that is gone: %d %s", w.Code, w.Body)
	}
	// Only a reseller names a customer.
	w := r.post(r.admin, makePHP, r.php("new.example", "customer", "bakery"))
	if field, detail := refusal(t, w); w.Code != 422 || field != "customer" || !strings.Contains(detail, "Customers page") {
		t.Fatalf("an admin names a customer: %d %s", w.Code, w.Body)
	}
}

// Who gets nothing of it: a reseller that makes no websites, one that lost
// it, a customer, a person the reseller added, and an admin viewing as it,
// who sees what it sees and starts nothing.
func TestOnlyTheResellersOwnLoginMakesWebsites(t *testing.T) {
	r := newResellerRig(t, 5)
	routes := func(as login) []string {
		var s operator.Session
		if w := r.get(as, "/api/v1/session"); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &s) != nil {
			t.Fatalf("session: %d", w.Code)
		}
		return s.Routes
	}
	reads := []string{plansPath, phpInstallPath, websiteJobs, allowanceRoute}
	refused := func(who string, as login) {
		t.Helper()
		for _, path := range []string{makePHP, makeWordPress} {
			if w := r.post(as, path, r.php("new.example")); w.Code != 403 || problem(w) != "customer_not_allowed" {
				t.Errorf("%s: %s: %d %s", who, path, w.Code, w.Body)
			}
		}
		for _, path := range reads {
			if w := r.get(as, path); w.Code != 403 || problem(w) != "customer_not_allowed" {
				t.Errorf("%s: %s: %d %s", who, path, w.Code, w.Body)
			}
		}
		if slices.Contains(routes(as), "POST "+makePHP) {
			t.Errorf("%s: the session names the route", who)
		}
	}
	refused("another customer", r.rival)
	refused("the reseller's customer", r.bakery)

	person := r.person(t)
	refused("a person the reseller added", person)

	if got := routes(r.agency); !slices.Contains(got, "POST "+makePHP) || !slices.Contains(got, "GET "+allowanceRoute) || slices.Contains(got, "POST "+plansPath) || slices.Contains(got, "POST "+phpInstallPath) {
		t.Fatalf("the reseller's session names %v", got)
	}
	// What it reads for its form: its plan alone, without who is on it, and
	// the PHP versions it can choose.
	r.broker.change(r.others, func(a *hostaccounts.Account) { a.Plan = "Small" })
	var list PlanList
	if w := r.get(r.agency, plansPath); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Plans) != 1 || list.Plans[0].Name != "Small" || len(list.Plans[0].Websites)+len(list.Plans[0].OtherAccounts) != 0 || list.Revision != 0 || strings.Contains(w.Body.String(), "rival") {
		t.Fatalf("its plans: %d %s", w.Code, w.Body)
	}
	var php PHPVersions
	if w := r.get(r.agency, phpInstallPath); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &php) != nil || !slices.Equal(php.Installed, []string{"8.2", "8.3"}) || len(php.Installable) != 0 || php.Installing != "" {
		t.Fatalf("its PHP versions: %d %s", w.Code, w.Body)
	}
	for _, path := range []string{plansPath, plansPath + "/" + r.small, plansPath + "/" + r.small + "/delete", phpInstallPath} {
		if w := r.post(r.agency, path, map[string]any{}); w.Code != 403 || problem(w) != "customer_not_allowed" {
			t.Fatalf("the reseller changes %s: %d %s", path, w.Code, w.Body)
		}
	}
	if w := websiteRequest(r.handler, "POST", makePHP, r.php("new.example"), r.agency.cookie, ""); w.Code != 403 {
		t.Fatalf("without its CSRF token: %d", w.Code)
	}

	if w := r.post(r.admin, "/api/v1/session/view-as", map[string]string{"username": "agency"}); w.Code != 200 {
		t.Fatalf("view as: %d", w.Code)
	}
	for _, path := range reads {
		if w := r.get(r.admin, path); w.Code != 200 || strings.Contains(w.Body.String(), "rival") || strings.Contains(w.Body.String(), "Big") {
			t.Errorf("viewing: %s: %d %s", path, w.Code, w.Body)
		}
	}
	if w := r.post(r.admin, makePHP, r.php("new.example")); w.Code != 403 || !strings.Contains(w.Body.String(), "You are viewing the panel as a customer") {
		t.Fatalf("viewing, it starts one: %d %s", w.Code, w.Body)
	}
	if w := r.post(r.admin, "/api/v1/session/view-as/end", map[string]string{}); w.Code != 200 {
		t.Fatalf("back: %d", w.Code)
	}

	// The admin takes it back: the login is a reseller that makes none.
	r.grant(t, 0)
	refused("a reseller that makes none", r.agency)
	if n := len(r.runner.List()); n != 2 {
		t.Fatalf("%d jobs: one of them started something", n)
	}
	if w := r.get(r.admin, allowanceRoute); w.Code != 404 {
		t.Fatalf("an admin has a number: %d", w.Code)
	}
}

// person adds somebody who signs in for the reseller.
func (r *resellerRig) person(t *testing.T) login {
	t.Helper()
	w := r.post(r.admin, "/api/v1/session/customers/agency/people", map[string]string{"username": "agency.assistant"})
	var made operator.PersonSetupLink
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &made) != nil {
		t.Fatalf("a person: %d %s", w.Code, w.Body)
	}
	cookie, csrf := setUpFromLink(t, r.handler, made.SetupLink)
	return login{cookie, csrf}
}

// Two at once for the last place: one is made.
func TestTwoRequestsForTheResellersLastWebsite(t *testing.T) {
	r := newResellerRig(t, 2)
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Go(func() { codes[i] = r.post(r.agency, makePHP, r.php(fmt.Sprintf("site%d.example", i))).Code })
	}
	wg.Wait()
	r.runner.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, []int{202, 409, 409, 409, 409, 409}) || len(r.domains(t, r.agency)) != 2 {
		t.Fatalf("answers %v, its websites %v", codes, r.domains(t, r.agency))
	}
}

// One job at a time for the whole server: a reseller waits, in words that do
// not say for whom.
func TestAResellerIsToldToWait(t *testing.T) {
	r := newResellerRig(t, 5)
	let := r.broker.hold()
	defer let()
	startedJob(t, r.post(r.admin, makePHP, r.php("admins.example")))
	w := r.post(r.agency, makePHP, r.php("new.example"))
	if _, detail := refusal(t, w); w.Code != 409 || !strings.Contains(detail, "Wait a few minutes") || strings.Contains(detail, "admins.example") {
		t.Fatalf("while another is made: %d %s", w.Code, detail)
	}
	let()
	r.runner.Wait()
	if job := r.made(t, r.agency, r.php("new.example")); job.State != wizard.StateSucceeded {
		t.Fatalf("afterwards: %+v", job)
	}
}

// The login changes while its website is made. Whatever it is by then, no
// other gets the website, and its admin can tell why.
func TestAWebsiteWhoseResellerIsGone(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, r *resellerRig){
		"turned off": func(t *testing.T, r *resellerRig) {
			if w := r.post(r.admin, "/api/v1/session/customers/agency/state", map[string]bool{"disabled": true}); w.Code != 200 {
				t.Fatalf("turn off: %d %s", w.Code, w.Body)
			}
		},
		"no reseller any more": func(t *testing.T, r *resellerRig) {
			if w := r.post(r.agency, "/api/v1/session/my-customers/bakery/delete", map[string]string{}); w.Code != 200 {
				t.Fatalf("its customer goes: %d %s", w.Code, w.Body)
			}
			if w := r.post(r.admin, resellerGrant, map[string]int{"customers": 0}); w.Code != 200 {
				t.Fatalf("end the grant: %d %s", w.Code, w.Body)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newResellerRig(t, 5)
			let := r.broker.hold()
			defer let()
			id := startedJob(t, r.post(r.agency, makePHP, r.php("new.example", "customer", "bakery"))).ID
			change(t, r)
			let()
			r.runner.Wait()
			job := r.job(t, r.admin, id)
			if job.State != wizard.StateSucceeded || job.For.Given != wizard.GivenNobody || !strings.Contains(job.For.Why, "agency asked for this website, but") {
				t.Fatalf("the admin reads: %+v %+v", job, job.For)
			}
			if got := r.domains(t, r.admin); !slices.Contains(got, "new.example") {
				t.Fatalf("the admin has %v", got)
			}
			if w := r.get(r.admin, "/api/v1/session/customers"); w.Code != 200 || strings.Contains(w.Body.String(), job.Result.AccountID) {
				t.Fatalf("somebody has it: %d %s", w.Code, w.Body)
			}
		})
	}
}

// A panel that stops after the website was made and before it is on the list:
// the next one puts it there while it starts.
func TestAPanelStartFinishesAResellersWebsite(t *testing.T) {
	r := newResellerRig(t, 5)
	// The lists cannot be saved: a folder is where the file goes.
	dir := filepath.Dir(r.manager.AccessKeyPath())
	file, aside := filepath.Join(dir, "customers.json"), filepath.Join(realTempDir(t), "customers.json")
	if err := os.Rename(file, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(file, "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	id := startedJob(t, r.post(r.agency, makePHP, r.php("new.example", "customer", "bakery"))).ID
	r.runner.Wait()
	if job := r.job(t, r.agency, id); job.State != wizard.StateRunning || slices.Contains(r.domains(t, r.agency), "new.example") {
		t.Fatalf("not on the list, and the job is %+v", job)
	}
	if err := os.RemoveAll(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(aside, file); err != nil {
		t.Fatal(err)
	}

	manager, err := operator.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := wizard.OpenStore(r.jobs)
	if err != nil {
		t.Fatal(err)
	}
	o := r.options
	o.Operator, o.Wizard = manager, wizard.New(r.broker, wizardDatabaseSpy{}, store, nil)
	r.handler = New(o)
	job, _ := o.Wizard.Get(id)
	now, _ := os.ReadFile(file)
	if job.State != wizard.StateSucceeded || job.For.Given != wizard.GivenCustomer || strings.Count(string(now), job.Result.AccountID) != 2 {
		t.Fatalf("after the start: %+v %+v\n%s", job, job.For, now)
	}
}
