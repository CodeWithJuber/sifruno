package htaccess

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

// A PHP-FPM pool's php_admin line wins for its name wherever it stands
// (fpm_php_apply_defines applies the php_admin lines after the others),
// the first line of a kind wins (fpm_conf_set_array), and the setting it
// won carries locked. A setting no php_admin line names is not locked.
func TestFPMPoolSettingsLockWhatAPHPAdminLineSet(t *testing.T) {
	f := "/etc/php/8.3/fpm/pool.d/blog.conf"
	got := FPMPoolSettings(f, poolLines(10,
		"php_admin_value[memory_limit] = 300M",
		"php_value[memory_limit] = 128M",
		"php_value[max_execution_time] = 120",
		"php_admin_value[max_execution_time] = 60",
		"php_admin_value[max_execution_time] = 90",
		"php_admin_flag[display_errors] = off",
		"php_flag[display_errors] = on",
		"php_value[upload_max_filesize] = 64M",
		"php_flag[log_errors] = on",
		"php_admin_value[open_basedir] = /var/www/blog:/tmp",
	))
	want := []PHPSetting{
		{File: f, Line: 10, Name: "memory_limit", Value: "300M", Admin: true},
		{File: f, Line: 13, Name: "max_execution_time", Value: "60", Admin: true},
		{File: f, Line: 15, Name: "display_errors", Value: "off", Flag: true, Admin: true},
		{File: f, Line: 17, Name: "upload_max_filesize", Value: "64M"},
		{File: f, Line: 18, Name: "log_errors", Value: "on", Flag: true},
	}
	if !reflect.DeepEqual(got.Settings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v", got.Settings, want)
	}
	if lock := []string{"memory_limit", "max_execution_time", "display_errors", "open_basedir"}; !reflect.DeepEqual(got.Locked, lock) {
		t.Fatalf("locked %q, want %q", got.Locked, lock)
	}
	// open_basedir is the server's own, locked or not.
	if len(got.NotCarried) != 1 || got.NotCarried[0].Directive != "open_basedir" || got.NotCarried[0].Line != 19 {
		t.Fatalf("not carried %+v", got.NotCarried)
	}
	for _, s := range got.Settings {
		if !CarriedPHPSetting(s) {
			t.Fatalf("%+v is not one the broker records", s)
		}
	}
}

// LSPHP reads the php_admin kinds last, so a php_admin line wins over a
// php_value or php_flag line for the same name (any case) wherever it
// stands, and of two php_admin lines the php_admin_flag wins
// (PHPConfig::parse at v1.9.4). The winning line's kind is the setting's.
func TestOLSPHPSettingsLockWhatAPHPAdminLineSet(t *testing.T) {
	f := "/usr/local/lsws/conf/vhosts/blog.example.test/vhost.conf"
	got, off := OLSPHPSettings(f, olsLines(40,
		"php_admin_value max_execution_time 120",
		"php_value max_execution_time 30",
		"php_value max_input_vars 3000",
		"php_admin_value Max_Input_Vars 5000",
		"php_admin_flag display_errors off",
		"php_admin_value display_startup_errors on",
		"php_admin_flag display_startup_errors off",
		"php_flag log_errors on",
		"php_admin_value log_errors 0",
		"php_flag html_errors on",
		"php_value memory_limit 256M",
		`php_admin_value open_basedir "/tmp:/home/blog.example.test/"`,
	))
	if off != nil {
		t.Fatalf("PHP off at %+v", off)
	}
	want := []PHPSetting{
		// The proof's case: 120 stayed over the php_value 30 after it.
		{File: f, Line: 40, Name: "max_execution_time", Value: "120", Admin: true},
		{File: f, Line: 43, Name: "max_input_vars", Value: "5000", Admin: true},
		{File: f, Line: 44, Name: "display_errors", Value: "off", Flag: true, Admin: true},
		{File: f, Line: 46, Name: "display_startup_errors", Value: "off", Flag: true, Admin: true},
		// PHP reads a php_admin_value 0 for an on/off setting as off; the
		// copy writes it as a flag, still locked.
		{File: f, Line: 48, Name: "log_errors", Value: "off", Flag: true, Admin: true},
		{File: f, Line: 49, Name: "html_errors", Value: "on", Flag: true},
		{File: f, Line: 50, Name: "memory_limit", Value: "256M"},
	}
	if !reflect.DeepEqual(got.Settings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v", got.Settings, want)
	}
	if lock := []string{"max_execution_time", "max_input_vars", "display_errors", "display_startup_errors", "log_errors", "open_basedir"}; !reflect.DeepEqual(got.Locked, lock) {
		t.Fatalf("locked %q, want %q", got.Locked, lock)
	}
	if len(got.NotCarried) != 1 || got.NotCarried[0].Directive != "open_basedir" {
		t.Fatalf("not carried %+v", got.NotCarried)
	}
	for _, s := range got.Settings {
		if !CarriedPHPSetting(s) {
			t.Fatalf("%+v is not one the broker records", s)
		}
	}
}

// A setting is locked exactly when its name is one the reader names as
// locked: the two lists the move uses agree.
func TestLockedSettingsAreTheLockedNames(t *testing.T) {
	pool := FPMPoolSettings("www.conf", poolLines(1,
		"php_value[memory_limit] = 128M", "php_admin_value[memory_limit] = 256M",
		"php_admin_flag[log_errors] = on", "php_value[max_input_vars] = 3000"))
	ols, _ := OLSPHPSettings("vhost.conf", olsLines(1,
		"php_admin_value memory_limit 256M", "php_value memory_limit 128M",
		"php_admin_flag log_errors on", "php_value max_input_vars 3000"))
	for _, p := range []PoolPHP{pool, ols} {
		if len(p.Settings) != 3 {
			t.Fatalf("settings %+v", p.Settings)
		}
		for _, s := range p.Settings {
			if s.Admin != slices.Contains(p.Locked, s.Name) {
				t.Errorf("%+v, locked %q", s, p.Locked)
			}
		}
	}
}

// .htaccess, .user.ini and PHP_VALUE lines never lock: Apache takes a
// php_admin line only from its own configuration (ACCESS_CONF|RSRC_CONF,
// php-src sapi/apache2handler/apache_config.c), and PHP applies the other
// two below the administrator's level.
func TestOtherSourcesNeverLock(t *testing.T) {
	var all []PHPSetting
	all = append(all, UserINISettings(".user.ini", []byte("memory_limit = 512M\nlog_errors = On\n")).Settings...)
	all = append(all, PHPValueSettings("blog.conf", 6, "max_input_vars=3000\ndisplay_errors=off").Settings...)
	if carried, ok, _ := CarryPHP("max_execution_time", "90", false); ok {
		all = append(all, carried)
	}
	if len(all) != 5 {
		t.Fatalf("settings %+v", all)
	}
	for _, s := range all {
		if s.Admin {
			t.Errorf("%+v is locked", s)
		}
	}
	for _, root := range []bool{true, false} {
		c := classifier{root: root, file: "wp-admin/.htaccess", urlPath: "/wp-admin/"}
		if h, why, s, l := c.convertPHP("php_admin_value", []string{"memory_limit", "256M"}, scope{}); h != "" || s != nil || l != nil || why == "" {
			t.Fatalf("a .htaccess php_admin_value carried (root %v): %q %+v %+v", root, h, s, l)
		}
	}
}

// Merging keeps the lock of the setting that won its name: a pool's
// php_admin line over an earlier .htaccess line, and a later layer that
// names other settings leaves it as it is.
func TestMergePHPSettingsKeepsTheLockThatWon(t *testing.T) {
	htaccess := []PHPSetting{{File: ".htaccess", Line: 1, Name: "max_execution_time", Value: "30"}}
	pool := []PHPSetting{{File: "blog.conf", Line: 12, Name: "max_execution_time", Value: "90", Admin: true}, {File: "blog.conf", Line: 13, Name: "post_max_size", Value: "40M"}}
	userINI := []PHPSetting{{File: ".user.ini", Line: 1, Name: "post_max_size", Value: "64M"}, {File: ".user.ini", Line: 2, Name: "memory_limit", Value: "512M"}}
	got := MergePHPSettings(htaccess, pool, userINI)
	want := []PHPSetting{pool[0], userINI[0], userINI[1]}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("merged\n%+v\nwant\n%+v", got, want)
	}
	if htaccess[0].Admin || htaccess[0].Value != "30" {
		t.Fatal("MergePHPSettings changed its input")
	}
}

// JSON written before the lock reads as not locked, and an unlocked
// setting is written as before.
func TestPHPSettingJSONWithoutTheLock(t *testing.T) {
	var s PHPSetting
	if err := json.Unmarshal([]byte(`{"file":"blog.conf","line":12,"name":"max_execution_time","value":"90"}`), &s); err != nil || s.Admin {
		t.Fatalf("%+v %v", s, err)
	}
	if b, _ := json.Marshal(s); string(b) != `{"file":"blog.conf","line":12,"name":"max_execution_time","value":"90"}` {
		t.Fatalf("unlocked: %s", b)
	}
	s.Admin = true
	if b, _ := json.Marshal(s); string(b) != `{"file":"blog.conf","line":12,"name":"max_execution_time","value":"90","admin":true}` {
		t.Fatalf("locked: %s", b)
	}
}
