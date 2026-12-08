package hostaccounts

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"sifruno/internal/sitesource"
)

// The handler Apache's main server hands PHP files to decides which
// PHP-FPM pool ran a site whose virtual host names none
// (sitesource.ApacheMain): Debian's conf-enabled/php8.3-fpm.conf hands
// every PHP file to PHP 8.3's pool, so of a server's two pools that one's
// settings are carried, and the virtual host's php_value, which only
// mod_php reads, did nothing.

const (
	debianApacheConf = "/etc/apache2/apache2.conf"
	debianFPMConf    = "/etc/apache2/conf-enabled/php8.3-fpm.conf"
	debianBlogConf   = "/etc/apache2/sites-enabled/blog.conf"
	debianSocket     = "proxy:unix:/run/php/php8.3-fpm.sock|fcgi://localhost"
)

// debianMainServer answers Apache's list of the files it reads and those
// files: apache2.conf reading the modules, then conf-enabled, then the
// sites, with PHP-FPM's file as Debian ships it (its <FilesMatch> at line
// 11) and the blog's virtual host (vhost).
func debianMainServer(t *testing.T, f *fakeMigrate, vhost string) {
	t.Helper()
	files := []struct{ at, file, text string }{
		{"1", "/etc/apache2/mods-enabled/proxy.load", "LoadModule proxy_module /usr/lib/apache2/modules/mod_proxy.so\n"},
		{"1", "/etc/apache2/mods-enabled/proxy_fcgi.load", "LoadModule proxy_fcgi_module /usr/lib/apache2/modules/mod_proxy_fcgi.so\n"},
		{"2", debianFPMConf, "# Redirect to local php-fpm if mod_php is not available\n<IfModule !mod_php8.c>\n<IfModule proxy_fcgi_module>\n" +
			"    # Enable http authorization headers\n    <IfModule setenvif_module>\n    SetEnvIfNoCase ^Authorization$ \"(.+)\" HTTP_AUTHORIZATION=$1\n    </IfModule>\n\n" +
			"    # Using (?:pattern) instead of (pattern) is a small optimization that\n    # avoid capturing the matching pattern (as $1) which isn't used here\n" +
			"    <FilesMatch \".+\\.ph(?:ar|p|tml)$\">\n        SetHandler \"" + debianSocket + "\"\n    </FilesMatch>\n</IfModule>\n</IfModule>\n"},
		{"3", debianBlogConf, vhost},
	}
	list := "Included configuration files:\n  (*) " + debianApacheConf + "\n"
	answer := "== " + debianApacheConf + "\n" + base64.StdEncoding.EncodeToString([]byte("IncludeOptional mods-enabled/*.load\nIncludeOptional conf-enabled/*.conf\nIncludeOptional sites-enabled/*.conf\n")) + "\n"
	for _, file := range files {
		list += "    (" + file.at + ") " + file.file + "\n"
		answer += "== " + file.file + "\n" + base64.StdEncoding.EncodeToString([]byte(file.text)) + "\n"
	}
	inc, err := sitesource.ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	command, ok := inc.FilesCommand()
	if !ok {
		t.Fatal("the list names no file to read")
	}
	f.answers[sitesource.ApacheIncludesCommand] = list
	f.answers[command] = answer
}

func TestServerPlanTakesThePoolTheMainServerHandsPHPTo(t *testing.T) {
	s, f, m := serverMigrate(t)
	vhost := "<VirtualHost *:443>\n" +
		"    ServerName blog.example.test\n" +
		"    DocumentRoot /var/www/blog\n" +
		"    php_value max_input_vars 2000\n" +
		"</VirtualHost>\n"
	apacheOnly(t, f, debianBlogConf, vhost)
	debianMainServer(t, f, vhost)
	f.answers[sitesource.ApacheModulesCommand] = "Loaded Modules:\n core_module (static)\n so_module (static)\n mpm_event_module (shared)\n proxy_module (shared)\n proxy_fcgi_module (shared)\n setenvif_module (shared)\n"
	f.answers[sitesource.FPMPoolsCommand] = "== /etc/php/8.2/fpm/pool.d/www.conf\n1:[www]\n36:listen = /run/php/php8.2-fpm.sock\n400:php_admin_value[memory_limit] = 512M\n" +
		"== /etc/php/8.3/fpm/pool.d/www.conf\n1:[www]\n36:listen = /run/php/php8.3-fpm.sock\n400:php_admin_value[memory_limit] = 1G\n401:php_value[upload_max_filesize] = 64M\n"
	f.answers[sitesource.FPMVersionsCommand] = "== /usr/sbin/php-fpm8.2 PHP 8.2.13 (fpm-fcgi) (built: Nov 21 2023)\n== /usr/sbin/php-fpm8.3 PHP 8.3.6 (fpm-fcgi) (built: Apr 11 2024)\n"
	f.site = scannedSite(t, map[string]string{"index.php": "<?php echo 1;\n"})
	input := MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}
	plan, err := s.planMigration(context.Background(), m.ID, input, "test operator")
	if err != nil || plan.Site == nil || plan.Site.Server != "apache" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	if plan.Site.PHPSource != "php8.3-fpm" {
		t.Errorf("PHP %q, want php8.3-fpm", plan.Site.PHPSource)
	}
	moved := map[string]MigrationFolder{}
	for _, c := range plan.Converted {
		moved[c.Path] = c
	}
	if c := moved["memory_limit"]; len(moved) != 2 || c.File != "/etc/php/8.3/fpm/pool.d/www.conf" || c.Rule != "PHP setting 1G"+lockedPHPText {
		t.Errorf("converted %+v", plan.Converted)
	}
	if c := moved["upload_max_filesize"]; c.File != "/etc/php/8.3/fpm/pool.d/www.conf" || c.Rule != "PHP setting 64M" {
		t.Errorf("upload_max_filesize = %+v", c)
	}
	notes := notesText(plan.NotCarried)
	want := "php " + debianBlogConf + " line 4: php_value max_input_vars: the old server's own Apache configuration hands PHP files to PHP-FPM (" + debianSocket + ", " + debianFPMConf + " line 12), which does not read Apache's PHP lines, and mod_php runs only the scripts handed to it, so the line did nothing on the old server. It is not carried."
	if !strings.Contains(notes, want) || strings.Contains(notes, "mod_php on the old server") || strings.Contains(notes, "several PHP-FPM pools") {
		t.Errorf("not carried:\n%s\nwant %s", notes, want)
	}

	// Apache's list of modules fails: whether <IfModule !mod_php8.c> held
	// is not known, so the site is judged from its virtual host alone, as
	// before, and the plan names the main server's line.
	f.fails = map[string]fakeFailure{sitesource.ApacheModulesCommand: {out: "AH00526: Syntax error", code: 1}}
	plan, err = s.planMigration(context.Background(), m.ID, input, "test operator")
	if err != nil || plan.Site == nil {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	moved = map[string]MigrationFolder{}
	for _, c := range plan.Converted {
		moved[c.Path] = c
	}
	if c := moved["max_input_vars"]; len(moved) != 1 || c.File != debianBlogConf {
		t.Errorf("converted without the list %+v", plan.Converted)
	}
	notes = notesText(plan.NotCarried)
	for _, line := range []string{
		"php " + debianFPMConf + " line 12: SetHandler " + debianSocket + ": Apache's main server sets this in <FilesMatch .+\\.ph(?:ar|p|tml)$> (" + debianFPMConf + " line 11), inside <IfModule !mod_php8.c> (" + debianFPMConf + " line 2), which Apache reads only when that module is loaded (or, with !, is not), and the old server's Apache did not list the modules it loads (httpd -M), so whether the line applied is not known.",
		"info " + debianBlogConf + " line 1: The website's PHP ran in Apache's mod_php on the old server: its virtual host hands PHP files to no other handler",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("not carried without the list lacks %q:\n%s", line, notes)
		}
	}
}

// A site whose PHP the main server hands to mod_php has no PHP-FPM pool,
// even when the server runs only one, and the plan names the main
// server's line.
func TestServerPlanModPHPFromTheMainServer(t *testing.T) {
	s, f, m := serverMigrate(t)
	vhost := "<VirtualHost *:443>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n    php_value max_input_vars 2000\n</VirtualHost>\n"
	apacheOnly(t, f, debianBlogConf, vhost)
	list := "Included configuration files:\n  (*) " + debianApacheConf + "\n    (1) /etc/apache2/mods-enabled/php8.3.load\n    (2) /etc/apache2/mods-enabled/php8.3.conf\n    (3) " + debianBlogConf + "\n"
	inc, err := sitesource.ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	command, _ := inc.FilesCommand()
	f.answers[sitesource.ApacheIncludesCommand] = list
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	f.answers[command] = "== " + debianApacheConf + "\n" + enc("IncludeOptional mods-enabled/*.load\nIncludeOptional mods-enabled/*.conf\nIncludeOptional sites-enabled/*.conf\n") + "\n" +
		"== /etc/apache2/mods-enabled/php8.3.load\n" + enc("LoadModule php_module /usr/lib/apache2/modules/libphp8.3.so\n") + "\n" +
		"== /etc/apache2/mods-enabled/php8.3.conf\n" + enc("<FilesMatch \".+\\.ph(?:ar|p|tml)$\">\n    SetHandler application/x-httpd-php\n</FilesMatch>\n") + "\n" +
		"== " + debianBlogConf + "\n" + enc(vhost) + "\n"
	f.answers[sitesource.ApacheModulesCommand] = "Loaded Modules:\n core_module (static)\n so_module (static)\n mpm_prefork_module (shared)\n php_module (shared)\n"
	f.answers[sitesource.FPMPoolsCommand] = "== /etc/php/8.3/fpm/pool.d/www.conf\n1:[www]\n36:listen = /run/php/php8.3-fpm.sock\n400:php_admin_value[memory_limit] = 1G\n"
	f.site = scannedSite(t, map[string]string{"index.php": "<?php echo 1;\n", ".user.ini": "post_max_size = 48M\n"})
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Site == nil || plan.Site.Server != "apache" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	if len(plan.Converted) != 1 || plan.Converted[0].Path != "max_input_vars" || plan.Converted[0].File != debianBlogConf {
		t.Errorf("converted %+v", plan.Converted)
	}
	notes := notesText(plan.NotCarried)
	for _, line := range []string{
		"info " + debianBlogConf + " line 1: The website's PHP ran in Apache's mod_php on the old server: the old server's own Apache configuration hands PHP files to it (/etc/apache2/mods-enabled/php8.3.conf line 2), and the virtual host to no other handler.",
		"php .user.ini: The website's .user.ini sets PHP settings, but the old server ran the website's PHP in Apache's mod_php, which does not read that file, so they did nothing there and are not carried.",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("not carried lacks %q:\n%s", line, notes)
		}
	}
	// The version is mod_php's, from the library its LoadModule line loads.
	if strings.Contains(notes, "/etc/php/8.3/fpm/pool.d/www.conf") || plan.Site.PHPSource != "php8.3-fpm" {
		t.Errorf("a PHP-FPM pool was taken for a mod_php site (PHP %q):\n%s", plan.Site.PHPSource, notes)
	}
}
