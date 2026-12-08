package htaccess

import (
	"reflect"
	"strings"
	"testing"
)

// poolLines reads "directive[name] = value" lines, numbered from first.
func poolLines(first int, lines ...string) []PoolLine {
	var out []PoolLine
	for i, l := range lines {
		directive, rest, _ := strings.Cut(l, "[")
		name, value, _ := strings.Cut(rest, "]")
		value = strings.TrimPrefix(strings.TrimSpace(value), "=")
		out = append(out, PoolLine{Line: first + i, Directive: directive, Name: name, Value: value})
	}
	return out
}

// TestFPMPoolSettingsAsPHPFPMAppliesThem reads the pool PHP-FPM 8.3.6 ran
// in docs/proofs/server-fpm-pool-settings, where ini_get gave
// memory_limit 128M, upload_max_filesize 32M, max_input_time 44 and
// session.gc_maxlifetime 1111: the first line of a kind wins, and a
// php_admin line wins over a php_value one.
func TestFPMPoolSettingsAsPHPFPMAppliesThem(t *testing.T) {
	got := FPMPoolSettings("/etc/php-fpm.d/www.conf", poolLines(10,
		"php_value[memory_limit] = 128M",
		"php_value[memory_limit] = 256M",
		"php_admin_value[upload_max_filesize] = 32M",
		"php_value[upload_max_filesize] = 16M",
		"php_flag[display_errors] = off",
		"php_admin_value[max_execution_time] = 77",
		"php_value[max_input_vars] = 3000",
		`php_value[post_max_size] = "40M" ; quoted, with a comment`,
		"php_value[date.timezone] = Europe/Paris",
		"php_value[error_reporting] = E_ALL & ~E_NOTICE",
		"php_admin_flag[log_errors] = yes",
		"php_value[max_input_time] = 33",
		"php_admin_value[max_input_time] = 44",
		"php_value[max_input_time] = 22",
		"php_value[session.gc_maxlifetime] = 1111",
		"php_value[session.gc_maxlifetime] = 2222",
		"php_value[session.gc_maxlifetime] = 3333",
	))
	f := "/etc/php-fpm.d/www.conf"
	want := []PHPSetting{
		{File: f, Line: 10, Name: "memory_limit", Value: "128M"},
		{File: f, Line: 12, Name: "upload_max_filesize", Value: "32M", Admin: true},
		{File: f, Line: 14, Name: "display_errors", Value: "off", Flag: true},
		{File: f, Line: 15, Name: "max_execution_time", Value: "77", Admin: true},
		{File: f, Line: 16, Name: "max_input_vars", Value: "3000"},
		{File: f, Line: 17, Name: "post_max_size", Value: "40M"},
		{File: f, Line: 18, Name: "date.timezone", Value: "Europe/Paris"},
		{File: f, Line: 19, Name: "error_reporting", Value: "32759"},
		{File: f, Line: 20, Name: "log_errors", Value: "on", Flag: true, Admin: true},
		{File: f, Line: 22, Name: "max_input_time", Value: "44", Admin: true},
		{File: f, Line: 24, Name: "session.gc_maxlifetime", Value: "1111"},
	}
	if !reflect.DeepEqual(got.Settings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v", got.Settings, want)
	}
	if lock := []string{"upload_max_filesize", "max_execution_time", "log_errors", "max_input_time"}; !reflect.DeepEqual(got.Locked, lock) {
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

// TestFPMPoolSettingsOfRHELsOwnPool reads the PHP lines of the www.conf
// RHEL and Remi ship: where PHP keeps its log, sessions and caches is the
// server's own, and log_errors carries.
func TestFPMPoolSettingsOfRHELsOwnPool(t *testing.T) {
	got := FPMPoolSettings("/etc/php-fpm.d/www.conf", poolLines(415,
		"php_admin_value[error_log] = /var/log/php-fpm/www-error.log",
		"php_admin_flag[log_errors] = on",
		"php_value[session.save_handler] = files",
		"php_value[session.save_path]    = /var/lib/php/session",
		"php_value[soap.wsdl_cache_dir]  = /var/lib/php/wsdlcache",
	))
	want := []PHPSetting{{File: "/etc/php-fpm.d/www.conf", Line: 416, Name: "log_errors", Value: "on", Flag: true, Admin: true}}
	if !reflect.DeepEqual(got.Settings, want) {
		t.Fatalf("settings %+v, want %+v", got.Settings, want)
	}
	if own := []string{"error_log", "session.save_handler", "session.save_path", "soap.wsdl_cache_dir"}; !reflect.DeepEqual(got.Own, own) {
		t.Fatalf("own %q, want %q", got.Own, own)
	}
	if len(got.NotCarried) != 0 || len(got.Warnings) != 0 {
		t.Fatalf("not carried %+v, warnings %+v", got.NotCarried, got.Warnings)
	}
}

func TestFPMPoolLinesThatDoNotCarry(t *testing.T) {
	for _, tc := range []struct {
		line, name, reason string
	}{
		{"php_value[ max_input_vars ] = 1234", "max_input_vars", "spaces included"},
		{`php_flag[display_errors] = "On"`, "display_errors", "does not start with another value"},
		{"php_flag[display_errors] = 2", "display_errors", "does not start with another value"},
		{"php_flag[memory_limit] = on", "memory_limit", "this server does not carry"},
		{"php_admin_value[memory_limit] = ${MEMORY}", "memory_limit", "environment variable"},
		{"php_value[date.timezone] = $pool", "date.timezone", "names the pool ($pool)"},
		{"php_value[max_input_vars] = ${VARS}", "max_input_vars", "environment variable"},
		{"php_admin_value[open_basedir] = /home/shop/public_html:/tmp", "open_basedir", "security setting"},
		{"php_admin_value[disable_functions] = exec,passthru", "disable_functions", "security setting"},
		{"php_value[session.save_handler] = redis", "session.save_handler", "does not carry"},
		{"php_value[Memory_Limit] = 64M", "Memory_Limit", "exactly as written"},
	} {
		got := FPMPoolSettings("pool.conf", poolLines(7, tc.line))
		if len(got.Settings) != 0 || len(got.NotCarried) != 1 {
			t.Fatalf("%s: settings %+v, not carried %+v", tc.line, got.Settings, got.NotCarried)
		}
		w := got.NotCarried[0]
		if w.Line != 7 || w.Directive != tc.name || !strings.Contains(w.Reason, tc.reason) {
			t.Fatalf("%s: %+v, want %s and %q", tc.line, w, tc.name, tc.reason)
		}
	}
}

func TestFPMPoolFirewallIsAWarning(t *testing.T) {
	got := FPMPoolSettings("pool.conf", poolLines(3, "php_admin_value[auto_prepend_file] = /home/shop/wordfence-waf.php"))
	if len(got.Warnings) != 1 || got.Warnings[0].Line != 3 || !strings.Contains(got.Warnings[0].Reason, "PHP-FPM pool for the website set it, which made PHP run a file before every script") {
		t.Fatalf("warnings %+v", got.Warnings)
	}
	if !reflect.DeepEqual(got.Locked, []string{"auto_prepend_file"}) {
		t.Fatalf("locked %q", got.Locked)
	}
}
