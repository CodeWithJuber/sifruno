package sitesource

import (
	"strconv"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
)

// rhelConf is the main file rhelServer reads.
const rhelConf = "/etc/httpd/conf/httpd.conf"

// overrideTop is httpd.conf with RHEL's AllowOverride None for / (line 4)
// and for /var/www (line 8), then the lines given from line 10, before the
// conf.d files.
func overrideTop(lines ...string) string {
	return "ServerRoot \"/etc/httpd\"\nInclude conf.modules.d/*.conf\n<Directory />\n    AllowOverride none\n    Require all denied\n</Directory>\n<Directory \"/var/www\">\n    AllowOverride None\n</Directory>\n" + strings.Join(append(lines, ""), "\n") + "IncludeOptional conf.d/*.conf\n"
}

// overrideSite is the blog site of vhost on a RHEL server whose httpd.conf
// is top, whose PHP ran in mod_php, read as a move does.
func overrideSite(t *testing.T, top, vhost string) ServerSite {
	t.Helper()
	_, a := rhelServer(t, top, rhelModPHPLoad, loaded("mpm_prefork_module", "php_module"), vhost, true)
	site := ServerSites(nil, []ApacheSite{a}, nil)[0]
	if !site.PHPValue.ModPHP || len(site.Refused) != 0 {
		t.Fatalf("not a movable mod_php site: %+v", site)
	}
	return site
}

// dir is a <Directory> section for path holding lines.
func dir(path string, lines ...string) string {
	return "<Directory \"" + path + "\">\n" + strings.Join(append(lines, ""), "\n") + "</Directory>"
}

// What the old server's Apache let a folder's .htaccess hold, from the
// AllowOverride and AllowOverrideList lines of the main server's and the
// virtual host's <Directory> sections, as Apache 2.4.58 merged them on a
// running server (the live run of each case beside the line that says
// "live"): sorted by how deep their folder is, the virtual host's after
// the main server's for the same depth, each line setting anew; a
// <DirectoryMatch> or <Directory ~> decides nothing, and a section Sifruno
// cannot match, or a condition it cannot decide, leaves it not known.
func TestEffectiveAllowOverride(t *testing.T) {
	const blog = "/var/www/blog"
	at := func(file string, n int) string { return " (" + file + " line " + strconv.Itoa(n) + ")" }
	for _, tc := range []struct {
		name         string
		top          string
		vhost        []string
		folder       string
		read, allows bool
		// by is the lines that held (htaccessRead.lines); for a folder
		// whose reading is not known, part of why.
		by      string
		unknown bool
	}{
		// live: allvh, php_value applied.
		{"the virtual host's All under the main server's None", overrideTop(), []string{dir(blog, "AllowOverride All")}, "/sub/", true, true, "AllowOverride All" + at(rhelBlog, 5), false},
		// live: none, Apache did not read the file.
		{"the main server's None", overrideTop(), nil, "/sub/", false, false, "AllowOverride None" + at(rhelConf, 8), false},
		{"the virtual host's None", overrideTop(), []string{dir(blog, "AllowOverride None")}, "/", false, false, "AllowOverride None" + at(rhelBlog, 5), false},
		// live: fileinfo, 500 "php_value not allowed here".
		{"FileInfo", overrideTop(), []string{dir(blog, "AllowOverride FileInfo AuthConfig")}, "/sub/", true, false, "AllowOverride FileInfo AuthConfig" + at(rhelBlog, 5), false},
		// live: optidx, applied.
		{"Options=Indexes", overrideTop(), []string{dir(blog, "AllowOverride Options=Indexes")}, "/sub/", true, true, "AllowOverride Options=Indexes" + at(rhelBlog, 5), false},
		// live: list, applied.
		{"AllowOverrideList php_value", overrideTop(), []string{dir(blog, "AllowOverride None", "AllowOverrideList php_value")}, "/sub/", true, true, "AllowOverride None" + at(rhelBlog, 5) + " and AllowOverrideList php_value" + at(rhelBlog, 6), false},
		{"AllowOverrideList None", overrideTop(), []string{dir(blog, "AllowOverride None", "AllowOverrideList None")}, "/sub/", false, false, "AllowOverride None" + at(rhelBlog, 5) + " and AllowOverrideList None" + at(rhelBlog, 6), false},
		// live: deep/off, the file was not read.
		{"a deeper <Directory> over a shallower one", overrideTop(), []string{dir(blog, "AllowOverride All"), dir(blog+"/off", "AllowOverride None")}, "/off/deeper/", false, false, "AllowOverride None" + at(rhelBlog, 8), false},
		{"the shallower one beside it", overrideTop(), []string{dir(blog, "AllowOverride All"), dir(blog+"/off", "AllowOverride None")}, "/offline/", true, true, "AllowOverride All" + at(rhelBlog, 5), false},
		// live: deep2/sub, not read.
		{"the main server's deeper <Directory> over the virtual host's", overrideTop(dir(blog+"/deep2", "AllowOverride None")), []string{dir(blog, "AllowOverride All")}, "/deep2/sub/", false, false, "AllowOverride None" + at(rhelConf, 11), false},
		// live: same1, applied; same2, not read.
		{"the virtual host's over the main server's for the same folder", overrideTop(dir(blog, "AllowOverride None")), []string{dir(blog, "AllowOverride All")}, "/", true, true, "AllowOverride All" + at(rhelBlog, 5), false},
		{"the virtual host's None over the main server's All", overrideTop(dir(blog, "AllowOverride All")), []string{dir(blog, "AllowOverride None")}, "/", false, false, "AllowOverride None" + at(rhelBlog, 5), false},
		{"the main server's later section for the same folder", overrideTop(dir(blog, "AllowOverride All"), dir(blog+"/", "AllowOverride None")), nil, "/", false, false, "AllowOverride None" + at(rhelConf, 14), false},
		// live: rx and rxlit, not read.
		{"a <DirectoryMatch> decides nothing", overrideTop(), []string{"<DirectoryMatch \"^/var/www/blog/rx\">\nAllowOverride All\n</DirectoryMatch>"}, "/rx/", false, false, "AllowOverride None" + at(rhelConf, 8), false},
		{"a <Directory ~> decides nothing", overrideTop(), []string{"<Directory ~ \"^/var/www/blog\">\nAllowOverride All\n</Directory>"}, "/sub/", false, false, "AllowOverride None" + at(rhelConf, 8), false},
		// live: wild/a, applied, and below it.
		{"a <Directory> with a wildcard", overrideTop(dir("/var/www/*", "AllowOverride All")), nil, "/sub/", true, true, "AllowOverride All" + at(rhelConf, 11), false},
		{"a wildcard for other folders", overrideTop(dir("/var/www/*/wild", "AllowOverride All")), nil, "/sub/", false, false, "AllowOverride None" + at(rhelConf, 8), false},
		{"a wildcard for the folder and below", overrideTop(dir("/var/www/*/wild", "AllowOverride All")), nil, "/wild/a/b/", true, true, "AllowOverride All" + at(rhelConf, 11), false},
		// live: nonfatal, the line skipped.
		{"Nonfatal=Override", overrideTop(), []string{dir(blog, "AllowOverride FileInfo Nonfatal=Override")}, "/sub/", true, false, "AllowOverride FileInfo Nonfatal=Override" + at(rhelBlog, 5), false},
		// live: unset, 500 "php_value not allowed here".
		{"no AllowOverride at all", "ServerRoot \"/etc/httpd\"\nInclude conf.modules.d/*.conf\nIncludeOptional conf.d/*.conf\n", nil, "/sub/", true, false, "no AllowOverride line", false},
		{"an <IfModule> that held", overrideTop(), []string{"<IfModule mod_php.c>", dir(blog, "AllowOverride All"), "</IfModule>"}, "/sub/", true, true, "AllowOverride All" + at(rhelBlog, 6), false},
		{"an <IfModule> that did not hold", overrideTop(), []string{"<IfModule mod_php7.c>", dir(blog, "AllowOverride All"), "</IfModule>"}, "/sub/", false, false, "AllowOverride None" + at(rhelConf, 8), false},
		{"a deeper line Sifruno judges after one it cannot", overrideTop("<IfDefine STAGING>", dir(blog, "AllowOverride All"), "</IfDefine>"), []string{dir(blog+"/sub", "AllowOverride None")}, "/sub/", false, false, "AllowOverride None" + at(rhelBlog, 5), false},

		{"a wildcard Sifruno does not match", overrideTop(dir("/var/www/[bc]log", "AllowOverride All")), nil, "/sub/", false, false, "<Directory /var/www/[bc]log> (" + rhelConf + " line 10), whose path Sifruno does not match", true},
		{"an <IfDefine> in the main server", overrideTop("<IfDefine STAGING>", dir(blog, "AllowOverride All"), "</IfDefine>"), nil, "/sub/", false, false, "AllowOverride All" + at(rhelConf, 12) + " may hold for the folder, and Sifruno cannot tell what it set: it stands inside <IfDefine STAGING>", true},
		{"an <IfDefine> in the virtual host", overrideTop(), []string{"<IfDefine STAGING>", dir(blog, "AllowOverride All"), "</IfDefine>"}, "/sub/", false, false, "it stands inside <IfDefine STAGING>", true},
		{"a line Apache refuses", overrideTop(), []string{dir(blog, "AllowOverride Everything")}, "/sub/", false, false, "Apache refuses the line as written", true},
		{"a section within the <Directory>", overrideTop(), []string{dir(blog, "<Files x>", "AllowOverride All", "</Files>")}, "/sub/", false, false, "which Sifruno does not judge", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			site := overrideSite(t, tc.top, blogVhost(tc.vhost...))
			r := site.htaccessRead(tc.folder)
			switch {
			case tc.unknown:
				if r.known || !strings.Contains(r.why, tc.by) {
					t.Errorf("known %v, why %q, want not known: %q", r.known, r.why, tc.by)
				}
			case !r.known:
				t.Errorf("not known: %s", r.why)
			case r.read() != tc.read || r.allows("php_value") != tc.allows || r.lines() != tc.by:
				t.Errorf("read %v allows %v by %q, want %v %v %q", r.read(), r.allows("php_value"), r.lines(), tc.read, tc.allows, tc.by)
			}
		})
	}
}

// What Apache let a folder's .htaccess hold is not known where Sifruno did
// not read the main server's configuration, where Apache did not list it,
// where a file Apache read was not read, or where the site's virtual hosts
// give the folder different lines.
func TestAllowOverrideNotKnown(t *testing.T) {
	vhost := blogVhost(dir("/var/www/blog", "AllowOverride All"), modPHPHandler)
	if r := folderSite(t, vhost, loaded("mpm_prefork_module", "php_module")).htaccessRead("/sub/"); r.known || r.why != "Sifruno did not read Apache's configuration outside the virtual host" {
		t.Errorf("no main server: %+v", r)
	}

	sites, err := ParseApache(rhelBlog, []byte(vhost))
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseApacheMain(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.Inherit(sites)
	if r := ServerSites(nil, sites, nil)[0].htaccessRead("/sub/"); r.known || !strings.Contains(r.why, "did not list the files it reads") {
		t.Errorf("not listed: %+v", r)
	}

	inc, err := ParseApacheIncludes([]byte("Included configuration files:\n  (*) " + rhelConf + "\n    (2) " + rhelBlog + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	m, err = ParseApacheMain(inc, nil)
	if err != nil {
		t.Fatal(err)
	}
	sites, _ = ParseApache(rhelBlog, []byte(vhost))
	m.Inherit(sites)
	if r := ServerSites(nil, sites, nil)[0].htaccessRead("/sub/"); r.known || !strings.Contains(r.why, "Sifruno did not read it") {
		t.Errorf("not read: %+v", r)
	}

	all := overrideSite(t, overrideTop(), blogVhost(dir("/var/www/blog", "AllowOverride All")))
	none := overrideSite(t, overrideTop(), blogVhost(dir("/var/www/blog", "AllowOverride None")))
	both := ServerSite{Server: "apache", overrides: append(all.overrides, none.overrides...)}
	if r := both.htaccessRead("/sub/"); r.known || !strings.Contains(r.why, "the website's virtual hosts give the folder different AllowOverride lines") {
		t.Errorf("different: %+v", r)
	}
	same := ServerSite{Server: "apache", overrides: append(all.overrides, all.overrides...)}
	if r := same.htaccessRead("/sub/"); !r.known || !r.read() {
		t.Errorf("same: %+v", r)
	}
}

// AllowOverrideList in a virtual host was refused as a line the move does
// not read; it is read now, and the site moves.
func TestAllowOverrideListInAVirtualHost(t *testing.T) {
	sites, err := ParseApache(rhelBlog, []byte(blogVhost(dir("/var/www/blog", "AllowOverride None", "AllowOverrideList php_value Redirect"))))
	if err != nil || len(sites) != 1 || len(sites[0].Refused) != 0 {
		t.Fatalf("%v %+v", err, sites)
	}
}

// A mod_php site's folder .htaccess lines, judged by what AllowOverride let
// the file hold, as Apache 2.4.58 with mod_php 8.3 answered (the live run):
// a file Apache never read carries nothing and is a note; one whose PHP
// line Apache refused ("not allowed here") answered 500, carries nothing
// and is a warning; Nonfatal=Override skipped the line; where it is not
// known the lines carry with a note that says so.
func TestHtaccessFolderPHPByAllowOverride(t *testing.T) {
	const sub = "php_value memory_limit 64M\nphp_flag display_errors on\n"
	vhost := func(lines ...string) string { return blogVhost(lines...) }
	lines := htaccessLines(t, "sub/.htaccess", sub)

	// Allowed: both carry, nothing more.
	site := overrideSite(t, overrideTop(), vhost(dir("/var/www/blog", "AllowOverride All")))
	applied, notes, warnings := HtaccessFolderPHP(site, lines)
	if len(applied) != 2 || len(notes) != 0 || len(warnings) != 0 {
		t.Errorf("All: applied %+v notes %s warnings %+v", applied, items(notes), warnings)
	}

	// Never read.
	site = overrideSite(t, overrideTop(), vhost(dir("/var/www/blog", "AllowOverride None")))
	applied, notes, warnings = HtaccessFolderPHP(site, lines)
	want := "sub/.htaccess line 1: The PHP settings in the .htaccess of the folder /sub/ (sub/.htaccess line 1, and 1 more line) are not carried: the old server's Apache never read that file, because AllowOverride None (" + rhelBlog + " line 5) holds for the folder, with no AllowOverrideList, so they did nothing there."
	if got := items(notes); applied != nil || len(warnings) != 0 || got != want {
		t.Errorf("None: applied %+v warnings %+v notes\n%s\nwant\n%s", applied, warnings, got, want)
	}

	// Not allowed: 500.
	site = overrideSite(t, overrideTop(), vhost(dir("/var/www/blog", "AllowOverride FileInfo")))
	applied, notes, warnings = HtaccessFolderPHP(site, lines)
	if applied != nil || len(notes) != 0 || len(warnings) != 1 {
		t.Fatalf("FileInfo: applied %+v warnings %+v notes %s", applied, warnings, items(notes))
	}
	if w := warnings[0]; w.File != "sub/.htaccess" || w.Line != 1 || w.Directive != "php_value memory_limit" || w.Reason != "the old server's Apache answered the folder /sub/ and those below it with 500 (php_value not allowed here): AllowOverride FileInfo ("+rhelBlog+" line 5) holds there and does not allow php_value (it needs Options). Its PHP settings are not carried: check the folder on the copy before cutover." {
		t.Errorf("FileInfo: warning %+v", w)
	}

	// The list names php_value only: the php_flag line answered 500.
	site = overrideSite(t, overrideTop(), vhost(dir("/var/www/blog", "AllowOverride None", "AllowOverrideList php_value")))
	if applied, notes, warnings := HtaccessFolderPHP(site, htaccessLines(t, "sub/.htaccess", "php_value memory_limit 64M\n")); len(applied) != 1 || len(notes) != 0 || len(warnings) != 0 {
		t.Errorf("list: applied %+v warnings %+v notes %s", applied, warnings, items(notes))
	}
	applied, _, warnings = HtaccessFolderPHP(site, lines)
	if applied != nil || len(warnings) != 1 || warnings[0].Line != 2 || !strings.Contains(warnings[0].Reason, "with 500 (php_flag not allowed here): AllowOverride None ("+rhelBlog+" line 5) holds there and does not allow php_flag (it needs Options), nor does AllowOverrideList php_value ("+rhelBlog+" line 6).") {
		t.Errorf("list, php_flag: applied %+v warnings %+v", applied, warnings)
	}

	// A line in an <IfModule> that did not hold was not read: no error.
	if applied, notes, warnings := HtaccessFolderPHP(site, htaccessLines(t, "sub/.htaccess", "php_value memory_limit 64M\n<IfModule mod_php7.c>\nphp_flag display_errors on\n</IfModule>\n")); len(applied) != 1 || len(notes) != 1 || len(warnings) != 0 {
		t.Errorf("list, php_flag not read: applied %+v warnings %+v notes %s", applied, warnings, items(notes))
	}

	// Nonfatal=Override: skipped.
	site = overrideSite(t, overrideTop(), vhost(dir("/var/www/blog", "AllowOverride FileInfo Nonfatal=Override")))
	applied, notes, warnings = HtaccessFolderPHP(site, lines[:1])
	if got := items(notes); applied != nil || len(warnings) != 0 || got != "sub/.htaccess line 1: The PHP setting memory_limit for the folder /sub/, in the folder's .htaccess (sub/.htaccess line 1), is not carried: AllowOverride FileInfo Nonfatal=Override ("+rhelBlog+" line 5) holds there and does not allow php_value (it needs Options), and its Nonfatal option made Apache skip such a line, so the line did nothing on the old server." {
		t.Errorf("Nonfatal: applied %+v warnings %+v notes\n%s", applied, warnings, got)
	}

	// No AllowOverride at all: Apache read the file and refused the line.
	site = overrideSite(t, "ServerRoot \"/etc/httpd\"\nInclude conf.modules.d/*.conf\nIncludeOptional conf.d/*.conf\n", vhost())
	if _, _, warnings := HtaccessFolderPHP(site, lines); len(warnings) != 1 || !strings.Contains(warnings[0].Reason, "with 500 (php_value not allowed here): no AllowOverride line holds for the folder, and without one Apache 2.4 lets a .htaccess hold no directive.") {
		t.Errorf("unset: warnings %+v", warnings)
	}

	// Not known: the lines carry, and one note says why.
	site = overrideSite(t, overrideTop(), vhost("<IfDefine STAGING>", dir("/var/www/blog", "AllowOverride All"), "</IfDefine>"))
	applied, notes, warnings = HtaccessFolderPHP(site, lines)
	if got := items(notes); len(applied) != 2 || len(warnings) != 0 || got != "sub/.htaccess line 1: Whether the old server's Apache read the .htaccess of the folder /sub/ (sub/.htaccess) is not known: AllowOverride All ("+rhelBlog+" line 6) may hold for the folder, and Sifruno cannot tell what it set: it stands inside <IfDefine STAGING> ("+rhelBlog+" line 4), which Apache reads only when its condition holds, and whether it held on the old server is not known. Sifruno carries its PHP settings as written: check the folder's pages on the copy before cutover." {
		t.Errorf("not known: applied %+v warnings %+v notes\n%s", applied, warnings, got)
	}

	// Each file is judged by its folder: a deeper None.
	site = overrideSite(t, overrideTop(), vhost(dir("/var/www/blog", "AllowOverride All"), dir("/var/www/blog/off", "AllowOverride None")))
	both := append(htaccessLines(t, "off/.htaccess", "php_value memory_limit 32M\n"), lines...)
	applied, notes, warnings = HtaccessFolderPHP(site, both)
	if len(applied) != 2 || applied[0].File != "sub/.htaccess" || len(notes) != 1 || !strings.HasPrefix(notes[0].Text, "The PHP settings in the .htaccess of the folder /off/ (off/.htaccess line 1) are not carried: the old server's Apache never read that file, because AllowOverride None ("+rhelBlog+" line 8)") || len(warnings) != 0 {
		t.Errorf("deeper: applied %+v warnings %+v notes %s", applied, warnings, items(notes))
	}
}

// Under PHP-FPM a folder's .htaccess carries nothing, as before; where a
// PHP module is loaded, a line AllowOverride did not allow answered 500 all
// the same, and a file Apache never read made no error even without one.
func TestHtaccessFolderPHPByAllowOverrideUnderPHPFPM(t *testing.T) {
	fpm := func(mods string, lines ...string) ServerSite {
		t.Helper()
		_, a := rhelServer(t, overrideTop(), rhelModPHPLoad, mods, blogVhost(append(lines, fpmHandler)...), false)
		return ServerSites(nil, []ApacheSite{a}, nil)[0]
	}
	lines := htaccessLines(t, "sub/.htaccess", "php_value memory_limit 64M\n")
	withPHP := loaded("mpm_prefork_module", "php_module", "proxy_module", "proxy_fcgi_module")
	noPHP := loaded("mpm_event_module", "proxy_module", "proxy_fcgi_module")

	if applied, notes, warnings := HtaccessFolderPHP(fpm(withPHP, dir("/var/www/blog", "AllowOverride FileInfo")), lines); applied != nil || len(notes) != 0 || len(warnings) != 1 || !strings.Contains(warnings[0].Reason, "with 500 (php_value not allowed here)") {
		t.Errorf("FileInfo with a PHP module: applied %+v warnings %+v notes %s", applied, warnings, items(notes))
	}
	if applied, notes, warnings := HtaccessFolderPHP(fpm(withPHP, dir("/var/www/blog", "AllowOverride All")), lines); applied != nil || len(notes) != 1 || len(warnings) != 0 || !strings.Contains(notes[0].Text, "PHP-FPM reads no .htaccess file") {
		t.Errorf("All with a PHP module: applied %+v warnings %+v notes %s", applied, warnings, items(notes))
	}
	if applied, notes, warnings := HtaccessFolderPHP(fpm(noPHP, dir("/var/www/blog", "AllowOverride None")), lines); applied != nil || len(warnings) != 0 || len(notes) != 1 || !strings.Contains(notes[0].Text, "never read that file") {
		t.Errorf("None without a PHP module: applied %+v warnings %+v notes %s", applied, warnings, items(notes))
	}
	if _, _, warnings := HtaccessFolderPHP(fpm(noPHP, dir("/var/www/blog", "AllowOverride All")), lines); len(warnings) != 1 || !strings.Contains(warnings[0].Reason, "(500, Invalid command)") {
		t.Errorf("All without a PHP module: warnings %+v", warnings)
	}
	if applied, notes, warnings := HtaccessFolderPHP(fpm(noPHP, dir("/var/www/blog", "AllowOverride All Nonfatal=Unknown")), lines); applied != nil || len(warnings) != 0 || len(notes) != 1 {
		t.Errorf("Nonfatal=Unknown without a PHP module: applied %+v warnings %+v notes %s", applied, warnings, items(notes))
	}
}

// A .htaccess the old server's Apache never read, with rules besides its
// folder's PHP lines, is a warning: the copy applies them.
func TestUnreadHtaccess(t *testing.T) {
	site := overrideSite(t, overrideTop(), blogVhost(dir("/var/www/blog", "AllowOverride All"), dir("/var/www/blog/off", "AllowOverride None")))
	rule := []htaccess.Finding{{Directive: "Require"}}
	php := []htaccess.Finding{{Directive: "php_value", FolderPHP: &htaccess.FolderPHPLine{}}}
	files := []htaccess.FileResult{
		{Path: ".htaccess", URLPath: "/", Findings: rule},
		{Path: "off/.htaccess", URLPath: "/off/", Findings: append(php, rule...)},
		{Path: "off/php/.htaccess", URLPath: "/off/php/", Findings: php},
		{Path: "off/empty/.htaccess", URLPath: "/off/empty/"},
	}
	got := UnreadHtaccess(site, files)
	if len(got) != 1 || got[0].File != "off/.htaccess" || got[0].Directive != "AllowOverride" || got[0].Reason != "the old server's Apache never read this file, because AllowOverride None ("+rhelBlog+" line 8) holds for the folder, with no AllowOverrideList, so its rules did nothing there. The copy applies the rules Sifruno carries from it to the folder /off/ and those below it: check them before cutover, and if they are not wanted, delete the file on the old server before the move." {
		t.Errorf("warnings %+v", got)
	}

	// The document root itself: its PHP lines carry as the root's.
	none := overrideSite(t, overrideTop(), blogVhost())
	if got := UnreadHtaccess(none, files[:1]); len(got) != 1 || got[0].File != ".htaccess" || !strings.Contains(got[0].Reason, "AllowOverride None ("+rhelConf+" line 8)") {
		t.Errorf("root: %+v", got)
	}
	// Not known, or not Apache: none.
	unknown := overrideSite(t, overrideTop(), blogVhost("<IfDefine X>", dir("/var/www/blog", "AllowOverride None"), "</IfDefine>"))
	if got := UnreadHtaccess(unknown, files); len(got) != 0 {
		t.Errorf("not known: %+v", got)
	}
	if got := UnreadHtaccess(ServerSite{Server: "nginx"}, files); got != nil {
		t.Errorf("nginx: %+v", got)
	}
	// Past the bound, one more counts the rest.
	var many []htaccess.FileResult
	for i := range maxFolderBrokenFiles + 2 {
		many = append(many, htaccess.FileResult{Path: "off/" + strconv.Itoa(i) + "/.htaccess", URLPath: "/off/" + strconv.Itoa(i) + "/", Findings: rule})
	}
	if got := UnreadHtaccess(site, many); len(got) != maxFolderBrokenFiles+1 || got[maxFolderBrokenFiles].File != "" || !strings.HasPrefix(got[maxFolderBrokenFiles].Reason, "2 more .htaccess files") {
		t.Errorf("bound: %d %+v", len(got), got[len(got)-1])
	}
}

// rootLines are the PHP lines of a root .htaccess holding text that the
// scan carries for the whole site (SiteConversion.RootLines).
func rootLines(t *testing.T, text string) []htaccess.FolderPHPLine {
	t.Helper()
	conv := htaccess.ConvertSite(htaccess.SiteResult{Verdict: htaccess.VerdictNative, Files: []htaccess.FileResult{htaccess.ClassifyFile(".htaccess", "/", []byte(text))}})
	if !conv.Native || len(conv.RootLines) == 0 {
		t.Fatalf("root .htaccess not carried: %+v", conv)
	}
	return conv.RootLines
}

// The root .htaccess's PHP lines are judged by the AllowOverride lines
// that held for the document root, as a folder's are, and as Apache 2.4.58
// with mod_php 8.3 read them on a running server: read and allowed,
// they carry; never read, they did nothing and are one note; read but not
// allowed, Apache answered every request for the website with 500, a
// warning, unless Nonfatal skipped the line; not known, they carry as
// written with a note.
func TestHtaccessRootPHPByAllowOverride(t *testing.T) {
	lines := rootLines(t, "php_value memory_limit 64M\nphp_flag display_errors on\n")

	// Allowed: both carry, nothing more.
	site := overrideSite(t, overrideTop(), blogVhost(dir("/var/www/blog", "AllowOverride All")))
	applied, notes, warnings := HtaccessRootPHP(site, lines)
	if len(applied) != 2 || applied[0].Path != "/" || len(notes) != 0 || len(warnings) != 0 {
		t.Errorf("All: applied %+v notes %s warnings %+v", applied, items(notes), warnings)
	}

	// Never read: the virtual host's None, or httpd.conf's for /var/www.
	for _, tc := range []struct{ vhost, by string }{
		{blogVhost(dir("/var/www/blog", "AllowOverride None")), "AllowOverride None (" + rhelBlog + " line 5)"},
		{blogVhost(), "AllowOverride None (" + rhelConf + " line 8)"},
	} {
		applied, notes, warnings = HtaccessRootPHP(overrideSite(t, overrideTop(), tc.vhost), lines)
		want := ".htaccess line 1: The PHP settings in the website's .htaccess (.htaccess line 1, and 1 more line) are not carried: the old server's Apache never read that file, because " + tc.by + " holds for the website's document root, with no AllowOverrideList, so they did nothing there."
		if got := items(notes); applied != nil || len(warnings) != 0 || got != want {
			t.Errorf("None: applied %+v warnings %+v notes\n%s\nwant\n%s", applied, warnings, got, want)
		}
	}

	// Not allowed: 500 for the whole website.
	site = overrideSite(t, overrideTop(), blogVhost(dir("/var/www/blog", "AllowOverride FileInfo")))
	applied, notes, warnings = HtaccessRootPHP(site, lines)
	if applied != nil || len(notes) != 0 || len(warnings) != 1 {
		t.Fatalf("FileInfo: applied %+v warnings %+v notes %s", applied, warnings, items(notes))
	}
	if w := warnings[0]; w.File != ".htaccess" || w.Line != 1 || w.Directive != "php_value memory_limit" || w.Reason != "the old server's Apache answered every request for the website with 500 (php_value not allowed here): AllowOverride FileInfo ("+rhelBlog+" line 5) holds there and does not allow php_value (it needs Options). Its PHP settings are not carried: check the website on the copy before cutover." {
		t.Errorf("FileInfo: warning %+v", w)
	}

	// No AllowOverride line at all: Apache read the file and refused it.
	site = overrideSite(t, "ServerRoot \"/etc/httpd\"\nInclude conf.modules.d/*.conf\nIncludeOptional conf.d/*.conf\n", blogVhost())
	if applied, _, warnings := HtaccessRootPHP(site, lines); applied != nil || len(warnings) != 1 || !strings.HasSuffix(warnings[0].Reason, "with 500 (php_value not allowed here): no AllowOverride line holds for the website's document root, and without one Apache 2.4 lets a .htaccess hold no directive. Its PHP settings are not carried: check the website on the copy before cutover.") {
		t.Errorf("unset: applied %+v warnings %+v", applied, warnings)
	}

	// Nonfatal=Override: skipped, a note.
	site = overrideSite(t, overrideTop(), blogVhost(dir("/var/www/blog", "AllowOverride FileInfo Nonfatal=Override")))
	applied, notes, warnings = HtaccessRootPHP(site, lines[:1])
	if got := items(notes); applied != nil || len(warnings) != 0 || got != ".htaccess line 1: The PHP setting memory_limit in the website's .htaccess (.htaccess line 1) is not carried: AllowOverride FileInfo Nonfatal=Override ("+rhelBlog+" line 5) holds there and does not allow php_value (it needs Options), and its Nonfatal option made Apache skip such a line, so the line did nothing on the old server." {
		t.Errorf("Nonfatal: applied %+v warnings %+v notes\n%s", applied, warnings, got)
	}

	// Not allowed, and inside a section Sifruno cannot decide: the line
	// did not apply either way, so it does not carry.
	applied, notes, warnings = HtaccessRootPHP(site, rootLines(t, "<IfModule mod_rewrite.c>\nphp_value memory_limit 64M\n</IfModule>\n"))
	if got := items(notes); applied != nil || len(warnings) != 0 || !strings.HasSuffix(got, "and Sifruno cannot tell that module from the old server's list of loaded modules (httpd -M), and AllowOverride FileInfo Nonfatal=Override ("+rhelBlog+" line 5) holds there and does not allow php_value (it needs Options), so the line did not apply on the old server, whether that section held or not. Check the website's pages on the copy before cutover.") {
		t.Errorf("not allowed, section not known: applied %+v warnings %+v notes\n%s", applied, warnings, got)
	}

	// Not known: the lines carry as written, and one note says why.
	site = overrideSite(t, overrideTop(), blogVhost("<IfDefine STAGING>", dir("/var/www/blog", "AllowOverride All"), "</IfDefine>"))
	applied, notes, warnings = HtaccessRootPHP(site, lines)
	if got := items(notes); len(applied) != 2 || len(warnings) != 0 || got != ".htaccess line 1: Whether the old server's Apache read the website's .htaccess (.htaccess) is not known: AllowOverride All ("+rhelBlog+" line 6) may hold for the folder, and Sifruno cannot tell what it set: it stands inside <IfDefine STAGING> ("+rhelBlog+" line 4), which Apache reads only when its condition holds, and whether it held on the old server is not known. Sifruno carries its PHP settings as written: check the website's pages on the copy before cutover." {
		t.Errorf("not known: applied %+v warnings %+v notes\n%s", applied, warnings, got)
	}
}
