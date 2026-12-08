package sitesource

import (
	"slices"
	"strings"
	"testing"
)

// olsServerSites is ServerSites over a CyberPanel server whose
// example.com vhost.conf has old replaced by new.
func olsServerSites(t *testing.T, old, new string) []ServerSite {
	t.Helper()
	if !strings.Contains(olsCyberPanelMaster, old) {
		t.Fatalf("the vhost.conf has no %q", old)
	}
	ols, err := ParseOLS(olsAnswer(olsServerConfig, olsCyberPanelHTTPD, olsMasterFile, strings.Replace(olsCyberPanelMaster, old, new, 1),
		olsChildFile, olsCyberPanelChild, olsExampleFile, olsExample))
	if err != nil {
		t.Fatal(err)
	}
	return ServerSites(nil, nil, ols)
}

func siteNamed(t *testing.T, sites []ServerSite, domain string) ServerSite {
	t.Helper()
	for _, s := range sites {
		if s.Domain == domain {
			return s
		}
	}
	t.Fatalf("no site %s in %v", domain, domains(sites))
	return ServerSite{}
}

func domains(sites []ServerSite) []string {
	var out []string
	for _, s := range sites {
		out = append(out, s.Domain)
	}
	return out
}

// TestCyberPanelSitesMoveAsOpenLiteSpeedRunsThem: each virtual host is a
// site with its names, folder, certificate and LSPHP version; its
// phpIniOverride lines are its PHP settings, CyberPanel's open_basedir
// is the server's own, and no PHP-FPM pool is looked for. The stock
// Example host names no domain (map Example *).
func TestCyberPanelSitesMoveAsOpenLiteSpeedRunsThem(t *testing.T) {
	sites := olsServerSites(t, "", "")
	if got := domains(sites); !slices.Equal(got, []string{"example.com", "shop.example.com"}) {
		t.Fatalf("sites = %v", got)
	}
	m := siteNamed(t, sites, "example.com")
	m.ResolvePHP([]FPMPool{{File: "/etc/php-fpm.d/www.conf", Listen: []string{"lsapi:examp1234"}}}, map[string]string{"/usr/sbin/php-fpm": "8.3"})
	if m.Server != "openlitespeed" || m.Where != olsAt(t, olsServerConfig, olsCyberPanelHTTPD, "virtualHost example.com") ||
		m.DocRoot != "/home/example.com/public_html" || !m.WWW || !slices.Equal(m.Aliases, []string{"example.net", "www.example.net"}) {
		t.Fatalf("site = %+v", m)
	}
	if m.PHPSource != "lsphp81" || m.PHPPass != "lsapi:examp1234" || m.Pool != "" || m.ReadsUserINI() {
		t.Fatalf("php = %q %q, pool %q, .user.ini %v", m.PHPSource, m.PHPPass, m.Pool, m.ReadsUserINI())
	}
	if v, exact := PHPVersion(m.PHPSource); v != "8.1" || !exact {
		t.Fatalf("PHP %s exact %v", v, exact)
	}
	if m.TLS == nil || m.TLS.Certificate != "/etc/letsencrypt/live/example.com/fullchain.pem" {
		t.Fatalf("tls = %+v", m.TLS)
	}
	var settings []string
	for _, s := range m.PoolPHP.Settings {
		settings = append(settings, s.Name+"="+s.Value)
	}
	if !slices.Equal(settings, []string{"memory_limit=256M", "display_errors=off"}) || !slices.Equal(m.PoolPHP.Locked, []string{"open_basedir"}) {
		t.Fatalf("settings %v, locked %v", settings, m.PoolPHP.Locked)
	}
	if !m.Movable() || len(m.Notes) != 1 || m.Notes[0].Where != olsAt(t, olsMasterFile, olsCyberPanelMaster, "php_admin_value") ||
		!strings.HasPrefix(m.Notes[0].Text, "The PHP setting open_basedir in the website's OpenLiteSpeed virtual host is not carried: open_basedir is a security setting this server keeps for itself") {
		t.Fatalf("refused:\n%s\nnotes:\n%s", items(m.Refused), items(m.Notes))
	}
	c := siteNamed(t, sites, "shop.example.com")
	if c.PHPSource != "lsphp74" || c.DocRoot != "/home/example.com/public_html/shop" || !c.Movable() || len(c.Notes) != 0 {
		t.Fatalf("child = %+v", c)
	}
}

// TestCyberPanelSiteWithUserINIOn: an app that sets
// LSPHP_ENABLE_USER_INI to on (the first such line, as getenv reads it)
// reads the website's .user.ini.
func TestCyberPanelSiteWithUserINIOn(t *testing.T) {
	const env = "  env                     LSAPI_CHILDREN=10\n"
	for value, reads := range map[string]bool{"On": true, "on\n  env LSPHP_ENABLE_USER_INI=off": true, "1": false, "off\n  env LSPHP_ENABLE_USER_INI=on": false} {
		m := siteNamed(t, olsServerSites(t, env, env+"  env LSPHP_ENABLE_USER_INI="+value+"\n"), "example.com")
		if m.ReadsUserINI() != reads {
			t.Errorf("LSPHP_ENABLE_USER_INI=%q: reads .user.ini %v", value, m.ReadsUserINI())
		}
	}
}

// TestCyberPanelSiteWithPHPOffIsRefused: LSPHP answered Forbidden to every
// script, and this server would run them.
func TestCyberPanelSiteWithPHPOffIsRefused(t *testing.T) {
	m := siteNamed(t, olsServerSites(t, "php_value memory_limit 256M\n", "php_value memory_limit 256M\nphp_flag engine off\n"), "example.com")
	if m.Movable() || !strings.Contains(items(m.Refused), "php_flag engine off: the old server's LSPHP answered every PHP file of this website with \"Forbidden\"") {
		t.Fatalf("refused:\n%s", items(m.Refused))
	}
}

// TestOpenLiteSpeedAndNginxNamingADomainIsRefused: which one answers
// depends on the address a visitor comes in on.
func TestOpenLiteSpeedAndNginxNamingADomainIsRefused(t *testing.T) {
	files, err := ParseNginxDump([]byte("# configuration file /etc/nginx/conf.d/x.conf:\nserver { server_name example.com; root /home/example.com/public_html; }\n"))
	if err != nil {
		t.Fatal(err)
	}
	ols, err := ParseOLS(olsAnswer(olsServerConfig, olsCyberPanelHTTPD, olsMasterFile, olsCyberPanelMaster, olsChildFile, olsCyberPanelChild, olsExampleFile, olsExample))
	if err != nil {
		t.Fatal(err)
	}
	m := siteNamed(t, ServerSites(files, nil, ols), "example.com")
	want := "Both OpenLiteSpeed and nginx name example.com (/etc/nginx/conf.d/x.conf line 1 and " + olsAt(t, olsServerConfig, olsCyberPanelHTTPD, "virtualHost example.com") + ")"
	if m.Movable() || !strings.Contains(items(m.Refused), want) {
		t.Fatalf("refused:\n%s", items(m.Refused))
	}
}
