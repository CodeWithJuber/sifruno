package htaccess

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// vhostLines are "directive name value" lines at a virtual host's top
// level, numbered from first, as Apache splits them into two words.
func vhostLines(first int, lines ...string) []PoolLine {
	var out []PoolLine
	for i, l := range lines {
		f := strings.Fields(l)
		out = append(out, PoolLine{Line: first + i, Directive: f[0], Name: f[1], Value: f[2]})
	}
	return out
}

// mod_php keeps one entry per name for the virtual host, the last line's,
// whatever its kind (real_value_hnd's zend_hash_str_update_mem): a
// php_value after a php_admin_value takes its value and leaves it
// unlocked, and a php_admin_value after a php_value locks it. Apache
// 2.4.58 with mod_php 8.3.6 showed both (the live probe's cases b, d, e).
func TestApachePHPSettingsTheLastLineForANameWins(t *testing.T) {
	f := "/etc/httpd/conf.d/blog.conf"
	got, off := ApachePHPSettings(f, vhostLines(10,
		"php_value memory_limit 111M",
		"php_value memory_limit 122M",
		"php_admin_value upload_max_filesize 155M",
		"php_value upload_max_filesize 66M",
		"php_value post_max_size 66M",
		"php_admin_value post_max_size 155M",
	))
	want := []PHPSetting{
		{File: f, Line: 11, Name: "memory_limit", Value: "122M"},
		{File: f, Line: 13, Name: "upload_max_filesize", Value: "66M"},
		{File: f, Line: 15, Name: "post_max_size", Value: "155M", Admin: true},
	}
	if off != nil || !got.ModPHP || !reflect.DeepEqual(got.Settings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v (off %v, mod_php %v)", got.Settings, want, off, got.ModPHP)
	}
	// Each line a later one replaced is named, and none of them locks: the
	// php_admin_value at line 12 did nothing.
	var replaced []string
	for _, w := range got.NotCarried {
		replaced = append(replaced, fmt.Sprintf("%s line %d %s: %s", w.File, w.Line, w.Directive, w.Reason))
	}
	if len(got.AdminNotCarried) != 0 || !reflect.DeepEqual(replaced, []string{
		f + " line 10 memory_limit: a later line of the virtual host (line 11) sets it again, and mod_php keeps the later line",
		f + " line 12 upload_max_filesize: a later line of the virtual host (line 13) sets it again, and mod_php keeps the later line",
		f + " line 14 post_max_size: a later line of the virtual host (line 15) sets it again, and mod_php keeps the later line",
	}) {
		t.Fatalf("not carried %q, admin %+v", replaced, got.AdminNotCarried)
	}
	for _, s := range got.Settings {
		if !CarriedPHPSetting(s) {
			t.Fatalf("%+v is not one the broker records", s)
		}
	}
}

// Values as mod_php reads them: a php_flag value is on for On (any case)
// or 1 and off for anything else (real_flag_hnd), none is empty
// (real_value_hnd), and the value is set as it stands, so it carries by
// CarryPHP's rule. Names are looked up exactly as written.
func TestApachePHPSettingsReadValuesAsModPHPDoes(t *testing.T) {
	f := "/etc/apache2/sites-enabled/blog.conf"
	got, off := ApachePHPSettings(f, vhostLines(1,
		"php_flag display_errors ON",
		"php_flag log_errors yes",
		"php_admin_flag html_errors 1",
		"php_value short_open_tag Off",
		"php_value Max_Input_Vars 3000",
		"php_value error_reporting E_ALL",
		"php_admin_value memory_limit none",
		"php_admin_value open_basedir /var/www/blog:/tmp",
		"php_value register_globals off",
		"php_value date.timezone Europe/Berlin",
	))
	want := []PHPSetting{
		{File: f, Line: 1, Name: "display_errors", Value: "on", Flag: true},
		{File: f, Line: 2, Name: "log_errors", Value: "off", Flag: true},
		{File: f, Line: 3, Name: "html_errors", Value: "on", Flag: true, Admin: true},
		{File: f, Line: 4, Name: "short_open_tag", Value: "off", Flag: true},
		{File: f, Line: 10, Name: "date.timezone", Value: "Europe/Berlin"},
	}
	if off != nil || !reflect.DeepEqual(got.Settings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v", got.Settings, want)
	}
	notCarried := map[string]string{}
	for _, w := range got.NotCarried {
		notCarried[w.Directive] = w.Reason
	}
	if len(notCarried) != 2 ||
		notCarried["Max_Input_Vars"] != "PHP reads a setting's name exactly as written, and Max_Input_Vars is not one, so it did nothing on the old server either" ||
		!strings.HasPrefix(notCarried["error_reporting"], "a value for error_reporting this server does not carry: it must be a whole number") {
		t.Fatalf("not carried %+v", got.NotCarried)
	}
	// The php_admin lines that do not carry still locked their settings
	// there, so they are kept apart.
	admin := map[string]string{}
	for _, w := range got.AdminNotCarried {
		admin[w.Directive] = w.Reason
	}
	if len(admin) != 2 || !strings.HasPrefix(admin["memory_limit"], "a value for memory_limit this server does not carry") ||
		!strings.HasPrefix(admin["open_basedir"], "open_basedir is a security setting this server keeps for itself") {
		t.Fatalf("admin not carried %+v", got.AdminNotCarried)
	}
}

// A file PHP ran before every script is a warning, as from a pool, and
// none ran none.
func TestApachePHPSettingsWarnOfAFirewall(t *testing.T) {
	f := "/etc/httpd/conf.d/blog.conf"
	got, _ := ApachePHPSettings(f, vhostLines(5,
		"php_admin_value auto_prepend_file /var/www/blog/wordfence-waf.php",
		"php_value auto_append_file none",
	))
	if len(got.Settings) != 0 || len(got.NotCarried) != 0 || len(got.AdminNotCarried) != 0 || len(got.Warnings) != 1 {
		t.Fatalf("%+v", got)
	}
	if w := got.Warnings[0]; w.File != f || w.Line != 5 || w.Directive != "auto_prepend_file" || !strings.HasPrefix(w.Reason, "the old server's Apache virtual host set it for mod_php, which made PHP run a file before every script") {
		t.Fatalf("warning %+v", w)
	}
}

// engine is mod_php's own: off, php_handler hands every request back to
// Apache and no script runs. The last line for it decides; on is no
// setting to carry.
func TestApachePHPSettingsFindPHPTurnedOff(t *testing.T) {
	f := "/etc/httpd/conf.d/blog.conf"
	for _, tc := range []struct {
		lines []string
		off   int
	}{
		{[]string{"php_admin_flag engine off"}, 1},
		{[]string{"php_admin_flag engine yes"}, 1},
		{[]string{"php_value engine 0"}, 1},
		{[]string{"php_value engine none"}, 1},
		{[]string{"php_admin_flag engine On"}, 0},
		{[]string{"php_value engine yes"}, 0},
		{[]string{"php_value engine 2"}, 0},
		{[]string{"php_admin_flag engine off", "php_admin_flag engine on"}, 0},
		{[]string{"php_admin_flag engine on", "php_flag engine 0"}, 2},
		// Engine is no setting PHP knows, so it did nothing.
		{[]string{"php_admin_flag Engine off"}, 0},
	} {
		got, off := ApachePHPSettings(f, vhostLines(1, tc.lines...))
		line := 0
		if off != nil {
			line = off.Line
		}
		if line != tc.off || len(got.Settings) != 0 {
			t.Errorf("%q: off at line %d, want %d; %+v", tc.lines, line, tc.off, got.Settings)
		}
	}
}

func TestINIBoolReadsAsPHPDoes(t *testing.T) {
	for v, want := range map[string]bool{"on": true, "TRUE": true, "Yes": true, "1": true, " 12x": true, "-3": true,
		"off": false, "no": false, "": false, "0": false, "00": false, "x1": false, "+-1": false, "none": false} {
		if got := iniBool(v); got != want {
			t.Errorf("%q: %v, want %v", v, got, want)
		}
	}
}
