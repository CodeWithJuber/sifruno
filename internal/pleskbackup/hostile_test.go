package pleskbackup

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"sifruno/internal/cpmove"
	"sifruno/internal/cyberbackup"
)

// What no Plesk wrote is refused, and nothing is made outside the staging
// folder.
func TestHostile(t *testing.T) {
	swap := func(i int, m member) string { out := backup(t); out[i] = m; return tarOf(t, out...) }
	plus := func(more ...member) string { return tarOf(t, append(backup(t), more...)...) }
	home := func(more ...member) string { return swap(1, userData(t, more...)) }
	whole := tarOf(t, backup(t)...)
	link2 := func(name, target string) member { return member{name: name, link: target, kind: tar.TypeLink} }
	for name, data := range map[string]string{
		"absolute name":                  plus(file("/etc/passwd", "x")),
		"name with ..":                   plus(file("../x", "x")),
		"absolute name in the files":     home(file("/etc/passwd", "x")),
		"name with .. in the files":      home(file("httpdocs/../../x", "x")),
		"entry below a link":             home(file("httpdocs/up/x", "x")),
		"a link after its entries":       home(file("httpdocs/new/x", "x"), link("httpdocs/new", "/etc")),
		"httpdocs a file":                swap(1, file("backup_user-data_"+stamp+".tzst", tzst(t, file("httpdocs", "x")))),
		"the folder itself a file":       swap(1, file("backup_user-data_"+stamp+".tzst", tzst(t, file(".", "x")))),
		"a file twice":                   home(file("httpdocs/index.php", "<?php")),
		"the settings file a link":       swap(0, link("backup_info_"+stamp+".xml", "/etc/shadow")),
		"the files a link":               swap(1, link("backup_user-data_"+stamp+".tzst", "/etc/shadow")),
		"a dump a second name":           swap(7, link2("databases/wp_x7k/backup_sqldump_"+stamp+".tzst", "x")),
		"a part twice":                   plus(sql(t, "wp_x7k", "OTHER")),
		"the files are no archive":       swap(1, file("backup_user-data_"+stamp+".tzst", "hello there, this is no archive")),
		"the files are cut":              swap(1, file("backup_user-data_"+stamp+".tzst", userData(t).body[:200])),
		"a dump whose name leads out":    swap(7, file("databases/wp_x7k/backup_sqldump_"+stamp+".tzst", tzst(t, file("../x", "WP")))),
		"another archive joined on":      whole + whole,
		"another archive after nothing":  whole + strings.Repeat("\x00", 4096) + tarOf(t, file("httpdocs/x", "x")),
		"cut":                            whole[:len(whole)/2],
		"cut before its end":             whole[:len(whole)-1024],
		"an archive in the files' place": swap(1, file("backup_user-data_"+stamp+".tzst", tzst(t, file("httpdocs/a", "x"))+tzst(t, file("httpdocs/b", "x")))),
	} {
		_, sink, err := open(t, data)
		var refused *Refusal
		if err == nil || !errors.As(err, &refused) && !errors.Is(err, cpmove.ErrArchive) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the error holds a secret", name)
		}
		inside(t, sink)
	}
}

// inside checks that every name made is in the home or a dump.
func inside(t *testing.T, sink mapSink) {
	t.Helper()
	for name := range sink {
		name = strings.TrimPrefix(name, "group ")
		if name != "home" && !strings.HasPrefix(name, "home/") && !strings.HasPrefix(name, "mysql/") || strings.Contains("/"+name+"/", "/../") {
			t.Fatalf("made %q", name)
		}
	}
}

func TestLimits(t *testing.T) {
	data := tarOf(t, backup(t)...)
	try := func(limits cpmove.Limits, data string) error {
		_, err := Open(context.Background(), strings.NewReader(data), limits, mapSink{}, cyberbackup.Names{})
		return err
	}
	for name, change := range map[string]func(*cpmove.Limits){
		"entries":        func(l *cpmove.Limits) { l.MaxEntries = 5 },
		"a file":         func(l *cpmove.Limits) { l.MaxFileBytes = 8 },
		"the archive":    func(l *cpmove.Limits) { l.MaxArchiveBytes = int64(len(data)) - 1 },
		"what it holds":  func(l *cpmove.Limits) { l.MaxExpandedBytes = int64(len(data)) },
		"nothing at all": func(l *cpmove.Limits) { l.MaxExpandedBytes = 1 },
	} {
		limits := cpmove.DefaultLimits()
		change(&limits)
		if err := try(limits, data); !errors.Is(err, cpmove.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// What is behind the end counts as well.
	limits := cpmove.DefaultLimits()
	limits.MaxArchiveBytes = int64(len(data)) + 100
	if err := try(limits, data+strings.Repeat("x", 100)); err != nil {
		t.Error(err)
	}
	if err := try(limits, data+strings.Repeat("x", 1000)); !errors.Is(err, cpmove.ErrLimit) {
		t.Errorf("a tail over the bound: %v", err)
	}
	// Entries that make nothing count too.
	limits = cpmove.DefaultLimits()
	limits.MaxEntries = 40
	many := backup(t)
	for i := range skippedRatio * limits.MaxEntries {
		many = append(many, file(fmt.Sprintf("backup_logs_x/%d", i), ""))
	}
	if err := try(limits, tarOf(t, many...)); !errors.Is(err, cpmove.ErrLimit) {
		t.Errorf("many: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Open(ctx, strings.NewReader(data), cpmove.DefaultLimits(), mapSink{}, cyberbackup.Names{}); !errors.Is(err, cpmove.ErrCanceled) {
		t.Errorf("canceled: %v", err)
	}
	// Three compressed archives of zeros in one backup share one bound.
	limits = cpmove.DefaultLimits()
	limits.MaxExpandedBytes = 3 << 20
	bomb := backup(t)
	bomb[1] = userData(t, file("httpdocs/zeros", strings.Repeat("\x00", 2<<20)))
	bomb[2] = file(bomb[2].name, tzst(t, file("httpdocs/zeros2", strings.Repeat("\x00", 2<<20))))
	if err := try(limits, tarOf(t, bomb...)); !errors.Is(err, cpmove.ErrLimit) {
		t.Errorf("shared bound: %v", err)
	}
}

func TestSettingsFileBounds(t *testing.T) {
	for name, text := range map[string]string{
		"too deep":            "<migration-dump>" + strings.Repeat("<a>", maxDepth) + strings.Repeat("</a>", maxDepth) + "</migration-dump>",
		"too many":            "<migration-dump>" + strings.Repeat("<a/>", maxElements) + "</migration-dump>",
		"an attribute twice":  `<migration-dump a="1" a="2"/>`,
		"two roots":           "<migration-dump/><migration-dump/>",
		"text behind":         "<migration-dump/>" + secret,
		"an entity":           "<migration-dump>&a;</migration-dump>",
		"cut":                 "<migration-dump><a>",
		"empty":               "",
		"another charset":     `<?xml version="1.0" encoding="utf-7"?><migration-dump/>`,
		"a processing target": "<!DOCTYPE a><migration-dump/>",
	} {
		if _, err := parseInfo([]byte(text)); err == nil || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: %v", name, err)
		}
	}
	root, err := parseInfo([]byte(`<migration-dump><domain name=" a "><password>` + secret + `</password><v encoding="base64"> aGk= </v><v encoding="rot13">x</v></domain></migration-dump>`))
	if err != nil {
		t.Fatal(err)
	}
	d := root.all("domain")[0]
	if d.attr("name") != "a" || len(d.all("password")[0].text) != 0 {
		t.Errorf("%+v", d)
	}
	if text, ok := d.all("v")[0].value(); !ok || string(text) != "hi" {
		t.Errorf("%q %v", text, ok)
	}
	if _, ok := d.all("v")[1].value(); ok {
		t.Error("an unknown encoding was read")
	}
	if _, err := d.one("v"); err == nil {
		t.Error("two were read as one")
	}
}

func TestDirectives(t *testing.T) {
	type answer struct{ restricted, elsewhere bool }
	open, closed, other := answer{}, answer{true, false}, answer{false, true}
	for text, want := range map[string]answer{
		"":                                     open,
		"client_max_body_size 64m;":            open,
		"# deny all;":                          open,
		"location ~* \\.png$ { expires 30d; }": open,
		"add_header X-A b;\ngzip on;":          open,
		"auth_basic off;":                      open,
		"return 301 https://example.com$request_uri;":         open,
		"location / { try_files $uri $uri/ =404; }":           open,
		"location / { try_files $uri /index.php?$args; }":     open,
		"include fastcgi_params;":                             open,
		"deny all;":                                           closed,
		"location /x{deny all;}":                              closed,
		"DENY 192.0.2.1;":                                     closed,
		"auth_basic \"Members\";":                             closed,
		"return 403;":                                         closed,
		"return;":                                             closed,
		"include /etc/nginx/mine.conf;":                       closed,
		"location / { try_files $uri =403; }":                 closed,
		"ssl_verify_client on;":                               closed,
		"access_by_lua_block { x }":                           closed,
		"root /srv/www;":                                      other,
		"location /x { alias /srv/x; }":                       other,
		"location / {\n proxy_pass http://127.0.0.1:3000;\n}": other,
		"uwsgi_pass unix:/run/x;":                             other,
		"fastcgi_pass unix:/run/other.sock;":                  other,
		"fastcgi_pass unix:/var/www/vhosts/system/example.com/php-fpm.sock;": open,
		"deny all; proxy_pass http://127.0.0.1;":                             {true, true},
		// A # opens a comment only where a word starts.
		`location ~* "(#|~)$" { deny all; }`:                                        closed,
		`location ~* (?:#.*#|\.(?:bak|sql)|~)$ { deny all; }`:                       closed,
		`add_header X-Color "#fff"; auth_basic "Members"; auth_basic_user_file /x;`: closed,
		`location /members#x { return 403; }`:                                       closed,
		`add_header X "a#b"; allow 192.0.2.1; deny all;`:                            closed,
		`add_header X "a \"# b"; deny all;`:                                         closed,
		`add_header X 'a"b'; # deny all;`:                                           open,
		"rewrite '^/a{2}$' /b last; # }":                                            open,
		`add_header X "deny all;";`:                                                 open,
		`location ~ "^/[a-z]{2,4}/" { expires 1d; }`:                                open,
		// nginx itself wants quotes there.
		"location ~ ^/[a-z]{2,4}/ { expires 1d; }": closed,
		"set $a ${b}c;":   open,
		"deny":            closed,
		`add_header X "a`: closed,
		"}":               closed,
		"if ($remote_addr != 192.0.2.1) { return 302 https://x/; }":           closed,
		"if ($http_cookie ~* \"wordpress_logged_in\") { set $skip_cache 1; }": open,
		"geo $a { default 0; }":                    closed,
		"location / { js_content x; }":             other,
		"proxy_set_header X-Real-IP $remote_addr;": open,
		"rewrite_by_lua_file /x.lua;":              closed,
		"client_max_body_size 1m; # it's ours":     open,
	} {
		if r, e := closes(nginx, []byte(text)); (answer{r, e}) != want {
			t.Errorf("nginx %q: %v %v", text, r, e)
		}
	}
	for text, want := range map[string]answer{
		"Header set X-A b":                   open,
		"Require ip 192.0.2.1":               closed,
		"ProxyPass / http://127.0.0.1:3000/": other,
		"DocumentRoot /srv/www":              other,
		"Include /etc/httpd/mine.conf":       closed,
		"RewriteCond %{REMOTE_ADDR} !^192\\.0\\.2\\.1$\nRewriteRule .* https://login.example.com/ [R=302,L]": closed,
		"RewriteCond %{HTTPS} off\nRewriteRule .* https://%{HTTP_HOST}%{REQUEST_URI} [R=301,L]":              open,
		"SecRule REMOTE_ADDR \"!@ipMatch 192.0.2.1\" \\\n  \"id:1,deny,status:403\"":                         closed,
		"<IfModule mod_security2.c>\nSecRuleRemoveById 300001\n</IfModule>":                                  open,
		"Alias / /srv/app/public/":        other,
		"AliasMatch ^/(.*)$ /srv/app/$1":  other,
		"ScriptAlias / /srv/app/run.cgi/": other,
		"Alias /static /srv/x":            open,
		"# RewriteCond %{REMOTE_ADDR} x":  open,
	} {
		if r, e := closes(apache, []byte(text)); (answer{r, e}) != want {
			t.Errorf("Apache %q: %v %v", text, r, e)
		}
	}
}

// Some people give httpdocs the name it has here, as a link.
func TestPublicHTMLThatIsHttpdocs(t *testing.T) {
	for _, target := range []string{"httpdocs", "./httpdocs/", "/var/www/vhosts/example.com/httpdocs"} {
		out := backup(t)
		out[1] = userData(t, link("public_html", target))
		if _, sink, err := open(t, tarOf(t, out...)); err != nil || sink["home/public_html"] != "d" || sink["home/httpdocs"] != "l:public_html" {
			t.Errorf("%s: %v", target, err)
		}
	}
	out := backup(t)
	out[1] = userData(t, link("public_html", "blog.example.com"))
	if _, _, err := open(t, tarOf(t, out...)); err == nil {
		t.Error("a link to another folder was read")
	}
}

func FuzzOpen(f *testing.F) {
	whole := tarOf(f, backup(f)...)
	f.Add([]byte(whole), info(f), "Header set X-A b", "deny all;")
	f.Add([]byte(whole[:len(whole)/2]), "<migration-dump/>", "Require all denied", "root /x;")
	limits := cpmove.DefaultLimits()
	limits.MaxEntries, limits.MaxFileBytes, limits.MaxArchiveBytes, limits.MaxExpandedBytes = 200, 1<<20, 1<<20, 4<<20
	f.Fuzz(func(t *testing.T, data []byte, settings, apache, nginx string) {
		if len(settings)+len(apache)+len(nginx) > 1<<18 {
			return
		}
		// The bytes as they are, and the settings in a whole backup, so that
		// they are reached.
		members := backup(t)
		members[0] = file(members[0].name, settings)
		members[4] = file(members[4].name, tzst(t, file("vhost.conf", apache), file("vhost_nginx.conf", nginx)))
		for _, in := range []string{string(data), tarOf(t, members...)} {
			sink := mapSink{}
			a, err := Open(context.Background(), strings.NewReader(in), limits, sink, cyberbackup.Names{})
			inside(t, sink)
			if err != nil {
				var refused *Refusal
				if errors.As(err, &refused) && (len(refused.Text) > 512 || strings.ContainsFunc(refused.Text, func(r rune) bool { return r < 0x20 || r > 0x7e })) {
					t.Fatalf("a text the panel cannot show: %q", refused.Text)
				}
				continue
			}
			if err := a.Site.Check(); err != nil {
				t.Fatal(err)
			}
		}
	})
}
