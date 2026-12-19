//go:build linux

package sitefiles

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// item is one entry of a test archive. mode 0 is a 0644 file; a folder
// carries fs.ModeDir, a link fs.ModeSymlink (to link), a hard link
// hard (to link), a pipe fs.ModeNamedPipe, a device fs.ModeDevice.
type item struct {
	name string
	body string
	mode fs.FileMode
	link string
	hard bool
}

func makeZip(t *testing.T, items []item) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, it := range items {
		h := &zip.FileHeader{Name: it.name, Method: zip.Deflate}
		mode := it.mode
		if mode == 0 {
			mode = 0o644
		}
		h.SetMode(mode)
		body := it.body
		if mode&fs.ModeSymlink != 0 {
			body = it.link
		}
		if mode.IsDir() || strings.HasSuffix(it.name, "/") {
			h.Method, body = zip.Store, ""
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func makeTar(t *testing.T, items []item, compress bool) []byte {
	t.Helper()
	var b bytes.Buffer
	var gz *gzip.Writer
	var w *tar.Writer
	if compress {
		gz = gzip.NewWriter(&b)
		w = tar.NewWriter(gz)
	} else {
		w = tar.NewWriter(&b)
	}
	for _, it := range items {
		mode := it.mode
		if mode == 0 {
			mode = 0o644
		}
		h := &tar.Header{Name: it.name, Mode: int64(mode.Perm()), ModTime: time.Unix(1700000000, 0), Format: tar.FormatPAX}
		if mode&fs.ModeSetuid != 0 {
			h.Mode |= 0o4000
		}
		switch {
		case it.hard:
			h.Typeflag, h.Linkname = tar.TypeLink, it.link
		case mode&fs.ModeSymlink != 0:
			h.Typeflag, h.Linkname = tar.TypeSymlink, it.link
		case mode.IsDir() || strings.HasSuffix(it.name, "/"):
			h.Typeflag = tar.TypeDir
		case mode&fs.ModeNamedPipe != 0:
			h.Typeflag = tar.TypeFifo
		case mode&fs.ModeDevice != 0:
			h.Typeflag, h.Devmajor, h.Devminor = tar.TypeChar, 1, 3
		default:
			h.Typeflag, h.Size = tar.TypeReg, int64(len(it.body))
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := w.Write([]byte(it.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if gz != nil {
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return b.Bytes()
}

func extract(t *testing.T, home *os.File, path, to string, overwrite bool) Answer {
	t.Helper()
	a, rest := call(t, home, Request{Op: OpExtract, Path: path, To: to, Overwrite: overwrite}, nil)
	if len(rest) != 0 {
		t.Fatalf("extract answered %d bytes after its line", len(rest))
	}
	return a
}

// tree lists every name under dir with its type and permission bits, so a
// test can say exactly what an extract left behind.
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		kind := "file"
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			kind = "link"
		case info.IsDir():
			kind = "folder"
		}
		out = append(out, rel+" "+kind+" "+strings.TrimPrefix(info.Mode().Perm().String(), "-"))
		if info.Mode()&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky) != 0 {
			out = append(out, rel+" carries a special bit")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func sameTree(t *testing.T, dir string, want ...string) {
	t.Helper()
	got := tree(t, dir)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("tree of %s:\n%s\nwant:\n%s", dir, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wantResult(t *testing.T, a Answer, want ExtractResult) {
	t.Helper()
	if a.Error != "" || a.Extract == nil {
		t.Fatalf("answer %+v, want a result", a)
	}
	if *a.Extract != want {
		t.Fatalf("result %+v, want %+v", *a.Extract, want)
	}
}

// siteZip is a small site: a script marked executable, a file the archive
// marks setuid, an explicit folder and folders that are only implied.
func siteZip(t *testing.T) []byte {
	return makeZip(t, []item{
		{name: "index.php", body: "<?php echo 1;"},
		{name: "css/", mode: fs.ModeDir | 0o700},
		{name: "css/site.css", body: "body{}"},
		{name: "bin/run.sh", body: "#!/bin/sh\n", mode: 0o750},
		{name: "bin/suid", body: "x", mode: fs.ModeSetuid | 0o4755},
		{name: "img/logo/a.svg", body: "<svg/>"},
	})
}

func TestExtractZipIntoANewFolder(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "public_html", "shop.zip"), string(siteZip(t)), 0o644)
	a := extract(t, home, "public_html/shop.zip", "public_html/shop", false)
	wantResult(t, a, ExtractResult{NewFolder: true, Files: 5, Folders: 4, Bytes: 13 + 6 + 10 + 1 + 6})
	sameTree(t, filepath.Join(dir, "public_html", "shop"),
		"index.php file rw-r--r--",
		"css folder rwxr-xr-x",
		"css/site.css file rw-r--r--",
		"bin folder rwxr-xr-x",
		"bin/run.sh file rwxr-xr-x",
		"bin/suid file rwxr-xr-x",
		"img folder rwxr-xr-x",
		"img/logo folder rwxr-xr-x",
		"img/logo/a.svg file rw-r--r--",
	)
	if got := readFile(t, filepath.Join(dir, "public_html", "shop", "css", "site.css")); got != "body{}" {
		t.Fatalf("site.css holds %q", got)
	}
	var st syscall.Stat_t
	if err := syscall.Stat(filepath.Join(dir, "public_html", "shop"), &st); err != nil || st.Mode&0o7777 != 0o755 {
		t.Fatalf("the new folder is %o, %v", st.Mode&0o7777, err)
	}
	noTemporaries(t, filepath.Join(dir, "public_html"))
	// The same new folder again: the name is taken now.
	wantError(t, extract(t, home, "public_html/shop.zip", "public_html/shop", false), ErrExists)
}

func TestExtractTarGzIntoTheArchivesFolder(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "public_html", "keep.txt"), "mine", 0o600)
	archive := makeTar(t, []item{
		{name: "./", mode: fs.ModeDir | 0o755},
		{name: "./wp/", mode: fs.ModeDir | 0o777},
		{name: "./wp/index.php", body: "<?php"},
		{name: "./wp/wp-cron.php", body: "cron", mode: 0o755},
		{name: "readme.txt", body: "hello"},
	}, true)
	write(t, filepath.Join(dir, "public_html", "site.tar.gz"), string(archive), 0o644)
	a := extract(t, home, "public_html/site.tar.gz", "public_html", false)
	wantResult(t, a, ExtractResult{Files: 3, Folders: 1, Bytes: 5 + 4 + 5})
	sameTree(t, filepath.Join(dir, "public_html"),
		"keep.txt file rw-------",
		"site.tar.gz file rw-r--r--",
		"readme.txt file rw-r--r--",
		"wp folder rwxr-xr-x",
		"wp/index.php file rw-r--r--",
		"wp/wp-cron.php file rwxr-xr-x",
	)
	if readFile(t, filepath.Join(dir, "public_html", "keep.txt")) != "mine" {
		t.Fatal("a file the archive does not name changed")
	}
}

func TestExtractPlainTarIntoTheHome(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "site.tar"), string(makeTar(t, []item{{name: "a/b.txt", body: "b"}}, false)), 0o644)
	wantResult(t, extract(t, home, "site.tar", "", false), ExtractResult{Files: 1, Folders: 1, Bytes: 1})
	if readFile(t, filepath.Join(dir, "a", "b.txt")) != "b" {
		t.Fatal("a/b.txt is not the archive's")
	}
}

// TestExtractRefusesUnsafeNames: an entry whose name is absolute, holds
// "..", is empty or holds a NUL refuses the whole archive before anything
// is written, wherever in the archive it is.
func TestExtractRefusesUnsafeNames(t *testing.T) {
	for _, name := range []string{"../evil.php", "a/../../evil.php", "a/../b.php", "..", "/etc/evil", "/", "", "a\x00b.php", "a/b/../../../evil"} {
		for _, kind := range []string{"zip", "tar.gz"} {
			if kind == "tar.gz" && (strings.Contains(name, "\x00") || name == "") {
				continue // tar cannot carry these names; zip can.
			}
			dir, home := newHome(t)
			items := []item{{name: "index.php", body: "ok"}, {name: name, body: "evil"}}
			var archive []byte
			file := "shop.zip"
			if kind == "zip" {
				archive = makeZip(t, items)
			} else {
				archive, file = makeTar(t, items, true), "shop.tar.gz"
			}
			write(t, filepath.Join(dir, "public_html", file), string(archive), 0o644)
			wantError(t, extract(t, home, "public_html/"+file, "public_html/shop", false), ErrUnsafe)
			wantError(t, extract(t, home, "public_html/"+file, "public_html", false), ErrUnsafe)
			sameTree(t, dir, "public_html folder rwxr-xr-x", "public_html/"+file+" file rw-r--r--")
		}
	}
}

func TestExtractRefusesClashesInsideTheArchive(t *testing.T) {
	for _, items := range [][]item{
		{{name: "a.txt", body: "1"}, {name: "a.txt", body: "2"}},
		{{name: "a", body: "file"}, {name: "a/b.txt", body: "under a file"}},
		{{name: "a/b.txt", body: "x"}, {name: "a", body: "file over a folder"}},
		{{name: "a/", mode: fs.ModeDir | 0o755}, {name: "a", body: "file"}},
	} {
		dir, home := newHome(t)
		write(t, filepath.Join(dir, "x.zip"), string(makeZip(t, items)), 0o644)
		wantError(t, extract(t, home, "x.zip", "x", false), ErrUnsafe)
		sameTree(t, dir, "x.zip file rw-r--r--")
	}
	// A folder named twice, or after a file inside it, is one folder.
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "x.zip"), string(makeZip(t, []item{{name: "a/b.txt", body: "b"}, {name: "a/", mode: fs.ModeDir}, {name: "a/", mode: fs.ModeDir}})), 0o644)
	wantResult(t, extract(t, home, "x.zip", "x", false), ExtractResult{NewFolder: true, Files: 1, Folders: 1, Bytes: 1})
}

// TestExtractSkipsLinksAndDevices: links, hard links, devices and pipes in
// an archive are never made; each is counted, and the rest is extracted.
// A link the archive makes first cannot redirect a later file: the link is
// not made, so the later file's folder is a real folder.
func TestExtractSkipsLinksAndDevices(t *testing.T) {
	outside := t.TempDir()
	items := []item{
		{name: "passwd", mode: fs.ModeSymlink | 0o777, link: "/etc/passwd"},
		{name: "a", mode: fs.ModeSymlink | 0o777, link: outside},
		{name: "a/x.php", body: "lands in a real folder"},
		{name: "hard", hard: true, link: "a/x.php"},
		{name: "pipe", mode: fs.ModeNamedPipe | 0o644},
		{name: "null", mode: fs.ModeDevice | fs.ModeCharDevice | 0o666},
		{name: "index.php", body: "ok"},
	}
	for _, kind := range []string{"zip", "tar"} {
		dir, home := newHome(t)
		file := "s." + kind
		var archive []byte
		want := ExtractResult{NewFolder: true, Files: 2, Folders: 1, Bytes: 22 + 2, Links: 3, Special: 2}
		if kind == "zip" {
			// zip has no hard link; the writer stores one as a file.
			var zitems []item
			for _, it := range items {
				if !it.hard {
					zitems = append(zitems, it)
				}
			}
			archive = makeZip(t, zitems)
			want.Links = 2
		} else {
			archive = makeTar(t, items, false)
		}
		write(t, filepath.Join(dir, file), string(archive), 0o644)
		wantResult(t, extract(t, home, file, "s", false), want)
		sameTree(t, filepath.Join(dir, "s"), "a folder rwxr-xr-x", "a/x.php file rw-r--r--", "index.php file rw-r--r--")
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Fatalf("%s: the extract wrote outside the destination: %v", kind, entries)
		}
	}
}

// TestExtractNeverFollowsALinkInTheDestination: the destination, a folder
// on its path, or a folder inside it that the archive writes into, may be a
// link a process of the user put there; the extract refuses each and
// writes nothing outside.
func TestExtractNeverFollowsALinkInTheDestination(t *testing.T) {
	outside := t.TempDir()
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "public_html", "shop.zip"), string(makeZip(t, []item{{name: "img/logo.png", body: "png"}, {name: "index.php", body: "x"}})), 0o644)
	os.MkdirAll(filepath.Join(dir, "public_html", "shop"), 0o755)
	os.Symlink(outside, filepath.Join(dir, "public_html", "shop", "img"))
	os.Symlink(outside, filepath.Join(dir, "public_html", "elsewhere"))
	wantError(t, extract(t, home, "public_html/shop.zip", "public_html/shop", false), ErrIsLink)
	wantError(t, extract(t, home, "public_html/shop.zip", "public_html/shop", true), ErrIsLink)
	wantError(t, extract(t, home, "public_html/shop.zip", "public_html/elsewhere", false), ErrIsLink)
	wantError(t, extract(t, home, "public_html/shop.zip", "public_html/elsewhere/new", false), ErrIsLink)
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("the extract wrote through a link: %v", entries)
	}
	if _, err := os.Lstat(filepath.Join(dir, "public_html", "shop", "index.php")); !os.IsNotExist(err) {
		t.Fatal("a refused extract wrote a file")
	}
	noTemporaries(t, filepath.Join(dir, "public_html", "shop"))
	noTemporaries(t, filepath.Join(dir, "public_html"))
	// The archive itself may not be a link either.
	os.Symlink(filepath.Join(dir, "public_html", "shop.zip"), filepath.Join(dir, "public_html", "other.zip"))
	wantError(t, extract(t, home, "public_html/other.zip", "public_html/other", false), ErrIsLink)
}

func TestExtractChecksTheDestination(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "shop.zip"), string(makeZip(t, []item{{name: "a.txt", body: "a"}})), 0o644)
	write(t, filepath.Join(dir, "file.txt"), "x", 0o644)
	os.Mkdir(filepath.Join(dir, "folder.zip"), 0o755)
	wantError(t, extract(t, home, "shop.zip", "missing/shop", false), ErrNotFound)
	wantError(t, extract(t, home, "shop.zip", "file.txt", false), ErrNotAFolder)
	wantError(t, extract(t, home, "shop.zip", "file.txt/shop", false), ErrNotAFolder)
	wantError(t, extract(t, home, "missing.zip", "shop", false), ErrNotFound)
	wantError(t, extract(t, home, "folder.zip", "shop", false), ErrIsAFolder)
	sameTree(t, dir, "shop.zip file rw-r--r--", "file.txt file rw-r--r--", "folder.zip folder rwxr-xr-x")
}

// TestExtractRefusesToOverwriteUnlessAsked: every name is checked before
// anything is written, so a refusal leaves the folder as it was.
func TestExtractRefusesToOverwriteUnlessAsked(t *testing.T) {
	dir, home := newHome(t)
	shop := filepath.Join(dir, "public_html", "shop")
	write(t, filepath.Join(shop, "index.php"), "old", 0o640)
	write(t, filepath.Join(shop, "img", "keep.png"), "keep", 0o644)
	write(t, filepath.Join(dir, "public_html", "shop.zip"), string(makeZip(t, []item{
		{name: "new.txt", body: "new"},
		{name: "img/new.png", body: "png"},
		{name: "index.php", body: "fresh"},
	})), 0o644)
	wantError(t, extract(t, home, "public_html/shop.zip", "public_html/shop", false), ErrExists)
	sameTree(t, shop, "index.php file rw-r-----", "img folder rwxr-xr-x", "img/keep.png file rw-r--r--")
	a := extract(t, home, "public_html/shop.zip", "public_html/shop", true)
	wantResult(t, a, ExtractResult{Files: 3, Replaced: 1, Bytes: 3 + 3 + 5})
	// The replaced file keeps its permissions, as an upload's does.
	sameTree(t, shop, "index.php file rw-r-----", "img folder rwxr-xr-x", "img/keep.png file rw-r--r--", "img/new.png file rw-r--r--", "new.txt file rw-r--r--")
	if readFile(t, filepath.Join(shop, "index.php")) != "fresh" || readFile(t, filepath.Join(shop, "img", "keep.png")) != "keep" {
		t.Fatal("the files are not the archive's and the folder's own")
	}
	noTemporaries(t, shop)

	// A folder where the archive has a file, or a file where it has a
	// folder, is refused even with overwrite.
	write(t, filepath.Join(dir, "clash.zip"), string(makeZip(t, []item{{name: "img", body: "a file"}})), 0o644)
	wantError(t, extract(t, home, "clash.zip", "public_html/shop", true), ErrIsAFolder)
	write(t, filepath.Join(dir, "clash2.zip"), string(makeZip(t, []item{{name: "new.txt/inner", body: "x"}})), 0o644)
	wantError(t, extract(t, home, "clash2.zip", "public_html/shop", true), ErrNotAFolder)
	unix.Mkfifo(filepath.Join(shop, "pipe"), 0o644)
	write(t, filepath.Join(dir, "clash3.zip"), string(makeZip(t, []item{{name: "pipe", body: "x"}})), 0o644)
	wantError(t, extract(t, home, "clash3.zip", "public_html/shop", true), ErrNotAFile)
}

func withLimits(t *testing.T, l extractBounds) {
	t.Helper()
	old := extractLimits
	extractLimits = l
	t.Cleanup(func() { extractLimits = old })
}

// TestExtractBoundsEntriesAndSizes: the bounds are checked from the
// archive's own directory (zip) or a first pass over its headers (tar),
// before anything is written.
func TestExtractBoundsEntriesAndSizes(t *testing.T) {
	low := extractBounds{entries: 3, bytes: 100, file: 40, ratio: 100, floor: 1 << 20, directory: 1 << 20}
	cases := []struct {
		name  string
		items []item
		code  string
	}{
		{"too many entries", []item{{name: "a", body: "1"}, {name: "b", body: "1"}, {name: "c", body: "1"}, {name: "d", body: "1"}}, ErrTooMany},
		{"too many implied folders", []item{{name: "a/b/c/d.txt", body: "1"}}, ErrTooMany},
		{"one file over the bound", []item{{name: "a", body: strings.Repeat("x", 41)}}, ErrTooLarge},
		{"over the total", []item{{name: "a", body: strings.Repeat("x", 40)}, {name: "b", body: strings.Repeat("x", 40)}, {name: "c", body: strings.Repeat("x", 40)}}, ErrTooLarge},
	}
	for _, c := range cases {
		for _, kind := range []string{"zip", "tar.gz", "tar"} {
			withLimits(t, low)
			dir, home := newHome(t)
			var archive []byte
			switch kind {
			case "zip":
				archive = makeZip(t, c.items)
			case "tar.gz":
				archive = makeTar(t, c.items, true)
			default:
				archive = makeTar(t, c.items, false)
			}
			write(t, filepath.Join(dir, "x."+kind), string(archive), 0o644)
			if a := extract(t, home, "x."+kind, "x", false); a.Error != c.code {
				t.Errorf("%s (%s): answer %+v, want %s", c.name, kind, a, c.code)
			}
			sameTree(t, dir, "x."+kind+" file rw-r--r--")
		}
	}
	// A bomb: a megabyte of zeros packs to about a kilobyte.
	withLimits(t, extractBounds{entries: 10, bytes: 8 << 20, file: 8 << 20, ratio: 100, floor: 64 << 10, directory: 1 << 20})
	bomb := []item{{name: "zeros", body: strings.Repeat("\x00", 1<<20)}}
	for _, kind := range []string{"zip", "tar.gz"} {
		dir, home := newHome(t)
		archive := makeZip(t, bomb)
		if kind == "tar.gz" {
			archive = makeTar(t, bomb, true)
		}
		write(t, filepath.Join(dir, "bomb."+kind), string(archive), 0o644)
		wantError(t, extract(t, home, "bomb."+kind, "bomb", false), ErrTooLarge)
		sameTree(t, dir, "bomb."+kind+" file rw-r--r--")
	}
	// A zip whose directory is over its bound is refused as it is read.
	withLimits(t, extractBounds{entries: 100000, bytes: 1 << 30, file: 1 << 30, ratio: 100, floor: 1 << 20, directory: 4 << 10})
	var many []item
	for i := range 200 {
		many = append(many, item{name: strings.Repeat("n", 40) + string(rune('a'+i%26)) + strings.Repeat("x", i/26)})
	}
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "many.zip"), string(makeZip(t, many)), 0o644)
	wantError(t, extract(t, home, "many.zip", "many", false), ErrTooMany)
}

func TestExtractBoundsAreTheProtocols(t *testing.T) {
	if extractLimits.entries != MaxExtractEntries || extractLimits.bytes != MaxExtractBytes || extractLimits.file != MaxExtractFileBytes ||
		extractLimits.ratio != MaxExtractRatio || extractLimits.floor != ExtractRatioFloor {
		t.Fatalf("the helper's bounds %+v are not the protocol's", extractLimits)
	}
}

// TestExtractRefusesDamagedArchives: a damaged archive, a password, or a
// compression the standard library cannot read is refused, and an archive
// that breaks part-way leaves nothing behind.
func TestExtractRefusesDamagedArchives(t *testing.T) {
	good := makeZip(t, []item{{name: "a.txt", body: strings.Repeat("first file ", 100)}, {name: "b.txt", body: strings.Repeat("second file ", 100)}})
	// Change one byte of the second file's packed data: its checksum fails
	// after the first file was written.
	broken := bytes.Clone(good)
	r, err := zip.NewReader(bytes.NewReader(good), int64(len(good)))
	if err != nil {
		t.Fatal(err)
	}
	offset, err := r.File[1].DataOffset()
	if err != nil {
		t.Fatal(err)
	}
	broken[offset+5] ^= 0xff
	tgz := makeTar(t, []item{{name: "a.txt", body: strings.Repeat("a", 5000)}, {name: "b.txt", body: strings.Repeat("b", 5000)}}, true)

	var encrypted, bzip bytes.Buffer
	w := zip.NewWriter(&encrypted)
	h := &zip.FileHeader{Name: "secret.txt", Method: zip.Store, Flags: 0x1, CompressedSize64: 10, UncompressedSize64: 10}
	f, _ := w.CreateRaw(h)
	f.Write([]byte("ciphertext"))
	w.Close()
	w = zip.NewWriter(&bzip)
	h = &zip.FileHeader{Name: "packed.txt", Method: 12, CompressedSize64: 4, UncompressedSize64: 4}
	f, _ = w.CreateRaw(h)
	f.Write([]byte("BZh9"))
	w.Close()

	for name, data := range map[string][]byte{
		"noise.zip":    []byte("this is not a zip file at all"),
		"noise.tar.gz": []byte("this is not gzip"),
		"noise.tar":    bytes.Repeat([]byte("not a tar header "), 64),
		"empty.tar":    make([]byte, 1024),
		"empty.zip":    makeZip(t, nil),
		"broken.zip":   broken,
		"cut.tar.gz":   tgz[:len(tgz)/2],
		"secret.zip":   encrypted.Bytes(),
		"bzip2.zip":    bzip.Bytes(),
		"zero.tgz":     nil,
	} {
		dir, home := newHome(t)
		write(t, filepath.Join(dir, "public_html", "keep.txt"), "keep", 0o644)
		write(t, filepath.Join(dir, "public_html", name), string(data), 0o644)
		wantError(t, extract(t, home, "public_html/"+name, "public_html/new", false), ErrNotArchive)
		wantError(t, extract(t, home, "public_html/"+name, "public_html", false), ErrNotArchive)
		sameTree(t, dir, "public_html folder rwxr-xr-x", "public_html/keep.txt file rw-r--r--", "public_html/"+name+" file rw-r--r--")
	}
}

// TestExtractReportsAFullDiskOrQuota: a write that fails for space ends the
// extract with the quota or disk code, and nothing it wrote stays.
func TestExtractReportsAFullDiskOrQuota(t *testing.T) {
	for errno, code := range map[unix.Errno]string{unix.EDQUOT: ErrQuota, unix.ENOSPC: ErrNoSpace} {
		dir, home := newHome(t)
		write(t, filepath.Join(dir, "public_html", "keep.txt"), "keep", 0o644)
		write(t, filepath.Join(dir, "site.zip"), string(makeZip(t, []item{{name: "a.txt", body: "a"}, {name: "dir/b.txt", body: "b"}})), 0o644)
		write(t, filepath.Join(dir, "site.tgz"), string(makeTar(t, []item{{name: "a.txt", body: "a"}, {name: "dir/b.txt", body: "b"}}, true)), 0o644)
		writes := 0
		old := writeTo
		writeTo = func(f *os.File, p []byte) (int, error) {
			if writes++; writes > 1 {
				return 0, errno
			}
			return f.Write(p)
		}
		for _, file := range []string{"site.zip", "site.tgz"} {
			writes = 0
			wantError(t, extract(t, home, file, "public_html/new", false), code)
			writes = 0
			wantError(t, extract(t, home, file, "public_html", false), code)
		}
		writeTo = old
		sameTree(t, dir, "public_html folder rwxr-xr-x", "public_html/keep.txt file rw-r--r--", "site.zip file rw-r--r--", "site.tgz file rw-r--r--")
	}
}

// TestExtractSkipsNamesTheFileManagerCannotShow: a name that is not UTF-8,
// holds a control character, or makes a path over the bounds is skipped
// and counted, as a list skips it.
func TestExtractSkipsNamesTheFileManagerCannotShow(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "x.zip"), string(makeZip(t, []item{
		{name: "ok.txt", body: "ok"},
		{name: "bad\x01name.txt", body: "x"},
		{name: "latin\xe9.txt", body: "x"},
		{name: strings.Repeat("n", MaxNameBytes+1), body: "x"},
		{name: strings.Repeat("d/", MaxDepth) + "deep.txt", body: "x"},
	})), 0o644)
	wantResult(t, extract(t, home, "x.zip", "x", false), ExtractResult{NewFolder: true, Files: 1, Bytes: 2, Unusable: 4})
	sameTree(t, filepath.Join(dir, "x"), "ok.txt file rw-r--r--")
}

// TestExtractChangedBetweenPasses: a tar is read twice, once to check and
// once to write; if the archive differs the second time, nothing stays.
func TestExtractChangedBetweenPasses(t *testing.T) {
	dir, home := newHome(t)
	path := filepath.Join(dir, "x.tar")
	write(t, path, string(makeTar(t, []item{{name: "a.txt", body: "aaaa"}, {name: "b.txt", body: "bbbb"}}, false)), 0o644)
	swapped := makeTar(t, []item{{name: "a.txt", body: "aaaa"}, {name: "c.txt", body: "cccc"}}, false)
	old := betweenPasses
	betweenPasses = func() {
		if err := os.WriteFile(path, swapped, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { betweenPasses = old }()
	wantError(t, extract(t, home, "x.tar", "x", false), ErrChanged)
	sameTree(t, dir, "x.tar file rw-r--r--")
}

// TestExtractNeverFollowsALinkMadeMeanwhile: a process of the user may swap
// a folder the extract made for a link while it writes; every name is
// opened from the one above it without following a link, so the file is
// refused there and nothing lands outside.
func TestExtractNeverFollowsALinkMadeMeanwhile(t *testing.T) {
	outside := t.TempDir()
	for _, to := range []string{"public_html/shop", "public_html"} {
		dir, home := newHome(t)
		write(t, filepath.Join(dir, "public_html", "shop.zip"), string(makeZip(t, []item{{name: "img/logo.png", body: "png"}})), 0o644)
		old := foldersMade
		foldersMade = func() {
			found, _ := filepath.Glob(filepath.Join(dir, "public_html", ".sifruno-*.tmp", "img"))
			if len(found) != 1 {
				t.Errorf("the extract's hidden folder holds no img folder: %v", found)
			}
			for _, img := range found {
				os.Rename(img, img+".real")
				os.Symlink(outside, img)
			}
		}
		wantError(t, extract(t, home, "public_html/shop.zip", to, false), ErrIsLink)
		foldersMade = old
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Fatalf("the extract wrote through a link: %v", entries)
		}
		sameTree(t, dir, "public_html folder rwxr-xr-x", "public_html/shop.zip file rw-r--r--")
	}
}

// archiveOf packs items as kind: "zip", "tar" or "tar.gz".
func archiveOf(t *testing.T, kind string, items []item) []byte {
	t.Helper()
	switch kind {
	case "zip":
		return makeZip(t, items)
	case "tar":
		return makeTar(t, items, false)
	}
	return makeTar(t, items, true)
}

// TestExtractRefusesTheLockedFolder: the home's .lsns (LockedFolder) is the
// web server's, and the file manager changes nothing in it. An archive with
// any entry that would land there, when it is extracted into the home, is
// refused whole before anything is written: .lsns is not made when it is
// missing, and what is in it stays, with Overwrite too. A destination in
// it is refused the same way. A .lsns anywhere else is an ordinary name.
func TestExtractRefusesTheLockedFolder(t *testing.T) {
	for _, kind := range []string{"zip", "tar.gz"} {
		for _, name := range []string{".lsns/tmp/x.php", "./.lsns/tmp/sess_x", ".lsns/", ".lsns"} {
			dir, home := newHome(t)
			file := "pack." + kind
			write(t, filepath.Join(dir, "public_html", file), string(archiveOf(t, kind, []item{{name: "index.php", body: "ok"}, {name: name, body: "planted"}})), 0o644)
			wantError(t, extract(t, home, "public_html/"+file, "", false), ErrLocked)
			sameTree(t, dir, "public_html folder rwxr-xr-x", "public_html/"+file+" file rw-r--r--")
			write(t, filepath.Join(dir, ".lsns", "tmp", "sess_x"), "php's own", 0o600)
			for _, overwrite := range []bool{false, true} {
				wantError(t, extract(t, home, "public_html/"+file, "", overwrite), ErrLocked)
			}
			sameTree(t, dir, ".lsns folder rwxr-xr-x", ".lsns/tmp folder rwxr-xr-x", ".lsns/tmp/sess_x file rw-------",
				"public_html folder rwxr-xr-x", "public_html/"+file+" file rw-r--r--")
			if readFile(t, filepath.Join(dir, ".lsns", "tmp", "sess_x")) != "php's own" {
				t.Fatalf("%s %s: a file in .lsns changed", kind, name)
			}
		}
	}
	// A link named .lsns is never made, but the archive is refused all the
	// same: no entry may name a path there.
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "a.tar"), string(makeTar(t, []item{{name: "ok.txt", body: "ok"}, {name: ".lsns", mode: fs.ModeSymlink | 0o777, link: "/tmp"}}, false)), 0o644)
	wantError(t, extract(t, home, "a.tar", "", false), ErrLocked)
	// The destination itself.
	write(t, filepath.Join(dir, "ok.zip"), string(makeZip(t, []item{{name: "ok.txt", body: "ok"}})), 0o644)
	for _, to := range []string{".lsns", ".lsns/tmp", ".lsns/new"} {
		wantError(t, extract(t, home, "ok.zip", to, false), ErrLocked)
	}
	sameTree(t, dir, "a.tar file rw-r--r--", "ok.zip file rw-r--r--")
	// Not in the home's own .lsns: extracted as any folder is.
	write(t, filepath.Join(dir, "public_html", "keep.txt"), "keep", 0o644)
	write(t, filepath.Join(dir, "nested.zip"), string(makeZip(t, []item{{name: ".lsns/a.txt", body: "a"}})), 0o644)
	wantResult(t, extract(t, home, "nested.zip", "public_html", false), ExtractResult{Files: 1, Folders: 1, Bytes: 1})
	if readFile(t, filepath.Join(dir, "public_html", ".lsns", "a.txt")) != "a" {
		t.Fatal("public_html/.lsns/a.txt is not the archive's")
	}
}

// longNameTar is a tar.gz of n regular files, each named with about a MiB
// that the file manager cannot show (one name over MaxNameBytes): each is
// skipped, but its whole name is read.
func longNameTar(t *testing.T, n int) []byte {
	t.Helper()
	long := strings.Repeat("n", (1<<20)-4096)
	var b bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed)
	w := tar.NewWriter(gz)
	for i := range n {
		if err := w.WriteHeader(&tar.Header{Name: long + strconv.Itoa(i), Typeflag: tar.TypeReg, Mode: 0o644, Format: tar.FormatPAX}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestExtractBoundsTheNamesItKeeps: a tar is read twice, and the first read
// keeps every entry's name for the second. A PAX name may be up to a MiB,
// so the names kept are bounded in all, by the same 32 MiB as a zip's
// directory, and past that the archive is refused as too_many before
// anything is written. 40 names of a MiB pack to well under a MiB.
func TestExtractBoundsTheNamesItKeeps(t *testing.T) {
	dir, home := newHome(t)
	archive := longNameTar(t, 40)
	if len(archive) > 1<<20 {
		t.Fatalf("the crafted archive is %d bytes", len(archive))
	}
	write(t, filepath.Join(dir, "names.tgz"), string(archive), 0o644)
	wantError(t, extract(t, home, "names.tgz", "x", false), ErrTooMany)
	wantError(t, extract(t, home, "names.tgz", "", false), ErrTooMany)
	sameTree(t, dir, "names.tgz file rw-r--r--")

	// The bound counts the names' bytes, whatever their number.
	items := []item{{name: strings.Repeat("a", 200) + "/1.txt", body: "1"}, {name: strings.Repeat("a", 200) + "/2.txt", body: "2"}}
	write(t, filepath.Join(dir, "two.tar"), string(makeTar(t, items, false)), 0o644)
	withLimits(t, extractBounds{entries: 100, bytes: 1 << 20, file: 1 << 20, ratio: 100, floor: 1 << 20, directory: 400})
	wantError(t, extract(t, home, "two.tar", "two", false), ErrTooMany)
	withLimits(t, extractBounds{entries: 100, bytes: 1 << 20, file: 1 << 20, ratio: 100, floor: 1 << 20, directory: 420})
	wantResult(t, extract(t, home, "two.tar", "two", false), ExtractResult{NewFolder: true, Files: 2, Folders: 1, Bytes: 2})
}

// TestExtractKeepsTheNewFolderPrivateUntilItIsInPlace: a new destination
// is the hidden folder renamed into place, and only then opened to others
// (0755). When the rename fails (a folder of that name appeared meanwhile)
// the hidden folder was never opened, and nothing of it stays.
func TestExtractKeepsTheNewFolderPrivateUntilItIsInPlace(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "a.zip"), string(makeZip(t, []item{{name: "secret.php", body: "x"}})), 0o644)
	var held *os.File
	old := foldersMade
	foldersMade = func() {
		found, _ := filepath.Glob(filepath.Join(dir, ".sifruno-*.tmp"))
		if len(found) != 1 {
			t.Errorf("hidden folders: %v", found)
			return
		}
		var err error
		if held, err = os.Open(found[0]); err != nil {
			t.Error(err)
		}
		os.Mkdir(filepath.Join(dir, "x"), 0o700)
	}
	defer func() { foldersMade = old }()
	wantError(t, extract(t, home, "a.zip", "x", false), ErrExists)
	if held == nil {
		t.Fatal("the hidden folder was not seen")
	}
	defer held.Close()
	st, err := held.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o700 {
		t.Fatalf("the hidden folder was opened to others (%v) before it was in place", st.Mode().Perm())
	}
	sameTree(t, dir, "a.zip file rw-r--r--", "x folder rwx------")
}

// TestExtractRefusesAFolderTheUserCannotWrite: the destination, and every
// folder already there that the archive adds names to, must take new names
// from the site's user; one that does not refuses the extract as
// permission before anything is written. Root writes anywhere, so this
// runs as an ordinary user (as CI does).
func TestExtractRefusesAFolderTheUserCannotWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permission bits")
	}
	dir, home := newHome(t)
	site := filepath.Join(dir, "site")
	write(t, filepath.Join(site, "sub", "old.txt"), "old", 0o644)
	write(t, filepath.Join(dir, "a.zip"), string(makeZip(t, []item{{name: "top.txt", body: "t"}, {name: "sub/a.txt", body: "a"}, {name: "sub/b/c.txt", body: "c"}})), 0o644)
	// The temporary folder's removal needs them writable again.
	t.Cleanup(func() { os.Chmod(site, 0o755); os.Chmod(filepath.Join(site, "sub"), 0o755) })
	for _, mode := range []os.FileMode{0o555, 0o655, 0} {
		os.Chmod(filepath.Join(site, "sub"), mode)
		wantError(t, extract(t, home, "a.zip", "site", false), ErrPermission)
		os.Chmod(filepath.Join(site, "sub"), 0o755)
		sameTree(t, site, "sub folder rwxr-xr-x", "sub/old.txt file rw-r--r--")
	}
	// A folder the archive only names, and adds nothing to, need not be
	// writable.
	write(t, filepath.Join(dir, "names.zip"), string(makeZip(t, []item{{name: "sub/", mode: fs.ModeDir | 0o755}, {name: "new.txt", body: "n"}})), 0o644)
	os.Chmod(filepath.Join(site, "sub"), 0o555)
	wantResult(t, extract(t, home, "names.zip", "site", false), ExtractResult{Files: 1, Bytes: 1})
	// The folder that would hold a new destination.
	os.Chmod(site, 0o555)
	wantError(t, extract(t, home, "a.zip", "site/new", false), ErrPermission)
	os.Chmod(site, 0o755)
	noTemporaries(t, site)
}

// TestExtractTellsAPermissionFailureFromAChange: what the website's
// permissions refuse while the extract puts names in place (a folder made
// read-only meanwhile) is counted as Denied, apart from what the folder's
// changes stopped (a name that appeared meanwhile: NotPlaced). Neither is
// left behind.
func TestExtractTellsAPermissionFailureFromAChange(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permission bits")
	}
	dir, home := newHome(t)
	site := filepath.Join(dir, "site")
	write(t, filepath.Join(site, "sub", "old.txt"), "old", 0o644)
	write(t, filepath.Join(dir, "a.zip"), string(makeZip(t, []item{{name: "top.txt", body: "t"}, {name: "new.txt", body: "n"}, {name: "sub/a.txt", body: "a"}, {name: "sub/b/c.txt", body: "c"}})), 0o644)
	t.Cleanup(func() { os.Chmod(filepath.Join(site, "sub"), 0o755) })
	old := foldersMade
	foldersMade = func() {
		os.Chmod(filepath.Join(site, "sub"), 0o555)
		write(t, filepath.Join(site, "new.txt"), "theirs", 0o644)
	}
	defer func() { foldersMade = old }()
	wantResult(t, extract(t, home, "a.zip", "site", false), ExtractResult{Files: 1, Bytes: 1, NotPlaced: 1, Denied: 3})
	os.Chmod(filepath.Join(site, "sub"), 0o755)
	sameTree(t, site, "new.txt file rw-r--r--", "sub folder rwxr-xr-x", "sub/old.txt file rw-r--r--", "top.txt file rw-r--r--")
	if readFile(t, filepath.Join(site, "new.txt")) != "theirs" {
		t.Fatal("a name that appeared meanwhile was replaced")
	}
}

// TestExtractAsksForWriteOnlyWhereItAddsOrReplaces: a folder already there
// whose names in the archive are all folders that are there too gets no
// name of its own, so the site's user need not be able to write it; a
// folder under it that gets a new name must be. A file already there in a
// folder the user may not write is refused as exists without replacing,
// as anywhere, and as permission with it. The destination itself must
// always take names: the hidden folder is made in it. Root writes
// anywhere, so this runs as an ordinary user (as CI does).
func TestExtractAsksForWriteOnlyWhereItAddsOrReplaces(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permission bits")
	}
	dir, home := newHome(t)
	site := filepath.Join(dir, "site")
	sub, b := filepath.Join(site, "sub"), filepath.Join(site, "sub", "b")
	write(t, filepath.Join(b, "old.txt"), "old", 0o644)
	write(t, filepath.Join(dir, "a.zip"), string(makeZip(t, []item{{name: "sub/", mode: fs.ModeDir | 0o755}, {name: "sub/b/c.txt", body: "c"}})), 0o644)
	write(t, filepath.Join(dir, "r.zip"), string(makeZip(t, []item{{name: "sub/b/old.txt", body: "new"}})), 0o644)
	t.Cleanup(func() { os.Chmod(site, 0o755); os.Chmod(sub, 0o755); os.Chmod(b, 0o755) })

	// sub only leads to sub/b, which is there: the extract adds nothing
	// to sub.
	os.Chmod(sub, 0o555)
	wantResult(t, extract(t, home, "a.zip", "site", false), ExtractResult{Files: 1, Bytes: 1})
	if readFile(t, filepath.Join(b, "c.txt")) != "c" {
		t.Fatal("c.txt was not put in place")
	}
	os.Remove(filepath.Join(b, "c.txt"))

	// sub/b gets c.txt, a new name: it must take it.
	os.Chmod(b, 0o555)
	wantError(t, extract(t, home, "a.zip", "site", false), ErrPermission)

	// A file there already, in a folder the user may not write.
	wantError(t, extract(t, home, "r.zip", "site", false), ErrExists)
	wantError(t, extract(t, home, "r.zip", "site", true), ErrPermission)
	if readFile(t, filepath.Join(b, "old.txt")) != "old" {
		t.Fatal("a file in a folder the user may not write was replaced")
	}

	// The destination, read-only, though the archive adds nothing at its
	// top: the hidden folder goes in it.
	os.Chmod(b, 0o755)
	os.Chmod(sub, 0o755)
	os.Chmod(site, 0o555)
	wantError(t, extract(t, home, "a.zip", "site", false), ErrPermission)
	os.Chmod(site, 0o755)
	sameTree(t, site, "sub folder rwxr-xr-x", "sub/b folder rwxr-xr-x", "sub/b/old.txt file rw-r--r--")
	noTemporaries(t, site)
}

// TestExtractIntoADestinationMadeReadOnlyLeavesTheHiddenFolderEmpty: when
// the destination itself is made read-only while the archive unpacks, its
// names are Denied and removed, but the user may no longer remove the
// hidden folder's own name from it: that folder stays, empty and the
// user's alone, as protocol.go's ExtractResult says, until the
// destination is writable again and delete removes it.
func TestExtractIntoADestinationMadeReadOnlyLeavesTheHiddenFolderEmpty(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permission bits")
	}
	dir, home := newHome(t)
	site := filepath.Join(dir, "site")
	write(t, filepath.Join(site, "keep.txt"), "k", 0o644)
	write(t, filepath.Join(dir, "a.zip"), string(makeZip(t, []item{{name: "a.txt", body: "a"}, {name: "d/b.txt", body: "b"}})), 0o644)
	t.Cleanup(func() { os.Chmod(site, 0o755) })
	old := foldersMade
	foldersMade = func() { os.Chmod(site, 0o555) }
	a := extract(t, home, "a.zip", "site", false)
	foldersMade = old
	os.Chmod(site, 0o755)
	wantResult(t, a, ExtractResult{Denied: 3})
	left, _ := filepath.Glob(filepath.Join(site, ".sifruno-*.tmp"))
	if len(left) != 1 {
		t.Fatalf("hidden folders left: %v", left)
	}
	rel, _ := filepath.Rel(site, left[0])
	sameTree(t, site, "keep.txt file rw-r--r--", rel+" folder rwx------")
	wantResult(t, extract(t, home, "a.zip", "site", false), ExtractResult{Files: 2, Folders: 1, Bytes: 2})
	if d, rest := call(t, home, Request{Op: OpDelete, Path: "site/" + rel}, nil); d.Error != "" || len(rest) != 0 {
		t.Fatalf("delete of the hidden folder: %+v", d)
	}
	noTemporaries(t, site)
}

// TestExtractChecksTheFreeSpaceFirst: the destination's filesystem must
// have room, for the site's user (Bavail), for what the archive unpacks to
// and a margin; without it the extract is refused as no_space before
// anything is written.
func TestExtractChecksTheFreeSpaceFirst(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "public_html", "keep.txt"), "keep", 0o644)
	body := strings.Repeat("x", 3<<20)
	write(t, filepath.Join(dir, "big.zip"), string(makeZip(t, []item{{name: "a.bin", body: body}, {name: "d/b.bin", body: body}})), 0o644)
	write(t, filepath.Join(dir, "big.tgz"), string(makeTar(t, []item{{name: "a.bin", body: body}, {name: "d/b.bin", body: body}}, true)), 0o644)
	free := uint64(0)
	old := fstatfs
	fstatfs = func(fd int, st *unix.Statfs_t) error {
		if err := old(fd, st); err != nil {
			return err
		}
		st.Bsize, st.Frsize, st.Blocks, st.Bavail = 4096, 4096, 1<<30, free/4096
		return nil
	}
	defer func() { fstatfs = old }()
	for _, file := range []string{"big.zip", "big.tgz"} {
		// Exactly what the files take is not enough: there is no margin.
		free = 6 << 20
		wantError(t, extract(t, home, file, "public_html/new", false), ErrNoSpace)
		wantError(t, extract(t, home, file, "public_html", false), ErrNoSpace)
		sameTree(t, dir, "public_html folder rwxr-xr-x", "public_html/keep.txt file rw-r--r--", "big.zip file rw-r--r--", "big.tgz file rw-r--r--")
	}
	free = 1 << 30
	wantResult(t, extract(t, home, "big.zip", "public_html/new", false), ExtractResult{NewFolder: true, Files: 2, Folders: 1, Bytes: 6 << 20})
}

// TestExtractTakesADiskThatReportsNoSize: a filesystem that reports no
// blocks at all (tmpfs mounted without a size, some FUSE filesystems) has
// no free room to report either, and is not full: the check before
// unpacking lets it be, and a disk that fills while unpacking still
// answers no_space. One with a size and nothing free is still refused.
func TestExtractTakesADiskThatReportsNoSize(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "a.zip"), string(makeZip(t, []item{{name: "a.txt", body: "a"}})), 0o644)
	var blocks uint64
	old := fstatfs
	fstatfs = func(fd int, st *unix.Statfs_t) error {
		if err := old(fd, st); err != nil {
			return err
		}
		st.Bsize, st.Frsize, st.Blocks, st.Bfree, st.Bavail = 4096, 4096, blocks, 0, 0
		return nil
	}
	defer func() { fstatfs = old }()
	wantResult(t, extract(t, home, "a.zip", "new", false), ExtractResult{NewFolder: true, Files: 1, Bytes: 1})
	blocks = 1 << 20
	wantError(t, extract(t, home, "a.zip", "full", false), ErrNoSpace)
	sameTree(t, dir, "a.zip file rw-r--r--", "new folder rwxr-xr-x", "new/a.txt file rw-r--r--")
}

// fsyncedNames records what each fsync call was given, as the path the
// descriptor points at, and fails the ones that match failOn.
func fsyncedNames(t *testing.T, failOn func(path string, dir bool) bool) *[]string {
	t.Helper()
	var (
		seen []string
		mu   sync.Mutex
	)
	old := fsync
	fsync = func(fd int) error {
		mu.Lock()
		defer mu.Unlock()
		path, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
		if err != nil {
			t.Errorf("fsync of a descriptor that points nowhere: %v", err)
			return old(fd)
		}
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			t.Errorf("fsync of a descriptor that cannot be read: %v", err)
		}
		seen = append(seen, path)
		if failOn != nil && failOn(path, st.Mode&unix.S_IFMT == unix.S_IFDIR) {
			return unix.ENOSPC
		}
		return old(fd)
	}
	t.Cleanup(func() { fsync = old })
	return &seen
}

// TestExtractMakesDurableOnlyWhatItWrote: every file and folder the extract
// made is fsynced before it is put in place, and so is the folder that
// takes the new one; nothing flushes the whole filesystem, which every
// site on the disk shares.
func TestExtractMakesDurableOnlyWhatItWrote(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "x.zip"), string(makeZip(t, []item{{name: "a.txt", body: "a"}, {name: "d/b.txt", body: "b"}})), 0o644)
	seen := fsyncedNames(t, nil)
	wantResult(t, extract(t, home, "x.zip", "new", false), ExtractResult{NewFolder: true, Files: 2, Folders: 1, Bytes: 2})
	count := map[string]int{}
	for _, p := range *seen {
		count[strings.TrimPrefix(p, dir)]++
	}
	hidden := ""
	for p := range count {
		if strings.HasSuffix(p, "/a.txt") {
			hidden = strings.TrimSuffix(p, "/a.txt")
		}
	}
	if hidden == "" {
		t.Fatalf("a.txt was never fsynced: %v", *seen)
	}
	for _, want := range []string{hidden + "/a.txt", hidden + "/d/b.txt", hidden + "/d", hidden, ""} {
		if count[want] != 1 {
			t.Errorf("%q fsynced %d times, want once: %v", want, count[want], *seen)
		}
	}
	if len(*seen) != 5 {
		t.Errorf("fsynced %d times, want 5 (two files, two folders, the folder that takes the new one): %v", len(*seen), *seen)
	}
}

// TestExtractMergeMakesTheDestinationDurable: a merge fsyncs the folders it
// moved names into, as well as what it wrote.
func TestExtractMergeMakesTheDestinationDurable(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "site", "d", "old.txt"), "old", 0o644)
	write(t, filepath.Join(dir, "x.zip"), string(makeZip(t, []item{{name: "a.txt", body: "a"}, {name: "d/b.txt", body: "b"}})), 0o644)
	seen := fsyncedNames(t, nil)
	wantResult(t, extract(t, home, "x.zip", "site", false), ExtractResult{Files: 2, Folders: 0, Bytes: 2})
	count := map[string]int{}
	for _, p := range *seen {
		count[strings.TrimPrefix(p, dir)]++
	}
	for _, want := range []string{"/site", "/site/d"} {
		if count[want] != 1 {
			t.Errorf("%q fsynced %d times, want once: %v", want, count[want], *seen)
		}
	}
}

// TestExtractFailsWhenAnFsyncFails: a file or folder that cannot be made
// durable fails the extract, and the hidden folder goes with it.
func TestExtractFailsWhenAnFsyncFails(t *testing.T) {
	cases := map[string]func(path string, dir bool) bool{
		"a file":   func(path string, dir bool) bool { return !dir },
		"a folder": func(path string, dir bool) bool { return dir },
	}
	for name, failOn := range cases {
		t.Run(name, func(t *testing.T) {
			dir, home := newHome(t)
			write(t, filepath.Join(dir, "x.zip"), string(makeZip(t, []item{{name: "d/b.txt", body: "b"}})), 0o644)
			fsyncedNames(t, failOn)
			wantError(t, extract(t, home, "x.zip", "new", false), ErrNoSpace)
			wantError(t, extract(t, home, "x.zip", "", false), ErrNoSpace)
			sameTree(t, dir, "x.zip file rw-r--r--")
		})
	}
}
