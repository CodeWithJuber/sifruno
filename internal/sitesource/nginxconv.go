package sitesource

import (
	"fmt"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"sifruno/internal/htaccess"
	"sifruno/internal/olsweb"
	"sifruno/internal/sitemodel"
)

// ConvertNginx turns one nginx server block into what Sifruno's
// OpenLiteSpeed site holds (docs/migration-design.md):
//
//   - a prefix location that denies everyone (deny all, or return 403 or
//     404) becomes a closed folder in the site's config;
//   - a regular-expression location that denies everyone becomes a rewrite
//     rule that answers 403 ([F]);
//   - return 301 or 302 to an absolute URL in an exact location becomes a
//     site redirect; any other 3xx return becomes a rewrite rule;
//   - rewrite becomes a RewriteRule, with a RewriteCond for the location it
//     sits in; try_files $uri $uri/ FALLBACK becomes the usual
//     front-controller rules;
//   - the PHP location tells that the site runs PHP, which version its
//     socket names, and the fastcgi_param PHP_VALUE and PHP_ADMIN_VALUE
//     nginx hands PHP: the location's own last one of each, or, when the
//     location sets no fastcgi_param of its own (include fastcgi_params
//     sets some), the server's, or, when the server sets none either,
//     nginx's http block's, as nginx inherits array directives. php-fpm
//     keeps the last one of each name it is handed, and applies
//     PHP_ADMIN_VALUE's settings after PHP_VALUE's, locked (phpParams). A
//     PHP_VALUE or PHP_ADMIN_VALUE that never reaches PHP is a note.
//
// The rewrite lines are Apache's syntax for the document root's .htaccess,
// which OpenLiteSpeed reads (internal/htaccess, doc.go): a per-directory
// pattern without the leading slash. Anything else is refused with its
// file, line and directive, and a site with a refusal is not Native, so it
// does not move until a person deals with that line. Directives that change
// only caching, logging or headers are noted and do not stop the move.

// Conversion is one server block converted.
type Conversion struct {
	Rewrites  []string
	Redirects []sitemodel.Redirect
	Folders   []string
	// PHPValue is what the fastcgi_param PHP_VALUE and PHP_ADMIN_VALUE
	// nginx hands the site's PHP set together (htaccess.PHPValueAndAdmin):
	// PHP_ADMIN_VALUE's settings, locked (Admin), laid over PHP_VALUE's;
	// what does not carry and why, PHP_ADMIN_VALUE's lines apart
	// (AdminNotCarried); and the files they made PHP run before or after
	// every script.
	PHPValue      htaccess.PHPINI
	Refused       []sitemodel.Item
	Notes         []sitemodel.Item
	HTTPSRedirect bool
	PHP           bool
	PHPSource     string
	// PHPPass is the PHP location's fastcgi_pass as written, so the
	// caller can find the PHP-FPM pool behind a socket that names no
	// version (unix:/run/php-fpm/www.sock).
	PHPPass string
	TLS     *TLSFiles
	// Front is set when the block passes the website's requests on to
	// another web server (nginx in front of Apache): where to, and its own
	// lines judged as lines in front of that server.
	Front *Front
}

// TLSFiles are the certificate and key files a server block names, and the
// files of CA certificates an Apache virtual host names apart from the
// certificate file ("" for none). Chain is SSLCertificateChainFile: when
// it is set, mod_ssl sends its certificates after the leaf, even over a
// chain in the certificate file. CA is SSLCACertificateFile, which mod_ssl
// builds a chain from only when there is no chain file and the certificate
// file holds only the leaf. apacheSite cites the sources.
//
// ChainFrom and CAFrom say where the line naming Chain or CA stands when
// it is not one of the virtual host's own lines ("" when it is): the line
// of Apache's main server the virtual host inherits, or a line of a file
// the virtual host includes, as "FILE line N" (ApacheMain.Inherit). A
// message about the file names that line, as the virtual host does not.
type TLSFiles struct {
	Certificate, Key, Chain, CA string
	ChainFrom, CAFrom           string
}

// harmless directives change caching, logging, compression or headers, or
// set what Sifruno sets itself (listen, server names, root, TLS). They do
// not decide who may read what. ssl_client_certificate names the CA
// certificates nginx checks a visitor's certificate against, which it asks
// for only under ssl_verify_client (off by default,
// nginx.org/en/docs/http/ngx_http_ssl_module.html#ssl_verify_client), and
// ssl_verify_client stays refused; without it the file serves OCSP
// stapling, as ssl_trusted_certificate does. Plesk's nginx template writes
// it beside every certificate that has a CA file (nginxDomainVirtualHost.php,
// in the copy pleskTLSDirs cites).
var harmless = map[string]string{
	"access_log": "", "error_log": "", "log_not_found": "", "server_tokens": "", "sendfile": "", "tcp_nopush": "", "tcp_nodelay": "",
	"keepalive_timeout": "", "charset": "", "listen": "", "server_name": "", "http2": "", "ssl_protocols": "", "ssl_ciphers": "",
	"ssl_prefer_server_ciphers": "", "ssl_session_cache": "", "ssl_session_timeout": "", "ssl_session_tickets": "", "ssl_dhparam": "",
	"ssl_stapling": "", "ssl_stapling_verify": "", "ssl_trusted_certificate": "", "ssl_client_certificate": "", "ssl_ecdh_curve": "",
	"resolver": "", "resolver_timeout": "",
	"expires":              "Cache lifetimes for files (expires) are not carried; OpenLiteSpeed's defaults apply.",
	"add_header":           "Extra response headers (add_header) are not carried.",
	"etag":                 "The etag setting is not carried.",
	"gzip":                 "Compression settings (gzip) are not carried; OpenLiteSpeed compresses by its own settings.",
	"gzip_static":          "Compression settings (gzip_static) are not carried.",
	"gzip_types":           "Compression settings (gzip_types) are not carried.",
	"gzip_vary":            "Compression settings (gzip_vary) are not carried.",
	"gzip_comp_level":      "Compression settings (gzip_comp_level) are not carried.",
	"gzip_min_length":      "Compression settings (gzip_min_length) are not carried.",
	"gzip_proxied":         "Compression settings (gzip_proxied) are not carried.",
	"open_file_cache":      "File cache settings (open_file_cache) are not carried.",
	"error_page":           "Custom error pages (error_page) are not carried; set them in the site's files if needed.",
	"autoindex":            "Folder listings (autoindex) are not carried: this server does not list folders.",
	"client_max_body_size": "client_max_body_size is not carried: uploads here are bounded by PHP's upload_max_filesize and post_max_size.",
}

// phpLocation are the directives a PHP location may hold.
var phpLocation = map[string]bool{
	"fastcgi_pass": true, "fastcgi_param": true, "fastcgi_index": true, "fastcgi_split_path_info": true, "fastcgi_intercept_errors": true,
	"fastcgi_read_timeout": true, "fastcgi_buffers": true, "fastcgi_buffer_size": true, "fastcgi_busy_buffers_size": true,
	"fastcgi_temp_file_write_size": true, "fastcgi_connect_timeout": true, "fastcgi_send_timeout": true, "include": true, "try_files": true,
}

// knownIncludes are the stock files a configuration includes for PHP,
// MIME types and TLS options; they hold no access rules.
var knownIncludes = regexp.MustCompile(`^(/etc/nginx/)?(fastcgi_params|fastcgi\.conf|mime\.types|snippets/fastcgi-php\.conf|snippets/ssl-[a-z0-9-]+\.conf|letsencrypt/options-ssl-nginx\.conf|/etc/letsencrypt/options-ssl-nginx\.conf)$`)

var (
	// A rewrite value may hold only what both servers read the same way:
	// no white space, no quote, no backslash before a non-ASCII byte.
	ruleText = regexp.MustCompile(`^[\x21-\x7e]+$`)
	// Variables a replacement may name, and what Apache calls them.
	replacementVars = map[string]string{"args": "%{QUERY_STRING}", "query_string": "%{QUERY_STRING}", "host": "%{HTTP_HOST}", "http_host": "%{HTTP_HOST}"}
	varRef          = regexp.MustCompile(`\$([a-z_]+|[0-9]|\{[a-z_]+\})`)
	httpsRedirect   = regexp.MustCompile(`^https://(\$host|\$server_name|\$http_host|[a-z0-9.-]+)\$request_uri$`)
	phpSocket       = regexp.MustCompile(`php-?([5-8])\.?([0-9])`)
	// After mapping, a $ may only start a back-reference ($1 to $9).
	onlyBackReferences = regexp.MustCompile(`^[^$]*(\$[0-9][^$]*)*$`)
)

// Apply puts the conversion into the website model: its rules, its PHP
// settings, and every refused or noted line. A refusal makes the site not
// Native: it does not move until a person deals with that line. The model
// holds no lock, so a setting PHP_ADMIN_VALUE locked does not move there,
// as a .htaccess's php_admin lines do not (Site.HtaccessSettings): it
// would become one the website's own code may change.
func (c Conversion) Apply(site *sitemodel.Site) {
	site.Rules.Rewrites = append([]string{}, c.Rewrites...)
	site.Rules.Redirects = append([]sitemodel.Redirect{}, c.Redirects...)
	site.Rules.Folders = append([]string{}, c.Folders...)
	site.Rules.Native = len(c.Refused) == 0
	for _, s := range c.PHPValue.Settings {
		where := fmt.Sprintf("%s line %d", s.File, s.Line)
		if s.Admin {
			site.Skip("php", "The PHP setting "+clip(s.Name)+" (fastcgi_param PHP_ADMIN_VALUE) is one only the old server's administrator could set; it does not move to the website's own settings.", where)
			continue
		}
		site.AddSetting(s.Name, s.Value, where)
	}
	for _, item := range PHPValueItems(c.PHPValue) {
		site.Skip(item.Part, item.Text, item.Where)
	}
	for _, w := range c.PHPValue.Warnings {
		site.Skip("php", w.Reason, fmt.Sprintf("%s line %d", w.File, w.Line))
	}
	for _, item := range c.Refused {
		site.Skip(item.Part, "Not moved: "+item.Text, item.Where)
	}
	for _, item := range c.Notes {
		site.Skip(item.Part, item.Text, item.Where)
	}
}

type converter struct {
	file string
	// files are the files nginx -T dumped by name (nil: none), which
	// nginx's http block is read from.
	files map[string]*NginxFile
	c     Conversion
	// params is what the converter tracks of each of phpParams, by its index
	// there; serverParams says the server level sets fastcgi_param lines of
	// its own, of any name.
	params       [len(phpParams)]phpParam
	serverParams bool
	// http is what nginx's http block hands a server that sets no
	// fastcgi_param, read once a PHP location needs it.
	http *httpParams
	// late are the front-controller rules, which come last.
	late []string
	// rules are every rule before them, in file order.
	rules []string
}

func (v *converter) at(line int) string { return fmt.Sprintf("%s line %d", v.file, line) }

func (v *converter) refuse(d *Directive, label, why string) {
	if label == "" {
		label = d.Name
	}
	v.c.Refused = append(v.c.Refused, sitemodel.Item{Part: "rule", Text: label + ": " + why, Where: v.at(d.Line)})
}

func (v *converter) note(d *Directive, text string) {
	v.c.Notes = append(v.c.Notes, sitemodel.Item{Part: "rule", Text: d.Name + ": " + text, Where: v.at(d.Line)})
}

// ConvertNginx converts one server block.
func ConvertNginx(s Server) Conversion { return convertNginx(s, nil) }

// convertNginx converts one server block; files are the files nginx -T
// dumped by name, which the block's includes are read from when it sits in
// front of another web server (nil: none read).
func convertNginx(s Server, files map[string]*NginxFile) Conversion {
	v := &converter{file: s.File, files: files}
	// nginx merges the server level into a location whatever the order.
	for _, d := range s.Body {
		switch {
		case d.Name == "fastcgi_param":
			v.serverParams = true
			if i := phpParamOf(d); i >= 0 {
				v.params[i].server = d
			}
		case d.Name == "include" && len(d.Args) == 1 && paramIncludes.MatchString(d.Args[0]):
			v.serverParams = true
		}
	}
	for _, d := range s.Body {
		switch d.Name {
		case "root", "server_name":
		case "index":
			v.index(d)
		case "ssl_certificate", "ssl_certificate_key":
			if len(d.Args) == 1 {
				if v.c.TLS == nil {
					v.c.TLS = &TLSFiles{}
				}
				if d.Name == "ssl_certificate" {
					v.c.TLS.Certificate = d.Args[0]
				} else {
					v.c.TLS.Key = d.Args[0]
				}
			}
		case "include":
			v.include(d)
		case "rewrite":
			if rule, ok := v.rewrite(d, ""); ok {
				v.rules = append(v.rules, rule...)
			}
		case "return":
			if len(d.Args) == 2 && (d.Args[0] == "301" || d.Args[0] == "302") && httpsRedirect.MatchString(d.Args[1]) {
				v.c.HTTPSRedirect = true
				v.c.Notes = append(v.c.Notes, sitemodel.Item{Part: "rule", Text: "The old server sent every http request to https. Turn on Always use HTTPS on the website's page once it has a certificate.", Where: v.at(d.Line)})
				continue
			}
			v.refuse(d, "", "a return for the whole server is not converted; only http to https is.")
		case "location":
			v.location(d)
		case "fastcgi_param":
			v.fastcgiParam(d)
		default:
			if text, ok := harmless[d.Name]; ok {
				if text != "" {
					v.note(d, text)
				}
				continue
			}
			v.refuse(d, "", "Sifruno does not convert this directive, so the site would behave differently here.")
		}
	}
	if rules := append(v.rules, v.late...); len(rules) > 0 {
		v.c.Rewrites = append([]string{"RewriteEngine On"}, rules...)
	}
	v.phpValue()
	v.c.Front = frontOf(s, files)
	return v.c
}

// paramIncludes are the stock files that set fastcgi_param lines.
var paramIncludes = regexp.MustCompile(`^(/etc/nginx/)?(fastcgi_params|fastcgi\.conf|snippets/fastcgi-php\.conf)$`)

// phpParams are the fastcgi_param names PHP-FPM reads PHP settings from,
// in the order it applies them, and how each one's value is read
// (php-src PHP-8.3): init_request_info in sapi/fpm/fpm/fpm_main.c parses
// PHP_VALUE and then PHP_ADMIN_VALUE with the same zend_parse_ini_string
// call, and fastcgi_ini_parser hands each entry to fpm_php_apply_defines_ex
// (sapi/fpm/fpm/fpm_php.c), PHP_VALUE's with ZEND_INI_USER and
// PHP_ADMIN_VALUE's with ZEND_INI_SYSTEM, which locks the setting
// (htaccess.PHPAdminValueSettings). PHP-FPM keeps the last param of each
// name nginx hands it (fcgi_hash_set in main/fastcgi.c puts a later value
// over an earlier one of the same name), and nginx hands on a level's
// fastcgi_param lines by level, whatever their names (inherited), so a
// location that sets either one sets fastcgi_param.
var phpParams = [...]struct {
	name string
	read func(file string, line int, value string) htaccess.PHPINI
}{
	{"PHP_VALUE", htaccess.PHPValueSettings},
	{"PHP_ADMIN_VALUE", htaccess.PHPAdminValueSettings},
}

// phpParamOf is the index in phpParams of the name a fastcgi_param line
// with a value sets, or -1.
func phpParamOf(d *Directive) int {
	if len(d.Args) < 2 {
		return -1
	}
	for i, p := range phpParams {
		if d.Args[0] == p.name {
			return i
		}
	}
	return -1
}

// phpParam is what the converter tracks of one of phpParams: its lines at
// the server level and in the server's locations, in file order; server,
// the server level's last one; reaching, the one each PHP location hands
// PHP (nil for none); and httpUnknown, set when a PHP location takes the
// http block's lines and Sifruno could not read the block whole after the
// last line of this name.
type phpParam struct {
	lines       []*Directive
	server      *Directive
	reaching    []*Directive
	httpUnknown bool
}

// differentPHP is the note on each line of a param of phpParams, named
// name, of a site whose PHP locations hand PHP different ones.
func differentPHP(name string) string {
	return "The PHP locations hand PHP different fastcgi_param " + name + " settings, so none of them is carried; set them again in the website's PHP settings."
}

// phpValue reads what each of phpParams that reaches the site's PHP sets
// (phpParam), and lays PHP_ADMIN_VALUE's settings over PHP_VALUE's, as
// PHP-FPM applies them (htaccess.PHPValueAndAdmin).
func (v *converter) phpValue() {
	v.c.PHPValue = htaccess.PHPValueAndAdmin(v.phpParam(0), v.phpParam(1))
}

// phpParam reads the line of phpParams[i] that reaches the site's PHP,
// when every PHP location hands PHP the same one, and notes each other
// line of that name. nginx's http block's lines are the site's only when
// it has a PHP location: a block with none (the http-to-https one beside
// it) hands PHP nothing, and a note there would contradict the site's.
func (v *converter) phpParam(i int) htaccess.PHPINI {
	p, name := &v.params[i], phpParams[i].name
	var reaching *Directive
	same := true
	for j, d := range p.reaching {
		if j == 0 {
			reaching = d
		} else if d != reaching && (d == nil || reaching == nil || d.Args[1] != reaching.Args[1]) {
			same = false
		}
	}
	var http []placed
	if len(p.reaching) > 0 {
		http = v.httpLevel()[i].lines
	}
	for _, h := range http {
		switch {
		case !same && slices.Contains(p.reaching, h.d):
			v.c.Notes = append(v.c.Notes, sitemodel.Item{Part: "php", Text: differentPHP(name), Where: h.at()})
		case !slices.Contains(p.reaching, h.d):
			v.c.Notes = append(v.c.Notes, sitemodel.Item{Part: "php", Text: v.httpMissed(i, h, http), Where: h.at()})
		}
	}
	if p.httpUnknown {
		u := v.http[i]
		v.c.Notes = append(v.c.Notes, sitemodel.Item{Part: "php", Text: u.unread.d.Name + ": " + u.why + ", so the fastcgi_param " + name + " nginx's http block hands the website's PHP (a PHP location of the website sets no fastcgi_param of its own, and nor does its server block) is not known, and none from the http block is carried. If the website needs PHP settings the old server set there, set them again in the website's PHP settings.", Where: u.unread.at()})
	}
	if !same {
		for _, d := range p.lines {
			v.c.Notes = append(v.c.Notes, sitemodel.Item{Part: "php", Text: differentPHP(name), Where: v.at(d.Line)})
		}
		return htaccess.PHPINI{}
	}
	for _, d := range p.lines {
		switch {
		case slices.Contains(p.reaching, d):
		case len(p.reaching) == 0:
			v.c.Notes = append(v.c.Notes, sitemodel.Item{Part: "php", Text: "This fastcgi_param " + name + " is not carried: no location of the site hands requests to PHP, so it did nothing there.", Where: v.at(d.Line)})
		default:
			v.c.Notes = append(v.c.Notes, sitemodel.Item{Part: "php", Text: "This fastcgi_param " + name + " is not carried: it never reached the website's PHP, because the PHP location hands PHP its own fastcgi_param lines (nginx then leaves the server's out) or a later " + name + " takes its place.", Where: v.at(d.Line)})
		}
	}
	if reaching == nil {
		return htaccess.PHPINI{}
	}
	file := v.file
	if j := slices.IndexFunc(http, func(h placed) bool { return h.d == reaching }); j >= 0 {
		file = http[j].file
	}
	return phpParams[i].read(file, reaching.Line, reaching.Args[1])
}

// httpMissed says why a line of phpParams[i] in nginx's http block, one
// of http, reached none of the site's PHP locations.
func (v *converter) httpMissed(i int, p placed, http []placed) string {
	name := phpParams[i].name
	notCarried := "This fastcgi_param " + name + " in nginx's http block is not carried: "
	switch {
	case p.d != http[len(http)-1].d:
		return notCarried + "a later fastcgi_param " + name + " in the http block takes its place, so it never reached the website's PHP."
	case v.params[i].httpUnknown:
		return notCarried + "Sifruno could not read the http block whole after it (" + v.http[i].unread.at() + "), where a later " + name + " may take its place, so what reached the website's PHP is not known."
	case v.serverParams:
		return notCarried + "the website's server block sets fastcgi_param lines of its own, so nginx hands the PHP location those and leaves the http block's out; it never reached the website's PHP."
	default:
		return notCarried + "the website's PHP location sets fastcgi_param lines of its own (include fastcgi_params sets some), so nginx leaves the http block's out; it never reached the website's PHP."
	}
}

// httpParams are nginx's http block's lines of each of phpParams, by its
// index there.
type httpParams [len(phpParams)]httpParam

// httpParam are the fastcgi_param lines of one of phpParams in nginx's
// http block, in the order nginx reads them, includes and all. unread is
// where, after the last of them, Sifruno could not read the block on, and
// why: a later line of that name may be there.
type httpParam struct {
	lines  []placed
	unread *placed
	why    string
}

// maxHTTPWork bounds reading nginx's http block: the directives read and
// the dumped file names an include's mask is matched against, includes and
// all.
const maxHTTPWork = 20000

// httpLevel reads nginx's http block once.
func (v *converter) httpLevel() *httpParams {
	if v.http == nil {
		h := readHTTP(v.files)
		v.http = &h
	}
	return v.http
}

// inherited is the line of phpParams[i] a PHP location that sets no
// fastcgi_param of its own hands PHP: the server level's last one when the
// server sets any fastcgi_param, of any name, else nginx's http block's
// last one. nginx merges each level's fastcgi_param lines into the next
// only when the next sets none ("if and only if there are no fastcgi_param
// directives defined on the current level", nginx.org/en/docs/http/ngx_http_fastcgi_module.html#fastcgi_param):
// ngx_http_fastcgi_merge_loc_conf in src/http/modules/ngx_http_fastcgi_module.c
// takes the outer level's params_source only while its own is NULL, and
// ngx_http_merge_servers in src/http/ngx_http.c merges the http level into
// each server and then the server into its locations. A location inside
// another is refused before it gets here, so no enclosing location is
// between them.
func (v *converter) inherited(i int) *Directive {
	if v.serverParams {
		return v.params[i].server
	}
	h := &v.httpLevel()[i]
	if h.unread != nil {
		v.params[i].httpUnknown = true
		return nil
	}
	if n := len(h.lines); n > 0 {
		return h.lines[n-1].d
	}
	return nil
}

// readHTTP reads nginx's http block from the files nginx -T dumped. nginx
// reads one http block (ngx_http_block in src/http/ngx_http.c answers "is
// duplicate" to a second), in the main context, so it is the one http
// directive at the top of a dumped file; with none, or more than one,
// nothing is read. Every server block with a PHP location is one of its
// servers: location and fastcgi_pass are http directives, allowed only in
// a server or a location (the command tables of
// src/http/ngx_http_core_module.c and ngx_http_fastcgi_module.c). Its
// fastcgi_param lines are the ones written in it and at the top of the
// files its includes read, in the order nginx reads them, wherever they
// sit among its server blocks: ngx_http_block merges the http level into
// each server once the whole block is read. The stock files a
// configuration includes (knownIncludes) set no PHP_VALUE or
// PHP_ADMIN_VALUE and are not read, as in a location.
func readHTTP(files map[string]*NginxFile) httpParams {
	var h httpParams
	var names []string
	var blocks []placed
	for name, f := range files {
		names = append(names, name)
		for _, d := range f.Directives {
			if d.Name == "http" && d.HasBlock {
				blocks = append(blocks, placed{name, d})
			}
		}
	}
	if len(blocks) != 1 {
		return h
	}
	sort.Strings(names)
	r := &httpReader{files: files, names: names, h: &h}
	r.read(blocks[0].file, blocks[0].d.Block, 0)
	return h
}

type httpReader struct {
	files map[string]*NginxFile
	names []string
	h     *httpParams
	work  int
}

// stop records where reading stopped for each of phpParams, unless an
// earlier stop since its last line already says so.
func (r *httpReader) stop(p placed, why string) {
	for i := range r.h {
		if r.h[i].unread == nil {
			r.h[i].unread, r.h[i].why = &p, why
		}
	}
}

// read reads a list of the http block's directives as nginx reads them,
// and answers false once past maxHTTPWork.
func (r *httpReader) read(file string, list []*Directive, depth int) bool {
	for _, d := range list {
		if r.work++; r.work > maxHTTPWork {
			r.stop(placed{file, d}, "nginx's http block, with its includes, holds more than "+strconv.Itoa(maxHTTPWork)+" lines, more than Sifruno reads")
			return false
		}
		switch {
		case d.Name == "fastcgi_param" && phpParamOf(d) >= 0:
			// php-fpm keeps the last line of each name, so what stopped
			// reading before this one cannot change what PHP got of it.
			h := &r.h[phpParamOf(d)]
			h.lines = append(h.lines, placed{file, d})
			h.unread, h.why = nil, ""
		case d.Name != "include":
		case len(d.Args) == 1 && knownIncludes.MatchString(d.Args[0]):
		case len(d.Args) != 1:
			r.stop(placed{file, d}, "it does not name one file")
		case depth >= maxIncludeDepth:
			r.stop(placed{file, d}, "includes nest more than "+strconv.Itoa(maxIncludeDepth)+" deep here, more than Sifruno reads")
		default:
			if strings.ContainsAny(d.Args[0], "*?[") {
				r.work += len(r.names)
			}
			names, ok := includeFiles(d.Args[0], r.files, r.names)
			if !ok {
				r.stop(placed{file, d}, "the file it names is not in nginx -T's answer")
				continue
			}
			for _, n := range names {
				if !r.read(n, r.files[n].Directives, depth+1) {
					return false
				}
			}
		}
	}
	return true
}

func (p placed) at() string { return fmt.Sprintf("%s line %d", p.file, p.d.Line) }

// includeFiles names the dumped files an include reads, in the order
// nginx reads them. nginx -T's answer holds every file nginx read
// (nginx.org/en/docs/switches.html); nginx reads a mask's files in name
// order, and a relative name below its configuration folder, /etc/nginx on
// the distributions' packages (ngx_conf_include in
// src/core/ngx_conf_file.c). A mask that matches none of the dumped files
// made nginx read nothing; ok is false for a file the answer does not
// hold, or a mask that is not one.
func includeFiles(name string, files map[string]*NginxFile, names []string) ([]string, bool) {
	if !strings.HasPrefix(name, "/") {
		name = "/etc/nginx/" + name
	}
	if !strings.ContainsAny(name, "*?[") {
		if _, ok := files[name]; !ok {
			return nil, false
		}
		return []string{name}, true
	}
	if _, err := path.Match(name, ""); err != nil {
		return nil, false
	}
	var out []string
	for _, n := range names {
		if ok, _ := path.Match(name, n); ok {
			out = append(out, n)
		}
	}
	return out, true
}

// PHPValueItems are the PHP_VALUE and PHP_ADMIN_VALUE settings that do
// not carry, as items, each naming its fastcgi_param. Its Warnings, the
// files PHP ran before or after every script, are the caller's: a move
// keeps them until a person accepts them.
func PHPValueItems(p htaccess.PHPINI) []sitemodel.Item {
	var out []sitemodel.Item
	for _, list := range []struct {
		param string
		lines []htaccess.FileWarning
	}{{"PHP_VALUE", p.NotCarried}, {"PHP_ADMIN_VALUE", p.AdminNotCarried}} {
		for _, w := range list.lines {
			text := "A line of fastcgi_param " + list.param + " is not carried: " + w.Reason + "."
			if w.Directive != "" {
				text = "The PHP setting " + clip(w.Directive) + " (fastcgi_param " + list.param + ") is not carried: " + w.Reason
				if !strings.HasSuffix(text, ".") {
					text += "."
				}
			}
			out = append(out, sitemodel.Item{Part: "php", Text: text, Where: fmt.Sprintf("%s line %d", w.File, w.Line)})
		}
	}
	return out
}

func (v *converter) index(d *Directive) {
	for _, a := range d.Args {
		if a != "index.php" && a != "index.html" && a != "index.htm" {
			v.note(d, "the index file "+clip(a)+" is not carried; this server serves index.php and index.html.")
		}
	}
}

func (v *converter) include(d *Directive) bool {
	if len(d.Args) == 1 && knownIncludes.MatchString(d.Args[0]) {
		return true
	}
	v.refuse(d, "", "the file it names was not read, so what it does on the old server is unknown.")
	return false
}

// fastcgiParam records a line of one of phpParams at the server level or
// in a location.
func (v *converter) fastcgiParam(d *Directive) {
	if i := phpParamOf(d); i >= 0 {
		v.params[i].lines = append(v.params[i].lines, d)
	}
}

// location converts one location block by what it does.
func (v *converter) location(d *Directive) {
	mod, path := "", ""
	switch len(d.Args) {
	case 1:
		path = d.Args[0]
	case 2:
		mod, path = d.Args[0], d.Args[1]
	default:
		v.refuse(d, "location", "its form is not one nginx documents.")
		return
	}
	label := "location " + strings.TrimSpace(mod+" "+clip(path))
	if mod == "" && strings.HasPrefix(path, "@") {
		v.refuse(d, "location "+clip(path), "named locations are not converted.")
		return
	}
	if mod != "" && mod != "=" && mod != "~" && mod != "~*" && mod != "^~" {
		v.refuse(d, label, "its form is not one nginx documents.")
		return
	}
	regex := mod == "~" || mod == "~*"
	if !regex && !strings.HasPrefix(path, "/") {
		v.refuse(d, label, "the path does not start with /.")
		return
	}
	if regex && !ruleText.MatchString(path) {
		v.refuse(d, label, "the pattern holds spaces or other characters a rewrite rule cannot carry.")
		return
	}
	// What the block does decides the conversion.
	var denies, returns, rewrites, tries, php, others []*Directive
	for _, c := range d.Block {
		switch {
		case c.Name == "location":
			v.refuse(c, "location", "a location inside another location is not converted.")
			return
		case c.Name == "deny" && len(c.Args) == 1 && c.Args[0] == "all":
			denies = append(denies, c)
		case c.Name == "return":
			returns = append(returns, c)
		case c.Name == "rewrite":
			rewrites = append(rewrites, c)
		case c.Name == "try_files":
			tries = append(tries, c)
		case c.Name == "fastcgi_pass":
			php = append(php, c)
		default:
			others = append(others, c)
		}
	}
	if len(php) > 0 {
		v.php(d, label, php[0], d.Block)
		return
	}
	for _, c := range others {
		if text, ok := harmless[c.Name]; ok {
			if text != "" {
				v.note(c, text)
			}
			continue
		}
		switch c.Name {
		case "index":
			v.index(c)
		case "fastcgi_param":
			v.fastcgiParam(c)
		case "include":
			v.include(c)
		case "auth_basic", "auth_basic_user_file":
			v.refuse(c, "", "password-protected folders in nginx are not converted yet; the folder would open to everyone.")
			return
		case "allow", "deny":
			v.refuse(c, "", "address lists in nginx are not converted yet; the folder would open to everyone.")
			return
		case "proxy_pass":
			v.refuse(c, "", "nginx passes these requests on to another program ("+clip(strings.Join(c.Args, " "))+"); Sifruno moves the files a web server serves, and a website nginx passes on to Apache.")
			return
		default:
			v.refuse(c, "", "Sifruno does not convert this directive, so the site would behave differently here.")
			return
		}
	}
	closed := len(denies) > 0
	for _, r := range returns {
		if len(r.Args) == 1 && (r.Args[0] == "403" || r.Args[0] == "404") {
			closed = true
			if r.Args[0] == "404" && !regex {
				v.c.Notes = append(v.c.Notes, sitemodel.Item{Part: "rule", Text: "The folder " + clip(path) + " answered 404 there; here it is closed and answers 403.", Where: v.at(r.Line)})
			}
			continue
		}
		v.redirect(d, mod, path, r)
	}
	if closed {
		v.close(d, label, mod, path)
	}
	cond, ok := v.condition(d, label, mod, path)
	if !ok {
		return
	}
	for _, r := range rewrites {
		if rule, ok := v.rewrite(r, cond); ok {
			v.rules = append(v.rules, rule...)
		}
	}
	for _, t := range tries {
		v.tryFiles(t, cond)
	}
}

// close makes a location that refuses everyone a closed folder, or for a
// pattern a rule that answers 403.
func (v *converter) close(d *Directive, label, mod, path string) {
	if (mod == "" || mod == "^~") && olsweb.ValidFolderPath(path) {
		v.c.Folders = append(v.c.Folders, path)
		return
	}
	pattern, ok := perDirectory(mod, path, true)
	if !ok {
		v.refuse(d, label, "it closes a path this server cannot close as it is.")
		return
	}
	v.rules = append(v.rules, "RewriteRule "+pattern+" - "+flags(mod, "F", "L"))
}

// redirect converts a 3xx return in a location.
func (v *converter) redirect(d *Directive, mod, path string, r *Directive) {
	status := 0
	if len(r.Args) == 2 {
		status, _ = strconv.Atoi(r.Args[0])
	}
	if status != 301 && status != 302 && status != 303 && status != 307 && status != 308 {
		v.refuse(r, "", "only a redirect (301, 302, 303, 307 or 308 with a target) or 403 and 404 are converted.")
		return
	}
	target := r.Args[1]
	if mod == "=" && (status == 301 || status == 302) && olsweb.ValidRedirectPath(path) {
		if _, ok := olsweb.ParseRedirectTarget(target, false); ok {
			v.c.Redirects = append(v.c.Redirects, sitemodel.Redirect{Path: path, Target: target, Status: status})
			return
		}
	}
	replacement, ok := v.replacement(r, target)
	if !ok {
		return
	}
	pattern, ok := perDirectory(mod, path, false)
	if !ok {
		v.refuse(r, "", "the location's path cannot be matched the same way here.")
		return
	}
	v.rules = append(v.rules, "RewriteRule "+pattern+" "+replacement+" "+flags(mod, "R="+strconv.Itoa(status), "L"))
}

// condition is the RewriteCond that keeps a rule to its location.
func (v *converter) condition(d *Directive, label, mod, path string) (string, bool) {
	switch {
	case mod == "" && path == "/":
		return "", true
	case mod == "" || mod == "^~":
		return "RewriteCond %{REQUEST_URI} ^" + regexp.QuoteMeta(path), ruleText.MatchString(path)
	case mod == "=":
		return "RewriteCond %{REQUEST_URI} ^" + regexp.QuoteMeta(path) + "$", ruleText.MatchString(path)
	}
	cond := "RewriteCond %{REQUEST_URI} " + path
	if mod == "~*" {
		cond += " [NC]"
	}
	return cond, true
}

// perDirectory turns a location's path or an nginx pattern into a pattern
// for the document root's .htaccess, where the path has no leading slash.
// An exact or prefix path is quoted; a pattern anchored at "^/" loses the
// slash; with loose, a pattern that starts with "/" matches at the start
// or after any slash.
func perDirectory(mod, path string, loose bool) (string, bool) {
	switch mod {
	case "=":
		return "^" + regexp.QuoteMeta(strings.TrimPrefix(path, "/")) + "$", ruleText.MatchString(path)
	case "", "^~":
		return "^" + regexp.QuoteMeta(strings.TrimPrefix(path, "/")), ruleText.MatchString(path)
	}
	switch {
	case !ruleText.MatchString(path):
		return "", false
	case strings.HasPrefix(path, "^/"):
		return "^" + path[2:], true
	case strings.HasPrefix(path, "^"):
		return "", false
	case strings.HasPrefix(path, "/") && loose:
		return "(^|/)" + path[1:], true
	case strings.HasPrefix(path, "/"):
		return "", false
	}
	return path, true
}

func flags(mod string, list ...string) string {
	if mod == "~*" {
		list = append(list, "NC")
	}
	return "[" + strings.Join(list, ",") + "]"
}

// rewrite converts one rewrite directive; cond, when set, goes before it.
func (v *converter) rewrite(d *Directive, cond string) ([]string, bool) {
	if len(d.Args) != 2 && len(d.Args) != 3 {
		v.refuse(d, "", "it does not have a pattern, a replacement and at most one flag.")
		return nil, false
	}
	if !strings.HasPrefix(d.Args[0], "^/") || !ruleText.MatchString(d.Args[0]) {
		v.refuse(d, "", "only patterns that start with ^/ are converted, so the rule matches here exactly what it matched there.")
		return nil, false
	}
	pattern := "^" + d.Args[0][2:]
	replacement, ok := v.replacement(d, d.Args[1])
	if !ok {
		return nil, false
	}
	var fl []string
	switch flag := ""; {
	case len(d.Args) == 3:
		flag = d.Args[2]
		switch flag {
		case "last", "break":
			fl = []string{"L"}
		case "redirect":
			fl = []string{"R=302", "L"}
		case "permanent":
			fl = []string{"R=301", "L"}
		default:
			v.refuse(d, "", "the flag "+clip(flag)+" is not one nginx documents.")
			return nil, false
		}
	case strings.HasPrefix(replacement, "http://") || strings.HasPrefix(replacement, "https://"):
		fl = []string{"R=302", "L"}
	}
	// nginx adds the request's own query after a replacement's; Apache
	// drops it unless asked.
	if strings.Contains(replacement, "?") && !strings.HasSuffix(replacement, "?") {
		fl = append(fl, "QSA")
	}
	rule := "RewriteRule " + pattern + " " + replacement
	if len(fl) > 0 {
		rule += " [" + strings.Join(fl, ",") + "]"
	}
	if cond != "" {
		return []string{cond, rule}, true
	}
	return []string{rule}, true
}

// replacement maps an nginx replacement's variables to Apache's, refusing
// one it cannot map.
func (v *converter) replacement(d *Directive, s string) (string, bool) {
	if !ruleText.MatchString(s) || strings.ContainsAny(s, "%\\") {
		v.refuse(d, "", "the replacement holds spaces, % or \\, which a rewrite rule here reads differently.")
		return "", false
	}
	failed := ""
	out := varRef.ReplaceAllStringFunc(s, func(ref string) string {
		name := strings.Trim(ref[1:], "{}")
		if len(name) == 1 && name[0] >= '0' && name[0] <= '9' {
			return "$" + name
		}
		if mapped, ok := replacementVars[name]; ok {
			return mapped
		}
		failed = name
		return ref
	})
	if failed != "" {
		v.refuse(d, "", "the variable $"+clip(failed)+" has no equivalent here.")
		return "", false
	}
	if !onlyBackReferences.MatchString(out) {
		v.refuse(d, "", "the replacement holds a $ that is not a variable.")
		return "", false
	}
	return out, true
}

// tryFiles converts try_files: $uri and $uri/ become "not a file" and
// "not a folder" conditions, and the last value the rule they lead to.
func (v *converter) tryFiles(d *Directive, cond string) {
	if len(d.Args) < 2 {
		v.refuse(d, "", "it does not name what to try and a fallback.")
		return
	}
	var conds []string
	for _, a := range d.Args[:len(d.Args)-1] {
		switch a {
		case "$uri":
			conds = append(conds, "RewriteCond %{REQUEST_FILENAME} !-f")
		case "$uri/":
			conds = append(conds, "RewriteCond %{REQUEST_FILENAME} !-d")
		default:
			v.refuse(d, "", "it tries "+clip(a)+", which is not converted.")
			return
		}
	}
	last := d.Args[len(d.Args)-1]
	var rule string
	switch {
	case last == "=404":
		return // the web server's own behaviour
	case strings.HasPrefix(last, "/"):
		target, query, _ := strings.Cut(last, "?")
		target = strings.TrimSuffix(target, "$is_args$args")
		if !ruleText.MatchString(target) || strings.ContainsAny(target, "$%\\") {
			v.refuse(d, "", "its fallback "+clip(last)+" is not converted.")
			return
		}
		switch query {
		case "", "$args", "$query_string":
			rule = "RewriteRule ^ " + target + " [L]"
		case "q=$uri&$args", "q=$uri":
			rule = "RewriteRule ^(.*)$ " + target + "?q=/$1 [L,QSA]"
		default:
			v.refuse(d, "", "its fallback "+clip(last)+" is not converted.")
			return
		}
	default:
		v.refuse(d, "", "its fallback "+clip(last)+" is not converted.")
		return
	}
	if cond != "" {
		v.late = append(v.late, cond)
	}
	v.late = append(v.late, conds...)
	v.late = append(v.late, rule)
}

// php reads the PHP location: the site runs PHP, with the version its
// socket names, and its settings. Anything else in it is refused.
func (v *converter) php(d *Directive, label string, pass *Directive, block []*Directive) {
	v.c.PHP = true
	// The line of each of phpParams this location hands PHP: its own last
	// one when it sets any fastcgi_param itself, of any name, else what it
	// inherits.
	own, last := false, [len(phpParams)]*Directive{}
	for _, c := range block {
		switch {
		case c.Name == "fastcgi_param":
			own = true
			if i := phpParamOf(c); i >= 0 {
				last[i] = c
			}
		case c.Name == "include" && len(c.Args) == 1 && paramIncludes.MatchString(c.Args[0]):
			own = true
		}
	}
	for i := range v.params {
		if !own {
			last[i] = v.inherited(i)
		}
		v.params[i].reaching = append(v.params[i].reaching, last[i])
	}
	if len(pass.Args) == 1 {
		v.c.PHPPass = pass.Args[0]
		if m := phpSocket.FindStringSubmatch(pass.Args[0]); m != nil {
			v.c.PHPSource = "php" + m[1] + "." + m[2] + "-fpm"
		}
	}
	for _, c := range block {
		switch {
		case !phpLocation[c.Name] && harmless[c.Name] == "" && !isHarmless(c.Name):
			v.refuse(c, "", "the PHP location holds a directive Sifruno does not convert.")
		case c.Name == "include":
			v.include(c)
		case c.Name == "fastcgi_param":
			v.fastcgiParam(c)
		case c.Name == "try_files" && !(len(c.Args) == 2 && c.Args[0] == "$uri" && c.Args[1] == "=404"):
			v.refuse(c, "", "the PHP location's try_files is not the usual $uri =404.")
		}
	}
}

func isHarmless(name string) bool { _, ok := harmless[name]; return ok }

// clip keeps a value from the file to one short line in a message.
func clip(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if len(s) > 80 {
		s = s[:80] + "…"
	}
	return s
}

// Front is a server block that passes the website's requests on to
// another web server, as nginx in front of Apache does: Plesk's proxy mode
// (docs.plesk.com/en-US/obsidian/administrator-guide/web-servers/apache-and-nginx-web-servers-linux/apache-and-nginx-configuration-files.68678/),
// HestiaCP's nginx + Apache (github.com/hestiacp/hestiacp,
// install/deb/templates/web/nginx/default.tpl and default.stpl) and
// DirectAdmin's nginx_apache
// (docs.directadmin.com/webservices/nginx_apache/customizing-nginx-apache.html).
// Its catch-all, location / or, without one, the server's own try_files,
// hands what nginx does not answer itself to Scheme://Host:Port. Each line
// of the block is judged as a line in front of that server: one that only
// serves the same folder's files, passes to the same server, sets proxy
// headers, logs, compresses, sets caching headers or carries the
// certificate leaves the website as the server behind it makes it (a note
// at most); any other answered requests before that server saw them, and
// is refused. ServerSites carries the website as the Apache virtual
// host's when one for the same name listens there.
type Front struct {
	// Scheme is http or https, Host an IP address (IPv6 in brackets) or
	// localhost, and Port the port the catch-all passes requests to.
	Scheme string
	Host   string
	Port   int
	// Pass is the catch-all's proxy_pass value as written; Where its line.
	Pass, Where string
	// Unusable says why the target is not one address and port a virtual
	// host can be matched to (a variable, a socket, an upstream group's or
	// a host's name); Host is empty then and no line is judged.
	Unusable string
	// HTTPSRedirect is set when the block sends every request to https
	// before anything else answers it.
	HTTPSRedirect bool
	// Roots are the folders nginx serves the website's files from itself;
	// each must be the document root of the server behind it.
	Roots   []FrontRoot
	Refused []sitemodel.Item
	Notes   []sitemodel.Item
}

// FrontRoot is a folder nginx in front serves files from, as its root or
// alias line names it: the document root itself, or, with Under (a plain
// alias's prefix location), the folder at that path below it.
type FrontRoot struct {
	Directive, Folder, Under, Where string
}

// Bounds on judging one block in front: the directives read, includes
// and all, and how deep includes may nest.
const (
	maxFrontDirectives = 4000
	maxIncludeDepth    = 8
)

var (
	// proxyTarget is a proxy_pass to one address and port, with at most
	// the "/" that keeps the request's own path.
	proxyTarget = regexp.MustCompile(`^(https?)://(\[[0-9A-Fa-f:.]+\]|[0-9.]+|localhost)(?::([0-9]{1,5}))?/?$`)
	// proxyName is a proxy_pass to a name: an upstream group defined
	// elsewhere, or a host nginx looks up.
	proxyName = regexp.MustCompile(`^https?://[A-Za-z0-9._-]+(:[0-9]{1,5})?/?$`)
	// directAdminWebapps are the files DirectAdmin includes in every
	// site's server block so that phpMyAdmin and webmail answer under each
	// domain (forum.directadmin.com/goto/post?id=276375 shows one): the
	// panel's applications, not the website's.
	directAdminWebapps = map[string]bool{"/etc/nginx/webapps.conf": true, "/etc/nginx/webapps.ssl.conf": true}
	// frontFine set how nginx itself runs in front; they change no answer.
	// ssl_client_certificate is one while ssl_verify_client is refused
	// (harmless says why).
	frontFine = map[string]bool{
		"index": true, "internal": true, "ssl": true, "disable_symlinks": true, "ssl_certificate": true, "ssl_certificate_key": true,
		"ssl_client_certificate": true, "client_body_buffer_size": true, "client_body_timeout": true, "client_header_timeout": true, "send_timeout": true,
		"keepalive_requests": true, "large_client_header_buffers": true, "ssl_early_data": true, "ssl_buffer_size": true,
	}
)

// visitorHost are the Host headers that pass on the name the visitor asked
// for (nginx.org/en/docs/http/ngx_http_core_module.html#variables).
var visitorHost = map[string]bool{"$host": true, "$http_host": true, "$server_name": true, "$host:$server_port": true}

// frontChange ends a refusal of a line nginx answered requests with.
const frontChange = "before Apache saw them, so moving only Apache's website would change the website."

// placed is a directive and the file it is written in: an include brings
// in another file's lines.
type placed struct {
	file string
	d    *Directive
}

type frontJudge struct {
	f     *Front
	files map[string]*NginxFile
	names []string
	// named are the server's named locations; target is the catch-all's
	// backend as "scheme://host:port"; count the directives read.
	named  map[string]placed
	target string
	count  int
}

// frontOf judges a server block as nginx in front of another web server,
// or answers nil when its catch-all passes nothing on.
func frontOf(s Server, files map[string]*NginxFile) *Front {
	j := &frontJudge{f: &Front{}, files: files, named: map[string]placed{}}
	for name := range files {
		j.names = append(j.names, name)
	}
	sort.Strings(j.names)
	body := j.expand(s.File, s.Body, 0)
	var all, try *placed
	root := ""
	for i, p := range body {
		switch {
		case p.d.Name == "location" && len(p.d.Args) == 1 && p.d.Args[0] == "/" && all == nil:
			all = &body[i]
		case p.d.Name == "location" && len(p.d.Args) == 1 && strings.HasPrefix(p.d.Args[0], "@"):
			if _, seen := j.named[p.d.Args[0]]; !seen {
				j.named[p.d.Args[0]] = p
			}
		case p.d.Name == "try_files" && try == nil:
			try = &body[i]
		case p.d.Name == "root" && len(p.d.Args) == 1:
			root = p.d.Args[0]
		}
	}
	pass, ok := j.catchAll(all, try)
	if !ok {
		return nil
	}
	f := j.f
	f.Where, f.Pass = j.at(pass), clip(strings.Join(pass.d.Args, " "))
	scheme, host, port, why := proxyOf(pass.d.Args)
	if why != "" {
		f.Unusable = why
		return f
	}
	f.Scheme, f.Host, f.Port = scheme, host, port
	j.target = scheme + "://" + host + ":" + strconv.Itoa(port)
	for _, p := range body {
		j.serverLine(p, root)
	}
	return f
}

// catchAll finds the proxy_pass the website's requests reach: location
// /'s own, or the named location its try_files (or, without location /,
// the server's) falls back to.
func (j *frontJudge) catchAll(all, try *placed) (placed, bool) {
	fallback := func(t placed) (placed, bool) {
		if len(t.d.Args) == 0 {
			return placed{}, false
		}
		if n, ok := j.named[t.d.Args[len(t.d.Args)-1]]; ok {
			return passOf(n)
		}
		return placed{}, false
	}
	switch {
	case all != nil:
		if p, ok := passOf(*all); ok {
			return p, true
		}
		for _, c := range all.d.Block {
			if c.Name == "try_files" {
				return fallback(placed{all.file, c})
			}
		}
	case try != nil:
		return fallback(*try)
	}
	return placed{}, false
}

func passOf(loc placed) (placed, bool) {
	for _, c := range loc.d.Block {
		if c.Name == "proxy_pass" {
			return placed{loc.file, c}, true
		}
	}
	return placed{}, false
}

// proxyOf reads a proxy_pass target as scheme, host and port, or says why
// it is not one address and port.
func proxyOf(args []string) (scheme, host string, port int, why string) {
	if len(args) != 1 {
		return "", "", 0, "not one address"
	}
	v := args[0]
	switch {
	case strings.Contains(v, "$"):
		return "", "", 0, "a variable, so each request decides where it goes"
	case strings.Contains(v, "unix:"):
		return "", "", 0, "a socket, not an address and port"
	}
	m := proxyTarget.FindStringSubmatch(v)
	if m == nil {
		if proxyName.MatchString(v) {
			return "", "", 0, "a name (an upstream group or a host), not an address"
		}
		return "", "", 0, "an address with a path, which changes the requests on the way"
	}
	scheme, host = m[1], strings.ToLower(m[2])
	if host != "localhost" {
		a, err := netip.ParseAddr(strings.Trim(host, "[]"))
		if err != nil || a.Zone() != "" || a.Is6() != strings.HasPrefix(host, "[") {
			return "", "", 0, "not an address"
		}
		host = a.String()
		if a.Is6() {
			host = "[" + host + "]"
		}
	}
	port = 80
	if scheme == "https" {
		port = 443
	}
	if m[3] != "" {
		port, _ = strconv.Atoi(m[3])
		if port < 1 || port > 65535 {
			return "", "", 0, "not a port"
		}
	}
	return scheme, host, port, ""
}

func (j *frontJudge) at(p placed) string { return fmt.Sprintf("%s line %d", p.file, p.d.Line) }

func (j *frontJudge) refuse(p placed, label, why string) {
	if label == "" {
		label = p.d.Name
	}
	j.f.Refused = append(j.f.Refused, sitemodel.Item{Part: "rule", Text: label + ": " + why, Where: j.at(p)})
}

func (j *frontJudge) note(p placed, label, text string) {
	if label == "" {
		label = p.d.Name
	}
	j.f.Notes = append(j.f.Notes, sitemodel.Item{Part: "rule", Text: label + ": " + text, Where: j.at(p)})
}

// expand lists a block's directives with each include replaced by the
// lines of the files it names, as nginx reads them.
func (j *frontJudge) expand(file string, list []*Directive, depth int) []placed {
	var out []placed
	for _, d := range list {
		if j.count++; j.count > maxFrontDirectives {
			if j.count == maxFrontDirectives+1 {
				j.refuse(placed{file, d}, "", "the website's nginx configuration holds more than "+strconv.Itoa(maxFrontDirectives)+" lines, more than Sifruno reads for one website.")
			}
			return out
		}
		if d.Name == "include" {
			out = append(out, j.include(placed{file, d}, depth)...)
			continue
		}
		out = append(out, placed{file, d})
	}
	return out
}

// include reads the files an include names from nginx -T's dump, as nginx
// read them (includeFiles).
func (j *frontJudge) include(p placed, depth int) []placed {
	const notRead = "the file it names was not read, so what nginx did there in front of Apache is unknown."
	if len(p.d.Args) != 1 {
		j.refuse(p, "", notRead)
		return nil
	}
	name := p.d.Args[0]
	switch {
	case knownIncludes.MatchString(name):
		return nil
	case directAdminWebapps[name]:
		j.note(p, "", "DirectAdmin's own applications (phpMyAdmin, webmail), which every website on the old server answers under its address, are not carried; they belong to the old server's panel.")
		return nil
	case j.files == nil || depth >= maxIncludeDepth:
		j.refuse(p, "", notRead)
		return nil
	}
	names, ok := includeFiles(name, j.files, j.names)
	if !ok {
		j.refuse(p, "", notRead)
		return nil
	}
	var out []placed
	for _, n := range names {
		out = append(out, j.expand(n, j.files[n].Directives, depth+1)...)
	}
	return out
}

// serverLine judges one line of the server block; root is the server's.
func (j *frontJudge) serverLine(p placed, root string) {
	d := p.d
	switch d.Name {
	case "location":
		j.location(p, root)
	case "root":
		j.root(p)
	case "return":
		if len(d.Args) == 2 && (d.Args[0] == "301" || d.Args[0] == "302") && httpsRedirect.MatchString(d.Args[1]) {
			j.f.HTTPSRedirect = true
			j.f.Notes = append(j.f.Notes, sitemodel.Item{Part: "rule", Text: "The old server sent every http request to https. Turn on Always use HTTPS on the website's page once it has a certificate.", Where: j.at(p)})
			return
		}
		j.common(p)
	case "if":
		if antiReplay(d) {
			return
		}
		j.common(p)
	case "try_files":
		j.tryFiles(p)
	default:
		j.common(p)
	}
}

// antiReplay is HestiaCP's guard for TLS 1.3 early data
// (install/deb/nginx/0rtt-anti-replay.conf in github.com/hestiacp/hestiacp):
// it answers only requests sent in a handshake's early data that are not
// safe to replay, asking the browser to send them again.
func antiReplay(d *Directive) bool {
	if len(d.Block) != 1 || d.Block[0].Name != "return" {
		return false
	}
	r := d.Block[0].Args
	switch strings.Join(d.Args, " ") {
	case "($anti_replay = 307)":
		return len(r) == 2 && r[0] == "307" && r[1] == "https://$host$request_uri"
	case "($anti_replay = 425)":
		return len(r) == 1 && r[0] == "425"
	}
	return false
}

// location judges one location in front; root is the folder it inherits.
func (j *frontJudge) location(p placed, root string) {
	mod, path := "", ""
	switch len(p.d.Args) {
	case 1:
		path = p.d.Args[0]
	case 2:
		mod, path = p.d.Args[0], p.d.Args[1]
	default:
		j.refuse(p, "location", "its form is not one nginx documents.")
		return
	}
	label := "location " + strings.TrimSpace(mod+" "+clip(path))
	block := j.expand(p.file, p.d.Block, 0)
	// Plesk answers its site preview under every site through its own
	// web server on 127.0.0.1:8880 (as talk.plesk.com/threads/
	// proxy-mode-off-bug-and-problems-with-nginx-config.340032/ shows):
	// the panel's page, not the website's.
	if mod == "^~" && path == "/plesk-site-preview/" && preview(block) {
		j.note(p, label, "Plesk's site preview, a page of the old server's panel, is not carried.")
		return
	}
	if j.hidden(mod, path, block) {
		return
	}
	internal, passes, serves, refused := false, false, true, len(j.f.Refused)
	for _, c := range block {
		switch c.d.Name {
		case "internal":
			internal = true
		case "proxy_pass":
			passes, serves = true, false
		case "alias", "return", "rewrite", "fastcgi_pass", "uwsgi_pass", "scgi_pass", "grpc_pass", "memcached_pass":
			serves = false
		case "root":
			if len(c.d.Args) == 1 {
				root = c.d.Args[0]
			}
		}
	}
	for _, c := range block {
		switch c.d.Name {
		case "location":
			j.location(c, root)
		case "root":
			j.root(c)
		case "alias":
			j.alias(c, mod, path, internal)
		case "proxy_pass":
			j.pass(c)
		case "try_files":
			j.tryFiles(c)
		case "fastcgi_pass", "uwsgi_pass", "scgi_pass", "grpc_pass", "memcached_pass":
			j.refuse(c, "", "nginx handed these requests to "+clip(strings.Join(c.d.Args, " "))+" itself (PHP-FPM or another program) instead of passing them to Apache, so moving only Apache's website would change how they run.")
		default:
			j.common(c)
		}
	}
	if serves && !passes && root == "" && len(j.f.Refused) == refused {
		j.refuse(p, label, "nginx served these requests from its own default folder, not from Apache's, "+frontChange)
	}
}

// preview reports a block that only passes requests to Plesk's own web
// server.
func preview(block []placed) bool {
	pass := false
	for _, c := range block {
		switch {
		case c.d.Name == "proxy_pass":
			if len(c.d.Args) != 1 || c.d.Args[0] != "http://127.0.0.1:8880" {
				return false
			}
			pass = true
		case strings.HasPrefix(c.d.Name, "proxy_") || c.d.Name == "access_log":
		default:
			return false
		}
	}
	return pass
}

// hidden judges a location that closes hidden files and folders (names
// that start with a dot), as HestiaCP's template does for every site
// (location ~ /\.(?!well-known\/|file) { deny all; return 404; }) and
// DirectAdmin's for its own host. OpenLiteSpeed here closes every hidden
// name for every site but /.well-known/ itself (olsweb's denyRules), so
// such a location changes nothing: the move carries it as it is. It
// reports false for any other location.
func (j *frontJudge) hidden(mod, path string, block []placed) bool {
	if mod != "~" && mod != "~*" {
		return false
	}
	if _, ok := hiddenNames(path); !ok {
		return false
	}
	closes := false
	for _, c := range block {
		switch {
		case c.d.Name == "deny" && len(c.d.Args) == 1 && c.d.Args[0] == "all",
			c.d.Name == "return" && len(c.d.Args) == 1 && (c.d.Args[0] == "403" || c.d.Args[0] == "404"):
			closes = true
		case c.d.Name == "access_log" || c.d.Name == "log_not_found":
		default:
			return false
		}
	}
	return closes
}

// hiddenNames reads a pattern whose every match is a name that starts
// with a dot (/\.NAME, /\.(A|B), /(\.A|\.B)) and lists the names after the
// dot as written.
func hiddenNames(pattern string) ([]string, bool) {
	p := strings.TrimSuffix(pattern, "$")
	switch {
	case strings.HasPrefix(p, `/\.(`) && strings.HasSuffix(p, ")"):
		return strings.Split(p[4:len(p)-1], "|"), true
	case strings.HasPrefix(p, `/(`) && strings.HasSuffix(p, ")"):
		var names []string
		for _, a := range strings.Split(p[2:len(p)-1], "|") {
			name, ok := strings.CutPrefix(a, `\.`)
			if !ok {
				return nil, false
			}
			names = append(names, name)
		}
		return names, true
	case strings.HasPrefix(p, `/\.`) && len(p) > 3:
		return []string{p[3:]}, true
	}
	return nil, false
}

// common judges a line that is not a location, root, alias, proxy_pass or
// try_files.
func (j *frontJudge) common(p placed) {
	d := p.d
	switch {
	case d.Name == "proxy_set_header" && len(d.Args) == 2 && strings.EqualFold(d.Args[0], "Host") && !visitorHost[d.Args[1]]:
		// Apache picks the virtual host by the Host header; another name
		// there reached another of its websites.
		j.refuse(p, "", "nginx passed these requests to Apache under another name ("+clip(d.Args[1])+"), so Apache may have answered them as another website; moving only this website's virtual host could change the website.")
		return
	case strings.HasPrefix(d.Name, "proxy_") && d.Name != "proxy_pass":
		if d.Name == "proxy_cache" {
			j.note(p, "", "nginx's cache in front of Apache is not carried; OpenLiteSpeed answers every request itself.")
		}
		return
	case strings.HasPrefix(d.Name, "fastcgi_") && d.Name != "fastcgi_pass", frontFine[d.Name]:
		return
	case d.Name == "error_page":
		j.errorPage(p)
		return
	}
	if text, ok := harmless[d.Name]; ok {
		if text != "" {
			j.note(p, "", text)
		}
		return
	}
	switch d.Name {
	case "proxy_pass":
		j.pass(p)
	case "return":
		j.refuse(p, "", "nginx answered these requests itself (a redirect or a status of its own) "+frontChange)
	case "rewrite":
		j.refuse(p, "", "nginx rewrote these requests "+frontChange)
	case "if":
		j.refuse(p, "", "nginx decided on these requests by a condition "+frontChange)
	case "allow", "deny":
		j.refuse(p, "", "nginx let only some addresses in before Apache saw these requests; moving only Apache's website would open the folder to everyone.")
	case "auth_basic", "auth_basic_user_file", "auth_request", "satisfy":
		j.refuse(p, "", "nginx asked for a password before Apache saw these requests; moving only Apache's website would open the folder to everyone.")
	default:
		j.refuse(p, "", "Sifruno does not know what this line did in front of Apache, so moving only Apache's website could change the website.")
	}
}

// same reports a proxy_pass to the catch-all's backend.
func (j *frontJudge) same(p placed) bool {
	scheme, host, port, why := proxyOf(p.d.Args)
	return why == "" && scheme+"://"+host+":"+strconv.Itoa(port) == j.target
}

// fallsBack reports a named location that passes to the backend.
func (j *frontJudge) fallsBack(name string) bool {
	n, ok := j.named[name]
	if !ok {
		return false
	}
	p, ok := passOf(n)
	return ok && j.same(p)
}

func (j *frontJudge) pass(p placed) {
	if !j.same(p) {
		j.refuse(p, "", "nginx passed these requests on to "+clip(strings.Join(p.d.Args, " "))+", not to the website's Apache, "+frontChange)
	}
}

// tryFiles accepts nginx serving a file that exists from its folder and
// passing the request to the backend (or answering 404) when none does.
func (j *frontJudge) tryFiles(p placed) {
	args := p.d.Args
	if len(args) < 2 {
		j.refuse(p, "", "it does not name what to try and a fallback.")
		return
	}
	for _, a := range args[:len(args)-1] {
		if a != "$uri" && a != "$uri/" {
			j.refuse(p, "", "nginx tried "+clip(a)+" itself "+frontChange)
			return
		}
	}
	if last := args[len(args)-1]; last != "=404" && !j.fallsBack(last) {
		j.refuse(p, "", "when no file matches, nginx falls back to "+clip(last)+", not to Apache, "+frontChange)
	}
}

func (j *frontJudge) errorPage(p placed) {
	if len(p.d.Args) < 2 || !j.fallsBack(p.d.Args[len(p.d.Args)-1]) {
		j.refuse(p, "", "nginx answered errors with a page of its own, not Apache's, "+frontChange)
	}
}

func (j *frontJudge) root(p placed) {
	if len(p.d.Args) != 1 {
		j.refuse(p, "", "its form is not one nginx documents.")
		return
	}
	j.f.Roots = append(j.f.Roots, FrontRoot{Directive: p.d.Name, Folder: p.d.Args[0], Where: j.at(p)})
}

// alias accepts the internal location Plesk and DirectAdmin serve the
// document root's static files from when Apache asks (proxy_set_header
// X-Accel-Internal), and a plain prefix alias to the folder it names
// anyway; HestiaCP's error pages are the panel's.
func (j *frontJudge) alias(p placed, mod, path string, internal bool) {
	if len(p.d.Args) != 1 {
		j.refuse(p, "", "its form is not one nginx documents.")
		return
	}
	folder := p.d.Args[0]
	if want, ok := panelAliases[path]; ok && mod == "" && strings.HasSuffix(folder, want) {
		j.note(p, "location "+clip(path), "the old server's panel served its own pages there (statistics or error pages) from "+clip(folder)+"; they are not carried, and this server shows its own.")
		return
	}
	switch {
	case internal:
		j.f.Roots = append(j.f.Roots, FrontRoot{Directive: "alias", Folder: folder, Where: j.at(p)})
	case (mod == "" || mod == "^~") && strings.HasPrefix(path, "/"):
		j.f.Roots = append(j.f.Roots, FrontRoot{Directive: "alias", Folder: folder, Under: path, Where: j.at(p)})
	default:
		j.refuse(p, "", "nginx served these requests from another folder ("+clip(folder)+") "+frontChange)
	}
}
