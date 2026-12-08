package sitesource

import (
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
)

// olsCyberPanelHTTPD is the httpd_config.conf CyberPanel installs
// (install/litespeed/conf/httpd_config.conf, branch stable), shortened
// where nothing is read, after two websites were made: example.com with
// the alias example.net and a Let's Encrypt certificate, and its child
// domain shop.example.com. plogical/vhost.py createConfigInMainVirtualHostFile
// appends each virtualHost block (vhostConfs.py olsMasterMainConf and
// olsChildMainConf), domainAliasUtilities.py adds the map lines, and
// httpsListenerMapping.py the SSL listener.
const olsCyberPanelHTTPD = `#
# PLAIN TEXT CONFIGURATION FILE
#
serverName                lscp
user                      nobody
group                     nobody
priority                  0
inMemBufSize              60M
swappingDir               /tmp/lshttpd/swap
autoFix503                1
gracefulRestartTimeout    300
mime                      $SERVER_ROOT/conf/mime.properties
showVersionNumber         0
adminEmails               root@localhost
adminRoot                 $SERVER_ROOT/admin/

errorlog $SERVER_ROOT/logs/error.log {
  logLevel                DEBUG
  debugLevel              0
  rollingSize             10M
  enableStderrLog         1
}

accesslog $SERVER_ROOT/logs/access.log {
  rollingSize             10M
  keepDays                30
  compressArchive         0
}
indexFiles                index.html, index.php

expires  {
  enableExpires           1
  expiresByType           image/*=A604800, text/css=A604800, application/x-javascript=A604800
}
autoLoadHtaccess          1

tuning  {
  eventDispatcher         best
  maxConnections          2000
  maxSSLConnections       1000
  connTimeout             300
}

accessControl  {
  allow                   ALL
}

scripthandler  {
  add                     lsapi:php70 php
}

module cache {
  param                   <<<END_param
enableCache                      0
enablePrivateCache               0
storagepath                      cachedata
noCacheDomain
  END_param

}


listener Default{
    address                  *:80
    secure                   0
    map                      Example *
  map                     example.com example.com, example.net
  map                     shop.example.com shop.example.com
}

listener Default IPv6{
    address                  [ANY]:80
    secure                   0
    map                      Example *
  map                     example.com example.com, example.net
  map                     shop.example.com shop.example.com
}


vhTemplate centralConfigLog {
  templateFile            $SERVER_ROOT/conf/templates/ccl.conf
  listeners               Default
}

virtualHost Example{
    vhRoot                   $SERVER_ROOT/Example/
    allowSymbolLink          1
    enableScript             1
    restrained               1
    maxKeepAliveReq
    smartKeepAlive
    setUIDMode               0
    chrootMode               0
    configFile               $SERVER_ROOT/conf/vhosts/Example/vhconf.conf
}



include phpconfigs/php74.conf
include phpconfigs/php80.conf
virtualHost example.com {
  vhRoot                  /home/$VH_NAME
  configFile              $SERVER_ROOT/conf/vhosts/$VH_NAME/vhost.conf
  allowSymbolLink         1
  enableScript            1
  restrained              1
}

listener SSL {
  address                 *:443
  secure                  1
  keyFile                  /etc/letsencrypt/live/example.com/privkey.pem
  certFile                 /etc/letsencrypt/live/example.com/fullchain.pem
  certChain               1
  sslProtocol             24
  map                     example.com example.com, example.net
}

virtualHost shop.example.com {
  vhRoot                  /home/example.com
  configFile              $SERVER_ROOT/conf/vhosts/$VH_NAME/vhost.conf
  allowSymbolLink         1
  enableScript            1
  restrained              1
}
`

// olsCyberPanelMaster is example.com's vhost.conf: plogical/vhostConfs.py
// olsMasterConf as plogical/vhost.py perHostVirtualConf fills it in (user
// examp1234, PHP 8.1, open_basedir on), the vhssl block
// httpsListenerMapping.py appends, and two PHP settings an administrator
// added in CyberPanel's vHost Conf editor.
const olsCyberPanelMaster = `docRoot                   $VH_ROOT/public_html
vhDomain                  $VH_NAME
vhAliases                 www.$VH_NAME
adminEmails               admin@example.com
enableGzip                1
enableIpGeo               1

index  {
  useServer               0
  indexFiles              index.php, index.html
}

errorlog $VH_ROOT/logs/$VH_NAME.error_log {
  useServer               0
  logLevel                WARN
  rollingSize             10M
}

accesslog $VH_ROOT/logs/$VH_NAME.access_log {
  useServer               0
  logFormat               "%h %l %u %t "%r" %>s %b "%{Referer}i" "%{User-Agent}i""
  logHeaders              5
  rollingSize             10M
  keepDays                10
  compressArchive         1
}

scripthandler  {
  add                     lsapi:examp1234 php
}

extprocessor examp1234 {
  type                    lsapi
  address                 UDS://tmp/lshttpd/examp1234.sock
  maxConns                10
  env                     LSAPI_CHILDREN=10
  initTimeout             600
  retryTimeout            0
  persistConn             1
  pcKeepAliveTimeout      1
  respBuffer              0
  autoStart               1
  path                    /usr/local/lsws/lsphp81/bin/lsphp
  extUser                 examp1234
  extGroup                examp1234
  memSoftLimit            2047M
  memHardLimit            2047M
  procSoftLimit           400
  procHardLimit           500
}

phpIniOverride  {
php_admin_value open_basedir "/tmp:$VH_ROOT"
php_value memory_limit 256M
php_flag display_errors Off
}

module cache {
 storagePath /usr/local/lsws/cachedata/$VH_NAME
}

rewrite  {
  enable                  1
  autoLoadHtaccess        1
  rules                   <<<END_rules
# BEGIN CyberPanel sensitive-file denials
RewriteRule (^|/)\.env - [F,L]
RewriteRule (^|/)\.git(/|$) - [F,L]
RewriteRule (^|/)\.htpasswd$ - [F,L]
RewriteRule (^|/)\.user\.ini$ - [F,L]
RewriteRule (^|/)\.htaccess$ - [F,L]
# END CyberPanel sensitive-file denials
  END_rules
}

context /.well-known/acme-challenge {
  location                /usr/local/lsws/Example/html/.well-known/acme-challenge
  allowBrowse             1

  rewrite  {
     enable                  0
  }
  addDefaultCharset       off

  phpIniOverride  {

  }
}


vhssl  {
  keyFile                 /etc/letsencrypt/live/example.com/privkey.pem
  certFile                /etc/letsencrypt/live/example.com/fullchain.pem
  certChain               1
  sslProtocol             24
  enableECDHE             1
  renegProtection         1
  sslSessionCache         1
  enableSpdy              15
  enableStapling           1
  ocspRespMaxAge           86400
}
`

// olsCyberPanelChild is shop.example.com's vhost.conf: vhostConfs.py
// olsChildConf as vhost.py perHostDomainConf fills it in. A child domain
// is a virtual host of its own, in the master's folder, with its own PHP
// (7.4, where the master has 8.1) run as the master's user, and
// open_basedir off.
const olsCyberPanelChild = `docRoot                   /home/example.com/public_html/shop
vhDomain                  $VH_NAME
vhAliases                 www.$VH_NAME
adminEmails               admin@example.com
enableGzip                1
enableIpGeo               1

index  {
  useServer               0
  indexFiles              index.php, index.html
}

errorlog $VH_ROOT/logs/example.com.error_log {
  useServer               0
  logLevel                WARN
  rollingSize             10M
}

accesslog $VH_ROOT/logs/example.com.access_log {
  useServer               0
  logFormat               "%h %l %u %t "%r" %>s %b "%{Referer}i" "%{User-Agent}i""
  logHeaders              5
  rollingSize             10M
  keepDays                10
  compressArchive         1
}

phpIniOverride  {

}

module cache {
 storagePath /usr/local/lsws/cachedata/$VH_NAME
}

scripthandler  {
  add                     lsapi:examp12345678 php
}

extprocessor examp12345678 {
  type                    lsapi
  address                 UDS://tmp/lshttpd/examp12345678.sock
  maxConns                10
  env                     LSAPI_CHILDREN=10
  initTimeout             60
  retryTimeout            0
  persistConn             1
  pcKeepAliveTimeout      1
  respBuffer              0
  autoStart               1
  path                    /usr/local/lsws/lsphp74/bin/lsphp
  extUser                 examp1234
  extGroup                examp1234
  memSoftLimit            2047M
  memHardLimit            2047M
  procSoftLimit           400
  procHardLimit           500
}

rewrite  {
  enable                  1
  autoLoadHtaccess        1
  rules                   <<<END_rules
# BEGIN CyberPanel sensitive-file denials
RewriteRule (^|/)\.env - [F,L]
RewriteRule (^|/)\.git(/|$) - [F,L]
RewriteRule (^|/)\.htpasswd$ - [F,L]
RewriteRule (^|/)\.user\.ini$ - [F,L]
RewriteRule (^|/)\.htaccess$ - [F,L]
# END CyberPanel sensitive-file denials
  END_rules
}

context /.well-known/acme-challenge {
  location                /usr/local/lsws/Example/html/.well-known/acme-challenge
  allowBrowse             1

  rewrite  {
    enable                  0
  }
  addDefaultCharset       off

  phpIniOverride  {

  }
}

`

// olsExample is OpenLiteSpeed's own Example virtual host,
// conf/vhosts/Example/vhconf.conf of the 1.9.4 release as it ships, with
// the spaces at the ends of lines dropped (here and in the files above).
const olsExample = `docRoot $VH_ROOT/html/
enableGzip 1


context / {
  allowBrowse 1
  location $DOC_ROOT/
  rewrite  {
    RewriteFile .htaccess
  }
}

context /docs/{
  allowBrowse 1
  location $SERVER_ROOT/docs/
}

context /protected/{
  required user test
  authName Protected
  allowBrowse 1
  location protected/
  realm SampleProtectedArea

  accessControl {
    deny
    allow *
  }
}

context /blocked/{
  allowBrowse 0
}

context /cgi-bin/{
  allowBrowse 1
  location $VH_ROOT/cgi-bin/
  type cgi
}

expires {
  enableExpires 1
}

index {
  autoIndexURI /_autoindex/default.php
  indexFiles index.html
  autoIndex 0
  useServer 0
}

errorPage 404{
  url /error404.html
}

errorlog $VH_ROOT/logs/error.log{
  logLevel DEBUG
  rollingSize 10M
  useServer 1
}

accessLog $VH_ROOT/logs/access.log{
  compressArchive 0
  logReferer 1
  keepDays 30
  rollingSize 10M
  logUserAgent 1
  useServer 0
}

awstats {
  updateInterval 86400
  workingDir $VH_ROOT/awstats
  updateOffset 0
  siteDomain localhost
  siteAliases 127.0.0.1 localhost
  updateMode 0
  awstatsURI /awstats/
}

rewrite {
  enable 0
  logLevel 0
}

hotlinkCtrl {
  suffixes gif,  jpeg,  jpg
  allowedHosts
  allowDirectAccess 1
  enableHotlinkCtrl 0
  onlySelf 1
}

accessControl {
  deny
  allow *
}

realm SampleProtectedArea {
  userDB {
    cacheTimeout 60
    maxCacheSize 200
    location conf/vhosts/$VH_NAME/htpasswd
  }

  groupDB {
    cacheTimeout 60
    maxCacheSize 200
    location conf/vhosts/$VH_NAME/htgroup
  }
}

general {
  enableContextAC 0
}
`

const (
	olsMasterFile  = "/usr/local/lsws/conf/vhosts/example.com/vhost.conf"
	olsChildFile   = "/usr/local/lsws/conf/vhosts/shop.example.com/vhost.conf"
	olsExampleFile = "/usr/local/lsws/conf/vhosts/Example/vhconf.conf"
)

// olsAnswer is OLSConfigCommand's answer for the files given as name and
// content pairs.
func olsAnswer(files ...string) []byte {
	var b strings.Builder
	for i := 0; i+1 < len(files); i += 2 {
		b.WriteString("== " + files[i] + "\n" + base64.StdEncoding.EncodeToString([]byte(files[i+1])) + "\n")
	}
	return []byte(b.String())
}

// olsSites parses the answer and gives its sites by name.
func olsSites(t *testing.T, answer []byte) map[string]OLSSite {
	t.Helper()
	sites, err := ParseOLS(answer)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]OLSSite{}
	for _, s := range sites {
		byName[s.Name] = s
	}
	return byName
}

// olsCyberPanelWith is the CyberPanel server with httpd_config.conf and
// example.com's vhost.conf as given.
func olsCyberPanelWith(t *testing.T, httpd, master string) map[string]OLSSite {
	t.Helper()
	return olsSites(t, olsAnswer(olsServerConfig, httpd, olsMasterFile, master, olsChildFile, olsCyberPanelChild, olsExampleFile, olsExample))
}

// olsMasterWith is example.com with old replaced by new in its vhost.conf.
func olsMasterWith(t *testing.T, old, new string) OLSSite {
	t.Helper()
	if !strings.Contains(olsCyberPanelMaster, old) {
		t.Fatalf("the vhost.conf has no %q", old)
	}
	return olsCyberPanelWith(t, olsCyberPanelHTTPD, strings.Replace(olsCyberPanelMaster, old, new, 1))["example.com"]
}

// olsLineOf is the line s first stands on in text.
func olsLineOf(t *testing.T, text, s string) int {
	t.Helper()
	i := strings.Index(text, s)
	if i < 0 {
		t.Fatalf("no %q", s)
	}
	return strings.Count(text[:i], "\n") + 1
}

// olsAt is where s first stands in text: "FILE line N".
func olsAt(t *testing.T, file, text, s string) string {
	t.Helper()
	return fmt.Sprintf("%s line %d", file, olsLineOf(t, text, s))
}

func TestOLSConfigCommandReadsOnlyTheConfiguration(t *testing.T) {
	c := OLSConfigCommand
	if list, _, _ := strings.Cut(strings.TrimPrefix(c, "for f in "), "; do "); list != strings.Join(olsGlobs, " ") {
		t.Errorf("the command lists %q, not olsGlobs", list)
	}
	for _, want := range []string{
		`if [ -L "$f" ]; then printf '=> %s\n' "$f"; /usr/bin/readlink -e -- "$f" | /usr/bin/base64 -w 0; printf '\n'; elif [ -f "$f" ]`,
		"/usr/bin/head -c " + strconv.Itoa(MaxConfigBytes+1) + " -- ", "/usr/bin/base64 -w 0", `printf '=? %s\n' "$f"`,
	} {
		if !strings.Contains(c, want) {
			t.Errorf("the command lacks %q", want)
		}
	}
	if !strings.HasSuffix(c, "; exit 0") || strings.ContainsAny(c, "`\n") || strings.Contains(c, "$(") {
		t.Errorf("the command is not one fixed line: %s", c)
	}
}

func TestParseOLSReadsCyberPanelSites(t *testing.T) {
	sites, err := ParseOLS(olsAnswer(olsServerConfig, olsCyberPanelHTTPD, olsMasterFile, olsCyberPanelMaster, olsChildFile, olsCyberPanelChild, olsExampleFile, olsExample))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range sites {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"Example", "example.com", "shop.example.com"}) {
		t.Fatalf("sites = %v", names)
	}

	// The WordPress site: its alias from the map lines, www for each name,
	// PHP 8.1 as its own user, its php lines as written, the certificate
	// CyberPanel got for it, and .htaccess rules applied. CyberPanel's
	// deny rules and its Let's Encrypt context move without a word.
	m := sites[1]
	if m.File != olsServerConfig || m.Line != olsLineOf(t, olsCyberPanelHTTPD, "virtualHost example.com") || m.Config != olsMasterFile {
		t.Errorf("example.com is at %s line %d, settings in %s", m.File, m.Line, m.Config)
	}
	if !slices.Equal(m.Names, []string{"example.com", "www.example.com", "example.net", "www.example.net"}) {
		t.Errorf("names = %v", m.Names)
	}
	if m.Root != "/home/example.com/public_html" || m.User != "examp1234" {
		t.Errorf("root %q, user %q", m.Root, m.User)
	}
	if m.PHPHandler != "lsapi:examp1234" || m.PHPPath != "/usr/local/lsws/lsphp81/bin/lsphp" || m.PHPVersion != "8.1" {
		t.Errorf("php = %q %q %q", m.PHPHandler, m.PHPPath, m.PHPVersion)
	}
	wantPHP := []htaccess.PoolLine{
		{Line: olsLineOf(t, olsCyberPanelMaster, "php_admin_value"), Directive: "php_admin_value", Name: "open_basedir", Value: `"/tmp:/home/example.com/"`},
		{Line: olsLineOf(t, olsCyberPanelMaster, "php_value"), Directive: "php_value", Name: "memory_limit", Value: "256M"},
		{Line: olsLineOf(t, olsCyberPanelMaster, "php_flag"), Directive: "php_flag", Name: "display_errors", Value: "Off"},
	}
	if !slices.Equal(m.PHP, wantPHP) || m.PHPClipped || m.UserINI {
		t.Errorf("php lines = %+v, clipped %v, .user.ini read %v", m.PHP, m.PHPClipped, m.UserINI)
	}
	if m.TLS == nil || *m.TLS != (TLSFiles{Certificate: "/etc/letsencrypt/live/example.com/fullchain.pem", Key: "/etc/letsencrypt/live/example.com/privkey.pem"}) {
		t.Errorf("tls = %+v", m.TLS)
	}
	if !m.Htaccess || len(m.Refused) != 0 || len(m.Notes) != 0 {
		t.Errorf("htaccess %v, refused:\n%s\nnotes:\n%s", m.Htaccess, items(m.Refused), items(m.Notes))
	}

	// The child domain is a virtual host of its own in the master's
	// folder, run as the master's user with its own PHP.
	c := sites[2]
	if c.Config != olsChildFile || !slices.Equal(c.Names, []string{"shop.example.com", "www.shop.example.com"}) || c.Root != "/home/example.com/public_html/shop" {
		t.Errorf("child = %+v", c)
	}
	if c.User != "examp1234" || c.PHPHandler != "lsapi:examp12345678" || c.PHPVersion != "7.4" || len(c.PHP) != 0 || c.TLS != nil || !c.Htaccess {
		t.Errorf("child = %+v", c)
	}
	if len(c.Refused) != 0 || len(c.Notes) != 0 {
		t.Errorf("child refused:\n%s\nnotes:\n%s", items(c.Refused), items(c.Notes))
	}
}

func TestParseOLSRefusesTheStockExampleLineByLine(t *testing.T) {
	e := olsSites(t, olsAnswer(olsServerConfig, olsCyberPanelHTTPD, olsExampleFile, olsExample))["Example"]
	if e.Config != olsExampleFile || e.Root != "/usr/local/lsws/Example/html" || len(e.Names) != 0 || e.User != "" || e.Htaccess {
		t.Fatalf("Example = %+v", e)
	}
	refused := items(e.Refused)
	for _, want := range []string{
		olsAt(t, olsExampleFile, olsExample, "context / {") + ": context /: the virtual host has rewrite settings of its own for this path. Sifruno does not convert OpenLiteSpeed contexts, so the path would answer differently here.",
		olsAt(t, olsExampleFile, olsExample, "context /docs/") + ": context /docs/: the virtual host serves this path from another folder.",
		olsAt(t, olsExampleFile, olsExample, "context /protected/") + ": context /protected/: the virtual host asks visitors for a password for this path.",
		olsAt(t, olsExampleFile, olsExample, "context /blocked/") + ": context /blocked/: the virtual host closes this path to visitors.",
		olsAt(t, olsExampleFile, olsExample, "context /cgi-bin/") + ": context /cgi-bin/: the virtual host hands this path to another program.",
		olsAt(t, olsExampleFile, olsExample, "general {") + ": general: Sifruno does not know this line of an OpenLiteSpeed virtual host, so it cannot tell what it changes.",
	} {
		if !strings.Contains(refused, want) {
			t.Errorf("refused lacks %q:\n%s", want, refused)
		}
	}
	if len(e.Refused) != 6 {
		t.Errorf("refused:\n%s", refused)
	}
	notes := items(e.Notes)
	for _, want := range []string{
		olsAt(t, olsServerConfig, olsCyberPanelHTTPD, "map                      Example *") + ": A listener sent every name no other website answers to this virtual host (map *), and no name of its own",
		olsAt(t, olsExampleFile, olsExample, "expires {") + ": Cache lifetimes for files (expires) are not carried",
		olsAt(t, olsExampleFile, olsExample, "errorPage 404{") + ": Custom error pages (errorPage) are not carried",
		olsAt(t, olsExampleFile, olsExample, "awstats {") + ": Visitor statistics (awstats) are not carried.",
		olsAt(t, olsExampleFile, olsExample, "rewrite {\n  enable 0") + ": OpenLiteSpeed did not apply the rewrite rules of this website's .htaccess files (rewrite is off), and it never applies their other lines.",
		// The virtual host has no script handler: the server's sends .php
		// to php70, defined in an include Sifruno does not read.
		olsAt(t, olsServerConfig, olsCyberPanelHTTPD, "add                     lsapi:php70 php") + ": The website's PHP handler (lsapi:php70) names a PHP program that is not in the files Sifruno reads",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}
}

func TestParseOLSRefusesWhatItDoesNotMoveNamingTheLine(t *testing.T) {
	const ownRule = "# END CyberPanel sensitive-file denials\nRewriteRule ^shop/(.*)$ /store/$1 [R=301,L]\n"
	for _, c := range []struct {
		name, old, new string
		where, text    string
		notRefused     bool
	}{
		{name: "rules in the rules value", old: "# END CyberPanel sensitive-file denials\n", new: ownRule,
			where: "  rules ", text: "rules: rewrite rules written in the virtual host itself are not converted in this version, only those in the website's .htaccess files. Move them into the .htaccess file of the website's folder, or set them up again after the move."},
		{name: "rules as lines of the block", old: "  autoLoadHtaccess        1\n", new: "  autoLoadHtaccess        1\n  RewriteRule ^shop/(.*)$ /store/$1 [L]\n",
			where: "  RewriteRule ^shop", text: "rules: rewrite rules written in the virtual host itself are not converted"},
		{name: "a password", old: "\nvhssl  {", new: `
### PASSWORD PROTECTION CONF STARTS /home/example.com/public_html/wp-admin

realm wpadmin {

  userDB  {
    location              /home/example.com/.htpasswd
  }
}

context /wp-admin/ {
  location                /home/example.com/public_html/wp-admin
  allowBrowse             1
  realm                   wpadmin

  rewrite  {

  }
  addDefaultCharset       off

  phpIniOverride  {

  }
}
### PASSWORD PROTECTION CONF ENDS /home/example.com/public_html/wp-admin
vhssl  {`, where: "context /wp-admin/", text: "context /wp-admin/: the virtual host asks visitors for a password for this path. Sifruno does not convert OpenLiteSpeed contexts, so the path would answer differently here."},
		{name: "a context by address", old: "\nvhssl  {", new: "\ncontext /wp-login.php {\n  accessControl  {\n    allow                 192.0.2.10\n    deny                  ALL\n  }\n}\nvhssl  {",
			where: "context /wp-login.php", text: "context /wp-login.php: the virtual host allows or denies visitors by address for this path."},
		{name: "the site by address", old: "enableIpGeo               1\n", new: "enableIpGeo               1\naccessControl {\n  deny 198.51.100.0/24\n  allow ALL\n}\n",
			where: "accessControl {", text: "accessControl: the virtual host allows or denies visitors by address. This is not converted, so the website would open to everyone."},
		{name: "an unknown line", old: "enableIpGeo               1\n", new: "enableIpGeo               1\nwebsocket /ws {\n  address 127.0.0.1:8080\n}\n",
			where: "websocket /ws", text: "websocket: Sifruno does not know this line of an OpenLiteSpeed virtual host, so it cannot tell what it changes."},
		{name: "a line that is no word", old: "enableIpGeo               1\n", new: "enableIpGeo               1\n$(touch /tmp/x) 1\n",
			where: "$(touch", text: "This line: Sifruno does not know this line"},
		{name: "another module", old: "module cache {", new: "module mod_security {\n  modsecurity on\n}\nmodule cache {",
			where: "module mod_security", text: "module mod_security: Sifruno does not convert this module's settings in a virtual host."},
		{name: "an include", old: "enableIpGeo               1\n", new: "enableIpGeo               1\ninclude /home/example.com/extra.conf\n",
			where: "include /home", text: "include: the virtual host reads more settings from /home/example.com/extra.conf, which Sifruno does not read"},
		{name: "another suffix as PHP", old: "lsapi:examp1234 php\n", new: "lsapi:examp1234 php, html\n",
			where: "  add ", text: "scripthandler: the old server ran .html files as PHP; this server would send them as files, with their source code."},
		{name: "another handler", old: "lsapi:examp1234 php\n", new: "lsapi:examp1234 php\n  add                     cgi:perl pl\n",
			where: "  add                     cgi", text: "scripthandler: the virtual host hands .pl files to cgi:perl, which this version does not move."},
		{name: "PHP elsewhere", old: "lsapi:examp1234 php\n", new: "proxy:node php\n",
			where: "  add ", text: "scripthandler: the website's PHP files are handed to proxy:node, which this version does not move."},
		{name: "hotlink protection", old: "enableIpGeo               1\n", new: "enableIpGeo               1\nhotlinkCtrl {\n  enableHotlinkCtrl 1\n  suffixes jpg\n}\n",
			where: "hotlinkCtrl", text: "hotlinkCtrl: the virtual host refuses its files to other websites' pages."},
		{name: "client certificates", old: "  certChain               1\n", new: "  certChain               1\n  clientVerify            require\n",
			where: "  clientVerify", text: "clientVerify: the website asked visitors for a certificate of their own."},
		{name: "a block in rewrite", old: "  autoLoadHtaccess        1\n", new: "  autoLoadHtaccess        1\n  extra {\n  }\n",
			where: "  extra {", text: "extra: Sifruno does not know this block of a rewrite block"},
		{name: "rules with rewrite off", old: "  enable                  1\n  autoLoadHtaccess        1\n  rules                   <<<END_rules\n# BEGIN CyberPanel sensitive-file denials\n",
			new: "  enable                  0\n  autoLoadHtaccess        1\n  rules                   <<<END_rules\nRewriteRule ^shop/(.*)$ /store/$1 [L]\n", notRefused: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			master := strings.Replace(olsCyberPanelMaster, c.old, c.new, 1)
			s := olsMasterWith(t, c.old, c.new)
			refused := items(s.Refused)
			if c.notRefused {
				if len(s.Refused) != 0 {
					t.Fatalf("refused:\n%s", refused)
				}
				return
			}
			if want := olsAt(t, olsMasterFile, master, c.where) + ": " + c.text; !strings.Contains(refused, want) {
				t.Fatalf("refused lacks %q:\n%s", want, refused)
			}
		})
	}
}

func TestParseOLSEnableScriptOffRefusesTheSite(t *testing.T) {
	httpd := strings.Replace(olsCyberPanelHTTPD, "  enableScript            1\n", "  enableScript            0\n", 1)
	s := olsCyberPanelWith(t, httpd, olsCyberPanelMaster)["example.com"]
	want := olsAt(t, olsServerConfig, httpd, "  enableScript            0") + ": enableScript 0: the old server ran no PHP for this website"
	if !strings.Contains(items(s.Refused), want) {
		t.Fatalf("refused lacks %q:\n%s", want, items(s.Refused))
	}
}

func TestParseOLSNotesRewriteRulesThatDidNothing(t *testing.T) {
	const tail = "OpenLiteSpeed did not apply the rewrite rules of this website's .htaccess files (%s), and it never applies their other lines. This server applies the .htaccess lines it converts, so rules that did nothing on the old server act here: check the website's .htaccess files before you move it."
	start := strings.Index(olsCyberPanelMaster, "rewrite  {")
	end := strings.Index(olsCyberPanelMaster, "context /.well-known")
	block := olsCyberPanelMaster[start:end]
	for _, c := range []struct{ name, block, why string }{
		{"rewrite off", strings.Replace(block, "enable                  1", "enable                  0", 1), "rewrite is off"},
		{"autoLoadHtaccess off", strings.Replace(block, "autoLoadHtaccess        1", "autoLoadHtaccess        0", 1), "autoLoadHtaccess is 0"},
		{"no rewrite block", "", "the virtual host has no rewrite block"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := olsMasterWith(t, block, c.block)
			where := olsMasterFile
			if c.block != "" {
				where = olsAt(t, olsMasterFile, olsCyberPanelMaster, "rewrite  {")
			}
			if s.Htaccess || len(s.Notes) != 1 || s.Notes[0].Part != "rule" || s.Notes[0].Where != where || s.Notes[0].Text != fmt.Sprintf(tail, c.why) {
				t.Fatalf("htaccess %v, notes %+v", s.Htaccess, s.Notes)
			}
		})
	}

	// autoLoadHtaccess left out takes the server's, which CyberPanel sets
	// to 1 and OpenLiteSpeed leaves at 0.
	noAuto := strings.Replace(block, "  autoLoadHtaccess        1\n", "", 1)
	if s := olsMasterWith(t, block, noAuto); !s.Htaccess {
		t.Errorf("the server's autoLoadHtaccess 1 is not taken: %+v", s.Notes)
	}
	httpd := strings.Replace(olsCyberPanelHTTPD, "autoLoadHtaccess          1\n", "", 1)
	if s := olsCyberPanelWith(t, httpd, strings.Replace(olsCyberPanelMaster, block, noAuto, 1))["example.com"]; s.Htaccess || !strings.Contains(items(s.Notes), "(autoLoadHtaccess is 0)") {
		t.Errorf("the server's default is taken as on: %+v", s.Notes)
	}
}

func TestParseOLSNames(t *testing.T) {
	httpd := strings.Replace(olsCyberPanelHTTPD, "  map                     shop.example.com shop.example.com\n}\n\nlistener Default IPv6{",
		"  map                     shop.example.com shop.example.com\n  map\tblog.example.org\tBlog.Example.org:8080,[2001:db8::1]:80,192.0.2.5,www.blog.example.org\n}\n\nlistener Default IPv6{", 1) +
		"virtualHost blog.example.org {\n  vhRoot /home/blog.example.org/\n  configFile $SERVER_ROOT/conf/vhosts/$VH_NAME/vhconf.conf\n}\n" +
		"virtualHost own.example.org {\n  vhRoot /home/own.example.org/\n  configFile $SERVER_ROOT/conf/vhosts/$VH_NAME/vhconf.conf\n  listeners Default\n}\n" +
		"vhTemplate PHP_SuEXEC {\n  templateFile $SERVER_ROOT/conf/templates/phpsuexec.conf\n  listeners Default\n  member tpl.example.org {\n    vhDomain tpl.example.org\n    vhAliases www.tpl.example.org, tpl.example.net\n  }\n  member example.com\n}\n"
	blog := "docRoot $VH_ROOT/html\nvhDomain blog.example.org\nvhAliases www.blog.example.org, old.example.org\n"
	own := "docRoot $VH_ROOT/html\nvhDomain own.example.org\nvhAliases www.own.example.org,  own.example.net\n"
	sites := olsSites(t, olsAnswer(olsServerConfig, httpd, olsMasterFile, olsCyberPanelMaster,
		"/usr/local/lsws/conf/vhosts/blog.example.org/vhconf.conf", blog, "/usr/local/lsws/conf/vhosts/own.example.org/vhconf.conf", own))

	// A map line split by tabs (OpenLiteSpeed splits at a tab only when the
	// line has no space); names in any case, with a port, IP addresses; a
	// name vhAliases gives that no listener maps is noted.
	b := sites["blog.example.org"]
	if !slices.Equal(b.Names, []string{"blog.example.org", "www.blog.example.org", "[2001:db8::1]", "192.0.2.5"}) {
		t.Errorf("blog names = %v", b.Names)
	}
	if want := olsAt(t, olsServerConfig, httpd, "virtualHost blog.example.org") + ": vhDomain or vhAliases name old.example.org, but no listener maps them to this virtual host, so the old server did not answer for them; they are not added here."; !strings.Contains(items(b.Notes), want) {
		t.Errorf("blog notes:\n%s", items(b.Notes))
	}

	// A virtual host that names its listeners answers its vhDomain and
	// vhAliases.
	if o := sites["own.example.org"]; !slices.Equal(o.Names, []string{"own.example.org", "www.own.example.org", "own.example.net", "www.own.example.net"}) {
		t.Errorf("own names = %v", o.Names)
	}

	// A template member takes the template's listeners and is refused; a
	// member named like a virtual host is not one.
	m := sites["tpl.example.org"]
	if !slices.Equal(m.Names, []string{"tpl.example.org", "www.tpl.example.org", "tpl.example.net", "www.tpl.example.net"}) ||
		!strings.Contains(items(m.Refused), "The website is made from the virtual host template PHP_SuEXEC, whose file Sifruno does not read") {
		t.Errorf("member = %+v", m)
	}
	if len(sites) != 6 {
		t.Errorf("%d sites", len(sites))
	}

	// A virtual host no listener maps.
	alone := olsCyberPanelHTTPD + "virtualHost alone.example.org {\n  vhRoot /home/alone/\n}\n"
	a := olsSites(t, olsAnswer(olsServerConfig, alone))["alone.example.org"]
	if len(a.Names) != 0 || !strings.Contains(items(a.Notes), "No listener maps a name to this virtual host, so the old server did not answer for it.") {
		t.Errorf("alone = %+v", a)
	}
}

func TestParseOLSVirtualHostSettingsInHTTPDConfig(t *testing.T) {
	// Without a configFile the virtualhost block holds the settings.
	httpd := olsCyberPanelHTTPD + `virtualHost inline.example.org {
  vhRoot                  /home/inline/
  docRoot                 $VH_ROOT/public_html/
  enableScript            1
  scripthandler {
    add lsapi:inline php
  }
  extprocessor inline {
    path /usr/local/lsws/lsphp83/bin/lsphp
    extUser inline
  }
  rewrite {
    enable 1
  }
}
listener HTTP2 {
  map inline.example.org inline.example.org
}
`
	s := olsSites(t, olsAnswer(olsServerConfig, httpd))["inline.example.org"]
	if s.Config != olsServerConfig || s.Root != "/home/inline/public_html" || s.User != "inline" || s.PHPVersion != "8.3" || !s.Htaccess || len(s.Refused) != 0 {
		t.Fatalf("inline = %+v", s)
	}
}

func TestParseOLSConfGrammar(t *testing.T) {
	text := "# a comment\n" +
		"tuning{\n" +
		"  maxConnections 10   # not a comment\n" +
		"}\n" +
		"listener SSL IPv6 {\n" +
		"  map                     a.example a.example\n" +
		"}  note closing then a line\n" +
		"rules <<<end\n" +
		"  RewriteRule ^a$ /b [L]\n" +
		"RewriteRule ^c$ /d [L]  \n" +
		"   END and more\n" +
		"joined \\\n" +
		"value\n" +
		"INCLUDE /x.conf\n" +
		"virtualHost Example{\n" +
		"}\n"
	root, err := parseOLSConf("t.conf", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	var walk func(n *olsNode, depth int)
	walk = func(n *olsNode, depth int) {
		for _, c := range n.Children {
			got = append(got, fmt.Sprintf("%d %d %s=%q %v", depth, c.Line, c.Key, c.Value, c.Block))
			walk(c, depth+1)
		}
	}
	walk(root, 0)
	want := []string{
		`0 2 tuning="" true`,
		`1 3 maxconnections="10   # not a comment" false`,
		`0 5 listener="SSL IPv6" true`,
		`1 6 map="a.example a.example" false`,
		`0 7 note="closing then a line" false`,
		`0 8 rules="RewriteRule ^a$ /b [L]\nRewriteRule ^c$ /d [L]" false`,
		`0 12 joined="value" false`,
		`0 14 include="/x.conf" false`,
		`0 15 virtualhost="Example" true`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("nodes:\n%s", strings.Join(got, "\n"))
	}

	for _, c := range []struct{ text, reason string }{
		{"}\n", "a } closes no block"},
		{"{\n}\n", "a { opens a block with no name"},
		{"a {\n", "the block that starts here is never closed"},
		{"rules <<<END\nRewriteRule ^ - [F]\n", "the value that starts here with <<< never ends"},
		{"a\x00b 1\n", "the file is not plain text"},
		{"a \xff\n", "the file is not plain text"},
		{"rules <<<" + strings.Repeat("E", 128) + "\n", "the end mark of a <<< value is longer than 127 bytes"},
		{"a " + strings.Repeat("x", 8190) + "\n", "the line is 8192 bytes or longer"},
		{"rules <<<END\n" + strings.Repeat(strings.Repeat("x", 99)+"\n", 700) + "END\n", "a value over several lines is longer than 64 KiB"},
		{strings.Repeat("a {\n", maxOLSDepth+1) + strings.Repeat("}\n", maxOLSDepth+1), "blocks nest deeper than 8"},
		{strings.Repeat("a 1\n", maxOLSDirectives+1), "the file has more than 20000 lines of settings"},
	} {
		_, err := parseOLSConf("t.conf", []byte(c.text))
		var pe *ParseError
		if !errors.As(err, &pe) || !strings.HasPrefix(pe.Reason, c.reason) {
			t.Errorf("%.40q: %v, want %q", c.text, err, c.reason)
		}
	}
	// A line one byte short of OpenLiteSpeed's limit, and the deepest
	// nesting allowed, are read.
	if _, err := parseOLSConf("t.conf", []byte("a "+strings.Repeat("x", 8188)+"\n")); err != nil {
		t.Error(err)
	}
	if _, err := parseOLSConf("t.conf", []byte(strings.Repeat("a {\n", maxOLSDepth)+strings.Repeat("}\n", maxOLSDepth))); err != nil {
		t.Error(err)
	}
}

func TestOLSPathsResolveAsOpenLiteSpeedDoes(t *testing.T) {
	v := olsVars{vhName: "example.com", vhDomain: "example.com", vhRoot: "/home/example.com/", docRoot: "/home/example.com/public_html/"}
	for _, c := range []struct {
		path string
		dir  bool
		want string
	}{
		{"$VH_ROOT/public_html", true, "/home/example.com/public_html/"},
		{"$vh_root/public_html", false, "/home/example.com/public_html"},
		{"$VH_ROOT", true, "/home/example.com/"},
		{"$DOC_ROOT/wp", true, "/home/example.com/public_html/wp/"},
		{"$SERVER_ROOT/conf/vhosts/$VH_NAME/vhost.conf", false, "/usr/local/lsws/conf/vhosts/example.com/vhost.conf"},
		{"conf/vhosts/$VH_NAME/htpasswd", false, "/usr/local/lsws/conf/vhosts/example.com/htpasswd"},
		{"/home/$VH_NAME/./a//b/../c", false, "/home/example.com/a/c"},
		{"/home/$Vh_Domain/x", false, "/home/example.com/x"},
		{"/../etc/passwd", false, ""},
		{"$HOME/x", false, ""},
		{"", true, ""},
	} {
		if got := v.path(c.path, c.dir); got != c.want {
			t.Errorf("path(%q) = %q, want %q", c.path, got, c.want)
		}
	}
	if got := (olsVars{}).path("$DOC_ROOT/x", false); got != "" {
		t.Errorf("an unset $DOC_ROOT gives %q", got)
	}
	// A virtual host's name holds what it likes; once replaced, the path
	// may not climb above "/".
	evil := olsVars{vhName: "../../../etc"}
	if got := evil.path("/home/$VH_NAME/public_html", true); got != "" {
		t.Errorf("a name with .. gives %q", got)
	}
	if got := evil.path("/a/b/c/d/$VH_NAME", false); got != "/a/etc" {
		t.Errorf("a name with .. gives %q", got)
	}
}

func TestParseOLSIsBounded(t *testing.T) {
	// More virtual hosts than a server may have.
	var b strings.Builder
	b.WriteString(olsCyberPanelHTTPD)
	for i := range MaxOLSVhosts {
		fmt.Fprintf(&b, "virtualHost s%d.example.com {\n  vhRoot /home/s%d\n}\n", i, i)
	}
	var pe *ParseError
	if _, err := ParseOLS(olsAnswer(olsServerConfig, b.String())); !errors.As(err, &pe) || pe.Reason != "the server has more than 1000 virtual hosts" {
		t.Errorf("too many virtual hosts: %v", err)
	}

	// An answer larger than the broker reads, and more files than the
	// command prints.
	if _, err := ParseOLS(make([]byte, MaxOLSAnswer+1)); !errors.As(err, &pe) {
		t.Errorf("a large answer: %v", err)
	}
	var files []string
	for i := range maxOLSFiles + 1 {
		files = append(files, fmt.Sprintf("/usr/local/lsws/conf/vhosts/s%d/vhost.conf", i), "")
	}
	if _, err := ParseOLS(olsAnswer(files...)); !errors.As(err, &pe) {
		t.Errorf("too many files: %v", err)
	}

	// A httpd_config.conf OpenLiteSpeed stops reading is an error; a
	// virtual host file refuses its site only.
	long := strings.Replace(olsCyberPanelHTTPD, "serverName                lscp", "serverName "+strings.Repeat("x", 8200), 1)
	if _, err := ParseOLS(olsAnswer(olsServerConfig, long)); !errors.As(err, &pe) || pe.Line != 4 {
		t.Errorf("a long line in httpd_config.conf: %v", err)
	}
	deep := olsCyberPanelMaster + strings.Repeat("a {\n", 9) + strings.Repeat("}\n", 9)
	s := olsCyberPanelWith(t, olsCyberPanelHTTPD, deep)["example.com"]
	if want := fmt.Sprintf("%s line %d: Sifruno cannot read the virtual host's file: blocks nest deeper than 8.", olsMasterFile, strings.Count(olsCyberPanelMaster, "\n")+9); items(s.Refused) != want || len(s.Names) != 4 {
		t.Errorf("deep nesting refused:\n%s\nnames %v", items(s.Refused), s.Names)
	}

	// Items, names and PHP lines stop at their bounds.
	many := strings.Replace(olsCyberPanelMaster, "php_flag display_errors Off\n", strings.Repeat("php_value memory_limit 1M\n", MaxPoolPHPLines+1), 1) + strings.Repeat("unknownLine 1\n", 100)
	var domains []string
	for i := range maxOLSNames + 10 {
		domains = append(domains, fmt.Sprintf("d%d.example.com", i))
	}
	httpd := strings.Replace(olsCyberPanelHTTPD, "example.com example.com, example.net", "example.com example.com, "+strings.Join(domains, ", "), 1)
	s = olsCyberPanelWith(t, httpd, many)["example.com"]
	if len(s.PHP) != MaxPoolPHPLines || !s.PHPClipped {
		t.Errorf("%d php lines, clipped %v", len(s.PHP), s.PHPClipped)
	}
	if len(s.Refused) != maxOLSItems || s.Refused[maxOLSItems-1].Text != "The virtual host has more lines like this than this list shows." {
		t.Errorf("%d refused, last %+v", len(s.Refused), s.Refused[len(s.Refused)-1])
	}
	if len(s.Names) != 2*maxOLSNames || s.Names[0] != "example.com" || !strings.Contains(items(s.Notes), "The listeners map more names to this virtual host than Sifruno reads (128)") {
		t.Errorf("%d names, notes:\n%s", len(s.Names), items(s.Notes))
	}
}

func TestParseOLSReadsOnlyTheFilesTheCommandPrints(t *testing.T) {
	// Nothing, or no httpd_config.conf: no OpenLiteSpeed.
	for _, answer := range [][]byte{nil, []byte("\n"), olsAnswer(olsMasterFile, olsCyberPanelMaster)} {
		if sites, err := ParseOLS(answer); sites != nil || err != nil {
			t.Errorf("%q: %v, %v", answer, sites, err)
		}
	}
	if sites, err := ParseOLS(olsAnswer(olsServerConfig, "")); len(sites) != 0 || err != nil {
		t.Errorf("an empty httpd_config.conf: %v, %v", sites, err)
	}

	// A file name the command does not print, a content line that is not
	// base64, and a second copy of a file are skipped; base64 keeps a
	// file's own lines from passing for another file.
	forged := "docRoot /etc\n== " + olsMasterFile + "\n"
	answer := append(olsAnswer(olsServerConfig, olsCyberPanelHTTPD), "== "+olsMasterFile+"\nnot base64!\n"...)
	answer = append(answer, olsAnswer(
		"/usr/local/lsws/conf/vhosts/../vhosts/example.com/vhost.conf", forged,
		"/etc/passwd", forged,
		olsChildFile, forged,
		olsMasterFile, olsCyberPanelMaster,
		olsMasterFile, forged,
	)...)
	sites := olsSites(t, answer)
	if m := sites["example.com"]; m.Root != "/home/example.com/public_html" || len(m.Refused) != 0 {
		t.Errorf("example.com = %+v", m)
	}
	if c := sites["shop.example.com"]; c.Root != "/etc" {
		t.Errorf("the child's own file is not read: %+v", c)
	}

	// A configFile outside the virtual host folders is not read.
	httpd := strings.Replace(olsCyberPanelHTTPD, "  configFile              $SERVER_ROOT/conf/vhosts/$VH_NAME/vhost.conf\n  allowSymbolLink         1\n  enableScript            1\n  restrained              1\n}\n\nlistener SSL",
		"  configFile              /home/$VH_NAME/vhost.conf\n}\n\nlistener SSL", 1)
	s := olsSites(t, olsAnswer(olsServerConfig, httpd, "/home/example.com/vhost.conf", olsCyberPanelMaster))["example.com"]
	want := olsAt(t, olsServerConfig, httpd, "virtualHost example.com") + ": The virtual host's settings are in /home/example.com/vhost.conf, which is not a file Sifruno reads (/usr/local/lsws/conf/vhosts/NAME/vhost.conf or vhconf.conf), so what the website does is not known."
	if items(s.Refused) != want || len(s.Names) != 4 || s.Root != "" {
		t.Errorf("outside file = %+v\n%s", s, items(s.Refused))
	}
}

// FuzzOLS feeds the parser an arbitrary virtual host file and an
// arbitrary httpd_config.conf. It may not panic, and what it gives stays
// in its bounds: clean absolute paths, plain one-line texts, and no more
// names, items or PHP lines than it reads.
func FuzzOLS(f *testing.F) {
	f.Add(olsCyberPanelMaster, olsCyberPanelHTTPD)
	f.Add(olsExample, "virtualHost Example{\n vhRoot $SERVER_ROOT/Example/\n configFile $SERVER_ROOT/conf/vhosts/example.com/vhost.conf\n listeners L\n}\n")
	f.Add("docRoot $VH_ROOT/../../x\nrules <<<E\n{\n}\nE\ncontext /a {\n type proxy\n}\n", "virtualHost a/../b {\n vhRoot /home/$VH_NAME\n configFile $SERVER_ROOT/conf/vhosts/example.com/vhost.conf\n}\nlistener L {\nmap a/../b *, x\n}\n")
	f.Fuzz(func(t *testing.T, vhost, httpd string) {
		sites, err := ParseOLS(olsAnswer(olsServerConfig, httpd, olsMasterFile, vhost))
		if err != nil {
			return
		}
		for _, s := range sites {
			for _, p := range []string{s.Root, s.PHPPath} {
				if p != "" && (p[0] != '/' || path.Clean(p) != p) {
					t.Fatalf("an unclean path %q", p)
				}
			}
			if s.TLS != nil {
				for _, p := range []string{s.TLS.Certificate, s.TLS.Key} {
					if p != "" && (p[0] != '/' || path.Clean(p) != p) {
						t.Fatalf("an unclean path %q", p)
					}
				}
			}
			if len(s.Names) > 2*maxOLSNames || len(s.Refused) > maxOLSItems || len(s.Notes) > maxOLSItems || len(s.PHP) > MaxPoolPHPLines {
				t.Fatalf("over its bounds: %d names, %d refused, %d notes, %d php lines", len(s.Names), len(s.Refused), len(s.Notes), len(s.PHP))
			}
			if s.User != "" && !ValidSystemUser(s.User) {
				t.Fatalf("a user %q", s.User)
			}
			for _, i := range append(slices.Clone(s.Refused), s.Notes...) {
				if strings.ContainsAny(i.Text+i.Where, "\x00\r\n\t") || i.Text == "" {
					t.Fatalf("an item that is not one plain line: %+v", i)
				}
			}
		}
	})
}
