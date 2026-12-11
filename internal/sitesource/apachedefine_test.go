package sitesource

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Apache's Define variables (apacheDefines). The cases follow what Apache
// 2.4.58 read from a configuration of its own (apache2 -S, and the live
// run with mod_php 8.3.6 at integration): a variable is put in as Apache
// reads the line, from the Define lines it read before it, in the order
// it read them.

// The reasons and endings the notes below give.
const (
	envTailText  = ", so Apache took the value from its environment, or kept the text as written where that has none, and Sifruno does not read Apache's environment (Debian's apache2ctl fills it from /etc/apache2/envvars)"
	neverDefined = "no Define line Apache read before the line gives it a value" + envTailText
	againNote    = " It is not carried; if the site needs the setting, set it again in the website's PHP settings."
	rootNotKnown = ", and the website does not move. Name the folder in full in the DocumentRoot line, or set the variable with a Define line before it, on the old server, then try again."
	handlerCheck = "check which PHP ran the website, and its PHP settings, before cutover."
)

// varNote is a note's sentence on a variable whose value is not known.
func varNote(name, why string) string {
	return "Apache puts in the value of ${" + name + "} as it reads the line, and Sifruno does not know that value: " + why
}

// firstPassVar is varNote for a virtual host read alone (ParseApacheLoaded).
func firstPassVar(name string) string {
	return varNote(name, "Sifruno did not read Apache's configuration in the order Apache reads it (httpd -t -D DUMP_INCLUDES), so which Define lines Apache read before the line is not known")
}

// ap_resolve_env, word by word: one pass, "$" without "{" kept, "${"
// without "}" kept, a name up to the first "}".
func TestResolveWordsAsApacheDoes(t *testing.T) {
	values := map[string]string{"A": "x", "B": "${C", "C": "never put in", "E": ""}
	lookup := func(name string) (string, string) {
		if v, ok := values[name]; ok {
			return v, ""
		}
		return "", "not known"
	}
	for _, tc := range []struct {
		name  string
		words []string
		// args are the words as Apache read them; unknown, by word, the
		// variable not known ("" for a word read whole).
		args    []string
		unknown []string
	}{
		{"no variable", []string{"DocumentRoot", "/var/www/$x"}, []string{"DocumentRoot", "/var/www/$x"}, nil},
		{"one variable", []string{"DocumentRoot", "${A}"}, []string{"DocumentRoot", "x"}, nil},
		{"in a word", []string{"DocumentRoot", "/var/${A}/${A}"}, []string{"DocumentRoot", "/var/x/x"}, nil},
		{"$ before ${ is kept", []string{"X", "$${A}"}, []string{"X", "$x"}, nil},
		{"${ without } is kept", []string{"X", "${A", "y"}, []string{"X", "${A", "y"}, nil},
		{"a value is not read again", []string{"X", "${B}}"}, []string{"X", "${C}"}, nil},
		{"the name runs to the first }", []string{"X", "${A}}"}, []string{"X", "x}"}, nil},
		{"a name Apache reads past the word", []string{"X", "${A", "b}", "c"}, []string{"X", "${A", "b}", "c"}, []string{"", "A …", "A …", "A …"}},
		{"a name with a quote", []string{"X", `${A"}`}, []string{"X", `${A"}`}, []string{"", `A"`}},
		{"a value that leaves the word empty", []string{"X", "${E}", "a${E}"}, []string{"X", "${E}", "a"}, []string{"", "E", ""}},
		{"not known", []string{"X", "${A}", "${Z}/${A}"}, []string{"X", "x", "${Z}/${A}"}, []string{"", "", "Z"}},
	} {
		l := resolveWords(tc.words, lookup)
		var unknown []string
		for _, u := range l.unknown {
			name := ""
			if u != nil {
				name = u.name
			}
			unknown = append(unknown, name)
		}
		if tc.unknown == nil {
			tc.unknown = make([]string, len(tc.words))
		}
		if !slices.Equal(l.args, tc.args) || !slices.Equal(unknown, tc.unknown) || !slices.Equal(l.written, tc.words) {
			t.Errorf("%s: %q unknown %q; want %q unknown %q", tc.name, l.args, unknown, tc.args, tc.unknown)
		}
	}
}

// definedRoot reads a Debian server whose apache2.conf has the lines
// before, the Include line for the sites and the lines after, with the
// files given read before the blog's virtual host, whose DocumentRoot is
// root, and gives the blog's site after Inherit.
func definedRoot(t *testing.T, before, after []string, files []confFile, mods, root string) ApacheSite {
	t.Helper()
	top := strings.Join(slices.Concat(before, []string{"IncludeOptional sites-enabled/*.conf"}, after), "\n") + "\n"
	vhost := "<VirtualHost *:80>\nServerName blog.example.test\nDocumentRoot " + root + "\n</VirtualHost>\n"
	return handled(t, debianConf, top, append(slices.Clone(files), confFile{len(before) + 1, debianBlog, vhost}), mods, debianBlog)
}

// Which value of a variable a DocumentRoot line gets: the one the Define
// lines Apache read before it gave, as Apache 2.4.58 read each of these.
func TestDefineReadOrder(t *testing.T) {
	at := func(line int) string { return debianConf + " line " + strconv.Itoa(line) }
	mods := loaded("mpm_prefork_module")
	for _, tc := range []struct {
		name          string
		before, after []string
		files         []confFile
		mods          string
		root          string
		// want is the site's folder; "" when its variable is not known,
		// for why, the variable being variable.
		want, variable, why string
	}{
		{name: "a Define before the line", before: []string{"Define SITE /var/www/blog"}, root: "${SITE}/public", want: "/var/www/blog/public"},
		{name: "a Define after the line", after: []string{"Define SITE /var/www/blog"}, root: "${SITE}", variable: "SITE", why: neverDefined},
		{name: "the name's case does not count", before: []string{"Define Site /var/www/blog"}, root: "${SITE}", want: "/var/www/blog"},
		{name: "a second Define", before: []string{"Define SITE /var/www/old", "Define SITE /var/www/blog"}, root: "${SITE}", want: "/var/www/blog"},
		{name: "a Define without a value keeps the value", before: []string{"Define SITE /var/www/blog", "Define SITE"}, root: "${SITE}", want: "/var/www/blog"},
		{name: "a Define without a value gives none", before: []string{"Define SITE"}, root: "${SITE}", variable: "SITE",
			why: "Define SITE (" + at(1) + ") names it without a value, which gives it none" + envTailText},
		// Apache passes an empty second word as none (TAKE12 in invoke_cmd,
		// server/config.c): 2.4.58 printed Define EMPTY "" as "Define: EMPTY".
		{name: "a Define with an empty value keeps the value", before: []string{"Define SITE /var/www/blog", `Define SITE ""`}, root: "${SITE}", want: "/var/www/blog"},
		{name: "a Define with an empty value gives none", before: []string{`Define SITE ""`}, root: "${SITE}", variable: "SITE",
			why: `Define SITE "" (` + at(1) + ") names it without a value, which gives it none" + envTailText},
		{name: "UnDefine", before: []string{"Define SITE /var/www/blog", "UnDefine site"}, root: "${SITE}", variable: "SITE",
			why: "UnDefine site (" + at(2) + ") took it away before the line" + envTailText},
		{name: "a Define after UnDefine", before: []string{"Define SITE /var/www/old", "UnDefine SITE", "Define SITE /var/www/blog"}, root: "${SITE}", want: "/var/www/blog"},
		{name: "a variable in a Define's value", before: []string{"Define BASE /var/www", "Define SITE ${BASE}/blog"}, root: "${SITE}", want: "/var/www/blog"},
		// Apache puts BASE in as it reads the Define line, before BASE has
		// a value: ${BASE} is kept as written, or taken from Apache's
		// environment.
		{name: "a variable defined after the Define that takes it in", before: []string{"Define SITE ${BASE}/blog", "Define BASE /var/www"}, root: "${SITE}", variable: "SITE",
			why: "its value, from Define SITE ${BASE}/blog (" + at(1) + "), takes in ${BASE}, which Sifruno did not know there"},
		{name: "a variable only Apache's environment may hold", root: "${APACHE_DOCUMENT_ROOT}", variable: "APACHE_DOCUMENT_ROOT", why: neverDefined},
		{name: "a value with a space", before: []string{`Define SITE "/var/www/my blog"`}, root: "${SITE}", variable: "SITE",
			why: "its value, from Define SITE /var/www/my blog (" + at(1) + "), holds a space, a quote, or a backslash Apache may read as an escape, and Apache splits the line into words only after it puts the value in"},
		{name: "a value with two backslashes", before: []string{`Define SITE /var/www/blog\\x`}, root: "${SITE}", variable: "SITE",
			why: "its value, from Define SITE /var/www/blog\\\\x (" + at(1) + "), holds a space, a quote, or a backslash Apache may read as an escape, and Apache splits the line into words only after it puts the value in"},
		{name: "a $ before the variable", before: []string{"Define SITE var/www/blog"}, root: "/$${SITE}", want: "/$var/www/blog"},

		// Sections: a Define runs where it stands, and is global, unless
		// Apache skips the section it stands in.
		{name: "a Define in a <Directory>", before: []string{"<Directory /srv>", "Define SITE /var/www/blog", "</Directory>"}, root: "${SITE}", want: "/var/www/blog"},
		{name: "a Define in another virtual host", before: []string{"<VirtualHost *:81>", "ServerName other.example.test", "Define SITE /var/www/blog", "</VirtualHost>"}, root: "${SITE}", want: "/var/www/blog"},
		{name: "a Define in an <IfModule> Apache skips", mods: mods, before: []string{"Define SITE /var/www/blog", "<IfModule rewrite_module>", "Define SITE /var/www/other", "UnDefine SITE", "</IfModule>"}, root: "${SITE}", want: "/var/www/blog"},
		{name: "a Define in an <IfModule> Apache reads", mods: mods, before: []string{"Define SITE /var/www/other", "<IfModule so_module>", "Define SITE /var/www/blog", "</IfModule>"}, root: "${SITE}", want: "/var/www/blog"},
		{name: "a Define in a section Sifruno does not decide", before: []string{"Define SITE /var/www/blog", "<IfDefine STAGING>", "Define SITE /var/www/staging", "</IfDefine>"}, root: "${SITE}", variable: "SITE",
			why: "Define SITE /var/www/staging (" + at(3) + ") stands inside <IfDefine STAGING> (" + at(2) + "), whose condition Sifruno does not decide, so whether Apache read it is not known"},
		{name: "the same value in a section Sifruno does not decide", before: []string{"Define SITE /var/www/blog", "<IfModule rewrite_module>", "Define SITE /var/www/blog", "</IfModule>"}, root: "${SITE}", want: "/var/www/blog"},
		{name: "UnDefine in a section Sifruno does not decide", before: []string{"Define SITE /var/www/blog", "<IfVersion >= 2.4>", "UnDefine SITE", "</IfVersion>"}, root: "${SITE}", variable: "SITE",
			why: "UnDefine SITE (" + at(3) + ") stands inside <IfVersion >= 2.4> (" + at(2) + "), whose condition Sifruno does not decide, so whether Apache read it is not known"},
		{name: "a <Macro>'s lines", before: []string{"Define SITE /var/www/blog", "<Macro Site $name>", "Define SITE /var/www/$name", "</Macro>"}, root: "${SITE}", want: "/var/www/blog"},
		{name: "a macro's Use", before: []string{"Define SITE /var/www/blog", "<Macro Site $name>", "Define SITE /var/www/$name", "</Macro>", "Use Site other"}, root: "${SITE}", variable: "SITE",
			why: "Use Site other (" + at(5) + ") reads the lines of a macro (mod_macro), which Sifruno does not follow. A Define or UnDefine line among them may have set the variable or taken it away"},
		{name: "a file Sifruno did not read", before: []string{"Define SITE /var/www/blog", "Include /opt/site/defines.conf"}, files: []confFile{{2, "/opt/site/defines.conf", "Define SITE /var/www/other\n"}}, root: "${SITE}", variable: "SITE",
			why: "Apache read /opt/site/defines.conf before the line, and Sifruno did not read it: it is outside the folders Sifruno reads Apache's configuration from (/etc/httpd, /etc/apache2, /usr/local/apache/conf and DirectAdmin's users' folders). A Define or UnDefine line there may have set the variable or taken it away"},
		{name: "a Define after a file Sifruno did not read", before: []string{"Include /opt/site/defines.conf", "Define SITE /var/www/blog"}, files: []confFile{{1, "/opt/site/defines.conf", ""}}, root: "${SITE}", want: "/var/www/blog"},
		{name: "a name Apache refuses", before: []string{"Define SITE /var/www/blog", "Define SITE:x /var/www/other"}, root: "${SITE}", want: "/var/www/blog"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := definedRoot(t, tc.before, tc.after, tc.files, tc.mods, tc.root)
			notes := items(s.Notes)
			if tc.want != "" {
				if s.Root != tc.want || len(s.Notes) != 0 {
					t.Errorf("root %q, want %q; notes:\n%s", s.Root, tc.want, notes)
				}
				return
			}
			want := debianBlog + " line 3: DocumentRoot " + tc.root + ": " + varNote(tc.variable, tc.why) + ". So the website's folder is not known" + rootNotKnown
			if s.Root != tc.root || len(s.Notes) != 1 || notes != want || s.Notes[0].Part != "file" {
				t.Errorf("root %q, want %q as written; notes:\n%s\nwant:\n%s", s.Root, tc.root, notes, want)
			}
		})
	}
}

// A virtual host's own lines read with the variables Apache put in them:
// its names, its folder, its PHP lines and the <Directory> sections around
// them; those with a variable not known stay as written, with notes.
func TestDefineInAVirtualHost(t *testing.T) {
	defines := confFile{3, "/etc/apache2/conf-enabled/defines.conf", "Define DOM blog.example.test\nDefine SITES /var/www\nDefine MEM 256M\n"}
	vhost := strings.Join([]string{
		"<VirtualHost *:80>",
		"ServerName ${DOM}",
		"ServerAlias www.${DOM} ${NOPE}.example.test",
		"DocumentRoot ${SITES}/blog/public",
		"<Directory ${SITES}/blog>",
		"    php_value memory_limit ${MEM}",
		"    php_value max_execution_time 30",
		"</Directory>",
		"<Directory ${NOPE}>",
		"    php_value upload_max_filesize 64M",
		"</Directory>",
		"php_value post_max_size ${NOPE}",
		"Define LATE 99",
		"php_value max_input_time ${LATE}",
		"</VirtualHost>",
	}, "\n") + "\n"
	s := debianMainPHP(t, false, []confFile{defines}, vhost)
	at := func(line int) string { return debianBlog + " line " + strconv.Itoa(line) }
	if !slices.Equal(s.Names, []string{"blog.example.test", "www.blog.example.test"}) || s.Root != "/var/www/blog/public" {
		t.Errorf("names %q root %q", s.Names, s.Root)
	}
	if got := settingsAt(s.PHPValue); !s.PHPValue.ModPHP || got != at(6)+" memory_limit=256M\n"+at(7)+" max_execution_time=30\n"+at(14)+" max_input_time=99" {
		t.Errorf("mod_php %v settings:\n%s", s.PHPValue.ModPHP, got)
	}
	nope := varNote("NOPE", neverDefined)
	want := []string{
		at(3) + ": ServerAlias ${NOPE}.example.test: " + nope + ". So the name is not known, and it is not added here.",
		at(10) + ": php_value upload_max_filesize: it is inside <Directory ${NOPE}> (" + at(9) + "). " + nope + ". So whether the line applied to the website is not known." + againNote,
		at(12) + ": php_value post_max_size: " + nope + "." + againNote,
	}
	if notes := items(s.Notes); notes != strings.Join(want, "\n") || len(s.Refused) != 0 {
		t.Errorf("notes:\n%s\nwant:\n%s\nrefused: %s", notes, strings.Join(want, "\n"), items(s.Refused))
	}

	// Read alone, before Inherit, no variable is known: the name is not
	// added, the folder not known, and the PHP lines not carried.
	sites, err := ParseApacheLoaded(debianBlog, []byte(vhost), ApacheModules{})
	if err != nil || len(sites) != 1 {
		t.Fatal(err, sites)
	}
	first := sites[0]
	if len(first.Names) != 0 || first.Root != "${SITES}/blog/public" || len(first.PHPValue.Settings) != 0 || !first.PHPValue.ModPHP || !strings.Contains(items(first.Notes), at(2)+": ServerName ${DOM}: "+firstPassVar("DOM")+". So the name is not known, and it is not added here.") {
		t.Errorf("first: names %q root %q settings %q notes:\n%s", first.Names, first.Root, phpSettingsText(first.PHPValue), items(first.Notes))
	}
}

// A handler line of a virtual host, and a <FilesMatch> around one, read
// with the variables Apache put in: the PHP-FPM socket a variable names is
// the site's handler; one not known stays as written, with notes.
func TestDefineInAHandlerLine(t *testing.T) {
	defines := confFile{3, "/etc/apache2/conf-enabled/defines.conf", "Define SOCK /run/php/php8.3-fpm.sock\nDefine PHPFILES \\.php$\n"}
	mods := loaded("mpm_event_module", "proxy_module", "proxy_fcgi_module")
	read := func(lines ...string) ApacheSite {
		t.Helper()
		files := debianFiles([]string{"mpm_event", "proxy", "proxy_fcgi"}, false, false, blogVhost(lines...))
		files = append(files[:len(files)-1:len(files)-1], defines, files[len(files)-1])
		return handled(t, debianConf, debianTop, files, mods, debianBlog)
	}
	s := read("<FilesMatch ${PHPFILES}>", `    SetHandler "proxy:unix:${SOCK}|fcgi://localhost"`, "</FilesMatch>", "php_value memory_limit 256M")
	if s.PHPHandler != debianSock || s.PHPSource != "php8.3-fpm" || s.PHPValue.ModPHP {
		t.Errorf("handler %q source %q mod_php %v", s.PHPHandler, s.PHPSource, s.PHPValue.ModPHP)
	}
	if notes := items(s.Notes); strings.Contains(notes, "${") {
		t.Errorf("notes:\n%s", notes)
	}

	s = read("<FilesMatch ${PHPS}>", `    SetHandler "proxy:unix:${NOSOCK}|fcgi://localhost"`, "</FilesMatch>")
	at := func(line int) string { return debianBlog + " line " + strconv.Itoa(line) }
	notes := items(s.Notes)
	for _, want := range []string{
		at(5) + `: SetHandler proxy:unix:${NOSOCK}|fcgi://localhost: ` + varNote("NOSOCK", neverDefined) + ". Sifruno reads the line as written, so which handler it names, and for which files, is not known: " + handlerCheck,
		at(4) + ": <FilesMatch ${PHPS}>: " + varNote("PHPS", neverDefined) + ". Sifruno takes it for a section that may name some of the website's PHP files and not others: " + handlerCheck,
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}
}

// The main server's lines read with the variables Apache put in: a
// <Directory> section for the document root's folder carries its PHP
// lines to the site, and the main server's handler for PHP files names
// the socket; a variable not known leaves a note.
func TestDefineInTheMainServer(t *testing.T) {
	const settingsFile = "/etc/apache2/conf-enabled/php-settings.conf"
	defines := confFile{3, "/etc/apache2/conf-enabled/defines.conf", "Define SITES /var/www\n"}
	settings := confFile{3, settingsFile, strings.Join([]string{
		"<Directory ${SITES}/blog>",
		"    php_value max_input_vars 3333",
		"</Directory>",
		"<Directory ${NOPE}>",
		"    php_value max_input_time 77",
		"</Directory>",
		"php_value default_socket_timeout ${NOPE}",
	}, "\n") + "\n"}
	s := debianMainPHP(t, false, []confFile{defines, settings}, blogVhost(blogPHPLine))
	at := func(line int) string { return settingsFile + " line " + strconv.Itoa(line) }
	if got := settingsAt(s.PHPValue); got != at(2)+" max_input_vars=3333\n"+debianBlog+" line 4 memory_limit=256M" {
		t.Errorf("settings:\n%s", got)
	}
	nope := varNote("NOPE", neverDefined)
	notes := items(s.Notes)
	for _, want := range []string{
		at(5) + ": php_value max_input_time 77: Apache's main server sets this in <Directory ${NOPE}> (" + at(4) + "). " + nope + ". So whether the line applied to the website is not known." + againNote,
		at(7) + ": php_value default_socket_timeout ${NOPE}: Apache's main server sets this with ${NOPE} in the line. " + nope + "." + againNote,
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}

	// The main server's handler for PHP files, from a socket a variable
	// names.
	fpm := confFile{3, debianFPM, "Define SOCK /run/php/php8.3-fpm.sock\n<FilesMatch \".+\\.php$\">\n    SetHandler \"proxy:unix:${SOCK}|fcgi://localhost\"\n</FilesMatch>\n"}
	files := debianFiles([]string{"mpm_event", "proxy", "proxy_fcgi"}, false, false, blogVhost(blogPHPLine))
	files = append(files[:len(files)-1:len(files)-1], fpm, files[len(files)-1])
	s = handled(t, debianConf, debianTop, files, loaded("mpm_event_module", "proxy_module", "proxy_fcgi_module"), debianBlog)
	if s.PHPHandler != debianSock || s.PHPSource != "php8.3-fpm" || s.PHPValue.ModPHP {
		t.Errorf("handler %q source %q mod_php %v notes:\n%s", s.PHPHandler, s.PHPSource, s.PHPValue.ModPHP, items(s.Notes))
	}
}
