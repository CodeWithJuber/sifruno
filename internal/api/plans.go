package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/plans"
	"sifruno/internal/wizard"
)

// Named plans (internal/plans): an admin makes and changes them, and puts a
// website on one. Putting a website on a plan is the two typed operations
// the panel already uses, the disk limit (SetWeb) and the account's plan
// name and limits (SetPlan); the broker knows nothing of the list. The
// routes sit under /api/v1/websites/, so the wizard's admission applies
// (session, and for a POST also Origin and the CSRF header, one strict JSON
// object). A customer's session reaches none of them (the customer table),
// but a reseller that makes websites lists the plans it may use. An API
// token may list the plans and put a website on one (a websites token the
// second only); it may not make, change or delete a plan
// (tokenRefusedPlans).

const plansPath = "/api/v1/websites/plans"

// PlanLimits are a plan's limits, or a website's as they are now.
type PlanLimits struct {
	DiskMiB        int `json:"disk_mib" doc:"Disk limit in MiB."`
	Processes      int `json:"processes" doc:"Processes and threads at once."`
	MemoryMiB      int `json:"memory_mib" doc:"Memory in MiB."`
	CPUPercent     int `json:"cpu_percent" doc:"CPU time; 100 is one CPU."`
	IOMiBPerSecond int `json:"io_mib_per_second" doc:"Disk reading, and writing, in MiB a second. 0 in a website's limits: the server does not report it."`
	IOPS           int `json:"iops" doc:"Disk read, and write, operations a second. 0 in a website's limits: the server does not report it."`
}

// PlanWebsite is one website on a plan, with its limits as they are now.
type PlanWebsite struct {
	AccountID string     `json:"account_id"`
	Domain    string     `json:"domain"`
	State     string     `json:"state"`
	Revision  uint64     `json:"revision"`
	Standing  string     `json:"standing" enum:"same,earlier,own" doc:"same: the website has the plan's limits. earlier: it differs only by what the plan was before. own: a limit of it is neither the plan's nor one the plan had: it was changed on the website itself, or before the website was on this plan."`
	Limits    PlanLimits `json:"limits"`
}

// PlanEntry is one plan and what is on it.
type PlanEntry struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Limits        PlanLimits    `json:"limits"`
	ToolsOff      []string      `json:"tools_off" doc:"The tools the customers of its websites cannot use in the panel: files (the file manager and SFTP keys), git, backups (restoring and downloading), domains (more domains, redirects, protected folders and blocked addresses), dns, email, databases, cron, logs, wordpress (WordPress admin, signed in) or wordpress_updates (checking for WordPress updates and installing them). Empty when they can use all."`
	MaxMailboxes  int           `json:"max_mailboxes" doc:"How many mailboxes the customers of one of its websites can have before they can add no more. 0: the plan names no number. An admin and an API token are not held to it, and a website that has more keeps them."`
	MaxDatabases  int           `json:"max_databases" doc:"The same for databases."`
	MaxDomains    int           `json:"max_domains" doc:"The same for domains beside the website's main one."`
	TrafficGiB    int           `json:"traffic_gib" doc:"How much traffic one of its websites is meant to serve in a calendar month, in GiB. 0: the plan names none. Nothing is cut off: the panel shows it beside what was served, and alerts the admins at 80% and when it is used up."`
	Websites      []PlanWebsite `json:"websites" doc:"The websites on the plan, by domain."`
	OtherAccounts []string      `json:"other_accounts" doc:"Domains of hosting accounts on the plan that are not websites of this panel."`
}

// PlanList is every plan, with the revision a change names.
type PlanList struct {
	Revision      uint64      `json:"revision"`
	Plans         []PlanEntry `json:"plans"`
	WebsitesKnown bool        `json:"websites_known" doc:"False when the Panel helper did not say which websites are on the plans: the lists of them are then empty, which does not mean there are none."`
}

// PlanBody creates or changes a plan: every value, and the list's revision.
type PlanBody struct {
	Name           string `json:"name" doc:"The plan's name: 1 to 64 bytes, unique whatever its case, not default or custom."`
	DiskMiB        int    `json:"disk_mib"`
	Processes      int    `json:"processes"`
	MemoryMiB      int    `json:"memory_mib"`
	CPUPercent     int    `json:"cpu_percent"`
	IOMiBPerSecond int    `json:"io_mib_per_second"`
	IOPS           int    `json:"iops"`
	// A caller from before this field was there must not turn tools on again
	// by leaving it out.
	ToolsOff         *[]string `json:"tools_off,omitempty" doc:"The tools the customers of its websites cannot use, as in the list. Left out, a new plan has every tool and a saved one keeps what it has."`
	MaxMailboxes     *int      `json:"max_mailboxes,omitempty" doc:"How many mailboxes its customers can have on a website, as in the list: 1 to 1000, or 0 for no number. Left out, a new plan names none and a saved one keeps what it has."`
	MaxDatabases     *int      `json:"max_databases,omitempty" doc:"The same for databases."`
	MaxDomains       *int      `json:"max_domains,omitempty" doc:"The same for domains beside the website's main one."`
	TrafficGiB       *int      `json:"traffic_gib,omitempty" doc:"Traffic a month for each website, in GiB, as in the list: 1 to 1048576, or 0 for none. Left out, a new plan names none and a saved one keeps what it has."`
	ExpectedRevision *uint64   `json:"expected_revision" doc:"The revision of the list that GET answered."`
}

func (b PlanBody) most() plans.CountsChange {
	return plans.CountsChange{Mailboxes: b.MaxMailboxes, Databases: b.MaxDatabases, Domains: b.MaxDomains, TrafficGiB: b.TrafficGiB}
}

// PlanDeleteBody deletes a plan no website is on.
type PlanDeleteBody struct {
	ExpectedRevision *uint64 `json:"expected_revision"`
}

// WebsitePlanBody puts a website on a plan, or takes the plan off it.
type WebsitePlanBody struct {
	Plan                  string `json:"plan" doc:"The plan's ID or name. Empty takes the plan off the website and leaves its limits as they are."`
	ExpectedRevision      uint64 `json:"expected_revision" minimum:"1" doc:"The revision the site entry had."`
	ExpectedPlansRevision uint64 `json:"expected_plans_revision,omitempty" doc:"The revision of the plan list the person saw. When given and the list changed since, nothing changes."`
}

// WebsitePlan is the plan a website is on.
type WebsitePlan struct {
	ID       string `json:"id,omitempty" doc:"Left out for a customer's session."`
	Name     string `json:"name"`
	Standing string `json:"standing,omitempty" enum:"same,earlier,own" doc:"As in the plan list. Left out for a customer's session."`
	// FormerNames let a billing system that still has an old name see that
	// the website is on that plan already.
	// ToolsOff the customer is told too: its panel leaves those tools out.
	ToolsOff     []string `json:"tools_off,omitempty" doc:"The tools the website's customers cannot use, as in the plan list. Left out when they can use all."`
	MaxMailboxes int      `json:"max_mailboxes,omitempty" doc:"How many mailboxes the website's customers can have, as in the plan list. Left out when the plan names no number."`
	MaxDatabases int      `json:"max_databases,omitempty" doc:"The same for databases."`
	MaxDomains   int      `json:"max_domains,omitempty" doc:"The same for domains beside the website's main one."`
	TrafficGiB   int      `json:"traffic_gib,omitempty" doc:"The traffic a month the plan names for the website, in GiB. Left out when it names none."`
	FormerNames  []string `json:"former_names,omitempty" doc:"Names the plan had before; it can still be chosen by each. Left out when it had none, and for a customer's session."`
}

type planListOutput struct{ Body PlanList }
type planCreateInput struct{ Body PlanBody }
type planSaveInput struct {
	ID   string `path:"id"`
	Body PlanBody
}
type planDeleteInput struct {
	ID   string `path:"id"`
	Body PlanDeleteBody
}
type websitePlanInput struct {
	AccountID string `path:"account_id"`
	Body      WebsitePlanBody
}

// planRoute names a plan change's keys for the strict JSON check, or "".
func planRoute(path string) string {
	rest, ok := strings.CutPrefix(path, plansPath)
	if !ok {
		return ""
	}
	parts := strings.Split(rest, "/")
	switch {
	case rest == "":
		return "plan-save"
	case len(parts) == 2 && parts[0] == "" && parts[1] != "":
		return "plan-save"
	case len(parts) == 3 && parts[0] == "" && parts[1] != "" && parts[2] == "delete":
		return "plan-delete"
	}
	return ""
}

// tokenRefusedPlans keeps making, changing and deleting a plan to a
// signed-in admin: a token reads the list and nothing more here.
func tokenRefusedPlans(r *http.Request) bool {
	return r.Method != http.MethodGet && r.Method != http.MethodHead && (r.URL.Path == plansPath || strings.HasPrefix(r.URL.Path, plansPath+"/"))
}

const (
	plansUnavailable = "This panel was started without a place to keep plans, so they cannot be shown or used. Restart Sifruno; if it keeps happening, check the Sifruno service log."
	plansStale       = "The plans changed after this page loaded them, so nothing was changed. Reload to see them as they are now, then make your change again."
	plansUnwritable  = "The plans could not be saved: the panel could not write the file that keeps them. Nothing was changed. Check that the server has free disk space, then try again."
	planGone         = "That plan is no longer there, so nothing was changed. Reload the page."
	plansFull        = "There is no room for more: a panel keeps at most 50 plans, and a plan at most 20 earlier names. Nothing was changed. Delete a plan you do not use."
	planNoLimits     = "The Panel helper did not report this website's limits, so its plan cannot be changed. Nothing changed. Update and restart the Panel helper, then try again."
)

var planLabels = map[string]string{"name": "The plan's name", "disk_mib": "Disk", "processes": "Processes", "memory_mib": "Memory", "cpu_percent": "CPU", "io_mib_per_second": "Disk speed", "iops": "Disk operations", "tools_off": "The list of tools left out", "max_mailboxes": "The number of mailboxes", "max_databases": "The number of databases", "max_domains": "The number of extra domains", "traffic_gib": "The traffic a month"}

func readPlans(o Options) (plans.Saved, error) {
	if o.Plans == nil {
		return plans.Saved{}, huma.Error503ServiceUnavailable(plansUnavailable)
	}
	saved, err := o.Plans.Read()
	if err != nil {
		return saved, plansError(o, err, false)
	}
	return saved, nil
}

func plansError(o Options, err error, saving bool) error {
	var field *plans.FieldError
	switch {
	case errors.As(err, &field):
		return huma.Error422UnprocessableEntity(planLabels[field.Field]+" "+field.Reason+" Nothing was saved. Correct it, then save again.", &huma.ErrorDetail{Location: "body." + field.Field, Message: "plans: " + field.Error()})
	case errors.Is(err, plans.ErrStale):
		return huma.Error409Conflict(plansStale)
	case errors.Is(err, plans.ErrNotFound):
		return huma.Error404NotFound(planGone)
	case errors.Is(err, plans.ErrFull):
		return huma.Error409Conflict(plansFull)
	case errors.Is(err, plans.ErrUnreadable):
		message := "The plans could not be read: the file that keeps them is damaged. Nothing was changed, and every website runs as before. Until this is put right, a customer whose website is on a plan cannot use its files, email or other tools, because the panel cannot tell which the plan has. Move the file named under Technical details out of the way, then make the plans again: until then every customer has every tool."
		return huma.Error503ServiceUnavailable(message, errors.New(o.Plans.Path()+": "+err.Error()))
	case saving:
		return huma.Error503ServiceUnavailable(plansUnwritable, errors.New("plans: "+err.Error()))
	}
	return huma.Error503ServiceUnavailable(plansUnavailable, errors.New("plans: "+err.Error()))
}

func planLimits(l plans.Limits) PlanLimits { return PlanLimits(l) }

// accountPlanLimits are what an account has now.
func accountPlanLimits(a hostaccounts.Account) plans.Limits {
	return plans.Limits{DiskMiB: a.Web.QuotaMiB, Processes: a.Limits.Processes, MemoryMiB: a.Limits.MemoryMiB, CPUPercent: a.Limits.CPUPercent, IOMiBPerSecond: a.Limits.IOMiBPerSecond, IOPS: a.Limits.IOPS}
}

// websitePlanOf is the plan the account's Plan text names, or nil: the
// website is then "Custom". A customer learns its name, the tools it is
// without and the numbers it names.
func websitePlanOf(ctx context.Context, list []plans.Plan, a hostaccounts.Account) *WebsitePlan {
	p, ok := plans.Named(list, a.Plan)
	if !ok {
		return nil
	}
	if !mayNameOthers(ctx) {
		return &WebsitePlan{Name: p.Name, ToolsOff: p.ToolsOff, MaxMailboxes: p.Most.Mailboxes, MaxDatabases: p.Most.Databases, MaxDomains: p.Most.Domains, TrafficGiB: p.Most.TrafficGiB}
	}
	return &WebsitePlan{ID: p.ID, Name: p.Name, Standing: string(p.Compare(accountPlanLimits(a))), ToolsOff: p.ToolsOff, MaxMailboxes: p.Most.Mailboxes, MaxDatabases: p.Most.Databases, MaxDomains: p.Most.Domains, TrafficGiB: p.Most.TrafficGiB, FormerNames: p.FormerNames}
}

// savedPlans is the list for showing beside websites. A list that cannot be
// read is logged and names nothing, and unread is true; the Plans page says
// what is wrong.
func savedPlans(o Options) (list []plans.Plan, unread bool) {
	if o.Plans == nil {
		return nil, false
	}
	saved, err := o.Plans.Read()
	if err != nil {
		log.Printf("plans: %v", err)
		return nil, true
	}
	return saved.Plans, false
}

// planUnknown reports whether a website may be on a plan the unread list
// would name: its account carries a name other than the one of no plan.
func planUnknown(ctx context.Context, unread bool, a hostaccounts.Account) bool {
	return unread && a.Plan != "" && a.Plan != "default" && mayNameOthers(ctx)
}

// planAccounts is what is on each plan now: the panel's websites, and any
// other hosting account that carries the plan's name.
func planAccounts(ctx context.Context, o Options, saved plans.Saved) (PlanList, error) {
	out := PlanList{Revision: saved.Revision, Plans: []PlanEntry{}}
	var accounts []hostaccounts.Account
	var err error
	if o.Accounts != nil && o.Wizard != nil {
		accounts, err = o.Accounts.List(ctx)
		out.WebsitesKnown = err == nil
	}
	websites := map[string]bool{}
	if out.WebsitesKnown {
		for _, j := range o.Wizard.Succeeded() {
			websites[j.Result.AccountID] = true
		}
	}
	for _, p := range saved.Plans {
		entry := PlanEntry{ID: p.ID, Name: p.Name, Limits: planLimits(p.Limits), ToolsOff: append([]string{}, p.ToolsOff...), MaxMailboxes: p.Most.Mailboxes, MaxDatabases: p.Most.Databases, MaxDomains: p.Most.Domains, TrafficGiB: p.Most.TrafficGiB, Websites: []PlanWebsite{}, OtherAccounts: []string{}}
		for _, a := range accounts {
			switch {
			case !p.Names(a.Plan):
			case websites[a.ID]:
				now := accountPlanLimits(a)
				entry.Websites = append(entry.Websites, PlanWebsite{AccountID: a.ID, Domain: a.Domain, State: a.State, Revision: a.Revision, Standing: string(p.Compare(now)), Limits: planLimits(now)})
			default:
				entry.OtherAccounts = append(entry.OtherAccounts, a.Domain)
			}
		}
		sort.Slice(entry.Websites, func(i, j int) bool { return entry.Websites[i].Domain < entry.Websites[j].Domain })
		slices.Sort(entry.OtherAccounts)
		out.Plans = append(out.Plans, entry)
	}
	slices.SortFunc(out.Plans, func(a, b PlanEntry) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, err
}

func registerPlans(a huma.API, o Options) {
	// using is held for reading while a website is put on a plan and for
	// writing while one is deleted, so a delete sees every website on it.
	var using sync.RWMutex
	list := func(ctx context.Context) (*planListOutput, error) {
		saved, err := readPlans(o)
		if err != nil {
			return nil, err
		}
		body, err := planAccounts(ctx, o, saved)
		if err != nil {
			log.Printf("plans: listing accounts: %v", err)
		}
		return &planListOutput{Body: body}, nil
	}
	op := func(id, method, path string) huma.Operation {
		return huma.Operation{OperationID: id, Method: method, Path: path, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true}
	}
	huma.Register(a, op("list-plans", http.MethodGet, plansPath), func(ctx context.Context, _ *struct{}) (*planListOutput, error) {
		if p, _ := requestPrincipal(ctx); p.Restricted() {
			return resellerPlans(ctx, o, p)
		}
		return list(ctx)
	})
	values := func(b PlanBody) (plans.Limits, uint64, error) {
		if b.ExpectedRevision == nil {
			return plans.Limits{}, 0, huma.Error422UnprocessableEntity("The save did not say which saved plans it changes, so nothing was saved. Reload the page, then save again.")
		}
		return plans.Limits{DiskMiB: b.DiskMiB, Processes: b.Processes, MemoryMiB: b.MemoryMiB, CPUPercent: b.CPUPercent, IOMiBPerSecond: b.IOMiBPerSecond, IOPS: b.IOPS}, *b.ExpectedRevision, nil
	}
	huma.Register(a, op("create-plan", http.MethodPost, plansPath), func(ctx context.Context, in *planCreateInput) (*planListOutput, error) {
		limits, revision, err := values(in.Body)
		if err != nil {
			return nil, err
		}
		if o.Plans == nil {
			return nil, huma.Error503ServiceUnavailable(plansUnavailable)
		}
		var toolsOff []string
		if in.Body.ToolsOff != nil {
			toolsOff = *in.Body.ToolsOff
		}
		if _, _, err := o.Plans.Create(in.Body.Name, limits, toolsOff, in.Body.most().On(plans.Counts{}), revision); err != nil {
			return nil, plansError(o, err, true)
		}
		return list(ctx)
	})
	huma.Register(a, op("save-plan", http.MethodPost, plansPath+"/{id}"), func(ctx context.Context, in *planSaveInput) (*planListOutput, error) {
		limits, revision, err := values(in.Body)
		if err != nil {
			return nil, err
		}
		if o.Plans == nil {
			return nil, huma.Error503ServiceUnavailable(plansUnavailable)
		}
		if _, _, err := o.Plans.Update(in.ID, in.Body.Name, limits, in.Body.ToolsOff, in.Body.most(), revision); err != nil {
			return nil, plansError(o, err, true)
		}
		return list(ctx)
	})
	huma.Register(a, op("delete-plan", http.MethodPost, plansPath+"/{id}/delete"), func(ctx context.Context, in *planDeleteInput) (*planListOutput, error) {
		if in.Body.ExpectedRevision == nil {
			return nil, huma.Error422UnprocessableEntity("The delete did not say which saved plans it changes, so nothing was deleted. Reload the page, then try again.")
		}
		using.Lock()
		defer using.Unlock()
		saved, err := readPlans(o)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(saved.Plans, func(p plans.Plan) bool { return p.ID == in.ID })
		if i < 0 {
			return nil, huma.Error404NotFound(planGone)
		}
		now, err := planAccounts(ctx, o, plans.Saved{Plans: saved.Plans[i : i+1]})
		if !now.WebsitesKnown {
			return nil, huma.Error503ServiceUnavailable("The Panel helper did not say which websites are on this plan, so it was not deleted. Try again when the websites show.", technical(err))
		}
		var domains []string
		for _, w := range now.Plans[0].Websites {
			domains = append(domains, w.Domain)
		}
		if others := now.Plans[0].OtherAccounts; len(domains)+len(others) > 0 {
			return nil, huma.Error409Conflict(planInUse(saved.Plans[i].Name, domains, others))
		}
		if _, err := o.Plans.Delete(in.ID, *in.Body.ExpectedRevision); err != nil {
			return nil, plansError(o, err, true)
		}
		return list(ctx)
	})
	huma.Register(a, huma.Operation{OperationID: "set-website-plan", Method: http.MethodPost, Path: "/api/v1/websites/sites/{account_id}/plan", MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Put a website on a plan",
		Description: "Gives the website the plan's disk limit and then its plan name and other limits, each the broker's typed operation. A smaller disk limit is refused, and nothing changes, when the website already uses that much. An empty plan takes the plan off and leaves the limits."},
		func(ctx context.Context, in *websitePlanInput) (*websiteOutput, error) {
			using.RLock()
			defer using.RUnlock()
			return setWebsitePlan(ctx, o, in)
		})
}

// planInUse refuses to delete a plan and says what to do about each kind on
// it. A hosting account that is not a website of this panel has no Settings
// tab, and no page of the panel changes its plan.
func planInUse(name string, websites, others []string) string {
	out := "The plan " + name + " is in use, so it was not deleted."
	if len(websites) > 0 {
		out += " On it: " + nameSome(websites) + ". Put each website on another plan, or choose Custom (no plan), on its Settings page under Plan"
		if len(others) == 0 {
			return out + ", then delete the plan."
		}
		out += "."
	}
	return out + " Hosting accounts on it that are not websites here: " + nameSome(others) + ". The panel cannot change their plan, so this plan stays while they are on it. If you no longer offer it, give it a name that says so."
}

func technical(err error) error {
	if err == nil {
		return errors.New("account service: not set up")
	}
	return errors.New("account service: " + err.Error())
}

// nameSome names up to five of them and counts the rest: the Plans page
// lists them all, and the browser shows a limited length.
func nameSome(names []string) string {
	const most = 5
	if len(names) > most {
		return strings.Join(names[:most], ", ") + fmt.Sprintf(" and %d more", len(names)-most)
	}
	return strings.Join(names, ", ")
}

const websitePlanReason = "Plan set on the website"

func setWebsitePlan(ctx context.Context, o Options, in *websitePlanInput) (*websiteOutput, error) {
	site, account, err := findWebsite(ctx, o, in.AccountID)
	if err != nil {
		return nil, err
	}
	if site.State == partlyDeleted {
		return nil, huma.Error409Conflict(websitePartly)
	}
	saved, err := readPlans(o)
	if err != nil {
		return nil, err
	}
	switch {
	case in.Body.ExpectedRevision == 0:
		return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
	case in.Body.ExpectedRevision != account.Revision:
		return nil, huma.Error409Conflict(websiteStale)
	case in.Body.ExpectedPlansRevision != 0 && in.Body.ExpectedPlansRevision != saved.Revision:
		return nil, huma.Error409Conflict(plansStale)
	case account.State == "recovery_required":
		return nil, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
	}
	// A browser that stops waiting does not stop a plan between its two
	// changes: only the disk limit would then follow it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), websiteChangeLimit)
	defer cancel()
	finish := func(a hostaccounts.Account, quota int) *websiteOutput {
		site.Revision, site.Limits, site.Plan = a.Revision, websiteLimits(a.Limits), websitePlanOf(ctx, saved.Plans, a)
		return websiteAnswer(ctx, o, site, quota, websiteRedirects(ctx, o, site))
	}
	if in.Body.Plan == "" {
		if _, on := plans.Named(saved.Plans, account.Plan); !on {
			noteUnchanged(ctx)
			return finish(account, account.Web.QuotaMiB), nil
		}
		changed, err := o.Accounts.SetPlan(ctx, account.ID, hostaccounts.PlanInput{Plan: "default", ExpectedRevision: account.Revision, Reason: "Plan taken off the website"}, siteActor(ctx))
		if err != nil {
			return nil, websiteChangeError(err, "The server rejected the change, so the website kept its plan.")
		}
		// The answer of a plan change carries no site; keep the list's.
		changed.Web = account.Web
		return finish(changed, account.Web.QuotaMiB), nil
	}
	plan, ok := plans.Find(saved.Plans, in.Body.Plan)
	if !ok {
		return nil, huma.Error422UnprocessableEntity(unknownPlan(in.Body.Plan) + " Nothing changed. The plans are under Customers, Plans.")
	}
	if account.Limits == (hostaccounts.AccountLimits{}) {
		return nil, huma.Error503ServiceUnavailable(planNoLimits)
	}
	limits := accountLimitsOf(plan.Limits, account.Limits)
	quota, revision, diskChanged := account.Web.QuotaMiB, account.Revision, false
	if quota != plan.Limits.DiskMiB {
		res, err := setPlanDisk(ctx, o, account, plan)
		if err != nil {
			return nil, err
		}
		quota, revision, diskChanged = res.Web.QuotaMiB, res.Account.Revision, true
	}
	changed, err := o.Accounts.SetPlan(ctx, account.ID, hostaccounts.PlanInput{Plan: plan.Name, Limits: limits, ExpectedRevision: revision, Reason: websitePlanReason}, siteActor(ctx))
	if err != nil {
		if diskChanged {
			return nil, planHalfDone(err, plan.Name, quota)
		}
		return nil, websiteChangeError(err, "The web server's configuration test failed with the plan's limits, so the website kept its limits.")
	}
	changed.Web = account.Web
	changed.Web.QuotaMiB = quota
	if notePlan(ctx, plan.Name); account.Plan == changed.Plan {
		noteUnchanged(ctx) // the same plan, put on again for its new limits
	}
	return finish(changed, quota), nil
}

// planHalfDone explains a failed second change of a plan. The disk limit is
// the plan's already, so no answer says that nothing changed: a refusal is
// certain about the rest, and for anything else the panel cannot tell.
func planHalfDone(err error, plan string, quota int) error {
	disk := fmt.Sprintf("The disk limit is now %s, as the plan %s has it", plans.SizeText(quota), plan)
	const again = " Reload the page, then put the website on the plan again."
	const unknown = "so the panel cannot tell whether the rest of the plan was applied."
	switch {
	case errors.Is(err, hostaccounts.ErrWebRejected):
		return huma.Error422UnprocessableEntity(disk+", but the rest of the plan was not applied: the web server's configuration test failed with the plan's limits. Check the web server's configuration on the server."+again, technical(err))
	case errors.Is(err, hostaccounts.ErrConflict):
		return huma.Error409Conflict(disk+", but the rest of the plan was not applied: the hosting account was busy with another change, or its folders were changed."+again, technical(err))
	case errors.Is(err, hostaccounts.ErrInvalid):
		return huma.Error422UnprocessableEntity(disk+", but the rest of the plan was not applied: the server refused the plan's limits as invalid."+again, technical(err))
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error404NotFound(disk+", but the rest of the plan was not applied: the website is no longer on the server. Reload the page.", technical(err))
	case errors.Is(err, hostaccounts.ErrBusy):
		return huma.Error503ServiceUnavailable(disk+", but the rest of the plan was not applied: the server was busy with other work and did not get to it in time."+again, technical(err))
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(disk+". The hosting account has an unfinished change, "+unknown+" The server refuses every other change until someone has checked it. Reload the page to see the website as it is now.", technical(err))
	default:
		return huma.Error503ServiceUnavailable(disk+". The server did not answer after that, "+unknown+" Reload the page to see the website as it is now.", technical(err))
	}
}

func unknownPlan(ref string) string {
	if len(ref) > plans.MaxName || strings.ContainsAny(ref, "\r\n") {
		ref = "given"
	} else {
		ref = `"` + ref + `"`
	}
	return "There is no plan " + ref + " on this server."
}

// accountLimitsOf is the plan's process, memory, CPU and disk-speed limits.
// A broker that does not report disk speed (now has none) would refuse it.
func accountLimitsOf(l plans.Limits, now hostaccounts.AccountLimits) hostaccounts.AccountLimits {
	out := hostaccounts.AccountLimits{Processes: l.Processes, MemoryMiB: l.MemoryMiB, CPUPercent: l.CPUPercent, IOMiBPerSecond: l.IOMiBPerSecond, IOPS: l.IOPS}
	if now.IOMiBPerSecond == 0 && now.IOPS == 0 {
		out.IOMiBPerSecond, out.IOPS = 0, 0
	}
	return out
}

// setPlanDisk gives the website the plan's disk limit. A smaller one is
// given only when the account service says the website uses less.
func setPlanDisk(ctx context.Context, o Options, account hostaccounts.Account, plan plans.Plan) (hostaccounts.WebResult, error) {
	var none hostaccounts.WebResult
	web, ok := o.Accounts.(hostaccounts.WebService)
	if !ok {
		return none, huma.Error503ServiceUnavailable(websitesNotSetUp, websitesNotSetUpNote)
	}
	want := plan.Limits.DiskMiB
	switch {
	case account.State != "active":
		return none, huma.Error409Conflict("The website is suspended, and its disk limit can only change while it is live. Nothing changed. Resume the website, then put it on the plan.")
	case account.SiteFolderChanged:
		return none, huma.Error409Conflict("The website folder changed, so its disk limit cannot change. Nothing changed. Restore or confirm the folder, then put it on the plan.")
	case !slices.Contains(websitePHP, account.Web.PHPVersion) || account.Web.QuotaMiB == 0:
		return none, huma.Error503ServiceUnavailable("The server did not report this website's PHP version and disk limit, so nothing changed. Check the website's settings, then try again.")
	}
	if want < account.Web.QuotaMiB {
		tools, ok := o.Accounts.(hostaccounts.SiteToolsService)
		if !ok {
			return none, huma.Error503ServiceUnavailable("The Panel helper cannot say how much disk the website uses, so its disk limit was not lowered. Nothing changed. Update and restart the Panel helper, then try again.")
		}
		usage, err := tools.SiteUsage(ctx, account.ID)
		if err != nil {
			return none, huma.Error503ServiceUnavailable("The Panel helper did not say how much disk the website uses, so its disk limit was not lowered. Nothing changed. Try again.", technical(err))
		}
		// At its limit the website could write no file.
		if used := (usage.DiskUsedKiB + 1023) / 1024; used >= int64(want) {
			return none, huma.Error409Conflict(fmt.Sprintf("The website uses %s of disk, and the disk limit of the plan %s is %s. A website at its limit takes no uploads and saves no new files, so nothing changed. Free some space on the website, or choose a plan with more disk.", plans.SizeText(used), plan.Name, plans.SizeText(want)))
		}
	}
	res, err := web.SetWeb(ctx, account.ID, hostaccounts.WebInput{PHPVersion: account.Web.PHPVersion, QuotaMiB: want, ExpectedRevision: account.Revision, Reason: websitePlanReason}, siteActor(ctx))
	if errors.Is(err, hostaccounts.ErrPHPMissing) {
		return res, huma.Error409Conflict("The website's PHP version is not installed, so nothing changed. Install PHP " + account.Web.PHPVersion + " and try again.")
	}
	if err != nil {
		return res, websiteChangeError(err, "The server rejected the disk limit, so nothing changed. Check the web server configuration and disk quota support, then try again.")
	}
	return res, nil
}

// newSitePlan resolves the plan a new or moved website is to be on, or nil
// when none is named. An unknown one refuses the request: nothing is made.
func newSitePlan(o Options, ref string) (*wizard.Plan, error) {
	if ref == "" {
		return nil, nil
	}
	saved, err := readPlans(o)
	if err != nil {
		return nil, err
	}
	p, ok := plans.Find(saved.Plans, ref)
	if !ok {
		return nil, huma.Error422UnprocessableEntity(unknownPlan(ref) + " Nothing was started. Choose one of the plans under Customers, Plans, or none.")
	}
	l := p.Limits
	return &wizard.Plan{Name: p.Name, DiskMiB: l.DiskMiB, Limits: hostaccounts.AccountLimits{Processes: l.Processes, MemoryMiB: l.MemoryMiB, CPUPercent: l.CPUPercent, IOMiBPerSecond: l.IOMiBPerSecond, IOPS: l.IOPS}}, nil
}

// planIDs answers the IDs of the plans on this server, for the ones an admin
// lets a reseller use (operator.PlansCheck).
func planIDs(o Options) operator.PlansCheck {
	return func(context.Context) ([]string, error) {
		saved, err := readPlans(o)
		if err != nil {
			return nil, err
		}
		ids := make([]string, 0, len(saved.Plans))
		for _, p := range saved.Plans {
			ids = append(ids, p.ID)
		}
		return ids, nil
	}
}

// planForCreate is newSitePlan for New website, whose disk limit the plan
// gives: the strict check refuses a request that names both.
func planForCreate(o Options, ref string, quota *int) (*wizard.Plan, error) {
	plan, err := newSitePlan(o, ref)
	if plan == nil || err != nil {
		return nil, err
	}
	*quota = plan.DiskMiB
	return plan, nil
}
