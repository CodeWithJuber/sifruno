//go:build linux

package sitefiles

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func copyNames(t *testing.T, home *os.File, path, to string, names ...string) Answer {
	t.Helper()
	a, rest := call(t, home, Request{Op: OpCopy, Path: path, To: to, Names: names}, nil)
	if len(rest) != 0 {
		t.Fatalf("copy answered %d bytes after its line", len(rest))
	}
	return a
}

func wantCopied(t *testing.T, a Answer, want CopyResult) {
	t.Helper()
	if a.Error != "" || a.Copy == nil {
		t.Fatalf("answer %+v, want a result", a)
	}
	if *a.Copy != want {
		t.Fatalf("result %+v, want %+v", *a.Copy, want)
	}
}

// blogTree is blogSite's tree as tree lists it, under prefix, with run.sh's
// setuid bit as the source has it (special) or dropped.
func blogTree(prefix string, special bool) []string {
	out := []string{
		prefix + " folder rwxr-xr-x",
		prefix + "/css folder rwxr-xr-x",
		prefix + "/css/site.css file rw-r--r--",
		prefix + "/index.php file rw-r--r--",
		prefix + "/run.sh file rwxr-xr-x",
		prefix + "/uploads folder rwxr-xr-x",
		prefix + "/wp-config.php file rw-------",
	}
	if special {
		out = append(out, prefix+"/run.sh carries a special bit")
	}
	return out
}

// TestCopyAFolderIntoAnotherFolder: a ticked folder is copied whole into
// another folder, files byte for byte with their permission bits, folders
// with theirs (a read-only one too), and no setuid, setgid or sticky bit.
func TestCopyAFolderIntoAnotherFolder(t *testing.T) {
	dir, home := newHome(t)
	blog := blogSite(t, dir)
	if err := os.Mkdir(filepath.Join(dir, "backup"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(blog, "css"), 0o555|os.ModeSetgid|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		os.Chmod(filepath.Join(dir, "backup", "blog", "css"), 0o755)
		os.Chmod(filepath.Join(blog, "css"), 0o755)
	})
	a := copyNames(t, home, "public_html", "backup", "blog")
	wantCopied(t, a, CopyResult{Files: 4, Folders: 3, Bytes: int64(13 + 21 + 10 + 3500)})
	want := blogTree("blog", false)
	want[1] = "blog/css folder r-xr-xr-x"
	sameTree(t, filepath.Join(dir, "backup"), want...)
	if got := readFile(t, filepath.Join(dir, "backup", "blog", "css", "site.css")); got != strings.Repeat("body{}\n", 500) {
		t.Fatalf("site.css copied as %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "backup", "blog", "wp-config.php")); got != "<?php define('X', 1);" {
		t.Fatalf("wp-config.php copied as %q", got)
	}
	noTemporaries(t, filepath.Join(dir, "backup"))
	// The source is left as it was.
	if readFile(t, filepath.Join(blog, "index.php")) != "<?php echo 1;" {
		t.Fatal("the source changed")
	}
}

// TestCopyTickedNames: several ticked names, files and a folder, go into
// the home, and an empty folder is copied empty.
func TestCopyTickedNames(t *testing.T) {
	dir, home := newHome(t)
	blogSite(t, dir)
	a := copyNames(t, home, "public_html/blog", "", "index.php", "uploads", "wp-config.php")
	wantCopied(t, a, CopyResult{Files: 2, Folders: 1, Bytes: 13 + 21})
	for _, name := range []string{"index.php", "uploads", "wp-config.php"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s was not copied: %v", name, err)
		}
	}
	noTemporaries(t, dir)
}

// TestCopyRefusesATakenName: a ticked name the destination already has, as
// a file, a folder or a link, refuses the whole copy before anything is
// written, and nothing is replaced.
func TestCopyRefusesATakenName(t *testing.T) {
	dir, home := newHome(t)
	blogSite(t, dir)
	backup := filepath.Join(dir, "backup")
	write(t, filepath.Join(backup, "index.php"), "mine", 0o644)
	wantError(t, copyNames(t, home, "public_html/blog", "backup", "css", "index.php"), ErrExists)
	sameTree(t, backup, "index.php file rw-r--r--")
	os.Remove(filepath.Join(backup, "index.php"))
	if err := os.Symlink("/etc", filepath.Join(backup, "css")); err != nil {
		t.Fatal(err)
	}
	wantError(t, copyNames(t, home, "public_html/blog", "backup", "css"), ErrExists)
	sameTree(t, backup, "css link rwxrwxrwx")
}

// TestCopyRemovesWhatItPlacedWhenANameAppears: a name that appears in the
// destination while the copy runs stops it at that name, and the copies
// already put in place are removed again.
func TestCopyRemovesWhatItPlacedWhenANameAppears(t *testing.T) {
	dir, home := newHome(t)
	blogSite(t, dir)
	backup := filepath.Join(dir, "backup")
	if err := os.Mkdir(backup, 0o755); err != nil {
		t.Fatal(err)
	}
	old := betweenWalks
	t.Cleanup(func() { betweenWalks = old })
	betweenWalks = func() { write(t, filepath.Join(backup, "wp-config.php"), "theirs", 0o644) }
	wantError(t, copyNames(t, home, "public_html/blog", "backup", "css", "index.php", "wp-config.php"), ErrExists)
	sameTree(t, backup, "wp-config.php file rw-r--r--")
	if readFile(t, filepath.Join(backup, "wp-config.php")) != "theirs" {
		t.Fatal("the name that appeared was replaced")
	}
}

// TestCopyNeverFollowsALink: a link inside a copied folder, and a ticked
// link, are left out and counted; a destination or source folder that is,
// or goes through, a link is refused.
func TestCopyNeverFollowsALink(t *testing.T) {
	dir, home := newHome(t)
	blog := blogSite(t, dir)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret"), "outside", 0o644)
	if err := os.Symlink(outside, filepath.Join(blog, "out")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(dir, "public_html", "secret")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(blog, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "backup"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := copyNames(t, home, "public_html", "backup", "blog", "secret")
	wantCopied(t, a, CopyResult{Files: 4, Folders: 3, Bytes: int64(13 + 21 + 10 + 3500), Links: 2, Special: 1})
	sameTree(t, filepath.Join(dir, "backup"), blogTree("blog", false)...)
	if err := os.Symlink(outside, filepath.Join(dir, "away")); err != nil {
		t.Fatal(err)
	}
	wantError(t, copyNames(t, home, "public_html/blog", "away", "index.php"), ErrIsLink)
	wantError(t, copyNames(t, home, "away", "backup", "secret"), ErrIsLink)
	wantError(t, copyNames(t, home, "public_html/blog/out", "backup", "secret"), ErrIsLink)
	if _, err := os.Lstat(filepath.Join(outside, "index.php")); err == nil {
		t.Fatal("the copy wrote through a link")
	}
}

// TestCopyChecksWhatItIsGiven: a folder or ticked name that is not there,
// a file where a folder is asked for, and the locked folder are refused.
func TestCopyChecksWhatItIsGiven(t *testing.T) {
	dir, home := newHome(t)
	blogSite(t, dir)
	if err := os.MkdirAll(filepath.Join(dir, ".lsns", "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	wantError(t, copyNames(t, home, "public_html/blog", "nowhere", "index.php"), ErrNotFound)
	wantError(t, copyNames(t, home, "public_html/blog", "", "gone.php"), ErrNotFound)
	wantError(t, copyNames(t, home, "public_html/blog", "public_html/blog/index.php", "css"), ErrNotAFolder)
	// Refused as the request is read, before any file is opened.
	wantError(t, copyNames(t, home, "", "public_html", ".lsns"), ErrInvalid)
	wantError(t, copyNames(t, home, ".lsns", "public_html", "tmp"), ErrInvalid)
	wantError(t, copyNames(t, home, "public_html/blog", ".lsns/tmp", "index.php"), ErrInvalid)
	os.RemoveAll(filepath.Join(dir, ".lsns"))
	if err := os.MkdirAll(filepath.Join(dir, "public_html", "old", ".lsns", "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	wantError(t, copyNames(t, home, "public_html/old", "", ".lsns"), ErrInvalid)
	if _, err := os.Lstat(filepath.Join(dir, ".lsns")); err == nil {
		t.Fatal("a copy planted the locked folder in the home")
	}
	wantError(t, copyNames(t, home, "public_html", "public_html", "blog"), ErrInvalid)
	wantError(t, copyNames(t, home, "public_html", "public_html/blog/css", "blog"), ErrInvalid)
	noTemporaries(t, dir)
	noTemporaries(t, filepath.Join(dir, "public_html"))
}

// TestCopyReportsAFullDiskOrQuota: a write that fails for space ends the
// copy with the quota or disk code, and nothing it wrote stays.
func TestCopyReportsAFullDiskOrQuota(t *testing.T) {
	for errno, code := range map[unix.Errno]string{unix.EDQUOT: ErrQuota, unix.ENOSPC: ErrNoSpace} {
		dir, home := newHome(t)
		blogSite(t, dir)
		backup := filepath.Join(dir, "backup")
		if err := os.Mkdir(backup, 0o755); err != nil {
			t.Fatal(err)
		}
		writes := 0
		old := writeTo
		writeTo = func(f *os.File, p []byte) (int, error) {
			if writes++; writes > 2 {
				return 0, errno
			}
			return f.Write(p)
		}
		wantError(t, copyNames(t, home, "public_html", "backup", "blog"), code)
		writeTo = old
		sameTree(t, backup)
	}
}

// TestCopyChecksTheFreeSpaceFirst: less free room than the files, a block
// for each and the margin refuses the copy before anything is written.
func TestCopyChecksTheFreeSpaceFirst(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "public_html", "a.bin"), strings.Repeat("x", 3<<20), 0o644)
	if err := os.Mkdir(filepath.Join(dir, "backup"), 0o755); err != nil {
		t.Fatal(err)
	}
	var free uint64
	old := fstatfs
	fstatfs = func(fd int, st *unix.Statfs_t) error {
		if err := old(fd, st); err != nil {
			return err
		}
		st.Bsize, st.Frsize, st.Blocks, st.Bfree, st.Bavail = 4096, 4096, 1<<30, free/4096, free/4096
		return nil
	}
	defer func() { fstatfs = old }()
	free = 64 << 20
	wantError(t, copyNames(t, home, "public_html", "backup", "a.bin"), ErrNoSpace)
	sameTree(t, filepath.Join(dir, "backup"))
	free = 1 << 30
	wantCopied(t, copyNames(t, home, "public_html", "backup", "a.bin"), CopyResult{Files: 1, Bytes: 3 << 20})
}

// TestCopyIsBounded: past the compress bounds of names read or bytes, the
// copy is refused before anything is written.
func TestCopyIsBounded(t *testing.T) {
	dir, home := newHome(t)
	blogSite(t, dir)
	if err := os.Mkdir(filepath.Join(dir, "backup"), 0o755); err != nil {
		t.Fatal(err)
	}
	withCompressLimits(t, compressBounds{entries: 5, bytes: MaxCompressBytes, names: maxZipDirectoryBytes, time: CompressTime})
	wantError(t, copyNames(t, home, "public_html", "backup", "blog"), ErrTooMany)
	withCompressLimits(t, compressBounds{entries: MaxCompressEntries, bytes: 100, names: maxZipDirectoryBytes, time: CompressTime})
	wantError(t, copyNames(t, home, "public_html", "backup", "blog"), ErrTooLarge)
	withCompressLimits(t, compressBounds{entries: MaxCompressEntries, bytes: MaxCompressBytes, names: maxZipDirectoryBytes, time: time.Nanosecond})
	wantError(t, copyNames(t, home, "public_html", "backup", "blog"), ErrTimeLimit)
	sameTree(t, filepath.Join(dir, "backup"))
}

// TestCopyChangedBetweenWalks: a file that changes between the check and
// the copy refuses the copy, and nothing it wrote stays.
func TestCopyChangedBetweenWalks(t *testing.T) {
	dir, home := newHome(t)
	blog := blogSite(t, dir)
	if err := os.Mkdir(filepath.Join(dir, "backup"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := betweenWalks
	t.Cleanup(func() { betweenWalks = old })
	betweenWalks = func() { write(t, filepath.Join(blog, "index.php"), "<?php echo 22;", 0o644) }
	wantError(t, copyNames(t, home, "public_html", "backup", "blog"), ErrChanged)
	sameTree(t, filepath.Join(dir, "backup"))
}

// TestCopyDiscardOpensClosedFolders: what a copy removes on a failure may
// hold folders its own bits already closed to the user; the discard opens
// them first, so nothing stays.
func TestCopyDiscardOpensClosedFolders(t *testing.T) {
	dir, _ := newHome(t)
	write(t, filepath.Join(dir, "made", "a", "b", "f"), "x", 0o444)
	for _, p := range []string{"made/a/b", "made/a"} {
		if err := os.Chmod(filepath.Join(dir, p), 0o500); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(dir, "made"), 0o000); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	discardTree(fd, "made")
	if _, err := os.Lstat(filepath.Join(dir, "made")); err == nil {
		t.Fatal("the discarded copy stayed")
	}
}

// TestCopyRefusesWhatTheUserCannotRead: a file or folder the user may not
// read, or a destination the user may not write, refuses the copy before
// anything is written. Root may read and write anything, so this runs as
// another user only.
func TestCopyRefusesWhatTheUserCannotRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	dir, home := newHome(t)
	blog := blogSite(t, dir)
	backup := filepath.Join(dir, "backup")
	if err := os.Mkdir(backup, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(filepath.Join(blog, "wp-config.php"), 0o200)
	wantError(t, copyNames(t, home, "public_html", "backup", "blog"), ErrPermission)
	os.Chmod(filepath.Join(blog, "wp-config.php"), 0o600)
	os.Chmod(backup, 0o555)
	wantError(t, copyNames(t, home, "public_html", "backup", "blog"), ErrPermission)
	os.Chmod(backup, 0o755)
	sameTree(t, backup)
	wantCopied(t, copyNames(t, home, "public_html", "backup", "blog"), CopyResult{Files: 4, Folders: 3, Bytes: int64(13 + 21 + 10 + 3500)})
}

// TestCopyRefusesTheLockedFolderPastValidate: the copy itself refuses the
// home's locked folder too, should a request ever reach it unchecked.
func TestCopyRefusesTheLockedFolderPastValidate(t *testing.T) {
	dir, home := newHome(t)
	if err := os.MkdirAll(filepath.Join(dir, "public_html", "old", ".lsns"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, r := range []Request{
		{Op: OpCopy, Path: "public_html/old", To: "", Names: []string{".lsns"}},
		{Op: OpCopy, Path: "", To: "public_html", Names: []string{".lsns"}},
		{Op: OpCopy, Path: "public_html", To: ".lsns", Names: []string{"old"}},
	} {
		var out bytes.Buffer
		s := &server{home: int(home.Fd()), out: &out}
		names, _ := SplitPath(r.Path)
		to, _ := SplitPath(r.To)
		if err := s.copyNames(r, names, to); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), `"error":"locked"`) {
			t.Fatalf("%+v answered %s", r, out.String())
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, ".lsns")); err == nil {
		t.Fatal("the locked folder was planted")
	}
}

// TestCopyMakesDurableOnlyWhatItWrote: every file and folder the copy made
// is fsynced before it is renamed into the destination, and so is the
// destination that takes the names; nothing flushes the whole filesystem,
// which every site on the disk shares.
func TestCopyMakesDurableOnlyWhatItWrote(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "src", "a.txt"), "a", 0o644)
	write(t, filepath.Join(dir, "src", "d", "b.txt"), "b", 0o644)
	if err := os.Mkdir(filepath.Join(dir, "backup"), 0o755); err != nil {
		t.Fatal(err)
	}
	seen := fsyncedNames(t, nil)
	wantCopied(t, copyNames(t, home, "src", "backup", "a.txt", "d"), CopyResult{Files: 2, Folders: 1, Bytes: 2})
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
	for _, want := range []string{hidden + "/a.txt", hidden + "/d/b.txt", hidden + "/d", hidden, "/backup"} {
		if count[want] != 1 {
			t.Errorf("%q fsynced %d times, want once: %v", want, count[want], *seen)
		}
	}
	if len(*seen) != 5 {
		t.Errorf("fsynced %d times, want 5 (two files, one folder, the hidden folder, the destination): %v", len(*seen), *seen)
	}
}

// TestCopyFailsWhenAnFsyncFails: a file or folder that cannot be made
// durable fails the copy, and nothing is left in the destination.
func TestCopyFailsWhenAnFsyncFails(t *testing.T) {
	cases := map[string]func(path string, dir bool) bool{
		"a file":          func(path string, dir bool) bool { return !dir },
		"a folder":        func(path string, dir bool) bool { return dir },
		"the destination": func(path string, dir bool) bool { return strings.HasSuffix(path, "/backup") },
	}
	for name, failOn := range cases {
		t.Run(name, func(t *testing.T) {
			dir, home := newHome(t)
			write(t, filepath.Join(dir, "src", "d", "b.txt"), "b", 0o644)
			backup := filepath.Join(dir, "backup")
			if err := os.Mkdir(backup, 0o755); err != nil {
				t.Fatal(err)
			}
			fsyncedNames(t, failOn)
			wantError(t, copyNames(t, home, "src", "backup", "d"), ErrNoSpace)
			sameTree(t, backup)
		})
	}
}
