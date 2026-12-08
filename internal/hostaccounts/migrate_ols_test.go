package hostaccounts

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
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

// daVhost is a test fixture for a DirectAdmin user's openlitespeed.conf,
// written for this test to model the layout DirectAdmin documents
// publicly (the sources are at the top of sitesource/ols.go), with only
// lines the parser reads: bob's example.com with LSPHP 8.1, its http
// virtual host and, when tls is set, its https one, served from
// private_html.
func daVhost(tls bool) string {
	vhost := func(port, folder, ssl string) string {
		return "virtualHost example.com-" + port + " {\n" +
			"  user bob\n  group bob\n  vhRoot /home/bob\n" +
			"  listeners 203.0.113.10-" + port + "\n" +
			"  docRoot /home/bob/domains/example.com/" + folder + "\n" +
			"  vhDomain example.com\n  vhAliases www.example.com\n" +
			"  scripthandler {\n    add lsapi:lsphp81 php\n  }\n" +
			"  phpIniOverride {\n    php_admin_flag engine ON\n" +
			"    php_admin_value sendmail_path \"/usr/sbin/sendmail -t -i -f bob@example.com\"\n" +
			"    php_value memory_limit 256M\n  }\n" +
			"  rewrite {\n    enable 1\n    autoLoadHtaccess 1\n  }\n" + ssl + "}\n"
	}
	out := vhost("80", "public_html", "")
	if tls {
		out += vhost("443", "private_html", "  vhssl {\n"+
			"    keyFile /usr/local/directadmin/data/users/bob/domains/example.com.key\n"+
			"    certFile /usr/local/directadmin/data/users/bob/domains/example.com.cert.combined\n  }\n")
	}
	return out
}

// daLine is the line of text where s first stands.
func daLine(text, s string) string {
	return strconv.Itoa(strings.Count(text[:strings.Index(text, s)], "\n") + 1)
}

// daAnswer is OLSConfigCommand's answer on a DirectAdmin server running
// OpenLiteSpeed since 1.690: httpd_config.conf is a link to
// /etc/openlitespeed's copy (inferred, see sitesource/ols.go), whose
// include lines read the listeners, LSPHP's external app with the
// environment it includes, and bob's file.
func daAnswer(vhosts string) string {
	files := []string{
		"/etc/openlitespeed/httpd-extprocessors.conf", "extProcessor lsphp81 {\n  type lsapi\n  path /usr/local/php81/bin/lsphp\n  include /etc/openlitespeed/httpd-phplimits.conf\n}\n",
		"/etc/openlitespeed/httpd-phplimits.conf", "env LSPHP_ENABLE_USER_INI=on\n",
		"/etc/openlitespeed/httpd_config.conf", "include /etc/openlitespeed/listeners.conf\ninclude /etc/openlitespeed/httpd-extprocessors.conf\ninclude /usr/local/directadmin/data/users/bob/openlitespeed.conf\n",
		"/etc/openlitespeed/listeners.conf", "listener 203.0.113.10-80 {\n  address 203.0.113.10:80\n}\nlistener 203.0.113.10-443 {\n  address 203.0.113.10:443\n  secure 1\n}\n",
		"/usr/local/directadmin/data/users/bob/openlitespeed.conf", vhosts,
	}
	out := "=> /usr/local/lsws/conf/httpd_config.conf\n" + base64.StdEncoding.EncodeToString([]byte("/etc/openlitespeed/httpd_config.conf\n")) + "\n"
	for i := 0; i < len(files); i += 2 {
		out += "== " + files[i] + "\n" + base64.StdEncoding.EncodeToString([]byte(files[i+1])) + "\n"
	}
	return out
}

// directAdminMigrate is serverMigrate on a DirectAdmin server running
// OpenLiteSpeed, with bob's example.com in its public_html.
func directAdminMigrate(t *testing.T, tls bool) (*store, *fakeMigrate, Migration) {
	t.Helper()
	s, f, m := serverMigrate(t)
	const root = "/home/bob/domains/example.com/public_html"
	owner := sitesource.Owner{Name: "bob", UID: 1001}
	stat, _ := sitesource.StatCommand(root)
	wp, _ := sitesource.WPConfigCommand(root, owner)
	du, _ := sitesource.DiskCommand(root)
	cron, _ := sitesource.CrontabCommand(owner)
	for command, answer := range map[string]string{
		sitesource.NginxDumpCommand:   "",
		sitesource.FPMPoolsCommand:    "",
		sitesource.FPMVersionsCommand: "",
		sitesource.OLSConfigCommand:   daAnswer(daVhost(tls)),
		stat:                          "/home|directory|root|0|755\n/home/bob|directory|bob|1001|711\n/home/bob/domains|directory|bob|1001|711\n/home/bob/domains/example.com|directory|bob|1001|711\n" + root + "|directory|bob|1001|755\n",
		wp:                            serverWPConfig,
		du:                            "12\t" + root + "\n",
		cron:                          "",
	} {
		f.answers[command] = answer
	}
	return s, f, m
}

// A DirectAdmin user's domain is one website, served from public_html for
// http and https, run by the LSPHP that the server's external app names.
func TestServerListsDirectAdminSites(t *testing.T) {
	s, _, m := directAdminMigrate(t, true)
	sites, err := s.migrationSites(context.Background(), m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) != 1 {
		t.Fatalf("sites = %+v", sites)
	}
	site := sites[0]
	const user = "/usr/local/directadmin/data/users/bob/openlitespeed.conf"
	if site.Domain != "example.com" || !site.WWW || site.Server != "openlitespeed" || site.Where != user+" line 1" || site.DocRoot != "/home/bob/domains/example.com/public_html" ||
		site.PHPSource != "lsphp81" || site.PHP != "8.1" || !site.Certificate || !site.Movable || site.Owner != "bob" || site.Account != "bob" || !site.WordPress || site.Database != "wordpress" {
		t.Fatalf("example.com = %+v", site)
	}
	notes := ""
	for _, item := range site.NotCarried {
		notes += item.Where + ": " + item.Text + "\n"
	}
	for _, want := range []string{
		user + " line " + daLine(daVhost(true), "virtualHost example.com-443") + ": DirectAdmin served this website over https from /home/bob/domains/example.com/private_html.",
		user + " line " + daLine(daVhost(true), "    php_admin_value sendmail_path") + ": The PHP setting sendmail_path in the website's OpenLiteSpeed virtual host is not carried",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("not carried lacks %q:\n%s", want, notes)
		}
	}

	// DirectAdmin hands .inc files to LSPHP too; this server refuses them
	// with 403 (internal/olsweb denyRules), so the website moves and the
	// listing names them.
	s, f, m := directAdminMigrate(t, true)
	f.answers[sitesource.OLSConfigCommand] = daAnswer(strings.ReplaceAll(daVhost(true), "    add lsapi:lsphp81 php\n",
		"    add lsapi:lsphp81 inc\n    add lsapi:lsphp81 php\n"))
	if sites, err = s.migrationSites(context.Background(), m.ID); err != nil || len(sites) != 1 || !sites[0].Movable {
		t.Fatalf("with .inc: %+v %v", sites, err)
	}
	named := false
	for _, item := range sites[0].NotCarried {
		named = named || strings.Contains(item.Text, "The old server also ran .inc files as PHP")
	}
	if !named {
		t.Errorf("with .inc, not carried = %+v", sites[0].NotCarried)
	}
}

// The plan carries the virtual host's PHP settings and the .user.ini,
// which LSPHP read because the server's external app includes
// httpd-phplimits.conf, whose environment turns .user.ini files on.
func TestServerPlanMovesADirectAdminSite(t *testing.T) {
	s, f, m := directAdminMigrate(t, false)
	f.site = scannedSite(t, map[string]string{".user.ini": "upload_max_filesize = 48M\n"})
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "bob", Site: "example.com", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Tier != "native" || plan.PHPSource != "lsphp81" || plan.Site == nil || plan.Site.PHP != "8.1" || len(plan.Databases) != 1 || plan.Databases[0].Name != "bob_wordpress" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	moved := map[string]MigrationFolder{}
	for _, c := range plan.Converted {
		moved[c.Path] = c
	}
	if c := moved["memory_limit"]; c.File != "/usr/local/directadmin/data/users/bob/openlitespeed.conf" || c.Rule != "PHP setting 256M" {
		t.Errorf("memory_limit = %+v", c)
	}
	if c := moved["upload_max_filesize"]; c.File != ".user.ini" || c.Rule != "PHP setting 48M" {
		t.Errorf("upload_max_filesize = %+v", c)
	}
}
