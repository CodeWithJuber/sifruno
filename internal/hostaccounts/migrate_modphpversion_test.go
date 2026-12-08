package hostaccounts

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"sifruno/internal/sitesource"
)

// rhelModPHPLoad is RHEL's conf.modules.d/20-php.conf: mod_php is loaded
// with the prefork process model only, from modules/libphp.so, a file
// whose name holds no PHP version.
const rhelModPHPLoad = "<IfModule !mod_php5.c>\n  <IfModule !mod_php7.c>\n    <IfModule prefork.c>\n      LoadModule php_module modules/libphp.so\n    </IfModule>\n  </IfModule>\n</IfModule>\n"

// rhelModPHPConf is the part of RHEL's conf.d/php.conf that hands PHP
// files to PHP-FPM without mod_php and to mod_php with it.
const rhelModPHPConf = "<IfModule !mod_php.c>\n    <FilesMatch \\.(php|phar)$>\n        SetHandler \"proxy:unix:/run/php-fpm/www.sock|fcgi://localhost\"\n    </FilesMatch>\n</IfModule>\n" +
	"<IfModule  mod_php.c>\n    <FilesMatch \\.(php|phar)$>\n        SetHandler application/x-httpd-php\n    </FilesMatch>\n</IfModule>\n"

// rhelModPHPServer answers, through the fake remote, a RHEL server whose
// Apache runs the blog's PHP in mod_php: httpd.conf sets ServerRoot
// "/etc/httpd", then includes conf.modules.d (line 2), which loads the
// prefork process model and mod_php, and conf.d (line 3), which holds the
// blog's virtual host (vhost) and php.conf. Apache's list of loaded
// modules names PHP 8's, and the server's only PHP-FPM is PHP 8.3, the
// version the old guess takes.
func rhelModPHPServer(t *testing.T, f *fakeMigrate, vhost string) {
	t.Helper()
	apacheOnly(t, f, modPHPConf, vhost)
	files := []struct{ at, file, text string }{
		{"2", "/etc/httpd/conf.modules.d/00-mpm.conf", "LoadModule mpm_prefork_module modules/mod_mpm_prefork.so\n"},
		{"2", "/etc/httpd/conf.modules.d/20-php.conf", rhelModPHPLoad},
		{"3", modPHPConf, vhost},
		{"3", "/etc/httpd/conf.d/php.conf", rhelModPHPConf},
	}
	list := "Included configuration files:\n  (*) " + mainConf + "\n"
	answer := "== " + mainConf + "\n" + base64.StdEncoding.EncodeToString([]byte("ServerRoot \"/etc/httpd\"\nInclude conf.modules.d/*.conf\nIncludeOptional conf.d/*.conf\n")) + "\n"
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
	f.answers[sitesource.ApacheModulesCommand] = "Loaded Modules:\n core_module (static)\n so_module (static)\n mpm_prefork_module (shared)\n php_module (shared)\n"
	f.answers[sitesource.FPMVersionsCommand] = "== /usr/sbin/php-fpm PHP 8.3.19 (fpm-fcgi) (built: Mar 12 2025)\n"
}

// A move from a RHEL server whose Apache runs the site's PHP in mod_php,
// loaded from modules/libphp.so: the plan takes the PHP version of the
// package rpm says installed that file (through the /etc/httpd/modules
// link, the file in /usr/lib64/httpd/modules), not the old server's only
// PHP-FPM's. When rpm names no package and the file holds no version PHP
// built into it, or the command fails or says too much, the plan falls
// back on the PHP-FPM's version, and its note says why.
func TestServerPlanTakesModPHPsVersionFromItsPackage(t *testing.T) {
	const (
		lib  = "/etc/httpd/modules/libphp.so"
		real = "/usr/lib64/httpd/modules/libphp.so"
		at   = "/etc/httpd/conf.modules.d/20-php.conf line 4"
	)
	owned := "== " + lib + " " + real + "\nphp 8.2.27\n== " + real + " " + real + "\nphp 8.2.27\n"
	loads := "The website's PHP ran in Apache's mod_php. Apache loads it from " + lib + " (LoadModule in " + at + "), and the old server's package manager (rpm) "
	taken := loads + "says package php 8.2.27 installed the file it leads to (" + real + "), so PHP 8.2 is the website's version."
	guess := " The old server's PHP-FPM is PHP 8.3, the only one of that major version, so that is taken as the website's version: check that mod_php was PHP 8.3 too (php -v on the old server) before cutover."
	fallback := loads + "did not name a package that installed that file. The old server's answer did not hold the version PHP built into that file either." + guess
	noBuilt := loads + "did not name a package that installed that file. The file it leads to (" + real + ") itself holds no version PHP built into it (X-Powered-By: PHP/X.Y.Z) either." + guess
	for _, tc := range []struct {
		name, answer string
		// unanswered leaves the command without an answer: the fake
		// remote then exits 1.
		unanswered bool
		php, note  string
	}{
		{"rpm names PHP's package", owned, false, "8.2", taken},
		{"no rpm", "", false, "8.3", fallback},
		{"no package owns it", "== " + lib + " " + real + "\nfile " + real + " is not owned by any package\n", false, "8.3", noBuilt},
		{"the command fails", "", true, "8.3", fallback},
		{"an answer over the bound", owned + strings.Repeat("#", sitesource.MaxModPHPAnswer), false, "8.3", fallback},
	} {
		s, f, m := serverMigrate(t)
		rhelModPHPServer(t, f, "<VirtualHost *:443>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n</VirtualHost>\n")
		if !tc.unanswered {
			f.answers[sitesource.ModPHPPackagesCommand] = tc.answer
		}
		f.site = scannedSite(t, map[string]string{"index.php": "<?php echo 1;\n"})
		plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
		if err != nil || plan.Site == nil || plan.Site.Server != "apache" {
			t.Fatalf("%s: plan = %+v %v", tc.name, plan, err)
		}
		notes := notesText(plan.NotCarried)
		if plan.Site.PHPSource != "php"+tc.php+"-fpm" || plan.PHPSource != plan.Site.PHPSource || plan.Site.PHP != tc.php || !strings.Contains(notes, "info "+modPHPConf+" line 1: "+tc.note) {
			t.Errorf("%s: PHP %q (%q, %q), notes:\n%s\nwant %s and %q", tc.name, plan.Site.PHPSource, plan.PHPSource, plan.Site.PHP, notes, tc.php, tc.note)
		}
		if n := count(f.commands, sitesource.ModPHPPackagesCommand); n != 1 {
			t.Errorf("%s: the package manager was asked %d times", tc.name, n)
		}
	}
}

// A site whose virtual host hands its PHP to PHP-FPM is not mod_php's: the
// old server's package manager is not asked.
func TestServerPlanAsksNoPackageForAPHPFPMSite(t *testing.T) {
	s, f, m := serverMigrate(t)
	rhelModPHPServer(t, f, "<VirtualHost *:443>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n    <FilesMatch \\.php$>\n        SetHandler \"proxy:unix:/run/php-fpm/www.sock|fcgi://localhost\"\n    </FilesMatch>\n</VirtualHost>\n")
	f.answers[sitesource.ModPHPPackagesCommand] = "== /etc/httpd/modules/libphp.so /usr/lib64/httpd/modules/libphp.so\nphp 8.2.27\n"
	f.site = scannedSite(t, map[string]string{"index.php": "<?php echo 1;\n"})
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Site == nil {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	if n := count(f.commands, sitesource.ModPHPPackagesCommand); n != 0 || plan.Site.PHPSource == "php8.2-fpm" {
		t.Errorf("a PHP-FPM site asked the package manager %d times, PHP %q", n, plan.Site.PHPSource)
	}
}

// A move from a Debian server whose Apache loads mod_php from
// /usr/lib/apache2/modules/libphp8.3.so, with no line of its own
// configuration that hands PHP files to a handler, so the blog's virtual
// host's own php_value line alone shows mod_php: the plan takes PHP 8.3
// from the library's name, with a note naming its LoadModule line, not
// the old guess, the server's only PHP-FPM (PHP 8.2), and the old
// server's package manager is never asked.
func TestServerPlanTakesAVirtualHostsModPHPVersionFromDebiansLibrary(t *testing.T) {
	const load = "/etc/apache2/mods-enabled/php8.3.load"
	s, f, m := serverMigrate(t)
	vhost := "<VirtualHost *:443>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n    php_value max_input_vars 2000\n</VirtualHost>\n"
	apacheOnly(t, f, debianBlogConf, vhost)
	list := "Included configuration files:\n  (*) " + debianApacheConf + "\n    (1) /etc/apache2/mods-enabled/mpm_prefork.load\n    (1) " + load + "\n    (2) " + debianBlogConf + "\n"
	inc, err := sitesource.ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	command, _ := inc.FilesCommand()
	f.answers[sitesource.ApacheIncludesCommand] = list
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	f.answers[command] = "== " + debianApacheConf + "\n" + enc("IncludeOptional mods-enabled/*.load\nIncludeOptional sites-enabled/*.conf\n") + "\n" +
		"== /etc/apache2/mods-enabled/mpm_prefork.load\n" + enc("LoadModule mpm_prefork_module /usr/lib/apache2/modules/mod_mpm_prefork.so\n") + "\n" +
		"== " + load + "\n" + enc("# Conflicts: php5\n# Depends: mpm_prefork\nLoadModule php_module /usr/lib/apache2/modules/libphp8.3.so\n") + "\n" +
		"== " + debianBlogConf + "\n" + enc(vhost) + "\n"
	f.answers[sitesource.ApacheModulesCommand] = "Loaded Modules:\n core_module (static)\n so_module (static)\n mpm_prefork_module (shared)\n php_module (shared)\n"
	f.answers[sitesource.FPMVersionsCommand] = "== /usr/sbin/php-fpm8.2 PHP 8.2.13 (fpm-fcgi) (built: Nov 21 2023)\n"
	f.site = scannedSite(t, map[string]string{"index.php": "<?php echo 1;\n"})
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Site == nil || plan.Site.Server != "apache" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	notes := notesText(plan.NotCarried)
	for _, line := range []string{
		"info " + debianBlogConf + " line 1: The website's PHP ran in Apache's mod_php on the old server: its virtual host hands PHP files to no other handler, and Apache took the virtual host's PHP lines",
		"info " + debianBlogConf + " line 1: The website's PHP ran in Apache's mod_php. Apache loads it from /usr/lib/apache2/modules/libphp8.3.so (LoadModule in " + load + " line 3), a file whose name says PHP 8.3, so PHP 8.3 is the website's version.",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("not carried lacks %q:\n%s", line, notes)
		}
	}
	if strings.Contains(notes, "PHP 8.2") || strings.Contains(notes, "package manager") {
		t.Errorf("the old guess or the package manager is in the notes:\n%s", notes)
	}
	if plan.Site.PHPSource != "php8.3-fpm" || plan.PHPSource != plan.Site.PHPSource || plan.Site.PHP != "8.3" {
		t.Errorf("PHP %q (%q, %q), want php8.3-fpm", plan.Site.PHPSource, plan.PHPSource, plan.Site.PHP)
	}
	if len(plan.Converted) != 1 || plan.Converted[0].Path != "max_input_vars" || plan.Converted[0].File != debianBlogConf {
		t.Errorf("converted %+v", plan.Converted)
	}
	if n := count(f.commands, sitesource.ModPHPPackagesCommand); n != 0 {
		t.Errorf("the package manager was asked %d times", n)
	}
}

// A move from a RHEL server whose mod_php library, modules/libphp.so, no
// package owns (rpm's "not owned" line), on a server with two PHP-FPM
// versions of PHP 8, where the old guess cannot decide: the plan takes the
// version PHP built into the library itself (X-Powered-By: PHP/8.2.27),
// with a note naming the file and its LoadModule line. Without that
// string, or with one of another major version, the version is not known
// and the note says why. The old server is asked once.
func TestServerPlanTakesModPHPsVersionBuiltIntoItsLibrary(t *testing.T) {
	const (
		lib  = "/etc/httpd/modules/libphp.so"
		real = "/usr/lib64/httpd/modules/libphp.so"
		at   = "/etc/httpd/conf.modules.d/20-php.conf line 4"
	)
	answer := func(built ...string) string {
		block := "file " + real + " is not owned by any package\n"
		for _, v := range built {
			block += "X-Powered-By: PHP/" + v + "\n"
		}
		return "== " + lib + " " + real + "\n" + block + "== " + real + " " + real + "\n" + block
	}
	loads := "The website's PHP ran in Apache's mod_php. Apache loads it from " + lib + " (LoadModule in " + at + "), and the old server's package manager (rpm) did not name a package that installed that file. The file it leads to (" + real + ") itself holds "
	unknown := " The old server's PHP-FPM programs are PHP 8.2, 8.3, more than one of that major version, so which PHP version the website ran is not known, and this server's default PHP version is taken. Check the old server's (php -v there) and set the same here before cutover."
	for _, tc := range []struct {
		name, answer, php, note string
	}{
		{"PHP 8.2 built in", answer("8.2.27"), "8.2", loads + "the version PHP built into it, in the header it sends (X-Powered-By: PHP/8.2.27), so PHP 8.2 is the website's version."},
		{"PHP 8.3 built in", answer("8.3.19"), "8.3", loads + "the version PHP built into it, in the header it sends (X-Powered-By: PHP/8.3.19), so PHP 8.3 is the website's version."},
		{"none built in", answer(), "", loads + "no version PHP built into it (X-Powered-By: PHP/X.Y.Z) either." + unknown},
		{"another major version", answer("7.4.33"), "", loads + "the version PHP built into it, in the header it sends (X-Powered-By: PHP/7.4.33). That is PHP 7, while the old server's Apache loads PHP 8's module (php_module), so that version is not taken either." + unknown},
	} {
		s, f, m := serverMigrate(t)
		rhelModPHPServer(t, f, "<VirtualHost *:443>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n</VirtualHost>\n")
		f.answers[sitesource.FPMVersionsCommand] = "== /opt/remi/php82/root/usr/sbin/php-fpm PHP 8.2.27 (fpm-fcgi) (built: Dec 17 2024 10:00:00)\n== /opt/remi/php83/root/usr/sbin/php-fpm PHP 8.3.19 (fpm-fcgi) (built: Mar 12 2025 10:00:00)\n"
		f.answers[sitesource.ModPHPPackagesCommand] = tc.answer
		f.site = scannedSite(t, map[string]string{"index.php": "<?php echo 1;\n"})
		plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
		if err != nil || plan.Site == nil || plan.Site.Server != "apache" {
			t.Fatalf("%s: plan = %+v %v", tc.name, plan, err)
		}
		// With no version known the plan takes this server's default PHP.
		source := ""
		if tc.php != "" {
			source = "php" + tc.php + "-fpm"
		}
		notes := notesText(plan.NotCarried)
		if plan.Site.PHPSource != source || plan.PHPSource != source || tc.php != "" && plan.Site.PHP != tc.php || !strings.Contains(notes, "info "+modPHPConf+" line 1: "+tc.note) {
			t.Errorf("%s: PHP %q (%q), notes:\n%s\nwant %q and %q", tc.name, plan.Site.PHPSource, plan.Site.PHP, notes, tc.php, tc.note)
		}
		if n := count(f.commands, sitesource.ModPHPPackagesCommand); n != 1 {
			t.Errorf("%s: the old server was asked %d times", tc.name, n)
		}
	}
}
