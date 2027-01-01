package olsweb

import (
	"errors"
	"strings"
)

// Fixed host layout. These are constants rather than inputs so that no spec
// can point OpenLiteSpeed at another server root, home tree or key store.
const (
	// ServerRoot is the install root of the LiteSpeed repository packages.
	ServerRoot = "/usr/local/lsws"
	// HomeRoot holds one home per account; a document root must lie inside
	// HomeRoot/<username>/.
	HomeRoot = "/home"
	// TLSRoot holds listener certificates directly and one directory per site
	// (TLSRoot/<site name>/) for that site's certificate and key.
	TLSRoot = "/etc/sifruno/tls"
	// ACMEChallengeDir holds the HTTP-01 challenge files for every site. It
	// is outside every home, so no tenant can write or link into it. Every
	// vhost maps /.well-known/acme-challenge/ to it; tokens are random, so
	// one directory serves all sites.
	ACMEChallengeDir = "/var/lib/sifruno-acme"
	// SuspendedDocRoot is the vhRoot and docRoot of every suspended site: an
	// empty directory owned by root, outside every home, which the root
	// broker makes. A suspended vhost names no path its tenant controls, so
	// the tenant cannot make its config test fail and keep the site serving.
	SuspendedDocRoot = "/var/lib/sifruno-suspended"
	// NamePrefix starts every virtual host, listener and external app name
	// Sifruno emits, so they never collide with the administrator's own.
	NamePrefix = "sifruno-"
	// ServerConfigPath is the server-level fragment, relative to ServerRoot.
	// httpd_config.conf includes it with one line.
	ServerConfigPath = "conf/sifruno.conf"
	// LogRoot holds one directory of access and error logs per site. It is
	// root-owned and outside every home so a tenant cannot plant a symlink
	// where the server opens its log files.
	LogRoot = ServerRoot + "/logs/sifruno"
	// CacheRoot holds each active site's LSCache store,
	// CacheRoot/NamePrefix+NAME, outside every home. The installer makes it,
	// root's own and 0711, so the server user can reach a store by name but
	// not list them. OpenLiteSpeed creates a store as root when it loads the
	// config and gives only that directory to the server user (2770); it
	// never changes CacheRoot, as it does its own cachedata at every start.
	// So only root can put a link in place of a store's name, and the root
	// broker removes a deleted site's store under it.
	CacheRoot = "/var/lib/sifruno-lscache"
	// PanelChallengeName names the vhost that serves the panel's own host
	// names (Server.ChallengeHosts) on the plain listener: NamePrefix +
	// PanelChallengeName. No site may take this name.
	PanelChallengeName = "panel"
	// WebmailVhost names webmail's virtual host (Server.WebmailHost). The
	// installer writes it, with its own PHP, user and certificate, in
	// WebmailConfigPath; what is rendered here only maps a name to it. Its
	// name lacks NamePrefix, so no render takes it for a site's.
	WebmailVhost = "sifruno_webmail"
	// WebmailConfigPath is the installer's fragment with WebmailVhost,
	// relative to ServerRoot. httpd_config.conf must include it wherever
	// WebmailHost is set: a map line to a vhost that is not there fails the
	// config test.
	WebmailConfigPath = "conf/sifruno-webmail.conf"
)

// Bounds. OpenLiteSpeed aborts a whole file at a line of 8192 bytes or more,
// so the domain count and path lengths keep every rendered line far below it.
const (
	MaxSites          = 500
	MaxListeners      = 8
	MaxDomainsPerSite = 16
	MaxPathBytes      = 200
	maxLineBytes      = 8191
	// MaxRedirectsPerSite bounds a site's redirects, domain and path ones
	// together; MaxRedirectPathBytes and MaxRedirectTargetBytes bound each.
	MaxRedirectsPerSite    = 100
	MaxRedirectPathBytes   = 128
	MaxRedirectTargetBytes = 256
)

// Defaults applied when a limit is zero in the spec.
const (
	DefaultPHPChildren = 10
	DefaultMemoryMiB   = 2047
	DefaultProcesses   = 1000
	// DefaultHTTPDWorkers is assumed when the spec does not state the server's
	// httpdWorkers. OpenLiteSpeed defaults it to the CPU count capped at 8, and
	// the process-limit floor below scales with it, so 8 is the safe guess.
	DefaultHTTPDWorkers = 8
)

// Server is everything Sifruno renders for one OpenLiteSpeed host.
type Server struct {
	// HTTPDWorkers must match httpdWorkers in httpd_config.conf when set; 0
	// assumes DefaultHTTPDWorkers. It is used only to check process limits.
	HTTPDWorkers int        `json:"httpd_workers,omitempty"`
	Listeners    []Listener `json:"listeners"`
	Sites        []Site     `json:"sites"`
	// ChallengeHosts are the panel's own host names. The plain listeners
	// map them to one vhost (PanelChallengeName) that serves
	// ACMEChallengeDir at /.well-known/acme-challenge/ and refuses
	// everything else with 403, so the panel can get its certificate over
	// HTTP-01 for a name no website has. A name a site already serves, or
	// its www. form, stays with the site, whose vhost serves the same
	// folder; with none left no such vhost is rendered.
	ChallengeHosts []string `json:"challenge_hosts,omitempty"`
	// ChallengeUser and ChallengeGroup are the user and group the
	// challenge-only vhost names, required with ChallengeHosts: the web
	// server's own, as the vhost runs nothing. Without them OpenLiteSpeed
	// 1.9.4's config test warns that its root-owned vhRoot's owner is below
	// the minimum UID, and the broker refuses a config with a warning for a
	// vhost it wrote.
	ChallengeUser  string `json:"challenge_user,omitempty"`
	ChallengeGroup string `json:"challenge_group,omitempty"`
	// WebmailHost is the mail server's own name, or "". Every listener,
	// plain and secure, maps it to WebmailVhost, which shows the mail
	// server's certificate, sends plain http to https and serves the ACME
	// challenge folder itself; so the name leaves ChallengeHosts, and the
	// secure listener is rendered for it even with no secured site. A name a
	// site already serves, or its www. form, stays with the site.
	WebmailHost string `json:"webmail_host,omitempty"`
	// WAF turns the web application firewall on for the server (waf.go);
	// nil leaves it off and renders no site's WAF settings.
	WAF *WAF `json:"waf,omitempty"`
}

// Listener is one Sifruno-owned listener. Plain listeners map every site; a
// secure listener maps the sites that have their own certificate, and those
// that ask for the listener's own self-signed one (Site.ListenerTLS), so no
// site is served under another site's certificate. A secure listener is
// rendered only while at least one site is mapped on it: with none it would
// serve no site.
type Listener struct {
	Name string `json:"name"`
	// Address is "*" for all interfaces or a literal IPv4/IPv6 address.
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Secure   bool   `json:"secure,omitempty"`
	CertFile string `json:"cert_file,omitempty"`
	KeyFile  string `json:"key_file,omitempty"`
}

// Site is one virtual host with its own Linux user and lsphp process group.
type Site struct {
	// Name is the stable site id; rendered names, socket and log paths derive
	// from it.
	Name     string `json:"name"`
	Username string `json:"username"`
	// Group must equal Username: every account has a private group.
	Group string `json:"group"`
	// Domains are served by this site; the first is the primary name.
	Domains    []string `json:"domains"`
	DocRoot    string   `json:"doc_root"`
	PHPVersion string   `json:"php_version"`
	Suspended  bool     `json:"suspended,omitempty"`
	// App answers for the site in place of DocRoot and PHP (app.go); nil
	// serves DocRoot.
	App       *App      `json:"app,omitempty"`
	Limits    Limits    `json:"limits"`
	Isolation Isolation `json:"isolation"`
	TLS       TLS       `json:"tls"`
	// ListenerTLS maps all of the site's domains on the secure listeners
	// without a certificate of its own, so OpenLiteSpeed answers https for
	// them with the listener's self-signed certificate, which browsers warn
	// about. It is for a site that has no certificate yet and must answer
	// https all the same (a moved site before its DNS changes). Only for a
	// site with an empty TLS.
	ListenerTLS bool `json:"listener_tls,omitempty"`
	// Redirects are rendered as the vhost's own rewrite rules, after the
	// deny rules, for an active site only: a suspended site refuses every
	// request and redirects none.
	Redirects []Redirect `json:"redirects,omitempty"`
	// AlwaysHTTPS sends plain http requests for each domain the certificate
	// covers (TLS.Domains) to the same address on https with a 301, after
	// the site's own redirects. ACME challenges are still served over http,
	// so the certificate can renew, and a domain the certificate does not
	// cover is served over http as before. It needs the site's own
	// certificate; a suspended site redirects nothing.
	AlwaysHTTPS bool `json:"always_https,omitempty"`
	// Folders are the site's protected folders (access.go), sorted by path,
	// rendered for an active site only: a suspended site refuses every
	// request anyway.
	Folders []Folder `json:"folders,omitempty"`
	// Protected are the folders a person protected with a password in the
	// panel (protect.go), sorted by path, rendered for an active site that
	// serves its files: nothing of public_html is reached through an app.
	Protected []ProtectedFolder `json:"protected,omitempty"`
	// Blocked are the IPv4 networks that get 403 on the whole site, sorted,
	// for an app's site too.
	Blocked []string `json:"blocked,omitempty"`
	// HtaccessRedirects and ErrorPages are the redirect and ErrorDocument
	// lines a migration converted from the site's root .htaccess (moved.go),
	// rendered for an active site only: the redirects in the file's order
	// after the site's own redirects and the https rule, the error pages
	// sorted by status.
	HtaccessRedirects []HtaccessRedirect `json:"htaccess_redirects,omitempty"`
	ErrorPages        []ErrorPage        `json:"error_pages,omitempty"`
	// PHPSettings are the PHP settings a migration carried (phpini.go):
	// php_value and php_flag lines, and php_admin_value and php_admin_flag
	// lines for the ones the old server locked. Sorted by name, rendered as
	// the vhost's phpIniOverride for an active site only: a suspended site
	// runs no PHP.
	PHPSettings []PHPSetting `json:"php_settings,omitempty"`
	// PHPFolders are the PHP settings a migration carried for single
	// folders below the document root (phpfolders.go), sorted by path,
	// rendered as one context each for an active site only, and only for
	// a folder the broker found there.
	PHPFolders []PHPFolder `json:"php_folders,omitempty"`
	// WAF is the website's firewall settings (waf.go), rendered only while
	// Server.WAF is set, and not for a suspended site.
	WAF SiteWAF `json:"waf,omitzero"`
}

// Redirect answers requests with a 301 or 302 to Target. Exactly one of
// Domain and Path is set.
type Redirect struct {
	// Domain sends every request for that one of the site's domains to
	// Target, which is then a scheme and host only; the request's path and
	// query are kept. ACME challenges for the domain are still served, so its
	// certificate can renew.
	Domain string `json:"domain,omitempty"`
	// Path sends requests for exactly this path, on every domain of the
	// site, to Target. A path without a trailing slash also matches with one.
	Path   string `json:"path,omitempty"`
	Target string `json:"target"`
	Status int    `json:"status"`
}

// Limits are applied to the site's lsphp process group as rlimits and LSAPI
// children. Zero selects the default.
type Limits struct {
	// MemoryMiB becomes RLIMIT_AS (address space) for each lsphp process.
	MemoryMiB int `json:"memory_mib,omitempty"`
	// Processes becomes RLIMIT_NPROC, which the kernel counts across all of
	// the user's processes, not only PHP.
	Processes   int `json:"processes,omitempty"`
	PHPChildren int `json:"php_children,omitempty"`
}

// Isolation selects OpenLiteSpeed's process containment for the site's PHP.
type Isolation struct {
	// Namespace starts lsphp in OpenLiteSpeed's namespace container. It takes
	// effect only when httpd_config.conf sets namespace to 1 or 2.
	Namespace bool `json:"namespace,omitempty"`
	// CGroups starts lsphp in the user's cgroup. It takes effect only when the
	// server-level cgroups setting in CGIRLimit is 1 or 2.
	CGroups bool `json:"cgroups,omitempty"`
}

// TLS names the site's own certificate. Both files are empty or both are set.
type TLS struct {
	CertFile string `json:"cert_file,omitempty"`
	KeyFile  string `json:"key_file,omitempty"`
	// Domains are the site's domains the certificate covers; the secure
	// listener maps only these, so a domain it does not cover is not served
	// under it. Empty: it covers all of them.
	Domains []string `json:"domains,omitempty"`
}

// ErrInvalid is wrapped by every validation error.
var ErrInvalid = errors.New("invalid olsweb input")

// FieldError names the spec field that was refused, using the JSON names, for
// example "sites[1].doc_root".
type FieldError struct {
	Field  string
	Reason string
}

func (e *FieldError) Error() string { return "olsweb: " + e.Field + ": " + e.Reason }

// Unwrap lets callers test errors.Is(err, ErrInvalid).
func (e *FieldError) Unwrap() error { return ErrInvalid }

// PHPVersions are the PHP versions a site can run, oldest first: those the
// LiteSpeed repository the installer adds offers for AlmaLinux 9 as lsphpXY
// with the packages a WordPress site needs (docs/migration-design.md, PHP
// versions). 7.4 and 8.0 are for sites moved here that still need them.
var PHPVersions = []string{"7.4", "8.0", "8.1", "8.2", "8.3", "8.4"}

// phpBinaries maps each accepted PHP version to the lsphp binary installed by
// the LiteSpeed repository package lsphpXY.
var phpBinaries = func() map[string]string {
	m := make(map[string]string, len(PHPVersions))
	for _, v := range PHPVersions {
		m[v] = PHPBinary(v)
	}
	return m
}()

// PHPBinary is the lsphp binary of a PHP version ("8.3"): the one the
// package lsphpXY installs.
func PHPBinary(version string) string {
	return ServerRoot + "/lsphp" + strings.ReplaceAll(version, ".", "") + "/bin/lsphp"
}

// reservedUsernames are system and service accounts that a site must never
// run as. The OpenLiteSpeed WebAdmin itself refuses root and lsadm as an
// external app user, and root, sudo, wheel, shadow and lsadm as its group.
var reservedUsernames = map[string]bool{
	"root": true, "lsadm": true, "nobody": true, "nogroup": true, "daemon": true,
	"bin": true, "sys": true, "sync": true, "games": true, "man": true, "lp": true,
	"mail": true, "news": true, "uucp": true, "proxy": true, "www_data": true,
	"backup": true, "list": true, "irc": true, "gnats": true,
	"systemd_network": true, "systemd_resolve": true, "dbus": true,
	"polkitd": true, "sshd": true, "apache": true, "nginx": true, "mysql": true,
	"postgres": true, "ftp": true, "operator": true, "sifruno": true,
	"sifpanel": true, "sudo": true, "wheel": true, "shadow": true, "adm": true,
	"disk": true, "docker": true, "lxd": true, "systemd_journal": true,
}
