package sitesource

import (
	"fmt"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
	"sifruno/internal/sitemodel"
)

// lockedPHP lists what PHP_VALUE and PHP_ADMIN_VALUE carry together, as
// name=value@line, with " locked" after a setting PHP_ADMIN_VALUE set.
func lockedPHP(p htaccess.PHPINI) string {
	var out []string
	for _, s := range p.Settings {
		text := fmt.Sprintf("%s=%s@%s line %d", s.Name, s.Value, s.File, s.Line)
		if s.Admin {
			text += " locked"
		}
		out = append(out, text)
	}
	return strings.Join(out, ",")
}

// oldAdminNote is the start of the note PHP_ADMIN_VALUE had when it did
// not move.
const oldAdminNote = "PHP_ADMIN_VALUE holds settings only the server may set"

func TestPHPAdminValueCarriesLocked(t *testing.T) {
	for _, tc := range []struct {
		name, body, php string
		carried         string
	}{
		{"the server's, inherited", `fastcgi_param PHP_ADMIN_VALUE "memory_limit=512M";`, "",
			"memory_limit=512M@sites-enabled/example.com line 4 locked"},
		{"the PHP location's own", "", `include fastcgi_params; fastcgi_param PHP_ADMIN_VALUE "display_errors=off";`,
			"display_errors=off@sites-enabled/example.com line 7 locked"},
		{"the PHP location's last", "", `fastcgi_param PHP_ADMIN_VALUE "memory_limit=128M"; fastcgi_param PHP_ADMIN_VALUE "memory_limit=1G";`,
			"memory_limit=1G@sites-enabled/example.com line 7 locked"},
	} {
		c := phpValueServer(t, tc.body, tc.php)
		if got := lockedPHP(c.PHPValue); got != tc.carried {
			t.Errorf("%s: carried %q, want %q", tc.name, got, tc.carried)
		}
		notes := items(c.Notes)
		if tc.name == "the PHP location's last" {
			// The first line is the location's, and the later one took its
			// place.
			if !strings.Contains(notes, "line 7: This fastcgi_param PHP_ADMIN_VALUE is not carried: it never reached the website's PHP, because the PHP location hands PHP its own fastcgi_param lines (nginx then leaves the server's out) or a later PHP_ADMIN_VALUE takes its place.") {
				t.Errorf("%s: notes:\n%s", tc.name, notes)
			}
			continue
		}
		if strings.Contains(notes, "PHP_ADMIN_VALUE") || strings.Contains(notes, oldAdminNote) {
			t.Errorf("%s: notes:\n%s", tc.name, notes)
		}
	}
}

func TestPHPAdminValueWinsOverPHPValue(t *testing.T) {
	// Written before PHP_VALUE, applied after it all the same: PHP-FPM
	// applies PHP_ADMIN_VALUE second, whatever the lines' order.
	c := phpValueServer(t, "", "include fastcgi_params;\n fastcgi_param PHP_ADMIN_VALUE \"memory_limit=512M\";\n fastcgi_param PHP_VALUE \"memory_limit=128M\nmax_input_vars=3000\";")
	if got, want := lockedPHP(c.PHPValue), "memory_limit=512M@sites-enabled/example.com line 8 locked,max_input_vars=3000@sites-enabled/example.com line 9"; got != want {
		t.Fatalf("carried %q, want %q", got, want)
	}
	if notes := items(c.Notes); strings.Contains(notes, "PHP_VALUE") || strings.Contains(notes, "PHP_ADMIN_VALUE") {
		t.Fatalf("notes:\n%s", notes)
	}
	// A flag keeps its lock, and the server's PHP_VALUE reaches PHP beside
	// the server's PHP_ADMIN_VALUE: both are the server level's lines.
	c = phpValueServer(t, "fastcgi_param PHP_VALUE \"display_errors=on\";\n fastcgi_param PHP_ADMIN_VALUE \"display_errors=off\";", "")
	if len(c.PHPValue.Settings) != 1 {
		t.Fatalf("%+v", c.PHPValue)
	}
	if s := c.PHPValue.Settings[0]; s.Name != "display_errors" || s.Value != "off" || !s.Flag || !s.Admin || s.Line != 5 {
		t.Fatalf("%+v", s)
	}
}

func TestPHPAdminValueHiddenByTheLocationsOwnParams(t *testing.T) {
	const hidden = "line 4: This fastcgi_param PHP_ADMIN_VALUE is not carried: it never reached the website's PHP, because the PHP location hands PHP its own fastcgi_param lines (nginx then leaves the server's out) or a later PHP_ADMIN_VALUE takes its place."
	for _, tc := range []struct {
		name, php, carried string
	}{
		{"a fastcgi_param of another name", "fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;", ""},
		{"include fastcgi_params", "include fastcgi_params;", ""},
		// nginx hands on a level's lines by level, not by name: the
		// location's PHP_VALUE leaves the server's PHP_ADMIN_VALUE out.
		{"the location's own PHP_VALUE", `fastcgi_param PHP_VALUE "max_input_vars=3000";`, "max_input_vars=3000@sites-enabled/example.com line 7"},
	} {
		c := phpValueServer(t, `fastcgi_param PHP_ADMIN_VALUE "memory_limit=512M";`, tc.php)
		if got := lockedPHP(c.PHPValue); got != tc.carried {
			t.Errorf("%s: carried %q, want %q", tc.name, got, tc.carried)
		}
		if notes := items(c.Notes); !strings.Contains(notes, hidden) || strings.Count(notes, "PHP_ADMIN_VALUE is not carried") != 1 {
			t.Errorf("%s: notes:\n%s", tc.name, notes)
		}
	}
}

func TestPHPLocationsThatDifferCarryNoPHPAdminValue(t *testing.T) {
	list := servers(t, `server {
 server_name shop.example.com;
 root /var/www/shop;
 location ~ ^/admin/.*\.php$ { fastcgi_pass unix:/run/php/php8.2-fpm.sock; fastcgi_param PHP_VALUE "max_input_vars=3000"; fastcgi_param PHP_ADMIN_VALUE "memory_limit=1G"; }
 location ~ \.php$ { fastcgi_pass unix:/run/php/php8.2-fpm.sock; fastcgi_param PHP_VALUE "max_input_vars=3000"; fastcgi_param PHP_ADMIN_VALUE "memory_limit=256M"; }
}
`)
	c := ConvertNginx(list[0])
	// PHP_VALUE is the same in both, so it carries; PHP_ADMIN_VALUE is not.
	if got := lockedPHP(c.PHPValue); got != "max_input_vars=3000@sites-enabled/example.com line 4" {
		t.Fatalf("carried %q", got)
	}
	notes := items(c.Notes)
	const different = ": The PHP locations hand PHP different fastcgi_param PHP_ADMIN_VALUE settings, so none of them is carried; set them again in the website's PHP settings."
	if !strings.Contains(notes, "line 4"+different) || !strings.Contains(notes, "line 5"+different) || strings.Contains(notes, "PHP_VALUE") {
		t.Fatalf("notes:\n%s", notes)
	}
}

func TestPHPAdminValueWithoutPHPDidNothing(t *testing.T) {
	list := servers(t, "server {\n server_name shop.example.com;\n root /var/www/shop;\n fastcgi_param PHP_ADMIN_VALUE \"memory_limit=1G\";\n}\n")
	c := ConvertNginx(list[0])
	notes := items(c.Notes)
	if len(c.PHPValue.Settings) != 0 || !strings.Contains(notes, "line 4: This fastcgi_param PHP_ADMIN_VALUE is not carried: no location of the site hands requests to PHP, so it did nothing there.") || strings.Contains(notes, oldAdminNote) {
		t.Fatalf("%+v\n%s", c.PHPValue, notes)
	}
}

func TestHTTPPHPAdminValue(t *testing.T) {
	for _, tc := range []struct {
		name, before, after, server, php string
		more                             []string
		carried, note                    string
	}{
		{"written in the http block", `include fastcgi.conf; fastcgi_param PHP_ADMIN_VALUE "memory_limit=256M";`, "", "", "", nil,
			"memory_limit=256M@/etc/nginx/nginx.conf line 4 locked", ""},
		{"in a file the http block includes", "include conf.d/*.conf;", "", "", "",
			[]string{"/etc/nginx/conf.d/php.conf", "fastcgi_param PHP_VALUE \"memory_limit=128M\";\nfastcgi_param PHP_ADMIN_VALUE \"memory_limit=256M\";"},
			"memory_limit=256M@/etc/nginx/conf.d/php.conf line 2 locked", ""},
		{"beside the http block's PHP_VALUE", `fastcgi_param PHP_VALUE "max_input_vars=3000";`, `fastcgi_param PHP_ADMIN_VALUE "display_errors=off";`, "", "", nil,
			"max_input_vars=3000@/etc/nginx/nginx.conf line 4,display_errors=off@/etc/nginx/nginx.conf line 6 locked", ""},
		{"the location sets its own params", `fastcgi_param PHP_ADMIN_VALUE "memory_limit=256M";`, "", "", "include fastcgi_params;", nil,
			"", "/etc/nginx/nginx.conf line 4: This fastcgi_param PHP_ADMIN_VALUE in nginx's http block is not carried: the website's PHP location sets fastcgi_param lines of its own (include fastcgi_params sets some), so nginx leaves the http block's out; it never reached the website's PHP."},
		{"the server's PHP_VALUE leaves it out", `fastcgi_param PHP_ADMIN_VALUE "memory_limit=256M";`, "", `fastcgi_param PHP_VALUE "max_input_vars=3000";`, "", nil,
			"max_input_vars=3000@/etc/nginx/sites-enabled/shop line 5", "/etc/nginx/nginx.conf line 4: This fastcgi_param PHP_ADMIN_VALUE in nginx's http block is not carried: the website's server block sets fastcgi_param lines of its own, so nginx hands the PHP location those and leaves the http block's out; it never reached the website's PHP."},
		{"the server's PHP_ADMIN_VALUE leaves the http block's PHP_VALUE out", `fastcgi_param PHP_VALUE "memory_limit=128M";`, "", `fastcgi_param PHP_ADMIN_VALUE "memory_limit=256M";`, "", nil,
			"memory_limit=256M@/etc/nginx/sites-enabled/shop line 5 locked", "/etc/nginx/nginx.conf line 4: " + byServer},
	} {
		files := append([]string{"/etc/nginx/nginx.conf", mainConf(tc.before, tc.after), "/etc/nginx/sites-enabled/shop", phpSite("shop.example.com", tc.server, tc.php)}, tc.more...)
		s := siteNamed(t, dumpOf(t, files...), "shop.example.com")
		if got := lockedPHP(s.PHPValue); got != tc.carried {
			t.Errorf("%s: carried %q, want %q", tc.name, got, tc.carried)
		}
		notes := items(s.Notes)
		if tc.note == "" && (strings.Contains(notes, "PHP_ADMIN_VALUE") || strings.Contains(notes, "PHP_VALUE")) || !strings.Contains(notes, tc.note) {
			t.Errorf("%s: notes:\n%s", tc.name, notes)
		}
		if !s.Movable() {
			t.Errorf("%s: refused %s", tc.name, items(s.Refused))
		}
	}
}

func TestHTTPPHPAdminValueWhereTheBlockIsNotReadWhole(t *testing.T) {
	// The http block's PHP_VALUE after the include it could not read is
	// known, and carries; a PHP_ADMIN_VALUE the include may hold is not.
	s := siteNamed(t, dumpOf(t, "/etc/nginx/nginx.conf", mainConf("include /etc/nginx/extra.conf;", `fastcgi_param PHP_VALUE "memory_limit=256M";`),
		"/etc/nginx/sites-enabled/shop", phpSite("shop.example.com", "", "")), "shop.example.com")
	if got := lockedPHP(s.PHPValue); got != "memory_limit=256M@/etc/nginx/nginx.conf line 6" {
		t.Fatalf("carried %q", got)
	}
	notes := items(s.Notes)
	if !strings.Contains(notes, "/etc/nginx/nginx.conf line 4: include: the file it names is not in nginx -T's answer, so the fastcgi_param PHP_ADMIN_VALUE nginx's http block hands the website's PHP (a PHP location of the website sets no fastcgi_param of its own, and nor does its server block) is not known, and none from the http block is carried.") ||
		strings.Contains(notes, "PHP_VALUE") {
		t.Fatalf("notes:\n%s", notes)
	}
	// A PHP_ADMIN_VALUE before an include it could not read: what reached
	// PHP is not known.
	s = siteNamed(t, dumpOf(t, "/etc/nginx/nginx.conf", mainConf(`fastcgi_param PHP_ADMIN_VALUE "memory_limit=256M";`, "include /etc/nginx/extra.conf;"),
		"/etc/nginx/sites-enabled/shop", phpSite("shop.example.com", "", "")), "shop.example.com")
	notes = items(s.Notes)
	if lockedPHP(s.PHPValue) != "" || !strings.Contains(notes, "/etc/nginx/nginx.conf line 4: This fastcgi_param PHP_ADMIN_VALUE in nginx's http block is not carried: Sifruno could not read the http block whole after it (/etc/nginx/nginx.conf line 6), where a later PHP_ADMIN_VALUE may take its place") {
		t.Fatalf("carried %q, notes:\n%s", lockedPHP(s.PHPValue), notes)
	}
}

func TestPHPAdminValueNotesAndWarnings(t *testing.T) {
	c := phpValueServer(t, "", `fastcgi_param PHP_VALUE "auto_prepend_file=/var/www/shop/old.php
open_basedir=/var/www/shop";
 fastcgi_param PHP_ADMIN_VALUE "open_basedir=/var/www/shop
auto_prepend_file=/var/www/shop/wordfence-waf.php
upload_max_filesize=64M";`)
	if got := lockedPHP(c.PHPValue); got != "upload_max_filesize=64M@sites-enabled/example.com line 9 locked" {
		t.Fatalf("carried %q", got)
	}
	// Each line that does not carry names its own fastcgi_param.
	left := items(PHPValueItems(c.PHPValue))
	if want := "sites-enabled/example.com line 7: The PHP setting open_basedir (fastcgi_param PHP_VALUE) is not carried: open_basedir is a security setting this server keeps for itself; a website does not set it here.\n" +
		"sites-enabled/example.com line 9: The PHP setting open_basedir (fastcgi_param PHP_ADMIN_VALUE) is not carried: open_basedir is a security setting this server keeps for itself; a website does not set it here."; left != want {
		t.Fatalf("items:\n%s\nwant:\n%s", left, want)
	}
	// PHP ran PHP_ADMIN_VALUE's file, not PHP_VALUE's: one warning.
	if w := c.PHPValue.Warnings; len(w) != 1 || w[0].Line != 9 || !strings.Contains(w[0].Reason, "the old server's nginx handed PHP_ADMIN_VALUE to the website's PHP-FPM, which made PHP run a file before every script") {
		t.Fatalf("warnings %+v", w)
	}
	// The website model holds no lock, so the locked setting stays out
	// of it, with a note.
	var site sitemodel.Site
	c.Apply(&site)
	notes := items(site.NotCarried)
	if len(site.PHP.Settings) != 0 || !strings.Contains(notes, "sites-enabled/example.com line 9: The PHP setting upload_max_filesize (fastcgi_param PHP_ADMIN_VALUE) is one only the old server's administrator could set") ||
		!strings.Contains(notes, "auto_prepend_file") {
		t.Fatalf("%+v\n%s", site.PHP, notes)
	}
}

func TestBlocksThatDifferOnlyInTheLockRefuseTheSite(t *testing.T) {
	sites := dumpOf(t, "/etc/nginx/sites-enabled/shop",
		"server { listen 80; server_name shop.example.com; root /var/www/shop; location ~ \\.php$ { fastcgi_pass unix:/run/php/php8.3-fpm.sock; fastcgi_param PHP_VALUE \"memory_limit=256M\"; } }\n"+
			"server { listen 443 ssl; server_name shop.example.com; root /var/www/shop; location ~ \\.php$ { fastcgi_pass unix:/run/php/php8.3-fpm.sock; fastcgi_param PHP_ADMIN_VALUE \"memory_limit=256M\"; } }\n"+
			"server { listen 80; server_name blog.example.com; root /var/www/blog; location ~ \\.php$ { fastcgi_pass unix:/run/php/php8.3-fpm.sock; fastcgi_param PHP_ADMIN_VALUE \"memory_limit=256M\"; } }\n"+
			"server { listen 443 ssl; server_name blog.example.com; root /var/www/blog; location ~ \\.php$ { fastcgi_pass unix:/run/php/php8.3-fpm.sock; fastcgi_param PHP_ADMIN_VALUE \"memory_limit=256M\"; } }")
	if s := siteNamed(t, sites, "shop.example.com"); s.Movable() || !strings.Contains(items(s.Refused), "Another block for shop.example.com serves it from another folder or with other rules") {
		t.Fatalf("shop: refused %s", items(s.Refused))
	}
	if s := siteNamed(t, sites, "blog.example.com"); !s.Movable() || lockedPHP(s.PHPValue) != "memory_limit=256M@/etc/nginx/sites-enabled/shop line 3 locked" {
		t.Fatalf("blog: refused %s, carried %q", items(s.Refused), lockedPHP(s.PHPValue))
	}
}
