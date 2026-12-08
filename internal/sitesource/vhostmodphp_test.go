package sitesource

import (
	"testing"

	"sifruno/internal/htaccess"
)

// A site whose PHP was mod_php by its virtual host's own PHP lines alone
// (PHPValue.ModPHP, no ModPHP: no line of the main server hands its PHP
// files to a handler) takes the PHP version the name of the library
// Apache loads mod_php from says, as a site the main server hands to
// mod_php does (ApacheMain.vhostModPHP, libPHP), and ModPHPPackage names
// that library in its note. The files are Ubuntu 24.04's
// mods-available/php8.3.load (apachehandler_test.go) without its
// php8.3.conf.

const (
	debianPHPLoad = "/etc/apache2/mods-enabled/php8.3.load"
	debianLib     = "/usr/lib/apache2/modules/libphp8.3.so"
	// debianPrefork is mods-enabled/mpm_prefork.load.
	debianPrefork = "LoadModule mpm_prefork_module /usr/lib/apache2/modules/mod_mpm_prefork.so\n"
)

// debianVhostModPHP reads, as the move does, a Debian server whose
// mods-enabled loads the prefork process model and, from file, mod_php
// with load, with nothing that hands PHP files to a handler, and the
// blog's virtual host with a PHP line of its own. mods is Apache's list
// of loaded modules ("" for none). It gives the main server and the
// blog's site after Inherit, which shows mod_php by its virtual host
// alone.
func debianVhostModPHP(t *testing.T, file, load, mods string) (*ApacheMain, ApacheSite) {
	t.Helper()
	files := []confFile{{1, "/etc/apache2/mods-enabled/mpm_prefork.load", debianPrefork}, {1, file, load}, {4, debianBlog, blogVhost(blogPHPLine)}}
	m, s := handledMain(t, debianConf, debianTop, files, mods, debianBlog)
	if s.ModPHP != "" || !s.PHPValue.ModPHP || s.PHPHandler != "" || phpSettingsOf(s.PHPValue) != "memory_limit=256M" {
		t.Fatalf("not mod_php by its virtual host: mod_php %q %v handler %q settings %q", s.ModPHP, s.PHPValue.ModPHP, s.PHPHandler, phpSettingsOf(s.PHPValue))
	}
	return m, s
}

// debianFPM82 is a Debian server's only PHP-FPM, PHP 8.2, the version the
// old guess would take, and its pool.
var (
	debianFPM82   = map[string]string{"/usr/sbin/php-fpm8.2": "8.2"}
	debianPools82 = []FPMPool{{File: "/etc/php/8.2/fpm/pool.d/www.conf", Name: "www", Listen: []string{"/run/php/php8.2-fpm.sock"}, Version: "8.2"}}
)

// libphp8.3.so names PHP 8.3, the version of the module httpd -M lists
// (php_module), or Apache did not list its modules: the site takes it
// before the move asks the old server's package manager (its PHPSource is
// set, so it does not), not the server's only PHP-FPM's, and the note
// names the library and its LoadModule line.
func TestVhostModPHPTakesTheLibrarysVersionOnDebian(t *testing.T) {
	at := debianPHPLoad + " line 3"
	note := debianBlog + " line 1: The website's PHP ran in Apache's mod_php. Apache loads it from " + debianLib + " (LoadModule in " + at + "), a file whose name says PHP 8.3, so PHP 8.3 is the website's version."
	for name, mods := range map[string]string{
		"php_module listed": loaded("mpm_prefork_module", "php_module"),
		"no list":           "",
	} {
		m, a := debianVhostModPHP(t, debianPHPLoad, debianModPHPLoad, mods)
		// Nothing on the virtual host itself: the version is set as the
		// main server's handler sets it, and the note comes with the
		// library's (ModPHPPackage).
		if a.PHPSource != "php8.3-fpm" || len(a.Notes) != 0 {
			t.Errorf("%s: source %q notes\n%s", name, a.PHPSource, items(a.Notes))
		}
		lib := m.PHPLibrary()
		if lib.File != debianLib || lib.At != at || lib.named != "8.3" || lib.Major != 8 {
			t.Errorf("%s: library %+v", name, lib)
		}
		site := ServerSites(nil, []ApacheSite{a}, nil)[0]
		site.ModPHPPackage(lib)
		site.ModPHPPackage(lib)
		site.ResolvePHP(debianPools82, debianFPM82)
		if site.PHPSource != "php8.3-fpm" || items(site.Notes) != note || site.ReadsUserINI() {
			t.Errorf("%s: source %q notes\n%s\nwant\n%s", name, site.PHPSource, items(site.Notes), note)
		}
	}
}

// libphp7.4.so while httpd -M lists PHP 8's php_module: the name's version
// is not taken, the package manager is asked (and on Debian, whose module
// folder it does not ask about, says nothing), and the server's only
// PHP-FPM of major version 8 is taken, with a note that says why neither
// the package nor the name decided.
func TestVhostModPHPMismatchFallsBackWithWhy(t *testing.T) {
	const load = "/etc/apache2/mods-enabled/php7.4.load"
	m, a := debianVhostModPHP(t, load, "LoadModule php_module /usr/lib/apache2/modules/libphp7.4.so\n", loaded("mpm_prefork_module", "php_module"))
	if a.PHPSource != "" || len(a.Notes) != 0 {
		t.Fatalf("source %q notes\n%s", a.PHPSource, items(a.Notes))
	}
	lib := m.PHPLibrary()
	if lib.File != "/usr/lib/apache2/modules/libphp7.4.so" || lib.named != "" || lib.Major != 8 {
		t.Errorf("library %+v", lib)
	}
	site := ServerSites(nil, []ApacheSite{a}, nil)[0]
	site.ModPHPPackage(lib)
	site.ResolvePHP(debianPools82, debianFPM82)
	want := debianBlog + " line 1: The website's PHP ran in Apache's mod_php. Apache loads it from /usr/lib/apache2/modules/libphp7.4.so (LoadModule in " + load + " line 1), and Sifruno asks the old server's package manager only about the libphp*.so files in /etc/httpd/modules, /usr/lib64/httpd/modules and /usr/lib/httpd/modules, so it did not ask which PHP installed that file. The file's name says PHP 7.4, but the old server's Apache loads PHP 8's module (php_module), so that version is not taken either. The old server's PHP-FPM is PHP 8.2, the only one of that major version, so that is taken as the website's version: check that mod_php was PHP 8.2 too (php -v on the old server) before cutover."
	if site.PHPSource != "php8.2-fpm" || items(site.Notes) != want {
		t.Errorf("source %q notes\n%s\nwant\n%s", site.PHPSource, items(site.Notes), want)
	}
}

// A site the main server hands to mod_php (Debian's php8.3.conf) takes
// libphp8.3.so's version as before, with no note: vhostModPHP and the
// note leave it alone.
func TestMainServerModPHPKeepsItsLibraryVersion(t *testing.T) {
	files := debianFiles([]string{"mpm_prefork", "php8.3"}, true, false, blogVhost(blogPHPLine))
	m, a := handledMain(t, debianConf, debianTop, files, loaded("mpm_prefork_module", "php_module"), debianBlog)
	if a.ModPHP != lineOf(t, debianMod, debianModPHPConf, "SetHandler application/x-httpd-php") || a.PHPSource != "php8.3-fpm" || len(a.Notes) != 0 {
		t.Fatalf("mod_php %q source %q notes\n%s", a.ModPHP, a.PHPSource, items(a.Notes))
	}
	site := ServerSites(nil, []ApacheSite{a}, nil)[0]
	site.ModPHPPackage(m.PHPLibrary())
	site.ResolvePHP(debianPools82, debianFPM82)
	if site.PHPSource != "php8.3-fpm" || site.Pool != "" || len(site.Notes) != 0 {
		t.Errorf("source %q pool %q notes\n%s", site.PHPSource, site.Pool, items(site.Notes))
	}
}

// A version the site has from elsewhere is not the library's: no note
// names it, even when the library's name says the same.
func TestVhostModPHPNoteOnlyForTheLibrarysVersion(t *testing.T) {
	lib := ModPHPLibrary{Written: debianLib, At: debianPHPLoad + " line 3", File: debianLib, Major: 8, named: "8.3"}
	mod := htaccess.PHPINI{ModPHP: true}
	for name, s := range map[string]ServerSite{
		"its own version":   {Server: "apache", PHPValue: mod, PHPSource: "php8.1-fpm", Where: debianBlog + " line 1"},
		"the main server's": {Server: "apache", ModPHP: debianMod + " line 3", PHPValue: mod, PHPSource: "php8.3-fpm", Where: debianBlog + " line 1"},
		"PHP-FPM":           {Server: "apache", PHPSource: "php8.3-fpm", PHPPass: debianSock, Where: debianBlog + " line 1"},
	} {
		before := s.PHPSource
		if s.ModPHPPackage(lib); s.PHPSource != before || len(s.Notes) != 0 {
			t.Errorf("%s: source %q notes\n%s", name, s.PHPSource, items(s.Notes))
		}
	}
}
