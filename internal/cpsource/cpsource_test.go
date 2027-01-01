package cpsource

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// The shapes below follow the example responses on cPanel's API pages
// cited in cpsource.go; values are made up.

const listaccts = `{"data":{"acct":[
 {"user":"shopone","domain":"shop.example.test","diskused":"14M","disklimit":"unlimited","suspended":0,"ip":"192.168.0.128","partition":"home","plan":"default"},
 {"user":"staff","domain":"staff.example.test","diskused":"3M","disklimit":"500M","suspended":0},
 {"user":"old1","domain":"old.example.test","diskused":"1M","disklimit":"unlimited","suspended":1},
 {"user":"Bad-Name","domain":"bad.example.test","diskused":"1M","disklimit":"unlimited","suspended":0}
]},"metadata":{"command":"listaccts","reason":"OK","result":1,"version":1}}`

func TestParseAccounts(t *testing.T) {
	items, err := ParseAccounts([]byte(listaccts))
	if err != nil || len(items) != 4 {
		t.Fatalf("parse: %v %v", items, err)
	}
	if items[0] != (Account{User: "shopone", Domain: "shop.example.test", DiskUsedMiB: 14}) {
		t.Errorf("first: %+v", items[0])
	}
	if items[1].DiskLimitMiB != 500 || items[1].Problem != "" {
		t.Errorf("limit: %+v", items[1])
	}
	if !items[2].Suspended || items[2].Problem == "" {
		t.Errorf("a suspended account must not be movable: %+v", items[2])
	}
	if items[3].Problem == "" {
		t.Errorf("a name the broker refuses must not be movable: %+v", items[3])
	}
	for _, bad := range []string{``, `{`, `{"data":{"acct":[{"user":"a","domain":"b","diskused":"lots"}]}}`} {
		if items, err := ParseAccounts([]byte(bad)); err == nil && (len(items) == 0 || items[0].Problem == "") {
			t.Errorf("%q: read as a movable account", bad)
		}
	}
}

func TestCommandsTakeOnlyPlainNames(t *testing.T) {
	for _, user := range []string{"", "a", "root;id", "a b", "UPPER", "a$(id)", "-l"} {
		if _, err := DatabasesCommand(user); err == nil {
			t.Errorf("%q accepted", user)
		}
		if _, err := CrontabCommand(user); err == nil {
			t.Errorf("%q accepted", user)
		}
	}
	for _, domain := range []string{"example", "a..b", "x.test;id", "-x.test", "X.test"} {
		if _, err := DomainUserDataCommand(domain); err == nil {
			t.Errorf("%q accepted", domain)
		}
		if _, err := ZoneCommand(domain); err == nil {
			t.Errorf("%q accepted", domain)
		}
	}
	for _, db := range []string{"", "a-b", "a b", "a`b", strings.Repeat("d", 65)} {
		if _, err := DumpCommand(db); err == nil {
			t.Errorf("%q accepted", db)
		}
	}
	if _, err := RemoveKeyCommand("../x"); err == nil {
		t.Error("a bad migration id accepted")
	}
	got, err := DatabasesCommand("shopone")
	if err != nil || got != "/usr/local/cpanel/bin/uapi --output=json --user=shopone Mysql list_databases" {
		t.Errorf("command: %q %v", got, err)
	}
	remove, _ := RemoveKeyCommand(strings.Repeat("a", 32))
	if remove != `/usr/bin/sed -i -e '/^restrict ssh-ed25519 [A-Za-z0-9+\/=]* sifruno-migration-`+strings.Repeat("a", 32)+`$/d' /root/.ssh/authorized_keys` {
		t.Errorf("remove: %q", remove)
	}
}

// TestParseClientAddress: the source's SSH_CONNECTION gives the address it
// sees this server come from, as one plain address, or nothing.
func TestParseClientAddress(t *testing.T) {
	if ClientAddressCommand() != `printf '%s\n' "$SSH_CONNECTION"` {
		t.Fatalf("command %q", ClientAddressCommand())
	}
	for out, want := range map[string]string{
		"203.0.113.5 51234 198.51.100.7 22\n":    "203.0.113.5",
		"2001:db8::5 51234 2001:db8::7 22\n":     "2001:db8::5",
		"2001:0db8::0005 51234 2001:db8::7 22\n": "2001:db8::5",
	} {
		if got, err := ParseClientAddress([]byte(out)); err != nil || got != want {
			t.Errorf("%q: %q %v", out, got, err)
		}
	}
	for _, bad := range []string{
		"", "\n", "203.0.113.5 51234 198.51.100.7 22", "203.0.113.5 51234 198.51.100.7 22\n\n",
		"203.0.113.5 51234 198.51.100.7\n", "203.0.113.5 51234 198.51.100.7 22 x\n", "203.0.113.5  51234 198.51.100.7 22\n",
		"203.0.113.0/24 51234 198.51.100.7 22\n", "source 51234 198.51.100.7 22\n", "::ffff:203.0.113.5 51234 198.51.100.7 22\n",
		"fe80::5%eth0 51234 fe80::7%eth0 22\n", "203.0.113.5 0 198.51.100.7 22\n", "203.0.113.5 051234 198.51.100.7 22\n",
		"203.0.113.5 51234 198.51.100.7 65536\n", "203.0.113.5\t51234 198.51.100.7 22\n",
	} {
		if got, err := ParseClientAddress([]byte(bad)); err == nil {
			t.Errorf("%q read as %q", bad, got)
		}
	}
}

func TestParseSite(t *testing.T) {
	out := `{"data":{"userdata":{"documentroot":"/home/shopone/public_html","servername":"shop.example.test","serveralias":"www.shop.example.test parked.example.test","user":"shopone","homedir":"/home/shopone","ip":"10.0.0.1","port":80}},"metadata":{"command":"domainuserdata","result":1}}`
	site, err := ParseSite([]byte(out), "shopone", "shop.example.test")
	if err != nil || site.HomeDir != "/home/shopone" || !site.WWW || !reflect.DeepEqual(site.Aliases, []string{"parked.example.test"}) {
		t.Fatalf("site: %+v %v", site, err)
	}
	other := strings.Replace(out, `"documentroot":"/home/shopone/public_html"`, `"documentroot":"/home/shopone/sub"`, 1)
	if _, err := ParseSite([]byte(other), "shopone", "shop.example.test"); !errors.Is(err, ErrNotPublicHTML) {
		t.Errorf("a site outside public_html: %v", err)
	}
	for _, bad := range []string{
		strings.Replace(out, `"user":"shopone"`, `"user":"staff"`, 1),
		strings.Replace(out, `"homedir":"/home/shopone"`, `"homedir":"/home/../shopone"`, 1),
	} {
		if _, err := ParseSite([]byte(bad), "shopone", "shop.example.test"); err == nil {
			t.Errorf("accepted: %s", bad)
		}
	}
}

func TestParseVhostPHPAndMap(t *testing.T) {
	out := `{"data":{"versions":[{"account":"shopone","documentroot":"/home/shopone/public_html","homedir":"/home/shopone","main_domain":1,"php_fpm":0,"version":"ea-php81","vhost":"shop.example.test"}]},"metadata":{"command":"php_get_vhost_versions","result":1}}`
	v, err := ParseVhostPHP([]byte(out), "shopone", "shop.example.test")
	if err != nil || v != "ea-php81" {
		t.Fatalf("version: %q %v", v, err)
	}
	if _, err := ParseVhostPHP([]byte(out), "staff", "shop.example.test"); err == nil {
		t.Error("another account's vhost read as this site's")
	}
	for source, want := range map[string]struct {
		v     string
		exact bool
	}{"PHP 7.4": {"7.4", true}, "PHP 5.6": {"7.4", false}, "PHP 8": {"8.3", false}, "ea-php81": {"8.1", true}, "ea-php84": {"8.4", true}, "alt-php82": {"8.2", true}, "ea-php74": {"7.4", true}, "ea-php80": {"8.0", true}, "alt-php74": {"7.4", true}, "ea-php73": {"7.4", false}, "ea-php56": {"7.4", false}, "ea-php85": {"8.4", false}, "inherit": {"8.3", false}, "": {"8.3", false}, "ea-php8": {"8.3", false}, "ea-php7x": {"8.3", false}} {
		if v, exact := PHPVersion(source); v != want.v || exact != want.exact {
			t.Errorf("%q: %s %v", source, v, exact)
		}
	}
}

func TestAccountsGetTheirMainDomainsPHP(t *testing.T) {
	out := `{"data":{"versions":[{"account":"shopone","vhost":"shop.example.test","version":"ea-php74"},{"account":"shopone","vhost":"addon.example.test","version":"ea-php83"},{"account":"other","vhost":"blog.example.test","version":"ea-php81\u0007"}]},"metadata":{"command":"php_get_vhost_versions","result":1}}`
	in := []Account{{User: "shopone", Domain: "shop.example.test"}, {User: "other", Domain: "blog.example.test"}, {User: "staff", Domain: "staff.example.test"}}
	got, err := WithPHP([]byte(out), in)
	if err != nil || got[0].PHPSource != "ea-php74" || got[1].PHPSource != "ea-php81" || got[2].PHPSource != "" || in[0].PHPSource != "" {
		t.Fatalf("%+v %v", got, err)
	}
	if same, err := WithPHP([]byte("not json"), in); err == nil || len(same) != 3 || same[0].PHPSource != "" {
		t.Fatalf("%+v %v", same, err)
	}
	for v, want := range map[string]string{"7.4": "7.4 true", "7.0": "7.4 false", "8.4": "8.4 true", "8.5": "8.4 false", "9.1": "8.4 false"} {
		got, exact := OnList(v)
		if got+" "+map[bool]string{true: "true", false: "false"}[exact] != want {
			t.Errorf("%s: %s %v", v, got, exact)
		}
	}
}

func TestParseDatabasesAndUsers(t *testing.T) {
	dbs := `{"apiversion":3,"func":"list_databases","module":"Mysql","result":{"data":[{"database":"shopone_wp","disk_usage":673,"users":["shopone_wpuser"]}],"errors":null,"messages":null,"metadata":{"transformed":1},"status":1,"warnings":null}}`
	items, left, err := ParseDatabases([]byte(dbs), "shopone")
	if err != nil || len(left) != 0 || !reflect.DeepEqual(items, []Database{{Name: "shopone_wp", Users: []string{"shopone_wpuser"}}}) {
		t.Fatalf("databases: %+v %+v %v", items, left, err)
	}
	if _, _, err := ParseDatabases([]byte(strings.Replace(dbs, `"status":1`, `"status":0`, 1)), "shopone"); err == nil {
		t.Error("a failed call read as an answer")
	}
	users := `{"apiversion":3,"func":"list_users","module":"Mysql","result":{"data":[{"databases":["shopone_wp"],"shortuser":"wpuser","user":"shopone_wpuser"}],"errors":null,"status":1}}`
	names, leftUsers, err := ParseDatabaseUsers([]byte(users), "shopone")
	if err != nil || len(leftUsers) != 0 || !reflect.DeepEqual(names, []string{"shopone_wpuser"}) {
		t.Fatalf("users: %v %+v %v", names, leftUsers, err)
	}
}

// A database or user whose name Sifruno cannot hold stays on the old
// server and is listed; the rest of the account still moves. The first case
// is a real one: cPanel's "Restore a MySQL Database" given a whole backup
// file made a database named after the file.
func TestParseDatabasesLeavesOutNamesItCannotHold(t *testing.T) {
	dbs := `{"result":{"data":[` +
		`{"database":"shopone_wp","users":["shopone_wpuser","shopone_bad-user"]},` +
		`{"database":"shopone_backup-5.26.2024_17-48-04_other1.tar","users":["shopone_wpuser"]},` +
		`{"database":"wordpress","users":["shopone_bad-user"]}` +
		`],"status":1}}`
	items, left, err := ParseDatabases([]byte(dbs), "shopone")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(items, []Database{{Name: "shopone_wp", Users: []string{"shopone_wpuser"}}}) {
		t.Errorf("databases: %+v", items)
	}
	want := []LeftOut{
		{User: true, Name: "shopone_bad-user"},
		{Name: "shopone_backup-5.26.2024_17-48-04_other1.tar"},
		{Name: "wordpress", Unprefixed: true},
	}
	if !reflect.DeepEqual(left, want) {
		t.Fatalf("left out: %+v", left)
	}
	for _, c := range []struct {
		l    LeftOut
		want []string
	}{
		{left[1], []string{`The database "shopone_backup-5.26.2024_17-48-04_other1.tar" stays on the old server and is not copied: its name holds characters other than letters, digits and _`, "The rest of the website moves without it.", "export it there (phpMyAdmin, Export) and import it into a new database on the website's Databases page."}},
		{left[2], []string{`The database "wordpress" stays on the old server`, "does not start with the account's name and _ (shopone_), as every database name here does", "rename it on the old server to start with shopone_ and move the website again, or export it there"}},
		{left[0], []string{`The database user "shopone_bad-user" is not copied, nor its grants: its name holds characters other than letters, digits and _, or is longer than 47 characters`, "make a database user on the website's Databases page"}},
		{LeftOut{User: true, Name: "wpuser", Unprefixed: true}, []string{"as every database user name here does"}},
	} {
		text := c.l.Text("shopone")
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Errorf("%+v: %q lacks %q", c.l, text, w)
			}
		}
	}
	users := `{"result":{"data":[{"user":"shopone_wpuser"},{"user":"shopone_bad-user"},{"user":"other_ro"},{"user":"shopone_` + strings.Repeat("x", 41) + `"}],"status":1}}`
	names, leftUsers, err := ParseDatabaseUsers([]byte(users), "shopone")
	if err != nil || !reflect.DeepEqual(names, []string{"shopone_wpuser"}) {
		t.Fatalf("users: %v %v", names, err)
	}
	if !reflect.DeepEqual(leftUsers, []LeftOut{{User: true, Name: "shopone_bad-user"}, {User: true, Name: "other_ro", Unprefixed: true}, {User: true, Name: "shopone_" + strings.Repeat("x", 41)}}) {
		t.Errorf("users left out: %+v", leftUsers)
	}
	// A name with a control character is shown without it.
	if _, left, _ := ParseDatabases([]byte(`{"result":{"data":[{"database":"shopone_a\u0007b","users":[]}],"status":1}}`), "shopone"); len(left) != 1 || left[0].Name != "shopone_ab" {
		t.Errorf("control character: %+v", left)
	}
}

func TestParseUsers(t *testing.T) {
	hash := "*" + strings.Repeat("A1", 20)
	sql, err := UsersSQL([]string{"shopone_wpuser", "shopone_ro"})
	if err != nil || !strings.Contains(sql, "SHOW CREATE USER 'shopone_wpuser'@'localhost'") || !strings.Contains(sql, "FROM mysql.db WHERE Host='localhost'") {
		t.Fatalf("sql: %s %v", sql, err)
	}
	if _, err := UsersSQL([]string{"x'; DROP"}); err == nil {
		t.Error("a name with a quote accepted")
	}
	all := strings.TrimSuffix(strings.Repeat("Y\t", 18), "\t")
	some := "Y\tN\tN\tN\tN\tN\tN\tN\tN\tN\tN\tN\tN\tN\tN\tN\tN\tN"
	out := "sifruno-user\tshopone_wpuser\n" +
		"CREATE USER `shopone_wpuser`@`localhost` IDENTIFIED BY PASSWORD '" + hash + "'\n" +
		"sifruno-user\tshopone_ro\n" +
		"CREATE USER `shopone_ro`@`localhost` IDENTIFIED VIA ed25519 USING 'xyz'\n" +
		"sifruno-grant\tshopone_wpuser\tshopone\\_wp\t" + all + "\n" +
		"sifruno-grant\tshopone_ro\tshopone\\_wp\t" + some + "\n" +
		"sifruno-grant\tshopone_ro\tshopone\\_%\t" + some + "\n"
	items, skipped, err := ParseUsers([]byte(out), []string{"shopone_wpuser", "shopone_ro"}, []string{"shopone_wp"})
	if err != nil {
		t.Fatal(err)
	}
	if items[0].Hash != hash || items[0].Problem != "" || !reflect.DeepEqual(items[0].Grants, []Grant{{Database: "shopone_wp", Privileges: []string{"ALL PRIVILEGES"}}}) {
		t.Errorf("wpuser: %+v", items[0])
	}
	if items[1].Hash != "" || items[1].Problem == "" || !reflect.DeepEqual(items[1].Grants, []Grant{{Database: "shopone_wp", Privileges: []string{"SELECT"}}}) {
		t.Errorf("ro: %+v", items[1])
	}
	if len(skipped) != 1 {
		t.Errorf("the pattern grant must be left out and listed: %v", skipped)
	}
	mysql := "sifruno-user\tshopone_wpuser\nCREATE USER `shopone_wpuser`@`localhost` IDENTIFIED WITH 'mysql_native_password' AS '" + hash + "' REQUIRE NONE\n"
	if items, _, err := ParseUsers([]byte(mysql), []string{"shopone_wpuser"}, nil); err != nil || items[0].Hash != hash {
		t.Errorf("MySQL's form: %+v %v", items, err)
	}
	if _, _, err := ParseUsers([]byte("sifruno-user\tsomeone_else\n"), []string{"shopone_wpuser"}, nil); err == nil {
		t.Error("an answer about another user was read")
	}
}

func TestCounts(t *testing.T) {
	tables, err := ParseTables([]byte("wp_options\nwp_posts\n"))
	if err != nil || len(tables) != 2 {
		t.Fatal(tables, err)
	}
	for _, bad := range []string{"bad\x01name\n", "it's\n", "back\\slash\n"} {
		if _, err := ParseTables([]byte(bad)); err == nil {
			t.Errorf("%q was read as a table name", bad)
		}
	}
	sql, err := CountsSQL("shopone_wp", []string{"wp_options", "we`ird"})
	if err != nil || !strings.Contains(sql, "FROM `shopone_wp`.`we``ird`") {
		t.Errorf("sql: %s %v", sql, err)
	}
	counts, err := ParseCounts([]byte("wp_options\t120\nwp_posts\t3\n"), tables)
	if err != nil || counts["wp_options"] != 120 || counts["wp_posts"] != 3 {
		t.Errorf("counts: %v %v", counts, err)
	}
	if _, err := ParseCounts([]byte("wp_options\t120\n"), tables); err == nil {
		t.Error("a missing table was read as counted")
	}
}

func TestParseCrontab(t *testing.T) {
	out := "# comment\nMAILTO=\"me@example.test\"\n*/15  *  * * *   /usr/local/bin/php /home/shopone/public_html/wp-cron.php >/dev/null 2>&1\n@daily /home/shopone/bin/report\n@reboot /home/shopone/bin/start\n0 3 * * *\n"
	jobs, skipped, err := ParseCrontab([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	want := []CronLine{
		{Schedule: "*/15 * * * *", Command: "/usr/local/bin/php /home/shopone/public_html/wp-cron.php >/dev/null 2>&1"},
		{Schedule: "0 0 * * *", Command: "/home/shopone/bin/report"},
	}
	if !reflect.DeepEqual(jobs, want) || len(skipped) != 3 {
		t.Errorf("jobs %+v skipped %v", jobs, skipped)
	}
	for _, s := range skipped {
		if strings.Contains(s, "/home/shopone") || strings.Contains(s, "me@example") {
			t.Errorf("a skipped line quotes what the crontab held: %q", s)
		}
	}
	// A no-break space or a Unicode space would split differently from
	// cron: the line is refused, not realigned.
	for _, odd := range []string{"*/5\u00a0* * * * php job.php\n", "0 3 * * *\u2003/bin/true\n", "0 3 * * * echo\u00a0x\n"} {
		jobs, skipped, err := ParseCrontab([]byte(odd))
		if err != nil || len(jobs) != 0 || len(skipped) != 1 {
			t.Errorf("%q: jobs %+v skipped %v %v", odd, jobs, skipped, err)
		}
	}
}

func TestInstallKeyCommand(t *testing.T) {
	id := strings.Repeat("b", 32)
	got := InstallKeyCommand("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample", id)
	// printf starts the line on a new line of its own, so a file whose
	// last line has no new line keeps that line whole.
	want := `mkdir -p /root/.ssh && chmod 700 /root/.ssh && printf '\n%s\n' 'restrict ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample sifruno-migration-` + id + `' >> /root/.ssh/authorized_keys && chmod 600 /root/.ssh/authorized_keys`
	if got != want {
		t.Errorf("got %q", got)
	}
}

// fetch_vhost_ssl_components, filtered to one virtual host: the shape of
// the example on its page, with made-up PEM text.
const vhostSSL = `{"data":{"components":[
 {"servername":"shop.example.test","certificate":"-----BEGIN CERTIFICATE-----\nTEVBRg==\n-----END CERTIFICATE-----\n","certificate_id":"shop_example_test_1","key":"-----BEGIN RSA PRIVATE KEY-----\nS0VZ\n-----END RSA PRIVATE KEY-----\n","key_id":"k1","cabundle":"-----BEGIN CERTIFICATE-----\nQ0E=\n-----END CERTIFICATE-----\n","cabundle_id":"c1"}
]},"metadata":{"command":"fetch_vhost_ssl_components","reason":"OK","result":1,"version":1}}`

// TestVhostSSL: the certificate the old site's virtual host serves, read
// with the filter that keeps every other site's key out of the answer.
func TestVhostSSL(t *testing.T) {
	got, err := VhostSSLCommand("shop.example.test")
	want := "/usr/local/cpanel/bin/whmapi1 --output=json fetch_vhost_ssl_components api.filter.enable=1 api.filter.a.field=servername api.filter.a.arg0=shop.example.test api.filter.a.type=eq"
	if err != nil || got != want {
		t.Fatalf("command: %q %v", got, err)
	}
	for _, domain := range []string{"example", "x.test;id", "X.test", "-x.test", "a b.test"} {
		if _, err := VhostSSLCommand(domain); err == nil {
			t.Errorf("%q accepted", domain)
		}
	}
	ssl, err := ParseVhostSSL([]byte(vhostSSL), "shop.example.test")
	if err != nil || !strings.Contains(ssl.Certificate, "TEVBRg==") || !strings.Contains(ssl.Key, "S0VZ") || !strings.Contains(ssl.CABundle, "Q0E=") {
		t.Fatalf("parse: %+v %v", ssl, err)
	}
	// A virtual host without a bundle (cabundle null) has none.
	noBundle := strings.Replace(vhostSSL, `"cabundle":"-----BEGIN CERTIFICATE-----\nQ0E=\n-----END CERTIFICATE-----\n"`, `"cabundle":null`, 1)
	if ssl, err = ParseVhostSSL([]byte(noBundle), "shop.example.test"); err != nil || ssl.CABundle != "" || ssl.Certificate == "" {
		t.Fatalf("no bundle: %+v %v", ssl, err)
	}
	// Another site's components are never taken for this one, and a site
	// the answer leaves out has no certificate.
	for _, empty := range []string{
		`{"data":{"components":[]},"metadata":{"result":1}}`,
		strings.Replace(vhostSSL, `"servername":"shop.example.test"`, `"servername":"other.example.test"`, 1),
		strings.Replace(vhostSSL, `"servername":"shop.example.test"`, `"servername":"www.shop.example.test"`, 1),
		strings.Replace(vhostSSL, `"certificate":"-----BEGIN CERTIFICATE-----\nTEVBRg==\n-----END CERTIFICATE-----\n"`, `"certificate":""`, 1),
		strings.Replace(vhostSSL, `"key":"-----BEGIN RSA PRIVATE KEY-----\nS0VZ\n-----END RSA PRIVATE KEY-----\n"`, `"key":null`, 1),
	} {
		if _, err := ParseVhostSSL([]byte(empty), "shop.example.test"); !errors.Is(err, ErrNoCertificate) {
			t.Errorf("%.120s: %v", empty, err)
		}
	}
	// Two answers for one virtual host, a part past 64 KiB, or no JSON:
	// not read.
	twice := strings.Replace(vhostSSL, "}\n]}", "},{\"servername\":\"shop.example.test\",\"certificate\":\"x\",\"key\":\"y\"}\n]}", 1)
	big := strings.Replace(vhostSSL, "TEVBRg==", strings.Repeat("A", 64<<10), 1)
	for _, bad := range []string{``, `{`, `whmapi1: refused to run`, twice, big} {
		if _, err := ParseVhostSSL([]byte(bad), "shop.example.test"); !errors.Is(err, ErrOutput) {
			t.Errorf("%.80q: %v", bad, err)
		}
	}
}
