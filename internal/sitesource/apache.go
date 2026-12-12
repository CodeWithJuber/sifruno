package sitesource

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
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
	// php_admin_flag lines mod_php applied to the whole site set, for a
	// site whose PHP is mod_php, the one PHP that reads them (readPHP):
	// those at the virtual host's top level and in its <Directory>
	// sections for the document root or a folder above it (siteDir), also
	// inside an <IfModule> for PHP's module, merged with those of Apache's
	// main server that held for the site (ApacheMain.Inherit) as mod_php
	// merged them, each setting with the file and line it came from;
	// php_admin settings are locked (Admin), and ModPHP is set. It is
	// empty for any other site: its PHP lines are notes.
	PHPValue htaccess.PHPINI
	// FolderPHP are the PHP lines mod_php applied to one folder below the
	// document root only, for a site whose PHP was mod_php (PHPValue.ModPHP):
	// those of the virtual host's <Directory> sections for such a folder,
	// with the same judgement of their conditions (readPHP,
	// apachefolderphp.go). ModPHPFolders carries them per folder.
	FolderPHP []htaccess.FolderPHPLine
	// ModPHP is where the old server's own Apache configuration hands the
	// site's PHP files to mod_php ("FILE line N"), when ApacheMain.Inherit
	// found such a line that holds for the site: its PHP was mod_php, not
	// a PHP-FPM pool, and PHPValue.ModPHP is set too.
	ModPHP string
	// modPHP is the PHP version whose module Apache's list of loaded
	// modules names (ApacheModules.PHP) when the site's PHP ran in
	// mod_php: ModPHP is set (ApacheMain.handler) or only its own PHP
	// lines show it (PHPValue.ModPHP, ApacheMain.vhostModPHP); 0 when not
	// known.
	modPHP int
	TLS    *TLSFiles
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
	// php is what readPHP judged the virtual host's PHP lines from, and
	// its own handler lines, so ApacheMain.Inherit can judge them again
	// once the main server's handler for PHP files is known.
	php *apacheSitePHP
	// node is the <VirtualHost> section as written, which
	// ApacheMain.Inherit reads again once it knows the variables Apache
	// put in its lines (ApacheMain.variables); vars are the lines, as
	// apacheSite read them, that hold a variable whose value is not known,
	// with how Apache read them (apacheVarLine).
	node *htaccess.Node
	vars map[*htaccess.Node]apacheVarLine
	// overrideLines are the virtual host's own AllowOverride and
	// AllowOverrideList lines in its <Directory> sections (overrideLine),
	// at most maxOverrideLines; overrideWhy says there were more.
	// overrides is what decides which of the site's .htaccess files Apache
	// read, with the main server's lines (ApacheMain.Inherit); nil until
	// then.
	overrideLines []apacheOverride
	overrideWhy   string
	overrides     *apacheOverrides
}

// apacheSitePHP is a virtual host's PHP lines and handler lines as apacheSite
// read them (ApacheSite.php).
type apacheSitePHP struct {
	file     string
	lines    []phpLine
	versions map[int]bool
	mods     ApacheModules
	// notes and refused are what readPHP last added to the site's Notes
	// and Refused, which a new judgement takes away first.
	notes, refused []sitemodel.Item
	// own is the virtual host's first SetHandler line that Apache applies
	// after the main server's <Files> sections for PHP files: one in its
	// own <Files> or <FilesMatch> section that may name a PHP file, or in
	// a <Location> or <If> section. set is its first other SetHandler (at
	// its top level or in a <Directory> section), and add its first
	// AddHandler line for PHP files (phpHandlerLine). late is its first
	// AddHandler for .php that Apache merges after every line of the main
	// server outside an <If> section, and that holds for every PHP file
	// that exists (lateSections); lateOff says a RemoveHandler for .php in
	// an <If> section may undo it.
	own, set, add, late *htaccess.Node
	lateOff             bool
	// addType is the virtual host's first AddType line that gives .php
	// mod_php's type (modPHPHandlers), which hands PHP files to mod_php
	// where no AddHandler or SetHandler holds for them (apacheMainPHP).
	addType *htaccess.Node
	// run is what readPHP last judged the lines against. main are the PHP
	// lines of Apache's main server that hold for the site, and mainNotes
	// the notes on those that may (ApacheMain.mainPHP): readPHP lays the
	// virtual host's lines over them for a site whose PHP was mod_php.
	run       phpRun
	main      []apacheMainPHPLine
	mainNotes []sitemodel.Item
}

// phpRun is what a virtual host's PHP lines are judged against (readPHP):
// the handler that runs the site's PHP files when it is not mod_php.
// fpm is PHP-FPM's proxy handler as written, other another handler's line
// (otherPHPHandler), where the line it stands at ("FILE line N"), and
// main says that line is the old server's own configuration outside the
// virtual host (ApacheMain.Inherit).
type phpRun struct {
	fpm, other, where string
	main              bool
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
		// Define and UnDefine set the variables Apache puts in the lines
		// it reads after them, which Sifruno puts in itself
		// (apacheDefines); they serve nothing else.
		"define": true, "undefine": true,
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
// a structural problem is refused, as Apache refuses it. Which PHP module
// the old server's Apache loads is not known; ParseApacheLoaded is told.
func ParseApache(name string, data []byte) ([]ApacheSite, error) {
	return ParseApacheLoaded(name, data, ApacheModules{})
}

// ParseApacheLoaded is ParseApache for an Apache whose list of loaded
// modules (ParseApacheModules) has been read: the PHP lines in its
// virtual hosts' <IfModule> sections for PHP's module are then carried or
// not as that list decides (readPHP).
//
// A variable (${NAME}) in a line of a virtual host is not known here:
// Apache puts in the value the Define lines it read before the line gave
// it (apacheDefines), which ApacheMain.Inherit reads where Apache reads
// them and then reads the virtual host again with (variables). Until then
// a line that matters to the move and holds one (ServerName, ServerAlias,
// DocumentRoot, a handler line, a PHP line, or a section around one)
// stays as written, with a note naming the variable (apacheSite).
func ParseApacheLoaded(name string, data []byte, mods ApacheModules) ([]ApacheSite, error) {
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
				out = append(out, apacheSite(name, n, mods, firstVars))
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

// apacheSite reads one virtual host, vh, with each line's variables as
// vars says Apache read them (apacheVars). A line whose variables are all
// known is read as Apache read it; one with a variable whose value is not
// known stays as written, as Sifruno read every line before it read
// variables, and where that matters to the move it gets a note that names
// the variable and says why it is not known (apacheUnknown): a ServerName
// or a ServerAlias name is not added, a DocumentRoot leaves the website's
// folder not known, so the website does not move (ValidDocRoot), a
// handler line and a <Files> or <FilesMatch> section around one may hand
// some of the website's PHP files to a handler Sifruno does not know, and
// a PHP line, or one in a section that holds such a variable, is not
// carried (readPHP).
func apacheSite(file string, vh *htaccess.Node, mods ApacheModules, vars apacheVars) ApacheSite {
	s := ApacheSite{File: file, Line: vh.Line, node: vh, vars: map[*htaccess.Node]apacheVarLine{}}
	vh = s.resolve(vh, vars)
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
	// hands PHP files to a handler other than PHP-FPM's and mod_php's own;
	// versions are the PHP versions whose Apache module an <IfModule> of
	// the virtual host names (phpModules).
	var php []phpLine
	var other *htaccess.Node
	// rootNote is the note on a DocumentRoot whose variable is not known,
	// while it is the last DocumentRoot line, which Apache takes.
	var rootNote *sitemodel.Item
	versions := map[int]bool{}
	s.php = &apacheSitePHP{file: file, versions: versions, mods: mods}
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
					if version, _, ok := phpModuleCond(n); ok {
						versions[version] = true
					}
					visit(n.Children, sc.under(n))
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
			// unknown is the first variable in the line whose value is not
			// known; written is the line as written, for a note.
			unknown := s.unknownIn(n)
			written := n.Name + " " + clip(strings.Join(n.Args, " "))
			switch name {
			case "sethandler", "addhandler", "removehandler", "addtype":
				s.handlerVars(n, unknown, sc)
			}
			switch name {
			case "servername":
				if unknown != nil {
					s.Notes = append(s.Notes, sitemodel.Item{Part: "domain", Text: written + ": " + unknown.known() + ". So the name is not known, and it is not added here.", Where: at(n)})
					continue
				}
				s.Names = append([]string{strings.ToLower(hostOnly(arg(0)))}, s.Names...)
			case "serveralias":
				// Each name is one word, so one whose variable is not known
				// leaves the others.
				l, some := s.vars[n]
				for i, a := range n.Args {
					if some && l.unknown[i+1] != nil {
						s.Notes = append(s.Notes, sitemodel.Item{Part: "domain", Text: n.Name + " " + clip(a) + ": " + l.unknown[i+1].known() + ". So the name is not known, and it is not added here.", Where: at(n)})
						continue
					}
					if some {
						a = l.args[i+1]
					}
					aliases = append(aliases, strings.ToLower(a))
				}
			case "documentroot":
				s.Root = arg(0)
				rootNote = nil
				if unknown != nil {
					rootNote = &sitemodel.Item{Part: "file", Text: written + ": " + unknown.known() + ". So the website's folder is not known, and the website does not move. Name the folder in full in the DocumentRoot line, or set the variable with a Define line before it, on the old server, then try again.", Where: at(n)}
				}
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
				s.php.handlerLine(name, n, sc)
			case "require":
				// "Require all granted" is every virtual host's default;
				// anything else decides who may read what.
				if !(len(n.Args) == 2 && strings.EqualFold(arg(0), "all") && strings.EqualFold(arg(1), "granted")) {
					s.Refused = append(s.Refused, sitemodel.Item{Part: "rule", Text: "Require: access rules in the virtual host are not converted; the folder would open to everyone.", Where: at(n)})
				}
			case "php_value", "php_flag", "php_admin_value", "php_admin_flag":
				php = append(php, phpLine{n: n, scope: sc})
			case "allowoverride", "allowoverridelist":
				// They decide which .htaccess files Apache read, which
				// the copy's scan reads as they are (apacheoverride.go).
				s.overrideLine(n, name, sc, unknown)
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
			case "addtype":
				// AddType application/x-httpd-php .php hands PHP files to
				// mod_php as an AddHandler line would, where no handler
				// line holds for them (apacheMainPHP); any other AddType
				// is not converted.
				if len(n.Args) >= 2 && modPHPHandlers[strings.ToLower(n.Args[0])] && phpExtension(n.Args[1:]) {
					s.php.addType = cmp.Or(s.php.addType, n)
					continue
				}
				s.Refused = append(s.Refused, sitemodel.Item{Part: "rule", Text: n.Name + ": Sifruno does not convert this line of a virtual host.", Where: at(n)})
			default:
				if name == "removehandler" {
					s.php.handlerLine(name, n, sc)
				}
				if !apacheHarmless[name] {
					s.Refused = append(s.Refused, sitemodel.Item{Part: "rule", Text: n.Name + ": Sifruno does not convert this line of a virtual host.", Where: at(n)})
				}
			}
		}
	}
	visit(vh.Children, apacheScope{})
	if rootNote != nil {
		s.Notes = append(s.Notes, *rootNote)
	}
	s.php.lines = php
	run := phpRun{fpm: s.PHPHandler}
	if other != nil {
		run.other, run.where = strings.Join(other.Args, " "), at(other)
	}
	s.readPHP(run)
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

// apacheScope is where a line of a virtual host stands: sections are the
// sections around it that may apply its lines to part of the site only
// (<Directory>, <Files>, <Location>, <If> and their Match forms), and
// conds the <IfModule>, <IfDefine> and <IfVersion> sections around it,
// whose lines Apache reads only when their condition holds; each list
// runs from the outermost in, and both are empty at the virtual host's top
// level. php says a section around the line names PHP files
// (<FilesMatch \.php$>, Debian's ".+\.ph(?:ar|p|tml)$").
type apacheScope struct {
	sections, conds []*htaccess.Node
	php             bool
}

// within is the scope inside section n; under is the scope inside
// condition n. Each copies its list, so scopes never share one.
func (sc apacheScope) within(n *htaccess.Node) apacheScope {
	sc.sections = append(slices.Clip(sc.sections), n)
	sc.php = sc.php || strings.Contains(strings.ToLower(strings.Join(n.Args, " ")), ".ph")
	return sc
}

func (sc apacheScope) under(n *htaccess.Node) apacheScope {
	sc.conds = append(slices.Clip(sc.conds), n)
	return sc
}

// resolve is the virtual host's line or section n with the variables in
// it and in the lines within it put in as vars says Apache read them: a
// copy of each line that holds one, read as Apache read it, or kept as
// written, in vars, when a variable in it is not known. n itself when it
// holds none.
func (s *ApacheSite) resolve(n *htaccess.Node, vars apacheVars) *htaccess.Node {
	if !holdsVariable(n) {
		return n
	}
	r := *n
	if (n.Kind == htaccess.KindDirective || n.Kind == htaccess.KindSection) && hasVariable(nodeWords(n)) {
		l := vars(n)
		if l.first() == nil {
			r.Name, r.Args = l.args[0], l.args[1:]
		} else {
			s.vars[&r] = l
		}
	}
	if len(n.Children) > 0 {
		r.Children = make([]*htaccess.Node, len(n.Children))
		for i, c := range n.Children {
			r.Children[i] = s.resolve(c, vars)
		}
	}
	return &r
}

// unknownIn is the first variable in line n of the virtual host (as
// resolve gave it) whose value is not known, nil for none.
func (s *ApacheSite) unknownIn(n *htaccess.Node) *apacheUnknown {
	if l, ok := s.vars[n]; ok {
		return l.first()
	}
	return nil
}

// handlerVars notes a SetHandler, AddHandler, RemoveHandler or AddType
// line n of the virtual host with a variable whose value is not known
// (unknown), and the <Files> or <FilesMatch> sections around it with one
// (filesFor takes such a section for one that names some PHP files and
// not others). Sifruno reads the line, or the section, as written.
func (s *ApacheSite) handlerVars(n *htaccess.Node, unknown *apacheUnknown, sc apacheScope) {
	at := func(n *htaccess.Node) string { return fmt.Sprintf("%s line %d", s.File, n.Line) }
	const check = "check which PHP ran the website, and its PHP settings, before cutover."
	if unknown != nil {
		s.note(sitemodel.Item{Part: "php", Text: n.Name + " " + clip(strings.Join(n.Args, " ")) + ": " + unknown.known() + ". Sifruno reads the line as written, so which handler it names, and for which files, is not known: " + check, Where: at(n)})
	}
	for _, sec := range sc.sections {
		if u := s.unknownIn(sec); u != nil && (strings.EqualFold(sec.Name, "files") || strings.EqualFold(sec.Name, "filesmatch")) {
			s.note(sitemodel.Item{Part: "php", Text: "<" + sec.Name + " " + clip(strings.Join(sec.Args, " ")) + ">: " + u.known() + ". Sifruno takes it for a section that may name some of the website's PHP files and not others: " + check, Where: at(sec)})
		}
	}
}

// phpModules are the names <IfModule> matches for PHP's Apache module
// (mod_php), by the PHP version whose module has them. <IfModule NAME>
// holds when a loaded module has the name, and <IfModule !NAME> when none
// has (start_cond_section, test_ifmod_section and find_module in
// server/core.c of github.com/apache/httpd, 2.4.58). find_module compares
// the name exactly (strcmp, so case counts) with each compiled-in module's
// source file name, which ap_add_module (server/config.c) takes from
// __FILE__ without its folders, and with the name each LoadModule line
// gave a loaded module (mod_so's ap_find_loaded_module_symbol); Apache's
// documentation of <IfModule> names the same two, "rewrite_module is the
// identifier and mod_rewrite.c is the file name"
// (httpd.apache.org/docs/2.4/mod/core.html#ifmodule). PHP's module is
// declared in php-src sapi/apache2handler: php5_module in mod_php5.c on
// PHP-5.6, php7_module in mod_php7.c on PHP-7.4, php_module in mod_php.c
// from PHP-8.0 (PHP-8.3 alike), and LoadModule must name the module as the
// library exports it. Ubuntu 24.04's libphp8.3.so exports php_module and
// was built from ./sapi/apache2handler/mod_php.c (its __FILE__ string).
// mod_php8.c and php8_module name no module of any PHP, so they are not
// here: Debian's php8.x-fpm.conf guard <IfModule !mod_php8.c> always holds.
var phpModules = map[string]int{
	"php5_module": 5, "mod_php5.c": 5,
	"php7_module": 7, "mod_php7.c": 7,
	"php_module": 8, "mod_php.c": 8,
}

// ApacheModules is what the old server's Apache said in its list of
// loaded modules (ApacheModulesCommand): Known when the list was read,
// and PHP, the PHP version whose module it names, 0 for none. The zero
// value is a list not read. One ParseApacheModules read also holds every
// module the list names, which decides the main server's <IfModule>
// sections (ApacheMain); one made by hand, such as
// ApacheModules{Known: true, PHP: 8}, decides PHP's module only.
type ApacheModules struct {
	Known bool
	PHP   int
	// modules are the list's modules by the name it shows ("proxy_fcgi_module"),
	// true for one built into httpd (static) and false for one a
	// LoadModule line loaded (shared); nil when the list was not read.
	modules map[string]bool
}

// maxApacheModules bounds the modules read from one list; Ubuntu 24.04's
// Apache with every module it packages enabled loads about 150.
const maxApacheModules = 1024

// ParseApacheModules reads ApacheModulesCommand's answer: the lines after
// "Loaded Modules:", each " NAME (static)" or " NAME (shared)", where NAME
// is the name the module's LoadModule line gave it, the one <IfModule>
// also matches (phpModules). An answer without that line, as from a
// server without Apache, one that names the modules of two PHP versions,
// or one that names more than maxApacheModules modules, leaves the
// modules unknown.
func ParseApacheModules(out []byte) ApacheModules {
	var m ApacheModules
	for _, line := range strings.Split(string(out), "\n") {
		if line == "Loaded Modules:" {
			m.Known, m.modules = true, map[string]bool{}
			continue
		}
		name, kind, ok := strings.Cut(strings.TrimPrefix(line, " "), " ")
		if !m.Known || !ok || kind != "(static)" && kind != "(shared)" || !strings.HasSuffix(name, "_module") {
			continue
		}
		if v, ok := phpModules[name]; ok {
			if m.PHP != 0 && m.PHP != v {
				return ApacheModules{}
			}
			m.PHP = v
		}
		if _, seen := m.modules[name]; !seen && len(m.modules) == maxApacheModules {
			return ApacheModules{}
		}
		m.modules[name] = m.modules[name] || kind == "(static)"
	}
	return m
}

// apacheModuleFiles are the source file names an <IfModule> may name for
// the modules of Apache's own that decide which handler runs a website's
// PHP files, or under which <IfModule> its PHP lines stand, with the name
// Apache's list of loaded modules shows each under. <IfModule> matches a
// module by its source file name or by that name (phpModules), and an
// Apache module from mod_X.c is X_module: mod_so's load_module compares
// the two that way ("make sure name of preloaded module is mod_FOO.c,
// make sure name of structure being loaded is FOO_module",
// modules/core/mod_so.c). Each pair is the module's own declaration in
// github.com/apache/httpd, 2.4.58: proxy_fcgi_module in
// modules/proxy/mod_proxy_fcgi.c, proxy_module in mod_proxy.c,
// actions_module in modules/mappers/mod_actions.c, mime_module in
// modules/http/mod_mime.c, setenvif_module in
// modules/metadata/mod_setenvif.c, ssl_module in modules/ssl/mod_ssl.c,
// cgi_module and cgid_module in modules/generators, and the process
// models (MPMs) in server/mpm, whose files are prefork.c, worker.c and
// event.c (RHEL 9's conf.modules.d/20-php.conf loads mod_php inside
// <IfModule prefork.c>: php.modconf of gitlab.com/redhat/centos-stream/
// rpms/php, branch c9s); fcgid_module is in modules/fcgid/mod_fcgid.c of
// github.com/apache/httpd-mod_fcgid. Any other source file name stays not
// known: a third party's module need not follow the pattern.
var apacheModuleFiles = map[string]string{
	"mod_proxy.c": "proxy_module", "mod_proxy_fcgi.c": "proxy_fcgi_module", "mod_fcgid.c": "fcgid_module",
	"mod_actions.c": "actions_module", "mod_mime.c": "mime_module", "mod_setenvif.c": "setenvif_module",
	"mod_ssl.c": "ssl_module", "mod_cgi.c": "cgi_module", "mod_cgid.c": "cgid_module",
	"prefork.c": "mpm_prefork_module", "worker.c": "mpm_worker_module", "event.c": "mpm_event_module",
}

// noModule are names an <IfModule> may give that no module has:
// phpModules says why for mod_php8.c, the guard of Debian's
// php8.x-fpm.conf.
var noModule = map[string]bool{"mod_php8.c": true}

// moduleName is the name Apache's list shows the module an <IfModule>
// names (name, without its "!") under: the name itself for a module's
// name ("proxy_fcgi_module"), or the one a source file name stands for
// (phpModules, apacheModuleFiles), "" for a name no module has. ok is
// false when the list was not read, or when Sifruno cannot tell which
// module the name is.
func (m ApacheModules) moduleName(name string) (id string, ok bool) {
	switch {
	case m.modules == nil:
		return "", false
	case noModule[name]:
		return "", true
	case strings.HasSuffix(name, "_module") && !strings.ContainsAny(name, "./"):
		return name, true
	}
	if v, ok := phpModules[name]; ok {
		return phpModuleName(v), true
	}
	id, ok = apacheModuleFiles[name]
	return id, ok
}

// phpModuleName is the name of the PHP version's module that Apache's list
// of loaded modules shows ("php_module" for PHP 8).
func phpModuleName(version int) string {
	for name, v := range phpModules {
		if v == version && strings.HasSuffix(name, "_module") {
			return name
		}
	}
	return ""
}

// phpModuleCond reads an <IfModule> that names PHP's Apache module with
// one word, as Apache reads the word (a leading "!" negates it): the PHP
// version whose module it names, and whether it holds when that module is
// not loaded (not). ok is false for any other section.
func phpModuleCond(n *htaccess.Node) (version int, not, ok bool) {
	if !strings.EqualFold(n.Name, "IfModule") || len(n.Args) != 1 {
		return 0, false, false
	}
	name, not := strings.CutPrefix(n.Args[0], "!")
	version, ok = phpModules[name]
	return version, not, ok
}

// docRootSection reports a <Directory> section for the folder root, the
// virtual host's document root, itself: a path that is no regular
// expression (<Directory ~ ...>, <DirectoryMatch>) and no wildcard (*, ?,
// [...]), and that names root exactly, one trailing slash aside on either.
// Apache canonicalises a <Directory> path and gives it one trailing slash
// (dirsection in server/core.c), so /var/www/blog and /var/www/blog/ name
// the same folder; the parser has taken any quotes off already. Such a
// section applies to every file of the site, as the virtual host's own
// lines do.
func docRootSection(n *htaccess.Node, root string) bool {
	if !strings.EqualFold(n.Name, "Directory") || len(n.Args) != 1 || root == "" {
		return false
	}
	path := n.Args[0]
	if strings.HasPrefix(path, "~") || strings.ContainsAny(path, `*?[\`) {
		return false
	}
	trim := func(p string) string {
		if len(p) > 1 {
			return strings.TrimSuffix(p, "/")
		}
		return p
	}
	return trim(path) == trim(root)
}

// siteDir reports a <Directory> section n of the virtual host whose lines
// Apache applies to every file of the site, and the folder it names, as a
// clean absolute path: one for the document root itself
// (docRootSection), or, when the document root is one folder as written
// (siteRoot), one whose path names the document root or a folder above
// it, "/" included: an absolute path that is no regular expression and
// has no wildcard or variable (literalDir), as Apache cleans it.
// ap_directory_walk merges every <Directory> section whose path holds the
// folder of the file asked for, the virtual host's sections as the main
// server's (server/request.c of github.com/apache/httpd, 2.4.58), and
// every file of the site lies below its document root, so such a section
// applies to all of them. above says the folder is one above the document
// root. A section for a folder below the document root applies to that
// part of the site only; one for another folder, or any other section,
// is not reported.
//
// Apache matches a <Directory> path only once it has made it canonical:
// dirsection in server/core.c passes it to apr_filepath_merge with
// APR_FILEPATH_TRUENAME and gives it one trailing slash. On Unix that
// merge reads the path alone, not the disk: it drops empty and "." parts,
// takes away the part before each "..", and keeps "/" for a ".." at "/"
// (file_io/unix/filepath.c of github.com/apache/apr, 1.7.x; TRUENAME does
// nothing there), which is what path.Clean does to an absolute path. So
// /var/www//, /var/./www and /var/www/blog/.. all name /var/www, and
// literalDir's path.Clean gives the folder Apache matched: Apache 2.4.58
// with mod_php 8.3.6 applied <Directory /var/www//>, <Directory
// /var/./www>, <Directory /var/www/blog/public/sub/..> and <Directory
// /../var/www/x/../blog/> as the folders they clean to, merged by the
// length of those. A ".." needs no other rule: Apache matches the cleaned
// path as written, not the folder a symbolic link on the way leads to
// ("Directives applied to a particular <Directory> will not apply to
// files accessed from that same directory via a different path, such as
// via different symbolic links",
// httpd.apache.org/docs/2.4/mod/core.html#directory).
func (s *ApacheSite) siteDir(n *htaccess.Node) (folder string, above, ok bool) {
	root := siteRoot(s)
	if docRootSection(n, s.Root) {
		return cmp.Or(root, path.Clean(n.Args[0])), false, true
	}
	dir := literalDir(n)
	if root == "" || dir == "" || !withinDir(root, dir) {
		return "", false, false
	}
	return dir, dir != root, true
}

// patternDir reports a <Directory> section whose path has a wildcard (*,
// ?, [...]) or is a regular expression (<Directory ~ ...>), or a
// <DirectoryMatch>. ap_directory_walk matches such a section against the
// folders and file of each request (apr_fnmatch and ap_regexec in
// server/request.c of github.com/apache/httpd, 2.4.58), so it applied to
// the whole site, to part of it or to none of it, as its pattern matched;
// Sifruno does not match those against the site's folder.
func patternDir(n *htaccess.Node) bool {
	switch strings.ToLower(n.Name) {
	case "directorymatch":
		return true
	case "directory":
		return len(n.Args) > 0 && (n.Args[0] == "~" || strings.ContainsAny(n.Args[0], "*?["))
	}
	return false
}

// phpLine is a php_value, php_flag, php_admin_value or php_admin_flag line
// of a virtual host, and where it stands. For a line mod_php applied to
// the whole site (readPHP), folder is the folder its <Directory> section
// names, as Apache cleans it (siteDir), "" at the virtual host's top
// level, and above says that folder is one above the document root; for a
// line mod_php applied to one folder below the document root, folder is
// that folder (folderBelowRoot).
type phpLine struct {
	n      *htaccess.Node
	scope  apacheScope
	folder string
	above  bool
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
	return len(sc.sections) == 0 || sc.php
}

// handlerLine keeps a SetHandler, AddHandler or RemoveHandler line of the
// virtual host (name in lower case) that may decide which handler runs the
// site's PHP files over the main server's (own, set, add):
//
//   - A SetHandler in a <Files> or <FilesMatch> section that may name a PHP
//     file (filesFor) is own: Apache applies the virtual host's <Files>
//     sections after the main server's (ApacheMain.Inherit). One in a
//     section that names no PHP file sets nothing for them.
//   - A SetHandler outside every section, or in <Directory> sections only,
//     is set.
//   - A SetHandler in another section (<Location>, <If>) is own when it
//     names a handler that may run PHP (phpHandlerValue): Apache applies
//     those sections last of all.
//   - An AddHandler or RemoveHandler for .php, or an AddHandler whose
//     handler may run PHP, is add.
//   - An AddHandler for .php in <If "-f %{REQUEST_FILENAME}"> sections,
//     and otherwise in <Files> or <FilesMatch> sections that name every
//     PHP file only, is late too (lateSections), unless a condition
//     (<IfModule>, <IfDefine>) stands around it.
//
// The conditions around a line count as holding for own, set and add: a
// line kept as one of them only ever keeps the site's PHP judged from its
// virtual host alone.
func (p *apacheSitePHP) handlerLine(name string, n *htaccess.Node, sc apacheScope) {
	if len(n.Args) == 0 {
		return
	}
	switch name {
	case "sethandler":
		files, other := false, false
		for _, sec := range sc.sections {
			switch strings.ToLower(sec.Name) {
			case "files", "filesmatch":
				if filesFor(sec) == filesNone {
					return
				}
				files = true
			case "directory", "directorymatch":
			default:
				other = true
			}
		}
		switch {
		case files, other && phpHandlerValue(n.Args[0]):
			p.own = cmp.Or(p.own, n)
		case !other:
			p.set = cmp.Or(p.set, n)
		}
	case "addhandler":
		if phpExtension(n.Args[1:]) || phpHandlerValue(n.Args[0]) {
			p.add = cmp.Or(p.add, n)
		}
		if phpExtension(n.Args[1:]) && len(sc.conds) == 0 && lateSections(sc.sections) {
			p.late = cmp.Or(p.late, n)
		}
	case "removehandler":
		if phpExtension(n.Args) {
			p.add = cmp.Or(p.add, n)
			p.lateOff = p.lateOff || slices.ContainsFunc(sc.sections, ifSection)
		}
	}
}

// lateSections reports sections around an AddHandler line of a virtual
// host that Apache merges after every line of the main server outside an
// <If> section, and that hold for every PHP file that exists: at least one
// <If "-f %{REQUEST_FILENAME}">, and otherwise <Files> or <FilesMatch>
// sections that name every PHP file (filesFor). Apache applies the <If>
// sections last, after the <Directory>, <Files> and <Location> sections,
// "even when they are enclosed in any of the preceding contexts"
// (httpd.apache.org/docs/2.4/sections.html, "How the sections are
// merged"): walk_location_and_if runs ap_if_walk after ap_location_walk,
// and ap_if_walk_sub merges each <If> that holds over the request's
// configuration (server/request.c of github.com/apache/httpd, 2.4.58). An
// AddHandler of the main server in an <If> may still come after it: the
// <If> sections merge in the order the walks met them, and those inside a
// <Files> section within a <Directory> come after the virtual host's own
// <Files> sections (merge_core_dir_configs appends sec_if as it appends
// sec_file, server/core.c). The condition is the one DirectAdmin's
// virtual hosts use (docs.directadmin.com/webservices/php/php-fpm.html),
// the one <If> apacheSite reads: a PHP file it fails for does not exist,
// so no PHP ran for it. Apache 2.4.58 with PHP-FPM 8.3.6 ran a PHP file
// so (the proof run at integration): the virtual host's pool over the main
// server's AddHandler at its top level, in a <Directory>, a <Files>, a
// <Location> and its top-level <If>; the main server's pool where its
// AddHandler stood in an <If> within a <Files> section of a <Directory>,
// and where it set SetHandler.
func lateSections(sections []*htaccess.Node) bool {
	late := false
	for _, sec := range sections {
		switch strings.ToLower(sec.Name) {
		case "if":
			if len(sec.Args) != 1 || sec.Args[0] != "-f %{REQUEST_FILENAME}" {
				return false
			}
			late = true
		case "files", "filesmatch":
			if filesFor(sec) != filesAll {
				return false
			}
		default:
			return false
		}
	}
	return late
}

// ifSection reports an <If>, <ElseIf> or <Else> section, which Apache
// applies after every other section (lateSections).
func ifSection(sec *htaccess.Node) bool {
	switch strings.ToLower(sec.Name) {
	case "if", "elseif", "else":
		return true
	}
	return false
}

// phpHandlerValue reports a handler that may run PHP: one that names PHP
// (mod_php's, cPanel's application/x-httpd-ea-php81, suPHP's), a proxy
// (PHP-FPM's proxy:unix:...|fcgi://...), or a FastCGI handler (mod_fcgid's
// fcgid-script, CloudLinux's mod_lsapi).
func phpHandlerValue(value string) bool {
	v := strings.ToLower(value)
	return strings.Contains(v, "php") || strings.Contains(v, "proxy:") || strings.Contains(v, "fcgi") || strings.Contains(v, "lsapi")
}

// phpExtension reports an AddHandler or RemoveHandler line's extensions
// that name .php, as mod_mime reads them: without a leading dot, in any
// case (add_extension_info and remove_extension_info in
// modules/http/mod_mime.c of github.com/apache/httpd, 2.4.58).
func phpExtension(exts []string) bool {
	return slices.ContainsFunc(exts, func(e string) bool { return strings.EqualFold(strings.TrimPrefix(e, "."), "php") })
}

// rejudge judges the site's PHP lines again against run (readPHP), first
// taking away what the last judgement added to Notes, Refused and
// PHPValue (readPHP sets FolderPHP afresh).
func (s *ApacheSite) rejudge(run phpRun) {
	p := s.php
	for _, item := range p.notes {
		if i := slices.Index(s.Notes, item); i >= 0 {
			s.Notes = slices.Delete(s.Notes, i, i+1)
		}
	}
	for _, item := range p.refused {
		if i := slices.Index(s.Refused, item); i >= 0 {
			s.Refused = slices.Delete(s.Refused, i, i+1)
		}
	}
	s.PHPValue = htaccess.PHPINI{}
	s.readPHP(run)
}

// readPHP decides what the virtual host's PHP lines (s.php) did on the old
// server and carries the ones mod_php applied to the whole site
// (PHPValue); s.php.versions are the PHP versions whose module the virtual
// host's <IfModule> sections name (phpModules), and s.php.mods what
// Apache's list of loaded modules said of PHP. run is the handler other
// than mod_php that runs the site's PHP files: the virtual host's own, as
// apacheSite reads it, or the one ApacheMain.Inherit finds the old
// server's own configuration hands them to over the virtual host's
// (run.main). What it adds to Notes and Refused is kept in s.php, so a
// later judgement can take it away (rejudge).
//
// The website's PHP is mod_php when the virtual host hands PHP files to no
// other handler (PHP-FPM's proxy, or otherPHPHandler's) and Apache took one
// of these lines outside every condition, at its top level or in one of
// its <Directory> sections for the document root or a folder above it
// (siteDir). A line no loaded module takes is a configuration error
// ("Invalid command", ap_walk_config_sub in server/config.c of
// github.com/apache/httpd, 2.4.x), in a <Directory> section too, whose
// lines Apache reads at start (dirsection in server/core.c), on which
// httpd -S, the move's list of virtual hosts, exits 1 (server/main.c),
// and only a PHP module takes these. A handler the server's own
// configuration sets for every site does not take such a site's PHP from
// mod_php on RHEL and its rebuilds: their php.conf hands PHP to PHP-FPM
// only inside <IfModule !mod_php.c>, and to mod_php inside
// <IfModule mod_php.c> (php.conf of
// gitlab.com/redhat/centos-stream/rpms/php, branch c9s). Debian enables
// mod_php for Apache when it installs it and leaves PHP-FPM off
// (debian/libapache2-mod-php.postinst.extra and
// debian/php-fpm.postinst.extra in salsa.debian.org/php-team/php, branch
// debian/main/8.2); an administrator who also enables its php8.x-fpm.conf
// by hand (a2enconf) hands PHP to PHP-FPM, as that file's guard
// <IfModule !mod_php8.c> names no module PHP 8 has (phpModules), so it
// always holds. The virtual host alone does not show that, so the plan
// says which PHP it took the site's to be (serverPHPSettings), and
// ApacheMain.Inherit judges the lines again when the server's own
// configuration, read where Apache reads it, shows which handler goes over
// the virtual host's.
//
// What mod_php applied to every request of the site (php-src
// sapi/apache2handler/apache_config.c, PHP-5.6, PHP-7.4 and PHP-8.3
// alike) comes in this order, each later line for a setting going over
// what came before it:
//
//   - the lines at the virtual host's top level, which are the defaults
//     every request of the virtual host starts from (r->per_dir_config =
//     r->server->lookup_defaults in server/request.c);
//   - then its <Directory> sections for the document root and for the
//     folders above it, "/" included, each path as Apache cleans it
//     (/var/www//, /var/./www and /var/www/blog/.. name /var/www;
//     siteDir): ap_directory_walk merges the <Directory> sections that
//     hold for a file's folder, the shortest path first and those for one
//     folder in the order they stand, each folder's .htaccess after its
//     sections, and lays them over those defaults ("How the sections are
//     merged", httpd.apache.org/docs/2.4/sections.html). So a line there
//     goes over a top-level line for the same setting wherever the two
//     stand in the file, a line in a section for a longer path over one
//     for a shorter path wherever each stands, and the root .htaccess,
//     which modPHPSettings in internal/hostaccounts lays over these
//     settings, over all of them.
//
// Within the top level or one section the last line for a name wins,
// whatever its kind (real_value_hnd). Over what came before, a line wins
// unless it is a php_value or php_flag line (PHP_INI_PERDIR) and what came
// before a php_admin one (PHP_INI_SYSTEM): merge_php_config keeps the
// higher (should_overwrite_per_dir_entry). So a top-level php_admin line
// locks its setting against a php_value line in a <Directory> section, a
// php_admin line in a section for a folder above the document root
// locks it against a php_value line in one for a longer path, and a
// php_admin line in any of them against the root .htaccess. Apache 2.4.58
// with mod_php 8.3.6 applied exactly this.
//
// A line inside an <IfModule> for PHP's module (phpModules) applied as the
// same line outside it when its condition held. The move reads which PHP
// module the old server's Apache loads from Apache's own list of loaded
// modules (mods, ApacheModulesCommand), and each condition then held or
// did not: a line in <IfModule mod_php7.c> on an Apache that loads PHP 8's
// php_module did nothing, as Apache 2.4.58 with mod_php 8.3.6 skipped such
// lines, and is not carried, with a note that names the list's PHP module.
//
// When that list could not be read, a line Apache took outside every
// condition still shows a PHP module was loaded, but each PHP version's
// module has its own names. When the virtual host's <IfModule> sections
// name one PHP version's module only, Sifruno then takes that version's to
// be the loaded one, as a virtual host is written for its server's PHP: a
// line in <IfModule mod_php.c> then applied as a top-level one and
// carries, and a line in <IfModule !mod_php.c> never did. That one is not
// carried, with a note that it did nothing: the note shows a person what
// Sifruno took the old server's PHP to be, which a server upgraded to
// another PHP without its virtual hosts would belie. Lines carried from a
// section for PHP 5's or 7's module get an info note for the same reason.
// When the sections name more than one version's module, or no line shows
// a PHP module was loaded, whether such a line applied is not known, so it
// is not carried, and the plan names it. Lines inside the conditions of
// several sections count only when all of them held.
//
// A line in any other section (apacheScope) applied to that part of the
// site only, so it is not carried for the whole site: Apache 2.4.58 with
// mod_php 8.3.6 did not apply a <Directory> line for a folder below the
// document root to a page at the document root, however its path was
// written. A line whose one section is a <Directory> for a folder below
// the document root that names one folder as written (folderBelowRoot)
// gets the same judgement of its conditions as a line for the whole site,
// and one that applied is kept for that folder (FolderPHP) when the site's
// PHP was mod_php, and is a note otherwise. Nor is one in a
// section (<Files>, <If>) within a <Directory> section that applies to the
// whole site, or in a <Directory> section for a folder above the document
// root when the document root is not one folder as written. A line in a
// <Directory> section whose path has a wildcard or is a regular
// expression, or in a <DirectoryMatch> (patternDir), applied to the whole
// site, to part of it or to none of it, as the pattern matched: Apache
// 2.4.58 with mod_php 8.3.6 applied <Directory /var/www/bl*> and
// <DirectoryMatch ^/var/www/blog> to every page of a site at
// /var/www/blog/public, <Directory /var/www/zz*> to none and
// <Directory ~ ^/var/www/blog/public/sub> to its /sub folder only. Sifruno
// does not match those against the site's folder, so the line is not
// carried, and its note says whether it applied is not known, as the note
// on such a section of Apache's main server does (apacheWalk.phpLine). Nor
// is one in an <IfModule> for a module other than PHP's, an <IfDefine> or
// an <IfVersion>, whose condition on the old server Sifruno does not
// decide.
// A line of a site whose PHP is PHP-FPM did nothing there: mod_php runs
// only the requests handed to it (php_handler declines the rest), and
// PHP-FPM does not read Apache's configuration.
//
// The PHP lines of Apache's main server that held for the site
// (s.php.main, ApacheMain.mainPHP) count for a site whose PHP was
// mod_php: the main server hands its PHP files to mod_php (ModPHP), or the
// virtual host's own lines show it as above. mergePHP lays the virtual
// host's lines over them as mod_php does, and each setting carries from
// the line that won, with that line's file. A main server's line that
// tells PHP where the old server keeps its own error log, sessions,
// caches or temporary files (RHEL's php.conf sets session.save_path
// /var/lib/php/session) is named in one note and not carried, as a PHP-FPM
// pool's is: this server's PHP keeps the website's in folders of its own.
// A site whose PHP ran in PHP-FPM gets one note that those lines did
// nothing for it, and a site whose PHP ran in another handler nothing.
func (s *ApacheSite) readPHP(run phpRun) {
	p := s.php
	file, lines, versions, mods := p.file, p.lines, p.versions, p.mods
	p.notes, p.refused, p.run = nil, nil, run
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
	notCarried := func(line int, name, why string) {
		notes = append(notes, lined{line, sitemodel.Item{Part: "php", Text: "The PHP setting " + clip(name) + " in the website's virtual host is not carried: " + strings.TrimSuffix(why, ".") + ".", Where: fmt.Sprintf("%s line %d", file, line)}})
	}
	// part is the section that kept a line from the whole site: any but a
	// <Directory> for the document root or a folder above it (siteDir)
	// with nothing else around the line. It applied the line to part of
	// the site only, or, for a pattern section (patternDir), to as much of
	// it as the pattern matched.
	part := func(sc apacheScope) *htaccess.Node {
		for i, sec := range sc.sections {
			if _, _, ok := s.siteDir(sec); i > 0 || !ok {
				return sec
			}
		}
		return nil
	}
	// loaded says Apache took a line for the whole site outside every
	// condition, so it had a PHP module loaded; version is then the PHP
	// version whose module that was, when the <IfModule> sections name one.
	// Apache's own list of loaded modules (mods), when it was read, names
	// the version instead, and nothing is taken from the sections.
	loaded := false
	for _, l := range lines {
		loaded = loaded || run.fpm == "" && run.other == "" && part(l.scope) == nil && len(l.scope.conds) == 0 && (len(l.n.Args) == 2 || s.unknownIn(l.n) != nil)
	}
	version := 0
	switch {
	case mods.Known:
		version = mods.PHP
	case loaded && len(versions) == 1:
		for v := range versions {
			version = v
		}
	}
	// loads says what the list of loaded modules showed of PHP.
	loads := "names no PHP module"
	if version != 0 {
		loads = "names " + phpVersionOf(version) + " module, " + phpModuleName(version)
	}
	// whole are the lines mod_php applied to the whole site, folders those
	// it applied to one folder below the document root, and older the
	// first <IfModule> for PHP 5's or 7's module around one of them. The
	// live proof ran a virtual host written for PHP 7 on PHP 8, where
	// <IfModule mod_php7.c> did not hold and its lines did nothing, so a
	// site whose PHP is taken from such a section is told to check it.
	var whole, folders []phpLine
	var older *htaccess.Node
	// took says Apache took a line for the whole site whose variable is
	// not known, which shows mod_php ran the site's PHP as a carried line
	// does.
	took := false
	for _, l := range lines {
		n, sc := l.n, l.scope
		// off is the outermost condition around the line that did not
		// hold, and unknown the outermost one that may not have held.
		var off, unknown *htaccess.Node
		for _, c := range sc.conds {
			v, not, ok := phpModuleCond(c)
			switch {
			case ok && mods.Known && (v == version) == not, ok && !mods.Known && v == version && not:
				off = cmp.Or(off, c)
			case ok && (mods.Known || v == version):
			default:
				unknown = cmp.Or(unknown, c)
			}
		}
		in := part(sc)
		// A line for one folder below the document root is judged as a
		// line for the whole site, and kept for its folder.
		folder := s.folderBelowRoot(sc)
		if folder != "" {
			in = nil
		}
		switch {
		case run.fpm != "" && run.main:
			note(n, "the old server's own Apache configuration hands PHP files to PHP-FPM ("+clip(run.fpm)+", "+run.where+"), which does not read Apache's PHP lines, and mod_php runs only the scripts handed to it, so the line did nothing on the old server. It is not carried.")
		case run.fpm != "":
			note(n, "the virtual host hands the website's PHP to PHP-FPM ("+clip(run.fpm)+"), which does not read Apache's PHP lines, and mod_php runs only the scripts handed to it, so the line did nothing on the old server. It is not carried.")
		case run.other != "" && run.main:
			note(n, "the old server's own Apache configuration hands PHP files to "+clip(run.other)+" ("+run.where+"), not to mod_php, the one PHP that reads these lines, so what the line did on the old server is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.")
		case run.other != "":
			note(n, "the virtual host hands PHP files to "+clip(run.other)+" ("+run.where+"), not to mod_php, the one PHP that reads these lines, so what the line did on the old server is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.")
		case in != nil && s.unknownIn(in) != nil:
			note(n, "it is inside "+section(in)+". "+s.unknownIn(in).known()+". So whether the line applied to the website is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.")
		case in != nil && patternDir(in):
			note(n, "the virtual host sets this in "+section(in)+", which names folders with a wildcard or a regular expression, and Sifruno does not match those against the website's folder, so whether the line applied to the website is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.")
		case in != nil:
			note(n, "it is inside "+section(in)+", so on the old server it applied there only, and this server sets PHP options for the whole site. It is not carried.")
		case off != nil && mods.Known:
			v, not, _ := phpModuleCond(off)
			when := "is loaded"
			if not {
				when = "is not loaded"
			}
			note(n, "it is inside "+section(off)+", which Apache reads only when "+phpVersionOf(v)+" module "+when+", and the list of modules the old server's Apache loads (httpd -M) "+loads+", so the line did nothing on the old server. It is not carried.")
		case off != nil:
			note(n, "it is inside "+section(off)+", which Apache skips while "+phpVersionOf(version)+" module is loaded. Apache took this virtual host's other PHP lines, so a PHP module was loaded, and the virtual host names no other PHP version's, so the line did nothing on the old server. It is not carried.")
		case unknown != nil && loaded && phpModuleNamed(unknown):
			v, not, _ := phpModuleCond(unknown)
			when := "is loaded"
			if not {
				when = "is not loaded"
			}
			note(n, "it is inside "+section(unknown)+", which Apache reads only when "+phpVersionOf(v)+" module "+when+", and this virtual host names the Apache modules of more than one PHP version. The old server's Apache did not list the modules it loads (httpd -M), so whether the line applied is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.")
		case unknown != nil && strings.EqualFold(unknown.Name, "IfModule"):
			why := "the old server's Apache did not list the modules it loads (httpd -M; PHP 8's is php_module in mod_php.c, PHP 7's php7_module in mod_php7.c)"
			if mods.Known {
				why = "Sifruno decides a virtual host's <IfModule> sections from the old server's list of loaded modules (httpd -M) for PHP's module only"
			}
			note(n, "it is inside "+section(unknown)+", which Apache reads only when that module is loaded (or, with !, is not), and "+why+", so whether the line applied is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.")
		case unknown != nil:
			note(n, "it is inside "+section(unknown)+", which Apache reads only when its condition holds, and whether it held on the old server is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.")
		case s.unknownIn(n) != nil:
			// Apache took the line (it holds for the whole site, outside
			// every condition), so mod_php was loaded, but what it set is
			// not known.
			note(n, s.unknownIn(n).known()+". It is not carried; if the site needs the setting, set it again in the website's PHP settings.")
			took = true
		case len(n.Args) != 2:
			note(n, "a line without a setting name and one value, which Apache refuses. It is not carried.")
		case folder != "":
			l.folder = folder
			folders = append(folders, l)
		default:
			if len(sc.sections) > 0 {
				l.folder, l.above, _ = s.siteDir(sc.sections[0])
			}
			whole = append(whole, l)
			if len(sc.conds) > 0 && version < 8 && !mods.Known {
				older = cmp.Or(older, sc.conds[0])
			}
		}
	}
	// mod says the website's PHP was mod_php: the main server hands its PHP
	// files to it (ModPHP), or Apache took the virtual host's own PHP lines
	// with no other handler for them. Only then do the main server's PHP
	// lines count (mainPHP).
	mod := run.fpm == "" && run.other == "" && (s.ModPHP != "" || len(whole) > 0 || took)
	var main []apacheMainPHPLine
	var mainNotes []sitemodel.Item
	if mod {
		main = p.main
		mainNotes = slices.Clone(p.mainNotes)
	}
	s.FolderPHP = nil
	for _, l := range folders {
		if !mod {
			note(l.n, "it is inside "+section(l.scope.sections[0])+", so on the old server it applied to that folder only. Sifruno carries PHP settings for one folder only from a site whose PHP ran in mod_php, and nothing in the old server's configuration shows that for this site. It is not carried: check that folder's pages on the copy before cutover.")
			continue
		}
		s.FolderPHP = append(s.FolderPHP, s.folderLine(l))
		if len(l.scope.conds) > 0 && version < 8 && !mods.Known {
			older = cmp.Or(older, l.scope.conds[0])
		}
	}
	if older != nil {
		notes = append(notes, lined{older.Line, sitemodel.Item{Part: "info", Text: "Sifruno counts the PHP lines in the virtual host's <IfModule> sections for " + phpVersionOf(version) + " module, the first " + section(older) + ", as applied: Apache reads them only when that module is loaded, the virtual host names no other PHP version's module, and the old server's Apache did not list the modules it loads (httpd -M), so Sifruno takes the old server's PHP to be PHP " + strconv.Itoa(version) + ". If it ran a later PHP, whose module has other names (PHP 8's is php_module in mod_php.c), those lines did nothing there: check the carried PHP settings before cutover.", Where: at(older)}})
	}
	mainNotCarried := func(file string, line int, name, why string) {
		mainNotes = append(mainNotes, sitemodel.Item{Part: "php", Text: "The PHP setting " + clip(name) + " in Apache's main server configuration is not carried: " + strings.TrimSuffix(why, ".") + ".", Where: fmt.Sprintf("%s line %d", file, line)})
	}
	if run.fpm != "" && len(p.main) > 0 {
		first := fmt.Sprintf("%s line %d", p.main[0].file, p.main[0].n.Line)
		more := ""
		if n := len(p.main) - 1; n > 0 {
			more = " and " + strconv.Itoa(n) + " more"
		}
		mainNotes = append(mainNotes, sitemodel.Item{Part: "info", Text: "Apache's main server sets PHP lines for the website (" + first + more + "), which only mod_php reads, and the website's PHP ran in PHP-FPM, so they did nothing for it and are not carried.", Where: first})
	}
	won := mergePHP(whole, main, func(l mergeLine, name, why string) {
		if l.main {
			mainNotCarried(l.file, l.n.Line, name, why)
			return
		}
		notCarried(l.n.Line, name, why)
	})
	// The lines that won: the main server's in the order Apache read them,
	// each file's apart, as ApachePHPSettings reads one file, and then the
	// virtual host's. A main server's line that names a folder or file of
	// the old server's own (htaccess.FPMPoolSettings' Own) is named, not
	// carried, as a PHP-FPM pool's is (ServerSite.settingNotes).
	var top []htaccess.PoolLine
	var files []string
	byFile := map[string][]htaccess.PoolLine{}
	var own []string
	ownAt := ""
	for _, w := range won {
		pl := htaccess.PoolLine{Line: w.n.Line, Directive: strings.ToLower(w.n.Name), Name: w.n.Args[0], Value: w.n.Args[1]}
		switch {
		case !w.main:
			top = append(top, pl)
		case len(htaccess.FPMPoolSettings("", []htaccess.PoolLine{{Directive: "php_value", Name: pl.Name, Value: pl.Value}}).Own) > 0:
			own = append(own, pl.Name)
			ownAt = cmp.Or(ownAt, fmt.Sprintf("%s line %d", w.file, w.n.Line))
		default:
			if _, ok := byFile[w.file]; !ok {
				files = append(files, w.file)
			}
			byFile[w.file] = append(byFile[w.file], pl)
		}
	}
	type judged struct {
		file string
		main bool
		ini  htaccess.PHPINI
		off  *htaccess.PoolLine
	}
	var all []judged
	for _, f := range files {
		ini, off := htaccess.ApachePHPSettings(f, byFile[f])
		all = append(all, judged{f, true, ini, off})
	}
	if len(top) > 0 {
		ini, off := htaccess.ApachePHPSettings(file, top)
		all = append(all, judged{file, false, ini, off})
	}
	for _, j := range all {
		v := &s.PHPValue
		v.Settings = append(v.Settings, j.ini.Settings...)
		v.NotCarried = append(v.NotCarried, j.ini.NotCarried...)[:min(len(v.NotCarried)+len(j.ini.NotCarried), htaccess.MaxININotCarried)]
		v.AdminNotCarried = append(v.AdminNotCarried, j.ini.AdminNotCarried...)[:min(len(v.AdminNotCarried)+len(j.ini.AdminNotCarried), htaccess.MaxININotCarried)]
		for _, w := range j.ini.Warnings {
			if j.main {
				w.Reason = strings.Replace(w.Reason, "the old server's Apache virtual host set it", "the old server's Apache main server configuration set it", 1)
			}
			v.Warnings = append(v.Warnings, w)
		}
		for _, w := range slices.Concat(j.ini.NotCarried, j.ini.AdminNotCarried) {
			if j.main {
				mainNotCarried(w.File, w.Line, w.Directive, w.Reason)
			} else {
				notCarried(w.Line, w.Directive, w.Reason)
			}
		}
		if off := j.off; off != nil {
			refused := sitemodel.Item{Part: "php", Text: off.Directive + " engine " + clip(off.Value) + ": the old server's mod_php ran none of this website's PHP files (with engine off it hands each request back to Apache, which answers with the file itself), and this server would run them. Sifruno does not move a website whose scripts were off.", Where: fmt.Sprintf("%s line %d", j.file, off.Line)}
			if j.main {
				refused.Text = off.Directive + " engine " + clip(off.Value) + ": Apache's main server turns mod_php off for the website, so the old server's mod_php ran none of its PHP files (with engine off it hands each request back to Apache, which answers with the file itself), and this server would run them. Sifruno does not move a website whose scripts were off."
			}
			s.Refused = append(s.Refused, refused)
			p.refused = append(p.refused, refused)
		}
	}
	if len(own) > 0 {
		mainNotes = append(mainNotes, sitemodel.Item{Part: "info", Text: "Apache's main server on the old server told PHP where the old server keeps its error log, sessions, caches or temporary files (" + clip(strings.Join(own, ", ")) + "); this server's PHP keeps the website's in folders of its own.", Where: ownAt})
	}
	if mod {
		s.PHPValue.ModPHP = true
	}
	sort.SliceStable(notes, func(i, j int) bool { return notes[i].line < notes[j].line })
	for _, n := range notes {
		s.Notes = append(s.Notes, n.item)
		p.notes = append(p.notes, n.item)
	}
	for _, item := range mainNotes {
		s.Notes = append(s.Notes, item)
		p.notes = append(p.notes, item)
	}
}

// mergeLine is a PHP line mergePHP lays over the others: the virtual
// host's, or one of Apache's main server (main) in file.
type mergeLine struct {
	n    *htaccess.Node
	file string
	main bool
}

// mergePHP lays the PHP lines mod_php applied to the whole site (readPHP,
// each with the folder of its <Directory> section as Apache cleans it,
// phpLine.folder) and the main server's lines that hold for the site
// (ApacheMain.mainPHP) over each other as mod_php does. It returns the
// line that won for each setting, the main server's first in the order
// Apache read them and then the virtual host's in the order they stand,
// and names each other line with why it did not (notCarried, with the
// line, its setting and why).
//
// mod_php keeps the lines of one configuration in a table, the last line
// for a setting over the ones before it whatever their kind
// (real_value_hnd), and merges a configuration over the one Apache
// merged before it so that a line goes over what came before unless it
// is a php_value or php_flag line (PHP_INI_PERDIR) and what came before a
// php_admin one (PHP_INI_SYSTEM): merge_php_config copies the earlier
// table and lays each entry of the later one over it when its status is
// not lower (should_overwrite_per_dir_entry; php-src
// sapi/apache2handler/apache_config.c, PHP-8.3). Apache merges, for a
// request (github.com/apache/httpd, 2.4.58):
//
//   - the main server's lines outside every section, then the virtual
//     host's, which ap_fixup_virtual_hosts (server/config.c) merges over
//     the main server's for every virtual host;
//   - then the <Directory> sections that hold for the file's folder, the
//     main server's and the virtual host's in one list
//     (merge_core_server_configs in server/core.c appends the virtual
//     host's to the main server's), sorted by the number of parts of their
//     path as dirsection in server/core.c made it canonical (siteDir), "/"
//     first with none, and then by their place in that list
//     (ap_core_reorder_directories and reorder_sorter in server/core.c,
//     which ap_fixup_virtual_hosts in server/config.c runs for each
//     virtual host), so a section for a longer path after one for a
//     shorter path, whoever's each is and wherever each stands, and for
//     one folder the main server's sections in the order Apache read them
//     and then the virtual host's in the order they stand.
//
// Apache 2.4.58 with mod_php 8.3.6 applied exactly this: a virtual host's
// php_value over the main server's, the main server's php_admin_value
// over a virtual host's php_value (ini_set refused too), the main
// server's <Directory> for a folder above the document root over the
// virtual host's top-level line, the virtual host's <Directory> for the
// document root over the main server's for the same folder, read after
// it, and the virtual host's own <Directory> sections for "/" and the
// folders above its document root merged by the length of their path with
// the main server's, the virtual host's after the main server's for one
// folder, a path written with //, /./ or .. counting as it reads once
// cleaned (<Directory /var/./www> after the main server's
// <Directory /var/www>, <Directory /var/www//blog//public//> after
// <Directory /var/./www> though it stands first).
func mergePHP(lines []phpLine, main []apacheMainPHPLine, notCarried func(l mergeLine, name, why string)) []mergeLine {
	// A layer is one configuration: the main server's or the virtual
	// host's top level (dir nil), or one <Directory> section, with its
	// lines in the order they stand, and the number of parts of its path
	// (depth); above says a virtual host's section is for a folder above
	// the document root.
	type layer struct {
		main  bool
		dir   *htaccess.Node
		file  string
		seq   int
		depth int
		above bool
		lines []mergeLine
	}
	depth := func(folder string) int {
		if folder == "/" {
			return 0
		}
		return strings.Count(folder, "/")
	}
	mainTop, vhostTop := &layer{main: true}, &layer{}
	var dirs []*layer
	order := map[*htaccess.Node]int{}
	for i, l := range main {
		order[l.n] = i
		ly := mainTop
		if l.sec != nil {
			i := slices.IndexFunc(dirs, func(d *layer) bool { return d.seq == l.sec.seq })
			if i < 0 {
				i = len(dirs)
				dirs = append(dirs, &layer{main: true, dir: l.sec.n, file: l.sec.file, seq: l.sec.seq, depth: depth(l.dir)})
			}
			ly = dirs[i]
		}
		ly.lines = append(ly.lines, mergeLine{n: l.n, file: l.file, main: true})
	}
	for _, l := range lines {
		ly := vhostTop
		if len(l.scope.sections) > 0 {
			// siteDir: a <Directory> section for the document root or a
			// folder above it, l.folder.
			dir := l.scope.sections[0]
			i := slices.IndexFunc(dirs, func(d *layer) bool { return !d.main && d.dir == dir })
			if i < 0 {
				i = len(dirs)
				dirs = append(dirs, &layer{dir: dir, depth: depth(l.folder), above: l.above})
			}
			ly = dirs[i]
		}
		ly.lines = append(ly.lines, mergeLine{n: l.n})
	}
	// The main server's sections stand before the virtual host's, each in
	// the order they were met, so a stable sort keeps both orders.
	slices.SortStableFunc(dirs, func(a, b *layer) int { return a.depth - b.depth })
	layers := append([]*layer{mainTop, vhostTop}, dirs...)
	admin := func(n *htaccess.Node) bool { return strings.HasPrefix(strings.ToLower(n.Name), "php_admin_") }
	at := func(l mergeLine) string {
		if l.main {
			return fmt.Sprintf("%s line %d", l.file, l.n.Line)
		}
		return "line " + strconv.Itoa(l.n.Line)
	}
	who := func(l mergeLine) string {
		if l.main {
			return "Apache's main server"
		}
		return "the virtual host"
	}
	section := func(ly *layer) string {
		where := "line " + strconv.Itoa(ly.dir.Line)
		if ly.main {
			where = fmt.Sprintf("%s line %d", ly.file, ly.dir.Line)
		}
		return "<" + ly.dir.Name + " " + clip(strings.Join(ly.dir.Args, " ")) + "> (" + where + ")"
	}
	type winner struct {
		l  mergeLine
		ly *layer
	}
	won := map[string]winner{}
	for _, ly := range layers {
		last := map[string]int{}
		for i, l := range ly.lines {
			last[l.n.Args[0]] = i
		}
		for i, l := range ly.lines {
			name := l.n.Args[0]
			if j := last[name]; j != i {
				later := ly.lines[j]
				if l.main {
					notCarried(l, name, "a later line of Apache's main server ("+at(later)+") sets it again, and mod_php keeps the later line")
				} else {
					notCarried(l, name, "a later line of the virtual host (line "+strconv.Itoa(later.n.Line)+") sets it again, and mod_php keeps the later line")
				}
				continue
			}
			prev, ok := won[name]
			vhosts := ok && !prev.l.main && !l.main
			switch {
			case !ok:
			case admin(l.n) || !admin(prev.l.n):
				var why string
				switch {
				case vhosts && prev.ly.dir == nil && ly.above:
					why = "line " + strconv.Itoa(l.n.Line) + " in " + section(ly) + " sets it again, and Apache applies a <Directory> section for a folder above the document root over the virtual host's own lines, wherever it stands"
				case vhosts && prev.ly.dir == nil:
					why = "line " + strconv.Itoa(l.n.Line) + " in " + section(ly) + " sets it again, and Apache applies a <Directory> section for the document root over the virtual host's own lines, wherever it stands"
				case vhosts && prev.ly.depth == ly.depth:
					why = "line " + strconv.Itoa(l.n.Line) + " in a later " + section(ly) + " sets it again, and Apache applies the sections for one folder in the order they stand"
				case vhosts:
					why = "line " + strconv.Itoa(l.n.Line) + " in " + section(ly) + " sets it again, and Apache applies a <Directory> section for a longer path after one for a shorter path, wherever each stands"
				case ly.dir == nil:
					// The virtual host's top level over the main server's.
					why = "the virtual host sets it again (line " + strconv.Itoa(l.n.Line) + "), and Apache lays a virtual host's own lines over the main server's"
				case prev.ly.dir == nil:
					why = who(l) + " sets it again at " + at(l) + ", in " + section(ly) + ", and Apache applies a <Directory> section that holds the document root over the lines outside every section, wherever it stands"
				case prev.ly.depth < ly.depth:
					why = who(l) + " sets it again at " + at(l) + ", in " + section(ly) + ", and Apache applies a <Directory> section for a longer path after one for a shorter path"
				default:
					why = who(l) + " sets it again at " + at(l) + ", in " + section(ly) + ", and Apache applies the <Directory> sections for one folder in the order it read them, the main server's before the virtual host's"
				}
				notCarried(prev.l, name, why)
			default:
				place := "in a <Directory> section"
				switch {
				case vhosts:
				case l.main:
					place = "in a <Directory> section of Apache's main server"
				case ly.dir == nil:
					place = "of the virtual host"
				default:
					place = "in the virtual host's <Directory> section"
				}
				lock := "line " + strconv.Itoa(prev.l.n.Line)
				if prev.l.main {
					lock = at(prev.l)
				}
				notCarried(l, name, who(prev.l)+" locks it with a php_admin line ("+lock+"), which a "+strings.ToLower(l.n.Name)+" line "+place+" cannot change, so the line did nothing there")
				continue
			}
			won[name] = winner{l, ly}
		}
	}
	out := make([]mergeLine, 0, len(won))
	for _, w := range won {
		out = append(out, w.l)
	}
	slices.SortFunc(out, func(a, b mergeLine) int {
		switch {
		case a.main && b.main:
			return order[a.n] - order[b.n]
		case a.main != b.main:
			if a.main {
				return -1
			}
			return 1
		}
		return a.n.Line - b.n.Line
	})
	return out
}

// phpModuleNamed reports an <IfModule> naming PHP's Apache module.
func phpModuleNamed(n *htaccess.Node) bool {
	_, _, ok := phpModuleCond(n)
	return ok
}

// phpVersionOf names the PHP version whose module it is ("PHP 8's").
func phpVersionOf(version int) string {
	return "PHP " + strconv.Itoa(version) + "'s"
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
