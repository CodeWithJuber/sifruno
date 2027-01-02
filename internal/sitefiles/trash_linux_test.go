//go:build linux

package sitefiles

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func toTrash(t *testing.T, home *os.File, path string) Answer {
	t.Helper()
	a, _ := call(t, home, Request{Op: OpTrash, Path: path}, nil)
	return a
}

func listTrash(t *testing.T, home *os.File) TrashAnswer {
	t.Helper()
	a, _ := call(t, home, Request{Op: OpTrashList}, nil)
	if a.Error != "" {
		t.Fatalf("trash list: %s", a.Error)
	}
	return *a.Trash
}

func trashOp(t *testing.T, home *os.File, op, item string) Answer {
	t.Helper()
	a, _ := call(t, home, Request{Op: op, Item: item}, nil)
	return a
}

func gone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s is still there (%v)", path, err)
	}
}

func holds(t *testing.T, path, want string) {
	t.Helper()
	if b, err := os.ReadFile(path); err != nil || string(b) != want {
		t.Fatalf("%s holds %q (%v), want %q", path, b, err, want)
	}
}

func ids(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, TrashFolder))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func setTrashTime(t *testing.T, at time.Time) {
	t.Helper()
	trashNow = func() time.Time { return at }
	t.Cleanup(func() { trashNow = time.Now })
}

func TestTrashAndPutBack(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "public_html", "blog", "a", "one.txt"), "one", 0o640)
	write(t, filepath.Join(dir, "public_html", "blog", "two.txt"), "two22", 0o644)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "keep"), "keep", 0o644)
	os.Symlink(outside, filepath.Join(dir, "public_html", "blog", "link"))

	a := toTrash(t, home, "public_html/blog")
	if a.Error != "" || a.File.Type != "folder" || a.File.Name != "blog" {
		t.Fatalf("trash %+v", a)
	}
	gone(t, filepath.Join(dir, "public_html", "blog"))
	if st, err := os.Lstat(filepath.Join(dir, TrashFolder)); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("the trash must be private: %v %v", st, err)
	}
	list := listTrash(t, home)
	if len(list.Items) != 1 || list.Skipped != 0 || list.Truncated {
		t.Fatalf("list %+v", list)
	}
	i := list.Items[0]
	if i.Path != "public_html/blog" || i.Type != "folder" || i.Size != 8 || i.Partial || !TrashID(i.ID) {
		t.Fatalf("item %+v", i)
	}

	// The parent is gone too: put back makes it again.
	if err := os.Remove(filepath.Join(dir, "public_html")); err != nil {
		t.Fatal(err)
	}
	a = trashOp(t, home, OpTrashRestore, i.ID)
	if a.Error != "" || a.Trash.Items[0].Path != "public_html/blog" {
		t.Fatalf("restore %+v", a)
	}
	holds(t, filepath.Join(dir, "public_html", "blog", "a", "one.txt"), "one")
	if st, _ := os.Stat(filepath.Join(dir, "public_html", "blog", "a", "one.txt")); st.Mode().Perm() != 0o640 {
		t.Fatalf("permissions changed: %v", st.Mode())
	}
	if target, err := os.Readlink(filepath.Join(dir, "public_html", "blog", "link")); err != nil || target != outside {
		t.Fatalf("link %q %v", target, err)
	}
	if left := ids(t, dir); len(left) != 0 {
		t.Fatalf("left in the trash: %v", left)
	}
}

func TestPutBackNeverOverwrites(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "site", "a.txt"), "old", 0o644)
	toTrash(t, home, "site/a.txt")
	write(t, filepath.Join(dir, "site", "a.txt"), "new", 0o644)
	id := listTrash(t, home).Items[0].ID
	wantError(t, trashOp(t, home, OpTrashRestore, id), ErrExists)
	holds(t, filepath.Join(dir, "site", "a.txt"), "new")
	if len(listTrash(t, home).Items) != 1 {
		t.Fatal("a refused put back must keep the item")
	}
	// A file where a parent folder was: refused, nothing made.
	os.RemoveAll(filepath.Join(dir, "site"))
	write(t, filepath.Join(dir, "site"), "a file", 0o644)
	wantError(t, trashOp(t, home, OpTrashRestore, id), ErrNotAFolder)
	// A link where a parent was is never followed.
	os.Remove(filepath.Join(dir, "site"))
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(dir, "site"))
	wantError(t, trashOp(t, home, OpTrashRestore, id), ErrIsLink)
	gone(t, filepath.Join(outside, "a.txt"))
	os.Remove(filepath.Join(dir, "site"))
	if a := trashOp(t, home, OpTrashRestore, id); a.Error != "" {
		t.Fatalf("restore %+v", a)
	}
	holds(t, filepath.Join(dir, "site", "a.txt"), "old")
}

// A move that cannot be made loses nothing and leaves no item.
func TestTrashMoveThatFailsKeepsTheFile(t *testing.T) {
	for code, errno := range map[string]unix.Errno{ErrQuota: unix.EDQUOT, ErrUnsupported: unix.EXDEV, ErrNoSpace: unix.ENOSPC} {
		t.Run(code, func(t *testing.T) {
			dir, home := newHome(t)
			write(t, filepath.Join(dir, "a.txt"), "kept", 0o644)
			renameat2 = func(int, string, int, string, uint) error { return errno }
			t.Cleanup(func() { renameat2 = unix.Renameat2 })
			wantError(t, toTrash(t, home, "a.txt"), code)
			holds(t, filepath.Join(dir, "a.txt"), "kept")
			if left := ids(t, dir); len(left) != 0 {
				t.Fatalf("left in the trash: %v", left)
			}
		})
	}
}

func TestTrashRefusals(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "a.txt"), "x", 0o644)
	write(t, filepath.Join(dir, LockedFolder, "tmp", "s"), "x", 0o644)
	for path, code := range map[string]string{"": ErrInvalid, TrashFolder: ErrInvalid, TrashFolder + "/x": ErrInvalid, "../a": ErrInvalid, "missing": ErrNotFound} {
		wantError(t, toTrash(t, home, path), code)
	}
	a, _ := call(t, home, Request{Op: OpTrash, Path: LockedFolder + "/tmp/s"}, nil)
	wantError(t, a, ErrLocked)
	wantError(t, trashOp(t, home, OpTrashRestore, "../../etc"), ErrInvalid)
	wantError(t, trashOp(t, home, OpTrashPurge, "1700000000-0000000000000000"), ErrNotFound)

	// A link or a file at the trash's name is left alone and nothing moves.
	outside := t.TempDir()
	for name, plant := range map[string]func(string) error{
		"link": func(p string) error { return os.Symlink(outside, p) },
		"file": func(p string) error { return os.WriteFile(p, []byte("x"), 0o644) },
		"pipe": func(p string) error { return syscall.Mkfifo(p, 0o600) },
	} {
		p := filepath.Join(dir, TrashFolder)
		if err := plant(p); err != nil {
			t.Fatal(err)
		}
		wantError(t, toTrash(t, home, "a.txt"), ErrTrashBlocked)
		for _, op := range []string{OpTrashList, OpTrashEmpty} {
			a, _ := call(t, home, Request{Op: op}, nil)
			if a.Error != ErrTrashBlocked {
				t.Fatalf("%s %s: %+v", name, op, a)
			}
		}
		holds(t, filepath.Join(dir, "a.txt"), "x")
		os.Remove(p)
	}
	if e, _ := os.ReadDir(outside); len(e) != 0 {
		t.Fatalf("something reached the link's target: %v", e)
	}
}

// Whatever the website's user puts in the trash is not followed, not
// trusted, and does not break the list; empty removes it all.
func TestTrashHostileContents(t *testing.T) {
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "good.txt"), "good", 0o644)
	toTrash(t, home, "good.txt")
	trash := filepath.Join(dir, TrashFolder)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret"), "secret", 0o644)
	item := func(n int, info string, data func(string) error) string {
		id := fmt.Sprintf("%d-%016x", time.Now().Unix(), n)
		p := filepath.Join(trash, id)
		os.Mkdir(p, 0o700)
		if info != "" {
			write(t, filepath.Join(p, "info.json"), info, 0o600)
		}
		if data != nil {
			if err := data(filepath.Join(p, "data")); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	file := func(p string) error { return os.WriteFile(p, []byte("x"), 0o644) }
	rec := func(path string) string {
		return `{"path":"` + path + `","type":"file","size":-5}`
	}
	var bad []string
	for n, path := range []string{"../escape", "/etc/passwd", "", TrashFolder + "/x", LockedFolder + "/x", "a//b"} {
		bad = append(bad, item(n+1, rec(path), file))
	}
	bad = append(bad,
		item(20, "not json", file),
		item(21, `{"path":"a","type":"file","size":1,"extra":1}`, file),
		item(22, `{"path":"a","type":"file","size":1}`+strings.Repeat(" ", maxTrashInfo), file),
		item(23, "", file),
		item(24, rec("a"), nil),
	)
	id := item(25, "", file)
	syscall.Mkfifo(filepath.Join(trash, id, "info.json"), 0o600)
	id = item(26, "", file)
	os.Symlink(filepath.Join(outside, "secret"), filepath.Join(trash, id, "info.json"))
	os.Symlink(outside, filepath.Join(trash, "1700000000-00000000000000aa"))
	write(t, filepath.Join(trash, "junk"), "x", 0o644)
	// A record whose data is a link: the link is put back, not followed.
	// A folder's size is the record's word: one no browser can read exactly
	// is not listed, as it would keep the panel from showing the others.
	huge := item(31, `{"path":"huge","type":"folder","size":9007199254740992}`, func(p string) error { return os.Mkdir(p, 0o755) })
	link := item(30, rec("back"), func(p string) error { return os.Symlink(outside, p) })

	list := listTrash(t, home)
	if len(list.Items) != 2 || list.Skipped != len(bad)+5 || slices.ContainsFunc(list.Items, func(i TrashItem) bool { return i.ID == huge }) {
		t.Fatalf("list %+v", list)
	}
	for _, i := range list.Items {
		if i.ID == link && (i.Type != "link" || i.Size != 0) {
			t.Fatalf("the link: %+v", i)
		}
	}
	for _, id := range bad {
		wantError(t, trashOp(t, home, OpTrashRestore, id), ErrNotFound)
	}
	if a := trashOp(t, home, OpTrashRestore, link); a.Error != "" {
		t.Fatalf("restore link %+v", a)
	}
	if got, _ := os.Readlink(filepath.Join(dir, "back")); got != outside {
		t.Fatalf("link put back %q", got)
	}
	a, _ := call(t, home, Request{Op: OpTrashEmpty}, nil)
	if a.Error != "" || a.Trash.Left != 0 {
		t.Fatalf("empty %+v", a)
	}
	if left := ids(t, dir); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
	holds(t, filepath.Join(outside, "secret"), "secret")
}

func TestTrashBounds(t *testing.T) {
	dir, home := newHome(t)
	maxTrashItems, trashScanNames = 3, 8
	t.Cleanup(func() { maxTrashItems, trashScanNames = MaxTrashItems, 20000 })
	for n := range 4 {
		write(t, filepath.Join(dir, fmt.Sprint(n)), "x", 0o644)
	}
	for n := range 3 {
		if a := toTrash(t, home, fmt.Sprint(n)); a.Error != "" {
			t.Fatal(a.Error)
		}
	}
	wantError(t, toTrash(t, home, "3"), ErrTrashFull)
	holds(t, filepath.Join(dir, "3"), "x")
	for n := range 20 {
		write(t, filepath.Join(dir, TrashFolder, fmt.Sprintf("junk%d", n)), "x", 0o644)
	}
	if list := listTrash(t, home); !list.Truncated || len(list.Items)+list.Skipped > 8 {
		t.Fatalf("list %+v", list)
	}
}

// A purge that runs out of time leaves the item out of the list, and the
// next operation finishes it; one the permissions refuse stays listed.
func TestTrashPurge(t *testing.T) {
	dir, home := newHome(t)
	for n := range 10 {
		write(t, filepath.Join(dir, "d", fmt.Sprint(n)), "x", 0o644)
	}
	toTrash(t, home, "d")
	id := listTrash(t, home).Items[0].ID
	purgeBudget = removeBounds{3, time.Minute}
	t.Cleanup(func() { purgeBudget = removeBounds{500000, 45 * time.Second} })
	if a := trashOp(t, home, OpTrashPurge, id); a.Error != "" || a.Trash.Left != 1 {
		t.Fatalf("purge %+v", a)
	}
	if list := listTrash(t, home); len(list.Items) != 0 {
		t.Fatalf("a half removed item is listed: %+v", list)
	}
	call(t, home, Request{Op: OpList, Sweep: true}, nil)
	if left := ids(t, dir); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
	if os.Getuid() == 0 {
		return
	}
	purgeBudget = removeBounds{1000, time.Minute}
	write(t, filepath.Join(dir, "ro", "sub", "f"), "x", 0o644)
	toTrash(t, home, "ro")
	id = listTrash(t, home).Items[0].ID
	kept := filepath.Join(dir, TrashFolder, id, "data", "sub")
	os.Chmod(kept, 0o500)
	t.Cleanup(func() { os.Chmod(kept, 0o755) })
	wantError(t, trashOp(t, home, OpTrashPurge, id), ErrPermission)
	if len(listTrash(t, home).Items) != 1 {
		t.Fatal("an item that could not be removed must stay listed")
	}
	a, _ := call(t, home, Request{Op: OpTrashEmpty}, nil)
	if a.Trash == nil || a.Trash.Left != 1 {
		t.Fatalf("empty %+v", a)
	}
}

func TestTrashKeepsThirtyDays(t *testing.T) {
	dir, home := newHome(t)
	now := time.Now()
	write(t, filepath.Join(dir, "old"), "x", 0o644)
	write(t, filepath.Join(dir, "recent"), "x", 0o644)
	setTrashTime(t, now.Add(-31*24*time.Hour))
	toTrash(t, home, "old")
	setTrashTime(t, now.Add(-29*24*time.Hour))
	toTrash(t, home, "recent")
	setTrashTime(t, now)

	// Without Sweep (a suspended website) nothing is removed.
	call(t, home, Request{Op: OpList}, nil)
	if n := len(listTrash(t, home).Items); n != 2 {
		t.Fatalf("%d items", n)
	}
	call(t, home, Request{Op: OpList, Sweep: true}, nil)
	list := listTrash(t, home)
	if len(list.Items) != 1 || list.Items[0].Path != "recent" {
		t.Fatalf("after the sweep %+v", list)
	}
	// A move, a delete and a list of the trash sweep too.
	for _, r := range []Request{{Op: OpDelete, Path: "f", Sweep: true}, {Op: OpTrash, Path: "f", Sweep: true}, {Op: OpTrashList, Sweep: true}} {
		write(t, filepath.Join(dir, "old"), "x", 0o644)
		write(t, filepath.Join(dir, "f"), "x", 0o644)
		setTrashTime(t, now.Add(-40*24*time.Hour))
		toTrash(t, home, "old")
		setTrashTime(t, now)
		call(t, home, r, nil)
		for _, i := range listTrash(t, home).Items {
			if i.Path == "old" {
				t.Fatalf("%s did not remove the old item", r.Op)
			}
		}
	}
	// An empty folder a stopped move left goes after an hour, not at once.
	stale := fmt.Sprintf("%d-%016x", now.Add(-2*time.Hour).Unix(), 1)
	fresh := fmt.Sprintf("%d-%016x", now.Unix(), 2)
	os.Mkdir(filepath.Join(dir, TrashFolder, stale), 0o700)
	os.Mkdir(filepath.Join(dir, TrashFolder, fresh), 0o700)
	call(t, home, Request{Op: OpList, Sweep: true}, nil)
	gone(t, filepath.Join(dir, TrashFolder, stale))
	if _, err := os.Stat(filepath.Join(dir, TrashFolder, fresh)); err != nil {
		t.Fatal(err)
	}
}
