package sitesource

// The TLS lines Apache's main server sets outside a virtual host, and
// those of files a virtual host includes (ApacheMain), so the virtual
// host's own lines (apache.go) and the main server's can change apart;
// and the handler the main server hands PHP files to (apacheMainPHP).

import (
	"cmp"
	"fmt"
	"math"
	"path"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"

	"sifruno/internal/htaccess"
	"sifruno/internal/sitemodel"
)

// untrustedNote ends a note on a chain line or file Sifruno could not
// take for a site.
const untrustedNote = " If the certificate step then refuses the certificate as untrusted, put the chain after the certificate in its file on the old server."

// certNote ends a note on a certificate, key or SSLEngine line Sifruno
// could not take for a site.
const certNote = " If Apache served the virtual host a certificate this way, turn TLS on (SSLEngine on) and name the certificate and its key in the virtual host itself on the old server, then try again."

// ApacheMain is what holds for the virtual hosts' TLS beyond the lines
// apacheSite reads in a virtual host itself: the lines of Apache's main
// server, which a virtual host inherits, and those in files a virtual
// host includes. ParseApacheMain reads them; Inherit gives them to the
// sites. They are SSLCertificateChainFile, SSLCACertificateFile and
// SSLCACertificatePath (the chain), SSLEngine, SSLCertificateFile and
// SSLCertificateKeyFile (the certificate a virtual host that turns TLS on
// and names none serves), ServerRoot (which relative paths are read
// below) and Listen (which ports are https).
//
// How Apache comes to the chain lines (github.com/apache/httpd, 2.4.58):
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
//     <IfModule MOD_SSL.C> is not read. Any other <IfModule> is decided
//     from Apache's list of loaded modules when the move read it
//     (ParseApacheMainLoaded, apacheWalk.ifModule), and otherwise holds or
//     not by what Sifruno does not know. An <IfDefine>, <IfVersion>,
//     <IfFile>, <IfDirective> or <IfSection>, and a section Sifruno does not
//     know (mod_macro's <Macro>), hold or not by what Sifruno does not ask
//     the old server. A main server's line in a section whose condition is
//     not known is not taken, and a site it may apply to gets a note naming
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
//
// How Apache comes to a virtual host's certificate and key (the same
// source, modules/ssl):
//
//   - SSLEngine takes On, Off or Optional, in any case
//     (ssl_cmd_SSLEngine, strcasecmp); anything else is a configuration
//     error. A virtual host that does not set it takes the main server's
//     (cfgMerge(enabled, SSL_ENABLED_UNSET) in ssl_config_server_merge).
//     mod_ssl configures certificates for a server whose SSLEngine is On
//     or Optional (ssl_init_ConfigureServer in ssl_engine_init.c). Where
//     neither sets it, ssl_init_Module turns TLS on when the server's
//     protocol is https and a certificate holds for it; ap_setup_listeners
//     (server/listen.c) gives a virtual host the protocol of the Listen
//     line whose address and port equal its own (apr_sockaddr_equal), and
//     a Listen line names https, or is for port 443 and names no protocol
//     (ap_set_listener). Sifruno does not match the addresses, so such a
//     virtual host on an https port is a note, and its certificate is not
//     taken.
//   - Each SSLCertificateFile and SSLCertificateKeyFile line adds to a
//     list (ssl_cmd_SSLCertificateFile pushes onto pks->cert_files): one
//     line per kind of key, for a server with an RSA and an ECDSA
//     certificate. The merge is neither the main server's lines appended
//     to the virtual host's nor the virtual host's alone
//     (modssl_ctx_cfg_merge_certkeys_array, from modssl_ctx_cfg_merge_server,
//     since 2.4.8, PR 56306 and 56353): the virtual host's lines take the
//     places of the main server's, up to CERTKEYS_IDX_MAX+1 (3 with ECC,
//     ssl_private.h), then the main server's lines past the virtual host's
//     count follow, then the virtual host's past 3. So a virtual host with
//     one certificate line of its own does not get the main server's first
//     one, but does get the main server's second and third, and one with
//     none gets them all. The two lists merge apart.
//   - ssl_init_server_certs loads each certificate of the merged list in
//     turn with the key line in the same place, or, with none there, the
//     key from the certificate file itself; OpenSSL keeps one certificate
//     per kind of key (SSL_CTX_use_certificate replaces the one of its
//     kind), so of two of one kind the later is served, and of two kinds a
//     visitor gets the one its browser takes. A virtual host that turns
//     TLS on and names no certificate thus serves the main server's last
//     certificate line with the key line in the same place. Sifruno takes
//     the last certificate of the merged list that is the virtual host's
//     own (apacheSite's, or one of a file it includes read after it), else
//     the main server's last, and a note names the main server's other
//     certificates Apache loads for the virtual host.
//   - mod_ssl reads the path of SSLCertificateFile, SSLCertificateKeyFile,
//     SSLCertificateChainFile, SSLCACertificateFile and
//     SSLCACertificatePath below ServerRoot when it is relative
//     (ssl_cmd_check_file and ssl_cmd_check_dir, ap_server_root_relative
//     in server/config.c; apr_filepath_merge, which drops "." and takes
//     ".." away from the path as written, as path.Join does). A
//     certificate or key named "pkcs11:" is not a path
//     (modssl_is_engine_id). ServerRoot runs as it is read (EXEC_ON_READ
//     in server/core.c), while Apache reads the whole configuration
//     (ap_read_config, server/main.c), and mod_ssl's lines run after it
//     (ap_process_config_tree), so the last ServerRoot read counts for
//     every one of them, also one read after them; Include patterns are
//     read below the ServerRoot read so far. ServerRoot is refused in a
//     virtual host (GLOBAL_ONLY). Without a ServerRoot line Apache uses
//     the one -d gives it, or the one built in (HTTPD_ROOT, apache2 -V:
//     /etc/apache2 on Debian and Ubuntu, whose apache2.conf leaves its
//     ServerRoot line commented out), which Sifruno does not know, so a
//     relative path is then a note and left as written, and the
//     certificate step refuses it. A -c "ServerRoot ..." on the command
//     line, read after the configuration, is not known either.
//
// Apache 2.4.58 with OpenSSL 3.0.13, run in a container from a
// configuration of its own on a loopback port, sent: for a virtual host
// with SSLEngine on and no certificate line, the main server's
// certificate (in <IfModule ssl_module>) with the main server's chain, and
// with no SSLCertificateKeyFile its key from the certificate file; for
// relative certificate, key, chain and CA paths, the files below the
// ServerRoot read after them, not below the one read before (apache2 -t
// without a ServerRoot line looked for /etc/apache2/ssl/own.crt); for a
// virtual host with its own RSA certificate and a main server with two,
// the main server's second for an RSA one, and, that second an ECDSA one,
// the virtual host's own to a client taking RSA and the main server's
// second to one taking ECDSA; for a virtual host without SSLEngine and
// without certificate lines on "Listen 127.0.0.1:PORT https", TLS with
// the main server's certificate at <VirtualHost 127.0.0.1:PORT> and
// plain http at <VirtualHost *:PORT>. With SSLEngine Optional it answered
// a TLS client in plain http (it waits for an RFC 2817 upgrade); mod_ssl
// configures that virtual host's certificate all the same, and Sifruno
// takes it.
type ApacheMain struct {
	// listed says Apache listed the files it reads.
	listed bool
	main   apacheTLSLines
	// vhosts are each <VirtualHost>'s lines, by its file and line
	// (vhostKey), the files it includes among them.
	vhosts map[string]*apacheTLSLines
	// https are the ports of Listen lines whose protocol is https, at
	// most maxHTTPSPorts.
	https []string
	// mods is Apache's list of loaded modules, which decides the
	// <IfModule> sections (ParseApacheMainLoaded).
	mods ApacheModules
	// php is the main server's handler for PHP files, and vhostPHP, by
	// vhostKey, a note on a virtual host that includes a file which may
	// set its own handler, as a handler line or a file not read.
	php      apacheMainPHP
	vhostPHP map[string]sitemodel.Item
	// phpLib is the file the first LoadModule line for PHP's module
	// (phpModules) outside every section loads, as written: Debian's
	// /usr/lib/apache2/modules/libphp8.3.so names mod_php's version, RHEL's
	// modules/libphp.so does not (modPHPLib). phpLibAt is where that line
	// stands ("FILE line N"), phpLibMajor the PHP version its module name
	// is, and phpLibRoot the main server's ServerRoot as Apache had read it
	// by then, which a relative path is read below (PHPLibrary).
	phpLib, phpLibAt string
	phpLibMajor      int
	phpLibRoot       apacheTLSLine
	// phpLines are the main server's own php_value, php_flag,
	// php_admin_value and php_admin_flag lines that may hold for every
	// virtual host (apacheWalk.phpLine), in the order Apache read them, at
	// most maxMainPHPLines; phpClipped says there were more. phpDoubts are
	// notes on the main server's PHP lines in other sections, or in
	// conditions Sifruno does not decide. Inherit gives them to the sites
	// whose PHP was mod_php (mainPHP).
	phpLines   []apacheMainPHPLine
	phpClipped bool
	phpDoubts  apacheDoubts
	// vars are how Apache read each line of a virtual host's own file that
	// holds a variable (${NAME}), by the virtual host's vhostKey and then
	// the line (apacheWalk.record): Inherit reads the virtual host again
	// with them (variables).
	vars map[string]map[int]apacheVarLine
	// overrides are the main server's AllowOverride and AllowOverrideList
	// lines in its <Directory> sections, in the order Apache read them
	// (apacheWalk.override), at most maxOverrideLines; overrideWhy, when not
	// "", says why they are not all known (a file Sifruno did not read, or
	// more lines than it reads), and vhostOverrides, by vhostKey, why a
	// virtual host's own are not (a file it includes). Inherit gives them to
	// the sites (allowOverride).
	overrides      []apacheOverride
	overrideWhy    string
	vhostOverrides map[string]string
}

// apacheMainPHPLine is one of the main server's PHP lines that the walk
// took (apacheWalk.phpLine): n in file, at the main server's top level
// (sec nil), or in one <Directory> section, sec, that names one folder as
// written, dir (literalDir), with no other section around the line.
type apacheMainPHPLine struct {
	n    *htaccess.Node
	file string
	sec  *apacheSection
	dir  string
}

// maxMainPHPLines bounds the main server's PHP lines the walk takes, as
// MaxPoolPHPLines bounds a PHP-FPM pool's.
const maxMainPHPLines = 128

// modPHPLib is the file name of a mod_php library that names its PHP
// version: Debian's and Ubuntu's libapache2-mod-phpX.Y install
// libphpX.Y.so (the php8.3.load of Ubuntu 24.04's package loads
// /usr/lib/apache2/modules/libphp8.3.so).
var modPHPLib = regexp.MustCompile(`^libphp([5-8])\.([0-9]{1,2})\.so$`)

// libPHP is the PHP version ("8.3") the name of the library Apache's main
// server loads mod_php from says (modPHPLib), when its major version is
// that of the PHP module Apache's list of loaded modules names, or the
// list was not read; otherwise "". Apache loads one mod_php for the main
// server and every virtual host: the first LoadModule line's (phpLib).
func (m *ApacheMain) libPHP() string {
	v := modPHPLib.FindStringSubmatch(path.Base(m.phpLib))
	if v == nil || m.mods.Known && strconv.Itoa(m.mods.PHP) != v[1] {
		return ""
	}
	return v[1] + "." + v[2]
}

// ModPHPLibrary is the file the old server's Apache loads mod_php from
// (ApacheMain.PHPLibrary), and what the old server's package manager says
// of the mod_php libraries in RHEL's module folders (Files, which the
// caller reads with ModPHPPackagesCommand and ParseModPHPPackages).
// ServerSite.ModPHPPackage takes a mod_php site's PHP version from them.
type ModPHPLibrary struct {
	// Written is the path the LoadModule line for PHP's module names, as
	// written, and At where that line stands ("FILE line N"); both are ""
	// when Sifruno read no such line.
	Written, At string
	// File is the library Apache opened for that line: Written when it is
	// absolute, else Written below the ServerRoot Apache had read before
	// the line. It is "" when that ServerRoot is not known, and noRoot
	// says why.
	File   string
	noRoot string
	// Major is the PHP version whose module Apache loads: the one its list
	// of loaded modules (httpd -M) names, 0 when the list names none, or,
	// when the list was not read, the one the LoadModule line's module
	// name is (phpModules).
	Major int
	Files []ModPHPFile
	// named is the PHP version ("8.3") the file's name says when Apache
	// takes it for mod_php's (ApacheMain.libPHP: Debian's libphpX.Y.so),
	// else "": ServerSite.ModPHPPackage names the file in the note of a
	// site that took it.
	named string
}

// PHPLibrary is the mod_php library Apache's main server loads: the file
// of its first LoadModule line for PHP's module outside every section
// (the walk takes no other). mod_so opens that file as Apache reads the
// line (LoadModule is EXEC_ON_READ), a relative path below ap_server_root
// as it stands then (dso_load and ap_server_root_relative, which joins
// the two with apr_filepath_merge: modules/core/mod_so.c and
// server/config.c of github.com/apache/httpd, 2.4.58), and ServerRoot
// itself runs as it is read (EXEC_ON_READ in server/core.c). So the
// ServerRoot read before the line counts, not the last one as for
// mod_ssl's paths (resolve). RHEL's httpd.conf sets ServerRoot
// "/etc/httpd" before it includes conf.modules.d, whose 20-php.conf loads
// modules/libphp.so: the file is /etc/httpd/modules/libphp.so. A
// ServerRoot Sifruno does not know (none read before the line, a relative
// one, or one a line or file it could not judge may have changed) leaves
// File "". A nil ApacheMain has no library.
func (m *ApacheMain) PHPLibrary() ModPHPLibrary {
	if m == nil || m.phpLib == "" {
		return ModPHPLibrary{}
	}
	lib := ModPHPLibrary{Written: m.phpLib, At: m.phpLibAt, Major: m.phpLibMajor, named: m.libPHP()}
	if m.mods.Known {
		lib.Major = m.mods.PHP
	}
	root := m.phpLibRoot
	switch {
	case path.IsAbs(m.phpLib):
		lib.File = path.Clean(m.phpLib)
	case !root.set:
		lib.noRoot = "the configuration sets no ServerRoot before that line, so Apache read it below the one it was started with or built with, which Sifruno does not know"
	case !path.IsAbs(root.value):
		lib.noRoot = "ServerRoot " + clip(root.value) + " (" + root.where + ") is itself relative, below the folder Apache was started in, which Sifruno does not know"
	case len(root.doubt) > 0 || root.more > 0:
		lib.noRoot = "a line or file of Apache's configuration that Sifruno could not judge may set another ServerRoot before that line (" + root.doubt[0].Where + ")"
	default:
		lib.File = path.Join(root.value, m.phpLib)
	}
	return lib
}

const maxHTTPSPorts = 16

// apacheTLSLines are one server's TLS lines: chain, CA file and CA
// folder, SSLEngine, ServerRoot (the main server's alone), and its
// certificate and key lists.
type apacheTLSLines struct {
	chain, ca, caPath, engine, root apacheTLSLine
	certs, keys                     apacheCertList
}

// of is the line of a directive that one line sets (name in lower case),
// or, for SSLCertificateFile and SSLCertificateKeyFile, the record of
// what may have added to the list.
func (t *apacheTLSLines) of(directive string) *apacheTLSLine {
	switch directive {
	case "sslcertificatechainfile":
		return &t.chain
	case "sslcacertificatefile":
		return &t.ca
	case "sslengine":
		return &t.engine
	case "serverroot":
		return &t.root
	case "sslcertificatefile":
		return &t.certs.maybe
	case "sslcertificatekeyfile":
		return &t.keys.maybe
	}
	return &t.caPath
}

// take records a line Apache applied to this server.
func (t *apacheTLSLines) take(directive, value, where string, included, main bool) {
	l := &t.certs
	switch directive {
	case "sslcertificatekeyfile":
		l = &t.keys
	case "sslcertificatefile":
	default:
		t.of(directive).take(value, where, included)
		return
	}
	if len(l.lines) == maxCertLines {
		l.maybe.doubtful(sitemodel.Item{Part: "rule", Text: directive + ": Apache's configuration has more than " + fmt.Sprint(maxCertLines) + " of these lines for one server, more than Sifruno follows, so which certificate or key Apache used is not known." + certNote, Where: where})
		return
	}
	l.lines = append(l.lines, apacheCertLine{value: value, where: where, included: included, main: main})
}

func (t *apacheTLSLines) doubtful(item sitemodel.Item) {
	for _, l := range []*apacheTLSLine{&t.chain, &t.ca, &t.caPath, &t.engine, &t.root, &t.certs.maybe, &t.keys.maybe} {
		l.doubtful(item)
	}
}

// apacheCertLine is one SSLCertificateFile or SSLCertificateKeyFile line:
// its value as written and where it stands; included says it is in a file
// a virtual host includes, main that it is the main server's. A key that
// is the certificate file itself, as no key line stands in its place, has
// self set.
type apacheCertLine struct {
	value, where         string
	included, main, self bool
}

// apacheCertList are a server's SSLCertificateFile or
// SSLCertificateKeyFile lines in the order Apache read them, at most
// maxCertLines, and maybe what may have added to them all the same.
type apacheCertList struct {
	lines []apacheCertLine
	maybe apacheTLSLine
}

const maxCertLines = 16

// certKeysMax is CERTKEYS_IDX_MAX+1 of a mod_ssl built with ECC, as every
// OpenSSL Apache 2.4 builds against has it.
const certKeysMax = 3

// mergeCertKeys is a virtual host's certificate or key list as mod_ssl
// merges it over the main server's (modssl_ctx_cfg_merge_certkeys_array).
func mergeCertKeys(main, vhost []apacheCertLine) []apacheCertLine {
	n := min(len(vhost), certKeysMax)
	out := slices.Clone(vhost[:n])
	if n < len(main) {
		out = append(out, main[n:]...)
	}
	return append(out, vhost[n:]...)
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

// ParseApacheMain reads the TLS and PHP handler lines of Apache's
// configuration in the order Apache read them: the list ApacheIncludesCommand printed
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
// on the sites. Which modules the old server's Apache loads is not known,
// so every <IfModule> but mod_ssl's holds or not by what Sifruno does not
// know; ParseApacheMainLoaded is told.
func ParseApacheMain(inc *ApacheIncludes, out []byte) (*ApacheMain, error) {
	return ParseApacheMainLoaded(inc, out, ApacheModules{})
}

// ParseApacheMainLoaded is ParseApacheMain for an Apache whose list of
// loaded modules (ParseApacheModules, from ApacheModulesCommand) has been
// read: the main server's <IfModule> sections are then decided from it
// (apacheWalk.ifModule), which the handler for PHP files mostly stands
// in. A list Apache did not print, or ApacheModules{}, leaves them not
// known, as ParseApacheMain does.
func ParseApacheMainLoaded(inc *ApacheIncludes, out []byte, mods ApacheModules) (*ApacheMain, error) {
	return ParseApacheMainDefined(inc, out, mods, ApacheDefineTable{})
}

// ParseApacheMainDefined is ParseApacheMainLoaded for an Apache whose table
// of Define variables httpd -S printed (ParseApacheDefineTable, from
// ApacheVhostsCommand's answer): a variable whose value the walk does not
// know where it stands takes the table's value where nothing Apache read
// after that line can have changed it (apacheWalk.lookup), and a note on
// one it still does not know says what the table holds and why that is
// not taken. The walk reads the files twice then: the first time to learn
// where the last Define or UnDefine line for each variable, and the last
// line or file it could not read, stand; the second with the table. An
// empty table reads as ParseApacheMainLoaded does.
func ParseApacheMainDefined(inc *ApacheIncludes, out []byte, mods ApacheModules, table ApacheDefineTable) (*ApacheMain, error) {
	if inc == nil || len(inc.roots) == 0 {
		return newApacheMain(mods), nil
	}
	asked := inc.readable()
	files, err := apacheMainAnswer(out, asked)
	if err != nil {
		return nil, err
	}
	w := walkApacheMain(inc, asked, files, mods, nil)
	if table.vars == nil || !w.missed {
		return w.m, nil
	}
	second := walkApacheMain(inc, asked, files, mods, &apacheFinal{table: table, named: w.named, blocked: w.blocked, doubtSeq: w.doubtSeq, doubtLater: w.doubtLater, flagged: w.flagged})
	// The second reading is the first up to the first line that takes a
	// value from the table, which stands after every line the first named
	// in doubtSeq and named. A value it puts in can change how the walk
	// reads what follows (an <IfModule> it now decides): where it then
	// meets a line or file it cannot read, or a Define or UnDefine line,
	// later than the first reading did, a value taken before that may not
	// be the one Apache put in, and the first reading stands. (A Define
	// line the first reading did not run at all would need a section it
	// took for skipped and the second for read, which a value from the
	// table does not bring about: an <IfModule> whose name is not known is
	// one the first reading does not decide. The check stays all the
	// same.)
	if second.doubtSeq != w.doubtSeq {
		return w.m, nil
	}
	for k, n := range second.named {
		if old, ok := w.named[k]; !ok || n.seq > old.seq {
			return w.m, nil
		}
	}
	for k := range second.blocked {
		if w.blocked[k] == "" {
			return w.m, nil
		}
	}
	return second.m, nil
}

func newApacheMain(mods ApacheModules) *ApacheMain {
	return &ApacheMain{vhosts: map[string]*apacheTLSLines{}, mods: mods, vhostPHP: map[string]sitemodel.Item{}, vars: map[string]map[int]apacheVarLine{}, vhostOverrides: map[string]string{}}
}

// walkApacheMain reads the list's files (files, those asked for) into a new
// ApacheMain, with what a first reading learned for Apache's table of
// Define variables (final; nil for the first reading).
func walkApacheMain(inc *ApacheIncludes, asked []string, files map[string][]byte, mods ApacheModules, final *apacheFinal) *apacheWalk {
	m := newApacheMain(mods)
	m.listed = true
	w := &apacheWalk{m: m, asked: asked, answer: files, confs: map[string]*apacheConf{}, budget: maxApacheWalk, loads: map[string]bool{},
		defs: apacheDefines{vars: map[string]apacheDefine{}}, unresolved: map[*htaccess.Node]*apacheUnknown{}, named: map[string]apacheNamed{}, blocked: map[string]string{}, final: final}
	for _, r := range inc.roots {
		w.file(r, apacheAt{}, r.file)
	}
	if inc.clipped || w.budget == 0 {
		more := "Apache reads more configuration than Sifruno follows (more than " + fmt.Sprint(maxApacheIncludes) + " files, or " + fmt.Sprint(maxApacheWalk) + " lines in all)"
		m.main.doubtful(sitemodel.Item{Part: "rule", Text: more + ", so a certificate, key, chain or CA file set outside the virtual host, which it would inherit, is not known." + untrustedNote, Where: inc.roots[0].file})
		m.php.unread.note(apacheDoubt{item: sitemodel.Item{Part: "php", Text: more + ", so a handler it sets for PHP files outside the virtual host is not known." + handlerAdvice, Where: inc.roots[0].file}})
		m.overrideWhy = cmp.Or(m.overrideWhy, more+", so an AllowOverride line it holds is not known")
		w.doubtSeq, w.doubtLater = math.MaxInt, more
	}
	return w
}

// apacheFinal is what the first reading of the files learned, for the
// second (ParseApacheMainDefined): Apache's table of Define variables
// (table), the last Define or UnDefine line Apache may have run for each
// variable (named), the variables whose value in the table counts nowhere,
// with why (blocked), where the last line or file Apache read that
// Sifruno could not stands (doubtSeq, apacheWalk.seq), and what it was
// (doubtLater), and the first such inside an <IfDefine> (flagged).
type apacheFinal struct {
	table      ApacheDefineTable
	named      map[string]apacheNamed
	blocked    map[string]string
	doubtSeq   int
	doubtLater string
	flagged    string
}

// apacheNamed is where the last Define or UnDefine line Sifruno read for a
// variable stands (seq, apacheWalk.seq), and why it keeps the table's
// value from counting at a line at or before it.
type apacheNamed struct {
	seq int
	why string
}

// apacheWalk reads the list's files in the order Apache read them.
type apacheWalk struct {
	m      *ApacheMain
	asked  []string
	answer map[string][]byte
	confs  map[string]*apacheConf
	budget int
	// loads are the modules whose LoadModule line the walk read at the
	// main server's level, outside every section and condition, by the
	// name the line gives them ("proxy_fcgi_module").
	loads map[string]bool
	// sections counts the main server's sections the walk entered
	// (apacheSection.seq).
	sections int
	// defs are the variables the Define lines read so far set
	// (apacheDefines), and unresolved the lines the walk left as written
	// because a variable in them is not known, with that variable
	// (resolve).
	defs       apacheDefines
	unresolved map[*htaccess.Node]*apacheUnknown
	// seq counts the lines read, in the order Apache read them; doubtSeq
	// is seq at the last line or file Apache read that Sifruno could not
	// (doubt), doubtLater says what that was, and flagged, when not "",
	// is the first such inside an <IfDefine>. named are the Define and
	// UnDefine lines read, by the variable's name in lower case, and
	// blocked the variables whose value in the table counts nowhere
	// (apacheFinal); missed says a variable's value was not known
	// somewhere. final is what the first reading learned, nil on the
	// first.
	seq, doubtSeq int
	doubtLater    string
	flagged       string
	named         map[string]apacheNamed
	blocked       map[string]string
	missed        bool
	final         *apacheFinal
}

// doubt records a line or file Apache read that Sifruno could not, which
// may have set any variable or taken it away (apacheDefines.doubtAll, for
// why), where the walk stands (at); later says what it was, for a note on
// a line Apache read before it (apacheWalk.lookup). One inside an
// <IfDefine> makes Apache's table of Define variables count nowhere
// (flagged): httpd -S may not have read it as the running Apache did.
func (w *apacheWalk) doubt(at apacheAt, why, later string) {
	w.defs.doubtAll(why)
	w.doubtSeq, w.doubtLater = w.seq, later
	if at.dflag != nil && w.flagged == "" {
		w.flagged = later + ", inside " + sectionAt(at.dflag, at.dflagFile)
	}
}

// name records a Define or UnDefine line for the variable key (in lower
// case) where the walk stands (apacheNamed).
func (w *apacheWalk) name(key, why string) {
	w.named[key] = apacheNamed{seq: w.seq, why: why}
}

// block keeps the table's value for the variable key (in lower case) from
// counting anywhere, for why, unless an earlier line did.
func (w *apacheWalk) block(key, why string) {
	w.blocked[key] = cmp.Or(w.blocked[key], why)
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

// apacheAt is where the walk stands: in a virtual host (vhost, whose
// vhostKey is key; included when in a file it includes), in a section
// whose lines Apache does not read (skip), below the main server's
// outermost section whose condition is not known (cond, in condFile; for
// an <IfModule>, condWhy says why), or in the main server's sections that
// apply their lines to some requests only (sections, dirSections, from the
// outermost in). vfile is the file of the virtual host's <VirtualHost>
// line.
//
// For a Define or UnDefine line (apacheWalk.define), in the main server or
// a virtual host alike: dskip says Apache does not read the lines here, so
// it never ran one; dcond is the outermost section around them whose
// condition Sifruno does not decide, in dcondFile; dflag the outermost
// <IfDefine> around them, in dflagFile, which httpd -S may decide
// otherwise than the running Apache (apacheFinal); and lost, when not "",
// says Apache read a file somewhere in this one that Sifruno could not
// place, so no variable is known here (apachePlace.unplaced).
type apacheAt struct {
	vhost     *apacheTLSLines
	key       string
	vfile     string
	included  bool
	skip      bool
	cond      *htaccess.Node
	condFile  string
	condWhy   string
	sections  []apacheSection
	dskip     bool
	dcond     *htaccess.Node
	dcondFile string
	dflag     *htaccess.Node
	dflagFile string
	lost      string
}

// apacheSection is a section the walk stands in, and the file it is in;
// seq counts the sections in the order the walk entered them, so a file
// read twice gives each of its sections twice, as Apache does.
type apacheSection struct {
	n    *htaccess.Node
	file string
	seq  int
}

// dirSections apply their lines to some requests only. Apache refuses a
// TLS line in one, so the walk takes none there, and an Include in one
// reads its files into it.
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
		w.doubt(at, "Apache read "+clip(f.file)+" before the line, and Sifruno did not read it: "+c.why+". A Define or UnDefine line there may have set the variable or taken it away",
			"Apache read "+clip(f.file)+", and Sifruno did not read it ("+c.why+")")
		return
	}
	p := &apachePlace{f: f, conf: c}
	lost := p.unplaced()
	if lost != nil {
		at.lost = "Apache read " + clip(lost.file) + " somewhere in " + clip(f.file) + ", and Sifruno could not tell which line of it includes that file, so a Define or UnDefine line there may have set the variable or taken it away before the line"
	}
	w.nodes(p, c.nodes, at)
	for _, lost := range f.children[p.next:] {
		w.unread(lost.file, f.file, "Sifruno could not tell which line of "+clip(f.file)+" includes it", at)
	}
	if lost != nil {
		// Apache may have read the file at any line of this one: the walk
		// takes it for read at the last.
		w.doubt(at, at.lost, "Apache read "+clip(lost.file)+" somewhere in "+clip(f.file)+", and Sifruno could not tell which line of it includes that file")
	}
}

func (w *apacheWalk) nodes(p *apachePlace, nodes []*htaccess.Node, at apacheAt) {
	for _, n := range nodes {
		if w.budget == 0 {
			return
		}
		w.budget--
		w.seq++
		// Apache puts each variable in as it reads the line (resolve); r
		// is the line so, or n where a variable is not known.
		r, vars := w.resolve(n, at)
		name := strings.ToLower(r.Name)
		if vars != nil && vars.unknown[0] != nil && !at.dskip {
			// The line's directive is not known: it may be a Define or an
			// UnDefine.
			line := clip(n.Name+" "+strings.Join(n.Args, " ")) + " (" + fmt.Sprintf("%s line %d", p.f.file, n.Line) + ") names its directive with ${" + clip(vars.unknown[0].name) + "}, which Sifruno did not know there"
			w.doubt(at, line+", so it may have set the variable or taken it away", line)
		}
		if n.Kind == htaccess.KindSection {
			inner := w.enter(p.f.file, r, name, at)
			w.record(inner, p.f.file, n, vars)
			w.nodes(p, n.Children, inner)
			continue
		}
		w.record(at, p.f.file, n, vars)
		if l, ok := p.conf.include(n); ok {
			kids := p.place(l)
			if (at.skip || at.dskip) && len(kids) > 0 {
				// Apache listed the files, so it read them, and the Define
				// lines in them ran.
				read := "Apache read " + clip(kids[0].file) + ", which " + clip(p.f.file) + " includes at line " + strconv.Itoa(l.end) + " in a section Sifruno takes for one Apache skipped, and Sifruno did not read it there"
				w.doubt(at, read+". A Define or UnDefine line in it may have set the variable or taken it away", read)
			}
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
		switch {
		case n.Kind != htaccess.KindDirective:
		case name == "define" || name == "undefine":
			w.define(p.f.file, n, vars, name, at)
		case name == "use" && !at.dskip:
			// mod_macro's Use reads a macro's lines in its place, with its
			// own words put in; Sifruno does not follow them.
			use := clip(n.Name+" "+strings.Join(n.Args, " ")) + " (" + fmt.Sprintf("%s line %d", p.f.file, n.Line) + ") reads the lines of a macro (mod_macro), which Sifruno does not follow"
			w.doubt(at, use+". A Define or UnDefine line among them may have set the variable or taken it away", use)
			if !at.skip {
				w.overrideDoubt(at, use+", so an AllowOverride line among them is not known")
			}
		case apacheMainLines[name]:
			w.line(p.f.file, r, name, at)
		case apacheHandlerLines[name]:
			w.handler(p.f.file, r, name, at)
		case apachePHPLines[name]:
			w.phpLine(p.f.file, r, at)
		case name == "allowoverride" || name == "allowoverridelist":
			w.override(p.f.file, r, name, at)
		}
	}
}

// apachePHPLines are mod_php's directives that set a PHP setting, in lower
// case (php_dir_cmds in php-src sapi/apache2handler/apache_config.c).
var apachePHPLines = map[string]bool{"php_value": true, "php_flag": true, "php_admin_value": true, "php_admin_flag": true}

// apacheMainLines are the TLS directives the walk takes, in lower case.
var apacheMainLines = map[string]bool{
	"sslcertificatechainfile": true, "sslcacertificatefile": true, "sslcacertificatepath": true,
	"sslcertificatefile": true, "sslcertificatekeyfile": true, "sslengine": true, "serverroot": true, "listen": true,
}

// apacheHandlerLines are the directives the walk takes for the handler of
// PHP files (apacheWalk.handler), in lower case.
var apacheHandlerLines = map[string]bool{"sethandler": true, "addhandler": true, "removehandler": true, "addtype": true, "loadmodule": true}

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

// unplaced is the first of the file's files that no Include line of it
// takes, as the walk will place them (place, for each Include line in the
// order the walk meets them), or nil. Apache read that file at a line of
// this one Sifruno does not know, so a Define line in it may count from any
// line of this file on (apacheAt.lost); the walk asks before it reads the
// file.
func (p *apachePlace) unplaced() *apacheInclude {
	q := &apachePlace{f: p.f, conf: p.conf}
	for _, l := range p.conf.includes {
		q.place(l)
	}
	if q.next < len(p.f.children) {
		return p.f.children[q.next]
	}
	return nil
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
	at = w.defineAt(file, n, name, at)
	switch {
	case at.skip || at.vhost != nil:
		// A virtual host's lines count in any section, as apacheSite
		// reads them.
		return at
	case name == "virtualhost" && len(at.sections) > 0:
		// Apache refuses a <VirtualHost> inside another section.
		at.skip = true
		return at
	case name == "virtualhost":
		key := vhostKey(file, n.Line)
		lines := &apacheTLSLines{}
		w.m.vhosts[key] = lines
		return apacheAt{vhost: lines, key: key, vfile: file, dskip: at.dskip, dcond: at.dcond, dcondFile: at.dcondFile, dflag: at.dflag, dflagFile: at.dflagFile, lost: at.lost}
	case dirSections[name]:
		w.sections++
		at.sections = append(slices.Clip(at.sections), apacheSection{n: n, file: file, seq: w.sections})
		return at
	case name == "ifmodule" && len(n.Args) == 1:
		module, not := strings.CutPrefix(n.Args[0], "!")
		if module == "mod_ssl.c" || module == "ssl_module" {
			at.skip = not
			return at
		}
		loaded, why := w.ifModule(module)
		if why == "" {
			at.skip = loaded == not
			return at
		}
		if at.cond == nil {
			at.cond, at.condFile, at.condWhy = n, file, why
		}
		return at
	}
	if at.cond == nil {
		at.cond, at.condFile = n, file
		if name == "ifmodule" {
			at.condWhy = "Sifruno decides an <IfModule> that names one module only"
		}
	}
	return at
}

// ifModule decides an <IfModule> that names module (without its "!") from
// Apache's list of loaded modules (ParseApacheMainLoaded): loaded says the
// module was loaded where the section stands, and why, when not "", why
// that is not known.
//
// Apache decides an <IfModule> as it reads it (EXEC_ON_READ), by the
// modules loaded so far (start_cond_section and test_ifmod_section in
// server/core.c of github.com/apache/httpd, 2.4.58), and the list names
// the modules loaded once the whole configuration was read: those built
// into httpd (static), and those a LoadModule line loaded (shared), by the
// name that line gave them (dump_loaded_modules and load_module in
// modules/core/mod_so.c, whose LoadModule also runs as it is read). So a
// module the list does not name was never loaded, a static one always was,
// and a shared one was from its LoadModule line on: an <IfModule> before
// that line, or one whose LoadModule line Sifruno did not read outside
// every section and condition, is not known. Debian's apache2.conf reads
// mods-enabled/*.load before conf-enabled, and RHEL's httpd.conf reads
// conf.modules.d before conf.d, so the sections in their PHP files are
// decided. Which module a name is follows ApacheModules.moduleName.
func (w *apacheWalk) ifModule(module string) (loaded bool, why string) {
	id, ok := w.m.mods.moduleName(module)
	switch {
	case w.m.mods.modules == nil:
		return false, "the old server's Apache did not list the modules it loads (httpd -M)"
	case !ok:
		return false, "Sifruno cannot tell that module from the old server's list of loaded modules (httpd -M)"
	}
	static, listed := w.m.mods.modules[id]
	switch {
	case id == "" || !listed:
		return false, ""
	case static || w.loads[id]:
		return true, ""
	}
	return false, "the old server's list of loaded modules (httpd -M) names it, and Sifruno did not read the LoadModule line that loads it before this section"
}

// line takes one of apacheMainLines (name is the directive in lower case)
// for the server it stands in. A line Apache refuses (an SSLEngine other
// than On, Off or Optional, or a ServerRoot or Listen in a virtual host,
// which are GLOBAL_ONLY) is not taken: Apache would not have started.
func (w *apacheWalk) line(file string, n *htaccess.Node, name string, at apacheAt) {
	if at.skip || len(at.sections) > 0 {
		return
	}
	if name == "listen" {
		// A Listen line in a section whose condition is not known counts
		// too: it only ever makes a note.
		if at.vhost == nil {
			w.m.listen(n.Args)
		}
		return
	}
	if len(n.Args) != 1 || name == "sslengine" && !slices.Contains([]string{"on", "off", "optional"}, strings.ToLower(n.Args[0])) {
		return
	}
	where := fmt.Sprintf("%s line %d", file, n.Line)
	switch {
	case at.vhost != nil:
		if name != "serverroot" {
			at.vhost.take(name, n.Args[0], where, at.included, false)
		}
	case at.cond != nil:
		w.m.main.of(name).doubtful(sitemodel.Item{Part: "rule", Text: n.Name + " " + clip(n.Args[0]) + ": Apache's main server sets this inside " + at.condText() + ". It is not taken for the virtual host." + lineAdvice(name), Where: where})
	default:
		w.m.main.take(name, n.Args[0], where, false, true)
	}
}

// condText names the section whose condition is not known (at.cond) and
// says why, for a note on a line inside it.
func (at apacheAt) condText() string {
	why := "a section Sifruno does not follow, so whether Apache applied the line is not known"
	switch strings.ToLower(at.cond.Name) {
	case "ifmodule":
		why = "which Apache reads only when that module is loaded (or, with !, is not), and " + cmp.Or(at.condWhy, "Sifruno cannot tell that module from the old server's list of loaded modules (httpd -M)") + ", so whether the line applied is not known"
	case "ifdefine", "ifversion", "iffile", "ifdirective", "ifsection":
		why = "which Apache reads only when its condition holds, and whether it held on the old server is not known"
	}
	return sectionAt(at.cond, at.condFile) + ", " + why
}

// sectionAt names a section of file in a note: "<FilesMatch \.php$>
// (FILE line N)".
func sectionAt(n *htaccess.Node, file string) string {
	return "<" + strings.TrimSpace(n.Name+" "+clip(strings.Join(n.Args, " "))) + "> (" + fmt.Sprintf("%s line %d", file, n.Line) + ")"
}

// lineAdvice ends a note on a main server's line that was not taken.
func lineAdvice(name string) string {
	switch name {
	case "sslcertificatefile", "sslcertificatekeyfile", "sslengine":
		return certNote
	case "serverroot":
		return " A relative certificate, key, chain or CA path is then read below another ServerRoot than the one Sifruno takes: name each such file by its full path on the old server, then try again."
	}
	return untrustedNote
}

// listen notes the port of a Listen line whose protocol is https: one
// that names https, or one for port 443 that names no protocol
// (ap_set_listener in server/listen.c).
func (m *ApacheMain) listen(args []string) {
	if len(args) == 0 || len(args) > 2 {
		return
	}
	port := addressPort(args[0])
	switch {
	case port == "", len(args) == 2 && !strings.EqualFold(args[1], "https"), len(args) == 1 && port != "443":
	case !slices.Contains(m.https, port) && len(m.https) < maxHTTPSPorts:
		m.https = append(m.https, port)
	}
}

// addressPort is the port of a Listen line's address or of a
// <VirtualHost> address ("443", "*:443", "[::]:443", "203.0.113.5:443"),
// "" when it names none.
func addressPort(a string) string {
	port := a
	if i := strings.LastIndexByte(a, ':'); i >= 0 {
		port = a[i+1:]
	}
	if port == "" || len(port) > 5 || strings.Trim(port, "0123456789") != "" {
		return ""
	}
	return port
}

// unread notes a file of the list that was not read (from says where it
// is included, why why) on the lines it may have set.
func (w *apacheWalk) unread(file, from, why string, at apacheAt) {
	if at.skip {
		return
	}
	w.overrideDoubt(at, "Apache reads "+clip(file)+" ("+from+"), and Sifruno did not read it: "+why+", so an AllowOverride line it may hold is not known")
	if at.vhost != nil {
		at.vhost.doubtful(sitemodel.Item{Part: "rule", Text: "The virtual host includes " + clip(file) + ", and Sifruno did not read it: " + why + ". A certificate, key, chain or CA file it may name for the virtual host is not known." + untrustedNote, Where: from})
		w.vhostHandler(at.key, sitemodel.Item{Part: "php", Text: "The virtual host includes " + clip(file) + ", and Sifruno did not read it: " + why + ". A handler it may set for the website's PHP files is not known." + vhostHandlerNote, Where: from})
		return
	}
	w.m.php.unread.note(apacheDoubt{item: sitemodel.Item{Part: "php", Text: "Apache reads " + clip(file) + " outside its virtual hosts, and Sifruno did not read it: " + why + ". A handler it may set for PHP files is not known." + handlerAdvice, Where: from}})
	if len(at.sections) == 0 {
		w.m.main.doubtful(sitemodel.Item{Part: "rule", Text: "Apache reads " + clip(file) + " outside its virtual hosts, and Sifruno did not read it: " + why + ". A certificate, key, chain or CA file it may set for every virtual host is not known." + untrustedNote, Where: from})
	}
}

// handlerAdvice ends a note on what may have set the main server's
// handler for PHP files.
const handlerAdvice = " Sifruno judged the website's PHP from its virtual host alone: check which PHP ran the website, and its PHP settings, before cutover."

// vhostHandlerNote ends a note on a file a virtual host includes that may
// set the virtual host's own handler for PHP files.
const vhostHandlerNote = " Sifruno did not weigh the handler the old server's own configuration sets for PHP files against it, and judged the website's PHP from its virtual host alone: check which PHP ran the website, and its PHP settings, before cutover."

// apacheMainPHP is the handler Apache's main server hands PHP files to, as
// the walk read it (apacheWalk.handler): files is the last SetHandler in a
// <Files> or <FilesMatch> section that names every PHP file (filesFor)
// and stands in no other section, top the last SetHandler outside every
// section, add the last AddHandler for .php outside every section, and
// addType the last AddType for .php outside every section, whatever type
// it names; nil for none. doubts are the lines that may have set a handler
// all the same, by the step of Apache's merge they count at (doubtFiles to
// doubtAny), and unread the files Sifruno did not read.
//
// An AddType line gives a file its type, not its handler: mod_mime's
// find_ct sets r->content_type from an extension's AddType and r->handler
// from its AddHandler (modules/http/mod_mime.c of github.com/apache/httpd,
// 2.4.58), and ap_invoke_handler hands a request with no handler set to
// the handler named as its type ("if (!r->handler) ... handler =
// r->content_type", server/config.c). So AddType application/x-httpd-php
// .php hands PHP files to mod_php, as RHEL's and older Debian's guides
// had it, when no AddHandler or SetHandler holds for them; an AddHandler
// for .php goes over it wherever each stands (the virtual host's own
// merges over the main server's per extension, overlay_extension_mappings
// in mod_mime.c, which keeps the main server's handler beside the virtual
// host's type). Apache 2.4.58 with mod_php 8.3.6 ran a PHP file with
// either AddType alone, in the main server or the virtual host, served it
// as text with neither, and showed it as source with AddHandler
// application/x-httpd-php-source .php before AddType
// application/x-httpd-php .php.
type apacheMainPHP struct {
	files, top, add, addType *apacheHandler
	doubts                   [doubtLevels]apacheDoubts
	unread                   apacheDoubts
}

// apacheHandler is a handler line: the handler as Apache applies it (in
// lower case, but for a SetHandler that starts with proxy:unix, as
// core_override_type in server/core.c leaves it, and mod_mime's
// add_extension_info lowers an AddHandler's), where the line stands ("FILE
// line N"), and the <Files> section it stands in ("" for none).
type apacheHandler struct{ value, where, in string }

// The steps of Apache's merge at which a line that may have set the main
// server's handler for PHP files counts (ApacheMain.handler).
const (
	// doubtFiles is a <Files> section that may name some PHP files only,
	// or one for every PHP file whose condition is not known.
	doubtFiles = iota
	// doubtTop is a SetHandler outside every section whose condition is
	// not known, or whose handler Apache works out.
	doubtTop
	// doubtDir is a SetHandler in <Directory> sections.
	doubtDir
	// doubtAdd is an AddHandler or RemoveHandler for .php in a section or
	// whose condition is not known.
	doubtAdd
	// doubtType is an AddType for .php that names mod_php's type, in a
	// section or whose condition is not known: it counts only where no
	// AddHandler goes over it.
	doubtType
	// doubtAny is a line Apache applies after every <Files> section of the
	// main server and the virtual host: in a <Location> or <If>, or in a
	// <Files> section inside another section.
	doubtAny
	doubtLevels
)

// apacheDoubts are what may have set a handler, at most maxHandlerDoubts;
// more counts the rest. A site is shown at most maxTLSDoubts of the ones
// that may hold for it (shown).
type apacheDoubts struct {
	list []apacheDoubt
	more int
}

// apacheDoubt is a note on a line that may have set a handler, or a PHP
// setting (ApacheMain.phpDoubts). dir is the folder of the <Directory>
// section it stands in when that section names one folder as written
// (literalDir), or for a PHP line the folder its path names before its
// first wildcard (dirFolder), "" otherwise; add says the line is an
// AddHandler, RemoveHandler or AddType in no <If>, <ElseIf> or <Else>
// section, which a virtual host's late AddHandler goes over
// (apacheSitePHP.late).
type apacheDoubt struct {
	item sitemodel.Item
	dir  string
	add  bool
}

// maxHandlerDoubts bounds the lines of the main server kept as doubts.
const maxHandlerDoubts = 64

func (d *apacheDoubts) note(x apacheDoubt) {
	switch {
	case slices.ContainsFunc(d.list, func(y apacheDoubt) bool { return y.item == x.item }):
	case len(d.list) == maxHandlerDoubts:
		d.more++
	default:
		d.list = append(d.list, x)
	}
}

// shown is the notes a site is shown, those keep holds for, at most
// maxTLSDoubts, and how many more there are: the kept ones past those, and
// the lines past maxHandlerDoubts, whose sections were not kept.
func (d apacheDoubts) shown(keep func(apacheDoubt) bool) (items []sitemodel.Item, more int) {
	for _, x := range d.list {
		switch {
		case !keep(x):
		case len(items) == maxTLSDoubts:
			more++
		default:
			items = append(items, x.item)
		}
	}
	return items, more + d.more
}

// literalDir is the folder a <Directory> section names when it names one
// as written: an absolute path, not a regular expression (~) and without
// wildcards or variables. Apache matches such a section to the folder of
// the file asked for and every folder below it (ap_directory_walk in
// server/request.c of github.com/apache/httpd, 2.4.58), so it holds for
// no file of a site whose DocumentRoot is neither that folder, below it
// nor above it (withinDir).
func literalDir(sec *htaccess.Node) string {
	if !strings.EqualFold(sec.Name, "directory") || len(sec.Args) != 1 {
		return ""
	}
	d := sec.Args[0]
	if !strings.HasPrefix(d, "/") || strings.ContainsAny(d, "*?[\\$%~") {
		return ""
	}
	return path.Clean(d)
}

// withinDir reports a folder that is dir or below it; both are clean absolute
// paths.
func withinDir(folder, dir string) bool {
	return folder == dir || dir == "/" || strings.HasPrefix(folder, dir+"/")
}

// dirFolder is the folder a <Directory> section names as written
// (literalDir), or, for one whose path has a wildcard, the folder its path
// names before the first part with a wildcard ("/home" for Debian's
// <Directory /home/*/public_html>); "" for any other section, and for a
// path with a variable Sifruno does not know (${NAME}, whose value may
// hold ".." or a wildcard).
// ap_directory_walk matches a wildcard section against as many parts of a
// file's path as the section's path has, part by part (apr_fnmatch with
// APR_FNM_PATHNAME, server/request.c of github.com/apache/httpd, 2.4.58),
// so such a section holds for no file outside that folder.
func dirFolder(sec *htaccess.Node) string {
	if d := literalDir(sec); d != "" {
		return d
	}
	if !strings.EqualFold(sec.Name, "directory") || len(sec.Args) != 1 || !strings.HasPrefix(sec.Args[0], "/") || strings.Contains(sec.Args[0], "${") {
		return ""
	}
	var parts []string
	for _, part := range strings.Split(sec.Args[0], "/")[1:] {
		if strings.ContainsAny(part, "*?[\\$%~") {
			break
		}
		parts = append(parts, part)
	}
	return path.Clean("/" + strings.Join(parts, "/"))
}

// siteRoot is the site's DocumentRoot as a clean absolute path, "" when it
// is not one folder as written (empty, relative, or with a wildcard or
// variable).
func siteRoot(s *ApacheSite) string {
	if r := s.Root; strings.HasPrefix(r, "/") && !strings.ContainsAny(r, "*?[\\$%~") {
		return path.Clean(r)
	}
	return ""
}

// phpLine takes a php_value, php_flag, php_admin_value or php_admin_flag
// line of Apache's main server (ApacheMain.phpLines). mod_php keeps such a
// line in the configuration of the section it stands in (real_value_hnd in
// php-src sapi/apache2handler/apache_config.c, PHP-8.3): the main server's
// own at its top level, which every virtual host's configuration is
// merged over (ap_fixup_virtual_hosts in server/config.c of
// github.com/apache/httpd, 2.4.58), or a <Directory> section's, which
// every virtual host shares (merge_core_server_configs in server/core.c
// appends the virtual host's <Directory> sections to the main server's).
// So a line at the top level, also inside <IfModule> sections the walk
// decided hold, may hold for every virtual host, and one in a <Directory>
// section that names one folder as written for those whose DocumentRoot
// is that folder or below it (mainPHP decides). A line in any other
// section (<Files>, <Location>, <If>, a <Directory> with a wildcard or a
// regular expression, or a section within a <Directory>), or in a
// condition the walk does not decide, is a note for the sites it may hold
// for (phpDoubts). A line Apache refuses, without a setting and one value
// (TAKE2 in php_dir_cmds), is not taken: Apache would not have started. A
// virtual host's own lines are apacheSite's; those of a file a virtual
// host includes are not read.
func (w *apacheWalk) phpLine(file string, n *htaccess.Node, at apacheAt) {
	if at.skip || at.vhost != nil || len(n.Args) != 2 {
		return
	}
	m := w.m
	where := fmt.Sprintf("%s line %d", file, n.Line)
	dir := ""
	if len(at.sections) > 0 {
		dir = dirFolder(at.sections[0].n)
	}
	text := n.Name + " " + clip(strings.Join(n.Args, " ")) + ": Apache's main server sets this "
	const again = " It is not carried; if the site needs the setting, set it again in the website's PHP settings."
	// unknown is the first section around the line whose own line holds a
	// variable Sifruno does not know.
	unknown := slices.IndexFunc(at.sections, func(s apacheSection) bool { return w.unresolved[s.n] != nil })
	switch {
	case at.cond != nil:
		m.phpDoubts.note(apacheDoubt{item: sitemodel.Item{Part: "php", Text: text + "inside " + at.condText() + "." + again, Where: where}, dir: dir})
	case unknown >= 0:
		sec := at.sections[unknown]
		m.phpDoubts.note(apacheDoubt{item: sitemodel.Item{Part: "php", Text: text + "in " + sectionAt(sec.n, sec.file) + ". " + w.unresolved[sec.n].known() + ". So whether the line applied to the website is not known." + again, Where: where}, dir: dir})
	case w.unresolved[n] != nil:
		m.phpDoubts.note(apacheDoubt{item: sitemodel.Item{Part: "php", Text: text + "with ${" + clip(w.unresolved[n].name) + "} in the line. " + w.unresolved[n].known() + "." + again, Where: where}, dir: dir})
	case len(at.sections) == 0 || len(at.sections) == 1 && literalDir(at.sections[0].n) != "":
		if len(m.phpLines) == maxMainPHPLines {
			m.phpClipped = true
			return
		}
		l := apacheMainPHPLine{n: n, file: file}
		if len(at.sections) == 1 {
			sec := at.sections[0]
			l.sec, l.dir = &sec, dir
		}
		m.phpLines = append(m.phpLines, l)
	default:
		// The section to name: the first that is not a <Directory> for
		// one folder.
		sec := at.sections[len(at.sections)-1]
		if i := slices.IndexFunc(at.sections, func(s apacheSection) bool { return literalDir(s.n) == "" }); i >= 0 {
			sec = at.sections[i]
		}
		why := ", which applies to the files or requests it names only, so on the old server the line applied there only, and this server sets PHP options for the whole site. It is not carried."
		if name := strings.ToLower(sec.n.Name); name == "directory" || name == "directorymatch" {
			why = ", which names folders with a wildcard or a regular expression, and Sifruno does not match those against the website's folder, so whether the line applied to the website is not known." + again
		}
		m.phpDoubts.note(apacheDoubt{item: sitemodel.Item{Part: "php", Text: text + "in " + sectionAt(sec.n, sec.file) + why, Where: where}, dir: dir})
	}
}

// vhostHandler keeps the first note on a virtual host (key, vhostKey) that
// includes a file which may set its own handler for PHP files.
func (w *apacheWalk) vhostHandler(key string, item sitemodel.Item) {
	if _, ok := w.m.vhostPHP[key]; !ok {
		w.m.vhostPHP[key] = item
	}
}

// handler takes a SetHandler, AddHandler, RemoveHandler, AddType or
// LoadModule line (name in lower case) for the main server's handler of PHP
// files
// (apacheMainPHP) and its <IfModule> sections (loads). In a file a virtual
// host includes, which apacheSite does not read, a line that may hand PHP
// files to a handler is a note on the virtual host instead.
func (w *apacheWalk) handler(file string, n *htaccess.Node, name string, at apacheAt) {
	if at.skip {
		return
	}
	where := fmt.Sprintf("%s line %d", file, n.Line)
	if at.vhost != nil {
		if at.included && (name == "sethandler" || name != "loadmodule" && (phpExtension(n.Args) || len(n.Args) > 0 && phpHandlerValue(n.Args[0]))) {
			w.vhostHandler(at.key, sitemodel.Item{Part: "php", Text: "The virtual host includes " + clip(file) + ", whose " + n.Name + " " + clip(strings.Join(n.Args, " ")) + " may hand the website's PHP files to a handler of its own." + vhostHandlerNote, Where: where})
		}
		return
	}
	php := &w.m.php
	// variable is a value Apache works out: from a variable Define sets
	// (${NAME}, as it reads the line) or, for SetHandler, an expression
	// for each request (%{NAME}, ap_expr_parse_cmd in set_sethandler).
	variable := strings.Contains(strings.Join(n.Args, " "), "${") || name == "sethandler" && strings.Contains(strings.Join(n.Args, " "), "%{")
	sure := at.cond == nil && !variable
	doubt := func(level int, how string) {
		x := apacheDoubt{item: sitemodel.Item{Part: "php", Text: n.Name + " " + clip(strings.Join(n.Args, " ")) + ": Apache's main server sets this " + how + "." + handlerAdvice, Where: where}}
		x.add = name == "addhandler" || name == "removehandler" || name == "addtype"
		for _, sec := range at.sections {
			if ifSection(sec.n) {
				x.add = false
			}
			x.dir = cmp.Or(x.dir, literalDir(sec.n))
		}
		php.doubts[level].note(x)
	}
	// unknown says why a line Sifruno would take is not known.
	unknown := "with a value Apache works out from a variable (${NAME}) or for each request (%{NAME}), so which handler it names is not known"
	if u := w.unresolved[n]; u != nil {
		unknown = "with ${" + clip(u.name) + "} in the line. " + u.known() + ". So which handler it names is not known"
	}
	if at.cond != nil {
		unknown = "inside " + at.condText()
	}
	switch name {
	case "loadmodule":
		if sure && len(at.sections) == 0 && len(n.Args) == 2 {
			w.loads[n.Args[0]] = true
			if v, php := phpModules[n.Args[0]]; php && w.m.phpLib == "" {
				// LoadModule opens its file as Apache reads the line, below
				// the ServerRoot read so far (EXEC_ON_READ; PHPLibrary).
				root := w.m.main.root
				root.doubt = slices.Clone(root.doubt)
				w.m.phpLib, w.m.phpLibAt, w.m.phpLibMajor, w.m.phpLibRoot = n.Args[1], where, v, root
			}
		}
	case "addhandler", "removehandler":
		exts := n.Args
		if name == "addhandler" && len(exts) > 0 {
			exts = exts[1:]
		}
		switch {
		case !phpExtension(exts):
		case name == "addhandler" && sure && len(at.sections) == 0:
			php.add = &apacheHandler{value: strings.ToLower(n.Args[0]), where: where}
		case len(at.sections) > 0:
			doubt(doubtAdd, "in "+sectionAt(at.sections[0].n, at.sections[0].file)+", which applies to some files or requests only, so which handler ran the website's PHP files is not known")
		case name == "removehandler":
			doubt(doubtAdd, "outside its virtual hosts, and Sifruno does not follow how a RemoveHandler line merges, so which handler ran the website's PHP files is not known")
		default:
			doubt(doubtAdd, unknown)
		}
	case "addtype":
		// The type of the last AddType for .php holds, whatever it names
		// (RHEL's php.conf sets text/html); one elsewhere counts only when
		// it may hand PHP files to mod_php (apacheMainPHP).
		switch {
		case len(n.Args) < 2 || !phpExtension(n.Args[1:]):
		case sure && len(at.sections) == 0:
			php.addType = &apacheHandler{value: strings.ToLower(n.Args[0]), where: where}
		case !modPHPHandlers[strings.ToLower(n.Args[0])]:
		case len(at.sections) > 0:
			doubt(doubtType, "in "+sectionAt(at.sections[0].n, at.sections[0].file)+", which applies to some files or requests only, so which handler ran the website's PHP files is not known")
		default:
			doubt(doubtType, unknown)
		}
	case "sethandler":
		if len(n.Args) != 1 {
			// Apache refuses it (TAKE1).
			return
		}
		w.setHandler(n, where, at, sure, unknown, doubt)
	}
}

// setHandler takes a SetHandler line of the main server (handler).
func (w *apacheWalk) setHandler(n *htaccess.Node, where string, at apacheAt, sure bool, unknown string, doubt func(int, string)) {
	php := &w.m.php
	h := &apacheHandler{value: n.Args[0], where: where}
	if !strings.HasPrefix(h.value, "proxy:unix") {
		h.value = strings.ToLower(h.value)
	}
	var files *apacheSection
	other := false
	for i, sec := range at.sections {
		switch strings.ToLower(sec.n.Name) {
		case "files", "filesmatch":
			if filesFor(sec.n) == filesNone {
				// The line sets nothing for a PHP file.
				return
			}
			files = &at.sections[i]
		case "directory", "directorymatch":
		default:
			other = true
		}
	}
	outer := ""
	if len(at.sections) > 0 {
		outer = sectionAt(at.sections[0].n, at.sections[0].file)
	}
	switch {
	case len(at.sections) == 0 && sure:
		php.top, php.doubts[doubtTop] = h, apacheDoubts{}
		if h.value == "none" {
			php.top = nil
		}
	case len(at.sections) == 0:
		doubt(doubtTop, unknown)
	case files != nil && len(at.sections) == 1 && filesFor(files.n) == filesAll && sure:
		h.in = sectionAt(files.n, files.file)
		php.files, php.doubts[doubtFiles] = h, apacheDoubts{}
	case files != nil && len(at.sections) == 1 && filesFor(files.n) == filesAll:
		doubt(doubtFiles, "in "+sectionAt(files.n, files.file)+", "+unknown)
	case files != nil && len(at.sections) == 1 && w.unresolved[files.n] != nil:
		doubt(doubtFiles, "in "+sectionAt(files.n, files.file)+". "+w.unresolved[files.n].known()+". Sifruno takes it for a section that may name some PHP files and not others, so which handler ran each of the website's PHP files is not known")
	case files != nil && len(at.sections) == 1:
		doubt(doubtFiles, "in "+sectionAt(files.n, files.file)+", which may name some PHP files and not others, so which handler ran each of the website's PHP files is not known")
	case files != nil:
		doubt(doubtAny, "in "+sectionAt(files.n, files.file)+" within "+outer+", which Apache applies after its other <Files> sections, to some files or requests only, so which handler ran the website's PHP files is not known")
	case !other:
		doubt(doubtDir, "in "+outer+", which applies to the files below that folder only, and Sifruno takes no handler from such a section, so which handler ran the website's PHP files is not known")
	case phpHandlerValue(n.Args[0]):
		doubt(doubtAny, "in "+outer+", which Apache applies after every <Files> section, to the requests it names only, so which handler ran the website's PHP files is not known")
	}
}

// filesClass is what a <Files> or <FilesMatch> section names of PHP files
// (filesFor): a PHP file is one whose name ends in ".php" after at least
// one character.
type filesClass int

const (
	// filesSome is a section that names some PHP files, or one Sifruno
	// cannot tell of.
	filesSome filesClass = iota
	// filesNone names no PHP file.
	filesNone
	// filesAll names every one.
	filesAll
)

// phpNames are file names each class filesFor finds is tried on: a
// section of filesAll must match every one, and one of filesNone none.
var phpNames = []string{"index.php", "wp-login.php", "a.php", "x.y.php", "Index.php", "1.php", "_.php", "a b.php", "~x.php", ".x.php", "php.php", "a.php.php"}

// filesFor is what a <Files> or <FilesMatch> section of Apache's names of
// PHP files. Apache matches a section against the file's name without
// its folders (ap_file_walk in server/request.c of github.com/apache/
// httpd, 2.4.58): a <FilesMatch> or <Files ~> pattern as a regular
// expression that may match anywhere in the name (filesection in
// server/core.c, ap_regexec), a <Files> pattern with *, ? or [ as a shell
// wildcard (apr_fnmatch with APR_FNM_PATHNAME, so * matches a leading
// dot), and any other <Files> name as the name itself. Apache's regular
// expressions are PCRE's, with dot matching a line break too and $ the
// end of the name only (AP_REG_DEFAULT in include/ap_regex.h, which
// RegexDefaultOptions may change for names with line breaks alone); Go's
// regexp reads the ones a configuration has for PHP files the same way,
// and a pattern it cannot read (a back reference, a lookahead) is
// filesSome. So is a pattern with ${NAME}, which Apache fills from a
// Define, or with \\, which Apache reads as one backslash and
// htaccess.Parse does not.
func filesFor(n *htaccess.Node) filesClass {
	args := n.Args
	regex := strings.EqualFold(n.Name, "FilesMatch")
	if !regex && len(args) == 2 && args[0] == "~" {
		regex, args = true, args[1:]
	}
	if len(args) != 1 || strings.Contains(args[0], "${") {
		return filesSome
	}
	if regex {
		return filesRegex(args[0])
	}
	return filesGlob(args[0])
}

// filesChecked is class, or filesSome when a name of phpNames belies it.
func filesChecked(class filesClass, match func(string) bool) filesClass {
	for _, name := range phpNames {
		if m := match(name); class == filesAll && !m || class == filesNone && m {
			return filesSome
		}
	}
	return class
}

// filesGlob is filesFor of a <Files> pattern. One that ends in a run of
// plain characters no PHP file's name can end in names none; "*" followed
// by an end of ".php" names every one.
func filesGlob(pattern string) filesClass {
	if strings.ContainsAny(pattern, `\/`) {
		return filesSome
	}
	i := strings.LastIndexAny(pattern, "*?]")
	tail := pattern[i+1:]
	class := filesSome
	switch {
	case !phpTail(tail), i < 0 && !strings.HasSuffix(pattern, ".php"):
		class = filesNone
	case i >= 0 && pattern == "*"+tail && strings.HasSuffix(".php", tail):
		class = filesAll
	}
	return filesChecked(class, func(name string) bool {
		ok, err := path.Match(pattern, name)
		return ok && err == nil
	})
}

// phpTail reports an end of a name that a PHP file's name may have.
func phpTail(tail string) bool {
	return strings.HasSuffix(".php", tail) || strings.HasSuffix(tail, ".php")
}

// filesRegex is filesFor of a <FilesMatch> pattern.
//
// A pattern ending in $ matches a name that ends the way it does: when
// every string it matches ends in one of a few plain strings (filesTails)
// and none of them is an end a PHP file's name may have, it names no PHP
// file. A pattern names every PHP file when, past a ^ followed by .* or
// .+, or past a leading .* or .+, the rest matches an end of ".php" (with
// $) or a part of ".php" (without), and stands on nothing but characters
// (no ^, $ or \b inside): Debian's ".+\.ph(?:ar|p|tml)$" and RHEL's
// "\.(php|phar)$" do.
func filesRegex(expr string) filesClass {
	if strings.Contains(expr, `\\`) {
		return filesSome
	}
	parsed, err := syntax.Parse(expr, syntax.Perl|syntax.DotNL)
	if err != nil {
		return filesSome
	}
	full, err := regexp.Compile(parsed.String())
	if err != nil {
		return filesSome
	}
	re := parsed.Simplify()
	return filesChecked(regexClass(re), full.MatchString)
}

func regexClass(re *syntax.Regexp) filesClass {
	if endAnchored(re) {
		if tails, ok := filesTails(re); ok && !slices.ContainsFunc(tails, func(t regexTail) bool { return phpTail(t.s) }) {
			return filesNone
		}
	}
	subs := []*syntax.Regexp{re}
	if re.Op == syntax.OpConcat {
		subs = re.Sub
	}
	end := len(subs) > 0 && subs[len(subs)-1].Op == syntax.OpEndText
	if end {
		subs = subs[:len(subs)-1]
	}
	begin := len(subs) > 0 && subs[0].Op == syntax.OpBeginText
	if begin {
		subs = subs[1:]
	}
	run := len(subs) > 0 && (subs[0].Op == syntax.OpStar || subs[0].Op == syntax.OpPlus) && subs[0].Sub[0].Op == syntax.OpAnyChar
	if run {
		subs = subs[1:]
	}
	if begin && !run || slices.ContainsFunc(subs, emptyWidth) {
		return filesSome
	}
	rest := &syntax.Regexp{Op: syntax.OpEmptyMatch}
	if len(subs) > 0 {
		rest = &syntax.Regexp{Op: syntax.OpConcat, Sub: subs}
	}
	whole, err := regexp.Compile(`^(?:` + rest.String() + `)$`)
	if err != nil {
		return filesSome
	}
	const php = ".php"
	for i := range len(php) + 1 {
		for j := i; j <= len(php); j++ {
			if (!end || j == len(php)) && whole.MatchString(php[i:j]) {
				return filesAll
			}
		}
	}
	return filesSome
}

// endAnchored reports a pattern each of whose matches ends at $.
func endAnchored(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpEndText:
		return true
	case syntax.OpConcat:
		return len(re.Sub) > 0 && endAnchored(re.Sub[len(re.Sub)-1])
	case syntax.OpCapture:
		return endAnchored(re.Sub[0])
	case syntax.OpAlternate:
		return !slices.ContainsFunc(re.Sub, func(s *syntax.Regexp) bool { return !endAnchored(s) })
	}
	return false
}

// emptyWidth reports a pattern that holds an assertion (^, $, \b, \B).
func emptyWidth(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return true
	}
	return slices.ContainsFunc(re.Sub, emptyWidth)
}

// regexTail is a plain string a pattern's matches may end in; exact says
// the match is the string itself.
type regexTail struct {
	s     string
	exact bool
}

// maxRegexTails bounds the strings filesTails gathers.
const maxRegexTails = 256

// filesTails are plain strings one of which every string re matches ends
// in, lower-cased: Apache's patterns are case-sensitive, and a PHP file's
// ".php" is lower case, so lower-casing loses no match. ok is false when
// Sifruno cannot tell.
func filesTails(re *syntax.Regexp) (tails []regexTail, ok bool) {
	switch re.Op {
	case syntax.OpLiteral:
		return []regexTail{{strings.ToLower(string(re.Rune)), true}}, true
	case syntax.OpCharClass:
		for i := 0; i+1 < len(re.Rune); i += 2 {
			for r := re.Rune[i]; r <= re.Rune[i+1]; r++ {
				if len(tails) == 16 {
					return nil, false
				}
				tails = append(tails, regexTail{strings.ToLower(string(r)), true})
			}
		}
		return tails, true
	case syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return []regexTail{{"", true}}, true
	case syntax.OpCapture:
		return filesTails(re.Sub[0])
	case syntax.OpQuest:
		tails, ok = filesTails(re.Sub[0])
		return append(tails, regexTail{"", true}), ok
	case syntax.OpPlus:
		tails, ok = filesTails(re.Sub[0])
		for i := range tails {
			tails[i].exact = false
		}
		return tails, ok
	case syntax.OpAlternate:
		for _, sub := range re.Sub {
			t, ok := filesTails(sub)
			if !ok || len(tails)+len(t) > maxRegexTails {
				return nil, false
			}
			tails = append(tails, t...)
		}
		return tails, true
	case syntax.OpConcat:
		tails = []regexTail{{"", true}}
		for i := len(re.Sub) - 1; i >= 0 && slices.ContainsFunc(tails, func(t regexTail) bool { return t.exact }); i-- {
			t, ok := filesTails(re.Sub[i])
			if !ok {
				// What comes before is not known: a match still ends in
				// what came after it.
				for j := range tails {
					tails[j].exact = false
				}
				break
			}
			var next []regexTail
			for _, a := range tails {
				if !a.exact {
					next = append(next, a)
					continue
				}
				for _, b := range t {
					next = append(next, regexTail{b.s + a.s, b.exact})
				}
				if len(next) > maxRegexTails {
					return nil, false
				}
			}
			tails = next
		}
		return tails, true
	}
	return nil, false
}

// Inherit gives each site what holds for it from outside its own lines:
// before all else the values of the variables (${NAME}) in its virtual
// host's lines, as the Define lines Apache read before each line gave
// them (variables, apacheDefines), with which it reads the virtual host
// again; then the handler Apache's main server hands its PHP files to
// (handler), the main server's PHP lines (mainPHP), the PHP version the
// name of the library Apache loads mod_php from says, for a site whose
// virtual host shows mod_php (vhostModPHP), and the TLS lines, as mod_ssl
// merges them (ApacheMain), in three steps.
//
// First the certificate and key (certificate). A virtual host that turns
// TLS on (SSLEngine On or Optional, its own or the main server's) and
// names no certificate gets a TLS with the main server's last
// SSLCertificateFile and the SSLCertificateKeyFile in the same place of
// the list, or that certificate file for its key; one whose certificate
// line is in a file it includes gets that line. A note of Part "info"
// then names the lines the certificate and key came from: TLSFiles has no
// field for it, and the plan shows the note beside the site. A virtual
// host with its own certificate keeps it, and gets the key mod_ssl pairs
// with it, a note naming it when that is not the virtual host's own line;
// the main server's certificates Apache also loads for it are a note. A
// site that turns TLS off, or sets no SSLEngine, gets no certificate; one
// that sets no SSLEngine on an https port while a certificate holds for
// it is a note. A main server's certificate, key or SSLEngine line in a
// section whose condition is not known, or a file not read, is a note
// where it may count.
//
// Then, for each site with a certificate, the chain, CA file and CA
// folder lines (inherit): the line of a file its virtual host includes,
// when Apache read it after the virtual host's own, and else, for a line
// the virtual host does not set, the main server's. TLS.ChainFrom and
// TLS.CAFrom then name that line. A CA folder that holds for the site
// while no chain file does is a note, as the virtual host's own is
// (apacheSite), and a chain file the site takes takes away the note on its
// own CA folder. What may have set a line all the same (a main server's
// line in a section whose condition is not known, a file not read, or a
// list Apache did not print) is a note naming it, for the chain whenever
// it may count and for the CA file and folder only while no chain file
// holds.
//
// Last, a relative certificate, key, chain or CA path, the virtual host's
// own or one it took, is read below the last ServerRoot (resolve). Without
// one it stays as written, with a note.
//
// A nil ApacheMain changes nothing. The root calls it on the []ApacheSite
// that ParseApache gave, before ServerSites merges them, as
// ParseApacheMain says.
func (m *ApacheMain) Inherit(sites []ApacheSite) {
	if m == nil {
		return
	}
	for i := range sites {
		s := &sites[i]
		m.variables(s)
		m.allowOverride(s)
		m.handler(s)
		m.mainPHP(s)
		m.vhostModPHP(s)
		var at apacheCertWhere
		if m.listed {
			at = m.certificate(s)
		}
		if s.TLS != nil {
			m.inherit(s)
			m.resolve(s, at)
		}
	}
}

// handler gives the site the handler Apache's main server hands its PHP
// files to, when the virtual host's own lines do not decide it, and judges
// the virtual host's PHP lines again by it (ApacheSite.rejudge).
//
// How Apache comes to the handler of a request for a PHP file
// (github.com/apache/httpd, 2.4.58):
//
//   - A request starts from its virtual host's configuration: the main
//     server's lines outside every section with the virtual host's own
//     merged over them (ap_fixup_virtual_hosts in server/config.c,
//     r->per_dir_config = r->server->lookup_defaults in server/request.c).
//     ap_directory_walk then merges the <Directory> sections that hold for
//     the file's folder, the main server's and the virtual host's
//     together (merge_core_server_configs in server/core.c appends the
//     virtual host's sec_dir to the main server's), ap_file_walk the
//     <Files> and <FilesMatch> sections that match its name, and
//     walk_location_and_if the <Location> and <If> sections. The <Files>
//     sections come in this order: the main server's, then the virtual
//     host's, then those inside the <Directory> sections that held
//     (merge_core_dir_configs appends sec_file so). Each later SetHandler
//     goes over what came before (expr_handler in merge_core_dir_configs),
//     so of the main server's <Files> sections that match a name the one
//     read last wins.
//   - mod_mime sets the handler of an AddHandler for the file's extension
//     as it finds the file's type (find_ct in modules/http/mod_mime.c),
//     and core_override_type, the first fixup, then sets the SetHandler
//     that holds over it unless that is "none" (server/core.c). So a
//     SetHandler goes over an AddHandler wherever each stands.
//
// So for a site whose virtual host has no SetHandler of its own in a
// <Files>, <FilesMatch>, <Location> or <If> section that may hold for PHP
// files (apacheSitePHP.own), the main server's last SetHandler in a <Files>
// section for every PHP file holds over every other line; without one,
// the main server's SetHandler outside every section holds unless the
// virtual host sets one outside such sections; without either, the main
// server's AddHandler for .php holds unless the virtual host has one.
// Debian with mod_php and PHP-FPM both enabled reads
// mods-enabled/php8.3.conf, whose <FilesMatch ".+\.ph(?:ar|p|tml)$">
// hands PHP files to mod_php, before conf-enabled/php8.3-fpm.conf, whose
// same section hands them to PHP-FPM inside <IfModule !mod_php8.c>, which
// always holds (phpModules), so PHP-FPM ran them. RHEL's php.conf hands
// them to PHP-FPM inside <IfModule !mod_php.c> and to mod_php inside
// <IfModule mod_php.c>, which Apache's list of loaded modules decides
// (apacheWalk.ifModule).
//
// The site then takes the handler: PHP-FPM's proxy is its PHPHandler, and
// its PHPSource the version the socket names; mod_php's marks ModPHP, so
// ResolvePHP takes no PHP-FPM pool for it; another (CGI, FastCGI, suPHP)
// leaves what its PHP lines did not known, as the virtual host's own would
// (readPHP). The virtual host's own SetHandler and AddHandler lines that
// lose to it get a note. When a line or file may have set the handler all
// the same (apacheMainPHP's doubts, a file the virtual host includes,
// mod_php on an Apache that lists no PHP module, or SetHandler none for
// PHP files), the site keeps what its virtual host alone shows, with
// notes naming them. A doubt that cannot hold for the site is left out:
// a line in a <Directory> section for a folder that holds none of the
// site's files (neither its DocumentRoot, a folder above it nor one below
// it), and, under the virtual host's late AddHandler for .php
// (apacheSitePHP.late) with no SetHandler of the main server over it, an
// AddHandler or RemoveHandler outside every <If> section. A site Apache
// did not list its files for keeps it too, without a note.
func (m *ApacheMain) handler(s *ApacheSite) {
	p := s.php
	key := vhostKey(s.File, s.Line)
	if p == nil || !m.listed || m.vhosts[key] == nil || p.own != nil {
		return
	}
	mp := &m.php
	var h *apacheHandler
	levels := []int{doubtFiles, doubtTop, doubtDir, doubtAdd, doubtType, doubtAny}
	switch {
	case mp.files != nil:
		h, levels = mp.files, []int{doubtFiles, doubtAny}
	case p.set != nil:
		levels = []int{doubtFiles, doubtDir, doubtAny}
	case mp.top != nil:
		h, levels = mp.top, []int{doubtFiles, doubtTop, doubtDir, doubtAny}
	case p.add != nil:
		// The virtual host's own AddHandler goes over every AddType
		// (apacheMainPHP).
		levels = []int{doubtFiles, doubtTop, doubtDir, doubtAdd, doubtAny}
	case mp.add != nil:
		h, levels = mp.add, []int{doubtFiles, doubtTop, doubtDir, doubtAdd, doubtAny}
	case p.addType == nil && mp.addType != nil && modPHPHandlers[mp.addType.value]:
		h = mp.addType
	}
	// A doubt holds for the site unless it stands in a <Directory> section
	// for a folder that neither holds the site's DocumentRoot nor is below
	// it, so holds none of the site's files (literalDir), or is an
	// AddHandler, RemoveHandler or AddType line outside every <If> section
	// that the virtual host's late AddHandler goes over, when no SetHandler
	// of the main server goes over that in turn (core_override_type).
	root := siteRoot(s)
	late := h == nil && p.late != nil && !p.lateOff
	keep := func(x apacheDoubt) bool {
		return !(late && x.add) && (x.dir == "" || root == "" || withinDir(root, x.dir) || withinDir(x.dir, root))
	}
	var notes []sitemodel.Item
	more := 0
	for _, l := range levels {
		items, n := mp.doubts[l].shown(keep)
		notes, more = append(notes, items...), more+n
	}
	if h != nil || len(notes) > 0 || more > 0 {
		items, n := mp.unread.shown(func(apacheDoubt) bool { return true })
		notes, more = append(notes, items...), more+n
	}
	if item, ok := m.vhostPHP[key]; ok && h != nil {
		notes = append(notes, item)
	}
	loc := fmt.Sprintf("%s line %d", s.File, s.Line)
	if len(notes) > 0 || more > 0 {
		for _, n := range notes {
			s.note(n)
		}
		if more > 0 {
			s.note(sitemodel.Item{Part: "php", Text: fmt.Sprintf("%d more lines or files of Apache's configuration may set the handler of the website's PHP files, as the notes above say.", more), Where: loc})
		}
		return
	}
	switch {
	case h == nil:
		return
	case h.value == "none":
		s.note(sitemodel.Item{Part: "php", Text: "SetHandler none: Apache's main server takes the handler of PHP files away in " + h.in + ", so they ran with the one an AddHandler line gives them, which Sifruno does not weigh against it." + handlerAdvice, Where: h.where})
		return
	case modPHPHandlers[h.value] && m.mods.Known && m.mods.PHP == 0:
		s.note(sitemodel.Item{Part: "php", Text: "SetHandler " + clip(h.value) + ": Apache's main server hands PHP files to mod_php here, and the list of modules the old server's Apache loads (httpd -M) names no PHP module, so which PHP ran them is not known." + handlerAdvice, Where: h.where})
		return
	}
	run := phpRun{where: h.where, main: true}
	s.PHPHandler, s.ModPHP, s.PHPSource = "", "", ""
	switch {
	case strings.Contains(h.value, "proxy:"):
		run.fpm, s.PHPHandler = h.value, h.value
	case modPHPHandlers[h.value]:
		s.ModPHP, s.modPHP = h.where, m.mods.PHP
		// The library a LoadModule line loads may name mod_php's version,
		// when it is the PHP the list of loaded modules names (libPHP; a
		// list that names no PHP module returned above).
		if v := m.libPHP(); v != "" {
			s.PHPSource = "php" + v + "-fpm"
		}
	default:
		run.other = h.value
	}
	if v := apachePHP.FindStringSubmatch(h.value); v != nil && s.ModPHP == "" {
		s.PHPSource = "php" + v[1] + "." + v[2] + "-fpm"
	}
	how := "with SetHandler outside every section (" + h.where + "), which goes over an AddHandler line"
	switch {
	case h.in != "":
		how = "in " + h.in + ", which Apache applies after the virtual host's lines outside such a section"
	case h == mp.add:
		how = "with AddHandler outside every section (" + h.where + "), which goes over an AddType line wherever each stands"
	}
	// The virtual host's own lines lose to h; under the main server's
	// AddType (mp.addType) it has none (the switch above).
	for _, lost := range []*htaccess.Node{p.set, p.add, p.addType} {
		if lost == nil {
			continue
		}
		s.note(sitemodel.Item{Part: "php", Text: lost.Name + " " + clip(strings.Join(lost.Args, " ")) + ": Apache's main server hands PHP files to " + clip(h.value) + " " + how + ", so this line did not hand the website's PHP files to its handler. Sifruno judges the website's PHP by the main server's line.", Where: fmt.Sprintf("%s line %d", s.File, lost.Line)})
	}
	// readPHP marks PHPValue.ModPHP for a site whose ModPHP is set.
	s.rejudge(run)
}

// vhostModPHP gives a site whose PHP was mod_php by its virtual host's
// own PHP lines alone (PHPValue.ModPHP without ModPHP: no line of the
// main server decided the handler of its PHP files, handler) what handler
// gives a site the main server hands to mod_php: the PHP version of the
// module Apache's list of loaded modules names (modPHP: the PHP-FPM
// version ResolvePHP falls back on must be of that major version), and
// the PHP version the name of the library Apache loads mod_php from says,
// under the same condition (libPHP), unless its virtual host named one.
// A site that takes it has a version before the move asks the old
// server's package manager, which it then does not do for that site, and
// ServerSite.ModPHPPackage gives it the note naming the library and its
// LoadModule line (PHPLibrary's named). Call it after handler and
// mainPHP, which judge PHPValue.ModPHP.
func (m *ApacheMain) vhostModPHP(s *ApacheSite) {
	if !s.PHPValue.ModPHP || s.ModPHP != "" {
		return
	}
	s.modPHP = m.mods.PHP
	if v := m.libPHP(); v != "" && s.PHPSource == "" {
		s.PHPSource = "php" + v + "-fpm"
	}
}

// mainPHP gives the site the PHP lines of Apache's main server that hold
// for it (apacheSitePHP.main) and notes on those that may (mainNotes), and
// judges its PHP lines again by them (readPHP, which merges them under the
// virtual host's for a site whose PHP was mod_php, and leaves them out for
// any other). A line holds for the site when it stands outside every
// section, or in a <Directory> section for the site's DocumentRoot or a
// folder above it: ap_directory_walk merges every <Directory> section for
// a folder of the path asked for, the root's included, and the site's
// every file lies below its DocumentRoot (server/request.c of
// github.com/apache/httpd, 2.4.58). One for a folder below the
// DocumentRoot applied to that part of the site only, and one for a
// folder that holds none of the site's files to none of them. A note of
// the walk (ApacheMain.phpDoubts) is shown to the sites it may hold for,
// as handler shows its doubts. A site Apache did not list its files for
// gets nothing.
func (m *ApacheMain) mainPHP(s *ApacheSite) {
	p := s.php
	if p == nil || !m.listed || m.vhosts[vhostKey(s.File, s.Line)] == nil {
		return
	}
	root := siteRoot(s)
	loc := fmt.Sprintf("%s line %d", s.File, s.Line)
	var lines []apacheMainPHPLine
	var below apacheDoubts
	for _, l := range m.phpLines {
		if l.dir == "" || root != "" && withinDir(root, l.dir) {
			lines = append(lines, l)
			continue
		}
		text := l.n.Name + " " + clip(strings.Join(l.n.Args, " ")) + ": Apache's main server sets this in " + sectionAt(l.sec.n, l.sec.file)
		where := fmt.Sprintf("%s line %d", l.file, l.n.Line)
		switch {
		case root == "":
			below.note(apacheDoubt{item: sitemodel.Item{Part: "php", Text: text + ", and the website's DocumentRoot (" + clip(s.Root) + ") is not one folder as written, so whether the line applied to the website is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.", Where: where}})
		case withinDir(l.dir, root):
			below.note(apacheDoubt{item: sitemodel.Item{Part: "php", Text: text + ", a folder of the website, so on the old server it applied there only, and this server sets PHP options for the whole site. It is not carried.", Where: where}})
		}
	}
	keep := func(x apacheDoubt) bool {
		return x.dir == "" || root == "" || withinDir(root, x.dir) || withinDir(x.dir, root)
	}
	notes, more := below.shown(func(apacheDoubt) bool { return true })
	items, n := m.phpDoubts.shown(keep)
	notes, more = append(notes, items...), more+n
	if len(notes) > maxTLSDoubts {
		notes, more = notes[:maxTLSDoubts], more+len(notes)-maxTLSDoubts
	}
	if more > 0 {
		notes = append(notes, sitemodel.Item{Part: "php", Text: fmt.Sprintf("%d more PHP lines of Apache's main server may apply to part of the website, or under a condition Sifruno does not decide, as the notes above say; none of them is carried.", more), Where: loc})
	}
	if m.phpClipped {
		lines = nil
		notes = append(notes, sitemodel.Item{Part: "php", Text: fmt.Sprintf("Apache's main server sets more PHP lines than Sifruno reads (%d), so none of them is carried. If the site needs them, set them again in the website's PHP settings.", maxMainPHPLines), Where: loc})
	}
	if len(lines) == 0 && len(notes) == 0 && len(p.main) == 0 && len(p.mainNotes) == 0 {
		return
	}
	p.main, p.mainNotes = lines, notes
	s.rejudge(p.run)
}

// apacheCertWhere is where the certificate and key lines that hold for a
// site stand ("FILE line N"), "" when not known.
type apacheCertWhere struct{ cert, key string }

// certificate gives the site the certificate and key mod_ssl serves it
// (Inherit's first step), and says where their lines stand.
func (m *ApacheMain) certificate(s *ApacheSite) apacheCertWhere {
	loc := fmt.Sprintf("%s line %d", s.File, s.Line)
	vh := m.vhosts[vhostKey(s.File, s.Line)]
	if vh == nil {
		// The walk did not read this virtual host: whether it turns TLS on
		// is not known.
		if n := len(m.main.certs.lines); s.TLS == nil && n > 0 {
			c := m.main.certs.lines[n-1]
			s.note(sitemodel.Item{Part: "rule", Text: "Sifruno did not read this virtual host where Apache reads it (httpd -t -D DUMP_INCLUDES), so whether it turns TLS on (SSLEngine) with the main server's certificate, SSLCertificateFile " + clip(c.value) + " (" + c.where + "), is not known. It is not taken." + certNote, Where: loc})
		}
		return apacheCertWhere{}
	}
	certs := mergeCertKeys(m.main.certs.lines, vh.certs.lines)
	keys := mergeCertKeys(m.main.keys.lines, vh.keys.lines)
	engine, mainEngine := vh.engine, false
	if !engine.set {
		engine, mainEngine = m.main.engine, true
	}
	// What may have set a certificate, key or SSLEngine all the same.
	maybeCert := apacheHeld{apacheTLSLine: vh.certs.maybe}
	maybeCert.doubt = append(slices.Clone(maybeCert.doubt), m.main.certs.maybe.doubt...)
	maybeCert.more += m.main.certs.maybe.more
	tls := s.TLS
	// The certificate is the main server's or a file's the virtual host
	// includes, not apacheSite's: SSLEngine decides.
	if tls == nil || len(vh.certs.lines) == 0 {
		switch {
		case tls != nil && tls.Certificate != "":
			// apacheSite read a certificate line the walk did not.
			return apacheCertWhere{}
		case !engine.set:
			if len(certs) > 0 {
				m.httpsDefault(s, certs[len(certs)-1])
				s.doubts(apacheHeld{apacheTLSLine: vh.engine})
				s.doubts(apacheHeld{apacheTLSLine: m.main.engine})
			}
			return apacheCertWhere{}
		case strings.EqualFold(engine.value, "off"):
			return apacheCertWhere{}
		case len(certs) == 0:
			s.doubts(maybeCert)
			if len(maybeCert.doubt) == 0 {
				s.note(sitemodel.Item{Part: "rule", Text: "The virtual host turns TLS on (SSLEngine " + clip(engine.value) + ", " + engine.where + ") and no SSLCertificateFile holds for it, so Apache served it a certificate a module gave it (mod_md's, for one), or none. That certificate is not copied.", Where: loc})
			}
			return apacheCertWhere{}
		}
	}
	// The certificate Sifruno takes: the virtual host's last line, own or
	// included, else the main server's last; i is its place in the list.
	i := len(certs) - 1
	if n := len(vh.certs.lines); n > 0 && n <= certKeysMax {
		i = n - 1
	}
	cert := certs[i]
	key := apacheCertLine{value: cert.value, where: cert.where, included: cert.included, main: cert.main, self: true}
	if i < len(keys) {
		key = keys[i]
	}
	if tls == nil {
		tls = &TLSFiles{}
		s.TLS = tls
	}
	keyFrom := "from that same file, as no SSLCertificateKeyFile stands in its place"
	if !key.self {
		keyFrom = "from " + lineName("SSLCertificateKeyFile", key)
	}
	switch {
	case cert.main || cert.included:
		intro := ""
		if tls.Certificate == "" {
			intro = "The virtual host turns TLS on (SSLEngine " + clip(engine.value) + ", " + engine.where + ")"
			none := " and names no certificate of its own"
			if mainEngine {
				intro = "Apache's main server turns TLS on for the virtual host, which does not set SSLEngine itself (SSLEngine " + clip(engine.value) + ", " + engine.where + ")"
				none = ", and the virtual host names no certificate of its own"
			}
			if cert.main {
				intro += none
			}
			intro += ". "
		}
		s.note(sitemodel.Item{Part: "info", Text: intro + "Apache served it the certificate in " + lineName("SSLCertificateFile", cert) + ", with the key " + keyFrom + ". The move copies that certificate.", Where: cert.where})
		if cert.main {
			s.doubts(maybeCert)
		}
		if mainEngine {
			s.doubts(apacheHeld{apacheTLSLine: m.main.engine})
		}
	case tls.Key != key.value:
		s.note(sitemodel.Item{Part: "info", Text: "Apache read the key of the virtual host's certificate " + clip(cert.value) + " " + keyFrom + ": mod_ssl pairs each SSLCertificateFile line with the SSLCertificateKeyFile line in the same place of the list it merges from the virtual host's lines and the main server's. The move reads the key from there.", Where: key.where})
	}
	if len(vh.keys.lines) == 0 {
		s.doubts(apacheHeld{apacheTLSLine: m.main.keys.maybe})
	}
	tls.Certificate, tls.Key = cert.value, key.value
	for j, c := range certs {
		if j != i && c.main {
			s.note(sitemodel.Item{Part: "rule", Text: "Apache also loads the main server's SSLCertificateFile " + clip(c.value) + " for this virtual host, as mod_ssl keeps the main server's certificate lines past the virtual host's own. A visitor gets the last certificate Apache loaded of the kind of key the visitor's browser takes (RSA or ECDSA), which may be that one; the move copies " + clip(cert.value) + " only.", Where: c.where})
		}
	}
	return apacheCertWhere{cert: cert.where, key: key.where}
}

// lineName names a certificate or key line in a note: "the main server's
// SSLCertificateFile /x (FILE line N)", or one in a file the virtual host
// includes.
func lineName(directive string, l apacheCertLine) string {
	switch {
	case l.main:
		return "the main server's " + directive + " " + clip(l.value) + " (" + l.where + ")"
	case l.included:
		return directive + " " + clip(l.value) + ", in a file the virtual host includes (" + l.where + ")"
	}
	return directive + " " + clip(l.value) + " (" + l.where + ")"
}

// httpsDefault notes a site that sets no SSLEngine, on a port a Listen
// line makes https, while a certificate (cert) holds for it: mod_ssl then
// turns TLS on if Apache gave its address that Listen line's protocol,
// which Sifruno does not match (ApacheMain).
func (m *ApacheMain) httpsDefault(s *ApacheSite, cert apacheCertLine) {
	if !slices.ContainsFunc(s.Addresses, func(a string) bool { return slices.Contains(m.https, addressPort(a)) }) {
		return
	}
	s.note(sitemodel.Item{Part: "rule", Text: "The virtual host sets no SSLEngine, and mod_ssl turns TLS on for such a virtual host when its address takes the https protocol of a Listen line (one for port 443, or one ending in https, with the same address and port) and a certificate holds for it, here " + lineName("SSLCertificateFile", cert) + ". Whether its address took that protocol is not known, so the certificate is not taken." + certNote, Where: fmt.Sprintf("%s line %d", s.File, s.Line)})
}

// resolve reads the site's relative certificate, key, chain and CA paths
// below ServerRoot, as mod_ssl does (ApacheMain; Inherit's last step). at
// says where the certificate and key lines stand; the chain and CA lines
// stand at ChainFrom and CAFrom, or are the virtual host's own.
func (m *ApacheMain) resolve(s *ApacheSite, at apacheCertWhere) {
	tls := s.TLS
	loc := fmt.Sprintf("%s line %d", s.File, s.Line)
	var own apacheTLSLines
	if vh := m.vhosts[vhostKey(s.File, s.Line)]; vh != nil {
		own = *vh
	}
	where := func(ws ...string) string {
		for _, w := range ws {
			if w != "" {
				return w
			}
		}
		return loc
	}
	done := map[string]string{}
	for _, f := range []struct {
		directive, where string
		path             *string
		engine           bool
	}{
		{"SSLCertificateFile", where(at.cert), &tls.Certificate, true},
		{"SSLCertificateKeyFile", where(at.key), &tls.Key, true},
		{"SSLCertificateChainFile", where(tls.ChainFrom, own.chain.where), &tls.Chain, false},
		{"SSLCACertificateFile", where(tls.CAFrom, own.ca.where), &tls.CA, false},
	} {
		v := *f.path
		switch r, ok := done[v]; {
		case v == "" || path.IsAbs(v) || f.engine && strings.HasPrefix(v, "pkcs11:"):
		case ok:
			*f.path = r
		default:
			*f.path = m.relative(s, f.directive, v, f.where)
			done[v] = *f.path
		}
	}
}

// relative is a relative path (value, of directive at where) below the
// last ServerRoot, or value with a note on the site when that is not
// known.
func (m *ApacheMain) relative(s *ApacheSite, directive, value, where string) string {
	root := m.main.root
	s.doubts(apacheHeld{apacheTLSLine: root})
	if root.set && path.IsAbs(root.value) {
		return path.Join(root.value, value)
	}
	const fix = " Name the file by its full path in that line on the old server, then try again."
	why := "the configuration sets no ServerRoot, so Apache read it below the one it was started with or built with (Debian and Ubuntu build in /etc/apache2), which Sifruno does not know"
	switch {
	case !m.listed:
		why = "Apache did not list the files it reads, so Sifruno does not know its ServerRoot"
	case root.set:
		why = "ServerRoot " + clip(root.value) + " (" + root.where + ") is itself relative, below the folder Apache was started in, which Sifruno does not know"
	}
	s.note(sitemodel.Item{Part: "rule", Text: directive + " " + clip(value) + ": a relative path, which Apache reads below its ServerRoot, and " + why + ", so Sifruno cannot read the file." + fix, Where: where})
	return value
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

// apacheDefines are the variables the Define lines Apache read so far set,
// as the walk reads them (apacheWalk.define), by their name in lower case
// (asciiLower); any, when not "", says why a name no Define line Sifruno
// read gave a value may hold one all the same (doubtAll).
//
// How Apache reads a variable (github.com/apache/httpd, 2.4.58):
//
//   - It reads its configuration a line at a time and, before it splits a
//     line into words, puts in the value of every ${NAME} in it
//     (ap_build_config_sub in server/config.c calls ap_resolve_env on the
//     whole line; RESOLVE_ENV_PER_TOKEN is not defined). A line starting
//     with # is a comment and read no further.
//   - ap_resolve_env (server/core.c) reads the line once, left to right:
//     for each "${" it takes the name up to the next "}" in the rest of the
//     line, and puts in the value the name has in the table of Define
//     lines (server_config_defined_vars, an apr_table, so the name's case
//     does not count), else the one it has in Apache's environment
//     (getenv), else it keeps the text as written, with the warning
//     AH00111 for a name without ":". The text it puts in is not read
//     again, so a ${NAME} in a value stays as written. A "$" without "{"
//     after it is kept, so "$${A}" is "$" and A's value, and a "${" with no
//     "}" after it anywhere on the line is kept as written.
//   - Define, UnDefine, Include, LoadModule, ServerRoot and the <IfModule>,
//     <IfDefine>, <IfVersion>, <IfFile>, <IfDirective> and <IfSection>
//     sections run as Apache reads them (EXEC_ON_READ), in the order it
//     reads them, wherever they stand: in a <VirtualHost>, a <Directory>
//     or an <If> alike, so a variable is always global ("The variable is
//     always globally defined and not limited to the scope of the
//     surrounding config section", httpd.apache.org/docs/2.4/mod/
//     core.html#define). A section of these Apache skips it does not read
//     at all (ap_soak_end_container): no variable is put in there and no
//     Define line in it runs. A <Macro> section (mod_macro) keeps its lines
//     for its Use lines, which read them in their place.
//   - Define NAME VALUE (set_define in server/core.c, TAKE12) sets NAME's
//     value; Define NAME alone adds NAME to the list <IfDefine> reads and
//     leaves the value NAME had, or none; a NAME with ":" is refused.
//     UnDefine NAME (unset_define, TAKE1) takes NAME off that list and its
//     value away. -D NAME on httpd's command line only adds NAME to the
//     list. A Define line's own variables are put in before it runs, so
//     its value is the one they had there.
//
// Apache 2.4.58, run from a configuration of its own (apache2 -S, which
// prints the final Define lines and each virtual host's names as read),
// read exactly this: ${MIXED} put in the value of Define Mixed; a Define
// without a value kept the earlier value; Define A pre-${B}-post took B's
// value at that line; Define L ${NotYet}, with NotYet defined later, kept
// ${NotYet} as written; a variable after UnDefine, used before its Define,
// or defined only in an <IfModule> for a module not loaded stayed as
// written; a Define in a <Directory> and in a <VirtualHost> held for the
// lines after them elsewhere; $${B} read as "$" and B's value, and ${B
// with no "}" as written.
//
// Sifruno does not read Apache's environment, so a name no Define line it
// read gave a value is not known: Debian's apache2ctl reads
// /etc/apache2/envvars (APACHE_RUN_USER, APACHE_LOG_DIR and the like, which
// its apache2.conf uses for User, Group, logs, its pid file and Mutex,
// none of which a move carries) and RHEL's systemd unit
// /etc/sysconfig/httpd. Nor does it know a -C or -c line given on
// httpd's command line.
//
// Where the walk does not know a variable, httpd -S, which the move runs
// already (ApacheVhostsCommand), prints the table Apache holds once it has
// read its whole configuration (ApacheDefineTable), and apacheWalk.lookup
// takes the value from it where that is certainly the value Apache put in
// at the line. What that leaves not known:
//
//   - a variable only Apache's environment holds: the table holds the
//     values of Define lines alone;
//   - what the running Apache did otherwise than the -S run. The -S run
//     adds the -D names DUMP_VHOSTS and DUMP_RUN_CFG (main in
//     server/main.c). Debian's apache2ctl reads envvars and passes
//     APACHE_ARGUMENTS to -S as to start (apache2.service runs apachectl
//     start), so its names are otherwise the same; RHEL's httpd.service
//     starts httpd with $OPTIONS -DFOREGROUND, which -S does not get. The
//     environment of the -S run is the move's SSH session's, not the
//     service's, but for what envvars sets on Debian. So no <IfDefine> is
//     decided from the table, a variable whose Define or UnDefine line
//     stands in one, or takes in a variable not known, keeps its note, and
//     so does every variable once a file Sifruno did not read stands in
//     one; and a file Sifruno did not read whose lines differ in the two
//     runs (an <IfDefine> of its own, or a variable of the environment in
//     a value) is out of reach.
type apacheDefines struct {
	vars map[string]apacheDefine
	any  string
}

// apacheDefine is a variable's value after the Define lines read so far,
// and the Define line that gave it (from, "Define NAME VALUE (FILE line
// N)"). why, when not "", says the value is not known; none says Apache's
// table holds no value for the name (why then says so too).
type apacheDefine struct {
	value, from, why string
	none             bool
}

// sRunNames says how the httpd -S run (ApacheVhostsCommand) may differ
// from the running Apache in the names an <IfDefine> reads: main in
// server/main.c defines DUMP_VHOSTS and DUMP_RUN_CFG for -S, and RHEL's
// systemd unit starts httpd with $OPTIONS -DFOREGROUND, which the command
// does not pass (Debian's apache2ctl passes APACHE_ARGUMENTS to both).
const sRunNames = "httpd -S runs Apache with -D names of its own (DUMP_VHOSTS and DUMP_RUN_CFG, and on RHEL without the OPTIONS and -DFOREGROUND its systemd unit adds)"

// envTail ends the reason for a name Apache's table of Define lines holds
// no value for.
const envTail = ", so Apache took the value from its environment, or kept the text as written where that has none, and Sifruno does not read Apache's environment (Debian's apache2ctl fills it from /etc/apache2/envvars)"

// lookup is the value Apache put in for ${name} where the walk stands, or
// why it is not known. A value with a space, a quote, two backslashes or
// a backslash at its end is not known either: Apache splits the line into
// words after it puts the value in, reading a backslash before a
// backslash, or before the quote of a quoted word, as an escape
// (ap_getword_conf and substring_conf in server/util.c), and Sifruno,
// which reads lines split already (htaccess.Parse, which leaves "\\" as
// written), does not know how the word it stood in was quoted. A lone
// backslash before another character (\.php$) Apache keeps, as Sifruno
// does.
func (d *apacheDefines) lookup(name string) (value, why string) {
	v, ok := d.vars[asciiLower(name)]
	switch {
	case !ok && d.any != "":
		return "", d.any
	case !ok:
		return "", "no Define line Apache read before the line gives it a value" + envTail
	case v.why != "":
		return "", v.why
	case escapes(v.value):
		return "", "its value, from " + v.from + ", holds a space, a quote, or a backslash Apache may read as an escape, and Apache splits the line into words only after it puts the value in"
	}
	return v.value, ""
}

// escapes reports a value Apache may split or unescape once it has put it
// in a line (apacheDefines.lookup).
func escapes(value string) bool {
	return strings.ContainsAny(value, " \t\r\n\f\v\"'") || strings.Contains(value, `\\`) || strings.HasSuffix(value, `\`)
}

// lookup is the value Apache put in for ${name} where the walk stands
// (apacheDefines.lookup; lost, when not "", says no variable is known in
// this file, apacheAt.lost), or why it is not known.
//
// On the second reading (final, ParseApacheMainDefined) a variable the walk
// does not know takes the value of Apache's table of Define variables
// where that is certainly the value Apache put in at this line:
//   - no Define or UnDefine line Sifruno read for it stands at or after
//     this one, and nothing Sifruno could not read does (named, doubtSeq),
//     so the value Apache holds at the end is the one it held here;
//   - httpd -S read what the running Apache read up to here: no Define or
//     UnDefine line for it stands in an <IfDefine> or takes in a variable
//     Sifruno did not know (blocked), and nothing Sifruno could not read
//     stands in an <IfDefine> (flagged), as -S runs Apache with -D names
//     and an environment of its own (sRunNames);
//   - the table says the value for certain (ParseApacheDefineTable)
//     in a form Apache puts in as it is: no "${" left in it, and nothing
//     Apache splits or unescapes once it is in (escapes).
//
// A variable the table names without a value had none here either, then.
// Where the walk knows the variable had no value here, the table's value
// came from a line after it. Otherwise the note says what the table
// prints for it and why that is not taken. What stays out of reach: a
// line Sifruno could not read that takes in a variable of Apache's
// environment, or stands in an <IfDefine> of its own, may have run
// otherwise in httpd -S than in the running Apache; Sifruno cannot see
// that.
func (w *apacheWalk) lookup(name, lost string) (string, string) {
	value, why := "", lost
	if lost == "" {
		value, why = w.defs.lookup(name)
	}
	if why == "" {
		return value, ""
	}
	w.missed = true
	f := w.final
	if f == nil {
		return "", why
	}
	key := asciiLower(name)
	t, ok := f.table.vars[key]
	if !ok {
		return "", why
	}
	v, walked := w.defs.vars[key]
	none := lost == "" && (walked && v.none || !walked && w.defs.any == "")
	later := ""
	switch n, ok := f.named[key]; {
	case ok && n.seq >= w.seq:
		later = n.why
	case f.blocked[key] != "":
		later = f.blocked[key]
	case w.seq <= f.doubtSeq:
		later = "Apache may have changed it after it put it in here: " + f.doubtLater
	case f.flagged != "":
		later = sRunNames + ", so it may not have read what the running Apache read: " + f.flagged
	}
	if t.bare != "" {
		switch {
		case none:
			return "", why
		case later != "":
			return "", why + ". httpd -S names it without a value (Define: " + clip(t.bare) + ") once Apache has read its whole configuration, but " + later
		}
		return "", "httpd -S names it without a value (Define: " + clip(t.bare) + ") once Apache has read its whole configuration, and no line Apache read at or after this one changes that: it had none here either" + envTail
	}
	if !t.valued {
		return "", why
	}
	shown := why + ". httpd -S prints Define: " + clip(t.line) + " from the Define variables Apache holds once it has read its whole configuration, but "
	switch {
	case t.doubt != "":
		return "", shown + t.doubt
	case none:
		return "", shown + "it had no value at this line, so a line Apache read after it set that value"
	case later != "":
		return "", shown + later
	case strings.Contains(t.value, "${"):
		return "", shown + "its value keeps a variable as written, as Apache does where it had no value for that variable when httpd -S ran, and the running Apache may have had one"
	case escapes(t.value):
		return "", shown + "its value holds a space, a quote, or a backslash Apache may read as an escape, and Apache splits the line into words only after it puts the value in"
	}
	return t.value, ""
}

// set gives name the value v from a Define line that ran (maybe "") or
// that stands where Sifruno does not know whether Apache read it (maybe
// says why): such a line leaves the value not known unless it gives the
// value the name had already.
func (d *apacheDefines) set(name string, v apacheDefine, maybe string) {
	key := asciiLower(name)
	old, ok := d.vars[key]
	switch {
	case maybe == "":
		d.vars[key] = v
	case ok && old.why == "" && v.why == "" && old.value == v.value:
	default:
		d.vars[key] = apacheDefine{from: v.from, why: maybe}
	}
}

// bare runs Define NAME without a value (from): it gives a name that had
// no value none still, and leaves any other value as it was.
func (d *apacheDefines) bare(name, from, maybe string) {
	key := asciiLower(name)
	old, ok := d.vars[key]
	if maybe == "" && (!ok && d.any == "" || ok && old.none) {
		d.vars[key] = apacheDefine{from: from, none: true, why: from + " names it without a value, which gives it none" + envTail}
	}
}

// undefine runs UnDefine NAME (from).
func (d *apacheDefines) undefine(name, from, maybe string) {
	key := asciiLower(name)
	old, ok := d.vars[key]
	switch {
	case maybe == "":
		d.vars[key] = apacheDefine{from: from, none: true, why: from + " took it away before the line" + envTail}
	case ok && !old.none:
		d.vars[key] = apacheDefine{from: from, why: maybe}
	}
}

// doubtAll makes every variable not known from here on: a line Apache read
// that Sifruno did not (why) may have set any of them or taken it away.
func (d *apacheDefines) doubtAll(why string) {
	for k, v := range d.vars {
		d.vars[k] = apacheDefine{from: v.from, why: why}
	}
	d.any = cmp.Or(d.any, why)
}

// apacheUnknown is a variable (${NAME}) Apache put in as it read a line,
// whose value Sifruno does not know, and why.
type apacheUnknown struct{ name, why string }

// known says so, for a note, without a final period.
func (u *apacheUnknown) known() string {
	return "Apache puts in the value of ${" + clip(u.name) + "} as it reads the line, and Sifruno does not know that value: " + u.why
}

// apacheVarLine is how Apache read a line, or a section's opening line,
// that holds a variable: written are its words as written, its directive
// or section name first, args the same words as Apache read them, and
// unknown, by word, the first variable in it whose value Sifruno does not
// know (nil for a word read whole); such a word stays as written in args.
type apacheVarLine struct {
	written, args []string
	unknown       []*apacheUnknown
}

// first is the first variable of the line whose value is not known, nil
// when Sifruno read the whole line as Apache did.
func (l apacheVarLine) first() *apacheUnknown {
	for _, u := range l.unknown {
		if u != nil {
			return u
		}
	}
	return nil
}

// nodeWords are a line's words as written, its directive or section name
// first.
func nodeWords(n *htaccess.Node) []string {
	return append([]string{n.Name}, n.Args...)
}

// hasVariable reports words that may hold a variable.
func hasVariable(words []string) bool {
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(w, "${") })
}

// holdsVariable reports a line or section that holds a variable, in its
// own words or in a line within it.
func holdsVariable(n *htaccess.Node) bool {
	return (n.Kind == htaccess.KindDirective || n.Kind == htaccess.KindSection) && hasVariable(nodeWords(n)) || slices.ContainsFunc(n.Children, holdsVariable)
}

// unknownLine is a line each of whose words with a variable is not known,
// for why.
func unknownLine(words []string, why string) apacheVarLine {
	l := apacheVarLine{written: words, args: words, unknown: make([]*apacheUnknown, len(words))}
	for i, w := range words {
		if j := strings.Index(w, "${"); j >= 0 {
			name, _, _ := strings.Cut(w[j+2:], "}")
			l.unknown[i] = &apacheUnknown{name: name, why: why}
		}
	}
	return l
}

// resolveWords puts each variable's value (lookup, which says why when it
// is not known) in a line's words (written) as ap_resolve_env does
// (apacheDefines). Apache reads the line before it splits it into words,
// so a "${" whose name runs on past its word to a "}" in a later word
// leaves that word and the rest not known, and a name with a quote or a
// backslash, which Apache reads before it takes the line's quotes off,
// is not known either. A word a value leaves empty is not known: Apache
// would not have read a word there unless it was quoted.
func resolveWords(written []string, lookup func(name string) (value, why string)) apacheVarLine {
	l := apacheVarLine{written: written, args: slices.Clone(written), unknown: make([]*apacheUnknown, len(written))}
	for i, w := range written {
		var b strings.Builder
		var u *apacheUnknown
		name := ""
		rest := w
		for u == nil {
			j := strings.Index(rest, "${")
			if j < 0 {
				b.WriteString(rest)
				break
			}
			b.WriteString(rest[:j])
			k := strings.IndexByte(rest[j+2:], '}')
			if k < 0 {
				if slices.ContainsFunc(written[i+1:], func(s string) bool { return strings.Contains(s, "}") }) {
					u = &apacheUnknown{name: rest[j+2:] + " …", why: "its name runs on past a space or a quote to a } in a later word, which Sifruno does not read as Apache does"}
					for x := i; x < len(written); x++ {
						l.unknown[x] = u
					}
					return l
				}
				b.WriteString(rest[j:])
				break
			}
			name = rest[j+2 : j+2+k]
			rest = rest[j+3+k:]
			if strings.ContainsAny(name, "\"'\\") {
				u = &apacheUnknown{name: name, why: "its name holds a quote or a backslash, which Apache reads before it takes the line's quotes off, so the name Apache looked up is not known"}
				break
			}
			value, why := lookup(name)
			if why != "" {
				u = &apacheUnknown{name: name, why: why}
				break
			}
			b.WriteString(value)
		}
		switch {
		case u != nil:
			l.unknown[i] = u
		case b.Len() == 0 && w != "":
			l.unknown[i] = &apacheUnknown{name: name, why: "the value Apache puts in leaves the word empty, and Apache splits the line into words only after it puts the values in, so whether it read a word there is not known"}
		default:
			l.args[i] = b.String()
		}
	}
	return l
}

// resolve is line n as Apache read it where the walk stands: with each
// variable's value put in (resolveWords), a copy of n; or n itself when it
// holds no variable, or when a variable in it is not known, which
// unresolved then keeps for its notes. l is how Apache read it, nil for a
// line without a variable.
func (w *apacheWalk) resolve(n *htaccess.Node, at apacheAt) (*htaccess.Node, *apacheVarLine) {
	if n.Kind != htaccess.KindDirective && n.Kind != htaccess.KindSection {
		return n, nil
	}
	if !strings.Contains(n.Name, "${") && !hasVariable(n.Args) {
		return n, nil
	}
	words := nodeWords(n)
	l := resolveWords(words, func(name string) (string, string) { return w.lookup(name, at.lost) })
	if u := l.first(); u != nil {
		w.unresolved[n] = u
		return n, &l
	}
	r := *n
	r.Name, r.Args = l.args[0], l.args[1:]
	return &r, &l
}

// record keeps how Apache read line n (l) of a virtual host's own file, in
// the virtual host the walk stands in, for ApacheMain.variables. A line
// Apache read more than once with other values is not known.
func (w *apacheWalk) record(at apacheAt, file string, n *htaccess.Node, l *apacheVarLine) {
	if l == nil || at.vhost == nil || at.included || file != at.vfile {
		return
	}
	lines := w.m.vars[at.key]
	if lines == nil {
		lines = map[int]apacheVarLine{}
		w.m.vars[at.key] = lines
	}
	old, ok := lines[n.Line]
	switch {
	case !ok:
		lines[n.Line] = *l
	case !slices.Equal(old.args, l.args) || (old.first() == nil) != (l.first() == nil):
		lines[n.Line] = unknownLine(l.written, "Apache reads this virtual host more than once, with other values for its variables each time, so which one the line has is not known")
	}
}

// defineAt is where the Define lines of section n (name in lower case,
// resolved) stand (apacheAt's dskip and dcond): Apache skips the lines of
// an <IfModule> whose module the list of loaded modules decides it does
// not read (ifModule), and of a <Macro>, whose lines its Use lines read;
// whether it read those of another <IfModule>, <IfDefine>, <IfVersion>,
// <IfFile>, <IfDirective> or <IfSection> Sifruno does not decide. Every
// other section's lines it reads where they stand.
func (w *apacheWalk) defineAt(file string, n *htaccess.Node, name string, at apacheAt) apacheAt {
	switch {
	case at.dskip:
		return at
	case name == "macro":
		at.dskip = true
		return at
	case name == "ifmodule" && len(n.Args) == 1:
		module, not := strings.CutPrefix(n.Args[0], "!")
		if loaded, why := w.ifModule(module); why == "" {
			at.dskip = loaded == not
			return at
		}
	case name == "ifmodule", name == "ifdefine", name == "ifversion", name == "iffile", name == "ifdirective", name == "ifsection":
	default:
		return at
	}
	if name == "ifdefine" && at.dflag == nil {
		at.dflag, at.dflagFile = n, file
	}
	if at.dcond == nil {
		at.dcond, at.dcondFile = n, file
	}
	return at
}

// define runs a Define or UnDefine line (name in lower case; l how Apache
// read it, nil for a line without a variable) as Apache ran it where it
// stands (apacheDefines). A line Apache refuses (a wrong number of words,
// an empty name, or a name with ":") is left out: Apache would not have
// started. An empty value is none, as Apache reads it.
func (w *apacheWalk) define(file string, n *htaccess.Node, l *apacheVarLine, name string, at apacheAt) {
	if at.dskip {
		return
	}
	args := n.Args
	unknown := make([]*apacheUnknown, len(args))
	if l != nil {
		args, unknown = l.args[1:], l.unknown[1:]
	}
	words := slices.Clone(n.Args)
	for i, a := range words {
		if a == "" {
			words[i] = `""`
		}
	}
	from := clip(n.Name+" "+strings.Join(words, " ")) + " (" + fmt.Sprintf("%s line %d", file, n.Line) + ")"
	maybe := ""
	if at.dcond != nil {
		maybe = from + " stands inside " + sectionAt(at.dcond, at.dcondFile) + ", whose condition Sifruno does not decide, so whether Apache read it is not known"
	}
	switch {
	case name == "define" && (len(args) < 1 || len(args) > 2), name == "undefine" && len(args) != 1:
		return
	case unknown[0] != nil:
		// The line may set or take away any variable.
		why := from + " sets or takes away a variable whose name takes in ${" + clip(unknown[0].name) + "}, which Sifruno did not know there"
		w.doubt(at, why+", so it may be this one", why)
		return
	case args[0] == "" || strings.Contains(args[0], ":"):
		return
	}
	// Apache's table of Define variables (apacheFinal) does not count for a
	// variable at a line before one Apache may have run for it; nor
	// anywhere for one that httpd -S prints like this line, or may have
	// run otherwise than the running Apache did.
	key := asciiLower(args[0])
	w.name(key, "Sifruno read "+from+", which sets it or takes it away, and Apache ran it after it put the value in here")
	if before, _, ok := strings.Cut(key, "="); ok && before != "" {
		w.block(before, "Sifruno read "+from+", whose name holds =, and httpd -S prints such a name as if it were a name and a value")
	}
	if at.dflag != nil {
		w.block(key, "Sifruno read "+from+" inside "+sectionAt(at.dflag, at.dflagFile)+", and "+sRunNames+", so whether that line ran as it did in the running Apache is not known")
	}
	if len(args) == 2 && unknown[1] != nil {
		w.block(key, "Sifruno read "+from+", whose value takes in ${"+clip(unknown[1].name)+"}, which Sifruno did not know there and which may come from Apache's environment, and httpd -S does not run with the running Apache's environment")
	}
	switch {
	case name == "undefine":
		w.defs.undefine(args[0], from, maybe)
	case len(args) == 1 || args[1] == "" && unknown[1] == nil:
		// Apache takes an empty value for none (TAKE12 in invoke_cmd,
		// server/config.c, passes an empty second word as none).
		w.defs.bare(args[0], from, maybe)
	case unknown[1] != nil:
		w.defs.set(args[0], apacheDefine{from: from, why: "its value, from " + from + ", takes in ${" + clip(unknown[1].name) + "}, which Sifruno did not know there"}, maybe)
	default:
		w.defs.set(args[0], apacheDefine{value: args[1], from: from}, maybe)
	}
}

// apacheVars is how Apache read each line of a virtual host that holds a
// variable (apacheSite).
type apacheVars func(n *htaccess.Node) apacheVarLine

// firstVars is how ParseApacheLoaded reads a virtual host's variables:
// none is known until ApacheMain.Inherit reads them where Apache does
// (variables).
func firstVars(n *htaccess.Node) apacheVarLine {
	return unknownLine(nodeWords(n), "Sifruno did not read Apache's configuration in the order Apache reads it (httpd -t -D DUMP_INCLUDES), so which Define lines Apache read before the line is not known")
}

// variables reads the site's virtual host again with its variables as the
// walk read them where Apache reads them (apacheWalk.record), when it
// holds one; a line the walk did not read, of a virtual host the walk did
// not read, or of an Apache that did not list its files, keeps its
// variables not known.
func (m *ApacheMain) variables(s *ApacheSite) {
	if s.node == nil || !holdsVariable(s.node) {
		return
	}
	key := vhostKey(s.File, s.Line)
	lines := m.vars[key]
	walked := m.vhosts[key] != nil
	*s = apacheSite(s.File, s.node, s.php.mods, func(n *htaccess.Node) apacheVarLine {
		words := nodeWords(n)
		why := "Sifruno did not read this line where Apache reads it, so which Define lines Apache read before it is not known"
		switch {
		case !m.listed:
			why = "Apache did not list the files it reads (httpd -t -D DUMP_INCLUDES, from Apache 2.4.23), so which Define lines it read before the line is not known"
		case !walked:
			why = "Sifruno did not read this virtual host where Apache reads it (httpd -t -D DUMP_INCLUDES), so which Define lines Apache read before the line is not known"
		}
		if l, ok := lines[n.Line]; ok && walked && m.listed && slices.Equal(l.written, words) {
			return l
		}
		return unknownLine(words, why)
	})
}
