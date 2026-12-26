//go:build linux

package sitefiles

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"sifruno/internal/htaccess"
)

// The helper runs fine as the test user: these tests use a temporary
// folder as the home, the way the broker runs it as a site's user.

func newHome(t *testing.T) (string, *os.File) {
	t.Helper()
	dir := t.TempDir()
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return dir, f
}

// call runs one request through Serve and returns the parsed answer and the
// bytes after the answer line.
func call(t *testing.T, home *os.File, r Request, body []byte) (Answer, []byte) {
	t.Helper()
	line, err := EncodeLine(r)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Serve(home, bytes.NewReader(append(line, body...)), &out); err != nil {
		t.Fatalf("%s %s: %v", r.Op, r.Path, err)
	}
	br := bufio.NewReader(&out)
	answerLine, err := ReadLine(br, MaxAnswerLine)
	if err != nil {
		t.Fatal(err)
	}
	a, err := ParseAnswer(r, answerLine)
	if err != nil {
		t.Fatalf("%s %s: answer %s does not check: %v", r.Op, r.Path, answerLine, err)
	}
	rest := new(bytes.Buffer)
	rest.ReadFrom(br)
	return a, rest.Bytes()
}

func wantError(t *testing.T, a Answer, code string) {
	t.Helper()
	if a.Error != code {
		t.Fatalf("answer %+v, want error %q", a, code)
	}
}

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestListShowsLinksWithoutFollowing(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "public_html", "index.php"), "<?php echo 1;", 0o644)
	os.Symlink("/etc/shadow", filepath.Join(dir, "public_html", "shadow"))
	os.Symlink("/etc", filepath.Join(dir, "public_html", "etc"))
	os.Mkdir(filepath.Join(dir, "public_html", "wp-content"), 0o755)
	syscall.Mkfifo(filepath.Join(dir, "public_html", "pipe"), 0o600)
	write(t, filepath.Join(dir, "public_html", "bad\nname"), "x", 0o644)
	write(t, filepath.Join(dir, "public_html", "bad\xffname"), "x", 0o644)
	a, _ := call(t, home, Request{Op: OpList, Path: "public_html"}, nil)
	got := map[string]Entry{}
	for _, e := range a.Entries {
		got[e.Name] = e
	}
	if len(a.Entries) != 5 || a.Skipped != 2 || a.Truncated {
		t.Fatalf("list %+v", a)
	}
	if e := got["index.php"]; e.Type != "file" || e.Size != 13 || e.Mode != "0644" {
		t.Fatalf("file %+v", e)
	}
	if got["shadow"].Type != "link" || got["etc"].Type != "link" || got["shadow"].Size != 0 {
		t.Fatalf("links must be listed as links: %+v %+v", got["shadow"], got["etc"])
	}
	if got["wp-content"].Type != "folder" || got["pipe"].Type != "other" {
		t.Fatalf("folder and pipe %+v %+v", got["wp-content"], got["pipe"])
	}
	if a.Entries[0].Name > a.Entries[1].Name {
		t.Fatal("entries must be sorted by name")
	}
	home0, _ := call(t, home, Request{Op: OpList}, nil)
	if len(home0.Entries) != 1 || home0.Entries[0].Name != "public_html" {
		t.Fatalf("home list %+v", home0)
	}
	// A path through a link is refused, so /etc is never listed.
	a, _ = call(t, home, Request{Op: OpList, Path: "public_html/etc"}, nil)
	wantError(t, a, ErrIsLink)
	a, _ = call(t, home, Request{Op: OpList, Path: "public_html/index.php"}, nil)
	wantError(t, a, ErrNotAFolder)
	a, _ = call(t, home, Request{Op: OpList, Path: "missing"}, nil)
	wantError(t, a, ErrNotFound)
}

func TestListStopsAtTheBound(t *testing.T) {
	dir, home := newHome(t)
	for i := range MaxEntries + 3 {
		f, err := os.Create(filepath.Join(dir, "f"+strconv.Itoa(i)))
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	a, _ := call(t, home, Request{Op: OpList}, nil)
	if len(a.Entries) != MaxEntries || !a.Truncated {
		t.Fatalf("listed %d, truncated %v", len(a.Entries), a.Truncated)
	}
}

func TestReadIsBoundedTextAndRefusesLinks(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "public_html", "index.php"), "<?php echo 'héllo';\n", 0o644)
	write(t, filepath.Join(dir, "public_html", "logo.png"), "\x89PNG\x00\x00", 0o644)
	write(t, filepath.Join(dir, "big.txt"), strings.Repeat("a", MaxTextBytes+1), 0o644)
	write(t, filepath.Join(dir, "exact.txt"), strings.Repeat("a", MaxTextBytes), 0o644)
	os.Symlink("/etc/shadow", filepath.Join(dir, "shadow"))
	os.Symlink("/etc/passwd", filepath.Join(dir, "passwd"))
	os.Symlink("/etc", filepath.Join(dir, "etc"))
	syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600)
	a, rest := call(t, home, Request{Op: OpRead, Path: "public_html/index.php"}, nil)
	if a.Error != "" || string(rest) != "<?php echo 'héllo';\n" || a.File.Size != int64(len(rest)) {
		t.Fatalf("read %+v %q", a, rest)
	}
	a, rest = call(t, home, Request{Op: OpRead, Path: "exact.txt"}, nil)
	if a.Error != "" || len(rest) != MaxTextBytes {
		t.Fatalf("a file of exactly the bound must read: %+v", a)
	}
	for path, code := range map[string]string{
		"public_html/logo.png": ErrBinary,
		"big.txt":              ErrTooLarge,
		"shadow":               ErrIsLink,
		"passwd":               ErrIsLink,
		"etc/passwd":           ErrIsLink,
		"public_html":          ErrIsAFolder,
		"pipe":                 ErrNotAFile,
		"missing.txt":          ErrNotFound,
	} {
		a, rest := call(t, home, Request{Op: OpRead, Path: path}, nil)
		wantError(t, a, code)
		if len(rest) != 0 {
			t.Fatalf("%s: a refusal must send no bytes", path)
		}
	}
	a, _ = call(t, home, Request{Op: OpRead, Path: "../etc/passwd"}, nil)
	wantError(t, a, ErrInvalid)
}

func TestDownloadStreamsTheWholeFile(t *testing.T) {
	dir, home := newHome(t)
	data := bytes.Repeat([]byte{0, 1, 2, 0xff}, 3<<18)
	if err := os.WriteFile(filepath.Join(dir, "backup.zip"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	os.Symlink("/etc/shadow", filepath.Join(dir, "shadow.zip"))
	a, rest := call(t, home, Request{Op: OpDownload, Path: "backup.zip"}, nil)
	if a.Error != "" || a.File.Size != int64(len(data)) || !bytes.Equal(rest, data) {
		t.Fatalf("download %+v, %d bytes", a, len(rest))
	}
	a, _ = call(t, home, Request{Op: OpDownload, Path: "shadow.zip"}, nil)
	wantError(t, a, ErrIsLink)
}

func noTemporaries(t *testing.T, dir string) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(dir, ".sifruno-*.tmp"))
	if len(matches) != 0 {
		t.Fatalf("temporary files left: %v", matches)
	}
}

func TestWriteIsAtomicAndKeepsTheMode(t *testing.T) {
	dir, home := newHome(t)
	index := filepath.Join(dir, "public_html", "index.php")
	write(t, index, "old", 0o640)
	old, err := os.Open(index)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	listed, _ := call(t, home, Request{Op: OpList, Path: "public_html"}, nil)
	loaded := listed.Entries[0].Version
	body := []byte("<?php echo 'new';\n")
	a, _ := call(t, home, Request{Op: OpWrite, Path: "public_html/index.php", Size: int64(len(body)), ExpectedVersion: loaded}, body)
	if a.Error != "" || a.File.Mode != "0640" || a.File.Version == loaded {
		t.Fatalf("write %+v", a)
	}
	after, _ := os.Stat(index)
	if got, _ := os.ReadFile(index); string(got) != string(body) || after.Mode().Perm() != 0o640 {
		t.Fatalf("written %q %v", got, after.Mode())
	}
	// The new content is a new file renamed into place: a reader that had
	// the old file open keeps the old bytes, and nobody sees half a file.
	if kept, _ := io.ReadAll(old); string(kept) != "old" {
		t.Fatalf("a write must replace the file by rename, not rewrite it in place: %q", kept)
	}
	// The version a save answers with is the one the file now has, so the
	// editor can save again straight away.
	again, _ := call(t, home, Request{Op: OpWrite, Path: "public_html/index.php", Size: int64(len(body)), ExpectedVersion: a.File.Version}, body)
	if again.Error != "" {
		t.Fatalf("second save %+v", again)
	}
	reread, _ := call(t, home, Request{Op: OpRead, Path: "public_html/index.php"}, nil)
	if reread.File.Version != again.File.Version {
		t.Fatalf("a read after a save shows version %s, the save answered %s", reread.File.Version, again.File.Version)
	}
	noTemporaries(t, filepath.Join(dir, "public_html"))
	// The page that loaded the old version cannot overwrite the new one.
	a, _ = call(t, home, Request{Op: OpWrite, Path: "public_html/index.php", Size: 1, ExpectedVersion: loaded}, []byte("x"))
	wantError(t, a, ErrChanged)
	// A new file is made 0644; a write without a version never replaces one.
	a, _ = call(t, home, Request{Op: OpWrite, Path: "public_html/new.css", Size: 4}, []byte("a{} "))
	if a.Error != "" || a.File.Mode != "0644" {
		t.Fatalf("new file %+v", a)
	}
	a, _ = call(t, home, Request{Op: OpWrite, Path: "public_html/new.css", Size: 4}, []byte("lost"))
	wantError(t, a, ErrExists)
	if got, _ := os.ReadFile(filepath.Join(dir, "public_html", "new.css")); string(got) != "a{} " {
		t.Fatalf("a write without a version replaced a file: %q", got)
	}
	a, _ = call(t, home, Request{Op: OpWrite, Path: "public_html/bin.txt", Size: 3}, []byte("a\x00b"))
	wantError(t, a, ErrBinary)
	if _, err := os.Stat(filepath.Join(dir, "public_html", "bin.txt")); !os.IsNotExist(err) {
		t.Fatal("a refused write must make nothing")
	}
	noTemporaries(t, filepath.Join(dir, "public_html"))
}

// raceReader makes a file of the user's own once the helper has looked at the
// name and asks for the bytes to write there.
type raceReader struct {
	io.Reader
	race func()
}

func (r *raceReader) Read(p []byte) (int, error) {
	if r.race != nil {
		r.race()
		r.race = nil
	}
	return r.Reader.Read(p)
}

// A name taken between the look and the last step is not written over: a
// write of a new file fails as an upload without overwrite does.
func TestANewFileNeverReplacesOneMadeMeanwhile(t *testing.T) {
	for _, r := range []Request{{Op: OpWrite, Path: "public_html/new.php", Size: 3}, {Op: OpUpload, Path: "public_html/new.php", Size: 3}} {
		dir, home := newHome(t)
		write(t, filepath.Join(dir, "public_html", "index.php"), "x", 0o644)
		line, err := EncodeLine(r)
		if err != nil {
			t.Fatal(err)
		}
		taken := filepath.Join(dir, "public_html", "new.php")
		body := &raceReader{Reader: strings.NewReader("new"), race: func() { write(t, taken, "the site's own", 0o600) }}
		var out bytes.Buffer
		if err := Serve(home, io.MultiReader(bytes.NewReader(line), body), &out); err != nil {
			t.Fatal(err)
		}
		a, err := ParseAnswer(r, bytes.TrimSuffix(out.Bytes(), []byte("\n")))
		if err != nil {
			t.Fatalf("%s: %s: %v", r.Op, out.Bytes(), err)
		}
		wantError(t, a, ErrExists)
		if b, _ := os.ReadFile(taken); string(b) != "the site's own" {
			t.Fatalf("%s wrote over it: %q", r.Op, b)
		}
		if names, _ := os.ReadDir(filepath.Join(dir, "public_html")); len(names) != 2 {
			t.Fatalf("%s left %v", r.Op, names)
		}
	}
}

func TestWriteNeverFollowsALink(t *testing.T) {
	dir, home := newHome(t)
	outside := t.TempDir()
	target := filepath.Join(outside, "victim.txt")
	write(t, target, "untouched", 0o644)
	os.Symlink(target, filepath.Join(dir, "link.txt"))
	os.Symlink(outside, filepath.Join(dir, "linkdir"))
	a, _ := call(t, home, Request{Op: OpWrite, Path: "link.txt", Size: 5}, []byte("owned"))
	wantError(t, a, ErrIsLink)
	a, _ = call(t, home, Request{Op: OpWrite, Path: "linkdir/victim.txt", Size: 5}, []byte("owned"))
	wantError(t, a, ErrIsLink)
	a, _ = call(t, home, Request{Op: OpUpload, Path: "link.txt", Size: 5, Overwrite: true}, []byte("owned"))
	wantError(t, a, ErrIsLink)
	if got, _ := os.ReadFile(target); string(got) != "untouched" {
		t.Fatalf("a link's target changed: %q", got)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "link.txt")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link must stay a link")
	}
}

func TestUploadNeedsOverwriteAndTheExactSize(t *testing.T) {
	dir, home := newHome(t)
	data := bytes.Repeat([]byte{0xde, 0xad, 0, 0xbe, 0xef}, 1<<16)
	a, _ := call(t, home, Request{Op: OpUpload, Path: "photo.jpg", Size: int64(len(data))}, data)
	if a.Error != "" || a.File.Size != int64(len(data)) {
		t.Fatalf("upload %+v", a)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "photo.jpg")); !bytes.Equal(got, data) {
		t.Fatal("uploaded bytes differ")
	}
	a, _ = call(t, home, Request{Op: OpUpload, Path: "photo.jpg", Size: 3}, []byte("new"))
	wantError(t, a, ErrExists)
	a, _ = call(t, home, Request{Op: OpUpload, Path: "photo.jpg", Size: 3, Overwrite: true}, []byte("new"))
	if a.Error != "" {
		t.Fatalf("overwrite %+v", a)
	}
	os.Mkdir(filepath.Join(dir, "folder"), 0o755)
	a, _ = call(t, home, Request{Op: OpUpload, Path: "folder", Size: 1, Overwrite: true}, []byte("x"))
	wantError(t, a, ErrIsAFolder)
	a, _ = call(t, home, Request{Op: OpUpload, Path: "missing/x", Size: 1}, []byte("x"))
	wantError(t, a, ErrNotFound)
	// Fewer bytes than the size, or more, is a broken request: nothing is
	// made and the helper fails rather than answer.
	for _, body := range [][]byte{[]byte("ab"), []byte("abcd")} {
		line, _ := EncodeLine(Request{Op: OpUpload, Path: "short.bin", Size: 3})
		if err := Serve(home, bytes.NewReader(append(line, body...)), new(bytes.Buffer)); err == nil {
			t.Fatalf("%d bytes for a size of 3 must fail", len(body))
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "short.bin")); !os.IsNotExist(err) {
		t.Fatal("a broken upload must leave nothing")
	}
	noTemporaries(t, dir)
}

func TestMkdirRenameAndMode(t *testing.T) {
	dir, home := newHome(t)
	a, _ := call(t, home, Request{Op: OpMkdir, Path: "images"}, nil)
	if a.Error != "" || a.File.Type != "folder" || a.File.Mode != "0755" {
		t.Fatalf("mkdir %+v", a)
	}
	a, _ = call(t, home, Request{Op: OpMkdir, Path: "images"}, nil)
	wantError(t, a, ErrExists)
	write(t, filepath.Join(dir, "a.txt"), "a", 0o644)
	write(t, filepath.Join(dir, "b.txt"), "b", 0o644)
	a, _ = call(t, home, Request{Op: OpRename, Path: "a.txt", To: "images/a.txt"}, nil)
	if a.Error != "" || a.File.Name != "a.txt" {
		t.Fatalf("rename %+v", a)
	}
	a, _ = call(t, home, Request{Op: OpRename, Path: "b.txt", To: "images/a.txt"}, nil)
	wantError(t, a, ErrExists)
	if got, _ := os.ReadFile(filepath.Join(dir, "images", "a.txt")); string(got) != "a" {
		t.Fatal("a rename must never replace a name")
	}
	// A link is renamed as itself; its target stays where it is.
	outside := t.TempDir()
	write(t, filepath.Join(outside, "keep"), "keep", 0o644)
	os.Symlink(filepath.Join(outside, "keep"), filepath.Join(dir, "link"))
	a, _ = call(t, home, Request{Op: OpRename, Path: "link", To: "images/link"}, nil)
	if a.Error != "" || a.File.Type != "link" {
		t.Fatalf("rename link %+v", a)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatal("the link's target moved")
	}
	a, _ = call(t, home, Request{Op: OpMode, Path: "b.txt", Mode: "0600"}, nil)
	if a.Error != "" || a.File.Mode != "0600" {
		t.Fatalf("mode %+v", a)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "b.txt")); fi.Mode().Perm() != 0o600 {
		t.Fatal("mode not set")
	}
	a, _ = call(t, home, Request{Op: OpMode, Path: "images/link", Mode: "0777"}, nil)
	wantError(t, a, ErrIsLink)
	if fi, _ := os.Stat(filepath.Join(outside, "keep")); fi.Mode().Perm() != 0o644 {
		t.Fatal("a mode change through a link changed its target")
	}
	a, _ = call(t, home, Request{Op: OpMode, Path: "b.txt", Mode: "4755"}, nil)
	wantError(t, a, ErrInvalid)
}

// TestServeAnswersLockedForChangesInTheLockedFolder: the helper answers
// locked, and changes nothing, for a change to the home's LockedFolder,
// whatever the panel sent; it still lists it.
func TestServeAnswersLockedForChangesInTheLockedFolder(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, LockedFolder, "tmp", "sess_1"), "s", 0o600)
	write(t, filepath.Join(dir, "public_html", "index.php"), "i", 0o644)
	for _, r := range []Request{
		{Op: OpWrite, Path: LockedFolder + "/tmp/sess_1", Size: 1},
		{Op: OpUpload, Path: LockedFolder + "/new", Size: 1, Overwrite: true},
		{Op: OpMkdir, Path: LockedFolder + "/new"},
		{Op: OpDelete, Path: LockedFolder},
		{Op: OpDelete, Path: LockedFolder + "/tmp/sess_1"},
		{Op: OpMode, Path: LockedFolder, Mode: "0777"},
		{Op: OpRename, Path: LockedFolder, To: "public_html/moved"},
		{Op: OpRename, Path: "public_html/index.php", To: LockedFolder + "/index.php"},
	} {
		a, _ := call(t, home, r, []byte("x"))
		wantError(t, a, ErrLocked)
	}
	if got, err := os.ReadFile(filepath.Join(dir, LockedFolder, "tmp", "sess_1")); err != nil || string(got) != "s" {
		t.Fatal("the locked folder changed")
	}
	if fi, err := os.Stat(filepath.Join(dir, LockedFolder)); err != nil || fi.Mode().Perm() == 0o777 {
		t.Fatal("the locked folder's mode changed")
	}
	if _, err := os.Stat(filepath.Join(dir, "public_html", "index.php")); err != nil {
		t.Fatal("a file moved into the locked folder")
	}
	if a, _ := call(t, home, Request{Op: OpList, Path: LockedFolder}, nil); a.Error != "" || len(a.Entries) != 1 {
		t.Fatalf("list %+v", a)
	}
	// public_html/.lsns is an ordinary folder.
	if a, _ := call(t, home, Request{Op: OpMkdir, Path: "public_html/.lsns"}, nil); a.Error != "" {
		t.Fatalf("mkdir public_html/.lsns %+v", a)
	}
}

// withoutNoReplace makes renameat2 fail as on a filesystem without
// RENAME_NOREPLACE (EINVAL) or a kernel without renameat2 (ENOSYS).
func withoutNoReplace(t *testing.T, errno error) {
	t.Helper()
	old := renameat2
	renameat2 = func(int, string, int, string, uint) error { return errno }
	t.Cleanup(func() { renameat2 = old })
}

// TestRenameRefusesWithoutNoReplace: where the filesystem cannot rename
// without replacing, a rename, compress, copy and extract never check the
// name and then rename (a name made between the two would be replaced):
// they answer unsupported, or for an extract into a folder that is there
// count the names not placed, and leave nothing of theirs behind.
func TestRenameRefusesWithoutNoReplace(t *testing.T) {
	for _, errno := range []error{syscall.EINVAL, syscall.ENOSYS} {
		t.Run(errno.Error(), func(t *testing.T) {
			dir, home := newHome(t)
			site := filepath.Join(dir, "public_html")
			blogSite(t, dir)
			write(t, filepath.Join(site, "a.txt"), "a", 0o644)
			write(t, filepath.Join(site, "shop.zip"), string(siteZip(t)), 0o644)
			if err := os.Mkdir(filepath.Join(dir, "backup"), 0o755); err != nil {
				t.Fatal(err)
			}
			withoutNoReplace(t, errno)
			a, _ := call(t, home, Request{Op: OpRename, Path: "public_html/a.txt", To: "public_html/b.txt"}, nil)
			wantError(t, a, ErrUnsupported)
			wantError(t, compress(t, home, "public_html/blog", "public_html/blog.zip"), ErrUnsupported)
			wantError(t, copyNames(t, home, "public_html", "backup", "blog", "a.txt"), ErrUnsupported)
			wantError(t, extract(t, home, "public_html/shop.zip", "public_html/shop", false), ErrUnsupported)
			wantResult(t, extract(t, home, "public_html/shop.zip", "backup", false), ExtractResult{NotPlaced: 9})
			sameTree(t, site, append(blogTree("blog", true), "a.txt file rw-r--r--", "shop.zip file rw-r--r--")...)
			sameTree(t, filepath.Join(dir, "backup"))
			noTemporaries(t, site)
		})
	}
}

func TestDeleteNeverFollowsALink(t *testing.T) {
	dir, home := newHome(t)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "important", "data.txt"), "keep me", 0o644)
	write(t, filepath.Join(dir, "old", "a", "b", "c.txt"), "c", 0o644)
	os.Symlink(filepath.Join(outside, "important"), filepath.Join(dir, "old", "a", "linkdir"))
	os.Symlink(filepath.Join(outside, "important", "data.txt"), filepath.Join(dir, "old", "linkfile"))
	a, _ := call(t, home, Request{Op: OpDelete, Path: "old"}, nil)
	if a.Error != "" || a.File.Type != "folder" {
		t.Fatalf("delete %+v", a)
	}
	if _, err := os.Lstat(filepath.Join(dir, "old")); !os.IsNotExist(err) {
		t.Fatal("the folder must be gone")
	}
	if got, err := os.ReadFile(filepath.Join(outside, "important", "data.txt")); err != nil || string(got) != "keep me" {
		t.Fatal("a delete went through a link")
	}
	// A link to a folder is removed as itself.
	os.Symlink(outside, filepath.Join(dir, "shortcut"))
	a, _ = call(t, home, Request{Op: OpDelete, Path: "shortcut"}, nil)
	if a.Error != "" || a.File.Type != "link" {
		t.Fatalf("delete link %+v", a)
	}
	if _, err := os.Stat(filepath.Join(outside, "important", "data.txt")); err != nil {
		t.Fatal("deleting a link removed its target")
	}
	a, _ = call(t, home, Request{Op: OpDelete, Path: "shortcut"}, nil)
	wantError(t, a, ErrNotFound)
}

func TestPermissionsAreTheUsersOwn(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permission bits")
	}
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "locked", "private.txt"), "x", 0o644)
	os.Chmod(filepath.Join(dir, "locked"), 0)
	t.Cleanup(func() { os.Chmod(filepath.Join(dir, "locked"), 0o755) })
	a, _ := call(t, home, Request{Op: OpRead, Path: "locked/private.txt"}, nil)
	wantError(t, a, ErrPermission)
	a, _ = call(t, home, Request{Op: OpList, Path: "locked"}, nil)
	wantError(t, a, ErrPermission)
}

func TestServeRefusesAHomeOfAnotherUser(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root owns the test folders")
	}
	root, err := os.Open("/")
	if err != nil {
		t.Skip(err)
	}
	defer root.Close()
	line, _ := EncodeLine(Request{Op: OpList})
	if Serve(root, bytes.NewReader(line), new(bytes.Buffer)) == nil {
		t.Fatal("a folder the user does not own must be refused as the home")
	}
}

func TestBrokenRequestLineIsInvalid(t *testing.T) {
	_, home := newHome(t)
	var out bytes.Buffer
	if err := Serve(home, strings.NewReader(`{"op":"read","path":"/etc/shadow"}`+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != `{"error":"invalid"}` {
		t.Fatalf("answer %q", out.String())
	}
	if err := Serve(home, strings.NewReader(strings.Repeat("x", MaxRequestLine+1)+"\n"), &out); err == nil {
		t.Fatal("an over-long request line must fail")
	}
}

// TestAccessAnswersTheSitesRules: the helper reads the site's .htaccess
// files with the user's own rights and answers the rules a website applies
// (htaccess.LiveRules), never following a link: a linked folder is not read
// and is reported, and a linked public_html is refused.
func TestAccessAnswersTheSitesRules(t *testing.T) {
	dir, home := newHome(t)
	pub := filepath.Join(dir, "public_html")
	write(t, filepath.Join(pub, ".htaccess"), "RewriteEngine On\nRewriteRule . /index.php [L]\n", 0o644)
	write(t, filepath.Join(pub, "wp-content", "plugins", "shop", ".htaccess"), "Require all denied\n", 0o644)
	outside := t.TempDir()
	write(t, filepath.Join(outside, ".htaccess"), "Require all denied\n", 0o644)
	access := Request{Op: OpAccess, Path: "public_html"}
	a, _ := call(t, home, access, nil)
	if a.Error != "" || a.Access == nil || len(a.Access.Rules) != 1 || len(a.Access.Refused) != 0 {
		t.Fatalf("answer %+v", a)
	}
	if r := a.Access.Rules[0]; r.Path != "/wp-content/plugins/shop/" || r.File != "wp-content/plugins/shop/.htaccess" || r.Hosts.Kind != htaccess.HostsNone {
		t.Fatalf("rule %+v", r)
	}
	if err := os.Symlink(outside, filepath.Join(pub, "linked")); err != nil {
		t.Fatal(err)
	}
	a, _ = call(t, home, access, nil)
	if a.Access == nil || len(a.Access.Rules) != 1 || len(a.Access.Refused) != 1 || a.Access.Refused[0].Cause != htaccess.CauseSymlinkNotFollowed {
		t.Fatalf("answer with a linked folder %+v", a.Access)
	}
	if err := os.Rename(pub, filepath.Join(dir, "site")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "site"), pub); err != nil {
		t.Fatal(err)
	}
	a, _ = call(t, home, access, nil)
	wantError(t, a, ErrIsLink)
	if err := os.Remove(pub); err != nil {
		t.Fatal(err)
	}
	a, _ = call(t, home, access, nil)
	wantError(t, a, ErrNotFound)
}

// TestAccessIsBounded: a site with more .htaccess files than the helper
// reads answers what it read, reports the rest, and stays inside the answer
// line; a file over the size bound is reported and not read.
func TestAccessIsBounded(t *testing.T) {
	dir, home := newHome(t)
	pub := filepath.Join(dir, "public_html")
	write(t, filepath.Join(pub, "big", ".htaccess"), "Require all denied\n"+strings.Repeat("#", htaccess.MaxFileBytes), 0o644)
	for i := range accessLimits.MaxFilesPerSite + 1 {
		write(t, filepath.Join(pub, "f", strconv.Itoa(1000+i), ".htaccess"), "Require all denied\n", 0o644)
	}
	a, _ := call(t, home, Request{Op: OpAccess, Path: "public_html"}, nil)
	if a.Access == nil || len(a.Access.Rules) != htaccess.MaxLiveRules {
		t.Fatalf("answer %+v", a)
	}
	var big, stopped bool
	for _, r := range a.Access.Refused {
		big = big || r.File == "big/.htaccess" && r.Cause == htaccess.CauseOversizeFile
		stopped = stopped || r.File == "" && r.Cause == htaccess.CauseScanTruncated
	}
	if !big || !stopped {
		t.Fatalf("refused %+v", a.Access.Refused)
	}
}
