package sitesource

import (
	"cmp"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
)

// modPHPVhost is a virtual host whose website's PHP is mod_php: it hands
// PHP files to mod_php's own handler, and Apache took its top-level PHP
// lines. The <Directory> line is for one folder, and the <IfModule> line
// applied as a top-level one: PHP 8's module, the one PHP version's the
// virtual host names, was loaded.
const modPHPVhost = `<VirtualHost *:80>
    ServerName blog.example.test
    DocumentRoot /var/www/blog
    php_value memory_limit 111M
    php_admin_value max_execution_time 17
    php_flag display_errors off
    php_admin_value open_basedir /var/www/blog:/tmp
    php_admin_value auto_prepend_file /var/www/blog/waf.php
    <Directory /var/www/blog/sub>
        php_value memory_limit 133M
    </Directory>
    <IfModule mod_php.c>
        php_value upload_max_filesize 64M
    </IfModule>
    <FilesMatch \.php$>
        SetHandler application/x-httpd-php
    </FilesMatch>
</VirtualHost>
`

func TestModPHPVirtualHostCarriesItsTopLevelPHPLines(t *testing.T) {
	const file = "/etc/httpd/conf.d/blog.conf"
	sites, err := ParseApache(file, []byte(modPHPVhost))
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	a := sites[0]
	want := []htaccess.PHPSetting{
		{File: file, Line: 4, Name: "memory_limit", Value: "111M"},
		{File: file, Line: 5, Name: "max_execution_time", Value: "17", Admin: true},
		{File: file, Line: 6, Name: "display_errors", Value: "off", Flag: true},
		{File: file, Line: 13, Name: "upload_max_filesize", Value: "64M"},
	}
	if !a.PHPValue.ModPHP || !reflect.DeepEqual(a.PHPValue.Settings, want) || len(a.Refused) != 0 {
		t.Fatalf("settings\n%+v\nwant\n%+v\nrefused %+v", a.PHPValue.Settings, want, a.Refused)
	}
	if len(a.PHPValue.AdminNotCarried) != 1 || a.PHPValue.AdminNotCarried[0].Directive != "open_basedir" {
		t.Fatalf("locked, not carried: %+v", a.PHPValue.AdminNotCarried)
	}
	if len(a.PHPValue.Warnings) != 1 || a.PHPValue.Warnings[0].Line != 8 || a.PHPValue.Warnings[0].Directive != "auto_prepend_file" {
		t.Fatalf("warnings %+v", a.PHPValue.Warnings)
	}
	notes := items(a.Notes)
	for _, line := range []string{
		file + " line 7: The PHP setting open_basedir in the website's virtual host is not carried: open_basedir is a security setting this server keeps for itself; a website does not set it here.",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("notes lack %q:\n%s", line, notes)
		}
	}
	if n := strings.Count(notes, "\n") + 1; n != 1 {
		t.Errorf("%d notes:\n%s", n, notes)
	}
	// The <Directory> line for one folder is kept for that folder.
	if got := folderLinesText(a.FolderPHP); got != "/sub/ 10 memory_limit=133M" {
		t.Errorf("folder lines %q", got)
	}
	// The site hands them on to the move.
	site := siteNamed(t, ServerSites(nil, sites, nil), "blog.example.test")
	if !site.PHPValue.ModPHP || !reflect.DeepEqual(site.PHPValue.Settings, want) || !site.Movable() {
		t.Fatalf("site %+v", site)
	}
}

// A site whose virtual host hands PHP to PHP-FPM never had its PHP lines
// applied: mod_php declines a request handed to another handler, and
// PHP-FPM does not read Apache's configuration.
func TestPHPFPMVirtualHostsPHPLinesDidNothing(t *testing.T) {
	const file = "/etc/httpd/conf.d/blog.conf"
	vhost := strings.Replace(modPHPVhost, "SetHandler application/x-httpd-php", `SetHandler "proxy:unix:/run/php-fpm/www.sock|fcgi://localhost"`, 1)
	sites, err := ParseApache(file, []byte(vhost))
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	a := sites[0]
	if !reflect.DeepEqual(a.PHPValue, htaccess.PHPINI{}) || a.PHPHandler == "" || len(a.Refused) != 0 {
		t.Fatalf("site %+v", a)
	}
	notes := items(a.Notes)
	const did = ": the virtual host hands the website's PHP to PHP-FPM (proxy:unix:/run/php-fpm/www.sock|fcgi://localhost), which does not read Apache's PHP lines, and mod_php runs only the scripts handed to it, so the line did nothing on the old server. It is not carried."
	for _, line := range []string{
		file + " line 4: php_value memory_limit" + did,
		file + " line 5: php_admin_value max_execution_time" + did,
		file + " line 8: php_admin_value auto_prepend_file" + did,
		file + " line 10: php_value memory_limit" + did,
		file + " line 13: php_value upload_max_filesize" + did,
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("notes lack %q:\n%s", line, notes)
		}
	}
	if n := strings.Count(notes, "\n") + 1; n != 7 {
		t.Errorf("%d notes:\n%s", n, notes)
	}
}

// A virtual host that hands PHP files to a handler other than PHP-FPM and
// mod_php (FastCGI, CGI, suPHP, cPanel's ea-php) did not have mod_php read
// its lines; a handler for other files leaves mod_php the site's PHP.
func TestOtherPHPHandlersAreNotModPHP(t *testing.T) {
	const file = "/etc/apache2/sites-enabled/blog.conf"
	for _, tc := range []struct {
		handler string
		other   bool
	}{
		{"AddHandler fcgid-script .php", true},
		{"AddHandler cgi-script .phtml .php", true},
		{"AddHandler application/x-httpd-ea-php81 .php", true},
		{"<FilesMatch \".+\\.ph(?:ar|p|tml)$\">\n        SetHandler fcgid-script\n    </FilesMatch>", true},
		{"<Files *.php>\n        SetHandler php82-fcgi\n    </Files>", true},
		{"SetHandler fcgid-script", true},
		{"AddHandler cgi-script .cgi .pl", false},
		{"<Location /server-status>\n        SetHandler server-status\n    </Location>", false},
		{"AddHandler application/x-httpd-php .php", false},
		{"<FilesMatch \\.php$>\n        SetHandler php-script\n    </FilesMatch>", false},
	} {
		vhost := "<VirtualHost *:80>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n    php_value memory_limit 256M\n    " + tc.handler + "\n</VirtualHost>\n"
		sites, err := ParseApache(file, []byte(vhost))
		if err != nil || len(sites) != 1 {
			t.Fatalf("%s: %v %+v", tc.handler, err, sites)
		}
		a := sites[0]
		if a.PHPValue.ModPHP == tc.other {
			t.Errorf("%s: mod_php %v", tc.handler, a.PHPValue.ModPHP)
		}
		notes := items(a.Notes)
		// The handler line is the section's second line when it is in one.
		at := file + " line 5"
		if strings.Contains(tc.handler, "\n") {
			at = file + " line 6"
		}
		if tc.other && (len(a.Notes) != 1 || !strings.HasPrefix(notes, file+" line 4: php_value memory_limit: the virtual host hands PHP files to ") || !strings.Contains(notes, "("+at+"), not to mod_php, the one PHP that reads these lines, so what the line did on the old server is not known.")) {
			t.Errorf("%s: notes:\n%s", tc.handler, notes)
		}
		if !tc.other && (len(a.PHPValue.Settings) != 1 || a.PHPValue.Settings[0].Value != "256M" || len(a.Notes) != 0) {
			t.Errorf("%s: %+v\n%s", tc.handler, a.PHPValue, notes)
		}
	}
}

// Without a line for the whole site outside every condition, nothing
// shows that Apache loaded a PHP module, so no line carries: each says
// why. The <Directory> is the document root's, which applies to the whole
// site, so its line is named for its <IfModule>.
func TestPHPLinesOnlyInSectionsDoNotMakeModPHP(t *testing.T) {
	const file = "/etc/httpd/conf/plesk.conf.d/vhosts/blog.example.test.conf"
	vhost := `<VirtualHost 203.0.113.5:80>
	ServerName "blog.example.test"
	DocumentRoot "/var/www/blog"
	<IfModule mod_php7.c>
		php_admin_flag engine on
		php_admin_value memory_limit 256M
	</IfModule>
	<Directory /var/www/blog>
		<IfModule mod_php.c>
			php_admin_value max_input_vars 3000
		</IfModule>
	</Directory>
	<If "-f %{REQUEST_FILENAME}">
		php_value upload_max_filesize 32M
	</If>
</VirtualHost>
`
	sites, err := ParseApache(file, []byte(vhost))
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	a := sites[0]
	if !reflect.DeepEqual(a.PHPValue, htaccess.PHPINI{}) || len(a.Refused) != 0 {
		t.Fatalf("site %+v", a)
	}
	notes := items(a.Notes)
	for _, line := range []string{
		file + " line 5: php_admin_flag engine: it is inside <IfModule mod_php7.c> (" + file + " line 4), which Apache reads only when that module is loaded",
		file + " line 6: php_admin_value memory_limit: it is inside <IfModule mod_php7.c> (" + file + " line 4)",
		file + " line 10: php_admin_value max_input_vars: it is inside <IfModule mod_php.c> (" + file + " line 9), which Apache reads only when that module is loaded",
		file + " line 14: php_value upload_max_filesize: it is inside <If -f %{REQUEST_FILENAME}> (" + file + " line 13), so on the old server it applied there only",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("notes lack %q:\n%s", line, notes)
		}
	}
}

// engine off at the top level ran none of the website's scripts; this
// server would run them, so the site does not move.
func TestModPHPEngineOffIsRefused(t *testing.T) {
	const file = "/etc/httpd/conf.d/blog.conf"
	vhost := "<VirtualHost *:80>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n    php_admin_flag engine off\n    php_value memory_limit 256M\n</VirtualHost>\n"
	sites, err := ParseApache(file, []byte(vhost))
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	a := sites[0]
	if got := items(a.Refused); got != file+" line 4: php_admin_flag engine off: the old server's mod_php ran none of this website's PHP files (with engine off it hands each request back to Apache, which answers with the file itself), and this server would run them. Sifruno does not move a website whose scripts were off." {
		t.Fatalf("refused:\n%s", got)
	}
	if site := siteNamed(t, ServerSites(nil, sites, nil), "blog.example.test"); site.Movable() {
		t.Fatalf("site %+v moves", site)
	}
}

// phpSectionFile is the virtual host file of the cases below.
const phpSectionFile = "/etc/apache2/sites-enabled/blog.conf"

// phpSectionVhost parses a virtual host for blog.example.test whose
// DocumentRoot line names root ("-" leaves the line out, for a comment in
// its place) and whose lines from line 4 on are body.
func phpSectionVhost(t *testing.T, root string, body []string) ApacheSite {
	t.Helper()
	return phpSectionVhostLoaded(t, root, body, ApacheModules{})
}

// phpSectionVhostLoaded is phpSectionVhost on an Apache whose list of
// loaded modules said mods.
func phpSectionVhostLoaded(t *testing.T, root string, body []string, mods ApacheModules) ApacheSite {
	t.Helper()
	third := "DocumentRoot " + root
	if root == "-" {
		third = "# no DocumentRoot"
	}
	vhost := "<VirtualHost *:80>\n    ServerName blog.example.test\n    " + third + "\n    " + strings.Join(body, "\n    ") + "\n</VirtualHost>\n"
	sites, err := ParseApacheLoaded(phpSectionFile, []byte(vhost), mods)
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	return sites[0]
}

// phpSettingsText is a site's carried PHP settings, one "LINE name=value"
// each, with " locked" for a php_admin one.
func phpSettingsText(p htaccess.PHPINI) string {
	var out []string
	for _, s := range p.Settings {
		v := fmt.Sprintf("%d %s=%s", s.Line, s.Name, s.Value)
		if s.Admin {
			v += " locked"
		}
		out = append(out, v)
	}
	return strings.Join(out, ", ")
}

// The notes the cases below expect, after "LINE: ".
const (
	didNothing8 = ", which Apache skips while PHP 8's module is loaded. Apache took this virtual host's other PHP lines, so a PHP module was loaded, and the virtual host names no other PHP version's, so the line did nothing on the old server. It is not carried."
	twoVersions = " module is loaded, and this virtual host names the Apache modules of more than one PHP version. The old server's Apache did not list the modules it loads (httpd -M), so whether the line applied is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings."
	notKnownMod = ", which Apache reads only when that module is loaded (or, with !, is not), and the old server's Apache did not list the modules it loads (httpd -M; PHP 8's is php_module in mod_php.c, PHP 7's php7_module in mod_php7.c), so whether the line applied is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings."
	partOnly    = ", so on the old server it applied there only, and this server sets PHP options for the whole site. It is not carried."
	overTop     = " sets it again, and Apache applies a <Directory> section for the document root over the virtual host's own lines, wherever it stands."
	notMine     = "The PHP setting "
	// notMatched follows "php_value NAME: the virtual host sets this in
	// SECTION (WHERE)" for a <Directory> with a wildcard or a regular
	// expression, or a <DirectoryMatch> (patternDir): Apache applied it as
	// far as it matched, and Sifruno does not match it.
	notMatched = ", which names folders with a wildcard or a regular expression, and Sifruno does not match those against the website's folder, so whether the line applied to the website is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings."
	// olderPHP follows "Sifruno counts the PHP lines in the virtual
	// host's <IfModule> sections for PHP N's module, the first SECTION".
	olderPHP = ", as applied: Apache reads them only when that module is loaded, the virtual host names no other PHP version's module, and the old server's Apache did not list the modules it loads (httpd -M), so Sifruno takes the old server's PHP to be PHP %d. If it ran a later PHP, whose module has other names (PHP 8's is php_module in mod_php.c), those lines did nothing there: check the carried PHP settings before cutover."
)

// mod_php applies a line inside an <IfModule> for PHP's module as one
// outside it when that module is loaded, and a line in a <Directory>
// section for the document root or a folder above it to the whole site,
// over the virtual host's own lines and under the root .htaccess (php-src
// apache_config.c merge_php_config, Apache's "How the sections are
// merged"). Every other section and condition stays named, not carried.
// Lines are numbered from the <VirtualHost> line: the body starts at line
// 4.
func TestModPHPLinesInSectionsForTheWholeSite(t *testing.T) {
	const met = "php_value max_execution_time 21"
	const mem = "    php_value memory_limit 144M"
	at := func(line int) string { return fmt.Sprintf("%s line %d", phpSectionFile, line) }
	for _, tc := range []struct {
		name     string
		root     string
		body     []string
		modPHP   bool
		settings string
		// folders are the lines kept for one folder below the document
		// root (folderLinesText).
		folders string
		// notes are "LINE: text" for each note the site has; refused the
		// same for its one refusal.
		notes   []string
		refused string
	}{
		// <IfModule> for PHP's module, with a top-level line showing that
		// Apache had a PHP module loaded.
		{name: "IfModule php_module", body: []string{met, "<IfModule php_module>", mem, "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21, 6 memory_limit=144M"},
		{name: "IfModule mod_php.c before the top-level line, php_admin locks", body: []string{"<IfModule mod_php.c>", "    php_admin_value memory_limit 144M", "</IfModule>", met},
			modPHP: true, settings: "5 memory_limit=144M locked, 7 max_execution_time=21"},
		{name: "PHP 7's two names", body: []string{met, "<IfModule mod_php7.c>", mem, "</IfModule>", "<IfModule php7_module>", "    php_flag display_errors on", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21, 6 memory_limit=144M, 9 display_errors=on",
			notes: []string{"5: Sifruno counts the PHP lines in the virtual host's <IfModule> sections for PHP 7's module, the first <IfModule mod_php7.c> (" + at(5) + ")" + fmt.Sprintf(olderPHP, 7)}},
		{name: "PHP 5's two names", body: []string{met, "<IfModule mod_php5.c>", mem, "</IfModule>", "<IfModule php5_module>", "    php_value upload_max_filesize 64M", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21, 6 memory_limit=144M, 9 upload_max_filesize=64M",
			notes: []string{"5: Sifruno counts the PHP lines in the virtual host's <IfModule> sections for PHP 5's module, the first <IfModule mod_php5.c> (" + at(5) + ")" + fmt.Sprintf(olderPHP, 5)}},
		{name: "negated: never read on a mod_php site", body: []string{met, "<IfModule !php_module>", mem, "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"6: php_value memory_limit: it is inside <IfModule !php_module> (" + at(5) + ")" + didNothing8}},
		{name: "negated beside the same version's section", body: []string{met, "<IfModule mod_php.c>", mem, "</IfModule>", "<IfModule !mod_php.c>", "    php_value memory_limit 64M", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21, 6 memory_limit=144M",
			notes: []string{"9: php_value memory_limit: it is inside <IfModule !mod_php.c> (" + at(8) + ")" + didNothing8}},
		{name: "two PHP versions' modules: which one held is not known", body: []string{met, "<IfModule mod_php7.c>", mem, "</IfModule>", "<IfModule mod_php.c>", "    php_value memory_limit 155M", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{
				"6: php_value memory_limit: it is inside <IfModule mod_php7.c> (" + at(5) + "), which Apache reads only when PHP 7's" + twoVersions,
				"9: php_value memory_limit: it is inside <IfModule mod_php.c> (" + at(8) + "), which Apache reads only when PHP 8's" + twoVersions,
			}},
		{name: "names Apache does not match to PHP's module", body: []string{met, "<IfModule MOD_PHP.C>", mem, "</IfModule>", "<IfModule mod_php8.c>", "    php_value upload_max_filesize 64M", "</IfModule>", "<IfModule mod_rewrite.c>", "    php_value post_max_size 70M", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{
				"6: php_value memory_limit: it is inside <IfModule MOD_PHP.C> (" + at(5) + ")" + notKnownMod,
				"9: php_value upload_max_filesize: it is inside <IfModule mod_php8.c> (" + at(8) + ")" + notKnownMod,
				"12: php_value post_max_size: it is inside <IfModule mod_rewrite.c> (" + at(11) + ")" + notKnownMod,
			}},
		{name: "no line outside a condition shows a PHP module", body: []string{"<IfModule mod_php.c>", mem, "</IfModule>"},
			notes: []string{"5: php_value memory_limit: it is inside <IfModule mod_php.c> (" + at(4) + ")" + notKnownMod}},
		{name: "nested PHP module conditions", body: []string{met, "<IfModule mod_php.c>", "<IfModule php_module>", mem, "</IfModule>", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21, 7 memory_limit=144M"},
		{name: "an IfDefine inside", body: []string{met, "<IfModule mod_php.c>", "<IfDefine FOO>", mem, "</IfDefine>", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"7: php_value memory_limit: it is inside <IfDefine FOO> (" + at(6) + "), which Apache reads only when its condition holds, and whether it held on the old server is not known."}},
		{name: "an IfDefine outside", body: []string{met, "<IfDefine FOO>", "<IfModule mod_php.c>", mem, "</IfModule>", "</IfDefine>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"7: php_value memory_limit: it is inside <IfDefine FOO> (" + at(5) + "), which Apache reads only when its condition holds"}},
		{name: "negated inside the positive", body: []string{met, "<IfModule mod_php.c>", "<IfModule !mod_php.c>", mem, "</IfModule>", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"7: php_value memory_limit: it is inside <IfModule !mod_php.c> (" + at(6) + ")" + didNothing8}},
		{name: "engine off inside IfModule php_module", body: []string{met, "<IfModule php_module>", "    php_admin_flag engine off", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21",
			refused: "6: php_admin_flag engine off: the old server's mod_php ran none of this website's PHP files"},
		{name: "PHP-FPM site: the lines did nothing", body: []string{"<FilesMatch \\.php$>", "    SetHandler \"proxy:unix:/run/php-fpm/www.sock|fcgi://localhost\"", "</FilesMatch>", met, "<IfModule mod_php.c>", mem, "</IfModule>", "<Directory /var/www/blog>", "    php_value upload_max_filesize 64M", "</Directory>"},
			notes: []string{
				"7: php_value max_execution_time: the virtual host hands the website's PHP to PHP-FPM",
				"9: php_value memory_limit: the virtual host hands the website's PHP to PHP-FPM",
				"12: php_value upload_max_filesize: the virtual host hands the website's PHP to PHP-FPM",
			}},

		// The document root's <Directory> section.
		{name: "Directory for the document root alone", body: []string{"<Directory /var/www/blog>", mem, "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M"},
		{name: "Directory after a top-level line", body: []string{"php_value memory_limit 111M", "<Directory /var/www/blog>", mem, "</Directory>"},
			modPHP: true, settings: "6 memory_limit=144M",
			notes: []string{"4: " + notMine + "memory_limit in the website's virtual host is not carried: line 6 in <Directory /var/www/blog> (line 5)" + overTop}},
		{name: "Directory before a top-level line", body: []string{"<Directory /var/www/blog>", mem, "</Directory>", "php_value memory_limit 111M"},
			modPHP: true, settings: "5 memory_limit=144M",
			notes: []string{"7: " + notMine + "memory_limit in the website's virtual host is not carried: line 5 in <Directory /var/www/blog> (line 4)" + overTop}},
		{name: "a top-level php_admin line locks against Directory", body: []string{"php_admin_value memory_limit 155M", "<Directory /var/www/blog>", "    php_value memory_limit 66M", "    php_flag memory_limit 1", "</Directory>"},
			modPHP: true, settings: "4 memory_limit=155M locked",
			notes: []string{
				"6: " + notMine + "memory_limit in the website's virtual host is not carried: a later line of the virtual host (line 7) sets it again, and mod_php keeps the later line.",
				"7: " + notMine + "memory_limit in the website's virtual host is not carried: the virtual host locks it with a php_admin line (line 4), which a php_flag line in a <Directory> section cannot change, so the line did nothing there.",
			}},
		{name: "a Directory php_admin line over top-level lines, trailing slash", body: []string{"php_value memory_limit 66M", "<Directory /var/www/blog/>", "    php_admin_value memory_limit 155M", "    php_admin_flag display_errors off", "</Directory>", "php_admin_flag display_errors on"},
			modPHP: true, settings: "6 memory_limit=155M locked, 7 display_errors=off locked",
			notes: []string{
				"4: " + notMine + "memory_limit in the website's virtual host is not carried: line 6 in <Directory /var/www/blog/> (line 5)" + overTop,
				"9: " + notMine + "display_errors in the website's virtual host is not carried: line 7 in <Directory /var/www/blog/> (line 5)" + overTop,
			}},
		{name: "within one Directory the last line wins whatever its kind", body: []string{"php_value memory_limit 66M", "<Directory /var/www/blog>", "    php_admin_value memory_limit 155M", "    php_value memory_limit 77M", "</Directory>"},
			modPHP: true, settings: "7 memory_limit=77M",
			notes: []string{
				"4: " + notMine + "memory_limit in the website's virtual host is not carried: line 7 in <Directory /var/www/blog> (line 5)" + overTop,
				"6: " + notMine + "memory_limit in the website's virtual host is not carried: a later line of the virtual host (line 7) sets it again, and mod_php keeps the later line.",
			}},
		{name: "several Directory sections for the document root", root: "\"/var/www/blog\"", body: []string{"<Directory /var/www/blog>", "    php_admin_value memory_limit 155M", "</Directory>", "<Directory \"/var/www/blog/\">", "    php_value memory_limit 77M", "    php_value max_execution_time 25", "</Directory>", "<Directory /var/www/blog>", "    php_value max_execution_time 26", "</Directory>"},
			modPHP: true, settings: "5 memory_limit=155M locked, 12 max_execution_time=26",
			notes: []string{
				"8: " + notMine + "memory_limit in the website's virtual host is not carried: the virtual host locks it with a php_admin line (line 5), which a php_value line in a <Directory> section cannot change, so the line did nothing there.",
				"9: " + notMine + "max_execution_time in the website's virtual host is not carried: line 12 in a later <Directory /var/www/blog> (line 11) sets it again, and Apache applies the sections for one folder in the order they stand.",
			}},
		{name: "quotes and a trailing slash on the DocumentRoot line", root: "\"/var/www/blog/\"", body: []string{"<Directory \"/var/www/blog\">", mem, "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M"},
		// A <Directory> for a folder above the document root applies to the
		// whole site too, and a path counts as Apache cleans it
		// (apachevhostdir_test.go has their cases).
		{name: "other folders", body: []string{met, "<Directory /var/www/blo>", mem, "</Directory>", "<Directory /var/www/blog/sub>", "    php_value upload_max_filesize 64M", "</Directory>", "<Directory /var/www>", "    php_value post_max_size 70M", "</Directory>"},
			modPHP: true, settings: "4 max_execution_time=21, 12 post_max_size=70M", folders: "/sub/ 9 upload_max_filesize=64M",
			notes: []string{
				"6: php_value memory_limit: it is inside <Directory /var/www/blo> (" + at(5) + ")" + partOnly,
			}},
		{name: "the document root written with //", body: []string{met, "<Directory /var/www/blog//>", mem, "</Directory>"},
			modPHP: true, settings: "4 max_execution_time=21, 6 memory_limit=144M"},
		// Apache matched these against each request's folders as far as the
		// pattern went; Sifruno does not, so whether they applied is not
		// known.
		{name: "wildcard, regular expression, DirectoryMatch", body: []string{met, "<Directory /var/www/blo*>", mem, "</Directory>", "<Directory ~ \"^/var/www/blog$\">", "    php_value upload_max_filesize 64M", "</Directory>", "<DirectoryMatch \"^/var/www/blog/?$\">", "    php_value post_max_size 70M", "</DirectoryMatch>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{
				"6: php_value memory_limit: the virtual host sets this in <Directory /var/www/blo*> (" + at(5) + ")" + notMatched,
				"9: php_value upload_max_filesize: the virtual host sets this in <Directory ~ ^/var/www/blog$> (" + at(8) + ")" + notMatched,
				"12: php_value post_max_size: the virtual host sets this in <DirectoryMatch ^/var/www/blog/?$> (" + at(11) + ")" + notMatched,
			}},
		{name: "a section inside the document root's Directory", body: []string{met, "<Directory /var/www/blog>", "<Files wp-login.php>", mem, "</Files>", "</Directory>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"7: php_value memory_limit: it is inside <Files wp-login.php> (" + at(6) + ")" + partOnly}},
		{name: "Directory inside IfModule for PHP's module, and the reverse", body: []string{"<IfModule mod_php.c>", "<Directory /var/www/blog>", mem, "</Directory>", "</IfModule>", "<Directory /var/www/blog>", "<IfModule php_module>", "    php_value upload_max_filesize 64M", "</IfModule>", "</Directory>", met},
			modPHP: true, settings: "6 memory_limit=144M, 11 upload_max_filesize=64M, 14 max_execution_time=21"},
		{name: "Directory inside another IfModule", body: []string{met, "<IfModule mod_rewrite.c>", "<Directory /var/www/blog>", mem, "</Directory>", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"7: php_value memory_limit: it is inside <IfModule mod_rewrite.c> (" + at(5) + ")" + notKnownMod}},
		{name: "no DocumentRoot in the virtual host", root: "-", body: []string{"<Directory /var/www/blog>", mem, "</Directory>"},
			notes: []string{"5: php_value memory_limit: it is inside <Directory /var/www/blog> (" + at(4) + ")" + partOnly}},
		{name: "engine off in the document root's Directory", body: []string{"<Directory /var/www/blog>", "    php_admin_flag engine off", "</Directory>"},
			modPHP:  true,
			refused: "5: php_admin_flag engine off: the old server's mod_php ran none of this website's PHP files"},
		{name: "PHP 7's IfModule with a Directory line showing the module", body: []string{"<Directory /var/www/blog>", "    " + met, "</Directory>", "<IfModule mod_php7.c>", mem, "</IfModule>"},
			modPHP: true, settings: "5 max_execution_time=21, 8 memory_limit=144M",
			notes: []string{"7: Sifruno counts the PHP lines in the virtual host's <IfModule> sections for PHP 7's module, the first <IfModule mod_php7.c> (" + at(7) + ")" + fmt.Sprintf(olderPHP, 7)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := cmp.Or(tc.root, "/var/www/blog")
			a := phpSectionVhost(t, root, tc.body)
			if a.PHPValue.ModPHP != tc.modPHP || phpSettingsText(a.PHPValue) != tc.settings {
				t.Errorf("mod_php %v, settings %q; want %v, %q", a.PHPValue.ModPHP, phpSettingsText(a.PHPValue), tc.modPHP, tc.settings)
			}
			if got := folderLinesText(a.FolderPHP); got != tc.folders {
				t.Errorf("folder lines %q, want %q", got, tc.folders)
			}
			notes := items(a.Notes)
			for _, want := range tc.notes {
				line, text, _ := strings.Cut(want, ": ")
				if !strings.Contains(notes, phpSectionFile+" line "+line+": "+text) {
					t.Errorf("notes lack line %s %q:\n%s", line, text, notes)
				}
			}
			if len(a.Notes) != len(tc.notes) {
				t.Errorf("%d notes, want %d:\n%s", len(a.Notes), len(tc.notes), notes)
			}
			// The note on what Sifruno took the old server's PHP to be
			// loses nothing, so it is information; the rest name a line
			// not carried.
			for _, n := range a.Notes {
				want := "php"
				if strings.HasPrefix(n.Text, "Sifruno counts ") {
					want = "info"
				}
				if n.Part != want {
					t.Errorf("note part %q, want %q: %s", n.Part, want, n.Text)
				}
			}
			refused := items(a.Refused)
			switch line, text, _ := strings.Cut(tc.refused, ": "); {
			case tc.refused == "" && len(a.Refused) != 0:
				t.Errorf("refused:\n%s", refused)
			case tc.refused != "" && (len(a.Refused) != 1 || !strings.HasPrefix(refused, phpSectionFile+" line "+line+": "+text)):
				t.Errorf("refused:\n%s\nwant line %s %q", refused, line, text)
			}
		})
	}
}

// apacheModulesUbuntu is what httpd -M (apache2ctl -M) printed on Ubuntu
// 24.04's Apache 2.4.58 with libapache2-mod-php8.3, its own warning about
// the server's name going to the error output.
const apacheModulesUbuntu = `Loaded Modules:
 core_module (static)
 so_module (static)
 watchdog_module (static)
 http_module (static)
 log_config_module (static)
 logio_module (static)
 version_module (static)
 unixd_module (static)
 access_compat_module (shared)
 alias_module (shared)
 auth_basic_module (shared)
 authn_core_module (shared)
 authn_file_module (shared)
 authz_core_module (shared)
 authz_host_module (shared)
 authz_user_module (shared)
 autoindex_module (shared)
 deflate_module (shared)
 dir_module (shared)
 env_module (shared)
 filter_module (shared)
 mime_module (shared)
 mpm_prefork_module (shared)
 negotiation_module (shared)
 php_module (shared)
 reqtimeout_module (shared)
 setenvif_module (shared)
 status_module (shared)
`

func TestParseApacheModulesNamesTheLoadedPHPModule(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  string
		want ApacheModules
	}{
		{"Ubuntu 24.04 with mod_php 8.3", apacheModulesUbuntu, ApacheModules{Known: true, PHP: 8}},
		{"PHP 7's module", "Loaded Modules:\n core_module (static)\n php7_module (shared)\n", ApacheModules{Known: true, PHP: 7}},
		{"PHP 5's module built in", "Loaded Modules:\n core_module (static)\n php5_module (static)\n", ApacheModules{Known: true, PHP: 5}},
		{"no PHP module", "Loaded Modules:\n core_module (static)\n proxy_fcgi_module (shared)\n", ApacheModules{Known: true}},
		{"the same module named twice", "Loaded Modules:\n php_module (shared)\n php_module (shared)\n", ApacheModules{Known: true, PHP: 8}},
		{"two PHP versions' modules", "Loaded Modules:\n php7_module (shared)\n php_module (shared)\n", ApacheModules{}},
		{"a source file name is not a module's name in the list", "Loaded Modules:\n mod_php.c (shared)\n", ApacheModules{Known: true}},
		{"a module named before the list", " php_module (shared)\nLoaded Modules:\n core_module (static)\n", ApacheModules{Known: true}},
		{"a line that is not a module's", "Loaded Modules:\n php_module (loaded)\n php_module\n", ApacheModules{Known: true}},
		{"no list: a server without Apache", "", ApacheModules{}},
		{"no list: an Apache that printed something else", "Syntax OK\n php_module (shared)\n", ApacheModules{}},
	} {
		if got := ParseApacheModules([]byte(tc.out)); got.Known != tc.want.Known || got.PHP != tc.want.PHP {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// With Apache's list of loaded modules read, a PHP line inside an
// <IfModule> for PHP's module applied exactly when that condition held
// under the list: no guess from the virtual host's own sections, and no
// note on what Sifruno took the old server's PHP to be. Apache 2.4.58 with
// mod_php 8.3.6 skipped the lines in <IfModule mod_php7.c>.
func TestLoadedModulesDecidePHPModuleSections(t *testing.T) {
	const met = "php_value max_execution_time 21"
	const mem = "    php_value memory_limit 144M"
	at := func(line int) string { return fmt.Sprintf("%s line %d", phpSectionFile, line) }
	php8 := ApacheModules{Known: true, PHP: 8}
	php7 := ApacheModules{Known: true, PHP: 7}
	const listsPHP8 = ", and the list of modules the old server's Apache loads (httpd -M) names PHP 8's module, php_module, so the line did nothing on the old server. It is not carried."
	for _, tc := range []struct {
		name     string
		mods     ApacheModules
		body     []string
		modPHP   bool
		settings string
		notes    []string
	}{
		{name: "PHP 7's section on PHP 8, beside a top-level line", mods: php8, body: []string{met, "<IfModule mod_php7.c>", mem, "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"6: php_value memory_limit: it is inside <IfModule mod_php7.c> (" + at(5) + "), which Apache reads only when PHP 7's module is loaded" + listsPHP8}},
		{name: "PHP 7's section on PHP 8, alone", mods: php8, body: []string{"<IfModule php7_module>", mem, "</IfModule>"},
			notes: []string{"5: php_value memory_limit: it is inside <IfModule php7_module> (" + at(4) + "), which Apache reads only when PHP 7's module is loaded" + listsPHP8}},
		{name: "PHP 8's section alone carries", mods: php8, body: []string{"<IfModule mod_php.c>", mem, "</IfModule>"},
			modPHP: true, settings: "5 memory_limit=144M"},
		{name: "negated: another version's holds, the loaded one's does not", mods: php8, body: []string{met, "<IfModule !mod_php7.c>", mem, "</IfModule>", "<IfModule !php_module>", "    php_value upload_max_filesize 64M", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21, 6 memory_limit=144M",
			notes: []string{"9: php_value upload_max_filesize: it is inside <IfModule !php_module> (" + at(8) + "), which Apache reads only when PHP 8's module is not loaded" + listsPHP8}},
		{name: "two PHP versions' sections on PHP 7", mods: php7, body: []string{met, "<IfModule mod_php7.c>", mem, "</IfModule>", "<IfModule mod_php.c>", "    php_value memory_limit 155M", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21, 6 memory_limit=144M",
			notes: []string{"9: php_value memory_limit: it is inside <IfModule mod_php.c> (" + at(8) + "), which Apache reads only when PHP 8's module is loaded, and the list of modules the old server's Apache loads (httpd -M) names PHP 7's module, php7_module, so the line did nothing on the old server. It is not carried."}},
		{name: "nested: both must hold", mods: php8, body: []string{met, "<IfModule mod_php.c>", "<IfModule mod_php7.c>", mem, "</IfModule>", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"7: php_value memory_limit: it is inside <IfModule mod_php7.c> (" + at(6) + "), which Apache reads only when PHP 7's module is loaded" + listsPHP8}},
		{name: "no PHP module loaded", mods: ApacheModules{Known: true}, body: []string{"<IfModule mod_php.c>", mem, "</IfModule>"},
			notes: []string{"5: php_value memory_limit: it is inside <IfModule mod_php.c> (" + at(4) + "), which Apache reads only when PHP 8's module is loaded, and the list of modules the old server's Apache loads (httpd -M) names no PHP module, so the line did nothing on the old server. It is not carried."}},
		{name: "another module's IfModule stays not known", mods: php8, body: []string{met, "<IfModule mod_rewrite.c>", mem, "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"6: php_value memory_limit: it is inside <IfModule mod_rewrite.c> (" + at(5) + "), which Apache reads only when that module is loaded (or, with !, is not), and Sifruno decides a virtual host's <IfModule> sections from the old server's list of loaded modules (httpd -M) for PHP's module only, so whether the line applied is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings."}},
		{name: "PHP 7's section on PHP 7 carries with no note", mods: php7, body: []string{"<Directory /var/www/blog>", "    " + met, "</Directory>", "<IfModule mod_php7.c>", mem, "</IfModule>"},
			modPHP: true, settings: "5 max_execution_time=21, 8 memory_limit=144M"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := phpSectionVhostLoaded(t, "/var/www/blog", tc.body, tc.mods)
			if a.PHPValue.ModPHP != tc.modPHP || phpSettingsText(a.PHPValue) != tc.settings {
				t.Errorf("mod_php %v, settings %q; want %v, %q", a.PHPValue.ModPHP, phpSettingsText(a.PHPValue), tc.modPHP, tc.settings)
			}
			notes := items(a.Notes)
			for _, want := range tc.notes {
				line, text, _ := strings.Cut(want, ": ")
				if !strings.Contains(notes, phpSectionFile+" line "+line+": "+text) {
					t.Errorf("notes lack line %s %q:\n%s", line, text, notes)
				}
			}
			if len(a.Notes) != len(tc.notes) {
				t.Errorf("%d notes, want %d:\n%s", len(a.Notes), len(tc.notes), notes)
			}
			for _, n := range a.Notes {
				if n.Part != "php" {
					t.Errorf("note part %q, want php: %s", n.Part, n.Text)
				}
			}
			if len(a.Refused) != 0 {
				t.Errorf("refused:\n%s", items(a.Refused))
			}
		})
	}
}

// A virtual host's AddType that gives .php mod_php's type hands its PHP
// files to mod_php as an AddHandler would (Apache 2.4.58 with mod_php
// 8.3.6 ran a PHP file with it alone), so the line is not refused and the
// site's PHP lines carry; mod_mime reads the extension without its dot and
// in any case. Any other AddType is not converted, as before.
func TestVirtualHostAddTypeForModPHP(t *testing.T) {
	for _, line := range []string{"AddType application/x-httpd-php .php", "AddType APPLICATION/X-HTTPD-PHP .phtml PHP"} {
		s := phpSectionVhost(t, "/var/www/blog", []string{line, "php_value max_input_vars 4444"})
		if len(s.Refused) != 0 || !s.PHPValue.ModPHP || phpSettingsText(s.PHPValue) != "5 max_input_vars=4444" || len(s.Notes) != 0 {
			t.Errorf("%s: refused %v mod_php %v settings %q notes %v", line, s.Refused, s.PHPValue.ModPHP, phpSettingsText(s.PHPValue), s.Notes)
		}
	}
	for _, line := range []string{"AddType text/html .php", "AddType application/x-httpd-php .phtml", "AddType application/x-httpd-php"} {
		s := phpSectionVhost(t, "/var/www/blog", []string{line})
		if len(s.Refused) != 1 || s.Refused[0].Text != "AddType: Sifruno does not convert this line of a virtual host." {
			t.Errorf("%s: refused %v", line, s.Refused)
		}
	}
}

// folderLinesText is a site's folder lines as "PATH LINE name=value",
// joined by ", ".
func folderLinesText(lines []htaccess.FolderPHPLine) string {
	var out []string
	for _, l := range lines {
		out = append(out, fmt.Sprintf("%s %d %s=%s", l.Path, l.Line, l.Name, l.Value))
	}
	return strings.Join(out, ", ")
}
