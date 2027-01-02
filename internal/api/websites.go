package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/olsweb"
	"sifruno/internal/sitebackups"
	"sifruno/internal/siteuse"
	"sifruno/internal/suspendnote"
	"sifruno/internal/wizard"
)

// Website is one site the New website wizard made. The broker's account
// list is the authority for the domain, the state, the certificate, the PHP
// version and the revision; the rest comes from the newest succeeded wizard
// job for that account. A site whose delete removed the account but not yet
// its database comes from the job alone, as partly_deleted.
type Website struct {
	AccountID        string       `json:"account_id"`
	Username         string       `json:"username"`
	Domain           string       `json:"domain"`
	Kind             string       `json:"kind" enum:"wordpress,php,app" doc:"What the wizard made: wordpress, php for a PHP site with no WordPress (its wordpress_version and admin_url are empty), or app for one of the listed apps (see app; wordpress_version is empty)."`
	App              *WebsiteApp  `json:"app,omitempty" doc:"The app of a website of kind app. Left out otherwise."`
	State            string       `json:"state" doc:"The hosting account's state: active, suspended or recovery_required; partly_deleted when a delete removed the hosting account but not yet the site's database."`
	HTTPS            WebsiteHTTPS `json:"https"`
	AlwaysHTTPS      bool         `json:"always_https" doc:"Always use HTTPS: true unless the site's owner turned it off. While it is on and the site is live with a certificate that has not expired, plain http for each domain the certificate covers answers 301 to the same address on https; ACME challenges stay on http. Without such a certificate it waits and changes nothing. Changed with the always-https action."`
	PHPVersion       string       `json:"php_version" doc:"The PHP version the site runs with. Empty when the Panel helper reports none."`
	WordPressVersion string       `json:"wordpress_version"`
	URL              string       `json:"url"`
	AdminURL         string       `json:"admin_url"`
	CreatedAt        string       `json:"created_at" doc:"When the wizard job started, RFC 3339."`
	Revision         uint64       `json:"revision" doc:"The hosting account's revision, or for a partly deleted site the one its delete was asked at. A change sends it back as expected_revision."`
	// SiteFolderChanged comes from the broker's account list.
	SiteFolderChanged bool `json:"site_folder_changed" doc:"The hosting account itself renamed, replaced or removed public_html, or changed the permissions of its home or public_html. Until the folder is back or the current one is used (the folder action), the site's PHP version, HTTPS and WordPress cannot change. Other websites are not affected."`
	// Limits come from the broker's account list; a partly deleted site has
	// no account and none.
	Limits *WebsiteLimits `json:"limits,omitempty" doc:"What all of the hosting account's processes may use together: the site's PHP, SFTP sessions and scheduled jobs. Left out for a partly deleted site."`
	// Usage comes from the broker's usage read (site_tools.go), in the list
	// only.
	Usage *WebsiteUsage `json:"usage,omitempty" doc:"Disk use and this month's traffic. In the list only, and left out when the Panel helper could not say within a few seconds."`
	// AtLimit comes from the panel's own readings (resource_use.go), in the
	// list only.
	AtLimit *WebsiteAtLimit `json:"at_limit,omitempty" doc:"Whether the website was at its CPU or memory limit within the last hour. In the list only; left out when it was not."`
	// Plan comes from the panel's own list of plans (internal/plans) and
	// the account's Plan text.
	Plan *WebsitePlan `json:"plan,omitempty" doc:"The plan the website is on. Left out when it is on none (Custom), or for a partly deleted website."`
	// PlanUnknown keeps an unread list of plans from reading as Custom.
	PlanUnknown bool `json:"plan_unknown,omitempty" doc:"True when the panel could not read its plans and the website may be on one. Left out otherwise, and for a customer's session."`
	// CertificatesSetUp is the server's, not the website's: whether the
	// panel runs with a certificate manager (Options.Certificates, set when
	// the installer was given --acme-email). A customer may know it.
	CertificatesSetUp bool `json:"certificates_set_up" doc:"True when this server gets and renews websites' certificates by itself. False when certificates are not set up on it (installed without --acme-email): no website gets a certificate or a renewal until an admin sets them up, and each alias a certificate does not cover has https off. The same for every website, a partly deleted one included."`
	// Aliases and RedirectCount come from the broker's account list.
	Aliases       []WebsiteDomain `json:"aliases" doc:"The website's other domains, which serve the same site, each with what its HTTPS is."`
	RedirectCount int             `json:"redirect_count" doc:"How many redirects the website has; its own page lists them."`
	// Suspension comes from the panel's own record (internal/suspendnote).
	Suspension *WebsiteSuspension `json:"suspension,omitempty" doc:"Why and since when the website is suspended, when it was suspended on its page or through the state action. Only while state is suspended; left out otherwise."`
	// Note comes from the panel's own record (internal/adminnote).
	Note *WebsiteNote `json:"note,omitempty" doc:"The admin's note of the website. Only for an admin's own signed-in session: left out for a customer's session, for an admin viewing the panel as a customer and for an API token, and when there is none."`
	// NoteUnknown keeps notes that could not be read from reading as none.
	NoteUnknown bool `json:"note_unknown,omitempty" doc:"True when the panel could not read its notes, for a reader who may see them. Left out otherwise."`
	// LastBackup comes from the panel's own record of its backup jobs
	// (sitebackups.Manager), in the list only.
	LastBackup *sitebackups.BackupResult `json:"last_backup,omitempty" doc:"The website's last backup as the panel recorded it, in the words of its Backups page: a failed one says what happened and why in plain words for the website's customer as well as an admin, with the admin's step and the Panel helper's words in detail. In the list only; read from the panel's record, never from the backup storage, so it says nothing of the backups kept there. Left out when no backup of the website has ended, for a partly deleted website, and when the panel runs without backups."`
	// WaitsFirstNightly comes from the same record
	// (sitebackups.Manager.WaitsFirstNightly), in the list only.
	WaitsFirstNightly *bool `json:"waits_first_nightly,omitempty" doc:"True when the website is waiting for its first nightly backup: the nightly backup takes it (its hosting account is active or suspended and the Panel helper reports its PHP version), no backup of it has ended yet, nightly or Back up now, and the nightly backups are on time, so the next one backs it up. False once a backup of it has ended, for a website the nightly backup does not take, after a night that found no backup storage set up (until it is set up), and while the nightly backups are late (neither the night due last nor the one before it has finished): then the website has no backup and none is sure to come. In the list only; left out for a partly deleted website and when the panel runs without backups."`
	// CopyOf and Copies come from the jobs that made the websites
	// (website_copy.go).
	CopyOf *WebsiteCopyOf `json:"copy_of,omitempty" doc:"The website this one is a test copy of. Left out for a website that is no test copy."`
	Copies []WebsiteCopy  `json:"copies,omitempty" doc:"The website's test copies on this server, newest first; for a customer's session those it has. Left out when there are none."`
	// Move comes from the job that made the website (websiteMove), in the
	// list only.
	Move *WebsiteMove `json:"move,omitempty" doc:"The move that brought the website here from another server, read from the move's own record, so it is there however many websites were created or moved since. In the list only, and only for an admin: left out for a customer's session and for an admin viewing the panel as a customer, whose list never shows moves. Left out for a website made with New website and for a partly deleted website."`
}

// WebsiteMove is where the move that made a website is, in the words the
// Move page uses (web/src/lib/move-history.ts MoveState, and the Cutover
// gate of migrate.go).
type WebsiteMove struct {
	JobID string `json:"job_id" doc:"The move's ID: its page is /websites/move/{job_id}, and GET /api/v1/websites/jobs/{id} reads it."`
	State string `json:"state" enum:"comparing,finishing,copied,ready" doc:"Where the move is. comparing: the copy is being compared with the old website. finishing: copied, and its last step runs (it removes the move's key from the old server, or deletes the uploaded backup file). copied: copied, and waiting for the admin to check the differences with the old website or to mark it ready for Cutover. ready: marked ready for Cutover, so only the domain's DNS change is left."`
	Gate  string `json:"gate" enum:"closed,open,accepted,ready" doc:"The move's Cutover gate. closed: Cutover waits until the comparison finds no difference and nothing is left to check, or an admin accepts the differences. open: nothing is left to check. accepted: an admin accepted the differences, with a reason. ready: the website is marked ready for Cutover."`
}

// WebsiteSuspension is what the panel kept when the website was suspended.
// The reason is the admin's own words for the website's customer: text,
// never markup.
type WebsiteSuspension struct {
	Reason      string `json:"reason" doc:"The reason the admin gave, shown to the website's customer. Empty when none was given. At most 200 letters, one line, no control characters."`
	SuspendedAt string `json:"suspended_at" doc:"When the website was suspended, RFC 3339."`
	SuspendedBy string `json:"suspended_by,omitempty" doc:"Who suspended it or last changed the reason, as the panel's journal names them. Left out for a customer's session."`
}

// WebsiteLimits are the hosting account's limits, read only here: the
// account's plan sets them.
type WebsiteLimits struct {
	Processes  int `json:"processes" doc:"Processes and threads the account may run at once."`
	MemoryMiB  int `json:"memory_mib" doc:"Memory the account may use, in MiB, file cache included."`
	CPUPercent int `json:"cpu_percent" doc:"CPU time the account may use; 100 is one CPU."`
	// Left out when the account service does not report them (a broker
	// before disk limits): it would refuse a change of them.
	IOMiBPerSecond int `json:"io_mib_per_second,omitempty" doc:"Data the account may read from a disk each second, in MiB, and as much again it may write. Left out by a server that does not limit it."`
	IOPS           int `json:"iops,omitempty" doc:"Read operations the account may make on a disk each second, and as many write operations. Left out by a server that does not limit them."`
}

// WebsiteHTTPS says whether the account has a certificate installed, and
// until when it is valid (RFC 3339, empty without one).
type WebsiteHTTPS struct {
	On       bool   `json:"on"`
	NotAfter string `json:"not_after"`
	Source   string `json:"source,omitempty" enum:"copied,own" doc:"copied: the certificate in force is the one copied from the old server when the website was moved here; the panel replaces it with a Let's Encrypt certificate before it runs out, once the domain points here. own: the website's own certificate, installed on its Domains and SSL page; the panel neither renews nor replaces it (see own). Left out otherwise."`
	// Own comes from the panel's record of own certificates
	// (own_certificate.go).
	Own *WebsiteOwnCertificate `json:"own,omitempty" doc:"The website's own certificate, while it is the one in force. Left out otherwise."`
	// Temporary comes from the broker's account list; on stays false.
	Temporary bool `json:"temporary,omitempty" doc:"The website has no certificate and answers https with a temporary self-signed one, which browsers warn about. A real certificate replaces it once the domain points here, when certificates are set up on this server. Left out otherwise."`
}

// WebsiteDetail is one site as its own page needs it.
type WebsiteDetail struct {
	Website
	QuotaMiB       int               `json:"quota_mib" doc:"The hosting account's disk quota in MiB, or zero when none is reported."`
	PHPVersions    []string          `json:"php_versions" doc:"The PHP versions installed on this server, which the site can change to."`
	PHPInstallable []string          `json:"php_installable" doc:"The PHP versions this server can install (POST /api/v1/websites/php-versions) and does not have yet."`
	Redirects      []WebsiteRedirect `json:"redirects" doc:"The website's redirects: whole domains first, then paths. Empty when the Panel helper did not answer for them; redirect_count still says how many there are."`
	// AccessRules come from the broker's access-rules read (access.go).
	AccessRules *WebsiteAccessRules `json:"access_rules,omitempty" doc:"The access rules the website applies from the .htaccess files its plugins ship, and the files whose access rules it does not apply. Left out until the Panel helper has checked the site's current public_html, or when it did not answer."`
	// PointTo comes from the panel's --dns-ip (websites_domains.go).
	PointTo *WebsitePointTo `json:"point_to,omitempty" doc:"The DNS record the website's domains need to reach this server: its public address and the record type. Left out when the panel was not given a public address (its --dns-ip is loopback, private, unspecified or not set), so the page cannot name one."`
	// SuspensionWarning is set by the state action only.
	SuspensionWarning string `json:"suspension_warning,omitempty" doc:"In the state action's answer only: the state changed, but the reason given could not be kept, or the website's mailboxes do not follow it yet because the mail server did not answer. Says what is so now and what to do."`
}

// WebsiteAccessRules is what a website's .htaccess files give it: the
// web server does not read access rules from .htaccess, so the account
// service converts them into the site's configuration when it can.
type WebsiteAccessRules struct {
	ChangedAt  string              `json:"changed_at" doc:"When the rules or the files not applied last changed, RFC 3339."`
	Applied    []WebsiteAccessRule `json:"applied" doc:"The rules in force, each with the .htaccess it came from."`
	NotApplied []WebsiteAccessNote `json:"not_applied" doc:"The .htaccess files whose access rules are not applied, and parts of the site the check did not read: the web server ignores those rules, as it did before."`
}

// WebsiteAccessRule is one .htaccess's rule in force.
type WebsiteAccessRule struct {
	File string `json:"file" doc:"The .htaccess, from the hosting account's home."`
	Path string `json:"path" doc:"The folder it protects, as a URL path."`
	Rule string `json:"rule" doc:"What it does, in words."`
}

// WebsiteAccessNote is one .htaccess whose access rules are not applied.
type WebsiteAccessNote struct {
	File      string `json:"file,omitempty" doc:"The .htaccess, from the hosting account's home; left out for a part of the site the check did not read."`
	Line      int    `json:"line,omitempty" doc:"The line that decided it, when one did."`
	Directive string `json:"directive,omitempty" doc:"That line's directive."`
	Reason    string `json:"reason" doc:"Why, in words."`
}

// WebsitePHPBody, WebsiteStateBody and WebsiteDeleteBody are the site page's
// three changes. The middleware has already checked that each holds only
// its own keys, each once, text as text and the revision as a whole number.
type WebsitePHPBody struct {
	PHPVersion       string `json:"php_version" enum:"7.4,8.0,8.1,8.2,8.3,8.4" doc:"The PHP version to run the site with; it must be installed on this server. The disk quota is kept."`
	ExpectedRevision uint64 `json:"expected_revision" minimum:"1" doc:"The revision the site entry had."`
}
type WebsiteDiskBody struct {
	QuotaMiB         int    `json:"quota_mib" minimum:"64" maximum:"1048576" doc:"New disk quota in MiB, greater than the website's current quota."`
	ExpectedRevision uint64 `json:"expected_revision" minimum:"1" doc:"The revision the site entry had."`
}
type WebsiteStateBody struct {
	State            string `json:"state" enum:"active,suspended" doc:"suspended stops the site from serving; active serves it again."`
	ExpectedRevision uint64 `json:"expected_revision" minimum:"1" doc:"The revision the site entry had."`
	// Reason is a pointer: left out keeps the reason a suspended site has.
	Reason *string `json:"reason,omitempty" doc:"With state suspended only: the reason the website's customer is shown, such as Invoice 1042 is unpaid. Visitors of the website do not see it. Trimmed; at most 200 letters on one line, no control characters. Left out, a suspended site keeps the reason it has; empty removes it. Resuming removes it."`
}
type WebsiteDeleteBody struct {
	ConfirmDomain    string `json:"confirm_domain" maxLength:"253" doc:"The site's domain, typed by the person to confirm."`
	ExpectedRevision uint64 `json:"expected_revision" minimum:"1" doc:"The revision the site entry had."`
}

// WebsiteFolderBody asks the account service to use the hosting account's
// current public_html as the site's folder.
type WebsiteFolderBody struct {
	ExpectedRevision uint64 `json:"expected_revision" minimum:"1" doc:"The revision the site entry had."`
}

// WebsiteDeleted says what a finished delete removed, in order, and what it
// left alone: a database or database user with the site's name that is not
// registered to it. SuspendedFirst: the site's processes kept running, so the
// panel suspended the site and asked for the delete again.
type WebsiteDeleted struct {
	Domain         string   `json:"domain"`
	Removed        []string `json:"removed"`
	Kept           []string `json:"kept"`
	SuspendedFirst bool     `json:"suspended_first,omitempty"`
}

type websiteListBody struct {
	Sites []Website `json:"sites"`
}
type websiteListOutput struct{ Body websiteListBody }
type websiteInput struct {
	AccountID string `path:"account_id"`
}
type websiteOutput struct{ Body WebsiteDetail }
type websitePHPInput struct {
	AccountID string `path:"account_id"`
	Body      WebsitePHPBody
}
type websiteDiskInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteDiskBody
}
type websiteStateInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteStateBody
}
type websiteDeleteInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteDeleteBody
}
type websiteFolderInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteFolderBody
}
type websiteDeletedOutput struct{ Body WebsiteDeleted }

const (
	websitesNotSetUp     = "Websites are not set up on this server, so the panel cannot show or change them."
	websitesNoBroker     = "The server did not answer with the hosting accounts, so the panel cannot show the websites."
	websitesListRecovery = "The hosting accounts wait for a check after an unfinished change, or a change made outside Sifruno, so the panel cannot show the websites."
	websiteNotFound      = "That website was not found. It may have been removed, or it was not made with New website."
	websiteAccountForm   = `^[a-f0-9]{32}$`

	websiteStale       = "This website changed after the page loaded it, so nothing changed. Reload the page, check the website, then try again."
	websiteNoRevision  = "expected_revision must be the revision the website's entry had."
	websiteBusy        = "The hosting account was busy with another change, or its folders were changed, so nothing changed."
	websiteRecovery    = "The hosting account has an unfinished change, and the server refuses every other change until someone has checked it. Nothing changed."
	websiteServerBusy  = "The server was busy with other work and did not get to this in time. Nothing was changed. Try again in a minute."
	websiteNoAnswer    = "The server did not answer, so the panel cannot tell whether the change was made. Reload the page to see the website as it is now."
	websiteRefused     = "The server refused the request as invalid, so nothing changed."
	websiteNoQuota     = "The Panel helper did not report this site's disk quota, so the panel cannot change PHP and keep the quota. Nothing changed. Update and restart the Panel helper, then try again."
	websiteNotActive   = "Only a live website can change its PHP version. Resume the website first."
	websitePartly      = "This website's hosting account is already deleted, so nothing else can change. Whoever runs this server can delete the website again to remove what is left."
	partlyDeleted      = "partly_deleted"
	websitePHPChanged  = "PHP version changed on the website's page"
	websiteSuspended   = "Suspended on the website's page"
	websiteResuspended = "Suspension applied again on the website's page"
	websiteResumed     = "Resumed on the website's page"
	websiteFolderUsed  = "Current public_html used on the website's page"

	websiteReasonOnResume = "A reason goes with a suspension only; resuming removes it. Send the resume without a reason. Nothing changed."
	websiteReasonNoStore  = "This panel cannot keep a suspension's reason, so nothing changed. Suspend without a reason, or restart Sifruno so it opens its state folder (suspend-notes) again; if that does not help, check the Sifruno service log (journalctl -u sifruno)."

	websiteChangeLimit = 6 * time.Minute  // the least a broker web change gets: its apply alone may take 4
	websiteActionWait  = 11 * time.Minute // the response deadline of a site action: a delete may take 10
)

// What the sentences above leave out, for Technical details: the part of
// the panel that answered, and the admin's step.
var (
	websitesNotSetUpNote = errors.New("the panel runs without the Panel helper or the database service, which websites need")
	websiteRecoveryNote  = errors.New("account service: recovery required; it refuses changes until it is checked (journalctl -u sifruno-broker)")
)

// What the folder action says when the account service did not use the
// current public_html.
const (
	websiteFolderRefused    = "The Panel helper did not use the folder, so nothing changed. public_html is missing, is a link or a file, or does not belong to the hosting account; or the account was busy with another change. Ask the site's owner to make public_html a normal folder in the account's home, or to put the old one back, then try again."
	websiteFolderNeedsCheck = "The Panel helper did not use the folder, so nothing changed. Either the hosting account itself changed outside Sifruno (its Linux user, group, home or sign-in lock), or the Panel helper has another unfinished change. A new folder does not fix that. Check the hosting account under Hosting accounts; the service log says what stopped it (journalctl -u sifruno-broker)."
)

var (
	websiteAccountID  = regexp.MustCompile(websiteAccountForm)
	websiteActionPath = regexp.MustCompile(`^/api/v1/websites/sites/[a-f0-9]{32}/(php|disk|plan|state|folder|delete|domain-add|domain-remove|redirect-add|redirect-remove|always-https|own-certificate|free-certificate|protection|firewall|sign-in-link|customer-login|note|request-send|request-withdraw|copy|put-live|put-live-undo|malware-scan|malware-quarantine|malware-keep|malware-put-back)$`)
	websitePHP        = olsweb.PHPVersions
	// phpRoot holds the lsphpNN packages; tests point it at a directory of
	// their own.
	phpRoot = olsweb.ServerRoot
)

// websiteAction names the site action a path is for, or "" for any other path.
func websiteAction(path string) string {
	if m := websiteActionPath.FindStringSubmatch(path); m != nil {
		return m[1]
	}
	return ""
}

// websiteAnswer is the answer to a read of one website, and to a change of
// it. The admin's note is read here, last: a change can take a while, and an
// admin may have written the note meanwhile.
func websiteAnswer(ctx context.Context, o Options, site Website, quotaMiB int, redirects []WebsiteRedirect) *websiteOutput {
	one := []Website{site}
	addNotes(ctx, o, one)
	return &websiteOutput{Body: websiteDetail(one[0], quotaMiB, redirects, websiteAccessRules(ctx, o, site), websitePointTo(o.ServerAddress))}
}

// websiteDetail is a site with the PHP versions installed here and those
// this server can install.
func websiteDetail(site Website, quotaMiB int, redirects []WebsiteRedirect, access *WebsiteAccessRules, pointTo *WebsitePointTo) WebsiteDetail {
	installed := installedPHP()
	installable := []string{}
	for _, v := range websitePHP {
		if !slices.Contains(installed, v) {
			installable = append(installable, v)
		}
	}
	return WebsiteDetail{Website: site, QuotaMiB: quotaMiB, PHPVersions: installed, PHPInstallable: installable, Redirects: redirects, AccessRules: access, PointTo: pointTo}
}

// websiteAccessRules reads what the site's .htaccess files give it from
// the account service, or nil when it does not say: a partly deleted site,
// a service without the read, no answer, or no check yet of the site's
// current public_html.
func websiteAccessRules(ctx context.Context, o Options, site Website) *WebsiteAccessRules {
	service, ok := o.Accounts.(hostaccounts.AccessRulesService)
	if !ok || site.State == partlyDeleted {
		return nil
	}
	read, err := service.SiteAccessRules(ctx, site.AccountID)
	if err != nil || read.ChangedAt.IsZero() {
		return nil
	}
	out := &WebsiteAccessRules{ChangedAt: read.ChangedAt.UTC().Format(time.RFC3339), Applied: []WebsiteAccessRule{}, NotApplied: []WebsiteAccessNote{}}
	for _, r := range read.Applied {
		out.Applied = append(out.Applied, WebsiteAccessRule{File: r.File, Path: r.Path, Rule: r.Rule})
	}
	for _, n := range read.NotApplied {
		out.NotApplied = append(out.NotApplied, WebsiteAccessNote{File: n.File, Line: n.Line, Directive: n.Directive, Reason: n.Reason})
	}
	return out
}

// installedPHP lists the PHP versions whose lsphp binary is on this server,
// which is what the site page offers. It only looks; the broker's config
// test stays the judge of a change.
func installedPHP() []string {
	out := []string{}
	for _, v := range websitePHP {
		info, err := os.Stat(filepath.Join(phpRoot, "lsphp"+strings.ReplaceAll(v, ".", ""), "bin", "lsphp"))
		if err == nil && info.Mode().IsRegular() {
			out = append(out, v)
		}
	}
	return out
}

// registerWebsites adds the Websites list's reads and the site page's
// changes. They sit under /api/v1/websites/, so the wizard's admission
// applies: an admin session, and for a change also Origin and CSRF.
func registerWebsites(a huma.API, o Options) {
	op := func(id, path string) huma.Operation {
		return huma.Operation{OperationID: id, Method: http.MethodGet, Path: path, SkipValidateParams: true}
	}
	change := func(id, action string) huma.Operation {
		return huma.Operation{OperationID: id, Method: http.MethodPost, Path: "/api/v1/websites/sites/{account_id}/" + action, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true}
	}
	detail := func(ctx context.Context, site Website, quotaMiB int) *websiteOutput {
		return websiteAnswer(ctx, o, site, quotaMiB, websiteRedirects(ctx, o, site))
	}
	huma.Register(a, op("list-websites", "/api/v1/websites/sites"), func(ctx context.Context, _ *struct{}) (*websiteListOutput, error) {
		p, admitted := requestPrincipal(ctx)
		if !admitted {
			return nil, huma.Error503ServiceUnavailable(websitesNoBroker, errors.New("the request reached the list without an admitted session"))
		}
		sites, err := listWebsites(ctx, o)
		if err != nil {
			return nil, err
		}
		if p.Restricted() {
			sites = slices.DeleteFunc(sites, func(site Website) bool { return !p.Owns(site.AccountID) })
		}
		return &websiteListOutput{Body: websiteListBody{Sites: sites}}, nil
	})
	huma.Register(a, op("get-website", "/api/v1/websites/sites/{account_id}"), func(ctx context.Context, in *websiteInput) (*websiteOutput, error) {
		site, account, err := findWebsite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		return detail(ctx, site, account.Web.QuotaMiB), nil
	})
	huma.Register(a, change("set-website-php", "php"), func(ctx context.Context, in *websitePHPInput) (*websiteOutput, error) {
		site, account, err := findWebsite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		if site.State == partlyDeleted {
			return nil, huma.Error409Conflict(websitePartly)
		}
		version := in.Body.PHPVersion
		web, ok := o.Accounts.(hostaccounts.WebService)
		switch {
		case !ok:
			return nil, huma.Error503ServiceUnavailable(websitesNotSetUp, websitesNotSetUpNote)
		case !slices.Contains(websitePHP, version):
			return nil, huma.Error422UnprocessableEntity("php_version must be 7.4, 8.0, 8.1, 8.2, 8.3 or 8.4.")
		case !appRunsOn(site.App, version):
			return nil, huma.Error422UnprocessableEntity(appPHPRefused(site.App, version))
		case in.Body.ExpectedRevision == 0:
			return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
		case in.Body.ExpectedRevision != account.Revision:
			return nil, huma.Error409Conflict(websiteStale)
		case account.State == "recovery_required":
			return nil, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
		case account.State != "active":
			return nil, huma.Error409Conflict(websiteNotActive)
		case account.Web.QuotaMiB == 0:
			return nil, huma.Error503ServiceUnavailable(websiteNoQuota)
		}
		ctx, cancel := context.WithTimeout(ctx, websiteChangeLimit)
		defer cancel()
		res, err := web.SetWeb(ctx, account.ID, hostaccounts.WebInput{PHPVersion: version, QuotaMiB: account.Web.QuotaMiB, ExpectedRevision: in.Body.ExpectedRevision, Reason: websitePHPChanged}, siteActor(ctx))
		if errors.Is(err, hostaccounts.ErrPHPMissing) {
			return nil, huma.Error409Conflict("PHP "+version+" is not installed on this server, so the site kept PHP "+account.Web.PHPVersion+". Install it under Install another PHP version, then change the site to it.", errors.New("account service: "+err.Error()))
		}
		if err != nil {
			return nil, websiteChangeError(err, "The web server's configuration test failed with PHP "+version+", so the site kept PHP "+account.Web.PHPVersion+". PHP "+version+" may not be installed on this server.")
		}
		site.PHPVersion, site.Revision = res.Web.PHPVersion, res.Account.Revision
		return detail(ctx, site, res.Web.QuotaMiB), nil
	})
	huma.Register(a, change("set-website-disk", "disk"), func(ctx context.Context, in *websiteDiskInput) (*websiteOutput, error) {
		site, account, err := findWebsite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		if site.State == partlyDeleted {
			return nil, huma.Error409Conflict(websitePartly)
		}
		ctx, cancel := context.WithTimeout(ctx, websiteChangeLimit)
		defer cancel()
		res, err := increaseWebsiteDisk(ctx, o, account, in.Body)
		if err != nil {
			return nil, err
		}
		site.Revision = res.Account.Revision
		account.Web.QuotaMiB = res.Web.QuotaMiB
		planList, _ := savedPlans(o)
		site.Plan = websitePlanOf(ctx, planList, account)
		return detail(ctx, site, res.Web.QuotaMiB), nil
	})
	huma.Register(a, change("set-website-state", "state"), func(ctx context.Context, in *websiteStateInput) (*websiteOutput, error) {
		// The record of changes says which of the two this was.
		noteActivityVariant(ctx, in.Body.State)
		site, account, err := findWebsite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		if site.State == partlyDeleted {
			return nil, huma.Error409Conflict(websitePartly)
		}
		reason, rejected := websiteSuspended, "The web server's configuration test failed with the site suspended, so the site was not suspended and nothing changed. As root on this server, run /usr/local/lsws/bin/openlitespeed -t: it names what the web server refuses. Put that right, then try again."
		switch {
		case in.Body.State == "active":
			reason, rejected = websiteResumed, "The web server's configuration test failed with the site resumed, so the site stays suspended and nothing changed. As root on this server, run /usr/local/lsws/bin/openlitespeed -t: it names what the web server refuses. Put that right, then try again."
		case in.Body.State != "suspended":
			return nil, huma.Error422UnprocessableEntity("state must be active or suspended.")
		case account.State == "suspended":
			// A suspend of a suspended site installs its suspended web server
			// settings again, journaled like any change.
			reason, rejected = websiteResuspended, "The web server's configuration test failed, so the suspension was not applied again and nothing changed. The site stays suspended. As root on this server, run /usr/local/lsws/bin/openlitespeed -t: it names what the web server refuses. Put that right, then try again."
		}
		// The customer's reason is checked before anything changes. It is
		// never the account service's Reason, which stays the journal's own
		// internal text.
		var given *string
		if in.Body.Reason != nil {
			switch {
			case in.Body.State == "active":
				return nil, huma.Error422UnprocessableEntity(websiteReasonOnResume)
			case o.SuspendNotes == nil:
				return nil, huma.Error503ServiceUnavailable(websiteReasonNoStore)
			}
			clean, err := suspendnote.CleanReason(*in.Body.Reason)
			if err != nil {
				return nil, huma.Error422UnprocessableEntity(err.Error())
			}
			given = &clean
		}
		switch {
		case in.Body.ExpectedRevision == 0:
			return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
		case in.Body.ExpectedRevision != account.Revision:
			return nil, huma.Error409Conflict(websiteStale)
		}
		ctx, cancel := context.WithTimeout(ctx, websiteChangeLimit)
		defer cancel()
		changed, err := o.Accounts.SetState(ctx, account.ID, hostaccounts.StateInput{State: in.Body.State, ExpectedRevision: in.Body.ExpectedRevision, Reason: reason}, siteActor(ctx))
		if err != nil {
			noteStateTook(ctx, o, o.Accounts, account, in.Body.State)
			return nil, websiteChangeError(err, rejected)
		}
		site.State, site.Revision = changed.State, changed.Revision
		refreshResumed(ctx, o, account, changed)
		lookAtPreviews(o, account.ID)
		if account.State == changed.State {
			noteUnchanged(ctx)
		}
		// The state changed; from here the answer says so whatever happens
		// to the note.
		warning := keepSuspension(ctx, o, site, account.State == "suspended", given)
		if changed.MailboxesPending {
			warning = strings.TrimSpace(warning + " " + websiteMailboxesPending[site.State])
		}
		site.Suspension = websiteSuspension(ctx, o, site)
		out := detail(ctx, site, account.Web.QuotaMiB)
		out.Body.SuspensionWarning = warning
		return out, nil
	})
	huma.Register(a, change("use-website-folder", "folder"), func(ctx context.Context, in *websiteFolderInput) (*websiteOutput, error) {
		site, account, err := findWebsite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		if site.State == partlyDeleted {
			return nil, huma.Error409Conflict(websitePartly)
		}
		folders, ok := o.Accounts.(hostaccounts.SiteFolderService)
		switch {
		case !ok:
			return nil, huma.Error503ServiceUnavailable(websitesNotSetUp, websitesNotSetUpNote)
		case in.Body.ExpectedRevision == 0:
			return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
		case in.Body.ExpectedRevision != account.Revision:
			return nil, huma.Error409Conflict(websiteStale)
		}
		ctx, cancel := context.WithTimeout(ctx, websiteChangeLimit)
		defer cancel()
		changed, err := folders.AdoptPublicHTML(ctx, account.ID, hostaccounts.AdoptInput{ExpectedRevision: in.Body.ExpectedRevision, Reason: websiteFolderUsed}, siteActor(ctx))
		if err != nil {
			technical := errors.New("account service: " + err.Error())
			switch {
			case errors.Is(err, hostaccounts.ErrConflict):
				return nil, huma.Error409Conflict(websiteFolderRefused, technical)
			case errors.Is(err, hostaccounts.ErrBusy):
				return nil, serverBusy(err)
			case errors.Is(err, hostaccounts.ErrRecovery):
				return nil, huma.Error503ServiceUnavailable(websiteFolderNeedsCheck, technical)
			}
			return nil, websiteChangeError(err, "")
		}
		site.State, site.Revision, site.SiteFolderChanged = changed.State, changed.Revision, changed.SiteFolderChanged
		return detail(ctx, site, account.Web.QuotaMiB), nil
	})
	huma.Register(a, change("delete-website", "delete"), func(ctx context.Context, in *websiteDeleteInput) (*websiteDeletedOutput, error) {
		switch {
		case !websiteAccountID.MatchString(in.AccountID):
			return nil, huma.Error404NotFound(websiteNotFound)
		case o.Accounts == nil || o.Wizard == nil:
			return nil, huma.Error503ServiceUnavailable(websitesNotSetUp, websitesNotSetUpNote)
		case in.Body.ConfirmDomain == "":
			return nil, huma.Error422UnprocessableEntity("confirm_domain must be the website's domain.")
		case in.Body.ExpectedRevision == 0:
			return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
		}
		// Once the website is gone the list cannot name it, so the record of
		// changes does: by the server's own record, never what was typed.
		for _, j := range o.Wizard.Succeeded() {
			if j.Result.AccountID == in.AccountID {
				noteActivityID(ctx, "domain", j.Domain)
				break
			}
		}
		done, err := o.Wizard.RemoveSite(ctx, in.AccountID, in.Body.ConfirmDomain, in.Body.ExpectedRevision, siteActor(ctx))
		if err != nil {
			var failed *wizard.RemoveFailure
			if errors.As(err, &failed) && failed.Suspended {
				noteSuspendedForDelete(ctx)
			}
			return nil, websiteRemoveError(err)
		}
		noteActivityID(ctx, "domain", done.Domain)
		forgetWebsite(o, in.AccountID)
		forgetSuspension(o, in.AccountID)
		out := WebsiteDeleted{Domain: done.Domain, Removed: done.Removed, Kept: done.Kept, SuspendedFirst: done.SuspendedFirst}
		if out.Kept == nil {
			out.Kept = []string{}
		}
		return &websiteDeletedOutput{Body: out}, nil
	})
}

func increaseWebsiteDisk(ctx context.Context, o Options, account hostaccounts.Account, body WebsiteDiskBody) (hostaccounts.WebResult, error) {
	web, ok := o.Accounts.(hostaccounts.WebService)
	if !ok {
		return hostaccounts.WebResult{}, huma.Error503ServiceUnavailable(websitesNotSetUp, websitesNotSetUpNote)
	}
	if err := validateDiskIncrease(account, body); err != nil {
		return hostaccounts.WebResult{}, err
	}
	res, err := web.SetWeb(ctx, account.ID, hostaccounts.WebInput{
		PHPVersion: account.Web.PHPVersion, QuotaMiB: body.QuotaMiB,
		ExpectedRevision: body.ExpectedRevision, Reason: "Disk quota increased on the website's page",
	}, siteActor(ctx))
	if errors.Is(err, hostaccounts.ErrPHPMissing) {
		return res, huma.Error409Conflict("The website's PHP version is not installed, so the disk quota did not change. Install PHP " + account.Web.PHPVersion + " and try again.")
	}
	if err != nil {
		return res, websiteChangeError(err, "The server rejected the change. Check the web server configuration and disk quota support, then try again.")
	}
	return res, nil
}

func validateDiskIncrease(account hostaccounts.Account, body WebsiteDiskBody) error {
	const minQuota, maxQuota = 64, 1 << 20
	switch {
	case body.QuotaMiB < minQuota || body.QuotaMiB > maxQuota:
		return huma.Error422UnprocessableEntity("Enter a disk limit from 64 MB to 1 TB.")
	case body.ExpectedRevision == 0:
		return huma.Error422UnprocessableEntity(websiteNoRevision)
	case body.ExpectedRevision != account.Revision:
		return huma.Error409Conflict(websiteStale)
	case account.State == "recovery_required":
		return huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
	case account.State != "active":
		return huma.Error409Conflict("Only active websites can receive more disk space. Resume the website first.")
	case account.SiteFolderChanged:
		return huma.Error409Conflict("The website folder changed. Restore or confirm the folder before increasing disk space.")
	case !slices.Contains(websitePHP, account.Web.PHPVersion) || account.Web.QuotaMiB < minQuota || account.Web.QuotaMiB > maxQuota:
		return huma.Error503ServiceUnavailable("The server did not report a valid PHP version and disk quota. Check the website's settings before trying again.")
	case body.QuotaMiB <= account.Web.QuotaMiB:
		return huma.Error422UnprocessableEntity("Enter a disk quota greater than the current quota.")
	}
	return nil
}

// websiteChangeError explains the broker's answer to a website change.
// The detail says why in plain words; the broker's own word for it rides
// along for "Technical details".
func websiteChangeError(err error, rejected string) error {
	technical := errors.New("account service: " + err.Error())
	switch {
	case errors.Is(err, hostaccounts.ErrWebRejected):
		return huma.Error422UnprocessableEntity(rejected, technical)
	case errors.Is(err, hostaccounts.ErrConflict):
		return huma.Error409Conflict(websiteBusy, technical)
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error404NotFound(websiteNotFound, technical)
	case errors.Is(err, hostaccounts.ErrInvalid):
		return huma.Error422UnprocessableEntity(websiteRefused, technical)
	case errors.Is(err, hostaccounts.ErrBusy):
		return serverBusy(err)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(websiteRecovery, technical)
	default:
		return huma.Error503ServiceUnavailable(websiteNoAnswer, technical)
	}
}

// websiteRemoveError passes on a refused or stopped delete: the detail says
// why, what was removed and what is still on the server.
func websiteRemoveError(err error) error {
	var failure *wizard.RemoveFailure
	if !errors.As(err, &failure) {
		return huma.Error503ServiceUnavailable("The panel could not delete the website. Reload the page to see what is left of it.")
	}
	var technical []error
	if failure.Technical != "" {
		technical = append(technical, errors.New(failure.Technical))
	}
	switch {
	case errors.Is(err, wizard.ErrNotFound):
		return huma.Error404NotFound(failure.Why, technical...)
	case errors.Is(err, wizard.ErrInvalid):
		return huma.Error422UnprocessableEntity(failure.Why, technical...)
	case errors.Is(err, wizard.ErrConflict):
		return huma.Error409Conflict(failure.Why, technical...)
	default:
		return huma.Error503ServiceUnavailable(failure.Why, technical...)
	}
}

// refreshResumed brings a resumed account's certificate up to date now
// (refreshCertificate), from the website's page and the Hosting accounts
// screen alike: the renewal check left the account alone while it was
// suspended, and the next one may be 12 hours away. It asks only when the
// state change took the account from another state to active: before is the
// account as the account list showed it at the revision the change expected,
// changed the change's answer. That answer does not say whether the site
// folder changed, so before says it; a resume does not change it.
func refreshResumed(ctx context.Context, o Options, before, changed hostaccounts.Account) {
	if o.Certificates == nil || before.State == "active" || changed.State != "active" {
		return
	}
	changed.SiteFolderChanged = before.SiteFolderChanged
	refreshCertificate(ctx, o, changed)
}

// refreshCertificate asks the certificate manager in the background, as a
// domain change does, to bring the account's certificate up to date: a new
// one when it runs out within 30 days or does not name the site's domains
// that reach this server. It asks only while the web server serves the
// site (the account is active, its PHP is on and its site folder is as the
// account service recorded it): the account service refuses a certificate
// for any other site, and that refusal holds the site back a week. The
// renewal check asks once the site is served.
func refreshCertificate(ctx context.Context, o Options, a hostaccounts.Account) {
	certs := o.Certificates
	if certs == nil || a.State != "active" || a.Web.PHPVersion == "" || a.SiteFolderChanged {
		return
	}
	own, known := ownRecords(o)
	if !known {
		return
	}
	site := certificateSiteOf(a)
	ownSite(&site, a.Certificate.Fingerprint, own[a.ID])
	go func() {
		refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), certificateRefreshLimit)
		defer cancel()
		// The manager logs the outcome and records it for the page.
		_ = certs.Refresh(refreshCtx, site)
	}()
}

// listWebsites joins the broker's accounts with the wizard's succeeded jobs,
// newest job first, one entry per account. An account the broker no longer
// has is left out, unless a delete from the site's page removed it and the
// site's database is still to go; so is one no kept job made.
func listWebsites(ctx context.Context, o Options) ([]Website, error) {
	if o.Accounts == nil || o.Wizard == nil {
		return nil, huma.Error503ServiceUnavailable(websitesNotSetUp, websitesNotSetUpNote)
	}
	accounts, err := o.Accounts.List(ctx)
	if err != nil {
		return nil, websitesListFailed(err)
	}
	byID := make(map[string]hostaccounts.Account, len(accounts))
	for _, a := range accounts {
		byID[a.ID] = a
	}
	sites := []Website{}
	listed := map[string]bool{}
	jobs := o.Wizard.Succeeded()
	own, _ := ownRecords(o)
	for _, j := range jobs {
		id := j.Result.AccountID
		if listed[id] {
			continue
		}
		if a, ok := byID[id]; ok {
			site := website(a, j, o.Certificates)
			addOwnCertificate(&site, a, own[id])
			// The move is the admin's: a customer's list never shows it.
			if mayNameOthers(ctx) {
				site.Move = websiteMove(j)
			}
			sites = append(sites, site)
		} else if j.DeleteRevision > 0 {
			sites = append(sites, partlyDeletedWebsite(j, o.Certificates))
		} else {
			continue
		}
		listed[id] = true
	}
	var notes map[string]suspendnote.Note
	if o.SuspendNotes != nil {
		if notes, err = o.SuspendNotes.All(); err != nil {
			log.Printf("suspension reasons: %v", err)
		}
	}
	planList, unread := savedPlans(o)
	for i := range sites {
		if sites[i].State != partlyDeleted {
			account := byID[sites[i].AccountID]
			sites[i].Plan, sites[i].PlanUnknown = websitePlanOf(ctx, planList, account), planUnknown(ctx, unread, account)
		}
		if n, ok := notes[sites[i].AccountID]; ok {
			sites[i].Suspension = suspensionFrom(ctx, o, sites[i], n)
		}
	}
	addNotes(ctx, o, sites)
	addCopies(ctx, jobs, accounts, sites)
	if usage := listUsage(ctx, o); usage != nil {
		for i := range sites {
			if sites[i].State != partlyDeleted {
				sites[i].Usage = usage[sites[i].AccountID]
			}
		}
	}
	for i := range sites {
		if o.ResourceUse != nil && sites[i].State != partlyDeleted {
			if marks := o.ResourceUse.Marks(sites[i].AccountID); marks != (siteuse.Marks{}) {
				sites[i].AtLimit = new(WebsiteAtLimit(marks))
			}
		}
	}
	// Each website's last backup, in the words its Backups page gives, and
	// whether it waits for its first nightly backup (asked first: a backup
	// that ends in between then shows as its last backup).
	now := time.Now()
	for i := range sites {
		if sites[i].State != partlyDeleted && o.Backups != nil {
			sites[i].WaitsFirstNightly = new(o.Backups.WaitsFirstNightly(byID[sites[i].AccountID], now))
			sites[i].LastBackup = sitebackups.WebsiteResult(lastBackupRecord(o, sites[i].AccountID))
		}
	}
	return sites, nil
}

// findWebsite is the list's entry for one account without its note
// (websiteAnswer adds that), with the broker's account behind it: 404 for an
// account that is not a listed website.
func findWebsite(ctx context.Context, o Options, id string) (Website, hostaccounts.Account, error) {
	if !websiteAccountID.MatchString(id) {
		return Website{}, hostaccounts.Account{}, huma.Error404NotFound(websiteNotFound)
	}
	if o.Accounts == nil || o.Wizard == nil {
		return Website{}, hostaccounts.Account{}, huma.Error503ServiceUnavailable(websitesNotSetUp, websitesNotSetUpNote)
	}
	accounts, err := o.Accounts.List(ctx)
	if err != nil {
		return Website{}, hostaccounts.Account{}, websitesListFailed(err)
	}
	jobs := o.Wizard.Succeeded()
	for _, j := range jobs {
		if j.Result.AccountID != id {
			continue
		}
		for _, a := range accounts {
			if a.ID == id {
				one := []Website{website(a, j, o.Certificates)}
				own, _ := ownRecords(o)
				addOwnCertificate(&one[0], a, own[id])
				addCopies(ctx, jobs, accounts, one)
				site := one[0]
				site.Suspension = websiteSuspension(ctx, o, site)
				planList, unread := savedPlans(o)
				site.Plan, site.PlanUnknown = websitePlanOf(ctx, planList, a), planUnknown(ctx, unread, a)
				// A change to this website is recorded with its domain as it
				// is now, so the Activity page still names it after the
				// website is deleted (activity.go).
				noteActivityID(ctx, "domain", site.Domain)
				return site, a, nil
			}
		}
		if j.DeleteRevision > 0 {
			noteActivityID(ctx, "domain", j.Domain)
			return partlyDeletedWebsite(j, o.Certificates), hostaccounts.Account{}, nil
		}
		break
	}
	return Website{}, hostaccounts.Account{}, huma.Error404NotFound(websiteNotFound)
}

// partlyDeletedWebsite is a site whose delete removed its hosting account
// but not yet its database: the job is all that is left to describe it,
// with what this server does about certificates.
func partlyDeletedWebsite(j wizard.Job, certs SiteCertificates) Website {
	return Website{
		AccountID: j.Result.AccountID, Username: j.Username, Domain: j.Domain, Kind: siteKind(j), App: websiteApp(j), State: partlyDeleted,
		WordPressVersion: j.Result.WordPressVersion, URL: j.Result.URL, AdminURL: j.Result.AdminURL, CreatedAt: j.CreatedAt, Revision: j.DeleteRevision,
		Aliases: []WebsiteDomain{}, CertificatesSetUp: certs != nil,
	}
}

// websiteMove is where the move that made the website is, read from its
// job, or nil for a website the move did not make (New website made it) or
// whose job has no move record. The job is the one the list names the
// website by, so it is "succeeded" with its copy done (migrate.go saves
// that before it compares the copy and removes the key). The order is the
// Move page's (move-history.ts moveLine): a comparison that runs, the move
// again or the move's own, says comparing; a step that still runs, or the
// key step not yet ended, says finishing (move-queue.ts holdsSlot); then
// the gate, which ReadyMigration sets to ready, v1's Cutover. A panel
// restart closes a comparison and a last step it cut short (job.go
// closedAfterRestart), so neither reads as running after one.
func websiteMove(j wizard.Job) *WebsiteMove {
	m := j.Migration
	if j.Kind != wizard.KindMigration || m == nil {
		return nil
	}
	running := func(name string) bool {
		for _, s := range j.Steps {
			if (name == "" || s.Name == name) && s.State == wizard.StepRunning {
				return true
			}
		}
		return false
	}
	keyOpen := false
	for _, s := range j.Steps {
		if s.Name == wizard.StepKey {
			keyOpen = s.State != wizard.StepDone && s.State != wizard.StepFailed
		}
	}
	state := "copied"
	switch {
	case m.Verify != nil && m.Verify.Running, running(wizard.StepVerify):
		state = "comparing"
	case running(""), keyOpen:
		state = "finishing"
	case m.Gate == wizard.GateReady:
		state = "ready"
	}
	return &WebsiteMove{JobID: j.ID, State: state, Gate: m.Gate}
}

func website(a hostaccounts.Account, j wizard.Job, certs SiteCertificates) Website {
	https := websiteHTTPS(a, certs)
	site := Website{
		AccountID: a.ID, Username: a.Username, Domain: a.Domain, Kind: siteKind(j), App: websiteApp(j), State: a.State, HTTPS: https, AlwaysHTTPS: !a.PlainHTTP,
		PHPVersion: a.Web.PHPVersion, WordPressVersion: j.Result.WordPressVersion, URL: j.Result.URL, AdminURL: j.Result.AdminURL, CreatedAt: j.CreatedAt, Revision: a.Revision,
		SiteFolderChanged: a.SiteFolderChanged, Limits: websiteLimits(a.Limits), CertificatesSetUp: certs != nil,
	}
	site.Aliases, site.RedirectCount = websiteAliases(a, certs)
	return site
}

// websiteLimits is nil when the account service reports no limits (a
// broker before limits), so the page says so rather than show zeros.
func websiteLimits(l hostaccounts.AccountLimits) *WebsiteLimits {
	if l == (hostaccounts.AccountLimits{}) {
		return nil
	}
	return &WebsiteLimits{Processes: l.Processes, MemoryMiB: l.MemoryMiB, CPUPercent: l.CPUPercent, IOMiBPerSecond: l.IOMiBPerSecond, IOPS: l.IOPS}
}

// serverBusy says that the Panel helper was at other work until the request's
// time was over: nothing is wrong and nothing was changed.
func serverBusy(err error) error {
	return huma.Error503ServiceUnavailable(websiteServerBusy, errors.New("account service: "+err.Error()))
}

// websitesListFailed tells a broker that refuses to list (it waits for a
// check) from one that did not answer, so the admin looks in the right place.
// The detail says it in plain words for both readers; the broker and where
// to look go under Technical details.
func websitesListFailed(err error) error {
	if errors.Is(err, hostaccounts.ErrBusy) {
		return serverBusy(err)
	}
	if errors.Is(err, hostaccounts.ErrRecovery) {
		return huma.Error503ServiceUnavailable(websitesListRecovery, errors.New("account service: "+err.Error()+"; it refuses to list until it is checked: check its log (journalctl -u sifruno-broker), put it right, then reload"))
	}
	return huma.Error503ServiceUnavailable(websitesNoBroker, errors.New("account service: "+err.Error()))
}

// keepSuspension records the suspension the state action just made, or
// forgets it after a resume. It runs only after the account service changed
// the state, so it never undoes that: a note it cannot keep is logged, and
// when the admin gave a reason the answer carries a warning that says the
// website is suspended and what its customer sees. given is the cleaned
// reason, or nil when the body had none; wasSuspended: the site was
// suspended before (a suspend applied again).
func keepSuspension(ctx context.Context, o Options, site Website, wasSuspended bool, given *string) string {
	store := o.SuspendNotes
	if store == nil {
		return ""
	}
	if site.State != "suspended" {
		if err := store.Remove(site.AccountID); err != nil {
			log.Printf("suspension reasons: %s was resumed but its reason could not be removed (a later read removes it): %v", site.AccountID, err)
		}
		return ""
	}
	before, had, err := store.Get(site.AccountID)
	if err != nil {
		log.Printf("suspension reasons: %s was suspended but its reason could not be read: %v", site.AccountID, err)
		if given != nil {
			return websiteReasonNotKept(false)
		}
		return ""
	}
	note := suspendnote.Note{SuspendedAt: time.Now(), By: siteActor(ctx), Revision: site.Revision}
	if had && wasSuspended {
		// Still the same suspension: since when stays.
		note.SuspendedAt = before.SuspendedAt
		note.Reason = before.Reason
		if given == nil {
			note.By = before.By
		}
	}
	if given != nil {
		note.Reason = *given
	}
	if err := store.Put(site.AccountID, note); err != nil {
		log.Printf("suspension reasons: %s was suspended but its reason could not be kept: %v", site.AccountID, err)
		if given != nil {
			return websiteReasonNotKept(had && wasSuspended && before.Reason != "")
		}
	}
	return ""
}

// websiteMailboxesPending is the warning of a state change that the
// website's mailboxes do not follow yet, by the state it has now.
var websiteMailboxesPending = map[string]string{
	"suspended": "The website is suspended, but the mail server did not answer, so its mailboxes may still sign in and send email. The server tries again every minute until they cannot. If email keeps going out, check on the server that the mail server runs: systemctl status stalwart.",
	"active":    "The website is live again, but the mail server did not answer, so its mailboxes may still be locked. The server tries again every minute until they open. If they stay locked, check on the server that the mail server runs: systemctl status stalwart.",
}

// websiteReasonNotKept is the warning of a suspension whose reason could
// not be kept: the website is suspended either way.
func websiteReasonNotKept(oldReasonShown bool) string {
	sees := "so its customer sees no reason"
	if oldReasonShown {
		sees = "so its customer still sees the reason given before"
	}
	return "The website is suspended, but the panel could not keep the reason you gave, " + sees + ". Use Change the reason to try again; if that fails too, check that this server has free disk space (Server health, Storage) and check the Sifruno service log (journalctl -u sifruno)."
}

// websiteSuspension is the site's kept suspension, or nil: no store, no
// note, the site is not suspended, or the store could not be read.
func websiteSuspension(ctx context.Context, o Options, site Website) *WebsiteSuspension {
	if o.SuspendNotes == nil {
		return nil
	}
	n, ok, err := o.SuspendNotes.Get(site.AccountID)
	if err != nil {
		log.Printf("suspension reasons: %v", err)
		return nil
	}
	if !ok {
		return nil
	}
	return suspensionFrom(ctx, o, site, n)
}

// suspensionFrom shows a note only while the site is still suspended. A
// site found live at a newer revision than its note was resumed since,
// wherever that happened, so its note goes: a later suspension must not
// show an old reason. A read that saw an older revision leaves it alone.
// Only an admin's own session learns who suspended it.
func suspensionFrom(ctx context.Context, o Options, site Website, n suspendnote.Note) *WebsiteSuspension {
	if site.State == "active" && site.Revision > n.Revision {
		if err := o.SuspendNotes.RemoveIf(site.AccountID, n); err != nil {
			log.Printf("suspension reasons: %s is live again but its reason could not be removed: %v", site.AccountID, err)
		}
		return nil
	}
	if site.State != "suspended" || site.Revision < n.Revision {
		return nil
	}
	out := &WebsiteSuspension{Reason: n.Reason, SuspendedAt: n.SuspendedAt.UTC().Format(time.RFC3339)}
	if mayNameOthers(ctx) {
		out.SuspendedBy = n.By
	}
	return out
}

// forgetSuspension removes a deleted website's note. The delete already
// happened; a note left behind is never shown, since no website has its id.
func forgetSuspension(o Options, accountID string) {
	if o.SuspendNotes == nil {
		return
	}
	if err := o.SuspendNotes.Remove(accountID); err != nil {
		log.Printf("suspension reasons: website %s was deleted but its reason could not be removed: %v", accountID, err)
	}
}
