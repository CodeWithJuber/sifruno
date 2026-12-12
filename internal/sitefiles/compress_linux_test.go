//go:build linux

package sitefiles

import (
	"archive/zip"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func compress(t *testing.T, home *os.File, path, to string, names ...string) Answer {
	t.Helper()
	a, rest := call(t, home, Request{Op: OpCompress, Path: path, To: to, Names: names}, nil)
	if len(rest) != 0 {
		t.Fatalf("compress answered %d bytes after its line", len(rest))
	}
	return a
}

// wantCompressed checks a compress's counts, and that the size it answers
// is the size of the .zip it left at zip.
func wantCompressed(t *testing.T, a Answer, zipPath string, want CompressResult) {
	t.Helper()
	if a.Error != "" || a.Compress == nil {
		t.Fatalf("answer %+v, want a result", a)
	}
	info, err := os.Lstat(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	want.Size = info.Size()
	if *a.Compress != want {
		t.Fatalf("result %+v, want %+v", *a.Compress, want)
	}
}

// zipped lists a .zip's entries as "name mode method", sorted, and returns
// the files' bodies by name.
func zipped(t *testing.T, path string) ([]string, map[string]string) {
	t.Helper()
	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("%s does not read as a zip: %v", path, err)
	}
	defer r.Close()
	var list []string
	bodies := map[string]string{}
	for _, f := range r.File {
		method := "deflate"
		if f.Method == zip.Store {
			method = "store"
		}
		list = append(list, f.Name+" "+f.Mode().String()+" "+method)
		if f.Mode().IsRegular() {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				t.Fatalf("%s in %s: %v", f.Name, path, err)
			}
			bodies[f.Name] = string(b)
		}
	}
	sort.Strings(list)
	return list, bodies
}

func sameZip(t *testing.T, path string, want ...string) map[string]string {
	t.Helper()
	got, bodies := zipped(t, path)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("entries of %s:\n%s\nwant:\n%s", path, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	return bodies
}

func withCompressLimits(t *testing.T, l compressBounds) {
	t.Helper()
	old := compressLimits
	compressLimits = l
	t.Cleanup(func() { compressLimits = old })
}

// blogSite is a small site in public_html/blog: a private config, a script
// marked executable and setuid, a nested folder and an empty one.
func blogSite(t *testing.T, dir string) string {
	t.Helper()
	blog := filepath.Join(dir, "public_html", "blog")
	write(t, filepath.Join(blog, "index.php"), "<?php echo 1;", 0o644)
	write(t, filepath.Join(blog, "wp-config.php"), "<?php define('X', 1);", 0o600)
	write(t, filepath.Join(blog, "run.sh"), "#!/bin/sh\n", 0o755)
	if err := os.Chmod(filepath.Join(blog, "run.sh"), 0o755|fs.ModeSetuid); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(blog, "css", "site.css"), strings.Repeat("body{}\n", 500), 0o644)
	if err := os.Mkdir(filepath.Join(blog, "uploads"), 0o755); err != nil {
		t.Fatal(err)
	}
	return blog
}

// TestCompressAFolderBesideIt: a folder is packed into a new .zip beside it,
// with the folder's contents at the top, files deflated with their own
// permission bits and modified times, no setuid, setgid or sticky bit, and
// the .zip itself private to the user.
func TestCompressAFolderBesideIt(t *testing.T) {
	dir, home := newHome(t)
	blog := blogSite(t, dir)
	stamp := time.Date(2026, 11, 3, 10, 20, 30, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(blog, "index.php"), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	a := compress(t, home, "public_html/blog", "public_html/blog.zip")
	zipPath := filepath.Join(dir, "public_html", "blog.zip")
	wantCompressed(t, a, zipPath, CompressResult{Files: 4, Folders: 2, Bytes: int64(13 + 21 + 10 + 3500)})
	bodies := sameZip(t, zipPath,
		"css/ drwxr-xr-x store",
		"css/site.css -rw-r--r-- deflate",
		"index.php -rw-r--r-- deflate",
		"run.sh -rwxr-xr-x deflate",
		"uploads/ drwxr-xr-x store",
		"wp-config.php -rw------- deflate",
	)
	if bodies["index.php"] != "<?php echo 1;" || bodies["css/site.css"] != strings.Repeat("body{}\n", 500) {
		t.Fatalf("bodies %q", bodies)
	}
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.File {
		if f.Name == "index.php" && !f.Modified.Equal(stamp) {
			t.Fatalf("index.php modified %v, want %v", f.Modified, stamp)
		}
	}
	r.Close()
	info, _ := os.Lstat(zipPath)
	if info.Mode() != 0o600 {
		t.Fatalf("the zip is %v, want only the user's", info.Mode())
	}
	noTemporaries(t, filepath.Join(dir, "public_html"))
}

// TestCompressTickedNames: names ticked in one folder are packed with
// their own names at the top; nothing else in the folder is.
func TestCompressTickedNames(t *testing.T) {
	dir, home := newHome(t)
	site := filepath.Join(dir, "public_html")
	write(t, filepath.Join(site, "index.php"), "<?php", 0o644)
	write(t, filepath.Join(site, "other.txt"), "not ticked", 0o644)
	write(t, filepath.Join(site, "wp-content", "themes", "a.css"), "a", 0o644)
	a := compress(t, home, "public_html", "public_html/pick.zip", "wp-content", "index.php")
	wantCompressed(t, a, filepath.Join(site, "pick.zip"), CompressResult{Files: 2, Folders: 2, Bytes: 6})
	sameZip(t, filepath.Join(site, "pick.zip"),
		"index.php -rw-r--r-- deflate",
		"wp-content/ drwxr-xr-x store",
		"wp-content/themes/ drwxr-xr-x store",
		"wp-content/themes/a.css -rw-r--r-- deflate",
	)
	noTemporaries(t, site)
}

// TestCompressSkipsTheLockedFolder: in the home, the web server's working
// folder is left out and counted, and nothing in it is read; a folder of
// that name anywhere else is an ordinary folder.
func TestCompressSkipsTheLockedFolder(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "public_html", "index.php"), "<?php", 0o644)
	write(t, filepath.Join(dir, "public_html", ".lsns", "kept.txt"), "kept", 0o644)
	write(t, filepath.Join(dir, ".lsns", "tmp", "sess"), "secret", 0o600)
	a := compress(t, home, "", "site.zip", "public_html", ".lsns")
	wantCompressed(t, a, filepath.Join(dir, "site.zip"), CompressResult{Files: 2, Folders: 2, Bytes: 9, Locked: 1})
	sameZip(t, filepath.Join(dir, "site.zip"),
		"public_html/ drwxr-xr-x store",
		"public_html/.lsns/ drwxr-xr-x store",
		"public_html/.lsns/kept.txt -rw-r--r-- deflate",
		"public_html/index.php -rw-r--r-- deflate",
	)
	wantError(t, compress(t, home, ".lsns", "lsns.zip"), ErrLocked)
	wantError(t, compress(t, home, ".lsns/tmp", ".lsns/tmp/t.zip", "sess"), ErrLocked)
	wantError(t, compress(t, home, ".lsns/tmp", ".lsns/tmp.zip"), ErrLocked)
	noTemporaries(t, dir)
	noTemporaries(t, filepath.Join(dir, ".lsns"))
}

// TestCompressNeverFollowsALink: links are left out and counted, their
// targets never read; devices, pipes and sockets are left out and counted;
// a folder to compress that is a link, or a path through one, is refused.
func TestCompressNeverFollowsALink(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "secret", "key.txt"), "the target", 0o600)
	site := filepath.Join(dir, "public_html")
	write(t, filepath.Join(site, "index.php"), "<?php", 0o644)
	for name, target := range map[string]string{"key.txt": "../secret/key.txt", "outside": "../secret", "gone": "nowhere"} {
		if err := os.Symlink(target, filepath.Join(site, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Mkfifo(filepath.Join(site, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	special := 1
	if os.Geteuid() == 0 {
		if err := unix.Mknod(filepath.Join(site, "null"), unix.S_IFCHR|0o600, int(unix.Mkdev(1, 3))); err != nil {
			t.Fatal(err)
		}
		special++
	}
	a := compress(t, home, "public_html", "site.zip")
	wantCompressed(t, a, filepath.Join(dir, "site.zip"), CompressResult{Files: 1, Bytes: 5, Links: 3, Special: special})
	sameZip(t, filepath.Join(dir, "site.zip"), "index.php -rw-r--r-- deflate")
	// Ticked links and pipes are left out the same way.
	a = compress(t, home, "public_html", "public_html/pick.zip", "key.txt", "outside", "pipe", "index.php")
	wantCompressed(t, a, filepath.Join(site, "pick.zip"), CompressResult{Files: 1, Bytes: 5, Links: 2, Special: 1})
	if err := os.Symlink("public_html", filepath.Join(dir, "www")); err != nil {
		t.Fatal(err)
	}
	wantError(t, compress(t, home, "www", "www.zip"), ErrIsLink)
	wantError(t, compress(t, home, "www", "www/a.zip", "index.php"), ErrIsLink)
	wantError(t, compress(t, home, "public_html/outside", "public_html/outside-2.zip"), ErrIsLink)
	noTemporaries(t, dir)
	noTemporaries(t, site)
}

// TestCompressChecksWhatItIsGiven: a folder or ticked name that is not
// there, and a folder that is a file, are refused.
func TestCompressChecksWhatItIsGiven(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "public_html", "index.php"), "<?php", 0o644)
	wantError(t, compress(t, home, "missing", "missing.zip"), ErrNotFound)
	wantError(t, compress(t, home, "public_html/missing", "public_html/missing.zip"), ErrNotFound)
	wantError(t, compress(t, home, "missing", "missing/a.zip", "index.php"), ErrNotFound)
	wantError(t, compress(t, home, "public_html", "public_html/a.zip", "index.php", "missing"), ErrNotFound)
	wantError(t, compress(t, home, "public_html/index.php", "public_html/index.zip"), ErrNotAFolder)
	sameTree(t, dir, "public_html folder rwxr-xr-x", "public_html/index.php file rw-r--r--")
}

// TestCompressRefusesATakenName: the .zip's name must be free; a file, a
// folder or a link there is left alone.
func TestCompressRefusesATakenName(t *testing.T) {
	dir, home := newHome(t)
	blogSite(t, dir)
	site := filepath.Join(dir, "public_html")
	write(t, filepath.Join(site, "blog.zip"), "mine", 0o644)
	wantError(t, compress(t, home, "public_html/blog", "public_html/blog.zip"), ErrExists)
	if err := os.Mkdir(filepath.Join(site, "folder.zip"), 0o755); err != nil {
		t.Fatal(err)
	}
	wantError(t, compress(t, home, "public_html/blog", "public_html/folder.zip"), ErrExists)
	if err := os.Symlink("nowhere", filepath.Join(site, "link.zip")); err != nil {
		t.Fatal(err)
	}
	wantError(t, compress(t, home, "public_html/blog", "public_html/link.zip"), ErrExists)
	wantError(t, compress(t, home, "public_html", "public_html/blog.zip", "blog"), ErrExists)
	if got := readFile(t, filepath.Join(site, "blog.zip")); got != "mine" {
		t.Fatalf("blog.zip is %q", got)
	}
	noTemporaries(t, site)
}

// TestCompressBoundsEntriesBytesAndNames: more names than the bound (left
// out ones count too), more bytes, or longer names in all are refused
// before anything is written.
func TestCompressBoundsEntriesBytesAndNames(t *testing.T) {
	dir, home := newHome(t)
	site := filepath.Join(dir, "public_html")
	write(t, filepath.Join(site, "a.txt"), "aaaa", 0o644)
	write(t, filepath.Join(site, "b.txt"), "bbbb", 0o644)
	write(t, filepath.Join(site, "d", "c.txt"), "cccc", 0o644)
	if err := os.Symlink("a.txt", filepath.Join(site, "link")); err != nil {
		t.Fatal(err)
	}
	// Five names: a.txt, b.txt, d, d/c.txt and link.
	low := compressBounds{entries: 4, bytes: 1 << 20, names: 1 << 20, time: time.Hour}
	withCompressLimits(t, low)
	wantError(t, compress(t, home, "public_html", "site.zip"), ErrTooMany)
	wantError(t, compress(t, home, "public_html", "public_html/pick.zip", "a.txt", "b.txt", "d", "link"), ErrTooMany)
	low.entries = 5
	withCompressLimits(t, low)
	wantCompressed(t, compress(t, home, "public_html", "site.zip"), filepath.Join(dir, "site.zip"), CompressResult{Files: 3, Folders: 1, Bytes: 12, Links: 1})
	os.Remove(filepath.Join(dir, "site.zip"))
	low.bytes = 11
	withCompressLimits(t, low)
	wantError(t, compress(t, home, "public_html", "site.zip"), ErrTooLarge)
	low.bytes, low.names = 12, int64(len("a.txt b.txt d/ d/c.txt link"))-1
	withCompressLimits(t, low)
	wantError(t, compress(t, home, "public_html", "site.zip"), ErrTooMany)
	sameTree(t, dir, "public_html folder rwxr-xr-x", "public_html/a.txt file rw-r--r--", "public_html/b.txt file rw-r--r--",
		"public_html/d folder rwxr-xr-x", "public_html/d/c.txt file rw-r--r--", "public_html/link link rwxrwxrwx")
}

// TestCompressBoundsAreTheProtocols: the bounds a compress applies are the
// ones the protocol states.
func TestCompressBoundsAreTheProtocols(t *testing.T) {
	want := compressBounds{entries: MaxCompressEntries, bytes: MaxCompressBytes, names: maxZipDirectoryBytes, time: CompressTime}
	if compressLimits != want {
		t.Fatalf("compressLimits %+v, want %+v", compressLimits, want)
	}
}

// TestCompressSkipsNamesTheFileManagerCannotShow: a name that is not UTF-8
// or holds a control character, or a folder past MaxDepth from the home,
// is left out and counted, as a list skips it.
func TestCompressSkipsNamesTheFileManagerCannotShow(t *testing.T) {
	dir, home := newHome(t)
	site := filepath.Join(dir, "public_html")
	write(t, filepath.Join(site, "ok.txt"), "ok", 0o644)
	write(t, filepath.Join(site, "bad\x01name.txt"), "x", 0o644)
	write(t, filepath.Join(site, "latin\xe9.txt"), "x", 0o644)
	// public_html is one name deep; 63 folders more reach MaxDepth, and the
	// 64th is past it.
	deep := filepath.Join(append([]string{site}, strings.Split(strings.Repeat("d/", MaxDepth), "/")...)...)
	write(t, filepath.Join(deep, "deep.txt"), "x", 0o644)
	a := compress(t, home, "public_html", "site.zip")
	wantCompressed(t, a, filepath.Join(dir, "site.zip"), CompressResult{Files: 1, Folders: MaxDepth - 1, Bytes: 2, Unusable: 3})
	list, _ := zipped(t, filepath.Join(dir, "site.zip"))
	if len(list) != MaxDepth || list[len(list)-1] != "ok.txt -rw-r--r-- deflate" {
		t.Fatalf("entries %d: %v", len(list), list[len(list)-1])
	}
}

// TestCompressChecksTheFreeSpaceFirst: the .zip's disk must have room, for
// the user, for the files it packs and a margin; a disk that reports no
// size at all is let be.
func TestCompressChecksTheFreeSpaceFirst(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "public_html", "a.bin"), strings.Repeat("x", 3<<20), 0o644)
	var blocks, free uint64
	old := fstatfs
	fstatfs = func(fd int, st *unix.Statfs_t) error {
		if err := old(fd, st); err != nil {
			return err
		}
		st.Bsize, st.Frsize, st.Blocks, st.Bfree, st.Bavail = 4096, 4096, blocks, free/4096, free/4096
		return nil
	}
	defer func() { fstatfs = old }()
	blocks, free = 1<<30, 3<<20
	wantError(t, compress(t, home, "public_html", "site.zip"), ErrNoSpace)
	blocks, free = 1<<30, 64<<20
	wantError(t, compress(t, home, "public_html", "site.zip"), ErrNoSpace)
	sameTree(t, dir, "public_html folder rwxr-xr-x", "public_html/a.bin file rw-r--r--")
	blocks, free = 0, 0
	wantCompressed(t, compress(t, home, "public_html", "site.zip"), filepath.Join(dir, "site.zip"), CompressResult{Files: 1, Bytes: 3 << 20})
	os.Remove(filepath.Join(dir, "site.zip"))
	blocks, free = 1<<30, 1<<30
	wantCompressed(t, compress(t, home, "public_html", "site.zip"), filepath.Join(dir, "site.zip"), CompressResult{Files: 1, Bytes: 3 << 20})
}

// TestCompressReportsAFullDiskOrQuota: a write that fails for space ends
// the compress with the quota or disk code, and nothing it wrote stays.
func TestCompressReportsAFullDiskOrQuota(t *testing.T) {
	for errno, code := range map[unix.Errno]string{unix.EDQUOT: ErrQuota, unix.ENOSPC: ErrNoSpace} {
		dir, home := newHome(t)
		blog := blogSite(t, dir)
		// The zip is written through a buffer: enough bytes that do not
		// pack make more than one write.
		write(t, filepath.Join(blog, "photo.jpg"), noise(64<<10), 0o644)
		writes := 0
		old := writeTo
		t.Cleanup(func() { writeTo = old })
		writeTo = func(f *os.File, p []byte) (int, error) {
			if writes++; writes > 1 {
				return 0, errno
			}
			return f.Write(p)
		}
		wantError(t, compress(t, home, "public_html/blog", "public_html/blog.zip"), code)
		writes = 0
		wantError(t, compress(t, home, "public_html", "public_html/blog.zip", "blog"), code)
		writeTo = old
		noTemporaries(t, filepath.Join(dir, "public_html"))
		if _, err := os.Lstat(filepath.Join(dir, "public_html", "blog.zip")); err == nil {
			t.Fatal("a zip stayed")
		}
	}
}

// noise is n bytes that do not pack, the same every run.
func noise(n int) string {
	r := rand.New(rand.NewPCG(1, 2))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return string(b)
}

// TestCompressAnEmptyFolder makes a valid, empty .zip.
func TestCompressAnEmptyFolder(t *testing.T) {
	dir, home := newHome(t)
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	wantCompressed(t, compress(t, home, "empty", "empty.zip"), filepath.Join(dir, "empty.zip"), CompressResult{})
	sameZip(t, filepath.Join(dir, "empty.zip"))
	if info, _ := os.Lstat(filepath.Join(dir, "empty.zip")); info.Size() != 22 {
		t.Fatalf("an empty zip of %d bytes", info.Size())
	}
}

// TestCompressNeverReadsItsOwnZip: the hidden file the .zip is written to
// is never read into it, even when a hard link to it appears in the folder
// being packed.
func TestCompressNeverReadsItsOwnZip(t *testing.T) {
	dir, home := newHome(t)
	blog := blogSite(t, dir)
	site := filepath.Join(dir, "public_html")
	old := betweenWalks
	betweenWalks = func() {
		hidden, _ := filepath.Glob(filepath.Join(site, ".sifruno-*.tmp"))
		if len(hidden) != 1 {
			t.Errorf("hidden files %v", hidden)
			return
		}
		if info, err := os.Lstat(hidden[0]); err != nil || info.Mode() != 0o600 {
			t.Errorf("the hidden file is %v, %v", info, err)
		}
		if err := os.Link(hidden[0], filepath.Join(blog, "self.zip")); err != nil {
			t.Error(err)
		}
	}
	defer func() { betweenWalks = old }()
	a := compress(t, home, "public_html/blog", "public_html/blog.zip")
	wantCompressed(t, a, filepath.Join(site, "blog.zip"), CompressResult{Files: 4, Folders: 2, Bytes: int64(13 + 21 + 10 + 3500)})
	list, _ := zipped(t, filepath.Join(site, "blog.zip"))
	for _, e := range list {
		if strings.HasPrefix(e, "self.zip") {
			t.Fatalf("the zip holds itself: %v", list)
		}
	}
	noTemporaries(t, site)
}

// Missing inputs invalidate the first walk, even when the second listing
// no longer contains them. A destination taken meanwhile stays untouched.
func TestCompressChangesBetweenWalks(t *testing.T) {
	dir, home := newHome(t)
	blog := blogSite(t, dir)
	site := filepath.Join(dir, "public_html")
	old := betweenWalks
	defer func() { betweenWalks = old }()
	betweenWalks = func() {
		os.Remove(filepath.Join(blog, "index.php"))
		os.RemoveAll(filepath.Join(blog, "css"))
	}
	wantError(t, compress(t, home, "public_html/blog", "public_html/blog.zip"), ErrChanged)
	noTemporaries(t, site)
	if _, err := os.Lstat(filepath.Join(site, "blog.zip")); !os.IsNotExist(err) {
		t.Fatal("a partial archive was published")
	}
	betweenWalks = func() { write(t, filepath.Join(site, "blog.zip"), "theirs", 0o644) }
	wantError(t, compress(t, home, "public_html/blog", "public_html/blog.zip"), ErrExists)
	if got := readFile(t, filepath.Join(site, "blog.zip")); got != "theirs" {
		t.Fatalf("blog.zip is %q", got)
	}
	noTemporaries(t, site)
}

func TestCompressRejectsChangedSelection(t *testing.T) {
	for _, change := range []string{"removed", "grew", "truncated", "replaced", "renamed"} {
		t.Run(change, func(t *testing.T) {
			dir, home := newHome(t)
			path := filepath.Join(blogSite(t, dir), "index.php")
			old := betweenWalks
			t.Cleanup(func() { betweenWalks = old })
			betweenWalks = func() {
				var err error
				switch change {
				case "removed":
					err = os.Remove(path)
				case "grew":
					err = os.Truncate(path, 1<<20)
				case "truncated":
					err = os.Truncate(path, 1)
				case "replaced", "renamed":
					err = os.Rename(path, path+".old")
					if change == "replaced" {
						write(t, path, "same length!!", 0o644)
					}
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			wantError(t, compress(t, home, "public_html/blog", "public_html/blog/pick.zip", "index.php"), ErrChanged)
			noTemporaries(t, filepath.Dir(path))
			if _, err := os.Lstat(filepath.Join(filepath.Dir(path), "pick.zip")); !os.IsNotExist(err) {
				t.Fatal("published a changed selection")
			}
		})
	}
}

func TestCompressShortReadFails(t *testing.T) {
	dir, home := newHome(t)
	path := filepath.Join(dir, "large")
	write(t, path, noise(1<<20), 0o600)
	old := writeTo
	t.Cleanup(func() { writeTo = old })
	writeTo = func(f *os.File, p []byte) (int, error) {
		writeTo = old
		if err := os.Truncate(path, 0); err != nil {
			t.Fatal(err)
		}
		return old(f, p)
	}
	wantError(t, compress(t, home, "", "partial.zip", "large"), ErrChanged)
	noTemporaries(t, dir)
	if _, err := os.Lstat(filepath.Join(dir, "partial.zip")); !os.IsNotExist(err) {
		t.Fatal("published a short read")
	}
}

// TestCompressStopsAtItsTimeLimit: a compress that runs past its time
// stops, removes what it wrote and answers time_limit.
func TestCompressStopsAtItsTimeLimit(t *testing.T) {
	dir, home := newHome(t)
	blogSite(t, dir)
	withCompressLimits(t, compressBounds{entries: MaxCompressEntries, bytes: MaxCompressBytes, names: maxZipDirectoryBytes, time: time.Nanosecond})
	wantError(t, compress(t, home, "public_html/blog", "public_html/blog.zip"), ErrTimeLimit)
	noTemporaries(t, filepath.Join(dir, "public_html"))
	if _, err := os.Lstat(filepath.Join(dir, "public_html", "blog.zip")); err == nil {
		t.Fatal("a zip stayed")
	}
}

func TestCompressDeadlineDuringPacking(t *testing.T) {
	for _, stage := range []string{"directory after listing", "final write"} {
		t.Run(stage, func(t *testing.T) {
			dir, home := newHome(t)
			if err := os.MkdirAll(filepath.Join(dir, "tree", "empty"), 0o755); err != nil {
				t.Fatal(err)
			}
			oldClock, oldBetween, oldWrite := compressNow, betweenWalks, writeTo
			t.Cleanup(func() { compressNow, betweenWalks, writeTo = oldClock, oldBetween, oldWrite })
			start := time.Now()
			compressNow = func() time.Time { return start }
			wrote := false
			betweenWalks = func() {
				listed := false
				compressNow = func() time.Time {
					if stage == "directory after listing" && listed || wrote {
						return start.Add(CompressTime)
					}
					listed = true
					return start
				}
				writeTo = func(f *os.File, p []byte) (int, error) {
					wrote = true
					return oldWrite(f, p)
				}
			}
			wantError(t, compress(t, home, "tree", "tree.zip"), ErrTimeLimit)
			if wrote != (stage == "final write") {
				t.Fatalf("unexpected write at %s", stage)
			}
			noTemporaries(t, dir)
			if _, err := os.Lstat(filepath.Join(dir, "tree.zip")); !os.IsNotExist(err) {
				t.Fatal("published an expired archive")
			}
		})
	}
}

// TestCompressThenExtract: what a compress packs, an extract unpacks to the
// same tree, with extract's own permission bits.
func TestCompressThenExtract(t *testing.T) {
	dir, home := newHome(t)
	blogSite(t, dir)
	wantCompressed(t, compress(t, home, "public_html/blog", "public_html/blog.zip"), filepath.Join(dir, "public_html", "blog.zip"),
		CompressResult{Files: 4, Folders: 2, Bytes: int64(13 + 21 + 10 + 3500)})
	wantResult(t, extract(t, home, "public_html/blog.zip", "copy", false), ExtractResult{NewFolder: true, Files: 4, Folders: 2, Bytes: 13 + 21 + 10 + 3500})
	sameTree(t, filepath.Join(dir, "copy"),
		"css folder rwxr-xr-x", "css/site.css file rw-r--r--", "index.php file rw-r--r--", "run.sh file rwxr-xr-x",
		"uploads folder rwxr-xr-x", "wp-config.php file rw-r--r--")
	if readFile(t, filepath.Join(dir, "copy", "css", "site.css")) != strings.Repeat("body{}\n", 500) {
		t.Fatal("site.css differs")
	}
}

// TestCompressRefusesWhatTheUserCannotRead: a folder or file the user may
// not read, or a folder the .zip would go in that the user may not write,
// is refused as permission before anything is written. Root may read and
// write anything, so this runs as another user only.
func TestCompressRefusesWhatTheUserCannotRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	dir, home := newHome(t)
	blog := blogSite(t, dir)
	site := filepath.Join(dir, "public_html")
	os.Chmod(filepath.Join(blog, "uploads"), 0o000)
	wantError(t, compress(t, home, "public_html/blog", "public_html/blog.zip"), ErrPermission)
	wantError(t, compress(t, home, "public_html/blog", "public_html/blog/u.zip", "uploads"), ErrPermission)
	os.Chmod(filepath.Join(blog, "uploads"), 0o755)
	os.Chmod(filepath.Join(blog, "wp-config.php"), 0o200)
	wantError(t, compress(t, home, "public_html/blog", "public_html/blog.zip"), ErrPermission)
	os.Chmod(filepath.Join(blog, "wp-config.php"), 0o600)
	os.Chmod(site, 0o555)
	wantError(t, compress(t, home, "public_html/blog", "public_html/blog.zip"), ErrPermission)
	os.Chmod(site, 0o755)
	noTemporaries(t, site)
	noTemporaries(t, blog)
	wantCompressed(t, compress(t, home, "public_html/blog", "public_html/blog.zip"), filepath.Join(site, "blog.zip"),
		CompressResult{Files: 4, Folders: 2, Bytes: int64(13 + 21 + 10 + 3500)})
}
