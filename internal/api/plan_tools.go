package api

import (
	"context"
	"log"
	"net/http"
	"slices"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/plans"
)

// What a plan lets a website's customers use (plans.Plan.ToolsOff). The
// customer table decides first: this can only take away from what it allows.
// It is asked on every request a restricted session makes about one of its
// websites, so a change of the plan, or of the website's plan, counts from
// the next request on. An admin's own session and an API token are not
// restricted and never come here.

// planTools names the tool each route about one website belongs to, or ""
// for what every plan has: the website's own page, its use of the server, how
// its backups stand and its PHP settings, which Settings rules for the whole
// server (php_limits.go). Every ownWebsite route has an entry;
// TestEveryCustomerRouteHasAPlanTool fails when one is added without.
var planTools = map[string]string{
	"GET /api/v1/websites/sites/{account_id}":               "",
	"POST /api/v1/websites/sites/{account_id}/always-https": "",
	// HTTPS is every plan's, as Always use HTTPS is.
	"POST /api/v1/websites/sites/{account_id}/own-certificate":  "",
	"POST /api/v1/websites/sites/{account_id}/free-certificate": "",
	"GET /api/v1/websites/sites/{account_id}/dns-check":         "",
	"GET /api/v1/websites/sites/{account_id}/firewall":          "",
	"POST /api/v1/websites/sites/{account_id}/firewall":         "",
	"GET /api/v1/websites/sites/{account_id}/firewall/events":   "",
	"GET /api/v1/websites/sites/{account_id}/php-settings":      "",
	"POST /api/v1/websites/sites/{account_id}/php-settings":     "",
	"GET /api/v1/websites/sites/{account_id}/container":         "",
	"GET /api/v1/websites/sites/{account_id}/container/log":     "",
	"GET /api/v1/websites/sites/{account_id}/usage":             "",
	"GET /api/v1/websites/sites/{account_id}/resource-use":      "",
	"GET /api/v1/websites/sites/{account_id}/usage-history":     "",
	"GET /api/v1/websites/sites/{account_id}/backups":           "",
	"POST /api/v1/websites/sites/{account_id}/domain-add":       plans.ToolDomains,
	"POST /api/v1/websites/sites/{account_id}/domain-remove":    plans.ToolDomains,

	// Asking the host for more is every plan's.
	"GET /api/v1/websites/sites/{account_id}/requests":          "",
	"POST /api/v1/websites/sites/{account_id}/request-send":     "",
	"POST /api/v1/websites/sites/{account_id}/request-withdraw": "",

	// A malware scan and its quarantine are on the Protection page, so they
	// go with its tool; moving, keeping and putting back a file also need
	// Files (planAlsoTools), as they change the website's files
	// (website_malware.go).
	"GET /api/v1/websites/sites/{account_id}/malware":             plans.ToolDomains,
	"POST /api/v1/websites/sites/{account_id}/malware-scan":       plans.ToolDomains,
	"POST /api/v1/websites/sites/{account_id}/malware-quarantine": plans.ToolDomains,
	"POST /api/v1/websites/sites/{account_id}/malware-keep":       plans.ToolDomains,
	"POST /api/v1/websites/sites/{account_id}/malware-put-back":   plans.ToolDomains,

	"POST /api/v1/websites/sites/{account_id}/redirect-add":    plans.ToolDomains,
	"POST /api/v1/websites/sites/{account_id}/redirect-remove": plans.ToolDomains,
	"GET /api/v1/websites/sites/{account_id}/protection":       plans.ToolDomains,
	"POST /api/v1/websites/sites/{account_id}/protection":      plans.ToolDomains,

	"GET /api/v1/websites/sites/{account_id}/dns":                 plans.ToolDNS,
	"POST /api/v1/websites/sites/{account_id}/dns/records":        plans.ToolDNS,
	"GET /api/v1/websites/sites/{account_id}/dns/import/old":      plans.ToolDNS,
	"POST /api/v1/websites/sites/{account_id}/dns/import/preview": plans.ToolDNS,
	"POST /api/v1/websites/sites/{account_id}/dns/import":         plans.ToolDNS,

	"GET /api/v1/websites/sites/{account_id}/email":                           plans.ToolEmail,
	"POST /api/v1/websites/sites/{account_id}/email/mailboxes":                plans.ToolEmail,
	"POST /api/v1/websites/sites/{account_id}/email/mailboxes/password":       plans.ToolEmail,
	"POST /api/v1/websites/sites/{account_id}/email/mailboxes/quota":          plans.ToolEmail,
	"POST /api/v1/websites/sites/{account_id}/email/mailboxes/delete":         plans.ToolEmail,
	"GET /api/v1/websites/sites/{account_id}/email/mailboxes/{name}/settings": plans.ToolEmail,
	"POST /api/v1/websites/sites/{account_id}/email/mailboxes/reply":          plans.ToolEmail,
	"POST /api/v1/websites/sites/{account_id}/email/mailboxes/spam":           plans.ToolEmail,
	"POST /api/v1/websites/sites/{account_id}/email/forwarders":               plans.ToolEmail,
	"POST /api/v1/websites/sites/{account_id}/email/forwarders/change":        plans.ToolEmail,
	"POST /api/v1/websites/sites/{account_id}/email/forwarders/delete":        plans.ToolEmail,
	"POST /api/v1/websites/sites/{account_id}/email/catch-all":                plans.ToolEmail,
	"POST /api/v1/websites/sites/{account_id}/email/dns":                      plans.ToolEmail,
	"GET /api/v1/websites/sites/{account_id}/email/health":                    plans.ToolEmail,

	"GET /api/v1/websites/sites/{account_id}/databases":                        plans.ToolDatabases,
	"POST /api/v1/websites/sites/{account_id}/databases":                       plans.ToolDatabases,
	"POST /api/v1/websites/sites/{account_id}/databases/users":                 plans.ToolDatabases,
	"POST /api/v1/websites/sites/{account_id}/databases/{name}/delete":         plans.ToolDatabases,
	"POST /api/v1/websites/sites/{account_id}/databases/users/{user}/password": plans.ToolDatabases,
	"POST /api/v1/websites/sites/{account_id}/databases/users/{user}/delete":   plans.ToolDatabases,
	"POST /api/v1/websites/sites/{account_id}/databases/phpmyadmin":            plans.ToolDatabases,
	"POST /api/v1/websites/sites/{account_id}/databases/{name}/download":       plans.ToolDatabases,
	"GET /api/v1/websites/sites/{account_id}/databases/{name}/download":        plans.ToolDatabases,

	"GET /api/v1/websites/sites/{account_id}/files":              plans.ToolFiles,
	"GET /api/v1/websites/sites/{account_id}/files/content":      plans.ToolFiles,
	"GET /api/v1/websites/sites/{account_id}/files/download":     plans.ToolFiles,
	"POST /api/v1/websites/sites/{account_id}/files/save":        plans.ToolFiles,
	"POST /api/v1/websites/sites/{account_id}/files/folder":      plans.ToolFiles,
	"POST /api/v1/websites/sites/{account_id}/files/rename":      plans.ToolFiles,
	"POST /api/v1/websites/sites/{account_id}/files/delete":      plans.ToolFiles,
	"POST /api/v1/websites/sites/{account_id}/files/mode":        plans.ToolFiles,
	"POST /api/v1/websites/sites/{account_id}/files/upload":      plans.ToolFiles,
	"POST /api/v1/websites/sites/{account_id}/files/extract":     plans.ToolFiles,
	"POST /api/v1/websites/sites/{account_id}/files/compress":    plans.ToolFiles,
	"POST /api/v1/websites/sites/{account_id}/files/copy":        plans.ToolFiles,
	"GET /api/v1/websites/sites/{account_id}/files/trash":        plans.ToolFiles,
	"POST /api/v1/websites/sites/{account_id}/files/put-back":    plans.ToolFiles,
	"POST /api/v1/websites/sites/{account_id}/files/purge":       plans.ToolFiles,
	"POST /api/v1/websites/sites/{account_id}/files/empty-trash": plans.ToolFiles,
	"GET /api/v1/websites/sites/{account_id}/sftp-keys":          plans.ToolFiles,
	"PUT /api/v1/websites/sites/{account_id}/sftp-keys":          plans.ToolFiles,

	"POST /api/v1/websites/sites/{account_id}/wordpress-login": plans.ToolWordPress,
	// The backup before an update is the host's own safeguard, so it is made
	// also where the plan is without Backups (restoring and downloading).
	"GET /api/v1/websites/sites/{account_id}/wordpress-updates":  plans.ToolWordPressUpdates,
	"POST /api/v1/websites/sites/{account_id}/wordpress-updates": plans.ToolWordPressUpdates,

	"GET /api/v1/websites/sites/{account_id}/git":             plans.ToolGit,
	"POST /api/v1/websites/sites/{account_id}/git/connect":    plans.ToolGit,
	"POST /api/v1/websites/sites/{account_id}/git/deploy":     plans.ToolGit,
	"POST /api/v1/websites/sites/{account_id}/git/automatic":  plans.ToolGit,
	"POST /api/v1/websites/sites/{account_id}/git/disconnect": plans.ToolGit,

	"GET /api/v1/websites/sites/{account_id}/cron":        plans.ToolCron,
	"POST /api/v1/websites/sites/{account_id}/cron":       plans.ToolCron,
	"POST /api/v1/websites/sites/{account_id}/cron/run":   plans.ToolCron,
	"GET /api/v1/websites/sites/{account_id}/logs/{kind}": plans.ToolLogs,

	// An export holds the website's files and databases, as a restore does.
	"POST /api/v1/websites/sites/{account_id}/backups/restore":        plans.ToolBackups,
	"GET /api/v1/websites/sites/{account_id}/backups/files":           plans.ToolBackups,
	"POST /api/v1/websites/sites/{account_id}/backups/restore-file":   plans.ToolBackups,
	"GET /api/v1/websites/sites/{account_id}/backups/export":          plans.ToolBackups,
	"POST /api/v1/websites/sites/{account_id}/backups/export":         plans.ToolBackups,
	"GET /api/v1/websites/sites/{account_id}/backups/export/download": plans.ToolBackups,
	// Putting a test copy live overwrites the website as a restore does. How
	// it ended is every customer's to know: the website may be closed.
	"GET /api/v1/websites/sites/{account_id}/put-live":       "",
	"POST /api/v1/websites/sites/{account_id}/put-live":      plans.ToolBackups,
	"POST /api/v1/websites/sites/{account_id}/put-live-undo": plans.ToolBackups,
}

const (
	planWithoutTool = "This website's plan does not include that. Ask your host if you need it."
	planToolUnknown = "The panel could not check what this website's plan includes, so nothing was done. Try again in a few minutes. If it keeps happening, ask your host."
)

// planAlsoTools are the tools a route needs besides its planTools entry:
// the website's plan must have each.
var planAlsoTools = map[string][]string{
	"POST /api/v1/websites/sites/{account_id}/malware-quarantine": {plans.ToolFiles},
	"POST /api/v1/websites/sites/{account_id}/malware-keep":       {plans.ToolFiles},
	"POST /api/v1/websites/sites/{account_id}/malware-put-back":   {plans.ToolFiles},
}

// planAdmits answers a restricted session's request about its website when
// the website's plan is without the route's tool. When that cannot be
// checked the request is refused, never let through. customerScope asks it
// once for each request, after the customer table let the route through.
func planAdmits(w http.ResponseWriter, r *http.Request, mux *routeMux, o Options) bool {
	_, pattern := mux.Handler(r)
	if customerRoutes[pattern] != ownWebsite {
		return true
	}
	tool, known := planTools[pattern]
	also := planAlsoTools[pattern]
	if known && tool == "" && len(also) == 0 {
		return true
	}
	accountID, _ := patternValue(pattern, r.URL.Path, websiteID)
	without, err := false, error(nil)
	for _, t := range append([]string{tool}, also...) {
		if t == "" || without || err != nil {
			continue
		}
		without, err = planWithout(r.Context(), o, accountID, t)
	}
	switch {
	case err != nil:
		log.Printf("plans: what the customers of a website can use: %v", err)
		operator.WriteError(w, 503, "plan_unknown", planToolUnknown)
		return false
	case without || !known:
		operator.WriteError(w, 403, "not_in_plan", planWithoutTool)
		return false
	}
	return true
}

// planWithout reports whether the website's plan is without the tool. The
// accounts are read only when some plan is without one, so a server that
// takes no tool away asks the broker nothing more.
func planWithout(ctx context.Context, o Options, accountID, tool string) (bool, error) {
	if o.Plans == nil || o.Accounts == nil {
		return false, nil // no plans, or no websites, on this panel
	}
	saved, unread := o.Plans.Read()
	if unread == nil && !slices.ContainsFunc(saved.Plans, func(p plans.Plan) bool { return p.Without(tool) }) {
		return false, nil
	}
	accounts, err := o.Accounts.List(ctx)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(accounts, func(a hostaccounts.Account) bool { return a.ID == accountID })
	if i < 0 || accounts[i].Plan == "" || accounts[i].Plan == "default" {
		return false, nil // on no plan; the route itself says when it is gone
	}
	if unread != nil {
		return false, unread
	}
	plan, ok := plans.Named(saved.Plans, accounts[i].Plan)
	return ok && plan.Without(tool), nil
}
