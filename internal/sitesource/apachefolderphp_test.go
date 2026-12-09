package sitesource

import (
	"reflect"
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
