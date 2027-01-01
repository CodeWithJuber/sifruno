package hostaccounts

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"time"

	"sifruno/internal/olsweb"
)

// The web operation puts an account's website live on OpenLiteSpeed: the web
// server may read the home, the home gets a disk quota, and the account's
// vhost joins the rendered OpenLiteSpeed config, which is tested before a
// graceful reload. It runs only when the broker was started with WebOptions;
// without them it needs none of the web tools and refuses the operation.

// WebOptions turns on the web operation.
type WebOptions struct {
	// ServerUser is the user OpenLiteSpeed's workers run as, which reads
	// static files from public_html: the `workerUser` setting in
	// httpd_config.conf (from 1.9.6), or `user` where there is none.
	ServerUser string
	// PanelHosts are the panel's own host names (DNS names only, lower
	// case, each once counting its www. form). Port 80 serves them for the
	// panel's certificate challenges only (olsweb.Server.ChallengeHosts).
	PanelHosts []string
	// WebmailHost is the mail server's own name when webmail runs there, or
	// "" (olsweb.Server.WebmailHost).
	WebmailHost string
	// Containers lets an admin set up an app in a container on a website:
	// the installer's --containers. Without it those there are go on, and can
	// be stopped and removed.
	Containers bool
	// Firewall offers the web application firewall: the installer's --waf,
	// which put OpenLiteSpeed's ModSecurity module and the rule set on the
	// server. It stays off until an admin turns it on.
	Firewall bool
}

// ValidPanelHosts reports whether hosts may be WebOptions.PanelHosts: at
// most olsweb.MaxDomainsPerSite lowercase DNS names, none twice counting
// its www. form.
func ValidPanelHosts(hosts []string) bool {
	return olsweb.ValidateChallengeHosts(hosts) == nil
}

// WebInput asks for an account's site to be live with these settings.
// Applying the same settings again repairs drift (ACL, quota or config).
type WebInput struct {
	PHPVersion       string `json:"php_version"`
	QuotaMiB         int    `json:"quota_mib"`
	ExpectedRevision uint64 `json:"expected_revision"`
	Reason           string `json:"reason"`
}

// WebState is what is applied now; empty PHPVersion means no live site.
type WebState struct {
	PHPVersion string `json:"php_version,omitempty"`
	QuotaMiB   int    `json:"quota_mib,omitempty"`
}

type WebResult struct {
	Account Account  `json:"account"`
	Web     WebState `json:"web"`
}

// WebService is implemented by the store and the client.
type WebService interface {
	SetWeb(context.Context, string, WebInput, string) (WebResult, error)
}

const (
	minQuotaMiB = 64
	maxQuotaMiB = 1 << 20 // 1 TiB
)

// A site runs a version of olsweb.PHPVersions; the digest pattern names
// the same list.
var webDigestPattern = regexp.MustCompile(`^php=(7\.4|8\.[0-4]);quota=[1-9][0-9]{1,6}$`)

func (w WebState) enabled() bool { return w.PHPVersion != "" }

func validWebState(w WebState) bool {
	return slices.Contains(olsweb.PHPVersions, w.PHPVersion) && w.QuotaMiB >= minQuotaMiB && w.QuotaMiB <= maxQuotaMiB
}

// webDigest is the journal target for a web operation.
func webDigest(w WebState) string { return fmt.Sprintf("php=%s;quota=%d", w.PHPVersion, w.QuotaMiB) }

// sitePHPChildren is the LSAPI children of every site's lsphp app.
const sitePHPChildren = 4

// siteName is the vhost name: the account ID, which is unique and fits
// OpenLiteSpeed's name rules (usernames may hold underscores; names may not).
func siteName(id string) string { return "u" + id[:31] }

// servedWeb is the web state webSites renders for a record, and whether it
// lists the site at all: live, and not being deleted. A web change in
// flight counts as done.
func servedWeb(r record) (WebState, bool) {
	w := r.Web
	if r.Pending != nil && r.Pending.Action == "web" {
		w = r.WebNext
	}
	return w, w.enabled() && (r.Pending == nil || r.Pending.Action != "delete")
}

// httpsUntil is the Unix second at which the record's "Always use HTTPS"
// stops: its certificate's NotAfter. Zero when it has none in the config:
// no certificate is installed, or the owner turned it off. A certificate or
// switch change in flight counts as done.
func httpsUntil(r record) int64 {
	certificate := r.TLS
	if r.Pending != nil && r.Pending.Action == "certificate" {
		certificate = r.TLSNext
	}
	plainHTTP := r.Account.PlainHTTP
	if r.Pending != nil && r.Pending.Action == "https" {
		plainHTTP = r.Pending.Target == "off"
	}
	if !certificate.installed() || plainHTTP {
		return 0
	}
	return certificate.NotAfter
}

// webSites lists every live site as OpenLiteSpeed should serve it, sorted by
// name, without the account named by except (used while removing a site).
// Settings in flight are used for the account they belong to, so a recovery
// renders the same config as the interrupted write. A site with a
// certificate gets its files in olsweb.TLSRoot/<site name>/, and plain
// http for the domains it covers is redirected to https while it is valid,
// unless the account's PlainHTTP says otherwise. A site without
// one whose record says TemporaryHTTPS answers https with the listener's
// self-signed certificate, and is never redirected. A suspended
// account's site stays in the list marked suspended, so OpenLiteSpeed
// refuses every request for it; a state change in flight counts as done.
// access holds what the last check of each site's .htaccess files found
// (access.go): the store's own, or nil where only the list's names matter.
func webSites(items []record, except string, access map[string]siteAccess) []olsweb.Site {
	sites := []olsweb.Site{}
	for _, r := range items {
		if r.Account.ID == except {
			continue
		}
		w, served := servedWeb(r)
		if !served {
			continue
		}
		certificate := r.TLS
		if r.Pending != nil && r.Pending.Action == "certificate" {
			certificate = r.TLSNext
		}
		state := r.Account.State
		if r.Pending != nil && r.Pending.Action == "state" {
			state = r.Pending.Target
		}
		limits := recordLimits(r)
		// The account's own domain first, then its aliases; a domains
		// change in flight counts as done. olsweb renders the redirects for
		// an active site only.
		extra := recordSiteDomains(r)
		// The migration's converted .htaccess rules: folders, and the
		// root .htaccess's redirects, error pages and PHP settings.
		protection := recordProtection(r)
		// The PHP settings set from the site's page go over the move's,
		// each by name; a lock the move carried stays (mergePHPSettings).
		// A php_settings change in flight counts as done.
		php := mergePHPSettings(protection.PHPSettings, recordPanelPHP(r))
		// Then the access rules the last check found in the site's
		// .htaccess files, while it uses the public_html they came from
		// (access.go).
		folders := protection.Folders
		// The folders and addresses set from the site's page; a protection
		// change in flight counts as done (protection.go).
		own := recordOwnProtection(r)
		protected, _ := own.render(siteName(r.Account.ID))
		if checked, ok := access[r.Account.ID]; ok && checked.Public == r.Ownership.Public {
			folders, _, _ = accessFolders(siteName(r.Account.ID), folders, checked.Rules, len(protected))
		}
		site := olsweb.Site{
			Name:              siteName(r.Account.ID),
			Username:          r.Account.Username,
			Group:             r.Account.Username,
			Domains:           append([]string{r.Account.Domain}, extra.Aliases...),
			Redirects:         olswebRedirects(extra.Redirects),
			Folders:           folders,
			Protected:         protected,
			Blocked:           own.blocked(),
			HtaccessRedirects: protection.Redirects,
			ErrorPages:        protection.ErrorPages,
			PHPSettings:       sitePHP(php, limits.MemoryMiB),
			PHPFolders:        sitePHPFolders(protection.PHPFolders, limits.MemoryMiB),
			DocRoot:           r.Account.PublicHTML,
			PHPVersion:        w.PHPVersion,
			Suspended:         state == "suspended",
			// The account's limits for its lsphp app: memory as each
			// process's RLIMIT_AS, processes as RLIMIT_NPROC, raised to the
			// floor OpenLiteSpeed keeps for these children (it would raise a
			// lower number itself). OpenLiteSpeed 1.9.4 sets these rlimits on
			// the path without its namespace container; in the container's
			// path (ns.c) it sets none. The account-wide bound comes from
			// cgroups: with them on, lscgid puts lsphp in
			// user-<uid>.slice/litespeed-exec.scope (cgroup_v2 in lscgid.cpp),
			// under the slice's TasksMax, MemoryMax and CPUQuota.
			Limits:    olsweb.Limits{PHPChildren: sitePHPChildren, MemoryMiB: limits.MemoryMiB, Processes: max(limits.Processes, olsweb.ProcessFloor(sitePHPChildren, 0))},
			Isolation: olsweb.Isolation{Namespace: true, CGroups: true},
		}
		if certificate.installed() {
			// The HTTPS listener maps only the domains the certificate
			// names, so an alias it does not cover (its DNS may not point
			// here yet, or it was added since) is served over http only.
			site.TLS = siteTLS(site.Name)
			site.TLS.Domains = coveredDomains(certificate, site.Domains, r.Account.Domain)
			// "Always use HTTPS": plain http for those domains goes to
			// https while the certificate is valid, unless the owner
			// turned it off. One past its NotAfter is not in force, so the
			// next render after it expires serves plain http again; the
			// broker renders at that second (https_expiry.go).
			site.AlwaysHTTPS = time.Now().Unix() < httpsUntil(r)
		} else {
			// Until a certificate is installed (temporary_https.go).
			site.ListenerTLS = r.TemporaryHTTPS
		}
		sites = append(sites, site)
	}
	sort.Slice(sites, func(i, j int) bool { return sites[i].Name < sites[j].Name })
	return sites
}

// webServer is the whole OpenLiteSpeed fragment the broker owns: plain HTTP
// on port 80 for every site, and HTTPS on 443 for the sites with their own
// certificate and those with temporary https. olsweb leaves the HTTPS
// listener out while there is neither.
func webServer(sites []olsweb.Site) olsweb.Server {
	return olsweb.Server{Listeners: []olsweb.Listener{
		{Name: "http", Address: "*", Port: 80},
		{Name: "https", Address: "*", Port: 443, Secure: true, CertFile: olsweb.TLSRoot + "/" + listenerCertFile, KeyFile: olsweb.TLSRoot + "/" + listenerKeyFile},
	}, Sites: sites}
}

// anyCertificate reports whether a site list renders the HTTPS listener (as
// webmail does without one), which needs the listener's own certificate on disk: a site has its own
// certificate, or temporary https.
func anyCertificate(sites []olsweb.Site) bool {
	for _, s := range sites {
		if s.TLS.CertFile != "" || s.ListenerTLS {
			return true
		}
	}
	return false
}
