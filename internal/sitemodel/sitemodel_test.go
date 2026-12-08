package sitemodel

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"sifruno/internal/cpsource"
	"sifruno/internal/htaccess"
)

func good() Site {
	return Site{Source: SourceArchive, Account: "shop", Domain: "example.com", Aliases: []string{"example.net"}, DocRoot: "public_html",
		Databases: []Database{{Name: "shop_wp", Dump: "mysql/shop_wp.sql"}},
		Users:     []User{{Name: "shop_wp", HasHash: true, Grants: []cpsource.Grant{{Database: "shop_wp", Privileges: []string{"ALL PRIVILEGES"}}}}},
		Cron:      []cpsource.CronLine{{Schedule: "*/5 * * * *", Command: "php ~/public_html/wp-cron.php"}},
		PHP:       PHP{Source: "ea-php82", Version: "8.2", Exact: true}}
}

func TestCheckAcceptsAWebsite(t *testing.T) {
	s := good()
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
}

func TestCheckRefusesWhatCannotBeHosted(t *testing.T) {
	cases := map[string]func(*Site){
		"source":          func(s *Site) { s.Source = "plesk" },
		"account":         func(s *Site) { s.Account = "Shop" },
		"domain":          func(s *Site) { s.Domain = "Example.COM" },
		"alias":           func(s *Site) { s.Aliases = []string{"example.com"} },
		"php":             func(s *Site) { s.PHP.Version = "7.3" },
		"docroot outside": func(s *Site) { s.DocRoot = "../etc" },
		"docroot abs":     func(s *Site) { s.DocRoot = "/var/www" },
		"other database":  func(s *Site) { s.Databases = []Database{{Name: "other_wp"}} },
		"bare database":   func(s *Site) { s.Databases = []Database{{Name: "shop_"}} },
		"twice":           func(s *Site) { s.Databases = append(s.Databases, s.Databases[0]) },
		"grant elsewhere": func(s *Site) { s.Users[0].Grants = []cpsource.Grant{{Database: "shop_other"}} },
		"setting name":    func(s *Site) { s.PHP.Settings = []Setting{{Name: "x;y", Value: "1"}} },
		"setting value": func(s *Site) {
			s.PHP.Settings = []Setting{{Name: "memory_limit", Value: "1\nauto_prepend_file=/etc/passwd"}}
		},
		"rewrite newline": func(s *Site) { s.Rules.Rewrites = []string{"RewriteRule ^ - [L]\nDeny"} },
		"too many":        func(s *Site) { s.Aliases = make([]string, MaxAliases+1) },
		"negative disk":   func(s *Site) { s.DiskUsedMiB = -1 },
	}
	for name, change := range cases {
		s := good()
		change(&s)
		if err := s.Check(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: Check = %v, want ErrInvalid", name, err)
		}
	}
}

func TestSkipIsBounded(t *testing.T) {
	var s Site
	for range MaxNotCarried * 2 {
		s.Skip("mail", strings.Repeat("x", 5000), "where\nnext")
	}
	if len(s.NotCarried) != MaxNotCarried || s.NotCarried[MaxNotCarried-1].Part != "more" {
		t.Fatalf("NotCarried = %d items, last %+v", len(s.NotCarried), s.NotCarried[len(s.NotCarried)-1])
	}
	if len(s.NotCarried[0].Text) > maxText || strings.Contains(s.NotCarried[0].Where, "\n") {
		t.Fatalf("an item is not one bounded line: %q", s.NotCarried[0].Where)
	}
}

func TestHtaccessSettingsCarryByTheCopysRule(t *testing.T) {
	file := `# BEGIN cPanel-generated php ini directives
<IfModule php8_module>
   php_flag display_errors Off
   php_value max_execution_time 300
   php_value memory_limit 256M
   php_value upload_max_filesize 64M
   php_value date.timezone "Europe/London"
   php_value error_reporting "E_ALL & ~E_NOTICE"
   php_value session.save_path "/var/cpanel/php/sessions/ea-php82"
   php_admin_value open_basedir /home/shop
   php_value memory_limit 512M
   php_value include_path ".:/opt/cpanel/ea-php82/root/usr/share/pear"
   php_flag zlib.output_compression maybe
   php_value default_charset UTF-8
   php_flag register_globals off
</IfModule>
RewriteEngine On
`
	var s Site
	s.HtaccessSettings("public_html/.htaccess", []byte(file))
	want := []Setting{
		{Name: "display_errors", Value: "off", From: "public_html/.htaccess line 3"},
		{Name: "max_execution_time", Value: "300", From: "public_html/.htaccess line 4"},
		{Name: "memory_limit", Value: "512M", From: "public_html/.htaccess line 11"},
		{Name: "upload_max_filesize", Value: "64M", From: "public_html/.htaccess line 6"},
		{Name: "date.timezone", Value: "Europe/London", From: "public_html/.htaccess line 7"},
	}
	if !reflect.DeepEqual(s.PHP.Settings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v", s.PHP.Settings, want)
	}
	for _, p := range s.PHP.Settings {
		if _, ok, _ := htaccess.CarryPHP(p.Name, p.Value, p.Value == "on" || p.Value == "off"); !ok {
			t.Errorf("%+v is not one the copy carries", p)
		}
	}
	var texts []string
	for _, item := range s.NotCarried {
		texts = append(texts, item.Where+": "+item.Text)
	}
	joined := strings.Join(texts, "\n")
	for _, w := range []string{
		"line 8: The PHP setting error_reporting is not carried: a value for error_reporting this server does not carry",
		"line 10: The PHP setting open_basedir is one only",
		"line 12: The PHP setting include_path is not carried: include_path names a file, folder or program",
		"line 13: The PHP setting zlib.output_compression is not carried: a value",
		"line 14: The PHP setting default_charset is not carried",
	} {
		if !strings.Contains(joined, w) {
			t.Errorf("not carried lacks %q:\n%s", w, joined)
		}
	}
	// cPanel's own session folder and Off for a removed setting do nothing
	// on either server, so they are neither carried nor listed.
	if strings.Contains(joined, "line 9") || strings.Contains(joined, "line 15") || len(s.NotCarried) != 5 {
		t.Errorf("not carried:\n%s", joined)
	}
}

func TestAddSettingTakesOnlyWhatTheCopyWrites(t *testing.T) {
	var s Site
	s.AddSetting("session.cookie_samesite", "Lax", "nginx line 4")
	s.AddSetting("precision", `14"; auto_prepend_file="/tmp/x`, "nginx line 7")
	s.AddSetting("display_errors", "on", "nginx line 8")
	s.AddSetting("error_reporting", "22527", "nginx line 9")
	want := []Setting{{Name: "display_errors", Value: "on", From: "nginx line 8"}, {Name: "error_reporting", Value: "22527", From: "nginx line 9"}}
	if !reflect.DeepEqual(s.PHP.Settings, want) || len(s.NotCarried) != 2 {
		t.Fatalf("settings %+v, not carried %+v", s.PHP.Settings, s.NotCarried)
	}
	if strings.Contains(s.NotCarried[1].Text, "/tmp/x") {
		t.Fatalf("a not carried value names the old server's path: %+v", s.NotCarried[1])
	}
}
