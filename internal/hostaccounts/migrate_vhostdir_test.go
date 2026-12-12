package hostaccounts

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"sifruno/internal/sitesource"
)

// A mod_php site's virtual host with <Directory> sections for "/" and a
// folder above its document root: the plan carries their PHP lines as
// Apache applied them to every file of the site, merged by the length of
// their path with the main server's sections (the main server's
// <Directory> for the document root goes over the virtual host's for
// /var/www, and the virtual host's for /var/www over the main server's for
// the same folder), a php_admin line in <Directory /> locking the later
// php_value lines and the root .htaccess's. A section whose path is not
// written clean counts as Apache cleans it: <Directory
// /var/www/blog/wp-admin/..//> is the document root's. A section for a
// folder below the document root is named, not carried, and so is one
// with a wildcard, whose reach Sifruno does not work out. Apache 2.4.58
// with mod_php 8.3.6 applied the same merge.
func TestServerPlanCarriesTheVirtualHostsDirectoriesAboveTheDocumentRoot(t *testing.T) {
	const settings = "/etc/apache2/conf-enabled/php-settings.conf"
	const settingsConf = "<Directory /var/www>\n    php_value max_input_vars 1111\n</Directory>\n<Directory /var/www/blog>\n    php_value upload_max_filesize 33M\n</Directory>\n"
	s, f, m := serverMigrate(t)
	vhost := "<VirtualHost *:443>\n" +
		"    ServerName blog.example.test\n" +
		"    DocumentRoot /var/www/blog\n" +
		"    php_value post_max_size 20M\n" +
		"    <Directory />\n" +
		"        php_admin_value memory_limit 256M\n" +
		"    </Directory>\n" +
		"    <Directory /var/www/>\n" +
		"        php_value upload_max_filesize 64M\n" +
		"        php_value memory_limit 512M\n" +
		"        php_value max_input_vars 2222\n" +
		"        php_value post_max_size 40M\n" +
		"    </Directory>\n" +
		"    <Directory /var/www/blog/wp-admin>\n" +
		"        php_value max_execution_time 300\n" +
		"    </Directory>\n" +
		"    <Directory /var/www/bl*>\n" +
		"        php_value max_input_time 90\n" +
		"    </Directory>\n" +
		"    <Directory /var/www/blog/wp-admin/..//>\n" +
		"        php_value default_socket_timeout 45\n" +
		"    </Directory>\n" +
		"</VirtualHost>\n"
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
	f.site = scannedSite(t, map[string]string{"index.php": "<?php echo 1;\n", ".htaccess": "php_value memory_limit 1G\nphp_value post_max_size 99M\n"})
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Site == nil || plan.Site.Server != "apache" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	// The site's own settings; a folder's say so in their rule.
	moved, inFolder := map[string]MigrationFolder{}, map[string]MigrationFolder{}
	for _, c := range plan.Converted {
		if strings.Contains(c.Rule, " for the folder ") {
			inFolder[c.Path] = c
			continue
		}
		moved[c.Path] = c
	}
	for name, want := range map[string]struct{ file, rule string }{
		// <Directory />'s php_admin_value, over every later line for it.
		"memory_limit": {debianBlogConf, "PHP setting 256M" + lockedPHPText},
		// The main server's <Directory /var/www/blog>, a longer path than
		// the virtual host's <Directory /var/www/>.
		"upload_max_filesize": {settings, "PHP setting 33M"},
		// The virtual host's <Directory /var/www/>, after the main
		// server's for the same folder.
		"max_input_vars": {debianBlogConf, "PHP setting 2222"},
		// The root .htaccess over the virtual host's <Directory /var/www/>.
		"post_max_size": {".htaccess", "PHP setting 99M"},
		// <Directory /var/www/blog/wp-admin/..//>, the document root once
		// cleaned.
		"default_socket_timeout": {debianBlogConf, "PHP setting 45"},
	} {
		if c := moved[name]; c.File != want.file || c.Rule != want.rule {
			t.Errorf("%s = %+v, want %s %q", name, c, want.file, want.rule)
		}
	}
	if len(moved) != 5 {
		t.Errorf("converted %+v", plan.Converted)
	}
	notes := notesText(plan.NotCarried)
	for _, line := range []string{
		"php " + debianBlogConf + " line 4: The PHP setting post_max_size in the website's virtual host is not carried: line 12 in <Directory /var/www/> (line 8) sets it again, and Apache applies a <Directory> section for a folder above the document root over the virtual host's own lines, wherever it stands.",
		"php " + debianBlogConf + " line 9: The PHP setting upload_max_filesize in the website's virtual host is not carried: Apache's main server sets it again at " + settings + " line 5, in <Directory /var/www/blog> (" + settings + " line 4), and Apache applies a <Directory> section for a longer path after one for a shorter path.",
		"php " + debianBlogConf + " line 10: The PHP setting memory_limit in the website's virtual host is not carried: the virtual host locks it with a php_admin line (line 6), which a php_value line in a <Directory> section cannot change, so the line did nothing there.",
		"php " + debianBlogConf + " line 18: php_value max_input_time: the virtual host sets this in <Directory /var/www/bl*> (" + debianBlogConf + " line 17), which names folders with a wildcard or a regular expression, and Sifruno does not match those against the website's folder, so whether the line applied to the website is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.",
		"php " + settings + " line 2: The PHP setting max_input_vars in Apache's main server configuration is not carried: the virtual host sets it again at line 11, in <Directory /var/www/> (line 8), and Apache applies the <Directory> sections for one folder in the order it read them, the main server's before the virtual host's.",
		// The root .htaccess cannot change what <Directory /> locked.
		"php .htaccess line 1: The PHP setting memory_limit in the website's .htaccess is not carried: Apache on the old server sets it for the website with a php_admin line (" + debianBlogConf + " line 6), which a .htaccess line cannot change, so the line did nothing there.",
		"So the PHP settings Apache gave it are carried: its virtual host's and those of Apache's main server that held for it, merged as Apache merged them, under the root .htaccess's as mod_php applied them",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("not carried lacks %q:\n%s", line, notes)
		}
	}
	// Nothing of the wp-admin folder's or the wildcard's lines carries for
	// the whole site; the wp-admin folder's carries for that folder.
	for _, name := range []string{"max_execution_time", "max_input_time"} {
		if c, ok := moved[name]; ok {
			t.Errorf("%s carried: %+v", name, c)
		}
	}
	if c := inFolder["max_execution_time"]; c.Rule != "PHP setting 300 for the folder /wp-admin/ and the folders below it" || len(inFolder) != 1 {
		t.Errorf("folder settings = %+v", inFolder)
	}
}
