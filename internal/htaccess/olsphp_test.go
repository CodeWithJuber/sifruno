package htaccess

import (
	"reflect"
	"strings"
	"testing"
)

// olsLines reads "directive name value" lines of a phpIniOverride block,
// numbered from first, split as sitesource does.
func olsLines(first int, lines ...string) []PoolLine {
	var out []PoolLine
	for i, l := range lines {
		directive, rest, _ := strings.Cut(l, " ")
		name, value := rest, ""
		if j := strings.IndexAny(rest, " \t="); j >= 0 {
			name, value = rest[:j], strings.Trim(rest[j+1:], " \t")
		}
		out = append(out, PoolLine{Line: first + i, Directive: directive, Name: name, Value: value})
	}
	return out
}

// TestOLSPHPSettingsAsOpenLiteSpeedAppliesThem reads the lines as
// PHPConfig::parse and configPhpConfig apply them at v1.9.4: all php_value
// lines, then php_flag, then php_admin_value, then php_admin_flag; a later
// line for the same name (any case) takes its place and its kind.
func TestOLSPHPSettingsAsOpenLiteSpeedAppliesThem(t *testing.T) {
	f := "/usr/local/lsws/conf/vhosts/shop.example/vhost.conf"
	got, off := OLSPHPSettings(f, olsLines(20,
		"php_admin_value memory_limit 512M",
		"php_value memory_limit 128M",
		"php_value upload_max_filesize 8M",
		"php_value upload_max_filesize 64M",
		"php_value Max_Execution_Time 90",
		`php_value date.timezone "Europe/London"`,
		`php_value post_max_size "40M`,
		"php_value display_errors 1",
		"php_flag display_errors off",
		"php_flag log_errors yes",
		"php_flag html_errors ON",
		"php_admin_flag short_open_tag 1",
		"php_value short_open_tag 0",
		"php_value max_input_vars=3000",
	))
	if off != nil {
		t.Fatalf("PHP off at %+v", off)
	}
	want := []PHPSetting{
		{File: f, Line: 20, Name: "memory_limit", Value: "512M", Admin: true},
		{File: f, Line: 23, Name: "upload_max_filesize", Value: "64M"},
		{File: f, Line: 24, Name: "max_execution_time", Value: "90"},
		{File: f, Line: 25, Name: "date.timezone", Value: "Europe/London"},
		{File: f, Line: 26, Name: "post_max_size", Value: "40M"},
		{File: f, Line: 28, Name: "display_errors", Value: "off", Flag: true},
		// yes is not On or 1, so OpenLiteSpeed hands LSPHP 0.
		{File: f, Line: 29, Name: "log_errors", Value: "off", Flag: true},
		{File: f, Line: 30, Name: "html_errors", Value: "on", Flag: true},
		{File: f, Line: 31, Name: "short_open_tag", Value: "on", Flag: true, Admin: true},
		{File: f, Line: 33, Name: "max_input_vars", Value: "3000"},
	}
	if !reflect.DeepEqual(got.Settings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v", got.Settings, want)
	}
	if lock := []string{"memory_limit", "short_open_tag"}; !reflect.DeepEqual(got.Locked, lock) {
		t.Fatalf("locked %q, want %q", got.Locked, lock)
	}
	if len(got.NotCarried) != 0 || len(got.Warnings) != 0 || len(got.Own) != 0 {
		t.Fatalf("not carried %+v, warnings %+v, own %q", got.NotCarried, got.Warnings, got.Own)
	}
	for _, s := range got.Settings {
		if !CarriedPHPSetting(s) {
			t.Fatalf("%+v is not one the broker records", s)
		}
	}
}

// TestOLSPHPSettingsThatDoNotCarry: LSPHP takes a value as it is, so a
// constant expression is not a number there; CyberPanel's open_basedir is
// the server's own; folders of the old server are its own; a firewall file
// is a warning.
func TestOLSPHPSettingsThatDoNotCarry(t *testing.T) {
	f := "/usr/local/lsws/conf/vhosts/shop.example/vhost.conf"
	got, off := OLSPHPSettings(f, olsLines(5,
		`php_value error_reporting "E_ALL & ~E_NOTICE"`,
		`php_admin_value open_basedir "/tmp:/home/shop.example"`,
		"php_value error_log /home/shop.example/logs/php_error.log",
		"php_value session.save_path /home/shop.example/tmp",
		"php_value auto_prepend_file /home/shop.example/public_html/wordfence-waf.php",
		"php_value mbstring.language Neutral",
		"php_flag memory_limit on",
		"php_value magic_quotes_gpc 0",
	))
	if off != nil || len(got.Settings) != 0 {
		t.Fatalf("off %+v, settings %+v", off, got.Settings)
	}
	var notCarried []string
	for _, w := range got.NotCarried {
		notCarried = append(notCarried, w.Directive)
	}
	if want := []string{"error_reporting", "open_basedir", "mbstring.language", "memory_limit"}; !reflect.DeepEqual(notCarried, want) {
		t.Fatalf("not carried %q (%+v), want %q", notCarried, got.NotCarried, want)
	}
	if !strings.Contains(got.NotCarried[0].Reason, "whole number") || !strings.Contains(got.NotCarried[0].Reason, "was 0 on the old server: the website reported no errors at all") ||
		!strings.Contains(got.NotCarried[1].Reason, "security setting") {
		t.Fatalf("reasons %+v", got.NotCarried)
	}
	if want := []string{"error_log", "session.save_path"}; !reflect.DeepEqual(got.Own, want) {
		t.Fatalf("own %q, want %q", got.Own, want)
	}
	if want := []string{"open_basedir"}; !reflect.DeepEqual(got.Locked, want) {
		t.Fatalf("locked %q, want %q", got.Locked, want)
	}
	if len(got.Warnings) != 1 || got.Warnings[0].Line != 9 || !strings.HasPrefix(got.Warnings[0].Reason, "the old server's OpenLiteSpeed virtual host set it, which made PHP run a file before every script") {
		t.Fatalf("warnings %+v", got.Warnings)
	}
}

// TestOLSPHPReporting: PHP reads error_reporting with C's atoi, so an
// error_reporting value that does not carry was the number at its start
// on the old server, as LSPHP 8.3.37 showed with ini_set (the proof in
// docs/proofs/server-openlitespeed).
func TestOLSPHPReporting(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{`"E_ALL & ~E_NOTICE"`, "was 0 on the old server: the website reported no errors at all"},
		{"E_ALL", "was 0 on the old server: the website reported no errors at all"},
		{"0x10", "was 0 on the old server: the website reported no errors at all"},
		{`"32767 & ~8"`, "was 32767 on the old server."},
		{"1e3", "was 1 on the old server."},
		{`"+8 junk"`, "was 8 on the old server."},
		{"-0 x", "was 0 on the old server: the website reported no errors at all"},
		{"1234567890 & 1", ""},
	} {
		got, _ := OLSPHPSettings("/usr/local/lsws/conf/vhosts/a.example/vhost.conf", olsLines(5, "php_value error_reporting "+tc.value))
		if len(got.Settings) != 0 || len(got.NotCarried) != 1 {
			t.Fatalf("%s: settings %+v, not carried %+v", tc.value, got.Settings, got.NotCarried)
		}
		reason := got.NotCarried[0].Reason
		if tc.want == "" {
			if strings.Contains(reason, "on the old server") {
				t.Fatalf("%s: reason %q names a number atoi does not define", tc.value, reason)
			}
			continue
		}
		if !strings.Contains(reason, tc.want) || !strings.HasSuffix(reason, "Here it gets this server's default until you set it") {
			t.Fatalf("%s: reason %q, want %q", tc.value, reason, tc.want)
		}
	}
	// A number that carries says nothing more, and a php_flag line's value
	// is 0 or 1, which carries.
	got, _ := OLSPHPSettings("/usr/local/lsws/conf/vhosts/a.example/vhost.conf", olsLines(5, "php_value error_reporting 22527"))
	if len(got.Settings) != 1 || got.Settings[0].Value != "22527" || len(got.NotCarried) != 0 {
		t.Fatalf("22527: %+v", got)
	}
}

// TestOLSPHPEngineOff: LSPHP answers Forbidden to every script when the
// last engine line's value starts with 0, which a flag other than On or 1
// is; php_value engine off is the word "off", which does not.
func TestOLSPHPEngineOff(t *testing.T) {
	for _, tc := range []struct {
		lines []string
		off   int
	}{
		{[]string{"php_flag engine off"}, 1},
		{[]string{"php_value engine 0"}, 1},
		{[]string{"php_admin_flag engine no", "php_value engine 1"}, 1},
		{[]string{"php_value engine off"}, 0},
		{[]string{"php_value engine 0", "php_flag engine On"}, 0},
	} {
		got, off := OLSPHPSettings("vhost.conf", olsLines(1, tc.lines...))
		switch {
		case tc.off == 0 && off != nil, tc.off != 0 && (off == nil || off.Line != tc.off):
			t.Fatalf("%q: off %+v, want line %d", tc.lines, off, tc.off)
		case len(got.Settings) != 0 || len(got.NotCarried) != 0 || len(got.Locked) != 0:
			t.Fatalf("%q: engine set %+v", tc.lines, got)
		}
	}
}

func TestOLSValue(t *testing.T) {
	for in, want := range map[string]string{
		`"Europe/London"`: "Europe/London",
		`"256M`:           "256M",
		`256M"`:           `256M"`,
		` " 64M " `:       "64M",
		`"`:               "",
		`""`:              "",
		`"a"b"`:           `a"b`,
	} {
		if got := olsValue(in); got != want {
			t.Errorf("olsValue(%q) = %q, want %q", in, got, want)
		}
	}
}
