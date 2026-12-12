package hostaccounts

import (
	"context"
	"encoding/base64"
	"reflect"
	"slices"
	"strconv"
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

// rootNotKnown is the note on a root .htaccess whose PHP lines carry
// although whether Apache read the file is not known: modPHPSite and
// loadedSite read no configuration outside the virtual host, so no
// AllowOverride line (sitesource.HtaccessRootPHP).
const rootNotKnown = "php .htaccess line 1: Whether the old server's Apache read the website's .htaccess (.htaccess) is not known: Sifruno did not read Apache's configuration outside the virtual host. Sifruno carries its PHP settings as written: check the website's pages on the copy before cutover."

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
		rootNotKnown,
		"php .htaccess line 2: The PHP setting max_execution_time in the website's .htaccess is not carried: Apache on the old server sets it for the website with a php_admin line (" + modPHPConf + " line 5), which a .htaccess line cannot change, so the line did nothing there.",
		"php /etc/php-fpm.d/www.conf [www]: The PHP-FPM pool /etc/php-fpm.d/www.conf [www] did not run this website's PHP on the old server, mod_php did, so the pool's PHP settings are not carried.",
		"php .user.ini: The website's .user.ini sets PHP settings, but the old server ran the website's PHP in Apache's mod_php, which does not read that file, so they did nothing there and are not carried.",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("not carried lacks %q:\n%s", line, notes)
		}
	}
	if len(items) != 5 {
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
	if notes := notesText(items); len(items) != 3 || !strings.Contains(notes, rootNotKnown) || !strings.Contains(notes, "php .htaccess line 1: The PHP setting memory_limit in the website's .htaccess is not carried: Apache on the old server sets it for the website with a php_admin line ("+modPHPConf+" line 4)") {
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
	// whether Apache read each file (AllowOverride) is not known, and one
	// note says so for each, the root's first.
	if len(items) != 5 || !strings.Contains(notes, rootNotKnown) || !strings.Contains(notes, "php sub/.htaccess line 1: Whether the old server's Apache read the .htaccess of the folder /sub/ (sub/.htaccess) is not known: Sifruno did not read Apache's configuration outside the virtual host.") {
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

// rootVhostConf and rootPHPConf are the virtual host and mod_php's
// handler of the Debian server debianRootSite reads.
const (
	rootVhostConf = "/etc/apache2/sites/blog.conf"
	rootPHPConf   = "/etc/apache2/mods-enabled/php8.3.conf"
)

// debianRootSite is the blog site of a Debian server as a move reads it:
// apache2.conf with Debian's AllowOverride None for / and /var/www,
// mod_php's handler when handler, and the virtual host holding body, with
// Apache's list of loaded modules naming modules.
func debianRootSite(t *testing.T, body string, handler bool, modules ...string) sitesource.ServerSite {
	t.Helper()
	top := "<Directory />\n    AllowOverride None\n    Require all denied\n</Directory>\n<Directory /var/www>\n    AllowOverride None\n    Require all granted\n</Directory>\nIncludeOptional mods-enabled/*.conf\nIncludeOptional sites/*.conf\n"
	vhost := "<VirtualHost *:80>\n    ServerName blog.example.test\n    DocumentRoot /var/www/blog\n" + body + "</VirtualHost>\n"
	texts := map[string]string{debianApacheConf: top, rootVhostConf: vhost}
	list := "Included configuration files:\n  (*) " + debianApacheConf + "\n"
	if handler {
		texts[rootPHPConf] = "<FilesMatch \".+\\.ph(?:ar|p|tml)$\">\n    SetHandler application/x-httpd-php\n</FilesMatch>\n"
		list += "    (9) " + rootPHPConf + "\n"
	}
	list += "    (10) " + rootVhostConf + "\n"
	inc, err := sitesource.ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	var answer strings.Builder
	for _, f := range []string{debianApacheConf, rootPHPConf, rootVhostConf} {
		if text, ok := texts[f]; ok {
			answer.WriteString("== " + f + "\n" + base64.StdEncoding.EncodeToString([]byte(text)) + "\n")
		}
	}
	mods := sitesource.ParseApacheModules([]byte("Loaded Modules:\n core_module (static)\n " + strings.Join(modules, " (shared)\n ") + " (shared)\n"))
	m, err := sitesource.ParseApacheMainLoaded(inc, []byte(answer.String()), mods)
	if err != nil {
		t.Fatal(err)
	}
	sites, err := sitesource.ParseApacheLoaded(rootVhostConf, []byte(vhost), mods)
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	m.Inherit(sites)
	return sitesource.ServerSites(nil, sites, nil)[0]
}

// A move from another Linux server carries the root .htaccess's php_value
// line only where the old server's mod_php applied it and its
// AllowOverride let Apache read it, as Apache 2.4.58 with mod_php 8.3 and
// PHP-FPM 8.3 did on a running server; otherwise the plan says the line
// did nothing, or warns that Apache answered the website with 500, and
// carries nothing from it.
func TestServerRootHtaccessPHPAsTheOldServerAppliedIt(t *testing.T) {
	const (
		all      = "    <Directory /var/www/blog>\n        AllowOverride All\n    </Directory>\n"
		fileInfo = "    <Directory /var/www/blog>\n        AllowOverride FileInfo\n    </Directory>\n"
		fpm      = "    <FilesMatch \\.php$>\n        SetHandler \"proxy:unix:/run/php/php8.3-fpm.sock|fcgi://localhost\"\n    </FilesMatch>\n"
		top      = "php_value max_input_vars 3001\n"
		inMod7   = "<IfModule mod_php7.c>\n    php_value max_input_vars 3002\n</IfModule>\n"
	)
	modPHP := []string{"mpm_prefork_module", "php_module"}
	for _, tc := range []struct {
		name, body, htaccess string
		handler              bool
		modules              []string
		// value is what carries for max_input_vars ("" for nothing);
		// warning and note are a part of the plan's warning and note.
		value, warning, note string
	}{
		{"mod_php, AllowOverride All", all, top, true, modPHP, "3001", "", ""},
		{"mod_php, 3001 then 3002 in <IfModule mod_php7.c>", all, top + inMod7, true, modPHP, "3001", "", "php .htaccess line 3: The PHP setting max_input_vars in the website's .htaccess (.htaccess line 3) is not carried: it is inside <IfModule mod_php7.c>, which Apache reads only when PHP 7's module is loaded, and the list of modules the old server's Apache loads (httpd -M) names PHP 8's module, php_module, so the line did nothing on the old server."},
		{"mod_php, the line in <IfModule mod_php7.c>", all, inMod7, true, modPHP, "", "", "is inside <IfModule mod_php7.c>"},
		{"mod_php, AllowOverride None at the document root", "", top, true, modPHP, "", "", "php .htaccess line 1: The PHP settings in the website's .htaccess (.htaccess line 1) are not carried: the old server's Apache never read that file, because AllowOverride None (" + debianApacheConf + " line 6) holds for the website's document root, with no AllowOverrideList, so they did nothing there."},
		{"mod_php, AllowOverride FileInfo", fileInfo, top, true, modPHP, "", "the old server's Apache answered every request for the website with 500 (php_value not allowed here): AllowOverride FileInfo (" + rootVhostConf + " line 5) holds there and does not allow php_value (it needs Options). Its PHP settings are not carried: check the website on the copy before cutover.", ""},
		{"mod_php, FileInfo Nonfatal=Override", strings.Replace(fileInfo, "FileInfo", "FileInfo Nonfatal=Override", 1), top, true, modPHP, "", "", "and its Nonfatal option made Apache skip such a line, so the line did nothing on the old server."},
		{"PHP-FPM with mod_php loaded", all + fpm, top, false, []string{"mpm_prefork_module", "php_module", "proxy_module", "proxy_fcgi_module"}, "", "", "php .htaccess line 1: The PHP settings in the website's .htaccess (.htaccess line 1) are not carried: the website's PHP ran in PHP-FPM on the old server (proxy:unix:/run/php/php8.3-fpm.sock|fcgi://localhost), and PHP-FPM reads no .htaccess file, so they did nothing for the website's PHP there. On the copy the website runs with the PHP settings PHP-FPM gave it, as it did there."},
		{"PHP-FPM, no PHP module", all + fpm, top, false, []string{"mpm_event_module", "proxy_module", "proxy_fcgi_module"}, "", "answered every request for the website with an error (500, Invalid command)", ""},
		{"PHP-FPM, no PHP module, the line in <IfModule mod_php7.c>", all + fpm, inMod7, false, []string{"mpm_event_module", "proxy_module", "proxy_fcgi_module"}, "", "", "PHP-FPM reads no .htaccess file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			site := debianRootSite(t, tc.body, tc.handler, tc.modules...)
			scanned := scannedSite(t, map[string]string{".htaccess": tc.htaccess})
			conv := htaccess.ConvertSite(scanned)
			if !conv.Native {
				t.Fatalf("conversion %+v", conv)
			}
			items := serverPHPSettings(&conv, scanned, site)
			notes := notesText(items)
			var value string
			for _, s := range conv.PHPSettings {
				if s.Name == "max_input_vars" {
					value = s.Value
					if s.File != ".htaccess" || s.Line != 1 {
						t.Errorf("carried from %s line %d", s.File, s.Line)
					}
				}
			}
			if value != tc.value {
				t.Errorf("max_input_vars carried %q, want %q\nnotes:\n%s", value, tc.value, notes)
			}
			var warnings []string
			for _, w := range conv.Warnings {
				warnings = append(warnings, w.File+" line "+strconv.Itoa(w.Line)+": "+w.Reason)
			}
			switch got := strings.Join(warnings, "\n"); {
			case tc.warning == "" && got != "":
				t.Errorf("warnings:\n%s", got)
			case tc.warning != "" && (len(warnings) != 1 || !strings.HasPrefix(got, ".htaccess line 1: ") || !strings.Contains(got, tc.warning)):
				t.Errorf("warnings:\n%s\nwant one with %q", got, tc.warning)
			}
			if tc.note != "" && !strings.Contains(notes, tc.note) {
				t.Errorf("notes lack %q:\n%s", tc.note, notes)
			}
			if tc.value != "" && strings.Contains(notes, ".htaccess line 1") {
				t.Errorf("a note on the carried line:\n%s", notes)
			}
		})
	}

	// nginx reads no .htaccess (a move leaves the files out at the fetch);
	// an OpenLiteSpeed site's root lines keep their own notes, one for each
	// setting, as before.
	scanned := scannedSite(t, map[string]string{".htaccess": top})
	conv := htaccess.ConvertSite(scanned)
	items := serverPHPSettings(&conv, scanned, sitesource.ServerSite{Server: "nginx", PHPPass: "unix:/run/php/php8.3-fpm.sock"})
	if conv.PHPSettings != nil || len(items) != 1 || items[0].Text != "The PHP settings in the website's .htaccess (.htaccess line 1) are not carried: the old server's web server, nginx, does not read .htaccess files, so they did nothing there." {
		t.Errorf("nginx: %+v %s", conv.PHPSettings, notesText(items))
	}
	conv = htaccess.ConvertSite(scanned)
	items = serverPHPSettings(&conv, scanned, sitesource.ServerSite{Server: "openlitespeed", PHPSource: "lsphp83"})
	if conv.PHPSettings != nil || len(items) != 1 || items[0].Where != ".htaccess line 1" || items[0].Text != "The PHP setting max_input_vars in the website's .htaccess is not carried: OpenLiteSpeed does not read PHP settings from .htaccess files, so the line did nothing on the old server." {
		t.Errorf("openlitespeed: %+v %s", conv.PHPSettings, notesText(items))
	}
}

// Under mod_php the root .htaccess's lines that applied still lie over the
// virtual host's and under a php_admin line's lock, and the folders'
// .htaccess lines over those: virtual host, root .htaccess, folders.
func TestServerRootHtaccessPHPKeepsModPHPsOrder(t *testing.T) {
	body := "    php_value memory_limit 111M\n    php_admin_value max_execution_time 17\n    php_value max_input_vars 1000\n    <Directory /var/www/blog>\n        AllowOverride All\n    </Directory>\n"
	site := debianRootSite(t, body, true, "mpm_prefork_module", "php_module")
	scanned := scannedSite(t, map[string]string{
		".htaccess":     "php_value memory_limit 99M\nphp_value max_execution_time 44\n<IfModule mod_php7.c>\n    php_value max_input_vars 7777\n</IfModule>\n",
		"sub/.htaccess": "php_value memory_limit 64M\n",
	})
	conv := htaccess.ConvertSite(scanned)
	items := serverPHPSettings(&conv, scanned, site)
	want := []htaccess.PHPSetting{
		{File: ".htaccess", Line: 1, Name: "memory_limit", Value: "99M"},
		{File: rootVhostConf, Line: 5, Name: "max_execution_time", Value: "17", Admin: true},
		{File: rootVhostConf, Line: 6, Name: "max_input_vars", Value: "1000"},
	}
	if !reflect.DeepEqual(conv.PHPSettings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v\nnotes\n%s", conv.PHPSettings, want, notesText(items))
	}
	if f := conv.PHPFolders; len(f) != 1 || f[0].Path != "/sub/" || len(f[0].Settings) != 1 || f[0].Settings[0].Value != "64M" {
		t.Errorf("folders %+v", f)
	}
	notes := notesText(items)
	for _, line := range []string{
		"php .htaccess line 2: The PHP setting max_execution_time in the website's .htaccess is not carried: Apache on the old server sets it for the website with a php_admin line (" + rootVhostConf + " line 5)",
		"php .htaccess line 4: The PHP setting max_input_vars in the website's .htaccess (.htaccess line 4) is not carried: it is inside <IfModule mod_php7.c>",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("notes lack %q:\n%s", line, notes)
		}
	}
	if len(items) != 3 || items[0].Part != "info" || !strings.HasPrefix(items[1].Text, "The PHP setting max_input_vars") {
		t.Errorf("%d items:\n%s", len(items), notes)
	}
}
