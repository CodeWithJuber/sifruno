package htaccess

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const folderVhost = "/etc/httpd/conf.d/blog.example.com.conf"

// dirLine is a line of the virtual host's <Directory> section for path at
// line section.
func dirLine(path string, section, line int, directive, name, value string) FolderPHPLine {
	return FolderPHPLine{Path: path, File: folderVhost, Line: line, Directive: directive, Name: name, Value: value, Section: fmt.Sprintf("<Directory /var/www/blog%s> (%s line %d)", strings.TrimSuffix(path, "/"), folderVhost, section)}
}

// accessLine is a line of the .htaccess of the folder at path.
func accessLine(path string, line int, directive, name, value string) FolderPHPLine {
	return FolderPHPLine{Path: path, File: strings.TrimPrefix(path, "/") + ".htaccess", Line: line, Directive: directive, Name: name, Value: value}
}

// folderRoot is a site's own settings as the copy carries them: the
// virtual host's, one of them locked.
var folderRoot = []PHPSetting{
	{File: folderVhost, Line: 4, Name: "memory_limit", Value: "128M"},
	{File: folderVhost, Line: 5, Name: "max_execution_time", Value: "30", Admin: true},
	{File: folderVhost, Line: 6, Name: "display_errors", Value: "off", Flag: true},
}

func noteText(notes []FolderPHPNote) string {
	var b strings.Builder
	for _, n := range notes {
		fmt.Fprintf(&b, "%s line %d: %s\n", n.File, n.Line, n.Text)
	}
	return b.String()
}

// The folders merge as Apache 2.4 with mod_php merged them: a folder's
// <Directory> sections in the order they stand, then its .htaccess, over
// the folder above it; the last line for a name in one place wins; a
// php_admin line locks the name below it. Each folder carries what it
// adds over the folder above it as the copy has it, and the rest is a
// note that says why.
func TestFolderPHPSettingsMergeAsApache(t *testing.T) {
	lines := []FolderPHPLine{
		// The deeper folder's .htaccess first: the order lines come in
		// does not matter.
		accessLine("/sub/deep/", 1, "php_value", "memory_limit", "64M"),
		accessLine("/sub/deep/", 2, "php_value", "upload_max_filesize", "8M"),
		accessLine("/sub/deep/", 3, "php_flag", "display_errors", "on"),
		accessLine("/sub/deep/", 4, "php_value", "Memory_Limit", "96M"),
		accessLine("/sub/deep/", 5, "php_value", "max_input_vars", "3000"),
		dirLine("/sub/", 10, 11, "php_value", "memory_limit", "256M"),
		dirLine("/sub/", 10, 12, "php_admin_value", "upload_max_filesize", "32M"),
		dirLine("/sub/", 10, 13, "php_value", "max_execution_time", "60"),
		dirLine("/sub/", 20, 21, "php_value", "memory_limit", "300M"),
		accessLine("/uploads/", 1, "php_flag", "engine", "off"),
		// The same value as the site's: nothing to carry.
		dirLine("/other/", 30, 31, "php_value", "memory_limit", "128M"),
	}
	got := FolderPHPSettings(lines, folderRoot, nil)
	want := []FolderPHP{
		{Path: "/sub/", Settings: []PHPSetting{
			{File: folderVhost, Line: 21, Name: "memory_limit", Value: "300M"},
			{File: folderVhost, Line: 12, Name: "upload_max_filesize", Value: "32M", Admin: true},
		}},
		{Path: "/sub/deep/", Settings: []PHPSetting{
			{File: "sub/deep/.htaccess", Line: 3, Name: "display_errors", Value: "on", Flag: true},
			{File: "sub/deep/.htaccess", Line: 5, Name: "max_input_vars", Value: "3000"},
			{File: "sub/deep/.htaccess", Line: 4, Name: "memory_limit", Value: "96M"},
		}},
	}
	if !reflect.DeepEqual(got.Folders, want) {
		t.Fatalf("folders\n%+v\nwant\n%+v", got.Folders, want)
	}
	if len(got.Warnings) != 0 {
		t.Errorf("warnings %+v", got.Warnings)
	}
	notes := noteText(got.Notes)
	for _, line := range []string{
		folderVhost + " line 11: The PHP setting memory_limit for the folder /sub/, in the virtual host's <Directory /var/www/blog/sub> (" + folderVhost + " line 10), is not carried: line 21 in the virtual host's <Directory /var/www/blog/sub> (" + folderVhost + " line 20) sets it again for the folder, and Apache applies the <Directory> sections for one folder in the order they stand.",
		folderVhost + " line 13: The PHP setting max_execution_time for the folder /sub/, in the virtual host's <Directory /var/www/blog/sub> (" + folderVhost + " line 10), is not carried: the old server locks it for the whole website with a php_admin line (" + folderVhost + " line 5), which a php_value line for the folder cannot change, so the line did nothing there.",
		"sub/deep/.htaccess line 1: The PHP setting memory_limit for the folder /sub/deep/, in the folder's .htaccess (sub/deep/.htaccess line 1), is not carried: a later line there (line 4) sets it again, and mod_php keeps the later line.",
		"sub/deep/.htaccess line 2: The PHP setting upload_max_filesize for the folder /sub/deep/, in the folder's .htaccess (sub/deep/.htaccess line 2), is not carried: the folder /sub/ above it locks it with a php_admin line (" + folderVhost + " line 12), which a php_value line for the folder cannot change, so the line did nothing there.",
		"uploads/.htaccess line 1: php_flag engine off for the folder /uploads/ (in the folder's .htaccess (uploads/.htaccess line 1)): the old server's mod_php ran no PHP file in that folder or below it, and Apache sent such a file as it is, as text. It is not carried: OpenLiteSpeed would answer such a file with 403 Forbidden instead, which is stricter, so on the copy the folder's PHP files run. Before cutover, check that the folder holds no PHP file that should not run (an uploads folder should hold none), and delete any you find.",
	} {
		if !strings.Contains(notes, line+"\n") {
			t.Errorf("notes lack\n%s\nnotes:\n%s", line, notes)
		}
	}
	if n := len(got.Notes); n != 5 {
		t.Errorf("%d notes, want 5:\n%s", n, notes)
	}
}

// A folder carries what differs from what the copy gives it without a
// context of its own: the nearest folder above it with one, or the site.
func TestFolderPHPSettingsCarryOverTheFolderAbove(t *testing.T) {
	lines := []FolderPHPLine{
		dirLine("/a/", 10, 11, "php_value", "memory_limit", "256M"),
		// Back to the site's value, which the copy's /a/ context would
		// otherwise give it.
		accessLine("/a/b/", 1, "php_value", "memory_limit", "128M"),
		// The same as /a/ gives it: nothing to carry, and no folder.
		accessLine("/a/b/c/", 1, "php_value", "memory_limit", "128M"),
		// A php_admin line of the same value as the site's php_value
		// carries: it locks the name below the folder.
		dirLine("/d/", 20, 21, "php_admin_value", "memory_limit", "128M"),
		// A php_admin line for a name the site locks replaces the site's
		// value (should_overwrite_per_dir_entry).
		dirLine("/e/", 30, 31, "php_admin_value", "max_execution_time", "90"),
	}
	got := FolderPHPSettings(lines, folderRoot, nil)
	want := []FolderPHP{
		{Path: "/a/", Settings: []PHPSetting{{File: folderVhost, Line: 11, Name: "memory_limit", Value: "256M"}}},
		{Path: "/a/b/", Settings: []PHPSetting{{File: "a/b/.htaccess", Line: 1, Name: "memory_limit", Value: "128M"}}},
		{Path: "/d/", Settings: []PHPSetting{{File: folderVhost, Line: 21, Name: "memory_limit", Value: "128M", Admin: true}}},
		{Path: "/e/", Settings: []PHPSetting{{File: folderVhost, Line: 31, Name: "max_execution_time", Value: "90", Admin: true}}},
	}
	if !reflect.DeepEqual(got.Folders, want) || len(got.Notes) != 0 {
		t.Fatalf("folders\n%+v\nwant\n%+v\nnotes\n%s", got.Folders, want, noteText(got.Notes))
	}
}

// A folder's .htaccess comes after its <Directory> sections, and a
// php_admin line there locks the name for its .htaccess too.
func TestFolderPHPSettingsHtaccessAfterTheDirectory(t *testing.T) {
	lines := []FolderPHPLine{
		accessLine("/sub/", 1, "php_value", "max_input_vars", "5000"),
		accessLine("/sub/", 2, "php_value", "post_max_size", "1M"),
		dirLine("/sub/", 10, 11, "php_value", "max_input_vars", "2000"),
		dirLine("/sub/", 10, 12, "php_admin_value", "post_max_size", "64M"),
	}
	got := FolderPHPSettings(lines, folderRoot, nil)
	want := []FolderPHP{{Path: "/sub/", Settings: []PHPSetting{
		{File: "sub/.htaccess", Line: 1, Name: "max_input_vars", Value: "5000"},
		{File: folderVhost, Line: 12, Name: "post_max_size", Value: "64M", Admin: true},
	}}}
	if !reflect.DeepEqual(got.Folders, want) {
		t.Fatalf("folders\n%+v\nwant\n%+v", got.Folders, want)
	}
	notes := noteText(got.Notes)
	for _, line := range []string{
		folderVhost + " line 11: The PHP setting max_input_vars for the folder /sub/, in the virtual host's <Directory /var/www/blog/sub> (" + folderVhost + " line 10), is not carried: line 1 in the folder's .htaccess (sub/.htaccess line 1) sets it again for the folder, and Apache applies a folder's .htaccess after its <Directory> sections.",
		"sub/.htaccess line 2: The PHP setting post_max_size for the folder /sub/, in the folder's .htaccess (sub/.htaccess line 2), is not carried: an earlier <Directory> section for the folder locks it with a php_admin line (" + folderVhost + " line 12), which a php_value line for the folder cannot change, so the line did nothing there.",
	} {
		if !strings.Contains(notes, line+"\n") {
			t.Errorf("notes lack\n%s\nnotes:\n%s", line, notes)
		}
	}
	if len(got.Notes) != 2 {
		t.Errorf("%d notes:\n%s", len(got.Notes), notes)
	}
}

// Each line carries by the rule its kind follows for the whole site: a
// <Directory> line as the virtual host's (names exactly as written, a file
// PHP runs before every script a warning), a .htaccess line as the root
// .htaccess's (names in any case). The site's php_admin lines that do not
// carry still lock their names.
func TestFolderPHPSettingsJudgeEachLineAsTheSitesOwn(t *testing.T) {
	lines := []FolderPHPLine{
		dirLine("/sub/", 10, 11, "php_admin_value", "open_basedir", "/var/www/blog/sub"),
		dirLine("/sub/", 10, 12, "php_value", "Max_Input_Vars", "2000"),
		dirLine("/sub/", 10, 13, "php_value", "auto_prepend_file", "/var/www/blog/sub/waf.php"),
		dirLine("/sub/", 10, 14, "php_value", "memory_limit", "a lot"),
		dirLine("/sub/", 10, 15, "php_flag", "magic_quotes_gpc", "off"),
		accessLine("/sub/x/", 1, "php_value", "Max_Input_Vars", "2500"),
		accessLine("/sub/x/", 2, "php_value", "post_max_size", "16M"),
	}
	locked := []FileWarning{{File: folderVhost, Line: 7, Directive: "post_max_size", Reason: "a value this server does not carry"}}
	got := FolderPHPSettings(lines, folderRoot, locked)
	want := []FolderPHP{{Path: "/sub/x/", Settings: []PHPSetting{
		{File: "sub/x/.htaccess", Line: 1, Name: "max_input_vars", Value: "2500"},
	}}}
	if !reflect.DeepEqual(got.Folders, want) {
		t.Fatalf("folders\n%+v\nwant\n%+v", got.Folders, want)
	}
	if len(got.Warnings) != 1 || got.Warnings[0].Line != 13 || got.Warnings[0].Directive != "auto_prepend_file" || !strings.Contains(got.Warnings[0].Reason, "for the folder /sub/") {
		t.Errorf("warnings %+v", got.Warnings)
	}
	notes := noteText(got.Notes)
	for _, want := range []string{
		folderVhost + " line 11: The PHP setting open_basedir for the folder /sub/, in the virtual host's <Directory /var/www/blog/sub> (" + folderVhost + " line 10), is not carried: open_basedir is a security setting this server keeps for itself; a website does not set it here.",
		folderVhost + " line 12: The PHP setting Max_Input_Vars for the folder /sub/, in the virtual host's <Directory /var/www/blog/sub> (" + folderVhost + " line 10), is not carried: PHP reads a setting's name exactly as written, and Max_Input_Vars is not one, so it did nothing on the old server either.",
		folderVhost + " line 14: The PHP setting memory_limit for the folder /sub/",
		"sub/x/.htaccess line 2: The PHP setting post_max_size for the folder /sub/x/, in the folder's .htaccess (sub/x/.htaccess line 2), is not carried: the old server locks it for the whole website with a php_admin line (" + folderVhost + " line 7), which a php_value line for the folder cannot change, so the line did nothing there.",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack\n%s\nnotes:\n%s", want, notes)
		}
	}
	// magic_quotes_gpc off does nothing on either server: no note.
	if len(got.Notes) != 4 || strings.Contains(notes, "magic_quotes") {
		t.Errorf("%d notes:\n%s", len(got.Notes), notes)
	}
}

// engine off in a folder is a note, and engine on below it gives the
// folder nothing to carry: OpenLiteSpeed runs the folder's PHP files
// either way.
func TestFolderPHPSettingsEngine(t *testing.T) {
	lines := []FolderPHPLine{
		dirLine("/uploads/", 10, 11, "php_admin_flag", "engine", "off"),
		accessLine("/uploads/keep/", 1, "php_flag", "engine", "on"),
		accessLine("/uploads/keep/", 2, "php_value", "memory_limit", "64M"),
		// Not PHP's switch: PHP reads names exactly as written.
		dirLine("/plain/", 20, 21, "php_flag", "Engine", "off"),
	}
	got := FolderPHPSettings(lines, folderRoot, nil)
	want := []FolderPHP{{Path: "/uploads/keep/", Settings: []PHPSetting{{File: "uploads/keep/.htaccess", Line: 2, Name: "memory_limit", Value: "64M"}}}}
	if !reflect.DeepEqual(got.Folders, want) {
		t.Fatalf("folders\n%+v\nwant\n%+v", got.Folders, want)
	}
	notes := noteText(got.Notes)
	if len(got.Notes) != 2 || !strings.Contains(notes, folderVhost+" line 11: php_admin_flag engine off for the folder /uploads/ (in the virtual host's <Directory /var/www/blog/uploads>") || !strings.Contains(notes, folderVhost+" line 21: The PHP setting Engine for the folder /plain/") {
		t.Errorf("notes:\n%s", notes)
	}
}

// A folder whose name this server does not write into its configuration,
// and the folders past the bounds, are a note each, and the folders below
// a left-out folder still carry what the old server gave them.
func TestFolderPHPSettingsLeaveOutFolders(t *testing.T) {
	lines := []FolderPHPLine{
		accessLine("/my folder/", 1, "php_value", "memory_limit", "64M"),
		accessLine("/.well-known/", 1, "php_value", "memory_limit", "64M"),
	}
	for i := range MaxSitePHPFolders + 1 {
		lines = append(lines, accessLine(fmt.Sprintf("/f%02d/", i), 1, "php_value", "memory_limit", "64M"))
	}
	lines = append(lines, accessLine("/f16/sub/", 1, "php_value", "max_input_vars", "2000"))
	got := FolderPHPSettings(lines, folderRoot, nil)
	if len(got.Folders) != MaxSitePHPFolders || got.Folders[len(got.Folders)-1].Path != "/f15/" {
		t.Fatalf("%d folders: %+v", len(got.Folders), got.Folders)
	}
	notes := noteText(got.Notes)
	for _, want := range []string{
		"my folder/.htaccess line 1: The PHP settings the old server gave the folder /my folder/ (in the folder's .htaccess (my folder/.htaccess line 1)) are not carried: the folder's name has characters this server does not use in its web server configuration",
		".well-known/.htaccess line 1: The PHP settings the old server gave the folder /.well-known/",
		"f16/.htaccess line 1: The PHP settings the old server gave the folder /f16/ (in the folder's .htaccess (f16/.htaccess line 1)) are not carried: this server carries PHP settings for at most 16 folders of a website and 128 settings in all, and the folders before it in name order took them. On the copy the folder runs with the PHP settings of the folder above it: check its pages before cutover.",
		"f16/sub/.htaccess line 1: The PHP settings the old server gave the folder /f16/sub/",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack\n%s\nnotes:\n%s", want, notes)
		}
	}
	if len(got.Notes) != 4 {
		t.Errorf("%d notes:\n%s", len(got.Notes), notes)
	}

	// The settings of all folders together: 15 folders of 9 settings.
	names := []string{"memory_limit", "upload_max_filesize", "post_max_size", "max_input_time", "max_input_vars", "max_input_nesting_level", "max_file_uploads", "session.gc_maxlifetime", "pcre.backtrack_limit"}
	lines = nil
	for i := range 15 {
		for j, name := range names {
			lines = append(lines, accessLine(fmt.Sprintf("/g%02d/", i), j+1, "php_value", name, "77"))
		}
	}
	got = FolderPHPSettings(lines, folderRoot, nil)
	if len(got.Folders) != 14 || len(got.Notes) != 1 || !strings.Contains(got.Notes[0].Text, "the folder /g14/ (in the folder's .htaccess (g14/.htaccess line 1), and 8 more lines) are not carried: this server carries PHP settings for at most 16 folders of a website and 128 settings in all") {
		t.Fatalf("%d folders, notes:\n%s", len(got.Folders), noteText(got.Notes))
	}
}

// Past 64 notes, one more says how many are left out.
func TestFolderPHPSettingsBoundTheNotes(t *testing.T) {
	var lines []FolderPHPLine
	for i := range maxFolderPHPNotes + 3 {
		lines = append(lines, accessLine("/sub/", i+1, "php_value", "open_basedir", "/tmp"))
	}
	lines = append(lines, accessLine("/sub/", 99, "php_value", "max_input_vars", "1"))
	got := FolderPHPSettings(lines, folderRoot, nil)
	if len(got.Notes) != maxFolderPHPNotes+1 || got.Notes[maxFolderPHPNotes].Text != "3 more PHP lines for single folders are not carried, for reasons like the ones above. Check those folders' pages on the copy before cutover." {
		t.Fatalf("%d notes, last %+v", len(got.Notes), got.Notes[len(got.Notes)-1])
	}
	if len(got.Folders) != 1 {
		t.Fatalf("folders %+v", got.Folders)
	}
}

// A folder's .htaccess gives the lines Apache read for the whole folder:
// at the top level or in an <IfModule> that is not negated and does not
// name LiteSpeed, with the module names around them, two words each,
// php_value and php_flag only.
func TestHtaccessFolderPHPLines(t *testing.T) {
	f, err := Parse([]byte(`php_value memory_limit 64M
<IfModule mod_php.c>
  PHP_FLAG display_errors on
</IfModule>
<IfModule !mod_php.c>
  php_value max_input_vars 1
</IfModule>
<IfModule LiteSpeed>
  php_value max_input_vars 2
</IfModule>
<Files index.php>
  php_value max_input_vars 3
</Files>
<If "%{HTTP_HOST} == 'blog.example.com'">
  php_value max_input_vars 4
</If>
php_admin_value upload_max_filesize 1M
php_value max_input_time
php_value post_max_size 8M extra
`))
	if err != nil {
		t.Fatal(err)
	}
	got := HtaccessFolderPHPLines(f, "blog/wp-admin/.htaccess", "/blog/wp-admin/")
	want := []FolderPHPLine{
		{Path: "/blog/wp-admin/", File: "blog/wp-admin/.htaccess", Line: 1, Directive: "php_value", Name: "memory_limit", Value: "64M"},
		{Path: "/blog/wp-admin/", File: "blog/wp-admin/.htaccess", Line: 3, Directive: "php_flag", Name: "display_errors", Value: "on", Modules: []string{"mod_php.c"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lines\n%+v\nwant\n%+v", got, want)
	}
	if got := HtaccessFolderPHPLines(f, ".htaccess", "/"); got != nil {
		t.Errorf("the site root's file: %+v", got)
	}
	broken, err := Parse([]byte("php_value memory_limit 64M\n<IfModule mod_php.c>\n"))
	if err != nil || len(broken.Problems) == 0 {
		t.Fatalf("%v %+v", err, broken)
	}
	if got := HtaccessFolderPHPLines(broken, "sub/.htaccess", "/sub/"); got != nil {
		t.Errorf("a file Apache cannot read: %+v", got)
	}
}

// A folder's php_value and php_flag lines, at the top of its .htaccess or
// in <IfModule> sections Apache reads, are the folder's: the site stays
// Native, and ConvertSite gathers them for the move to judge, each with
// the modules around it. A line in another section, and a php_admin line
// Apache answers with an error, still refuse the site, which then gives
// no folder lines.
func TestConvertSiteGathersFolderLines(t *testing.T) {
	got := ConvertSite(siteOf(map[string]string{
		".htaccess":               "php_value memory_limit 256M\n",
		"blog/wp-admin/.htaccess": "php_value memory_limit 64M\n<IfModule mod_php.c>\n  <IfModule mod_php7.c>\n    php_flag display_errors on\n  </IfModule>\n</IfModule>\nOptions -Indexes\n",
	}))
	want := []FolderPHPLine{
		{Path: "/blog/wp-admin/", File: "blog/wp-admin/.htaccess", Line: 1, Directive: "php_value", Name: "memory_limit", Value: "64M"},
		{Path: "/blog/wp-admin/", File: "blog/wp-admin/.htaccess", Line: 4, Directive: "php_flag", Name: "display_errors", Value: "on", Modules: []string{"mod_php.c", "mod_php7.c"}},
	}
	if !got.Native || len(got.PHPSettings) != 1 || got.PHPSettings[0].Value != "256M" || len(got.PHPFolders) != 0 || !reflect.DeepEqual(got.FolderLines, want) {
		t.Fatalf("%+v\nwant folder lines %+v", got, want)
	}
	// Beside the folder's access rules the line is the folder's too, and
	// the rules convert.
	got = ConvertSite(siteOf(map[string]string{"private/.htaccess": "Require all denied\nphp_value memory_limit 64M\n"}))
	if !got.Native || len(got.Rules) != 1 || len(got.FolderLines) != 1 || got.FolderLines[0].Line != 2 {
		t.Fatalf("beside access rules: %+v", got)
	}
	for name, text := range map[string]string{
		"<Files>":               "<Files upload.php>\nphp_value upload_max_filesize 64M\n</Files>\n",
		"<If>":                  "<If \"%{HTTP_HOST} == 'example.com'\">\nphp_value memory_limit 64M\n</If>\n",
		"<IfModule !mod_php.c>": "<IfModule !mod_php.c>\nphp_value memory_limit 64M\n</IfModule>\n",
		"<IfModule LiteSpeed>":  "<IfModule LiteSpeed>\nphp_value memory_limit 64M\n</IfModule>\n",
		"php_admin_value":       "php_admin_value memory_limit 64M\n",
		"one word":              "php_value memory_limit\n",
	} {
		got := ConvertSite(siteOf(map[string]string{"blog/.htaccess": text, "shop/.htaccess": "php_value memory_limit 64M\n"}))
		if got.Native || len(got.FolderLines) != 0 || len(got.Refused) != 1 || got.Refused[0].File != "blog/.htaccess" || got.Refused[0].Cause != CauseNotConverted {
			t.Fatalf("%s: %+v", name, got)
		}
		checkReasonShape(t, name, got.Refused[0].Reason)
	}
}

// A move that carries none of a site's folder lines for one reason names
// each .htaccess once, with its folder, its first line and how many more
// it holds, in the order the lines come, and counts the files past the
// bound.
func TestFolderPHPFileNotes(t *testing.T) {
	lines := []FolderPHPLine{
		accessLine("/blog/", 2, "php_value", "memory_limit", "64M"),
		accessLine("/shop/", 1, "php_flag", "display_errors", "on"),
		accessLine("/blog/", 3, "php_value", "max_input_vars", "3000"),
		accessLine("/blog/", 5, "php_value", "upload_max_filesize", "8M"),
	}
	got := FolderPHPFileNotes(lines, "PHP-FPM read no .htaccess file, so they did nothing there.")
	want := []FolderPHPNote{
		{File: "blog/.htaccess", Line: 2, Text: "The PHP settings in the .htaccess of the folder /blog/ (blog/.htaccess line 2, and 2 more lines) are not carried: PHP-FPM read no .htaccess file, so they did nothing there."},
		{File: "shop/.htaccess", Line: 1, Text: "The PHP settings in the .htaccess of the folder /shop/ (shop/.htaccess line 1) are not carried: PHP-FPM read no .htaccess file, so they did nothing there."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("notes\n%s\nwant\n%s", noteText(got), noteText(want))
	}
	if got := FolderPHPFileNotes(nil, "why"); got != nil {
		t.Errorf("no lines: %+v", got)
	}
	var many []FolderPHPLine
	for i := range maxFolderFileNotes + 4 {
		many = append(many, accessLine(fmt.Sprintf("/f%02d/", i), 1, "php_value", "memory_limit", "64M"))
	}
	got = FolderPHPFileNotes(many, "why")
	if len(got) != maxFolderFileNotes+1 || got[maxFolderFileNotes-1].File != "f15/.htaccess" || got[maxFolderFileNotes].File != "" || !strings.HasPrefix(got[maxFolderFileNotes].Text, "4 more folders' .htaccess files") {
		t.Fatalf("%s", noteText(got))
	}
}

// A folder's .htaccess line that made mod_php run a file before or after
// every script of the folder is a warning a person checks before cutover,
// as a <Directory> section's is; "none" names no file.
func TestFolderPHPSettingsPrependFromAFoldersHtaccess(t *testing.T) {
	got := FolderPHPSettings([]FolderPHPLine{
		accessLine("/blog/", 1, "php_value", "auto_prepend_file", "/home/u/public_html/blog/wordfence-waf.php"),
		accessLine("/blog/", 2, "php_value", "Auto_Append_File", "none"),
		accessLine("/blog/", 3, "php_value", "memory_limit", "64M"),
	}, nil, nil)
	if len(got.Warnings) != 1 || len(got.Notes) != 0 || len(got.Folders) != 1 || len(got.Folders[0].Settings) != 1 || got.Folders[0].Settings[0].Name != "memory_limit" {
		t.Fatalf("%+v", got)
	}
	if w := got.Warnings[0]; w.File != "blog/.htaccess" || w.Line != 1 || w.Directive != "auto_prepend_file" || !strings.HasPrefix(w.Reason, "the folder's .htaccess on the old server set it for the folder /blog/ for mod_php, which made PHP run a file before every script") {
		t.Errorf("%+v", w)
	}
}
