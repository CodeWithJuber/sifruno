package cyberbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/sitemodel"
	"sifruno/internal/sitesource"
)

// wpProtected is vhost.conf after CyberPanel's "password protection" of a
// WordPress site (doc.go, [vhost]).
const wpProtected = `docRoot $VH_ROOT/public_html
### PASSWORD PROTECTION CONF STARTS /home/example.com/public_html
realm example.com {
  userDB  {
    location /home/example.com/.htpasswd
  }
}
context / {
  location /home/example.com/public_html
  realm example.com
}
### PASSWORD PROTECTION CONF ENDS /home/example.com/public_html
`

// defaultConfs holds the access lines CyberPanel itself writes: they must
// not stop a move.
const defaultConfs = `context /.well-known/acme-challenge {
  allowBrowse 1
}
<Directory /home/example.com/public_html/>
  AllowOverride all
  Require all granted
</Directory>
# BEGIN CyberPanel sensitive-file denials
<FilesMatch "(^|/)(\.env|\.htpasswd)">
  Require all denied
</FilesMatch>
<DirectoryMatch "/\.git">
  Require all denied
</DirectoryMatch>
`

func refused(t *testing.T, err error, want string) {
	t.Helper()
	var r *Refusal
	if !errors.As(err, &r) || !strings.Contains(r.Text, want) || len(r.Text) > 400 {
		t.Errorf("err %v, want a refusal naming %q", err, want)
	}
}

func TestProtectedSiteIsRefused(t *testing.T) {
	for name, conf := range map[string][2]string{
		"realm":   {"vhost.conf", wpProtected},
		"deny":    {"vhost.conf", "accessControl  {\n  deny *\n}\n"},
		"folder":  {"vhost.conf", "context /private {\n  allowBrowse 0\n}\n"},
		"apache":  {"apache.conf", "AuthType Basic\nRequire valid-user\n"},
		"address": {"apache.conf", "Require ip 10.0.0.1\n"},
		"denied":  {"apache.conf", "<Location />\n  Require all denied\n</Location>\n"},
		// A child domain that serves the website's own folder, and one
		// meta.xml does not list.
		"inside":   {"shop.example.com.vhost.conf", wpProtected},
		"unlisted": {"staging.example.com.vhost.conf", wpProtected},
	} {
		change := []member{file(conf[0], conf[1])}
		if name == "inside" {
			change = append(change, file("meta.xml", metaXML("<path>/home/example.com/shop.example.com</path>", "<path>/home/example.com/public_html/shop</path>")))
		}
		t.Run(name, func(t *testing.T) {
			_, _, err := read(t, backup(t, change...))
			refused(t, err, "password protection")
		})
	}
	a, _, err := read(t, backup(t, file("vhost.conf", defaultConfs), file("apache.conf", defaultConfs)))
	if err != nil {
		t.Fatal(err)
	}
	// A child domain's folder outside the document root is not served here.
	a, _, err = read(t, backup(t, file("shop.example.com.vhost.conf", wpProtected)))
	if err != nil || !strings.Contains(notes(a), "child domain shop.example.com has password protection") {
		t.Fatal(err)
	}
}

func TestAliasesMadeAsChildDomains(t *testing.T) {
	a, _, err := read(t, backup(t, file("meta.xml", metaXML("<ChildDomains>", `<ChildDomains>
<domain><domain>second.org</domain><path>/home/example.com/public_html/</path></domain>
<domain><domain>mail.example.com</domain><path>/home/example.com/mail.example.com</path></domain>`))))
	if err != nil {
		t.Fatal(err)
	}
	all := notes(a)
	if !slices.Equal(a.Site.Aliases, []string{"other.net", "second.org"}) || strings.Contains(all, "child domain second.org") || strings.Contains(all, "child domain mail.") || !strings.Contains(all, "mail.example.com for email") {
		t.Fatalf("%v\n%s", a.Site.Aliases, all)
	}
}

func TestUnownedDumpMissing(t *testing.T) {
	for _, m := range []member{{name: "x7Kd92LmQpRt4a.sql"}, file("x7Kd92LmQpRt4a.sql", "")} {
		a, _, err := read(t, backup(t, m))
		if err != nil {
			t.Fatal(err)
		}
		if all := notes(a); !strings.Contains(all, "holds no dump of it") || strings.Contains(all, "import its dump") {
			t.Fatal(all)
		}
	}
}

func TestAccountNameThatCannotBeUsed(t *testing.T) {
	names := Names{Valid: func(n string) bool { return n != "news" }, Taken: func(n string) bool { return n == "shop" }}
	for _, c := range []struct{ domain, db, account, note string }{
		{"newspaper.com", "news_wp", "examp4821", ""},
		{"shop-one.com", "shop_wp", "examp4821", "An account named shop is on this server already"},
	} {
		meta := metaXML("<masterDomain>example.com</masterDomain>", "<masterDomain>"+c.domain+"</masterDomain>", "<dbName>exam_wp</dbName>", "<dbName>"+c.db+"</dbName>")
		a, err := Open(context.Background(), bytes.NewReader(backup(t, file("meta.xml", meta), file(c.db+".sql", "x"))), cpmove.DefaultLimits(), mapSink{}, names)
		if err != nil {
			t.Fatal(c.domain, err)
		}
		if a.Site.Account != c.account || !strings.Contains(notes(a), c.note) {
			t.Error(c.domain, a.Site.Account, notes(a))
		}
	}
}

func TestCompressedDumpNamesTheFileCyberPanelReads(t *testing.T) {
	_, _, err := read(t, backup(t, file("exam_wp.sql.gz", "x")))
	refused(t, err, "/usr/local/CyberCP/plogical/backup_config.json")
}

func TestMixedCaseDomain(t *testing.T) {
	cert, key := certificate(t)
	meta := metaXML("<masterDomain>example.com</masterDomain>", "<masterDomain>Example.com</masterDomain>",
		"<externalApp>examp4821</externalApp>", "<externalApp>Examp4821</externalApp>",
		"<path>/home/example.com/shop.example.com</path>", "<path>/home/Example.com/shop.example.com</path>",
		"<dbName>exam_wp</dbName>", "<dbName>Exam_wp</dbName>")
	a, _, err := read(t, backup(t, file("meta.xml", meta), file("Exam_wp.sql", "x"), file("Example.com.fullchain.pem", cert), file("Example.com.privkey.pem", key)))
	if err != nil {
		t.Fatal(err)
	}
	if s := a.Site; s.Domain != "example.com" || s.Home != "/home/Example.com" || s.Account != "examp4821" || s.Certificate == nil || !strings.Contains(notes(a), "in shop.example.com.") {
		t.Fatalf("%+v\n%s", s, notes(a))
	}
}

func TestHardLinks(t *testing.T) {
	second := func(name string) member { return member{name: name, kind: tar.TypeLink, link: "./public_html/logs/x"} }
	a, _, err := read(t, backup(t, second("public_html/public_html/copy.php")))
	if err != nil || !strings.Contains(notes(a), "public_html/copy.php") || strings.Contains(notes(a), "the file itself was") {
		t.Fatal(err, notes(a))
	}
	_, _, err = read(t, backup(t, second("public_html/private/.htaccess")))
	refused(t, err, "private/.htaccess")
}

func TestPublicHTMLThatIsALink(t *testing.T) {
	data := targz(t, dir("."), dir("public_html"), dir("public_html/web"), file("public_html/web/index.php", "x"),
		link("public_html/public_html", "web"), file("meta.xml", metaXML()))
	_, _, err := read(t, data)
	refused(t, err, "is a link")
}

func TestBigHtaccessIsNamed(t *testing.T) {
	a, _, err := read(t, backup(t, file("public_html/public_html/.htaccess", strings.Repeat("# x\n", 1<<19))))
	if err != nil || !strings.Contains(notes(a), "PHP settings were not read") {
		t.Fatal(err, notes(a))
	}
}

// wpConfig is a WordPress site's wp-config.php naming a database a
// one-click installer made.
func wpConfig(name, user, host string) string {
	return "<?php\ndefine( 'DB_NAME', '" + name + "' );\ndefine( 'DB_USER', '" + user + "' );\ndefine( 'DB_PASSWORD', '" + secret + "' );\ndefine( 'DB_HOST', '" + host + "' );\n$table_prefix = 'wp_';\n"
}

func TestWordPressDatabaseIsRenamed(t *testing.T) {
	const random = "x7Kd92LmQpRt4a"
	a, sink, err := read(t, backup(t, file("public_html/public_html/wp-config.php", wpConfig(random, random, "localhost"))))
	if err != nil {
		t.Fatal(err)
	}
	want := sitemodel.Database{Name: "exam_" + random, SourceName: random, Dump: "mysql/" + random + ".sql"}
	if len(a.Site.Databases) != 2 || a.Site.Databases[0] != want || sink[want.Dump] == "" {
		t.Fatalf("%+v", a.Site.Databases)
	}
	i := slices.IndexFunc(a.Users, func(u cpsource.DatabaseUser) bool { return u.Name == "exam_"+random })
	if i < 0 || a.Users[i].Hash != (sitesource.WPConfig{Password: secret}).NativeHash() || len(a.Users[i].Grants) != 1 || a.Users[i].Grants[0].Database != want.Name {
		t.Fatalf("%+v", a.Users)
	}
	all := notes(a)
	if !strings.Contains(all, "becomes exam_"+random) || strings.Contains(all, random+" is not named") || strings.Contains(fmt.Sprintf("%+v %+v", a.Site, a.Users), secret) {
		t.Fatal(all)
	}
}

func TestWordPressDatabaseThatStays(t *testing.T) {
	const random = "x7Kd92LmQpRt4a"
	for name, c := range map[string]struct{ config, note string }{
		"not plain":  {"<?php define('DB_NAME', getenv('DB'));", "not name the database in plain text"},
		"other host": {wpConfig(random, random, "db.example.net"), "on another server"},
		"long user":  {wpConfig(random, strings.Repeat("u", 45), "localhost"), "too long"},
		"taken user": {wpConfig(random, "exam_wp", "localhost"), ""},
		// wp-config.php is the tenant's: a database meta.xml does not list
		// is never taken on its word.
		"another site's": {wpConfig("other_secretdb", random, "localhost"), ""},
	} {
		a, _, err := read(t, backup(t, file("public_html/public_html/wp-config.php", c.config)))
		if err != nil {
			t.Fatal(name, err)
		}
		// "exam_wp" keeps its own name as a user, so it is in the backup already.
		if name == "taken user" {
			c.note = "in the backup already"
		}
		if len(a.Site.Databases) != 1 || a.Site.Databases[0].Name != "exam_wp" || !strings.Contains(notes(a), c.note) || !strings.Contains(notes(a), random+" is not named") {
			t.Error(name, a.Site.Databases, notes(a))
		}
	}
}
