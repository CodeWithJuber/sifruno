package htaccess

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fpmUserINI is a document root's .user.ini on a plain server with PHP-FPM:
// the forms PHP's INI scanner reads, with a byte order mark and CRLF line
// ends as an editor on Windows writes them.
const fpmUserINI = "\xef\xbb\xbf; Settings for this site\r\n" +
	"memory_limit = 256M\r\n" +
	"upload_max_filesize = \"64M\"\r\n" +
	"post_max_size='64M' ; uploads\r\n" +
	"display_errors = Off\r\n" +
	"max_execution_time = 300 ; seconds\r\n" +
	"date.timezone = \"Europe/Berlin\"\r\n" +
	"error_reporting = E_ALL & ~E_DEPRECATED & ~E_STRICT\r\n" +
	"output_buffering = 4096\r\n" +
	"short_open_tag = yes\r\n" +
	"[PHP]\r\n" +
	"max_input_vars = 3000\r\n" +
	"memory_limit = 512M\r\n"

func TestUserINISettingsReadPHPsForms(t *testing.T) {
	got := UserINISettings(".user.ini", []byte(fpmUserINI))
	want := []PHPSetting{
		{File: ".user.ini", Line: 13, Name: "memory_limit", Value: "512M"},
		{File: ".user.ini", Line: 3, Name: "upload_max_filesize", Value: "64M"},
		{File: ".user.ini", Line: 4, Name: "post_max_size", Value: "64M"},
		{File: ".user.ini", Line: 5, Name: "display_errors", Value: "off", Flag: true},
		{File: ".user.ini", Line: 6, Name: "max_execution_time", Value: "300"},
		{File: ".user.ini", Line: 7, Name: "date.timezone", Value: "Europe/Berlin"},
		{File: ".user.ini", Line: 8, Name: "error_reporting", Value: "22527"},
		{File: ".user.ini", Line: 9, Name: "output_buffering", Value: "4096"},
		{File: ".user.ini", Line: 10, Name: "short_open_tag", Value: "on", Flag: true},
		{File: ".user.ini", Line: 12, Name: "max_input_vars", Value: "3000"},
	}
	if !reflect.DeepEqual(got.Settings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v", got.Settings, want)
	}
	if len(got.NotCarried) != 0 || len(got.Warnings) != 0 {
		t.Fatalf("not carried %+v, warnings %+v", got.NotCarried, got.Warnings)
	}
	for _, s := range got.Settings {
		if !CarriedPHPSetting(s) {
			t.Fatalf("%+v is not one the broker records", s)
		}
	}
}

func TestUserINILinesThatDoNotCarry(t *testing.T) {
	for _, tc := range []struct {
		line, name, reason string
	}{
		{"open_basedir = /home/a", "open_basedir", "security setting"},
		{"session.save_path = \"/var/lib/php/sessions\"", "session.save_path", "names a file, folder or program"},
		{"default_charset = UTF-8", "default_charset", "does not carry"},
		{"Memory_Limit = 1G", "Memory_Limit", "exactly as written"},
		{"memory_limit = ${PHP_MEMORY}", "memory_limit", "${...}"},
		{"memory_limit = \"${PHP_MEMORY}\"", "memory_limit", "${...}"},
		{`memory_limit = "1G\"`, "memory_limit", "form this server does not read"},
		{"memory_limit = \"256M", "memory_limit", "form this server does not read"},
		{"memory_limit = \"256\" \"M\"", "memory_limit", "form this server does not read"},
		{"memory_limit = 256 MB", "memory_limit", "a size such as 256M"},
		{"memory_limit =", "memory_limit", "a size such as 256M"},
		{"display_errors = stderr", "display_errors", "On, Off, 1 or 0"},
		{"short_open_tag = maybe", "short_open_tag", "may show its code as text: change those tags to <?php before cutover"},
		{"error_reporting = E_ALL & ~E_FOO", "error_reporting", "form this server does not read"},
		{"error_reporting = ~E_NOTICE", "error_reporting", "whole number"},
		{"error_reporting = 010 | E_ERROR", "error_reporting", "form this server does not read"},
		{"error_reporting = ((((((((((E_ALL))))))))))", "error_reporting", "form this server does not read"},
		{"just a line", "", "not a setting = value pair"},
		{"= 1", "", "not a setting = value pair"},
	} {
		got := UserINISettings(".user.ini", []byte("; first\n"+tc.line+"\n"))
		if len(got.Settings) != 0 || len(got.NotCarried) != 1 || len(got.Warnings) != 0 {
			t.Fatalf("%q: %+v", tc.line, got)
		}
		n := got.NotCarried[0]
		if n.File != ".user.ini" || n.Line != 2 || n.Directive != tc.name || !strings.Contains(n.Reason, tc.reason) {
			t.Fatalf("%q: %+v", tc.line, n)
		}
	}
}

func TestUserINILinesThatDoNothingEitherWay(t *testing.T) {
	for _, text := range []string{
		"",
		"; memory_limit = 1G\n",
		"# memory_limit = 1G\n",
		"register_globals = Off\n",
		"magic_quotes_gpc = 0\n",
		"auto_prepend_file = none\n",
		"auto_prepend_file = \"\"\n",
		"[PHP]\n",
	} {
		if got := UserINISettings(".user.ini", []byte(text)); !reflect.DeepEqual(got, PHPINI{}) {
			t.Fatalf("%q: %+v", text, got)
		}
	}
}

func TestUserINISectionsForOnePathOrHost(t *testing.T) {
	got := UserINISettings(".user.ini", []byte("memory_limit = 128M\n[PATH=/home/a/public_html/admin]\nmemory_limit = 1G\n[host=example.com]\nmax_input_vars = 9000\n[PHP]\nmax_input_vars = 3000\n"))
	want := []PHPSetting{{File: ".user.ini", Line: 1, Name: "memory_limit", Value: "128M"}, {File: ".user.ini", Line: 7, Name: "max_input_vars", Value: "3000"}}
	if !reflect.DeepEqual(got.Settings, want) || len(got.NotCarried) != 2 || got.NotCarried[0].Line != 3 || got.NotCarried[1].Line != 5 ||
		!strings.Contains(got.NotCarried[0].Reason, "that path or host only") {
		t.Fatalf("%+v", got)
	}
}

// PHP-FPM drops a section line in a fastcgi_param's value
// (fastcgi_ini_parser), so the lines after it applied to every request.
func TestNginxParamSectionsApplyEverywhere(t *testing.T) {
	value := "max_execution_time=17\n[PATH=/nowhere/at/all]\nmemory_limit=333M\n[HOST=other.example]\nmax_input_vars=9000"
	got := PHPValueSettings("site.conf", 12, value)
	want := []PHPSetting{{File: "site.conf", Line: 12, Name: "max_execution_time", Value: "17"}, {File: "site.conf", Line: 12, Name: "memory_limit", Value: "333M"}, {File: "site.conf", Line: 12, Name: "max_input_vars", Value: "9000"}}
	if !reflect.DeepEqual(got.Settings, want) || len(got.NotCarried) != 0 {
		t.Fatalf("%+v", got)
	}
	admin := PHPAdminValueSettings("site.conf", 13, "[HOST=other.example]\nmemory_limit=444M")
	if len(admin.Settings) != 1 || admin.Settings[0].Name != "memory_limit" || admin.Settings[0].Value != "444M" || !admin.Settings[0].Admin || len(admin.AdminNotCarried) != 0 {
		t.Fatalf("%+v", admin)
	}
}

func TestUserINIFirewallIsAWarning(t *testing.T) {
	got := UserINISettings(".user.ini", []byte(wordfenceUserINI))
	if len(got.Settings) != 0 || len(got.NotCarried) != 0 || len(got.Warnings) != 1 {
		t.Fatalf("%+v", got)
	}
	w := got.Warnings[0]
	if w.File != ".user.ini" || w.Line != 2 || w.Directive != "auto_prepend_file" || !strings.Contains(w.Reason, ".user.ini") || !strings.Contains(w.Reason, "before cutover") {
		t.Fatalf("%+v", w)
	}
}

func TestErrorReportingExpressions(t *testing.T) {
	for in, want := range map[string]string{
		"E_ALL":                              "32767",
		"-1":                                 "-1",
		"32767":                              "32767",
		"E_ALL & ~E_NOTICE":                  "32759",
		"E_ALL & ~E_NOTICE | E_STRICT":       "32759",
		"E_WARNING | E_ERROR & E_ERROR":      "1",
		"E_ERROR|E_WARNING|E_PARSE":          "7",
		"(E_ALL ^ E_NOTICE)":                 "32759",
		"E_ALL & ~(E_NOTICE | E_DEPRECATED)": "24567",
		"!0":                                 "1",
		"!E_ALL":                             "0",
		"0":                                  "0",
	} {
		got := UserINISettings(".user.ini", []byte("error_reporting = "+in+"\n"))
		if len(got.Settings) != 1 || got.Settings[0].Value != want {
			t.Fatalf("%q: %+v, want %s", in, got, want)
		}
	}
}

func TestOnOffSettingsReadINIBooleans(t *testing.T) {
	for in, want := range map[string]string{
		"On": "on", "TRUE": "on", "yes": "on", "1": "on", `"On"`: "on", `'yes'`: "on",
		"Off": "off", "false": "off", "No": "off", "none": "off", "null": "off", "0": "off", "": "off", `""`: "off",
	} {
		got := UserINISettings(".user.ini", []byte("log_errors = "+in+"\n"))
		if len(got.Settings) != 1 || got.Settings[0].Value != want || !got.Settings[0].Flag {
			t.Fatalf("%q: %+v, want %s", in, got, want)
		}
	}
	got := UserINISettings(".user.ini", []byte("zlib.output_compression = 8192\noutput_buffering = On\n"))
	want := []PHPSetting{{File: ".user.ini", Line: 1, Name: "zlib.output_compression", Value: "8192"}, {File: ".user.ini", Line: 2, Name: "output_buffering", Value: "on", Flag: true}}
	if !reflect.DeepEqual(got.Settings, want) {
		t.Fatalf("%+v", got.Settings)
	}
}

func TestPHPValueSettings(t *testing.T) {
	got := PHPValueSettings("/etc/nginx/conf.d/shop.conf", 14, "upload_max_filesize=64M\n post_max_size = 64M \nauto_prepend_file=/var/www/shop/wordfence-waf.php\nopen_basedir=/var/www/shop\n")
	want := []PHPSetting{
		{File: "/etc/nginx/conf.d/shop.conf", Line: 14, Name: "upload_max_filesize", Value: "64M"},
		{File: "/etc/nginx/conf.d/shop.conf", Line: 14, Name: "post_max_size", Value: "64M"},
	}
	if !reflect.DeepEqual(got.Settings, want) || len(got.NotCarried) != 1 || got.NotCarried[0].Directive != "open_basedir" || got.NotCarried[0].Line != 14 {
		t.Fatalf("%+v", got)
	}
	if len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0].Reason, "PHP_VALUE") || got.Warnings[0].Directive != "auto_prepend_file" {
		t.Fatalf("%+v", got.Warnings)
	}
}

func TestPHPValueLinesThatNameNginxVariables(t *testing.T) {
	got := PHPValueSettings("shop.conf", 3, "open_basedir=$document_root:/tmp\nauto_prepend_file=$document_root/wordfence-waf.php\nmemory_limit=\"$mem\"\nmax_input_vars=3000")
	if len(got.Settings) != 1 || got.Settings[0].Name != "max_input_vars" || len(got.NotCarried) != 2 || len(got.Warnings) != 1 {
		t.Fatalf("%+v", got)
	}
	for _, n := range got.NotCarried {
		if !strings.Contains(n.Reason, "nginx variable") {
			t.Fatalf("%+v", n)
		}
	}
	// In a .user.ini a $ is PHP's own, as ${...}.
	if got := UserINISettings(".user.ini", []byte("memory_limit = \"$mem\"\n")); len(got.NotCarried) != 1 || strings.Contains(got.NotCarried[0].Reason, "nginx") {
		t.Fatalf("%+v", got)
	}
}

func TestMergePHPSettingsLaterWins(t *testing.T) {
	htaccess := []PHPSetting{{File: ".htaccess", Line: 2, Name: "memory_limit", Value: "128M"}, {File: ".htaccess", Line: 3, Name: "max_input_vars", Value: "2000"}}
	value := []PHPSetting{{File: "nginx.conf", Line: 9, Name: "max_input_vars", Value: "5000"}, {File: "nginx.conf", Line: 9, Name: "post_max_size", Value: "32M"}}
	userINI := []PHPSetting{{File: ".user.ini", Line: 1, Name: "memory_limit", Value: "256M"}}
	got := MergePHPSettings(htaccess, value, userINI)
	want := []PHPSetting{userINI[0], value[0], value[1]}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	if htaccess[0].Value != "128M" {
		t.Fatal("MergePHPSettings changed its input")
	}
}

// PHP_VALUE changes the value of a setting a pool's php_admin line set,
// but not its lock (fpm_php_zend_ini_alter_master): PHP-FPM 8.3.6 applied
// PHP_VALUE's 64M over the pool's php_admin_value 32M
// (docs/proofs/server-fpm-pool-settings), and a .user.ini still could not
// change it.
func TestMergePHPSettingsKeepsAPoolsLockUnderPHPValue(t *testing.T) {
	pool := []PHPSetting{{File: "blog.conf", Line: 14, Name: "upload_max_filesize", Value: "32M", Admin: true}, {File: "blog.conf", Line: 15, Name: "max_input_vars", Value: "2000"}}
	value := PHPValueSettings("conf.d/blog.conf", 10, "upload_max_filesize=64M\nmax_input_vars=3000").Settings
	got := MergePHPSettings(nil, pool, value)
	want := []PHPSetting{
		{File: "conf.d/blog.conf", Line: 10, Name: "upload_max_filesize", Value: "64M", Admin: true},
		{File: "conf.d/blog.conf", Line: 10, Name: "max_input_vars", Value: "3000"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("merged\n%+v\nwant\n%+v", got, want)
	}
	if value[0].Admin {
		t.Fatal("MergePHPSettings changed its input")
	}
}

func TestININotCarriedIsBounded(t *testing.T) {
	got := UserINISettings(".user.ini", []byte(strings.Repeat("default_charset = UTF-8\n", MaxININotCarried+10)))
	if len(got.NotCarried) != MaxININotCarried {
		t.Fatalf("%d lines", len(got.NotCarried))
	}
}

func TestScanKeepsTheDocumentRootUserINISettings(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"public_html/.user.ini":      "memory_limit = 256M\nopen_basedir = /x\n",
		"public_html/blog/.user.ini": "memory_limit = 1G\n",
	})
	report, err := Scan(filepath.Join(root, "public_html"), LayoutSingle, DefaultLimits())
	if err != nil || len(report.Sites) != 1 {
		t.Fatalf("%v %+v", err, report)
	}
	got := report.Sites[0].UserINIPHP
	if len(got.Settings) != 1 || got.Settings[0].Value != "256M" || got.Settings[0].File != ".user.ini" || len(got.NotCarried) != 1 {
		t.Fatalf("%+v", got)
	}
	// ConvertSite leaves them to the caller: a cPanel site's PHP may not
	// read .user.ini.
	if conv := ConvertSite(report.Sites[0]); !conv.Native || len(conv.PHPSettings) != 0 {
		t.Fatalf("%+v", conv)
	}
}

func FuzzUserINISettings(f *testing.F) {
	f.Add([]byte(fpmUserINI))
	f.Add([]byte(wordfenceUserINI))
	f.Add([]byte("error_reporting = (E_ALL & ~E_NOTICE) | !0 ^ 3\n[PATH=/x]\nmemory_limit=1G\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		got := UserINISettings(".user.ini", data)
		seen := map[string]bool{}
		for _, s := range got.Settings {
			if !CarriedPHPSetting(s) || seen[s.Name] {
				t.Fatalf("%+v is not one the broker records, or twice", s)
			}
			seen[s.Name] = true
		}
		if len(got.Settings) > MaxSitePHPSettings || len(got.NotCarried) > MaxININotCarried {
			t.Fatalf("%d settings, %d not carried", len(got.Settings), len(got.NotCarried))
		}
	})
}
