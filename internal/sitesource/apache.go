package sitesource

import (
	"fmt"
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
