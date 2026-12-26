package cyberbackup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/sitemodel"
)

// The archives here are built from the layout doc.go describes. None was
// made by CyberPanel.

type member struct {
	name, body, link string
	kind             byte
}

func dir(name string) member          { return member{name: name, kind: tar.TypeDir} }
func file(name, body string) member   { return member{name: name, body: body, kind: tar.TypeReg} }
func link(name, target string) member { return member{name: name, link: target, kind: tar.TypeSymlink} }

// targz writes the members as "tar -C FOLDER ." names them, "./" first; a
// name that starts with "/" or ".." is written as it is.
func targz(t testing.TB, m ...member) []byte {
	t.Helper()
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	w := tar.NewWriter(gz)
	for _, e := range m {
		h := &tar.Header{Name: e.name, Typeflag: e.kind, Linkname: e.link, Mode: 0644, Size: int64(len(e.body)), ModTime: time.Unix(1700000000, 0)}
		if !strings.HasPrefix(e.name, "/") && !strings.HasPrefix(e.name, "..") {
			h.Name = "./" + e.name
		}
		if e.kind == tar.TypeDir {
			h.Mode = 0755
			if e.name == "." {
				h.Name = "./"
			} else {
				h.Name += "/"
			}
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if w.Close() != nil || gz.Close() != nil {
		t.Fatal("close")
	}
	return out.Bytes()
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

const hash = "*2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19"

// secret stands for the values of meta.xml that must reach nothing.
const secret = "do-not-show-this"

func certificate(t *testing.T) (cert, key string) {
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

func dbUser(name, host, password string) string {
	return "<databaseUsers>\n<dbUser>" + name + "</dbUser>\n<dbHost>" + host + "</dbHost>\n<password>" + password + "</password>\n</databaseUsers>\n"
}

func db(name string, users ...string) string {
	return "<database>\n<dbName>" + name + "</dbName>\n" + strings.Join(users, "") + "</database>\n"
}

// metaXML is meta.xml as CyberPanel's writer lays it out.
func metaXML(change ...string) string {
	text := `<?xml version="1.0" ?>
<metaFile>
  <VERSION>3.0</VERSION>
  <BUILD>22</BUILD>
  <BackupWholeDir>1</BackupWholeDir>
  <masterDomain>example.com</masterDomain>
  <phpSelection>PHP 8.3</phpSelection>
  <externalApp>examp4821</externalApp>
  <userName>bob</userName>
  <userPassword>` + secret + `</userPassword>
  <token>` + secret + `</token>
  <ChildDomains>
    <domain><domain>shop.example.com</domain><phpSelection>PHP 8.1</phpSelection><path>/home/example.com/shop.example.com</path><state>1</state></domain>
  </ChildDomains>
  <Databases>
` + db("exam_wp", dbUser("exam_wp", "localhost", hash), dbUser("exam_wp", "%", hash)) + db("x7Kd92LmQpRt4a", dbUser("x7Kd92LmQpRt4a", "localhost", hash)) + `
  </Databases>
  <Aliases><alias>other.net</alias><alias>www.example.com</alias></Aliases>
  <dnsrecords><dnsrecord><type>A</type><name>example.com</name><content>192.0.2.1</content><priority>0</priority></dnsrecord></dnsrecords>
  <emails><emailAccount><email>a@example.com</email><password>` + secret + `</password></emailAccount></emails>
</metaFile>
`
	for i := 0; i+1 < len(change); i += 2 {
		if !strings.Contains(text, change[i]) {
			panic("metaXML: " + change[i])
		}
		text = strings.Replace(text, change[i], change[i+1], 1)
	}
	return text
}

// backup is a whole synthetic backup; change replaces or adds members by
// name, and a member of kind 0 takes one out. The dumps come before
// meta.xml, as a disk may list them.
func backup(t testing.TB, change ...member) []byte {
	all := []member{
		dir("."),
		file("exam_wp.sql", "CREATE TABLE t (id int);\n"),
		file("x7Kd92LmQpRt4a.sql", "CREATE TABLE u (id int);\n"),
		dir("public_html"),
		dir("public_html/public_html"),
		file("public_html/public_html/index.php", "<?php echo 1;"),
		file("public_html/public_html/.htaccess", "php_value memory_limit 256M\nRedirect 301 /old /new\n"),
		dir("public_html/shop.example.com"),
		file("public_html/shop.example.com/index.php", "shop"),
		link("public_html/www", "public_html"),
		dir("public_html/logs"),
		file("public_html/logs/access.log", "x"),
		file("meta.xml", metaXML()),
		file("vhost.conf", "docRoot $VH_ROOT/public_html\n"),
		dir("vmail"),
		file("vmail/1", "mail"),
	}
	for _, c := range change {
		c := c
		i := slices.IndexFunc(all, func(m member) bool { return m.name == c.name })
		switch {
		case i < 0:
			all = append(all, c)
		case c.kind == 0:
			all = slices.Delete(all, i, i+1)
		default:
			all[i] = c
		}
	}
	return targz(t, all...)
}

func read(t testing.TB, data []byte) (*cpmove.Archive, mapSink, error) {
	sink := mapSink{}
	a, err := Open(context.Background(), bytes.NewReader(data), cpmove.DefaultLimits(), sink, Names{})
	return a, sink, err
}

func notes(a *cpmove.Archive) string {
	var b strings.Builder
	for _, i := range a.Site.NotCarried {
		fmt.Fprintf(&b, "%s: %s (%s)\n", i.Part, i.Text, i.Where)
	}
	return b.String()
}

func TestRead(t *testing.T) {
	cert, key := certificate(t)
	a, sink, err := read(t, backup(t, file("example.com.fullchain.pem", cert), file("example.com.privkey.pem", key)))
	if err != nil {
		t.Fatal(err)
	}
	s := a.Site
	if s.Source != sitemodel.SourceCyberPanel || s.Account != "exam" || s.Domain != "example.com" || !s.WWW || s.Home != "/home/example.com" || s.DocRoot != "public_html" {
		t.Fatalf("%+v", s)
	}
	if s.PHP.Version != "8.3" || !s.PHP.Exact || s.PHP.Source != "PHP 8.3" || len(s.PHP.Settings) != 1 || s.PHP.Settings[0].Value != "256M" {
		t.Fatalf("%+v", s.PHP)
	}
	if !slices.Equal(s.Aliases, []string{"other.net"}) {
		t.Fatal(s.Aliases)
	}
	if len(s.Databases) != 1 || s.Databases[0] != (sitemodel.Database{Name: "exam_wp", Dump: "mysql/exam_wp.sql"}) {
		t.Fatal(s.Databases)
	}
	if len(a.Users) != 1 || a.Users[0].Name != "exam_wp" || a.Users[0].Hash != hash || len(a.Users[0].Grants) != 1 || !s.Users[0].HasHash {
		t.Fatalf("%+v %+v", a.Users, s.Users)
	}
	if s.Certificate == nil || !s.Certificate.HasKey || len(a.KeyPEM) == 0 {
		t.Fatal("certificate")
	}
	for name, want := range map[string]string{
		"home":                            "d",
		"home/public_html/index.php":      "f:<?php echo 1;",
		"home/shop.example.com/index.php": "f:shop",
		"home/www":                        "l:public_html",
		"mysql/exam_wp.sql":               "f:CREATE TABLE t (id int);\n",
		"mysql/x7Kd92LmQpRt4a.sql":        "f:CREATE TABLE u (id int);\n",
		"home/logs":                       "",
		"home/logs/access.log":            "",
		"home/meta.xml":                   "",
		"home/public_html/public_html":    "",
		"home/vmail/1":                    "",
	} {
		if sink[name] != want {
			t.Errorf("%s = %q, want %q", name, sink[name], want)
		}
	}
	all := notes(a)
	for _, want := range []string{"x7Kd92LmQpRt4a is not named after the account (exam_", "other than this server", "The child domain shop.example.com", "in shop.example.com.",
		"Email accounts", "DNS records (1)", "scheduled jobs", "vhost.conf", "lscache or .wp-cli", "all privileges",
		"caches and old keys: logs.", "CyberPanel sign-in", "nor its users"} {
		if !strings.Contains(all, want) {
			t.Errorf("no note %q in:\n%s", want, all)
		}
	}
	if shown := fmt.Sprintf("%+v %+v %+v", s, a.Users, sink); strings.Contains(shown, secret) || strings.Contains(all, hash) || strings.Contains(fmt.Sprintf("%+v", s), hash) {
		t.Error("a secret of meta.xml came through")
	}
}

func TestAccountAndPHP(t *testing.T) {
	for _, c := range []struct {
		name, account, php string
		exact              bool
		change             []string
	}{
		{"no database has the domain's prefix", "examp4821", "8.3", true, []string{"<dbName>exam_wp</dbName>", "<dbName>abc</dbName>"}},
		{"an older PHP spelling", "exam", "8.1", true, []string{"PHP 8.3", "81"}},
		{"no PHP version", "exam", cpsource.DefaultPHP, false, []string{"<phpSelection>PHP 8.3</phpSelection>", "<phpSelection/>"}},
		{"an account that cannot be one here", "exam", "8.3", true, []string{"<dbName>exam_wp</dbName>", "<dbName>abc</dbName>", "examp4821", "7Up"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, _, err := read(t, backup(t, file("meta.xml", metaXML(c.change...)), member{name: "exam_wp.sql"}, file("abc.sql", "x"), file("exam_wp.sql", "x")))
			if err != nil {
				t.Fatal(err)
			}
			s := a.Site
			// The move works the version out again from Source.
			if v, _ := cpsource.PHPVersion(s.PHP.Source); v != c.php {
				t.Fatalf("source %q gives %s", s.PHP.Source, v)
			}
			if s.Account != c.account || s.PHP.Version != c.php || s.PHP.Exact != c.exact {
				t.Fatalf("%s %s %v", s.Account, s.PHP.Version, s.PHP.Exact)
			}
		})
	}
	for domain, want := range map[string]string{"example.com": "exam", "shop.net": "shop", "my-site.org": "mysi", "abcde.io": "abcde", "a.co": "a"} {
		if got := databasePrefix(domain); got != want {
			t.Errorf("databasePrefix(%s) = %s, want %s", domain, got, want)
		}
	}
}

func TestPasswords(t *testing.T) {
	a, _, err := read(t, backup(t, file("meta.xml", metaXML(dbUser("exam_wp", "localhost", hash), dbUser("exam_wp", "localhost", "")))))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Users) != 1 || a.Users[0].Hash != "" || a.Users[0].Problem == "" || a.Site.Users[0].HasHash {
		t.Fatalf("%+v", a.Users)
	}
}

// TestHostile is every file Read must refuse, and what it must not say.
func TestHostile(t *testing.T) {
	with := func(change ...string) []byte { return backup(t, file("meta.xml", metaXML(change...))) }
	whole := backup(t)
	refusal := errors.New("a Refusal")
	for _, c := range []struct {
		name string
		data []byte
		want error
	}{
		{"absolute name", backup(t, file("/etc/passwd", "x")), cpmove.ErrArchive},
		{"name with ..", backup(t, file("../x", "x")), cpmove.ErrArchive},
		{".. inside a name", backup(t, file("public_html/../../x", "x")), cpmove.ErrArchive},
		{"entry below a link", backup(t, link("public_html/up", "public_html"), file("public_html/up/x", "x")), cpmove.ErrArchive},
		{"entry below a link out of the home", backup(t, link("public_html/up", "/etc"), file("public_html/up/x", "x")), cpmove.ErrArchive},
		{"a link after its entries", backup(t, file("public_html/up/x", "x"), link("public_html/up", "/etc")), cpmove.ErrArchive},
		{"home is a link", backup(t, link("public_html", "/etc")), cpmove.ErrArchive},
		{"home file twice", targz(t, file("public_html/public_html/a", "1"), file("public_html/public_html/a", "2")), cpmove.ErrArchive},
		{"second meta.xml", targz(t, file("meta.xml", metaXML()), file("meta.xml", metaXML())), cpmove.ErrArchive},
		{"second dump", targz(t, file("exam_wp.sql", "1"), file("exam_wp.sql", "2")), cpmove.ErrArchive},
		{"meta.xml is a link", backup(t, link("meta.xml", "/etc/shadow")), cpmove.ErrArchive},
		{"dump is a link", backup(t, link("exam_wp.sql", "/etc/shadow")), cpmove.ErrArchive},
		{"unknown folder", backup(t, file("domains/x", "x")), refusal},
		{"no meta.xml", backup(t, member{name: "meta.xml"}), ErrNotCyberPanel},
		{"no website", targz(t, file("meta.xml", metaXML()), file("public_html/x", "x")), refusal},
		{"meta.xml too big", backup(t, file("meta.xml", strings.Repeat(" ", maxMeta+1))), cpmove.ErrLimit},
		{"certificate too big", backup(t, file("example.com.fullchain.pem", strings.Repeat("A", maxMetadataFile+1))), cpmove.ErrLimit},
		{"compressed dump", backup(t, file("exam_wp.sql.gz", "x")), refusal},
		{"older layout", backup(t, file("public_html.tar.gz", "x")), refusal},
		{"older meta", with("<BackupWholeDir>1</BackupWholeDir>", ""), refusal},
		{"older database", with("<dbName>exam_wp</dbName>", "<dbName>exam_wp</dbName><dbUser>exam_wp</dbUser><password>"+hash+"</password>"), refusal},
		{"missing dump", backup(t, member{name: "exam_wp.sql"}), refusal},
		{"empty dump", backup(t, file("exam_wp.sql", "")), refusal},
		{"no domain", with("<masterDomain>example.com</masterDomain>", "<masterDomain>../etc</masterDomain>"), refusal},
		{"two domains", with("<BUILD>22</BUILD>", "<BUILD>22</BUILD><masterDomain>evil.com</masterDomain>"), refusal},
		{"two database lists", with("<Aliases>", "<Databases/><Aliases>"), refusal},
		{"two names of a database", with("<dbName>exam_wp</dbName>", "<dbName>exam_wp</dbName><dbName>exam_b</dbName>"), refusal},
		{"a database twice", with("<dbName>x7Kd92LmQpRt4a</dbName>", "<dbName>exam_wp</dbName>"), refusal},
		{"two passwords", with("<dbHost>localhost</dbHost>", "<dbHost>localhost</dbHost><password>"+secret+"</password>"), refusal},
		{"an account twice", with("<dbHost>%</dbHost>", "<dbHost>localhost</dbHost>"), refusal},
		{"elements in a value", with("example.com</masterDomain>", "<a>example.com</a></masterDomain>"), refusal},
		{"document type", with("<metaFile>", `<!DOCTYPE metaFile [<!ENTITY a "aaaaaaaaaa">]><metaFile>`), refusal},
		{"entity", with("examp4821", "&a;"), refusal},
		{"attribute", with("<metaFile>", `<metaFile a="1">`), refusal},
		{"namespace", with("<metaFile>", `<x:metaFile xmlns:x="u">`, "</metaFile>", "</x:metaFile>"), refusal},
		{"another root", with("<metaFile>", "<other>", "</metaFile>", "</other>"), refusal},
		{"two roots", backup(t, file("meta.xml", metaXML()+"<metaFile/>")), refusal},
		{"text after the root", backup(t, file("meta.xml", metaXML()+secret)), refusal},
		{"too deep", with("<userName>bob</userName>", strings.Repeat("<a>", maxDepth)+strings.Repeat("</a>", maxDepth)), refusal},
		{"too many elements", with("<userName>bob</userName>", strings.Repeat("<a/>", maxElements)), refusal},
		{"cut XML", backup(t, file("meta.xml", metaXML()[:400])), refusal},
		{"empty XML", backup(t, file("meta.xml", "")), refusal},
		{"another charset", backup(t, file("meta.xml", strings.Replace(metaXML(), `"1.0"`, `"1.0" encoding="utf-7"`, 1))), refusal},
		{"cut archive", whole[:len(whole)/2], cpmove.ErrArchive},
		{"not an archive", []byte("hello there, this is not a backup"), cpmove.ErrArchive},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := read(t, c.data)
			var refused *Refusal
			switch {
			case err == nil:
				t.Fatal("read")
			case c.want == refusal:
				if !errors.As(err, &refused) {
					t.Fatal(err)
				}
			case !errors.Is(err, c.want):
				t.Fatal(err)
			}
			if s := err.Error(); strings.Contains(s, secret) || strings.Contains(s, hash) {
				t.Fatal("the error holds a secret: " + s)
			}
		})
	}
}

func TestLimits(t *testing.T) {
	limits := cpmove.DefaultLimits()
	limits.MaxEntries = 5
	if _, err := Read(context.Background(), bytes.NewReader(backup(t)), limits, mapSink{}, Names{}); !errors.Is(err, cpmove.ErrLimit) {
		t.Fatal(err)
	}
	limits = cpmove.DefaultLimits()
	limits.MaxFileBytes = 8
	if _, err := Read(context.Background(), bytes.NewReader(backup(t)), limits, mapSink{}, Names{}); !errors.Is(err, cpmove.ErrLimit) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Open(ctx, bytes.NewReader(backup(t)), cpmove.DefaultLimits(), mapSink{}, Names{}); !errors.Is(err, cpmove.ErrCanceled) {
		t.Fatal(err)
	}
}

// Nothing the backup holds is left out without a word, and a database
// whose name cannot be used here does not stop the move.
func TestNamesWhatIsLeft(t *testing.T) {
	a, sink, err := read(t, backup(t,
		file("meta.xml", metaXML("x7Kd92LmQpRt4a</dbName>", "exam_my-db</dbName>")),
		file("exam_my-db.sql", "x"), file("notes.txt", "x"), file("shop.example.com.fullchain.pem", "x"), file("example.com.privkey.pem", "x"),
		file("public_html/.htaccess", "Require all denied\n"), file("public_html/.ssh/id", "x"), file("public_html/tmp/s", "x")))
	if err != nil {
		t.Fatal(err)
	}
	// The home's own .htaccess, above public_html, reaches the move's check.
	if sink["home/.htaccess"] != "f:Require all denied\n" || sink["mysql/exam_my-db.sql"] != "" || len(a.Site.Databases) != 1 {
		t.Fatal(sink, a.Site.Databases)
	}
	all := notes(a)
	for _, want := range []string{"exam_my-db has a name this server cannot use", "1 dump(s)", "1 file(s) beside", "other names than example.com", "no full chain", "old keys: .ssh, logs, tmp."} {
		if !strings.Contains(all, want) {
			t.Errorf("no note %q in:\n%s", want, all)
		}
	}
}

// Every entry counts, "./" and those of which nothing is made too.
func TestEveryEntryCounts(t *testing.T) {
	if _, _, err := read(t, targz(t, dir("."), dir("."), file("meta.xml", metaXML()))); !errors.Is(err, cpmove.ErrArchive) {
		t.Fatal(err)
	}
	limits := cpmove.DefaultLimits()
	limits.MaxEntries = 20
	many := []member{dir("."), dir("vmail")}
	for range skippedRatio*limits.MaxEntries + 1 {
		many = append(many, file("vmail/m", ""))
	}
	if _, err := Read(context.Background(), bytes.NewReader(targz(t, many...)), limits, mapSink{}, Names{}); !errors.Is(err, cpmove.ErrLimit) {
		t.Fatal(err)
	}
}

// Links that leave the home are not made, and devices and pipes are named.
func TestLinksAndSpecialFiles(t *testing.T) {
	a, sink, err := read(t, backup(t, link("public_html/public_html/out", "../../../etc/passwd"), link("public_html/public_html/abs", "/etc"),
		member{name: "public_html/public_html/pipe", kind: tar.TypeFifo}, member{name: "public_html/public_html/hard", link: "/etc/shadow", kind: tar.TypeLink}))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"out", "abs", "pipe", "hard"} {
		if got, ok := sink["home/public_html/"+name]; ok {
			t.Errorf("%s was made: %s", name, got)
		}
	}
	outside := 0
	for _, l := range a.Links {
		if l.Problem == cpmove.LinkOutside {
			outside++
		}
	}
	if outside != 2 || !strings.Contains(notes(a), "hard link") || !strings.Contains(notes(a), "special file") {
		t.Fatal(a.Links, notes(a))
	}
}

// The three readers are told apart by what the file holds.
func TestIs(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
		want bool
	}{
		{"CyberPanel", backup(t), true},
		{"meta.xml first", targz(t, dir("."), file("meta.xml", metaXML())), true},
		{"a dump first", targz(t, file("a_b.sql", "x")), true},
		{"mail first", targz(t, dir("."), dir("vmail"), file("vmail/1", "m"), file("meta.xml", metaXML())), true},
		{"a cPanel account named vmail", targz(t, dir("vmail"), dir("vmail/cp"), file("vmail/cp/vmail", "DNS=example.com\n")), false},
		{"cPanel", targz(t, dir("cpmove-alice"), file("cpmove-alice/cp/alice", "DNS=example.com\n")), false},
		{"cPanel, no folder entry", targz(t, file("alice/meta.xml", "x")), false},
		{"DirectAdmin", targz(t, dir("backup"), file("backup/user.conf", "username=alice\n")), false},
		{"nothing", targz(t, dir(".")), false},
	} {
		got, err := Is(context.Background(), bytes.NewReader(c.data), cpmove.DefaultLimits())
		if err != nil || got != c.want {
			t.Errorf("%s: %v %v", c.name, got, err)
		}
	}
}

func FuzzRead(f *testing.F) {
	whole := backup(f)
	f.Add(whole, metaXML())
	f.Add(whole[:len(whole)/2], "<metaFile/>")
	limits := cpmove.DefaultLimits()
	limits.MaxEntries, limits.MaxFileBytes, limits.MaxArchiveBytes, limits.MaxExpandedBytes = 200, 1<<20, 1<<20, 4<<20
	f.Fuzz(func(t *testing.T, data []byte, meta string) {
		if len(meta) > 1<<18 {
			return
		}
		// The bytes as they are, and meta.xml inside a whole backup, so the
		// XML is reached.
		for _, in := range [][]byte{data, backup(t, file("meta.xml", meta))} {
			sink := mapSink{}
			a, err := Open(context.Background(), bytes.NewReader(in), limits, sink, Names{})
			if err != nil {
				continue
			}
			if err := a.Site.Check(); err != nil {
				t.Fatal(err)
			}
			for name := range sink {
				if name != "home" && !strings.HasPrefix(name, "home/") && !strings.HasPrefix(name, "mysql/") || strings.Contains("/"+name+"/", "/../") {
					t.Fatalf("made %q", name)
				}
			}
		}
	})
}
