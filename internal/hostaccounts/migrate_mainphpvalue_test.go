package hostaccounts

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"sifruno/internal/sitesource"
)

// A site whose PHP the main server hands to mod_php carries the PHP lines
// of Apache's main server that held for it, under its virtual host's as
// mod_php lays them (sitesource.ApacheMain.Inherit): the main server's
// php_admin_value locks the virtual host's php_value and the root
// .htaccess's, the virtual host's php_value goes over the main server's,
// and the main server's <Directory> above the document root carries. Each
// setting keeps the file and line it came from. Apache 2.4.58 with mod_php
// 8.3.6 applied the same lines so.
func TestServerPlanCarriesTheMainServersPHPLines(t *testing.T) {
	const settings = "/etc/apache2/conf-enabled/php-settings.conf"
	const settingsConf = "php_admin_value memory_limit 256M\nphp_value max_input_vars 1111\n<Directory /var/www>\n    php_value upload_max_filesize 33M\n</Directory>\n<Directory /var/www/blog/sub>\n    php_value post_max_size 44M\n</Directory>\n"
	s, f, m := serverMigrate(t)
	vhost := "<VirtualHost *:443>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n    php_value max_input_vars 2000\n    php_value memory_limit 512M\n</VirtualHost>\n"
	apacheOnly(t, f, debianBlogConf, vhost)
	list := "Included configuration files:\n  (*) " + debianApacheConf + "\n    (1) /etc/apache2/mods-enabled/php8.3.load\n    (2) /etc/apache2/mods-enabled/php8.3.conf\n    (3) " + settings + "\n    (4) " + debianBlogConf + "\n"
	inc, err := sitesource.ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	command, _ := inc.FilesCommand()
	f.answers[sitesource.ApacheIncludesCommand] = list
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	// apache2.conf ends with AllowOverride All for the document root: with
	// no AllowOverride line at all Apache 2.4.58 reads the root .htaccess
	// but answers its php_value line with 500 ("not allowed here"), so the
	// line would carry nothing (sitesource.HtaccessRootPHP). Real Debian
	// and RHEL configurations always set one. It stands last, so no line
	// number this test expects moves.
	f.answers[command] = "== " + debianApacheConf + "\n" + enc("IncludeOptional mods-enabled/*.load\nIncludeOptional mods-enabled/*.conf\nIncludeOptional conf-enabled/*.conf\nIncludeOptional sites-enabled/*.conf\n<Directory /var/www/blog>\n    AllowOverride All\n</Directory>\n") + "\n" +
		"== /etc/apache2/mods-enabled/php8.3.load\n" + enc("LoadModule php_module /usr/lib/apache2/modules/libphp8.3.so\n") + "\n" +
		"== /etc/apache2/mods-enabled/php8.3.conf\n" + enc("<FilesMatch \".+\\.ph(?:ar|p|tml)$\">\n    SetHandler application/x-httpd-php\n</FilesMatch>\n") + "\n" +
		"== " + settings + "\n" + enc(settingsConf) + "\n" +
		"== " + debianBlogConf + "\n" + enc(vhost) + "\n"
	f.answers[sitesource.ApacheModulesCommand] = "Loaded Modules:\n core_module (static)\n so_module (static)\n mpm_prefork_module (shared)\n php_module (shared)\n"
	f.site = scannedSite(t, map[string]string{"index.php": "<?php echo 1;\n", ".htaccess": "php_value memory_limit 1G\n"})
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Site == nil || plan.Site.Server != "apache" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	// Debian's library names its PHP version (libphp8.3.so), not the old
	// server's PHP-FPM (PHP 8.2), so the package manager is not asked.
	if n := count(f.commands, sitesource.ModPHPPackagesCommand); plan.Site.PHPSource != "php8.3-fpm" || n != 0 {
		t.Errorf("PHP %q, want php8.3-fpm; the package manager was asked %d times", plan.Site.PHPSource, n)
	}
	moved := map[string]MigrationFolder{}
	for _, c := range plan.Converted {
		moved[c.Path] = c
	}
	if len(moved) != 3 {
		t.Errorf("converted %+v", plan.Converted)
	}
	for name, want := range map[string]struct{ file, rule string }{
		"memory_limit":        {settings, "PHP setting 256M" + lockedPHPText},
		"upload_max_filesize": {settings, "PHP setting 33M"},
		"max_input_vars":      {debianBlogConf, "PHP setting 2000"},
	} {
		if c := moved[name]; c.File != want.file || c.Rule != want.rule {
			t.Errorf("%s = %+v, want %s %q", name, c, want.file, want.rule)
		}
	}
	notes := notesText(plan.NotCarried)
	for _, line := range []string{
		"php " + debianBlogConf + " line 5: The PHP setting memory_limit in the website's virtual host is not carried: Apache's main server locks it with a php_admin line (" + settings + " line 1), which a php_value line of the virtual host cannot change, so the line did nothing there.",
		"php " + settings + " line 2: The PHP setting max_input_vars in Apache's main server configuration is not carried: the virtual host sets it again (line 4), and Apache lays a virtual host's own lines over the main server's.",
		"php " + settings + " line 7: php_value post_max_size 44M: Apache's main server sets this in <Directory /var/www/blog/sub> (" + settings + " line 6), a folder of the website, so on the old server it applied there only, and this server sets PHP options for the whole site. It is not carried.",
		// The root .htaccess cannot change what the main server locked.
		"php .htaccess line 1: The PHP setting memory_limit in the website's .htaccess is not carried: ",
		"is not carried: Apache on the old server sets it for the website with a php_admin line (" + settings + " line 1), which a .htaccess line cannot change, so the line did nothing there.",
		"So the PHP settings Apache gave it are carried: its virtual host's and those of Apache's main server that held for it, merged as Apache merged them, under the root .htaccess's as mod_php applied them",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("not carried lacks %q:\n%s", line, notes)
		}
	}
}
