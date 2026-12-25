package cpmove

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"sifruno/internal/cpsource"
	"sifruno/internal/sitemodel"
)

// exportHome makes a Sifruno home on disk: public_html with a link, an
// .ssh folder that stays, and a file the export's Owned check refuses.
func exportHome(t *testing.T) *os.Root {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"public_html/index.php":     "<?php echo 'shop';\n",
		"public_html/.htaccess":     "RewriteEngine On\n",
		"public_html/wp-config.php": "<?php define('DB_NAME', 'shop_wp');\n",
		".ssh/authorized_keys":      "this server's keys\n",
		"public_html/not-mine.txt":  "someone else's\n",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("index.php", filepath.Join(dir, "public_html", "home.php")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

func shopExport(t *testing.T) Export {
	cert, key := testCertificate(t)
	dump := "CREATE TABLE `wp_options` (id int);\n"
	return Export{User: "shop", Domain: "example.com", Aliases: []string{"example.net"}, PHP: "8.2", Home: exportHome(t).FS(),
		Owned:          func(name string, _ fs.FileInfo) bool { return !strings.HasSuffix(name, "not-mine.txt") },
		Databases:      []ExportDatabase{{Name: "shop_wp", Size: int64(len(dump)), Dump: strings.NewReader(dump)}},
		Users:          []cpsource.DatabaseUser{{Name: "shop_wp", Hash: testHash2, Grants: []cpsource.Grant{{Database: "shop_wp", Privileges: []string{"ALL PRIVILEGES"}}}}},
		Cron:           []cpsource.CronLine{{Schedule: "*/5 * * * *", Command: "php ~/public_html/wp-cron.php"}},
		CertificatePEM: []byte(cert), KeyPEM: []byte(key), Now: time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)}
}

// The way back: what Write makes, Read reads as the same website.
func TestExportReadsBackAsTheSameWebsite(t *testing.T) {
	var out bytes.Buffer
	if err := Write(context.Background(), &out, shopExport(t)); err != nil {
		t.Fatal(err)
	}
	a, sink, err := readShop(t, out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	s := a.Site
	if s.Account != "shop" || s.Domain != "example.com" || strings.Join(s.Aliases, ",") != "example.net" || !s.WWW || s.PHP.Version != "8.2" || !s.PHP.Exact || s.DocRoot != "public_html" || s.Home != "/home/shop" {
		t.Fatalf("site = %+v", s)
	}
	if len(a.Users) != 1 || a.Users[0].Hash != testHash2 || a.Users[0].Grants[0].Database != "shop_wp" || len(s.Cron) != 1 || s.Certificate == nil || !s.Certificate.HasKey {
		t.Fatalf("users %+v cron %+v cert %+v", a.Users, s.Cron, s.Certificate)
	}
	if sink.files["mysql/shop_wp.sql"] != "CREATE TABLE `wp_options` (id int);\n" || sink.files["home/public_html/index.php"] != "<?php echo 'shop';\n" || sink.links["home/public_html/home.php"] != "index.php" {
		t.Fatalf("files %v links %v", sink.files, sink.links)
	}
	for name := range sink.files {
		if strings.Contains(name, ".ssh") || strings.Contains(name, "not-mine") {
			t.Fatalf("%s was exported", name)
		}
	}
	// An export has no DNS zone, which is told as information, and all else
	// moves.
	if !slices.Equal(s.NotCarried, []sitemodel.Item{{Part: "info", Text: cpsource.ZoneNone}}) {
		t.Fatalf("an export reads back with things that do not move: %+v", s.NotCarried)
	}
}

// Every entry carries owner 0/0 and no owner name: cPanel's pages do not
// say what owner a restore expects (Write's comment), so none is guessed.
func TestExportWritesNoOwner(t *testing.T) {
	var out bytes.Buffer
	if err := Write(context.Background(), &out, shopExport(t)); err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(&out)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(z)
	n := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Fatalf("%s: %d/%d %q/%q", h.Name, h.Uid, h.Gid, h.Uname, h.Gname)
		}
		n++
	}
	if n < 10 {
		t.Fatalf("%d entries", n)
	}
}

func TestExportRefusesWhatItCannotWrite(t *testing.T) {
	for name, change := range map[string]func(*Export){
		"account":    func(e *Export) { e.User = "Shop" },
		"php":        func(e *Export) { e.PHP = "7.3" },
		"other db":   func(e *Export) { e.Databases[0].Name = "other_wp" },
		"key alone":  func(e *Export) { e.CertificatePEM = nil },
		"short dump": func(e *Export) { e.Databases[0].Size += 10 },
		"no home":    func(e *Export) { e.Home = nil },
	} {
		e := shopExport(t)
		change(&e)
		if err := Write(context.Background(), &bytes.Buffer{}, e); !errors.Is(err, ErrExport) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Without a key the certificate stays out too.
	e := shopExport(t)
	e.CertificatePEM, e.KeyPEM = nil, nil
	var out bytes.Buffer
	if err := Write(context.Background(), &out, e); err != nil {
		t.Fatal(err)
	}
	if a, _, err := readShop(t, out.Bytes()); err != nil || a.Site.Certificate != nil {
		t.Fatalf("without a key: %+v %v", a, err)
	}
	if ExportName("shop") != "cpmove-shop.tar.gz" {
		t.Fatal(ExportName("shop"))
	}
}

// grownFS is a home whose index.php grew between the walk and the open,
// as a live site's log or cache file may while it is exported.
type grownFS struct{ fs.FS }

func (g grownFS) ReadLink(name string) (string, error) { return fs.ReadLink(g.FS, name) }
func (g grownFS) Lstat(name string) (fs.FileInfo, error) {
	info, err := fs.Lstat(g.FS, name)
	if err == nil && name == "public_html/index.php" {
		return smallerInfo{info}, nil
	}
	return info, err
}

type smallerInfo struct{ fs.FileInfo }

func (smallerInfo) Size() int64 { return 1 }

// vanishingFS is a home whose public_html lists a file and a folder that
// are gone when the export reaches them, as a live site's cache entries are.
type vanishingFS struct{ fs.FS }

type goneEntry struct {
	name string
	dir  bool
}

func (g goneEntry) Name() string { return g.name }
func (g goneEntry) IsDir() bool  { return g.dir }
func (g goneEntry) Type() fs.FileMode {
	if g.dir {
		return fs.ModeDir
	}
	return 0
}
func (g goneEntry) Info() (fs.FileInfo, error) { return nil, fs.ErrNotExist }

func (v vanishingFS) ReadLink(name string) (string, error) { return fs.ReadLink(v.FS, name) }
func (v vanishingFS) Lstat(name string) (fs.FileInfo, error) {
	if name == "public_html/gone.txt" {
		return nil, fs.ErrNotExist
	}
	if name == "public_html/gone-cache" {
		return fs.Lstat(v.FS, "public_html")
	}
	return fs.Lstat(v.FS, name)
}
func (v vanishingFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == "public_html/gone-cache" {
		return nil, fs.ErrNotExist
	}
	entries, err := fs.ReadDir(v.FS, name)
	if name == "public_html" {
		entries = append(entries, goneEntry{"gone-cache", true}, goneEntry{"gone.txt", false})
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	}
	return entries, err
}

// An entry removed between the listing of its folder and its read is left
// out; the rest of the home is written.
func TestExportLeavesOutWhatIsGone(t *testing.T) {
	e := shopExport(t)
	e.Home = vanishingFS{e.Home}
	var out bytes.Buffer
	if err := Write(context.Background(), &out, e); err != nil {
		t.Fatal(err)
	}
	_, sink, err := readShop(t, out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if sink.files["home/public_html/index.php"] != "<?php echo 'shop';\n" {
		t.Fatalf("files %v", sink.files)
	}
	for name := range sink.files {
		if strings.Contains(name, "gone") {
			t.Fatalf("%s was written", name)
		}
	}
}

// A file whose size changed after the walk saw it is written as it is when
// opened, so a live site's export does not stop at its first busy file.
func TestExportWritesAFileAsOpened(t *testing.T) {
	e := shopExport(t)
	e.Home = grownFS{e.Home}
	var out bytes.Buffer
	if err := Write(context.Background(), &out, e); err != nil {
		t.Fatal(err)
	}
	_, sink, err := readShop(t, out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if sink.files["home/public_html/index.php"] != "<?php echo 'shop';\n" {
		t.Fatalf("index.php = %q", sink.files["home/public_html/index.php"])
	}
}
