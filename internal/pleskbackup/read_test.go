package pleskbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/cyberbackup"
	"sifruno/internal/sitemodel"
)

// The archives here are built from the layout doc.go describes. None was
// made by Plesk.

type member struct {
	name, body, link, group string
	kind                    byte
}

func dir(name string) member          { return member{name: name, kind: tar.TypeDir} }
func file(name, body string) member   { return member{name: name, body: body, kind: tar.TypeReg} }
func link(name, target string) member { return member{name: name, link: target, kind: tar.TypeSymlink} }

func tarOf(t testing.TB, m ...member) string {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for _, e := range m {
		h := &tar.Header{Name: e.name, Typeflag: e.kind, Linkname: e.link, Mode: 0644, Size: int64(len(e.body)), Gname: e.group, ModTime: time.Unix(1700000000, 0)}
		if e.kind == tar.TypeDir {
			h.Mode, h.Name = 0755, e.name+"/"
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// tzst is an archive inside the backup.
func tzst(t testing.TB, m ...member) string {
	t.Helper()
	w, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(w.EncodeAll([]byte(tarOf(t, m...)), nil))
}

// mapSink keeps what was made, by name: "d", "f:body" or "l:target".
type mapSink map[string]string

func (s mapSink) Dir(name string, _ fs.FileMode) error { s[name] = "d"; return nil }
func (s mapSink) File(name string, _ fs.FileMode, r io.Reader) error {
	data, err := io.ReadAll(r)
	s[name] = "f:" + string(data)
	return err
}
func (s mapSink) Symlink(name, target string) error { s[name] = "l:" + target; return nil }
func (s mapSink) Group(name, group string) error    { s["group "+name] = group; return nil }

// secret stands for what must reach nothing.
const secret = "do-not-show-this"

func certificate(t testing.TB) (cert, key string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "example.com"}, DNSNames: []string{"example.com"}, NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw}))
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func webSetting(name, value string) string {
	return `<setting><name>` + name + `</name><value encoding="base64">` + b64(value) + `</value></setting>`
}

func task(attrs, command string) string {
	return `<scheduled-task sys-user-login="exampleftp" is-active="true" type="exec" minute="*/5" hour="*" day-of-month="*" month="*" day-of-week="*" ` + attrs + ` command="` + command + `" arguments=""/>`
}

const stamp = "2612291730"

// info is backup_info_*.xml as the schemas lay it out; change is pairs of
// a text in it and what takes its place.
func info(t testing.TB, change ...string) string {
	t.Helper()
	text := `<?xml version="1.0" encoding="UTF-8"?>
<migration-dump xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" agent-name="Plesk.PHP" dump-version="18.0.70" content-included="true" dump-format="panel" encryption-type="panel-key">
 <dump-info><description/><os-description type="unix" apache-uid="48"/><cp-description><directories vhosts="/var/www/vhosts" product_root="/usr/local/psa"/></cp-description></dump-info>
 <domain name="example.com" www="true" guid="1" id="7">
  <preferences>
   <domain-alias name="other.net" web="true" mail="true" dns="true"><status><enabled/></status></domain-alias>
   <domain-alias name="bücher.example" web="true" seo-redirect="true"><status><enabled/></status></domain-alias>
   <domain-alias name="off.net" web="true"><status><disabled-by name="admin"/></status></domain-alias>
  </preferences>
  <properties><status><enabled/></status><dns-zone/></properties>
  <mailsystem><mailusers><mailuser name="a"><properties><password type="sym">` + secret + `</password></properties></mailuser></mailusers></mailsystem>
  <databases>
   <database name="wp_x7k" type="mysql"><content><cid type="sqldump" path="databases/wp_x7k"><content-file>backup_sqldump_` + stamp + `.tzst</content-file></cid></content><dbuser name="wpuser"><password type="sym">` + secret + `</password></dbuser></database>
   <database name="exampleftp_stats" type="mysql"><dbuser name="exampleftp_u"><password type="sym">` + secret + `</password></dbuser></database>
   <database name="shop" type="mysql"/>
   <database name="old_pg" type="postgresql"/>
  </databases>
  <certificates>
   <certificate name="mine"><certificate-data>CERT</certificate-data><private-key>KEY</private-key></certificate>
   <certificate name="another"><certificate-data>x</certificate-data></certificate>
  </certificates>
  <phosting https="true" www-root="httpdocs" certificate="mine" errdocs="true">
   <preferences>
    <sysuser name="exampleftp" home="/var/www/vhosts/example.com"><password type="sym">` + secret + `</password>
     <scheduled-tasks>
      ` + task("", "/opt/plesk/php/8.3/bin/php /var/www/vhosts/example.com/httpdocs/cron.php") + `
      ` + strings.Replace(task("", secret), `is-active="true"`, `is-active="false"`, 1) + `
      ` + strings.Replace(task("", "https://example.com/"+secret), `type="exec"`, `type="http"`, 1) + `
     </scheduled-tasks></sysuser>
    <pdir name="plesk-stat"/>
   </preferences>
   <limits-and-permissions><scripting php="true" php_handler_type="fpm" php_handler_id="plesk-php83-fpm"/></limits-and-permissions>
   <php-settings><setting><name>memory_limit</name><value>512M</value></setting></php-settings>
   <web-settings vhost-name="example.com">` + webSetting("directoryIndex", "home.php") + webSetting("additionalSettings", "Header set X-Test one") + webSetting("deny", "") + `</web-settings>
   <sites>
    <site name="blog.example.com"><phosting www-root="blog.example.com"><preferences><pdir name="/private"><pduser name="u"/></pdir></preferences></phosting></site>
    <site name="fwd.example.com"/>
   </sites>
  </phosting>
 </domain>
</migration-dump>
`
	text = strings.Replace(text, `<site name="fwd.example.com"/>`, `<site name="fwd.example.com" www-root="fwd"/>`, 1)
	for i := 0; i+1 < len(change); i += 2 {
		if !strings.Contains(text, change[i]) {
			t.Fatalf("the settings file holds no %q", change[i])
		}
		text = strings.Replace(text, change[i], change[i+1], 1)
	}
	return text
}

const wpConfig = "<?php\ndefine('DB_NAME', 'wp_x7k');\ndefine('DB_USER', 'wpuser');\ndefine('DB_PASSWORD', '" + secret + "');\ndefine('DB_HOST', 'localhost:3306');\n"

func userData(t testing.TB, more ...member) member {
	return file("backup_user-data_"+stamp+".tzst", tzst(t, append([]member{dir("httpdocs"), file("httpdocs/index.php", "<?php"), file("httpdocs/wp-config.php", wpConfig),
		file("httpdocs/.htaccess", "php_value upload_max_filesize 64M\n"), link("httpdocs/up", "../private/x"), dir("private"), file("private/x", "x"),
		dir("blog.example.com"), file("blog.example.com/index.html", "blog"), dir("logs"), file("logs/access_log", secret), dir("etc"), file("etc/passwd", secret)}, more...)...))
}

func sql(t testing.TB, folder, body string) member {
	return file("databases/"+folder+"/backup_sqldump_"+stamp+".tzst", tzst(t, file("backup_sqldump_"+stamp, body)))
}

// backup is a whole subscription backup; change goes to info.
func backup(t testing.TB, change ...string) []member {
	return []member{file("backup_info_"+stamp+".xml", info(t, change...)), userData(t),
		file("backup_apache-files_"+stamp+".tzst", tzst(t, dir("httpdocs"), dir("httpdocs/uploads"), member{name: "httpdocs/uploads/a.jpg", body: "jpg", kind: tar.TypeReg, group: "apache"})),
		file("backup_domainmail_"+stamp+".tzst", tzst(t, file("a/Maildir/cur/1", secret))),
		file("backup_conf_"+stamp+".tzst", tzst(t, file("httpd.conf", "Require all denied\n"), file("vhost.conf", "ExpiresActive On\n"))),
		dir("databases"), dir("databases/wp_x7k"), sql(t, "wp_x7k", "WP"), sql(t, "exampleftp_stats", "STATS"), sql(t, "shop", "SHOP"),
		dir(".discovered"), file(".discovered/backup_info_"+stamp+"/props", "x")}
}

func open(t testing.TB, data string) (*cpmove.Archive, mapSink, error) {
	t.Helper()
	sink := mapSink{}
	a, err := Open(context.Background(), strings.NewReader(data), cpmove.DefaultLimits(), sink, cyberbackup.Names{})
	return a, sink, err
}

func notes(s sitemodel.Site) string {
	var out strings.Builder
	for _, i := range s.NotCarried {
		out.WriteString(i.Part + ": " + i.Text + " [" + i.Where + "]\n")
	}
	return out.String()
}

func TestOpen(t *testing.T) {
	cert, key := certificate(t)
	members := backup(t, ">CERT<", ">"+cert+"<", ">KEY<", ">"+key+"<")
	whole := tarOf(t, members...)
	// The order of the parts does not matter, and Plesk's data behind the end
	// does no harm.
	turned := slices.Clone(members)
	slices.Reverse(turned)
	for name, data := range map[string]string{"in order": whole, "turned round": tarOf(t, turned...), "with a tail": whole + strings.Repeat("plesk says\n", 500)} {
		a, sink, err := open(t, data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s := a.Site
		if s.Source != sitemodel.SourcePlesk || s.Account != "exampleftp" || s.Domain != "example.com" || !s.WWW || s.Home != "/var/www/vhosts/example.com" || s.DocRoot != "public_html" {
			t.Fatalf("%s: %+v", name, s)
		}
		if !slices.Equal(s.Aliases, []string{"other.net", "xn--bcher-kva.example"}) {
			t.Fatalf("%s: aliases %q", name, s.Aliases)
		}
		if s.PHP.Version != "8.3" || !s.PHP.Exact || s.PHP.Source != "PHP 8.3" {
			t.Fatalf("%s: PHP %+v", name, s.PHP)
		}
		if got := s.PHP.Settings; len(got) != 2 || got[0].Name != "memory_limit" || got[0].Value != "512M" || got[1].Name != "upload_max_filesize" {
			t.Fatalf("%s: settings %+v", name, got)
		}
		if want := []cpsource.CronLine{{Schedule: "*/5 * * * *", Command: "/opt/plesk/php/8.3/bin/php /home/exampleftp/httpdocs/cron.php"}}; !slices.Equal(s.Cron, want) {
			t.Fatalf("%s: cron %+v", name, s.Cron)
		}
		if len(s.Databases) != 2 || s.Databases[0] != (sitemodel.Database{Name: "exampleftp_wp_x7k", SourceName: "wp_x7k", Dump: "mysql/wp_x7k.sql"}) || s.Databases[1] != (sitemodel.Database{Name: "exampleftp_stats", Dump: "mysql/exampleftp_stats.sql"}) {
			t.Fatalf("%s: databases %+v", name, s.Databases)
		}
		if len(a.Users) != 1 || a.Users[0].Name != "exampleftp_wpuser" || len(a.Users[0].Hash) != 41 || a.Users[0].Problem != "" {
			t.Fatalf("%s: users %+v", name, a.Users)
		}
		if s.Certificate == nil || !s.Certificate.HasKey || !strings.Contains(string(a.KeyPEM), "PRIVATE KEY") {
			t.Fatalf("%s: certificate %+v", name, s.Certificate)
		}
		for file, want := range map[string]string{"home/public_html/index.php": "f:<?php", "home/public_html/uploads/a.jpg": "f:jpg", "home/public_html/up": "l:../private/x", "home/private/x": "f:x",
			"home/blog.example.com/index.html": "f:blog", "home/httpdocs": "l:public_html", "mysql/wp_x7k.sql": "f:WP", "mysql/exampleftp_stats.sql": "f:STATS", "group home/public_html/uploads/a.jpg": "apache"} {
			if sink[file] != want {
				t.Errorf("%s: %s is %q, want %q", name, file, sink[file], want)
			}
		}
		for made := range sink {
			if strings.Contains(made, "logs") || strings.Contains(made, "etc") || strings.Contains(made, "Maildir") {
				t.Errorf("%s: %s was made", name, made)
			}
		}
		text := notes(s)
		if strings.Contains(text, secret) || strings.Contains(text, "PRIVATE KEY") {
			t.Fatalf("%s: a note holds a secret:\n%s", name, text)
		}
		for _, want := range []string{"wp_x7k becomes exampleftp_wp_x7k and its user wpuser becomes exampleftp_wpuser", "The database shop is not named after the account", "old_pg is not a MySQL or MariaDB database",
			"The data of exampleftp_stats moves, but not its users", "blog.example.com of the same subscription is not set up here. Its files come along where they lie, in blog.example.com. Add it as a website of its own. In Plesk it has a password-protected folder (/private): protect it",
			"off.net was off", "xn--bcher-kva.example on to example.com", "turned off in Plesk are not carried (1)", "are not carried (1). Look them up", "Email accounts", "DNS zone", "other certificates are not carried (1)",
			"additional directives, index files, settings files of your own", "the old server's own programs: etc, logs. If one of them"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: no note says %q:\n%s", name, want, text)
			}
		}
		if !slices.ContainsFunc(a.Links, func(l cpmove.Link) bool { return l.Name == "public_html/up" && l.To == "private/x" }) {
			t.Errorf("%s: links %+v", name, a.Links)
		}
	}
}

func TestOpenHasNoCertificateItCannotRead(t *testing.T) {
	a, _, err := open(t, tarOf(t, backup(t)...))
	if err != nil || a.Site.Certificate != nil || a.KeyPEM != nil || !strings.Contains(notes(a.Site), "certificate for example.com could not be read") {
		t.Fatalf("%v %+v", err, a)
	}
}

// Every one of these is refused, in words that say what to do.
func TestRefusals(t *testing.T) {
	with := func(change ...string) []member { return backup(t, change...) }
	plus := func(more ...member) []member { return append(backup(t), more...) }
	swap := func(i int, m member) []member { out := backup(t); out[i] = m; return out }
	drop := func(name string) []member {
		return slices.DeleteFunc(backup(t), func(m member) bool { return strings.HasPrefix(m.name, name) })
	}
	under := func(prefix string) []member {
		out := backup(t)
		for i := range out {
			out[i].name = prefix + out[i].name
		}
		return out
	}
	deep := func(name string) member { return file(name, info(t)) }
	for name, c := range map[string]struct {
		members []member
		says    string
	}{
		"one part alone":            {[]member{dir("httpdocs"), file("httpdocs/index.php", "x")}, "one part of a Plesk backup"},
		"no settings file":          {drop("backup_info_"), "holds no settings file"},
		"old names":                 {[]member{file("backup_example.com_info_1112131415.xml", "x")}, "made by an old Plesk"},
		"incremental by name":       {plus(file("backup_user-data_2612291730_2612281730.tzst", "x")), "incremental backup"},
		"incremental by settings":   {with("<description/>", `<description/><related-dumps><related-dump/></related-dumps>`), "incremental backup"},
		"two settings files":        {plus(deep("backup_info_2612281730.xml")), "incremental backup"},
		"whole server":              {plus(deep("domains/other.net/backup_info_2612291730.xml")), "whole server or customer"},
		"a customer in it":          {with("</domain>\n</migration-dump>", `</domain><client name="c"/></migration-dump>`), "whole server or customer"},
		"split":                     {plus(file("backup_user-data_2612291730.tzst1", "x")), "split into volumes"},
		"settings only":             {with(`content-included="true"`, `content-included="false"`), "settings only"},
		"no files":                  {drop("backup_user-data_"), "settings only"},
		"Windows":                   {with(`type="unix"`, `type="windows"`), "Plesk on Windows"},
		"no website":                {with(`<domain name="example.com" www="true" guid="1" id="7">`, `<x>`, "</domain>\n</migration-dump>", "</x></migration-dump>"), "names no website"},
		"a name that is none":       {with(`<domain name="example.com"`, `<domain name="ex ample"`), "names no domain this server can use"},
		"forwarding":                {with("<phosting ", "<shosting ", "</phosting>\n </domain>", "</shosting></domain>"), "has no web hosting"},
		"another folder":            {with(`www-root="httpdocs"`, `www-root="httpdocs/public"`), "from the folder httpdocs/public"},
		"no folder":                 {with(`www-root="httpdocs" `, ``), "does not say which folder"},
		"a folder above":            {with(`www-root="httpdocs"`, `www-root="../httpdocs"`), "does not say which folder"},
		"a password":                {with(`<pdir name="plesk-stat"/>`, `<pdir name="/members"/>`), "password-protected folder (/members)"},
		"denied addresses":          {with(webSetting("deny", ""), webSetting("deny", "192.0.2.0/24")), "addresses that may not see it"},
		"a setting not read":        {with(b64("home.php"), "%%%"), "could not be read"},
		"directives that close":     {with(b64("Header set X-Test one"), b64("<Location />\nRequire ip 192.0.2.1\n</Location>")), "limit who may see it"},
		"directives to a program":   {with(b64("Header set X-Test one"), b64("ProxyPass / http://127.0.0.1:3000/")), "give it to a program"},
		"a settings file":           {swap(4, file("backup_conf_"+stamp+".tzst", tzst(t, file("vhost_nginx.conf", "location / { proxy_pass http://127.0.0.1:3000; }")))), "vhost_nginx.conf"},
		"a settings file as a link": {swap(4, file("backup_conf_"+stamp+".tzst", tzst(t, link("vhost.conf", "/etc/passwd")))), "vhost.conf"},
		"a closed site inside":      {with(`www-root="blog.example.com"`, `www-root="httpdocs/blog"`), "blog.example.com has a password-protected folder"},
		"a site's settings file":    {plus(file("sites/unknown.example.com/backup_conf_"+stamp+".tzst", tzst(t, file("vhost.conf", "Require all denied")))), "unknown.example.com has a settings file"},
		"its own public_html":       {swap(1, userData(t, dir("public_html"))), "a folder of its own named public_html"},
		"httpdocs a link":           {swap(1, file("backup_user-data_"+stamp+".tzst", tzst(t, link("httpdocs", "site")))), "httpdocs folder is a link"},
		"no httpdocs":               {[]member{file("backup_info_"+stamp+".xml", info(t)), file("backup_user-data_"+stamp+".tzst", tzst(t, file("private/x", "x")))}, "holds no httpdocs folder"},
		"rules as a second name":    {swap(1, userData(t, member{name: "httpdocs/a/.htaccess", link: "private/x", kind: tar.TypeLink})), "second name (hard link)"},
		"statistics in the website": {swap(1, userData(t, dir("httpdocs/plesk-stat"), file("httpdocs/plesk-stat/index.html", "x"))), "(/plesk-stat)"},
		"WordPress without a dump":  {drop("databases/wp_x7k/"), "holds no dump of the database wp_x7k"},
		"an empty dump":             {append(drop("databases/wp_x7k/"), sql(t, "wp_x7k", "")), "holds no dump of the database wp_x7k"},
		"its own without a dump":    {drop("databases/exampleftp_stats/"), "exampleftp_stats but holds no dump"},
		"two dumps":                 {plus(file("databases/shop/backup_sqldump_2612281730.tzst", tzst(t, file("a", "b")))), "more than one dump of the database shop"},
		"two files in a dump":       {append(drop("databases/shop/"), file("databases/shop/backup_sqldump_"+stamp+".tzst", tzst(t, file("a", "b"), file("c", "d")))), "not the one SQL file"},
		"no name for the account":   {with(`<sysuser name="exampleftp"`, `<sysuser name="1"`, `name="example.com"`, `name="x1.example"`), "names a name"},
		"no XML":                    {[]member{file("backup_info_"+stamp+".xml", "<migration-dump>"), userData(t)}, "could not be read as Plesk writes it"},
		"a document type":           {with("<migration-dump ", "<!DOCTYPE x [<!ENTITY a 'b'>]><migration-dump "), "could not be read as Plesk writes it"},
		"another file of XML":       {[]member{file("backup_info_"+stamp+".xml", "<html/>"), userData(t)}, "could not be read as Plesk writes it"},
		"under the domain's folder": {append(under("domains/example.com/"), deep("backup_info_"+stamp+".xml")), "whole server or customer"},
	} {
		if name == "no name for the account" {
			c.says = "gives a name this server can use"
			c.members[0].body = strings.Replace(c.members[0].body, `name="x1.example"`, `name="1.example"`, 1)
		}
		_, sink, err := open(t, tarOf(t, c.members...))
		var refused *Refusal
		if !errors.As(err, &refused) || !strings.Contains(refused.Text, c.says) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(refused.Text) > 512 || strings.ContainsFunc(refused.Text, func(r rune) bool { return r < 0x20 || r > 0x7e }) || strings.Contains(refused.Text, secret) {
			t.Errorf("%s: a text the panel cannot show (%d bytes): %q", name, len(refused.Text), refused.Text)
		}
		_ = sink
	}
	if _, _, err := open(t, "PK\x03\x04 and more"); err == nil || !strings.Contains(err.Error(), "ZIP file") {
		t.Errorf("a ZIP: %v", err)
	}
}

// One subscription whose parts are in its folder of a larger backup is read
// from there.
func TestOpenInAFolder(t *testing.T) {
	for _, prefix := range []string{"domains/example.com/", "clients/bob/domains/example.com/", "resellers/r/clients/bob/domains/example.com/"} {
		members := []member{}
		for p := strings.TrimSuffix(prefix, "/"); p != ""; {
			members = append([]member{dir(p)}, members...)
			i := strings.LastIndexByte(p, '/')
			p = p[:max(i, 0)]
		}
		for _, m := range backup(t) {
			m.name = prefix + m.name
			members = append(members, m)
		}
		a, sink, err := open(t, tarOf(t, members...))
		if err != nil || a.Site.Domain != "example.com" || len(a.Site.Databases) != 2 || sink["home/public_html/index.php"] == "" {
			t.Fatalf("%s: %v", prefix, err)
		}
	}
}

// What another panel made goes to its own reader.
func TestOpenLeavesOthers(t *testing.T) {
	for name, m := range map[string][]member{
		"DirectAdmin":            {dir("domains"), dir("domains/example.com"), dir("domains/example.com/public_html"), file("backup/user.conf", "username=bob\ndomain=example.com\n")},
		"cPanel":                 {dir("cpmove-bob"), file("cpmove-bob/version", "x")},
		"cPanel, as databases":   {dir("databases"), file("databases/cp/databases", "x")},
		"cPanel, as httpdocs":    {dir("httpdocs"), file("httpdocs/cp/httpdocs", "x")},
		"cPanel, by its version": {dir("httpdocs"), file("httpdocs/version", "x")},
	} {
		_, _, err := open(t, tarOf(t, m...))
		var refused *Refusal
		if errors.As(err, &refused) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAccountNames(t *testing.T) {
	taken := func(names ...string) cyberbackup.Names {
		return cyberbackup.Names{Taken: func(n string) bool { return slices.Contains(names, n) }}
	}
	for _, c := range []struct {
		user, domain string
		names        cyberbackup.Names
		want, was    string
	}{
		{"exampleftp", "example.com", cyberbackup.Names{}, "exampleftp", ""},
		{"Example.com_a1b2", "example.com", cyberbackup.Names{}, "example_com_a1b2", ""},
		{"1shop", "shop-now.example", cyberbackup.Names{}, "shopnow", ""},
		{"bob", "example.com", taken("bob"), "example", "bob"},
		{"bob", "example.com", taken("bob", "example"), "bob", ""},
		{strings.Repeat("a", 40), "example.com", cyberbackup.Names{}, strings.Repeat("a", 32), ""},
	} {
		name, was, err := accountName(c.user, c.domain, c.names)
		if err != nil || name != c.want || was != c.was {
			t.Errorf("%s of %s: %q %q %v", c.user, c.domain, name, was, err)
		}
	}
}

func TestMovedPaths(t *testing.T) {
	const from, to = "/var/www/vhosts/example.com", "/home/bob"
	for in, want := range map[string]string{
		"php /var/www/vhosts/example.com/httpdocs/a.php":                           "php /home/bob/httpdocs/a.php",
		"cd /var/www/vhosts/example.com && ls":                                     "cd /home/bob && ls",
		"'/var/www/vhosts/example.com/a' /var/www/vhosts/example.com/b":            "'/home/bob/a' /home/bob/b",
		"ls /var/www/vhosts/example.com.au/x /var/www/vhosts/example.com-old":      "ls /var/www/vhosts/example.com.au/x /var/www/vhosts/example.com-old",
		"ls /mnt/var/www/vhosts/example.com/x":                                     "ls /mnt/var/www/vhosts/example.com/x",
		"/var/www/vhosts/example.com":                                              "/home/bob",
		"x=/var/www/vhosts/example.com:/var/www/vhosts/example.com;echo unrelated": "x=/home/bob:/home/bob;echo unrelated",
	} {
		if got := movedPaths(in, from, to); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestLongNamesAreCut(t *testing.T) {
	long := "exampleftp_a_very_long_database_name"
	change := []string{`name="shop"`, `name="` + long + `"`}
	members := append(backup(t, change...), sql(t, long[:25], "LONG"))
	a, sink, err := open(t, tarOf(t, members...))
	if err != nil || sink["mysql/"+long+".sql"] != "f:LONG" || !strings.Contains(notes(a.Site), "1 dump(s) that its settings file does not tie") {
		t.Fatalf("%v", err)
	}
	// Two that are cut to the same name cannot be told apart.
	change = append(change, `name="old_pg" type="postgresql"`, `name="`+long+`2" type="mysql"`)
	members = append(backup(t, change...), sql(t, long[:25], "LONG"))
	if _, _, err := open(t, tarOf(t, members...)); err == nil || !strings.Contains(err.Error(), "holds no dump") {
		t.Fatalf("%v", err)
	}
}

// A file that Apache owns may be in both archives of the home: it is taken
// once. Two different ones under one name are not.
func TestOpenFilesInBoth(t *testing.T) {
	both := func(m ...member) string {
		members := backup(t)
		members[2] = file("backup_apache-files_"+stamp+".tzst", tzst(t, m...))
		return tarOf(t, members...)
	}
	_, sink, err := open(t, both(dir("httpdocs"), file("httpdocs/index.php", "<?php"), link("httpdocs/up", "../private/x")))
	if err != nil || sink["home/public_html/index.php"] != "f:<?php" || sink["home/public_html/up"] != "l:../private/x" {
		t.Fatalf("%v", err)
	}
	for name, m := range map[string]member{"longer": file("httpdocs/index.php", "<?php "), "a link": link("httpdocs/index.php", "x"), "another target": link("httpdocs/up", "../private/y"), "a file for a folder": file("private", "")} {
		if _, _, err := open(t, both(m)); !errors.Is(err, cpmove.ErrArchive) {
			t.Errorf("%s: %v", name, err)
		}
	}
	members := backup(t)
	members[1] = userData(t, file("httpdocs/index.php", "<?php"))
	if _, _, err := open(t, tarOf(t, members...)); !errors.Is(err, cpmove.ErrArchive) {
		t.Errorf("twice in one: %v", err)
	}
}
