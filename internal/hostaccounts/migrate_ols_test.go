package hostaccounts

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"sifruno/internal/sitesource"
)

// olsHTTPD and olsVhost are a CyberPanel server's httpd_config.conf and
// one site's vhost.conf, as plogical/vhostConfs.py writes them, with the
// site in /var/www/blog so serverMigrate's answers for that folder hold.
const olsHTTPD = `serverName                cyberpanel
user                      nobody
group                     nogroup
autoLoadHtaccess          1

listener Default {
  address                 *:80
  secure                  0
  map                     blog.example.test blog.example.test
}

virtualHost blog.example.test {
  vhRoot                  /var/www
  configFile              $SERVER_ROOT/conf/vhosts/$VH_NAME/vhost.conf
  allowSymbolLink         1
  enableScript            1
  restrained              1
}
`

const olsVhost = `docRoot                   $VH_ROOT/blog
vhDomain                  $VH_NAME
vhAliases                 www.$VH_NAME
adminEmails               admin@example.test
enableGzip                1

phpIniOverride  {
php_admin_value open_basedir "/tmp:$VH_ROOT"
php_value memory_limit 256M
php_value upload_max_filesize 64M
php_admin_value max_input_vars 3000
}

scripthandler  {
  add                     lsapi:blog1234 php
}

extprocessor blog1234 {
  type                    lsapi
  address                 UDS://tmp/lshttpd/blog1234.sock
  maxConns                10
  env                     LSAPI_CHILDREN=10
  path                    /usr/local/lsws/lsphp81/bin/lsphp
  extUser                 blog1234
  extGroup                blog1234
}

rewrite  {
  enable                  1
  autoLoadHtaccess        1
}
`

// olsAnswer is OLSConfigCommand's answer for those files, vhost as given.
func olsAnswer(vhost string) string {
	return "== /usr/local/lsws/conf/httpd_config.conf\n" + base64.StdEncoding.EncodeToString([]byte(olsHTTPD)) + "\n" +
		"== /usr/local/lsws/conf/vhosts/blog.example.test/vhost.conf\n" + base64.StdEncoding.EncodeToString([]byte(vhost)) + "\n"
}

// cyberPanelMigrate is serverMigrate on a CyberPanel server: OpenLiteSpeed
// and no nginx.
func cyberPanelMigrate(t *testing.T) (*store, *fakeMigrate, Migration) {
	t.Helper()
	s, f, m := serverMigrate(t)
	f.answers[sitesource.NginxDumpCommand] = ""
	f.answers[sitesource.FPMPoolsCommand] = ""
	f.answers[sitesource.FPMVersionsCommand] = ""
	f.answers[sitesource.OLSConfigCommand] = olsAnswer(olsVhost)
	return s, f, m
}

func TestServerListsCyberPanelSites(t *testing.T) {
	s, _, m := cyberPanelMigrate(t)
	sites, err := s.migrationSites(context.Background(), m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) != 1 {
		t.Fatalf("sites = %+v", sites)
	}
	blog := sites[0]
	if blog.Domain != "blog.example.test" || !blog.WWW || blog.Server != "openlitespeed" || blog.Where != "/usr/local/lsws/conf/httpd_config.conf line 12" ||
		blog.DocRoot != "/var/www/blog" || blog.PHPSource != "lsphp81" || blog.PHP != "8.1" || !blog.Movable || blog.Account != "blog" || !blog.WordPress {
		t.Fatalf("blog = %+v", blog)
	}
	notes := ""
	for _, item := range blog.NotCarried {
		notes += item.Where + ": " + item.Text + "\n"
	}
	for _, want := range []string{
		"/usr/local/lsws/conf/vhosts/blog.example.test/vhost.conf line 8: The PHP setting open_basedir in the website's OpenLiteSpeed virtual host is not carried: open_basedir is a security setting this server keeps for itself",
		": OpenLiteSpeed applied only the rewrite rules of the website's .htaccess files.",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("not carried lacks %q:\n%s", want, notes)
		}
	}
}

// The virtual host's phpIniOverride lines carry as LSPHP applied them;
// the .htaccess's PHP lines and the .user.ini did nothing on the old
// server, so they carry nothing, and the plan says why.
func TestServerPlanCarriesTheVirtualHostsPHPSettings(t *testing.T) {
	s, f, m := cyberPanelMigrate(t)
	f.site = scannedSite(t, map[string]string{
		".htaccess": "php_value memory_limit 128M\nphp_value post_max_size 80M\n",
		".user.ini": "upload_max_filesize = 48M\n",
	})
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Tier != "native" || plan.PHPSource != "lsphp81" || plan.Site == nil || plan.Site.PHP != "8.1" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	moved := map[string]MigrationFolder{}
	for _, c := range plan.Converted {
		moved[c.Path] = c
	}
	const vhost = "/usr/local/lsws/conf/vhosts/blog.example.test/vhost.conf"
	for name, rule := range map[string]string{"memory_limit": "PHP setting 256M", "upload_max_filesize": "PHP setting 64M", "max_input_vars": "PHP setting 3000" + lockedPHPText} {
		if c := moved[name]; c.File != vhost || c.Rule != rule {
			t.Errorf("%s = %+v", name, c)
		}
	}
	if _, ok := moved["post_max_size"]; ok {
		t.Errorf("the .htaccess's post_max_size carried: %+v", plan.Converted)
	}
	notes := ""
	for _, item := range plan.NotCarried {
		notes += item.Where + ": " + item.Text + "\n"
	}
	for _, want := range []string{
		".htaccess line 1: The PHP setting memory_limit in the website's .htaccess is not carried: OpenLiteSpeed does not read PHP settings from .htaccess files",
		".htaccess line 2: The PHP setting post_max_size in the website's .htaccess is not carried",
		".user.ini: The website's .user.ini sets PHP settings, but the old server's LSPHP reads that file only when its program's environment sets LSPHP_ENABLE_USER_INI to on",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("not carried lacks %q:\n%s", want, notes)
		}
	}
	// With LSPHP_ENABLE_USER_INI on, the .user.ini is read after the
	// virtual host's lines, except where a php_admin line set the name.
	f.answers[sitesource.OLSConfigCommand] = olsAnswer(strings.Replace(olsVhost, "  env                     LSAPI_CHILDREN=10\n",
		"  env                     LSAPI_CHILDREN=10\n  env                     LSPHP_ENABLE_USER_INI=on\n", 1))
	f.site = scannedSite(t, map[string]string{".user.ini": "upload_max_filesize = 48M\nmax_input_vars = 5000\n"})
	plan, err = s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Tier != "native" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	moved = map[string]MigrationFolder{}
	for _, c := range plan.Converted {
		moved[c.Path] = c
	}
	if c := moved["upload_max_filesize"]; c.File != ".user.ini" || c.Rule != "PHP setting 48M" {
		t.Errorf("upload_max_filesize = %+v", c)
	}
	if c := moved["max_input_vars"]; c.File != vhost || c.Rule != "PHP setting 3000"+lockedPHPText {
		t.Errorf("max_input_vars = %+v", c)
	}
	notes = ""
	for _, item := range plan.NotCarried {
		notes += item.Where + ": " + item.Text + "\n"
	}
	if want := ".user.ini line 2: The PHP setting max_input_vars in the website's .user.ini is not carried: the website's OpenLiteSpeed virtual host on the old server sets it with a php_admin line"; !strings.Contains(notes, want) {
		t.Errorf("not carried lacks %q:\n%s", want, notes)
	}
}

// An answer over 16 MiB is a source error, as is a server with no web
// server this version reads.
func TestServerOpenLiteSpeedAnswerIsBounded(t *testing.T) {
	s, f, m := cyberPanelMigrate(t)
	f.answers[sitesource.OLSConfigCommand] = strings.Repeat("x", sitesource.MaxOLSAnswer+2)
	var failed *MigrationError
	if _, err := s.migrationSites(context.Background(), m.ID); !errors.As(err, &failed) || failed.Step != "source" || !strings.Contains(failed.Detail, "more than 16 MiB") {
		t.Fatalf("a large answer: %v", err)
	}
	f.answers[sitesource.OLSConfigCommand] = ""
	if _, err := s.migrationSites(context.Background(), m.ID); !errors.As(err, &failed) || !strings.Contains(failed.Detail, "none of nginx") {
		t.Fatalf("no web server: %v", err)
	}
}
