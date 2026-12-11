package hostaccounts

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"sifruno/internal/sitesource"
)

// A mod_php site whose virtual host names its folder with Apache's Define
// variables: DocumentRoot ${DOCROOT} and <Directory ${DOCROOT}>, with
// DOCROOT and the PHP setting's value set in conf-enabled, which Apache
// reads before the sites. The plan moves the site from the folder Apache
// put in and carries the section's PHP lines with the values Apache put
// in, as Apache 2.4.58 with mod_php 8.3.6 applied them (the live run at
// integration). WEB has the value of the Define line Apache read before
// the virtual host, not the one after it, so its section is for another
// folder and is named, not carried; a variable no Define line sets is not
// known, so its section's line is named and not carried either.
func TestServerPlanCarriesPHPLinesInADirectoryNamedByAVariable(t *testing.T) {
	const defines = "/etc/apache2/conf-enabled/defines.conf"
	s, f, m := serverMigrate(t)
	vhost := "<VirtualHost *:443>\n" +
		"    ServerName blog.example.test\n" +
		"    DocumentRoot ${DOCROOT}\n" +
		"    <Directory ${DOCROOT}>\n" +
		"        php_value memory_limit ${MEM}\n" +
		"        php_value max_input_vars 2222\n" +
		"    </Directory>\n" +
		"    <Directory ${WEB}>\n" +
		"        php_value upload_max_filesize 64M\n" +
		"    </Directory>\n" +
		"    <Directory ${NOPE}>\n" +
		"        php_value max_execution_time 300\n" +
		"    </Directory>\n" +
		"</VirtualHost>\n"
	apacheOnly(t, f, debianBlogConf, vhost)
	list := "Included configuration files:\n  (*) " + debianApacheConf + "\n    (2) /etc/apache2/mods-enabled/php8.3.load\n    (3) /etc/apache2/mods-enabled/php8.3.conf\n    (4) " + defines + "\n    (5) " + debianBlogConf + "\n"
	inc, err := sitesource.ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	command, _ := inc.FilesCommand()
	f.answers[sitesource.ApacheIncludesCommand] = list
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	f.answers[command] = "== " + debianApacheConf + "\n" + enc("Define WEB /var/www/old\nIncludeOptional mods-enabled/*.load\nIncludeOptional mods-enabled/*.conf\nIncludeOptional conf-enabled/*.conf\nIncludeOptional sites-enabled/*.conf\nDefine WEB /var/www\n") + "\n" +
		"== /etc/apache2/mods-enabled/php8.3.load\n" + enc("LoadModule php_module /usr/lib/apache2/modules/libphp8.3.so\n") + "\n" +
		"== /etc/apache2/mods-enabled/php8.3.conf\n" + enc("<FilesMatch \".+\\.ph(?:ar|p|tml)$\">\n    SetHandler application/x-httpd-php\n</FilesMatch>\n") + "\n" +
		"== " + defines + "\n" + enc("Define DOCROOT /var/www/blog\nDefine MEM 512M\n") + "\n" +
		"== " + debianBlogConf + "\n" + enc(vhost) + "\n"
	f.answers[sitesource.ApacheModulesCommand] = "Loaded Modules:\n core_module (static)\n so_module (static)\n mpm_prefork_module (shared)\n php_module (shared)\n"
	f.site = scannedSite(t, map[string]string{"index.php": "<?php echo 1;\n"})
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Site == nil || plan.Site.Server != "apache" || plan.Site.DocRoot != "/var/www/blog" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	moved := map[string]MigrationFolder{}
	for _, c := range plan.Converted {
		moved[c.Path] = c
	}
	for name, rule := range map[string]string{
		"memory_limit":   "PHP setting 512M",
		"max_input_vars": "PHP setting 2222",
	} {
		if c := moved[name]; c.File != debianBlogConf || c.Rule != rule {
			t.Errorf("%s = %+v, want %s %q", name, c, debianBlogConf, rule)
		}
	}
	if len(moved) != 2 {
		t.Errorf("converted %+v", plan.Converted)
	}
	notes := notesText(plan.NotCarried)
	for _, line := range []string{
		"php " + debianBlogConf + " line 9: php_value upload_max_filesize: it is inside <Directory /var/www/old> (" + debianBlogConf + " line 8), so on the old server it applied there only, and this server sets PHP options for the whole site. It is not carried.",
		"php " + debianBlogConf + " line 12: php_value max_execution_time: it is inside <Directory ${NOPE}> (" + debianBlogConf + " line 11). Apache puts in the value of ${NOPE} as it reads the line, and Sifruno does not know that value: no Define line Apache read before the line gives it a value, so Apache took the value from its environment, or kept the text as written where that has none, and Sifruno does not read Apache's environment (Debian's apache2ctl fills it from /etc/apache2/envvars). So whether the line applied to the website is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings.",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("not carried lacks %q:\n%s", line, notes)
		}
	}
	for _, name := range []string{"upload_max_filesize", "max_execution_time"} {
		if c, ok := moved[name]; ok {
			t.Errorf("%s carried: %+v", name, c)
		}
	}
}
