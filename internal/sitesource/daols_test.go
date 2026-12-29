package sitesource

import (
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The fixtures below are written for Sifruno's tests. Each is a few lines
// that model the layout DirectAdmin documents publicly for OpenLiteSpeed
// (the sources, and what is inferred, are at the top of ols.go). They are
// not DirectAdmin's files: they hold only the lines the parser reads. The
// server has the address 203.0.113.10 and the name server.example.org.
// Its user bob has example.com, with PHP 8.1 and a certificate, the
// subdomain shop.example.com, the domain pointer example.net, which
// redirects, and the shared address 203.0.113.11.

// daHTTPD is httpd_config.conf, include lines only. How DirectAdmin
// includes each user's file is not documented; the last line stands for
// it.
const daHTTPD = `include /etc/openlitespeed/conf.d/*.conf
include /etc/openlitespeed/httpd-extprocessors.conf
include /etc/openlitespeed/listeners.conf
include /etc/openlitespeed/ips.conf
include /etc/openlitespeed/httpd-vhosts.conf
include /usr/local/directadmin/data/users/bob/openlitespeed.conf
`

// daExtProcessors is LSPHP 8.1's external app, whose environment is in
// the file it includes.
const daExtProcessors = `extProcessor lsphp81 {
  type lsapi
  path /usr/local/php81/bin/lsphp
  include /etc/openlitespeed/httpd-phplimits.conf
}
`

const daPHPLimits = `env LSPHP_ENABLE_USER_INI=on
`

const daListeners = `listener 203.0.113.10-80 {
  address 203.0.113.10:80
}
listener 203.0.113.10-443 {
  address 203.0.113.10:443
  secure 1
}
listener 203.0.113.11-80 {
  address 203.0.113.11:80
}
`

// daIPs has a virtual host for each shared address, named for it: the
// server's own, served from /var/www/html, and one of bob's, served from
// his sharedip folder.
const daIPs = `virtualHost 203.0.113.10 {
  listeners 203.0.113.10-80, 203.0.113.10-443
  vhRoot /var/www
  docRoot /var/www/html
  vhDomain 203.0.113.10
}
virtualHost 203.0.113.11 {
  listeners 203.0.113.11-80
  user bob
  vhRoot /home/bob
  docRoot /home/bob/domains/sharedip
  vhDomain 203.0.113.11
}
`

// daHostVhost is the server's own name, which is inferred to serve
// /var/www/html.
const daHostVhost = `virtualHost hostname {
  listeners 203.0.113.10-80, 203.0.113.10-443
  vhRoot /var/www
  docRoot /var/www/html
  vhDomain server.example.org
}
`

// daAlias has a context for each of DirectAdmin's web applications. The
// forum shows the second; the first is taken to be alike.
const daAlias = `context /roundcube/ {
  location /var/www/html/roundcube/
}
context /roundcube/config/ {
  location /var/www/html/roundcube/config/
}
`

// daSSL is a virtual host's certificate, in DirectAdmin's folder for the
// user's domains.
const daSSL = `  vhssl {
    keyFile /usr/local/directadmin/data/users/bob/domains/example.com.key
    certFile /usr/local/directadmin/data/users/bob/domains/example.com.cert.combined
  }
`

// daSite is one of bob's virtual hosts: NAME-PORT, served from FOLDER in
// example.com's folder, with tls's lines. Its scripthandler hands four
// suffixes to LSPHP, and its rewrite rules proxy two paths to
// DirectAdmin's own service.
func daSite(name, port, folder, tls string) string {
	return strings.NewReplacer("NAME", name, "PORT", port, "FOLDER", folder, "TLS\n", tls).Replace(`virtualHost NAME-PORT {
  user bob
  group bob
  vhRoot /home/bob
  listeners 203.0.113.10-PORT
  docRoot /home/bob/domains/example.com/FOLDER
  vhDomain NAME
  vhAliases www.NAME
  scripthandler {
    add lsapi:lsphp81 inc
    add lsapi:lsphp81 php
    add lsapi:lsphp81 phtml
    add lsapi:lsphp81 php81
  }
  phpIniOverride {
    php_admin_flag engine ON
    php_admin_value sendmail_path "/usr/sbin/sendmail -t -i -f bob@example.com"
    php_admin_value open_basedir "/home/bob/:/tmp"
  }
  rewrite {
    enable 1
    autoLoadHtaccess 1
    RewriteRule ^/\.well-known/autoconfig/mail/ http://dainternal/$0 [P,L]
    RewriteCond %{HTTPS} on
    RewriteRule ^/\.well-known/security\.txt http://dainternal/security.txt [P]
  }
TLS
  include /etc/openlitespeed/httpd-alias.conf
}
`)
}

// daBob is bob's openlitespeed.conf: example.com and shop.example.com,
// each for http and https, and example.net, which redirects.
var daBob = daSite("example.com", "80", "public_html", "") +
	daSite("example.com", "443", "private_html", daSSL) +
	daSite("shop.example.com", "80", "public_html/shop", "") +
	daSite("shop.example.com", "443", "private_html/shop", daSSL) + `virtualHost example.net-80 {
  user bob
  vhRoot /home/bob
  listeners 203.0.113.10-80
  docRoot /home/bob/domains/example.com/public_html
  vhDomain example.net
  vhAliases www.example.net
  rewrite {
    enable 1
    RewriteRule ^(.*)$ http://www.example.com/$1 [R=301,L]
  }
}
`

const daUserFile = "/usr/local/directadmin/data/users/bob/openlitespeed.conf"

// daFiles are the files OLSConfigCommand prints on a DirectAdmin server
// since 1.690, by name; httpd_config.conf stands where OpenLiteSpeed reads
// it.
func daFiles() map[string]string {
	return map[string]string{
		olsServerConfig: daHTTPD,
		"/etc/openlitespeed/httpd-extprocessors.conf": daExtProcessors,
		"/etc/openlitespeed/httpd-phplimits.conf":     daPHPLimits,
		"/etc/openlitespeed/listeners.conf":           daListeners,
		"/etc/openlitespeed/ips.conf":                 daIPs,
		"/etc/openlitespeed/httpd-vhosts.conf":        daHostVhost,
		"/etc/openlitespeed/httpd-alias.conf":         daAlias,
		daUserFile:                                    daBob,
	}
}

// daAnswer is OLSConfigCommand's answer for files.
func daAnswer(files map[string]string) []byte {
	var list []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		list = append(list, name, files[name])
	}
	return olsAnswer(list...)
}

// daOwn and daAddress are the refusals of DirectAdmin's own virtual hosts.
const (
	daOwn     = "The virtual host serves /var/www/html, where DirectAdmin keeps its own pages and web applications (such as those for the server's own name and its shared addresses), not a user's website, so Sifruno does not move it. A domain that pointed here can be added to its website on this server."
	daAddress = "The virtual host answers for the address 203.0.113.11 itself, as DirectAdmin writes one for each shared address, not for a domain name, so Sifruno does not move it. A domain that pointed here can be added to its website on this server."
	// daRules is the refusal of rewrite rules written in a virtual host.
	daRules = "rules: rewrite rules written in the virtual host itself are not converted in this version"
	// daProxied is the note on the rules that proxy to DirectAdmin.
	daProxied = "The virtual host's rewrite rules that hand requests to DirectAdmin itself (http://dainternal/) are not carried: what DirectAdmin answered there is not the website's, and on this server those paths are the website's own."
)

func TestParseOLSReadsDirectAdminSites(t *testing.T) {
	sites, err := ParseOLS(daAnswer(daFiles()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	byName := map[string]OLSSite{}
	for _, s := range sites {
		names = append(names, s.Name)
		byName[s.Name] = s
	}
	if want := []string{"203.0.113.10", "203.0.113.11", "hostname", "example.com-80", "example.com-443", "shop.example.com-80", "shop.example.com-443", "example.net-80"}; !slices.Equal(names, want) {
		t.Fatalf("virtual hosts %q, want %q", names, want)
	}

	// DirectAdmin's own virtual hosts: /var/www/html, and a shared
	// address. A domain pointer is refused by its redirecting rule.
	for name, want := range map[string]string{
		"203.0.113.10":   olsAt(t, "/etc/openlitespeed/ips.conf", daIPs, "virtualHost 203.0.113.10") + ": " + daOwn,
		"203.0.113.11":   olsAt(t, "/etc/openlitespeed/ips.conf", daIPs, "virtualHost 203.0.113.11") + ": " + daAddress,
		"hostname":       olsAt(t, "/etc/openlitespeed/httpd-vhosts.conf", daHostVhost, "virtualHost hostname") + ": " + daOwn,
		"example.net-80": olsAt(t, daUserFile, daBob, "    RewriteRule ^(.*)$") + ": " + daRules,
	} {
		if s := byName[name]; !strings.HasPrefix(items(s.Refused), want) || len(s.Names) == 0 {
			t.Errorf("%s: names %v, refused:\n%s\nwant\n%s", name, s.Names, items(s.Refused), want)
		}
	}

	// A user's website: its PHP is the server's lsphp81 with the
	// environment httpd-phplimits.conf gives it.
	s := byName["example.com-80"]
	if s.File != daUserFile || s.Config != daUserFile || s.Line != 1 ||
		!slices.Equal(s.Names, []string{"example.com", "www.example.com"}) || s.Root != "/home/bob/domains/example.com/public_html" || s.User != "bob" ||
		s.PHPHandler != "lsapi:lsphp81" || s.PHPPath != "/usr/local/php81/bin/lsphp" || s.PHPVersion != "8.1" || !s.UserINI || !s.Htaccess || s.TLS != nil || len(s.PHP) != 3 {
		t.Errorf("example.com-80 = %+v", s)
	}
	handler := olsLineOf(t, daBob, "    add lsapi:lsphp81 inc")
	if len(s.Refused) != 0 {
		t.Errorf("refused:\n%s", items(s.Refused))
	}
	want := strings.Join([]string{
		"/etc/openlitespeed/httpd-alias.conf line 1: DirectAdmin answered /roundcube/, /roundcube/config/ on this website with its own web applications in /var/www/html. They are not the website's and are not moved; on this server those paths are the website's own.",
		olsAt(t, daUserFile, daBob, "    RewriteRule ^/") + ": " + daProxied,
		fmt.Sprintf("%s line %d: The old server also ran .inc files as PHP; this server runs only .php files and refuses the others.", daUserFile, handler),
		fmt.Sprintf("%s line %d: The old server also ran .phtml files as PHP; this server runs only .php files and refuses the others.", daUserFile, handler+2),
		fmt.Sprintf("%s line %d: The old server also ran .php81 files as PHP; this server runs only .php files and refuses the others.", daUserFile, handler+3),
	}, "\n")
	if items(s.Notes) != want {
		t.Errorf("notes:\n%s\nwant\n%s", items(s.Notes), want)
	}

	// Its https virtual host serves private_html with the domain's
	// certificate, which TLSRead reads from DirectAdmin's folder.
	ssl := byName["example.com-443"]
	if ssl.Root != "/home/bob/domains/example.com/private_html" || ssl.TLS == nil ||
		*ssl.TLS != (TLSFiles{Certificate: "/usr/local/directadmin/data/users/bob/domains/example.com.cert.combined", Key: "/usr/local/directadmin/data/users/bob/domains/example.com.key"}) {
		t.Errorf("example.com-443 = %+v", ssl)
	}
	if shop := byName["shop.example.com-443"]; shop.Root != "/home/bob/domains/example.com/private_html/shop" || !slices.Equal(shop.Names, []string{"shop.example.com", "www.shop.example.com"}) {
		t.Errorf("shop.example.com-443 = %+v", shop)
	}
}

// daWithout is the DirectAdmin server with every line of bob's file that
// holds s left out.
func daWithout(s string) map[string]string {
	files := daFiles()
	var kept []string
	for _, line := range strings.SplitAfter(daBob, "\n") {
		if !strings.Contains(line, s) {
			kept = append(kept, line)
		}
	}
	files[daUserFile] = strings.Join(kept, "")
	return files
}

// daSites are the server's websites by domain.
func daSites(t *testing.T, files map[string]string) map[string]ServerSite {
	t.Helper()
	sites, err := ParseOLS(daAnswer(files))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]ServerSite{}
	for _, s := range ServerSites(nil, nil, sites) {
		out[s.Domain] = s
	}
	return out
}

func TestDirectAdminSitesMoveAsOpenLiteSpeedRunsThem(t *testing.T) {
	// The domain's http and https virtual hosts are one website, served
	// from public_html.
	files := daWithout("lsapi:lsphp81 inc")
	bob := files[daUserFile]
	all := daSites(t, files)
	// cpsource.ValidDomain takes a shared address for a name too.
	if got := slices.Sorted(maps.Keys(all)); !slices.Equal(got, []string{"203.0.113.10", "203.0.113.11", "example.com", "example.net", "server.example.org", "shop.example.com"}) {
		t.Fatalf("domains %q", got)
	}
	site := all["example.com"]
	if !site.Movable() || site.Server != "openlitespeed" || site.Where != daUserFile+" line 1" || site.DocRoot != "/home/bob/domains/example.com/public_html" || !site.WWW ||
		site.TLS == nil || site.PHPSource != "lsphp81" || site.PHPPass != "lsapi:lsphp81" || !site.ReadsUserINI() || len(site.PoolPHP.Settings) != 0 {
		t.Fatalf("example.com = %+v\nrefused:\n%s", site, items(site.Refused))
	}
	notes := items(site.Notes)
	for _, want := range []string{
		olsAt(t, daUserFile, bob, "virtualHost example.com-443") + ": DirectAdmin served this website over https from /home/bob/domains/example.com/private_html. Since version 1.650 it makes private_html a link to public_html for every domain, but a domain set up before then may keep other files there. This server serves public_html for http and https: check private_html before you move the website.",
		olsAt(t, daUserFile, bob, "    php_admin_value sendmail_path") + ": The PHP setting sendmail_path in the website's OpenLiteSpeed virtual host is not carried",
		olsAt(t, daUserFile, bob, "    php_admin_value open_basedir") + ": The PHP setting open_basedir in the website's OpenLiteSpeed virtual host is not carried",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}
	if shop := all["shop.example.com"]; !shop.Movable() || shop.DocRoot != "/home/bob/domains/example.com/public_html/shop" {
		t.Errorf("shop.example.com = %+v\n%s", shop, items(shop.Refused))
	}
	for domain, want := range map[string]string{"203.0.113.10": daOwn, "server.example.org": daOwn, "203.0.113.11": daAddress, "example.net": daRules} {
		if s := all[domain]; s.Movable() || !strings.Contains(items(s.Refused), want) {
			t.Errorf("%s = %+v", domain, s)
		}
	}

	// DirectAdmin hands .inc files to PHP; this server refuses them with
	// 403, as its other PHP suffixes (internal/olsweb denyRules), so they
	// are never sent with their source, and the plan names them.
	// Its https virtual host's notes repeat the http one's at other lines,
	// and each is said once.
	if site := daSites(t, daFiles())["example.com"]; !site.Movable() || strings.Count(items(site.Notes), "The old server also ran .inc files as PHP; this server runs only .php files and refuses the others.") != 1 {
		t.Errorf("example.com with .inc = %+v", site)
	}

	// A private_html that is not the domain's public_html is another
	// folder.
	files = daWithout("lsapi:lsphp81 inc")
	files[daUserFile] = strings.Replace(files[daUserFile], "/home/bob/domains/example.com/private_html\n", "/home/bob/domains/example.com/private_html/other\n", 1)
	if site := daSites(t, files)["example.com"]; !strings.Contains(items(site.Refused), "Another block for example.com serves it from another folder") {
		t.Errorf("another folder = %+v", site)
	}
}

// A rewrite rule that proxies to http://dainternal/ is DirectAdmin's own
// answer whatever its wording, with the conditions before it; any other
// rule is the website's, and so is every rule on a server without
// DirectAdmin.
func TestDirectAdminRulesAreKnownByWhereTheyProxy(t *testing.T) {
	for _, tc := range []struct {
		lines, rest []string
	}{
		{[]string{`RewriteRule ^/a$ http://dainternal/$0 [P,L]`}, nil},
		{[]string{`rewriterule "^/other path$" "HTTP://DAINTERNAL/x" [L,P]`}, nil},
		{[]string{`RewriteCond %{HTTPS} on`, `RewriteCond %{REQUEST_URI} !^/x [OR]`, `RewriteRule ^/b http://dainternal/b [proxy,last]`}, nil},
		{[]string{`RewriteCond %{HTTPS} on`, `RewriteRule ^/c /d [L]`, `RewriteRule ^/e http://dainternal/e [P]`}, []string{`RewriteCond %{HTTPS} on`, `RewriteRule ^/c /d [L]`}},
		{[]string{`RewriteRule ^/a http://dainternal/a [L]`}, []string{`RewriteRule ^/a http://dainternal/a [L]`}},
		{[]string{`RewriteRule ^/a http://dainternal/a`}, []string{`RewriteRule ^/a http://dainternal/a`}},
		{[]string{`RewriteRule ^/a http://dainternal.example.com/a [P]`}, []string{`RewriteRule ^/a http://dainternal.example.com/a [P]`}},
		{[]string{`RewriteCond %{HTTPS} on`, `RewriteRule ^/a http://example.com/dainternal/ [P]`}, []string{`RewriteCond %{HTTPS} on`, `RewriteRule ^/a http://example.com/dainternal/ [P]`}},
	} {
		if rest, dropped := olsDropDirectAdminRules(tc.lines); !slices.Equal(rest, tc.rest) || dropped != (len(rest) < len(tc.lines)) {
			t.Errorf("%q: %q %v", tc.lines, rest, dropped)
		}
	}

	// Other wording, and the virtual host's own proxy app for it: noted,
	// and the website moves.
	other := "  extProcessor dainternal {\n    type proxy\n    address uds://tmp/da.sock\n  }\n" +
		"  rewrite {\n    enable 1\n    autoLoadHtaccess 1\n" +
		"    RewriteCond %{REQUEST_METHOD} GET\n    rewriterule \"^/\\.well-known/mta-sts\\.txt$\" \"http://dainternal/mta-sts\" [L,P,QSA]\n  }\n"
	rewrite := strings.Join([]string{"  rewrite {\n    enable 1\n    autoLoadHtaccess 1\n",
		"    RewriteRule ^/\\.well-known/autoconfig/mail/ http://dainternal/$0 [P,L]\n",
		"    RewriteCond %{HTTPS} on\n",
		"    RewriteRule ^/\\.well-known/security\\.txt http://dainternal/security.txt [P]\n  }\n"}, "")
	if !strings.Contains(daBob, rewrite) {
		t.Fatal("the fixture's rewrite block changed")
	}
	files := daWithout("lsapi:lsphp81 inc")
	files[daUserFile] = strings.ReplaceAll(files[daUserFile], rewrite, other)
	site := daSites(t, files)["example.com"]
	if !site.Movable() || !strings.Contains(items(site.Notes), olsAt(t, daUserFile, files[daUserFile], "    RewriteCond %{REQUEST_METHOD}")+": "+daProxied) {
		t.Errorf("other wording = %+v\nnotes:\n%s\nrefused:\n%s", site, items(site.Notes), items(site.Refused))
	}

	// A rule to dainternal that does not proxy is the website's.
	files[daUserFile] = strings.ReplaceAll(files[daUserFile], "[L,P,QSA]", "[L,QSA]")
	if site := daSites(t, files)["example.com"]; site.Movable() || !strings.Contains(items(site.Refused), daRules) {
		t.Errorf("a redirect to dainternal = %+v", site)
	}

	// Without DirectAdmin's files the rule is any other.
	s := olsSites(t, olsAnswer(olsServerConfig, olsVhostBlock("p.example", "  rewrite {\n    enable 1\n    RewriteRule ^/a http://dainternal/a [P]\n  }\n")))["p.example"]
	if !strings.Contains(items(s.Refused), daRules) || strings.Contains(items(s.Notes), daProxied) {
		t.Errorf("not DirectAdmin = %+v", s)
	}
}

// olsLink is OLSConfigCommand's answer for a link: its name, and on the
// next line readlink's answer in base64.
func olsLink(name, target string) string {
	return "=> " + name + "\n" + base64.StdEncoding.EncodeToString([]byte(target+"\n")) + "\n"
}

// olsVhostBlock is a virtual host that names its own listener.
func olsVhostBlock(name, extra string) string {
	return "virtualHost " + name + " {\n  vhRoot /home/" + name + "\n  docRoot $VH_ROOT/public_html\n  vhDomain " + name + "\n  listeners L\n" + extra + "}\n"
}

func TestParseOLSFollowsIncludeLinesAsOpenLiteSpeedDoes(t *testing.T) {
	parse := func(t *testing.T, answer []byte) map[string]OLSSite {
		t.Helper()
		return olsSites(t, answer)
	}
	// Relative to the including file's folder, below $SERVER_ROOT, or as
	// written; another variable names nothing, and a file the command would
	// have printed is not there. Wildcards read in byte order.
	sites := parse(t, olsAnswer(
		olsServerConfig, "include a.conf\ninclude $SERVER_ROOT/conf/b.conf\ninclude $VH_ROOT/c.conf\ninclude /etc/openlitespeed/none.conf\ninclude /etc/openlitespeed/conf.d/*.conf\n",
		"/usr/local/lsws/conf/a.conf", olsVhostBlock("a.example", "  include /etc/openlitespeed/missing.conf\n  include $VH_ROOT/x.conf\n  include\n"),
		"/usr/local/lsws/conf/b.conf", olsVhostBlock("b.example", ""),
		"/etc/openlitespeed/conf.d/z.conf", olsVhostBlock("z.example", ""),
		"/etc/openlitespeed/conf.d/m.conf", olsVhostBlock("m.example", ""),
	))
	if got := slices.Sorted(maps.Keys(sites)); !slices.Equal(got, []string{"a.example", "b.example", "m.example", "z.example"}) {
		t.Fatalf("sites %q", got)
	}
	if a := sites["a.example"]; a.File != "/usr/local/lsws/conf/a.conf" || a.Line != 1 || len(a.Refused) != 0 {
		t.Errorf("a.example = %+v", a)
	}
	ordered, err := ParseOLS(olsAnswer(olsServerConfig, "include /etc/openlitespeed/conf.d/*.conf\n",
		"/etc/openlitespeed/conf.d/z.conf", olsVhostBlock("z.example", ""), "/etc/openlitespeed/conf.d/m.conf", olsVhostBlock("m.example", "")))
	if err != nil || len(ordered) != 2 || ordered[0].Name != "m.example" {
		t.Errorf("wildcard order: %+v %v", ordered, err)
	}

	// An include line Sifruno does not follow refuses the virtual host
	// that holds it: a path outside the folders the command prints, a link
	// out of them, a folder, a path OpenLiteSpeed cuts, brackets, and a
	// pattern that could match files the command does not print or did
	// not read.
	long := "/etc/openlitespeed/" + strings.Repeat("x", 500) + ".conf"
	for _, include := range []string{"/home/x/d.conf", "/etc/openlitespeed/link.conf", "/etc/openlitespeed/dir.conf", long, "/etc/openlitespeed/[ab].conf",
		"/etc/openlitespeed/conf.d/*", "/etc/openlitespeed/*/x.conf", "/etc/openlitespeed/../openlitespeed/a.conf", "/usr/local/directadmin/data/users/*/openlitespeed.conf", "/etc/openlitespeed/conf.d/*.conf"} {
		httpd := olsVhostBlock("v.example", "  context /x {\n    include "+include+"\n  }\n")
		answer := append(olsAnswer(olsServerConfig, httpd, "/etc/openlitespeed/a.conf", ""),
			olsLink("/etc/openlitespeed/link.conf", "/home/x/evil.conf")+"=? /etc/openlitespeed/dir.conf\n"+olsLink(daUserFile, "/etc/openlitespeed/a.conf")+"=? /etc/openlitespeed/conf.d/dir.conf\n"...)
		s := parse(t, answer)["v.example"]
		want := olsAt(t, olsServerConfig, httpd, "    include") + ": include: the virtual host reads more settings from " + clip(include) + ", which Sifruno does not read, so what the website does is not known."
		if !strings.Contains(items(s.Refused), want) {
			t.Errorf("%s:\n%s", include, items(s.Refused))
		}
	}

	// A link in OpenLiteSpeed's folders to a file the command printed is
	// that file, named as the link; one in a DirectAdmin user's folder is
	// never followed.
	answer := append([]byte(olsLink(olsServerConfig, "/etc/openlitespeed/httpd_config.conf")), olsAnswer(
		"/etc/openlitespeed/httpd_config.conf", "include extra.conf\ninclude /etc/openlitespeed/users.conf\n",
		"/usr/local/lsws/conf/extra.conf", olsVhostBlock("x.example", ""),
		"/etc/openlitespeed/users.conf", "include "+daUserFile+"\n",
		"/etc/openlitespeed/bob.conf", olsVhostBlock("bob.example", ""))...)
	answer = append(answer, olsLink(daUserFile, "/etc/openlitespeed/bob.conf")...)
	if got := slices.Sorted(maps.Keys(parse(t, answer))); !slices.Equal(got, []string{"x.example"}) {
		t.Errorf("through links: %q", got)
	}

	// httpd_config.conf itself that is not read, a loop of include lines,
	// a file OpenLiteSpeed stops reading and more lines than Sifruno reads
	// are errors.
	var pe *ParseError
	for answer, reason := range map[string]string{
		olsLink(olsServerConfig, "/home/x/httpd_config.conf"): "the file is not a plain file, or is a link to a file outside OpenLiteSpeed's and DirectAdmin's configuration folders, and Sifruno does not follow it there",
		"=? " + olsServerConfig + "\n":                        "the file is not a plain file, or is a link to a file outside OpenLiteSpeed's and DirectAdmin's configuration folders, and Sifruno does not follow it there",
		string(olsAnswer(olsServerConfig, "include a.conf\n", "/usr/local/lsws/conf/a.conf", "x 1\ninclude /usr/local/lsws/conf/httpd_config.conf\n")): "the include line names /usr/local/lsws/conf/httpd_config.conf, which is being read already, so OpenLiteSpeed never ends reading them",
		string(olsAnswer(olsServerConfig, "include /etc/openlitespeed/bad.conf\n", "/etc/openlitespeed/bad.conf", "}\n")):                              "a } closes no block",
		string(olsAnswer(olsServerConfig, strings.Repeat("include a.conf\n", 1100), "/usr/local/lsws/conf/a.conf", strings.Repeat("x 1\n", 1000))):     "the include lines add more than 1048576 lines of settings",
	} {
		if _, err := ParseOLS([]byte(answer)); !errors.As(err, &pe) || pe.Reason != reason {
			t.Errorf("%.60q: %v", answer, err)
		}
	}
	if _, err := ParseOLS(olsAnswer(olsServerConfig, "include /etc/openlitespeed/bad.conf\n", "/etc/openlitespeed/bad.conf", "x 1\n}\n")); !errors.As(err, &pe) || pe.File != "/etc/openlitespeed/bad.conf" || pe.Line != 2 {
		t.Errorf("an error in an included file: %v", err)
	}

	// PHP settings an include line brings into phpIniOverride are not
	// read as the virtual host file's; a server-level PHP program whose
	// settings Sifruno does not all read is noted.
	httpd := "extProcessor lsphp81 {\n  type lsapi\n  path /usr/local/php81/bin/lsphp\n  include /home/x/env.conf\n}\n" +
		olsVhostBlock("p.example", "  scripthandler {\n    add lsapi:lsphp81 php\n  }\n  phpIniOverride {\n    include /etc/openlitespeed/php.conf\n  }\n")
	s := parse(t, olsAnswer(olsServerConfig, httpd, "/etc/openlitespeed/php.conf", "php_value memory_limit 512M\n"))["p.example"]
	if want := "/etc/openlitespeed/php.conf line 1: phpIniOverride: some of the virtual host's PHP settings are in /etc/openlitespeed/php.conf, and this version reads them only in the virtual host's own file, so what its PHP was set to is not known."; items(s.Refused) != want || len(s.PHP) != 0 || s.PHPVersion != "8.1" {
		t.Errorf("php lines from another file: %+v\n%s", s, items(s.Refused))
	}
	if want := olsAt(t, olsServerConfig, httpd, "  include /home") + ": The website's PHP program (extProcessor lsphp81) reads more settings from /home/x/env.conf, which Sifruno does not read, so whether its PHP read the website's .user.ini files is not known."; !strings.Contains(items(s.Notes), want) {
		t.Errorf("notes:\n%s", items(s.Notes))
	}
}

// The command itself, run by a POSIX shell on DirectAdmin's folders laid
// out below a temporary root: the globs find the files, a link in
// OpenLiteSpeed's folders is named with its target, a folder is named,
// a link in a user's folder is not read, and a target whose name holds
// newlines does not pass for another file.
func TestOLSConfigCommandFindsDirectAdminFiles(t *testing.T) {
	for _, tool := range []string{"/usr/bin/head", "/usr/bin/base64", "/usr/bin/readlink"} {
		if _, err := os.Stat(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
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
	link := func(target, name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, target), filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range daFiles() {
		if name == olsServerConfig {
			name = "/etc/openlitespeed/httpd_config.conf"
		}
		write(name, text)
	}
	link("/etc/openlitespeed/httpd_config.conf", olsServerConfig)
	write("/root/secret.conf", olsVhostBlock("secret.example", ""))
	link("/root/secret.conf", "/usr/local/directadmin/data/users/mallory/openlitespeed.conf")
	if err := os.MkdirAll(filepath.Join(root, "/etc/openlitespeed/conf.d/folder.conf"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("/etc/openlitespeed/conf.d/readme.md", "not configuration")
	write("/usr/local/directadmin/data/users/bob/httpd.conf", "Apache's")
	// A name with newlines that, printed as it is, would add a file the
	// conf.d pattern includes. Its base64 holds no "/".
	forged := "/root/x\n== /etc/openlitespeed/conf.d/zz.conf\n" + base64.StdEncoding.EncodeToString([]byte(olsVhostBlock("forged.example", "")))
	if strings.Count(forged, "/") != 6 {
		t.Fatal("the forged name's base64 holds a /")
	}
	write(forged, "")
	link(forged, "/etc/openlitespeed/conf.d/forged.conf")

	list, body, _ := strings.Cut(strings.TrimPrefix(OLSConfigCommand, "for f in "), "; do ")
	words := strings.Fields(list)
	for i, w := range words {
		words[i] = root + w
	}
	cmd := exec.Command("/bin/sh", "-c", "for f in "+strings.Join(words, " ")+"; do "+body)
	// A shell that is bash lists a glob in its locale's order; want is in
	// byte order.
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	// The answer as the old server would give it: the temporary root taken
	// out of names and of link targets, which are base64.
	lines := strings.Split(strings.ReplaceAll(string(out), root, ""), "\n")
	var heads []string
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "=> "):
			target, err := base64.StdEncoding.DecodeString(lines[i+1])
			if err != nil {
				t.Fatalf("%s: %v", line, err)
			}
			lines[i+1] = base64.StdEncoding.EncodeToString([]byte(strings.ReplaceAll(string(target), root, "")))
			heads = append(heads, line, strings.TrimSuffix(strings.ReplaceAll(string(target), root, ""), "\n"))
		case strings.HasPrefix(line, "="):
			heads = append(heads, line)
		}
	}
	answer := strings.Join(lines, "\n")
	want := []string{"=> " + olsServerConfig, "/etc/openlitespeed/httpd_config.conf"}
	for _, name := range slices.Sorted(maps.Keys(daFiles())) {
		if strings.HasPrefix(name, "/etc/") {
			want = append(want, "== "+name)
		}
	}
	want = append(want, "== /etc/openlitespeed/httpd_config.conf")
	slices.Sort(want[2:])
	want = append(want, "=? /etc/openlitespeed/conf.d/folder.conf", "=> /etc/openlitespeed/conf.d/forged.conf", forged, "== "+daUserFile, "=> /usr/local/directadmin/data/users/mallory/openlitespeed.conf", "/root/secret.conf")
	if !slices.Equal(heads, want) {
		t.Fatalf("the answer names\n%s\nwant\n%s", strings.Join(heads, "\n"), strings.Join(want, "\n"))
	}
	sites, err := ParseOLS([]byte(answer))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range sites {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"203.0.113.10", "203.0.113.11", "hostname", "example.com-80", "example.com-443", "shop.example.com-80", "shop.example.com-443", "example.net-80"}) {
		t.Errorf("virtual hosts %q", names)
	}
}
