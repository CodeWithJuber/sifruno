//go:build linux

package hostaccounts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRemoveSiteDir(t *testing.T) {
	root := t.TempDir()
	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, path), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tree := func() []string {
		t.Helper()
		var paths []string
		_ = fs.WalkDir(os.DirFS(root), ".", func(p string, d fs.DirEntry, err error) error {
			if err == nil && p != "." {
				paths = append(paths, p)
			}
			return err
		})
		return paths
	}
	parent, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	remove := func(name string) error { return removeSiteDir(int(parent.Fd()), name, siteLogName) }

	for _, name := range []string{"access.log", "error.log", "access.log.2026_12_01", "access.log.2026_12_01.01", "error.log.2026_11_30.gz"} {
		write("gone/" + name)
	}
	write("other/access.log")
	if err := remove("gone"); err != nil {
		t.Fatal(err)
	}
	if got := tree(); !slices.Equal(got, []string{"other", "other/access.log"}) {
		t.Fatalf("after: %q", got)
	}
	if err := remove("gone"); err != nil {
		t.Fatalf("again: %v", err)
	}

	// What the site's logs are not stays, and keeps the directory: a file of
	// another name, a link and a directory by a log's name.
	write("left/access.log")
	write("left/notes.txt")
	write("left/error.log.2026_12_01/kept")
	if err := os.Symlink("../other/access.log", filepath.Join(root, "left", "error.log")); err != nil {
		t.Fatal(err)
	}
	if err := remove("left"); !errors.Is(err, unix.ENOTEMPTY) {
		t.Fatalf("with other things in it: %v", err)
	}
	want := []string{"left", "left/error.log", "left/error.log.2026_12_01", "left/error.log.2026_12_01/kept", "left/notes.txt", "other", "other/access.log"}
	if got := tree(); !slices.Equal(got, want) {
		t.Fatalf("after: %q", got)
	}

	// A link where the site's directory should be is not followed.
	if err := os.Symlink("other", filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := remove("linked"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("through a link: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "other", "access.log")); err != nil {
		t.Fatal(err)
	}

	// The broker's two names and the copies OpenLiteSpeed makes beside a
	// config it read.
	for _, name := range []string{"vhconf.conf", "vhconf.conf.sifruno-new", "vhconf.conf.txt", "vhconf.conf0", "vhconf.conf0,v"} {
		write("vhost/" + name)
	}
	if err := removeSiteDir(int(parent.Fd()), "vhost", vhostConfigName); err != nil {
		t.Fatal(err)
	}
	// Another name stays.
	write("edited/vhconf.conf.bak")
	if err := removeSiteDir(int(parent.Fd()), "edited", vhostConfigName); !errors.Is(err, unix.ENOTEMPTY) {
		t.Fatalf("with another name in it: %v", err)
	}
}
