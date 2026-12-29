package whmapi

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func mustToken(t *testing.T, s *TokenStore, name string) string {
	t.Helper()
	token, _, err := s.Create("root", name)
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return token
}

func openTokens(t *testing.T, path string) *TokenStore {
	t.Helper()
	s, err := OpenTokenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A token revoked with panelctl ends at the panel's next request.
func TestRevokedTokenEndsAtOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "whmapi-tokens.json")
	var log bytes.Buffer
	panel, cli := ServeTokenStore(path, &log), openTokens(t, path)
	kept, revoked := mustToken(t, cli, "kept"), mustToken(t, cli, "revoked")
	if !panel.Authenticate("root", kept) || !panel.Authenticate("root", revoked) {
		t.Fatal("the panel does not know panelctl's tokens")
	}
	if err := cli.Revoke("revoked"); err != nil {
		t.Fatal(err)
	}
	if panel.Authenticate("root", revoked) {
		t.Fatal("a revoked token still works")
	}
	if !panel.Authenticate("root", kept) {
		t.Fatal("the other token ended too")
	}
	if log.Len() != 0 {
		t.Fatalf("logged %q", log.String())
	}
}

// While the file does not say which tokens are good, none is; the log says
// so once, and the tokens work again once the file can be read.
func TestNoTokenWithoutAReadableFile(t *testing.T) {
	for name, spoil := range map[string]func(path string) error{
		"damaged":     func(path string) error { return os.WriteFile(path, []byte("{\"tokens\":"), 0600) },
		"a bad entry": func(path string) error { return os.WriteFile(path, []byte(`{"tokens":{"x":{"user":""}}}`), 0600) },
		"bad entries": func(path string) error {
			return os.WriteFile(path, []byte(`{"tokens":{"x":{"user":""},"y":{"user":""},"z":{"user":""},"../w":{"user":"root"}}}`), 0600)
		},
		"no list":        func(path string) error { return os.WriteFile(path, []byte("{}"), 0600) },
		"null":           func(path string) error { return os.WriteFile(path, []byte("null"), 0600) },
		"something else": func(path string) error { return os.WriteFile(path, []byte(`{"password":"x"}`), 0600) },
		"a link": func(path string) error {
			return errors.Join(os.Rename(path, path+".real"), os.Symlink(path+".real", path))
		},
		"not a file":     func(path string) error { return errors.Join(os.Remove(path), os.Mkdir(path, 0700)) },
		"a pipe":         func(path string) error { return errors.Join(os.Remove(path), syscall.Mkfifo(path, 0600)) },
		"far too large":  func(path string) error { return os.Truncate(path, maxTokenFile+1) },
		"taken from all": func(path string) error { return os.Chmod(path, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			if name == "taken from all" && os.Geteuid() == 0 {
				t.Skip("root reads a file of any mode; TestRootOnlyTokenFileStaysThePanels covers it")
			}
			path := filepath.Join(t.TempDir(), "whmapi-tokens.json")
			token := mustToken(t, openTokens(t, path), "one")
			good, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var log bytes.Buffer
			panel := ServeTokenStore(path, &log)
			if !panel.Authenticate("root", token) {
				t.Fatal("the token does not work")
			}
			if err := spoil(path); err != nil {
				t.Fatal(err)
			}
			for range 30 {
				if panel.Authenticate("root", token) {
					t.Fatal("a token works without a readable file")
				}
			}
			if n := strings.Count(log.String(), "accepts no token"); n != 1 || !strings.Contains(log.String(), "panelctl whm-token list") {
				t.Fatalf("logged %d times: %q", n, log.String())
			}
			if _, _, err := panel.Create("root", "two"); err == nil {
				t.Fatal("a token was made over a file that cannot be read")
			}
			// The panel starts all the same, and accepts none either.
			if ServeTokenStore(path, &log).Authenticate("root", token) {
				t.Fatal("a token works after a restart without a readable file")
			}
			if err := errors.Join(os.RemoveAll(path), os.WriteFile(path, good, 0600)); err != nil {
				t.Fatal(err)
			}
			if !panel.Authenticate("root", token) {
				t.Fatal("the token does not work again")
			}
		})
	}
	t.Run("removed", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "whmapi-tokens.json")
		var log bytes.Buffer
		panel := ServeTokenStore(path, &log)
		token := mustToken(t, panel, "one")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if panel.Authenticate("root", token) || log.Len() != 0 {
			t.Fatalf("no file is no token, and nothing to log: %q", log.String())
		}
	})
}

// The panel and panelctl change the file at the same time: neither writes
// over what the other just did.
func TestTokenWritersKeepEachOthersChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "whmapi-tokens.json")
	stores := []*TokenStore{ServeTokenStore(path, nil), openTokens(t, path), openTokens(t, path)}
	mustToken(t, stores[0], "leaves")
	var wg sync.WaitGroup
	for i, s := range stores {
		wg.Go(func() {
			for n := range 20 {
				if _, _, err := s.Create("root", fmt.Sprintf("t-%d-%d", i, n)); err != nil {
					t.Error(err)
				}
			}
			if err := s.Revoke("leaves"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	all := openTokens(t, path).List()
	if len(all) != 60 {
		t.Fatalf("%d tokens, want 60", len(all))
	}
	for _, info := range all {
		if info.Name == "leaves" {
			t.Fatal("the revoked token came back")
		}
	}
	// A name another store took is taken here too.
	mustToken(t, stores[1], "same")
	if _, _, err := stores[0].Create("root", "same"); !errors.Is(err, ErrTokenConflict) {
		t.Fatalf("a taken name: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("files left beside the tokens: %v %v", entries, err)
	}
}

// A program that holds the lock and does not let go of it stops a change
// with an error, not for ever, and what the file says stands.
func TestTokenChangeDoesNotWaitForEver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "whmapi-tokens.json")
	s := openTokens(t, path)
	token := mustToken(t, s, "one")
	usual := tokenLockWait
	tokenLockWait = 100 * time.Millisecond
	t.Cleanup(func() { tokenLockWait = usual })
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if err := s.Revoke("one"); err == nil || !strings.Contains(err.Error(), "nothing was changed; try again") {
		t.Fatalf("a revoke beside a held lock: %v", err)
	}
	if !s.Authenticate("root", token) {
		t.Fatal("a token that was not revoked ended")
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := s.Revoke("one"); err != nil || s.Authenticate("root", token) {
		t.Fatalf("the revoke after it: %v", err)
	}
	// An empty list is a list.
	if raw, err := os.ReadFile(path); err != nil || string(raw) != `{"tokens":{}}` || len(openTokens(t, path).List()) != 0 {
		t.Fatalf("the empty list: %q %v", raw, err)
	}
}

// asUser runs do as another user, on a thread of its own that ends with it.
func asUser(t *testing.T, id int, do func()) {
	t.Helper()
	failed := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // never unlocked: the thread goes with the goroutine
		for _, call := range []uintptr{syscall.SYS_SETRESGID, syscall.SYS_SETRESUID} {
			if _, _, e := syscall.RawSyscall(call, uintptr(id), uintptr(id), uintptr(id)); e != 0 {
				failed <- e
				return
			}
		}
		do()
		failed <- nil
	}()
	if err := <-failed; err != nil {
		t.Fatal(err)
	}
}

// Root-only: panelctl runs as root and the panel does not. What root writes
// stays the panel's, and a file an earlier release left to root goes back to
// it. Everything is in a folder of the test's own.
func TestRootOnlyTokenFileStaysThePanels(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: files of two users")
	}
	const panelID = 54321
	base, err := os.MkdirTemp("/var/tmp", "sifruno-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	dir := filepath.Join(base, "state")
	path := filepath.Join(dir, "whmapi-tokens.json")
	if err := errors.Join(os.Chmod(base, 0755), os.Mkdir(dir, 0700), os.Chown(dir, panelID, panelID)); err != nil {
		t.Fatal(err)
	}
	owner := func(name string) uint32 {
		t.Helper()
		info, err := os.Lstat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("%s has mode %v", name, info.Mode())
		}
		return info.Sys().(*syscall.Stat_t).Uid
	}
	var log bytes.Buffer
	var panel *TokenStore
	check := func(what, token string, want bool) {
		t.Helper()
		asUser(t, panelID, func() {
			if got := panel.Authenticate("root", token); got != want {
				t.Errorf("%s: accepted %v, want %v (log %q)", what, got, want, log.String())
			}
			if got := ServeTokenStore(path, nil).Authenticate("root", token); got != want {
				t.Errorf("%s, after a restart: accepted %v, want %v", what, got, want)
			}
		})
	}
	asUser(t, panelID, func() { panel = ServeTokenStore(path, &log) })
	root := openTokens(t, path)
	token := mustToken(t, root, "one")
	if owner(path) != panelID {
		t.Fatal("root's file is not the panel's")
	}
	check("made by root", token, true)
	if err := root.Revoke("one"); err != nil {
		t.Fatal(err)
	}
	check("revoked by root", token, false)
	if log.Len() != 0 {
		t.Fatalf("logged %q", log.String())
	}

	// As 0.9.3's panelctl left it: the list and its lock are root's.
	token = mustToken(t, root, "two")
	check("made again", token, true)
	if err := errors.Join(os.Chown(path, 0, 0), os.WriteFile(path+".lock", nil, 0600)); err != nil {
		t.Fatal(err)
	}
	check("a list the panel cannot read", token, false)
	if strings.Count(log.String(), "accepts no token") != 1 {
		t.Fatalf("logged %q", log.String())
	}
	openTokens(t, path) // any whm-token command
	if owner(path) != panelID {
		t.Fatal("root did not give the list back")
	}
	check("given back", token, true)
	asUser(t, panelID, func() {
		if err := panel.Revoke("two"); err != nil {
			t.Errorf("the panel cannot change the list beside root's old lock file: %v", err)
		}
	})
	check("revoked in the panel", token, false)

	// Root gives away its list of tokens, nothing else under that name.
	outside := filepath.Join(base, "outside")
	for name, put := range map[string]func() error{
		"another file":      func() error { return os.WriteFile(path, []byte("root's own"), 0600) },
		"another JSON file": func() error { return os.WriteFile(path, []byte(`{"password":"x"}`), 0600) },
		"a file with another name": func() error {
			return errors.Join(os.WriteFile(outside, []byte(`{"tokens":{}}`), 0600), os.Link(outside, path))
		},
		"a link": func() error { return os.Symlink(outside, path) },
	} {
		if err := errors.Join(os.RemoveAll(path), os.RemoveAll(outside), put()); err != nil {
			t.Fatal(name, err)
		}
		if _, err := OpenTokenStore(path); err == nil {
			t.Errorf("%s was taken for the list", name)
		}
		if info, err := os.Lstat(path); err != nil || info.Sys().(*syscall.Stat_t).Uid != 0 {
			t.Errorf("%s was given away: %v", name, err)
		}
	}
}
