package sitesource

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The PHP version of a mod_php site on RHEL, whose modules/libphp.so names
// none, comes from the package that installed that file
// (ModPHPPackagesCommand, ModPHPPackage), or else from the version PHP
// built into it (libversion_test.go); the PHP-FPM guess (modPHPVersion) is
// left for when neither says.

const (
	rhelPHPLoad = "/etc/httpd/conf.modules.d/20-php.conf"
	rhelLib     = "/etc/httpd/modules/libphp.so"
	rhelRealLib = "/usr/lib64/httpd/modules/libphp.so"
	// rhelLoadAt is the line of rhelModPHPLoad that loads mod_php.
	rhelLoadAt = rhelPHPLoad + " line 4"
	// rhelRootTop is httpd.conf as RHEL's has it: ServerRoot "/etc/httpd"
	// (its line 34) before the lines that read conf.modules.d and conf.d.
	rhelRootTop = "ServerRoot \"/etc/httpd\"\n" + rhelTop
)

// rhelPackages is ModPHPPackagesCommand's answer on a RHEL server where
// the package owner ("NAME VERSION") installed libphp.so: the file through
// /etc/httpd/modules, a link to ../../usr/lib64/httpd/modules, then
// itself.
func rhelPackages(owner string) string {
	return "== " + rhelLib + " " + rhelRealLib + "\n" + owner + "\n== " + rhelRealLib + " " + rhelRealLib + "\n" + owner + "\n"
}

// rhelServer reads, as the move does, a RHEL server whose httpd.conf is
// top, whose conf.modules.d loads the prefork process model and mod_php
// with load, and whose conf.d holds the blog's virtual host (vhost) and,
// when handler, php.conf, which hands PHP files to mod_php while it is
// loaded. mods is Apache's list of loaded modules ("" for none). It gives
// the main server and the blog's site after Inherit.
func rhelServer(t *testing.T, top, load, mods, vhost string, handler bool) (*ApacheMain, ApacheSite) {
	t.Helper()
	at := func(prefix string) int {
		for i, l := range strings.Split(top, "\n") {
			if strings.HasPrefix(l, prefix) {
				return i + 1
			}
		}
		t.Fatalf("top has no %q", prefix)
		return 0
	}
	modules, confd := strconv.Itoa(at("Include conf.modules.d/")), strconv.Itoa(at("IncludeOptional conf.d/"))
	main := "/etc/httpd/conf/httpd.conf"
	list := "Included configuration files:\n  (*) " + main + "\n" +
		"    (" + modules + ") /etc/httpd/conf.modules.d/00-mpm.conf\n" +
		"    (" + modules + ") " + rhelPHPLoad + "\n" +
		"    (" + confd + ") " + rhelBlog + "\n"
	texts := map[string]string{main: top, "/etc/httpd/conf.modules.d/00-mpm.conf": "LoadModule mpm_prefork_module modules/mod_mpm_prefork.so\n", rhelPHPLoad: load, rhelBlog: vhost}
	if handler {
		list += "    (" + confd + ") " + rhelPHP + "\n"
		texts[rhelPHP] = rhelPHPConf
	}
	inc, err := ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	loadedMods := ParseApacheModules([]byte(mods))
	m, err := ParseApacheMainLoaded(inc, answerFor(inc, texts), loadedMods)
	if err != nil {
		t.Fatal(err)
	}
	sites, err := ParseApacheLoaded(rhelBlog, []byte(vhost), loadedMods)
	if err != nil || len(sites) != 1 {
		t.Fatalf("sites %+v %v", sites, err)
	}
	m.Inherit(sites)
	return m, sites[0]
}

// The library is the LoadModule line's file below the ServerRoot Apache
// had read before the line: LoadModule and ServerRoot run as Apache reads
// them (EXEC_ON_READ).
func TestPHPLibraryIsReadBelowTheServerRootBeforeIt(t *testing.T) {
	prefork := loaded("mpm_prefork_module", "php_module")
	vhost := blogVhost()
	for _, tc := range []struct {
		name, top, load, mods string
		want                  ModPHPLibrary
		noRoot                string
	}{
		{"RHEL", rhelRootTop, rhelModPHPLoad, prefork, ModPHPLibrary{Written: "modules/libphp.so", At: rhelLoadAt, File: rhelLib, Major: 8}, ""},
		{"ServerRoot read after it", rhelTop + "ServerRoot /etc/httpd\n", rhelModPHPLoad, prefork, ModPHPLibrary{Written: "modules/libphp.so", At: rhelLoadAt, Major: 8}, "the configuration sets no ServerRoot before that line"},
		{"the ServerRoot before it, not the last", "ServerRoot /opt/old\n" + rhelTop + "ServerRoot /etc/httpd\n", rhelModPHPLoad, prefork, ModPHPLibrary{Written: "modules/libphp.so", At: rhelLoadAt, File: "/opt/old/modules/libphp.so", Major: 8}, ""},
		{"a relative ServerRoot", "ServerRoot etc/httpd\n" + rhelTop, rhelModPHPLoad, prefork, ModPHPLibrary{Written: "modules/libphp.so", At: rhelLoadAt, Major: 8}, "ServerRoot etc/httpd (/etc/httpd/conf/httpd.conf line 1) is itself relative"},
		{"a ServerRoot not known", "ServerRoot /etc/httpd\n<IfDefine OTHER>\nServerRoot /opt/other\n</IfDefine>\n" + rhelTop, rhelModPHPLoad, prefork, ModPHPLibrary{Written: "modules/libphp.so", At: rhelLoadAt, Major: 8}, "may set another ServerRoot before that line (/etc/httpd/conf/httpd.conf line 3)"},
		{"an absolute path", rhelTop, "LoadModule php_module /usr/lib64/httpd/modules/./libphp.so\n", prefork, ModPHPLibrary{Written: "/usr/lib64/httpd/modules/./libphp.so", At: rhelPHPLoad + " line 1", File: rhelRealLib, Major: 8}, ""},
		{"PHP 7", rhelRootTop, "<IfModule prefork.c>\nLoadModule php7_module modules/libphp7.so\n</IfModule>\n", loaded("mpm_prefork_module", "php7_module"), ModPHPLibrary{Written: "modules/libphp7.so", At: rhelPHPLoad + " line 2", File: "/etc/httpd/modules/libphp7.so", Major: 7}, ""},
		// Without Apache's list, the module's name says its PHP version;
		// <IfModule prefork.c> is then not known, so the line in it is
		// not taken.
		{"no list", rhelRootTop, "LoadModule php_module modules/libphp.so\n", "", ModPHPLibrary{Written: "modules/libphp.so", At: rhelPHPLoad + " line 1", File: rhelLib, Major: 8}, ""},
		{"no list, in a section", rhelRootTop, rhelModPHPLoad, "", ModPHPLibrary{}, ""},
	} {
		m, _ := rhelServer(t, tc.top, tc.load, tc.mods, vhost, false)
		lib := m.PHPLibrary()
		why := lib.noRoot
		lib.noRoot = ""
		if !reflect.DeepEqual(lib, tc.want) || !strings.Contains(why, tc.noRoot) || (tc.noRoot == "") != (why == "") {
			t.Errorf("%s: library %+v (%q), want %+v (%q)", tc.name, lib, why, tc.want, tc.noRoot)
		}
	}
	if lib := (*ApacheMain)(nil).PHPLibrary(); !reflect.DeepEqual(lib, ModPHPLibrary{}) {
		t.Errorf("nil main: %+v", lib)
	}
}

// rpm's answer: each file once with its owners; rpm's message for a file
// no package owns, junk, a second line for a file and anything past the
// bounds are passed over.
func TestParseModPHPPackages(t *testing.T) {
	scl := "/opt/remi/php82/root/usr/lib64/httpd/modules/libphp.so"
	for _, tc := range []struct {
		name, out string
		want      []ModPHPFile
	}{
		{"RHEL", rhelPackages("php 8.2.27"), []ModPHPFile{{Path: rhelLib, Real: rhelRealLib, Packages: []RPMPackage{{"php", "8.2.27"}}}, {Path: rhelRealLib, Real: rhelRealLib, Packages: []RPMPackage{{"php", "8.2.27"}}}}},
		{"Remi's collection", "== /etc/httpd/modules/libphp82.so " + scl + "\r\nphp82-php 8.2.36\r\n", []ModPHPFile{{Path: "/etc/httpd/modules/libphp82.so", Real: scl, Packages: []RPMPackage{{"php82-php", "8.2.36"}}}}},
		{"no rpm", "", nil},
		{"not owned", "== " + rhelLib + " " + rhelRealLib + "\nfile " + rhelRealLib + " is not owned by any package\n", []ModPHPFile{{Path: rhelLib, Real: rhelRealLib}}},
		{"two owners", "== " + rhelLib + " " + rhelRealLib + "\nphp 8.2.27\nhttpd 2.4.62\n", []ModPHPFile{{Path: rhelLib, Real: rhelRealLib, Packages: []RPMPackage{{"php", "8.2.27"}, {"httpd", "2.4.62"}}}}},
		{"junk", "php 8.2.27\n== " + rhelLib + "\nphp 8.1.1\n== " + rhelLib + " modules/libphp.so\nphp 8.1.2\n== " + rhelLib + " /usr/lib64/httpd/modules/lib php.so\nphp 8.1.3\n== " + rhelLib + " " + rhelRealLib + "\nphp  8.2.27\nphp 8.2.27 x86_64\nphp 8.2.27\n== " + rhelLib + " /x\nphp 1.0.0\n",
			[]ModPHPFile{{Path: rhelLib, Real: rhelRealLib, Packages: []RPMPackage{{"php", "8.2.27"}}}}},
		{"package lines past the bound", "== " + rhelLib + " " + rhelRealLib + "\na 1\nb 2\nc 3\nd 4\ne 5\n", []ModPHPFile{{Path: rhelLib, Real: rhelRealLib, Packages: []RPMPackage{{"a", "1"}, {"b", "2"}, {"c", "3"}, {"d", "4"}}}}},
	} {
		if got := ParseModPHPPackages([]byte(tc.out)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n%+v\nwant\n%+v", tc.name, got, tc.want)
		}
	}
	var out string
	for i := range maxModPHPFiles + 1 {
		out += "== /etc/httpd/modules/libphp" + strconv.Itoa(i) + ".so " + rhelRealLib + "\nphp 8.2.27\n"
	}
	if got := ParseModPHPPackages([]byte(out)); len(got) != maxModPHPFiles || got[maxModPHPFiles-1].Path != "/etc/httpd/modules/libphp15.so" {
		t.Errorf("%d files past the bound: %+v", len(got), got)
	}
}

// The command is fixed, reads with absolute programs, holds its bounds,
// asks rpm about each folder ModPHPPackage names in its notes and reads
// the version built into the files there and in Debian's folder, but asks
// rpm nothing about Debian's; an answer for its every file, with every
// owner and version line, fits the bound the broker reads.
func TestModPHPPackagesCommand(t *testing.T) {
	c := ModPHPPackagesCommand
	for _, part := range []string{
		"export LC_ALL=C; [ -x /usr/bin/readlink ] || exit 0; ",
		"r=$(/usr/bin/readlink -f -- \"$f\")",
		`[ "$n" -gt ` + strconv.Itoa(maxModPHPFiles) + " ] && break;",
		"case $f in " + debianModPHPDir + "/*) ;; *) [ -x /usr/bin/rpm ] && /usr/bin/rpm -qf --qf '%{NAME} %{VERSION}\\n' -- \"$r\" 2>/dev/null | /usr/bin/head -n " + strconv.Itoa(maxModPHPOwners) + ";; esac;",
		" [ -x /usr/bin/grep ] && /usr/bin/grep -a -o -e '" + modPHPHeader + "[0-9][0-9.]\\{0,15\\}' -- \"$r\" 2>/dev/null | /usr/bin/sort -u | /usr/bin/head -n " + strconv.Itoa(maxModPHPVersions) + ";",
	} {
		if !strings.Contains(c, part) {
			t.Errorf("the command lacks %q", part)
		}
	}
	for _, dir := range append(slices.Clone(modPHPDirs), debianModPHPDir) {
		if !strings.Contains(c, " "+dir+"/libphp*.so") {
			t.Errorf("the command does not ask about %s", dir)
		}
	}
	if !strings.HasSuffix(c, "; done; exit 0") || strings.Contains(c, "rpm -e") || strings.Contains(c, ">") && strings.Count(c, ">") != strings.Count(c, "2>/dev/null") {
		t.Errorf("command %q", c)
	}
	var answer string
	for i := range maxModPHPFiles {
		answer += "== /usr/lib64/httpd/modules/libphp" + strconv.Itoa(80+i) + ".so /opt/remi/php" + strconv.Itoa(80+i) + "/root/usr/lib64/httpd/modules/libphp.so\n" + strings.Repeat("php"+strconv.Itoa(80+i)+"-php 8.10.100\n", maxModPHPOwners) +
			modPHPHeader + "8.10.100.1234567\n" + modPHPHeader + "8.10.100.1234568\n"
	}
	files := ParseModPHPPackages([]byte(answer))
	if len(answer) > MaxModPHPAnswer || len(files) != maxModPHPFiles || len(files[maxModPHPFiles-1].Versions) != maxModPHPVersions {
		t.Errorf("a full answer is %d bytes, over %d", len(answer), MaxModPHPAnswer)
	}
}

// The package that installed the library Apache loads gives a mod_php
// site its PHP version, with a note, when it is PHP's alone, its version
// X.Y.Z and its major version the module's; otherwise the PHP-FPM guess
// stands, and its note says why the package did not decide.
func TestModPHPPackageGivesTheVersion(t *testing.T) {
	const scl = "/opt/remi/php82/root/usr/lib64/httpd/modules/libphp.so"
	rhel := func(major int, owners ...string) ModPHPLibrary {
		var out string
		for _, o := range owners {
			out += o + "\n"
		}
		return ModPHPLibrary{Written: "modules/libphp.so", At: rhelLoadAt, File: rhelLib, Major: major, Files: ParseModPHPPackages([]byte(rhelPackages(strings.TrimSuffix(out, "\n"))))}
	}
	loads := "The website's PHP ran in Apache's mod_php. Apache loads it from " + rhelLib + " (LoadModule in " + rhelLoadAt + "), and the old server's package manager (rpm) "
	installed := loads + "says package php 8.2.27 installed the file it leads to (" + rhelRealLib + ")"
	guess := " The old server's PHP-FPM is PHP 8.3, the only one of that major version, so that is taken as the website's version: check that mod_php was PHP 8.3 too (php -v on the old server) before cutover."
	// The version built into the file did not decide either
	// (libversion_test.go): the answer did not hold the file, or the file
	// held none.
	notRead := " The old server's answer did not hold the version PHP built into that file either."
	noBuilt := " The file it leads to (" + rhelRealLib + ") itself holds no version PHP built into it (X-Powered-By: PHP/X.Y.Z) either."
	for _, tc := range []struct {
		name   string
		lib    ModPHPLibrary
		source string
		note   string
	}{
		{"RHEL's php", rhel(8, "php 8.2.27"), "php8.2-fpm", installed + ", so PHP 8.2 is the website's version."},
		{"PHP 7", ModPHPLibrary{Written: "modules/libphp7.so", At: rhelLoadAt, File: "/etc/httpd/modules/libphp7.so", Major: 7, Files: ParseModPHPPackages([]byte("== /etc/httpd/modules/libphp7.so /usr/lib64/httpd/modules/libphp7.so\nphp 7.4.33\n"))},
			"php7.4-fpm", "The website's PHP ran in Apache's mod_php. Apache loads it from /etc/httpd/modules/libphp7.so (LoadModule in " + rhelLoadAt + "), and the old server's package manager (rpm) says package php 7.4.33 installed the file it leads to (/usr/lib64/httpd/modules/libphp7.so), so PHP 7.4 is the website's version."},
		{"Remi's collection", ModPHPLibrary{Written: "modules/libphp82.so", At: rhelLoadAt, File: "/etc/httpd/modules/libphp82.so", Major: 8, Files: ParseModPHPPackages([]byte("== /etc/httpd/modules/libphp82.so " + scl + "\nphp82-php 8.2.36\n"))},
			"php8.2-fpm", "says package php82-php 8.2.36 installed the file it leads to (" + scl + "), so PHP 8.2 is the website's version."},
		{"found by the file a link leads to", ModPHPLibrary{Written: scl, At: rhelLoadAt, File: scl, Major: 8, Files: ParseModPHPPackages([]byte("== /etc/httpd/modules/libphp82.so " + scl + "\nphp82-php 8.2.36\n"))},
			"php8.2-fpm", "Apache loads it from " + scl + " (LoadModule in " + rhelLoadAt + "), and the old server's package manager (rpm) says package php82-php 8.2.36 installed that file, so PHP 8.2 is the website's version."},
		{"twice the same package", rhel(8, "php 8.2.27", "php 8.2.27"), "php8.2-fpm", installed + ", so PHP 8.2 is the website's version."},
		{"no rpm", ModPHPLibrary{Written: "modules/libphp.so", At: rhelLoadAt, File: rhelLib, Major: 8}, "php8.3-fpm", loads + "did not name a package that installed that file." + notRead + guess},
		{"not owned", rhel(8), "php8.3-fpm", loads + "did not name a package that installed that file." + noBuilt + guess},
		{"another package", rhel(8, "httpd 2.4.62"), "php8.3-fpm", loads + "says package httpd 2.4.62 installed the file it leads to (" + rhelRealLib + "). httpd is not PHP's package (php, or Remi's phpXY-php for PHP X.Y), so its version is not taken." + noBuilt + guess},
		{"not X.Y.Z", rhel(8, "php 8.4.0~RC1"), "php8.3-fpm", "8.4.0~RC1 is not a PHP version as Sifruno reads one (X.Y.Z), so it is not taken." + noBuilt + guess},
		{"not X.Y.Z either", rhel(8, "php 8.2"), "php8.3-fpm", "8.2 is not a PHP version as Sifruno reads one (X.Y.Z)"},
		{"another version's collection", rhel(8, "php81-php 8.2.27"), "php8.3-fpm", "php81-php is the package of another PHP version than 8.2.27, so its version is not taken."},
		{"two packages", rhel(8, "php 8.2.27", "php82-php 8.2.36"), "php8.3-fpm", "says more than one package installed the file it leads to (" + rhelRealLib + "): php 8.2.27, php82-php 8.2.36. So which PHP it is is not known." + noBuilt + guess},
		// httpd -M names PHP 8's module (php_module), and the package is
		// PHP 7's: the old server's only PHP-FPM of major version 8 is
		// taken.
		{"another major version", rhel(8, "php 7.4.33"), "php8.3-fpm", loads + "says package php 7.4.33 installed the file it leads to (" + rhelRealLib + "). That is PHP 7, while the old server's Apache loads PHP 8's module (php_module), so the package's version is not taken." + noBuilt + guess},
		{"a file not asked about", ModPHPLibrary{Written: "/usr/local/lib/libphp.so", At: rhelLoadAt, File: "/usr/local/lib/libphp.so", Major: 8, Files: ParseModPHPPackages([]byte(rhelPackages("php 8.2.27")))},
			"php8.3-fpm", "Apache loads it from /usr/local/lib/libphp.so (LoadModule in " + rhelLoadAt + "), and Sifruno asks the old server's package manager only about the libphp*.so files in /etc/httpd/modules, /usr/lib64/httpd/modules and /usr/lib/httpd/modules, so it did not ask which PHP installed that file. Sifruno reads the version PHP built into a library only for the libphp*.so files in /etc/httpd/modules, /usr/lib64/httpd/modules, /usr/lib/httpd/modules and /usr/lib/apache2/modules, so it did not read that file's either." + guess},
		{"no ServerRoot", ModPHPLibrary{Written: "modules/libphp.so", At: rhelLoadAt, Major: 8, noRoot: "the configuration sets no ServerRoot before that line, so Apache read it below the one it was started with or built with, which Sifruno does not know"},
			"php8.3-fpm", "The website's PHP ran in Apache's mod_php. Its LoadModule line (" + rhelLoadAt + ") names modules/libphp.so, which Apache reads below its ServerRoot, and the configuration sets no ServerRoot before that line, so Apache read it below the one it was started with or built with, which Sifruno does not know, so Sifruno did not ask the old server's package manager which PHP installed that file." + guess},
		{"no LoadModule line", ModPHPLibrary{}, "php8.3-fpm", "The website's PHP ran in Apache's mod_php. Sifruno found no LoadModule line for it that Apache surely read, so it did not ask the old server's package manager which PHP installed it." + guess},
	} {
		s := ServerSite{Server: "apache", ModPHP: rhelPHP + " line 42", modPHP: 8, Where: rhelBlog + " line 1"}
		s.ModPHPPackage(tc.lib)
		s.ResolvePHP([]FPMPool{{File: "/etc/php-fpm.d/www.conf", Name: "www", Listen: []string{"/run/php-fpm/www.sock"}}}, map[string]string{"/opt/remi/php83/root/usr/sbin/php-fpm": "8.3"})
		if s.PHPSource != tc.source || s.Pool != "" || len(s.Notes) != 1 || s.Notes[0].Part != "info" || s.Notes[0].Where != s.Where || !strings.Contains(s.Notes[0].Text, tc.note) {
			t.Errorf("%s: source %q pool %q notes:\n%s\nwant %s %q", tc.name, s.PHPSource, s.Pool, items(s.Notes), tc.source, tc.note)
		}
	}
	// No PHP-FPM to fall back on: the version is not known, and the note
	// says why neither says it.
	s := ServerSite{Server: "apache", ModPHP: rhelPHP + " line 42", modPHP: 8, Where: rhelBlog + " line 1"}
	s.ModPHPPackage(rhel(8, "php 7.4.33"))
	s.ResolvePHP(nil, nil)
	if want := "That is PHP 7, while the old server's Apache loads PHP 8's module (php_module), so the package's version is not taken." + noBuilt + " The old server runs no PHP-FPM whose version Sifruno could read either, so which PHP version the website ran is not known, and this server's default PHP version is taken."; s.PHPSource != "" || len(s.Notes) != 1 || !strings.Contains(s.Notes[0].Text, want) {
		t.Errorf("no PHP-FPM: source %q notes:\n%s", s.PHPSource, items(s.Notes))
	}
	// A site whose version is named, or whose PHP is not mod_php, is left
	// as it is.
	for _, s := range []ServerSite{
		{Server: "apache", ModPHP: rhelPHP + " line 42", PHPSource: "php8.1-fpm"},
		{Server: "apache", PHPPass: rhelSock},
		{Server: "nginx", PHPPass: "unix:/run/php-fpm/www.sock"},
	} {
		before := s
		if s.ModPHPPackage(rhel(8, "php 8.2.27")); !reflect.DeepEqual(s, before) {
			t.Errorf("changed %+v to %+v", before, s)
		}
	}
}

// Read as the move reads it: a RHEL server whose php.conf hands PHP files
// to mod_php, which conf.modules.d/20-php.conf loads from
// modules/libphp.so below ServerRoot "/etc/httpd". The package that
// installed /usr/lib64/httpd/modules/libphp.so names the version, not the
// server's only PHP-FPM (Remi's PHP 8.3 collection here), and a site
// whose virtual host's own PHP lines show mod_php takes it too.
func TestRHELModPHPSiteTakesItsPackagesVersion(t *testing.T) {
	versions := map[string]string{"/opt/remi/php83/root/usr/sbin/php-fpm": "8.3"}
	pools := []FPMPool{{File: "/etc/opt/remi/php83/php-fpm.d/www.conf", Name: "www", Listen: []string{"/var/opt/remi/php83/run/php-fpm/www.sock"}, Version: "8.3"}}
	mods := loaded("mpm_prefork_module", "php_module")
	m, a := rhelServer(t, rhelRootTop, rhelModPHPLoad, mods, blogVhost(blogPHPLine), true)
	if a.ModPHP != lineOf(t, rhelPHP, rhelPHPConf, "SetHandler application/x-httpd-php") || a.PHPSource != "" {
		t.Fatalf("not mod_php from the main server: %q %q", a.ModPHP, a.PHPSource)
	}
	lib := m.PHPLibrary()
	lib.Files = ParseModPHPPackages([]byte(rhelPackages("php 8.2.27")))
	site := ServerSites(nil, []ApacheSite{a}, nil)[0]
	site.ModPHPPackage(lib)
	site.ResolvePHP(pools, versions)
	note := "The website's PHP ran in Apache's mod_php. Apache loads it from " + rhelLib + " (LoadModule in " + rhelLoadAt + "), and the old server's package manager (rpm) says package php 8.2.27 installed the file it leads to (" + rhelRealLib + "), so PHP 8.2 is the website's version."
	if site.PHPSource != "php8.2-fpm" || site.Pool != "" || !strings.Contains(items(site.Notes), rhelBlog+" line 1: "+note) {
		t.Errorf("main server: source %q pool %q notes:\n%s", site.PHPSource, site.Pool, items(site.Notes))
	}

	// Without the package's answer the old guess stands, and says why.
	site = ServerSites(nil, []ApacheSite{a}, nil)[0]
	lib.Files = nil
	site.ModPHPPackage(lib)
	site.ResolvePHP(pools, versions)
	notRead := " The old server's answer did not hold the version PHP built into that file either."
	if want := "Apache loads it from " + rhelLib + " (LoadModule in " + rhelLoadAt + "), and the old server's package manager (rpm) did not name a package that installed that file." + notRead + " The old server's PHP-FPM is PHP 8.3, the only one of that major version"; site.PHPSource != "php8.3-fpm" || !strings.Contains(items(site.Notes), want) {
		t.Errorf("no answer: source %q notes:\n%s", site.PHPSource, items(site.Notes))
	}

	// No php.conf: the virtual host's own php_value shows mod_php, and its
	// version comes from the package all the same, not from the server's
	// only PHP-FPM.
	m, a = rhelServer(t, rhelRootTop, rhelModPHPLoad, mods, blogVhost(blogPHPLine), false)
	if a.ModPHP != "" || !a.PHPValue.ModPHP {
		t.Fatalf("not mod_php from the virtual host: %q %v", a.ModPHP, a.PHPValue.ModPHP)
	}
	lib = m.PHPLibrary()
	lib.Files = ParseModPHPPackages([]byte(rhelPackages("php 8.2.27")))
	site = ServerSites(nil, []ApacheSite{a}, nil)[0]
	site.ModPHPPackage(lib)
	site.ResolvePHP(pools, versions)
	if notes := items(site.Notes); site.PHPSource != "php8.2-fpm" || !strings.Contains(notes, note) || strings.Contains(notes, "PHP 8.3") {
		t.Errorf("virtual host: source %q notes:\n%s", site.PHPSource, notes)
	}

	// Without the package's answer such a site falls back as one of the
	// main server's does, on the only PHP-FPM of the module's major
	// version, and its note says why the package did not decide (before,
	// the general note on the server's only PHP-FPM).
	site = ServerSites(nil, []ApacheSite{a}, nil)[0]
	lib.Files = nil
	site.ModPHPPackage(lib)
	site.ResolvePHP(pools, versions)
	want := rhelBlog + " line 1: The website's PHP ran in Apache's mod_php. Apache loads it from " + rhelLib + " (LoadModule in " + rhelLoadAt + "), and the old server's package manager (rpm) did not name a package that installed that file." + notRead + " The old server's PHP-FPM is PHP 8.3, the only one of that major version, so that is taken as the website's version: check that mod_php was PHP 8.3 too (php -v on the old server) before cutover."
	if notes := items(site.Notes); site.PHPSource != "php8.3-fpm" || notes != want {
		t.Errorf("virtual host, no answer: source %q notes:\n%s\nwant\n%s", site.PHPSource, notes, want)
	}
	// With PHP-FPM of another major version only, the version is not
	// known, and the note says why on both counts.
	site = ServerSites(nil, []ApacheSite{a}, nil)[0]
	site.ModPHPPackage(lib)
	site.ResolvePHP(nil, map[string]string{"/usr/sbin/php-fpm": "7.4"})
	want = rhelBlog + " line 1: The website's PHP ran in Apache's mod_php. Apache loads it from " + rhelLib + " (LoadModule in " + rhelLoadAt + "), and the old server's package manager (rpm) did not name a package that installed that file." + notRead + " The old server's PHP-FPM programs are PHP 7.4, none of them PHP 8, the module's major version, so which PHP version the website ran is not known, and this server's default PHP version is taken. Check the old server's (php -v there) and set the same here before cutover."
	if notes := items(site.Notes); site.PHPSource != "" || notes != want {
		t.Errorf("virtual host, PHP 7.4 only: source %q notes:\n%s\nwant\n%s", site.PHPSource, notes, want)
	}
}
