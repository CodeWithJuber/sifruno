// Package api serves the panel's API and its pages. A route whose part of the
// server is not set up answers that, and does nothing.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"sifruno/internal/activitylog"
	"sifruno/internal/adminnote"
	"sifruno/internal/aihelp"
	"sifruno/internal/alerts"
	"sifruno/internal/brand"
	"sifruno/internal/budget"
	"sifruno/internal/compat"
	"sifruno/internal/cronmail"
	"sifruno/internal/customernotice"
	"sifruno/internal/customerrequests"
	"sifruno/internal/gitauto"
	"sifruno/internal/gitpreviews"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/hostcontact"
	"sifruno/internal/mailmove"
	"sifruno/internal/malwareweekly"
	"sifruno/internal/mcp"
	"sifruno/internal/operator"
	"sifruno/internal/outmail"
	"sifruno/internal/owncert"
	"sifruno/internal/phplimits"
	"sifruno/internal/plans"
	"sifruno/internal/platform"
	"sifruno/internal/resetmail"
	"sifruno/internal/securityadvice"
	"sifruno/internal/serverinfo"
	"sifruno/internal/servers"
	"sifruno/internal/sitebackups"
	"sifruno/internal/sites"
	"sifruno/internal/siteterminal"
	"sifruno/internal/siteuse"
	"sifruno/internal/spacemail"
	"sifruno/internal/statuspage"
	"sifruno/internal/suspendnote"
	"sifruno/internal/trail"
	"sifruno/internal/updates"
	"sifruno/internal/usagedays"
	"sifruno/internal/version"
	"sifruno/internal/webhooks"
	"sifruno/internal/whmsource"
	"sifruno/internal/wizard"
)

type Options struct {
	Report         compat.Report
	Trail          *trail.Store
	Budget         *budget.Store
	UI             fs.FS
	AllowedOrigins []string
	Server         *serverinfo.Collector
	Sites          *sites.Store
	Operator       *operator.Manager
	Accounts       hostaccounts.Service
	WebPreview     hostaccounts.WebPreviewService
	// nil preserves older UI callers; zero explicitly disables local previews.
	SitePreviewPort *uint16
	// Admission capability; the process owner must actually run/cancel the worker.
	BackupSchedulerEnabled bool
	// WHM, when non-nil, serves the WHM API 1 compatibility transport under
	// /json-api/ (internal/whmapi). Nil keeps the fail-closed 501 placeholder.
	WHM http.Handler
	// Wizard runs the "create a WordPress site" jobs. Nil answers 503 on the
	// /api/v1/websites routes.
	Wizard *wizard.Runner
	// Databases manages a site's databases and database users. Nil answers
	// 503 on the /api/v1/websites/sites/{account_id}/databases routes.
	Databases Databases
	// Backups runs website backups through the broker. Nil answers 503 on
	// the backup routes.
	Backups *sitebackups.Manager
	// Certificates brings a website's certificate up to date after its
	// domains change; nil when website certificates are not set up.
	Certificates SiteCertificates
	// OwnCertificates keeps which installed certificate is a website's
	// own (own_certificate.go). Nil answers 503 on its routes.
	OwnCertificates *owncert.Store
	// PanelHosts are the panel's own --panel-host names, which no website
	// may take as a domain.
	PanelHosts []string
	// MailHost is the mail server's own name (--mail-host), or "". The MX
	// record of every domain hosted here names it, so it is kept as a panel
	// host is (ownHosts).
	MailHost string
	// Webmail says webmail runs at MailHost (--webmail, installed with
	// install.sh --email). A website's Email page then links to it
	// (webmailURL).
	Webmail bool
	// PanelAddress is how people reach the panel, for Settings, Panel
	// address (panel_address.go); its Let's Encrypt part is read at each
	// request. Nil answers 503 on its route.
	PanelAddress *PanelAddress
	// ServerAddress is this server's public address (--dns-ip), which a
	// website's domains point at. A website's page shows it only when it
	// is one visitors can reach (websitePointTo).
	ServerAddress string
	// DNSNameservers are the two name servers a website's new DNS zone
	// names (--dns-ns1 and --dns-ns2); see website_dns.go.
	DNSNameservers []string
	// SecondNameServer reads the second name server's state
	// (--dns-second); nil where the server has none.
	SecondNameServer alerts.SecondNameServer
	// SecondNameServerAt is that server's name server name and address,
	// with which the DNS check compares that name; zero where there is none.
	SecondNameServerAt NameServerAt
	// PhpMyAdmin opens phpMyAdmin for a website, on phpMyAdmin's own origin
	// (internal/phpmyadmin): never this one. Nil answers 503 on the open
	// route.
	PhpMyAdmin PhpMyAdmin
	// Migrations is the broker's migration surface for "Move a website
	// here"; nil answers 503 on /api/v1/websites/migrations.
	Migrations hostaccounts.MigrationService
	// MailCopies copies the old mail of moved websites' mailboxes, one after
	// the other (internal/mailmove). Nil answers 503 on its routes.
	MailCopies *mailmove.Runner
	// MigrationLogins holds, in memory, the WHM login of each move connected
	// with it (D-0005); the wizard holds the same store.
	MigrationLogins *whmsource.Sessions
	// Releases says which Sifruno release is the latest published one, for
	// the Updates page (updates.go). Nil: the page says it cannot tell, and
	// no update starts.
	Releases *updates.Feed
	// RestartPanel stops this panel so that systemd starts it again, and a
	// stopped Panel helper with it (updates.go). It returns at once. Nil: the
	// panel does not run as the installer's service.
	RestartPanel func()
	// Started is when this panel started.
	Started time.Time
	// HostContact keeps the host's name and support contact, which
	// customers see (host_contact.go). Nil answers 503 on its routes.
	HostContact *hostcontact.Store
	// Brands keeps the brand customers see in place of Sifruno's, the
	// server's and each reseller's (brand.go). Nil: nobody has one, and the
	// routes that set it answer 503.
	Brands *brand.Store
	// CustomerNotice keeps the admin's notice to every customer
	// (customer_notice.go). Nil answers 503 on its routes.
	CustomerNotice *customernotice.Store
	// Requests keeps what customers ask their host for and the answers
	// (customer_requests.go). Nil answers 503 on its routes.
	Requests *customerrequests.Store
	// ResellerRequests keeps what the customers of resellers ask their
	// reseller for (reseller_requests.go). Nil answers 503 to them.
	ResellerRequests *customerrequests.Store
	// StatusPage is the page that tells anyone whether the services work,
	// once an admin turned it on (status_page.go). Nil: there is none, and
	// the routes that set it answer 503.
	StatusPage *statuspage.Page
	// SecurityAdvice keeps which checks of the Security page's first card an
	// admin set aside, and why (security_advice.go). Nil: every check counts,
	// and setting one aside answers 503.
	SecurityAdvice *securityadvice.Store
	// PHPLimits keeps how far customers may change their websites' PHP
	// settings (php_limits.go). Nil: they change none, and its own routes
	// answer 503.
	PHPLimits *phplimits.Store
	// Plans keeps the host's named plans (plans.go).
	Plans *plans.Store
	// Alerts runs the checks and keeps the alert settings and findings
	// (alerts.go). Nil answers 503 on its routes.
	Alerts *alerts.Evaluator
	// Webhooks tells an admin's other programs what happened (webhooks.go,
	// webhook_events.go). Nil answers 503 on its routes.
	Webhooks *webhooks.Service
	// Outmail sends email through the admin's account (outgoing_email.go).
	// Nil answers 503 on its routes.
	Outmail *outmail.Mailer
	// SpaceMail writes to customers whose website runs out of disk space
	// (space_mail.go). Nil answers 503 on its routes.
	SpaceMail *spacemail.Sender
	// CronMail writes to customers whose website's cron job failed
	// (cron_mail.go); nil where there are no websites.
	CronMail *cronmail.Sender
	// ResetMail emails a customer the link for a forgotten password
	// (reset_mail.go); nil answers 503.
	ResetMail *resetmail.Sender
	// MalwareWeekly scans every website once a week and writes when a scan
	// finds something (website_malware.go); off until an admin turns it
	// on. Nil answers 503 on its route.
	MalwareWeekly *malwareweekly.Weekly
	// Assistants keeps whether an AI assistant may connect at /mcp (mcp.go).
	// Without it none may, and its setting answers 503.
	Assistants *mcp.Store
	// AIHelp keeps the service that explains error logs (ai_help.go); off
	// until an admin turns it on. Nil answers 503 on its routes.
	// AIHelpClient makes the requests; nil is a client with no more limits
	// than its own.
	AIHelp       *aihelp.Store
	AIHelpClient *aihelp.Client
	// AIHelpAuto raises PHP limits by itself on the websites an admin chose
	// (ai_help_auto.go). Nil: it cannot be turned on.
	AIHelpAuto *AIHelpAuto
	// Servers keeps the other servers the Servers page shows (servers.go);
	// ServersClient asks them, and is set by tests only.
	Servers       *servers.Store
	ServersClient *servers.Client
	// SuspendNotes keeps the reason an admin gave when suspending a
	// website, which its customer is shown. Nil: no reason is kept.
	SuspendNotes *suspendnote.Store
	// Notes keeps the admin's note of each website, which only a signed-in
	// admin reads (website_note.go). Nil: no note is kept.
	Notes *adminnote.Store
	// Activity keeps the record of changes the Activity page shows an
	// admin. Nil: nothing is recorded.
	Activity *activitylog.Store
	// ResourceUse keeps each account's CPU and memory use (resource_use.go).
	// Nil answers 503 on its route.
	ResourceUse *siteuse.Monitor
	// UsageHistory keeps each website's disk use and traffic by day and by
	// month (usage_history.go). The page says so when it is nil.
	UsageHistory *usagedays.Recorder
	// GitAuto deploys new commits by itself for the websites that ask for it
	// (website_git.go). Nil: it cannot be turned on.
	GitAuto *gitauto.Runner
	// GitPreviews makes previews of pull requests (website_git_previews.go).
	// Nil: they cannot be turned on.
	GitPreviews *gitpreviews.Runner
	// Terminals holds the terminals admins have open on websites
	// (website_terminal.go). Nil answers 503 on its routes.
	Terminals *siteterminal.Hub
	// SignIns keeps who signed in, apart from Activity, for the same page.
	SignIns *activitylog.Store
}
type statusOutput struct{ Body compat.Report }
type trailBody struct {
	Items []trail.Summary `json:"items"`
}
type trailOutput struct{ Body trailBody }
type budgetOutput struct{ Body budget.Status }
type PlatformReport platform.Report
type platformOutput struct{ Body PlatformReport }
type serverInput struct {
	RangeSeconds int `query:"range_seconds" default:"600" minimum:"5" maximum:"600"`
}
type ServerReport serverinfo.Report
type serverOutput struct{ Body ServerReport }
type servicesOutput struct{ Body serverinfo.Services }

func New(o Options) http.Handler {
	h, _ := build(o)
	return h
}

// build is New, and also returns the mux so tests can list every route.
func build(o Options) (http.Handler, *routeMux) {
	mux := newRouteMux()
	cfg := huma.DefaultConfig("Sifruno panel API", version.Current().Version)
	cfg.DocsPath = ""
	cfg.SchemasPath = "" // Local spec, no third-party documentation CDN.
	api := humago.New(mux, cfg)
	registerSites(api, o)
	registerAccounts(api, o)
	registerWizard(api, o)
	registerMigrations(api, o)
	registerWebsites(api, o)
	registerWebsiteCopy(api, o)
	registerWebsitePutLive(api, o)
	registerWebsiteNote(api, o)
	registerWebsiteSignIn(api, o)
	registerWebsiteLogin(api, o)
	registerPHPVersions(api, o)
	registerUpdates(api, o)
	registerHostingServices(api, o)
	registerMailQueue(api, o)
	registerSecurity(api, o)
	registerSecurityAdvice(api, o)
	registerHostContact(api, o)
	registerBrand(api, o)
	registerCustomerNotice(api, o)
	registerCustomerRequests(api, o)
	registerMyRequests(api, o)
	registerStatusPage(api, o)
	registerPlans(api, o)
	registerAlerts(api, o)
	registerWebhooks(api, o)
	registerAlertLimits(api, o)
	registerSpaceMail(api, o)
	registerCronMail(api, o)
	registerResetMail(api, o)
	registerOutgoingEmail(api, o)
	registerAIHelp(api, o)
	registerMCPSetting(api, o)
	registerActivity(api, o)
	registerLook(api, o)
	registerServers(api, o)
	registerPanelAddress(api, o)
	registerWebsiteDomains(api, o)
	registerOwnCertificate(api, o)
	registerDNSCheck(api, o)
	registerWebsitePHPSettings(api, o)
	registerWebsiteProtection(api, o)
	registerWebsiteMalware(api, o)
	registerFirewall(api, o)
	registerPHPLimits(api, o)
	registerWebsiteWordPressUpdates(api, o)
	registerWebsiteWordPressLogin(api, o)
	registerWebsiteDNS(api, o)
	registerDNSZones(api, o)
	registerWebsiteEmail(mux, api, o)
	registerSiteDatabases(api, o)
	registerSiteDatabasePhpMyAdmin(api, o)
	registerSiteDatabaseDownload(mux, api, o)
	registerSiteBackups(api, o)
	registerSiteExport(mux, api, o)
	registerSiteTools(api, o)
	registerResourceUse(api, o)
	registerUsageHistory(api, o)
	registerSFTPKeys(api, o)
	registerWebsiteFiles(mux, api, o)
	registerWebsiteGit(api, o)
	registerWebsiteTerminals(mux, api, o)
	registerWebsiteContainer(api, o)
	registerMigrationArchive(mux, api, o)
	registerSiteTransfers(mux, api, o)
	documentOperator(api)
	registerWebPreview(mux, api, o)
	registerBackupSchedules(mux, api, o)
	registerRestorePreview(mux, api, o)
	if o.Operator != nil {
		o.Operator.Register(mux)
		o.Operator.SetCustomerRoutes(customerAllowedRoutes(), resellerRoutes())
		if o.Accounts != nil {
			o.Operator.CheckWebsitesWith(missingWebsites(o.Accounts))
		}
		o.Operator.CheckPlansWith(planIDs(o))
		if o.Wizard != nil {
			// Also what a panel that stopped had left to hand over.
			o.Wizard.GiveWith(giveWebsites(o.Operator))
		}
	}
	if o.Webhooks != nil && o.Wizard != nil {
		o.Wizard.MadeWith(websiteMade(o))
	}
	if o.Webhooks != nil && o.Backups != nil {
		o.Backups.EndedWith(backupEnded(o))
	}
	collector := func() *serverinfo.Collector {
		if o.Server != nil {
			return o.Server
		}
		return serverinfo.Default()
	}
	huma.Register(api, huma.Operation{OperationID: "get-server", Method: http.MethodGet, Path: "/api/v1/server", Summary: "Real sanitized host measurements and bounded observed history"}, func(ctx context.Context, input *serverInput) (*serverOutput, error) {
		return &serverOutput{Body: ServerReport(collector().Snapshot(input.RangeSeconds))}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "get-services", Method: http.MethodGet, Path: "/api/v1/services", Summary: "Cached read-only native service inventory"}, func(context.Context, *struct{}) (*servicesOutput, error) {
		return &servicesOutput{Body: collector().Services()}, nil
	})
	registerSecondNameServer(api, o.SecondNameServer)
	huma.Register(api, huma.Operation{OperationID: "get-status", Method: http.MethodGet, Path: "/api/v1/status", Summary: "Unverified compatibility obligations"}, func(context.Context, *struct{}) (*statusOutput, error) { return &statusOutput{Body: o.Report}, nil })
	huma.Register(api, huma.Operation{OperationID: "get-platform", Method: http.MethodGet, Path: "/api/v1/platform", Summary: "Native and legacy candidate scope"}, func(context.Context, *struct{}) (*platformOutput, error) {
		return &platformOutput{Body: PlatformReport(platform.Current())}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "get-trail", Method: http.MethodGet, Path: "/api/v1/trail", Summary: "Verified scoped checkpoint journal"}, func(context.Context, *struct{}) (*trailOutput, error) {
		if o.Trail == nil {
			return nil, huma.Error503ServiceUnavailable("Trail store unavailable")
		}
		items, err := o.Trail.List()
		if err != nil {
			return nil, huma.Error503ServiceUnavailable("Trail integrity check failed")
		}
		if items == nil {
			items = []trail.Summary{}
		}
		return &trailOutput{Body: trailBody{Items: items}}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "get-budget", Method: http.MethodGet, Path: "/api/v1/budget", Summary: "Local operator-approved AI budget ledger"}, func(context.Context, *struct{}) (*budgetOutput, error) {
		if o.Budget == nil {
			return nil, huma.Error503ServiceUnavailable("Budget store unavailable")
		}
		st, err := o.Budget.Status()
		if err != nil {
			return nil, huma.Error503ServiceUnavailable("Budget integrity check failed")
		}
		return &budgetOutput{Body: st}, nil
	})
	unavailable := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotImplemented)
		json.NewEncoder(w).Encode(map[string]any{"error": "compatibility_not_implemented", "ready": false, "message": "Original WHM/cPanel behavior has not been implemented or verified."})
	}
	for _, path := range []string{"/cpsess", "/scripts/", "/usr/local/cpanel/"} {
		mux.HandleFunc(path, unavailable)
	}
	if o.WHM != nil {
		mux.Handle("/json-api/", o.WHM)
		mux.Handle("/execute/", o.WHM)
	} else {
		mux.HandleFunc("/json-api/", unavailable)
		mux.HandleFunc("/execute/", unavailable)
	}
	files := newStaticFiles(o.UI)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/openapi") {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		for _, part := range strings.Split(name, "/") {
			if strings.HasPrefix(part, ".") {
				http.NotFound(w, r)
				return
			}
		}
		if o.UI == nil {
			http.Error(w, "Panel UI is not built. Run npm --prefix web run build.", http.StatusServiceUnavailable)
			return
		}
		if name == "" {
			name = "index.html"
		}
		if !fs.ValidPath(name) {
			http.NotFound(w, r)
			return
		}
		info, err := fs.Stat(o.UI, name)
		if err != nil {
			if strings.HasPrefix(name, "assets/") || strings.Contains(name, ".") && !customerPage(name) {
				http.NotFound(w, r)
				return
			}
			name = "index.html"
		}
		if name == "index.html" {
			raw, err := fs.ReadFile(o.UI, name)
			if err != nil {
				http.Error(w, "Panel entry unavailable", http.StatusServiceUnavailable)
				return
			}
			if o.SitePreviewPort != nil {
				if !bytes.Contains(raw, []byte("<head>")) {
					http.Error(w, "Panel entry unavailable", http.StatusServiceUnavailable)
					return
				}
				meta := `<head><meta name="sifruno-sites-port" content="` + strconv.Itoa(int(*o.SitePreviewPort)) + `">`
				raw = bytes.Replace(raw, []byte("<head>"), []byte(meta), 1)
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
			if r.Method != http.MethodHead {
				w.Write(raw)
			}
			return
		}
		files.serve(w, r, name, info)
	})
	origins := map[string]bool{}
	for _, origin := range o.AllowedOrigins {
		origins[origin] = true
	}
	// admit is Authorize for the site, account and wizard routes, with the
	// customer table for a restricted session (customer_routes.go). It runs
	// again after a body is read. The request it returns carries the actor
	// and the principal.
	admit := func(w http.ResponseWriter, r *http.Request, mutation bool) (*http.Request, bool) {
		p, ok := o.Operator.AuthorizePrincipal(w, r, mutation)
		if !ok {
			return r, false
		}
		noteActivity(r, p)
		if p.Restricted() && !customerAdmitted(w, r, mux, p) {
			return r, false
		}
		ctx := context.WithValue(r.Context(), actorKey{}, p.Actor)
		return r.WithContext(context.WithValue(ctx, principalKey{}, p)), true
	}
	// recorder writes one entry to the record of changes for each change
	// whose principal the gate learned (activity.go).
	recorder := &activityRecorder{store: o.Activity, events: eventSource{o.Webhooks, o.Operator}, mux: mux, api: api}
	visits := newStatusVisits()
	signIns := &activityRecorder{store: o.SignIns, address: true, mux: mux, api: api}
	assistants := mcp.NewLimits()
	var handler http.Handler
	handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(host, "[]")
		// Requests from the HTTPS listener already passed operator.Remote's
		// host-name check; everything else must name loopback.
		remote := operator.IsRemote(r)
		if !remote && host != "localhost" && host != "127.0.0.1" && host != "::1" {
			http.Error(w, "Loopback Host required", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !origins[origin] && !(remote && origin == "https://"+r.Host) {
			if isSitePath(r.URL.Path) || isAccountPath(r.URL.Path) || isWizardPath(r.URL.Path) || isSessionPath(r.URL.Path) || isUpdatesPath(r.URL.Path) || isHostingServicesPath(r.URL.Path) || isMailQueuePath(r.URL.Path) || isSecurityPath(r.URL.Path) || isHostContactPath(r.URL.Path) || isBrandPath(r.URL.Path) || isCustomerNoticePath(r.URL.Path) || isCustomerRequestsPath(r.URL.Path) || isStatusPagePath(r.URL.Path) || isAlertsPath(r.URL.Path) || isAIHelpPath(r.URL.Path) || isMCPSettingPath(r.URL.Path) || isActivityPath(r.URL.Path) || isPanelAddressPath(r.URL.Path) || isServersPath(r.URL.Path) {
				operator.WriteError(w, 403, "origin_not_allowed", "Origin not allowed")
				return
			}
			http.Error(w, "Origin not allowed", http.StatusForbidden)
			return
		}
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" && !crossSiteNavigation(r) {
			http.Error(w, "Cross-site access denied", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		// An AI assistant (mcp.go), while an admin has that on. What it asks
		// comes back here as a request of its own.
		if assistantsAt(r, o) {
			serveMCP(w, r, o, assistants, handler)
			return
		}
		// A change is watched from here on: the gate notes its principal
		// when it learns it (noteActivity), and the deferred call records
		// one entry with the status answered. Without a principal, nothing.
		// A sign-in goes to a record of its own, and only when it worked.
		if signsIn := isSessionPath(r.URL.Path) && !sessionActs(r.URL.Path); o.SignIns != nil && signsIn && activityChange(r) {
			var done func()
			w, r, done = signIns.watch(w, r)
			defer done()
			watched := r
			r = r.WithContext(operator.WithSignedIn(r.Context(), func(p operator.Principal) { noteActivity(watched, p) }))
		} else if (o.Activity != nil || o.Webhooks != nil) && !signsIn && activityChange(r) {
			var done func()
			w, r, done = recorder.watch(w, r)
			defer done()
			watched := r.Context()
			r = r.WithContext(operator.WithCustomerNamed(watched, func(username string) { noteActivityID(watched, "username", username) }))
		}
		// The status page is for everyone while it is on, signed in or not
		// (status_page_public.go).
		if serveStatusPage(w, r, o, visits) {
			return
		}
		if !customerScope(w, r, mux, o) {
			return
		}
		if !apiAdmitted(w, r, o.Operator, mux, remote) {
			return
		}
		for _, prefix := range []string{"/json-api", "/execute", "/cpsess", "/scripts/", "/usr/local/cpanel/"} {
			if strings.HasPrefix(r.URL.Path, prefix) {
				if o.WHM != nil && (prefix == "/json-api" || prefix == "/execute") {
					mux.ServeHTTP(w, r)
					return
				}
				unavailable(w, r)
				return
			}
		}
		mutation := r.Method != http.MethodGet && r.Method != http.MethodHead
		allowedMutation := allowedSiteMutation(r) || allowedAccountMutation(r) || allowedWizardMutation(r) || allowedDatabaseMutation(r) || allowedBackupMutation(r) || allowedCronMutation(r) || allowedPHPSettingsMutation(r) || allowedPHPLimitsMutation(r) || allowedWordPressUpdateMutation(r) || allowedWordPressLoginMutation(r) || allowedDNSMutation(r) || allowedEmailMutation(r) || allowedSFTPKeysMutation(r) || allowedFileMutation(r) || allowedGitMutation(r) || allowedTerminalMutation(r) || allowedSessionMutation(r) || allowedUpdatesMutation(r) || allowedHostingServicesMutation(r) || allowedMailQueueMutation(r) || allowedSecurityMutation(r) || allowedHostContactMutation(r) || allowedBrandMutation(r) || allowedCustomerNoticeMutation(r) || allowedCustomerRequestsMutation(r) || allowedStatusPageMutation(r) || allowedAlertsMutation(r) || allowedAIHelpMutation(r) || allowedMCPSettingMutation(r) || allowedServersMutation(r) || allowedContainerMutation(r)
		if mutation && strings.HasPrefix(r.URL.Path, "/api/") && !allowedMutation {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if len(r.Header.Values("Authorization")) > 0 && (!tokenArea(r.URL.Path) || tokenRefusedSFTPKeys(r.URL.Path) || tokenRefusedPHPLimits(r.URL.Path) || tokenRefusedDNS(r.URL.Path) || tokenRefusedEmail(r.URL.Path) || tokenRefusedPlans(r)) {
			operator.WriteError(w, 403, "token_not_allowed", "An API token cannot use this part of the panel API. Sign in to the panel in a browser to do this.")
			return
		}
		if isSitePath(r.URL.Path) || isAccountPath(r.URL.Path) || isWizardPath(r.URL.Path) || isSessionPath(r.URL.Path) || isUpdatesPath(r.URL.Path) || isHostingServicesPath(r.URL.Path) || isMailQueuePath(r.URL.Path) || isSecurityPath(r.URL.Path) || isHostContactPath(r.URL.Path) || isBrandPath(r.URL.Path) || isCustomerNoticePath(r.URL.Path) || isCustomerRequestsPath(r.URL.Path) || isStatusPagePath(r.URL.Path) || isAlertsPath(r.URL.Path) || isAIHelpPath(r.URL.Path) || isMCPSettingPath(r.URL.Path) || isActivityPath(r.URL.Path) || isPanelAddressPath(r.URL.Path) || isServersPath(r.URL.Path) {
			if o.Operator == nil {
				operator.WriteError(w, 503, "operator_unavailable", "Operator authentication unavailable")
				return
			}
		}
		// The session routes check their own session; for the record, ask
		// who a change there acts for, answering nothing (discardWriter).
		// A token never gets here: the check above refused it.
		if (o.Activity != nil || o.Webhooks != nil) && isSessionPath(r.URL.Path) && activityChange(r) && sessionActs(r.URL.Path) {
			if p, ok := o.Operator.AuthorizePrincipal(&discardWriter{}, r, true); ok {
				noteActivity(r, p)
			}
		}
		var ok bool
		if isSitePath(r.URL.Path) {
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if o.Sites == nil {
				operator.WriteError(w, 503, "unavailable", "Website storage unavailable")
				return
			}
			if mutation && !isSiteTransferMutation(r) {
				if !prepareSiteJSON(w, r) {
					return
				}
				// Recheck sessions that may have expired or been revoked while
				// reading the body. Admission does not cancel dispatched work.
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
		}
		if isAccountPath(r.URL.Path) {
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if mutation {
				if !prepareAccountJSON(w, r) {
					return
				}
				// Body reads can outlive logout, revocation or session expiry.
				// Recheck admission before dispatch; this does not cancel work
				// already admitted to the account service.
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(60 * time.Second))
		}
		if isWizardPath(r.URL.Path) {
			// The same admission as the account routes: session, and for the
			// POST also Origin and CSRF, rechecked after the body is read.
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if mutation {
				// Each POST has its own keys: the wizard's, or a database route's.
				prepare := prepareWizardJSON
				if allowedDatabaseMutation(r) {
					prepare = prepareDatabaseJSON
				}
				if allowedBackupMutation(r) {
					prepare = prepareBackupJSON
				}
				if allowedCronMutation(r) {
					prepare = prepareCronJSON
				}
				if allowedPHPSettingsMutation(r) {
					prepare = preparePHPSettingsJSON
				}
				if allowedPHPLimitsMutation(r) {
					prepare = preparePHPLimitsJSON
				}
				if allowedWordPressUpdateMutation(r) {
					prepare = prepareWordPressUpdateJSON
				}
				if allowedWordPressLoginMutation(r) {
					prepare = prepareWordPressLoginJSON
				}
				if allowedDNSMutation(r) {
					prepare = prepareDNSJSON
				}
				if allowedEmailMutation(r) {
					prepare = prepareEmailJSON
				}
				if allowedSFTPKeysMutation(r) {
					prepare = prepareSFTPKeysJSON
				}
				if allowedFileMutation(r) {
					prepare = prepareFileJSON
				}
				if allowedGitMutation(r) {
					prepare = prepareGitJSON
				}
				if allowedTerminalMutation(r) {
					prepare = prepareTerminalJSON
				}
				if allowedContainerMutation(r) {
					prepare = prepareContainerJSON
				}
				if isMigrationArchive(r) {
					prepare = prepareMigrationArchive
				}
				if !prepare(w, r) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
			// Starting a job lists accounts and probes the database first. A
			// site action waits for the broker, whose web change takes minutes
			// on a busy host.
			wait := 60 * time.Second
			if mutation && (websiteAction(r.URL.Path) != "" || allowedPHPSettingsMutation(r) || allowedEmailMutation(r) || allowedDNSImport(r) || r.URL.Path == phpInstallPath) {
				wait = websiteActionWait
			}
			if mutation && allowedBackupMutation(r) {
				wait = backupWait(r)
			}
			if files := fileRouteWait(r); files > 0 {
				wait = files
			}
			if git := gitRouteWait(r); git > 0 {
				wait = git
			}
			if container := containerRouteWait(r); container > 0 {
				wait = container
			}
			if isMigrationSlow(r) {
				wait = migrationWait
			}
			if isWordPressUpdatesRead(r) {
				wait = wordPressUpdatesWait
			}
			if allowedWordPressLoginMutation(r) {
				wait = wordPressLoginWait
			}
			if isBackupListRead(r) {
				wait = backupListAnswerWait
			}
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(wait))
		}
		if isUpdatesPath(r.URL.Path) {
			// An admin's session, as for the account routes; the POST also
			// needs Origin and CSRF and its one key, rechecked after the body
			// is read. The customer table refuses a customer (adminOnly).
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if mutation {
				fields := []wizardField{{name: "tag"}, {name: "replace_development_build", flag: true}}
				if r.URL.Path == updatesHelperPath {
					fields = nil
				}
				if !prepareStrictJSON(w, r, fields) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(90 * time.Second))
		}
		if isHostingServicesPath(r.URL.Path) {
			// An admin's session, as for Updates; a restart also needs Origin
			// and CSRF and its one key, rechecked after the body is read. The
			// customer table refuses a customer (adminOnly).
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			wait := hostingServicesWait
			if mutation {
				if !prepareStrictJSON(w, r, []wizardField{{name: "even_if_busy", flag: true}}) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
				wait = hostingServiceRestartWait
			}
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(wait + 30*time.Second))
		}
		if isMailQueuePath(r.URL.Path) {
			// An admin's session, as for the services; a change also needs
			// Origin and CSRF and its one key, rechecked after the body is
			// read. The customer table refuses a customer (adminOnly).
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if mutation {
				if !prepareStrictJSONWithin(w, r, []wizardField{{name: "ids", texts: true}}, maxMailQueueBody) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(mailQueueWait + 30*time.Second))
		}
		if isSecurityPath(r.URL.Path) {
			// An admin's session, as for the services; a change also needs
			// Origin and CSRF and only its own fields, rechecked after the
			// body is read. The customer table refuses a customer (adminOnly).
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			wait := securityWait
			if mutation {
				if !prepareStrictJSON(w, r, securityFields[r.URL.Path]) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
				wait = securityChangeWait
			}
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(wait + 30*time.Second))
		}
		if isHostContactPath(r.URL.Path) {
			// Any session reads it; the customer table lets a restricted one
			// read (customerOpen) and refuses its POST (adminOnly). The POST
			// also needs Origin and CSRF and only its own keys, rechecked
			// after the body is read.
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if mutation {
				if !prepareStrictJSONWithin(w, r, hostContactFields, 8192) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
		}
		if isBrandPath(r.URL.Path) {
			// Any session reads the brand it sees. The customer table
			// refuses a restricted one the server's (adminOnly), and the
			// handler admits a reseller's own login to its own
			// (myBrandOwner). Each POST also needs Origin and CSRF and only
			// its own keys, rechecked after the body is read.
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if mutation {
				fields, limit := brandBody(r.URL.Path)
				if !prepareStrictJSONWithin(w, r, fields, limit) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
		}
		if isCustomerNoticePath(r.URL.Path) {
			// As the host's contact: any session reads it, and the customer
			// table refuses a restricted one the POST (adminOnly), which also
			// needs Origin and CSRF and only its own keys, rechecked after
			// the body is read.
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if mutation {
				if !prepareStrictJSONWithin(w, r, customerNoticeFields, maxNoticeBody) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
		}
		if isCustomerRequestsPath(r.URL.Path) {
			// An admin's own session: the customer table refuses a
			// restricted one on both (adminOnly). The reseller's two are open
			// to it, and the handlers admit a reseller's own login only. The
			// answer also needs Origin and CSRF and only its own keys,
			// rechecked after the body is read. What a customer sends is under
			// /api/v1/websites, above.
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if mutation {
				fields := customerRequestAnswerFields
				if strings.HasPrefix(r.URL.Path, myRequestsPath) {
					fields = myRequestAnswerFields
				}
				if !prepareStrictJSONWithin(w, r, fields, maxRequestBody) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
		}
		if isStatusPagePath(r.URL.Path) {
			// An admin's own session; the customer table refuses a
			// restricted one on all of them (adminOnly). Each POST also needs
			// Origin and CSRF and only its own keys, rechecked after the body
			// is read.
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if mutation {
				if !prepareStrictJSONWithin(w, r, statusPageFields[r.URL.Path], maxStatusPageBody) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
		}
		if isAlertsPath(r.URL.Path) {
			// An admin's own session; the customer table refuses a
			// restricted one on all three (adminOnly). Each POST also needs
			// Origin and CSRF and only its own keys (the test: none),
			// rechecked after the body is read. A test waits up to 10
			// seconds for the receiver.
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if mutation {
				if !prepareStrictJSONWithin(w, r, alertsPostFields(r.URL.Path), 8192) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
			// A test email may take 30 seconds.
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(45 * time.Second))
		}
		if isAIHelpPath(r.URL.Path) {
			// As the alerts routes: an admin's own session, and for a POST
			// Origin, CSRF and only its own keys, rechecked after the body is
			// read.
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if mutation {
				if !prepareStrictJSONWithin(w, r, aiHelpFields(r.URL.Path), 8192) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
			// A model may take 60 seconds.
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(75 * time.Second))
		}
		if isMCPSettingPath(r.URL.Path) {
			// As the alerts routes: an admin's own session, and for the POST
			// Origin, CSRF and only its own keys, rechecked after the body is
			// read.
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if mutation {
				if !prepareStrictJSON(w, r, mcpSettingFields) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
		}
		if isServersPath(r.URL.Path) {
			// An admin's own session; each POST also needs Origin and CSRF
			// and only its own keys, rechecked after the body is read.
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
			if mutation {
				if !prepareStrictJSONWithin(w, r, serversFields(r.URL.Path), 8192) {
					return
				}
				if r, ok = admit(w, r, true); !ok {
					return
				}
			}
			// As long as the other servers have to answer.
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(serversAnswerWait(r)))
		}
		if isActivityPath(r.URL.Path) {
			// An admin's own session reads it; the customer table refuses a
			// restricted one (adminOnly) and the token check above a token.
			// There is no change to it (405 above).
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
		}
		if isPanelAddressPath(r.URL.Path) {
			// Settings, Panel address: an admin's own session reads it; the
			// customer table refuses a restricted one (adminOnly) and the
			// token check above a token. There is no change to it (405 above).
			if r, ok = admit(w, r, mutation); !ok {
				return
			}
		}
		if r.URL.Path == lookPath {
			// An admin's session or a Look only token (look.go).
			if r, ok = admit(w, r, mutation); !ok || !lookAdmitted(w, r) {
				return
			}
		}
		// The host name the request came to, already checked: a panel host
		// name over HTTPS (operator.Remote), else loopback. And the address
		// it came from.
		r = r.WithContext(context.WithValue(r.Context(), requestHostKey{}, requestHost{name: host, remote: remote, from: requestFrom(r)}))
		mux.ServeHTTP(w, r)
	})
	return handler, mux
}

// apiAdmitted applies the sign-in rules on both listeners: the panel page and
// its assets load for anyone (they hold no data), session routes check
// themselves, and every other API or spec route needs a session or a token:
// an admin's, or a customer's on the routes the customer table allows. That
// holds on loopback too, readings included, because a customer's PHP and cron
// jobs run on this server and can reach 127.0.0.1. The WHM transport checks
// its own credentials on loopback and has its own listener, so over HTTPS it
// is not found.
// The status page, while an admin has it on, is answered before this gate
// (serveStatusPage).
func apiAdmitted(w http.ResponseWriter, r *http.Request, op *operator.Manager, mux *routeMux, remote bool) bool {
	path := r.URL.Path
	for _, prefix := range []string{"/json-api", "/execute", "/cpsess", "/scripts/", "/usr/local/cpanel/"} {
		if strings.HasPrefix(path, prefix) {
			if !remote {
				return true
			}
			http.NotFound(w, r)
			return false
		}
	}
	if isSessionPath(path) || !(strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/openapi")) {
		return true
	}
	if op == nil {
		operator.WriteError(w, 503, "operator_unavailable", "Operator authentication unavailable")
		return false
	}
	mutation := r.Method != http.MethodGet && r.Method != http.MethodHead
	p, ok := op.AuthorizePrincipal(w, r, mutation)
	if ok && p.Restricted() {
		return customerAdmitted(w, r, mux, p)
	}
	return ok
}

// crossSiteNavigation is a person opening a panel page from a link on
// another site (a chat, an email, WHMCS's client area): a top-level GET or
// HEAD navigation to a document outside the API. It only loads the page;
// the page's own API calls are same-origin, so every other cross-site
// request (API calls even as a page, posts, frames, subresources and
// fetches) is still refused.
func crossSiteNavigation(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if r.Header.Get("Sec-Fetch-Mode") != "navigate" || r.Header.Get("Sec-Fetch-Dest") != "document" {
		return false
	}
	p := r.URL.Path
	return !strings.HasPrefix(p, "/api/") && !strings.HasPrefix(p, "/json-api") && !strings.HasPrefix(p, "/execute")
}

// customerPage says whether name is the address of one customer's page,
// /customers/logins/USERNAME: a username may have dots, which every other
// address of the panel lacks, so that a missing file answers 404.
func customerPage(name string) bool {
	username, ok := strings.CutPrefix(name, "customers/logins/")
	return ok && username != "" && !strings.Contains(username, "/")
}
