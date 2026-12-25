package hostaccounts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The file is root's, readable by the stalwart group alone, replaced in one
// step, and read only from a folder and a file no one else can write.
func TestMailTLSFile(t *testing.T) {
	missing := linuxMailTLS{dir: filepath.Join(t.TempDir(), "missing"), gid: func() (int, error) { return 65534, nil }}
	if _, err := missing.Read(); !errors.Is(err, ErrEmailOff) {
		t.Fatalf("no folder: %v", err)
	}
	if err := missing.Write([]byte("x")); !errors.Is(err, ErrEmailOff) {
		t.Fatalf("no folder: write %v", err)
	}
	if os.Geteuid() != 0 {
		t.Skip("a folder of root's needs root")
	}
	dir := filepath.Join(t.TempDir(), "tls")
	if err := os.Mkdir(dir, 0750); err != nil {
		t.Fatal(err)
	}
	m := linuxMailTLS{dir: dir, gid: missing.gid, reload: func(context.Context) error { return nil }}
	file := filepath.Join(dir, mailTLSFile)
	if _, err := m.Read(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("no file: %v", err)
	}
	for _, want := range []string{"first", "second"} {
		if err := m.Write([]byte(want)); err != nil {
			t.Fatal(err)
		}
		got, err := m.Read()
		if err != nil || string(got) != want {
			t.Fatalf("read %q, %v", got, err)
		}
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		uid, gid, mode, err := ownerOfHandle(f)
		f.Close()
		if err != nil || uid != 0 || gid != 65534 || mode != 0640 {
			t.Fatalf("owner %d:%d mode %o, %v", uid, gid, mode, err)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatalf("files left over: %v", left)
	}
	noGroup := m
	noGroup.gid = func() (int, error) { return 0, ErrUnavailable }
	if err := noGroup.Write([]byte("third")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("no stalwart group: %v", err)
	}
	for name, change := range map[string]func() error{
		"a file others read":     func() error { return os.Chmod(file, 0644) },
		"a file its group edits": func() error { return os.Chmod(file, 0660) },
		"another owner's file":   func() error { return errors.Join(os.Chmod(file, 0640), os.Chown(file, 65534, 65534)) },
		"a link": func() error {
			return errors.Join(os.Rename(file, file+".real"), os.Chown(file+".real", 0, 65534), os.Symlink(file+".real", file))
		},
	} {
		if err := m.Write([]byte("whole")); err != nil {
			t.Fatal(err)
		}
		if err := change(); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Read(); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s was read: %v", name, err)
		}
	}
	if err := os.Chmod(dir, 0770); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Read(); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a folder its group may write: %v", err)
	}
	if err := m.Write([]byte("x")); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a folder its group may write: write %v", err)
	}
}
