package sitesource

import (
	"fmt"
	"strings"
	"testing"
)

// dumpOf is nginx -T's answer for files, given as name and text in turn,
// read as ServerSites reads it.
func dumpOf(t *testing.T, files ...string) []ServerSite {
	t.Helper()
	var b strings.Builder
	b.WriteString("nginx: the configuration file /etc/nginx/nginx.conf syntax is ok\n")
	for i := 0; i+1 < len(files); i += 2 {
		fmt.Fprintf(&b, "# configuration file %s:\n%s\n", files[i], files[i+1])
	}
	parsed, err := ParseNginxDump([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	return ServerSites(parsed, nil, nil)
}

// mainConf is an nginx.conf whose http block holds before on line 4, the
// sites' include on line 5 and after on line 6.
func mainConf(before, after string) string {
	return "user www-data;\nevents { worker_connections 768; }\nhttp {\n" + before + "\ninclude /etc/nginx/sites-enabled/*;\n" + after + "\n}"
}

// phpSite is a site's file: server lines on line 5, and a PHP location
// whose own lines are on line 8.
func phpSite(domain, server, php string) string {
	return "server {\n listen 80;\n server_name " + domain + ";\n root /var/www/" + domain + ";\n" + server +
		"\n location ~ \\.php$ {\n  fastcgi_pass unix:/run/php/php8.3-fpm.sock;\n" + php + "\n }\n}"
}

// phpNotes counts the notes on PHP_VALUE lines.
func phpNotes(notes string) int {
	n := 0
	for _, line := range strings.Split(notes, "\n") {
		if strings.Contains(line, "PHP_VALUE") {
			n++
		}
	}
	return n
}

// carriedPHP lists what a site's PHP_VALUE carries, as name=value@where.
func carriedPHP(s ServerSite) string {
	var out []string
	for _, p := range s.PHPValue.Settings {
		out = append(out, fmt.Sprintf("%s=%s@%s line %d", p.Name, p.Value, p.File, p.Line))
	}
	return strings.Join(out, ",")
}

const (
	notCarriedHTTP = "This fastcgi_param PHP_VALUE in nginx's http block is not carried: "
	byLocation     = notCarriedHTTP + "the website's PHP location sets fastcgi_param lines of its own"
	byServer       = notCarriedHTTP + "the website's server block sets fastcgi_param lines of its own"
	byLater        = notCarriedHTTP + "a later fastcgi_param PHP_VALUE in the http block takes its place"
)

func TestHTTPPHPValueReachesAPHPLocationThatSetsNoParams(t *testing.T) {
	for _, tc := range []struct {
		name   string
		files  []string
		server string
		want   string
	}{
		{"written in the http block", []string{"/etc/nginx/nginx.conf", mainConf(`include fastcgi.conf; fastcgi_param PHP_VALUE "memory_limit=256M";`, "")},
			"", "memory_limit=256M@/etc/nginx/nginx.conf line 4"},
		{"after the servers", []string{"/etc/nginx/nginx.conf", mainConf("", `fastcgi_param PHP_VALUE "memory_limit=256M";`)},
			"", "memory_limit=256M@/etc/nginx/nginx.conf line 6"},
		{"in a file the http block includes", []string{"/etc/nginx/nginx.conf", mainConf("include conf.d/*.conf;", ""),
			"/etc/nginx/conf.d/php.conf", "fastcgi_index index.php;\nfastcgi_param PHP_VALUE \"upload_max_filesize=64M\npost_max_size=64M\";"},
			"", "upload_max_filesize=64M@/etc/nginx/conf.d/php.conf line 2,post_max_size=64M@/etc/nginx/conf.d/php.conf line 2"},
		{"at the top of the site's own file", []string{"/etc/nginx/nginx.conf", mainConf("", "")},
			"", "memory_limit=256M@/etc/nginx/sites-enabled/shop line 1"},
		{"past server lines that set no fastcgi_param", []string{"/etc/nginx/nginx.conf", mainConf(`fastcgi_param PHP_VALUE "memory_limit=256M";`, "")},
			"index index.php; access_log /var/log/nginx/shop.log;", "memory_limit=256M@/etc/nginx/nginx.conf line 4"},
	} {
		site := phpSite("shop.example.com", tc.server, "")
		if tc.name == "at the top of the site's own file" {
			site = "fastcgi_param PHP_VALUE \"memory_limit=256M\";\n" + site
		}
		s := siteNamed(t, dumpOf(t, append(tc.files, "/etc/nginx/sites-enabled/shop", site)...), "shop.example.com")
		if got := carriedPHP(s); got != tc.want {
			t.Errorf("%s: carried %q, want %q", tc.name, got, tc.want)
		}
		if notes := items(s.Notes); strings.Contains(notes, "PHP_VALUE") || !s.Movable() {
			t.Errorf("%s: refused %s\nnotes:\n%s", tc.name, items(s.Refused), notes)
		}
	}
}

func TestHTTPPHPValueStopsWhereTheSiteSetsParams(t *testing.T) {
	main := mainConf(`fastcgi_param PHP_VALUE "memory_limit=256M";`, "")
	for _, tc := range []struct {
		name, server, php, want, note string
	}{
		{"the location includes fastcgi_params", "", "include fastcgi_params;", "", byLocation},
		{"the location includes Debian's snippet", "", "include snippets/fastcgi-php.conf;", "", byLocation},
		{"the location sets a fastcgi_param", "", "fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;", "", byLocation},
		{"the location sets its own PHP_VALUE", "", `include fastcgi_params; fastcgi_param PHP_VALUE "memory_limit=64M";`,
			"memory_limit=64M@/etc/nginx/sites-enabled/shop line 8", byLocation},
		{"the server sets a fastcgi_param that is not PHP_VALUE", "fastcgi_param HTTPS on;", "", "", byServer},
		{"the server includes fastcgi_params", "include fastcgi_params;", "", "", byServer},
		{"the server's own PHP_VALUE", `fastcgi_param PHP_VALUE "memory_limit=512M";`, "",
			"memory_limit=512M@/etc/nginx/sites-enabled/shop line 5", byServer},
	} {
		s := siteNamed(t, dumpOf(t, "/etc/nginx/nginx.conf", main, "/etc/nginx/sites-enabled/shop", phpSite("shop.example.com", tc.server, tc.php)), "shop.example.com")
		if got := carriedPHP(s); got != tc.want {
			t.Errorf("%s: carried %q, want %q", tc.name, got, tc.want)
		}
		notes := items(s.Notes)
		if !strings.Contains(notes, "/etc/nginx/nginx.conf line 4: "+tc.note) || phpNotes(notes) != 1 {
			t.Errorf("%s: notes:\n%s", tc.name, notes)
		}
	}
}

func TestHTTPLastPHPValueWins(t *testing.T) {
	sites := dumpOf(t, "/etc/nginx/nginx.conf", mainConf(`fastcgi_param PHP_VALUE "memory_limit=128M"; include conf.d/*.conf;`, `fastcgi_param PHP_VALUE "memory_limit=1G";`),
		"/etc/nginx/conf.d/php.conf", `fastcgi_param PHP_VALUE "memory_limit=256M";`,
		"/etc/nginx/sites-enabled/shop", phpSite("shop.example.com", "", ""))
	s := siteNamed(t, sites, "shop.example.com")
	if got := carriedPHP(s); got != "memory_limit=1G@/etc/nginx/nginx.conf line 6" {
		t.Fatalf("carried %q", got)
	}
	notes := items(s.Notes)
	if !strings.Contains(notes, "/etc/nginx/nginx.conf line 4: "+byLater) || !strings.Contains(notes, "/etc/nginx/conf.d/php.conf line 1: "+byLater) || phpNotes(notes) != 2 {
		t.Fatalf("notes:\n%s", notes)
	}
}

func TestHTTPPHPValueAcrossTheSitesOfOneHTTPBlock(t *testing.T) {
	sites := dumpOf(t, "/etc/nginx/nginx.conf", mainConf(`include fastcgi.conf; fastcgi_param PHP_VALUE "memory_limit=256M";`, ""),
		"/etc/nginx/sites-enabled/a", phpSite("a.example.com", "", ""),
		"/etc/nginx/sites-enabled/b", phpSite("b.example.com", "", "include fastcgi_params;"),
		"/etc/nginx/sites-enabled/c", "server { listen 80; server_name c.example.com; root /var/www/c; location / { try_files $uri $uri/ =404; } }",
		"/etc/nginx/sites-enabled/d", "server { listen 80; server_name d.example.com; return 301 https://$host$request_uri; }\n"+
			phpSite("d.example.com", "listen 443 ssl; ssl_certificate /etc/letsencrypt/live/d.example.com/fullchain.pem; ssl_certificate_key /etc/letsencrypt/live/d.example.com/privkey.pem;", ""),
		"/etc/nginx/sites-enabled/e", phpSite("e.example.com", "", "")+"\n"+phpSite("e.example.com", "listen 443 ssl;", "include fastcgi_params;"))
	want := map[string]string{
		"a.example.com": "memory_limit=256M@/etc/nginx/nginx.conf line 4",
		"b.example.com": "",
		"c.example.com": "",
		"d.example.com": "memory_limit=256M@/etc/nginx/nginx.conf line 4",
		"e.example.com": "memory_limit=256M@/etc/nginx/nginx.conf line 4",
	}
	for domain, carried := range want {
		s := siteNamed(t, sites, domain)
		if got := carriedPHP(s); got != carried {
			t.Errorf("%s: carried %q, want %q", domain, got, carried)
		}
		notes := items(s.Notes)
		switch domain {
		case "b.example.com":
			if !strings.Contains(notes, "/etc/nginx/nginx.conf line 4: "+byLocation) {
				t.Errorf("%s: notes:\n%s", domain, notes)
			}
		case "e.example.com":
			// The http block's PHP_VALUE reaches one of its blocks and not
			// the other, so what answers depends on how a visitor comes
			// in: refused, as blocks with other server-level PHP_VALUEs are
			// (TestBlocksWithOtherPHPValuesRefuseTheSite).
			if s.Movable() || !strings.Contains(items(s.Refused), "Another block for e.example.com serves it from another folder or with other rules") {
				t.Errorf("%s: refused %s", domain, items(s.Refused))
			}
		default:
			// A block with no PHP location (c's, d's http-to-https one)
			// says nothing of the http block's PHP_VALUE.
			if strings.Contains(notes, "PHP_VALUE") || !s.Movable() {
				t.Errorf("%s: refused %s\nnotes:\n%s", domain, items(s.Refused), notes)
			}
		}
	}
}

func TestHTTPPHPValueAmongPHPLocationsThatDiffer(t *testing.T) {
	main := mainConf(`include fastcgi.conf; fastcgi_param PHP_VALUE "memory_limit=256M";`, "")
	two := func(other string) ServerSite {
		return siteNamed(t, dumpOf(t, "/etc/nginx/nginx.conf", main, "/etc/nginx/sites-enabled/shop",
			"server {\n server_name shop.example.com;\n root /var/www/shop;\n location ~ ^/admin/.*\\.php$ { fastcgi_pass unix:/run/php/php8.3-fpm.sock; "+other+" }\n location ~ \\.php$ { fastcgi_pass unix:/run/php/php8.3-fpm.sock; }\n}"), "shop.example.com")
	}
	// One location takes the http block's, the other its own lines.
	s := two("include fastcgi_params;")
	if got, notes := carriedPHP(s), items(s.Notes); got != "" || !strings.Contains(notes, "/etc/nginx/nginx.conf line 4: The PHP locations hand PHP different fastcgi_param PHP_VALUE settings") {
		t.Fatalf("carried %q, notes:\n%s", got, notes)
	}
	// The other's own PHP_VALUE is the same setting, so it carries.
	s = two(`include fastcgi_params; fastcgi_param PHP_VALUE "memory_limit=256M";`)
	if got, notes := carriedPHP(s), items(s.Notes); got != "memory_limit=256M@/etc/nginx/sites-enabled/shop line 4" || strings.Contains(notes, "PHP_VALUE") {
		t.Fatalf("carried %q, notes:\n%s", got, notes)
	}
	// Another setting: none carries, and the http block's line says why.
	s = two(`include fastcgi_params; fastcgi_param PHP_VALUE "memory_limit=1G";`)
	notes := items(s.Notes)
	if carriedPHP(s) != "" || !strings.Contains(notes, "/etc/nginx/nginx.conf line 4: The PHP locations hand PHP different") || !strings.Contains(notes, "/etc/nginx/sites-enabled/shop line 4: The PHP locations hand PHP different") {
		t.Fatalf("carried %q, notes:\n%s", carriedPHP(s), notes)
	}
}

func TestHTTPPHPValueWhereTheBlockIsNotReadWhole(t *testing.T) {
	site := phpSite("shop.example.com", "", "")
	const unknown = "so the fastcgi_param PHP_VALUE nginx's http block hands the website's PHP (a PHP location of the website sets no fastcgi_param of its own, and nor does its server block) is not known, and none from the http block is carried."
	for _, tc := range []struct {
		name, before, after string
		more                []string
		want, where, note   string
	}{
		{"an include after it names a file the dump lacks", `fastcgi_param PHP_VALUE "memory_limit=256M";`, "include /etc/nginx/extra.conf;", nil,
			"", "/etc/nginx/nginx.conf line 6", "include: the file it names is not in nginx -T's answer, " + unknown},
		{"no PHP_VALUE, and an include the dump lacks", "include /etc/nginx/extra.conf;", "", nil,
			"", "/etc/nginx/nginx.conf line 4", "include: the file it names is not in nginx -T's answer, " + unknown},
		{"includes that nest too deep", `fastcgi_param PHP_VALUE "memory_limit=256M";`, "include /etc/nginx/loop.conf;", []string{"/etc/nginx/loop.conf", "include /etc/nginx/loop.conf;"},
			"", "/etc/nginx/loop.conf line 1", "include: includes nest more than 8 deep here, more than Sifruno reads, " + unknown},
		{"a file the dump lacks before the PHP_VALUE", "include /etc/nginx/extra.conf;", `fastcgi_param PHP_VALUE "memory_limit=256M";`, nil,
			"memory_limit=256M@/etc/nginx/nginx.conf line 6", "", ""},
		{"a mask that matches no file", `fastcgi_param PHP_VALUE "memory_limit=256M";`, "include /etc/nginx/none.d/*.conf;", nil,
			"memory_limit=256M@/etc/nginx/nginx.conf line 4", "", ""},
	} {
		files := append([]string{"/etc/nginx/nginx.conf", mainConf(tc.before, tc.after), "/etc/nginx/sites-enabled/shop", site}, tc.more...)
		s := siteNamed(t, dumpOf(t, files...), "shop.example.com")
		if got := carriedPHP(s); got != tc.want {
			t.Errorf("%s: carried %q, want %q", tc.name, got, tc.want)
		}
		notes := items(s.Notes)
		if tc.note == "" {
			if strings.Contains(notes, "PHP_VALUE") {
				t.Errorf("%s: notes:\n%s", tc.name, notes)
			}
			continue
		}
		if !strings.Contains(notes, tc.where+": "+tc.note) {
			t.Errorf("%s: notes lack %q:\n%s", tc.name, tc.note, notes)
		}
		if strings.Contains(tc.before, "PHP_VALUE") && !strings.Contains(notes, "/etc/nginx/nginx.conf line 4: "+notCarriedHTTP+"Sifruno could not read the http block whole after it ("+tc.where+")") {
			t.Errorf("%s: notes:\n%s", tc.name, notes)
		}
	}
	// What the site sets itself does not depend on the part not read.
	s := siteNamed(t, dumpOf(t, "/etc/nginx/nginx.conf", mainConf(`fastcgi_param PHP_VALUE "memory_limit=256M";`, "include /etc/nginx/extra.conf;"),
		"/etc/nginx/sites-enabled/shop", phpSite("shop.example.com", "", "include fastcgi_params;")), "shop.example.com")
	if notes := items(s.Notes); strings.Contains(notes, "is not known") || !strings.Contains(notes, byLocation) {
		t.Fatalf("notes:\n%s", notes)
	}
}

func TestHTTPBlockReadingIsBounded(t *testing.T) {
	main := mainConf(`fastcgi_param PHP_VALUE "memory_limit=256M";`, "include m/*.conf;")
	site := phpSite("shop.example.com", "", "")
	// Files that each include them all stop at the depth bound, and the
	// work stays bounded.
	files := []string{"/etc/nginx/nginx.conf", main, "/etc/nginx/sites-enabled/shop", site}
	for i := range 12 {
		files = append(files, fmt.Sprintf("/etc/nginx/m/%02d.conf", i), "include m/*.conf;")
	}
	s := siteNamed(t, dumpOf(t, files...), "shop.example.com")
	if notes := items(s.Notes); carriedPHP(s) != "" || !strings.Contains(notes, "/etc/nginx/m/00.conf line 1: include: includes nest more than 8 deep here") {
		t.Fatalf("carried %q, notes:\n%s", carriedPHP(s), notes)
	}
	// Files longer than the bound on lines read stop it there.
	files = []string{"/etc/nginx/nginx.conf", main, "/etc/nginx/sites-enabled/shop", site,
		"/etc/nginx/m/a.conf", strings.Repeat("gzip on;\n", 10000), "/etc/nginx/m/b.conf", strings.Repeat("gzip on;\n", 10000)}
	s = siteNamed(t, dumpOf(t, files...), "shop.example.com")
	if notes := items(s.Notes); carriedPHP(s) != "" || !strings.Contains(notes, ": gzip: nginx's http block, with its includes, holds more than 20000 lines, more than Sifruno reads") || !strings.Contains(notes, "after it (/etc/nginx/m/b.conf line ") {
		t.Fatalf("carried %q, notes:\n%s", carriedPHP(s), notes)
	}
}

func TestHTTPPHPValueNeedsOneHTTPBlock(t *testing.T) {
	site := phpSite("shop.example.com", "", "")
	// No http block in the dump, or two (nginx refuses a second), and
	// ConvertNginx, which has no dump: nothing from an http block.
	for _, files := range [][]string{
		{"/etc/nginx/sites-enabled/shop", site},
		{"/etc/nginx/nginx.conf", mainConf(`fastcgi_param PHP_VALUE "memory_limit=256M";`, ""), "/etc/nginx/other.conf", "http { }", "/etc/nginx/sites-enabled/shop", site},
	} {
		s := siteNamed(t, dumpOf(t, files...), "shop.example.com")
		if got, notes := carriedPHP(s), items(s.Notes); got != "" || strings.Contains(notes, "PHP_VALUE") {
			t.Errorf("carried %q, notes:\n%s", got, notes)
		}
	}
	f, err := ParseNginx("/etc/nginx/nginx.conf", []byte(`http { fastcgi_param PHP_VALUE "memory_limit=256M"; `+site+` }`))
	if err != nil {
		t.Fatal(err)
	}
	if c := ConvertNginx(f.Servers()[0]); len(c.PHPValue.Settings) != 0 || strings.Contains(items(c.Notes), "PHP_VALUE") {
		t.Fatalf("%+v %s", c.PHPValue, items(c.Notes))
	}
	// With the dump, the server inside the main file's http block takes it.
	s := siteNamed(t, ServerSites([]*NginxFile{f}, nil, nil), "shop.example.com")
	if got := carriedPHP(s); got != "memory_limit=256M@/etc/nginx/nginx.conf line 1" {
		t.Fatalf("carried %q", got)
	}
}
