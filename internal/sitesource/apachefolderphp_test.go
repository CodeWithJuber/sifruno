package sitesource

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
)

// folderVhost is a mod_php site's virtual host whose <Directory> sections
// give folders below its document root PHP settings of their own (lines
// 6 to 20), beside sections whose lines stay notes: a condition Sifruno
// does not decide, pattern sections, a section within a folder's
// <Directory>, a <Location> and a folder outside the site.
const folderVhost = `<VirtualHost *:80>
    ServerName blog.example.test
    DocumentRoot /var/www/blog
    php_value memory_limit 128M
    php_admin_value max_execution_time 30
    <Directory /var/www/blog/sub>
        php_value memory_limit 256M
        php_admin_value upload_max_filesize 32M
    </Directory>
    <Directory /var/www/blog/sub/deep/>
        <IfModule mod_php.c>
            php_value max_input_vars 3000
        </IfModule>
        <IfDefine STAGING>
            php_value max_input_vars 1
        </IfDefine>
    </Directory>
    <Directory /var/www/blog/x/../uploads>
        php_flag engine off
    </Directory>
    <DirectoryMatch ^/var/www/blog/sub>
        php_value post_max_size 1M
    </DirectoryMatch>
    <Directory /var/www/blog/s*>
        php_value post_max_size 2M
    </Directory>
    <Directory ~ ^/var/www/blog/sub>
        php_value post_max_size 3M
    </Directory>
    <Directory /var/www/blog/sub>
        <Files index.php>
            php_value post_max_size 4M
        </Files>
    </Directory>
    <Location /sub>
        php_value post_max_size 5M
    </Location>
    <Directory /var/www/other>
        php_value post_max_size 6M
    </Directory>
    <FilesMatch \.php$>
        SetHandler application/x-httpd-php
    </FilesMatch>
</VirtualHost>
`

// A mod_php site keeps the lines of each <Directory> for one folder below
// its document root, judged as its lines for the whole site, for that
// folder; ModPHPFolders merges them with the folders' .htaccess lines
// over the site's own settings.
func TestModPHPDirectoriesBelowTheDocumentRoot(t *testing.T) {
	const file = "/etc/httpd/conf.d/blog.conf"
	sites, err := ParseApache(file, []byte(folderVhost))
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	a := sites[0]
	section := func(path string, line string) string {
		return "<Directory " + path + "> (" + file + " line " + line + ")"
	}
	want := []htaccess.FolderPHPLine{
		{Path: "/sub/", File: file, Line: 7, Directive: "php_value", Name: "memory_limit", Value: "256M", Section: section("/var/www/blog/sub", "6")},
		{Path: "/sub/", File: file, Line: 8, Directive: "php_admin_value", Name: "upload_max_filesize", Value: "32M", Section: section("/var/www/blog/sub", "6")},
		{Path: "/sub/deep/", File: file, Line: 12, Directive: "php_value", Name: "max_input_vars", Value: "3000", Section: section("/var/www/blog/sub/deep/", "10")},
		{Path: "/uploads/", File: file, Line: 19, Directive: "php_flag", Name: "engine", Value: "off", Section: section("/var/www/blog/x/../uploads", "18")},
	}
	if !reflect.DeepEqual(a.FolderPHP, want) {
		t.Fatalf("folder lines\n%+v\nwant\n%+v", a.FolderPHP, want)
	}
	wantSite := []htaccess.PHPSetting{
		{File: file, Line: 4, Name: "memory_limit", Value: "128M"},
		{File: file, Line: 5, Name: "max_execution_time", Value: "30", Admin: true},
	}
	if !a.PHPValue.ModPHP || !reflect.DeepEqual(a.PHPValue.Settings, wantSite) || len(a.Refused) != 0 {
		t.Fatalf("site settings %+v, refused %+v", a.PHPValue.Settings, a.Refused)
	}
	notes := items(a.Notes)
	for _, line := range []string{
		file + " line 15: php_value max_input_vars: it is inside <IfDefine STAGING> (" + file + " line 14), which Apache reads only when its condition holds",
		file + " line 22: php_value post_max_size: the virtual host sets this in <DirectoryMatch ^/var/www/blog/sub> (" + file + " line 21), which names folders with a wildcard or a regular expression",
		file + " line 25: php_value post_max_size: the virtual host sets this in <Directory /var/www/blog/s*> (" + file + " line 24)",
		file + " line 28: php_value post_max_size: the virtual host sets this in <Directory ~ ^/var/www/blog/sub> (" + file + " line 27)",
		file + " line 32: php_value post_max_size: it is inside <Directory /var/www/blog/sub> (" + file + " line 30), so on the old server it applied there only",
		file + " line 36: php_value post_max_size: it is inside <Location /sub> (" + file + " line 35), so on the old server it applied there only",
		file + " line 39: php_value post_max_size: it is inside <Directory /var/www/other> (" + file + " line 38), so on the old server it applied there only",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("notes lack %q:\n%s", line, notes)
		}
	}
	if n := strings.Count(notes, "\n") + 1; n != 7 {
		t.Errorf("%d notes:\n%s", n, notes)
	}

	// The folders' .htaccess lines merge after the <Directory> sections.
	f, err := htaccess.Parse([]byte("php_value upload_max_filesize 8M\nphp_value memory_limit 64M\n"))
	if err != nil {
		t.Fatal(err)
	}
	lines := append(htaccess.HtaccessFolderPHPLines(f, "sub/deep/.htaccess", "/sub/deep/"), a.FolderPHP...)
	folders, folderNotes, warnings := ModPHPFolders(lines, a.PHPValue.Settings, a.PHPValue.AdminNotCarried)
	wantFolders := []htaccess.FolderPHP{
		{Path: "/sub/", Settings: []htaccess.PHPSetting{
			{File: file, Line: 7, Name: "memory_limit", Value: "256M"},
			{File: file, Line: 8, Name: "upload_max_filesize", Value: "32M", Admin: true},
		}},
		{Path: "/sub/deep/", Settings: []htaccess.PHPSetting{
			{File: file, Line: 12, Name: "max_input_vars", Value: "3000"},
			{File: "sub/deep/.htaccess", Line: 2, Name: "memory_limit", Value: "64M"},
		}},
	}
	if !reflect.DeepEqual(folders, wantFolders) || len(warnings) != 0 {
		t.Fatalf("folders\n%+v\nwant\n%+v\nwarnings %+v", folders, wantFolders, warnings)
	}
	got := items(folderNotes)
	for _, line := range []string{
		file + " line 19: php_flag engine off for the folder /uploads/ (in the virtual host's <Directory /var/www/blog/x/../uploads> (" + file + " line 18)): the old server's mod_php ran no PHP file in that folder or below it",
		"sub/deep/.htaccess line 1: The PHP setting upload_max_filesize for the folder /sub/deep/, in the folder's .htaccess (sub/deep/.htaccess line 1), is not carried: the folder /sub/ above it locks it with a php_admin line (" + file + " line 8)",
	} {
		if !strings.Contains(got, line) {
			t.Errorf("folder notes lack %q:\n%s", line, got)
		}
	}
	if len(folderNotes) != 2 || folderNotes[0].Part != "php" {
		t.Errorf("folder notes %+v", folderNotes)
	}
	if f, n, w := ModPHPFolders(nil, a.PHPValue.Settings, nil); f != nil || n != nil || w != nil {
		t.Errorf("no lines: %+v %+v %+v", f, n, w)
	}
}

// A site whose document root is / names its folders from /.
func TestModPHPDirectoryBelowTheRootFolder(t *testing.T) {
	const file = "/etc/httpd/conf.d/root.conf"
	vhost := "<VirtualHost *:80>\nServerName root.example.test\nDocumentRoot /\n<Directory /srv/app>\nphp_value memory_limit 256M\n</Directory>\n<Directory />\nphp_value max_input_vars 2000\n</Directory>\n<FilesMatch \\.php$>\nSetHandler application/x-httpd-php\n</FilesMatch>\n</VirtualHost>\n"
	sites, err := ParseApache(file, []byte(vhost))
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	a := sites[0]
	want := []htaccess.FolderPHPLine{{Path: "/srv/app/", File: file, Line: 5, Directive: "php_value", Name: "memory_limit", Value: "256M", Section: "<Directory /srv/app> (" + file + " line 4)"}}
	if !reflect.DeepEqual(a.FolderPHP, want) || len(a.PHPValue.Settings) != 1 || a.PHPValue.Settings[0].Name != "max_input_vars" || len(a.Notes) != 0 {
		t.Fatalf("folder lines %+v, settings %+v, notes %s", a.FolderPHP, a.PHPValue.Settings, items(a.Notes))
	}
}

// A site whose PHP did not run in mod_php keeps no folder line: PHP-FPM
// read none, and a site whose handler nothing shows keeps the note.
func TestFolderPHPLinesOfASiteWithoutModPHP(t *testing.T) {
	const file = "/etc/httpd/conf.d/blog.conf"
	dir := "<Directory /var/www/blog/sub>\n    php_value memory_limit 256M\n</Directory>"
	fpm := blogVhost(dir, "<FilesMatch \\.php$>\n    SetHandler \"proxy:unix:/run/php-fpm/blog.sock|fcgi://localhost\"\n</FilesMatch>")
	sites, err := ParseApache(file, []byte(fpm))
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	if a := sites[0]; a.FolderPHP != nil || !strings.Contains(items(a.Notes), file+" line 5: php_value memory_limit: the virtual host hands the website's PHP to PHP-FPM") {
		t.Errorf("PHP-FPM: folder lines %+v, notes %s", a.FolderPHP, items(a.Notes))
	}

	sites, err = ParseApache(file, []byte(blogVhost(dir)))
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	if a := sites[0]; a.FolderPHP != nil || items(a.Notes) != file+" line 5: php_value memory_limit: it is inside <Directory /var/www/blog/sub> ("+file+" line 4), so on the old server it applied to that folder only. Sifruno carries PHP settings for one folder only from a site whose PHP ran in mod_php, and nothing in the old server's configuration shows that for this site. It is not carried: check that folder's pages on the copy before cutover." {
		t.Errorf("no handler: folder lines %+v, notes %s", a.FolderPHP, items(a.Notes))
	}
}

// Once the main server shows that it hands PHP files to mod_php
// (ApacheMain.Inherit judges the lines again), the folder's line is kept
// and its note goes; without that it stays a note.
func TestFolderPHPLinesJudgedAgainWithTheMainServer(t *testing.T) {
	vhost := blogVhost("<Directory /var/www/blog/sub>", "    php_value memory_limit 256M", "</Directory>")
	_, a := rhelServer(t, rhelRootTop, rhelModPHPLoad, loaded("mpm_prefork_module", "php_module"), vhost, true)
	want := []htaccess.FolderPHPLine{{Path: "/sub/", File: rhelBlog, Line: 5, Directive: "php_value", Name: "memory_limit", Value: "256M", Section: "<Directory /var/www/blog/sub> (" + rhelBlog + " line 4)"}}
	if a.ModPHP == "" || !a.PHPValue.ModPHP || !reflect.DeepEqual(a.FolderPHP, want) || strings.Contains(items(a.Notes), "memory_limit") {
		t.Fatalf("mod_php: ModPHP %q, folder lines %+v, notes %s", a.ModPHP, a.FolderPHP, items(a.Notes))
	}
	_, a = rhelServer(t, rhelRootTop, rhelModPHPLoad, "", vhost, false)
	if a.FolderPHP != nil || !strings.Contains(items(a.Notes), rhelBlog+" line 5: php_value memory_limit: it is inside <Directory /var/www/blog/sub>") {
		t.Fatalf("no handler: folder lines %+v, notes %s", a.FolderPHP, items(a.Notes))
	}
}

// folderSite is the blog site of vhost as a move reads it with Apache's
// list of loaded modules mods ("" for a list not read).
func folderSite(t *testing.T, vhost, mods string) ServerSite {
	t.Helper()
	sites, err := ParseApacheLoaded(rhelBlog, []byte(vhost), ParseApacheModules([]byte(mods)))
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	return ServerSites(nil, sites, nil)[0]
}

// htaccessLines are the folder PHP lines of the .htaccess at file, as the
// scan finds them.
func htaccessLines(t *testing.T, file, text string) []htaccess.FolderPHPLine {
	t.Helper()
	f, err := htaccess.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	dir := strings.TrimSuffix(file, ".htaccess")
	return htaccess.HtaccessFolderPHPLines(f, file, "/"+dir)
}

const (
	// modPHPHandler hands PHP files to mod_php, and the virtual host's own
	// PHP line shows mod_php ran them (readPHP).
	modPHPHandler = "php_value max_execution_time 30\n<FilesMatch \\.php$>\n    SetHandler application/x-httpd-php\n</FilesMatch>"
	fpmHandler    = "<FilesMatch \\.php$>\n    SetHandler \"" + rhelSock + "\"\n</FilesMatch>"
	// subHtaccess is a folder's .htaccess with a line at the top and lines
	// in <IfModule> sections for PHP 8's module, PHP 7's, a module Apache
	// may not load, a name Sifruno cannot tell, and one no module has.
	subHtaccess = "php_value memory_limit 64M\n" +
		"<IfModule mod_php.c>\n  php_value max_input_vars 3000\n</IfModule>\n" +
		"<IfModule mod_php7.c>\n  php_value post_max_size 7M\n</IfModule>\n" +
		"<IfModule mod_php.c>\n  <IfModule lsapi_module>\n    php_value post_max_size 9M\n  </IfModule>\n</IfModule>\n" +
		"<IfModule mod_rewrite.c>\n  php_value upload_max_filesize 5M\n</IfModule>\n" +
		"<IfModule mod_php8.c>\n  php_value upload_max_filesize 6M\n</IfModule>\n"
)

// Under mod_php a folder's .htaccess line applied where its <IfModule>
// sections held, decided from the old server's list of loaded modules as
// Apache 2.4.58 with mod_php 8.3 read them; the others did nothing, or
// whether they applied is not known, and each is a note. The lines that
// applied carry for the folder with the virtual host's <Directory> lines.
func TestHtaccessFolderPHPUnderModPHP(t *testing.T) {
	site := folderSite(t, blogVhost("<Directory /var/www/blog/sub/deep>", "    php_value max_input_vars 1000", "</Directory>", modPHPHandler), loaded("mpm_prefork_module", "php_module"))
	if !site.PHPValue.ModPHP {
		t.Fatalf("not mod_php: %+v", site)
	}
	lines := htaccessLines(t, "sub/.htaccess", subHtaccess)
	applied, notes, warnings := HtaccessFolderPHP(site, lines)
	if len(applied) != 2 || applied[0].Line != 1 || applied[1].Line != 3 || len(warnings) != 0 {
		t.Fatalf("applied %+v warnings %+v", applied, warnings)
	}
	got := items(notes)
	for _, line := range []string{
		"sub/.htaccess line 6: The PHP setting post_max_size for the folder /sub/, in the folder's .htaccess (sub/.htaccess line 6), is not carried: it is inside <IfModule mod_php7.c>, which Apache reads only when PHP 7's module is loaded, and the list of modules the old server's Apache loads (httpd -M) names PHP 8's module, php_module, so the line did nothing on the old server.",
		"sub/.htaccess line 10: The PHP setting post_max_size for the folder /sub/, in the folder's .htaccess (sub/.htaccess line 10), is not carried: it is inside <IfModule lsapi_module>, which Apache reads only when that module is loaded, and the list of modules the old server's Apache loads (httpd -M) does not name it, so the line did nothing on the old server.",
		"sub/.htaccess line 14: The PHP setting upload_max_filesize for the folder /sub/, in the folder's .htaccess (sub/.htaccess line 14), is not carried: it is inside <IfModule mod_rewrite.c>, which Apache reads only when that module is loaded, and Sifruno cannot tell that module from the old server's list of loaded modules (httpd -M), so whether the line applied is not known. Check the folder's pages on the copy before cutover.",
		"sub/.htaccess line 17: The PHP setting upload_max_filesize for the folder /sub/, in the folder's .htaccess (sub/.htaccess line 17), is not carried: it is inside <IfModule mod_php8.c>, which Apache reads only when that module is loaded, and the list of modules the old server's Apache loads (httpd -M) does not name it, so the line did nothing on the old server.",
	} {
		if !strings.Contains(got, line) {
			t.Errorf("notes lack %q:\n%s", line, got)
		}
	}
	// folderSite reads no configuration outside the virtual host, so
	// whether Apache read the file (AllowOverride) is not known: its lines
	// carry, and one note more says so.
	if len(notes) != 5 || notes[0].Part != "php" || notes[4].Text != "Whether the old server's Apache read the .htaccess of the folder /sub/ (sub/.htaccess) is not known: Sifruno did not read Apache's configuration outside the virtual host. Sifruno carries its PHP settings as written: check the folder's pages on the copy before cutover." || notes[4].Where != "sub/.htaccess line 1" {
		t.Errorf("notes %+v", notes)
	}
	folders, _, _ := ModPHPFolders(append(site.FolderPHP, applied...), nil, nil)
	want := []htaccess.FolderPHP{
		{Path: "/sub/", Settings: []htaccess.PHPSetting{
			{File: "sub/.htaccess", Line: 3, Name: "max_input_vars", Value: "3000"},
			{File: "sub/.htaccess", Line: 1, Name: "memory_limit", Value: "64M"},
		}},
		{Path: "/sub/deep/", Settings: []htaccess.PHPSetting{{File: rhelBlog, Line: 5, Name: "max_input_vars", Value: "1000"}}},
	}
	if !reflect.DeepEqual(folders, want) {
		t.Errorf("folders\n%+v\nwant\n%+v", folders, want)
	}

	// PHP 7's module names the other section.
	site = folderSite(t, blogVhost(modPHPHandler), loaded("mpm_prefork_module", "php7_module"))
	if applied, _, _ := HtaccessFolderPHP(site, lines); len(applied) != 2 || applied[0].Line != 1 || applied[1].Line != 6 {
		t.Errorf("PHP 7: applied %+v", applied)
	}
	// Without the list, the top-level line applied (Apache took it, so a
	// PHP module was loaded) and which PHP module's section held is not
	// known.
	site = folderSite(t, blogVhost(modPHPHandler), "")
	applied, notes, _ = HtaccessFolderPHP(site, lines)
	if len(applied) != 1 || applied[0].Line != 1 || len(notes) != 6 || !strings.Contains(items(notes), "sub/.htaccess line 3: The PHP setting max_input_vars for the folder /sub/, in the folder's .htaccess (sub/.htaccess line 3), is not carried: it is inside <IfModule mod_php.c>, which Apache reads only when PHP 8's module is loaded, and the old server's Apache did not list the modules it loads (httpd -M), or listed no PHP module, so whether the line applied is not known.") {
		t.Errorf("no list: applied %+v notes\n%s", applied, items(notes))
	}
	// Nor is whether another module's section held.
	if !strings.Contains(items(notes), "sub/.htaccess line 14: The PHP setting upload_max_filesize for the folder /sub/, in the folder's .htaccess (sub/.htaccess line 14), is not carried: it is inside <IfModule mod_rewrite.c>, which Apache reads only when that module is loaded, and the old server's Apache did not list the modules it loads (httpd -M), so whether the line applied is not known.") {
		t.Errorf("no list, another module: notes\n%s", items(notes))
	}
	if a, n, w := HtaccessFolderPHP(site, nil); a != nil || n != nil || w != nil {
		t.Errorf("no lines: %+v %+v %+v", a, n, w)
	}
}

// Under PHP-FPM no folder's .htaccess line applied, and each file is one
// note. Where Apache loads no module that reads php_value, a line it read
// (outside an <IfModule> for PHP's module) made it answer the folder with
// 500, which Apache 2.4.58 did behind proxy_fcgi with no PHP module: that
// file is a warning, since the copy serves the folder.
func TestHtaccessFolderPHPUnderPHPFPM(t *testing.T) {
	lines := append(htaccessLines(t, "a/.htaccess", "php_value memory_limit 64M\n<IfModule mod_php.c>\n  php_value max_input_vars 3000\n</IfModule>\n"),
		htaccessLines(t, "b/.htaccess", "<IfModule mod_php.c>\n  php_value memory_limit 64M\n  php_flag display_errors on\n</IfModule>\n")...)
	site := folderSite(t, blogVhost(fpmHandler), loaded("mpm_event_module", "proxy_module", "proxy_fcgi_module"))
	if site.PHPValue.ModPHP || !site.ReadsUserINI() {
		t.Fatalf("not a PHP-FPM site: %+v", site)
	}
	applied, notes, warnings := HtaccessFolderPHP(site, lines)
	if applied != nil || len(warnings) != 1 || len(notes) != 1 {
		t.Fatalf("applied %+v warnings %+v notes\n%s", applied, warnings, items(notes))
	}
	if w := warnings[0]; w.File != "a/.htaccess" || w.Line != 1 || w.Directive != "php_value memory_limit" || !strings.HasPrefix(w.Reason, "the old server's Apache loads no module that reads PHP settings (its list of loaded modules, httpd -M, names no PHP module), so it could not read this line and answered every request for the folder /a/ and the folders below it with an error (500, Invalid command).") {
		t.Errorf("warning %+v", w)
	}
	fpm := "are not carried: the website's PHP ran in PHP-FPM on the old server (" + rhelSock + "), and PHP-FPM reads no .htaccess file, so they did nothing for the website's PHP there. On the copy the folder runs with the website's PHP settings, as it did there."
	if got := items(notes); got != "b/.htaccess line 2: The PHP settings in the .htaccess of the folder /b/ (b/.htaccess line 2, and 1 more line) are not carried: the website's PHP ran in PHP-FPM on the old server ("+rhelSock+"), and PHP-FPM reads no .htaccess file, so they did nothing for the website's PHP there. On the copy the folder runs with the website's PHP settings, as it did there." {
		t.Errorf("notes\n%s", got)
	}

	// With a PHP module loaded, or CloudLinux's lsapi_module, or no list,
	// Apache did not answer with an error, and both files are notes.
	for name, mods := range map[string]string{
		"php_module":   loaded("mpm_prefork_module", "php_module", "proxy_module", "proxy_fcgi_module"),
		"lsapi_module": loaded("mpm_prefork_module", "lsapi_module", "proxy_module", "proxy_fcgi_module"),
		"no list":      "",
	} {
		applied, notes, warnings := HtaccessFolderPHP(folderSite(t, blogVhost(fpmHandler), mods), lines)
		if got := items(notes); applied != nil || len(warnings) != 0 || len(notes) != 2 || strings.Count(got, fpm) != 2 || !strings.HasPrefix(got, "a/.htaccess line 1: The PHP settings in the .htaccess of the folder /a/ (a/.htaccess line 1, and 1 more line)") {
			t.Errorf("%s: applied %+v warnings %+v notes\n%s", name, applied, warnings, got)
		}
	}

	// Past the bound, one more warning counts the folders left.
	var many []htaccess.FolderPHPLine
	for i := range maxFolderBrokenFiles + 3 {
		many = append(many, htaccess.FolderPHPLine{Path: "/f" + strconv.Itoa(i) + "/", File: "f" + strconv.Itoa(i) + "/.htaccess", Line: 1, Directive: "php_value", Name: "memory_limit", Value: "64M"})
	}
	_, notes, warnings = HtaccessFolderPHP(site, many)
	if len(notes) != 0 || len(warnings) != maxFolderBrokenFiles+1 || !strings.HasPrefix(warnings[maxFolderBrokenFiles].Reason, "3 more folders' .htaccess files") {
		t.Errorf("bound: %d warnings, notes %s", len(warnings), items(notes))
	}
}

// With a handler that does not show which PHP ran, or none, whether a
// folder's lines applied is not known; OpenLiteSpeed and nginx read no
// PHP settings from a .htaccess. None carries, and each file is a note.
func TestHtaccessFolderPHPElsewhere(t *testing.T) {
	lines := htaccessLines(t, "sub/.htaccess", "php_value memory_limit 64M\n")
	for _, tc := range []struct {
		name string
		site ServerSite
		why  string
	}{
		{"a cPanel handler", folderSite(t, blogVhost("AddHandler application/x-httpd-ea-php81 .php"), loaded("mpm_prefork_module", "php_module")), "nothing in the old server's configuration shows that the website's PHP ran in Apache's mod_php, the one PHP that applies such lines to a folder, so whether they applied is not known. On the copy the folder runs with the website's PHP settings: check its pages before cutover."},
		{"no handler", folderSite(t, blogVhost(), ""), "nothing in the old server's configuration shows that the website's PHP ran in Apache's mod_php, the one PHP that applies such lines to a folder, so whether they applied is not known. On the copy the folder runs with the website's PHP settings: check its pages before cutover."},
		{"OpenLiteSpeed", ServerSite{Server: "openlitespeed"}, "OpenLiteSpeed does not read PHP settings from .htaccess files, so they did nothing on the old server."},
		{"nginx", ServerSite{Server: "nginx"}, "the old server's web server, nginx, does not read .htaccess files, so they did nothing there."},
	} {
		applied, notes, warnings := HtaccessFolderPHP(tc.site, lines)
		want := "sub/.htaccess line 1: The PHP settings in the .htaccess of the folder /sub/ (sub/.htaccess line 1) are not carried: " + tc.why
		if got := items(notes); applied != nil || warnings != nil || got != want {
			t.Errorf("%s: applied %+v warnings %+v notes\n%s\nwant\n%s", tc.name, applied, warnings, got, want)
		}
	}
	// suPHP with no PHP module loaded: Apache could not read the line.
	site := folderSite(t, blogVhost("AddHandler application/x-httpd-ea-php81 .php"), loaded("mpm_prefork_module", "suphp_module"))
	if applied, notes, warnings := HtaccessFolderPHP(site, lines); applied != nil || notes != nil || len(warnings) != 1 || warnings[0].File != "sub/.htaccess" {
		t.Errorf("suPHP: applied %+v warnings %+v notes\n%s", applied, warnings, items(notes))
	}
}

// A mod_php site's notes on single lines stop at the bound and count the
// rest.
func TestHtaccessFolderPHPBoundsTheLineNotes(t *testing.T) {
	site := folderSite(t, blogVhost(modPHPHandler), loaded("mpm_prefork_module", "php_module"))
	var lines []htaccess.FolderPHPLine
	for i := range maxFolderLineNotes + 2 {
		lines = append(lines, htaccess.FolderPHPLine{Path: "/sub/", File: "sub/.htaccess", Line: i + 2, Directive: "php_value", Name: "memory_limit", Value: "64M", Modules: []string{"mod_php7.c"}})
	}
	_, notes, _ := HtaccessFolderPHP(site, lines)
	if len(notes) != maxFolderLineNotes+1 || notes[maxFolderLineNotes].Text != "2 more PHP lines of the folders' .htaccess files are not carried, for reasons like the ones above. Check those folders' pages on the copy before cutover." {
		t.Errorf("%d notes, last %+v", len(notes), notes[len(notes)-1])
	}
}

// rootHtaccess is a root .htaccess with a line at the top, the same
// setting again inside <IfModule> for PHP 7's module, a line inside one
// for PHP 8's, and one inside a module Sifruno cannot tell.
const rootHtaccess = "php_value max_input_vars 3001\n" +
	"<IfModule mod_php7.c>\n  php_value max_input_vars 3002\n</IfModule>\n" +
	"<IfModule mod_php.c>\n  php_value post_max_size 9M\n</IfModule>\n" +
	"<IfModule mod_rewrite.c>\n  php_value upload_max_filesize 5M\n</IfModule>\n"

// Under mod_php the root .htaccess's lines applied where their <IfModule>
// sections held, as a folder's: Apache 2.4.58 with mod_php 8.3 applied the
// top-level 3001 and skipped 3002 on a running server.
// Unlike a folder's line, one whose section Sifruno cannot decide carries
// as written, with a note, as root lines always have.
func TestHtaccessRootPHPUnderModPHP(t *testing.T) {
	site := overrideSite(t, overrideTop(), blogVhost(dir("/var/www/blog", "AllowOverride All")))
	applied, notes, warnings := HtaccessRootPHP(site, rootLines(t, rootHtaccess))
	if len(applied) != 3 || applied[0].Line != 1 || applied[1].Line != 6 || applied[2].Line != 9 || len(warnings) != 0 {
		t.Fatalf("applied %+v warnings %+v", applied, warnings)
	}
	want := ".htaccess line 3: The PHP setting max_input_vars in the website's .htaccess (.htaccess line 3) is not carried: it is inside <IfModule mod_php7.c>, which Apache reads only when PHP 7's module is loaded, and the list of modules the old server's Apache loads (httpd -M) names PHP 8's module, php_module, so the line did nothing on the old server.\n" +
		".htaccess line 9: The PHP setting upload_max_filesize in the website's .htaccess (.htaccess line 9) is carried as written, but whether it applied on the old server is not known: it is inside <IfModule mod_rewrite.c>, which Apache reads only when that module is loaded, and Sifruno cannot tell that module from the old server's list of loaded modules (httpd -M). Check the website's pages on the copy before cutover."
	if got := items(notes); got != want {
		t.Errorf("notes\n%s\nwant\n%s", got, want)
	}
	settings := htaccess.RootPHPSettings(applied)
	if len(settings) != 3 || settings[0].Name != "max_input_vars" || settings[0].Value != "3001" || settings[0].Line != 1 {
		t.Errorf("settings %+v", settings)
	}

	// The list of loaded modules not read: a line inside PHP 7's section
	// carries, with a note, and so does the rest; the main server not
	// read, one note more says whether Apache read the file is not known.
	site = folderSite(t, blogVhost(modPHPHandler), "")
	applied, notes, warnings = HtaccessRootPHP(site, rootLines(t, rootHtaccess))
	got := items(notes)
	if !site.PHPValue.ModPHP || len(applied) != 4 || len(warnings) != 0 || len(notes) != 4 ||
		!strings.Contains(got, ".htaccess line 3: The PHP setting max_input_vars in the website's .htaccess (.htaccess line 3) is carried as written, but whether it applied on the old server is not known: it is inside <IfModule mod_php7.c>, which Apache reads only when PHP 7's module is loaded, and the old server's Apache did not list the modules it loads (httpd -M), or listed no PHP module. Check the website's pages on the copy before cutover.") ||
		!strings.Contains(got, ".htaccess line 1: Whether the old server's Apache read the website's .htaccess (.htaccess) is not known: Sifruno did not read Apache's configuration outside the virtual host.") {
		t.Errorf("modules not read: applied %+v warnings %+v notes\n%s", applied, warnings, got)
	}
	// The later line Apache may have applied wins, as before.
	if s := htaccess.RootPHPSettings(applied); s[0].Value != "3002" || s[0].Line != 3 {
		t.Errorf("modules not read: settings %+v", s)
	}
}

// Under PHP-FPM the root .htaccess's lines did nothing, or, with no PHP
// module loaded, Apache answered every request for the website with 500
// (Invalid command): none carries, and the plan says why or warns. With
// no module that reads them and no handler that names PHP-FPM, they did
// nothing either.
func TestHtaccessRootPHPUnderPHPFPM(t *testing.T) {
	fpm := func(mods string, lines ...string) ServerSite {
		t.Helper()
		_, a := rhelServer(t, overrideTop(), rhelModPHPLoad, mods, blogVhost(append(lines, fpmHandler)...), false)
		return ServerSites(nil, []ApacheSite{a}, nil)[0]
	}
	withPHP := loaded("mpm_prefork_module", "php_module", "proxy_module", "proxy_fcgi_module")
	noPHP := loaded("mpm_event_module", "proxy_module", "proxy_fcgi_module")
	all := dir("/var/www/blog", "AllowOverride All")
	lines := rootLines(t, rootHtaccess)

	site := fpm(withPHP, all)
	applied, notes, warnings := HtaccessRootPHP(site, lines)
	if got := items(notes); applied != nil || len(warnings) != 0 || got != ".htaccess line 1: The PHP settings in the website's .htaccess (.htaccess line 1, and 3 more lines) are not carried: the website's PHP ran in PHP-FPM on the old server ("+rhelSock+"), and PHP-FPM reads no .htaccess file, so they did nothing for the website's PHP there. On the copy the website runs with the PHP settings PHP-FPM gave it, as it did there." {
		t.Errorf("PHP-FPM with a PHP module: applied %+v warnings %+v notes\n%s", applied, warnings, got)
	}

	applied, notes, warnings = HtaccessRootPHP(fpm(noPHP, all), lines)
	if applied != nil || len(notes) != 0 || len(warnings) != 1 {
		t.Fatalf("no PHP module: applied %+v warnings %+v notes %s", applied, warnings, items(notes))
	}
	if w := warnings[0]; w.File != ".htaccess" || w.Line != 1 || w.Directive != "php_value max_input_vars" || w.Reason != "the old server's Apache loads no module that reads PHP settings (its list of loaded modules, httpd -M, names no PHP module), so it could not read this line of the website's .htaccess and answered every request for the website with an error (500, Invalid command). No PHP read the line, so it is not carried, and the copy serves the website where the old server answered with that error. Check the website before cutover." {
		t.Errorf("no PHP module: warning %+v", w)
	}
	// AllowOverride None: never read, no error.
	if applied, notes, warnings := HtaccessRootPHP(fpm(noPHP, dir("/var/www/blog", "AllowOverride None")), lines); applied != nil || len(warnings) != 0 || len(notes) != 1 || !strings.Contains(notes[0].Text, "never read that file") {
		t.Errorf("no PHP module, None: applied %+v warnings %+v notes %s", applied, warnings, items(notes))
	}

	// No module that reads PHP settings, and no handler: a line Apache
	// skipped did nothing.
	_, a := rhelServer(t, overrideTop(), rhelModPHPLoad, noPHP, blogVhost(all), false)
	site = ServerSites(nil, []ApacheSite{a}, nil)[0]
	applied, notes, warnings = HtaccessRootPHP(site, rootLines(t, "<IfModule mod_php.c>\n  php_value post_max_size 9M\n</IfModule>\n"))
	if got := items(notes); applied != nil || len(warnings) != 0 || got != ".htaccess line 2: The PHP settings in the website's .htaccess (.htaccess line 2) are not carried: the old server's Apache loads no module that reads PHP settings (its list of loaded modules, httpd -M, names no PHP module), so no PHP applied them there. On the copy the website runs without them, as it did there." {
		t.Errorf("no module, no handler: applied %+v warnings %+v notes\n%s", applied, warnings, got)
	}
}

// Where Sifruno cannot tell which PHP ran the website (no proxy: handler,
// nothing that shows mod_php), the root .htaccess's lines carry as
// written, as they always have, with one note that says whether PHP
// applied them is not known; a folder's do not carry then.
func TestHtaccessRootPHPWithAHandlerNotKnown(t *testing.T) {
	const why = "are carried as written, but whether the old server's PHP applied them is not known: nothing in the old server's configuration shows whether the website's PHP ran in Apache's mod_php, the one PHP that applies such lines, or in PHP-FPM, which reads no .htaccess file"
	lines := rootLines(t, "php_value memory_limit 64M\nphp_flag display_errors on\n")
	site := folderSite(t, blogVhost(), "")
	applied, notes, warnings := HtaccessRootPHP(site, lines)
	if got := items(notes); len(applied) != 2 || len(warnings) != 0 || got != ".htaccess line 1: The PHP settings in the website's .htaccess (.htaccess line 1, and 1 more line) "+why+", nor whether its Apache read the file: Sifruno did not read Apache's configuration outside the virtual host. Check the website's PHP settings on the copy before cutover." {
		t.Errorf("nothing read: applied %+v warnings %+v notes\n%s", applied, warnings, got)
	}
	if applied, _, _ := HtaccessFolderPHP(site, htaccessLines(t, "sub/.htaccess", "php_value memory_limit 64M\n")); applied != nil {
		t.Errorf("a folder's line carried: %+v", applied)
	}

	// The main server read, with a PHP module and AllowOverride All, but
	// no handler: one note, without the AllowOverride doubt.
	_, a := rhelServer(t, overrideTop(), rhelModPHPLoad, loaded("mpm_prefork_module", "php_module"), blogVhost(dir("/var/www/blog", "AllowOverride All")), false)
	site = ServerSites(nil, []ApacheSite{a}, nil)[0]
	applied, notes, warnings = HtaccessRootPHP(site, lines)
	if got := items(notes); site.PHPValue.ModPHP || len(applied) != 2 || len(warnings) != 0 || got != ".htaccess line 1: The PHP settings in the website's .htaccess (.htaccess line 1, and 1 more line) "+why+". Check the website's PHP settings on the copy before cutover." {
		t.Errorf("main server read: applied %+v warnings %+v notes\n%s", applied, warnings, got)
	}
	// AllowOverride FileInfo: 500 whatever ran PHP.
	_, a = rhelServer(t, overrideTop(), rhelModPHPLoad, loaded("mpm_prefork_module", "php_module"), blogVhost(dir("/var/www/blog", "AllowOverride FileInfo")), false)
	if applied, notes, warnings := HtaccessRootPHP(ServerSites(nil, []ApacheSite{a}, nil)[0], lines); applied != nil || len(notes) != 0 || len(warnings) != 1 || !strings.Contains(warnings[0].Reason, "answered every request for the website with 500 (php_value not allowed here)") {
		t.Errorf("FileInfo: applied %+v warnings %+v notes %s", applied, warnings, items(notes))
	}
}

// A site another web server served: its root .htaccess's PHP lines did
// nothing there. A move from nginx leaves the files out at the fetch, so
// this is the shared judgment's answer, not one the plan meets.
func TestHtaccessRootPHPElsewhere(t *testing.T) {
	lines := rootLines(t, "php_value memory_limit 64M\nphp_flag display_errors on\n")
	for server, why := range map[string]string{
		"nginx":         "the old server's web server, nginx, does not read .htaccess files, so they did nothing there.",
		"openlitespeed": "OpenLiteSpeed does not read PHP settings from .htaccess files, so they did nothing on the old server.",
	} {
		applied, notes, warnings := HtaccessRootPHP(ServerSite{Server: server}, lines)
		if got := items(notes); applied != nil || warnings != nil || got != ".htaccess line 1: The PHP settings in the website's .htaccess (.htaccess line 1, and 1 more line) are not carried: "+why {
			t.Errorf("%s: applied %+v warnings %+v notes\n%s", server, applied, warnings, got)
		}
	}
	if applied, notes, warnings := HtaccessRootPHP(ServerSite{Server: "apache"}, nil); applied != nil || notes != nil || warnings != nil {
		t.Errorf("no lines: %+v %+v %+v", applied, notes, warnings)
	}
}

// Past maxFolderLineNotes notes on single root lines, one more counts the
// rest, worded for the website.
func TestHtaccessRootPHPBoundsTheLineNotes(t *testing.T) {
	text := ""
	for i := range maxFolderLineNotes + 3 {
		text += "<IfModule mod_php7.c>\nphp_value memory_limit " + strconv.Itoa(i+1) + "M\n</IfModule>\n"
	}
	site := overrideSite(t, overrideTop(), blogVhost(dir("/var/www/blog", "AllowOverride All")))
	applied, notes, _ := HtaccessRootPHP(site, rootLines(t, text))
	if applied != nil || len(notes) != maxFolderLineNotes+1 || notes[maxFolderLineNotes].Text != "The plan leaves out 3 more notes like the ones above on PHP lines of the website's .htaccess. Check the website's pages on the copy before cutover." {
		t.Errorf("applied %+v, %d notes, last %+v", applied, len(notes), notes[len(notes)-1])
	}
}
