package dabackup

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
	"io"
	"io/fs"
	"maps"
	"math/big"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/sitemodel"
)

// The archives here are built from the layout doc.go describes. None was
// made by DirectAdmin.

type member struct {
	name, body, link string
	kind             byte
}

func dir(name string) member          { return member{name: name, kind: tar.TypeDir} }
func file(name, body string) member   { return member{name: name, body: body, kind: tar.TypeReg} }
func link(name, target string) member { return member{name: name, link: target, kind: tar.TypeSymlink} }
func targz(t testing.TB, m ...member) []byte {
	t.Helper()
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	w := tar.NewWriter(gz)
	for _, e := range m {
		h := &tar.Header{Name: e.name, Typeflag: e.kind, Linkname: e.link, Mode: 0644, Size: int64(len(e.body)), ModTime: time.Unix(1700000000, 0)}
		if e.kind == tar.TypeDir {
			h.Name, h.Mode = e.name+"/", 0755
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

// backup is a whole synthetic backup; change replaces or adds members by
// name, and a member of kind 0 takes one out.
func backup(t testing.TB, change ...member) []byte {
	home := targz(t, dir("."), dir("./scripts"), file("./scripts/job.php", "<?php job();"), dir("./Maildir"), file("./Maildir/1", "mail"), dir("./tmp"), file("./tmp/x", "x"))
	all := []member{
		dir("backup"),
		file("backup/user.conf", "username=alice\ndomain=example.com\nquota=2048\nemail=a@example.com\n"),
		file("backup/crontab.conf", "1=*/5 * * * * /usr/local/bin/php /home/alice/domains/example.com/public_html/cron.php\n2=@daily /home/alice/scripts/job.sh\nMAILTO=\"\"\nPATH=$PATH\n"),
		file("backup/alice_wp.sql", "CREATE TABLE t (id int);\n"),
		file("backup/alice_wp.conf", "accesshosts=0=localhost\nalice_wp=passwd=%2A2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19&select_priv=Y\ndb_collation=CATALOG_NAME=def&SCHEMA_NAME=alice_wp\n"),
		file("backup/home.tar.gz", string(home)),
		dir("backup/example.com"),
		file("backup/example.com/domain.conf", "domain=example.com\nphp1_select=2\n"),
		file("backup/example.com/subdomain.list", "shop\n"),
		file("backup/example.com/ftp.passwd", "u@example.com=passwd=x&path=/y\n"),
		file("backup/example.com/example.com.db", "$TTL 3600\n"),
		dir("backup/other.net"),
		file("backup/other.net/domain.conf", "domain=other.net\n"),
		dir("domains"),
		dir("domains/example.com"),
		dir("domains/example.com/public_html"),
		file("domains/example.com/public_html/index.php", "<?php echo 1;"),
		file("domains/example.com/public_html/.htaccess", "php_value memory_limit 256M\nRedirect 301 /old /new\n"),
		link("domains/example.com/private_html", "./public_html"),
		dir("domains/example.com/logs"),
		file("domains/example.com/logs/access.log", "x"),
		dir("domains/other.net"),
		dir("domains/other.net/public_html"),
		file("domains/other.net/public_html/index.html", "other"),
		dir("imap"),
		file("imap/example.com/info/Maildir/1", "mail"),
	}
	for _, c := range change {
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

func open(t testing.TB, data []byte) (*cpmove.Archive, mapSink, error) {
	sink := mapSink{}
	a, err := Open(context.Background(), bytes.NewReader(data), cpmove.DefaultLimits(), sink)
	return a, sink, err
}

func TestReadDirectAdminBackup(t *testing.T) {
	cert, key := certificate(t)
	a, sink, err := open(t, backup(t, file("backup/example.com/domain.cert", cert), file("backup/example.com/domain.key", key)))
	if err != nil {
		t.Fatal(err)
	}
	s := a.Site
	if s.Source != sitemodel.SourceDirectAdmin || s.Account != "alice" || s.Domain != "example.com" || !s.WWW || s.Home != "/home/alice" || s.DocRoot != "public_html" || s.DiskLimitMiB != 2048 {
		t.Fatalf("site %+v", s)
	}
	for name, want := range map[string]string{
		"home/public_html/index.php":                    "f:<?php echo 1;",
		"home/domains/example.com/public_html":          "l:../../public_html",
		"home/domains/other.net/public_html/index.html": "f:other",
		"home/scripts/job.php":                          "f:<?php job();",
		"mysql/alice_wp.sql":                            "f:CREATE TABLE t (id int);\n",
	} {
		if sink[name] != want {
			t.Errorf("%s = %q, want %q", name, sink[name], want)
		}
	}
	for name := range sink {
		for _, part := range []string{"Maildir", "tmp/", "logs", "private_html"} {
			if strings.Contains(name, part) {
				t.Errorf("made %s", name)
			}
		}
	}
	if len(s.Databases) != 1 || len(a.Users) != 1 || a.Users[0].Hash != hash || !slices.Equal(a.Users[0].Grants[0].Privileges, []string{"ALL PRIVILEGES"}) {
		t.Fatalf("databases %+v users %+v", s.Databases, len(a.Users))
	}
	if want := []cpsource.CronLine{{Schedule: "*/5 * * * *", Command: "/usr/local/bin/php /home/alice/domains/example.com/public_html/cron.php"}, {Schedule: "0 0 * * *", Command: "/home/alice/scripts/job.sh"}}; !slices.Equal(s.Cron, want) {
		t.Errorf("cron %+v", s.Cron)
	}
	if s.Certificate == nil || !s.Certificate.HasKey || len(a.KeyPEM) == 0 {
		t.Error("no certificate")
	}
	if len(s.PHP.Settings) != 1 || s.PHP.Source != "" {
		t.Errorf("php %+v", s.PHP)
	}
	for _, l := range a.Links {
		if l.Problem != "" {
			t.Errorf("link %+v", l)
		}
	}
	var notes strings.Builder
	for _, n := range s.NotCarried {
		notes.WriteString(n.Part + ": " + n.Text + "\n")
	}
	for _, want := range []string{"mail: Email", "ftp: FTP", "zone", "other.net", "subdomain shop", "PHP version", "all privileges", "MAILTO", "Redirects set in DirectAdmin"} {
		if !strings.Contains(notes.String(), want) {
			t.Errorf("no note %q in\n%s", want, notes.String())
		}
	}
}

func TestReadDirectAdminRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		change []member
		want   string
	}{
		"no public_html":  {[]member{{name: "domains/example.com/public_html"}, {name: "domains/example.com/public_html/index.php"}, {name: "domains/example.com/public_html/.htaccess"}}, "public_html"},
		"no domain":       {[]member{file("backup/user.conf", "username=alice\n")}, "default domain"},
		"bad account":     {[]member{file("backup/user.conf", "username=1a\ndomain=example.com\n")}, "account name"},
		"non readable":    {[]member{dir("non_readable_files"), file("non_readable_files/x", "x")}, "non_readable_files"},
		"missing dump":    {[]member{{name: "backup/alice_wp.sql"}}, "no dump"},
		"compressed dump": {[]member{file("backup/alice_b.sql.gz", "x")}, "compressed database dump"},
		"compressed home": {[]member{file("backup/home.tar.bz2", "x")}, "backup_gzip 1"},
		"unknown folder":  {[]member{file("etc/passwd", "x")}, "top folder"},
		"no user.conf":    {[]member{{name: "backup/user.conf"}}, "default domain"},
	} {
		_, _, err := open(t, backup(t, c.change...))
		var refused *Refusal
		if !errors.As(err, &refused) || !strings.Contains(refused.Text, c.want) {
			t.Errorf("%s: %v", name, err)
		} else if len(refused.Text) > 512 {
			t.Errorf("%s: %d bytes, past what the panel shows", name, len(refused.Text))
		}
	}
}

// A .htaccess stored as a second name of another file is not copied, so its
// rules would be lost: the backup is refused and the message names it.
func TestReadDirectAdminRefusesHardLinkedRules(t *testing.T) {
	second := func(name string) member {
		return member{name: name, link: "domains/example.com/public_html/index.php", kind: tar.TypeLink}
	}
	for name, shown := range map[string]string{
		"domains/example.com/public_html/staff/.htaccess": "public_html/staff/.htaccess",
		"domains/.htaccess":             "domains/.htaccess",
		"domains/example.com/.htaccess": "domains/example.com/.htaccess",
	} {
		_, _, err := open(t, backup(t, second(name)))
		var refused *Refusal
		if !errors.As(err, &refused) || !strings.Contains(refused.Text, shown+" as a second name") || len(refused.Text) > 512 {
			t.Errorf("%s: %v", name, err)
		}
	}
	a, _, err := open(t, backup(t, second("domains/other.example/public_html/.htaccess"), second("domains/example.com/public_html/copy.php")))
	if err != nil || !noted(a, "files", "Second names (hard links) of other files were not copied (2): domains/other.example/public_html/.htaccess, public_html/copy.php.") {
		t.Fatalf("other hard links: %v %+v", err, a.Site.NotCarried)
	}
}

// zst is a gzip file's content in zstd, as DirectAdmin's default writes it.
func zst(t testing.TB, gz []byte, opts ...zstd.EOption) []byte {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w, err := zstd.NewWriter(&out, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(w, r); err != nil || w.Close() != nil {
		t.Fatal("compress", err)
	}
	return out.Bytes()
}

// zstBackup is backup in zstd, with the home inside it in zstd too.
func zstBackup(t testing.TB, home []byte, change ...member) []byte {
	t.Helper()
	return zst(t, backup(t, append(change, member{name: "backup/home.tar.gz"}, file("backup/home.tar.zst", string(zst(t, home))))...))
}

// The same backup in zstd gives the same website and the same files.
func TestReadDirectAdminZstd(t *testing.T) {
	home := targz(t, dir("."), dir("./scripts"), file("./scripts/job.php", "<?php job();"), dir("./Maildir"), file("./Maildir/1", "mail"), dir("./tmp"), file("./tmp/x", "x"))
	want, wantSink, err := open(t, backup(t))
	if err != nil {
		t.Fatal(err)
	}
	got, sink, err := open(t, zstBackup(t, home))
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(sink, wantSink) || sink["home/scripts/job.php"] != "f:<?php job();" {
		t.Errorf("made %v, want %v", sink, wantSink)
	}
	if !reflect.DeepEqual(got.Site, want.Site) {
		t.Errorf("site %+v, want %+v", got.Site, want.Site)
	}
}

func TestReadDirectAdminZstdHostile(t *testing.T) {
	good := zst(t, backup(t))
	// Cut off anywhere, or with one byte of its data or checksum changed, it
	// is never taken as whole.
	for _, n := range []int{4, 5, len(good) / 2, len(good) - 4, len(good) - 1} {
		if _, _, err := open(t, good[:n]); !errors.Is(err, cpmove.ErrArchive) {
			t.Errorf("cut at %d of %d: %v", n, len(good), err)
		}
	}
	for _, i := range []int{4, len(good) / 2, len(good) - 1} {
		bad := bytes.Clone(good)
		bad[i] ^= 0x55
		if _, _, err := open(t, bad); err == nil {
			t.Errorf("byte %d changed: taken", i)
		}
	}
	// What it unpacks to is bounded, outside and inside.
	limits := cpmove.DefaultLimits()
	limits.MaxExpandedBytes = 1 << 16
	zeros := targz(t, file("zero", strings.Repeat("\x00", 1<<20)))
	for name, data := range map[string][]byte{
		"outside": zst(t, backup(t, file("domains/example.com/public_html/zero", strings.Repeat("\x00", 1<<20)))),
		"inside":  zstBackup(t, zeros),
	} {
		if _, err := Open(context.Background(), bytes.NewReader(data), limits, mapSink{}); !errors.Is(err, cpmove.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The guards on names hold in the home's own zstd.
	if _, _, err := open(t, zstBackup(t, targz(t, file("../x", "x")))); !errors.Is(err, cpmove.ErrArchive) {
		t.Errorf("home climbs: %v", err)
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Open(stopped, bytes.NewReader(good), cpmove.DefaultLimits(), mapSink{}); !errors.Is(err, cpmove.ErrCanceled) {
		t.Errorf("stopped: %v", err)
	}
}

func TestOpenTellsKindsApart(t *testing.T) {
	cp := targz(t, dir("cpmove-alice"), file("cpmove-alice/cp/alice", "DNS=example.com\n"), file("cpmove-alice/homedir/public_html/index.html", "x"))
	a, _, err := open(t, cp)
	if err != nil || a.Site.Source != sitemodel.SourceArchive {
		t.Errorf("cPanel: %v", err)
	}
	if a, _, err := open(t, zst(t, cp)); err != nil || a.Site.Source != sitemodel.SourceArchive {
		t.Errorf("cPanel in zstd: %v", err)
	}
	if _, _, err := open(t, []byte("PK\x03\x04 not an archive")); !errors.Is(err, cpmove.ErrArchive) {
		t.Errorf("unknown: %v", err)
	}
	if _, _, err := open(t, targz(t, file("site/index.html", "x"))); !errors.Is(err, cpmove.ErrNotCPMove) {
		t.Errorf("other archive: %v", err)
	}
}

func TestReadDirectAdminHostile(t *testing.T) {
	// An entry below the archive's own link stops the read, in either TAR.
	for name, data := range map[string][]byte{
		"domains": backup(t, link("domains/example.com/public_html/a", "/etc"), file("domains/example.com/public_html/a/passwd", "x")),
		"home":    backup(t, file("backup/home.tar.gz", string(targz(t, link("a", "/etc"), file("a/passwd", "x"))))),
	} {
		var below *cpmove.LinkError
		if _, _, err := open(t, data); !errors.As(err, &below) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, data := range map[string][]byte{
		"climbing name": backup(t, file("domains/../../etc/passwd", "x")),
		"repeated":      targz(t, dir("backup"), file("backup/user.conf", "a"), file("backup/user.conf", "b")),
		"home climbs":   backup(t, file("backup/home.tar.gz", string(targz(t, file("../x", "x"))))),
		"home not tar":  backup(t, file("backup/home.tar.gz", "nothing like a tar")),
	} {
		if _, _, err := open(t, data); !errors.Is(err, cpmove.ErrArchive) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A link that leaves the home is never made.
	a, sink, err := open(t, backup(t, link("domains/example.com/public_html/out", "/etc/shadow")))
	if err != nil || sink["home/public_html/out"] != "" || !slices.ContainsFunc(a.Links, func(l cpmove.Link) bool { return l.Name == "public_html/out" && l.Problem == cpmove.LinkOutside }) {
		t.Errorf("outside link: %v %q", err, sink["home/public_html/out"])
	}
	// The bounds hold for the home inside the backup too.
	limits := cpmove.DefaultLimits()
	limits.MaxEntries = 40
	many := []member{}
	for i := range 41 {
		many = append(many, file("f"+strings.Repeat("x", i), ""))
	}
	_, err = Open(context.Background(), bytes.NewReader(backup(t, file("backup/home.tar.gz", string(targz(t, many...))))), limits, mapSink{})
	if !errors.Is(err, cpmove.ErrLimit) {
		t.Errorf("entries: %v", err)
	}
	limits = cpmove.DefaultLimits()
	limits.MaxExpandedBytes = 1 << 16
	_, err = Open(context.Background(), bytes.NewReader(backup(t, file("backup/home.tar.gz", string(targz(t, file("zero", strings.Repeat("\x00", 1<<20))))))), limits, mapSink{})
	if !errors.Is(err, cpmove.ErrLimit) {
		t.Errorf("expanded: %v", err)
	}
}

func FuzzOpen(f *testing.F) {
	f.Add(backup(f))
	f.Add(targz(f, dir("backup"), file("backup/user.conf", "username=alice\ndomain=example.com\n")))
	f.Add(zst(f, backup(f)))
	f.Add([]byte{0x1f, 0x8b})
	f.Add([]byte{0x28, 0xb5, 0x2f, 0xfd})
	f.Fuzz(func(t *testing.T, data []byte) {
		limits := cpmove.DefaultLimits()
		limits.MaxEntries, limits.MaxExpandedBytes, limits.MaxFileBytes = 200, 1<<22, 1<<21
		root, err := os.OpenRoot(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		a, err := Open(context.Background(), bytes.NewReader(data), limits, cpmove.RootSink{Root: root})
		if err == nil && a.Site.Check() != nil {
			t.Fatalf("a site that does not check: %+v", a.Site)
		}
	})
}

// The website moves two folders up: a relative link that left public_html
// leads where it led, and the plan says to check code that climbs.
func TestLinksLeavingPublicHTMLStillLead(t *testing.T) {
	const pub = "domains/example.com/public_html/"
	a, made, err := open(t, backup(t,
		dir("domains/example.com/laravel"), dir("domains/example.com/laravel/storage"), dir("domains/example.com/app"),
		file("domains/other.net/public_html/a.txt", "a"),
		dir(pub+"sub"),
		link(pub+"storage", "../laravel/storage"),
		link(pub+"assets", "../app"),
		link(pub+"shared", "../../other.net/public_html"),
		link(pub+"sub/deep", "../../laravel"),
		link(pub+"sub/own", "../index.php"),
		link(pub+"around", "../public_html/index.php"),
		link(pub+"home", "../../.."),
		link(pub+"out", "../../../../etc/passwd"),
	))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"storage": "l:../domains/example.com/laravel/storage", "assets": "l:../domains/example.com/app",
		"shared": "l:../domains/other.net/public_html", "sub/deep": "l:../../domains/example.com/laravel",
		"sub/own": "l:../index.php", "around": "l:index.php", "home": "l:..", "out": "",
	} {
		if got := made["home/public_html/"+name]; got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	for _, l := range a.Links {
		name := strings.TrimPrefix(l.Name, "public_html/")
		if (name == "out") != (l.Problem == cpmove.LinkOutside) || (name != "out" && l.Problem != "") {
			t.Errorf("%s -> %s: %q", l.Name, l.To, l.Problem)
		}
	}
	if !noted(a, "php", "laravel") || !noted(a, "php", "__DIR__") {
		t.Errorf("no note on code that climbs: %+v", a.Site.NotCarried)
	}
	if a, _, err = open(t, backup(t)); err != nil || noted(a, "php", "__DIR__") {
		t.Errorf("a plain domain folder is noted: %v", err)
	}
}

func noted(a *cpmove.Archive, part, text string) bool {
	return slices.ContainsFunc(a.Site.NotCarried, func(i sitemodel.Item) bool { return i.Part == part && strings.Contains(i.Text, text) })
}

// The archive inside has no budget of its own.
func TestHomeArchiveSharesTheExpandedBound(t *testing.T) {
	half := strings.Repeat("0", 600<<10)
	data := backup(t,
		file("backup/home.tar.gz", string(targz(t, file("./big", half+half[:300<<10])))),
		file("domains/example.com/public_html/big", half))
	limits := cpmove.DefaultLimits()
	limits.MaxExpandedBytes = 1 << 20
	if _, err := Read(context.Background(), bytes.NewReader(data), limits, mapSink{}); !errors.Is(err, cpmove.ErrLimit) {
		t.Fatalf("1.5 MiB within a bound of 1 MiB: %v", err)
	}
	// The home archive first, the outer file's later files are counted too.
	limits.MaxExpandedBytes = 1600 << 10
	if _, err := Read(context.Background(), bytes.NewReader(data), limits, mapSink{}); err != nil {
		t.Fatalf("within the bound: %v", err)
	}
}

// "./" and the top folders are entries like any other.
func TestRootEntriesAreCountedOnce(t *testing.T) {
	limits := cpmove.DefaultLimits()
	limits.MaxEntries = 60
	for _, name := range []string{".", "backup", "domains"} {
		data := backup(t)
		again := []member{dir("backup"), file("backup/user.conf", "username=alice\ndomain=example.com\n")}
		for range 100 {
			again = append(again, dir(name))
		}
		data = targz(t, again...)
		if _, err := Read(context.Background(), bytes.NewReader(data), limits, mapSink{}); !errors.Is(err, cpmove.ErrArchive) {
			t.Errorf("%q again and again: %v", name, err)
		}
	}
	rd := &reader{limits: cpmove.DefaultLimits(), seen: map[string]bool{}}
	rd.nameCost = maxHomeCost - 1
	if err := rd.keep("backup/x"); !errors.Is(err, cpmove.ErrLimit) {
		t.Errorf("names past the work budget: %v", err)
	}
}

// What cannot be carried by its name is noted, and the rest moves.
func TestUnusableNamesAreNotedNotRefused(t *testing.T) {
	line := "=passwd=%2A2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19"
	a, made, err := open(t, backup(t,
		file("backup/alice_my-shop.sql", "x"),
		file("backup/alice_semi.sql", "x"), file("backup/alice_semi.conf", "alice_semiu"+line+"&x=a;b\n"),
		file("backup/alice_bad.sql", "x"), file("backup/alice_bad.conf", "alice_badu=passwd=x;y\n"),
		file("backup/alice_own.sql", "x"), file("backup/alice_own.conf", "alice"+line+"\n"),
		dir("domains/Example.org"), file("domains/Example.org/a", "a")))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := made["mysql/alice_my-shop.sql"]; ok {
		t.Error("an unusable dump reached the sink")
	}
	for _, want := range [][2]string{
		{"database", "alice_my-shop.sql is a database dump whose name"},
		{"database", "user alice_badu could not be read"},
		{"database", "user alice has the account's own name"},
		{"domain", "domains/Example.org is not carried"},
	} {
		if !noted(a, want[0], want[1]) {
			t.Errorf("no note %q", want[1])
		}
	}
	for _, not := range []string{"not named after the account", "no user with a password for the database alice_own", "no user with a password for the database alice_bad"} {
		if noted(a, "database", not) {
			t.Errorf("a false note: %q", not)
		}
	}
	if i := slices.IndexFunc(a.Users, func(u cpsource.DatabaseUser) bool { return u.Name == "alice_semiu" }); i < 0 || a.Users[i].Hash != hash {
		t.Errorf("the user whose line has a \";\": %+v", a.Users)
	}
}

// The order of the members does not matter to Open.
func TestOpenTakesDomainsBeforeTheBackupFolder(t *testing.T) {
	a, made, err := open(t, targz(t,
		dir("domains"), dir("domains/example.com"), dir("domains/example.com/public_html"),
		file("domains/example.com/public_html/index.php", "x"), file("domains/.htaccess", "Require ip 192.0.2.1\n"),
		dir("backup"), file("backup/user.conf", "username=alice\ndomain=example.com\n")))
	if err != nil || a.Site.Domain != "example.com" {
		t.Fatalf("%v %+v", err, a)
	}
	if made["home/public_html/index.php"] != "f:x" || made["home/domains/.htaccess"] != "f:Require ip 192.0.2.1\n" {
		t.Errorf("made: %v", made)
	}
}
