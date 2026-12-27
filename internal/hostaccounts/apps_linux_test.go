//go:build linux

package hostaccounts

import (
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
		if !strings.HasPrefix(got, "download,download,checksum,contents check,unpack,") || !strings.HasSuffix(got, "clean up") {
			t.Errorf("%s: steps %s", app.ID, got)
		}
		want := "admin-secret-value\ndatabase-secret-value\n"
		if app.ID == AppNextcloud {
			want = "database-secret-value\nadmin-secret-value\n"
			for _, part := range []string{"--data-dir=/home/site_a1/nextcloud-data", "trusted_domains 1 --value=www.example.com",
				"overwrite.cli.url --value=https://example.com", "--exclude=nextcloud/index.php", "nextcloud/index.php\n"} {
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
