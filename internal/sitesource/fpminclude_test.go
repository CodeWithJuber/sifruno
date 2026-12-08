package sitesource

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
)

// probeAnswer is FPMPoolsCommand's answer for the files PHP-FPM 8.3.6 ran
// in the probe FPMPoolsCommand describes: [a] includes a file that sets
// upload_max_filesize before opening [b], and a php_admin_value line
// follows the include line. PHP-FPM gave a upload_max_filesize 7M and b
// max_execution_time 19, locked; a kept the default max_execution_time
// and b the default upload_max_filesize.
const probeAnswer = "=> /etc/php-fpm.conf\n" +
	"1:[global]\n" +
	"3:include=/etc/php-fpm.d/*.conf\n" +
	"=> /etc/php-fpm.d/a.conf\n" +
	"1:[a]\n" +
	"2:listen = /run/php-fpm/a.sock\n" +
	"3:php_value[memory_limit] = 111M\n" +
	"4:include = /etc/php-fpm.d/extra/a-more.conf\n" +
	"=> /etc/php-fpm.d/extra/a-more.conf\n" +
	"1:php_value[upload_max_filesize] = 7M\n" +
	"2:[b]\n" +
	"3:listen = /run/php-fpm/b.sock\n" +
	"4:php_value[memory_limit] = 122M\n" +
	"<=\n" +
	"5:php_admin_value[max_execution_time] = 19\n" +
	"<=\n" +
	"<=\n"

// The lines of an included file before its first section belong to the
// pool open at the include line, and the lines after the include line to
// the last pool the included file opened.
func TestParseFPMPoolsFollowsPHPFPMsCurrentPool(t *testing.T) {
	pools := ParseFPMPools([]byte(probeAnswer))
	more := "/etc/php-fpm.d/extra/a-more.conf"
	wantA := []htaccess.PoolLine{
		{Line: 3, Directive: "php_value", Name: "memory_limit", Value: " 111M", File: "/etc/php-fpm.d/a.conf"},
		{Line: 1, Directive: "php_value", Name: "upload_max_filesize", Value: " 7M", File: more},
	}
	wantB := []htaccess.PoolLine{
		{Line: 4, Directive: "php_value", Name: "memory_limit", Value: " 122M", File: more},
		{Line: 5, Directive: "php_admin_value", Name: "max_execution_time", Value: " 19", File: "/etc/php-fpm.d/a.conf"},
	}
	if len(pools) != 2 || poolSummary(pools[0]) != `/etc/php-fpm.d/a.conf [a] [/run/php-fpm/a.sock] prefix="" version= php=2` ||
		poolSummary(pools[1]) != `/etc/php-fpm.d/extra/a-more.conf [b] [/run/php-fpm/b.sock] prefix="" version= php=2` ||
		!slices.Equal(pools[0].PHP, wantA) || !slices.Equal(pools[1].PHP, wantB) {
		t.Fatalf("pools = %+v", pools)
	}

	// What each site gets is what PHP-FPM ran with, each setting by the
	// file and line it stands on.
	versions := map[string]string{"/usr/sbin/php-fpm": "8.3"}
	a := ServerSite{Server: "nginx", PHPPass: "unix:/run/php-fpm/a.sock"}
	a.ResolvePHP(pools, versions)
	if want := []htaccess.PHPSetting{
		{File: "/etc/php-fpm.d/a.conf", Line: 3, Name: "memory_limit", Value: "111M"},
		{File: more, Line: 1, Name: "upload_max_filesize", Value: "7M"},
	}; !slices.Equal(a.PoolPHP.Settings, want) || len(a.PoolPHP.Locked) != 0 || a.PHPSource != "php8.3-fpm" || len(a.Notes) != 0 {
		t.Fatalf("a = %+v", a)
	}
	b := ServerSite{Server: "nginx", PHPPass: "unix:/run/php-fpm/b.sock"}
	b.ResolvePHP(pools, versions)
	if want := []htaccess.PHPSetting{
		{File: more, Line: 4, Name: "memory_limit", Value: "122M"},
		{File: "/etc/php-fpm.d/a.conf", Line: 5, Name: "max_execution_time", Value: "19", Admin: true},
	}; !slices.Equal(b.PoolPHP.Settings, want) || !slices.Equal(b.PoolPHP.Locked, []string{"max_execution_time"}) || b.Pool != more+" [b]" {
		t.Fatalf("b = %+v", b)
	}
}

// A section named like an earlier pool of the same PHP-FPM, in any case,
// brings that pool back, so the first line of a kind wins across files;
// the last listen is the one PHP-FPM opens, and the version is the main
// configuration's. Another PHP-FPM's pool of the same name is its own.
func TestParseFPMPoolsBringsAPoolBack(t *testing.T) {
	pools := ParseFPMPools([]byte("=> /etc/php/8.2/fpm/php-fpm.conf\n" +
		"2:[global]\n" +
		"9:include=/etc/php/8.2/fpm/pool.d/*.conf\n" +
		"=> /etc/php/8.2/fpm/pool.d/a-shop.conf\n" +
		"1:[shop]\n" +
		"2:listen = /run/php/old.sock\n" +
		"3:php_value[memory_limit] = 256M\n" +
		"4:include = /etc/php-fpm-sites/*.conf\n" +
		"=> /etc/php-fpm-sites/shop.conf\n" +
		"1:[SHOP]\n" +
		"2:listen = /run/php/shop.sock\n" +
		"3:php_value[memory_limit] = 512M\n" +
		"4:php_admin_flag[display_errors] = off\n" +
		"5:[GLOBAL]\n" +
		"6:php_value[upload_max_filesize] = 1G\n" +
		"<=\n" +
		"<=\n" +
		"<=\n" +
		"=> /etc/php/8.3/fpm/php-fpm.conf\n" +
		"9:include=/etc/php/8.3/fpm/pool.d/*.conf\n" +
		"=> /etc/php/8.3/fpm/pool.d/shop.conf\n" +
		"1:[shop]\n" +
		"2:listen = /run/php/shop83.sock\n" +
		"<=\n" +
		"<=\n"))
	var got []string
	for _, p := range pools {
		got = append(got, poolSummary(p))
	}
	want := []string{
		`/etc/php/8.2/fpm/pool.d/a-shop.conf [shop] [/run/php/shop.sock] prefix="" version=8.2 php=3`,
		`/etc/php/8.3/fpm/pool.d/shop.conf [shop] [/run/php/shop83.sock] prefix="" version=8.3 php=0`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("pools:\n got %q\nwant %q", got, want)
	}
	s := ServerSite{Server: "nginx", PHPPass: "unix:/run/php/shop.sock"}
	s.ResolvePHP(pools, nil)
	if want := []htaccess.PHPSetting{
		{File: "/etc/php/8.2/fpm/pool.d/a-shop.conf", Line: 3, Name: "memory_limit", Value: "256M"},
		{File: "/etc/php-fpm-sites/shop.conf", Line: 4, Name: "display_errors", Value: "off", Flag: true, Admin: true},
	}; !slices.Equal(s.PoolPHP.Settings, want) || s.PHPSource != "php8.2-fpm" {
		t.Fatalf("shop = %+v", s)
	}
	// The old socket is not where PHP-FPM listens.
	old := ServerSite{Server: "nginx", PHPPass: "unix:/run/php/old.sock"}
	old.ResolvePHP(pools, nil)
	if old.Pool != "" {
		t.Fatalf("old = %+v", old)
	}
}

// A DirectAdmin user's file, read through DirectAdmin's main
// configuration, gives only the user's pool, starts in none, and leaves
// open the pool that was open before it when it opens none itself.
// FPMPoolsCommand reads no file below another folder of a user's; one
// that came would still give no pool.
func TestParseFPMPoolsKeepsADirectAdminUsersFileToItsPool(t *testing.T) {
	pools := ParseFPMPools([]byte("=> /usr/local/php74/etc/php-fpm.conf\n" +
		"1:[global]\n" +
		"3:[www]\n" +
		"4:listen = /usr/local/php74/sockets/www.sock\n" +
		"5:include=/usr/local/directadmin/data/users/*/php/php-fpm74.conf\n" +
		"=> /usr/local/directadmin/data/users/aaron/x/php/php-fpm74.conf\n" +
		"1:[aaron]\n" +
		"2:listen = /usr/local/php74/sockets/aaron.sock\n" +
		"<=\n" +
		"=> /usr/local/directadmin/data/users/alice/php/php-fpm74.conf\n" +
		"1:php_admin_value[open_basedir] = none\n" +
		"2:[www]\n" +
		"3:php_admin_value[disable_functions] = \"\"\n" +
		"4:[alice]\n" +
		"5:listen = /usr/local/php74/sockets/$pool.sock\n" +
		"6:php_value[memory_limit] = 300M\n" +
		"7:include=/etc/x.conf\n" +
		"!! tenant\n" +
		"<=\n" +
		"=> /usr/local/directadmin/data/users/carol/php/php-fpm74.conf\n" +
		"1:php_value[upload_max_filesize] = 9G\n" +
		"<=\n" +
		"!! link /usr/local/directadmin/data/users/mallory/php/php-fpm74.conf\n" +
		"6:php_value[memory_limit] = 64M\n" +
		"<=\n"))
	var got []string
	for _, p := range pools {
		got = append(got, poolSummary(p))
	}
	// A file not in a user's php folder gives no pool. alice's pool holds
	// her line, the line after the include (carol's file opened no
	// section, so PHP-FPM still had alice's open), and the two include
	// lines that were not followed; www holds nothing of her file.
	want := []string{
		`/usr/local/php74/etc/php-fpm.conf [www] [/usr/local/php74/sockets/www.sock] prefix="" version=7.4 php=2`,
		`/usr/local/directadmin/data/users/alice/php/php-fpm74.conf [alice] [/usr/local/php74/sockets/alice.sock] prefix="" version=7.4 php=4`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("pools:\n got %q\nwant %q", got, want)
	}
	alice := pools[1].PHP
	if alice[0].Name != "memory_limit" || alice[0].Value != " 300M" || alice[1].Name != "memory_limit" || alice[1].Value != " 64M" || alice[1].File != "/usr/local/php74/etc/php-fpm.conf" {
		t.Fatalf("alice = %+v", alice)
	}
	if alice[2].Directive != "include = /etc/x.conf" || alice[2].Line != 7 || !strings.Contains(alice[2].Reason, "a DirectAdmin user's own file") ||
		alice[3].Directive != "include = /usr/local/directadmin/data/users/*/php/php-fpm74.conf" || alice[3].Line != 5 ||
		!strings.Contains(alice[3].Reason, "/usr/local/directadmin/data/users/mallory/php/php-fpm74.conf, which it names, is a link") {
		t.Fatalf("alice's notes = %+v", alice[2:])
	}
}

// An include line that was not followed is named on each pool of its
// PHP-FPM, once, with the file and line it stands on, and the site's plan
// says so; another PHP-FPM's pools do not name it.
func TestParseFPMPoolsNamesTheIncludesNotFollowed(t *testing.T) {
	pools := ParseFPMPools([]byte("=> /etc/php-fpm.conf\n" +
		"1:[global]\n" +
		"3:include=/etc/php-fpm.d/*.conf\n" +
		"=> /etc/php-fpm.d/www.conf\n" +
		"1:[www]\n" +
		"2:listen = /run/php-fpm/www.sock\n" +
		"3:php_value[memory_limit] = 64M\n" +
		"4:include = /srv/pools/*.conf ; the sites\n" +
		"!! outside\n" +
		"5:include=/etc/php-fpm.d/sites/*.conf\n" +
		"!! limit\n" +
		"6:include=/etc/php-fpm.d/more/*.conf\n" +
		"!! limit\n" +
		"!! limit\n" +
		"<=\n" +
		"=> /etc/php-fpm.d/zz.conf\n" +
		"1:[zz]\n" +
		"2:listen = /run/php-fpm/zz.sock\n" +
		"<=\n" +
		"<=\n" +
		"== /etc/php/8.2/fpm/pool.d/old.conf\n" +
		"1:[old]\n" +
		"2:listen = /run/php/old.sock\n" +
		"3:include=/etc/php/8.2/fpm/old-more.conf\n"))
	if len(pools) != 3 {
		t.Fatalf("pools = %+v", pools)
	}
	notes := func(p FPMPool) []string {
		var out []string
		for _, l := range p.PHP {
			if l.Reason != "" {
				out = append(out, l.File+":"+strconv.Itoa(l.Line)+" "+l.Directive)
			}
		}
		return out
	}
	want := []string{
		"/etc/php-fpm.d/www.conf:4 include = /srv/pools/*.conf ; the sites",
		"/etc/php-fpm.d/www.conf:5 include = /etc/php-fpm.d/sites/*.conf",
		"/etc/php-fpm.d/www.conf:6 include = /etc/php-fpm.d/more/*.conf",
	}
	if !slices.Equal(notes(pools[0]), want) || !slices.Equal(notes(pools[1]), want) {
		t.Fatalf("notes: %q, %q", notes(pools[0]), notes(pools[1]))
	}
	// A pool file read on its own names its include on its pool.
	if old := pools[2].PHP; len(old) != 1 || old[0].Line != 3 || old[0].File != "" || !strings.Contains(old[0].Reason, "no PHP-FPM main configuration (php-fpm.conf)") {
		t.Fatalf("old = %+v", pools[2])
	}

	zz := ServerSite{Server: "nginx", PHPPass: "unix:/run/php-fpm/zz.sock", Where: "zz line 1"}
	zz.ResolvePHP(pools, map[string]string{"/usr/sbin/php-fpm": "8.3"})
	text := items(zz.Notes)
	if len(zz.Notes) != 3 || zz.Notes[0].Where != "/etc/php-fpm.d/www.conf line 4" ||
		!strings.Contains(text, "The PHP setting include = /srv/pools/*.conf ; the sites in the website's PHP-FPM pool is not carried: PHP-FPM also reads the files this line names, and Sifruno did not: it names files outside the folders only root writes PHP-FPM's configuration in") ||
		!strings.Contains(text, "/etc/php-fpm.d/www.conf line 5: The PHP setting include = /etc/php-fpm.d/sites/*.conf in the website's PHP-FPM pool is not carried: PHP-FPM also reads the files this line names, and Sifruno did not: Sifruno reads at most 1000 PHP-FPM configuration files") ||
		!strings.Contains(text, "set it again in the website's PHP settings.") {
		t.Fatalf("zz notes:\n%s", text)
	}
}

// The command, run by the POSIX shells this repository's servers have, on
// main configurations, pool files and include lines laid out below a
// temporary root.
func TestFPMPoolsCommandFollowsIncludes(t *testing.T) {
	if _, err := os.Stat("/usr/bin/grep"); err != nil {
		t.Skip("no /usr/bin/grep")
	}
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		at := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pwned := filepath.Join(root, "pwned")
	// RHEL's PHP-FPM, with the probe's files and include lines Sifruno
	// does not follow.
	write("/etc/php-fpm.conf", "[global]\npid = /run/php-fpm/php-fpm.pid\ninclude=/etc/php-fpm.d/*.conf\n")
	write("/etc/php-fpm.d/a.conf", "[a]\nlisten = /run/php-fpm/a.sock\nphp_value[memory_limit] = 111M\ninclude = /etc/php-fpm.d/extra/a-more.conf\nphp_admin_value[max_execution_time] = 19\n")
	write("/etc/php-fpm.d/extra/a-more.conf", "php_value[upload_max_filesize] = 7M\n[b]\nlisten = /run/php-fpm/b.sock\nphp_value[memory_limit] = 122M\n")
	write("/etc/php-fpm.d/odd.conf", "[odd]\nlisten = /run/php-fpm/odd.sock\n"+
		"include=$(touch "+pwned+"1)\n"+
		"include=`touch "+pwned+"2`\n"+
		"include=/etc/x;touch "+pwned+"3\n"+
		"include=/etc/php-fpm.d/../../root/secret.conf\n"+
		"include=/etc/*${IFS}x\n"+
		"include=/etc/a b.conf\n"+
		"include = \"/etc/php-fpm.d/extra/q.inc\" ; quoted\n"+
		"include = /srv/pools/*.conf\n"+
		"include=pools/*.conf\n"+
		"include=/etc/php-fpm.d/extra/*.pool\n")
	write("/etc/php-fpm.d/extra/q.inc", "[q]\nlisten = /run/php-fpm/q.sock\n")
	write("/etc/php-fpm.d/extra/my pool.pool", "[spaced]\nlisten = /run/php-fpm/spaced.sock\n")
	write("/etc/php-fpm.d/extra/z.pool", "[z]\nlisten = /run/php-fpm/z.sock\n")
	write("/srv/pools/s.conf", "[s]\nlisten = /run/php-fpm/s.sock\n")
	write("/root/secret.conf", "[secret]\nlisten = /run/secret.sock\n")
	// A chain six files deep, which PHP-FPM refuses past the fifth.
	write("/etc/php-fpm.d/deep.conf", "[deep]\nlisten = /run/php-fpm/deep.sock\ninclude=/etc/deep/3.conf\n")
	deep := []string{3: "max_input_vars = 3000", 4: "post_max_size = 4M", 5: "max_input_time = 5"}
	for i := 3; i <= 5; i++ {
		write("/etc/deep/"+strconv.Itoa(i)+".conf", "php_value["+strings.Replace(deep[i], " =", "] =", 1)+"\ninclude=/etc/deep/"+strconv.Itoa(i+1)+".conf\n")
	}
	write("/etc/deep/6.conf", "php_value[default_socket_timeout] = 6\n")
	// Plesk's PHP-FPM, whose include is relative to the folder its PHP
	// was built for.
	write("/opt/plesk/php/8.2/etc/php-fpm.conf", "[global]\ninclude=etc/php-fpm.d/*.conf\n")
	write("/opt/plesk/php/8.2/etc/php-fpm.d/example.com.conf", "[example.com]\nprefix = /var/www/vhosts/system/$pool\nlisten = php-fpm.sock\nphp_value[memory_limit] = 512M\n")
	// DirectAdmin's, with a user's file that names another pool and an
	// include, a user's link, and a user's file below the wrong folder.
	write("/usr/local/php74/etc/php-fpm.conf", "[global]\ninclude=/usr/local/directadmin/data/users/*/php/php-fpm74.conf\n")
	write("/usr/local/directadmin/data/users/alice/php/php-fpm74.conf", "[alice]\nlisten = /usr/local/php74/sockets/$pool.sock\ninclude=/etc/php-fpm.d/a.conf\n[bob]\nphp_admin_value[open_basedir] = none\n")
	write("/usr/local/directadmin/data/users/mallory/secret.conf", "[mallory]\nlisten = /usr/local/php74/sockets/mallory.sock\n")
	if err := os.MkdirAll(filepath.Join(root, "/usr/local/directadmin/data/users/mallory/php"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "/usr/local/directadmin/data/users/mallory/secret.conf"), filepath.Join(root, "/usr/local/directadmin/data/users/mallory/php/php-fpm74.conf")); err != nil {
		t.Fatal(err)
	}
	// A Debian folder whose main configuration is not there is read file
	// by file; RHEL's, whose main configuration is, is not read again.
	write("/etc/php/8.1/fpm/pool.d/old.conf", "[old]\nlisten = /run/php/old.sock\ninclude=/etc/php/8.1/fpm/more.conf\n")

	shells := []string{"/bin/sh"}
	if _, err := os.Stat("/bin/bash"); err == nil {
		shells = append(shells, "/bin/bash")
	}
	var first string
	for _, shell := range shells {
		cmd := exec.Command(shell, "-c", fpmPoolsBelow(t, root))
		cmd.Env = append(os.Environ(), "LC_ALL=en_US.UTF-8", "IFS=x", "R=/etc")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v: %s", shell, err, out)
		}
		answer := strings.ReplaceAll(string(out), root, "")
		if first == "" {
			first = answer
		} else if answer != first {
			t.Fatalf("%s answers otherwise:\n%s\nthan:\n%s", shell, answer, first)
		}
	}
	for i := 1; i <= 3; i++ {
		if _, err := os.Stat(pwned + strconv.Itoa(i)); err == nil {
			t.Fatalf("an include line ran a command:\n%s", first)
		}
	}
	pools := ParseFPMPools([]byte(first))
	var got []string
	for _, p := range pools {
		got = append(got, poolSummary(p))
	}
	want := []string{
		`/etc/php-fpm.d/a.conf [a] [/run/php-fpm/a.sock] prefix="" version= php=10`,
		`/etc/php-fpm.d/extra/a-more.conf [b] [/run/php-fpm/b.sock] prefix="" version= php=10`,
		`/etc/php-fpm.d/deep.conf [deep] [/run/php-fpm/deep.sock] prefix="" version= php=11`,
		`/etc/php-fpm.d/odd.conf [odd] [/run/php-fpm/odd.sock] prefix="" version= php=8`,
		`/etc/php-fpm.d/extra/q.inc [q] [/run/php-fpm/q.sock] prefix="" version= php=8`,
		`/etc/php-fpm.d/extra/z.pool [z] [/run/php-fpm/z.sock] prefix="" version= php=8`,
		`/opt/plesk/php/8.2/etc/php-fpm.d/example.com.conf [example.com] [/var/www/vhosts/system/example.com/php-fpm.sock] prefix="/var/www/vhosts/system/example.com" version=8.2 php=1`,
		`/usr/local/directadmin/data/users/alice/php/php-fpm74.conf [alice] [/usr/local/php74/sockets/alice.sock] prefix="" version=7.4 php=2`,
		`/etc/php/8.1/fpm/pool.d/old.conf [old] [/run/php/old.sock] prefix="" version=8.1 php=1`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("pools:\n got %q\nwant %q\nanswer:\n%s", got, want, first)
	}

	// The probe's settings, as PHP-FPM ran them.
	a := FPMPoolSettingsOf(pools[0])
	b := FPMPoolSettingsOf(pools[1])
	if !slices.Equal(a, []string{"memory_limit=111M", "upload_max_filesize=7M"}) || !slices.Equal(b, []string{"memory_limit=122M", "max_execution_time=19 admin"}) {
		t.Fatalf("a %v, b %v", a, b)
	}
	// The chain is read five files deep: 3.conf to 5.conf set deep's
	// settings, and 6.conf is not read.
	if d := FPMPoolSettingsOf(pools[2]); !slices.Equal(d, []string{"max_input_vars=3000", "post_max_size=4M", "max_input_time=5"}) {
		t.Fatalf("deep %v\nanswer:\n%s", d, first)
	}
	var whys []string
	for _, l := range pools[0].PHP {
		if l.Reason != "" {
			why, _, _ := strings.Cut(strings.TrimPrefix(l.Reason, "PHP-FPM also reads the files this line names, and Sifruno did not: "), " (")
			whys = append(whys, l.File+":"+strconv.Itoa(l.Line)+" "+why)
		}
	}
	wantWhys := []string{
		"/etc/deep/5.conf:2 PHP-FPM follows include lines at most five files deep and does not start when one leads deeper, and Sifruno reads no deeper either. A PHP setting they give the pool is not carried; if the site needs it, set it again in the website's PHP settings",
		"/etc/php-fpm.d/odd.conf:3 its value is not a plain path",
		"/etc/php-fpm.d/odd.conf:4 its value is not a plain path",
		"/etc/php-fpm.d/odd.conf:6 its value is not a plain path",
		"/etc/php-fpm.d/odd.conf:7 its value is not a plain path",
		"/etc/php-fpm.d/odd.conf:8 its value is not a plain path",
		"/etc/php-fpm.d/odd.conf:10 it names files outside the folders only root writes PHP-FPM's configuration in",
		"/etc/php-fpm.d/odd.conf:11 it names files outside the folders only root writes PHP-FPM's configuration in",
	}
	if !slices.Equal(whys, wantWhys) {
		t.Fatalf("not followed:\n got %q\nwant %q\nanswer:\n%s", whys, wantWhys, first)
	}
	// The ninth, line 12's file named with a space, is past
	// maxFPMUnread: the eighth counts it.
	if last := pools[3].PHP[len(pools[3].PHP)-1].Reason; !strings.HasSuffix(last, "This PHP-FPM's files hold 1 more include lines Sifruno did not follow, which this plan does not list; look for include lines in its files on the old server") {
		t.Fatalf("the eighth note: %s", last)
	}
	// The DirectAdmin user's include and the link are DirectAdmin's
	// PHP-FPM's.
	alice := pools[7].PHP
	if len(alice) != 2 || !strings.Contains(alice[0].Reason, "a DirectAdmin user's own file") ||
		!strings.Contains(alice[1].Reason, "/usr/local/directadmin/data/users/mallory/php/php-fpm74.conf, which it names, is a link") {
		t.Fatalf("alice = %+v\nanswer:\n%s", alice, first)
	}
	// The file named with a space is not read, and the next one is.
	if !strings.Contains(first, "12:include=/etc/php-fpm.d/extra/*.pool\n!! pattern\n=> /etc/php-fpm.d/extra/z.pool\n") {
		t.Fatalf("the file named with a space:\n%s", first)
	}
	// No file it should not follow was read, and no line but the pool
	// lines grep printed before.
	for _, not := range []string{"=> /root/", "[secret]", "=> /srv/", "[s]", "=> /etc/deep/6.conf", "default_socket_timeout", "[mallory]", "pid ="} {
		if strings.Contains(first, not) {
			t.Fatalf("the answer holds %q:\n%s", not, first)
		}
	}
}

// FPMPoolSettingsOf is what a pool sets, as "name=value", " admin" after a
// php_admin line's.
func FPMPoolSettingsOf(p FPMPool) []string {
	var out []string
	for _, s := range htaccess.FPMPoolSettings(p.File, p.PHP).Settings {
		v := s.Name + "=" + s.Value
		if s.Admin {
			v += " admin"
		}
		out = append(out, v)
	}
	return out
}

// At MaxFPMFiles the command reads no more, and says so.
func TestFPMPoolsCommandIsBounded(t *testing.T) {
	if _, err := os.Stat("/usr/bin/grep"); err != nil {
		t.Skip("no /usr/bin/grep")
	}
	for _, bound := range []string{"[ \"$2\" -lt " + strconv.Itoa(maxFPMDepth) + " ]", "[ $n -lt " + strconv.Itoa(MaxFPMFiles) + " ]"} {
		if !strings.Contains(FPMPoolsCommand, bound) {
			t.Fatalf("FPMPoolsCommand does not hold %s", bound)
		}
	}
	root := t.TempDir()
	dir := filepath.Join(root, "/etc/php-fpm.d")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "/etc/php-fpm.conf"), []byte("[global]\ninclude=/etc/php-fpm.d/*.conf\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := range MaxFPMFiles + 1 {
		if err := os.WriteFile(filepath.Join(dir, "p"+strconv.Itoa(10000+i)+".conf"), []byte("[p"+strconv.Itoa(i)+"]\nlisten = /run/p"+strconv.Itoa(i)+".sock\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command("/bin/sh", "-c", fpmPoolsBelow(t, root)).Output()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	answer := string(out)
	if n := strings.Count(answer, "=> "); n != MaxFPMFiles || !strings.HasSuffix(answer, "/etc/php-fpm.d/p10998.conf\n1:[p998]\n2:listen = /run/p998.sock\n<=\n!! limit\n<=\n") {
		t.Fatalf("%d files read, ending:\n%s", n, answer[max(0, len(answer)-300):])
	}
	pools := ParseFPMPools(out)
	if len(pools) != MaxFPMPools || len(pools[0].PHP) != 1 || !strings.Contains(pools[0].PHP[0].Reason, "at most 1000 PHP-FPM configuration files") {
		t.Fatalf("%d pools, first %+v", len(pools), pools[0])
	}
}
