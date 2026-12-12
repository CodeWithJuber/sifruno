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

// A site whose DocumentRoot is ${DOCROOT}, set in a file outside the
// folders the move reads (/opt/site/defines.conf), which Apache reads
// before the sites: the walk through the files Sifruno read does not know
// the value, and httpd -S, whose answer the listing of the virtual hosts
// already is, prints the table of Define variables Apache holds once it
// has read its whole configuration. Nothing Apache read after the virtual
// host changes DOCROOT, so the plan takes the table's value and moves the
// site from /var/www/blog, carrying the PHP line of the <Directory> for it.
// An answer without the table plans as before: the folder is not known.
func TestServerPlanTakesADefineVariableFromHttpdS(t *testing.T) {
	const defines = "/opt/site/defines.conf"
	vhost := "<VirtualHost *:443>\n" +
		"    ServerName blog.example.test\n" +
		"    DocumentRoot ${DOCROOT}\n" +
		"    <Directory ${DOCROOT}>\n" +
		"        php_value memory_limit 512M\n" +
		"    </Directory>\n" +
		"</VirtualHost>\n"
	plan := func(t *testing.T, table string) (MigrationPlan, error) {
		t.Helper()
		s, f, m := serverMigrate(t)
		apacheOnly(t, f, debianBlogConf, vhost)
		f.answers[sitesource.ApacheVhostsCommand] = "VirtualHost configuration:\n" + f.answers[sitesource.ApacheVhostsCommand] +
			"ServerRoot: \"/etc/apache2\"\nMain DocumentRoot: \"/var/www/html\"\n" + table + "User: name=\"www-data\" id=33\nGroup: name=\"www-data\" id=33\n"
		list := "Included configuration files:\n  (*) " + debianApacheConf + "\n    (1) /etc/apache2/mods-enabled/php8.3.load\n    (2) /etc/apache2/mods-enabled/php8.3.conf\n    (3) " + defines + "\n    (4) " + debianBlogConf + "\n"
		inc, err := sitesource.ParseApacheIncludes([]byte(list))
		if err != nil {
			t.Fatal(err)
		}
		command, _ := inc.FilesCommand()
		if strings.Contains(command, defines) {
			t.Fatalf("the move reads %s: %s", defines, command)
		}
		f.answers[sitesource.ApacheIncludesCommand] = list
		enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
		f.answers[command] = "== " + debianApacheConf + "\n" + enc("IncludeOptional mods-enabled/*.load\nIncludeOptional mods-enabled/*.conf\nInclude "+defines+"\nIncludeOptional sites-enabled/*.conf\n") + "\n" +
			"== /etc/apache2/mods-enabled/php8.3.load\n" + enc("LoadModule php_module /usr/lib/apache2/modules/libphp8.3.so\n") + "\n" +
			"== /etc/apache2/mods-enabled/php8.3.conf\n" + enc("<FilesMatch \".+\\.ph(?:ar|p|tml)$\">\n    SetHandler application/x-httpd-php\n</FilesMatch>\n") + "\n" +
			"== " + debianBlogConf + "\n" + enc(vhost) + "\n"
		f.answers[sitesource.ApacheModulesCommand] = "Loaded Modules:\n core_module (static)\n so_module (static)\n mpm_prefork_module (shared)\n php_module (shared)\n"
		f.site = scannedSite(t, map[string]string{"index.php": "<?php echo 1;\n"})
		return s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	}

	p, err := plan(t, "Define: DUMP_VHOSTS\nDefine: DUMP_RUN_CFG\nDefine: DOCROOT=/var/www/blog\n")
	if err != nil || p.Site == nil || p.Site.Server != "apache" || p.Site.DocRoot != "/var/www/blog" || !p.Site.Movable || len(p.Site.Refused) != 0 {
		t.Fatalf("plan = %+v %v", p.Site, err)
	}
	if len(p.Converted) != 1 || p.Converted[0].Path != "memory_limit" || p.Converted[0].Rule != "PHP setting 512M" {
		t.Errorf("converted %+v", p.Converted)
	}
	if notes := notesText(p.NotCarried); strings.Contains(notes, "DOCROOT") {
		t.Errorf("not carried:\n%s", notes)
	}

	p, err = plan(t, "")
	if err != nil || p.Site == nil || p.Site.DocRoot != "${DOCROOT}" || p.Site.Movable {
		t.Fatalf("without the table: plan = %+v %v", p.Site, err)
	}
}
