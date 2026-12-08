package sitesource

import (
	"fmt"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
)

// The PHP lines of Apache's main server (ApacheMain.mainPHP, mergePHP).
// The cases follow the live run of Apache 2.4.58 with mod_php 8.3.6 that
// the change was checked against: the same lines, with /var/www for the
// run's own folder.

// mainPHPConf is a file of the main server's own PHP lines, read before
// the virtual hosts (Debian's conf-enabled).
const (
	mainPHPFile = "/etc/apache2/conf-enabled/php-settings.conf"
	mainPHPConf = `php_value max_input_vars 1111
php_admin_value memory_limit 256M
php_value max_execution_time 11
<Directory /var/www>
    php_value max_execution_time 13
    php_value default_socket_timeout 14
    php_value upload_max_filesize 33M
    php_admin_flag display_errors off
</Directory>
<Directory /var/www/blog/sub>
    php_value post_max_size 44M
</Directory>
<Directory /srv/other>
    php_value max_input_time 77
</Directory>
<IfModule !mod_php.c>
    php_value max_input_time 99
</IfModule>
`
	// zzMainFile is a <Directory> section of the main server for the
	// document root, read after the virtual host.
	zzMainFile = "/etc/apache2/sites-enabled/zz-main.conf"
	zzMainConf = "<Directory /var/www/blog/>\n    php_value max_file_uploads 9\n</Directory>\n"
)

// mainPHPVhost is the blog's virtual host of the live run.
var mainPHPVhost = blogVhost(
	"php_value max_input_vars 2222",
	"php_value memory_limit 512M",
	"php_value default_socket_timeout 22",
	"<Directory /var/www/blog>",
	"    php_flag display_errors on",
	"    php_value max_file_uploads 8",
	"</Directory>",
)

// debianMainPHP reads Debian's server with mod_php alone (and PHP-FPM's
// conf too when fpm), the files of before read before the blog's virtual
// host and those of after after it.
func debianMainPHP(t *testing.T, fpm bool, before []confFile, vhost string, after ...confFile) ApacheSite {
	t.Helper()
	loads := []string{"mpm_prefork", "php8.3"}
	mods := loaded("mpm_prefork_module", "php_module")
	if fpm {
		loads = append(loads, "proxy", "proxy_fcgi")
		mods = loaded("mpm_prefork_module", "php_module", "proxy_module", "proxy_fcgi_module")
	}
	files := debianFiles(loads, true, fpm, vhost)
	files = append(append(append(files[:len(files)-1:len(files)-1], before...), files[len(files)-1]), after...)
	return handled(t, debianConf, debianTop, files, mods, debianBlog)
}

// settingsAt is a site's carried PHP settings, one "FILE line N
// name=value" each, with " locked" for a php_admin one.
func settingsAt(p htaccess.PHPINI) string {
	var out []string
	for _, s := range p.Settings {
		v := fmt.Sprintf("%s line %d %s=%s", s.File, s.Line, s.Name, s.Value)
		if s.Admin {
			v += " locked"
		}
		out = append(out, v)
	}
	return strings.Join(out, "\n")
}

// mod_php lays the virtual host's lines over the main server's, and the
// <Directory> sections that hold the document root over both, the main
// server's and the virtual host's for one folder in that order; a
// php_admin line locks its setting against every later php_value line.
// What the live run printed for each setting:
//
//	max_input_vars '2222'             the virtual host's over the main server's
//	memory_limit '256M', ini_set refused   the main server's php_admin_value
//	max_execution_time '13'           the main server's <Directory /var/www>
//	default_socket_timeout '14'       the same section, over the virtual host's
//	upload_max_filesize '33M'
//	post_max_size '8M'                <Directory .../blog/sub> held at /sub only
//	max_file_uploads '8'              the virtual host's section, read before
//	max_input_time '60'               neither /srv/other nor <IfModule !mod_php.c>
//	display_errors '0', ini_set refused    php_admin_flag off over php_flag on
func TestMainServerPHPLinesUnderTheVirtualHosts(t *testing.T) {
	s := debianMainPHP(t, false, []confFile{{3, mainPHPFile, mainPHPConf}}, mainPHPVhost, confFile{4, zzMainFile, zzMainConf})
	at := func(file, text, s string) string { return lineOf(t, file, text, s) }
	conf := func(s string) string { return at(mainPHPFile, mainPHPConf, s) }
	vhost := func(s string) string { return at(debianBlog, mainPHPVhost, s) }
	if !s.PHPValue.ModPHP || s.ModPHP == "" || len(s.Refused) != 0 {
		t.Fatalf("mod_php %q %v refused %v", s.ModPHP, s.PHPValue.ModPHP, s.Refused)
	}
	want := strings.Join([]string{
		conf("memory_limit 256M") + " memory_limit=256M locked",
		conf("max_execution_time 13") + " max_execution_time=13",
		conf("default_socket_timeout 14") + " default_socket_timeout=14",
		conf("upload_max_filesize") + " upload_max_filesize=33M",
		conf("display_errors off") + " display_errors=off locked",
		vhost("max_input_vars 2222") + " max_input_vars=2222",
		vhost("max_file_uploads 8") + " max_file_uploads=8",
	}, "\n")
	if got := settingsAt(s.PHPValue); got != want {
		t.Errorf("settings\n%s\nwant\n%s", got, want)
	}
	dir := "<Directory /var/www> (" + conf("<Directory /var/www>") + ")"
	vhostNote := func(where, name, why string) string {
		return where + ": The PHP setting " + name + " in the website's virtual host is not carried: " + why + "."
	}
	mainNote := func(where, name, why string) string {
		return where + ": The PHP setting " + name + " in Apache's main server configuration is not carried: " + why + "."
	}
	want = strings.Join([]string{
		vhostNote(vhost("memory_limit 512M"), "memory_limit", "Apache's main server locks it with a php_admin line ("+conf("memory_limit 256M")+"), which a php_value line of the virtual host cannot change, so the line did nothing there"),
		vhostNote(vhost("default_socket_timeout 22"), "default_socket_timeout", "Apache's main server sets it again at "+conf("default_socket_timeout 14")+", in "+dir+", and Apache applies a <Directory> section that holds the document root over the lines outside every section, wherever it stands"),
		vhostNote(vhost("display_errors on"), "display_errors", "Apache's main server locks it with a php_admin line ("+conf("display_errors off")+"), which a php_flag line in the virtual host's <Directory> section cannot change, so the line did nothing there"),
		conf("post_max_size") + ": php_value post_max_size 44M: Apache's main server sets this in <Directory /var/www/blog/sub> (" + conf("<Directory /var/www/blog/sub>") + "), a folder of the website, so on the old server it applied there only, and this server sets PHP options for the whole site. It is not carried.",
		mainNote(conf("max_input_vars 1111"), "max_input_vars", "the virtual host sets it again ("+strings.Replace(vhost("max_input_vars 2222"), debianBlog+" ", "", 1)+"), and Apache lays a virtual host's own lines over the main server's"),
		mainNote(conf("max_execution_time 11"), "max_execution_time", "Apache's main server sets it again at "+conf("max_execution_time 13")+", in "+dir+", and Apache applies a <Directory> section that holds the document root over the lines outside every section, wherever it stands"),
		mainNote(at(zzMainFile, zzMainConf, "max_file_uploads 9"), "max_file_uploads", "the virtual host sets it again at "+strings.Replace(vhost("max_file_uploads 8"), debianBlog+" ", "", 1)+", in <Directory /var/www/blog> ("+strings.Replace(vhost("<Directory /var/www/blog>"), debianBlog+" ", "", 1)+"), and Apache applies the <Directory> sections for one folder in the order it read them, the main server's before the virtual host's"),
	}, "\n")
	if got := items(s.Notes); got != want {
		t.Errorf("notes\n%s\nwant\n%s", got, want)
	}

	// The plan's site keeps the settings, each with its own file and line.
	site := ServerSites(nil, []ApacheSite{s}, nil)[0]
	if settingsAt(site.PHPValue) != settingsAt(s.PHPValue) || !site.PHPValue.ModPHP {
		t.Errorf("site settings\n%s", settingsAt(site.PHPValue))
	}
}

// A <Directory> of the main server holds for a site whose document root
// is its folder or below it; one for a folder below the document root is
// a note, and one for another folder, wildcard or not, nothing.
func TestMainServerPHPDirectoryForTheDocumentRoot(t *testing.T) {
	for _, tc := range []struct {
		name, dir string
		// carried says the line carries; note that the site has a note
		// on it.
		carried, note bool
	}{
		{"above", "/var/www", true, false},
		{"above, root", "/", true, false},
		{"equal", "/var/www/blog", true, false},
		{"equal, trailing slash", "/var/www/blog/", true, false},
		{"below", "/var/www/blog/wp-admin", false, true},
		{"another folder", "/var/www/blog2", false, false},
		{"another folder elsewhere", "/srv/www", false, false},
		{"wildcard elsewhere", "/home/*/public_html", false, false},
		{"wildcard above", "/var/*/blog", false, true},
		{"regular expression", "~ ^/var/www", false, true},
	} {
		conf := "<Directory " + tc.dir + ">\n    php_value upload_max_filesize 33M\n</Directory>\n"
		s := debianMainPHP(t, false, []confFile{{3, mainPHPFile, conf}}, blogVhost(blogPHPLine))
		carried := strings.Contains(phpSettingsOf(s.PHPValue), "upload_max_filesize=33M")
		note := strings.Contains(items(s.Notes), "upload_max_filesize")
		if carried != tc.carried || note != tc.note || phpSettingsOf(s.PHPValue) == "" {
			t.Errorf("%s: settings %q notes\n%s", tc.name, phpSettingsOf(s.PHPValue), items(s.Notes))
		}
	}
}

// Debian's mods-enabled/php8.3.conf turns PHP off in users' folders
// inside <IfModule mod_userdir.c>, which Sifruno does not decide: a site
// below /home/*/public_html gets a note, and any other site nothing. The
// main server's lines in other sections, or in a condition Sifruno does
// not decide, are notes too.
func TestMainServerPHPLinesThatMayHold(t *testing.T) {
	userdir := lineOf(t, debianMod, debianModPHPConf, "php_admin_flag engine Off")
	engineOff := userdir + ": php_admin_flag engine Off: Apache's main server sets this inside <IfModule mod_userdir.c> (" + lineOf(t, debianMod, debianModPHPConf, "<IfModule mod_userdir.c>") + "), which Apache reads only when that module is loaded (or, with !, is not), and Sifruno cannot tell that module from the old server's list of loaded modules (httpd -M), so whether the line applied is not known. It is not carried; if the site needs the setting, set it again in the website's PHP settings."
	home := "<VirtualHost *:80>\nServerName blog.example.test\nDocumentRoot /home/alice/public_html\n" + blogPHPLine + "\n</VirtualHost>\n"
	s := debianMainPHP(t, false, nil, home)
	if got := items(s.Notes); got != engineOff || phpSettingsOf(s.PHPValue) != "memory_limit=256M" || len(s.Refused) != 0 {
		t.Errorf("home: settings %q notes\n%s\nwant\n%s", phpSettingsOf(s.PHPValue), got, engineOff)
	}
	if s = debianMainPHP(t, false, nil, blogVhost(blogPHPLine)); len(s.Notes) != 0 {
		t.Errorf("/var/www/blog: notes\n%s", items(s.Notes))
	}

	const other = "<IfDefine WITH_PHP>\nphp_value precision 10\n</IfDefine>\n<Files wp-login.php>\nphp_value precision 11\n</Files>\n<Location /admin>\nphp_value precision 12\n</Location>\n<Directory /var/www>\n<Files x.php>\nphp_value precision 13\n</Files>\n</Directory>\n<DirectoryMatch ^/var/www>\nphp_value precision 14\n</DirectoryMatch>\n"
	s = debianMainPHP(t, false, []confFile{{3, mainPHPFile, other}}, blogVhost(blogPHPLine))
	at := func(s string) string { return lineOf(t, mainPHPFile, other, s) }
	again := " It is not carried; if the site needs the setting, set it again in the website's PHP settings."
	only := ", which applies to the files or requests it names only, so on the old server the line applied there only, and this server sets PHP options for the whole site. It is not carried."
	note := func(value, in string) string {
		return at("precision "+value) + ": php_value precision " + value + ": Apache's main server sets this " + in
	}
	// Four notes at most, and how many more (the <DirectoryMatch>).
	want := strings.Join([]string{
		note("10", "inside <IfDefine WITH_PHP> ("+at("<IfDefine")+"), which Apache reads only when its condition holds, and whether it held on the old server is not known."+again),
		note("11", "in <Files wp-login.php> ("+at("<Files wp-login")+")"+only),
		note("12", "in <Location /admin> ("+at("<Location")+")"+only),
		note("13", "in <Files x.php> ("+at("<Files x.php")+")"+only),
		debianBlog + " line 1: 1 more PHP lines of Apache's main server may apply to part of the website, or under a condition Sifruno does not decide, as the notes above say; none of them is carried.",
	}, "\n")
	if got := items(s.Notes); got != want || phpSettingsOf(s.PHPValue) != "memory_limit=256M" {
		t.Errorf("settings %q notes\n%s\nwant\n%s", phpSettingsOf(s.PHPValue), got, want)
	}
	// The <DirectoryMatch> alone.
	s = debianMainPHP(t, false, []confFile{{3, mainPHPFile, "<DirectoryMatch ^/var/www>\nphp_value precision 14\n</DirectoryMatch>\n"}}, blogVhost(blogPHPLine))
	if want := mainPHPFile + " line 2: php_value precision 14: Apache's main server sets this in <DirectoryMatch ^/var/www> (" + mainPHPFile + " line 1), which names folders with a wildcard or a regular expression, and Sifruno does not match those against the website's folder, so whether the line applied to the website is not known." + again; items(s.Notes) != want {
		t.Errorf("DirectoryMatch: notes\n%s\nwant\n%s", items(s.Notes), want)
	}
}

// RHEL's php.conf sets PHP's session and WSDL cache folders inside
// <IfModule mod_php.c>, which holds when the list of loaded modules names
// php_module: they name the old server's own folders, so they are named,
// not carried. A php_admin line of the main server locks the virtual
// host's php_value. With PHP-FPM (mod_php not loaded) the section did not
// hold, and the site has nothing of it.
func TestMainServerPHPLinesOnRHEL(t *testing.T) {
	const admin = "/etc/httpd/conf.d/zz-admin.conf"
	const adminConf = "php_admin_value memory_limit 128M\nphp_value upload_max_filesize 33M\n"
	files := func(mpm string) []confFile {
		return []confFile{
			{1, "/etc/httpd/conf.modules.d/00-mpm.conf", "LoadModule " + mpm + " modules/mod_" + strings.TrimSuffix(mpm, "_module") + ".so\n"},
			{1, "/etc/httpd/conf.modules.d/00-proxy.conf", "LoadModule proxy_module modules/mod_proxy.so\nLoadModule proxy_fcgi_module modules/mod_proxy_fcgi.so\n"},
			{1, "/etc/httpd/conf.modules.d/20-php.conf", rhelModPHPLoad},
			{2, rhelBlog, blogVhost(blogPHPLine)},
			{2, rhelPHP, rhelPHPConf},
			{2, admin, adminConf},
		}
	}
	s := handled(t, "/etc/httpd/conf/httpd.conf", rhelTop, files("mpm_prefork_module"), loaded("mpm_prefork_module", "proxy_module", "proxy_fcgi_module", "php_module"), rhelBlog)
	want := strings.Join([]string{
		admin + " line 1 memory_limit=128M locked",
		admin + " line 2 upload_max_filesize=33M",
	}, "\n")
	if got := settingsAt(s.PHPValue); got != want || !s.PHPValue.ModPHP {
		t.Errorf("mod_php: settings\n%s\nwant\n%s", got, want)
	}
	want = strings.Join([]string{
		rhelBlog + " line 4: The PHP setting memory_limit in the website's virtual host is not carried: Apache's main server locks it with a php_admin line (" + admin + " line 1), which a php_value line of the virtual host cannot change, so the line did nothing there.",
		lineOf(t, rhelPHP, rhelPHPConf, "session.save_handler") + ": Apache's main server on the old server told PHP where the old server keeps its error log, sessions, caches or temporary files (session.save_handler, session.save_path, soap.wsdl_cache_dir); this server's PHP keeps the website's in folders of its own.",
	}, "\n")
	if got := items(s.Notes); got != want {
		t.Errorf("mod_php: notes\n%s\nwant\n%s", got, want)
	}

	s = handled(t, "/etc/httpd/conf/httpd.conf", rhelTop, files("mpm_event_module"), loaded("mpm_event_module", "proxy_module", "proxy_fcgi_module"), rhelBlog)
	fpm := "Apache's main server sets PHP lines for the website (" + admin + " line 1 and 1 more), which only mod_php reads, and the website's PHP ran in PHP-FPM, so they did nothing for it and are not carried."
	if got := items(s.Notes); s.PHPValue.ModPHP || len(s.PHPValue.Settings) != 0 || strings.Count(got, "\n") != 1 || !strings.HasSuffix(got, admin+" line 1: "+fpm) {
		t.Errorf("PHP-FPM: settings %q notes\n%s", phpSettingsOf(s.PHPValue), got)
	}
}

// A site whose PHP ran in PHP-FPM, by the main server's handler or its
// own, gets one note on the main server's PHP lines and nothing of them.
func TestMainServerPHPLinesDidNothingForPHPFPM(t *testing.T) {
	fpm := mainPHPFile + " line 1: Apache's main server sets PHP lines for the website (" + mainPHPFile + " line 1 and 6 more), which only mod_php reads, and the website's PHP ran in PHP-FPM, so they did nothing for it and are not carried."
	own := blogVhost(blogPHPLine, `<FilesMatch \.php$>`, `    SetHandler "proxy:unix:/run/php/php8.2-fpm.sock|fcgi://localhost"`, "</FilesMatch>")
	for name, vhost := range map[string]string{"the main server's PHP-FPM": blogVhost(blogPHPLine), "its own PHP-FPM": own} {
		s := debianMainPHP(t, true, []confFile{{3, mainPHPFile, mainPHPConf}}, vhost)
		notes := items(s.Notes)
		if s.PHPHandler == "" || s.PHPValue.ModPHP || len(s.PHPValue.Settings) != 0 || strings.Count(notes, "\n") != 1 || !strings.HasSuffix(notes, "\n"+fpm) || strings.Contains(notes, "is not carried:") {
			t.Errorf("%s: handler %q settings %q notes\n%s", name, s.PHPHandler, phpSettingsOf(s.PHPValue), notes)
		}
	}
}

// AddType application/x-httpd-php .php hands PHP files to mod_php where
// no AddHandler or SetHandler holds for them, in the main server or the
// virtual host; an AddHandler for .php goes over it wherever each stands.
// The live run: the main server's AddType alone and the virtual host's
// alone each ran PHP (max_input_vars '3333' and '4444'), neither served
// the file as text, and AddHandler application/x-httpd-php-source .php
// before AddType application/x-httpd-php .php showed the source.
func TestMainServerAddTypeForPHP(t *testing.T) {
	const php = "/etc/apache2/conf-enabled/php.conf"
	read := func(conf string, vhost ...string) ApacheSite {
		t.Helper()
		files := debianFiles([]string{"mpm_prefork", "php8.3"}, false, false, blogVhost(vhost...))
		files = append(files[:len(files)-1:len(files)-1], confFile{3, php, conf}, files[len(files)-1])
		return handled(t, debianConf, debianTop, files, loaded("mpm_prefork_module", "php_module"), debianBlog)
	}
	const addType = "AddType application/x-httpd-php .php"

	// The main server's AddType alone: mod_php, with its PHP lines.
	s := read(addType+"\nphp_value max_input_vars 1111\nphp_value upload_max_filesize 33M\nphp_admin_value auto_prepend_file /var/www/waf.php\n", "php_value max_input_vars 3333")
	if s.ModPHP != php+" line 1" || !s.PHPValue.ModPHP || phpSettingsOf(s.PHPValue) != "upload_max_filesize=33M, max_input_vars=3333" || len(s.Refused) != 0 {
		t.Errorf("main AddType: mod_php %q %v settings %q refused %v", s.ModPHP, s.PHPValue.ModPHP, phpSettingsOf(s.PHPValue), s.Refused)
	}
	// A file PHP ran before every script is a warning, which says whose
	// line it was.
	if w := s.PHPValue.Warnings; len(w) != 1 || w[0].File != php || w[0].Line != 4 || !strings.HasPrefix(w[0].Reason, "the old server's Apache main server configuration set it for mod_php, which made PHP run a file before every script") {
		t.Errorf("main AddType: warnings %+v", w)
	}

	// The virtual host's AddType is not refused, and with no handler of
	// the main server its PHP is judged from the virtual host alone.
	s = read("php_value upload_max_filesize 33M\n", addType, "php_value max_input_vars 4444")
	if s.ModPHP != "" || !s.PHPValue.ModPHP || phpSettingsOf(s.PHPValue) != "upload_max_filesize=33M, max_input_vars=4444" || len(s.Refused) != 0 || len(s.Notes) != 0 {
		t.Errorf("virtual host AddType: mod_php %q %v settings %q refused %v notes\n%s", s.ModPHP, s.PHPValue.ModPHP, phpSettingsOf(s.PHPValue), s.Refused, items(s.Notes))
	}
	if sites, err := ParseApache(debianBlog, []byte(blogVhost("AddType text/html .php"))); err != nil || len(sites[0].Refused) != 1 {
		t.Errorf("AddType text/html: %v %+v", err, sites)
	}

	// An AddHandler of the main server goes over the AddType before or
	// after it, and over the virtual host's.
	for name, conf := range map[string]string{
		"AddHandler first": "AddHandler application/x-httpd-php-source .php\n" + addType + "\n",
		"AddHandler last":  addType + "\nAddHandler application/x-httpd-php-source .php\n",
	} {
		s = read(conf, addType, blogPHPLine)
		at := lineOf(t, php, conf, "AddHandler")
		want := debianBlog + " line 4: " + addType + ": Apache's main server hands PHP files to application/x-httpd-php-source with AddHandler outside every section (" + at + "), which goes over an AddType line wherever each stands, so this line did not hand the website's PHP files to its handler. Sifruno judges the website's PHP by the main server's line."
		if s.ModPHP != at || items(s.Notes) != want {
			t.Errorf("%s: mod_php %q notes\n%s\nwant\n%s", name, s.ModPHP, items(s.Notes), want)
		}
	}

	// An AddType in a section may have handed some PHP files to mod_php:
	// the site keeps what its virtual host shows, with a note.
	s = read("<Directory /var/www>\n"+addType+"\n</Directory>\n", blogPHPLine)
	want := php + " line 2: " + addType + ": Apache's main server sets this in <Directory /var/www> (" + php + " line 1), which applies to some files or requests only, so which handler ran the website's PHP files is not known." + handlerAdvice
	if s.ModPHP != "" || items(s.Notes) != want {
		t.Errorf("in a section: mod_php %q notes\n%s\nwant\n%s", s.ModPHP, items(s.Notes), want)
	}
}
