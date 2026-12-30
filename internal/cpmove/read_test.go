package cpmove

import (
	"archive/tar"
	"bufio"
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
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"sifruno/internal/cpsource"
	"sifruno/internal/sitemodel"
)

// memSink keeps what Read extracts, and refuses a name that is not a clean
// relative path, so a test fails if Read ever hands one over.
type memSink struct {
	t     testing.TB
	dirs  map[string]fs.FileMode
	files map[string]string
	modes map[string]fs.FileMode
	links map[string]string
}

func newMemSink(t testing.TB) *memSink {
	return &memSink{t: t, dirs: map[string]fs.FileMode{}, files: map[string]string{}, modes: map[string]fs.FileMode{}, links: map[string]string{}}
}

func (m *memSink) check(name string) {
	if name == "" || strings.HasPrefix(name, "/") || filepath.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "/../") {
		m.t.Fatalf("Read handed the sink an unsafe name %q", name)
	}
}
func (m *memSink) Dir(name string, mode fs.FileMode) error {
	m.check(name)
	m.dirs[name] = mode
	return nil
}
func (m *memSink) File(name string, mode fs.FileMode, r io.Reader) error {
	m.check(name)
	b, err := io.ReadAll(r)
	m.files[name], m.modes[name] = string(b), mode
	return err
}
func (m *memSink) Symlink(name, target string) error {
	m.check(name)
	m.links[name] = target
	return nil
}

const (
	testHash  = "*ABABABABABABABABABABABABABABABABABABABAB"
	testHash2 = "*CDCDCDCDCDCDCDCDCDCDCDCDCDCDCDCDCDCDCDCD"
)

// tarOf and gzipOf are syntheticTar and syntheticGzip for fuzz targets too.
func tarOf(t testing.TB, entries ...syntheticEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, e := range entries {
		h := e.h
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(e.payload))
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.payload)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func gzipOf(t testing.TB, b []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	if _, err := z.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func dir(name string) syntheticEntry {
	return syntheticEntry{h: tar.Header{Name: name, Typeflag: tar.TypeDir, Mode: 0755}}
}
func file(name, payload string) syntheticEntry {
	return syntheticEntry{h: tar.Header{Name: name, Mode: 0644}, payload: payload}
}
func link(name, target string) syntheticEntry {
	return syntheticEntry{h: tar.Header{Name: name, Typeflag: tar.TypeSymlink, Linkname: target, Mode: 0777}}
}

// testCertificate makes a certificate and key for example.com at test
// time, so no key lives in the repository.
func testCertificate(t testing.TB) (certPEM, keyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "example.com"}, Issuer: pkix.Name{CommonName: "Test CA"},
		DNSNames: []string{"example.com", "www.example.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k}))
}

// shopArchive is a synthetic cpmove-shop.tar.gz in the layout cPanel's
// "Backup Tarball Contents" page describes; extra entries go at the end.
func shopArchive(t testing.TB, extra ...syntheticEntry) []byte {
	t.Helper()
	cert, key := testCertificate(t)
	p := "cpmove-shop/"
	entries := []syntheticEntry{
		dir(p),
		file(p+"version", "pkgacct version: 10\narchive version: 4\n"),
		dir(p + "cp/"),
		file(p+"cp/shop", "DNS=example.com\nDNS1=example.net\nPLAN=default\nUSER=shop\nSTARTDATE=1700000000\n"),
		dir(p + "userdata/"),
		file(p+"userdata/main", "---\naddon_domains: {}\nmain_domain: example.com\nparked_domains:\n  - example.net\nsub_domains:\n  - blog.example.com\n"),
		file(p+"userdata/example.com", "---\ndocumentroot: /home/shop/public_html\ngroup: shop\nhomedir: /home/shop\nip: 192.0.2.10\nphpversion: ea-php82\nserveralias: mail.example.com www.example.com\nservername: example.com\nuser: shop\n"),
		file(p+"userdata/blog.example.com", "---\ndocumentroot: /home/shop/blog\nservername: blog.example.com\nuser: shop\n"),
		dir(p + "cron/"),
		file(p+"cron/shop", "MAILTO=\"\"\n*/5 * * * * /usr/local/bin/php -q /home/shop/public_html/wp-cron.php\n"),
		file(p+"mysql.sql", "GRANT USAGE ON *.* TO 'shop'@'localhost' IDENTIFIED BY PASSWORD '"+testHash+"';\n"+
			"GRANT ALL PRIVILEGES ON `shop\\_%`.* TO 'shop'@'localhost';\n"+
			// MariaDB 10.4 and later quote the user and host with backticks.
			"GRANT USAGE ON *.* TO `shop_wp`@`localhost` IDENTIFIED BY PASSWORD '"+testHash2+"';\n"+
			"GRANT ALL PRIVILEGES ON `shop\\_wp`.* TO `shop_wp`@`localhost`;\n"+
			"GRANT SELECT, INSERT ON `shop\\_wp`.* TO 'shop_wp'@'%';\n"),
		dir(p + "mysql/"),
		file(p+"mysql/shop_wp.create", "CREATE DATABASE `shop_wp`;\n"),
		file(p+"mysql/shop_wp.sql", "CREATE TABLE `wp_options` (id int);\nINSERT INTO `wp_options` VALUES (1);\n"),
		dir(p + "apache_tls/"),
		file(p+"apache_tls/example.com", key+cert),
		dir(p + "dnszones/"),
		file(p+"dnszones/example.com.db", "$ORIGIN example.com.\n"),
		file(p+"shadow", "not read\n"),
		dir(p + "homedir/"),
		dir(p + "homedir/public_html/"),
		file(p+"homedir/public_html/index.php", "<?php echo 'shop';\n"),
		file(p+"homedir/public_html/.htaccess", "php_value memory_limit 256M\nRewriteEngine On\n"),
		{h: tar.Header{Name: p + "homedir/public_html/run.sh", Mode: 0o4755}, payload: "#!/bin/sh\n"},
		link(p+"homedir/www", "public_html"),
		link(p+"homedir/public_html/home.php", "index.php"),
		dir(p + "homedir/mail/"),
		file(p+"homedir/mail/inbox", "mail stays\n"),
		dir(p + "homedir/.ssh/"),
		file(p+"homedir/.ssh/authorized_keys", "old keys stay\n"),
	}
	return gzipOf(t, tarOf(t, append(entries, extra...)...))
}

func readShop(t testing.TB, b []byte) (*Archive, *memSink, error) {
	t.Helper()
	sink := newMemSink(t)
	a, err := Read(context.Background(), bytes.NewReader(b), DefaultLimits(), sink)
	return a, sink, err
}

func TestReadCPanelBackup(t *testing.T) {
	a, sink, err := readShop(t, shopArchive(t))
	if err != nil {
		t.Fatal(err)
	}
	s := a.Site
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	if s.Source != sitemodel.SourceArchive || s.Account != "shop" || s.Domain != "example.com" || !s.WWW || s.DocRoot != "public_html" {
		t.Fatalf("site = %+v", s)
	}
	if strings.Join(s.Aliases, ",") != "example.net" || s.PHP.Source != "ea-php82" || s.PHP.Version != "8.2" || !s.PHP.Exact {
		t.Fatalf("aliases %v php %+v", s.Aliases, s.PHP)
	}
	if len(s.Databases) != 1 || s.Databases[0].Name != "shop_wp" || s.Databases[0].Dump != "mysql/shop_wp.sql" {
		t.Fatalf("databases = %+v", s.Databases)
	}
	if len(a.Users) != 1 || a.Users[0].Name != "shop_wp" || a.Users[0].Hash != testHash2 || len(a.Users[0].Grants) != 1 || a.Users[0].Grants[0].Privileges[0] != "ALL PRIVILEGES" {
		t.Fatalf("users = %+v", a.Users)
	}
	if len(s.Users) != 1 || !s.Users[0].HasHash {
		t.Fatalf("model users = %+v", s.Users)
	}
	if len(s.Cron) != 1 || s.Cron[0].Schedule != "*/5 * * * *" {
		t.Fatalf("cron = %+v", s.Cron)
	}
	if len(s.PHP.Settings) != 1 || s.PHP.Settings[0].Name != "memory_limit" {
		t.Fatalf("php settings = %+v", s.PHP.Settings)
	}
	if s.Certificate == nil || !s.Certificate.HasKey || strings.Join(s.Certificate.Domains, ",") != "example.com,www.example.com" || len(a.CertificatePEM) == 0 || len(a.KeyPEM) == 0 {
		t.Fatalf("certificate = %+v", s.Certificate)
	}
	// What the sink got: the home's site files and the dump; mail and
	// .ssh stay; www is a link inside the home; setuid is dropped.
	var names []string
	for n := range sink.files {
		names = append(names, n)
	}
	sort.Strings(names)
	if got := strings.Join(names, " "); got != "home/public_html/.htaccess home/public_html/index.php home/public_html/run.sh mysql/shop_wp.sql" {
		t.Fatalf("files = %s", got)
	}
	if sink.modes["home/public_html/run.sh"] != 0o755 {
		t.Fatalf("run.sh mode = %o", sink.modes["home/public_html/run.sh"])
	}
	if sink.links["home/public_html/home.php"] != "index.php" || len(sink.links) != 1 {
		t.Fatalf("links = %v", sink.links)
	}
	// The model says what does not move.
	var texts []string
	for _, item := range s.NotCarried {
		texts = append(texts, item.Part+": "+item.Text)
	}
	joined := strings.Join(texts, "\n")
	for _, want := range []string{"mail: ", "info: " + cpsource.ZoneKept, "domain: The sub-domain or addon domain blog.example.com", "database: The database user shop is the cPanel account's own", "database: A grant of shop_wp from hosts other than localhost", "cron: A scheduled-job line was not copied: a variable line"} {
		if !strings.Contains(joined, want) {
			t.Errorf("not carried lacks %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, testHash) || strings.Contains(joined, "not read") {
		t.Fatal("the model quotes a hash or the shadow file")
	}
	if a.Zone != "$ORIGIN example.com.\n" || strings.Contains(joined, "$ORIGIN") {
		t.Fatalf("zone = %q", a.Zone)
	}
}

// The main domain's zone file is kept as text, wherever it stands in the
// archive. One that cannot be kept never stops the read: the model says why.
// A backup without one is an ordinary backup, so that is told, not noted.
func TestReadKeepsTheMainDomainsZone(t *testing.T) {
	const zone = "$TTL 14400\n@ IN SOA ns1.example.net. root.example.net. 1 2 3 4 5\nmail IN A 192.0.2.10\n"
	account := []syntheticEntry{file("cpmove-shop/cp/shop", "DNS=example.com\n"), file("cpmove-shop/userdata/main", "main_domain: example.com\n")}
	other := file("cpmove-shop/dnszones/example.net.db", "other\n")
	db := func(text string) syntheticEntry { return file("cpmove-shop/dnszones/example.com.db", text) }
	full := strings.Repeat("; "+strings.Repeat("x", 1021)+"\n", cpsource.MaxZone>>10)
	many := []syntheticEntry{}
	for i := range 20 {
		many = append(many, file(fmt.Sprintf("cpmove-shop/dnszones/d%d.test.db", i), full))
	}
	for _, c := range []struct {
		name    string
		entries []syntheticEntry
		want    string
		note    string
	}{
		{"after the account's file", append(slices.Clone(account), other, db(zone)), zone, "info: " + cpsource.ZoneKept},
		{"before the account's file", append([]syntheticEntry{other, db(zone)}, account...), zone, "info: " + cpsource.ZoneKept},
		{"of the largest size", append([]syntheticEntry{db(full)}, account...), full, "info: " + cpsource.ZoneKept},
		{"too large", append([]syntheticEntry{db(full + "x")}, account...), "", "dns: The old DNS zone's records are not kept with this move: it is larger than 256 KiB."},
		{"behind the zones of many domains", append(append(many, db(zone)), account...), "", "dns: The old DNS zone's records are not kept with this move: it is larger than 256 KiB."},
		{"with a byte that is not text", append([]syntheticEntry{db("a TXT \"\xff\"\n")}, account...), "a TXT \"\uFFFD\"\n", "info: " + cpsource.ZoneKept},
		{"empty", append([]syntheticEntry{db(" \n")}, account...), "", "dns: The old DNS zone's records are not kept with this move: the zone file in the backup is empty."},
		{"another domain's", append([]syntheticEntry{other}, account...), "", "info: " + cpsource.ZoneNone},
		{"a link", append([]syntheticEntry{link("cpmove-shop/dnszones/example.com.db", "/etc/shadow")}, account...), "", "info: " + cpsource.ZoneNone},
		{"an empty folder", append([]syntheticEntry{dir("cpmove-shop/dnszones/")}, account...), "", "info: " + cpsource.ZoneNone},
		{"no folder", account, "", "info: " + cpsource.ZoneNone},
	} {
		a, err := Read(context.Background(), bytes.NewReader(tarOf(t, c.entries...)), DefaultLimits(), newMemSink(t))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		note := ""
		for _, item := range a.Site.NotCarried {
			note += item.Part + ": " + item.Text
		}
		if a.Zone != c.want || !strings.HasPrefix(note, c.note) {
			t.Errorf("%s: zone of %d bytes, note %q", c.name, len(a.Zone), note)
		}
	}
}

func TestReadRefusesUnsafeArchives(t *testing.T) {
	p := "cpmove-shop/"
	cases := map[string]struct {
		archive []byte
		want    error
	}{
		"traversal":         {shopArchive(t, file(p+"homedir/../../../etc/cron.d/x", "x")), ErrArchive},
		"absolute":          {shopArchive(t, file("/etc/passwd", "x")), ErrArchive},
		"other top folder":  {shopArchive(t, file("cpmove-other/homedir/x", "x")), ErrArchive},
		"duplicate":         {shopArchive(t, file(p+"homedir/public_html/index.php", "again")), ErrArchive},
		"metadata too big":  {shopArchive(t, file(p+"userdata/huge.example.com", strings.Repeat("a", maxMetadataFile+1))), ErrLimit},
		"not a cpmove file": {gzipOf(t, tarOf(t, dir("site/"), file("site/index.php", "x"))), ErrNotCPMove},
		"no cp file":        {gzipOf(t, tarOf(t, dir("cpmove-shop/"), file("cpmove-shop/version", "pkgacct version: 10\n"))), ErrNotCPMove},
		"cp user differs":   {gzipOf(t, tarOf(t, file("cpmove-shop/cp/other", "DNS=example.com\n"))), ErrNotCPMove},
		"bad account name":  {gzipOf(t, tarOf(t, file("cpmove-Shop/cp/Shop", "DNS=example.com\n"))), ErrNotCPMove},
	}
	for name, c := range cases {
		if _, _, err := readShop(t, c.archive); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", name, err, c.want)
		}
	}
}

// A .htaccess that the tar holds as a second name of another file would be
// left out, and the folder it protects would arrive open: the read stops and
// names it. One that was never in force for the website stops nothing.
func TestReadRefusesHardLinkedRules(t *testing.T) {
	p := "cpmove-shop/homedir/"
	second := func(name string) syntheticEntry {
		return syntheticEntry{h: tar.Header{Name: p + name, Typeflag: tar.TypeLink, Linkname: p + "public_html/index.php"}}
	}
	for _, name := range []string{".htaccess", "public_html/blog/.htaccess", "public_html/staff/.htaccess"} {
		_, _, err := readShop(t, shopArchive(t, second(name)))
		var hard *HardLinkError
		if !errors.As(err, &hard) || hard.Name != name || !errors.Is(err, ErrArchive) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := readShop(t, shopArchive(t, second("old-copy/.htaccess"), second("public_html/x.htaccess"))); err != nil {
		t.Errorf("rules that were not in force: %v", err)
	}
}

func TestReadLeavesOutLinksAndSpecialFiles(t *testing.T) {
	p := "cpmove-shop/homedir/"
	a, sink, err := readShop(t, shopArchive(t,
		link(p+"public_html/passwd", "../../../../etc/passwd"),
		link(p+"public_html/abs", "/etc/shadow"),
		link(p+"up", ".."),
		syntheticEntry{h: tar.Header{Name: p + "public_html/hard", Typeflag: tar.TypeLink, Linkname: "cpmove-shop/homedir/public_html/index.php"}},
		syntheticEntry{h: tar.Header{Name: p + "fifo", Typeflag: tar.TypeFifo, Mode: 0644}},
		syntheticEntry{h: tar.Header{Name: p + "dev", Typeflag: tar.TypeChar, Mode: 0644, Devmajor: 1, Devminor: 3}},
		link(p+"public_html/up", "../public_html"),
	))
	if err != nil {
		t.Fatal(err)
	}
	// A link outside the home is never made; the caller learns of it from
	// Links, as every link, and decides (a move refuses it).
	if len(sink.links) != 2 || sink.links["home/public_html/up"] != "../public_html" {
		t.Fatalf("links = %v", sink.links)
	}
	for _, name := range []string{"public_html/passwd", "public_html/abs", "up"} {
		if l, ok := linkNamed(a, name); !ok || l.Problem != LinkOutside {
			t.Errorf("%s: %+v %v", name, l, ok)
		}
	}
	var texts []string
	for _, item := range a.Site.NotCarried {
		if item.Part == "file" {
			texts = append(texts, item.Where+": "+item.Text)
		}
	}
	joined := strings.Join(texts, "\n")
	for _, want := range []string{"public_html/hard: ", "fifo: ", "dev: "} {
		if !strings.Contains(joined, want) {
			t.Errorf("not carried lacks %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "passwd") || strings.Contains(joined, "abs") {
		t.Errorf("a link outside the home reads as not carried, so the move would go on without it:\n%s", joined)
	}
}

func linkNamed(a *Archive, name string) (Link, bool) {
	for _, l := range a.Links {
		if l.Name == name {
			return l, true
		}
	}
	return Link{}, false
}

// Every link in the home is followed among the archive's own entries, one
// part at a time as the kernel follows a path once the home is copied:
// through other links, with ".." taken from where a link really leads, so
// a link the text alone shows inside the home can still lead out of it.
func TestReadFollowsTheHomesLinks(t *testing.T) {
	p := "cpmove-shop/homedir/"
	chain := []syntheticEntry{}
	for i := range 41 {
		chain = append(chain, link(p+"public_html/long"+strconv.Itoa(i), "long"+strconv.Itoa(i+1)))
	}
	a, sink, err := readShop(t, shopArchive(t, append([]syntheticEntry{
		dir(p + "public_html/assets/"),
		dir(p + "public_html/assets/img/"),
		file(p+"public_html/assets/img/logo.png", "png"),
		link(p+"public_html/images", "assets/img"),
		dir(p + "public_html/staff/"),
		file(p+"public_html/staff/.htaccess", "Require all denied\n"),
		link(p+"public_html/team", "staff"),
		link(p+"public_html/etc", "/etc"),
		link(p+"public_html/hop1", "hop2"),
		link(p+"public_html/hop2", "hop3"),
		link(p+"public_html/hop3", "/etc"),
		link(p+"public_html/c1", "c2"),
		link(p+"public_html/c2", "assets/img/"),
		link(p+"public_html/home", ".."),
		link(p+"public_html/parent", "home/.."),
		link(p+"public_html/gone", "missing.txt"),
		link(p+"public_html/mail", "../mail/inbox"),
		link(p+"public_html/l1", "l2"),
		link(p+"public_html/l2", "l1"),
		link(p+"public_html/notdir", "index.php/x"),
		// Its text climbs out, so it is never made, though through c2 it
		// would lead back in: the copy will not hold it.
		link(p+"public_html/unmade", "c2/../../.."),
		dir(p + "data/"),
		link(p+"data/shared", "../public_html/assets"),
	}, chain...)...))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Link{
		"public_html/images":   {Target: "assets/img", To: "public_html/assets/img", Folder: true},
		"public_html/team":     {Target: "staff", To: "public_html/staff", Folder: true, Holds: true},
		"public_html/etc":      {Target: "/etc", Problem: LinkOutside},
		"public_html/hop1":     {Target: "hop2", Problem: LinkOutside},
		"public_html/c1":       {Target: "c2", To: "public_html/assets/img", Folder: true},
		"public_html/home":     {Target: "..", To: ".", Folder: true, Holds: true},
		"public_html/parent":   {Target: "home/..", Problem: LinkOutside},
		"public_html/gone":     {Target: "missing.txt", Problem: LinkMissing},
		"public_html/mail":     {Target: "../mail/inbox", Problem: LinkMissing},
		"public_html/l1":       {Target: "l2", Problem: LinkLoop},
		"public_html/long0":    {Target: "long1", Problem: LinkLoop},
		"public_html/notdir":   {Target: "index.php/x", Problem: LinkMissing},
		"public_html/unmade":   {Target: "c2/../../..", Problem: LinkOutside},
		"public_html/home.php": {Target: "index.php", To: "public_html/index.php"},
		"data/shared":          {Target: "../public_html/assets", To: "public_html/assets", Folder: true},
	}
	for name, w := range want {
		w.Name = name
		if got, ok := linkNamed(a, name); !ok || got != w {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, w)
		}
	}
	// Every link of the home, carried or not (www is a part Read leaves
	// out), in name order.
	if got := len(a.Links); got != 18+41 {
		t.Errorf("%d links", got)
	}
	for i := 1; i < len(a.Links); i++ {
		if a.Links[i-1].Name >= a.Links[i].Name {
			t.Fatalf("links out of order: %s, %s", a.Links[i-1].Name, a.Links[i].Name)
		}
	}
	// Each link inside the home's text is still made, as before; the move
	// decides from Links which it carries.
	if sink.links["home/public_html/images"] != "assets/img" || sink.links["home/public_html/parent"] != "home/.." {
		t.Fatalf("sink links %v", sink.links)
	}
	if _, ok := sink.links["home/public_html/etc"]; ok {
		t.Fatal("a link to /etc was made")
	}
}

// No filesystem's tar holds an entry below one of its own links, and
// writing one would follow the link: Read stops at it, naming both, before
// the sink sees the entry.
func TestReadRefusesAnEntryBelowALink(t *testing.T) {
	p := "cpmove-shop/homedir/"
	for name, entries := range map[string][]syntheticEntry{
		"file below":        {link(p+"public_html/inner", "../public_html"), file(p+"public_html/inner/through.txt", "x")},
		"folder below":      {link(p+"public_html/inner", "assets"), dir(p + "public_html/inner/deep/")},
		"below a link deep": {link(p+"public_html/inner", "assets"), file(p+"public_html/inner/a/b/c.txt", "x")},
		"below one outside": {link(p+"public_html/inner", "/etc"), file(p+"public_html/inner/cron.d/x", "x")},
		"link below a link": {link(p+"public_html/inner", "/tmp"), link(p+"public_html/inner/x", "/etc")},
	} {
		_, sink, err := readShop(t, shopArchive(t, entries...))
		var below *LinkError
		if !errors.As(err, &below) || !errors.Is(err, ErrArchive) || below.Link != "public_html/inner" || !strings.HasPrefix(below.Entry, "public_html/inner/") {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for n := range sink.files {
			if strings.HasPrefix(n, "home/public_html/inner/") {
				t.Errorf("%s: the sink got %s", name, n)
			}
		}
	}
	// The other order: a folder the archive's entries need, then a link of
	// the same name.
	_, _, err := readShop(t, shopArchive(t, file(p+"public_html/later/x.txt", "x"), link(p+"public_html/later", "/etc")))
	var below *LinkError
	if !errors.As(err, &below) || below.Link != "public_html/later" {
		t.Fatalf("a link where a folder was: %v", err)
	}
}

// A Sifruno site's www. alias comes back in its backup file as a parked
// domain (Write's userdata/main): it is the site's www form, as cPanel's
// serveralias says it, not another domain to add.
func TestReadTakesAParkedWWWAsTheSitesWWWForm(t *testing.T) {
	p := "cpmove-shop/"
	a, _, err := readShop(t, gzipOf(t, tarOf(t,
		dir(p),
		file(p+"cp/shop", "DNS=example.com\nUSER=shop\n"),
		file(p+"userdata/main", "---\naddon_domains: {}\nmain_domain: example.com\nparked_domains:\n  - www.example.com\n  - example.net\nsub_domains: []\n"),
		file(p+"userdata/example.com", "---\ndocumentroot: /home/shop/public_html\nhomedir: /home/shop\nservername: example.com\nuser: shop\n"),
		dir(p+"homedir/"),
		dir(p+"homedir/public_html/"),
	)))
	if err != nil {
		t.Fatal(err)
	}
	if !a.Site.WWW || strings.Join(a.Site.Aliases, ",") != "example.net" {
		t.Fatalf("www %v aliases %v", a.Site.WWW, a.Site.Aliases)
	}
	// The way back: a site with the alias reads back with its www form.
	e := shopExport(t)
	e.Aliases = []string{"www.example.com", "example.net"}
	var out bytes.Buffer
	if err := Write(context.Background(), &out, e); err != nil {
		t.Fatal(err)
	}
	if a, _, err = readShop(t, out.Bytes()); err != nil || !a.Site.WWW || strings.Join(a.Site.Aliases, ",") != "example.net" {
		t.Fatalf("round trip: %+v %v", a, err)
	}
}

// A hostile file's links cost a bounded time and its folders a bounded
// memory: a link whose text starts with another such link would otherwise
// copy a growing list on each of its 40 hops, and deep names with folders
// the file does not list would add a folder to the model per level.
func TestReadBoundsLinkWork(t *testing.T) {
	p := "cpmove-shop/homedir/"
	text := "l" + strings.Repeat("/.", 2000)
	bomb := []syntheticEntry{link(p+"l", text)}
	for i := range 300 {
		bomb = append(bomb, link(p+"b"+strconv.Itoa(i), text))
	}
	// A few such links are each a loop; the work of all of them together
	// is bounded, so 300 stop the read.
	a, _, err := readShop(t, shopArchive(t, bomb[:5]...))
	if err != nil {
		t.Fatal(err)
	}
	if l, _ := linkNamed(a, "b3"); l.Problem != LinkLoop {
		t.Fatalf("b3: %+v", l)
	}
	if _, _, err := readShop(t, shopArchive(t, bomb...)); !errors.Is(err, ErrLimit) {
		t.Fatalf("300 such links: %v", err)
	}

	var deep []syntheticEntry
	for i := range 30 {
		deep = append(deep, file(p+"d"+strconv.Itoa(i)+strings.Repeat("/a", 100)+"/x.txt", "x"))
	}
	few := DefaultLimits()
	few.MaxEntries = 1000
	if _, err := Read(context.Background(), bytes.NewReader(shopArchive(t, deep...)), few, newMemSink(t)); !errors.Is(err, ErrLimit) {
		t.Fatalf("3000 folders the file does not list, for 1000 entries: %v", err)
	}
	if _, err := Read(context.Background(), bytes.NewReader(shopArchive(t, deep[:5]...)), few, newMemSink(t)); err != nil {
		t.Fatalf("500 such folders: %v", err)
	}
}

// streamOf writes a backup file of the shop account whose home holds n
// entries that entry makes (nil: none), as a tar stream, while Read reads
// it: a file of the largest size Read takes is never held whole.
func streamOf(t *testing.T, n int, entry func(i int) syntheticEntry) io.Reader {
	t.Helper()
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		write := func(e syntheticEntry) error {
			if e.h.Typeflag == 0 {
				e.h.Typeflag = tar.TypeReg
			}
			if e.h.Typeflag == tar.TypeReg {
				e.h.Size = int64(len(e.payload))
			}
			if err := tw.WriteHeader(&e.h); err != nil {
				return err
			}
			_, err := io.WriteString(tw, e.payload)
			return err
		}
		p := "cpmove-shop/"
		for _, e := range []syntheticEntry{dir(p), file(p+"cp/shop", "DNS=example.com\nUSER=shop\n"), dir(p + "homedir/")} {
			if err := write(e); err != nil {
				pw.CloseWithError(err)
				return
			}
		}
		for i := range n {
			if err := write(entry(i)); err != nil {
				// Read stopped early: the rest is not wanted.
				pw.CloseWithError(err)
				return
			}
		}
		pw.CloseWithError(tw.Close())
	}()
	t.Cleanup(func() { pr.Close() })
	return pr
}

// Every name in a backup file costs work for each of its bytes and parts:
// the read checks it, keeps it and places it in the home's model, and
// follows each link. All of it is charged to the model's budget, so a
// file of the most entries with the longest or deepest names stops after a
// bounded amount of work (before, 100,000 names 2,000 folders deep took
// some 25 seconds of CPU), while a large real home fits with room to
// spare. This measures the model's units, not time.
func TestReadChargesEveryName(t *testing.T) {
	p := "cpmove-shop/homedir/"
	deep := strings.Repeat("a/", 2000)
	n := DefaultLimits().MaxEntries - 3
	// Each of these names is charged at least its bytes, in the read's
	// check and again where the model places it, so a budget of B units
	// reads fewer than B/8,000 of them; a smaller budget shows it as well
	// as maxReadCost does, in less time.
	const budget = 1 << 22
	for name, entry := range map[string]func(int) syntheticEntry{
		"2,000 folders deep": func(i int) syntheticEntry { return file(p+deep+"x"+strconv.Itoa(i), "") },
		"4 KiB in one part":  func(i int) syntheticEntry { return file(p+strings.Repeat("b", 4000)+strconv.Itoa(i), "") },
		"new deep folders":   func(i int) syntheticEntry { return file(p+"u"+strconv.Itoa(i)+"/"+deep[:3980]+"x", "") },
		"long link texts": func(i int) syntheticEntry {
			return link(p+deep[:3000]+"l"+strconv.Itoa(i), strings.Repeat("../", 1300)+"x")
		},
	} {
		sink := newMemSink(t)
		h := NewHome(2*DefaultLimits().MaxEntries, budget)
		_, err := read(context.Background(), streamOf(t, n, entry), DefaultLimits(), sink, h)
		if !errors.Is(err, ErrLimit) {
			t.Fatalf("%s: %v", name, err)
		}
		// One name's charge past the budget at most: the read stops there.
		if h.cost > budget+nameCost(strings.Repeat("a/", 2048)) {
			t.Errorf("%s: %d units for a budget of %d", name, h.cost, budget)
		}
		if got := len(sink.files) + len(sink.links); got > budget/8000 {
			t.Errorf("%s: %d entries read before the budget ran out", name, got)
		}
	}

	// A large real home: the most entries a file may hold, names some 150
	// bytes long and ten folders deep, half of them files and half links to
	// those files, uses well under half of the budget.
	folder := "public_html/wp-content/uploads/sites/2024/05/gallery/images/thumbs/"
	h := NewHome(2*DefaultLimits().MaxEntries, maxReadCost)
	a, err := read(context.Background(), streamOf(t, n, func(i int) syntheticEntry {
		at := p + folder + "set-" + strconv.Itoa(i/1000) + "/"
		if i%2 == 1 {
			return link(at+"photo-"+strconv.Itoa(i)+"-latest.jpg", "photo-"+strconv.Itoa(i-1)+"-1024x768.jpg")
		}
		return file(at+"photo-"+strconv.Itoa(i)+"-1024x768.jpg", "")
	}), DefaultLimits(), newMemSink(t), h)
	if err != nil || len(a.Links) != n/2 {
		t.Fatalf("a large home: %v", err)
	}
	if h.cost > maxReadCost/2 {
		t.Fatalf("a large home costs %d units of %d", h.cost, maxReadCost)
	}
	t.Logf("a large home: %d units of %d", h.cost, maxReadCost)
}

// An account's mail is one file per message, and Read makes nothing of it:
// it does not count as the website's entries, which are read and made as
// from a file without mail. What is left out has bounds of its own.
func TestReadCountsMailApart(t *testing.T) {
	p := "cpmove-shop/homedir/"
	few := DefaultLimits()
	few.MaxEntries = 40
	message := func(i int) syntheticEntry {
		return file(p+"mail/example.com/info/cur/"+strconv.Itoa(i)+".M1P1.old:2,S", "Subject: x\n\nx\n")
	}
	mailbox := func(n int) []byte {
		var entries []syntheticEntry
		for i := range n {
			entries = append(entries, message(i))
		}
		return shopArchive(t, entries...)
	}
	want, wantSink, err := readShop(t, shopArchive(t, message(0)))
	if err != nil {
		t.Fatal(err)
	}
	sink := newMemSink(t)
	got, err := Read(context.Background(), bytes.NewReader(mailbox(700)), few, sink)
	if err != nil {
		t.Fatalf("700 messages beside a website of under 40 entries: %v", err)
	}
	// Each file made here has a certificate of its own.
	for _, a := range []*Archive{got, want} {
		a.CertificatePEM, a.KeyPEM, a.Site.Certificate = nil, nil, nil
	}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(sink.files, wantSink.files) || !reflect.DeepEqual(sink.links, wantSink.links) {
		t.Fatal("the messages changed what was read")
	}
	if _, err := Read(context.Background(), bytes.NewReader(mailbox(skippedRatio*few.MaxEntries+1)), few, newMemSink(t)); !errors.Is(err, ErrLimit) {
		t.Fatalf("messages past their own bound: %v", err)
	}
	// The website's own files count as before, whatever their folder's name.
	for _, folder := range []string{"public_html/mail/", "mailer/", "public_html/logs/"} {
		var entries []syntheticEntry
		for i := range few.MaxEntries {
			entries = append(entries, file(p+folder+strconv.Itoa(i), "x"))
		}
		if _, err := Read(context.Background(), bytes.NewReader(shopArchive(t, entries...)), few, newMemSink(t)); !errors.Is(err, ErrLimit) {
			t.Errorf("%s: %v", folder, err)
		}
	}
	// A name below mail that leads elsewhere is refused all the same.
	if _, _, err := readShop(t, shopArchive(t, file(p+"mail/../public_html/x.php", "x"))); !errors.Is(err, ErrArchive) {
		t.Fatalf("a name out of the mail folder: %v", err)
	}
	// Names of the most parts run into the bound on their work, long before
	// two million of them are read.
	read := 0
	_, err = Read(context.Background(), streamOf(t, 40_000, func(i int) syntheticEntry {
		read = i
		return file(p+"mail/"+strings.Repeat("a/", 2000)+strconv.Itoa(i), "")
	}), DefaultLimits(), newMemSink(t))
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("deep names in the mail folder: %v after %d", err, read)
	}
}

// A home built from another listing with Add follows its links as Read
// does from a backup file's entries, and takes only clean names in an order
// a real folder gives.
func TestHomeFromAListing(t *testing.T) {
	p := "cpmove-shop/homedir/"
	a, _, err := readShop(t, shopArchive(t,
		dir(p+"public_html/staff/"), file(p+"public_html/staff/.htaccess", "Require all denied\n"),
		link(p+"public_html/team", "staff"), link(p+"public_html/etc", "/etc"), link(p+"data", "public_html/team/..")))
	if err != nil {
		t.Fatal(err)
	}
	h := NewHome(1000, maxReadCost)
	for _, e := range []struct {
		name   string
		kind   EntryKind
		target string
	}{
		{"public_html", EntryFolder, ""}, {"public_html/index.php", EntryFile, ""}, {"public_html/.htaccess", EntryFile, ""},
		{"public_html/run.sh", EntryFile, ""}, {"public_html/home.php", EntryLink, "index.php"},
		{"public_html/staff", EntryFolder, ""}, {"public_html/staff/.htaccess", EntryFile, ""},
		{"public_html/team", EntryLink, "staff"}, {"public_html/etc", EntryLink, "/etc"}, {"data", EntryLink, "public_html/team/.."},
	} {
		if err := h.Add(e.name, e.kind, e.target); err != nil {
			t.Fatalf("%s: %v", e.name, err)
		}
	}
	links, err := h.Links(context.Background())
	if err != nil || !slices.Equal(links, a.Links) {
		t.Fatalf("listing\n %+v\nbackup file\n %+v %v", links, a.Links, err)
	}
	for _, bad := range []string{"", ".", "/etc", "./x", "a//b", "a/../b", "a/", "public_html/team/x"} {
		h := NewHome(1000, maxReadCost)
		if h.Add("public_html/team", EntryLink, "staff") != nil {
			t.Fatal("a link")
		}
		var below *LinkError
		if err := h.Add(bad, EntryFile, ""); !errors.Is(err, ErrArchive) || (bad == "public_html/team/x") != errors.As(err, &below) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	h = NewHome(2, maxReadCost)
	if err := h.Add("a", EntryFile, ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Add("b", EntryFile, ""); !errors.Is(err, ErrLimit) {
		t.Fatalf("past the names a home may hold: %v", err)
	}
}

func TestReadBounds(t *testing.T) {
	small := DefaultLimits()
	small.MaxFileBytes = 1 << 10
	big := shopArchive(t, file("cpmove-shop/homedir/public_html/big.bin", strings.Repeat("z", 2<<10)))
	if _, err := Read(context.Background(), bytes.NewReader(big), small, newMemSink(t)); !errors.Is(err, ErrLimit) {
		t.Fatalf("member over the limit: %v", err)
	}
	// A bomb: a small gzip that expands past the limit.
	bomb := DefaultLimits()
	bomb.MaxExpandedBytes = 64 << 10
	zeros := shopArchive(t, file("cpmove-shop/homedir/public_html/zeros", strings.Repeat("\x00", 256<<10)))
	if len(zeros) > 64<<10 {
		t.Fatalf("the bomb is not small: %d", len(zeros))
	}
	if _, err := Read(context.Background(), bytes.NewReader(zeros), bomb, newMemSink(t)); !errors.Is(err, ErrLimit) {
		t.Fatalf("expanded past the limit: %v", err)
	}
	entries := DefaultLimits()
	entries.MaxEntries = 10
	if _, err := Read(context.Background(), bytes.NewReader(shopArchive(t)), entries, newMemSink(t)); !errors.Is(err, ErrLimit) {
		t.Fatalf("entries past the limit: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Read(ctx, bytes.NewReader(shopArchive(t)), DefaultLimits(), newMemSink(t)); !errors.Is(err, ErrCanceled) {
		t.Fatalf("canceled: %v", err)
	}
}

func TestRootSinkStaysInside(t *testing.T) {
	top := t.TempDir()
	if err := os.Mkdir(filepath.Join(top, "stage"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(filepath.Join(top, "stage"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	sink := RootSink{Root: root}
	// A file below the archive's own link is refused before it is written,
	// so it never lands where the link leads.
	_, err = Read(context.Background(), bytes.NewReader(shopArchive(t,
		link("cpmove-shop/homedir/public_html/inner", "../public_html"),
		file("cpmove-shop/homedir/public_html/inner/through.txt", "x"),
	)), DefaultLimits(), sink)
	var below *LinkError
	if !errors.As(err, &below) {
		t.Fatalf("an entry below a link: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(top, "stage", "home", "public_html", "through.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the entry was written through the link: %v", err)
	}
	for _, part := range []string{"home", "mysql"} {
		if err := os.RemoveAll(filepath.Join(top, "stage", part)); err != nil {
			t.Fatal(err)
		}
	}
	_, err = Read(context.Background(), bytes.NewReader(shopArchive(t,
		link("cpmove-shop/homedir/public_html/inner", "../public_html"),
	)), DefaultLimits(), sink)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(top, "stage", "home", "public_html", "index.php"))
	if err != nil || string(b) != "<?php echo 'shop';\n" {
		t.Fatalf("index.php = %q, %v", b, err)
	}
	info, err := os.Lstat(filepath.Join(top, "stage", "home", "public_html", "run.sh"))
	if err != nil || info.Mode().Perm() != 0o755 || info.Mode()&fs.ModeSetuid != 0 {
		t.Fatalf("run.sh = %v, %v", info.Mode(), err)
	}
	if target, err := os.Readlink(filepath.Join(top, "stage", "home", "public_html", "home.php")); err != nil || target != "index.php" {
		t.Fatalf("home.php = %q, %v", target, err)
	}
	// Nothing was written beside the stage.
	entries, err := os.ReadDir(top)
	if err != nil || len(entries) != 1 {
		t.Fatalf("top holds %v", entries)
	}
}

// A zstd frame says how much memory reading it takes. What the zstd program
// takes by default is read; one step more is refused before the memory is
// taken.
func TestZstdWindow(t *testing.T) {
	// The magic number, no content size, a window of 2^(10+n) and one empty
	// last block.
	frame := func(n byte) []byte { return []byte{0x28, 0xb5, 0x2f, 0xfd, 0, n << 3, 1, 0, 0} }
	for n, want := range map[byte]error{17: nil, 18: zstd.ErrWindowSizeExceeded, 31: zstd.ErrWindowSizeExceeded} {
		r, err := decompress(bufio.NewReader(bytes.NewReader(frame(n))))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadAll(r); !errors.Is(err, want) {
			t.Errorf("window of 2^%d: %v, want %v", 10+n, err, want)
		}
		r.Close()
	}
	if err := Members(context.Background(), bytes.NewReader(frame(18)), DefaultLimits(), func(string, *tar.Header, io.Reader) error { return nil }); err != ErrArchive {
		t.Errorf("read: %v", err)
	}
}

// MembersTail takes what a writer puts behind the end of its archive for
// nothing, and refuses an archive there; Members refuses both.
func TestMembersTail(t *testing.T) {
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	if err := w.WriteHeader(&tar.Header{Name: "a", Typeflag: tar.TypeReg, Mode: 0644, Size: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("x")); err != nil || w.Close() != nil {
		t.Fatal(err)
	}
	whole := out.String()
	squeeze := func(s string) string {
		z, err := zstd.NewWriter(nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(z.EncodeAll([]byte(s), nil))
	}
	read := func(members func(context.Context, io.Reader, Limits, func(string, *tar.Header, io.Reader) error) error, data string, limits Limits) (int, error) {
		n := 0
		err := members(context.Background(), strings.NewReader(data), limits, func(string, *tar.Header, io.Reader) error { n++; return nil })
		return n, err
	}
	var unpacked int64
	withTail := func(ctx context.Context, r io.Reader, limits Limits, each func(string, *tar.Header, io.Reader) error) (err error) {
		unpacked, err = MembersTail(ctx, r, limits, each)
		return err
	}
	for name, c := range map[string]struct {
		data       string
		tail, none error
	}{
		"nothing behind":            {whole, nil, nil},
		"zeros behind":              {whole + strings.Repeat("\x00", 9216), nil, nil},
		"a short tail":              {whole + "plesk", nil, ErrArchive},
		"a long tail":               {whole + strings.Repeat("plesk ", 9000), nil, ErrArchive},
		"zeros, then a tail":        {whole + strings.Repeat("\x00", 1024) + strings.Repeat("plesk ", 900), nil, ErrArchive},
		"another archive":           {whole + whole, ErrArchive, ErrArchive},
		"zeros and another archive": {whole + strings.Repeat("\x00", 5120) + whole, ErrArchive, ErrArchive},
		"cut before the end":        {whole[:len(whole)-512], ErrArchive, ErrArchive},
		"a tail and no end":         {whole[:len(whole)-1024] + strings.Repeat("plesk ", 900), ErrArchive, ErrArchive},
	} {
		for form, data := range map[string]string{"bare": c.data, "zstd": squeeze(c.data)} {
			if n, err := read(withTail, data, DefaultLimits()); !errors.Is(err, c.tail) || err == nil && (n != 1 || unpacked != int64(len(c.data))) {
				t.Errorf("%s, %s: MembersTail read %d, %d bytes of %d, %v", name, form, n, unpacked, len(c.data), err)
			}
			if n, err := read(Members, data, DefaultLimits()); !errors.Is(err, c.none) || err == nil && n != 1 {
				t.Errorf("%s, %s: Members read %d, %v", name, form, n, err)
			}
		}
	}
	// A packed archive that was cut off is refused, however little is gone.
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	if _, err := io.WriteString(z, whole); err != nil || z.Close() != nil {
		t.Fatal(err)
	}
	for form, data := range map[string]string{"gzip": packed.String(), "zstd": squeeze(whole)} {
		for _, cut := range []int{1, 4, 8, 12} {
			if _, err := read(withTail, data[:len(data)-cut], DefaultLimits()); err == nil {
				t.Errorf("%s without its last %d bytes was read", form, cut)
			}
		}
	}
	// The tail counts, packed and unpacked.
	limits := DefaultLimits()
	limits.MaxArchiveBytes = int64(len(whole)) + 100
	if _, err := read(withTail, whole+strings.Repeat("x", 5000), limits); !errors.Is(err, ErrLimit) {
		t.Errorf("a tail over the archive's bound: %v", err)
	}
	limits = DefaultLimits()
	limits.MaxExpandedBytes = int64(len(whole)) + 100
	if _, err := read(withTail, squeeze(whole+strings.Repeat("x", 50000)), limits); !errors.Is(err, ErrLimit) {
		t.Errorf("a tail over the unpacked bound: %v", err)
	}
	if _, err := MembersTail(context.Background(), nil, DefaultLimits(), nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("nothing to read: %v", err)
	}
}
