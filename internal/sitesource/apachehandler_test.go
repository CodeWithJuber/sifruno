package sitesource

import (
	"strconv"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
)

// The handler Apache's main server hands PHP files to (ApacheMain.handler
// cites how Apache merges it). The files below are the ones Ubuntu 24.04's
// libapache2-mod-php8.3 and php8.3-fpm (8.3.6) ship as
// mods-available/php8.3.load, mods-available/php8.3.conf and
// conf-available/php8.3-fpm.conf, and php.conf of
// gitlab.com/redhat/centos-stream/rpms/php, branch c9s. One comment line of
// php8.3.conf ends in a space there; the copy here drops it.

const debianModPHPLoad = "# Conflicts: php5\n# Depends: mpm_prefork\nLoadModule php_module /usr/lib/apache2/modules/libphp8.3.so\n"

const debianModPHPConf = `# Using (?:pattern) instead of (pattern) is a small optimization that
# avoid capturing the matching pattern (as $1) which isn't used here
<FilesMatch ".+\.ph(?:ar|p|tml)$">
    SetHandler application/x-httpd-php
</FilesMatch>
<FilesMatch ".+\.phps$">
    SetHandler application/x-httpd-php-source
    # Deny access to raw php sources by default
    # To re-enable it's recommended to enable access to the files
    # only in specific virtual host or directory
    Require all denied
</FilesMatch>
# Deny access to files without filename (e.g. '.php')
<FilesMatch "^\.ph(?:ar|p|ps|tml)$">
    Require all denied
</FilesMatch>

# Running PHP scripts in user directories is disabled by default
#
# To re-enable PHP in user directories comment the following lines
# (from <IfModule ...> to </IfModule>.) Do NOT set it to On as it
# prevents .htaccess files from disabling it.
<IfModule mod_userdir.c>
    <Directory /home/*/public_html>
        php_admin_flag engine Off
    </Directory>
</IfModule>
`

const debianFPMConf = `# Redirect to local php-fpm if mod_php is not available
<IfModule !mod_php8.c>
<IfModule proxy_fcgi_module>
    # Enable http authorization headers
    <IfModule setenvif_module>
    SetEnvIfNoCase ^Authorization$ "(.+)" HTTP_AUTHORIZATION=$1
    </IfModule>

    # Using (?:pattern) instead of (pattern) is a small optimization that
    # avoid capturing the matching pattern (as $1) which isn't used here
    <FilesMatch ".+\.ph(?:ar|p|tml)$">
        SetHandler "proxy:unix:/run/php/php8.3-fpm.sock|fcgi://localhost"
    </FilesMatch>
# The default configuration works for most of the installation, however it could
# be improved in various ways. One simple improvement is to not pass files that
# doesn't exist to the handler as shown below, for more configuration examples
# see https://wiki.apache.org/httpd/PHP-FPM
#    <FilesMatch ".+\.ph(?:ar|p|tml)$">
#        <If "-f %{REQUEST_FILENAME}">
#            SetHandler "proxy:unix:/run/php/php8.3-fpm.sock|fcgi://localhost"
#        </If>
#    </FilesMatch>
    <FilesMatch ".+\.phps$">
        # Deny access to raw php sources by default
        # To re-enable it's recommended to enable access to the files
        # only in specific virtual host or directory
        Require all denied
    </FilesMatch>
    # Deny access to files without filename (e.g. '.php')
    <FilesMatch "^\.ph(?:ar|p|ps|tml)$">
        Require all denied
    </FilesMatch>
</IfModule>
</IfModule>
`

const rhelPHPConf = `#
# The following lines prevent .user.ini files from being viewed by Web clients.
#
<Files ".user.ini">
    Require all denied
</Files>

#
# Allow php to handle Multiviews
#
AddType text/html .php

#
# Add index.php to the list of files that will be served as directory
# indexes.
#
DirectoryIndex index.php

#
# Redirect to local php-fpm (no mod_php in default configuration)
#
<IfModule !mod_php.c>
    # Enable http authorization headers
    SetEnvIfNoCase ^Authorization$ "(.+)" HTTP_AUTHORIZATION=$1

    <FilesMatch \.(php|phar)$>
        SetHandler "proxy:unix:/run/php-fpm/www.sock|fcgi://localhost"
    </FilesMatch>
</IfModule>

#
# mod_php is deprecated as FPM is now used by default with httpd in event mode
# mod_php is only used when explicitly enabled or httpd switch to prefork mode
#
# mod_php options
#
<IfModule  mod_php.c>
    #
    # Cause the PHP interpreter to handle files with a .php extension.
    #
    <FilesMatch \.(php|phar)$>
        SetHandler application/x-httpd-php
    </FilesMatch>

    #
    # Uncomment the following lines to allow PHP to pretty-print .phps
    # files as PHP source code:
    #
    #<FilesMatch \.phps$>
    #    SetHandler application/x-httpd-php-source
    #</FilesMatch>

    #
    # Apache specific PHP configuration options
    # those can be override in each configured vhost
    #
    php_value session.save_handler "files"
    php_value session.save_path    "/var/lib/php/session"
    php_value soap.wsdl_cache_dir  "/var/lib/php/wsdlcache"

    #php_value opcache.file_cache   "/var/lib/php/opcache"
</IfModule>
`

// rhelModPHPLoad is RHEL's conf.modules.d/20-php.conf (php.modconf, same
// source): mod_php is loaded with the prefork process model only.
const rhelModPHPLoad = "<IfModule !mod_php5.c>\n  <IfModule !mod_php7.c>\n    <IfModule prefork.c>\n      LoadModule php_module modules/libphp.so\n    </IfModule>\n  </IfModule>\n</IfModule>\n"

const (
	debianConf  = "/etc/apache2/apache2.conf"
	debianBlog  = "/etc/apache2/sites-enabled/blog.conf"
	debianFPM   = "/etc/apache2/conf-enabled/php8.3-fpm.conf"
	debianMod   = "/etc/apache2/mods-enabled/php8.3.conf"
	debianSock  = "proxy:unix:/run/php/php8.3-fpm.sock|fcgi://localhost"
	rhelBlog    = "/etc/httpd/conf.d/blog.conf"
	rhelPHP     = "/etc/httpd/conf.d/php.conf"
	rhelSock    = "proxy:unix:/run/php-fpm/www.sock|fcgi://localhost"
	blogPHPLine = "php_value memory_limit 256M"
)

// debianTop is apache2.conf's lines that read the modules, the modules'
// files, the other files and the sites, in the order Debian's has them
// (its lines 146, 147, 222 and 225).
const debianTop = "IncludeOptional mods-enabled/*.load\nIncludeOptional mods-enabled/*.conf\nIncludeOptional conf-enabled/*.conf\nIncludeOptional sites-enabled/*.conf\n"

// rhelTop is httpd.conf's lines that read conf.modules.d and conf.d.
const rhelTop = "Include conf.modules.d/*.conf\nIncludeOptional conf.d/*.conf\n"

// blogVhost is a site's virtual host with lines of its own from line 4.
func blogVhost(lines ...string) string {
	return "<VirtualHost *:80>\nServerName blog.example.test\nDocumentRoot /var/www/blog\n" + strings.Join(append(lines, ""), "\n") + "</VirtualHost>\n"
}

// confFile is one file Apache reads, at the main file's line that
// includes it.
type confFile struct {
	at         int
	file, text string
}

// loaded is Apache's list of loaded modules naming the modules given as
// shared, beside the two every httpd has built in.
func loaded(names ...string) string {
	out := "Loaded Modules:\n core_module (static)\n so_module (static)\n"
	for _, n := range names {
		out += " " + n + " (shared)\n"
	}
	return out
}

// handled reads a server whose main file (main, holding top) includes
// files in their order, with Apache's list of loaded modules mods ("" for
// none), as the move does, and gives the site of the file named site
// after Inherit.
func handled(t *testing.T, main, top string, files []confFile, mods, site string) ApacheSite {
	t.Helper()
	_, s := handledMain(t, main, top, files, mods, site)
	return s
}

// handledMain is handled with the main server it read.
func handledMain(t *testing.T, main, top string, files []confFile, mods, site string) (*ApacheMain, ApacheSite) {
	t.Helper()
	list := "Included configuration files:\n  (*) " + main + "\n"
	texts := map[string]string{main: top}
	for _, f := range files {
		list += "    (" + strconv.Itoa(f.at) + ") " + f.file + "\n"
		texts[f.file] = f.text
	}
	inc, err := ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	loadedMods := ParseApacheModules([]byte(mods))
	m, err := ParseApacheMainLoaded(inc, answerFor(inc, texts), loadedMods)
	if err != nil {
		t.Fatal(err)
	}
	sites, err := ParseApacheLoaded(site, []byte(texts[site]), loadedMods)
	if err != nil || len(sites) != 1 {
		t.Fatalf("sites %+v %v", sites, err)
	}
	m.Inherit(sites)
	return m, sites[0]
}

// lineOf is the line of text that holds s, as "FILE line N".
func lineOf(t *testing.T, file, text, s string) string {
	t.Helper()
	for i, l := range strings.Split(text, "\n") {
		if strings.Contains(l, s) {
			return file + " line " + strconv.Itoa(i+1)
		}
	}
	t.Fatalf("%s holds no %q", file, s)
	return ""
}

func phpSettingsOf(p htaccess.PHPINI) string {
	var out []string
	for _, s := range p.Settings {
		out = append(out, s.Name+"="+s.Value)
	}
	return strings.Join(out, ", ")
}

// debianFiles are Debian's files for a server with the modules' .load
// files given, mod_php's conf when modPHP, PHP-FPM's conf when fpm, and
// the blog's virtual host.
func debianFiles(loads []string, modPHP, fpm bool, vhost string) []confFile {
	var files []confFile
	for _, l := range loads {
		files = append(files, confFile{1, "/etc/apache2/mods-enabled/" + l + ".load", map[string]string{
			"mpm_prefork": "LoadModule mpm_prefork_module /usr/lib/apache2/modules/mod_mpm_prefork.so\n",
			"mpm_event":   "LoadModule mpm_event_module /usr/lib/apache2/modules/mod_mpm_event.so\n",
			"php8.3":      debianModPHPLoad,
			"proxy":       "LoadModule proxy_module /usr/lib/apache2/modules/mod_proxy.so\n",
			"proxy_fcgi":  "# Depends: proxy\nLoadModule proxy_fcgi_module /usr/lib/apache2/modules/mod_proxy_fcgi.so\n",
			"setenvif":    "LoadModule setenvif_module /usr/lib/apache2/modules/mod_setenvif.so\n",
		}[l]})
	}
	if modPHP {
		files = append(files, confFile{2, debianMod, debianModPHPConf})
	}
	if fpm {
		files = append(files, confFile{3, debianFPM, debianFPMConf})
	}
	return append(files, confFile{4, debianBlog, vhost})
}

// fpmNote is readPHP's note on a virtual host's PHP line of a site whose
// PHP the main server hands to PHP-FPM (handler, at where).
func fpmNote(handler, where string) string {
	return "the old server's own Apache configuration hands PHP files to PHP-FPM (" + handler + ", " + where + "), which does not read Apache's PHP lines, and mod_php runs only the scripts handed to it, so the line did nothing on the old server. It is not carried."
}

// Debian with mod_php and PHP-FPM both enabled: mods-enabled/php8.3.conf
// hands PHP files to mod_php, and conf-enabled/php8.3-fpm.conf, read
// after it, to PHP-FPM, so PHP-FPM ran the site's PHP (the <FilesMatch>
// read last wins, and <IfModule !mod_php8.c> names no module). The
// virtual host's php_value did nothing there. With PHP-FPM alone the same.
func TestMainServerFPMWinsOnDebian(t *testing.T) {
	vhost := blogVhost(blogPHPLine)
	fpmAt := lineOf(t, debianFPM, debianFPMConf, "SetHandler")
	for name, files := range map[string][]confFile{
		"mod_php and PHP-FPM": debianFiles([]string{"mpm_prefork", "php8.3", "proxy", "proxy_fcgi", "setenvif"}, true, true, vhost),
		"PHP-FPM only":        debianFiles([]string{"mpm_event", "proxy", "proxy_fcgi", "setenvif"}, false, true, vhost),
	} {
		mods := loaded("mpm_event_module", "proxy_module", "proxy_fcgi_module", "setenvif_module")
		if strings.HasPrefix(name, "mod_php") {
			mods = loaded("mpm_prefork_module", "php_module", "proxy_module", "proxy_fcgi_module", "setenvif_module")
		}
		s := handled(t, debianConf, debianTop, files, mods, debianBlog)
		if s.PHPHandler != debianSock || s.PHPSource != "php8.3-fpm" || s.ModPHP != "" || s.PHPValue.ModPHP || len(s.PHPValue.Settings) != 0 {
			t.Errorf("%s: handler %q source %q mod_php %q %v settings %q", name, s.PHPHandler, s.PHPSource, s.ModPHP, s.PHPValue.ModPHP, phpSettingsOf(s.PHPValue))
		}
		want := debianBlog + " line 4: php_value memory_limit: " + fpmNote(debianSock, fpmAt)
		if notes := items(s.Notes); notes != want {
			t.Errorf("%s: notes\n%s\nwant\n%s", name, notes, want)
		}
		site := ServerSites(nil, []ApacheSite{s}, nil)[0]
		if site.PHPPass != debianSock || site.ModPHP != "" || !site.ReadsUserINI() {
			t.Errorf("%s: site %+v", name, site)
		}
	}
}

// Debian with mod_php alone: the site's PHP ran in mod_php, so its
// php_value carries, and ModPHP names the main server's line, which keeps
// ResolvePHP from taking a PHP-FPM pool for it. A virtual host's own
// PHP-FPM handler outside a <Files> section lost to the main server's
// <FilesMatch>, which Apache applies after it: a note says so.
func TestMainServerModPHPOnDebian(t *testing.T) {
	modAt := lineOf(t, debianMod, debianModPHPConf, "SetHandler application/x-httpd-php")
	sectionAt := lineOf(t, debianMod, debianModPHPConf, `<FilesMatch ".+\.ph(?:ar`)
	mods := loaded("mpm_prefork_module", "php_module")
	own := `SetHandler "proxy:unix:/run/php/php8.2-fpm.sock|fcgi://localhost"`
	for name, vhost := range map[string]string{
		"no handler of its own":      blogVhost(blogPHPLine),
		"its own handler outside":    blogVhost(blogPHPLine, own),
		"its own handler in its dir": blogVhost(blogPHPLine, "<Directory /var/www/blog>", own, "</Directory>"),
	} {
		s := handled(t, debianConf, debianTop, debianFiles([]string{"mpm_prefork", "php8.3"}, true, false, vhost), mods, debianBlog)
		if s.ModPHP != modAt || s.PHPHandler != "" || s.PHPSource != "php8.3-fpm" || !s.PHPValue.ModPHP || phpSettingsOf(s.PHPValue) != "memory_limit=256M" {
			t.Errorf("%s: handler %q source %q mod_php %q %v settings %q", name, s.PHPHandler, s.PHPSource, s.ModPHP, s.PHPValue.ModPHP, phpSettingsOf(s.PHPValue))
		}
		notes := items(s.Notes)
		lost := "SetHandler proxy:unix:/run/php/php8.2-fpm.sock|fcgi://localhost: Apache's main server hands PHP files to application/x-httpd-php in <FilesMatch .+\\.ph(?:ar|p|tml)$> (" + sectionAt + "), which Apache applies after the virtual host's lines outside such a section, so this line did not hand the website's PHP files to its handler."
		if strings.Contains(vhost, own) != strings.Contains(notes, lost) || strings.Contains(notes, "is not carried") || strings.Contains(notes, "PHP-FPM (") {
			t.Errorf("%s: notes\n%s", name, notes)
		}
		site := ServerSites(nil, []ApacheSite{s}, nil)[0]
		// mod_php's version is its library's (libphp8.3.so), not the only
		// PHP-FPM's.
		site.ResolvePHP([]FPMPool{{File: "/etc/php/8.2/fpm/pool.d/www.conf", Name: "www", Listen: []string{"/run/php/php8.2-fpm.sock"}, Version: "8.2"}}, map[string]string{"/usr/sbin/php-fpm8.2": "8.2"})
		if site.ModPHP != modAt || site.Pool != "" || site.PHPSource != "php8.3-fpm" || site.PHPPass != "" || site.ReadsUserINI() {
			t.Errorf("%s: resolved %+v", name, site)
		}
	}
}

// A mod_php site whose library names no version (RHEL's modules/libphp.so),
// and whose version no package named (ModPHPPackage, which these sites
// were not given: modphpversion_test.go), takes the old server's PHP-FPM
// version of the module's major version when there is one only, with a
// note to check it; otherwise none, and the note says the version is not
// known. Without the module's major version (Apache did not list its
// modules) every PHP-FPM counts. A site whose virtual host's own PHP lines
// alone show mod_php (PHPValue.ModPHP) falls back the same way, with the
// same note; it may still take the server's only pool, whose settings the
// plan says did not run it.
func TestModPHPVersionFromTheServersPHPFPM(t *testing.T) {
	for _, tc := range []struct {
		name     string
		major    int
		versions map[string]string
		source   string
		note     string
	}{
		{"RHEL, one PHP", 8, map[string]string{"/usr/sbin/php-fpm": "8.3"}, "php8.3-fpm", "The website's PHP ran in Apache's mod_php. The file Apache loads it from does not name its version. The old server's PHP-FPM is PHP 8.3, the only one of that major version, so that is taken as the website's version: check that mod_php was PHP 8.3 too (php -v on the old server) before cutover."},
		{"one of the same major", 8, map[string]string{"/usr/sbin/php-fpm7.4": "7.4", "/usr/sbin/php-fpm8.2": "8.2"}, "php8.2-fpm", "PHP-FPM is PHP 8.2, the only one"},
		{"another major", 7, map[string]string{"/usr/sbin/php-fpm": "8.3"}, "", "The file Apache loads it from does not name its version. The old server's PHP-FPM programs are PHP 8.3, none of them PHP 7, the module's major version, so which PHP version the website ran is not known, and this server's default PHP version is taken."},
		{"two of the same major", 8, map[string]string{"/usr/sbin/php-fpm8.2": "8.2", "/usr/sbin/php-fpm8.3": "8.3"}, "", "The old server's PHP-FPM programs are PHP 8.2, 8.3, more than one of that major version, so which PHP version the website ran is not known, and this server's default PHP version is taken."},
		{"no PHP-FPM", 8, nil, "", "The old server runs no PHP-FPM whose version Sifruno could read either, so which PHP version the website ran is not known, and this server's default PHP version is taken."},
		{"no list, one PHP", 0, map[string]string{"/usr/sbin/php-fpm": "8.3"}, "php8.3-fpm", "The website's PHP ran in Apache's mod_php. The file Apache loads it from does not name its version. The old server's PHP-FPM is PHP 8.3, the only one it runs, so that is taken as the website's version: check that mod_php was PHP 8.3 too (php -v on the old server) before cutover."},
		{"no list, two PHP", 0, map[string]string{"/usr/sbin/php-fpm7.4": "7.4", "/usr/sbin/php-fpm8.3": "8.3"}, "", "The website's PHP ran in Apache's mod_php. The file Apache loads it from does not name its version. The old server's PHP-FPM programs are PHP 7.4, 8.3, more than one, so which PHP version the website ran is not known, and this server's default PHP version is taken. Check the old server's (php -v there) and set the same here before cutover."},
	} {
		for _, s := range []ServerSite{
			{Server: "apache", ModPHP: "/etc/httpd/conf.d/php.conf line 42", modPHP: tc.major, Where: "/etc/httpd/conf.d/blog.conf line 1"},
			{Server: "apache", PHPValue: htaccess.PHPINI{ModPHP: true}, modPHP: tc.major, Where: "/etc/httpd/conf.d/blog.conf line 1"},
		} {
			s.ResolvePHP([]FPMPool{{File: "/etc/php-fpm.d/www.conf", Name: "www", Listen: []string{"/run/php-fpm/www.sock"}}}, tc.versions)
			pool := ""
			if s.ModPHP == "" {
				pool = "/etc/php-fpm.d/www.conf [www]"
			}
			if s.PHPSource != tc.source || s.Pool != pool || len(s.Notes) != 1 || s.Notes[0].Part != "info" || s.Notes[0].Where != s.Where || !strings.Contains(s.Notes[0].Text, tc.note) {
				t.Errorf("%s (mod_php %q): source %q pool %q notes:\n%s", tc.name, s.ModPHP, s.PHPSource, s.Pool, items(s.Notes))
			}
		}
	}
	// A version its virtual host named stays, with no note.
	for _, s := range []ServerSite{
		{Server: "apache", ModPHP: "/etc/httpd/conf.d/php.conf line 42", modPHP: 8, PHPSource: "php8.1-fpm"},
		{Server: "apache", PHPValue: htaccess.PHPINI{ModPHP: true}, modPHP: 8, PHPSource: "php8.1-fpm"},
	} {
		if s.ResolvePHP(nil, map[string]string{"/usr/sbin/php-fpm": "8.3"}); s.PHPSource != "php8.1-fpm" || len(s.Notes) != 0 {
			t.Errorf("named (mod_php %q): source %q notes:\n%s", s.ModPHP, s.PHPSource, items(s.Notes))
		}
	}
}

// RHEL's php.conf hands PHP files to PHP-FPM inside <IfModule !mod_php.c>
// and to mod_php inside <IfModule mod_php.c>; the list of loaded modules
// decides which held, and 20-php.conf loads mod_php only with prefork,
// which Apache read before conf.d.
func TestMainServerOnRHEL(t *testing.T) {
	vhost := blogVhost(blogPHPLine)
	files := func(mpm string) []confFile {
		return []confFile{
			{1, "/etc/httpd/conf.modules.d/00-mpm.conf", "LoadModule " + mpm + " modules/mod_" + strings.TrimSuffix(mpm, "_module") + ".so\n"},
			{1, "/etc/httpd/conf.modules.d/00-proxy.conf", "LoadModule proxy_module modules/mod_proxy.so\nLoadModule proxy_fcgi_module modules/mod_proxy_fcgi.so\n"},
			{1, "/etc/httpd/conf.modules.d/20-php.conf", rhelModPHPLoad},
			// conf.d/blog.conf comes before conf.d/php.conf: where the
			// virtual host stands does not matter.
			{2, rhelBlog, vhost},
			{2, rhelPHP, rhelPHPConf},
		}
	}
	s := handled(t, "/etc/httpd/conf/httpd.conf", rhelTop, files("mpm_event_module"), loaded("mpm_event_module", "proxy_module", "proxy_fcgi_module", "setenvif_module"), rhelBlog)
	fpmAt := lineOf(t, rhelPHP, rhelPHPConf, "SetHandler \"proxy:unix")
	if s.PHPHandler != rhelSock || s.PHPSource != "" || s.ModPHP != "" || s.PHPValue.ModPHP {
		t.Errorf("without mod_php: handler %q source %q mod_php %q %v", s.PHPHandler, s.PHPSource, s.ModPHP, s.PHPValue.ModPHP)
	}
	if notes, want := items(s.Notes), rhelBlog+" line 4: php_value memory_limit: "+fpmNote(rhelSock, fpmAt); notes != want {
		t.Errorf("without mod_php: notes\n%s\nwant\n%s", notes, want)
	}

	s = handled(t, "/etc/httpd/conf/httpd.conf", rhelTop, files("mpm_prefork_module"), loaded("mpm_prefork_module", "proxy_module", "proxy_fcgi_module", "setenvif_module", "php_module"), rhelBlog)
	modAt := lineOf(t, rhelPHP, rhelPHPConf, "SetHandler application/x-httpd-php")
	// php.conf's session and WSDL cache lines name the old server's own
	// folders: named, not carried (apachemainphp_test.go).
	own := lineOf(t, rhelPHP, rhelPHPConf, "php_value session.save_handler") + ": Apache's main server on the old server told PHP where the old server keeps its error log, sessions, caches or temporary files (session.save_handler, session.save_path, soap.wsdl_cache_dir); this server's PHP keeps the website's in folders of its own."
	if s.ModPHP != modAt || s.PHPHandler != "" || !s.PHPValue.ModPHP || phpSettingsOf(s.PHPValue) != "memory_limit=256M" || items(s.Notes) != own {
		t.Errorf("with mod_php: handler %q mod_php %q %v settings %q notes\n%s", s.PHPHandler, s.ModPHP, s.PHPValue.ModPHP, phpSettingsOf(s.PHPValue), items(s.Notes))
	}
}

// A virtual host's own <FilesMatch> section for PHP files is applied
// after the main server's, so the site keeps its own handler, as before.
func TestVirtualHostFilesMatchWinsOverTheMainServer(t *testing.T) {
	vhost := blogVhost(blogPHPLine, `<FilesMatch \.php$>`, `    SetHandler "proxy:unix:/run/php/php8.2-fpm.sock|fcgi://localhost"`, "</FilesMatch>")
	s := handled(t, debianConf, debianTop, debianFiles([]string{"mpm_event", "proxy", "proxy_fcgi"}, false, true, vhost), loaded("mpm_event_module", "proxy_module", "proxy_fcgi_module"), debianBlog)
	if s.PHPHandler != "proxy:unix:/run/php/php8.2-fpm.sock|fcgi://localhost" || s.PHPSource != "php8.2-fpm" || s.ModPHP != "" {
		t.Errorf("handler %q source %q mod_php %q", s.PHPHandler, s.PHPSource, s.ModPHP)
	}
	if notes := items(s.Notes); strings.Contains(notes, "own Apache configuration") || !strings.Contains(notes, "the virtual host hands the website's PHP to PHP-FPM (proxy:unix:/run/php/php8.2-fpm.sock") {
		t.Errorf("notes\n%s", notes)
	}
}

// An <IfModule> Sifruno cannot decide leaves the site's PHP as its virtual
// host alone shows it, with a note naming the main server's line and why:
// a module whose source file name Sifruno does not map, one whose
// LoadModule Apache reads after the section (so the section did not hold
// there, but Sifruno does not take that for certain), and a list of
// loaded modules the old server did not give.
func TestMainServerHandlerNotKnown(t *testing.T) {
	vhost := blogVhost(blogPHPLine)
	proxy := confFile{1, "/etc/apache2/mods-enabled/proxy.load", "LoadModule proxy_module /usr/lib/apache2/modules/mod_proxy.so\n"}
	proxyFCGI := confFile{1, "/etc/apache2/mods-enabled/proxy_fcgi.load", "LoadModule proxy_fcgi_module /usr/lib/apache2/modules/mod_proxy_fcgi.so\n"}
	wrapped := "<IfModule mod_foo.c>\n" + debianFPMConf + "</IfModule>\n"
	known := loaded("mpm_event_module", "proxy_module", "proxy_fcgi_module", "foo_module")
	for _, tc := range []struct {
		name, conf string
		files      []confFile
		mods       string
		why        string
	}{
		{"a module Sifruno cannot name", wrapped,
			[]confFile{proxy, proxyFCGI, {3, debianFPM, wrapped}, {4, debianBlog, vhost}}, known,
			"<IfModule mod_foo.c> (" + debianFPM + " line 1), which Apache reads only when that module is loaded (or, with !, is not), and Sifruno cannot tell that module from the old server's list of loaded modules (httpd -M), so whether the line applied is not known."},
		// proxy_fcgi's LoadModule stands in a file Apache reads after the
		// PHP-FPM file.
		{"a module loaded after the section", debianFPMConf,
			[]confFile{proxy, {3, debianFPM, debianFPMConf}, {3, "/etc/apache2/conf-enabled/zz-late.conf", proxyFCGI.text}, {4, debianBlog, vhost}}, known,
			"<IfModule proxy_fcgi_module> (" + debianFPM + " line 3), which Apache reads only when that module is loaded (or, with !, is not), and the old server's list of loaded modules (httpd -M) names it, and Sifruno did not read the LoadModule line that loads it before this section, so whether the line applied is not known."},
		{"no list of loaded modules", debianFPMConf,
			[]confFile{proxy, proxyFCGI, {3, debianFPM, debianFPMConf}, {4, debianBlog, vhost}}, "",
			"<IfModule !mod_php8.c> (" + debianFPM + " line 2), which Apache reads only when that module is loaded (or, with !, is not), and the old server's Apache did not list the modules it loads (httpd -M), so whether the line applied is not known."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := handled(t, debianConf, debianTop, tc.files, tc.mods, debianBlog)
			if s.PHPHandler != "" || s.ModPHP != "" || !s.PHPValue.ModPHP || phpSettingsOf(s.PHPValue) != "memory_limit=256M" {
				t.Errorf("handler %q mod_php %q %v settings %q", s.PHPHandler, s.ModPHP, s.PHPValue.ModPHP, phpSettingsOf(s.PHPValue))
			}
			at := lineOf(t, debianFPM, tc.conf, "SetHandler")
			section := lineOf(t, debianFPM, tc.conf, "<FilesMatch")
			want := at + ": SetHandler " + debianSock + ": Apache's main server sets this in <FilesMatch .+\\.ph(?:ar|p|tml)$> (" + section + "), inside " + tc.why + handlerAdvice
			if notes := items(s.Notes); notes != want {
				t.Errorf("notes\n%s\nwant\n%s", notes, want)
			}
		})
	}
}

// A PHP handler line the main server sets in a <Directory>, <Location> or
// <If> section, or in a <Files> section for some PHP files only, may hold
// for the site's files: the site keeps what its virtual host shows, with a
// note. One in a <Directory> loses to the main server's <FilesMatch> for
// every PHP file, which Apache applies after it, and a <Location> for the
// server's status page names no PHP handler: neither changes anything.
func TestMainServerHandlerInSections(t *testing.T) {
	vhost := blogVhost(blogPHPLine)
	after := strconv.Itoa(strings.Count(debianFPMConf, "\n") + 1)
	for _, tc := range []struct {
		name, conf, handler, note string
	}{
		{"Location for the status page", "<Location /server-status>\n    SetHandler server-status\n</Location>\n" + debianFPMConf, debianSock, ""},
		{"Directory after FilesMatch", debianFPMConf + "<Directory /var/www>\n    SetHandler application/x-httpd-php\n</Directory>\n", debianSock, ""},
		{"Directory alone", "<Directory /var/www>\n    SetHandler application/x-httpd-php\n</Directory>\n", "", "in <Directory /var/www> (" + debianFPM + " line 1), which applies to the files below that folder only"},
		{"Location", debianFPMConf + "<Location />\n    SetHandler application/x-httpd-php\n</Location>\n", "", "in <Location /> (" + debianFPM + " line " + after + "), which Apache applies after every <Files> section"},
		{"Files for one PHP file", debianFPMConf + "<Files wp-login.php>\n    SetHandler application/x-httpd-php\n</Files>\n", "", "in <Files wp-login.php> (" + debianFPM + " line " + after + "), which may name some PHP files and not others"},
		{"FilesMatch in a Directory", debianFPMConf + "<Directory /var/www>\n<FilesMatch \\.php$>\n    SetHandler application/x-httpd-php\n</FilesMatch>\n</Directory>\n", "", "in <FilesMatch \\.php$> (" + debianFPM + " line " + strconv.Itoa(strings.Count(debianFPMConf, "\n")+2) + ") within <Directory /var/www> (" + debianFPM + " line " + after + ")"},
	} {
		files := []confFile{
			{1, "/etc/apache2/mods-enabled/proxy.load", "LoadModule proxy_module /usr/lib/apache2/modules/mod_proxy.so\n"},
			{1, "/etc/apache2/mods-enabled/proxy_fcgi.load", "LoadModule proxy_fcgi_module /usr/lib/apache2/modules/mod_proxy_fcgi.so\n"},
			{3, debianFPM, tc.conf},
			{4, debianBlog, vhost},
		}
		s := handled(t, debianConf, debianTop, files, loaded("mpm_event_module", "proxy_module", "proxy_fcgi_module"), debianBlog)
		notes := items(s.Notes)
		if s.PHPHandler != tc.handler || strings.Count(notes, "\n") != 0 || tc.note != "" && (!s.PHPValue.ModPHP || !strings.Contains(notes, "SetHandler application/x-httpd-php: Apache's main server sets this "+tc.note) || !strings.HasSuffix(notes, handlerAdvice)) {
			t.Errorf("%s: handler %q mod_php %v notes\n%s", tc.name, s.PHPHandler, s.PHPValue.ModPHP, notes)
		}
	}
}

// A file the virtual host includes may set its own handler, which apacheSite
// does not read: the site keeps what its virtual host shows, with a note.
func TestVirtualHostIncludedHandler(t *testing.T) {
	vhost := blogVhost(blogPHPLine, "IncludeOptional /etc/apache2/blog-php.conf")
	files := []confFile{
		{1, "/etc/apache2/mods-enabled/proxy.load", "LoadModule proxy_module /usr/lib/apache2/modules/mod_proxy.so\n"},
		{1, "/etc/apache2/mods-enabled/proxy_fcgi.load", "LoadModule proxy_fcgi_module /usr/lib/apache2/modules/mod_proxy_fcgi.so\n"},
		{3, debianFPM, debianFPMConf},
		{4, debianBlog, vhost},
	}
	list := "Included configuration files:\n  (*) " + debianConf + "\n"
	texts := map[string]string{debianConf: debianTop, "/etc/apache2/blog-php.conf": "<FilesMatch \\.php$>\n    SetHandler application/x-httpd-php\n</FilesMatch>\n"}
	for _, f := range files {
		list += "    (" + strconv.Itoa(f.at) + ") " + f.file + "\n"
		texts[f.file] = f.text
	}
	list += "      (5) /etc/apache2/blog-php.conf\n"
	inc, err := ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	mods := ParseApacheModules([]byte(loaded("mpm_event_module", "proxy_module", "proxy_fcgi_module")))
	m, err := ParseApacheMainLoaded(inc, answerFor(inc, texts), mods)
	if err != nil {
		t.Fatal(err)
	}
	sites, err := ParseApacheLoaded(debianBlog, []byte(vhost), mods)
	if err != nil {
		t.Fatal(err)
	}
	m.Inherit(sites)
	s := sites[0]
	notes := items(s.Notes)
	if s.PHPHandler != "" || !s.PHPValue.ModPHP || !strings.Contains(notes, "/etc/apache2/blog-php.conf line 2: The virtual host includes /etc/apache2/blog-php.conf, whose SetHandler application/x-httpd-php may hand the website's PHP files to a handler of its own."+vhostHandlerNote) {
		t.Errorf("handler %q mod_php %v notes\n%s", s.PHPHandler, s.PHPValue.ModPHP, notes)
	}
}

// ParseApacheModules keeps each module's name, and moduleName finds the
// module an <IfModule> names: its name exactly, or a source file name
// whose module is certain; mod_php8.c names none. A list not read, or one
// made by hand, decides no name.
func TestApacheModulesNameEachModule(t *testing.T) {
	mods := ParseApacheModules([]byte(loaded("proxy_module", "proxy_fcgi_module", "php_module")))
	for name, want := range map[string]string{
		"proxy_fcgi_module": "proxy_fcgi_module", "mod_proxy_fcgi.c": "proxy_fcgi_module", "mod_php.c": "php_module",
		"mod_php7.c": "php7_module", "mod_php8.c": "", "prefork.c": "mpm_prefork_module", "foo_module": "foo_module",
		"mod_fcgid.c": "fcgid_module", "mod_ssl.c": "ssl_module",
	} {
		if id, ok := mods.moduleName(name); !ok || id != want {
			t.Errorf("%s: %q %v, want %q", name, id, ok, want)
		}
	}
	for _, name := range []string{"mod_foo.c", "mod_rewrite.c", "MOD_PROXY.C", "x/y_module"} {
		if id, ok := mods.moduleName(name); ok {
			t.Errorf("%s: %q, want not known", name, id)
		}
	}
	for _, m := range []ApacheModules{{}, {Known: true, PHP: 8}} {
		if _, ok := m.moduleName("proxy_fcgi_module"); ok {
			t.Errorf("%+v decides a name", m)
		}
	}
	if !mods.modules["core_module"] || mods.modules["proxy_module"] {
		t.Errorf("static and shared: %v", mods.modules)
	}
}

// filesFor: Debian's and RHEL's sections for PHP files name every PHP
// file, their sections for .phps and .user.ini none, and a section Sifruno
// cannot read some.
func TestFilesForPHPFiles(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want filesClass
	}{
		{"FilesMatch", []string{`.+\.ph(?:ar|p|tml)$`}, filesAll},
		{"FilesMatch", []string{`\.(inc|php[0-9]*|phtml|phps)$`}, filesAll},
		{"FilesMatch", []string{`\.(inc|php|phtml|phps|php81)$`}, filesAll},
		{"FilesMatch", []string{`\.(php|phar)$`}, filesAll},
		{"FilesMatch", []string{`\.php$`}, filesAll},
		{"FilesMatch", []string{`(?i)\.php$`}, filesAll},
		{"FilesMatch", []string{`\.php`}, filesAll},
		{"FilesMatch", []string{`^.*$`}, filesAll},
		{"FilesMatch", []string{`.+\.phps$`}, filesNone},
		{"FilesMatch", []string{`\.(txt|html?)$`}, filesNone},
		{"FilesMatch", []string{`^\.ph(?:ar|p|ps|tml)$`}, filesSome},
		{"FilesMatch", []string{`wp-login\.php$`}, filesSome},
		{"FilesMatch", []string{`\.PHP$`}, filesSome},
		{"FilesMatch", []string{`\.php\b`}, filesSome},
		{"FilesMatch", []string{`^(?!x).*\.php$`}, filesSome},
		{"FilesMatch", []string{`\\.php$`}, filesSome},
		{"FilesMatch", []string{`${PHP}`}, filesSome},
		{"Files", []string{"~", `\.php$`}, filesAll},
		{"Files", []string{"*.php"}, filesAll},
		{"Files", []string{"*"}, filesAll},
		{"Files", []string{"*.txt"}, filesNone},
		{"Files", []string{".user.ini"}, filesNone},
		{"Files", []string{"index.php"}, filesSome},
		{"Files", []string{"x*.php"}, filesSome},
		{"Files", []string{"*.ph[p]"}, filesSome},
	} {
		if got := filesFor(&htaccess.Node{Kind: htaccess.KindSection, Name: tc.name, Args: tc.args}); got != tc.want {
			t.Errorf("<%s %q>: %d, want %d", tc.name, tc.args, got, tc.want)
		}
	}
}

// DirectAdmin's Apache: the main server hands PHP files to its own pool
// for its web applications with an AddHandler in a <FilesMatch>, within
// <Directory /var/www/html> as CustomBuild writes it (doApacheHostConf, in
// the build log at forum.directadmin.com/threads/66779) and outside it as
// well, and each user's virtual host hands them to the user's pool with
// an AddHandler in <If "-f %{REQUEST_FILENAME}"> within a <FilesMatch>
// (docs.directadmin.com/webservices/php/php-fpm.html). The shapes are
// theirs; the files are not copies.
const (
	daMain         = "/etc/httpd/conf/httpd.conf"
	daHostname     = "/etc/httpd/conf/extra/httpd-hostname.conf"
	daHandlers     = "/etc/httpd/conf/extra/httpd-php-handlers.conf"
	daBlog         = "/usr/local/directadmin/data/users/blog/httpd.conf"
	daTop          = "Include conf/extra/httpd-hostname.conf\nInclude conf/extra/httpd-php-handlers.conf\nInclude /usr/local/directadmin/data/users/*/httpd.conf\n"
	daWebapps      = "proxy:unix:/usr/local/php74/sockets/webapps.sock|fcgi://localhost"
	daAddWebapps   = `AddHandler "` + daWebapps + `" .inc .php .php5 .php74 .phtml`
	daMainFiles    = `<FilesMatch "\.(inc|php[0-9]*|phtml|phps)$">`
	daBlogSock     = "proxy:unix:/usr/local/php81/sockets/blog.sock|fcgi://localhost"
	daAddBlog      = `AddHandler "` + daBlogSock + `" .inc .php .phtml .php81`
	daBlogFiles    = `<FilesMatch "\.(inc|php|phtml|phps|php81)$">`
	daFileExists   = `<If "-f %{REQUEST_FILENAME}">`
	daHandlersConf = "<FilesMatch \"\\.(inc|php|php5|php7|php8|phtml|phps)$\">\n</FilesMatch>\nAddType text/html .php\n"
)

// daServer reads DirectAdmin's server whose httpd-hostname.conf holds
// hostname and whose blog virtual host holds the lines given.
func daServer(t *testing.T, hostname string, vhost ...string) ApacheSite {
	t.Helper()
	files := []confFile{{1, daHostname, hostname}, {2, daHandlers, daHandlersConf}, {3, daBlog, blogVhost(vhost...)}}
	return handled(t, daMain, daTop, files, loaded("mpm_event_module", "proxy_module", "proxy_fcgi_module"), daBlog)
}

// mainNotes are the site's notes on the main server's handler lines.
func mainNotes(s ApacheSite) string {
	var out []string
	for _, n := range s.Notes {
		if strings.Contains(n.Text, "Apache's main server") || strings.Contains(n.Text, "more lines or files") {
			out = append(out, n.Where+": "+n.Text)
		}
	}
	return strings.Join(out, "\n")
}

// The virtual host's AddHandler in <If "-f %{REQUEST_FILENAME}"> merges
// after every main-server AddHandler outside an <If>, so the user's pool
// ran the website's PHP: no note on the main server's lines, wherever they
// stand. A main-server SetHandler for PHP files still goes over it.
func TestDirectAdminVirtualHostHandlerGoesOverTheMainServers(t *testing.T) {
	inDir := "<Directory /var/www/html>\nOptions -Indexes +FollowSymLinks\nAllowOverride None\n" + daMainFiles + "\n" + daAddWebapps + "\n</FilesMatch>\n</Directory>\n"
	top := daMainFiles + "\n" + daAddWebapps + "\n</FilesMatch>\n"
	remove := "<Directory /var/www>\nRemoveHandler .php\n</Directory>\n"
	vhost := []string{daBlogFiles, daFileExists, daAddBlog, "</If>", "</FilesMatch>"}
	for name, hostname := range map[string]string{
		"in <Directory /var/www/html>": inDir,
		"in a <FilesMatch> of its own": top,
		"with a RemoveHandler":         top + remove,
	} {
		s := daServer(t, hostname, vhost...)
		if !strings.HasPrefix(s.PHPHandler, daBlogSock+" ") || s.PHPSource != "php8.1-fpm" || s.ModPHP != "" {
			t.Errorf("%s: handler %q source %q mod_php %q", name, s.PHPHandler, s.PHPSource, s.ModPHP)
		}
		if notes := mainNotes(s); notes != "" {
			t.Errorf("%s: notes\n%s", name, notes)
		}
	}

	s := daServer(t, top+daMainFiles+"\nSetHandler \""+daWebapps+"\"\n</FilesMatch>\n", vhost...)
	if s.PHPHandler != daWebapps || s.PHPSource != "php7.4-fpm" {
		t.Errorf("SetHandler: handler %q source %q", s.PHPHandler, s.PHPSource)
	}
	want := daBlog + " line 6: AddHandler " + clip(daBlogSock+" .inc .php .phtml .php81") + ": Apache's main server hands PHP files to " + daWebapps + " in <FilesMatch \\.(inc|php[0-9]*|phtml|phps)$> (" + daHostname + " line 4), which Apache applies after the virtual host's lines outside such a section, so this line did not hand the website's PHP files to its handler. Sifruno judges the website's PHP by the main server's line."
	if notes := mainNotes(s); notes != want {
		t.Errorf("SetHandler: notes\n%s\nwant\n%s", notes, want)
	}
}

// What keeps the note: a main-server AddHandler in an <If> within a
// <Files> section of a <Directory> (Apache merges such an <If> after the
// virtual host's own), and DirectAdmin's older virtual hosts, whose AddHandler stands in a <FilesMatch> only,
// where the main server's <Directory> holds the website's folder. Where
// that <Directory> is another folder, nothing of it holds for the website.
func TestMainServerAddHandlerThatMayHold(t *testing.T) {
	ifInDir := "<Directory /var/www>\n" + daMainFiles + "\n<If \"true\">\n" + daAddWebapps + "\n</If>\n</FilesMatch>\n</Directory>\n"
	dirOf := func(dir string) string {
		return "<Directory " + dir + ">\n" + daMainFiles + "\n" + daAddWebapps + "\n</FilesMatch>\n</Directory>\n"
	}
	late := []string{daBlogFiles, daFileExists, daAddBlog, "</If>", "</FilesMatch>"}
	older := []string{daBlogFiles, daAddBlog, "</FilesMatch>"}
	for _, tc := range []struct {
		name, hostname string
		vhost          []string
		line           int
	}{
		{"main <If> in a <Directory>", ifInDir, late, 4},
		{"older virtual host", dirOf("/var/www"), older, 3},
		{"older virtual host, its folder", dirOf("/var/www/blog/"), older, 3},
		// A folder below the document root holds some of the site's files.
		{"older virtual host, a folder of its own", dirOf("/var/www/blog/wp-admin"), older, 3},
	} {
		s := daServer(t, tc.hostname, tc.vhost...)
		if !strings.HasPrefix(s.PHPHandler, daBlogSock+" ") {
			t.Errorf("%s: handler %q", tc.name, s.PHPHandler)
		}
		if notes := mainNotes(s); !strings.HasPrefix(notes, daHostname+" line "+strconv.Itoa(tc.line)+": AddHandler ") || strings.Count(notes, "\n") != 0 {
			t.Errorf("%s: notes\n%s", tc.name, notes)
		}
	}
	for _, dir := range []string{"/var/www/html", "/var/www/blo", "/var/www/blog2"} {
		if notes := mainNotes(daServer(t, dirOf(dir), older...)); notes != "" {
			t.Errorf("<Directory %s>: notes\n%s", dir, notes)
		}
	}
	// A <Directory> Sifruno does not compare keeps its note.
	for _, dir := range []string{"/var/www/*", "~ ^/var/www/html"} {
		if notes := mainNotes(daServer(t, dirOf(dir), older...)); notes == "" {
			t.Errorf("<Directory %s>: no note", dir)
		}
	}
}

func TestLateSections(t *testing.T) {
	section := func(name string, args ...string) *htaccess.Node {
		return &htaccess.Node{Kind: htaccess.KindSection, Name: name, Args: args}
	}
	all := section("FilesMatch", `\.(inc|php|phtml|phps|php81)$`)
	exists := section("If", "-f %{REQUEST_FILENAME}")
	for _, tc := range []struct {
		name     string
		sections []*htaccess.Node
		want     bool
	}{
		{"FilesMatch If", []*htaccess.Node{all, exists}, true},
		{"If", []*htaccess.Node{exists}, true},
		{"FilesMatch", []*htaccess.Node{all}, false},
		{"none", nil, false},
		{"some PHP files", []*htaccess.Node{section("FilesMatch", `wp-login\.php$`), exists}, false},
		{"Directory", []*htaccess.Node{section("Directory", "/var/www/blog"), exists}, false},
		{"Location", []*htaccess.Node{section("Location", "/"), exists}, false},
		{"another condition", []*htaccess.Node{all, section("If", "%{HTTP_HOST} == 'blog.example.test'")}, false},
		{"ElseIf", []*htaccess.Node{all, section("ElseIf", "-f %{REQUEST_FILENAME}")}, false},
	} {
		if got := lateSections(tc.sections); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
