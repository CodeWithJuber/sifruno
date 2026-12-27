package hostaccounts

import (
	"net/url"
	"strings"
	"testing"
)

func TestEveryAppIsWhole(t *testing.T) {
	hosts := map[string]string{AppJoomla: "update.joomla.org", AppNextcloud: "download.nextcloud.com"}
	seen := map[string]bool{}
	for _, a := range Apps() {
		u, err := url.Parse(a.URL)
		if err != nil || u.Scheme != "https" || u.Host != hosts[a.ID] || u.User != nil || u.RawQuery != "" || !strings.Contains(u.Path, a.Version) {
			t.Errorf("%s: address %q is not the project's own release", a.ID, a.URL)
		}
		if len(a.SHA512) != 128 || strings.Trim(a.SHA512, "0123456789abcdef") != "" {
			t.Errorf("%s: sha512 %q", a.ID, a.SHA512)
		}
		if seen[a.ID] || a.ID == "" || a.Name == "" || a.Maker == "" || a.About == "" || a.Version == "" ||
			a.Compression != "--gzip" && a.Compression != "--bzip2" ||
			a.MaxArchive <= 0 || a.MaxUnpacked <= a.MaxArchive || a.MaxEntries <= 0 ||
			len(a.PHP) == 0 || a.MinDiskMiB < 1024 || a.MinMemoryMiB <= 0 || a.MinCPUPercent < minLimitCPUPercent || a.MinCPUPercent > DefaultLimits.CPUPercent ||
			a.MinIOMiB < minLimitIOMiB || a.MinIOMiB > DefaultLimits.IOMiBPerSecond || a.AdminUserMin < 1 || a.AdminUserMax < a.AdminUserMin || a.AdminUserMax > 60 || len(a.secrets) != 2 || a.entry == "" || a.AdminPath == "" {
			t.Errorf("%s: entry is not whole: %+v", a.ID, a)
		}
		seen[a.ID] = true
		for _, v := range a.PHP {
			if !phpVersions8(v) {
				t.Errorf("%s: PHP %s is not one this server offers", a.ID, v)
			}
		}
		if p := CheckPHPSettingsInput(a.Settings, a.MinMemoryMiB); len(a.Settings) == 0 || len(p) != 0 {
			t.Errorf("%s: PHP settings the broker would refuse: %+v", a.ID, p)
		}
		if job, ok := AppCron(a.ID, "site_a1", a.PHP[0]); ok && !validCronInput(CronInput{Jobs: []CronJob{job}, ExpectedRevision: 1, Reason: "New website"}, "admin") {
			t.Errorf("%s: scheduled job the broker would refuse: %+v", a.ID, job)
		}
	}
	if len(seen) != 2 {
		t.Fatalf("the list has %d apps", len(seen))
	}
}

func phpVersions8(v string) bool { return v == "8.1" || v == "8.2" || v == "8.3" || v == "8.4" }

func TestAppListingRefusesWhatCouldLeaveTheFolder(t *testing.T) {
	nextcloud, _ := AppByID(AppNextcloud)
	const file = "-rw-r--r-- 0/0 12 2026-12-10 14:03 "
	const dir = "drwxr-xr-x 65534/65534       0 2026-12-10 14:05 "
	const link = "lrwxrwxrwx 0/0       0 2026-12-10 14:01 "
	read := func(app App, text string) string {
		l := &appListing{app: app}
		// Written in pieces, as a pipe delivers it.
		for len(text) > 0 {
			n := min(7, len(text))
			l.Write([]byte(text[:n]))
			text = text[n:]
		}
		return l.problem()
	}
	good := dir + "nextcloud/\n" + file + "nextcloud/a b.php\n" + link + "nextcloud/dist/x.map.license -> x.license\n"
	if why := read(nextcloud, good); why != "" {
		t.Fatalf("a plain archive was refused: %s", why)
	}
	for name, line := range map[string]string{
		"outside the top folder": file + "other/a\n",
		"a parent path":          file + "nextcloud/../../etc/passwd\n",
		"an absolute path":       file + "/etc/passwd\n",
		"a link to a parent":     link + "nextcloud/l -> ..\n",
		"a link elsewhere":       link + "nextcloud/l -> /etc/passwd\n",
		"a hard link":            "hrw-r--r-- 0/0 0 2026-12-10 14:01 nextcloud/h link to nextcloud/a\n",
		"a device":               "crw-r--r-- 0/0 1,3 2026-12-10 14:01 nextcloud/null\n",
		"too large":              "-rw-r--r-- 0/0 99999999999 2026-12-10 14:03 nextcloud/big\n",
		"cut short":              file + "nextcloud/half",
		"a name too long":        file + "nextcloud/" + strings.Repeat("a", 5000) + "\n",
	} {
		if read(nextcloud, good+line) == "" {
			t.Errorf("%s was accepted", name)
		}
	}
	if read(nextcloud, "") == "" {
		t.Error("an empty listing was accepted")
	}
	joomla, _ := AppByID(AppJoomla)
	if why := read(joomla, dir+"administrator/\n"+file+"index.php\n"); why != "" {
		t.Errorf("an archive with no top folder was refused: %s", why)
	}
}

func TestAppInputIsChecked(t *testing.T) {
	good := AppInput{ExpectedRevision: 3, App: AppJoomla, Title: "My site", AdminUser: "admin1", AdminEmail: "me@example.com",
		AdminPassword: "a long password 1", DBName: "site_a1_wp", DBUser: "site_a1_wp", DBPassword: "another long one"}
	if !validApp(good, "site_a1") {
		t.Fatal("a good input was refused")
	}
	nc := good
	nc.App, nc.Title = AppNextcloud, ""
	if !validApp(nc, "site_a1") {
		t.Fatal("a good Nextcloud input was refused")
	}
	for name, change := range map[string]func(*AppInput){
		"an app not listed":          func(in *AppInput) { in.App = "drupal" },
		"no name for Joomla":         func(in *AppInput) { in.Title = " " },
		"a name for Nextcloud":       func(in *AppInput) { in.App = AppNextcloud },
		"an option as user":          func(in *AppInput) { in.AdminUser = "--help" },
		"a name Joomla finds short":  func(in *AppInput) { in.AdminUser = "a" },
		"a name Joomla finds long":   func(in *AppInput) { in.AdminUser = strings.Repeat("a", 31) },
		"a folder as user":           func(in *AppInput) { in.App, in.Title, in.AdminUser = AppNextcloud, "", ".." },
		"a short password":           func(in *AppInput) { in.AdminPassword = "short" },
		"two lines":                  func(in *AppInput) { in.DBPassword = "a long password\nmore" },
		"another account's database": func(in *AppInput) { in.DBName = "other_wp" },
		"no revision":                func(in *AppInput) { in.ExpectedRevision = 0 },
	} {
		in := good
		change(&in)
		if validApp(in, "site_a1") {
			t.Errorf("%s was accepted", name)
		}
	}
}
