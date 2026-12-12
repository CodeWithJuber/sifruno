package hostaccounts

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
	"sifruno/internal/sitemodel"
	"sifruno/internal/sitesource"
)

// modPHPConf is the virtual host file of the mod_php site the tests move.
const modPHPConf = "/etc/httpd/conf.d/blog.conf"

// modPHPSite is an Apache site whose PHP was mod_php, with its virtual
// host's top-level PHP lines read from lines at line 4 on.
func modPHPSite(t *testing.T, lines ...string) sitesource.ServerSite {
	t.Helper()
	vhost := "<VirtualHost *:80>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n    " + strings.Join(lines, "\n    ") + "\n</VirtualHost>\n"
	sites, err := sitesource.ParseApache(modPHPConf, []byte(vhost))
	if err != nil {
		t.Fatal(err)
	}
	site := sitesource.ServerSites(nil, sites, nil)[0]
	if !site.PHPValue.ModPHP || !site.Movable() {
		t.Fatalf("not a movable mod_php site: %+v", site)
	}
	return site
}

func notesText(list []sitemodel.Item) string {
	var lines []string
	for _, item := range list {
		lines = append(lines, item.Part+" "+item.Where+": "+item.Text)
	}
	return strings.Join(lines, "\n")
}

// The live probe's case a (Apache 2.4.58, mod_php 8.3.6): the root
// .htaccess's php_value beats the virtual host's php_value, and cannot
// change what the virtual host set with php_admin_value, which stays
// locked. mod_php reads no PHP-FPM pool and no .user.ini.
func TestModPHPSettingsLieUnderTheRootHtaccess(t *testing.T) {
	site := modPHPSite(t, "php_value memory_limit 111M", "php_admin_value max_execution_time 17", "php_value max_input_vars 2000")
	site.Pool = "/etc/php-fpm.d/www.conf [www]"
	site.PoolPHP = htaccess.FPMPoolSettings("/etc/php-fpm.d/www.conf", []htaccess.PoolLine{{Line: 420, Directive: "php_admin_value", Name: "upload_max_filesize", Value: " 1G"}})
	scanned := scannedSite(t, map[string]string{
		".htaccess": "php_value memory_limit 99M\nphp_value max_execution_time 44\n",
		".user.ini": "post_max_size = 48M\n",
	})
	conv := htaccess.ConvertSite(scanned)
	items := serverPHPSettings(&conv, scanned, site)
	want := []htaccess.PHPSetting{
		{File: ".htaccess", Line: 1, Name: "memory_limit", Value: "99M"},
		{File: modPHPConf, Line: 5, Name: "max_execution_time", Value: "17", Admin: true},
		{File: modPHPConf, Line: 6, Name: "max_input_vars", Value: "2000"},
	}
	if !conv.Native || !reflect.DeepEqual(conv.PHPSettings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v", conv.PHPSettings, want)
	}
	notes := notesText(items)
	for _, line := range []string{
		"info " + modPHPConf + " line 1: The website's PHP ran in Apache's mod_php on the old server",
		"php .htaccess line 2: The PHP setting max_execution_time in the website's .htaccess is not carried: Apache on the old server sets it for the website with a php_admin line (" + modPHPConf + " line 5), which a .htaccess line cannot change, so the line did nothing there.",
		"php /etc/php-fpm.d/www.conf [www]: The PHP-FPM pool /etc/php-fpm.d/www.conf [www] did not run this website's PHP on the old server, mod_php did, so the pool's PHP settings are not carried.",
		"php .user.ini: The website's .user.ini sets PHP settings, but the old server ran the website's PHP in Apache's mod_php, which does not read that file, so they did nothing there and are not carried.",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("not carried lacks %q:\n%s", line, notes)
		}
	}
	if len(items) != 4 {
		t.Errorf("%d items:\n%s", len(items), notes)
	}
	for _, s := range conv.PHPSettings {
		if !htaccess.CarriedPHPSetting(s) {
			t.Fatalf("%+v is not one the broker records", s)
		}
	}
}

// A <Directory> for a folder below the document root carries its settings
// for that folder, over the site's as the copy carries them (the root
// .htaccess's over the virtual host's), and a php_admin line of the site's
// still locks its name there.
func TestModPHPFolderSettingsLieOverTheSites(t *testing.T) {
	site := modPHPSite(t, "php_admin_value max_execution_time 17", "<Directory /var/www/blog/sub>", "    php_value memory_limit 133M", "    php_value max_execution_time 90", "    php_flag engine off", "</Directory>")
	scanned := scannedSite(t, map[string]string{".htaccess": "php_value memory_limit 99M\n"})
	conv := htaccess.ConvertSite(scanned)
	items := serverPHPSettings(&conv, scanned, site)
	want := []htaccess.FolderPHP{{Path: "/sub/", Settings: []htaccess.PHPSetting{{File: modPHPConf, Line: 6, Name: "memory_limit", Value: "133M"}}}}
	if !reflect.DeepEqual(conv.PHPFolders, want) {
		t.Fatalf("folders\n%+v\nwant\n%+v", conv.PHPFolders, want)
	}
	notes := notesText(items)
	for _, line := range []string{
		"php " + modPHPConf + " line 7: The PHP setting max_execution_time for the folder /sub/, in the virtual host's <Directory /var/www/blog/sub> (" + modPHPConf + " line 5), is not carried: the old server locks it for the whole website with a php_admin line (" + modPHPConf + " line 4)",
		"php " + modPHPConf + " line 8: php_flag engine off for the folder /sub/",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("not carried lacks %q:\n%s", line, notes)
		}
	}
}

// A php_admin line that does not carry still locked its setting, so the
// .htaccess line for it did nothing; a php_admin line a later php_value
// replaced locked nothing (the live probe's case d), so the .htaccess line
// goes over it, unlocked.
func TestModPHPLocksFollowTheLineThatWon(t *testing.T) {
	site := modPHPSite(t, "php_admin_value memory_limit none", "php_admin_value upload_max_filesize 155M", "php_value upload_max_filesize 66M")
	scanned := scannedSite(t, map[string]string{".htaccess": "php_value memory_limit 99M\nphp_value upload_max_filesize 99M\n"})
	conv := htaccess.ConvertSite(scanned)
	items := serverPHPSettings(&conv, scanned, site)
	if want := []htaccess.PHPSetting{{File: ".htaccess", Line: 2, Name: "upload_max_filesize", Value: "99M"}}; !reflect.DeepEqual(conv.PHPSettings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v", conv.PHPSettings, want)
	}
	if notes := notesText(items); len(items) != 2 || !strings.Contains(notes, "php .htaccess line 1: The PHP setting memory_limit in the website's .htaccess is not carried: Apache on the old server sets it for the website with a php_admin line ("+modPHPConf+" line 4)") {
		t.Fatalf("not carried:\n%s", notes)
	}
	// The site's own notes name both virtual host lines that do not carry.
	notes := notesText(site.Notes)
	for _, line := range []string{
		"php " + modPHPConf + " line 4: The PHP setting memory_limit in the website's virtual host is not carried: a value for memory_limit this server does not carry",
		"php " + modPHPConf + " line 5: The PHP setting upload_max_filesize in the website's virtual host is not carried: a later line of the virtual host (line 6) sets it again, and mod_php keeps the later line.",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("notes lack %q:\n%s", line, notes)
		}
	}
}

// A move from a server whose Apache runs the site's PHP in mod_php: the
// plan carries the virtual host's settings under the root .htaccess's,
// names each line that does not carry with its file and line, warns of a
// firewall the virtual host made PHP run, and leaves the server's PHP-FPM
// pool, which did not serve the site, out.
func TestServerPlanCarriesModPHPVirtualHostSettings(t *testing.T) {
	s, f, m := serverMigrate(t)
	apacheOnly(t, f, modPHPConf, "<VirtualHost *:443>\n"+
		"    ServerName blog.example.test\n"+
		"    DocumentRoot /var/www/blog\n"+
		"    php_value memory_limit 111M\n"+
		"    php_admin_value max_execution_time 17\n"+
		"    php_admin_flag log_errors on\n"+
		"    php_admin_value auto_prepend_file /var/www/blog/wordfence-waf.php\n"+
		"    <Directory /var/www/blog/sub>\n"+
		"        php_value memory_limit 133M\n"+
		"    </Directory>\n"+
		"</VirtualHost>\n")
	f.answers[sitesource.FPMPoolsCommand] = "== /etc/php-fpm.d/www.conf\n1:[www]\n38:listen = /run/php-fpm/www.sock\n420:php_admin_value[upload_max_filesize] = 1G\n"
	f.site = scannedSite(t, map[string]string{".htaccess": "php_value memory_limit 99M\nphp_value max_execution_time 44\n", ".user.ini": "post_max_size = 48M\n"})
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Tier != "native" || plan.Site == nil || plan.Site.Server != "apache" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	// The site's own settings; the folder /sub/'s are checked after.
	moved, inFolder := map[string]MigrationFolder{}, []MigrationFolder{}
	for _, c := range plan.Converted {
		if strings.Contains(c.Rule, " for the folder ") {
			inFolder = append(inFolder, c)
			continue
		}
		moved[c.Path] = c
	}
	if want := []MigrationFolder{{File: modPHPConf, Path: "memory_limit", Rule: "PHP setting 133M for the folder /sub/ and the folders below it"}}; !reflect.DeepEqual(inFolder, want) {
		t.Errorf("folder settings = %+v, want %+v", inFolder, want)
	}
	for name, want := range map[string]MigrationFolder{
		"memory_limit":       {File: ".htaccess", Path: "memory_limit", Rule: "PHP setting 99M"},
		"max_execution_time": {File: modPHPConf, Path: "max_execution_time", Rule: "PHP setting 17" + lockedPHPText},
		"log_errors":         {File: modPHPConf, Path: "log_errors", Rule: "PHP setting on" + lockedPHPText},
	} {
		if moved[name] != want {
			t.Errorf("%s = %+v, want %+v", name, moved[name], want)
		}
	}
	if _, ok := moved["upload_max_filesize"]; ok || len(moved) != 3 {
		t.Errorf("converted %+v", plan.Converted)
	}
	warnings := strings.Join(plan.TierWarnings, "\n")
	if !strings.Contains(warnings, modPHPConf+" line 7 (auto_prepend_file): the old server's Apache virtual host set it for mod_php, which made PHP run a file before every script") {
		t.Errorf("warnings:\n%s", warnings)
	}
	notes := notesText(plan.NotCarried)
	for _, line := range []string{
		"php .htaccess line 2: The PHP setting max_execution_time in the website's .htaccess is not carried: Apache on the old server sets it for the website with a php_admin line (" + modPHPConf + " line 5)",
		"php /etc/php-fpm.d/www.conf [www]: The PHP-FPM pool /etc/php-fpm.d/www.conf [www] did not run this website's PHP on the old server, mod_php did",
		"php .user.ini: The website's .user.ini sets PHP settings, but the old server ran the website's PHP in Apache's mod_php",
		"info " + modPHPConf + " line 1: The website's PHP ran in Apache's mod_php on the old server",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("not carried lacks %q:\n%s", line, notes)
		}
	}

	// engine off ran none of the site's scripts: the listing says the site
	// does not move, naming the line.
	apacheOnly(t, f, modPHPConf, "<VirtualHost *:443>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n    php_admin_flag engine off\n</VirtualHost>\n")
	sites, err := s.migrationSites(context.Background(), m.ID)
	if err != nil || len(sites) != 1 {
		t.Fatalf("sites = %+v %v", sites, err)
	}
	if blog := sites[0]; blog.Movable || len(blog.Refused) != 1 || blog.Refused[0].Where != modPHPConf+" line 4" || !strings.Contains(blog.Refused[0].Text, "Sifruno does not move a website whose scripts were off") {
		t.Fatalf("blog = %+v", blog)
	}
}

// loadedSite is the blog site of vhost, read with Apache's list of loaded
// modules naming the modules given (none: a list not read), as a move
// from another server reads it.
func loadedSite(t *testing.T, vhost string, modules ...string) sitesource.ServerSite {
	t.Helper()
	mods := sitesource.ApacheModules{}
	if len(modules) > 0 {
		mods = sitesource.ParseApacheModules([]byte("Loaded Modules:\n core_module (static)\n " + strings.Join(modules, " (shared)\n ") + " (shared)\n"))
	}
	sites, err := sitesource.ParseApacheLoaded(modPHPConf, []byte(vhost), mods)
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	return sitesource.ServerSites(nil, sites, nil)[0]
}

// folderHtaccess is a folder's .htaccess: a line at the top, one for a
// setting the virtual host locks, and one PHP 7's module read.
const folderHtaccess = "php_value memory_limit 64M\nphp_value max_execution_time 90\n<IfModule mod_php7.c>\n  php_value max_input_vars 5000\n</IfModule>\n"

// A folder's .htaccess under mod_php carries what mod_php applied for the
// folder, over the site's settings as the copy carries them; a line for a
// setting the virtual host locked, and one inside an <IfModule> for a PHP
// module the old server did not load, did nothing there and are notes.
func TestModPHPFolderHtaccessCarries(t *testing.T) {
	vhost := "<VirtualHost *:80>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n    php_value memory_limit 111M\n    php_admin_value max_execution_time 17\n</VirtualHost>\n"
	site := loadedSite(t, vhost, "mpm_prefork_module", "php_module")
	scanned := scannedSite(t, map[string]string{".htaccess": "php_value memory_limit 99M\n", "sub/.htaccess": folderHtaccess})
	conv := htaccess.ConvertSite(scanned)
	if !conv.Native || len(conv.FolderLines) != 3 {
		t.Fatalf("conversion %+v", conv)
	}
	items := serverPHPSettings(&conv, scanned, site)
	want := []htaccess.FolderPHP{{Path: "/sub/", Settings: []htaccess.PHPSetting{{File: "sub/.htaccess", Line: 1, Name: "memory_limit", Value: "64M"}}}}
	if !reflect.DeepEqual(conv.PHPFolders, want) || len(conv.Warnings) != 0 {
		t.Fatalf("folders\n%+v\nwant\n%+v\nwarnings %+v", conv.PHPFolders, want, conv.Warnings)
	}
	notes := notesText(items)
	for _, line := range []string{
		"php sub/.htaccess line 4: The PHP setting max_input_vars for the folder /sub/, in the folder's .htaccess (sub/.htaccess line 4), is not carried: it is inside <IfModule mod_php7.c>, which Apache reads only when PHP 7's module is loaded, and the list of modules the old server's Apache loads (httpd -M) names PHP 8's module, php_module, so the line did nothing on the old server.",
		"php sub/.htaccess line 2: The PHP setting max_execution_time for the folder /sub/, in the folder's .htaccess (sub/.htaccess line 2), is not carried: the old server locks it for the whole website with a php_admin line (" + modPHPConf + " line 5)",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("not carried lacks %q:\n%s", line, notes)
		}
	}
	// loadedSite reads no configuration outside the virtual host, so
	// whether Apache read the file (AllowOverride) is not known, and one
	// note says so.
	if len(items) != 4 || !strings.Contains(notes, "php sub/.htaccess line 1: Whether the old server's Apache read the .htaccess of the folder /sub/ (sub/.htaccess) is not known: Sifruno did not read Apache's configuration outside the virtual host.") {
		t.Errorf("%d items:\n%s", len(items), notes)
	}
	// The same folder on a server whose module was PHP 7's: its section
	// held.
	conv = htaccess.ConvertSite(scanned)
	serverPHPSettings(&conv, scanned, loadedSite(t, vhost, "mpm_prefork_module", "php7_module"))
	if len(conv.PHPFolders) != 1 || len(conv.PHPFolders[0].Settings) != 2 || conv.PHPFolders[0].Settings[0].Name != "max_input_vars" {
		t.Fatalf("PHP 7: %+v", conv.PHPFolders)
	}
}

// Under PHP-FPM a folder's .htaccess carries nothing and is a note; with
// no module that reads php_value, Apache answered the folder with an
// error, which is a warning the plan lists.
func TestPHPFPMFolderHtaccessIsANote(t *testing.T) {
	vhost := "<VirtualHost *:80>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n    <FilesMatch \\.php$>\n        SetHandler \"proxy:unix:/run/php-fpm/www.sock|fcgi://localhost\"\n    </FilesMatch>\n</VirtualHost>\n"
	scanned := scannedSite(t, map[string]string{"sub/.htaccess": folderHtaccess})
	conv := htaccess.ConvertSite(scanned)
	items := serverPHPSettings(&conv, scanned, loadedSite(t, vhost, "mpm_event_module", "php_module", "proxy_module", "proxy_fcgi_module"))
	if !conv.Native || conv.PHPFolders != nil || len(conv.Warnings) != 0 || len(items) != 1 ||
		items[0].Text != "The PHP settings in the .htaccess of the folder /sub/ (sub/.htaccess line 1, and 2 more lines) are not carried: the website's PHP ran in PHP-FPM on the old server (proxy:unix:/run/php-fpm/www.sock|fcgi://localhost), and PHP-FPM reads no .htaccess file, so they did nothing for the website's PHP there. On the copy the folder runs with the website's PHP settings, as it did there." {
		t.Fatalf("folders %+v warnings %+v notes\n%s", conv.PHPFolders, conv.Warnings, notesText(items))
	}
	conv = htaccess.ConvertSite(scanned)
	items = serverPHPSettings(&conv, scanned, loadedSite(t, vhost, "mpm_event_module", "proxy_module", "proxy_fcgi_module"))
	if !conv.Native || conv.PHPFolders != nil || len(items) != 0 || len(conv.Warnings) != 1 || conv.Warnings[0].File != "sub/.htaccess" || conv.Warnings[0].Line != 1 {
		t.Fatalf("no PHP module: folders %+v warnings %+v notes\n%s", conv.PHPFolders, conv.Warnings, notesText(items))
	}
	if w := tierWarnings(conv, "php8.2-fpm"); len(w) != 1 || !strings.HasPrefix(w[0], "sub/.htaccess line 1 (php_value memory_limit): the old server's Apache loads no module that reads PHP settings") {
		t.Errorf("tier warnings %q", w)
	}
}

// A move from another server plans a folder's .htaccess settings mod_php
// applied as the folder's, beside the virtual host's.
func TestServerPlanCarriesAFoldersHtaccessSettings(t *testing.T) {
	s, f, m := serverMigrate(t)
	apacheOnly(t, f, modPHPConf, "<VirtualHost *:443>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n    php_value memory_limit 111M\n</VirtualHost>\n")
	f.site = scannedSite(t, map[string]string{"wp-admin/.htaccess": "php_value memory_limit 256M\n"})
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Tier != "native" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	if !slices.Contains(plan.Converted, MigrationFolder{File: "wp-admin/.htaccess", Path: "memory_limit", Rule: "PHP setting 256M for the folder /wp-admin/ and the folders below it"}) {
		t.Errorf("converted %+v", plan.Converted)
	}
}
