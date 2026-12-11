package sitesource

import (
	"fmt"
	"strings"
	"testing"
)

// A virtual host's own <Directory> sections for its document root's
// folders (ApacheSite.siteDir). Apache applies a <Directory> section for
// the document root or any folder above it, "/" included, to every file
// of the site, merged by the length of its path with the main server's
// (ap_directory_walk, ap_core_reorder_directories), a path written with
// //, /./ or .. as it reads once cleaned (dirsection's
// apr_filepath_merge); mod_php lays each one's PHP lines over what came
// before, a php_admin line locking its setting (merge_php_config). A
// section with a wildcard or a regular expression applied as far as its
// pattern matched, which Sifruno does not work out. The live runs of
// Apache 2.4.58 with mod_php 8.3.6 this was checked against had the lines
// of TestVirtualHostDirectoriesMergeWithTheMainServers and
// TestVirtualHostDirectoryPathsAsApacheCleansThem.

// vhostDirRoot is the document root of the cases below, a folder below the
// site's own: /var/www/blog and /var/www are above it.
const vhostDirRoot = "/var/www/blog/public"

// The notes the cases below expect, after "LINE: ".
const (
	overTopAbove = " sets it again, and Apache applies a <Directory> section for a folder above the document root over the virtual host's own lines, wherever it stands."
	longerPath   = " sets it again, and Apache applies a <Directory> section for a longer path after one for a shorter path, wherever each stands."
	fpmDid       = ": the virtual host hands the website's PHP to PHP-FPM (proxy:unix:/run/php-fpm/www.sock|fcgi://localhost), which does not read Apache's PHP lines, and mod_php runs only the scripts handed to it, so the line did nothing on the old server. It is not carried."
)

func TestVirtualHostDirectoryAboveTheDocumentRoot(t *testing.T) {
	const met = "php_value max_execution_time 21"
	const mem = "    php_value memory_limit 144M"
	at := func(line int) string { return fmt.Sprintf("%s line %d", phpSectionFile, line) }
	php8 := ApacheModules{Known: true, PHP: 8}
	for _, tc := range []struct {
		name     string
		root     string
		mods     ApacheModules
		body     []string
		modPHP   bool
		settings string
		// folders are the lines kept for one folder below the document
		// root (folderLinesText).
		folders string
		// notes are "LINE: text" for each note the site has, of part
		// "php" but for those in fileNotes, of part "file"; refused the
		// same for its one refusal.
		notes, fileNotes []string
		refused          string
	}{
		// Sections that apply to every file of the site: the line alone
		// shows Apache had a PHP module loaded.
		{name: "a folder above the document root", body: []string{"<Directory /var/www/blog>", mem, "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M"},
		{name: "two folders up, quotes and a trailing slash", body: []string{"<Directory \"/var/www/\">", mem, "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M"},
		{name: "the root folder", body: []string{"<Directory />", mem, "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M"},
		{name: "the document root itself", body: []string{"<Directory /var/www/blog/public/>", mem, "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M"},
		{name: "a DocumentRoot line with a trailing slash", root: "\"/var/www/blog/public/\"", body: []string{"<Directory /var/www/blog>", mem, "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M"},
		// A path not written clean counts as Apache cleans it (dirsection's
		// apr_filepath_merge, as path.Clean): // and /./ dropped, each ..
		// taking the part before it away, a .. at "/" staying there.
		{name: "a folder above written with //", body: []string{"<Directory /var/www//>", mem, "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M"},
		{name: "a folder above written with /./", body: []string{"<Directory /var/./www>", mem, "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M"},
		{name: "the document root written with .. and //", body: []string{"<Directory /var/www/blog/public/wp-admin/..//>", mem, "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M"},
		{name: "a .. at the root folder stays there", body: []string{"<Directory \"/../var/www/x/../blog/\">", mem, "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M"},
		{name: "the root folder written as //", body: []string{"<Directory //>", mem, "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M"},

		// Sections that apply to part of the site, or that Sifruno does not
		// match against its folder, stay notes.
		{name: "below the document root", body: []string{met, "<Directory /var/www/blog/public/wp-admin>", mem, "</Directory>"},
			modPHP: true, settings: "4 max_execution_time=21", folders: "/wp-admin/ 6 memory_limit=144M"},
		{name: "other folders", body: []string{met, "<Directory /var/www/blog2>", mem, "</Directory>", "<Directory /srv>", "    php_value upload_max_filesize 64M", "</Directory>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{
				"6: php_value memory_limit: it is inside <Directory /var/www/blog2> (" + at(5) + ")" + partOnly,
				"9: php_value upload_max_filesize: it is inside <Directory /srv> (" + at(8) + ")" + partOnly,
			}},
		{name: "below the document root written with ..", body: []string{met, "<Directory /var/www/blog/public/x/../wp-admin>", mem, "</Directory>"},
			modPHP: true, settings: "4 max_execution_time=21", folders: "/wp-admin/ 6 memory_limit=144M"},
		{name: "another folder written with ..", body: []string{met, "<Directory /var/www/blog/public/../../blog2>", mem, "</Directory>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"6: php_value memory_limit: it is inside <Directory /var/www/blog/public/../../blog2> (" + at(5) + ")" + partOnly}},
		// A wildcard or a regular expression: Apache applied the section as
		// far as its pattern matched each request's folders or file, which
		// Sifruno does not work out, so whether the line applied is not
		// known. A section inside one is named by the pattern, as the main
		// server's notes do.
		{name: "wildcard, regular expression, DirectoryMatch", body: []string{met,
			"<Directory /var/www/bl*>", mem, "</Directory>",
			"<Directory ~ \"^/var/www\">", "    php_value upload_max_filesize 64M", "</Directory>",
			"<DirectoryMatch \"^/var/www\">", "    php_value post_max_size 70M", "</DirectoryMatch>",
			"<Directory /var/www/blog/publi?>", "    php_value max_input_vars 2000", "</Directory>",
			"<Directory /var/www/[b]log>", "    php_value max_input_time 50", "</Directory>",
			"<Directory /var/www/blog/public/wp-*>", "    php_value max_file_uploads 9", "</Directory>",
			"<Directory /var/www/bl*>", "<Files wp-login.php>", "    php_value max_input_nesting_level 32", "</Files>", "</Directory>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{
				"6: php_value memory_limit: the virtual host sets this in <Directory /var/www/bl*> (" + at(5) + ")" + notMatched,
				"9: php_value upload_max_filesize: the virtual host sets this in <Directory ~ ^/var/www> (" + at(8) + ")" + notMatched,
				"12: php_value post_max_size: the virtual host sets this in <DirectoryMatch ^/var/www> (" + at(11) + ")" + notMatched,
				"15: php_value max_input_vars: the virtual host sets this in <Directory /var/www/blog/publi?> (" + at(14) + ")" + notMatched,
				"18: php_value max_input_time: the virtual host sets this in <Directory /var/www/[b]log> (" + at(17) + ")" + notMatched,
				"21: php_value max_file_uploads: the virtual host sets this in <Directory /var/www/blog/public/wp-*> (" + at(20) + ")" + notMatched,
				"25: php_value max_input_nesting_level: the virtual host sets this in <Directory /var/www/bl*> (" + at(23) + ")" + notMatched,
			}},
		// A path with a variable read alone, before ApacheMain.Inherit
		// reads the Define lines where Apache reads them, is not known: it
		// names no folder Sifruno knows, so whether the line applied is not
		// known (TestDefineInAVirtualHost reads it with them).
		{name: "a variable", body: []string{met, "<Directory ${SITES}>", mem, "</Directory>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"6: php_value memory_limit: it is inside <Directory ${SITES}> (" + at(5) + "). " + firstPassVar("SITES") + ". So whether the line applied to the website is not known." + againNote}},
		// A DocumentRoot that is not one folder as written: only a section
		// for it exactly counts, as before. The website does not move: its
		// folder is not known.
		{name: "a DocumentRoot with a variable", root: "${SITE_ROOT}", body: []string{met, "<Directory /var/www>", mem, "</Directory>", "<Directory />", "    php_value upload_max_filesize 64M", "</Directory>", "<Directory ${SITE_ROOT}>", "    php_value post_max_size 70M", "</Directory>"},
			modPHP: true, settings: "4 max_execution_time=21, 12 post_max_size=70M",
			notes: []string{
				"6: php_value memory_limit: it is inside <Directory /var/www> (" + at(5) + ")" + partOnly,
				"9: php_value upload_max_filesize: it is inside <Directory /> (" + at(8) + ")" + partOnly,
			},
			fileNotes: []string{"3: DocumentRoot ${SITE_ROOT}: " + firstPassVar("SITE_ROOT") + ". So the website's folder is not known" + rootNotKnown}},
		{name: "a relative DocumentRoot", root: "htdocs", body: []string{met, "<Directory />", mem, "</Directory>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"6: php_value memory_limit: it is inside <Directory /> (" + at(5) + ")" + partOnly}},
		{name: "a section within a Directory above", body: []string{met, "<Directory /var/www>", "<Files wp-login.php>", mem, "</Files>", "</Directory>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"7: php_value memory_limit: it is inside <Files wp-login.php> (" + at(6) + ")" + partOnly}},

		// How the sections merge: a longer path after a shorter one
		// wherever each stands, one folder's in the order they stand, every
		// section over the top level.
		{name: "a section above over a top-level line", body: []string{"php_value memory_limit 111M", "<Directory /var/www>", mem, "</Directory>"},
			modPHP: true, settings: "6 memory_limit=144M",
			notes: []string{"4: " + notMine + "memory_limit in the website's virtual host is not carried: line 6 in <Directory /var/www> (line 5)" + overTopAbove}},
		{name: "the root folder over a top-level line after it", body: []string{"<Directory />", mem, "</Directory>", "php_value memory_limit 111M"},
			modPHP: true, settings: "5 memory_limit=144M",
			notes: []string{"7: " + notMine + "memory_limit in the website's virtual host is not carried: line 5 in <Directory /> (line 4)" + overTopAbove}},
		{name: "a longer path wins wherever it stands", body: []string{"<Directory /var/www/blog/public>", mem, "</Directory>", "<Directory /var/www>", "    php_value memory_limit 155M", "</Directory>", "<Directory />", "    php_value memory_limit 166M", "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M",
			notes: []string{
				"8: " + notMine + "memory_limit in the website's virtual host is not carried: line 5 in <Directory /var/www/blog/public> (line 4)" + longerPath,
				"11: " + notMine + "memory_limit in the website's virtual host is not carried: line 8 in <Directory /var/www> (line 7)" + longerPath,
			}},
		{name: "two sections for one folder above", body: []string{"<Directory /var/www>", mem, "</Directory>", "<Directory /var/www/>", "    php_value memory_limit 155M", "</Directory>"},
			modPHP: true, settings: "8 memory_limit=155M",
			notes: []string{"5: " + notMine + "memory_limit in the website's virtual host is not carried: line 8 in a later <Directory /var/www/> (line 7) sets it again, and Apache applies the sections for one folder in the order they stand."}},
		// A path not written clean merges by the length of its clean path.
		{name: "the document root written with // after a folder above written with /./", body: []string{"<Directory /var/www//blog//public//>", mem, "</Directory>", "<Directory /var/./www>", "    php_value memory_limit 155M", "</Directory>"},
			modPHP: true, settings: "5 memory_limit=144M",
			notes: []string{"8: " + notMine + "memory_limit in the website's virtual host is not carried: line 5 in <Directory /var/www//blog//public//> (line 4)" + longerPath}},
		{name: "one folder written two ways, in the order they stand", body: []string{"<Directory /var/www/blog/..>", mem, "</Directory>", "<Directory /var/./www/>", "    php_value memory_limit 155M", "</Directory>"},
			modPHP: true, settings: "8 memory_limit=155M",
			notes: []string{"5: " + notMine + "memory_limit in the website's virtual host is not carried: line 8 in a later <Directory /var/./www/> (line 7) sets it again, and Apache applies the sections for one folder in the order they stand."}},

		// php_admin locks: a shallower section's against a deeper one's
		// php_value, and a deeper section's php_admin over a shallower one.
		{name: "a php_admin line above locks the document root's php_value", body: []string{"<Directory /var/www/blog/public>", "    php_value memory_limit 66M", "</Directory>", "<Directory /var/www>", "    php_admin_value memory_limit 155M", "</Directory>"},
			modPHP: true, settings: "8 memory_limit=155M locked",
			notes: []string{"5: " + notMine + "memory_limit in the website's virtual host is not carried: the virtual host locks it with a php_admin line (line 8), which a php_value line in a <Directory> section cannot change, so the line did nothing there."}},
		{name: "a php_admin_flag in the root folder locks a deeper php_flag", body: []string{"<Directory />", "    php_admin_flag display_errors off", "</Directory>", "<Directory /var/www/blog>", "    php_flag display_errors on", "</Directory>"},
			modPHP: true, settings: "5 display_errors=off locked",
			notes: []string{"8: " + notMine + "display_errors in the website's virtual host is not carried: the virtual host locks it with a php_admin line (line 5), which a php_flag line in a <Directory> section cannot change, so the line did nothing there."}},
		{name: "a deeper php_admin line over a php_value above", body: []string{"<Directory /var/www/blog>", "    php_admin_value memory_limit 155M", "</Directory>", "<Directory /var/www>", "    php_value memory_limit 66M", "</Directory>"},
			modPHP: true, settings: "5 memory_limit=155M locked",
			notes: []string{"8: " + notMine + "memory_limit in the website's virtual host is not carried: line 5 in <Directory /var/www/blog> (line 4)" + longerPath}},
		{name: "a top-level php_admin line locks a section above", body: []string{"php_admin_value memory_limit 155M", "<Directory />", "    php_value memory_limit 66M", "</Directory>"},
			modPHP: true, settings: "4 memory_limit=155M locked",
			notes: []string{"6: " + notMine + "memory_limit in the website's virtual host is not carried: the virtual host locks it with a php_admin line (line 4), which a php_value line in a <Directory> section cannot change, so the line did nothing there."}},

		// <IfModule> for PHP's module, around the section or inside it.
		{name: "inside IfModule for PHP's module, and the reverse", body: []string{met, "<IfModule mod_php.c>", "<Directory /var/www>", mem, "</Directory>", "</IfModule>", "<Directory />", "<IfModule php_module>", "    php_value upload_max_filesize 64M", "</IfModule>", "</Directory>"},
			modPHP: true, settings: "4 max_execution_time=21, 7 memory_limit=144M, 12 upload_max_filesize=64M"},
		{name: "inside IfModule !mod_php.c", body: []string{met, "<IfModule !mod_php.c>", "<Directory /var/www>", mem, "</Directory>", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"7: php_value memory_limit: it is inside <IfModule !mod_php.c> (" + at(5) + ")" + didNothing8}},
		{name: "only inside IfModule: no line shows a PHP module", body: []string{"<IfModule mod_php.c>", "<Directory /var/www>", mem, "</Directory>", "</IfModule>"},
			notes: []string{"6: php_value memory_limit: it is inside <IfModule mod_php.c> (" + at(4) + ")" + notKnownMod}},
		{name: "httpd -M names php_module: mod_php.c held", mods: php8, body: []string{"<IfModule mod_php.c>", "<Directory /var/www>", mem, "</Directory>", "</IfModule>"},
			modPHP: true, settings: "6 memory_limit=144M"},
		{name: "httpd -M names php_module: mod_php7.c did not hold", mods: php8, body: []string{met, "<IfModule mod_php7.c>", "<Directory /var/www>", mem, "</Directory>", "</IfModule>"},
			modPHP: true, settings: "4 max_execution_time=21",
			notes: []string{"7: php_value memory_limit: it is inside <IfModule mod_php7.c> (" + at(5) + "), which Apache reads only when PHP 7's module is loaded, and the list of modules the old server's Apache loads (httpd -M) names PHP 8's module, php_module, so the line did nothing on the old server. It is not carried."}},

		// engine off in a section above ran none of the site's scripts.
		{name: "engine off in the root folder", body: []string{"<Directory />", "    php_admin_flag engine off", "</Directory>"},
			modPHP:  true,
			refused: "5: php_admin_flag engine off: the old server's mod_php ran none of this website's PHP files"},

		// A site whose PHP ran in PHP-FPM: its lines did nothing.
		{name: "PHP-FPM site", body: []string{"<FilesMatch \\.php$>", "    SetHandler \"proxy:unix:/run/php-fpm/www.sock|fcgi://localhost\"", "</FilesMatch>", "<Directory /var/www>", mem, "</Directory>", "<Directory />", "    php_admin_value upload_max_filesize 64M", "</Directory>"},
			notes: []string{
				"8: php_value memory_limit" + fpmDid,
				"11: php_admin_value upload_max_filesize" + fpmDid,
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tc.root
			if root == "" {
				root = vhostDirRoot
			}
			a := phpSectionVhostLoaded(t, root, tc.body, tc.mods)
			if a.PHPValue.ModPHP != tc.modPHP || phpSettingsText(a.PHPValue) != tc.settings {
				t.Errorf("mod_php %v, settings %q; want %v, %q", a.PHPValue.ModPHP, phpSettingsText(a.PHPValue), tc.modPHP, tc.settings)
			}
			if got := folderLinesText(a.FolderPHP); got != tc.folders {
				t.Errorf("folder lines %q, want %q", got, tc.folders)
			}
			notes := items(a.Notes)
			for _, want := range append(tc.notes, tc.fileNotes...) {
				line, text, _ := strings.Cut(want, ": ")
				if !strings.Contains(notes, phpSectionFile+" line "+line+": "+text) {
					t.Errorf("notes lack line %s %q:\n%s", line, text, notes)
				}
			}
			if len(a.Notes) != len(tc.notes)+len(tc.fileNotes) {
				t.Errorf("%d notes, want %d:\n%s", len(a.Notes), len(tc.notes)+len(tc.fileNotes), notes)
			}
			for _, n := range a.Notes {
				if n.Part != "php" && (n.Part != "file" || len(tc.fileNotes) == 0) {
					t.Errorf("note part %q: %s", n.Part, n.Text)
				}
			}
			refused := items(a.Refused)
			switch line, text, _ := strings.Cut(tc.refused, ": "); {
			case tc.refused == "" && len(a.Refused) != 0:
				t.Errorf("refused:\n%s", refused)
			case tc.refused != "" && (len(a.Refused) != 1 || !strings.HasPrefix(refused, phpSectionFile+" line "+line+": "+text)):
				t.Errorf("refused:\n%s\nwant line %s %q", refused, line, text)
			}
		})
	}
}

// vhostDirMainConf is the main server's file of the live run, its
// <Directory> sections one for the same folder as one of the virtual
// host's and one for a longer path; vhostDirVhost is the run's virtual
// host, with /var for the run's own folder. What PHP printed for a page
// at the document root, and why:
//
//	max_input_vars '2002'          the virtual host's <Directory /var/www/> after the main server's for that folder
//	default_socket_timeout '72'    the virtual host's <Directory /var/www/blog> after the main server's /var/www
//	max_execution_time '31', ini_set refused   the main server's php_admin_value in /var/www
//	max_input_nesting_level '61'   the main server's /var/www/blog after the virtual host's /var/www/
//	display_errors '0', ini_set refused        the virtual host's php_admin_flag in <Directory />
//	post_max_size '42M'            <Directory /var/www/blog> over the top-level line
//	session.gc_maxlifetime '1002'  <Directory /> over the top-level line
//	memory_limit '200M', ini_set refused       php_admin_value in /var/www/ over the document root's php_value
//	max_input_time '51'            the document root's section, though it stands before /var/www/
//	upload_max_filesize '22M'      php_admin_value in /var/www/blog over php_value in /var
//	pcre.backtrack_limit '100003'  <IfModule mod_php.c> held
//	pcre.recursion_limit '100000'  php.ini's: <IfModule mod_php7.c> did not hold
//	max_file_uploads '20'          php.ini's; '5' for a page in /sub
//	html_errors '0'                <Directory /var/www//>, /var/www once cleaned
//	session.cookie_lifetime '81', error_reporting '4'
//	                               the wildcard and the <DirectoryMatch> matched the site's folder
const vhostDirMainConf = `<Directory /var/www>
    php_value max_input_vars 2001
    php_value default_socket_timeout 71
    php_admin_value max_execution_time 31
</Directory>
<Directory /var/www/blog>
    php_value max_input_nesting_level 61
    php_flag display_errors on
</Directory>
`

const vhostDirVhost = `<VirtualHost *:80>
    ServerName blog.example.test
    DocumentRoot /var/www/blog/public
    php_value post_max_size 41M
    php_value session.gc_maxlifetime 1001
    <Directory />
        php_value session.gc_maxlifetime 1002
        php_admin_flag display_errors off
    </Directory>
    <Directory /var/www/blog/public/sub>
        php_value max_file_uploads 5
    </Directory>
    <Directory /var/www/blog/public>
        php_value memory_limit 300M
        php_value max_input_time 51
    </Directory>
    <Directory /var/www/>
        php_value max_input_vars 2002
        php_value max_input_nesting_level 62
        php_admin_value memory_limit 200M
        php_value max_input_time 52
    </Directory>
    <Directory /var/www/blog>
        php_value post_max_size 42M
        php_value default_socket_timeout 72
        php_value max_execution_time 32
        php_admin_value upload_max_filesize 22M
    </Directory>
    <Directory /var>
        php_value upload_max_filesize 21M
    </Directory>
    <IfModule mod_php.c>
        <Directory /var>
            php_value pcre.backtrack_limit 100003
        </Directory>
    </IfModule>
    <IfModule mod_php7.c>
        <Directory /var>
            php_value pcre.recursion_limit 100004
        </Directory>
    </IfModule>
    <Directory /var/www/bl*>
        php_value session.cookie_lifetime 81
    </Directory>
    <DirectoryMatch "^/var/www/blog">
        php_value error_reporting 4
    </DirectoryMatch>
    <Directory /var/www//>
        php_flag html_errors off
    </Directory>
</VirtualHost>
`

// The virtual host's <Directory> sections for "/" and the folders above
// its document root merge with the main server's by the length of their
// path, the main server's first for one folder, and a php_admin line of
// either locks a later php_value line of the other; <Directory /var/www//>
// counts as /var/www. Each setting carries what PHP printed
// (vhostDirMainConf); the wildcard and the <DirectoryMatch>, which applied
// as well but which Sifruno does not match, are named, not carried.
func TestVirtualHostDirectoriesMergeWithTheMainServers(t *testing.T) {
	s := debianMainPHP(t, false, []confFile{{3, mainPHPFile, vhostDirMainConf}}, vhostDirVhost)
	if !s.PHPValue.ModPHP || s.ModPHP == "" || len(s.Refused) != 0 {
		t.Fatalf("mod_php %q %v refused %v", s.ModPHP, s.PHPValue.ModPHP, s.Refused)
	}
	conf := func(s string) string { return lineOf(t, mainPHPFile, vhostDirMainConf, s) }
	vhost := func(s string) string { return lineOf(t, debianBlog, vhostDirVhost, s) }
	// line is the virtual host's line as its own notes name it.
	line := func(s string) string { return strings.TrimPrefix(vhost(s), debianBlog+" ") }
	want := strings.Join([]string{
		conf("max_execution_time 31") + " max_execution_time=31 locked",
		conf("max_input_nesting_level 61") + " max_input_nesting_level=61",
		vhost("session.gc_maxlifetime 1002") + " session.gc_maxlifetime=1002",
		vhost("display_errors off") + " display_errors=off locked",
		vhost("max_input_time 51") + " max_input_time=51",
		vhost("max_input_vars 2002") + " max_input_vars=2002",
		vhost("memory_limit 200M") + " memory_limit=200M locked",
		vhost("post_max_size 42M") + " post_max_size=42M",
		vhost("default_socket_timeout 72") + " default_socket_timeout=72",
		vhost("upload_max_filesize 22M") + " upload_max_filesize=22M locked",
		vhost("pcre.backtrack_limit") + " pcre.backtrack_limit=100003",
		vhost("html_errors off") + " html_errors=off",
	}, "\n")
	if got := settingsAt(s.PHPValue); got != want {
		t.Errorf("settings\n%s\nwant\n%s", got, want)
	}
	vhostNote := func(at, name, why string) string {
		return vhost(at) + ": The PHP setting " + name + " in the website's virtual host is not carried: " + why + "."
	}
	mainNote := func(at, name, why string) string {
		return conf(at) + ": The PHP setting " + name + " in Apache's main server configuration is not carried: " + why + "."
	}
	section := func(path, at string) string { return "<Directory " + path + "> (" + line(at) + ")" }
	mainSection := func(path, at string) string { return "<Directory " + path + "> (" + conf(at) + ")" }
	patternOf := func(at, text, in string) string {
		return vhost(at) + ": " + text + ": the virtual host sets this in " + in + " (" + vhost(in) + ")" + notMatched
	}
	want = strings.Join([]string{
		vhostNote("post_max_size 41M", "post_max_size", line("post_max_size 42M")+" in "+section("/var/www/blog", "<Directory /var/www/blog>")+strings.TrimSuffix(overTopAbove, ".")),
		vhostNote("session.gc_maxlifetime 1001", "session.gc_maxlifetime", line("session.gc_maxlifetime 1002")+" in "+section("/", "<Directory />")+strings.TrimSuffix(overTopAbove, ".")),
		vhostNote("memory_limit 300M", "memory_limit", "the virtual host locks it with a php_admin line ("+line("memory_limit 200M")+"), which a php_value line in a <Directory> section cannot change, so the line did nothing there"),
		vhostNote("max_input_nesting_level 62", "max_input_nesting_level", "Apache's main server sets it again at "+conf("max_input_nesting_level 61")+", in "+mainSection("/var/www/blog", "<Directory /var/www/blog>")+", and Apache applies a <Directory> section for a longer path after one for a shorter path"),
		vhostNote("max_input_time 52", "max_input_time", line("max_input_time 51")+" in "+section("/var/www/blog/public", "<Directory /var/www/blog/public>")+strings.TrimSuffix(longerPath, ".")),
		vhostNote("max_execution_time 32", "max_execution_time", "Apache's main server locks it with a php_admin line ("+conf("max_execution_time 31")+"), which a php_value line in the virtual host's <Directory> section cannot change, so the line did nothing there"),
		vhostNote("upload_max_filesize 21M", "upload_max_filesize", line("upload_max_filesize 22M")+" in "+section("/var/www/blog", "<Directory /var/www/blog>")+strings.TrimSuffix(longerPath, ".")),
		vhost("pcre.recursion_limit") + ": php_value pcre.recursion_limit: it is inside <IfModule mod_php7.c> (" + vhost("<IfModule mod_php7.c>") + "), which Apache reads only when PHP 7's module is loaded, and the list of modules the old server's Apache loads (httpd -M) names PHP 8's module, php_module, so the line did nothing on the old server. It is not carried.",
		patternOf("session.cookie_lifetime", "php_value session.cookie_lifetime", "<Directory /var/www/bl*>"),
		patternOf("error_reporting", "php_value error_reporting", "<DirectoryMatch \"^/var/www/blog\">"),
		mainNote("max_input_vars 2001", "max_input_vars", "the virtual host sets it again at "+line("max_input_vars 2002")+", in "+section("/var/www/", "<Directory /var/www/>")+", and Apache applies the <Directory> sections for one folder in the order it read them, the main server's before the virtual host's"),
		mainNote("display_errors on", "display_errors", "the virtual host locks it with a php_admin line ("+line("display_errors off")+"), which a php_flag line in a <Directory> section of Apache's main server cannot change, so the line did nothing there"),
		mainNote("default_socket_timeout 71", "default_socket_timeout", "the virtual host sets it again at "+line("default_socket_timeout 72")+", in "+section("/var/www/blog", "<Directory /var/www/blog>")+", and Apache applies a <Directory> section for a longer path after one for a shorter path"),
	}, "\n")
	// The <DirectoryMatch> is named as the virtual host wrote it, without
	// its quotes.
	want = strings.Replace(want, "<DirectoryMatch \"^/var/www/blog\"> (", "<DirectoryMatch ^/var/www/blog> (", 1)
	if got := items(s.Notes); got != want {
		t.Errorf("notes\n%s\nwant\n%s", got, want)
	}
	// The line of the <Directory> for one folder below the document root
	// is kept for that folder.
	if got, want := folderLinesText(s.FolderPHP), "/sub/ "+strings.TrimPrefix(vhost("max_file_uploads 5"), debianBlog+" line ")+" max_file_uploads=5"; got != want {
		t.Errorf("folder lines %q, want %q", got, want)
	}

	// The plan's site keeps the settings, each with its own file and line.
	site := ServerSites(nil, []ApacheSite{s}, nil)[0]
	if settingsAt(site.PHPValue) != settingsAt(s.PHPValue) || !site.PHPValue.ModPHP {
		t.Errorf("site settings\n%s", settingsAt(site.PHPValue))
	}
}

// A site whose PHP the main server hands to PHP-FPM gets nothing of the
// virtual host's <Directory> sections, nor of the main server's: each
// virtual host line is a note, and the main server's lines one more.
func TestVirtualHostDirectoriesDidNothingForPHPFPM(t *testing.T) {
	s := debianMainPHP(t, true, []confFile{{3, mainPHPFile, vhostDirMainConf}}, vhostDirVhost)
	if s.PHPHandler == "" || s.PHPValue.ModPHP || len(s.PHPValue.Settings) != 0 || len(s.Refused) != 0 {
		t.Fatalf("handler %q mod_php %v settings %q refused %v", s.PHPHandler, s.PHPValue.ModPHP, phpSettingsOf(s.PHPValue), s.Refused)
	}
	lines := strings.Count(vhostDirVhost, "php_value ") + strings.Count(vhostDirVhost, "php_flag ") + strings.Count(vhostDirVhost, "php_admin_value ") + strings.Count(vhostDirVhost, "php_admin_flag ")
	notes := items(s.Notes)
	if n := strings.Count(notes, "the old server's own Apache configuration hands PHP files to PHP-FPM ("+debianSock+", "); n != lines || lines != 21 {
		t.Errorf("%d PHP-FPM notes for %d lines:\n%s", n, lines, notes)
	}
	fpm := mainPHPFile + " line 2: Apache's main server sets PHP lines for the website (" + mainPHPFile + " line 2 and 4 more), which only mod_php reads, and the website's PHP ran in PHP-FPM, so they did nothing for it and are not carried."
	if len(s.Notes) != lines+1 || !strings.HasSuffix(notes, "\n"+fpm) || strings.Contains(notes, "is not carried:") {
		t.Errorf("notes\n%s", notes)
	}
}

// vhostDirCleanMainConf and vhostDirCleanVhost are the main server's file
// and the virtual host of the second live run, with /var for the run's own
// folder: <Directory> paths written with //, /./ and .., and pattern
// sections. What PHP printed, and why:
//
//	memory_limit '210M'             the document root's <Directory /var/www//blog//public//> after <Directory /var/./www>, though it stands first
//	html_errors '0'                 the same section
//	max_input_vars '3001'           <Directory /var/./www>
//	upload_max_filesize '31M'       the virtual host's <Directory /var/./www> after the main server's <Directory /var/www>
//	max_input_time '71'             <Directory /var/www/blog/public/sub/..>, the document root
//	post_max_size '43M'             <Directory /../var/www/x/../blog/> over the top-level line
//	max_input_nesting_level '64'    php.ini's; '55' in /sub (<Directory /var/www/blog/public/x/../sub>)
//	default_socket_timeout '60'     php.ini's; '66' in /sub
//	session.cookie_lifetime '82'    <Directory /var/www/bl*> matched every page
//	session.gc_maxlifetime '1440'   php.ini's: <Directory /var/www/zz*> matched none
//	error_reporting '5'             <DirectoryMatch ^/var/www/blog> matched every page
//	max_file_uploads '20'           php.ini's; '6' in /sub (<Directory ~ ^/var/www/blog/public/sub>)
const vhostDirCleanMainConf = `<Directory /var/www>
    php_value upload_max_filesize 30M
</Directory>
`

const vhostDirCleanVhost = `<VirtualHost *:80>
    ServerName blog.example.test
    DocumentRoot /var/www/blog/public
    php_value post_max_size 41M
    <Directory /var/www//blog//public//>
        php_value memory_limit 210M
        php_flag html_errors off
    </Directory>
    <Directory /var/./www>
        php_value memory_limit 220M
        php_value max_input_vars 3001
        php_value upload_max_filesize 31M
    </Directory>
    <Directory /var/www/blog/public/sub/..>
        php_value max_input_time 71
    </Directory>
    <Directory /../var/www/x/../blog/>
        php_value post_max_size 43M
    </Directory>
    <Directory /var/www/blog/public/x/../sub>
        php_value max_input_nesting_level 55
    </Directory>
    <Directory /var/www/blog/public/sub>
        php_value default_socket_timeout 66
    </Directory>
    <Directory /var/www/bl*>
        php_value session.cookie_lifetime 82
    </Directory>
    <Directory /var/www/zz*>
        php_value session.gc_maxlifetime 1005
    </Directory>
    <DirectoryMatch "^/var/www/blog">
        php_value error_reporting 5
    </DirectoryMatch>
    <Directory ~ "^/var/www/blog/public/sub">
        php_value max_file_uploads 6
    </Directory>
</VirtualHost>
`

// A virtual host's <Directory> path counts as Apache cleans it, merged by
// the length of its clean path with the main server's sections; a pattern
// section, which applied to the whole site, part of it or none of it as
// it matched, is named with a reach that is not known. Each setting
// carries what PHP printed (vhostDirCleanMainConf).
func TestVirtualHostDirectoryPathsAsApacheCleansThem(t *testing.T) {
	s := debianMainPHP(t, false, []confFile{{3, mainPHPFile, vhostDirCleanMainConf}}, vhostDirCleanVhost)
	if !s.PHPValue.ModPHP || s.ModPHP == "" || len(s.Refused) != 0 {
		t.Fatalf("mod_php %q %v refused %v", s.ModPHP, s.PHPValue.ModPHP, s.Refused)
	}
	conf := func(s string) string { return lineOf(t, mainPHPFile, vhostDirCleanMainConf, s) }
	vhost := func(s string) string { return lineOf(t, debianBlog, vhostDirCleanVhost, s) }
	line := func(s string) string { return strings.TrimPrefix(vhost(s), debianBlog+" ") }
	want := strings.Join([]string{
		vhost("memory_limit 210M") + " memory_limit=210M",
		vhost("html_errors off") + " html_errors=off",
		vhost("max_input_vars 3001") + " max_input_vars=3001",
		vhost("upload_max_filesize 31M") + " upload_max_filesize=31M",
		vhost("max_input_time 71") + " max_input_time=71",
		vhost("post_max_size 43M") + " post_max_size=43M",
	}, "\n")
	if got := settingsAt(s.PHPValue); got != want {
		t.Errorf("settings\n%s\nwant\n%s", got, want)
	}
	vhostNote := func(at, name, why string) string {
		return vhost(at) + ": The PHP setting " + name + " in the website's virtual host is not carried: " + why + "."
	}
	section := func(in string) string { return in + " (" + line(in) + ")" }
	patternOf := func(at, text, in string) string {
		return vhost(at) + ": " + text + ": the virtual host sets this in " + in + " (" + vhost(in) + ")" + notMatched
	}
	want = strings.Join([]string{
		vhostNote("post_max_size 41M", "post_max_size", line("post_max_size 43M")+" in "+section("<Directory /../var/www/x/../blog/>")+strings.TrimSuffix(overTopAbove, ".")),
		vhostNote("memory_limit 220M", "memory_limit", line("memory_limit 210M")+" in "+section("<Directory /var/www//blog//public//>")+strings.TrimSuffix(longerPath, ".")),
		patternOf("session.cookie_lifetime", "php_value session.cookie_lifetime", "<Directory /var/www/bl*>"),
		patternOf("session.gc_maxlifetime", "php_value session.gc_maxlifetime", "<Directory /var/www/zz*>"),
		patternOf("error_reporting", "php_value error_reporting", "<DirectoryMatch \"^/var/www/blog\">"),
		patternOf("max_file_uploads", "php_value max_file_uploads", "<Directory ~ \"^/var/www/blog/public/sub\">"),
		conf("upload_max_filesize 30M") + ": The PHP setting upload_max_filesize in Apache's main server configuration is not carried: the virtual host sets it again at " + line("upload_max_filesize 31M") + ", in " + section("<Directory /var/./www>") + ", and Apache applies the <Directory> sections for one folder in the order it read them, the main server's before the virtual host's.",
	}, "\n")
	// Sections are named as the virtual host wrote them, without quotes.
	want = strings.Replace(want, "<DirectoryMatch \"^/var/www/blog\"> (", "<DirectoryMatch ^/var/www/blog> (", 1)
	want = strings.Replace(want, "<Directory ~ \"^/var/www/blog/public/sub\"> (", "<Directory ~ ^/var/www/blog/public/sub> (", 1)
	if got := items(s.Notes); got != want {
		t.Errorf("notes\n%s\nwant\n%s", got, want)
	}
	// The lines of the <Directory> sections for /sub, however its path is
	// written, are kept for that folder.
	at := func(s string) string { return strings.TrimPrefix(vhost(s), debianBlog+" line ") }
	if got, want := folderLinesText(s.FolderPHP), "/sub/ "+at("max_input_nesting_level 55")+" max_input_nesting_level=55, /sub/ "+at("default_socket_timeout 66")+" default_socket_timeout=66"; got != want {
		t.Errorf("folder lines %q, want %q", got, want)
	}
}
