package hostaccounts

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
	"sifruno/internal/olsweb"
	"sifruno/internal/sitesource"
)

// The plan says which carried PHP settings the old server locked with a
// php_admin line and stay locked here: an OpenLiteSpeed virtual host's
// php_admin_value, and a PHP-FPM pool's php_admin_value and
// php_admin_flag. A setting no php_admin line set says nothing more.
func TestServerPlanSaysWhichPHPSettingsStayLocked(t *testing.T) {
	in := MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}
	s, f, m := cyberPanelMigrate(t)
	f.site = scannedSite(t, map[string]string{})
	plan, err := s.planMigration(context.Background(), m.ID, in, "test operator")
	if err != nil || plan.Tier != "native" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	moved := map[string]MigrationFolder{}
	for _, c := range plan.Converted {
		moved[c.Path] = c
	}
	const vhost = "/usr/local/lsws/conf/vhosts/blog.example.test/vhost.conf"
	for name, rule := range map[string]string{
		"max_input_vars":      "PHP setting 3000, locked with php_admin on the old server, so it stays locked here: the website's own code cannot change it",
		"memory_limit":        "PHP setting 256M",
		"upload_max_filesize": "PHP setting 64M",
	} {
		if c := moved[name]; c.File != vhost || c.Rule != rule {
			t.Errorf("OpenLiteSpeed %s = %+v", name, c)
		}
	}

	s, f, m = serverMigrate(t)
	f.answers[sitesource.FPMPoolsCommand] = "== /etc/php-fpm.d/www.conf\n1:[www]\n38:listen = /run/php-fpm/www.sock\n" +
		"416:php_admin_flag[log_errors] = on\n420:php_admin_value[memory_limit] = 1G\n421:php_value[memory_limit] = 128M\n" +
		"422:php_value[upload_max_filesize] = 32M\n423:php_value[max_input_vars] = 3000\n"
	f.site = scannedSite(t, map[string]string{".user.ini": "memory_limit = 2G\nupload_max_filesize = 48M\n"})
	if plan, err = s.planMigration(context.Background(), m.ID, in, "test operator"); err != nil || plan.Tier != "native" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	moved = map[string]MigrationFolder{}
	for _, c := range plan.Converted {
		moved[c.Path] = c
	}
	const pool = "/etc/php-fpm.d/www.conf"
	for name, want := range map[string]MigrationFolder{
		"memory_limit":        {File: pool, Path: "memory_limit", Rule: "PHP setting 1G" + lockedPHPText},
		"log_errors":          {File: pool, Path: "log_errors", Rule: "PHP setting on" + lockedPHPText},
		"max_input_vars":      {File: pool, Path: "max_input_vars", Rule: "PHP setting 3000"},
		"upload_max_filesize": {File: ".user.ini", Path: "upload_max_filesize", Rule: "PHP setting 48M"},
	} {
		if c := moved[name]; c != want {
			t.Errorf("PHP-FPM %s = %+v, want %+v", name, c, want)
		}
	}
}

// The copy's own path, as placeFiles takes it: the pool's and the
// .user.ini's settings laid as PHP-FPM lays them (serverPHPSettings), the
// site's record (protectionPHP, setSiteFolders), and the vhost the broker
// writes from it. A locked setting stays locked through all of it, and a
// memory_limit above the account's memory is lowered and stays locked.
func TestLockedPHPSettingsReachTheVhost(t *testing.T) {
	scanned := scannedSite(t, map[string]string{".user.ini": "memory_limit = 512M\nmax_execution_time = 300\nmax_input_vars = 4000\n"})
	pool := "/etc/php/8.3/fpm/pool.d/blog.conf"
	nginx := sitesource.ServerSite{Server: "nginx", PHPPass: "unix:/run/php/blog.sock",
		PoolPHP: htaccess.FPMPoolSettings(pool, []htaccess.PoolLine{
			{Line: 10, Directive: "php_admin_value", Name: "memory_limit", Value: " 2G"},
			{Line: 11, Directive: "php_value", Name: "max_execution_time", Value: " 30"},
			{Line: 12, Directive: "php_admin_value", Name: "max_execution_time", Value: " 90"},
			{Line: 13, Directive: "php_admin_flag", Name: "log_errors", Value: " on"},
			{Line: 14, Directive: "php_flag", Name: "display_errors", Value: " off"},
			{Line: 15, Directive: "php_admin_value", Name: "open_basedir", Value: " /var/www/blog:/tmp"},
		})}
	conv := htaccess.ConvertSite(scanned)
	items := serverPHPSettings(&conv, scanned, nginx)
	if len(items) != 2 {
		t.Fatalf("not carried = %+v", items)
	}
	settings := protectionPHP(conv)
	want := []olsweb.PHPSetting{
		{Name: "display_errors", Value: "off", Flag: true},
		{Name: "log_errors", Value: "on", Flag: true, Admin: true},
		{Name: "max_execution_time", Value: "90", Admin: true},
		{Name: "max_input_vars", Value: "4000"},
		{Name: "memory_limit", Value: "2G", Admin: true},
	}
	if !reflect.DeepEqual(settings, want) || !validStoredPHP(settings) {
		t.Fatalf("settings\n%+v\nwant\n%+v", settings, want)
	}

	s, f := webStore(t)
	live := liveFixture(t, s)
	defer busy(s, live.Account.ID)()
	if err := s.setSiteFolders(context.Background(), live.Account.ID, SiteProtection{Users: map[string][]byte{}, PHPSettings: settings}, "test operator", "Move a website here"); err != nil {
		t.Fatal(err)
	}
	r := recordFor(t, s, live.Account.ID)
	if stored, ok := decodeFolders(r.Folders); !ok || !reflect.DeepEqual(stored.PHPSettings, settings) || !strings.Contains(r.Folders, `{"name":"max_execution_time","value":"90","admin":true}`) {
		t.Fatalf("recorded %s", r.Folders)
	}
	capped := want[4]
	capped.Value = "1024M"
	site := siteOf(t, f.sites, live.Account.ID)
	if !reflect.DeepEqual(site.PHPSettings, append(want[:4:4], capped)) {
		t.Fatalf("site %+v", site.PHPSettings)
	}
	// olsweb takes a document root under /home only; the fixture's home
	// is a temporary folder.
	site.DocRoot = "/home/" + site.Username + "/public_html"
	files, err := olsweb.Render(webServer([]olsweb.Site{site}))
	if err != nil {
		t.Fatal(err)
	}
	block := "\nphpIniOverride  {\nphp_flag display_errors off\nphp_admin_flag log_errors on\nphp_admin_value max_execution_time 90\nphp_value max_input_vars 4000\nphp_admin_value memory_limit 1024M\n}\n"
	if vh := string(files[olsweb.VhostConfigPath(siteName(live.Account.ID))]); !strings.Contains(vh, block) {
		t.Fatalf("vhost lacks\n%s\nin\n%s", block, vh)
	}
}

// A record stored before the lock still loads, reads as not locked, and
// renders php_value lines as before; an unlocked set is stored in the
// same JSON as before, so its digest does not change. Both survive the
// journal's replay on a fresh open.
func TestPHPSettingsStoredBeforeTheLockStillLoad(t *testing.T) {
	const before = `{"folders":null,"users":{},"php_settings":[{"name":"display_errors","value":"off","flag":true},{"name":"memory_limit","value":"256M"}]}`
	f, ok := decodeFolders(before)
	if !ok || len(f.PHPSettings) != 2 || f.PHPSettings[0].Admin || f.PHPSettings[1].Admin || encodeFolders(f) != before {
		t.Fatalf("decoded %+v %v", f, ok)
	}
	s, native := webStore(t)
	live := liveFixture(t, s)
	if !validStoredFolders(live.Account.ID, before) {
		t.Fatal("an old record's set is refused")
	}
	release := busy(s, live.Account.ID)
	if err := s.setSiteFolders(context.Background(), live.Account.ID, SiteProtection{Users: map[string][]byte{}, PHPSettings: f.PHPSettings}, "test operator", "Move a website here"); err != nil {
		t.Fatal(err)
	}
	release()
	if r := recordFor(t, s, live.Account.ID); r.Folders != before {
		t.Fatalf("an unlocked set is stored as\n%s\nnot as before\n%s", r.Folders, before)
	}
	opts := s.opts
	s.close()
	reopened, err := openStore(context.Background(), opts, native)
	if err != nil {
		t.Fatalf("the journal does not replay: %v", err)
	}
	defer reopened.close()
	r := recordFor(t, reopened, live.Account.ID)
	if r.Folders != before || !validStoredFolders(r.Account.ID, r.Folders) {
		t.Fatalf("reopened record %s", r.Folders)
	}
	// olsweb takes a document root under /home only; the fixture's home
	// is a temporary folder.
	r.Account.PublicHTML = "/home/" + r.Account.Username + "/public_html"
	files, err := olsweb.Render(webServer(webSites([]record{r}, "", nil)))
	if err != nil {
		t.Fatal(err)
	}
	if vh := string(files[olsweb.VhostConfigPath(siteName(r.Account.ID))]); !strings.Contains(vh, "\nphp_flag display_errors off\nphp_value memory_limit 256M\n") || strings.Contains(vh, "php_admin") {
		t.Fatalf("vhost:\n%s", vh)
	}
}

// A lock adds no name or value to what a record may hold.
func TestStoredLockedPHPSettingsAreChecked(t *testing.T) {
	for name, settings := range map[string][]olsweb.PHPSetting{
		"open_basedir":      {{Name: "open_basedir", Value: "none", Admin: true}},
		"disable_functions": {{Name: "disable_functions", Value: "exec", Admin: true}},
		"file setting":      {{Name: "auto_prepend_file", Value: "x.php", Admin: true}},
		"flag word":         {{Name: "log_errors", Value: "On", Flag: true, Admin: true}},
		"value injection":   {{Name: "max_input_vars", Value: "1\nphp_admin_value open_basedir none", Admin: true}},
	} {
		if validStoredPHP(settings) {
			t.Errorf("%s: accepted %+v", name, settings)
		}
	}
	if !validStoredPHP([]olsweb.PHPSetting{{Name: "log_errors", Value: "on", Flag: true, Admin: true}, {Name: "memory_limit", Value: "99G", Admin: true}}) {
		t.Error("refused a locked set the converter makes")
	}
	got := sitePHP([]olsweb.PHPSetting{{Name: "memory_limit", Value: "-1", Admin: true}, {Name: "post_max_size", Value: "64M", Admin: true}}, 512)
	if want := []olsweb.PHPSetting{{Name: "memory_limit", Value: "512M", Admin: true}, {Name: "post_max_size", Value: "64M", Admin: true}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("sitePHP = %+v", got)
	}
}
