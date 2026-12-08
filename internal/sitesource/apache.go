package sitesource

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"sifruno/internal/htaccess"
	"sifruno/internal/sitemodel"
)

// ApacheSite is one <VirtualHost> of an Apache configuration file: its
// names (ServerName first), its document root, the user its PHP runs as
// when the file says, the PHP handler's version, the TLS files, and the
// lines of the virtual host that do not move. .htaccess files in the
// document root are read by the copy's own scan (internal/htaccess).
type ApacheSite struct {
	File      string
	Line      int
	Names     []string
	Root      string
	User      string
	PHPSource string
	// PHPHandler is the first SetHandler or AddHandler that hands PHP to
	// PHP-FPM, as written ("proxy:unix:/run/php-fpm/www.sock|fcgi://localhost"),
	// so the caller can find the pool behind a socket that names no version.
	PHPHandler string
	// PHPValue is what the php_value, php_flag, php_admin_value and
	// php_admin_flag lines at the virtual host's top level set, for a site
	// whose PHP is mod_php, the one PHP that reads them (modPHP);
	// php_admin settings are locked (Admin), and ModPHP is set. It is
	// empty for any other site: its PHP lines are notes.
	PHPValue htaccess.PHPINI
	TLS      *TLSFiles
	// Addresses are the <VirtualHost> line's addresses as written,
	// lower-cased ("*:7080", "203.0.113.5:8080", "[::]:8443",
	// "_default_:443"): where nginx in front of Apache passes the site's
	// requests to (ServerSites).
	Addresses []string
	Refused   []sitemodel.Item
	Notes     []sitemodel.Item
	// caPath is the note on the virtual host's own SSLCACertificatePath
	// line, which Notes holds while no chain file is set; a chain file it
	// gets from elsewhere takes the note away (ApacheMain.Inherit).
	caPath *sitemodel.Item
}

// maxAddresses bounds the addresses read from one <VirtualHost> line.
const maxAddresses = 16

var (
	// A PHP-FPM handler names its socket or pool: php8.2-fpm, php82,
	// php-fpm/www.sock with the version elsewhere, ea-php82 on cPanel.
	apachePHP = regexp.MustCompile(`(?:ea-)?php-?([5-8])\.?([0-9])`)
	// Directives inside a virtual host that set what Sifruno sets itself
	// or only change logging; the rest of a virtual host is not carried.
	apacheHarmless = map[string]bool{
		"servername": true, "serveralias": true, "documentroot": true, "serveradmin": true, "errorlog": true, "customlog": true,
		"transferlog": true, "loglevel": true, "sslengine": true, "sslcertificatefile": true, "sslcertificatekeyfile": true,
		"sslprotocol": true, "sslciphersuite": true, "sslhonorcipherorder": true,
		"suexecusergroup": true, "assignuserid": true, "directoryindex": true, "options": true, "allowoverride": true,
		"protocols": true, "keepalive": true, "usecanonicalname": true, "header": true, "addhandler": true, "sethandler": true,
		"includeoptional": true,
		// SSLRequireSSL refuses plain http, which a TLS virtual host
		// never gets.
		"sslrequiressl": true,
	}
	// authorizationToPHP is the line Apache + PHP-FPM setups add so PHP
	// sees the browser's Authorization header, which mod_proxy_fcgi leaves
	// out (HestiaCP's templates, install/deb/templates/web/apache2/php-fpm/
	// default.tpl in github.com/hestiacp/hestiacp). It decides nothing
	// about who may read what.
	authorizationToPHP = regexp.MustCompile(`^Authorization \.\+ HTTP_AUTHORIZATION=\$0$|^Authorization "?\(\.\*\)"? HTTP_AUTHORIZATION=\$1$`)
	// panelAliases are the folders HestiaCP's Apache template maps next to
	// every site's own (default.tpl above): the statistics its panel makes
	// and the error pages it shows. They are the old server's, not the
	// website's.
	panelAliases = map[string]string{"/vstats/": "/stats/", "/error/": "/document_errors/"}
)

// ParseApache reads the virtual hosts of one Apache configuration file.
// Its syntax is .htaccess syntax (internal/htaccess's parser); a file with
// a structural problem is refused, as Apache refuses it.
func ParseApache(name string, data []byte) ([]ApacheSite, error) {
	f, err := htaccess.Parse(data)
	if err != nil {
		return nil, &ParseError{File: name, Line: 0, Reason: "the file is larger than 1 MiB"}
	}
	if len(f.Problems) > 0 {
		return nil, &ParseError{File: name, Line: f.Problems[0].Line, Reason: f.Problems[0].Reason}
	}
	var out []ApacheSite
	var walk func([]*htaccess.Node)
	walk = func(nodes []*htaccess.Node) {
		for _, n := range nodes {
			if n.Kind != htaccess.KindSection {
				continue
			}
			if strings.EqualFold(n.Name, "VirtualHost") {
				out = append(out, apacheSite(name, n))
				continue
			}
			if strings.EqualFold(n.Name, "IfModule") || strings.EqualFold(n.Name, "IfDefine") {
				walk(n.Children)
			}
		}
	}
	walk(f.Nodes)
	return out, nil
}

func apacheSite(file string, vh *htaccess.Node) ApacheSite {
	s := ApacheSite{File: file, Line: vh.Line}
	for _, a := range vh.Args {
		if len(s.Addresses) < maxAddresses && len(a) <= 64 {
			s.Addresses = append(s.Addresses, strings.ToLower(a))
		}
	}
	at := func(n *htaccess.Node) string { return fmt.Sprintf("%s line %d", file, n.Line) }
	var aliases []string
	// chain, ca and caPath are the virtual host's SSLCertificateChainFile,
	// SSLCACertificateFile and SSLCACertificatePath lines, if any.
	var chain, ca string
	var caPath *sitemodel.Item
	// php are the virtual host's PHP lines, and other the first line that
	// hands PHP files to a handler other than PHP-FPM's and mod_php's own.
	var php []phpLine
	var other *htaccess.Node
	var visit func([]*htaccess.Node, apacheScope)
	visit = func(nodes []*htaccess.Node, sc apacheScope) {
		for _, n := range nodes {
			name := strings.ToLower(n.Name)
			switch n.Kind {
			case htaccess.KindSection:
				switch name {
				case "directory", "files", "filesmatch", "location", "locationmatch", "directorymatch":
					visit(n.Children, sc.within(n))
				case "ifmodule", "ifdefine", "ifversion":
					inner := sc
					if inner.cond == nil {
						inner.cond = n
					}
					visit(n.Children, inner)
				case "if":
					// DirectAdmin hands only files that exist to PHP-FPM
					// (<If "-f %{REQUEST_FILENAME}"> around its AddHandler),
					// as its generated virtual hosts show
					// (forum.directadmin.com/goto/post?id=306996): a server
					// runs only scripts that exist anyway.
					if len(n.Args) == 1 && n.Args[0] == "-f %{REQUEST_FILENAME}" {
						visit(n.Children, sc.within(n))
						continue
					}
					s.Refused = append(s.Refused, sitemodel.Item{Part: "rule", Text: "<" + n.Name + ">: Sifruno does not convert this section of a virtual host.", Where: at(n)})
				default:
					s.Refused = append(s.Refused, sitemodel.Item{Part: "rule", Text: "<" + n.Name + ">: Sifruno does not convert this section of a virtual host.", Where: at(n)})
				}
				continue
			case htaccess.KindDirective:
			default:
				continue
			}
			arg := func(i int) string {
				if i < len(n.Args) {
					return n.Args[i]
				}
				return ""
			}
			switch name {
			case "servername":
				s.Names = append([]string{strings.ToLower(hostOnly(arg(0)))}, s.Names...)
			case "serveralias":
				for _, a := range n.Args {
					aliases = append(aliases, strings.ToLower(a))
				}
			case "documentroot":
				s.Root = arg(0)
			case "suexecusergroup", "assignuserid":
				s.User = arg(0)
			case "sslcertificatefile", "sslcertificatekeyfile":
				if s.TLS == nil {
					s.TLS = &TLSFiles{}
				}
				if name == "sslcertificatefile" {
					s.TLS.Certificate = arg(0)
				} else {
					s.TLS.Key = arg(0)
				}
			// The certificate's chain, which mod_ssl sends after the leaf
			// (modules/ssl/ssl_engine_init.c in github.com/apache/httpd,
			// 2.4.x and 2.4.58 alike). With SSLCertificateChainFile set,
			// ssl_init_ctx_cert_chain loads its certificates as the
			// context's extra chain (use_certificate_chain,
			// SSL_CTX_add_extra_chain_cert) and ssl_init_server_certs reads
			// only the first certificate of SSLCertificateFile
			// (SSL_CTX_use_certificate_file); without it, it reads the
			// whole file (SSL_CTX_use_certificate_chain_file), whose other
			// certificates are then the certificate's own chain.
			// SSLCACertificateFile and SSLCACertificatePath fill the verify
			// store (modssl_CTX_load_verify_locations), and OpenSSL builds a
			// chain from that store only when the certificate has no chain
			// of its own and the context no extra chain (ssl_add_cert_chain
			// in ssl/statem/statem_lib.c, github.com/openssl/openssl,
			// openssl-3.0); mod_ssl does not set SSL_MODE_NO_AUTO_CHAIN. So
			// the chain file is what is sent when it is set, even over a
			// chain in the certificate file, and the CA file counts only
			// when there is neither. Apache 2.4.58 with OpenSSL 3.0.13 sent
			// exactly that (the proof run at integration). Releases before
			// 2.4.8 read only the first certificate of SSLCertificateFile
			// (SSL_read_X509 in 2.4.6's ssl_engine_pphrase.c, then
			// SSL_CTX_use_certificate), so there a chain in the certificate
			// file was never sent and the CA file counted over it
			// ("SSLCertificateChainFile became obsolete with version 2.4.8",
			// httpd.apache.org/docs/2.4/mod/mod_ssl.html); the certificate
			// step installs only a path it verifies, so that chain is still
			// safe to offer it. A line the virtual host does not set it takes
			// from the main server (cfgMergeString in ssl_engine_config.c),
			// which this parser, reading the virtual host alone, does not
			// see: ApacheMain.Inherit adds it.
			case "sslcertificatechainfile":
				chain = arg(0)
			case "sslcacertificatefile":
				ca = arg(0)
			case "sslcacertificatepath":
				// A folder of hashed links, which only a verify store reads,
				// not a file the broker's commands read. Without client
				// certificates (SSLVerifyClient none) it serves Apache only
				// to build the certificate's chain, so it is a note: the
				// certificate step refuses a leaf it cannot verify, and the
				// note says why and what to do.
				caPath = &sitemodel.Item{Part: "rule", Text: n.Name + " " + clip(arg(0)) + ": " + caPathNote, Where: at(n)}
			case "sethandler", "addhandler":
				joined := strings.Join(n.Args, " ")
				if m := apachePHP.FindStringSubmatch(joined); m != nil && s.PHPSource == "" {
					s.PHPSource = "php" + m[1] + "." + m[2] + "-fpm"
				}
				if strings.Contains(joined, "proxy:") && s.PHPHandler == "" {
					s.PHPHandler = joined
				}
				if other == nil && otherPHPHandler(name, n.Args, sc) {
					other = n
				}
			case "require":
				// "Require all granted" is every virtual host's default;
				// anything else decides who may read what.
				if !(len(n.Args) == 2 && strings.EqualFold(arg(0), "all") && strings.EqualFold(arg(1), "granted")) {
					s.Refused = append(s.Refused, sitemodel.Item{Part: "rule", Text: "Require: access rules in the virtual host are not converted; the folder would open to everyone.", Where: at(n)})
				}
			case "php_value", "php_flag", "php_admin_value", "php_admin_flag":
				php = append(php, phpLine{n: n, scope: sc})
			case "sslverifyclient":
				// "none" asks no visitor for a certificate; anything else
				// decides who may read what.
				if len(n.Args) != 1 || !strings.EqualFold(arg(0), "none") {
					s.Refused = append(s.Refused, sitemodel.Item{Part: "rule", Text: n.Name + ": certificates asked of visitors are not converted; the site would open to everyone.", Where: at(n)})
				}
			case "setenvif":
				if !authorizationToPHP.MatchString(strings.Join(n.Args, " ")) {
					s.Refused = append(s.Refused, sitemodel.Item{Part: "rule", Text: n.Name + ": Sifruno does not convert this line of a virtual host.", Where: at(n)})
				}
			case "scriptalias":
				s.Notes = append(s.Notes, sitemodel.Item{Part: "rule", Text: n.Name + " " + clip(arg(0)) + ": CGI scripts are not carried; this server runs the website's PHP only.", Where: at(n)})
			case "alias":
				if want, ok := panelAliases[arg(0)]; ok && len(n.Args) == 2 && strings.HasSuffix(arg(1), want) {
					s.Notes = append(s.Notes, sitemodel.Item{Part: "rule", Text: n.Name + " " + clip(arg(0)) + ": the old server's panel served its own pages there (statistics or error pages) from " + clip(arg(1)) + "; they are not carried, and this server shows its own.", Where: at(n)})
					continue
				}
				s.Refused = append(s.Refused, sitemodel.Item{Part: "rule", Text: n.Name + ": Sifruno does not convert this line of a virtual host.", Where: at(n)})
			default:
				if !apacheHarmless[name] {
					s.Refused = append(s.Refused, sitemodel.Item{Part: "rule", Text: n.Name + ": Sifruno does not convert this line of a virtual host.", Where: at(n)})
				}
			}
		}
	}
	visit(vh.Children, apacheScope{})
	s.readPHP(file, php, other)
	s.Names = append(s.Names, aliases...)
	// Without SSLCertificateKeyFile, mod_ssl reads the key from the
	// SSLCertificateFile file ("the end-entity certificate's private key
	// can also be added to the certificate file instead of using a separate
	// SSLCertificateKeyFile directive",
	// httpd.apache.org/docs/2.4/mod/mod_ssl.html#sslcertificatefile), as
	// Plesk's virtual hosts have it (pleskTLSDirs).
	if s.TLS != nil && s.TLS.Certificate != "" && s.TLS.Key == "" {
		s.TLS.Key = s.TLS.Certificate
	}
	// A chain or CA file goes with a certificate; alone it serves nothing.
	// The CA folder builds no chain once a chain file is set.
	if s.TLS != nil {
		s.TLS.Chain, s.TLS.CA = chain, ca
		s.caPath = caPath
		if caPath != nil && chain == "" {
			s.Notes = append(s.Notes, *caPath)
		}
	}
	return s
}

// apacheScope is where a line of a virtual host stands: section is the
// outermost section around it that applies its lines to part of the site
// only (<Directory>, <Files>, <Location>, <If> and their Match forms), and
// cond the outermost <IfModule>, <IfDefine> or <IfVersion>, whose lines
// Apache reads only when its condition holds; both are nil at the virtual
// host's top level. php says a section around the line names PHP files
// (<FilesMatch \.php$>, Debian's ".+\.ph(?:ar|p|tml)$").
type apacheScope struct {
	section, cond *htaccess.Node
	php           bool
}

func (sc apacheScope) within(n *htaccess.Node) apacheScope {
	if sc.section == nil {
		sc.section = n
	}
	sc.php = sc.php || strings.Contains(strings.ToLower(strings.Join(n.Args, " ")), ".ph")
	return sc
}

// phpLine is a php_value, php_flag, php_admin_value or php_admin_flag line
// of a virtual host, and where it stands.
type phpLine struct {
	n     *htaccess.Node
	scope apacheScope
}

// modPHPHandlers are the handlers mod_php runs scripts for: php_handler in
// php-src sapi/apache2handler/sapi_apache2.c declines any other
// (PHP_MAGIC_TYPE, PHP_SOURCE_MAGIC_TYPE and PHP_SCRIPT, which is
// php-script on PHP-8.3 and php7-script on PHP-7.4).
var modPHPHandlers = map[string]bool{"application/x-httpd-php": true, "application/x-httpd-php-source": true, "php-script": true, "php7-script": true}

// otherPHPHandler reports a SetHandler or AddHandler line (name, args)
// that hands PHP files to a handler other than PHP-FPM's proxy and
// mod_php's own: one whose handler names PHP (application/x-httpd-ea-php81,
// php82-fcgi), an AddHandler for a PHP file extension (AddHandler
// fcgid-script .php), or a SetHandler for every file of the site or in a
// section for PHP files. Such a handler (CGI, FastCGI, suPHP, CloudLinux's
// mod_lsapi) is not mod_php, and what it made of the virtual host's PHP
// lines is not known.
func otherPHPHandler(name string, args []string, sc apacheScope) bool {
	if len(args) == 0 {
		return false
	}
	handler := strings.ToLower(args[0])
	switch {
	case strings.Contains(strings.Join(args, " "), "proxy:"), modPHPHandlers[handler], handler == "none":
		return false
	case strings.Contains(handler, "php"):
		return true
	case name == "addhandler":
		for _, ext := range args[1:] {
			if strings.HasPrefix(strings.TrimPrefix(strings.ToLower(ext), "."), "ph") {
				return true
			}
		}
		return false
	}
	return sc.section == nil || sc.php
}

// readPHP decides what the virtual host's PHP lines did on the old server
// and carries the ones mod_php applied to the whole site (PHPValue).
//
// The website's PHP is mod_php when the virtual host hands PHP files to no
// other handler (PHP-FPM's proxy, or otherPHPHandler's) and Apache took one
// of these lines at its top level. A line no loaded module takes is a
// configuration error ("Invalid command", ap_walk_config_sub in
// server/config.c of github.com/apache/httpd, 2.4.x), on which httpd -S,
// the move's list of virtual hosts, exits 1 (server/main.c), and only a
// PHP module takes these. A handler the server's own configuration sets
// for every site does not take such a site's PHP from mod_php on RHEL and
// its rebuilds: their php.conf hands PHP to PHP-FPM only inside
// <IfModule !mod_php.c>, and to mod_php inside <IfModule mod_php.c>
// (php.conf of gitlab.com/redhat/centos-stream/rpms/php, branch c9s).
// Debian enables mod_php for Apache when it installs it and leaves PHP-FPM
// off (debian/libapache2-mod-php.postinst.extra and
// debian/php-fpm.postinst.extra in salsa.debian.org/php-team/php, branch
// debian/main/8.2); an administrator who also enables its
// php8.x-fpm.conf by hand (a2enconf) hands PHP to PHP-FPM, as that file's
// guard <IfModule !mod_php8.c> names no module PHP 8 has (its source file
// is mod_php.c, which Apache's find_module in server/core.c matches by
// name), so it always holds. The move does not read the server's own
// configuration, so the plan says which PHP it took the site's to be
// (serverPHPSettings).
//
// A line in a section (apacheScope) applied to that part of the site only,
// so it is not carried; nor is one in an <IfModule>, <IfDefine> or
// <IfVersion>, whose condition on the old server is not known: the move
// does not ask Apache which modules it loaded, and a PHP module's name
// changes with PHP's version. Apache 2.4.58 with mod_php 8.3.6 did not
// apply a <Directory> line for a folder at the site's root. A line of a
// site whose PHP is PHP-FPM did nothing there: mod_php runs only the
// requests handed to it (php_handler declines the rest), and PHP-FPM does
// not read Apache's configuration.
func (s *ApacheSite) readPHP(file string, lines []phpLine, other *htaccess.Node) {
	at := func(n *htaccess.Node) string { return fmt.Sprintf("%s line %d", file, n.Line) }
	section := func(n *htaccess.Node) string {
		return "<" + n.Name + " " + clip(strings.Join(n.Args, " ")) + "> (" + at(n) + ")"
	}
	type lined struct {
		line int
		item sitemodel.Item
	}
	var notes []lined
	note := func(n *htaccess.Node, why string) {
		setting := ""
		if len(n.Args) > 0 {
			setting = " " + clip(n.Args[0])
		}
		notes = append(notes, lined{n.Line, sitemodel.Item{Part: "php", Text: n.Name + setting + ": " + why, Where: at(n)}})
	}
	var top []htaccess.PoolLine
	for _, l := range lines {
		n, sc := l.n, l.scope
		switch {
		case s.PHPHandler != "":
			note(n, "the virtual host hands the website's PHP to PHP-FPM ("+clip(s.PHPHandler)+"), which does not read Apache's PHP lines, and mod_php runs only the scripts handed to it, so the line did nothing on the old server. It is not carried.")
		case other != nil:
			note(n, "the virtual host hands PHP files to "+clip(strings.Join(other.Args, " "))+" ("+at(other)+"), not to mod_php, the one PHP that reads these lines, so what the line did on the old server is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.")
		case sc.section != nil:
			note(n, "it is inside "+section(sc.section)+", so on the old server it applied there only, and this server sets PHP options for the whole site. It is not carried.")
		case sc.cond != nil && strings.EqualFold(sc.cond.Name, "IfModule"):
			note(n, "it is inside "+section(sc.cond)+", which Apache reads only when that module is loaded (or, with !, is not), and Sifruno does not ask the old server's Apache which modules it loaded (PHP 8's is mod_php.c, PHP 7's mod_php7.c), so whether the line applied is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.")
		case sc.cond != nil:
			note(n, "it is inside "+section(sc.cond)+", which Apache reads only when its condition holds, and whether it held on the old server is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.")
		case len(n.Args) != 2:
			note(n, "a line without a setting name and one value, which Apache refuses. It is not carried.")
		default:
			top = append(top, htaccess.PoolLine{Line: n.Line, Directive: strings.ToLower(n.Name), Name: n.Args[0], Value: n.Args[1]})
		}
	}
	if len(top) > 0 {
		var off *htaccess.PoolLine
		s.PHPValue, off = htaccess.ApachePHPSettings(file, top)
		for _, w := range slices.Concat(s.PHPValue.NotCarried, s.PHPValue.AdminNotCarried) {
			text := "The PHP setting " + clip(w.Directive) + " in the website's virtual host is not carried: " + strings.TrimSuffix(w.Reason, ".") + "."
			notes = append(notes, lined{w.Line, sitemodel.Item{Part: "php", Text: text, Where: fmt.Sprintf("%s line %d", w.File, w.Line)}})
		}
		if off != nil {
			s.Refused = append(s.Refused, sitemodel.Item{Part: "php", Text: off.Directive + " engine " + clip(off.Value) + ": the old server's mod_php ran none of this website's PHP files (with engine off it hands each request back to Apache, which answers with the file itself), and this server would run them. Sifruno does not move a website whose scripts were off.", Where: fmt.Sprintf("%s line %d", file, off.Line)})
		}
	}
	sort.SliceStable(notes, func(i, j int) bool { return notes[i].line < notes[j].line })
	for _, n := range notes {
		s.Notes = append(s.Notes, n.item)
	}
}

// hostOnly drops a port or scheme a ServerName may carry.
func hostOnly(s string) string {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	if i := strings.IndexByte(s, ':'); i >= 0 {
		s = s[:i]
	}
	return s
}

// caPathNote is what a site is told of an SSLCACertificatePath folder
// that holds for it while no chain file does.
const caPathNote = "Sifruno does not read the certificates in this folder. If the certificate file holds no chain and SSLCACertificateFile does not hold it either, Apache may have built the certificate's chain from this folder, and then the certificate is not copied. To carry it, put the chain after the certificate in its file on the old server."

// untrustedNote ends a note on a chain line or file Sifruno could not
// take for a site.
const untrustedNote = " If the certificate step then refuses the certificate as untrusted, put the chain after the certificate in its file on the old server."

// ApacheMain is what holds for the virtual hosts' certificate chains
// beyond the lines apacheSite reads in a virtual host itself: the
// SSLCertificateChainFile, SSLCACertificateFile and SSLCACertificatePath
// lines of Apache's main server, which a virtual host that sets none of
// its own inherits, and those in files a virtual host includes.
// ParseApacheMain reads them; Inherit gives them to the sites.
//
// How Apache comes to them (github.com/apache/httpd, 2.4.58):
//
//   - mod_ssl keeps each of these lines in the configuration of the
//     server it stands in, the last one read replacing any before it
//     (ssl_cmd_SSLCertificateChainFile, ssl_cmd_SSLCACertificateFile and
//     ssl_cmd_SSLCACertificatePath in modules/ssl/ssl_engine_config.c).
//     A line outside every <VirtualHost> is the main server's.
//   - Once the whole configuration is read, each virtual host's
//     configuration is merged over the main server's
//     (ap_fixup_virtual_hosts in server/config.c), and mod_ssl's merge
//     takes each of the three the virtual host does not set from the main
//     server (cfgMergeString of cert_chain, auth.ca_cert_file and
//     auth.ca_cert_path in modssl_ctx_cfg_merge). So the main server's
//     last line counts wherever it stands, before or after the virtual
//     host, and each line is merged on its own: a virtual host with its
//     own CA file still inherits the main server's chain file.
//   - An Include line reads its files where it stands (include_config in
//     server/core.c), so their lines are the main server's, or a virtual
//     host's when the Include is in one. ApacheIncludesCommand lists those
//     files in that order.
//   - Apache refuses the configuration with one of these lines in a
//     <Directory>, <Location>, <Files>, <If> or <Proxy> ("not allowed in
//     <Directory> context"), so none can stand there.
//   - <IfModule mod_ssl.c> and <IfModule ssl_module> hold on a server
//     with mod_ssl loaded, which a virtual host with a certificate shows,
//     and the same with ! does not; Apache matches the name exactly, so an
//     <IfModule MOD_SSL.C> is not read. Any other <IfModule>, an
//     <IfDefine>, <IfVersion>, <IfFile>, <IfDirective> or <IfSection>, and
//     a section Sifruno does not know (mod_macro's <Macro>), hold or not
//     by what Sifruno does not ask the old server, so a main server's line
//     in one is not taken, and a site it may apply to gets a note naming
//     it. So does a file of the list Sifruno could not read.
//
// Apache 2.4.58 with OpenSSL 3.0.13, run in a container from a
// configuration of its own on a loopback port, with a certificate file
// holding the leaf alone and a virtual host without chain lines, sent:
// the leaf and the intermediate for a main server's
// SSLCertificateChainFile; the leaf, the intermediate and the root for a
// main server's SSLCACertificateFile holding both; the leaf and the
// intermediate for a main server's SSLCACertificatePath. A virtual host's
// own chain file won over the main server's, and the main server's chain
// file won over the virtual host's own CA file and over a chain in its
// certificate file. Of two main server's chain files the one read last was
// sent, also when it stood after the virtual host or in a file included
// later. One in <IfModule ssl_module> was sent, one in
// <IfModule !mod_ssl.c> not, and one in <IfDefine FOO> only when Apache
// was started with -D FOO.
type ApacheMain struct {
	// listed says Apache listed the files it reads.
	listed bool
	main   apacheTLSLines
	// vhosts are each <VirtualHost>'s lines, by its file and line
	// (vhostKey), the files it includes among them.
	vhosts map[string]*apacheTLSLines
}

// apacheTLSLines are one server's chain, CA file and CA folder lines.
type apacheTLSLines struct{ chain, ca, caPath apacheTLSLine }

func (t *apacheTLSLines) of(directive string) *apacheTLSLine {
	switch directive {
	case "sslcertificatechainfile":
		return &t.chain
	case "sslcacertificatefile":
		return &t.ca
	}
	return &t.caPath
}

func (t *apacheTLSLines) doubtful(item sitemodel.Item) {
	t.chain.doubtful(item)
	t.ca.doubtful(item)
	t.caPath.doubtful(item)
}

// apacheTLSLine is the line of one directive that holds for a server: the
// last one Apache read, its value as written and where it stands ("FILE
// line N"); included says it is in a file a virtual host includes. doubt
// are the lines and files Apache read after it, or with none read, that
// may have set it all the same, as notes for the site: at most
// maxTLSDoubts, and more counts the rest.
type apacheTLSLine struct {
	set, included bool
	value, where  string
	doubt         []sitemodel.Item
	more          int
}

const maxTLSDoubts = 4

func (l *apacheTLSLine) take(value, where string, included bool) {
	*l = apacheTLSLine{set: true, included: included, value: value, where: where}
}

func (l *apacheTLSLine) doubtful(item sitemodel.Item) {
	switch {
	case slices.Contains(l.doubt, item):
	case len(l.doubt) == maxTLSDoubts:
		l.more++
	default:
		l.doubt = append(l.doubt, item)
	}
}

func vhostKey(file string, line int) string { return fmt.Sprintf("%s\x00%d", file, line) }

// maxApacheWalk bounds the lines read across the list's files: a file
// named many times is read each time.
const maxApacheWalk = 1 << 21

// ParseApacheMain reads the chain and CA lines of Apache's configuration
// in the order Apache read them: the list ApacheIncludesCommand printed
// (inc, from ParseApacheIncludes) and inc.FilesCommand's answer (out). A
// nil inc, or a list that names no file, is a server whose Apache did not
// list its files; a nil out, when FilesCommand was not run or its answer
// could not be had, leaves every file not read. Either way Inherit notes
// what is not known on each site it matters for. An answer not in the
// command's form is ErrServer.
//
// The root wires it into serverSites once the virtual hosts are parsed
// and before ServerSites: run ApacheIncludesCommand (an exit status other
// than 0 is Apache's configuration error, as for ApacheVhostsCommand),
// ParseApacheIncludes, then FilesCommand when it is ok with at most
// MaxApacheMainAnswer bytes and one more, then ParseApacheMain and Inherit
// on the sites.
func ParseApacheMain(inc *ApacheIncludes, out []byte) (*ApacheMain, error) {
	m := &ApacheMain{vhosts: map[string]*apacheTLSLines{}}
	if inc == nil || len(inc.roots) == 0 {
		return m, nil
	}
	m.listed = true
	asked := inc.readable()
	files, err := apacheMainAnswer(out, asked)
	if err != nil {
		return nil, err
	}
	w := &apacheWalk{m: m, asked: asked, answer: files, confs: map[string]*apacheConf{}, budget: maxApacheWalk}
	for _, r := range inc.roots {
		w.file(r, apacheAt{}, r.file)
	}
	if inc.clipped || w.budget == 0 {
		m.main.doubtful(sitemodel.Item{Part: "rule", Text: "Apache reads more configuration than Sifruno follows (more than " + fmt.Sprint(maxApacheIncludes) + " files, or " + fmt.Sprint(maxApacheWalk) + " lines in all), so a certificate chain or CA file set outside the virtual host, which it would inherit, is not known." + untrustedNote, Where: inc.roots[0].file})
	}
	return m, nil
}

// apacheWalk reads the list's files in the order Apache read them.
type apacheWalk struct {
	m      *ApacheMain
	asked  []string
	answer map[string][]byte
	confs  map[string]*apacheConf
	budget int
}

// apacheConf is one file of the list as read: its sections and lines
// (htaccess.Parse, which reads Apache's syntax), its lines as written, and
// its Include lines in order; or why it was not read.
type apacheConf struct {
	nodes    []*htaccess.Node
	raw      []string
	includes []apacheIncludeLine
	why      string
}

// apacheIncludeLine is an Include or IncludeOptional line: the line Apache
// gives it (its last, when continued) and its pattern.
type apacheIncludeLine struct {
	end     int
	pattern string
}

// apacheAt is where the walk stands: in a virtual host (vhost; included
// when in a file it includes), in a section whose lines Apache refuses for
// a server or does not read (skip), or below the main server's outermost
// section whose condition is not known (cond, in condFile).
type apacheAt struct {
	vhost    *apacheTLSLines
	included bool
	skip     bool
	cond     *htaccess.Node
	condFile string
}

// dirSections apply their lines to some requests only. Apache refuses a
// chain or CA line in one, and an Include in one reads its files into it.
var dirSections = map[string]bool{
	"directory": true, "directorymatch": true, "files": true, "filesmatch": true, "location": true, "locationmatch": true,
	"if": true, "elseif": true, "else": true, "proxy": true, "proxymatch": true, "limit": true, "limitexcept": true,
	"requireall": true, "requireany": true, "requirenone": true, "authnprovideralias": true, "authzprovideralias": true,
}

func (w *apacheWalk) conf(file string) *apacheConf {
	if c, ok := w.confs[file]; ok {
		return c
	}
	c := &apacheConf{}
	w.confs[file] = c
	data, read := w.answer[file]
	switch {
	case !cleanPath(file):
		c.why = "its name holds characters Sifruno does not pass to the old server's shell"
	case !under(file, apacheConfigDirs):
		c.why = "it is outside the folders Sifruno reads Apache's configuration from (/etc/httpd, /etc/apache2, /usr/local/apache/conf and DirectAdmin's users' folders)"
	case !slices.Contains(w.asked, file):
		c.why = "Apache reads more than " + fmt.Sprint(MaxApacheMainFiles) + " files, more than Sifruno reads"
	case !read:
		c.why = "the old server's answer does not hold it"
	case len(data) > MaxConfigBytes:
		c.why = "it is larger than 1 MiB"
	}
	if c.why != "" {
		return c
	}
	f, err := htaccess.Parse(data)
	switch {
	case err != nil:
		c.why = "it is larger than 1 MiB"
		return c
	case len(f.Problems) > 0:
		c.why = fmt.Sprintf("its line %d could not be read (%s)", f.Problems[0].Line, f.Problems[0].Reason)
		return c
	}
	c.nodes = f.Nodes
	c.raw = strings.Split(strings.TrimPrefix(string(data), "\xef\xbb\xbf"), "\n")
	var collect func([]*htaccess.Node)
	collect = func(nodes []*htaccess.Node) {
		for _, n := range nodes {
			if n.Kind == htaccess.KindSection {
				collect(n.Children)
			} else if l, ok := c.include(n); ok {
				c.includes = append(c.includes, l)
			}
		}
	}
	collect(c.nodes)
	return c
}

// include reads an Include or IncludeOptional line.
func (c *apacheConf) include(n *htaccess.Node) (apacheIncludeLine, bool) {
	name := strings.ToLower(n.Name)
	if n.Kind != htaccess.KindDirective || name != "include" && name != "includeoptional" {
		return apacheIncludeLine{}, false
	}
	l := apacheIncludeLine{end: n.Line}
	if n.Continued {
		l.end = lastLine(c.raw, n.Line)
	}
	if len(n.Args) > 0 {
		l.pattern = n.Args[0]
	}
	return l, true
}

// lastLine is the last line of a line continued with a backslash from line
// first, as htaccess.Parse joins it; Apache gives an Include that line.
// Apache 2.4.58 listed the file of an Include continued from line 14 to 15
// after (15).
func lastLine(raw []string, first int) int {
	j := first
	for j < len(raw) && strings.HasSuffix(strings.TrimRight(raw[j-1], "\r"), "\\") {
		j++
	}
	return j
}

// apachePlace is one file of the list being read: where its files are
// placed at the Include lines that name them.
type apachePlace struct {
	f    *apacheInclude
	conf *apacheConf
	// next is the first of f's files not yet placed, seen the Include
	// lines read so far.
	next, seen int
}

// file reads one file of the list (from says where it is included), and
// notes the files it includes that no Include line of it took.
func (w *apacheWalk) file(f *apacheInclude, at apacheAt, from string) {
	c := w.conf(f.file)
	if c.why != "" {
		w.unread(f.file, from, c.why, at)
		return
	}
	p := &apachePlace{f: f, conf: c}
	w.nodes(p, c.nodes, at)
	for _, lost := range f.children[p.next:] {
		w.unread(lost.file, f.file, "Sifruno could not tell which line of "+clip(f.file)+" includes it", at)
	}
}

func (w *apacheWalk) nodes(p *apachePlace, nodes []*htaccess.Node, at apacheAt) {
	for _, n := range nodes {
		if w.budget == 0 {
			return
		}
		w.budget--
		name := strings.ToLower(n.Name)
		if n.Kind == htaccess.KindSection {
			w.nodes(p, n.Children, w.enter(p.f.file, n, name, at))
			continue
		}
		if l, ok := p.conf.include(n); ok {
			kids := p.place(l)
			if at.skip {
				continue
			}
			inner := at
			inner.included = at.vhost != nil
			for _, k := range kids {
				w.file(k, inner, fmt.Sprintf("%s line %d", p.f.file, l.end))
			}
			continue
		}
		if n.Kind == htaccess.KindDirective && (name == "sslcertificatechainfile" || name == "sslcacertificatefile" || name == "sslcacertificatepath") {
			w.line(p.f.file, n, name, at)
		}
	}
}

// place takes the files Apache read for the Include line l: none unless
// the next file not yet placed carries l's line, as the first file of each
// Include does; then the files after it that carry the same line, or that
// l's pattern names and no later Include line of the file starts with.
// The list gives a second file of one pattern the line of the last
// Include Apache read before it (ApacheIncludesCommand), which may be any.
func (p *apachePlace) place(l apacheIncludeLine) []*apacheInclude {
	p.seen++
	ch := p.f.children
	if p.next == len(ch) || ch[p.next].line != l.end {
		return nil
	}
	j := p.next + 1
	for j < len(ch) && (ch[j].line == l.end || includeNames(l.pattern, ch[j].file) && !p.laterFirst(ch[j])) {
		j++
	}
	kids := ch[p.next:j]
	p.next = j
	return kids
}

// laterFirst reports a file that may be the first file of a later Include
// line of the file: it carries that line and the line's pattern names it.
func (p *apachePlace) laterFirst(f *apacheInclude) bool {
	return slices.ContainsFunc(p.conf.includes[min(p.seen, len(p.conf.includes)):], func(l apacheIncludeLine) bool {
		return l.end == f.line && includeNames(l.pattern, f.file)
	})
}

// includeNames reports whether an Include line's pattern names file, as
// Apache reads it (ap_process_fnmatch_configs in server/config.c): a path,
// absolute or below ServerRoot, with shell wildcards in any part, or a
// folder, which names every file below it (Apache 2.4.58 read a folder's
// files and its folder's files in name order). The list does not say
// ServerRoot, so a relative pattern is matched against the end of the
// name. path.Match lets "*" match a leading "." that apr_fnmatch's
// APR_FNM_PERIOD does not; a name that wrongly matches still has to come
// in the list's order.
func includeNames(pattern, file string) bool {
	if pattern == "" {
		return false
	}
	pat := path.Clean(pattern)
	want := strings.Split(strings.TrimPrefix(pat, "/"), "/")
	parts := strings.Split(strings.TrimPrefix(file, "/"), "/")
	for n := len(want); n <= len(parts); n++ {
		names := parts[n-len(want) : n]
		if path.IsAbs(pat) {
			if n != len(want) {
				break
			}
			names = parts[:n]
		}
		if ok, _ := path.Match(strings.Join(want, "/"), strings.Join(names, "/")); ok {
			return true
		}
	}
	return false
}

// enter is where the lines of section n stand.
func (w *apacheWalk) enter(file string, n *htaccess.Node, name string, at apacheAt) apacheAt {
	switch {
	case at.skip || at.vhost != nil:
		// A virtual host's lines count in any section, as apacheSite
		// reads them.
		return at
	case name == "virtualhost":
		lines := &apacheTLSLines{}
		w.m.vhosts[vhostKey(file, n.Line)] = lines
		return apacheAt{vhost: lines}
	case dirSections[name]:
		at.skip = true
		return at
	case name == "ifmodule" && len(n.Args) == 1:
		module, not := strings.CutPrefix(n.Args[0], "!")
		if module == "mod_ssl.c" || module == "ssl_module" {
			at.skip = not
			return at
		}
	}
	if at.cond == nil {
		at.cond, at.condFile = n, file
	}
	return at
}

// line takes a chain, CA file or CA folder line (name is the directive in
// lower case) for the server it stands in.
func (w *apacheWalk) line(file string, n *htaccess.Node, name string, at apacheAt) {
	if at.skip || len(n.Args) != 1 {
		return
	}
	where := fmt.Sprintf("%s line %d", file, n.Line)
	switch {
	case at.vhost != nil:
		at.vhost.of(name).take(n.Args[0], where, at.included)
	case at.cond != nil:
		section := "<" + strings.TrimSpace(at.cond.Name+" "+clip(strings.Join(at.cond.Args, " "))) + "> (" + fmt.Sprintf("%s line %d", at.condFile, at.cond.Line) + ")"
		why := "a section Sifruno does not follow, so whether Apache applied the line is not known"
		switch strings.ToLower(at.cond.Name) {
		case "ifmodule":
			why = "which Apache reads only when that module is loaded (or, with !, is not), and Sifruno does not ask the old server's Apache which modules it loaded, so whether the line applied is not known"
		case "ifdefine", "ifversion", "iffile", "ifdirective", "ifsection":
			why = "which Apache reads only when its condition holds, and whether it held on the old server is not known"
		}
		w.m.main.of(name).doubtful(sitemodel.Item{Part: "rule", Text: n.Name + " " + clip(n.Args[0]) + ": Apache's main server sets this inside " + section + ", " + why + ". It is not taken for the virtual host." + untrustedNote, Where: where})
	default:
		w.m.main.of(name).take(n.Args[0], where, false)
	}
}

// unread notes a file of the list that was not read (from says where it
// is included, why why) on the lines it may have set.
func (w *apacheWalk) unread(file, from, why string, at apacheAt) {
	if at.skip {
		return
	}
	if at.vhost != nil {
		at.vhost.doubtful(sitemodel.Item{Part: "rule", Text: "The virtual host includes " + clip(file) + ", and Sifruno did not read it: " + why + ". A certificate chain or CA file it may name for the virtual host is not known." + untrustedNote, Where: from})
		return
	}
	w.m.main.doubtful(sitemodel.Item{Part: "rule", Text: "Apache reads " + clip(file) + " outside its virtual hosts, and Sifruno did not read it: " + why + ". A certificate chain or CA file it may set for every virtual host is not known." + untrustedNote, Where: from})
}

// Inherit gives each site with a certificate the chain, CA file and CA
// folder lines that hold for it from outside its own lines, as mod_ssl
// merges them (ApacheMain): the line of a file its virtual host includes,
// when Apache read it after the virtual host's own, and else, for a line
// the virtual host does not set, the main server's. TLS.ChainFrom and
// TLS.CAFrom then name that line. A CA folder that holds for the site
// while no chain file does is a note, as the virtual host's own is
// (apacheSite), and a chain file the site takes takes away the note on its
// own CA folder. What may have set a line all the same (a main server's
// line in a section whose condition is not known, a file not read, or a
// list Apache did not print) is a note naming it, for the chain whenever
// it may count and for the CA file and folder only while no chain file
// holds. A nil ApacheMain changes nothing.
//
// The root calls it on the []ApacheSite that ParseApache gave, before
// ServerSites merges them, as ParseApacheMain says.
func (m *ApacheMain) Inherit(sites []ApacheSite) {
	if m == nil {
		return
	}
	for i := range sites {
		if sites[i].TLS != nil {
			m.inherit(&sites[i])
		}
	}
}

func (m *ApacheMain) inherit(s *ApacheSite) {
	tls := s.TLS
	if !m.listed {
		if tls.Chain == "" {
			s.note(sitemodel.Item{Part: "rule", Text: "Apache did not list the files it reads (httpd -t -D DUMP_INCLUDES, from Apache 2.4.23), so a certificate chain or CA file set outside the virtual host, which it would inherit, is not known." + untrustedNote, Where: fmt.Sprintf("%s line %d", s.File, s.Line)})
		}
		return
	}
	vh := m.vhosts[vhostKey(s.File, s.Line)]
	if vh == nil {
		vh = &apacheTLSLines{}
	}
	chain := held(vh.chain, m.main.chain, tls.Chain != "")
	if chain.from {
		tls.Chain, tls.ChainFrom = chain.value, chain.where
	}
	ca := held(vh.ca, m.main.ca, tls.CA != "")
	if ca.from {
		tls.CA, tls.CAFrom = ca.value, ca.where
	}
	caPath := held(vh.caPath, m.main.caPath, s.caPath != nil)
	s.doubts(chain)
	// mod_ssl builds no chain from a CA folder beside a chain file, and the
	// virtual host's own folder does not hold once a file it includes sets
	// another after it.
	if s.caPath != nil && (tls.Chain != "" || caPath.from) {
		s.Notes = slices.DeleteFunc(s.Notes, func(i sitemodel.Item) bool { return i == *s.caPath })
	}
	if tls.Chain != "" {
		return
	}
	s.doubts(ca)
	if caPath.from {
		how := "which the virtual host inherits from Apache's main server"
		if caPath.included {
			how = "in a file the virtual host includes"
		}
		s.note(sitemodel.Item{Part: "rule", Text: "SSLCACertificatePath " + clip(caPath.value) + ", " + how + ": " + caPathNote, Where: caPath.where})
	}
	s.doubts(caPath)
}

// apacheHeld is the line that holds for a virtual host for one directive,
// with what may have set it all the same; from says the site takes it, as
// it is not one of the virtual host's own lines, which apacheSite read.
type apacheHeld struct {
	apacheTLSLine
	from bool
}

// held is the line that holds: the virtual host's last (vh), its own or
// in a file it includes, which the site takes unless apacheSite read it
// (own); else, when apacheSite found none either, the main server's, with
// what the virtual host's included files may set before the main server's
// doubts.
func held(vh, main apacheTLSLine, own bool) apacheHeld {
	switch {
	case vh.set:
		return apacheHeld{vh, vh.included || !own}
	case own:
		return apacheHeld{}
	}
	h := apacheHeld{main, main.set}
	h.doubt = append(slices.Clone(vh.doubt), main.doubt...)
	h.more += vh.more
	return h
}

// doubts notes what may have set a line all the same.
func (s *ApacheSite) doubts(h apacheHeld) {
	for _, d := range h.doubt {
		s.note(d)
	}
	if h.more > 0 {
		s.note(sitemodel.Item{Part: "rule", Text: fmt.Sprintf("%d more lines or files of Apache's configuration may set the certificate's chain or CA file for this virtual host, as the notes above say.", h.more), Where: fmt.Sprintf("%s line %d", s.File, s.Line)})
	}
}

func (s *ApacheSite) note(item sitemodel.Item) {
	if !slices.Contains(s.Notes, item) {
		s.Notes = append(s.Notes, item)
	}
}
