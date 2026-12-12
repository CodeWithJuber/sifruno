package sitesource

import (
	"cmp"
	"fmt"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"sifruno/internal/cpsource"
	"sifruno/internal/htaccess"
	"sifruno/internal/sitemodel"
)

// ServerSite is one website another Linux server's web server serves, as
// its virtual host (Apache) or server block (nginx) names it.
type ServerSite struct {
	Domain  string
	Aliases []string
	// WWW says the block names www.<Domain> too.
	WWW bool
	// Server is "apache", "nginx" or "openlitespeed"; Where is the file
	// and line of the block ("/etc/nginx/conf.d/shop.conf line 1").
	Server  string
	Where   string
	DocRoot string
	// PHPSource is "phpX.Y-fpm" once something names the version, or
	// "lsphpXY" for an OpenLiteSpeed site's LSPHP; PHPPass is the handler
	// or fastcgi_pass as written, for the pool, or OpenLiteSpeed's script
	// handler ("lsapi:NAME").
	PHPSource string
	PHPPass   string
	// ModPHP is where the old server's own Apache configuration hands an
	// Apache site's PHP files to mod_php ("FILE line N",
	// ApacheSite.ModPHP): its PHP was mod_php, so it has no PHP-FPM pool
	// (ResolvePHP).
	ModPHP string
	// modPHP is the PHP version whose module the old server's Apache
	// lists, when its PHP ran in mod_php (ModPHP, or PHPValue.ModPHP:
	// ApacheSite.modPHP, which ApacheMain.Inherit sets for both).
	modPHP int
	// mods is the old server's list of loaded modules (httpd -M) as an
	// Apache site's PHP lines were judged by it: HtaccessFolderPHP judges
	// the <IfModule> sections of its folders' .htaccess PHP lines by it.
	mods ApacheModules
	// modPHPWhy says why neither the package that installed mod_php's
	// library nor the version PHP built into it gave the site's PHP
	// version, once ModPHPPackage looked (modPHPVersion's note).
	modPHPWhy string
	TLS       *TLSFiles
	// PHPValue is what the fastcgi_param PHP_VALUE and PHP_ADMIN_VALUE
	// nginx hands the site's PHP set together (Conversion.PHPValue):
	// PHP_ADMIN_VALUE's settings are locked (Admin) and laid over
	// PHP_VALUE's, as PHP-FPM applies them. An Apache site's is what its
	// virtual host's php_* lines set (ApacheSite.PHPValue).
	PHPValue htaccess.PHPINI
	// FolderPHP are the PHP lines an Apache site's virtual host gave one
	// folder below its document root (ApacheSite.FolderPHP), which
	// ModPHPFolders merges into what the move carries for each folder.
	FolderPHP []htaccess.FolderPHPLine
	// Pool names the PHP-FPM pool that serves the site ("FILE [NAME]"),
	// and PoolPHP is what its php_value, php_flag, php_admin_value and
	// php_admin_flag lines set (htaccess.FPMPoolSettings): ResolvePHP finds
	// them. A site whose pool is not known has none. An OpenLiteSpeed
	// site has no pool, and PoolPHP is what its virtual host's
	// phpIniOverride lines set (htaccess.OLSPHPSettings).
	Pool    string
	PoolPHP htaccess.PoolPHP
	// PHPFolders are the PHP settings the old server's own configuration
	// gave single folders below the document root, in path order: an
	// OpenLiteSpeed site's contexts that only set PHP
	// (OLSSite.PHPFolders). PHPFolderWarnings name the files such a
	// folder's lines came from that were not read.
	PHPFolders        []htaccess.FolderPHP
	PHPFolderWarnings []htaccess.FileWarning
	// Htaccess holds an nginx site's converted rules as the .htaccess
	// files OpenLiteSpeed and the copy's own scan read, by folder relative
	// to the document root ("" for the root itself).
	Htaccess map[string]string
	// Refused are the lines that keep the site from moving as it is;
	// Notes what moves differently, or does not move, without stopping it.
	Refused []sitemodel.Item
	Notes   []sitemodel.Item
	// front is an nginx block's judgment as nginx in front of another web
	// server (ConvertNginx); listen an Apache virtual host's addresses.
	front  *Front
	listen []string
	// userINI says an OpenLiteSpeed site's LSPHP read its .user.ini files.
	userINI bool
	// overrides are, for an Apache site, what decides which of its
	// .htaccess files Apache read, one for each virtual host that serves it
	// (ApacheSite.overrides, nil where ApacheMain.Inherit did not run):
	// htaccessRead judges a folder by them.
	overrides []*apacheOverrides
}

// ReadsUserINI reports a site whose PHP read its .user.ini files on the
// old server: PHP-FPM (or another FastCGI PHP) does, which nginx hands
// PHP to with fastcgi_pass, an Apache handler names, or the server's only
// PHP-FPM is (mod_php does not); LSPHP does only when its external app's
// environment sets LSPHP_ENABLE_USER_INI to on (OLSSite.UserINI), which
// CyberPanel's do not.
func (s ServerSite) ReadsUserINI() bool {
	switch {
	case s.Server == "openlitespeed":
		return s.userINI
	case s.ModPHP != "" || s.PHPValue.ModPHP:
		// mod_php's version may be known (ResolvePHP), and it still reads
		// no .user.ini.
		return false
	}
	return s.PHPSource != "" || s.PHPPass != ""
}

// Movable reports a site with a document root the copy may read and
// nothing refused.
func (s ServerSite) Movable() bool {
	return ValidDocRoot(s.DocRoot) && len(s.Refused) == 0
}

// MaxServerSites bounds the websites read from one server.
const MaxServerSites = 500

// ServerSites assembles the old server's websites from nginx's files,
// Apache's virtual hosts and OpenLiteSpeed's (CyberPanel's and
// DirectAdmin's) virtual hosts. Blocks that name the same domain are one
// site: one that only sends http to https adds a note, one with the same
// root and rules adds its certificate (as does DirectAdmin's https virtual
// host, served from private_html: daPrivate), and any other is a
// refusal, since which one answers then depends on the address. A domain
// nginx passes on to an Apache virtual host for the same name (nginx in
// front of Apache, as Plesk, HestiaCP and DirectAdmin run them) is
// Apache's website, with nginx's names and certificate, once nginx's own
// lines leave it as Apache makes it (mergeFront). Any other domain both
// web servers name is refused: which one answers is not known, and so is
// any domain OpenLiteSpeed and another web server both name. Blocks that
// name no domain (nginx's default "_", localhost) are left out.
func ServerSites(nginx []*NginxFile, apache []ApacheSite, ols []OLSSite) []ServerSite {
	// nginx -T dumps each file nginx read once; an include reads them
	// from here.
	dump := map[string]*NginxFile{}
	for _, f := range nginx {
		if _, seen := dump[f.Name]; !seen {
			dump[f.Name] = f
		}
	}
	byDomain := map[string][]ServerSite{}
	var order []string
	add := func(s ServerSite, names []string) {
		domain, aliases, www, skipped := primary(names)
		if domain == "" {
			return
		}
		s.Domain, s.Aliases, s.WWW = domain, aliases, www
		for _, n := range skipped {
			s.Notes = append(s.Notes, sitemodel.Item{Part: "domain", Text: "The name " + clip(n) + " is not a plain domain, so it is not added here.", Where: s.Where})
		}
		if _, seen := byDomain[domain]; !seen {
			order = append(order, domain)
		}
		byDomain[domain] = append(byDomain[domain], s)
	}
	for _, f := range nginx {
		for _, srv := range f.Servers() {
			add(nginxBlock(srv, dump), srv.Names)
		}
	}
	for _, a := range apache {
		add(apacheBlock(a), a.Names)
	}
	for _, o := range ols {
		add(olsBlock(o), o.Names)
	}
	sort.Strings(order)
	out := []ServerSite{}
	for _, domain := range order {
		if len(out) == MaxServerSites {
			break
		}
		out = append(out, merge(byDomain[domain]))
	}
	return out
}

// primary picks a block's domain from its names: the first plain domain,
// without "www." when the bare name is listed too. www says www.<domain>
// is listed; aliases are the other plain domains; skipped the names that
// are not plain domains, other than nginx's catch-all ones.
func primary(names []string) (domain string, aliases []string, www bool, skipped []string) {
	var valid []string
	for _, n := range names {
		n = strings.TrimSuffix(strings.ToLower(n), ".")
		switch {
		case cpsource.ValidDomain(n):
			if !slices.Contains(valid, n) {
				valid = append(valid, n)
			}
		case n == "_" || n == "" || n == "localhost" || n == `""`:
		default:
			skipped = append(skipped, n)
		}
	}
	if len(valid) == 0 {
		return "", nil, false, nil
	}
	domain = valid[0]
	if bare, ok := strings.CutPrefix(domain, "www."); ok && slices.Contains(valid, bare) {
		domain = bare
	}
	aliases = []string{}
	for _, n := range valid {
		switch {
		case n == domain:
		case n == "www."+domain:
			www = true
		case len(aliases) < sitemodel.MaxAliases:
			aliases = append(aliases, n)
		}
	}
	return domain, aliases, www, skipped
}

func cleanRoot(root string) string {
	if len(root) > 1 {
		root = strings.TrimRight(root, "/")
	}
	return root
}

func nginxBlock(s Server, dump map[string]*NginxFile) ServerSite {
	c := convertNginx(s, dump)
	where := fmt.Sprintf("%s line %d", s.File, s.Line)
	return ServerSite{Server: "nginx", Where: where, DocRoot: cleanRoot(s.Root), PHPSource: c.PHPSource, PHPPass: c.PHPPass, TLS: c.TLS, PHPValue: c.PHPValue,
		Htaccess: nginxHtaccess(c, where), Refused: slices.Clone(c.Refused), Notes: append(slices.Clone(c.Notes), PHPValueItems(c.PHPValue)...), front: c.Front}
}

func apacheBlock(a ApacheSite) ServerSite {
	s := ServerSite{Server: "apache", Where: fmt.Sprintf("%s line %d", a.File, a.Line), DocRoot: cleanRoot(a.Root), PHPSource: a.PHPSource, PHPPass: a.PHPHandler, ModPHP: a.ModPHP, modPHP: a.modPHP, TLS: a.TLS, PHPValue: a.PHPValue, FolderPHP: slices.Clone(a.FolderPHP),
		Refused: slices.Clone(a.Refused), Notes: slices.Clone(a.Notes), listen: slices.Clone(a.Addresses), overrides: []*apacheOverrides{a.overrides}}
	if a.php != nil {
		s.mods = a.php.mods
	}
	return s
}

// olsBlock is an OpenLiteSpeed virtual host as a site. Its phpIniOverride
// lines are to it what a PHP-FPM pool's are to a PHP-FPM site: what its
// PHP starts each request with, before the .user.ini it reads only when
// UserINI.
func olsBlock(o OLSSite) ServerSite {
	s := ServerSite{Server: "openlitespeed", Where: fmt.Sprintf("%s line %d", o.File, o.Line), DocRoot: cleanRoot(o.Root), PHPPass: o.PHPHandler, TLS: o.TLS,
		Refused: slices.Clone(o.Refused), Notes: slices.Clone(o.Notes), userINI: o.UserINI}
	if o.PHPVersion != "" {
		s.PHPSource = "lsphp" + strings.ReplaceAll(o.PHPVersion, ".", "")
	}
	const source = "OpenLiteSpeed virtual host"
	s.PHPFolders = slices.Clone(o.PHPFolders)
	s.PHPFolderWarnings = slices.Clone(o.PHPFolderWarnings)
	if o.PHPClipped {
		s.Notes = append(s.Notes, clippedPHP(source, o.Config))
		return s
	}
	php, off := htaccess.OLSPHPSettings(o.Config, o.PHP)
	if off != nil {
		s.Refused = append(s.Refused, sitemodel.Item{Part: "php", Text: clip(off.Directive+" engine "+off.Value) + ": the old server's LSPHP answered every PHP file of this website with \"Forbidden\", and this server would run them. Sifruno does not move a website whose scripts were off.", Where: fmt.Sprintf("%s line %d", o.Config, off.Line)})
	}
	s.PoolPHP = php
	s.settingNotes(source, o.Config)
	return s
}

// httpsOnly reports an nginx block that only sends http to https.
func httpsOnly(s ServerSite) bool {
	return s.Server == "nginx" && s.DocRoot == "" && len(s.Refused) == 0 && len(s.Htaccess) == 0 && s.PHPPass == "" &&
		slices.ContainsFunc(s.Notes, func(i sitemodel.Item) bool { return strings.Contains(i.Text, "sent every http request to https") })
}

// rules is what a block does with requests, to compare two blocks.
func rules(s ServerSite) string {
	keys := make([]string, 0, len(s.Htaccess))
	for k := range s.Htaccess {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		// The first line names the block; the rules follow it.
		_, body, _ := strings.Cut(s.Htaccess[k], "\n")
		b.WriteString(k + "\x00" + body + "\x00")
	}
	b.WriteString(s.PHPSource + "\x00" + s.PHPPass + "\x00" + strconv.FormatBool(s.ModPHP != ""))
	for _, p := range slices.Concat(s.PHPValue.Settings, s.PoolPHP.Settings) {
		// A locked setting is not one the website's code may change.
		b.WriteString("\x00" + p.Name + "=" + p.Value + "\x00" + strconv.FormatBool(p.Admin))
	}
	for _, f := range s.PHPFolders {
		b.WriteString("\x00folder " + f.Path)
		for _, p := range f.Settings {
			b.WriteString("\x00" + p.Name + "=" + p.Value + "\x00" + strconv.FormatBool(p.Admin))
		}
	}
	return b.String()
}

func merge(blocks []ServerSite) ServerSite {
	if site, ok := mergeFront(blocks); ok {
		return site
	}
	first := slices.IndexFunc(blocks, func(s ServerSite) bool { return s.DocRoot != "" })
	if first < 0 {
		first = 0
	}
	site := blocks[first]
	site.Aliases = slices.Clone(site.Aliases)
	for i, b := range blocks {
		switch {
		case i == first:
		case b.Server != site.Server && (b.Server == "openlitespeed" || site.Server == "openlitespeed"):
			site.Refused = append(site.Refused, sitemodel.Item{Part: "rule", Text: "Both OpenLiteSpeed and " + otherServer(b.Server, site.Server) + " name " + site.Domain + " (" + site.Where + " and " + b.Where + "): which one answers depends on which listens where a visitor comes in. This version moves a website one web server serves.", Where: b.Where})
		case b.Server != site.Server:
			// bothServe says of a proxy_pass line what the converter, which
			// saw only nginx's side, said less clearly: keep one of them.
			both := bothServe(blocks, site.Domain, b.Where)
			site.Refused = slices.DeleteFunc(slices.Clone(site.Refused), func(r sitemodel.Item) bool {
				return strings.HasPrefix(r.Text, "proxy_pass: ") && slices.ContainsFunc(both, func(n sitemodel.Item) bool { return n.Where == r.Where && n.Text != r.Text })
			})
			site.Refused = appendItems(site.Refused, both)
		case httpsOnly(b):
			site.Notes = appendItems(site.Notes, b.Notes)
		case b.DocRoot != site.DocRoot && daPrivate(site, b) == "" || rules(b) != rules(site):
			site.Refused = append(site.Refused, sitemodel.Item{Part: "rule", Text: "Another block for " + site.Domain + " serves it from another folder or with other rules, so what answers depends on how a visitor comes in. This version moves a website one block serves, or blocks that serve it the same way.", Where: b.Where})
		default:
			// DirectAdmin's 1.650 release notes: "starting this release
			// private_html will always be created as symlink to
			// public_html" (docs.directadmin.com/changelog/
			// version-1.650.html).
			private := daPrivate(site, b)
			if private != "" {
				where := b.Where
				if private == site.DocRoot {
					where = site.Where
				}
				site.DocRoot = daPublic(private)
				site.Notes = append(site.Notes, sitemodel.Item{Part: "file", Text: "DirectAdmin served this website over https from " + clip(private) + ". Since version 1.650 it makes private_html a link to public_html for every domain, but a domain set up before then may keep other files there. This server serves public_html for http and https: check private_html before you move the website.", Where: where})
			}
			if site.TLS == nil {
				site.TLS = b.TLS
			}
			// Both virtual hosts serve the website's files.
			site.overrides = slices.Concat(site.overrides, b.overrides)
			site.WWW = site.WWW || b.WWW
			for _, a := range b.Aliases {
				if !slices.Contains(site.Aliases, a) && len(site.Aliases) < sitemodel.MaxAliases {
					site.Aliases = append(site.Aliases, a)
				}
			}
			site.Refused = appendItems(site.Refused, b.Refused)
			notes := b.Notes
			if private != "" {
				// DirectAdmin writes a domain's two virtual hosts from one
				// template, so the https one's notes repeat the http
				// one's at other lines: each is said once.
				notes = slices.DeleteFunc(slices.Clone(notes), func(n sitemodel.Item) bool {
					return slices.ContainsFunc(site.Notes, func(m sitemodel.Item) bool { return m.Part == n.Part && m.Text == n.Text })
				})
			}
			site.Notes = appendItems(site.Notes, notes)
		}
	}
	switch {
	case site.DocRoot == "" && len(site.Refused) == 0:
		site.Refused = append(site.Refused, sitemodel.Item{Part: "rule", Text: "The block names no folder of files (no root), so there is nothing to copy.", Where: site.Where})
	case site.DocRoot != "" && !ValidDocRoot(site.DocRoot):
		site.Refused = append(site.Refused, sitemodel.Item{Part: "file", Text: "The website's folder " + clip(site.DocRoot) + " is not below /var/www, /srv or /home (or nginx's /usr/share/nginx/html), or its name has characters this version does not copy. Copying it could hand system files to the website.", Where: site.Where})
	}
	return site
}

// daPrivateHTML is a DirectAdmin domain's folder for https,
// /home/USER/domains/DOMAIN/private_html, or a subdomain's below it.
var daPrivateHTML = regexp.MustCompile(`^(/home/[^/]+/domains/[^/]+/)private_html((?:/.*)?)$`)

// daPublic is the public_html folder for a private_html one, or "".
func daPublic(private string) string {
	if m := daPrivateHTML.FindStringSubmatch(private); m != nil {
		return m[1] + "public_html" + m[2]
	}
	return ""
}

// daPrivate is the https folder of two OpenLiteSpeed virtual hosts that
// DirectAdmin writes for one domain (sitesource/ols.go;
// docs.openlitespeed.org/panel/directadmin/templates/): one serves
// public_html, or a subdomain's folder in it, and the other the same
// folder in private_html (DirectAdmin's release notes, 1.649,
// docs.directadmin.com/changelog/version-1.649.html: "public_html is used
// by the web server when website visitors access website over plain-text
// HTTP protocol, while private_html is used for visitors using HTTPS"). It
// is "" for any other two.
func daPrivate(a, b ServerSite) string {
	if a.Server != "openlitespeed" || b.Server != "openlitespeed" {
		return ""
	}
	for _, p := range [][2]string{{a.DocRoot, b.DocRoot}, {b.DocRoot, a.DocRoot}} {
		if public := daPublic(p[0]); public != "" && public == p[1] {
			return p[0]
		}
	}
	return ""
}

// bothServe is the refusal of a domain both nginx and Apache name when
// nginx does not pass it on to Apache: what nginx passes it to instead,
// or that nginx serves it itself.
func bothServe(blocks []ServerSite, domain, where string) []sitemodel.Item {
	var apache []string
	for _, b := range blocks {
		if b.Server == "apache" {
			apache = append(apache, b.listen...)
		}
	}
	listen := "they name no address"
	if len(apache) > 0 {
		listen = "they listen on " + clip(strings.Join(apache, ", "))
	}
	var items []sitemodel.Item
	for _, b := range blocks {
		f := b.front
		switch {
		case b.Server != "nginx" || f == nil || f.HTTPSRedirect:
		case f.Unusable != "":
			items = append(items, sitemodel.Item{Part: "rule", Text: "proxy_pass: nginx passes the requests for " + domain + " on to " + f.Pass + ", which is " + f.Unusable + ", so Sifruno cannot tell whether Apache's virtual host for it (" + whereOf(blocks, "apache") + ") answers them. If it does, name Apache's address and port in proxy_pass (http://127.0.0.1:8080, for example) and look again.", Where: f.Where})
		case backendOf(f, blocks) < 0:
			items = append(items, sitemodel.Item{Part: "rule", Text: "proxy_pass: nginx passes the requests for " + domain + " on to " + f.Host + ":" + strconv.Itoa(f.Port) + ", where no Apache virtual host for it listens (" + listen + "), so another program answers them. This version moves a website one web server serves, or one nginx passes on to Apache.", Where: f.Where})
		}
	}
	if len(items) > 0 {
		return items
	}
	return []sitemodel.Item{{Part: "rule", Text: "Both nginx (" + whereOf(blocks, "nginx") + ") and Apache (" + whereOf(blocks, "apache") + ") name " + domain + ", and nginx does not pass the website's requests on to that Apache virtual host: both serve it, or one of them is not used. This version moves a website one web server serves, or one nginx passes on to Apache.", Where: where}}
}

// backendOf is the index of the Apache block one of whose addresses is
// where f passes requests, or -1.
func backendOf(f *Front, blocks []ServerSite) int {
	return slices.IndexFunc(blocks, func(b ServerSite) bool {
		return b.Server == "apache" && slices.ContainsFunc(b.listen, func(a string) bool { return listensAt(a, f.Host, f.Port) })
	})
}

// listensAt reports a <VirtualHost> address that takes requests for
// host:port. A port left out, or "*", is any port; "*" and "_default_"
// are any address (httpd.apache.org/docs/2.4/vhosts/details.html), as
// 0.0.0.0 and [::] are on either side; localhost is 127.0.0.1.
func listensAt(address, host string, port int) bool {
	h, p := splitAddress(address)
	if p != "" && p != "*" && p != strconv.Itoa(port) {
		return false
	}
	h, host = normalHost(h), normalHost(host)
	return anyAddress(h) || anyAddress(host) || h == host
}

// splitAddress splits a <VirtualHost> address into its host and port.
func splitAddress(a string) (host, port string) {
	if strings.HasPrefix(a, "[") {
		end := strings.IndexByte(a, ']')
		if end < 0 {
			return a, ""
		}
		return a[:end+1], strings.TrimPrefix(a[end+1:], ":")
	}
	if i := strings.LastIndexByte(a, ':'); i >= 0 {
		return a[:i], a[i+1:]
	}
	return a, ""
}

func normalHost(h string) string {
	h = strings.ToLower(h)
	if h == "localhost" {
		return "127.0.0.1"
	}
	if a, err := netip.ParseAddr(strings.Trim(h, "[]")); err == nil && a.Zone() == "" {
		if a.Is6() {
			return "[" + a.String() + "]"
		}
		return a.String()
	}
	return h
}

func anyAddress(h string) bool { return h == "*" || h == "_default_" || h == "0.0.0.0" || h == "[::]" }

// mergeFront carries a domain nginx passes on to Apache: Plesk's proxy
// mode, HestiaCP's and DirectAdmin's nginx + Apache. When every nginx
// block for the domain hands its requests to an Apache virtual host for
// the same name, or only sends http to https, the website is Apache's:
// its folder, its PHP (the pool is found as for any Apache site), its
// .htaccess files (the copy's own scan reads them) and its notes. nginx
// adds its names, its certificate (it answers https in front of Apache)
// and what its own lines did: nginx answered the requests those lines
// match before Apache saw them, so each one that changed the answer is a
// refusal.
func mergeFront(blocks []ServerSite) (ServerSite, bool) {
	var nginx, apache []ServerSite
	for _, b := range blocks {
		if b.Server == "nginx" {
			nginx = append(nginx, b)
		} else {
			apache = append(apache, b)
		}
	}
	if len(nginx) == 0 || len(apache) == 0 {
		return ServerSite{}, false
	}
	passes := false
	for _, n := range nginx {
		switch {
		case n.front != nil && n.front.Unusable == "" && backendOf(n.front, apache) >= 0:
			passes = true
		case n.front != nil && n.front.HTTPSRedirect, httpsOnly(n):
		default:
			return ServerSite{}, false
		}
	}
	if !passes {
		return ServerSite{}, false
	}
	site := merge(apache)
	site.Aliases = slices.Clone(site.Aliases)
	var tls *TLSFiles
	where := ""
	for _, n := range nginx {
		site.WWW = site.WWW || n.WWW
		for _, a := range n.Aliases {
			if a != site.Domain && !slices.Contains(site.Aliases, a) && len(site.Aliases) < sitemodel.MaxAliases {
				site.Aliases = append(site.Aliases, a)
			}
		}
		if n.front == nil {
			site.Notes = appendItems(site.Notes, n.Notes)
			continue
		}
		for _, item := range n.Notes {
			if item.Part == "domain" {
				site.Notes = appendItems(site.Notes, []sitemodel.Item{item})
			}
		}
		if where == "" {
			where = n.Where
		}
		if tls == nil && n.TLS != nil && n.TLS.Certificate != "" && n.TLS.Key != "" {
			tls = n.TLS
		}
		for _, r := range n.front.Roots {
			if want := cleanRoot(path.Join(site.DocRoot, r.Under)); site.DocRoot != "" && cleanRoot(r.Folder) != want {
				site.Refused = append(site.Refused, sitemodel.Item{Part: "rule", Text: r.Directive + ": nginx served this website's files from " + clip(r.Folder) + " itself, not from Apache's folder " + clip(want) + ", " + frontChange, Where: r.Where})
			}
		}
		site.Refused = appendItems(site.Refused, n.front.Refused)
		site.Notes = appendItems(site.Notes, n.front.Notes)
	}
	if tls != nil {
		site.TLS = tls
	}
	site.Notes = append(site.Notes, sitemodel.Item{Part: "info", Text: "nginx in front of Apache is not carried: OpenLiteSpeed serves the website itself, from Apache's folder and with its .htaccess files.", Where: where})
	return site, true
}

// otherServer names the web server of two that is not OpenLiteSpeed.
func otherServer(a, b string) string {
	if a == "openlitespeed" {
		a = b
	}
	if a == "nginx" {
		return "nginx"
	}
	return "Apache"
}

func whereOf(blocks []ServerSite, server string) string {
	for _, b := range blocks {
		if b.Server == server {
			return b.Where
		}
	}
	return ""
}

// appendItems adds the items not already listed.
func appendItems(list, more []sitemodel.Item) []sitemodel.Item {
	for _, item := range more {
		if !slices.Contains(list, item) {
			list = append(list, item)
		}
	}
	return list
}

// nginxHtaccess writes an nginx block's converted rules as .htaccess
// files: the redirects (RedirectMatch on the exact path, as nginx's "="
// location matched it) and rewrite lines in the document root's, and each
// closed folder as its own file that denies everyone. The copy's .htaccess
// scan then converts them as it converts an Apache site's, so they reach
// OpenLiteSpeed the same way and verify checks them the same way.
func nginxHtaccess(c Conversion, where string) map[string]string {
	files := map[string]string{}
	header := "# Moved by Sifruno from nginx: " + printable(where) + "\n"
	var root []string
	for _, r := range c.Redirects {
		root = append(root, "RedirectMatch "+strconv.Itoa(r.Status)+" ^"+regexp.QuoteMeta(r.Path)+"$ "+r.Target)
	}
	root = append(root, c.Rewrites...)
	if len(root) > 0 {
		files[""] = header + strings.Join(root, "\n") + "\n"
	}
	for _, f := range c.Folders {
		files[strings.Trim(f, "/")] = header + "Require all denied\n"
	}
	return files
}

// printable keeps a file name for a comment line: printable ASCII only.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e {
			return '?'
		}
		return r
	}, s)
}

// socketOf reads the address PHP is handed to from an nginx fastcgi_pass
// or an Apache handler: a unix socket's path, or host:port. A path is
// cleaned as the kernel reads it, so unix:///run/php/www.sock is
// /run/php/www.sock.
func socketOf(pass string) string {
	pass = strings.Trim(strings.TrimSpace(pass), `"'`)
	pass = strings.TrimPrefix(pass, "proxy:")
	if rest, ok := strings.CutPrefix(pass, "unix:"); ok {
		socket, _, _ := strings.Cut(rest, "|")
		if strings.HasPrefix(socket, "/") {
			socket = path.Clean(socket)
		}
		return socket
	}
	if rest, ok := strings.CutPrefix(pass, "fcgi://"); ok {
		hostPort, _, _ := strings.Cut(rest, "/")
		return hostPort
	}
	return pass
}

// listens reports a pool's listen value that is the address given: the
// same socket, or the same port (a pool listening on "9000" takes
// 127.0.0.1:9000).
func listens(pool FPMPool, address string) bool {
	for _, l := range pool.Listen {
		if l == address {
			return true
		}
		if _, port, ok := strings.Cut(address, ":"); ok && l == port {
			return true
		}
	}
	return false
}

// ResolvePHP finds the PHP-FPM pool that serves the site and what it sets:
// the pool that listens where the handler points, or, when the virtual
// host names no handler (RHEL's php.conf sets one for every site), the
// server's only pool. Two pools that name the address the handler points
// to are left alone: only one of them can listen there, and which one is
// not known. It names the site's PHP version when the handler does not:
// the pool's, or the server's only PHP-FPM's. With several and no pool,
// the version stays unknown. A site whose PHP the old server's own
// configuration hands to mod_php (ModPHP) has no pool, and, unless its
// virtual host, the library Apache loads, the package that installed that
// library or the version PHP built into it (ModPHPPackage) named its
// version, the server's only PHP-FPM's of the module's major version
// (modPHPVersion). A site whose
// virtual host's own PHP lines alone show mod_php (PHPValue.ModPHP) may
// still take the server's only pool, whose settings the plan then says
// did not run it, and its version falls back as that site's does, with
// the same note.
func (s *ServerSite) ResolvePHP(pools []FPMPool, versions map[string]string) {
	// OpenLiteSpeed runs LSPHP itself, with no PHP-FPM pool.
	if s.Server == "openlitespeed" {
		return
	}
	// mod_php runs in Apache, with no PHP-FPM pool. Without a version
	// named, the server's only PHP-FPM is most often the same PHP (one
	// php source package builds both on RHEL, one phpX.Y on Debian), so
	// the note asks to check it.
	if s.ModPHP != "" {
		if s.PHPSource == "" {
			s.modPHPVersion(versions)
		}
		return
	}
	address := socketOf(s.PHPPass)
	var matched []FPMPool
	for _, p := range pools {
		if address != "" && listens(p, address) {
			matched = append(matched, p)
		}
	}
	switch {
	case len(matched) == 1:
		s.usePool(matched[0])
	case len(matched) > 1:
		s.Notes = append(s.Notes, sitemodel.Item{Part: "php", Text: "Two PHP-FPM pools (" + clip(poolName(matched[0])) + " and " + clip(poolName(matched[1])) + ") name the address the website's PHP is handed to (" + clip(address) + "). Only one of them can listen there, and which one is not known, so no pool's PHP settings are carried. If the site needs them, set them again in the website's PHP settings.", Where: s.Where})
	case address != "":
		text := "The website's PHP-FPM pool (" + clip(s.PHPPass) + ") is in none of the pool files Sifruno reads (the pool folders /etc/php-fpm.d, /etc/php/X.Y/fpm/pool.d, /etc/opt/remi/phpXY/php-fpm.d, Plesk's /opt/plesk/php/X.Y/etc/php-fpm.d and DirectAdmin's /usr/local/directadmin/data/users/USER/php, the /var/www/vhosts/system/DOMAIN/etc/php-fpm.conf Plesk writes for a domain it gives a PHP-FPM of its own, and what PHP-FPM's main configuration includes from folders only root writes), so any PHP settings it sets are not carried."
		if lines := unfollowed(pools); len(lines) > 0 {
			text += " PHP-FPM also read files through include lines Sifruno did not follow, and the pool may be in one of them: " + strings.Join(lines, "; ") + "."
		}
		s.Notes = append(s.Notes, sitemodel.Item{Part: "php", Text: text + " If the site needs them, set them again in the website's PHP settings.", Where: s.Where})
	case s.Server == "apache" && len(pools) == 1:
		s.usePool(pools[0])
	case s.Server == "apache" && slices.ContainsFunc(pools, func(p FPMPool) bool { return len(p.PHP) > 0 }):
		s.Notes = append(s.Notes, sitemodel.Item{Part: "php", Text: "The old server runs several PHP-FPM pools and the website's virtual host names none of them, so the PHP settings a pool sets are not carried. If the site needs them, set them again in the website's PHP settings.", Where: s.Where})
	}
	if s.PHPSource != "" {
		return
	}
	// mod_php by the virtual host's own PHP lines: no handler, so no
	// address, and the version mod_php's, not a pool's.
	if s.Server == "apache" && s.PHPValue.ModPHP {
		s.modPHPVersion(versions)
		return
	}
	if address != "" {
		// Pools that agree name the version; pools that do not, none.
		version := ""
		for _, p := range matched {
			v := p.Version
			if v == "" && !pleskOwnPool(p) {
				v = versions["/usr/sbin/php-fpm"]
			}
			if version != "" && v != version {
				version = ""
				break
			}
			version = v
		}
		if version != "" {
			s.PHPSource = "php" + version + "-fpm"
			return
		}
		if len(matched) == 1 && pleskOwnPool(matched[0]) {
			s.pleskOwnVersion(matched[0], versions)
			return
		}
	}
	// An nginx block without fastcgi_pass runs no PHP at all.
	if s.Server == "nginx" && s.PHPPass == "" {
		return
	}
	if distinct := phpVersions(versions); len(distinct) == 1 {
		s.PHPSource = "php" + distinct[0] + "-fpm"
		s.Notes = append(s.Notes, sitemodel.Item{Part: "info", Text: "The website's block names no PHP-FPM pool of its own; the old server runs PHP " + distinct[0] + " only, so that is its version.", Where: s.Where})
	}
}

// modPHPVersion gives a site whose PHP ran in mod_php (ModPHP, or
// PHPValue.ModPHP), when neither its virtual host, the library Apache
// loads, the package that installed it nor the version PHP built into it
// named the version, the old
// server's PHP-FPM version of the same major version as the module Apache
// lists, when there is one only, with a note to check it: one php source
// package builds both on RHEL. Otherwise the version is not known, and the
// note says so. Each note says first why the library did not name the
// version (modPHPWhy). Without the module's major version (modPHP 0, as
// when Apache did not list its modules) every PHP-FPM version counts.
func (s *ServerSite) modPHPVersion(versions map[string]string) {
	why := "The website's PHP ran in Apache's mod_php. " + cmp.Or(s.modPHPWhy, "The file Apache loads it from does not name its version.")
	distinct := phpVersions(versions)
	var same []string
	for _, v := range distinct {
		if s.modPHP == 0 || strings.HasPrefix(v, strconv.Itoa(s.modPHP)+".") {
			same = append(same, v)
		}
	}
	only, more := "the only one of that major version", "more than one of that major version"
	if s.modPHP == 0 {
		only, more = "the only one it runs", "more than one"
	}
	if len(same) == 1 {
		s.PHPSource = "php" + same[0] + "-fpm"
		s.Notes = append(s.Notes, sitemodel.Item{Part: "info", Text: why + " The old server's PHP-FPM is PHP " + same[0] + ", " + only + ", so that is taken as the website's version: check that mod_php was PHP " + same[0] + " too (php -v on the old server) before cutover.", Where: s.Where})
		return
	}
	fpm := "The old server runs no PHP-FPM whose version Sifruno could read either"
	switch {
	case len(same) > 1:
		fpm = "The old server's PHP-FPM programs are PHP " + strings.Join(same, ", ") + ", " + more
	case len(distinct) > 0:
		fpm = "The old server's PHP-FPM programs are PHP " + strings.Join(distinct, ", ") + ", none of them PHP " + strconv.Itoa(s.modPHP) + ", the module's major version"
	}
	s.Notes = append(s.Notes, sitemodel.Item{Part: "info", Text: why + " " + fpm + ", so which PHP version the website ran is not known, and this server's default PHP version is taken. Check the old server's (php -v there) and set the same here before cutover.", Where: s.Where})
}

// ModPHPPackage gives an Apache site whose PHP ran in mod_php, and whose
// version nothing named yet, the PHP version of the package that
// installed the library Apache loads mod_php from (lib: ApacheMain's
// PHPLibrary, with Files read by ModPHPPackagesCommand), or else the
// version PHP built into that library, with a note naming the package or
// the file. A site's PHP ran in mod_php when the old server's own
// configuration hands its PHP files to mod_php (ModPHP), or its virtual
// host's own PHP lines show it (PHPValue.ModPHP). The package is the one
// rpm names for the file Apache opens (lib.File), found by the path the
// command met it at or by the file a link leads to, and it gives the
// version when it alone owns the file, it is PHP's (modPHPPackage), its
// version is X.Y.Z, and X is the major version of the module Apache loads
// (lib.Major). When it does not, the version built into the same file
// gives it under the same rule: one version alone, X.Y.Z, X the module's
// (builtVersion). Otherwise the site keeps why, for the note of the
// version ResolvePHP falls back on for either kind of site: the old
// server's only PHP-FPM of the module's major version (modPHPVersion). A
// site that took the version the library's name says before
// (ApacheMain.handler and vhostModPHP, lib.named) is not asked about it
// again; it gets the note that names the library and its LoadModule line
// here, whether the main server or its virtual host made it mod_php.
// Call it before ResolvePHP.
func (s *ServerSite) ModPHPPackage(lib ModPHPLibrary) {
	if s.Server != "apache" || s.ModPHP == "" && !s.PHPValue.ModPHP {
		return
	}
	if s.PHPSource != "" {
		if lib.named != "" && s.PHPSource == "php"+lib.named+"-fpm" {
			item := sitemodel.Item{Part: "info", Text: "The website's PHP ran in Apache's mod_php. Apache loads it from " + clip(cmp.Or(lib.File, lib.Written)) + " (LoadModule in " + lib.At + "), a file whose name says PHP " + lib.named + ", so PHP " + lib.named + " is the website's version.", Where: s.Where}
			if !slices.Contains(s.Notes, item) {
				s.Notes = append(s.Notes, item)
			}
		}
		return
	}
	version, text := lib.version()
	if version == "" {
		s.modPHPWhy = text
		return
	}
	s.PHPSource = "php" + version + "-fpm"
	s.Notes = append(s.Notes, sitemodel.Item{Part: "info", Text: "The website's PHP ran in Apache's mod_php. " + text, Where: s.Where})
}

// modPHPPackage is the name of a package that installs mod_php
// (ModPHPPackagesCommand): php, the distributions' and Remi's modular
// one, or phpXY-php, Remi's software collection of PHP X.Y. phpVersion is
// PHP's version as rpm names it, X.Y.Z.
var (
	modPHPPackage = regexp.MustCompile(`^php(?:([5-8])([0-9]{1,2})-php)?$`)
	phpVersion    = regexp.MustCompile(`^([5-8])\.([0-9]{1,2})\.[0-9]{1,3}$`)
)

// version is the PHP version ("8.2") of the package that installed the
// library Apache loads, or else the version PHP built into it, with the
// sentences of the note that says so; or "" with the sentences that say
// why there is none (ModPHPPackage): why the package did not give it
// (packageVersion); when the library's name says a PHP version (Debian's
// libphpX.Y.so, modPHPLib) that ApacheMain.libPHP did not take, as its
// major version is not that of the module Apache loads, that this is not
// taken either; and why the version built into the file did not give it
// (builtVersion).
func (lib ModPHPLibrary) version() (string, string) {
	v, text := lib.packageVersion()
	if v != "" {
		return v, text
	}
	if n := modPHPLib.FindStringSubmatch(path.Base(lib.Written)); n != nil && lib.named == "" && lib.Major != 0 && n[1] != strconv.Itoa(lib.Major) {
		text += " The file's name says PHP " + n[1] + "." + n[2] + ", but the old server's Apache loads " + phpVersionOf(lib.Major) + " module (" + phpModuleName(lib.Major) + "), so that version is not taken either."
	}
	if lib.File == "" || lib.Major == 0 {
		return "", text
	}
	v, built := lib.builtVersion()
	return v, text + " " + built
}

// packageVersion is version's answer from the package alone.
func (lib ModPHPLibrary) packageVersion() (string, string) {
	switch {
	case lib.Written == "":
		return "", "Sifruno found no LoadModule line for it that Apache surely read, so it did not ask the old server's package manager which PHP installed it."
	case lib.File == "":
		return "", "Its LoadModule line (" + lib.At + ") names " + clip(lib.Written) + ", which Apache reads below its ServerRoot, and " + lib.noRoot + ", so Sifruno did not ask the old server's package manager which PHP installed that file."
	case lib.Major == 0:
		return "", "The list of modules the old server's Apache loads (httpd -M) names no PHP module, so Sifruno does not take the version of the package that installed " + clip(lib.File) + " (LoadModule in " + lib.At + "), nor the one PHP built into that file."
	}
	loads := "Apache loads it from " + clip(lib.File) + " (LoadModule in " + lib.At + ")"
	i := lib.file()
	if i < 0 || len(lib.Files[i].Packages) == 0 {
		if !modPHPAsked(lib.File) {
			return "", loads + ", and Sifruno asks the old server's package manager only about the libphp*.so files in " + strings.Join(modPHPDirs[:len(modPHPDirs)-1], ", ") + " and " + modPHPDirs[len(modPHPDirs)-1] + ", so it did not ask which PHP installed that file."
		}
		return "", loads + ", and the old server's package manager (rpm) did not name a package that installed that file."
	}
	f := lib.Files[i]
	file := "that file"
	if f.Real != lib.File {
		file = "the file it leads to (" + clip(f.Real) + ")"
	}
	var owners []string
	for _, p := range f.Packages {
		if o := p.Name + " " + p.Version; !slices.Contains(owners, o) {
			owners = append(owners, o)
		}
	}
	if len(owners) > 1 {
		return "", loads + ", and the old server's package manager (rpm) says more than one package installed " + file + ": " + strings.Join(owners, ", ") + ". So which PHP it is is not known."
	}
	p := f.Packages[0]
	says := loads + ", and the old server's package manager (rpm) says package " + owners[0] + " installed " + file
	name, v := modPHPPackage.FindStringSubmatch(p.Name), phpVersion.FindStringSubmatch(p.Version)
	switch {
	case name == nil:
		return "", says + ". " + p.Name + " is not PHP's package (php, or Remi's phpXY-php for PHP X.Y), so its version is not taken."
	case v == nil:
		return "", says + ". " + p.Version + " is not a PHP version as Sifruno reads one (X.Y.Z), so it is not taken."
	case name[1] != "" && (name[1] != v[1] || name[2] != v[2]):
		return "", says + ". " + p.Name + " is the package of another PHP version than " + p.Version + ", so its version is not taken."
	case v[1] != strconv.Itoa(lib.Major):
		return "", says + ". That is PHP " + v[1] + ", while the old server's Apache loads " + phpVersionOf(lib.Major) + " module (" + phpModuleName(lib.Major) + "), so the package's version is not taken."
	}
	return v[1] + "." + v[2], says + ", so PHP " + v[1] + "." + v[2] + " is the website's version."
}

// builtVersion is version's answer from the version PHP built into the
// library Apache loads (ModPHPFile.Versions): the PHP version ("8.3") with
// the sentence of the note that says so, or "" with the sentence that
// says why not. It gives the version when the old server's answer holds
// the file, the file holds one version alone, it is X.Y.Z, and X is the
// major version of the module Apache loads (lib.Major), as for the
// package's. Call it with lib.File and lib.Major known.
func (lib ModPHPLibrary) builtVersion() (string, string) {
	if !modPHPRead(lib.File) {
		dirs := append(slices.Clone(modPHPDirs), debianModPHPDir)
		return "", "Sifruno reads the version PHP built into a library only for the libphp*.so files in " + strings.Join(dirs[:len(dirs)-1], ", ") + " and " + dirs[len(dirs)-1] + ", so it did not read that file's either."
	}
	i := lib.file()
	if i < 0 {
		return "", "The old server's answer did not hold the version PHP built into that file either."
	}
	f := lib.Files[i]
	file := "The file itself"
	if f.Real != lib.File {
		file = "The file it leads to (" + clip(f.Real) + ") itself"
	}
	held := make([]string, len(f.Versions))
	for j, v := range f.Versions {
		held[j] = modPHPHeader + v
	}
	if len(held) == 0 {
		return "", file + " holds no version PHP built into it (" + modPHPHeader + "X.Y.Z) either."
	}
	if len(held) > 1 {
		return "", file + " holds more than one version PHP built into it: " + strings.Join(held, ", ") + ". So which PHP it is is not known."
	}
	says := file + " holds the version PHP built into it, in the header it sends (" + held[0] + ")"
	v := phpVersion.FindStringSubmatch(f.Versions[0])
	switch {
	case v == nil:
		return "", says + ". " + f.Versions[0] + " is not a PHP version as Sifruno reads one (X.Y.Z), so it is not taken either."
	case v[1] != strconv.Itoa(lib.Major):
		return "", says + ". That is PHP " + v[1] + ", while the old server's Apache loads " + phpVersionOf(lib.Major) + " module (" + phpModuleName(lib.Major) + "), so that version is not taken either."
	}
	return v[1] + "." + v[2], says + ", so PHP " + v[1] + "." + v[2] + " is the website's version."
}

// file is the index in lib.Files of the library Apache loads: the file
// the command met at that path, or else the one a link led to there; -1
// when the answer holds neither.
func (lib ModPHPLibrary) file() int {
	i := slices.IndexFunc(lib.Files, func(f ModPHPFile) bool { return f.Path == lib.File })
	if i < 0 {
		i = slices.IndexFunc(lib.Files, func(f ModPHPFile) bool { return f.Real == lib.File })
	}
	return i
}

// modPHPAsked reports a file ModPHPPackagesCommand asks rpm about: a
// libphp*.so directly in one of modPHPDirs. modPHPRead reports one it
// reads the version PHP built into: those, and the libphp*.so files
// directly in debianModPHPDir.
func modPHPAsked(file string) bool {
	ok, _ := path.Match("libphp*.so", path.Base(file))
	return ok && slices.Contains(modPHPDirs, path.Dir(file))
}

func modPHPRead(file string) bool {
	ok, _ := path.Match("libphp*.so", path.Base(file))
	return ok && (slices.Contains(modPHPDirs, path.Dir(file)) || path.Dir(file) == debianModPHPDir)
}

// phpVersions is the PHP versions the old server's PHP-FPM programs are
// (FPMVersionsCommand), each once, in order.
func phpVersions(versions map[string]string) []string {
	distinct := []string{}
	for _, v := range versions {
		if !slices.Contains(distinct, v) {
			distinct = append(distinct, v)
		}
	}
	slices.Sort(distinct)
	return distinct
}

// pleskOwnPool reports the pool of the PHP-FPM Plesk runs for one domain,
// from /var/www/vhosts/system/DOMAIN/etc/php-fpm.conf, which names no PHP
// version: Plesk starts it with the /opt/plesk/php/X.Y/sbin/php-fpm of the
// version chosen for the domain (FPMPool, FPMPoolsCommand).
func pleskOwnPool(p FPMPool) bool {
	return strings.HasPrefix(p.File, "/var/www/vhosts/system/")
}

// pleskOwnVersion gives a site whose PHP ran in the PHP-FPM Plesk runs for
// its domain (pleskOwnPool) the PHP version the systemd unit Plesk writes
// for it starts it with (pleskUnitVersion). Without one, it gives the one
// PHP version the old server runs; with several, the version is not known,
// and the note says so. The pool's file does not say which of them Plesk
// started it with, so /usr/sbin/php-fpm's, the version given to a pool
// that names none, is not taken: Plesk's own PHP is in /opt/plesk/php.
func (s *ServerSite) pleskOwnVersion(p FPMPool, versions map[string]string) {
	if v, u, more, ok := pleskUnitVersion(p, versions); ok {
		s.PHPSource = "php" + v + "-fpm"
		text := "The website's PHP ran in the PHP-FPM Plesk runs for its domain (" + clip(p.File) + "), which the systemd unit Plesk writes for it runs with " + clip(u.Program) + " (" + clip(u.File) + " line " + strconv.Itoa(u.Line) + "), PHP " + v + ", so that is its version"
		if more > 0 {
			text += "; " + strconv.Itoa(more) + " more of its units name the same"
		}
		s.Notes = append(s.Notes, sitemodel.Item{Part: "info", Text: text + ".", Where: s.Where})
		return
	}
	distinct := phpVersions(versions)
	text := "The website's PHP ran in the PHP-FPM Plesk runs for its domain (" + clip(p.File) + "), and that file does not say which PHP version Plesk started it with"
	if names := unitNames(p); names != "" {
		text += ", nor do the systemd units Plesk writes for it (" + names + ") name one PHP version Sifruno knows"
	}
	if len(distinct) == 1 {
		s.PHPSource = "php" + distinct[0] + "-fpm"
		s.Notes = append(s.Notes, sitemodel.Item{Part: "info", Text: text + "; the old server runs PHP " + distinct[0] + " only, so that is its version.", Where: s.Where})
		return
	}
	text += "; the old server runs PHP " + strings.Join(distinct, ", ") + ", so the website's version is not known. Check it in Plesk (the domain's PHP Settings) and set the same here before cutover."
	if len(distinct) == 0 {
		text = "The website's PHP ran in the PHP-FPM Plesk runs for its domain (" + clip(p.File) + "), and neither that file nor the old server's PHP-FPM programs say which PHP version it is. Check it in Plesk (the domain's PHP Settings) and set the same here before cutover."
	}
	s.Notes = append(s.Notes, sitemodel.Item{Part: "info", Text: text, Where: s.Where})
}

// pleskProgram is Plesk's own PHP-FPM program, the version in its path.
var pleskProgram = regexp.MustCompile(`^/opt/plesk/php/([5-8])\.([0-9])/sbin/php-fpm$`)

// pleskUnitVersion is the PHP version the systemd units Plesk writes for
// the PHP-FPM of a Plesk domain's own pool start it with: the units whose
// ExecStart hands PHP-FPM the pool's file (--fpm-config) run the program
// FPMVersionsCommand gave a version (versions), or Plesk's
// /opt/plesk/php/X.Y/sbin/php-fpm, X.Y, and every one of them the same
// version. It returns the first such unit and how many more there are. A
// unit of the domain whose ExecStart could not be read, or more units than
// the pool keeps, leave the version not known (ok false), as do units that
// name another version or a program of none known.
func pleskUnitVersion(p FPMPool, versions map[string]string) (version string, first FPMUnit, more int, ok bool) {
	if p.UnitsClipped {
		return "", FPMUnit{}, 0, false
	}
	n := 0
	for _, u := range p.Units {
		if u.Program == "" {
			return "", FPMUnit{}, 0, false
		}
		if u.Config != p.File {
			continue
		}
		v := versions[u.Program]
		if m := pleskProgram.FindStringSubmatch(u.Program); v == "" && m != nil {
			v = m[1] + "." + m[2]
		}
		if v == "" || version != "" && v != version {
			return "", FPMUnit{}, 0, false
		}
		if n == 0 {
			version, first = v, u
		}
		n++
	}
	return version, first, max(n-1, 0), n > 0
}

// unitNames names the pool's units, at most three, for a note.
func unitNames(p FPMPool) string {
	var names []string
	for _, u := range p.Units {
		if len(names) == 3 {
			names = append(names, "and more")
			break
		}
		names = append(names, clip(u.File))
	}
	if p.UnitsClipped && len(names) <= 3 {
		names = append(names, "and more")
	}
	return strings.Join(names, ", ")
}

// pleskINI notes, for a site whose PHP ran in the PHP-FPM Plesk runs for
// its domain, the php.ini that PHP-FPM reads (-c): the one the first unit
// that hands PHP-FPM the pool's file names, or, with no such unit read,
// /var/www/vhosts/system/DOMAIN/etc/php.ini beside the pool's file, as
// Plesk's units name it (FPMPoolsCommand). Plesk writes that file as a
// whole php.ini, the handler's with the plan's and the domain's settings
// merged in, so the domain's own lines cannot be told from the server's
// there, and it is not carried; the pool's lines, which win over it, are.
// A unit with no php.ini of its own (-n, or no -c) reads the program's
// php.ini, which is the server's, so there is no note.
func (s *ServerSite) pleskINI(p FPMPool) {
	ini, from := path.Join(path.Dir(p.File), "php.ini"), "php-fpm -c, as the systemd units Plesk writes for a domain's own PHP-FPM name it; no unit Sifruno read for this domain names it"
	for _, u := range p.Units {
		if u.Program != "" && u.Config == p.File {
			if u.INI == "" {
				return
			}
			ini, from = u.INI, "php-fpm -c in "+clip(u.File)+" line "+strconv.Itoa(u.Line)
			break
		}
	}
	s.Notes = append(s.Notes, sitemodel.Item{Part: "php", Text: "The PHP-FPM Plesk runs for the website's domain read PHP settings from " + clip(ini) + " too (" + from + "). " +
		"Plesk writes that file as a whole php.ini: the PHP version's php.ini with the service plan's and the domain's settings merged in, so the website's own settings cannot be told apart from the server's there, and the file is not carried. " +
		"The pool's php_value and php_admin_value lines, where Plesk writes the domain's PHP settings and which win over that php.ini, are. " +
		"A setting the website needs from that php.ini alone is not carried; if it needs one, set it again in the website's PHP settings.", Where: clip(ini)})
}

// poolName is a pool as the notes name it: "FILE [NAME]".
func poolName(p FPMPool) string {
	if p.Name == "" {
		return p.File
	}
	return p.File + " [" + p.Name + "]"
}

// unfollowed names the include lines of the server's PHP-FPM that Sifruno
// did not follow, each once and at most maxFPMUnread, as "FILE line N:
// include = VALUE" (ParseFPMPools puts them on the pools that PHP-FPM read
// with them).
func unfollowed(pools []FPMPool) []string {
	var out []string
	for _, p := range pools {
		for _, l := range p.PHP {
			if l.Reason == "" || !strings.HasPrefix(l.Directive, "include = ") {
				continue
			}
			file := l.File
			if file == "" {
				file = p.File
			}
			if at := clip(file) + " line " + strconv.Itoa(l.Line) + ": " + clip(l.Directive); !slices.Contains(out, at) {
				if len(out) == maxFPMUnread {
					return append(out, "and more")
				}
				out = append(out, at)
			}
		}
	}
	return out
}

// usePool takes the PHP settings of the pool that serves the site, and
// notes the lines that do not carry.
func (s *ServerSite) usePool(p FPMPool) {
	s.Pool = poolName(p)
	if pleskOwnPool(p) {
		s.pleskINI(p)
	}
	const source = "PHP-FPM pool"
	if p.Clipped {
		s.Notes = append(s.Notes, clippedPHP(source, s.Pool))
		return
	}
	s.PoolPHP = htaccess.FPMPoolSettings(p.File, p.PHP)
	s.settingNotes(source, s.Pool)
}

// clippedPHP is the note of a PHP-FPM pool or OpenLiteSpeed virtual host
// (source) with more PHP lines than Sifruno reads.
func clippedPHP(source, where string) sitemodel.Item {
	return sitemodel.Item{Part: "php", Text: "The website's " + source + " sets more PHP settings than Sifruno reads (" + strconv.Itoa(MaxPoolPHPLines) + "), so none of them is carried. If the site needs them, set them again in the website's PHP settings.", Where: clip(where)}
}

// settingNotes notes the PHP lines of the site's PHP-FPM pool or
// OpenLiteSpeed virtual host (source, in where) that do not carry.
func (s *ServerSite) settingNotes(source, where string) {
	for _, w := range s.PoolPHP.NotCarried {
		text := "The PHP setting " + clip(w.Directive) + " in the website's " + source + " is not carried: " + strings.TrimSuffix(w.Reason, ".") + "."
		if strings.HasPrefix(w.Directive, "include = ") {
			text = "The line " + clip(w.Directive) + " in PHP-FPM's configuration was not followed: " + strings.TrimSuffix(w.Reason, ".") + "."
		}
		s.Notes = append(s.Notes, sitemodel.Item{Part: "php", Text: text, Where: fmt.Sprintf("%s line %d", w.File, w.Line)})
	}
	if own := s.PoolPHP.Own; len(own) > 0 {
		s.Notes = append(s.Notes, sitemodel.Item{Part: "info", Text: "The website's " + source + " told PHP where the old server keeps its error log, sessions, caches or temporary files (" + clip(strings.Join(own, ", ")) + "); this server's PHP keeps the website's in folders of its own.", Where: clip(where)})
	}
}
