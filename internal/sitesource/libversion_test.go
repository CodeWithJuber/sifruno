package sitesource

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
)

// When the old server's package manager names no PHP package for the
// library Apache loads mod_php from (RHEL's modules/libphp.so, a file whose
// name holds no version), the version PHP built into the library itself
// gives the site's: php-src's main/SAPI.h makes SAPI_PHP_VERSION_HEADER
// "X-Powered-By: PHP/" PHP_VERSION, one string the library holds, which
// ModPHPPackagesCommand prints and ModPHPPackage takes under the rule the
// package's version follows.

// fpm8283 is a server with two PHP-FPM versions of PHP 8, so the PHP-FPM
// guess (modPHPVersion) cannot decide a mod_php site's version.
var fpm8283 = map[string]string{"/opt/remi/php82/root/usr/sbin/php-fpm": "8.2", "/opt/remi/php83/root/usr/sbin/php-fpm": "8.3"}

// rhelAnswer is ModPHPPackagesCommand's answer on a RHEL server for
// libphp.so, through the /etc/httpd/modules link, then itself: rpm's lines
// (owners, or "" for its "not owned" line) and the versions built in.
func rhelAnswer(owners []string, versions ...string) string {
	block := ""
	for _, o := range owners {
		block += o + "\n"
	}
	if len(owners) == 0 {
		block = "file " + rhelRealLib + " is not owned by any package\n"
	}
	for _, v := range versions {
		block += modPHPHeader + v + "\n"
	}
	return "== " + rhelLib + " " + rhelRealLib + "\n" + block + "== " + rhelRealLib + " " + rhelRealLib + "\n" + block
}

// The version lines: each version once, at most maxModPHPVersions, of
// digits and dots only, for the file line before them; anything else is
// passed over, and a version line is never a package.
func TestParseModPHPPackagesVersions(t *testing.T) {
	file := "== " + rhelLib + " " + rhelRealLib + "\n"
	for _, tc := range []struct {
		name, out string
		want      []ModPHPFile
	}{
		{"one", file + "X-Powered-By: PHP/8.3.6\n", []ModPHPFile{{Path: rhelLib, Real: rhelRealLib, Versions: []string{"8.3.6"}}}},
		{"after rpm's lines", file + "php 8.2.27\nX-Powered-By: PHP/8.2.27\r\n", []ModPHPFile{{Path: rhelLib, Real: rhelRealLib, Packages: []RPMPackage{{"php", "8.2.27"}}, Versions: []string{"8.2.27"}}}},
		{"rpm's not owned line", file + "file " + rhelRealLib + " is not owned by any package\nX-Powered-By: PHP/8.2.27\n", []ModPHPFile{{Path: rhelLib, Real: rhelRealLib, Versions: []string{"8.2.27"}}}},
		{"twice the same", file + "X-Powered-By: PHP/8.3.6\nX-Powered-By: PHP/8.3.6\n", []ModPHPFile{{Path: rhelLib, Real: rhelRealLib, Versions: []string{"8.3.6"}}}},
		{"two", file + "X-Powered-By: PHP/8.2.27\nX-Powered-By: PHP/8.3.6\n", []ModPHPFile{{Path: rhelLib, Real: rhelRealLib, Versions: []string{"8.2.27", "8.3.6"}}}},
		{"past the bound", file + "X-Powered-By: PHP/8.1.1\nX-Powered-By: PHP/8.2.2\nX-Powered-By: PHP/8.3.3\n", []ModPHPFile{{Path: rhelLib, Real: rhelRealLib, Versions: []string{"8.1.1", "8.2.2"}}}},
		{"for each file its own", file + "X-Powered-By: PHP/8.2.27\n== /usr/lib/apache2/modules/libphp.so /usr/lib/apache2/modules/libphp.so\nX-Powered-By: PHP/8.3.6\n",
			[]ModPHPFile{{Path: rhelLib, Real: rhelRealLib, Versions: []string{"8.2.27"}}, {Path: debianModPHPDir + "/libphp.so", Real: debianModPHPDir + "/libphp.so", Versions: []string{"8.3.6"}}}},
		// The command prints the digits and dots only; a version with
		// PHP_EXTRA_VERSION after them, empty, too long, or not starting
		// with a digit is not its line.
		{"not the command's", file + "X-Powered-By: PHP/7.4.3-4ubuntu2.29\nX-Powered-By: PHP/\nX-Powered-By: PHP/12345678901234567\nX-Powered-By: PHP/.8.3\nX-Powered-By:  PHP/8.3.6\n X-Powered-By: PHP/8.3.6\nX-Powered-By: PHP/8.3.6 \n",
			[]ModPHPFile{{Path: rhelLib, Real: rhelRealLib}}},
		{"sixteen characters", file + "X-Powered-By: PHP/8.0.301234567890\n", []ModPHPFile{{Path: rhelLib, Real: rhelRealLib, Versions: []string{"8.0.301234567890"}}}},
		{"no file line before it", "X-Powered-By: PHP/8.3.6\n" + file, []ModPHPFile{{Path: rhelLib, Real: rhelRealLib}}},
		{"after a file line passed over", file + "== " + rhelLib + " modules/libphp.so\nX-Powered-By: PHP/8.3.6\n", []ModPHPFile{{Path: rhelLib, Real: rhelRealLib}}},
	} {
		if got := ParseModPHPPackages([]byte(tc.out)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n%+v\nwant\n%+v", tc.name, got, tc.want)
		}
	}
}

// The version built into the library gives a mod_php site its PHP
// version, with a note naming the file and its LoadModule line, when rpm
// did not decide, the file holds one version alone, it is X.Y.Z, and X is
// the major version of the module httpd -M lists; it decides between two
// PHP-FPM versions of that major version. Otherwise the PHP-FPM guess
// stands, and its note says why the file did not decide either. A package
// rpm takes decides first.
func TestModPHPBuiltVersionDecides(t *testing.T) {
	loads := "The website's PHP ran in Apache's mod_php. Apache loads it from " + rhelLib + " (LoadModule in " + rhelLoadAt + "), "
	noPackage := loads + "and the old server's package manager (rpm) did not name a package that installed that file. "
	leads := "The file it leads to (" + rhelRealLib + ") itself holds the version PHP built into it, in the header it sends "
	unknown := " The old server's PHP-FPM programs are PHP 8.2, 8.3, more than one of that major version, so which PHP version the website ran is not known, and this server's default PHP version is taken. Check the old server's (php -v there) and set the same here before cutover."
	rhel := func(answer string) ModPHPLibrary {
		return ModPHPLibrary{Written: "modules/libphp.so", At: rhelLoadAt, File: rhelLib, Major: 8, Files: ParseModPHPPackages([]byte(answer))}
	}
	debianLibphp := debianModPHPDir + "/libphp.so"
	for _, tc := range []struct {
		name   string
		lib    ModPHPLibrary
		source string
		note   string
	}{
		{"string present", rhel(rhelAnswer(nil, "8.2.27")), "php8.2-fpm", noPackage + leads + "(X-Powered-By: PHP/8.2.27), so PHP 8.2 is the website's version."},
		{"the other PHP-FPM's", rhel(rhelAnswer(nil, "8.3.6")), "php8.3-fpm", noPackage + leads + "(X-Powered-By: PHP/8.3.6), so PHP 8.3 is the website's version."},
		// A server without rpm answers the file and its version only.
		{"no rpm", rhel("== " + rhelLib + " " + rhelRealLib + "\nX-Powered-By: PHP/8.3.6\n"), "php8.3-fpm", noPackage + leads + "(X-Powered-By: PHP/8.3.6), so PHP 8.3 is the website's version."},
		{"the file Apache names", ModPHPLibrary{Written: rhelRealLib, At: rhelLoadAt, File: rhelRealLib, Major: 8, Files: ParseModPHPPackages([]byte(rhelAnswer(nil, "8.3.6")))}, "php8.3-fpm",
			"Apache loads it from " + rhelRealLib + " (LoadModule in " + rhelLoadAt + "), and the old server's package manager (rpm) did not name a package that installed that file. The file itself holds the version PHP built into it, in the header it sends (X-Powered-By: PHP/8.3.6), so PHP 8.3 is the website's version."},
		{"string absent", rhel(rhelAnswer(nil)), "", noPackage + "The file it leads to (" + rhelRealLib + ") itself holds no version PHP built into it (X-Powered-By: PHP/X.Y.Z) either." + unknown},
		{"no answer", rhel(""), "", noPackage + "The old server's answer did not hold the version PHP built into that file either." + unknown},
		{"two strings", rhel(rhelAnswer(nil, "8.2.27", "8.3.6")), "", noPackage + "The file it leads to (" + rhelRealLib + ") itself holds more than one version PHP built into it: X-Powered-By: PHP/8.2.27, X-Powered-By: PHP/8.3.6. So which PHP it is is not known." + unknown},
		{"another major version", rhel(rhelAnswer(nil, "7.4.33")), "", noPackage + leads + "(X-Powered-By: PHP/7.4.33). That is PHP 7, while the old server's Apache loads PHP 8's module (php_module), so that version is not taken either." + unknown},
		{"not X.Y.Z", rhel(rhelAnswer(nil, "8.3")), "", leads + "(X-Powered-By: PHP/8.3). 8.3 is not a PHP version as Sifruno reads one (X.Y.Z), so it is not taken either." + unknown},
		{"too long", rhel(rhelAnswer(nil, "8.0.301234567890")), "", "8.0.301234567890 is not a PHP version as Sifruno reads one (X.Y.Z), so it is not taken either." + unknown},
		// Ubuntu 20.04's PHP 7.4 is "7.4.3-4ubuntu2.29" (PHP_EXTRA_VERSION):
		// the command prints 7.4.3 (TestModPHPPackagesCommandOnFiles), and
		// with PHP 7's module listed that is the version.
		{"extra version", ModPHPLibrary{Written: "modules/libphp7.so", At: rhelLoadAt, File: "/etc/httpd/modules/libphp7.so", Major: 7, Files: ParseModPHPPackages([]byte("== /etc/httpd/modules/libphp7.so /usr/lib64/httpd/modules/libphp7.so\nX-Powered-By: PHP/7.4.3\n"))},
			"php7.4-fpm", "The file it leads to (/usr/lib64/httpd/modules/libphp7.so) itself holds the version PHP built into it, in the header it sends (X-Powered-By: PHP/7.4.3), so PHP 7.4 is the website's version."},
		// rpm decides first: its package's version, and no word of the
		// file's.
		{"rpm decided first", rhel(rhelAnswer([]string{"php 8.2.27"}, "8.3.6")), "php8.2-fpm", loads + "and the old server's package manager (rpm) says package php 8.2.27 installed the file it leads to (" + rhelRealLib + "), so PHP 8.2 is the website's version."},
		// rpm named packages that did not decide: the file does.
		{"rpm did not decide", rhel(rhelAnswer([]string{"php 8.2.27", "php82-php 8.2.36"}, "8.3.6")), "php8.3-fpm",
			loads + "and the old server's package manager (rpm) says more than one package installed the file it leads to (" + rhelRealLib + "): php 8.2.27, php82-php 8.2.36. So which PHP it is is not known. " + leads + "(X-Powered-By: PHP/8.3.6), so PHP 8.3 is the website's version."},
		{"not PHP's package", rhel(rhelAnswer([]string{"httpd 2.4.62"}, "8.3.6")), "php8.3-fpm", "httpd is not PHP's package (php, or Remi's phpXY-php for PHP X.Y), so its version is not taken. " + leads + "(X-Powered-By: PHP/8.3.6), so PHP 8.3 is the website's version."},
		// A PHP built from source on Debian: rpm is not asked about
		// Debian's module folder, and the file decides.
		{"Debian, built from source", ModPHPLibrary{Written: debianLibphp, At: debianPHPLoad + " line 1", File: debianLibphp, Major: 8, Files: ParseModPHPPackages([]byte("== " + debianLibphp + " " + debianLibphp + "\nX-Powered-By: PHP/8.3.6\n"))}, "php8.3-fpm",
			"Apache loads it from " + debianLibphp + " (LoadModule in " + debianPHPLoad + " line 1), and Sifruno asks the old server's package manager only about the libphp*.so files in /etc/httpd/modules, /usr/lib64/httpd/modules and /usr/lib/httpd/modules, so it did not ask which PHP installed that file. The file itself holds the version PHP built into it, in the header it sends (X-Powered-By: PHP/8.3.6), so PHP 8.3 is the website's version."},
		// No PHP module in httpd -M: neither the package nor the file is
		// taken, and every PHP-FPM version counts.
		{"no PHP module listed", ModPHPLibrary{Written: "modules/libphp.so", At: rhelLoadAt, File: rhelLib, Files: ParseModPHPPackages([]byte(rhelAnswer(nil, "8.3.6")))}, "",
			"names no PHP module, so Sifruno does not take the version of the package that installed " + rhelLib + " (LoadModule in " + rhelLoadAt + "), nor the one PHP built into that file. The old server's PHP-FPM programs are PHP 8.2, 8.3, more than one, so"},
	} {
		for _, s := range []ServerSite{
			{Server: "apache", ModPHP: rhelPHP + " line 42", modPHP: tc.lib.Major, Where: rhelBlog + " line 1"},
			{Server: "apache", PHPValue: htaccess.PHPINI{ModPHP: true}, modPHP: tc.lib.Major, Where: rhelBlog + " line 1"},
		} {
			s.ModPHPPackage(tc.lib)
			s.ResolvePHP(nil, fpm8283)
			if s.PHPSource != tc.source || len(s.Notes) != 1 || s.Notes[0].Part != "info" || s.Notes[0].Where != s.Where || !strings.Contains(s.Notes[0].Text, tc.note) {
				t.Errorf("%s (mod_php %q): source %q notes:\n%s\nwant %q %q", tc.name, s.ModPHP, s.PHPSource, items(s.Notes), tc.source, tc.note)
			}
			if tc.name == "rpm decided first" && strings.Contains(s.Notes[0].Text, "built into") {
				t.Errorf("rpm decided, and the note names the file's version: %s", s.Notes[0].Text)
			}
		}
	}
}

// ModPHPPackagesCommand itself, run on files laid out below a temporary
// root as on the old server (the same command with its folders moved
// there): through RHEL's /etc/httpd/modules link and in its folder, and in
// Debian's, it prints each file's distinct built-in versions, the digits
// and dots only, at most two and 16 characters each; a file holding none
// prints none; rpm is not asked about Debian's folder; a name with other
// characters is passed over; and it lists 16 files at most.
func TestModPHPPackagesCommandOnFiles(t *testing.T) {
	for _, p := range []string{"/bin/sh", "/usr/bin/readlink", "/usr/bin/grep", "/usr/bin/sort", "/usr/bin/head"} {
		if _, err := os.Stat(p); err != nil {
			t.Skipf("%s: %v", p, err)
		}
	}
	root := t.TempDir()
	write := func(file, text string) {
		t.Helper()
		at := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A library is binary: the string sits between NUL bytes and newlines.
	lib := func(versions ...string) string {
		text := "\x7fELF\x02\x01\x01\x00\x00\x00\n"
		for _, v := range versions {
			text += "\x00\x00" + modPHPHeader + v + "\x00Content-type: text/html\x00\n\x00"
		}
		return text
	}
	rhelDir := "/usr/lib64/httpd/modules"
	write(rhelDir+"/libphp.so", lib("8.3.6"))
	write(rhelDir+"/libphp5.so", lib("5.6.40", "5.4.16", "5.6.40"))
	write(rhelDir+"/libphp7.so", lib("7.4.3-4ubuntu2.29"))
	write(rhelDir+"/libphp74.so", lib())
	write(rhelDir+"/libphp80.so", lib("8.0.301234567890123"))
	write(rhelDir+"/libphp x.so", lib("8.1.1"))
	write(debianModPHPDir+"/libphp.so", lib("8.2.27"))
	if err := os.MkdirAll(filepath.Join(root, "/etc/httpd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../usr/lib64/httpd/modules", filepath.Join(root, "/etc/httpd/modules")); err != nil {
		t.Fatal(err)
	}
	run := func(root string) string {
		t.Helper()
		command := below(t, ModPHPPackagesCommand, root)
		if !strings.Contains(command, "case $f in "+debianModPHPDir+"/*)") {
			t.Fatalf("the command does not pass Debian's folder over for rpm: %s", command)
		}
		command = strings.ReplaceAll(command, "case $f in "+debianModPHPDir+"/*)", "case $f in "+root+debianModPHPDir+"/*)")
		out, err := exec.Command("/bin/sh", "-c", command).Output()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.ReplaceAll(string(out), root, "")
	}
	out := run(root)
	got := map[string][]string{}
	for _, f := range ParseModPHPPackages([]byte(out)) {
		got[f.Path+" "+f.Real] = f.Versions
	}
	want := map[string][]string{}
	for _, dir := range []string{"/etc/httpd/modules", rhelDir} {
		want[dir+"/libphp.so "+rhelDir+"/libphp.so"] = []string{"8.3.6"}
		want[dir+"/libphp5.so "+rhelDir+"/libphp5.so"] = []string{"5.4.16", "5.6.40"}
		want[dir+"/libphp7.so "+rhelDir+"/libphp7.so"] = []string{"7.4.3"}
		want[dir+"/libphp74.so "+rhelDir+"/libphp74.so"] = nil
		want[dir+"/libphp80.so "+rhelDir+"/libphp80.so"] = []string{"8.0.301234567890"}
	}
	want[debianModPHPDir+"/libphp.so "+debianModPHPDir+"/libphp.so"] = []string{"8.2.27"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("files:\n%v\nwant\n%v\nanswer:\n%s", got, want, out)
	}
	// Debian's file has its version line and nothing from rpm.
	if _, rest, ok := strings.Cut(out, "== "+debianModPHPDir+"/libphp.so "+debianModPHPDir+"/libphp.so\n"); !ok || rest != modPHPHeader+"8.2.27\n" {
		t.Errorf("Debian's file in the answer:\n%s", out)
	}

	// The extra version's file decides as PHP 7.4 with PHP 7's module.
	site := ServerSite{Server: "apache", ModPHP: rhelPHP + " line 42", modPHP: 7, Where: rhelBlog + " line 1"}
	site.ModPHPPackage(ModPHPLibrary{Written: "modules/libphp7.so", At: rhelLoadAt, File: "/etc/httpd/modules/libphp7.so", Major: 7, Files: ParseModPHPPackages([]byte(out))})
	if site.PHPSource != "php7.4-fpm" {
		t.Errorf("PHP 7.4.3-4ubuntu2.29: source %q notes:\n%s", site.PHPSource, items(site.Notes))
	}

	// 17 libraries: 16 are listed.
	many := t.TempDir()
	for i := range maxModPHPFiles + 1 {
		at := filepath.Join(many, "/usr/lib/httpd/modules", "libphp"+string(rune('a'+i))+".so")
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, []byte(lib("8.3.6")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out := run(many); strings.Count(out, "== ") != maxModPHPFiles || strings.Count(out, modPHPHeader) != maxModPHPFiles || strings.Contains(out, "libphpq.so") {
		t.Errorf("17 files:\n%s", out)
	}
}
