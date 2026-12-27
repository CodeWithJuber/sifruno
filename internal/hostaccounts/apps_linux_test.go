//go:build linux

package hostaccounts

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAppStepsKeepPasswordsOutOfArguments(t *testing.T) {
	r := record{Account: Account{Username: "site_a1", Domain: "example.com", Home: "/home/site_a1", PublicHTML: "/home/site_a1/public_html"}}
	for _, app := range Apps() {
		in := AppInput{App: app.ID, HTTPS: true, Title: "My site", AdminUser: "admin1", AdminEmail: "me@example.com",
			AdminPassword: "admin-secret-value", DBName: "site_a1_wp", DBUser: "site_a1_wp", DBPassword: "database-secret-value"}
		var names []string
		var all, install string
		for _, st := range appSteps(r, app, in, "/usr/local/lsws/lsphp83/bin/php") {
			args := st.path + " " + strings.Join(st.args, " ")
			if strings.Contains(args, "secret-value") {
				t.Errorf("%s: a password is in the arguments of the %s step: %s", app.ID, st.name, args)
			}
			if st.name == "install" {
				install = st.stdin
			}
			names = append(names, st.name)
			all += args + "\n"
		}
		got := strings.Join(names, ",")
		if !strings.HasPrefix(got, "download,download,checksum,unpack,") || !strings.HasSuffix(got, "clean up") {
			t.Errorf("%s: steps %s", app.ID, got)
		}
		want := "admin-secret-value\ndatabase-secret-value\n"
		if app.ID == AppNextcloud {
			want = "database-secret-value\nadmin-secret-value\n"
			for _, part := range []string{"--data-dir=/home/site_a1/nextcloud-data", "trusted_domains 1 --value=www.example.com",
				"overwrite.cli.url --value=https://example.com", "mv --no-target-directory -- /home/site_a1/public_html/.sifruno-app-entry /home/site_a1/public_html/index.php\n"} {
				if !strings.Contains(all, part) {
					t.Errorf("nextcloud: no %q in its steps", part)
				}
			}
		} else if !strings.Contains(all, "--exclude=installation/index.php") || !strings.Contains(all, "chmod 0600 /home/site_a1/public_html/configuration.php") {
			t.Errorf("joomla: the web installer or configuration.php is left open:\n%s", all)
		}
		if install != want {
			t.Errorf("%s: the installer is fed %q", app.ID, install)
		}
	}
}

// The real tar and mv: until the installer has run, no request reaches the
// app's own setup, and afterwards the entry is the archive's.
func TestAppEntryIsInItsPlaceOnlyAfterTheInstaller(t *testing.T) {
	for _, app := range Apps() {
		home, src := t.TempDir(), t.TempDir()
		public, work := filepath.Join(home, "public_html"), filepath.Join(home, appWork)
		top := filepath.Join(src, app.Top)
		for _, name := range []string{app.entry, "updater/" + filepath.Base(app.entry), "indexXphp"} {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(top, name)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(top, name), []byte(name), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, dir := range []string{public, work} {
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		pack := app.Top
		if pack == "" {
			entries, err := os.ReadDir(src)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				pack += e.Name() + "\n"
			}
		}
		app.Compression = "--gzip"
		run := func(name string, args ...string) {
			if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
				t.Fatalf("%s: %s %v: %v\n%s", app.ID, name, args, err, out)
			}
		}
		run(tarPath, append([]string{"--create", "--gzip", "--file=" + filepath.Join(work, "archive"), "--directory=" + src}, strings.Fields(pack)...)...)
		read := func(name string) string {
			b, _ := os.ReadFile(filepath.Join(public, name))
			return string(b)
		}

		steps := appSteps(record{Account: Account{Domain: "example.com", Home: home, PublicHTML: public}}, app, AppInput{App: app.ID}, "/bin/php")
		installer := slices.IndexFunc(steps, func(s appStep) bool { return s.name == "install" })
		for i, st := range steps {
			if i == installer && (read(app.entry) != "" || read("updater/index.php") == "" || read("indexXphp") == "") {
				t.Errorf("%s: before the installer runs, %s is %q and the rest is %q, %q", app.ID, app.entry, read(app.entry), read("updater/index.php"), read("indexXphp"))
			}
			switch st.name {
			case "unpack":
				cmd := exec.Command(st.path, st.args...)
				cmd.Stdout = st.listing
				if err := cmd.Run(); err != nil {
					t.Fatalf("%s: unpack: %v", app.ID, err)
				}
				// The files made above, and none that the listing missed.
				if why := st.listing.problem(); why != "" || st.listing.size == 0 {
					t.Errorf("%s: tar's own listing is refused: %q (%d bytes)", app.ID, why, st.listing.size)
				}
			case "open":
				run(st.path, st.args...)
			}
		}
		want := ""
		if app.restore {
			want = app.entry
		}
		if got := read(app.entry); installer < 0 || got != want {
			t.Errorf("%s: afterwards %s is %q, not %q", app.ID, app.entry, got, want)
		}
		if _, err := os.Lstat(filepath.Join(public, appEntryAside)); err == nil {
			t.Errorf("%s: %s is left behind", app.ID, appEntryAside)
		}
	}
}
