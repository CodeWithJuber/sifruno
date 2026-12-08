package olsweb

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// A setting the old server locked is written with php_admin_value or
// php_admin_flag, among the others in name order, the same way each time.
func TestPHPAdminSettingsRendered(t *testing.T) {
	s := phpSite(1024,
		PHPSetting{Name: "display_errors", Value: "off", Flag: true, Admin: true},
		PHPSetting{Name: "log_errors", Value: "on", Flag: true},
		PHPSetting{Name: "max_execution_time", Value: "120", Admin: true},
		PHPSetting{Name: "memory_limit", Value: "512M", Admin: true},
		PHPSetting{Name: "upload_max_filesize", Value: "64M"},
	)
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	vh := files[VhostConfigPath("blog")]
	block := "\nphpIniOverride  {\n" +
		"php_admin_flag display_errors off\n" +
		"php_flag log_errors on\n" +
		"php_admin_value max_execution_time 120\n" +
		"php_admin_value memory_limit 512M\n" +
		"php_value upload_max_filesize 64M\n" +
		"}\n"
	if !strings.Contains(string(vh), block) {
		t.Fatalf("no phpIniOverride block:\n%s", vh)
	}
	if _, err := confShape(vh); err != nil {
		t.Fatal(err)
	}
	again, err := Render(s)
	if err != nil || !bytes.Equal(again[VhostConfigPath("blog")], vh) {
		t.Fatalf("a second render differs: %v", err)
	}
	// A suspended site runs no PHP and writes no settings, locked or not.
	s.Sites[0].Suspended = true
	if files, err = Render(s); err != nil || strings.Contains(string(files[VhostConfigPath("blog")]), "php_admin") {
		t.Fatalf("suspended site: %v\n%s", err, files[VhostConfigPath("blog")])
	}
}

// A lock adds no name or value: the settings Sifruno keeps for itself
// stay impossible, a locked flag is still on or off, and a locked
// memory_limit is still at most the site's memory.
func TestPHPAdminSettingsValidation(t *testing.T) {
	ok := []PHPSetting{
		{Name: "date.timezone", Value: "Europe/Berlin", Admin: true},
		{Name: "display_errors", Value: "off", Flag: true, Admin: true},
		{Name: "error_reporting", Value: "-1", Admin: true},
		{Name: "memory_limit", Value: "1G", Admin: true},
		{Name: "upload_max_filesize", Value: "64M"},
	}
	if err := Validate(phpSite(1024, ok...)); err != nil {
		t.Fatal(err)
	}
	if err := CheckPHPSettings(ok, 1024); err != nil {
		t.Fatal(err)
	}
	bad := map[string]Server{
		"open_basedir":         phpSite(0, PHPSetting{Name: "open_basedir", Value: "none", Admin: true}),
		"disable_functions":    phpSite(0, PHPSetting{Name: "disable_functions", Value: "exec", Admin: true}),
		"disable_classes":      phpSite(0, PHPSetting{Name: "disable_classes", Value: "x", Admin: true}),
		"engine":               phpSite(0, PHPSetting{Name: "engine", Value: "off", Flag: true, Admin: true}),
		"file name":            phpSite(0, PHPSetting{Name: "auto_prepend_file", Value: "waf.php", Admin: true}),
		"session folder":       phpSite(0, PHPSetting{Name: "session.save_path", Value: "tmp", Admin: true}),
		"flag word":            phpSite(0, PHPSetting{Name: "display_errors", Value: "On", Flag: true, Admin: true}),
		"newline":              phpSite(0, PHPSetting{Name: "max_input_vars", Value: "1\nphp_admin_value open_basedir none", Admin: true}),
		"brace":                phpSite(0, PHPSetting{Name: "max_input_vars", Value: "1}", Admin: true}),
		"memory above limit":   phpSite(512, PHPSetting{Name: "memory_limit", Value: "513M", Admin: true}),
		"memory no limit":      phpSite(512, PHPSetting{Name: "memory_limit", Value: "-1", Admin: true}),
		"twice, once locked":   phpSite(0, PHPSetting{Name: "memory_limit", Value: "256M"}, PHPSetting{Name: "memory_limit", Value: "128M", Admin: true}),
		"unsorted, one locked": phpSite(0, PHPSetting{Name: "memory_limit", Value: "256M", Admin: true}, PHPSetting{Name: "display_errors", Value: "on", Flag: true}),
	}
	for name, s := range bad {
		t.Run(name, func(t *testing.T) {
			var fe *FieldError
			if err := Validate(s); !errors.As(err, &fe) || !strings.HasPrefix(fe.Field, "sites[0].php_settings") {
				t.Fatalf("got %v", err)
			}
			if err := CheckPHPSettings(s.Sites[0].PHPSettings, s.Sites[0].Limits.MemoryMiB); err == nil {
				t.Fatal("CheckPHPSettings accepted it")
			}
		})
	}
}

// A setting stored before the lock reads as not locked, and an unlocked
// setting is written as before.
func TestPHPSettingJSONWithoutTheLock(t *testing.T) {
	var s PHPSetting
	if err := json.Unmarshal([]byte(`{"name":"memory_limit","value":"256M"}`), &s); err != nil || s.Admin {
		t.Fatalf("%+v %v", s, err)
	}
	if b, _ := json.Marshal(s); string(b) != `{"name":"memory_limit","value":"256M"}` {
		t.Fatalf("unlocked: %s", b)
	}
	if b, _ := json.Marshal(PHPSetting{Name: "log_errors", Value: "on", Flag: true, Admin: true}); string(b) != `{"name":"log_errors","value":"on","flag":true,"admin":true}` {
		t.Fatalf("locked: %s", b)
	}
}
