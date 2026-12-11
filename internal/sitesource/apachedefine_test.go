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

// printed is httpd -S's answer for the blog's Debian server, as Apache
// 2.4.58 prints it with its error output (ApacheVhostsCommand): a warning
// for each name of warned (AH00111), then the dump, whose Define lines are
// the names Apache's command line gives (cli), DUMP_VHOSTS and
// DUMP_RUN_CFG, then defines, each without "Define: ".
func printed(cli, defines []string, warned ...string) string {
	var b strings.Builder
	for _, name := range warned {
		b.WriteString("[Fri Dec 11 22:41:29.239036 2026] [core:warn] [pid 24521:tid 140564220323712] AH00111: Config variable ${" + name + "} is not defined\n")
	}
	b.WriteString("VirtualHost configuration:\n*:80                   blog.example.test (" + debianBlog + ":1)\n" +
		"ServerRoot: \"/etc/apache2\"\nMain DocumentRoot: \"/var/www/html\"\nMain ErrorLog: \"/var/log/apache2/error.log\"\n" +
		"Mutex default: dir=\"/var/run/apache2/\" mechanism=default \nPidFile: \"/var/run/apache2/apache2.pid\"\n")
	for _, d := range slices.Concat(cli, []string{"DUMP_VHOSTS", "DUMP_RUN_CFG"}, defines) {
		b.WriteString("Define: " + d + "\n")
	}
	b.WriteString("User: name=\"www-data\" id=33\nGroup: name=\"www-data\" id=33\n")
	return b.String()
}

// tabled reads a Debian server as definedRoot does, with Apache's table of
// Define variables from httpd -S's answer out: apache2.conf has the lines
// before, the Include line for the sites and the lines after, and each
// file given stands in the list at the line of apache2.conf its at says,
// before or after the blog's virtual host, whose DocumentRoot is root.
func tabled(t *testing.T, before, after []string, files []confFile, mods, out, root string) ApacheSite {
	t.Helper()
	top := strings.Join(slices.Concat(before, []string{"IncludeOptional sites-enabled/*.conf"}, after), "\n") + "\n"
	vhost := "<VirtualHost *:80>\nServerName blog.example.test\nDocumentRoot " + root + "\n</VirtualHost>\n"
	all := append(slices.Clone(files), confFile{len(before) + 1, debianBlog, vhost})
	slices.SortStableFunc(all, func(a, b confFile) int { return a.at - b.at })
	list := "Included configuration files:\n  (*) " + debianConf + "\n"
	texts := map[string]string{debianConf: top}
	for _, f := range all {
		list += "    (" + strconv.Itoa(f.at) + ") " + f.file + "\n"
		texts[f.file] = f.text
	}
	inc, err := ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	loadedMods := ParseApacheModules([]byte(mods))
	m, err := ParseApacheMainDefined(inc, answerFor(inc, texts), loadedMods, ParseApacheDefineTable([]byte(out)))
	if err != nil {
		t.Fatal(err)
	}
	sites, err := ParseApacheLoaded(debianBlog, []byte(vhost), loadedMods)
	if err != nil || len(sites) != 1 {
		t.Fatalf("sites %+v %v", sites, err)
	}
	m.Inherit(sites)
	return sites[0]
}

// The reasons the notes below give for a value of httpd -S's table.
const (
	outsideText = "it is outside the folders Sifruno reads Apache's configuration from (/etc/httpd, /etc/apache2, /usr/local/apache/conf and DirectAdmin's users' folders)"
	sRunText    = "httpd -S runs Apache with -D names of its own (DUMP_VHOSTS and DUMP_RUN_CFG, and on RHEL without the OPTIONS and -DFOREGROUND its systemd unit adds)"
	escapesText = "its value holds a space, a quote, or a backslash Apache may read as an escape, and Apache splits the line into words only after it puts the value in"
)

// unreadBefore is the walk's reason for a variable after a file Sifruno did
// not read; unreadAfter says what that file was, for a line before it.
func unreadBefore(file string) string {
	return "Apache read " + file + " before the line, and Sifruno did not read it: " + outsideText + ". A Define or UnDefine line there may have set the variable or taken it away"
}

func unreadAfter(file string) string {
	return "Apache read " + file + ", and Sifruno did not read it (" + outsideText + ")"
}

// tablePrints is the start of a note on a value of the table not taken,
// after the walk's own reason (why).
func tablePrints(why, line string) string {
	return why + ". httpd -S prints Define: " + line + " from the Define variables Apache holds once it has read its whole configuration, but "
}

// Apache's table of Define variables, as httpd -S prints it, gives a
// variable the walk does not know its value where that is certainly the
// value Apache put in at the line, and a note says what the table holds
// and why it is not taken elsewhere.
func TestDefineTable(t *testing.T) {
	const (
		defines = "/opt/site/defines.conf"
		late    = "/opt/site/late.conf"
		inc     = "Include " + defines
		blog    = "SITE=/var/www/blog"
	)
	at := func(line int) string { return debianConf + " line " + strconv.Itoa(line) }
	first := []confFile{{1, defines, "Define SITE /var/www/blog\n"}}
	table := func(defines ...string) string { return printed(nil, defines) }
	for _, tc := range []struct {
		name          string
		before, after []string
		files         []confFile
		mods          string
		out           string
		root          string
		// want is the site's folder; "" when its variable is not known,
		// for why, the variable being variable.
		want, variable, why string
	}{
		// Taken: nothing Apache read at or after the line changes it.
		{name: "a value from a file Sifruno did not read", before: []string{inc}, files: first, out: table(blog), root: "${SITE}/public", want: "/var/www/blog/public"},
		{name: "the name's case does not count", before: []string{inc}, files: first, out: table("Site=/var/www/blog"), root: "${SITE}", want: "/var/www/blog"},
		{name: "a value that holds =", before: []string{inc}, files: first, out: table("SITE=/var/www/a=b"), root: "${SITE}", want: "/var/www/a=b"},
		{name: "a lone backslash Apache keeps", before: []string{inc}, files: first, out: table(`SITE=/var/www/a\b`), root: "${SITE}", want: `/var/www/a\b`},
		{name: "a Define Sifruno read before a file it did not read", before: []string{"Define SITE /var/www/old", inc}, files: []confFile{{2, defines, ""}}, out: table(blog), root: "${SITE}", want: "/var/www/blog"},
		{name: "a Define in a section httpd -S decides as Apache does", before: []string{"<IfModule rewrite_module>", "Define SITE /var/www/blog", "</IfModule>"}, out: table(blog), root: "${SITE}", want: "/var/www/blog"},
		{name: "a value from the table in a Define line", before: []string{inc, "Define SITE ${BASE}/blog"}, files: first, out: table("BASE=/var/www", blog), root: "${SITE}", want: "/var/www/blog"},
		{name: "a Use before the line", before: []string{"Use Site blog"}, out: table(blog), root: "${SITE}", want: "/var/www/blog"},

		// Today's notes: no table, or none for the name.
		{name: "no Define lines", before: []string{inc}, files: first, out: strings.ReplaceAll(table(blog), "Define: ", "Defined "), root: "${SITE}", variable: "SITE", why: unreadBefore(defines)},
		{name: "no Define: DUMP_RUN_CFG", before: []string{inc}, files: first, out: strings.ReplaceAll(table(blog), "DUMP_RUN_CFG", "DUMP_RUN"), root: "${SITE}", variable: "SITE", why: unreadBefore(defines)},
		{name: "a name the table does not hold", before: []string{inc}, files: first, out: table("OTHER=/var/www/blog"), root: "${SITE}", variable: "SITE", why: unreadBefore(defines)},

		// After the line.
		{name: "a file Sifruno did not read after the line", before: []string{inc}, after: []string{"Include " + late}, files: []confFile{{1, defines, ""}, {3, late, ""}}, out: table(blog), root: "${SITE}", variable: "SITE",
			why: tablePrints(unreadBefore(defines), blog) + "Apache may have changed it after it put it in here: " + unreadAfter(late)},
		{name: "a Define Sifruno read after the line", before: []string{inc}, after: []string{"Define SITE /var/www/blog"}, files: first, out: table(blog), root: "${SITE}", variable: "SITE",
			why: tablePrints(unreadBefore(defines), blog) + "Sifruno read Define SITE /var/www/blog (" + at(3) + "), which sets it or takes it away, and Apache ran it after it put the value in here"},
		{name: "an UnDefine Sifruno read after the line", before: []string{inc}, after: []string{"UnDefine SITE", "Define SITE /var/www/blog"}, files: first, out: table(blog), root: "${SITE}", variable: "SITE",
			why: tablePrints(unreadBefore(defines), blog) + "Sifruno read Define SITE /var/www/blog (" + at(4) + "), which sets it or takes it away, and Apache ran it after it put the value in here"},
		{name: "a Use after the line", before: []string{inc}, after: []string{"Use Site blog"}, files: first, out: table(blog), root: "${SITE}", variable: "SITE",
			why: tablePrints(unreadBefore(defines), blog) + "Apache may have changed it after it put it in here: Use Site blog (" + at(3) + ") reads the lines of a macro (mod_macro), which Sifruno does not follow"},
		{name: "no value at the line", after: []string{"Include " + late}, files: []confFile{{2, late, ""}}, out: table(blog), root: "${SITE}", variable: "SITE",
			why: tablePrints(neverDefined, blog) + "it had no value at this line, so a line Apache read after it set that value"},
		{name: "taken away before the line", before: []string{"UnDefine SITE"}, after: []string{"Define SITE /var/www/blog"}, out: table(blog), root: "${SITE}", variable: "SITE",
			why: tablePrints("UnDefine SITE ("+at(1)+") took it away before the line"+envTailText, blog) + "it had no value at this line, so a line Apache read after it set that value"},

		// What httpd -S may have read otherwise than the running Apache.
		{name: "a Define in an <IfDefine>", before: []string{"<IfDefine SSL>", "Define SITE /var/www/ssl", "</IfDefine>", inc}, files: []confFile{{4, defines, ""}}, out: table(blog), root: "${SITE}", variable: "SITE",
			why: tablePrints(unreadBefore(defines), blog) + "Sifruno read Define SITE /var/www/ssl (" + at(2) + ") inside <IfDefine SSL> (" + at(1) + "), and " + sRunText + ", so whether that line ran as it did in the running Apache is not known"},
		{name: "a file Sifruno did not read in an <IfDefine>", before: []string{"<IfDefine SSL>", inc, "</IfDefine>"}, files: []confFile{{2, defines, ""}}, out: table(blog), root: "${SITE}", variable: "SITE",
			why: tablePrints(unreadBefore(defines), blog) + sRunText + ", so it may not have read what the running Apache read: " + unreadAfter(defines) + ", inside <IfDefine SSL> (" + at(1) + ")"},
		{name: "a Define that takes in a variable Sifruno did not know", before: []string{"Define SITE ${HOME}/blog", inc}, files: []confFile{{2, defines, ""}}, out: table("SITE=/root/blog"), root: "${SITE}", variable: "SITE",
			why: tablePrints(unreadBefore(defines), "SITE=/root/blog") + "Sifruno read Define SITE ${HOME}/blog (" + at(1) + "), whose value takes in ${HOME}, which Sifruno did not know there and which may come from Apache's environment, and httpd -S does not run with the running Apache's environment"},

		// What the table does not say for certain.
		{name: "a name Apache's command line gives", before: []string{inc}, files: first, out: printed([]string{blog}, nil), root: "${SITE}", variable: "SITE",
			why: tablePrints(unreadBefore(defines), blog) + "it stands among the names Apache's command line gives, before Define: DUMP_RUN_CFG, where -D NAME=VALUE names a variable that holds = and has no value"},
		{name: "Apache warned it had no value", before: []string{inc}, files: first, out: printed(nil, []string{blog}, "SITE"), root: "${SITE}", variable: "SITE",
			why: tablePrints(unreadBefore(defines), blog) + "Apache warned, as it read its configuration, that it had no value for ${SITE} at a line (AH00111): either a line took it in before a Define line gave it a value, or the line httpd -S prints is a name that holds = and has no value, and Sifruno cannot tell which"},
		{name: "two values", before: []string{inc}, files: first, out: table(blog, "SITE=/var/www/x"), root: "${SITE}", variable: "SITE",
			why: tablePrints(unreadBefore(defines), blog) + "httpd -S prints Define: SITE=/var/www/x for it too, and a name that holds = prints as if it were a name and a value"},
		{name: "a name that holds = Sifruno read", before: []string{"Define SITE=/var/www/x", inc}, files: []confFile{{2, defines, ""}}, out: table("SITE=/var/www/x"), root: "${SITE}", variable: "SITE",
			why: tablePrints(unreadBefore(defines), "SITE=/var/www/x") + "Sifruno read Define SITE=/var/www/x (" + at(1) + "), whose name holds =, and httpd -S prints such a name as if it were a name and a value"},

		// Values as Apache prints them.
		{name: "a value with a space", before: []string{inc}, files: first, out: table("SITE=/var/www/my blog"), root: "${SITE}", variable: "SITE", why: tablePrints(unreadBefore(defines), "SITE=/var/www/my blog") + escapesText},
		{name: "a value with a quote", before: []string{inc}, files: first, out: table(`SITE=/var/www/a"b`), root: "${SITE}", variable: "SITE", why: tablePrints(unreadBefore(defines), `SITE=/var/www/a"b`) + escapesText},
		{name: "a value with two backslashes", before: []string{inc}, files: first, out: table(`SITE=/var/www/a\\b`), root: "${SITE}", variable: "SITE", why: tablePrints(unreadBefore(defines), `SITE=/var/www/a\\b`) + escapesText},
		{name: "a value that ends in a backslash", before: []string{inc}, files: first, out: table(`SITE=/var/www/a\`), root: "${SITE}", variable: "SITE", why: tablePrints(unreadBefore(defines), `SITE=/var/www/a\`) + escapesText},
		{name: "a value that keeps a variable", before: []string{inc}, files: first, out: table("SITE=${BASE}/blog"), root: "${SITE}", variable: "SITE",
			why: tablePrints(unreadBefore(defines), "SITE=${BASE}/blog") + "its value keeps a variable as written, as Apache does where it had no value for that variable when httpd -S ran, and the running Apache may have had one"},

		// A name without a value.
		{name: "no value in the table", before: []string{inc}, files: first, out: table("SITE"), root: "${SITE}", variable: "SITE",
			why: "httpd -S names it without a value (Define: SITE) once Apache has read its whole configuration, and no line Apache read at or after this one changes that: it had none here either" + envTailText},
		{name: "no value in the table, and a file after the line", before: []string{inc}, after: []string{"Include " + late}, files: []confFile{{1, defines, ""}, {3, late, ""}}, out: table("SITE"), root: "${SITE}", variable: "SITE",
			why: unreadBefore(defines) + ". httpd -S names it without a value (Define: SITE) once Apache has read its whole configuration, but Apache may have changed it after it put it in here: " + unreadAfter(late)},
		{name: "no value in the table, and none at the line", before: []string{"Define SITE"}, out: table("SITE"), root: "${SITE}", variable: "SITE",
			why: "Define SITE (" + at(1) + ") names it without a value, which gives it none" + envTailText},

		// A value the table gives that makes the walk read the files
		// otherwise (here an <IfModule> it now takes for skipped, around a
		// file Apache listed) keeps the first reading.
		{name: "a value that changes what the walk reads", mods: loaded("mpm_prefork_module"), before: []string{inc, "<IfModule ${MOD}>", "Include conf-enabled/x.conf", "</IfModule>"},
			files: []confFile{{1, defines, ""}, {3, "/etc/apache2/conf-enabled/x.conf", ""}}, out: table("MOD=rewrite_module", blog), root: "${SITE}", variable: "SITE", why: unreadBefore(defines)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := tabled(t, tc.before, tc.after, tc.files, tc.mods, tc.out, tc.root)
			notes := items(s.Notes)
			if tc.want != "" {
				if s.Root != tc.want || len(s.Notes) != 0 {
					t.Errorf("root %q, want %q; notes:\n%s", s.Root, tc.want, notes)
				}
				return
			}
			want := debianBlog + " line 3: DocumentRoot " + tc.root + ": " + varNote(tc.variable, tc.why) + ". So the website's folder is not known" + rootNotKnown
			if s.Root != tc.root || len(s.Notes) != 1 || notes != want {
				t.Errorf("root %q, want %q as written; notes:\n%s\nwant:\n%s", s.Root, tc.root, notes, want)
			}
		})
	}
}

// httpd -S's Define lines as Apache 2.4.58 printed them, run as
// "apache2 -D CLIBARE -D CLIVAL=fromcli -S" from a configuration of its own
// (the live run at integration): what the table says for each name.
func TestParseApacheDefineTable(t *testing.T) {
	out := strings.Join([]string{
		"[Fri Dec 11 22:36:50.508994 2026] [core:warn] [pid 9456:tid 140152964392832] AH00111: Config variable ${USEDBEFORE} is not defined",
		"[Fri Dec 11 22:36:50.509074 2026] [core:warn] [pid 9456:tid 140152964392832] AH00111: Config variable ${NOTSET} is not defined",
		"[Fri Dec 11 22:36:50.509082 2026] [core:warn] [pid 9456:tid 140152964392832] AH00111: Config variable ${CLIVAL} is not defined",
		"[Fri Dec 11 22:36:50.509083 2026] [core:warn] [pid 9456:tid 140152964392832] AH00111: Config variable ${CLIBARE} is not defined",
		"[Fri Dec 11 22:36:50.509084 2026] [core:warn] [pid 9456:tid 140152964392832] AH00111: Config variable ${BARE} is not defined",
		"AH00112: Warning: DocumentRoot [/srv/www] does not exist",
		"VirtualHost configuration:",
		"127.0.0.1:4330         /srv/www/blog.example.test (/srv/e1/main.conf:27)",
		`ServerRoot: "/srv/e1"`,
		`Main DocumentRoot: "/var/www/html"`,
		"Define: CLIBARE",
		"Define: CLIVAL=fromcli",
		"Define: DUMP_VHOSTS",
		"Define: DUMP_RUN_CFG",
		"Define: PLAIN=/srv/www/blog",
		"Define: BARE",
		"Define: SPACED=/srv/www/my blog",
		`Define: QUOTED=a"b`,
		`Define: BACKS=a\b`,
		`Define: TAILBS=a\`,
		"Define: EQ=a=b",
		"Define: NAMEEQ=x",
		"Define: EMPTY",
		"Define: KEEPS=${NOTSET}/x",
		"Define: Mixed=two",
		"Define: MIXED=two",
		"Define: USEDBEFORE=late",
		`User: name="#-1" id=4294967295`,
	}, "\n") + "\n"
	got := ParseApacheDefineTable([]byte(out))
	type entry struct {
		value, bare string
		valued      bool
		doubt       string
	}
	cli := "it stands among the names Apache's command line gives, before Define: DUMP_RUN_CFG, where -D NAME=VALUE names a variable that holds = and has no value"
	warned := func(name string) string {
		return "Apache warned, as it read its configuration, that it had no value for ${" + name + "} at a line (AH00111): either a line took it in before a Define line gave it a value, or the line httpd -S prints is a name that holds = and has no value, and Sifruno cannot tell which"
	}
	for key, want := range map[string]entry{
		"clibare":      {bare: "CLIBARE"},
		"clival":       {value: "fromcli", valued: true, doubt: cli},
		"dump_vhosts":  {bare: "DUMP_VHOSTS"},
		"dump_run_cfg": {bare: "DUMP_RUN_CFG"},
		"plain":        {value: "/srv/www/blog", valued: true},
		"bare":         {bare: "BARE"},
		"spaced":       {value: "/srv/www/my blog", valued: true},
		"quoted":       {value: `a"b`, valued: true},
		"backs":        {value: `a\b`, valued: true},
		"tailbs":       {value: `a\`, valued: true},
		"eq":           {value: "a=b", valued: true},
		"nameeq":       {value: "x", valued: true},
		"empty":        {bare: "EMPTY"},
		"keeps":        {value: "${NOTSET}/x", valued: true},
		"mixed":        {value: "two", valued: true},
		"usedbefore":   {value: "late", valued: true, doubt: warned("USEDBEFORE")},
	} {
		v, ok := got.vars[key]
		if !ok || (entry{v.value, v.bare, v.valued, v.doubt}) != want {
			t.Errorf("%s: %+v %v, want %+v", key, v, ok, want)
		}
	}
	if len(got.vars) != 16 {
		t.Errorf("%d names: %+v", len(got.vars), got.vars)
	}
	// NAMEEQ came from Define NAMEEQ=x, a name that holds "=": Apache warned
	// for ${NAMEEQ} in the live run with a ServerAlias, which this answer
	// leaves out; with the warning the value is not taken.
	if v := ParseApacheDefineTable([]byte(out + "AH00111: Config variable ${NAMEEQ} is not defined\n")).vars["nameeq"]; v.doubt != warned("NAMEEQ") {
		t.Errorf("nameeq: %+v", v)
	}
	for _, none := range []string{"", "VirtualHost configuration:\n", strings.ReplaceAll(out, "DUMP_RUN_CFG", "DUMP_RUN")} {
		if got := ParseApacheDefineTable([]byte(none)); got.vars != nil {
			t.Errorf("%q: %+v", none, got.vars)
		}
	}
}
