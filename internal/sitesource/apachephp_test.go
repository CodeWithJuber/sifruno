package sitesource

import (
	"reflect"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
)

// modPHPVhost is a virtual host whose website's PHP is mod_php: it hands
// PHP files to mod_php's own handler, and Apache took its top-level PHP
// lines. The <Directory> line is for one folder, and the <IfModule> line
// applied only if that module was loaded.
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
		file + " line 10: php_value memory_limit: it is inside <Directory /var/www/blog/sub> (" + file + " line 9), so on the old server it applied there only, and this server sets PHP options for the whole site. It is not carried.",
		file + " line 13: php_value upload_max_filesize: it is inside <IfModule mod_php.c> (" + file + " line 12), which Apache reads only when that module is loaded (or, with !, is not), and Sifruno does not ask the old server's Apache which modules it loaded (PHP 8's is mod_php.c, PHP 7's mod_php7.c), so whether the line applied is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("notes lack %q:\n%s", line, notes)
		}
	}
	if n := strings.Count(notes, "\n") + 1; n != 3 {
		t.Errorf("%d notes:\n%s", n, notes)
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

// Without a line at the virtual host's top level, nothing shows that
// Apache loaded a PHP module, so no line carries: each says why.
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
		file + " line 10: php_admin_value max_input_vars: it is inside <Directory /var/www/blog> (" + file + " line 8), so on the old server it applied there only",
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
