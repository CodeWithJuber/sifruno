package sitesource

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"sifruno/internal/htaccess"
	"sifruno/internal/sitemodel"
)

// OpenLiteSpeed servers, as CyberPanel runs them (OpenLiteSpeed with
// LSPHP): the websites are the virtualhost blocks of the server's
// httpd_config.conf, each with a virtual host file of its own, and the
// listener "map" lines that give each one its names.
//
// The configuration grammar is OpenLiteSpeed's own (src/main/plainconf.cpp
// at tag v1.9.4, github.com/litespeedtech/openlitespeed): each line is
// trimmed; an empty line or one that starts with '#' is skipped ('#' later
// in a line is part of the value); a line that starts with "include" (any
// case) loads another file; "<<<MARK" after the first character starts a
// value that runs over the following lines, as written, until a line whose
// first word is MARK (any case); a line ending in one backslash is joined
// to the next. A logical line is a key, the first word, and a value, the
// rest after the spaces that follow it. "{" opens a block only as the last
// character of a line, and the words before it are the block's key and
// value ("listener SSL IPv6 {", "virtualHost Example{"); "}" closes one only
// as the first character, and what follows it on the line is read as a
// line of its own. A line of 8192 bytes or more stops OpenLiteSpeed reading
// the file there. Keys are read in any case.
//
// Paths resolve as src/main/configctx.cpp getRootPath, getAbsolute and
// expandVariable and src/util/gpath.cpp do at that tag: a path that starts
// with $VH_ROOT, $DOC_ROOT or $SERVER_ROOT is below that folder, one that
// starts with "/" is as written, any other below the server root
// (/usr/local/lsws); then $VH_NAME, $VH_DOMAIN, $VH_ROOT, $DOC_ROOT and
// $SERVER_ROOT anywhere in it are replaced, in any case.
//
// What CyberPanel writes, from its public source (github.com/usmannasir/
// cyberpanel, branch stable, read 2026-12-08; the same shapes since v2.0.3
// apart from the rewrite rules noted below):
//
//   - plogical/vhostConfs.py olsMasterMainConf, appended to httpd_config.conf
//     by plogical/vhost.py createConfigInMainVirtualHostFile:
//     "virtualHost DOMAIN { vhRoot /home/$VH_NAME; configFile
//     $SERVER_ROOT/conf/vhosts/$VH_NAME/vhost.conf; ... }". A child domain
//     (olsChildMainConf) is a virtual host of its own with the master's
//     vhRoot, its own docRoot and its own lsphp, run as the master's user.
//   - plogical/vhostConfs.py olsMasterConf and olsChildConf, written to
//     /usr/local/lsws/conf/vhosts/DOMAIN/vhost.conf by plogical/vhost.py
//     perHostVirtualConf and perHostDomainConf: docRoot
//     $VH_ROOT/public_html, vhDomain $VH_NAME, vhAliases www.$VH_NAME, an
//     "extprocessor USER" lsapi app with path
//     /usr/local/lsws/lsphpXY/bin/lsphp and extUser USER, "scripthandler {
//     add lsapi:USER php }", phpIniOverride with
//     php_admin_value open_basedir "/tmp:$VH_ROOT" when open_basedir is on,
//     "rewrite { enable 1; autoLoadHtaccess 1 }" (since v2.4 with five
//     sensitive-file RewriteRule lines in its rules), "module cache" with
//     its storagePath, and a context for /.well-known/acme-challenge served
//     from /usr/local/lsws/Example/html/.well-known/acme-challenge.
//   - plogical/domainAliasUtilities.py: a listener's map line is "map
//     VHOST NAME[, NAME...]"; a new site is mapped on every plain listener,
//     and an alias domain is added to the master's map line, so it is the
//     same virtual host.
//   - plogical/httpsListenerMapping.py: a certificate is a vhssl block
//     appended to the virtual host file, keyFile
//     /etc/letsencrypt/live/DOMAIN/privkey.pem and certFile
//     /etc/letsencrypt/live/DOMAIN/fullchain.pem, and the site is mapped on
//     the SSL listeners too.
//   - plogical/vhostConfs.py OLSPPConf: a password-protected folder is a
//     realm block and a context that names it.
//   - install/litespeed/conf/httpd_config.conf: the server's
//     "autoLoadHtaccess 1", the stock Example virtual host (vhconf.conf,
//     mapped as "map Example *"), and "include phpconfigs/phpXY.conf" lines
//     for server-level PHP, which are not read here.

// OLSConfigCommand prints OpenLiteSpeed's server configuration and every
// virtual host file in its conf/vhosts folder, CyberPanel's vhost.conf and
// OpenLiteSpeed's own vhconf.conf (dist/conf/vhosts/Example), each after a
// line "== FILE" as one line of base64: a file's own lines then cannot pass
// for another file. A file is read at most 1 MiB and a byte, so a larger
// one is seen as larger, and never through a link. It prints nothing on a
// server without OpenLiteSpeed. coreutils' head and base64 are in /usr/bin
// on both families.
const OLSConfigCommand = `for f in /usr/local/lsws/conf/httpd_config.conf /usr/local/lsws/conf/vhosts/*/vhost.conf /usr/local/lsws/conf/vhosts/*/vhconf.conf; do [ -f "$f" ] && [ ! -L "$f" ] || continue; printf '== %s\n' "$f"; /usr/bin/head -c 1048577 -- "$f" | /usr/bin/base64 -w 0; printf '\n'; done; exit 0`

// Bounds of what OLSConfigCommand's answer may hold. The broker reads at
// most MaxOLSAnswer bytes and one more, so a larger answer is seen as
// larger.
const (
	MaxOLSAnswer = 16 << 20
	// MaxOLSVhosts bounds the virtual hosts read from one server.
	MaxOLSVhosts = MaxServerSites
	maxOLSFiles  = 2*MaxServerSites + 1
	// OpenLiteSpeed stops reading a file at a line of 8192 bytes or more,
	// its newline counted (plainconf.cpp MAX_LINE_LENGTH).
	maxOLSLine       = 8192
	maxOLSValue      = 64 << 10
	maxOLSDepth      = 8
	maxOLSDirectives = 20000
	maxOLSNames      = 128
	maxOLSItems      = 64
	maxOLSPath       = 4096
	olsServerRoot    = "/usr/local/lsws"
	olsServerConfig  = olsServerRoot + "/conf/httpd_config.conf"
)

// OLSSite is one virtual host of an OpenLiteSpeed server: its name, the
// virtualhost block that defines it (File and Line), the file its settings
// are read from (Config: its configFile, or httpd_config.conf when the
// block holds them), the names the listeners answer for it (Names, the
// virtual host's own domain first), its document root, the user its PHP
// runs as, and the lines that do not move.
type OLSSite struct {
	Name   string
	File   string
	Line   int
	Config string
	Names  []string
	Root   string
	User   string
	// PHPHandler is the script handler that runs .php files, as written
	// with $VH_NAME replaced ("lsapi:examp1234"); PHPPath the program its
	// external app starts; PHPVersion "X.Y" when that path names it
	// (/usr/local/lsws/lsphp81/bin/lsphp is 8.1).
	PHPHandler string
	PHPPath    string
	PHPVersion string
	// UserINI says the PHP program's environment sets
	// LSPHP_ENABLE_USER_INI to on (an "env LSPHP_ENABLE_USER_INI=on" line
	// of its external app), without which LSPHP does not read a website's
	// .user.ini (php-src sapi/litespeed/lsapi_main.c). CyberPanel's apps
	// set only LSAPI_CHILDREN (plogical/vhostConfs.py).
	UserINI bool
	// PHP holds the virtual host's phpIniOverride lines in the order they
	// stand: Directive in lower case, Name the first word of the value as
	// written, Value the rest with $VH_ROOT, $DOC_ROOT, $SERVER_ROOT,
	// $VH_NAME and $VH_DOMAIN replaced, as OpenLiteSpeed replaces them
	// before it reads the line (htaccess.OLSPHPSettings reads the rest). Clipped says there were more than
	// MaxPoolPHPLines of them, and PHP is not all they set. OpenLiteSpeed
	// applies them as src/http/httpcontext.cpp configPhpConfig and
	// src/http/phpconfig.cpp PHPConfig::parse do at v1.9.4: first every
	// php_value line, then every php_flag, php_admin_value and
	// php_admin_flag line, each in file order, and a later line for the
	// same name (any case) takes the place of the earlier one, so the last
	// line of the last kind wins (PHP-FPM keeps the first, FPMPoolSettings).
	// $VH_ROOT, $DOC_ROOT, $SERVER_ROOT, $VH_NAME and $VH_DOMAIN in a value
	// are replaced first; the name ends at the first space, tab or '='; one
	// pair of double quotes around the value is dropped; a flag is on only
	// for On (any case) or 1, anything else is off; php_admin lines are
	// system level (PHP_CONF_SYSTEM), the others per directory. lsphp gets
	// them with each request (PHPConfig::buildLsapiEnv).
	PHP        []htaccess.PoolLine
	PHPClipped bool
	TLS        *TLSFiles
	// Htaccess says OpenLiteSpeed acted on the rewrite rules of the
	// website's .htaccess files: rewrite on and autoLoadHtaccess on, in the
	// virtual host or, for autoLoadHtaccess, the server.
	Htaccess bool
	Refused  []sitemodel.Item
	Notes    []sitemodel.Item
}

// olsNode is one logical line of a configuration file: a key (lower case),
// the key as written, its value, the line it starts on, and its lines when
// it opens a block.
type olsNode struct {
	Key      string
	Name     string
	Value    string
	Line     int
	Block    bool
	Children []*olsNode
}

func (n *olsNode) child(key string) *olsNode {
	for _, c := range n.Children {
		if c.Key == key {
			return c
		}
	}
	return nil
}

func (n *olsNode) value(key string) (string, bool) {
	if c := n.child(key); c != nil {
		return c.Value, true
	}
	return "", false
}

var (
	// olsVhostFile is a virtual host file OLSConfigCommand prints: one
	// folder of plain characters below conf/vhosts.
	olsVhostFile = regexp.MustCompile(`^/usr/local/lsws/conf/vhosts/[A-Za-z0-9._@+-]+/(vhost|vhconf)\.conf$`)
	// olsLSPHPPath is where LiteSpeed's packages install each PHP version
	// (docs.openlitespeed.org/config/php/, lsphp83 at
	// /usr/local/lsws/lsphp83/bin/lsphp), and where CyberPanel points its
	// external apps.
	olsLSPHPPath = regexp.MustCompile(`^/usr/local/lsws/lsphp([5-8])([0-9])/bin/lsphp$`)
	// olsWord is a key safe to show as it is.
	olsWord = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_:]{0,63}$`)
	// olsCyberPanelDenyRules are the rewrite rules CyberPanel puts in every
	// virtual host since v2.4 (plogical/vhostConfs.py
	// olsSensitiveFileDenyRules), white space made single spaces. Each
	// answers 403 for files Sifruno's own vhost rules refuse too
	// (internal/olsweb denyRules: .ht*, .git, .env, .user.ini), so they are
	// not carried and nothing is lost.
	olsCyberPanelDenyRules = map[string]bool{
		`RewriteRule (^|/)\.env - [F,L]`:            true,
		`RewriteRule (^|/)\.git(/|$) - [F,L]`:       true,
		`RewriteRule (^|/)\.htpasswd$ - [F,L]`:      true,
		`RewriteRule (^|/)\.user\.ini$ - [F,L]`:     true,
		`RewriteRule (^|/)\.htaccess$ - [F,L]`:      true,
		`# BEGIN CyberPanel sensitive-file denials`: true,
		`# END CyberPanel sensitive-file denials`:   true,
	}
	// olsDeniedPHPSuffixes are the PHP suffixes other than .php that
	// Sifruno's vhost refuses with 403 (internal/olsweb denyRules), so a
	// file there is never sent with its source.
	olsDeniedPHPSuffixes = regexp.MustCompile(`^(phtml|pht|phar|phps|php[0-9]+)$`)
	// olsVhostKeys are what a virtualhost block in httpd_config.conf sets
	// (src/http/httpvhost.cpp configVHost and dist/conf/httpd_config.conf.in):
	// where its files and settings are, and how its scripts run.
	olsVhostKeys = map[string]bool{
		"vhroot": true, "configfile": true, "allowsymbollink": true, "enablescript": true, "restrained": true,
		"setuidmode": true, "chrootmode": true, "chrootpath": true, "user": true, "group": true,
		"maxkeepalivereq": true, "smartkeepalive": true, "note": true, "listeners": true,
	}
	// olsHarmless are lines of a virtual host's settings that set what
	// Sifruno sets itself or only change logging, compression or limits;
	// with a text, what moves differently. Every other line is refused or
	// read by name below.
	olsHarmless = map[string]string{
		"docroot": "", "vhdomain": "", "vhaliases": "", "adminemails": "", "enablegzip": "", "enablebr": "",
		"enableipgeo": "", "cgroups": "", "namespace": "", "errorlog": "", "accesslog": "", "realm": "",
		"expires":          "Cache lifetimes for files (expires) are not carried; this server's defaults apply.",
		"errorpage":        "Custom error pages (errorPage) are not carried; set them in the site's files if needed.",
		"customerrorpages": "Custom error pages are not carried; set them in the site's files if needed.",
		"awstats":          "Visitor statistics (awstats) are not carried.",
		"lsrecaptcha":      "The reCAPTCHA check on visitors (lsrecaptcha) is not carried.",
	}
)

// ParseOLS reads OLSConfigCommand's answer: the virtual hosts of
// httpd_config.conf, in the order they stand, and then the members of its
// virtual host templates. A server without OpenLiteSpeed gives none. An
// answer over MaxOLSAnswer, more than MaxOLSVhosts virtual hosts or a
// httpd_config.conf that cannot be read is an error; a virtual host file
// that cannot be read refuses its site only.
func ParseOLS(out []byte) ([]OLSSite, error) {
	if len(out) > MaxOLSAnswer {
		return nil, &ParseError{File: "OpenLiteSpeed", Reason: "the answer is larger than 16 MiB"}
	}
	files, err := olsFiles(out)
	if err != nil {
		return nil, err
	}
	data, ok := files[olsServerConfig]
	if !ok {
		return nil, nil
	}
	conf, err := parseOLSConf(olsServerConfig, data)
	if err != nil {
		return nil, err
	}
	srv := readOLSServer(conf)
	if len(srv.vhosts)+len(srv.members) > MaxOLSVhosts {
		return nil, &ParseError{File: olsServerConfig, Reason: "the server has more than " + strconv.Itoa(MaxOLSVhosts) + " virtual hosts"}
	}
	var sites []OLSSite
	for _, vh := range srv.vhosts {
		sites = append(sites, srv.site(vh, files))
	}
	for _, m := range srv.members {
		sites = append(sites, srv.member(m))
	}
	return sites, nil
}

// olsFiles splits the answer into its files. Base64 holds no space, so a
// line that starts with "== " always names a file; a name the command does
// not print, or a content line that is not base64, is skipped.
func olsFiles(out []byte) (map[string][]byte, error) {
	files := map[string][]byte{}
	lines := strings.Split(string(out), "\n")
	for i := 0; i < len(lines); i++ {
		name, ok := strings.CutPrefix(strings.TrimRight(lines[i], "\r"), "== ")
		if !ok || i+1 == len(lines) || (name != olsServerConfig && !(olsVhostFile.MatchString(name) && cleanPath(name))) {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(strings.TrimRight(lines[i+1], "\r"))
		if err != nil {
			continue
		}
		i++
		if _, seen := files[name]; seen {
			continue
		}
		if len(files) == maxOLSFiles {
			return nil, &ParseError{File: "OpenLiteSpeed", Reason: "the server has more than " + strconv.Itoa(maxOLSFiles) + " configuration files"}
		}
		files[name] = data
	}
	return files, nil
}

// parseOLSConf reads one configuration file as plainconf.cpp does (see the
// top of this file). It refuses what OpenLiteSpeed reports an error for
// and reads differently from how it looks: a file over 1 MiB, one that is
// not UTF-8 text or holds a NUL, a line of 8192 bytes or more, a value
// over several lines longer than 64 KiB, a "}" that closes no block, a
// "{" with no key, a block left open or a "<<<" value left unended at the
// end, nesting deeper than 8 and more than 20000 lines. A block whose key
// OpenLiteSpeed does not know is read as a block here; the virtual host
// that holds one is refused for it.
func parseOLSConf(file string, data []byte) (*olsNode, error) {
	fail := func(line int, reason string) error { return &ParseError{File: file, Line: line, Reason: reason} }
	if len(data) > MaxConfigBytes {
		return nil, fail(0, "the file is larger than 1 MiB")
	}
	if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return nil, fail(1, "the file is not plain text")
	}
	root := &olsNode{Block: true}
	stack := []*olsNode{root}
	count := 0
	// parseLine reads one logical line (plainconf::parseLine).
	parseLine := func(s string, line int) error {
		for strings.HasPrefix(s, "}") {
			if len(stack) == 1 {
				return fail(line, "a } closes no block")
			}
			stack = stack[:len(stack)-1]
			s = strings.TrimLeft(s[1:], " \t")
		}
		if s == "" {
			return nil
		}
		if count++; count > maxOLSDirectives {
			return fail(line, "the file has more than "+strconv.Itoa(maxOLSDirectives)+" lines of settings")
		}
		// The key ends at the first space or tab; the value starts after
		// the spaces and tabs that follow it.
		key, value := s, ""
		if i := strings.IndexAny(s, " \t"); i >= 0 {
			key, value = s[:i], strings.TrimLeft(s[i:], " \t")
		}
		cur := stack[len(stack)-1]
		if strings.HasSuffix(s, "{") {
			if value == "" {
				key = strings.TrimSuffix(key, "{")
			} else {
				value = strings.TrimRight(strings.TrimSuffix(value, "{"), " \t\r\n")
			}
			if key == "" {
				return fail(line, "a { opens a block with no name")
			}
			if len(stack) > maxOLSDepth {
				return fail(line, "blocks nest deeper than "+strconv.Itoa(maxOLSDepth))
			}
			n := &olsNode{Key: strings.ToLower(key), Name: key, Value: value, Line: line, Block: true}
			cur.Children = append(cur.Children, n)
			stack = append(stack, n)
			return nil
		}
		cur.Children = append(cur.Children, &olsNode{Key: strings.ToLower(key), Name: key, Value: value, Line: line})
		return nil
	}
	// A value over several lines, joined by a "\" at the end of a line
	// or between "<<<" and its end mark, may hold 64 KiB (plainconf.cpp
	// appendBuf ABSOLUTE_MAX); past that OpenLiteSpeed stops reading the
	// file.
	var buf strings.Builder
	grow := func(s string, line int) error {
		if buf.Len()+len(s) > maxOLSValue {
			return fail(line, "a value over several lines is longer than 64 KiB, and OpenLiteSpeed stops reading the file there")
		}
		buf.WriteString(s)
		return nil
	}
	start, sign, signLine := 0, "", 0
	text := string(data)
	for n := 1; text != ""; n++ {
		raw := text
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			raw, text = text[:i+1], text[i+1:]
		} else {
			text = ""
		}
		if len(raw) >= maxOLSLine {
			return nil, fail(n, "the line is 8192 bytes or longer, and OpenLiteSpeed stops reading the file there")
		}
		if sign != "" {
			if strings.EqualFold(olsFirstWord(raw), sign) {
				sign = ""
				if err := parseLine(strings.TrimRight(buf.String(), " \t\r\n"), start); err != nil {
					return nil, err
				}
				buf.Reset()
			} else if err := grow(raw, n); err != nil {
				return nil, err
			}
			continue
		}
		p := strings.Trim(raw, " \t\r\n")
		if p == "" || p[0] == '#' || strings.Trim(p, "# \t\r\n\\") == "" {
			continue
		}
		if len(p) >= 7 && strings.EqualFold(p[:7], "include") {
			if count++; count > maxOLSDirectives {
				return nil, fail(n, "the file has more than "+strconv.Itoa(maxOLSDirectives)+" lines of settings")
			}
			cur := stack[len(stack)-1]
			cur.Children = append(cur.Children, &olsNode{Key: "include", Name: "include", Value: strings.TrimLeft(p[7:], " \t"), Line: n})
			continue
		}
		if buf.Len() == 0 {
			start = n
		}
		if i := strings.Index(p, "<<<"); i > 0 && i+3 < len(p) {
			if sign = p[i+3:]; len(sign) > 127 {
				return nil, fail(n, "the end mark of a <<< value is longer than 127 bytes")
			}
			signLine = n
			if err := grow(p[:i], n); err != nil {
				return nil, err
			}
			continue
		}
		if strings.HasSuffix(p, `\`) && !strings.HasSuffix(p, `\\`) {
			if err := grow(p[:len(p)-1], n); err != nil {
				return nil, err
			}
			continue
		}
		if err := grow(p, n); err != nil {
			return nil, err
		}
		if err := parseLine(buf.String(), start); err != nil {
			return nil, err
		}
		buf.Reset()
	}
	if sign != "" {
		return nil, fail(signLine, "the value that starts here with <<< never ends")
	}
	if len(stack) > 1 {
		return nil, fail(stack[len(stack)-1].Line, "the block that starts here is never closed")
	}
	return root, nil
}

// olsFirstWord is a line's first word, as plainconf::getStrNoSpace reads
// it to find the end of a "<<<" value.
func olsFirstWord(s string) string {
	s = strings.TrimLeft(s, " \t")
	if i := strings.IndexAny(s, " \t\r\n"); i >= 0 {
		s = s[:i]
	}
	return s
}

// olsServer is what httpd_config.conf says about the virtual hosts.
type olsServer struct {
	// autoLoad is the server's autoLoadHtaccess, the default of a virtual
	// host's rewrite block (src/main/httpserver.cpp: 0 when not set).
	autoLoad bool
	apps     map[string]*olsNode
	handler  *olsNode
	vhosts   []*olsNode
	defined  map[string]bool
	maps     map[string][]olsMap
	members  []olsMember
}

// olsMap is one listener's map line for a virtual host.
type olsMap struct {
	names []string
	line  int
}

// olsMember is one member of a virtual host template.
type olsMember struct {
	node     *olsNode
	template string
	listens  bool
}

func readOLSServer(conf *olsNode) *olsServer {
	srv := &olsServer{apps: map[string]*olsNode{}, defined: map[string]bool{}, maps: map[string][]olsMap{}}
	var templates []*olsNode
	for _, n := range conf.Children {
		switch {
		case n.Key == "autoloadhtaccess":
			srv.autoLoad = strings.TrimSpace(n.Value) == "1"
		case n.Key == "virtualhost" && n.Block && n.Value != "":
			// A second virtual host of the same name is not added
			// (src/main/httpserver.cpp addVHost).
			if !srv.defined[n.Value] {
				srv.defined[n.Value] = true
				srv.vhosts = append(srv.vhosts, n)
			}
		case n.Key == "listener" && n.Block:
			for _, m := range n.Children {
				if m.Key != "map" {
					continue
				}
				// The virtual host's name ends at the first space, or the
				// first tab without one (httpserver.cpp addVirtualHostMapping).
				vhost, domains, ok := strings.Cut(m.Value, " ")
				if !ok {
					vhost, domains, ok = strings.Cut(m.Value, "\t")
				}
				if ok && len(vhost) < 256 {
					srv.maps[vhost] = append(srv.maps[vhost], olsMap{names: strings.Split(domains, ","), line: m.Line})
				}
			}
		case n.Key == "extprocessor" && n.Block:
			if _, seen := srv.apps[n.Value]; !seen {
				srv.apps[n.Value] = n
			}
		case n.Key == "scripthandler" && n.Block && srv.handler == nil:
			srv.handler = n
		case n.Key == "vhtemplate" && n.Block:
			templates = append(templates, n)
		}
	}
	// A template's member that names an existing virtual host is skipped
	// (httpserver.cpp configVHTemplateToListenerMap).
	for _, t := range templates {
		_, listens := t.value("listeners")
		for _, m := range t.Children {
			name, _, _ := strings.Cut(strings.TrimSpace(m.Value), " ")
			if m.Key != "member" || name == "" || srv.defined[name] {
				continue
			}
			srv.defined[name] = true
			srv.members = append(srv.members, olsMember{node: m, template: t.Value, listens: listens})
		}
	}
	return srv
}

// olsVars are what a path's variables stand for in one virtual host; the
// roots end with "/".
type olsVars struct {
	vhName, vhDomain, vhRoot, docRoot string
}

// olsVar is one variable a value may name; a root takes the "/" after it.
type olsVar struct {
	name, value string
	root        bool
}

// path resolves a path value (see the top of this file), dir for a folder,
// to a clean absolute path. It is "" for a path OpenLiteSpeed fails to
// resolve (a root variable not set yet, another variable first, ".."
// above the top) and for one that climbs above "/" once its variables are
// replaced.
func (v olsVars) path(p string, dir bool) string {
	p = strings.TrimLeft(p, " \t")
	if p == "" {
		return ""
	}
	root, rest, named := olsServerRoot+"/", p, false
	for _, r := range []olsVar{{"$VH_ROOT", v.vhRoot, true}, {"$DOC_ROOT", v.docRoot, true}, {"$SERVER_ROOT", olsServerRoot + "/", true}} {
		if len(p) >= len(r.name) && strings.EqualFold(p[:len(r.name)], r.name) {
			if r.value == "" {
				return ""
			}
			root, rest, named = r.value, strings.TrimPrefix(p[len(r.name):], "/"), true
			break
		}
	}
	switch {
	case named:
	case p[0] == '/':
		root = ""
	case p[0] == '$':
		return ""
	}
	full := root + rest
	if dir && !strings.HasSuffix(full, "/") {
		full += "/"
	}
	full, ok := olsClean(full)
	if !ok {
		return ""
	}
	// OpenLiteSpeed replaces the variables after cleaning the path, so a
	// virtual host named "../x" leaves ".." in it for the system to follow;
	// cleaning it again gives the folder that is meant, and none above "/".
	if full = v.expand(full, true); len(full) > maxOLSPath {
		return ""
	}
	if full, ok = olsClean(full); !ok {
		return ""
	}
	return full
}

// olsClean drops empty and "." parts and takes ".." back a folder, as
// GPath::clean does; ".." above the top fails.
func olsClean(p string) (string, bool) {
	parts := strings.Split(p, "/")
	var out []string
	for i, part := range parts {
		switch {
		case part == "." || part == "" && i > 0 && i < len(parts)-1:
		case part == "..":
			if len(out) <= 1 {
				return "", false
			}
			out = out[:len(out)-1]
		default:
			out = append(out, part)
		}
	}
	return strings.Join(out, "/"), true
}

// expand replaces the variables of a value; all adds the roots, which
// paths and PHP values take (ConfigCtx::expandVariable). A root followed
// by "/" takes that "/" in place of its own.
func (v olsVars) expand(s string, all bool) string {
	vars := []olsVar{{"$VH_NAME", v.vhName, false}, {"$VH_DOMAIN", v.vhDomain, false}}
	if all {
		vars = append(vars, olsVar{"$VH_ROOT", v.vhRoot, true}, olsVar{"$DOC_ROOT", v.docRoot, true}, olsVar{"$SERVER_ROOT", olsServerRoot + "/", true})
	}
	var b strings.Builder
	for i := 0; i < len(s) && b.Len() <= maxOLSPath; {
		if s[i] != '$' {
			b.WriteByte(s[i])
			i++
			continue
		}
		matched := false
		for _, x := range vars {
			if len(s)-i >= len(x.name) && strings.EqualFold(s[i:i+len(x.name)], x.name) {
				b.WriteString(x.value)
				i += len(x.name)
				if x.root && i < len(s) && s[i] == '/' {
					i++
				}
				matched = true
				break
			}
		}
		if !matched {
			b.WriteByte('$')
			i++
		}
	}
	return b.String()
}

// olsHost is a name as a listener keys it (src/http/vhostmap.cpp
// mapDomainList): lower case, without a port, without one leading "www.".
// OpenLiteSpeed answers www.NAME for a mapped NAME too (src/http/httpreq.cpp
// matchVHost), so both are the site's names.
func olsHost(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) > 255 {
		s = s[:255]
	}
	if strings.HasPrefix(s, "[") {
		if i := strings.IndexByte(s, ']'); i >= 0 {
			s = s[:i+1]
		}
	} else if i := strings.IndexByte(s, ':'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimPrefix(s, "www.")
}

// olsReader gathers one site's items, bounded, for one file.
type olsReader struct {
	s    *OLSSite
	file string
}

func (r *olsReader) at(line int) string { return fmt.Sprintf("%s line %d", r.file, line) }

func olsAddItem(list []sitemodel.Item, item sitemodel.Item) []sitemodel.Item {
	switch {
	case len(list) < maxOLSItems-1:
		return append(list, item)
	case len(list) == maxOLSItems-1:
		return append(list, sitemodel.Item{Part: item.Part, Text: "The virtual host has more lines like this than this list shows.", Where: item.Where})
	}
	return list
}

func (r *olsReader) refuse(line int, text string) {
	r.s.Refused = olsAddItem(r.s.Refused, sitemodel.Item{Part: "rule", Text: text, Where: r.at(line)})
}

func (r *olsReader) note(part string, line int, text string) {
	r.s.Notes = olsAddItem(r.s.Notes, sitemodel.Item{Part: part, Text: text, Where: r.at(line)})
}

// olsLabel is a line's key as it is shown: a plain word, or "This line" for
// anything else, so a file that is not configuration shows none of itself.
func olsLabel(n *olsNode) string {
	if olsWord.MatchString(n.Name) {
		return n.Name
	}
	return "This line"
}

// site reads one virtualhost block and the file it names.
func (srv *olsServer) site(vh *olsNode, files map[string][]byte) OLSSite {
	s := OLSSite{Name: vh.Value, File: olsServerConfig, Line: vh.Line, Config: olsServerConfig}
	server := &olsReader{s: &s, file: olsServerConfig}
	v := olsVars{vhName: vh.Value, vhDomain: vh.Value}
	configFile, user, listeners := "", "", false
	for _, n := range vh.Children {
		switch n.Key {
		case "vhroot":
			if v.vhRoot == "" {
				v.vhRoot = v.path(n.Value, true)
			}
		case "configfile":
			if configFile == "" {
				configFile = n.Value
			}
		case "user":
			if user == "" {
				user = strings.TrimSpace(n.Value)
			}
		case "listeners":
			listeners = true
		case "enablescript":
			if strings.TrimSpace(n.Value) == "0" {
				server.refuse(n.Line, "enableScript 0: the old server ran no PHP for this website, and this server would run its .php files. Sifruno does not move a website whose scripts were off.")
			}
		}
	}
	conf := vh
	if configFile != "" {
		path := v.path(configFile, false)
		data, ok := files[path]
		if !ok {
			shown := path
			if shown == "" {
				shown = configFile
			}
			server.refuse(vh.Line, "The virtual host's settings are in "+clip(shown)+", which is not a file Sifruno reads (/usr/local/lsws/conf/vhosts/NAME/vhost.conf or vhconf.conf), so what the website does is not known.")
			srv.names(&s, server, v, nil, listeners)
			return s
		}
		s.Config = path
		parsed, err := parseOLSConf(path, data)
		var pe *ParseError
		if errors.As(err, &pe) {
			(&olsReader{s: &s, file: path}).refuse(pe.Line, "Sifruno cannot read the virtual host's file: "+pe.Reason+".")
			srv.names(&s, server, v, nil, listeners)
			return s
		}
		conf = parsed
	}
	r := &olsReader{s: &s, file: s.Config}
	// The names and the root first: later paths name them ($DOC_ROOT).
	// OpenLiteSpeed reads the first of each (XmlNode getChildValue).
	if d, _ := conf.value("vhdomain"); strings.TrimSpace(d) != "" {
		v.vhDomain = v.expand(strings.TrimSpace(d), false)
	}
	if d, ok := conf.value("docroot"); ok {
		if v.docRoot = v.path(d, true); len(v.docRoot) > 1 {
			s.Root = strings.TrimRight(v.docRoot, "/")
		}
	}
	own := []string{v.vhDomain}
	if a, ok := conf.value("vhaliases"); ok {
		own = append(own, strings.Split(v.expand(a, false), ",")...)
	}
	srv.names(&s, server, v, own, listeners)
	var vhssl, rewrite, handler, phpIni *olsNode
	apps := map[string]*olsNode{}
	first := func(n **olsNode, c *olsNode) {
		if *n == nil {
			*n = c
		}
	}
	for _, n := range conf.Children {
		if conf == vh && olsVhostKeys[n.Key] {
			continue
		}
		switch n.Key {
		case "vhssl":
			first(&vhssl, n)
		case "rewrite":
			first(&rewrite, n)
		case "scripthandler":
			first(&handler, n)
		case "phpinioverride":
			first(&phpIni, n)
		case "extprocessor":
			if _, seen := apps[n.Value]; !seen {
				apps[n.Value] = n
			}
		case "context":
			r.context(n, v)
		case "module":
			if !strings.EqualFold(strings.TrimSpace(n.Value), "cache") {
				r.refuse(n.Line, "module "+clip(n.Value)+": Sifruno does not convert this module's settings in a virtual host.")
			}
		case "index":
			if a, _ := n.value("autoindex"); strings.TrimSpace(a) == "1" {
				r.note("rule", n.Line, "Folder listings (autoIndex) are not carried: this server does not list folders.")
			}
		case "accesscontrol":
			if !olsOpenAccess(n) {
				r.refuse(n.Line, "accessControl: the virtual host allows or denies visitors by address. This is not converted, so the website would open to everyone.")
			}
		case "hotlinkctrl":
			if e, _ := n.value("enablehotlinkctrl"); strings.TrimSpace(e) == "1" {
				r.refuse(n.Line, "hotlinkCtrl: the virtual host refuses its files to other websites' pages. This is not converted, so they would be served to everyone.")
			}
		case "include":
			r.refuse(n.Line, "include: the virtual host reads more settings from "+clip(n.Value)+", which Sifruno does not read, so what the website does is not known.")
		default:
			text, ok := olsHarmless[n.Key]
			switch {
			case ok && text != "":
				r.note("rule", n.Line, text)
			case ok, strings.HasPrefix(n.Key, "cache::"):
			default:
				r.refuse(n.Line, olsLabel(n)+": Sifruno does not know this line of an OpenLiteSpeed virtual host, so it cannot tell what it changes.")
			}
		}
	}
	if phpIni != nil {
		r.phpLines(phpIni, v)
	}
	if vhssl != nil {
		r.tls(vhssl, v)
	}
	r.rewrite(rewrite, srv.autoLoad)
	r.php(srv, handler, apps, v, user)
	return s
}

// names sets the site's names: those the listeners' map lines give it,
// and vhDomain and vhAliases (own) when the virtual host names its
// listeners itself (src/http/httpvhost.cpp configListenerMappings).
// Otherwise OpenLiteSpeed reads vhDomain and vhAliases for statistics
// only, so a name in them that no listener maps was not answered; a note
// lists those, and one says so when no name of its own answered for it.
// At most maxOLSNames names are read, each with its www name.
func (srv *olsServer) names(s *OLSSite, server *olsReader, v olsVars, own []string, listeners bool) {
	var mapped []string
	seen := map[string]bool{}
	add := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			mapped = append(mapped, name)
		}
	}
	catchAll, catchLine := false, 0
	for _, m := range srv.maps[s.Name] {
		for _, d := range m.names {
			if h := olsHost(d); h == "*" && !catchAll {
				catchAll, catchLine = true, m.line
			} else if h != "*" {
				add(h)
			}
		}
	}
	if listeners {
		for _, d := range own {
			if h := olsHost(d); h != "*" {
				add(h)
			}
		}
	}
	var unanswered []string
	for _, d := range own {
		if h := olsHost(d); h != "" && h != "*" && !seen[h] && !slices.Contains(unanswered, h) && len(unanswered) < maxOLSNames {
			unanswered = append(unanswered, h)
		}
	}
	switch {
	case len(mapped) == 0 && catchAll:
		server.note("domain", catchLine, "A listener sent every name no other website answers to this virtual host (map *), and no name of its own, so Sifruno cannot tell which domain the website is.")
	case len(mapped) == 0:
		server.note("domain", s.Line, "No listener maps a name to this virtual host, so the old server did not answer for it.")
	case catchAll:
		server.note("domain", catchLine, "A listener sent every name no other website answers to this virtual host (map *); here the website answers its own names only.")
	}
	if len(mapped) > 0 && len(unanswered) > 0 {
		server.note("domain", s.Line, "vhDomain or vhAliases name "+clip(strings.Join(unanswered, ", "))+", but no listener maps them to this virtual host, so the old server did not answer for them; they are not added here.")
	}
	// The virtual host's own domain first.
	if i := slices.Index(mapped, olsHost(v.vhDomain)); i > 0 {
		mapped = append(append([]string{mapped[i]}, mapped[:i]...), mapped[i+1:]...)
	}
	if len(mapped) > maxOLSNames {
		server.note("domain", s.Line, "The listeners map more names to this virtual host than Sifruno reads ("+strconv.Itoa(maxOLSNames)+"); the others are not added.")
		mapped = mapped[:maxOLSNames]
	}
	for _, h := range mapped {
		s.Names = append(s.Names, h)
		if net.ParseIP(strings.Trim(h, "[]")) == nil && !strings.Contains(h, "*") {
			s.Names = append(s.Names, "www."+h)
		}
	}
}

// member is a template member (src/main/httpserver.cpp
// configVHTemplateToListenerMap): the template's listeners answer its
// vhDomain (its name when not set) and vhAliases. It is refused, as its
// settings are in the template's file.
func (srv *olsServer) member(m olsMember) OLSSite {
	name, _, _ := strings.Cut(strings.TrimSpace(m.node.Value), " ")
	s := OLSSite{Name: name, File: olsServerConfig, Line: m.node.Line, Config: olsServerConfig}
	r := &olsReader{s: &s, file: olsServerConfig}
	v := olsVars{vhName: name, vhDomain: name}
	if d, _ := m.node.value("vhdomain"); strings.TrimSpace(d) != "" {
		v.vhDomain = v.expand(strings.TrimSpace(d), false)
	}
	own := []string{v.vhDomain}
	if a, ok := m.node.value("vhaliases"); ok {
		own = append(own, strings.Split(v.expand(a, false), ",")...)
	}
	srv.names(&s, r, v, own, m.listens)
	r.refuse(m.node.Line, "The website is made from the virtual host template "+clip(m.template)+", whose file Sifruno does not read, so its folder and settings are not known.")
	return s
}

// olsOpenAccess reports an accessControl block that lets everyone in:
// allow ALL or *, and an empty deny (dist/conf/vhosts/Example/vhconf.conf).
func olsOpenAccess(n *olsNode) bool {
	all := false
	for _, c := range n.Children {
		v := strings.TrimSpace(c.Value)
		switch c.Key {
		case "allow":
			all = all || strings.EqualFold(v, "ALL") || v == "*"
		case "deny":
			if v != "" {
				return false
			}
		default:
			return false
		}
	}
	return all
}

// phpLines takes the php_value, php_flag, php_admin_value and
// php_admin_flag lines of the phpIniOverride block (OpenLiteSpeed reads
// the first block only, and logs any other line in it as not supported):
// the name up to the first space, tab or '=', as PHPConfig::parse splits
// it, and the rest with the virtual host's variables replaced
// (configPhpConfig expands them first).
func (r *olsReader) phpLines(n *olsNode, v olsVars) {
	for _, c := range n.Children {
		switch c.Key {
		case "php_value", "php_flag", "php_admin_value", "php_admin_flag":
		default:
			continue
		}
		name, value := c.Value, ""
		if i := strings.IndexAny(c.Value, " \t="); i >= 0 {
			name, value = c.Value[:i], strings.Trim(c.Value[i+1:], " \t")
		}
		if name == "" || len(name) > 128 {
			continue
		}
		if len(r.s.PHP) == MaxPoolPHPLines {
			r.s.PHPClipped = true
			continue
		}
		r.s.PHP = append(r.s.PHP, htaccess.PoolLine{Line: c.Line, Directive: c.Key, Name: name, Value: v.expand(value, true)})
	}
}

// context refuses a context block, other than the one CyberPanel puts in
// every virtual host for Let's Encrypt, naming what it does to its path
// (src/http/httpvhost.cpp configContext: a context without a type is
// static; allowBrowse 0 closes it). A location is another folder when it
// is not where the path is below the document root anyway.
func (r *olsReader) context(n *olsNode, v olsVars) {
	if olsCyberPanelChallenge(n) {
		return
	}
	t, _ := n.value("type")
	t = strings.ToLower(strings.TrimSpace(t))
	allow, _ := n.value("allowbrowse")
	_, realm := n.value("realm")
	_, required := n.value("required")
	_, auth := n.value("authname")
	_, handler := n.value("handler")
	loc, location := n.value("location")
	uri := strings.TrimSpace(n.Value)
	if location && strings.HasPrefix(uri, "/") && v.docRoot != "" {
		at := strings.TrimRight(v.path(loc, true), "/")
		location = at == "" || at != strings.TrimRight(v.docRoot+strings.TrimLeft(uri, "/"), "/")
	}
	acl := n.child("accesscontrol")
	why := "sets this path up its own way"
	switch {
	case realm || required || auth:
		why = "asks visitors for a password for this path"
	case acl != nil && !olsOpenAccess(acl):
		why = "allows or denies visitors by address for this path"
	case strings.TrimSpace(allow) == "0":
		why = "closes this path to visitors"
	case t == "redirect":
		why = "redirects this path"
	case t != "" && t != "null" && t != "static" || handler:
		why = "hands this path to another program"
	case location:
		why = "serves this path from another folder"
	case n.child("rewrite") != nil:
		why = "has rewrite settings of its own for this path"
	}
	r.refuse(n.Line, "context "+clip(n.Value)+": the virtual host "+why+". Sifruno does not convert OpenLiteSpeed contexts, so the path would answer differently here.")
}

// olsCyberPanelChallenge reports CyberPanel's context for Let's Encrypt
// (plogical/vhostConfs.py): /.well-known/acme-challenge served from
// /usr/local/lsws/Example/html/.well-known/acme-challenge, without rewrite
// rules or PHP settings. Sifruno's vhost serves its own challenge folder at
// that path, so nothing is lost.
func olsCyberPanelChallenge(n *olsNode) bool {
	if strings.TrimRight(strings.TrimSpace(n.Value), "/") != "/.well-known/acme-challenge" {
		return false
	}
	for _, c := range n.Children {
		v := strings.TrimSpace(c.Value)
		switch c.Key {
		case "location":
			if strings.TrimRight(v, "/") != "/usr/local/lsws/Example/html/.well-known/acme-challenge" {
				return false
			}
		case "allowbrowse":
			if v != "1" {
				return false
			}
		case "adddefaultcharset":
			if !strings.EqualFold(v, "off") {
				return false
			}
		case "rewrite":
			for _, e := range c.Children {
				if e.Key != "enable" || strings.TrimSpace(e.Value) != "0" {
					return false
				}
			}
		case "phpinioverride":
			if len(c.Children) > 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// tls reads the vhssl block's certificate and key, which CyberPanel keeps
// in /etc/letsencrypt/live/DOMAIN (plogical/httpsListenerMapping.py).
func (r *olsReader) tls(n *olsNode, v olsVars) {
	for _, c := range n.Children {
		switch c.Key {
		case "certfile", "keyfile":
			if r.s.TLS == nil {
				r.s.TLS = &TLSFiles{}
			}
			if c.Key == "certfile" && r.s.TLS.Certificate == "" {
				r.s.TLS.Certificate = v.path(c.Value, false)
			} else if c.Key == "keyfile" && r.s.TLS.Key == "" {
				r.s.TLS.Key = v.path(c.Value, false)
			}
		case "clientverify":
			if x := strings.TrimSpace(c.Value); x != "" && x != "0" && !strings.EqualFold(x, "none") {
				r.refuse(c.Line, "clientVerify: the website asked visitors for a certificate of their own. This is not converted, so it would open to everyone.")
			}
		}
	}
}

// rewrite reads the rewrite block (src/http/httpvhost.cpp configRewrite at
// v1.9.4): enable defaults to 0, autoLoadHtaccess to the server's, and a
// virtual host without the block loads no .htaccess. The block's rules, a
// "rules" value or any line OpenLiteSpeed does not know there
// (plainconf.cpp handleSpecialCase adds them to the rules), run only with
// enable 1, and are refused then; CyberPanel's own deny rules are not.
// With rewrite or autoLoadHtaccess off the site's .htaccess rules did
// nothing there; OpenLiteSpeed never applies the other .htaccess lines
// ("OpenLiteSpeed only supports .htaccess for rewrite rules, and not for
// directives", docs.openlitespeed.org/security/access/, 2026-04-28).
func (r *olsReader) rewrite(n *olsNode, serverAutoLoad bool) {
	why, where := "the virtual host has no rewrite block", r.file
	if n != nil {
		where = r.at(n.Line)
		enable, autoLoad := false, serverAutoLoad
		var rules []string
		rulesLine := 0
		for _, c := range n.Children {
			v := strings.TrimSpace(c.Value)
			switch {
			case c.Key == "enable":
				enable = v == "1"
			case c.Key == "autoloadhtaccess":
				if v == "0" || v == "1" {
					autoLoad = v == "1"
				}
			case c.Key == "loglevel", c.Key == "base", c.Key == "inherit", c.Key == "map":
			case c.Block:
				r.refuse(c.Line, olsLabel(c)+": Sifruno does not know this block of a rewrite block, so it cannot tell what it changes.")
			default:
				text := c.Value
				if c.Key != "rules" {
					text = c.Name + " " + c.Value
				}
				rules = append(rules, text)
				if rulesLine == 0 {
					rulesLine = c.Line
				}
			}
		}
		if enable && olsOwnRules(rules) {
			r.refuse(rulesLine, "rules: rewrite rules written in the virtual host itself are not converted in this version, only those in the website's .htaccess files. Move them into the .htaccess file of the website's folder, or set them up again after the move.")
		}
		switch {
		case !enable:
			why = "rewrite is off"
		case !autoLoad:
			why = "autoLoadHtaccess is 0"
		default:
			r.s.Htaccess = true
			return
		}
	}
	r.s.Notes = olsAddItem(r.s.Notes, sitemodel.Item{Part: "rule", Where: where,
		Text: "OpenLiteSpeed did not apply the rewrite rules of this website's .htaccess files (" + why + "), and it never applies their other lines. This server applies the .htaccess lines it converts, so rules that did nothing on the old server act here: check the website's .htaccess files before you move it."})
}

// olsOwnRules reports rules other than comments and CyberPanel's deny rules.
func olsOwnRules(rules []string) bool {
	for _, text := range rules {
		for _, line := range strings.Split(text, "\n") {
			line = strings.Join(strings.Fields(line), " ")
			if line == "" || olsCyberPanelDenyRules[line] || strings.HasPrefix(line, "#") {
				continue
			}
			return true
		}
	}
	return false
}

// olsHandler is one "add" line of a scripthandler block: "TYPE:NAME
// SUFFIX[,SUFFIX...]" (src/http/httpmime.cpp _configScriptHandler), with
// $VH_NAME replaced in the name.
type olsHandler struct {
	line             int
	kind, name, text string
	suffixes         []string
}

// olsHandlers reads a scripthandler block: the line that runs .php files,
// and the others.
func olsHandlers(block *olsNode, v olsVars) (php *olsHandler, other []olsHandler) {
	if block == nil {
		return nil, nil
	}
	for _, c := range block.Children {
		if c.Key != "add" {
			continue
		}
		handler, list, _ := strings.Cut(strings.TrimSpace(strings.ReplaceAll(c.Value, "\t", " ")), " ")
		kind, name, ok := strings.Cut(handler, ":")
		if !ok {
			continue
		}
		h := olsHandler{line: c.Line, kind: strings.ToLower(kind), name: v.expand(name, false)}
		h.text = clip(h.kind + ":" + h.name)
		for _, x := range strings.Split(list, ",") {
			if x = strings.ToLower(strings.TrimSpace(x)); x != "" {
				h.suffixes = append(h.suffixes, x)
			}
		}
		if slices.Contains(h.suffixes, "php") && php == nil {
			php = &h
		} else {
			other = append(other, h)
		}
	}
	return php, other
}

// php finds the handler that runs .php files and the external app it
// names. The virtual host's own scripthandler comes first, then the
// server's; the app is looked up in the virtual host and then the server
// (src/http/httpvhost.cpp configVHost at v1.9.4: "we will check if we have
// "Example:lsphp" extapp first, then will check "lsphp" (server level)").
// The user is the app's extUser, which CyberPanel sets to the site's
// account (plogical/vhostConfs.py), else the virtualhost block's user.
func (r *olsReader) php(srv *olsServer, block *olsNode, apps map[string]*olsNode, v olsVars, user string) {
	handler, other := olsHandlers(block, v)
	for _, o := range other {
		r.refuse(o.line, "scripthandler: the virtual host hands ."+clip(strings.Join(o.suffixes, ", ."))+" files to "+o.text+", which this version does not move.")
	}
	// A suffix the virtual host does not hand anywhere keeps the server's
	// handler; lines of httpd_config.conf are named there.
	at := r
	if handler == nil {
		handler, _ = olsHandlers(srv.handler, v)
		at = &olsReader{s: r.s, file: olsServerConfig}
	}
	if ValidSystemUser(user) {
		r.s.User = user
	}
	if handler == nil {
		r.s.Notes = olsAddItem(r.s.Notes, sitemodel.Item{Part: "php", Where: r.file, Text: "No script handler ran .php files for this website on the old server; this server runs them as PHP."})
		return
	}
	r.s.PHPHandler = handler.text
	for _, x := range handler.suffixes {
		switch {
		case x == "php":
		case olsDeniedPHPSuffixes.MatchString(x):
			at.note("php", handler.line, "The old server also ran ."+clip(x)+" files as PHP; this server runs only .php files and refuses the others.")
		default:
			at.refuse(handler.line, "scripthandler: the old server ran ."+clip(x)+" files as PHP; this server would send them as files, with their source code.")
		}
	}
	if handler.kind != "lsapi" && handler.kind != "fcgi" {
		at.refuse(handler.line, "scripthandler: the website's PHP files are handed to "+handler.text+", which this version does not move.")
		return
	}
	// A server-level app's path names no virtual host's folders.
	app, appAt, vars := apps[handler.name], r, v
	if app == nil {
		app, appAt, vars = srv.apps[handler.name], &olsReader{s: r.s, file: olsServerConfig}, olsVars{}
	}
	if app == nil {
		at.note("php", handler.line, "The website's PHP handler ("+handler.text+") names a PHP program that is not in the files Sifruno reads, so the website's PHP version is not known here.")
		return
	}
	if p, ok := app.value("path"); ok {
		r.s.PHPPath = vars.path(strings.TrimSpace(p), false)
	}
	if m := olsLSPHPPath.FindStringSubmatch(r.s.PHPPath); m != nil {
		r.s.PHPVersion = m[1] + "." + m[2]
	} else {
		appAt.note("php", app.Line, "The website's PHP program ("+clip(r.s.PHPPath)+") does not name its PHP version, so the version is not known here.")
	}
	if u, _ := app.value("extuser"); ValidSystemUser(strings.TrimSpace(u)) {
		r.s.User = strings.TrimSpace(u)
	}
	// getenv takes the first entry of a name.
	for _, c := range app.Children {
		if name, value, _ := strings.Cut(c.Value, "="); c.Key == "env" && name == "LSPHP_ENABLE_USER_INI" {
			r.s.UserINI = strings.EqualFold(value, "on")
			break
		}
	}
}
