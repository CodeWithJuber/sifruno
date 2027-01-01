package hostaccounts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The operation runs exactly these two commands, by absolute path, with no
// shell and a fixed environment.
func TestUpdateCommandsAreExact(t *testing.T) {
	env := []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C"}
	start, ok := updateStartCommand(context.Background(), "v1.2.3")
	want := []string{"/usr/bin/systemd-run", "--quiet", "--no-ask-password", "--collect", "--unit=sifruno-update.service",
		"--description=Sifruno update", "--property=Type=exec", "--property=RuntimeMaxSec=1h", "--",
		"/usr/local/lib/sifruno/bin/sifruno-update", "v1.2.3"}
	if !ok || start.Path != "/usr/bin/systemd-run" || !slices.Equal(start.Args, want) || !slices.Equal(start.Env, env) || start.Dir != "/" ||
		start.SysProcAttr == nil || !start.SysProcAttr.Setpgid {
		t.Fatalf("%q %q %q %q", start.Path, start.Args, start.Env, start.Dir)
	}
	state := updateStateCommand(context.Background())
	if state.Path != "/usr/bin/systemctl" || !slices.Equal(state.Args, []string{"/usr/bin/systemctl", "show", "--property=ActiveState", "--value", "--", "sifruno-update.service"}) ||
		!slices.Equal(state.Env, env) || state.Dir != "/" {
		t.Fatalf("%q %q", state.Path, state.Args)
	}
	for _, tag := range []string{"latest", "v1.2", "--wait", "v1.2.3 --wait"} {
		if cmd, ok := updateStartCommand(context.Background(), tag); ok || cmd != nil {
			t.Fatalf("%q: %q", tag, cmd.Args)
		}
		if _, err := newLinuxUpdater().StartUpdate(context.Background(), tag); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q: %v", tag, err)
		}
	}
}

// The updater's files count only as root's private files in folders only
// root can change: a folder anyone can write is not one, and a
// state folder with no status file is no update yet.
func TestUpdateFilesAreReadOnlyFromRootsFolder(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	u := &linuxUpdater{stateDir: dir}
	if status, log, err := u.UpdateFiles(); err != nil || status != nil || log != nil {
		t.Fatalf("%q %q %v", status, log, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "status"), []byte("state=running\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := u.UpdateFiles(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a file in %s was read: %v", dir, err)
	}
	if err := os.Symlink(filepath.Join(dir, "status"), filepath.Join(dir, "update.log")); err != nil {
		t.Fatal(err)
	}
	if _, err := readUpdateFile(filepath.Join(dir, "update.log"), updateLogTail, true); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a link was read: %v", err)
	}
}

// The updater writes its log while the broker reads the end of it: what comes
// after the size was read is left for the next read, and is no error.
func TestUpdateLogThatGrowsWhileItIsReadIsStillRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update.log")
	text := strings.Repeat("0123456789abcdef", 64)
	if err := os.WriteFile(path, []byte(text+"more, written after the size was read\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, c := range []struct {
		size, limit int64
		want        string
	}{{1024, 100, text[924:]}, {1024, 1024, text}, {1024, 4096, text}, {0, 100, ""}} {
		if b, err := updateFileEnd(f, c.size, c.limit); err != nil || string(b) != c.want {
			t.Fatalf("size %d, limit %d: %q %v", c.size, c.limit, b, err)
		}
	}
}
