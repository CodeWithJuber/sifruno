package hostaccounts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/cpsource"
	"sifruno/internal/htaccess"
	"sifruno/internal/sitemodel"
	"sifruno/internal/sitesource"
)

// serverDump is nginx -T on a plain nginx server: a WordPress site behind
// an http-to-https block, and an application nginx proxies to.
const serverDump = `# configuration file /etc/nginx/nginx.conf:
http { include /etc/nginx/conf.d/*.conf; }
# configuration file /etc/nginx/conf.d/blog.conf:
server {
    listen 80;
    server_name blog.example.test www.blog.example.test;
    root /var/www/blog;
    location / { try_files $uri $uri/ /index.php?$args; }
    location ~ \.php$ { fastcgi_pass unix:/run/php-fpm/www.sock; include fastcgi_params; }
    location /private/ { deny all; }
    location = /old-page { return 301 https://blog.example.test/new-page; }
}
# configuration file /etc/nginx/conf.d/app.conf:
server {
    listen 80;
    server_name app.example.test;
    location / { proxy_pass http://127.0.0.1:3000; }
}
`

const serverWPConfig = "<?php\ndefine('DB_NAME', 'wordpress');\ndefine('DB_USER', 'wpuser');\ndefine('DB_PASSWORD', 'fixture-db-secret');\ndefine('DB_HOST', 'localhost');\n$table_prefix = 'wp_';\n"

// serverStat is stat over the folders on the way to /var/www/blog.
const serverStat = "/var|directory|root|0|755\n/var/www|directory|root|0|755\n/var/www/blog|directory|nginx|995|755\n"

// serverGrant is the old server's database answer to root's question
// about wpuser's grants: all privileges on db.
func serverGrant(db string) string {
	return "sifruno-grant\twpuser\t" + db + "\t" + strings.TrimSuffix(strings.Repeat("Y\t", 18), "\t") + "\n"
}

// serverHash is the mysql_native_password hash of the password config
// gives, as the broker makes it.
func serverHash(t *testing.T, config string) string {
	t.Helper()
	c, err := sitesource.ParseWPConfig([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	return c.NativeHash()
}

// serverMigrate answers the fixed commands of another Linux server.
func serverMigrate(t *testing.T) (*store, *fakeMigrate, Migration) {
	t.Helper()
	s, f, _ := migrateStore(t)
	owner := sitesource.Owner{Name: "nginx", UID: 995}
	stat, _ := sitesource.StatCommand("/var/www/blog")
	wp, _ := sitesource.WPConfigCommand("/var/www/blog", owner)
	du, _ := sitesource.DiskCommand("/var/www/blog")
	cron, _ := sitesource.CrontabCommand(owner)
	for command, answer := range map[string]string{
		sitesource.NginxDumpCommand:    serverDump,
		sitesource.ApacheVhostsCommand: "",
		sitesource.OLSConfigCommand:    "",
		sitesource.FPMPoolsCommand:     "== /etc/php-fpm.d/www.conf\nlisten = /run/php-fpm/www.sock\n",
		sitesource.FPMVersionsCommand:  "== /usr/sbin/php-fpm PHP 8.2.13 (fpm-fcgi) (built: Nov 21 2023)\n",
		stat:                           serverStat,
		cpsource.SQLCommand():          serverGrant("wordpress"),
		wp:                             serverWPConfig,
		du:                             "12\t/var/www/blog\n",
		cron:                           "*/10 * * * * php /var/www/blog/wp-cron.php\n",
	} {
		f.answers[command] = answer
	}
	f.answers[sitesource.DatabaseSignInCommand] = "wpuser@localhost\n"
	m, err := s.openMigration(context.Background(), MigrationOpenInput{Host: "source.example.test", Port: 22, Via: ViaServer, Reason: "Move a website here"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if m.Via != ViaServer || !strings.Contains(m.InstallCommand, ">> /root/.ssh/authorized_keys") {
		t.Fatalf("opened: %+v", m)
	}
	if m, err = s.pinMigrationHostKey(context.Background(), m.ID, MigrationPinInput{Fingerprint: m.HostKeys[0].Fingerprint, Reason: "Fingerprint checked"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	return s, f, m
}

func TestServerSitesListWhatMovesBeforeAnythingIsMade(t *testing.T) {
	s, f, m := serverMigrate(t)
	ctx := context.Background()
	sites, err := s.migrationSites(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) != 2 || sites[0].Domain != "app.example.test" || sites[1].Domain != "blog.example.test" {
		t.Fatalf("sites = %+v", sites)
	}
	blog := sites[1]
	if !blog.Movable || blog.Account != "blog" || blog.Owner != "nginx" || !blog.WordPress || blog.Database != "wordpress" || blog.PHP != "8.2" || blog.PHPSource != "php8.2-fpm" || blog.DocRoot != "/var/www/blog" || !blog.WWW {
		t.Fatalf("blog = %+v", blog)
	}
	app := sites[0]
	if app.Movable || len(app.Refused) == 0 || !strings.Contains(app.Refused[0].Text, "proxy_pass") || app.Refused[0].Where != "/etc/nginx/conf.d/app.conf line 4" {
		t.Fatalf("app = %+v", app)
	}
	raw, _ := json.Marshal(sites)
	if strings.Contains(string(raw), "fixture-db-secret") || strings.Contains(string(raw), "*") && strings.Contains(string(raw), (sitesource.WPConfig{Password: "fixture-db-secret"}).NativeHash()) {
		t.Fatal("the listing holds the database password or its hash")
	}
	if slices.Contains(f.commands, cpsource.ListAccountsCommand()) {
		t.Fatal("a cPanel tool ran on another Linux server")
	}
	if _, err := s.migrationAccounts(ctx, m.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accounts of another Linux server: %v", err)
	}
}

func TestServerPlanCarriesTheDatabaseUnderTheAccountsPrefix(t *testing.T) {
	s, f, m := serverMigrate(t)
	ctx := context.Background()
	plan, err := s.planMigration(ctx, m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Domain != "blog.example.test" || plan.Username != "blog" || plan.Tier != "native" || plan.DiskUsedMiB != 12 || plan.PHPSource != "php8.2-fpm" || plan.ClientAddress != "203.0.113.5" {
		t.Fatalf("plan = %+v", plan)
	}
	hash := (sitesource.WPConfig{Password: "fixture-db-secret"}).NativeHash()
	if len(plan.Databases) != 1 || plan.Databases[0].Name != "blog_wordpress" || len(plan.Users) != 1 || plan.Users[0].Name != "blog_wpuser" || plan.Users[0].Hash != hash ||
		plan.Users[0].Grants[0].Database != "blog_wordpress" || !slices.Equal(plan.Users[0].Grants[0].Privileges, []string{"ALL PRIVILEGES"}) {
		t.Fatalf("database = %+v %+v", plan.Databases, plan.Users)
	}
	if len(plan.Cron) != 1 || plan.Cron[0].Command != "php /var/www/blog/wp-cron.php" {
		t.Fatalf("cron = %+v", plan.Cron)
	}
	if plan.Site == nil || plan.Site.DocRoot != "/var/www/blog" || plan.Site.Owner != "nginx" || plan.Site.Database != "wordpress" || !plan.Site.WordPress {
		t.Fatalf("site = %+v", plan.Site)
	}
	notes := ""
	for _, item := range plan.NotCarried {
		notes += item.Text + "\n"
	}
	for _, want := range []string{"becomes blog_wordpress", "left out, as nginx never read them: old/.htaccess", "Email, DNS and FTP accounts stay"} {
		if !strings.Contains(notes, want) {
			t.Errorf("not carried lacks %q:\n%s", want, notes)
		}
	}
	if raw, _ := json.Marshal(plan); strings.Contains(string(raw), "fixture-db-secret") {
		t.Fatal("the plan holds the database password")
	}
	if !slices.Contains(f.files, "preflight /var/www/blog as nginx") {
		t.Fatalf("preflight = %v", f.files)
	}
	// A site whose rules are refused answers a plan that is not Native,
	// line by line, and nothing is copied.
	plan, err = s.planMigration(ctx, m.ID, MigrationPlanInput{Username: "app", Site: "app.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Tier == "native" || len(plan.TierRefusals) == 0 || !strings.Contains(plan.TierRefusals[0], "app.conf line 4: proxy_pass") || len(plan.TierFix) == 0 {
		t.Fatalf("refused plan = %+v %v", plan, err)
	}
	var failed *MigrationError
	if _, err = s.planMigration(ctx, m.ID, MigrationPlanInput{Username: "gone", Site: "gone.example.test", Reason: "x"}, "test operator"); !errors.As(err, &failed) || failed.Step != "account_missing" {
		t.Fatalf("a domain the server does not name: %v", err)
	}
	if _, err = s.planMigration(ctx, m.ID, MigrationPlanInput{Username: "blog", Reason: "x"}, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no site named: %v", err)
	}
}

func TestServerCopyUsesTheAccountsDomainAndTheDatabaseItNames(t *testing.T) {
	s, f, m := serverMigrate(t)
	ctx := context.Background()
	a := createFixtureNamed(t, s, "blog", "blog.example.test")
	if _, err := s.migrateFiles(ctx, a.ID, MigrateFilesInput{Migration: m.ID, ExpectedRevision: a.Revision, Reason: "Move a website here"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	want := `/var/www/blog as nginx -> blog (12 MiB, rules ["" "private"], wp-config blog_wordpress blog_wpuser, home /nonexistent/sifruno-no-home)`
	if !slices.Contains(f.files, want) {
		t.Fatalf("files = %v", f.files)
	}
	if _, err := s.migrateDatabase(ctx, a.ID, MigrateDatabaseInput{Migration: m.ID, Database: "blog_wordpress", ExpectedRevision: a.Revision, Reason: "Move a website here"}, "test operator"); err != nil || len(f.databases) != 1 || !strings.HasPrefix(f.databases[0], "wordpress into blog_wordpress as ") {
		t.Fatalf("database: %v %v", err, f.databases)
	}
	var failed *MigrationError
	if _, err := s.migrateDatabase(ctx, a.ID, MigrateDatabaseInput{Migration: m.ID, Database: "blog_other", ExpectedRevision: a.Revision, Reason: "x"}, "test operator"); !errors.As(err, &failed) || failed.Step != "database" {
		t.Fatalf("a database wp-config.php does not name: %v", err)
	}
	// An account whose domain the old server does not serve gets nothing.
	other := createFixtureNamed(t, s, "otheracct", "other.example.test")
	if _, err := s.migrateFiles(ctx, other.ID, MigrateFilesInput{Migration: m.ID, ExpectedRevision: other.Revision, Reason: "x"}, "test operator"); !errors.As(err, &failed) || failed.Step != "account_missing" {
		t.Fatalf("another domain: %v", err)
	}
	// Nor does one whose site is refused.
	app := createFixtureNamed(t, s, "appacct", "app.example.test")
	if _, err := s.migrateFiles(ctx, app.ID, MigrateFilesInput{Migration: m.ID, ExpectedRevision: app.Revision, Reason: "x"}, "test operator"); !errors.As(err, &failed) || failed.Step != "tier" {
		t.Fatalf("a refused site: %v", err)
	}
}

func TestServerWithoutAWebServerSaysSo(t *testing.T) {
	s, f, m := serverMigrate(t)
	f.answers[sitesource.NginxDumpCommand] = ""
	_, err := s.migrationSites(context.Background(), m.ID)
	var failed *MigrationError
	if !errors.As(err, &failed) || failed.Step != "source" || !strings.Contains(failed.Detail, "none of nginx (/usr/sbin/nginx), Apache (/usr/sbin/httpd or apache2ctl) and OpenLiteSpeed") {
		t.Fatalf("no web server: %v", err)
	}
	f.answers[sitesource.NginxDumpCommand] = serverDump
	f.fails = map[string]fakeFailure{sitesource.NginxDumpCommand: {out: "nginx: [emerg] unknown directive \"bogus\" in /etc/nginx/conf.d/x.conf:3", code: 1}}
	if _, err = s.migrationSites(context.Background(), m.ID); !errors.As(err, &failed) || failed.Step != "source" || !strings.Contains(failed.Output, "unknown directive") {
		t.Fatalf("a broken nginx: %v", err)
	}
}

// A database moves only when the site proves it is its own: wp-config.php
// names a website's database, and the old server's user it names signs in
// with the password it gives and has a grant on it. Otherwise the site
// moves without it.
func TestServerDatabaseMovesOnlyWhenTheSiteOwnsIt(t *testing.T) {
	wp, _ := sitesource.WPConfigCommand("/var/www/blog", sitesource.Owner{Name: "nginx", UID: 995})
	denied := fakeFailure{out: "ERROR 1045 (28000): Access denied for user 'wpuser'@'localhost' (using password: YES)", code: 1}
	for _, c := range []struct {
		name, config, signIn, grants, want string
		fails                              map[string]fakeFailure
		signsIn                            bool
	}{
		{"the server's own database", strings.Replace(serverWPConfig, "'wordpress'", "'MySQL'", 1), "wpuser@localhost\n", serverGrant("MySQL"), "the database server's own database", nil, false},
		{"the database's root user", strings.Replace(serverWPConfig, "'wpuser'", "'root'", 1), "root@localhost\n", serverGrant("wordpress"), "signs in to the database as root", nil, false},
		{"another password", serverWPConfig, "", serverGrant("wordpress"), "does not sign in to the old server's database as the user wpuser", map[string]fakeFailure{sitesource.DatabaseSignInCommand: denied}, true},
		{"the same name at another host", serverWPConfig, "wpuser@%\n", serverGrant("wordpress"), "does not sign in to the old server's database as the user wpuser", nil, true},
		{"a grant on another database", serverWPConfig, "wpuser@localhost\n", serverGrant("bob_shop"), "has no grant on the database wordpress", nil, true},
		{"root cannot ask", serverWPConfig, "wpuser@localhost\n", "", "did not tell root the grants of the user wpuser", map[string]fakeFailure{cpsource.SQLCommand(): {out: "ERROR 1045 (28000): Access denied for user 'root'@'localhost'", code: 1}}, true},
		{"a control character in the password", strings.Replace(serverWPConfig, "'fixture-db-secret'", `"fixture\tsecret"`, 1), "wpuser@localhost\n", serverGrant("wordpress"), "has a control character", nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, f, m := serverMigrate(t)
			ctx := context.Background()
			f.answers[wp] = c.config
			f.answers[sitesource.DatabaseSignInCommand] = c.signIn
			f.answers[cpsource.SQLCommand()] = c.grants
			f.fails = c.fails
			plan, err := s.planMigration(ctx, m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
			if err != nil {
				t.Fatal(err)
			}
			notes := ""
			for _, item := range plan.NotCarried {
				if item.Part == "database" {
					notes += item.Text + "\n"
				}
			}
			if len(plan.Databases) != 0 || len(plan.Users) != 0 || !strings.Contains(notes, c.want) {
				t.Fatalf("databases %+v users %+v, notes:\n%s", plan.Databases, plan.Users, notes)
			}
			if slices.Contains(f.commands, sitesource.DatabaseSignInCommand) != c.signsIn {
				t.Fatalf("signed in: %v, want %v", !c.signsIn, c.signsIn)
			}
			a := createFixtureNamed(t, s, "blog", "blog.example.test")
			var failed *MigrationError
			if _, err := s.migrateDatabase(ctx, a.ID, MigrateDatabaseInput{Migration: m.ID, Database: "blog_wordpress", ExpectedRevision: a.Revision, Reason: "x"}, "test operator"); !errors.As(err, &failed) || failed.Step != "database" || len(f.databases) != 0 {
				t.Fatalf("copied a database the site does not own: %v %v", err, f.databases)
			}
		})
	}
}

// MySQL 8 keeps a caching_sha2_password user's password in a form Sifruno
// cannot make, so the site proves its database is its own by signing in
// as wp-config.php's user with its password, over the move's SSH, the
// password on standard input only. Root's question is then only about
// the user's grants: MySQL 8's SHOW CREATE USER prints the hash's salt
// raw, a tab or a line break among its bytes.
func TestServerDatabaseOfAMySQL8UserMovesWhenItsPasswordSignsIn(t *testing.T) {
	s, f, m := serverMigrate(t)
	var signIns []string
	f.reply = func(command string, stdin []byte) (string, int, bool) {
		switch {
		case strings.Contains(command, "CURRENT_USER()"):
			signIns = append(signIns, string(stdin))
			if !strings.Contains(string(stdin), "fixture-db-secret") {
				return "ERROR 1045 (28000): Access denied for user 'wpuser'@'localhost' (using password: YES)", 1, true
			}
			return "wpuser@localhost\n", 0, true
		case command == cpsource.SQLCommand():
			answer := ""
			if strings.Contains(string(stdin), "SHOW CREATE USER") {
				answer += "sifruno-user\twpuser\nCREATE USER `wpuser`@`localhost` IDENTIFIED WITH 'caching_sha2_password' AS '$A$005$salt\tsalt\nsaltsalt" + strings.Repeat("h", 43) + "' REQUIRE NONE PASSWORD EXPIRE DEFAULT ACCOUNT UNLOCK\n"
			}
			if strings.Contains(string(stdin), "FROM mysql.db") {
				answer += "sifruno-grant\twpuser\twordpress\t" + strings.TrimSuffix(strings.Repeat("Y\t", 18), "\t") + "\n"
			}
			return answer, 0, true
		}
		return "", 0, false
	}
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	notes := ""
	for _, item := range plan.NotCarried {
		notes += item.Text + "\n"
	}
	if len(plan.Databases) != 1 || plan.Databases[0].Name != "blog_wordpress" || len(plan.Users) != 1 || plan.Users[0].Name != "blog_wpuser" || plan.Users[0].Hash != serverHash(t, serverWPConfig) {
		t.Fatalf("databases %+v users %+v, notes:\n%s", plan.Databases, plan.Users, notes)
	}
	c, err := sitesource.ParseWPConfig([]byte(serverWPConfig))
	if err != nil {
		t.Fatal(err)
	}
	want, err := c.SignInOptions()
	if err != nil || len(signIns) == 0 || signIns[0] != string(want) {
		t.Fatalf("sign-ins: %q, want %q", signIns, want)
	}
	for _, command := range f.commands {
		if strings.Contains(command, "fixture-db-secret") {
			t.Fatalf("the password is in a command: %q", command)
		}
	}
}

// A document root reached through a folder another user could swap for a
// link, or a root-owned one holding what another user can change, is
// refused before anything is read from it as root.
func TestServerRefusesAPathAnotherUserCouldRedirect(t *testing.T) {
	stat, _ := sitesource.StatCommand("/var/www/blog")
	tree, _ := sitesource.RootTreeCommand("/var/www/blog")
	const rootOwned = "/var|directory|root|0|755\n/var/www|directory|root|0|755\n/var/www/blog|directory|root|0|755\n"
	for _, c := range []struct {
		name, stat, tree, want string
	}{
		{"a link on the way", "/var|directory|root|0|755\n/var/www|symbolic link|root|0|777\n/var/www/blog|directory|nginx|995|755\n", "", "is a link or not a folder"},
		{"a folder others may write", "/var|directory|root|0|755\n/var/www|directory|root|0|777\n/var/www/blog|directory|nginx|995|755\n", "", "The folder /var/www on the way"},
		{"a root-owned root another user can change", rootOwned, "/var/www/blog/uploads\n", "but /var/www/blog/uploads in it can be changed by another user"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, f, m := serverMigrate(t)
			f.answers[stat] = c.stat
			f.answers[tree] = c.tree
			sites, err := s.migrationSites(context.Background(), m.ID)
			if err != nil {
				t.Fatal(err)
			}
			blog := sites[1]
			if blog.Movable || len(blog.Refused) == 0 || !strings.Contains(blog.Refused[len(blog.Refused)-1].Text, c.want) {
				t.Fatalf("blog = %+v", blog)
			}
			for _, command := range f.commands {
				if strings.Contains(command, "wp-config.php") || strings.Contains(command, "/usr/bin/du ") {
					t.Fatalf("%q ran on a refused path", command)
				}
			}
		})
	}
	// A root-owned root nobody else can change is read as root.
	s, f, m := serverMigrate(t)
	f.answers[stat] = rootOwned
	f.answers[tree] = ""
	wp, _ := sitesource.WPConfigCommand("/var/www/blog", sitesource.Owner{Name: "root", UID: 0})
	f.answers[wp] = serverWPConfig
	sites, err := s.migrationSites(context.Background(), m.ID)
	if err != nil || !sites[1].Movable || sites[1].Owner != "root" || sites[1].Database != "wordpress" {
		t.Fatalf("a root-owned root: %+v %v", sites, err)
	}
}

// The plan of a move from another Linux server judges the website's links
// by the rule every Source's links meet, before anything is made or
// staged: a link out of the home, or to a folder with .htaccess rules
// behind it, stops the move with its name, where it leads and what to do;
// so does a link to what the website's folder does not hold. A link to a
// folder with no rules behind it does not, and a link outside the site's
// files that leads out of the home is left out with the note the other
// Sources give. The folder is listed as its owner.
func TestServerPlanJudgesTheSitesLinks(t *testing.T) {
	s, f, m := serverMigrate(t)
	ctx := context.Background()
	in := MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}
	site := map[string]string{"public_html/assets/img/logo.png": "png", "public_html/images": "->assets/img", "public_html/staff/.htaccess": "Require all denied\n", "public_html/team": "->staff", "public_html/etc": "->/etc"}
	f.links = homeOf(t, site)
	_, err := s.planMigration(ctx, m.ID, in, "test operator")
	var failed *MigrationError
	if !errors.As(err, &failed) || failed.Step != "source" || !strings.HasPrefix(failed.Detail, "The link public_html/etc leads to /etc, outside the website's folder; a link moves only when it stays inside that folder.") ||
		!strings.Contains(failed.Detail, "then move the website again. Also: public_html/team.") || strings.Contains(failed.Detail, "images") {
		t.Fatalf("refused: %v %+v", err, failed)
	}
	if !slices.Contains(f.commands, "list /var/www/blog as nginx") {
		t.Fatalf("the folder was not listed as its owner: %q", f.commands)
	}
	if slices.ContainsFunc(f.files, func(x string) bool { return strings.HasPrefix(x, "preflight ") }) {
		t.Fatalf("staged before the links were judged: %q", f.files)
	}
	f.links = homeOf(t, map[string]string{"public_html/index.php": "x", "public_html/gone": "->old-photos"})
	if _, err = s.planMigration(ctx, m.ID, in, "test operator"); !errors.As(err, &failed) || failed.Step != "source" ||
		!strings.HasPrefix(failed.Detail, "The link public_html/gone leads to old-photos, which the website's folder does not hold") {
		t.Fatalf("a name the folder does not hold: %v", err)
	}
	delete(site, "public_html/etc")
	delete(site, "public_html/team")
	site["virtualenv/app/bin/python"] = "->/opt/alt/python39/bin/python3.9"
	f.links = homeOf(t, site)
	plan, err := s.planMigration(ctx, m.ID, in, "test operator")
	if err != nil || plan.Tier != "native" {
		t.Fatalf("a safe folder link: %+v %v", plan, err)
	}
	if !slices.ContainsFunc(plan.NotCarried, func(item sitemodel.Item) bool {
		return strings.HasPrefix(item.Text, "The move leaves out 1 link(s) outside public_html: virtualenv/app/bin/python.")
	}) {
		t.Fatalf("not carried: %+v", plan.NotCarried)
	}
	f.listErr = &MigrationError{Step: "fetch", Detail: "Some files or folders in /var/www/blog cannot be read by their owner nginx."}
	if _, err = s.planMigration(ctx, m.ID, in, "test operator"); !errors.As(err, &failed) || failed.Step != "fetch" {
		t.Fatalf("a listing that failed: %v", err)
	}
}

// scannedSite is the scan of a document root holding files, as the
// preflight's staged copy holds them.
func scannedSite(t *testing.T, files map[string]string) htaccess.SiteResult {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	report, err := htaccess.Scan(dir, htaccess.LayoutSingle, htaccess.DefaultLimits())
	if err != nil || len(report.Sites) != 1 {
		t.Fatalf("scan: %v %+v", err, report)
	}
	return report.Sites[0]
}

// PHP-FPM applies nginx's PHP_VALUE first and the document root's
// .user.ini after it, so a name both set carries the .user.ini's value.
func TestServerPHPSettingsLayAsPHPFPMAppliesThem(t *testing.T) {
	site := scannedSite(t, map[string]string{".user.ini": "memory_limit = 512M\nopen_basedir = /var/www\n"})
	nginx := sitesource.ServerSite{Server: "nginx", PHPPass: "unix:/run/php-fpm/www.sock",
		PHPValue: htaccess.PHPValueSettings("conf.d/blog.conf", 6, "memory_limit=256M\nupload_max_filesize=64M\nauto_prepend_file=/var/www/blog/waf.php")}
	conv := htaccess.ConvertSite(site)
	items := serverPHPSettings(&conv, site, nginx)
	want := []htaccess.PHPSetting{{File: ".user.ini", Line: 1, Name: "memory_limit", Value: "512M"}, {File: "conf.d/blog.conf", Line: 6, Name: "upload_max_filesize", Value: "64M"}}
	if !conv.Native || !reflect.DeepEqual(conv.PHPSettings, want) {
		t.Fatalf("settings = %+v", conv.PHPSettings)
	}
	if len(items) != 1 || items[0].Text != "The PHP setting open_basedir in the website's .user.ini is not carried: open_basedir is a security setting this server keeps for itself; a website does not set it here." || items[0].Where != ".user.ini line 2" {
		t.Fatalf("not carried = %+v", items)
	}
	if !slices.ContainsFunc(conv.Warnings, func(w htaccess.FileWarning) bool {
		return w.File == "conf.d/blog.conf" && w.Directive == "auto_prepend_file"
	}) {
		t.Fatalf("PHP_VALUE's firewall is not a warning: %+v", conv.Warnings)
	}
	// An Apache site whose PHP package is PHP-FPM's but whose handler
	// Sifruno did not read: the root .htaccess first, carried as written
	// as it always was, and one note says whether PHP applied it is not
	// known (sitesource.HtaccessRootPHP).
	both := scannedSite(t, map[string]string{".htaccess": "php_value max_input_vars 2000\nphp_value memory_limit 128M\n", ".user.ini": "memory_limit = 512M\n"})
	conv = htaccess.ConvertSite(both)
	items = serverPHPSettings(&conv, both, sitesource.ServerSite{Server: "apache", PHPSource: "php8.2-fpm"})
	if !reflect.DeepEqual(conv.PHPSettings, []htaccess.PHPSetting{{File: ".htaccess", Line: 1, Name: "max_input_vars", Value: "2000"}, {File: ".user.ini", Line: 1, Name: "memory_limit", Value: "512M"}}) {
		t.Fatalf("apache with PHP-FPM: %+v %+v", conv.PHPSettings, items)
	}
	if len(items) != 1 || items[0].Where != ".htaccess line 1" || items[0].Text != handlerNotKnown(", and 1 more line") {
		t.Fatalf("apache with PHP-FPM: not carried = %+v", items)
	}
}

// handlerNotKnown is the note on a root .htaccess whose PHP lines carry
// although which PHP ran the website is not known, from a configuration
// with no AllowOverride line read; more counts its other lines.
func handlerNotKnown(more string) string {
	return "The PHP settings in the website's .htaccess (.htaccess line 1" + more + ") are carried as written, but whether the old server's PHP applied them is not known: nothing in the old server's configuration shows whether the website's PHP ran in Apache's mod_php, the one PHP that applies such lines, or in PHP-FPM, which reads no .htaccess file, nor whether its Apache read the file: Sifruno did not read Apache's configuration outside the virtual host. Check the website's PHP settings on the copy before cutover."
}

// A .user.ini PHP never read does not carry, and the plan says so; a
// conversion that is not Native is left as it is.
func TestServerPHPSettingsOnlyWherePHPFPMReadThem(t *testing.T) {
	site := scannedSite(t, map[string]string{".htaccess": "php_value memory_limit 128M\n", ".user.ini": "memory_limit = 512M\n"})
	conv := htaccess.ConvertSite(site)
	items := serverPHPSettings(&conv, site, sitesource.ServerSite{Server: "apache"})
	if !reflect.DeepEqual(conv.PHPSettings, []htaccess.PHPSetting{{File: ".htaccess", Line: 1, Name: "memory_limit", Value: "128M"}}) {
		t.Fatalf("settings = %+v", conv.PHPSettings)
	}
	if len(items) != 2 || items[0].Text != handlerNotKnown("") || items[1].Where != ".user.ini" || !strings.Contains(items[1].Text, "names no PHP-FPM for the site, and only PHP-FPM reads that file") {
		t.Fatalf("not carried = %+v", items)
	}
	refused := htaccess.SiteConversion{PHPSettings: []htaccess.PHPSetting{{Name: "memory_limit", Value: "128M"}}}
	nginx := sitesource.ServerSite{Server: "nginx", PHPPass: "127.0.0.1:9000", PHPValue: htaccess.PHPValueSettings("conf.d/blog.conf", 6, "memory_limit=256M\nauto_prepend_file=/waf.php")}
	if items := serverPHPSettings(&refused, site, nginx); items != nil || len(refused.PHPSettings) != 1 || refused.PHPSettings[0].Value != "128M" || len(refused.Warnings) != 0 {
		t.Fatalf("a refused conversion changed: %+v %+v", refused, items)
	}
}

func TestServerPlanCarriesThePHPSettingsPHPFPMRead(t *testing.T) {
	s, f, m := serverMigrate(t)
	f.answers[sitesource.NginxDumpCommand] = strings.Replace(serverDump, "include fastcgi_params; }",
		`include fastcgi_params; fastcgi_param PHP_VALUE "memory_limit=256M \n upload_max_filesize=64M \n auto_prepend_file=/var/www/blog/waf.php"; }`, 1)
	f.site = scannedSite(t, map[string]string{".user.ini": "memory_limit = 2G\nopen_basedir = /var/www\n"})
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Tier != "native" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	moved := map[string]MigrationFolder{}
	for _, c := range plan.Converted {
		moved[c.Path] = c
	}
	if c := moved["memory_limit"]; c.File != ".user.ini" || c.Rule != "PHP setting 2G" {
		t.Errorf("memory_limit = %+v", c)
	}
	if c := moved["upload_max_filesize"]; !strings.HasSuffix(c.File, "blog.conf") || c.Rule != "PHP setting 64M" {
		t.Errorf("upload_max_filesize = %+v", c)
	}
	warnings := strings.Join(plan.TierWarnings, "\n")
	for _, want := range []string{".user.ini line 1 (memory_limit): the old server let the site's PHP use 2G of memory", "/etc/nginx/conf.d/blog.conf line 6 (auto_prepend_file): the old server's nginx handed PHP_VALUE"} {
		if !strings.Contains(warnings, want) {
			t.Errorf("warnings lack %q:\n%s", want, warnings)
		}
	}
	notes := ""
	for _, item := range plan.NotCarried {
		notes += item.Where + ": " + item.Text + "\n"
	}
	if !strings.Contains(notes, ".user.ini line 2: The PHP setting open_basedir in the website's .user.ini is not carried") {
		t.Errorf("not carried:\n%s", notes)
	}
}

// A tier warning starts with where it is, which a long line keeps.
func TestTierWarningsKeepWhereTheyAre(t *testing.T) {
	conv := htaccess.SiteConversion{Warnings: []htaccess.FileWarning{{File: "/etc/nginx/sites-enabled/blog.example.test.conf", Line: 9, Directive: "auto_prepend_file", Reason: strings.Repeat("a long reason ", 40)}}}
	got := tierWarnings(conv, "")
	if len(got) != 1 || len(got[0]) > 512 || !strings.HasPrefix(got[0], "/etc/nginx/sites-enabled/blog.example.test.conf line 9 (auto_prepend_file): a long reason") {
		t.Fatalf("warnings = %q", got)
	}
}

// The pool's settings go first, as PHP-FPM applies them when a worker
// starts; PHP_VALUE goes over them, and the .user.ini over both, except a
// setting the pool locked with a php_admin line.
func TestServerPHPSettingsLayThePoolFirst(t *testing.T) {
	site := scannedSite(t, map[string]string{".user.ini": "memory_limit = 512M\nmax_input_vars = 4000\n"})
	pool := "/etc/php/8.2/fpm/pool.d/blog.conf"
	nginx := sitesource.ServerSite{Server: "nginx", PHPPass: "unix:/run/php/blog.sock",
		PoolPHP: htaccess.FPMPoolSettings(pool, []htaccess.PoolLine{
			{Line: 20, Directive: "php_admin_value", Name: "memory_limit", Value: " 256M"},
			{Line: 21, Directive: "php_value", Name: "max_input_vars", Value: " 3000"},
			{Line: 22, Directive: "php_value", Name: "upload_max_filesize", Value: " 16M"},
			{Line: 23, Directive: "php_admin_value", Name: "auto_prepend_file", Value: " /var/www/blog/waf.php"},
		}),
		PHPValue: htaccess.PHPValueSettings("conf.d/blog.conf", 6, "upload_max_filesize=64M")}
	conv := htaccess.ConvertSite(site)
	items := serverPHPSettings(&conv, site, nginx)
	want := []htaccess.PHPSetting{
		{File: pool, Line: 20, Name: "memory_limit", Value: "256M", Admin: true},
		{File: ".user.ini", Line: 2, Name: "max_input_vars", Value: "4000"},
		{File: "conf.d/blog.conf", Line: 6, Name: "upload_max_filesize", Value: "64M"},
	}
	if !reflect.DeepEqual(conv.PHPSettings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v", conv.PHPSettings, want)
	}
	if len(items) != 1 || items[0].Where != ".user.ini line 1" || items[0].Text != "The PHP setting memory_limit in the website's .user.ini is not carried: the website's PHP-FPM pool on the old server sets it with a php_admin line, which a .user.ini cannot change, so the line did nothing there." {
		t.Fatalf("not carried = %+v", items)
	}
	if !slices.ContainsFunc(conv.Warnings, func(w htaccess.FileWarning) bool {
		return w.File == pool && w.Line == 23 && w.Directive == "auto_prepend_file"
	}) {
		t.Fatalf("the pool's firewall is not a warning: %+v", conv.Warnings)
	}
}

// nginx's PHP_ADMIN_VALUE locks what it sets as a pool's php_admin line
// does, so the .user.ini cannot change it either; PHP_VALUE's settings it
// still can.
func TestServerPHPSettingsKeepPHPAdminValueOverUserINI(t *testing.T) {
	site := scannedSite(t, map[string]string{".user.ini": "memory_limit = 512M\nmax_input_vars = 4000\n"})
	nginx := sitesource.ServerSite{Server: "nginx", PHPPass: "unix:/run/php/blog.sock",
		PHPValue: htaccess.PHPValueAndAdmin(
			htaccess.PHPValueSettings("conf.d/blog.conf", 6, "max_input_vars=3000"),
			htaccess.PHPAdminValueSettings("conf.d/blog.conf", 7, "memory_limit=256M"))}
	conv := htaccess.ConvertSite(site)
	items := serverPHPSettings(&conv, site, nginx)
	want := []htaccess.PHPSetting{
		{File: ".user.ini", Line: 2, Name: "max_input_vars", Value: "4000"},
		{File: "conf.d/blog.conf", Line: 7, Name: "memory_limit", Value: "256M", Admin: true},
	}
	if !reflect.DeepEqual(conv.PHPSettings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v", conv.PHPSettings, want)
	}
	if len(items) != 1 || items[0].Where != ".user.ini line 1" || items[0].Text != "The PHP setting memory_limit in the website's .user.ini is not carried: the old server's nginx hands the website's PHP-FPM that setting in fastcgi_param PHP_ADMIN_VALUE, which a .user.ini cannot change, so the line did nothing there." {
		t.Fatalf("not carried = %+v", items)
	}
}

func TestServerPlanCarriesThePoolsPHPSettings(t *testing.T) {
	s, f, m := serverMigrate(t)
	f.answers[sitesource.FPMPoolsCommand] = "== /etc/php-fpm.d/www.conf\n1:[www]\n38:listen = /run/php-fpm/www.sock\n" +
		"415:php_admin_value[error_log] = /var/log/php-fpm/www-error.log\n416:php_admin_flag[log_errors] = on\n" +
		"420:php_admin_value[memory_limit] = 1G\n421:php_value[upload_max_filesize] = 32M\n422:php_value[session.save_handler] = redis\n"
	f.site = scannedSite(t, map[string]string{".user.ini": "memory_limit = 2G\nupload_max_filesize = 48M\n"})
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Tier != "native" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	moved := map[string]MigrationFolder{}
	for _, c := range plan.Converted {
		moved[c.Path] = c
	}
	if c := moved["memory_limit"]; c.File != "/etc/php-fpm.d/www.conf" || c.Rule != "PHP setting 1G"+lockedPHPText {
		t.Errorf("memory_limit = %+v", c)
	}
	if c := moved["upload_max_filesize"]; c.File != ".user.ini" || c.Rule != "PHP setting 48M" {
		t.Errorf("upload_max_filesize = %+v", c)
	}
	if c := moved["log_errors"]; c.File != "/etc/php-fpm.d/www.conf" {
		t.Errorf("log_errors = %+v", c)
	}
	notes := ""
	for _, item := range plan.NotCarried {
		notes += item.Part + " " + item.Where + ": " + item.Text + "\n"
	}
	for _, want := range []string{
		"php .user.ini line 1: The PHP setting memory_limit in the website's .user.ini is not carried: the website's PHP-FPM pool on the old server sets it with a php_admin line",
		"php /etc/php-fpm.d/www.conf line 422: The PHP setting session.save_handler in the website's PHP-FPM pool is not carried",
		"info /etc/php-fpm.d/www.conf [www]: The website's PHP-FPM pool told PHP where the old server keeps its error log, sessions, caches or temporary files (error_log);",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("not carried lacks %q:\n%s", want, notes)
		}
	}
}

// scannedTree scans a document root holding files in folders below it.
func scannedTree(t *testing.T, files map[string]string) htaccess.SiteResult {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	report, err := htaccess.Scan(dir, htaccess.LayoutSingle, htaccess.DefaultLimits())
	if err != nil || len(report.Sites) != 1 {
		t.Fatalf("scan: %v %+v", err, report)
	}
	return report.Sites[0]
}

// A PHP-FPM site's .user.ini files below the document root carry for
// their own folders, except what the pool's php_admin lines or nginx's
// PHP_ADMIN_VALUE locked, which the plan names; a site whose PHP read no
// .user.ini carries none of them and the plan says so; an OpenLiteSpeed
// site that reads none keeps its contexts' folders.
func TestServerPHPSettingsCarryFolderUserINIs(t *testing.T) {
	site := scannedTree(t, map[string]string{
		".user.ini":          "memory_limit = 256M\n",
		"sub/.user.ini":      "memory_limit = 512M\nmax_execution_time = 90\npost_max_size = 20M\n",
		"sub/deep/.user.ini": "upload_max_filesize = 8M\n",
	})
	nginx := sitesource.ServerSite{Server: "nginx", PHPPass: "unix:/run/php-fpm/www.sock",
		PHPValue: htaccess.PHPValueSettings("conf.d/blog.conf", 6, "post_max_size=16M"),
		PoolPHP:  htaccess.PoolPHP{Locked: []string{"max_execution_time"}}}
	nginx.PHPValue.Settings[0].Admin = true
	conv := htaccess.ConvertSite(site)
	items := serverPHPSettings(&conv, site, nginx)
	want := []htaccess.FolderPHP{
		{Path: "/sub/", Settings: []htaccess.PHPSetting{{File: "sub/.user.ini", Line: 1, Name: "memory_limit", Value: "512M"}}},
		{Path: "/sub/deep/", Settings: []htaccess.PHPSetting{{File: "sub/deep/.user.ini", Line: 1, Name: "upload_max_filesize", Value: "8M"}}},
	}
	if !reflect.DeepEqual(conv.PHPFolders, want) {
		t.Fatalf("folders = %+v", conv.PHPFolders)
	}
	for _, name := range []string{"max_execution_time", "post_max_size"} {
		if !slices.ContainsFunc(items, func(i sitemodel.Item) bool {
			return strings.Contains(i.Text, name) && strings.Contains(i.Text, "cannot change") && strings.HasPrefix(i.Where, "sub/.user.ini line ")
		}) {
			t.Errorf("no lock note for %s: %+v", name, items)
		}
	}

	// mod_php reads no .user.ini, at any level.
	conv = htaccess.ConvertSite(site)
	items = serverPHPSettings(&conv, site, sitesource.ServerSite{Server: "apache", ModPHP: "/etc/apache2/mods-enabled/php8.3.conf line 2", PHPValue: htaccess.PHPINI{ModPHP: true}})
	if len(conv.PHPFolders) != 0 || !slices.ContainsFunc(items, func(i sitemodel.Item) bool {
		return strings.HasPrefix(i.Text, "The website's .user.ini files (in its document root or folders below it) set PHP settings, but the old server ran the website's PHP in Apache's mod_php, which does not read those files")
	}) {
		t.Fatalf("mod_php: %+v %+v", conv.PHPFolders, items)
	}

	// An OpenLiteSpeed site whose LSPHP reads no .user.ini: its contexts'
	// folders carry, and the files below say they did nothing.
	ctx := []htaccess.FolderPHP{{Path: "/blog/", Settings: []htaccess.PHPSetting{{File: "vhconf.conf", Line: 40, Name: "memory_limit", Value: "384M"}}}}
	conv = htaccess.ConvertSite(site)
	items = serverPHPSettings(&conv, site, sitesource.ServerSite{Server: "openlitespeed", PHPSource: "lsphp83", PHPFolders: ctx})
	if !reflect.DeepEqual(conv.PHPFolders, ctx) || !slices.ContainsFunc(items, func(i sitemodel.Item) bool {
		return strings.HasPrefix(i.Text, "The website's .user.ini files (in its document root or folders below it) set PHP settings, but the old server's LSPHP reads those files only when")
	}) {
		t.Fatalf("openlitespeed: %+v %+v", conv.PHPFolders, items)
	}
}

// The plan lists each folder's carried PHP settings after the site's, with
// the folder and the file each came from, and a locked one says so.
func TestMigrationMovedListsFolderPHP(t *testing.T) {
	conv := htaccess.SiteConversion{
		PHPSettings: []htaccess.PHPSetting{{File: ".user.ini", Line: 1, Name: "memory_limit", Value: "256M"}},
		PHPFolders: []htaccess.FolderPHP{{Path: "/sub/", Settings: []htaccess.PHPSetting{
			{File: "sub/.user.ini", Line: 1, Name: "memory_limit", Value: "512M"},
			{File: "/etc/apache2/sites-enabled/blog.conf", Line: 9, Name: "upload_max_filesize", Value: "32M", Admin: true},
		}}},
	}
	want := []MigrationFolder{
		{File: ".user.ini", Path: "memory_limit", Rule: "PHP setting 256M"},
		{File: "sub/.user.ini", Path: "memory_limit", Rule: "PHP setting 512M for the folder /sub/ and the folders below it"},
		{File: "/etc/apache2/sites-enabled/blog.conf", Path: "upload_max_filesize", Rule: "PHP setting 32M for the folder /sub/ and the folders below it" + lockedPHPText},
	}
	if got := migrationMoved(conv); !reflect.DeepEqual(got, want) {
		t.Fatalf("moved = %+v", got)
	}
}

// A move from a Debian server whose Apache read a folder's .htaccess as its
// AllowOverride lines say, as Apache 2.4.58 with mod_php 8.3 did on a
// running server: the virtual host's All under apache2.conf's None carries
// the folder's PHP line; a folder whose AllowOverride is None carries none
// and is a note, and its other rules, which Apache never read but the copy
// applies, are a warning; a folder whose AllowOverride lacks Options
// answered 500 ("php_value not allowed here"), which is a warning too.
func TestServerPlanReadsAllowOverride(t *testing.T) {
	s, f, m := serverMigrate(t)
	vhost := "<VirtualHost *:443>\n" +
		"    ServerName blog.example.test\n" +
		"    DocumentRoot /var/www/blog\n" +
		"    <Directory /var/www/blog>\n" +
		"        AllowOverride All\n" +
		"    </Directory>\n" +
		"    <Directory /var/www/blog/off>\n" +
		"        AllowOverride None\n" +
		"    </Directory>\n" +
		"    <Directory /var/www/blog/fi>\n" +
		"        AllowOverride FileInfo\n" +
		"    </Directory>\n" +
		"</VirtualHost>\n"
	apacheOnly(t, f, debianBlogConf, vhost)
	list := "Included configuration files:\n  (*) " + debianApacheConf + "\n    (8) /etc/apache2/mods-enabled/php8.3.load\n    (9) /etc/apache2/mods-enabled/php8.3.conf\n    (10) " + debianBlogConf + "\n"
	inc, err := sitesource.ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	command, _ := inc.FilesCommand()
	f.answers[sitesource.ApacheIncludesCommand] = list
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	f.answers[command] = "== " + debianApacheConf + "\n" + enc("<Directory />\n\tAllowOverride None\n\tRequire all denied\n</Directory>\n<Directory /var/www/>\n\tAllowOverride None\n</Directory>\nIncludeOptional mods-enabled/*.load\nIncludeOptional mods-enabled/*.conf\nIncludeOptional sites-enabled/*.conf\n") + "\n" +
		"== /etc/apache2/mods-enabled/php8.3.load\n" + enc("LoadModule php_module /usr/lib/apache2/modules/libphp8.3.so\n") + "\n" +
		"== /etc/apache2/mods-enabled/php8.3.conf\n" + enc("<FilesMatch \".+\\.ph(?:ar|p|tml)$\">\n    SetHandler application/x-httpd-php\n</FilesMatch>\n") + "\n" +
		"== " + debianBlogConf + "\n" + enc(vhost) + "\n"
	f.answers[sitesource.ApacheModulesCommand] = "Loaded Modules:\n core_module (static)\n so_module (static)\n mpm_prefork_module (shared)\n php_module (shared)\n"
	f.site = scannedSite(t, map[string]string{
		"sub/.htaccess": "php_value memory_limit 64M\n",
		"off/.htaccess": "php_value memory_limit 32M\nRequire all denied\n",
		"fi/.htaccess":  "php_value memory_limit 16M\n",
	})
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}, "test operator")
	if err != nil || plan.Tier != "native" || plan.Site == nil || plan.Site.Server != "apache" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	var folders []MigrationFolder
	for _, c := range plan.Converted {
		if strings.Contains(c.Rule, " for the folder ") {
			folders = append(folders, c)
		}
	}
	if want := []MigrationFolder{{File: "sub/.htaccess", Path: "memory_limit", Rule: "PHP setting 64M for the folder /sub/ and the folders below it"}}; !reflect.DeepEqual(folders, want) {
		t.Errorf("folder settings = %+v, want %+v", folders, want)
	}
	notes := notesText(plan.NotCarried)
	if !strings.Contains(notes, "php off/.htaccess line 1: The PHP settings in the .htaccess of the folder /off/ (off/.htaccess line 1) are not carried: the old server's Apache never read that file, because AllowOverride None ("+debianBlogConf+" line 8) holds for the folder, with no AllowOverrideList, so they did nothing there.") || strings.Contains(notes, "is not known") {
		t.Errorf("not carried:\n%s", notes)
	}
	warnings := strings.Join(plan.TierWarnings, "\n")
	for _, line := range []string{
		"fi/.htaccess line 1 (php_value memory_limit): the old server's Apache answered the folder /fi/ and those below it with 500 (php_value not allowed here): AllowOverride FileInfo (" + debianBlogConf + " line 11) holds there and does not allow php_value (it needs Options). Its PHP settings are not carried: check the folder on the copy before cutover.",
		"off/.htaccess (AllowOverride): the old server's Apache never read this file, because AllowOverride None (" + debianBlogConf + " line 8) holds for the folder, with no AllowOverrideList, so its rules did nothing there. The copy applies the rules Sifruno carries from it to the folder /off/ and those below it: check them before cutover, and if they are not wanted, delete the file on the old server before the move.",
	} {
		if !strings.Contains(warnings, line) {
			t.Errorf("warnings lack %q:\n%s", line, warnings)
		}
	}
	if strings.Count(warnings, "\n") != 1 {
		t.Errorf("warnings:\n%s", warnings)
	}
}
