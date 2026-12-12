package htaccess

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// cpanelINIBlock is what cPanel's MultiPHP INI Editor writes into a root
// .htaccess for the DSO and LSAPI handlers.
const cpanelINIBlock = `# BEGIN cPanel-generated php ini directives, do not edit
# Manual editing of this file may result in unexpected behavior.
# To make changes to this file, use the cPanel MultiPHP INI Editor (Home >> Software >> MultiPHP INI Editor)
# For more information, read our documentation (https://go.cpanel.net/EA4ModifyINI)
<IfModule php8_module>
   php_flag display_errors Off
   php_value max_execution_time 300
   php_value max_input_time 600
   php_value max_input_vars 3000
   php_value memory_limit 512M
   php_value post_max_size 128M
   php_value session.gc_maxlifetime 1440
   php_value session.save_path "/var/cpanel/php/sessions/ea-php81"
   php_value upload_max_filesize 128M
   php_flag zlib.output_compression Off
</IfModule>
<IfModule lsapi_module>
   php_flag display_errors Off
   php_value max_execution_time 300
   php_value max_input_time 600
   php_value max_input_vars 3000
   php_value memory_limit 512M
   php_value post_max_size 128M
   php_value session.gc_maxlifetime 1440
   php_value session.save_path "/var/cpanel/php/sessions/ea-php81"
   php_value upload_max_filesize 128M
   php_flag zlib.output_compression Off
</IfModule>
# END cPanel-generated php ini directives, do not edit
`

func TestPHPLines(t *testing.T) {
	converted := func(name, value string, flag bool) *PHPSetting {
		return &PHPSetting{Line: 1, Name: name, Value: value, Flag: flag}
	}
	for _, tc := range []struct {
		text     string
		handling Handling
		setting  *PHPSetting
		reason   string
	}{
		{"php_value memory_limit 256M", HandlingConverted, converted("memory_limit", "256M", false), ""},
		{"php_value memory_limit -1", HandlingConverted, converted("memory_limit", "-1", false), ""},
		{"php_value Memory_Limit 1G", HandlingConverted, converted("memory_limit", "1G", false), ""},
		{"php_value upload_max_filesize 134217728", HandlingConverted, converted("upload_max_filesize", "134217728", false), ""},
		{"php_value max_execution_time 0", HandlingConverted, converted("max_execution_time", "0", false), ""},
		{"php_value max_input_time -1", HandlingConverted, converted("max_input_time", "-1", false), ""},
		{"php_value error_reporting 32767", HandlingConverted, converted("error_reporting", "32767", false), ""},
		{"php_flag display_errors On", HandlingConverted, converted("display_errors", "on", true), ""},
		{"php_flag log_errors 1", HandlingConverted, converted("log_errors", "on", true), ""},
		{"php_value display_errors 0", HandlingConverted, converted("display_errors", "off", true), ""},
		{"php_value output_buffering 4096", HandlingConverted, converted("output_buffering", "4096", false), ""},
		{"php_flag output_buffering off", HandlingConverted, converted("output_buffering", "off", true), ""},
		{`php_value date.timezone "Europe/Berlin"`, HandlingConverted, converted("date.timezone", "Europe/Berlin", false), ""},
		{"php_value date.timezone America/Argentina/Buenos_Aires", HandlingConverted, converted("date.timezone", "America/Argentina/Buenos_Aires", false), ""},
		{"php_flag magic_quotes_gpc off", HandlingIgnored, nil, "removed"},
		{`php_value session.save_path "/var/cpanel/php/sessions/ea-php74"`, HandlingSifruno, nil, "session folder"},
		// Refused, each with why.
		{"php_value upload_max_filesize -1", "", nil, "a size such as 256M"},
		{"php_value memory_limit 256MB", "", nil, "a size such as 256M"},
		{"php_value memory_limit 99999999G", "", nil, "a size"},
		{"php_flag display_errors yes", "", nil, "On, Off, 1 or 0"},
		{"php_flag memory_limit 1", "", nil, "a size"},
		{"php_value error_reporting E_ALL", "", nil, "whole number"},
		{"php_value date.timezone ../../etc/passwd", "", nil, "time zone"},
		{"php_value max_input_vars 3000 4000", "", nil, "one value"},
		{"php_value auto_prepend_file /home/u/public_html/wordfence-waf.php", "", nil, "firewall"},
		{"php_value auto_append_file /home/u/public_html/end.php", "", nil, "after every script"},
		{"php_value open_basedir none", "", nil, "security setting"},
		{"php_value disable_functions exec", "", nil, "security setting"},
		{"php_value include_path .:/usr/share/php", "", nil, "names a file, folder or program"},
		{"php_value sendmail_path /usr/sbin/sendmail", "", nil, "names a file, folder or program"},
		{"php_value session.save_path /home/u/tmp", "", nil, "names a file, folder or program"},
		{"php_value xdebug.output_dir /tmp", "", nil, "names a file or folder"},
		{"php_value session.name SHOP", "", nil, "does not carry"},
		{"php_flag register_globals on", "", nil, "PHP 5.4 removed it"},
		{"php_flag asp_tags off", HandlingIgnored, nil, "PHP 7.0 removed"},
		{"php_admin_value memory_limit 256M", "", nil, "administrator"},
		{"php_admin_flag display_errors off", "", nil, "administrator"},
	} {
		r := ClassifyFile(".htaccess", "/", []byte(tc.text+"\n"))
		if len(r.Findings) != 1 {
			t.Fatalf("%q: findings %+v", tc.text, r.Findings)
		}
		g := r.Findings[0]
		if g.Handling != tc.handling || !reflect.DeepEqual(g.PHPSetting, tc.setting) || !strings.Contains(g.Reason, tc.reason) {
			t.Errorf("%q: handling %q setting %+v reason %q; want %q %+v %q", tc.text, g.Handling, g.PHPSetting, g.Reason, tc.handling, tc.setting, tc.reason)
		}
		if g.Category != CategoryPHPSettings {
			t.Errorf("%q: category %s", tc.text, g.Category)
		}
	}
}

// generalRefusal is the start of phpRefusal's reason for a setting it has
// no words of its own for.
const generalRefusal = "a PHP setting this server does not carry, as it carries only"

// checkReasonShape fails a reason the callers cannot show whole: one that is
// not printable ASCII, ends with a full stop they add again, or is so long
// that tierRefusals, which keeps a refused line's last 512 bytes with its
// file, line and directive in front, would cut its start.
func checkReasonShape(t *testing.T, what, reason string) {
	t.Helper()
	for _, c := range []byte(reason) {
		if c < 0x20 || c > 0x7e {
			t.Errorf("%s: the reason has a byte tierRefusals drops (%#x): %q", what, c, reason)
			break
		}
	}
	if strings.HasSuffix(reason, ".") || len(reason) > 420 {
		t.Errorf("%s: the reason ends with a full stop or has %d bytes (420 at most): %q", what, len(reason), reason)
	}
}

// The settings old sites set most that this server does not carry each say
// what the setting did, what changes here and what to do, and none of them
// carries.
func TestPHPRefusalReasons(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		flag        bool
		want        []string
	}{
		// Extensions come from this server's PHP build.
		{"extension", "redis.so", false, []string{"extension names a PHP extension for PHP to load (redis.so)", "does not load extensions a website names", "installed with its PHP version", "Check on the copy before cutover"}},
		{"extension", "/opt/alt/php74/usr/lib64/php/modules/imagick.so", false, []string{"(imagick.so)", "Check on the copy before cutover"}},
		{"extension", `C:\php\ext\php_redis.dll`, false, []string{"(php_redis.dll)"}},
		{"zend_extension", "/usr/local/ioncube/ioncube_loader_lin_8.1.so", false, []string{"zend_extension names a Zend extension for PHP to load (ioncube_loader_lin_8.1.so)", "ionCube Loader", "only from its php.ini files", "installed with each version", "Check on the copy before cutover", "encoded files stop with an error"}},
		{"zend_extension", "xdebug.so", false, []string{"(xdebug.so)", "Xdebug"}},
		// Security settings are the server's.
		{"allow_url_fopen", "on", true, []string{"allow_url_fopen is a security setting this server keeps for itself; a website does not set it here"}},
		{"allow_url_include", "1", false, []string{"allow_url_include is a security setting this server keeps for itself; a website does not set it here"}},
		{"file_uploads", "on", true, []string{"file_uploads is a setting this server keeps for itself", "takes uploaded files for every website"}},
		// Tuning is the server's, and needs nothing.
		{"opcache.memory_consumption", "256", false, []string{"opcache.memory_consumption tunes PHP's cache of compiled scripts", "nothing needs doing"}},
		{"opcache.enable", "off", true, []string{"opcache.enable tunes", "nothing needs doing"}},
		{"realpath_cache_size", "4096K", false, []string{"realpath_cache_size tunes PHP's cache of file paths", "nothing needs doing"}},
		{"realpath_cache_ttl", "600", false, []string{"realpath_cache_ttl tunes", "nothing needs doing"}},
		{"suhosin.post.max_vars", "5000", false, []string{"belongs to Suhosin", "does nothing here", "max_input_vars, which does carry"}},
		// A value that names a folder still says so, whatever the setting.
		{"opcache.file_cache", "/home/u/.opcache", false, []string{"names a file or folder of the old server"}},
		// Settings PHP removed: what they did, the version, and what to do.
		{"register_globals", "on", true, []string{"register_globals made each request's variables", "PHP 5.4 removed it", "which is all this server runs", "older than 5.4", "update the website's code before cutover"}},
		{"magic_quotes_gpc", "1", false, []string{"added a backslash before each quote", "PHP 5.4 removed it", "which is all this server runs"}},
		{"magic_quotes_runtime", "on", true, []string{"data read from files and databases", "PHP 5.4 removed it"}},
		{"safe_mode", "on", true, []string{"PHP 5.4 removed it"}},
		{"asp_tags", "on", true, []string{"between <% and %>", "shows as text", "PHP 7.0 removed it", "which is all this server runs", "older than 7.0"}},
		{"always_populate_raw_post_data", "-1", false, []string{"$HTTP_RAW_POST_DATA", "PHP 7.0 removed it", "which is all this server runs"}},
		{"mbstring.func_overload", "2", false, []string{"multibyte mb_ functions", "Bitrix", "PHP 8.0 removed it", "does not carry it for PHP 7.4 either", "older than 8.0", "update the website's code before cutover"}},
		{"mbstring.func_overload", "0", false, []string{"PHP 8.0 removed it", "does not carry it for PHP 7.4 either"}},
		{"track_errors", "on", true, []string{"$php_errormsg", "error_get_last()", "PHP 8.0 removed it", "PHP 7.4 either"}},
		// The character set: UTF-8 changes nothing, another may.
		{"default_charset", "UTF-8", false, []string{"Content-Type header", "does not carry", "its PHP uses UTF-8, as this line does, so nothing changes"}},
		{"default_charset", "windows-1251", false, []string{"does not carry", "its PHP uses UTF-8, so pages written in another character set may show some letters wrongly", "on the copy before cutover"}},
		{"mbstring.internal_encoding", "utf-8", false, []string{"PHP's mb_ functions", "its PHP uses UTF-8, as this line does, so nothing changes"}},
		{"mbstring.internal_encoding", "cp1251", false, []string{"PHP's mb_ functions", "may show some letters wrongly", "on the copy before cutover"}},
		// short_open_tag carries On, Off, 1 and 0; another value says what
		// leaving it behind risks.
		{"short_open_tag", "yes", false, []string{"a value for short_open_tag this server does not carry: it must be On, Off, 1 or 0", "short_open_tag Off by default", "opens with <? rather than <?php may show its code as text", "change those tags to <?php before cutover"}},
		// Any other setting.
		{"session.name", "SHOP", false, []string{generalRefusal, "output buffering and compression, short PHP tags, session lifetimes and cookies, and the time zone", "this server's PHP defaults", "on the copy before cutover"}},
	} {
		what := tc.name + " " + tc.value
		_, ok, why := CarryPHP(tc.name, tc.value, tc.flag)
		if ok || why == "" {
			t.Errorf("%s: carried %t, reason %q", what, ok, why)
			continue
		}
		for _, w := range tc.want {
			if !strings.Contains(why, w) {
				t.Errorf("%s: the reason lacks %q: %q", what, w, why)
			}
		}
		if tc.name != "session.name" && strings.Contains(why, generalRefusal) {
			t.Errorf("%s: the general reason, not the setting's own: %q", what, why)
		}
		checkReasonShape(t, what, why)

		// The same line in a root .htaccess refuses with the same reason.
		directive := "php_value"
		if tc.flag {
			directive = "php_flag"
		}
		r := ClassifyFile(".htaccess", "/", []byte(directive+" "+tc.name+" "+tc.value+"\n"))
		if len(r.Findings) != 1 || r.Findings[0].Handling != "" || r.Findings[0].PHPSetting != nil || r.Findings[0].Reason != why {
			t.Errorf("%s: .htaccess findings %+v", what, r.Findings)
		}
	}
	// The reasons this change left as they were fit the callers too.
	for _, name := range []string{"auto_prepend_file", "auto_append_file", "open_basedir", "include_path", "xdebug.output_dir"} {
		_, _, why := CarryPHP(name, "/home/u/public_html/x.php", false)
		checkReasonShape(t, name, why)
	}
}

// An extension line names its file in the reason only when the name is
// plain; the old server's folders never show.
func TestPHPExtensionName(t *testing.T) {
	for value, want := range map[string]string{
		"redis.so": " (redis.so)",
		"/usr/lib64/php/modules/ioncube_loader_lin_7.4.so": " (ioncube_loader_lin_7.4.so)",
		"php_intl.dll":           " (php_intl.dll)",
		"":                       "",
		"/":                      "",
		"bad name.so":            "",
		"/home/u/<b>x</b>.so":    "",
		strings.Repeat("a", 65):  "",
		"../../etc/passwd/..":    "",
		"/home/alice/private.so": " (private.so)",
	} {
		if got := phpExtensionName(value); got != want {
			t.Errorf("%q: %q, want %q", value, got, want)
		}
	}
}

// A settings file PHP-FPM reads gives the same reasons: a .user.ini's
// extension line names the extension, and Off for asp_tags, which PHP 7.0
// removed, does nothing either way and is not listed.
func TestUserINIRefusalReasons(t *testing.T) {
	got := UserINISettings(".user.ini", []byte("asp_tags = Off\nextension = imagick.so\nallow_url_fopen = On\nmbstring.func_overload = 2\n"))
	if len(got.Settings) != 0 || len(got.NotCarried) != 3 {
		t.Fatalf("%+v", got)
	}
	for i, want := range []string{"(imagick.so)", "security setting this server keeps for itself", "PHP 8.0 removed it"} {
		if !strings.Contains(got.NotCarried[i].Reason, want) {
			t.Errorf("line %d: %q lacks %q", got.NotCarried[i].Line, got.NotCarried[i].Reason, want)
		}
	}
}

// short_open_tag in a <Files> section applied to those files only, and
// leaving it behind there may show code: the reason says so when the line
// turned it on. At the top of a folder's .htaccess it is the folder's line,
// which a move judges (folderphp.go).
func TestShortOpenTagInAFolderSaysWhatIsAtStake(t *testing.T) {
	for value, risk := range map[string]bool{"on": true, "1": true, "off": false, "0": false} {
		got := ConvertSite(siteOf(map[string]string{"forum/.htaccess": "php_flag short_open_tag " + value + "\n"}))
		if !got.Native || len(got.FolderLines) != 1 || got.FolderLines[0].Name != "short_open_tag" || got.FolderLines[0].Path != "/forum/" {
			t.Fatalf("%s at the top: %+v", value, got)
		}
		got = ConvertSite(siteOf(map[string]string{"forum/.htaccess": "<Files old.php>\nphp_flag short_open_tag " + value + "\n</Files>\n"}))
		if got.Native || len(got.Refused) != 1 || got.Refused[0].File != "forum/.htaccess" || len(got.FolderLines) != 0 {
			t.Fatalf("%s: %+v", value, got)
		}
		why := got.Refused[0].Reason
		if !strings.Contains(why, "applied there only") || strings.Contains(why, "show its code as text") != risk {
			t.Errorf("%s: %q", value, why)
		}
		checkReasonShape(t, "forum short_open_tag "+value, why)
	}
}

// The removed settings agree: those whose Off does nothing here are ones
// PHP 5.4 or 7.0 removed, and none of them, nor any setting with words of
// its own, is one this server carries.
func TestRemovedPHPSettingsAgree(t *testing.T) {
	for name := range removedPHPSettings {
		if r, ok := removedPHP[name]; !ok || r.in != "5.4" && r.in != "7.0" {
			t.Errorf("%s: %+v", name, r)
		}
	}
	for name, r := range removedPHP {
		if want := r.in != "8.0" && name != "always_populate_raw_post_data"; removedPHPSettings[name] != want {
			t.Errorf("%s: Off ignored %t, want %t", name, removedPHPSettings[name], want)
		}
		if _, carried := phpSettings[name]; carried {
			t.Errorf("%s is carried", name)
		}
		// Only what PHP 8.0 removed is still a setting of the PHP 7.4 this
		// server runs.
		why := phpRefusal(name, "1")
		if !strings.Contains(why, "PHP "+r.in+" removed it") || strings.Contains(why, "PHP 7.4 either") != (r.in == "8.0") || strings.Contains(why, "all this server runs") == (r.in == "8.0") {
			t.Errorf("%s: %q", name, why)
		}
		checkReasonShape(t, name, why)
	}
	for _, name := range []string{"extension", "zend_extension", "allow_url_fopen", "allow_url_include", "file_uploads", "default_charset", "mbstring.internal_encoding", "realpath_cache_size", "realpath_cache_ttl"} {
		if _, carried := phpSettings[name]; carried {
			t.Errorf("%s is carried", name)
		}
	}
}

func TestPHPLinesCarryFromTheRootTopLevelOnly(t *testing.T) {
	for _, tc := range []struct {
		name, file, text string
		carried          bool
	}{
		{"top level", ".htaccess", "php_value memory_limit 256M\n", true},
		{"inside <IfModule mod_php7.c>", ".htaccess", "<IfModule mod_php7.c>\nphp_value memory_limit 256M\n</IfModule>\n", true},
		{"inside cPanel's lsapi_module block", ".htaccess", "<IfModule lsapi_module>\nphp_value memory_limit 256M\n</IfModule>\n", true},
		{"inside <IfModule !mod_php.c>", ".htaccess", "<IfModule !mod_php.c>\nphp_value memory_limit 256M\n</IfModule>\n", false},
		{"inside <IfModule LiteSpeed>", ".htaccess", "<IfModule LiteSpeed>\nphp_value memory_limit 256M\n</IfModule>\n", false},
		{"inside <Files>", ".htaccess", "<Files upload.php>\nphp_value upload_max_filesize 64M\n</Files>\n", false},
		{"inside <If>", ".htaccess", "<If \"%{HTTP_HOST} == 'example.com'\">\nphp_value memory_limit 256M\n</If>\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ConvertSite(siteOf(map[string]string{tc.file: tc.text}))
			if len(got.FolderLines) != 0 {
				t.Fatalf("folder lines from the root: %+v", got.FolderLines)
			}
			if tc.carried {
				if !got.Native || len(got.PHPSettings) != 1 || got.PHPSettings[0].Name != "memory_limit" && got.PHPSettings[0].Name != "upload_max_filesize" {
					t.Fatalf("%+v", got)
				}
				return
			}
			if got.Native || len(got.PHPSettings) != 0 || len(got.Refused) != 1 || got.Refused[0].File != tc.file || got.Refused[0].Line == 0 || got.Refused[0].Cause != CauseNotConverted {
				t.Fatalf("%+v", got)
			}
		})
	}
}

// Wordfence's mod_php block holds its auto_prepend_file line beside a
// <Files ".user.ini"> rule: the line is the reason, named with its own,
// not the access rule the converter would carry without it.
func TestWordfenceModPHPBlockRefusesItsPrependLine(t *testing.T) {
	got := ConvertSite(siteOf(map[string]string{".htaccess": wordfenceBlock}))
	if got.Native || len(got.Refused) != 1 {
		t.Fatalf("%+v", got)
	}
	r := got.Refused[0]
	if r.File != ".htaccess" || r.Line != 3 || r.Directive != "php_value auto_prepend_file" || r.Cause != CauseNotConverted || !strings.Contains(r.Reason, "firewall") {
		t.Fatalf("%+v", r)
	}
	// Without the line, the rule converts.
	got = ConvertSite(siteOf(map[string]string{".htaccess": strings.Replace(wordfenceBlock, "\tphp_value auto_prepend_file '/home/alice/public_html/wordfence-waf.php'\n", "", 1)}))
	if !got.Native || len(got.Rules) != 1 || got.Rules[0].Deny == nil {
		t.Fatalf("%+v", got)
	}
}

func TestCPanelINIBlockMovesWithItsSettings(t *testing.T) {
	got := ConvertSite(siteOf(map[string]string{".htaccess": cpanelWordPress + cpanelINIBlock}))
	if !got.Native || len(got.Refused) != 0 || len(got.Warnings) != 0 {
		t.Fatalf("%+v", got)
	}
	// Each setting once, in the order it first appears, from its last line.
	lines := strings.Count(cpanelWordPress, "\n")
	want := []PHPSetting{
		{File: ".htaccess", Line: lines + 18, Name: "display_errors", Value: "off", Flag: true},
		{File: ".htaccess", Line: lines + 19, Name: "max_execution_time", Value: "300"},
		{File: ".htaccess", Line: lines + 20, Name: "max_input_time", Value: "600"},
		{File: ".htaccess", Line: lines + 21, Name: "max_input_vars", Value: "3000"},
		{File: ".htaccess", Line: lines + 22, Name: "memory_limit", Value: "512M"},
		{File: ".htaccess", Line: lines + 23, Name: "post_max_size", Value: "128M"},
		{File: ".htaccess", Line: lines + 24, Name: "session.gc_maxlifetime", Value: "1440"},
		{File: ".htaccess", Line: lines + 26, Name: "upload_max_filesize", Value: "128M"},
		{File: ".htaccess", Line: lines + 27, Name: "zlib.output_compression", Value: "off", Flag: true},
	}
	if !reflect.DeepEqual(got.PHPSettings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v", got.PHPSettings, want)
	}
	for _, s := range got.PHPSettings {
		if !CarriedPHPSetting(s) {
			t.Errorf("%+v is not one the broker carries", s)
		}
	}
}

func TestLaterPHPLineWins(t *testing.T) {
	got := ConvertSite(siteOf(map[string]string{".htaccess": "php_value memory_limit 128M\nphp_flag display_errors on\nphp_value memory_limit 256M\n"}))
	want := []PHPSetting{{File: ".htaccess", Line: 3, Name: "memory_limit", Value: "256M"}, {File: ".htaccess", Line: 2, Name: "display_errors", Value: "on", Flag: true}}
	if !got.Native || !reflect.DeepEqual(got.PHPSettings, want) {
		t.Fatalf("%+v", got.PHPSettings)
	}
}

func TestTooManyPHPSettingsRefuse(t *testing.T) {
	var b strings.Builder
	names := []string{"memory_limit", "upload_max_filesize", "post_max_size"}
	for i := 0; i <= MaxSitePHPSettings; i++ {
		// Settings repeat, so the bound counts settings, not lines.
		fmt.Fprintf(&b, "php_value %s %dM\n", names[i%len(names)], i+1)
	}
	if got := ConvertSite(siteOf(map[string]string{".htaccess": b.String()})); !got.Native || len(got.PHPSettings) != 3 {
		t.Fatalf("%+v", got)
	}
	b.Reset()
	numbers := []string{"max_execution_time", "max_input_time", "max_input_vars", "max_input_nesting_level", "max_file_uploads", "session.gc_maxlifetime", "session.cookie_lifetime", "default_socket_timeout", "pcre.backtrack_limit", "pcre.recursion_limit", "error_reporting"}
	flags := []string{"display_errors", "display_startup_errors", "log_errors", "html_errors", "short_open_tag", "session.cookie_httponly", "session.cookie_secure", "session.use_strict_mode", "session.use_only_cookies", "output_buffering", "zlib.output_compression"}
	for _, n := range names {
		fmt.Fprintf(&b, "php_value %s 64M\n", n)
	}
	for _, n := range numbers {
		fmt.Fprintf(&b, "php_value %s 30\n", n)
	}
	for _, n := range flags {
		fmt.Fprintf(&b, "php_flag %s on\n", n)
	}
	b.WriteString("php_value date.timezone UTC\n")
	if len(phpSettings) != len(names)+len(numbers)+len(flags)+1 {
		t.Fatalf("the test names %d settings, the list has %d", len(names)+len(numbers)+len(flags)+1, len(phpSettings))
	}
	if got := ConvertSite(siteOf(map[string]string{".htaccess": b.String()})); !got.Native || len(got.PHPSettings) != len(phpSettings) || len(phpSettings) > MaxSitePHPSettings {
		t.Fatalf("every listed setting once: %+v", got)
	}
}

func TestCarriedPHPSettingChecksWhatTheBrokerRecords(t *testing.T) {
	for _, tc := range []struct {
		s  PHPSetting
		ok bool
	}{
		{PHPSetting{Name: "memory_limit", Value: "256M"}, true},
		{PHPSetting{Name: "display_errors", Value: "on", Flag: true}, true},
		{PHPSetting{Name: "output_buffering", Value: "4096"}, true},
		{PHPSetting{Name: "date.timezone", Value: "Europe/Berlin"}, true},
		{PHPSetting{Name: "display_errors", Value: "On", Flag: true}, false},
		{PHPSetting{Name: "display_errors", Value: "on"}, false},
		{PHPSetting{Name: "memory_limit", Value: "256M", Flag: true}, false},
		{PHPSetting{Name: "memory_limit", Value: "256M\nauto_prepend_file /tmp/x"}, false},
		{PHPSetting{Name: "auto_prepend_file", Value: "/home/u/public_html/x.php"}, false},
		{PHPSetting{Name: "Memory_Limit", Value: "256M"}, false},
	} {
		if got := CarriedPHPSetting(tc.s); got != tc.ok {
			t.Errorf("%+v: %t, want %t", tc.s, got, tc.ok)
		}
	}
}

// wordfenceUserINI is what Wordfence 9's performInstallation writes for the
// "cgi" (PHP-FPM) case.
const wordfenceUserINI = "; Wordfence WAF\nauto_prepend_file = '/home/alice/public_html/wordfence-waf.php'\n; END Wordfence WAF\n"

func TestUserINIWarnings(t *testing.T) {
	got := UserINIWarnings(".user.ini", []byte(wordfenceUserINI))
	if len(got) != 1 || got[0].File != ".user.ini" || got[0].Line != 2 || got[0].Directive != "auto_prepend_file" || !strings.Contains(got[0].Reason, "Wordfence") || !strings.Contains(got[0].Reason, "before every script") {
		t.Fatalf("%+v", got)
	}
	if strings.Contains(got[0].Reason, "/home/") {
		t.Errorf("the warning names the old server's path: %q", got[0].Reason)
	}
	got = UserINIWarnings(".user.ini", []byte("memory_limit = 256M\r\nAUTO_APPEND_FILE=\"/home/a/end.php\" ; tail\r\n"))
	if len(got) != 1 || got[0].Line != 2 || got[0].Directive != "auto_append_file" || !strings.Contains(got[0].Reason, "after every script") {
		t.Fatalf("%+v", got)
	}
	for _, text := range []string{
		"",
		"max_execution_time = 60\n",
		"; auto_prepend_file = '/home/a/w.php'\n",
		"auto_prepend_file =\n",
		"auto_prepend_file = ''\n",
		"auto_prepend_file = none\n",
		"auto_prepend_file = Off ; turned off\n",
		"[HOST=example.com]\n",
	} {
		if got := UserINIWarnings(".user.ini", []byte(text)); len(got) != 0 {
			t.Errorf("%q: %+v", text, got)
		}
	}
}

func TestScanReadsTheDocumentRootUserINI(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		".htaccess":              wordpressBlock,
		".user.ini":              wordfenceUserINI,
		"blog/.user.ini":         wordfenceUserINI,
		".user.ini.bak/x.txt":    "a folder whose name starts like it",
		"uploads/.htaccess":      "Options -Indexes\n",
		"uploads/info/x.txt":     "x",
		"uploads/info/.htaccess": "Options -Indexes\n",
	})
	r := scan(t, root, LayoutSingle, DefaultLimits())
	site := r.Sites[0]
	if len(site.UserINI) != 1 || site.UserINI[0].File != ".user.ini" || site.UserINI[0].Line != 2 {
		t.Fatalf("user.ini warnings %+v", site.UserINI)
	}
	if len(site.Files) != 3 {
		t.Fatalf("files %+v", site.Files)
	}
	conv := ConvertSite(site)
	if !conv.Native || len(conv.Warnings) != 1 || conv.Warnings[0].Directive != "auto_prepend_file" {
		t.Fatalf("%+v", conv)
	}

	// A link is not followed, and a folder of that name is walked.
	root = t.TempDir()
	writeTree(t, root, map[string]string{"real.ini": wordfenceUserINI, "other/.user.ini/.htaccess": "Deny from all\n"})
	symlink(t, "real.ini", filepath.Join(root, ".user.ini"))
	site = scan(t, root, LayoutSingle, DefaultLimits()).Sites[0]
	if len(site.UserINI) != 1 || site.UserINI[0].Line != 0 || !strings.Contains(site.UserINI[0].Reason, "a link") {
		t.Fatalf("linked .user.ini: %+v", site.UserINI)
	}
	if len(site.Files) != 1 || site.Files[0].Path != "other/.user.ini/.htaccess" {
		t.Fatalf("files %+v", site.Files)
	}

	root = t.TempDir()
	writeTree(t, root, map[string]string{".user.ini/.htaccess": "Deny from all\n"})
	site = scan(t, root, LayoutSingle, DefaultLimits()).Sites[0]
	if len(site.UserINI) != 0 || len(site.Files) != 1 {
		t.Fatalf("a folder named .user.ini: %+v", site)
	}

	root = t.TempDir()
	writeTree(t, root, map[string]string{"index.php": "x"})
	if err := os.WriteFile(filepath.Join(root, ".user.ini"), make([]byte, MaxFileBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	site = scan(t, root, LayoutSingle, DefaultLimits()).Sites[0]
	if len(site.UserINI) != 1 || !strings.Contains(site.UserINI[0].Reason, "larger than 1 MiB") {
		t.Fatalf("a large .user.ini: %+v", site.UserINI)
	}
}

// RootPHPSettings makes the settings a move carries from the root lines
// its old server applied: each setting once, its later line winning, in
// the order the settings first appear, as sitePHPSettings does for every
// carried line. So where Apache skipped the later line, the earlier one
// carries.
func TestRootPHPSettingsFromTheLinesApplied(t *testing.T) {
	text := "php_value max_input_vars 3001\nphp_flag display_errors on\n<IfModule mod_php7.c>\n  php_value max_input_vars 3002\n</IfModule>\nphp_value memory_limit 128M\n"
	all := ConvertSite(siteOf(map[string]string{".htaccess": text}))
	if got := RootPHPSettings(all.RootLines); !reflect.DeepEqual(got, all.PHPSettings) {
		t.Fatalf("all lines: %+v, want %+v", got, all.PHPSettings)
	}
	applied := []FolderPHPLine{all.RootLines[0], all.RootLines[1], all.RootLines[3]}
	want := []PHPSetting{
		{File: ".htaccess", Line: 1, Name: "max_input_vars", Value: "3001"},
		{File: ".htaccess", Line: 2, Name: "display_errors", Value: "on", Flag: true},
		{File: ".htaccess", Line: 6, Name: "memory_limit", Value: "128M"},
	}
	if got := RootPHPSettings(applied); !reflect.DeepEqual(got, want) {
		t.Fatalf("applied: %+v, want %+v", got, want)
	}
	// A line that does not carry adds nothing; none, nothing.
	if got := RootPHPSettings([]FolderPHPLine{{Path: "/", File: ".htaccess", Line: 1, Directive: "php_value", Name: "foo_bar", Value: "1"}}); got != nil {
		t.Errorf("refused line: %+v", got)
	}
	if got := RootPHPSettings(nil); got != nil {
		t.Errorf("no lines: %+v", got)
	}
}

// The note on root .htaccess lines that do not carry names the website's
// .htaccess, not a folder.
func TestFolderPHPFileNotesForTheRoot(t *testing.T) {
	lines := ConvertSite(siteOf(map[string]string{".htaccess": "php_value memory_limit 64M\nphp_flag display_errors on\n"})).RootLines
	got := FolderPHPFileNotes(lines, "they did nothing there.")
	if len(got) != 1 || got[0].File != ".htaccess" || got[0].Line != 1 || got[0].Text != "The PHP settings in the website's .htaccess (.htaccess line 1, and 1 more line) are not carried: they did nothing there." {
		t.Errorf("%+v", got)
	}
}
