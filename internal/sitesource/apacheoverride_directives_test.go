package sitesource

import (
	"cmp"
	"strconv"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
)

// rulesMods is the list of loaded modules of the servers these tests read:
// every module whose directives htaccessDirectives names but mod_expires,
// so an ExpiresActive line is one Apache does not know.
var rulesMods = loaded("mpm_prefork_module", "php_module", "rewrite_module", "headers_module", "alias_module", "mime_module", "dir_module", "autoindex_module", "setenvif_module", "authn_core_module", "authn_file_module", "authz_core_module", "authz_host_module", "access_compat_module", "deflate_module", "auth_basic_module", "env_module", "filter_module")

// rulesSite is the blog site of a RHEL server with RHEL's AllowOverride
// None for / and /var/www (overrideTop), whose virtual host holds lines
// from line 4, and whose Apache lists mods ("" for a list not read), read
// as a move does.
func rulesSite(t *testing.T, mods string, lines ...string) ServerSite {
	t.Helper()
	return rulesSiteTop(t, overrideTop(), mods, lines...)
}

// rulesSiteTop is rulesSite for a server whose httpd.conf is top.
func rulesSiteTop(t *testing.T, top, mods string, lines ...string) ServerSite {
	t.Helper()
	_, a := rhelServer(t, top, rhelModPHPLoad, mods, blogVhost(lines...), true)
	return ServerSites(nil, []ApacheSite{a}, nil)[0]
}

// unsetTop is an httpd.conf with no AllowOverride line.
const unsetTop = "ServerRoot \"/etc/httpd\"\nInclude conf.modules.d/*.conf\nIncludeOptional conf.d/*.conf\n"

// ruleFile is the scan's answer for the .htaccess at path ("sub/.htaccess",
// or ".htaccess" for the document root) holding text.
func ruleFile(path, text string) htaccess.FileResult {
	return htaccess.ClassifyFile(path, "/"+strings.TrimSuffix(path, ".htaccess"), []byte(text))
}

// What the old server's Apache 2.4.58 did with a .htaccess it read whose
// lines AllowOverride did not let it hold, or whose module it did not load,
// judged line by line from the directives' declarations (the live run of
// each case beside the line that says "live"): a line it refused made it
// answer the folder with 500, one Nonfatal made it skip did nothing, and
// the copy applies the file's rules either way, so each is a warning.
func TestRefusedHtaccess(t *testing.T) {
	const blog = "/var/www/blog"
	at := func(n int) string { return " (" + rhelBlog + " line " + strconv.Itoa(n) + ")" }
	for _, tc := range []struct {
		name string
		// top is httpd.conf, "" for overrideTop.
		top   string
		mods  string
		vhost []string
		path  string
		text  string
		// line and directive are the warning's, reason its reason, or a
		// part of it; none when no warning.
		line      int
		directive string
		reason    string
		exact     bool
	}{
		// live: rwauth, 500 "RewriteRule not allowed here".
		{"RewriteRule under AuthConfig", "", rulesMods, []string{dir(blog, "AllowOverride AuthConfig")}, "sub/.htaccess", "RewriteRule ^old$ /new [R=301,L]\n",
			1, "RewriteRule", "the old server's Apache answered the folder /sub/ and those below it with 500 (RewriteRule not allowed there): AllowOverride AuthConfig" + at(5) + " holds there and does not allow RewriteRule (it needs FileInfo). The copy applies the rules Sifruno carries from this file, so that folder will answer here: check it before cutover.", true},
		// live: rwnonfatal, served, AH02295 in the log.
		{"Nonfatal=Override skips it", "", rulesMods, []string{dir(blog, "AllowOverride AuthConfig Nonfatal=Override")}, "sub/.htaccess", "Require all granted\nRewriteRule ^old$ /new [R=301,L]\nHeader set X-Example 1\n",
			2, "RewriteRule", "the old server's Apache skipped RewriteRule at line 2 of this file, and 1 more line, for the folder /sub/: AllowOverride AuthConfig Nonfatal=Override" + at(5) + " holds there and does not allow RewriteRule (it needs FileInfo), and its Nonfatal option made Apache skip such a line, so it did nothing there. The copy applies the rules Sifruno carries from this file to that folder: check it before cutover.", true},
		// live: header, applied.
		{"Header under FileInfo", "", rulesMods, []string{dir(blog, "AllowOverride FileInfo")}, "sub/.htaccess", "Header set X-Example 1\n", 0, "", "", false},
		// live: require, applied.
		{"Require under AuthConfig", "", rulesMods, []string{dir(blog, "AllowOverride AuthConfig")}, "sub/.htaccess", "Require all denied\n", 0, "", "", false},
		// live: options, 500 "Options not allowed here".
		{"Options under FileInfo", "", rulesMods, []string{dir(blog, "AllowOverride FileInfo")}, "sub/.htaccess", "Options -Indexes\n",
			1, "Options", "with 500 (Options not allowed there): AllowOverride FileInfo" + at(5) + " holds there and does not allow Options (it needs Options).", false},
		// live: dirindex, applied.
		{"DirectoryIndex under Indexes", "", rulesMods, []string{dir(blog, "AllowOverride Indexes")}, "sub/.htaccess", "DirectoryIndex page.html\n", 0, "", "", false},
		{"Options under Options, whatever its flags", "", rulesMods, []string{dir(blog, "AllowOverride Options")}, "sub/.htaccess", "Options +MultiViews\n", 0, "", "", false},
		{"no AllowOverride line at all", unsetTop, rulesMods, nil, "sub/.htaccess", "RewriteRule ^a$ /b\n",
			1, "RewriteRule", "with 500 (RewriteRule not allowed there): no AllowOverride line holds for the folder, and without one Apache 2.4 lets a .htaccess hold no directive.", false},
		// live: unknown, 500 "Invalid command 'ExpiresActive'".
		{"a module Apache does not load", "", rulesMods, []string{dir(blog, "AllowOverride All")}, "sub/.htaccess", "ExpiresActive On\n",
			1, "ExpiresActive", "the old server's Apache answered the folder /sub/ and those below it with 500 (Invalid command 'ExpiresActive'): ExpiresActive belongs to mod_expires (expires_module), which its list of loaded modules (httpd -M) does not name, and AllowOverride All" + at(5) + " holds there, without Nonfatal=Unknown. The copy applies the rules Sifruno carries from this file, so that folder will answer here: check it before cutover.", true},
		// live: unknownnf, served, AH02296 in the log.
		{"Nonfatal=Unknown skips it", "", rulesMods, []string{dir(blog, "AllowOverride All Nonfatal=Unknown")}, "sub/.htaccess", "ExpiresActive On\n",
			1, "ExpiresActive", "the old server's Apache skipped ExpiresActive at line 1 of this file for the folder /sub/: ExpiresActive belongs to mod_expires (expires_module), which its list of loaded modules (httpd -M) does not name, and AllowOverride All Nonfatal=Unknown" + at(5) + " holds there, whose Nonfatal option made Apache skip a line it does not know, so it did nothing there. The copy applies the rules Sifruno carries from this file to that folder: check it before cutover.", true},
		{"Nonfatal=Override does not skip a line Apache does not know", "", rulesMods, []string{dir(blog, "AllowOverride All Nonfatal=Override")}, "sub/.htaccess", "ExpiresActive On\n",
			1, "ExpiresActive", "with 500 (Invalid command 'ExpiresActive')", false},
		{"the list of loaded modules not read", "", "", []string{dir(blog, "AllowOverride All")}, "sub/.htaccess", "ExpiresActive On\n", 0, "", "", false},
		{"the list not read: a core line is judged", "", "", []string{dir(blog, "AllowOverride AuthConfig")}, "sub/.htaccess", "ErrorDocument 404 /missing.html\n",
			1, "ErrorDocument", "AllowOverride AuthConfig" + at(5) + " holds there and does not allow ErrorDocument (it needs FileInfo).", false},
		// live: list, applied; listrw, 500.
		{"AllowOverrideList names the directive", "", rulesMods, []string{dir(blog, "AllowOverride None", "AllowOverrideList Header")}, "sub/.htaccess", "Header set X-Example 1\n", 0, "", "", false},
		{"AllowOverrideList names another one", "", rulesMods, []string{dir(blog, "AllowOverride None", "AllowOverrideList Header")}, "sub/.htaccess", "Header set X-Example 1\nRewriteRule ^a$ /b\n",
			2, "RewriteRule", "AllowOverride None" + at(5) + " holds there and does not allow RewriteRule (it needs FileInfo), nor does AllowOverrideList Header" + at(6) + ".", false},
		{"a section Apache runs as it reads the file goes first", "", rulesMods, []string{dir(blog, "AllowOverride None", "AllowOverrideList RewriteRule")}, "sub/.htaccess", "Header set X-Example 1\n<IfModule mod_rewrite.c>\nRewriteRule ^a$ /b\n</IfModule>\n",
			2, "<IfModule>", "with 500 (<IfModule not allowed there): AllowOverride None" + at(5) + " holds there and does not allow <IfModule (any AllowOverride group would allow it), nor does AllowOverrideList RewriteRule" + at(6) + ".", false},
		{"a line in an <IfModule> is not judged", "", rulesMods, []string{dir(blog, "AllowOverride AuthConfig")}, "sub/.htaccess", "<IfModule mod_rewrite.c>\nRewriteRule ^a$ /b\n</IfModule>\n", 0, "", "", false},
		{"nor one after it", "", rulesMods, []string{dir(blog, "AllowOverride AuthConfig")}, "sub/.htaccess", "<IfModule mod_headers.c>\n</IfModule>\nRewriteRule ^a$ /b\n", 0, "", "", false},
		{"a line before it is", "", rulesMods, []string{dir(blog, "AllowOverride AuthConfig")}, "sub/.htaccess", "RewriteRule ^a$ /b\n<IfModule mod_rewrite.c>\n</IfModule>\n",
			1, "RewriteRule", "(it needs FileInfo)", false},
		{"<Files> holds lines Apache reads with the file", "", rulesMods, []string{dir(blog, "AllowOverride AuthConfig")}, "sub/.htaccess", "<Files page.html>\nHeader set X-Example 1\n</Files>\n",
			2, "Header", "does not allow Header (it needs FileInfo)", false},
		{"<Limit> under FileInfo", "", rulesMods, []string{dir(blog, "AllowOverride FileInfo")}, "sub/.htaccess", "<Limit GET>\nRequire all granted\n</Limit>\n",
			1, "<Limit>", "does not allow <Limit (it needs Limit or AuthConfig)", false},
		{"a section Nonfatal skipped hides what follows", "", rulesMods, []string{dir(blog, "AllowOverride FileInfo Nonfatal=Override")}, "sub/.htaccess", "<Limit GET>\n</Limit>\nExpiresActive On\n",
			1, "<Limit>", "the old server's Apache skipped <Limit> at line 1 of this file for the folder /sub/", false},
		{"Nonfatal and a section Apache runs as it reads the file", "", rulesMods, []string{dir(blog, "AllowOverride Nonfatal=Override", "AllowOverrideList Header")}, "sub/.htaccess", "<IfModule mod_headers.c>\nHeader set X-Example 1\n</IfModule>\n", 0, "", "", false},
		{"<RequireAny> under FileInfo", "", rulesMods, []string{dir(blog, "AllowOverride FileInfo")}, "sub/.htaccess", "<RequireAny>\nRequire all granted\n</RequireAny>\n",
			1, "<RequireAny>", "does not allow <RequireAny (it needs AuthConfig)", false},
		// add_authz_section judges the lines in it by AuthConfig alone,
		// without Nonfatal.
		{"nor a line after a <RequireAll>", "", rulesMods, []string{dir(blog, "AllowOverride AuthConfig Nonfatal=Override")}, "sub/.htaccess", "<RequireAll>\nRequire all granted\nHeader set X-Example 1\n</RequireAll>\n", 0, "", "", false},
		{"no line skipped after one Sifruno cannot judge", "", rulesMods, []string{dir(blog, "AllowOverride AuthConfig Nonfatal=Override")}, "sub/.htaccess", "SSLRequireSSL\nRewriteRule ^a$ /b\n", 0, "", "", false},
		{"nor after an Options line's flags", "", rulesMods, []string{dir(blog, "AllowOverride Options Nonfatal=Override")}, "sub/.htaccess", "Options -Indexes\nRewriteRule ^a$ /b\n", 0, "", "", false},
		{"but a line refused after it", "", rulesMods, []string{dir(blog, "AllowOverride AuthConfig")}, "sub/.htaccess", "SSLRequireSSL\nRewriteRule ^a$ /b\n",
			2, "RewriteRule", "with 500 (RewriteRule not allowed there)", false},
		{"a line Apache allows only in its own files", "", rulesMods, []string{dir(blog, "AllowOverride All")}, "sub/.htaccess", "RewriteMap map txt:/var/www/map.txt\n",
			1, "RewriteMap", "does not allow RewriteMap (Apache allows it only in its own configuration files)", false},
		{"a directive Sifruno has no entry for", "", rulesMods, []string{dir(blog, "AllowOverride FileInfo")}, "sub/.htaccess", "SSLRequireSSL\n", 0, "", "", false},
		{"a file the parse found malformed", "", rulesMods, []string{dir(blog, "AllowOverride AuthConfig")}, "sub/.htaccess", "<Directory /var/www>\nRewriteRule ^a$ /b\n</Directory>\n", 0, "", "", false},
		{"a file Apache never read", "", rulesMods, []string{dir(blog, "AllowOverride None")}, "sub/.htaccess", "RewriteRule ^a$ /b\n", 0, "", "", false},
		{"the document root's .htaccess", "", rulesMods, []string{dir(blog, "AllowOverride AuthConfig")}, ".htaccess", "Header set X-Example 1\n",
			1, "Header", "the old server's Apache answered every request for the website with 500 (Header not allowed there): AllowOverride AuthConfig" + at(5) + " holds there and does not allow Header (it needs FileInfo). The copy applies the rules Sifruno carries from this file, so the website will answer here: check it before cutover.", true},
		{"the first line Apache refused", "", rulesMods, []string{dir(blog, "AllowOverride Limit")}, "sub/.htaccess", "Require all granted\nDeny from 192.0.2.1\nHeader set X-Example 1\n",
			1, "Require", "does not allow Require (it needs AuthConfig)", false},
		{"the case of a directive's name", "", rulesMods, []string{dir(blog, "AllowOverride AuthConfig")}, "sub/.htaccess", "rewriterule ^a$ /b\n",
			1, "rewriterule", "does not allow rewriterule (it needs FileInfo)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			site := rulesSiteTop(t, cmp.Or(tc.top, overrideTop()), tc.mods, tc.vhost...)
			got := RefusedHtaccess(site, []htaccess.FileResult{ruleFile(tc.path, tc.text)}, nil, nil)
			switch {
			case tc.reason == "":
				if len(got) != 0 {
					t.Errorf("warnings %+v, want none", got)
				}
			case len(got) != 1:
				t.Errorf("warnings %+v, want one", got)
			case got[0].File != tc.path || got[0].Line != tc.line || got[0].Directive != tc.directive:
				t.Errorf("warning on %s line %d (%s), want %s line %d (%s)", got[0].File, got[0].Line, got[0].Directive, tc.path, tc.line, tc.directive)
			case tc.exact && got[0].Reason != tc.reason, !tc.exact && !strings.Contains(got[0].Reason, tc.reason):
				t.Errorf("reason\n%s\nwant\n%s", got[0].Reason, tc.reason)
			}
		})
	}
}

// Where Sifruno cannot tell what Apache let a file hold, or a folder's PHP
// lines are warned of already, nothing more is warned of; past the bound
// one more warning counts the rest.
func TestRefusedHtaccessNotJudged(t *testing.T) {
	const blog = "/var/www/blog"
	rw := []htaccess.FileResult{ruleFile("sub/.htaccess", "RewriteRule ^a$ /b\n")}
	authConfig := dir(blog, "AllowOverride AuthConfig")

	// Not Apache, or Apache's configuration outside the virtual host not
	// read.
	if got := RefusedHtaccess(ServerSite{Server: "nginx"}, rw, nil, nil); got != nil {
		t.Errorf("nginx: %+v", got)
	}
	if got := RefusedHtaccess(ServerSite{Server: "openlitespeed"}, rw, nil, nil); got != nil {
		t.Errorf("openlitespeed: %+v", got)
	}
	if got := RefusedHtaccess(folderSite(t, blogVhost(authConfig), rulesMods), rw, nil, nil); len(got) != 0 {
		t.Errorf("main server not read: %+v", got)
	}
	// A condition Sifruno cannot decide around the AllowOverride line.
	if got := RefusedHtaccess(rulesSite(t, rulesMods, "<IfDefine STAGING>", authConfig, "</IfDefine>"), rw, nil, nil); len(got) != 0 {
		t.Errorf("<IfDefine>: %+v", got)
	}
	// Two virtual hosts that give the folder different lines, though both
	// refuse the line.
	a, b := rulesSite(t, rulesMods, authConfig), rulesSite(t, rulesMods, dir(blog, "AllowOverride Limit"))
	both := a
	both.overrides = append(append([]*apacheOverrides{}, a.overrides...), b.overrides...)
	if got := RefusedHtaccess(both, rw, nil, nil); len(got) != 0 {
		t.Errorf("two virtual hosts: %+v", got)
	}
	same := a
	same.overrides = append(append([]*apacheOverrides{}, a.overrides...), a.overrides...)
	if got := RefusedHtaccess(same, rw, nil, nil); len(got) != 1 {
		t.Errorf("two virtual hosts alike: %+v", got)
	}

	// A file whose PHP line HtaccessFolderPHP warns of already.
	site := rulesSite(t, rulesMods, dir(blog, "AllowOverride FileInfo"))
	text := "php_value memory_limit 64M\nOptions -Indexes\n"
	files := []htaccess.FileResult{ruleFile("sub/.htaccess", text)}
	lines := htaccessLines(t, "sub/.htaccess", text)
	if _, _, warnings := HtaccessFolderPHP(site, lines); len(warnings) != 1 {
		t.Fatalf("PHP warnings %+v", warnings)
	}
	if got := RefusedHtaccess(site, files, nil, lines); len(got) != 0 {
		t.Errorf("warned of twice: %+v", got)
	}
	if got := RefusedHtaccess(site, files, nil, nil); len(got) != 1 || got[0].Directive != "Options" {
		t.Errorf("without the PHP lines: %+v", got)
	}
	// The same for the document root's.
	root := []htaccess.FileResult{ruleFile(".htaccess", text)}
	if got := RefusedHtaccess(site, root, rootLines(t, text), nil); len(got) != 0 {
		t.Errorf("root warned of twice: %+v", got)
	}

	// Past the bound, one more counts the rest.
	site = rulesSite(t, rulesMods, authConfig)
	var many []htaccess.FileResult
	for i := range maxFolderBrokenFiles + 2 {
		many = append(many, ruleFile("sub"+strconv.Itoa(i)+"/.htaccess", "RewriteRule ^a$ /b\n"))
	}
	got := RefusedHtaccess(site, many, nil, nil)
	if len(got) != maxFolderBrokenFiles+1 {
		t.Fatalf("bound: %d warnings, want %d", len(got), maxFolderBrokenFiles+1)
	}
	if got[0].File != "sub0/.htaccess" || got[maxFolderBrokenFiles].File != "" || got[maxFolderBrokenFiles].Directive != "AllowOverride" || got[maxFolderBrokenFiles].Reason != "2 more .htaccess files hold lines the old server's Apache did not let them hold, or did not know, so it answered their folders with 500 or skipped those lines, and the copy applies them. Check those folders before cutover." {
		t.Errorf("bound: %d %+v", len(got), got[len(got)-1])
	}
}

// Each entry of the directive table is one AP_INIT declaration of httpd
// 2.4.58 (a few checked here against the source by hand): its name in
// lower case, the AllowOverride groups of its req_override, and the
// module whose list name Apache's list of loaded modules shows.
func TestHtaccessDirectiveTable(t *testing.T) {
	for name, want := range map[string]htaccessDirective{
		"rewriterule":                    {req: orFileInfo, module: "rewrite_module"},
		"rewritemap":                     {req: 0, module: "rewrite_module"},
		"header":                         {req: orFileInfo, module: "headers_module"},
		"redirect":                       {req: orFileInfo, module: "alias_module"},
		"alias":                          {req: 0, module: "alias_module"},
		"addtype":                        {req: orFileInfo, module: "mime_module"},
		"directoryindex":                 {req: orIndexes, module: "dir_module"},
		"expiresactive":                  {req: orIndexes, module: "expires_module"},
		"indexoptions":                   {req: orIndexes, module: "autoindex_module"},
		"fancyindexing":                  {req: orAll, module: "autoindex_module"},
		"setenvif":                       {req: orFileInfo, module: "setenvif_module"},
		"authtype":                       {req: orAuthCfg, module: "authn_core_module"},
		"authuserfile":                   {req: orAuthCfg, module: "authn_file_module"},
		"require":                        {req: orAuthCfg, module: "authz_core_module"},
		"<requireany":                    {req: orAuthCfg, module: "authz_core_module", section: sectionAuthz},
		"order":                          {req: orLimit, module: "access_compat_module"},
		"satisfy":                        {req: orAuthCfg, module: "access_compat_module"},
		"deflatecompressionlevel":        {req: 0, module: "deflate_module"},
		"deflateinflatelimitrequestbody": {req: orAll, module: "deflate_module"},
		"options":                        {req: orOptions},
		"errordocument":                  {req: orFileInfo},
		"adddefaultcharset":              {req: orFileInfo},
		"allowoverride":                  {req: 0},
		"define":                         {req: 0, readTime: true},
		"<files":                         {req: orAll, section: sectionWalked},
		"<limit":                         {req: orLimit | orAuthCfg, section: sectionWalked},
		"<if":                            {req: orAll, section: sectionWalked},
		"<ifmodule":                      {req: orAll, readTime: true, section: sectionCond},
		"<ifdefine":                      {req: orAll, readTime: true, section: sectionCond},
	} {
		if got, ok := htaccessDirectives[name]; !ok || got != want {
			t.Errorf("%s: %+v %v, want %+v", name, got, ok, want)
		}
	}
	for name, d := range htaccessDirectives {
		switch {
		case name != strings.ToLower(name) || strings.ContainsAny(name, " >"):
			t.Errorf("%q: not a lower-case name", name)
		case d.req&^orAll != 0:
			t.Errorf("%s: req %d is not AllowOverride groups", name, d.req)
		case d.module != "" && !strings.HasSuffix(d.module, "_module"):
			t.Errorf("%s: module %q", name, d.module)
		case strings.HasPrefix(name, "<") != (d.section != sectionNone):
			t.Errorf("%s: section %v", name, d.section)
		case d.readTime && d.module != "":
			t.Errorf("%s: a module's line Apache runs as it reads the file", name)
		case phpDirective(name):
			t.Errorf("%s: a PHP line, which HtaccessFolderPHP judges", name)
		}
	}
	// The sections a .htaccess may hold under each group, as core.c and
	// mod_authz_core.c declare them; <RequireNotAll> only with
	// AUTHZ_EXTRA_CONFIGS, which a stock build does not set.
	if _, ok := htaccessDirectives["<requirenotall"]; ok {
		t.Error("<RequireNotAll> is in the table")
	}
}
