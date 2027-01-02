//go:build linux

package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

type copiedDatabase string

func (d copiedDatabase) WriteTo(w io.Writer) (int64, error) {
	n, err := io.WriteString(w, string(d))
	return int64(n), err
}

// serverCopyFixture is an engine with a broker state and a packed panel
// state beside it.
func serverCopyFixture(t *testing.T) (*resticEngine, *fakeTools, serverState) {
	t.Helper()
	e, tools, _ := testEngine(t)
	state := filepath.Dir(e.dir)
	for path, content := range map[string]string{
		".sifruno-state": "", ".sifruno-hostbroker": "",
		"owners/" + strings.Repeat("a", 32): "marker-a",
		"owners/lost+found":                 "not a marker",
		"panel/" + PanelCopyName:            "packed panel state",
		"install-options":                   "panel_host=panel.example.test\n",
	} {
		os.MkdirAll(filepath.Dir(filepath.Join(state, path)), 0700)
		if err := os.WriteFile(filepath.Join(state, path), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return e, tools, serverState{panelUID: uint32(os.Getuid()), accounts: []byte(`[]`),
		broker: func(take func(io.WriterTo, int64) error) error { return take(copiedDatabase("broker database"), 15) }}
}

func TestServerCopyIsOneFolderOfItsOwn(t *testing.T) {
	e, tools, state := serverCopyFixture(t)
	ctx := context.Background()
	if _, _, err := e.Status(ctx); err != nil {
		t.Fatal(err)
	}
	password, err := e.Password()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	tools.duringRun = func(c backupCommand) {
		if c.path != resticPath || !slices.Contains(c.args, "backup") {
			return
		}
		folder := c.args[len(c.args)-1]
		filepath.WalkDir(folder, func(p string, d os.DirEntry, err error) error {
			info, _ := os.Lstat(p)
			want := os.FileMode(0600)
			if d.IsDir() {
				want = 0700
			} else {
				b, _ := os.ReadFile(p)
				got[strings.TrimPrefix(p, folder+"/")] = string(b)
			}
			if info.Mode().Perm() != want {
				t.Errorf("%s has mode %v", p, info.Mode())
			}
			return nil
		})
	}
	made, err := e.BackupServer(ctx, engineTarget(t), state)
	if err != nil || !made.ThisServer || made.Files != 7 || made.Bytes != uint64(len("packed panel state[]\npanel_host=panel.example.test\nbroker databasemarker-a")) || !snapshotIDPattern.MatchString(made.ID) {
		t.Fatalf("copy: %+v %v", made, err)
	}
	want := map[string]string{"panel-state.tar": "packed panel state", "accounts.json": "[]\n", "install-options": "panel_host=panel.example.test\n",
		"broker/hostaccounts.db": "broker database", "broker/.sifruno-state": "", "broker/.sifruno-hostbroker": "", "broker/owners/" + strings.Repeat("a", 32): "marker-a"}
	for name, content := range want {
		if found, ok := got[name]; !ok || found != content {
			t.Errorf("%s holds %q", name, found)
		}
	}
	if len(got) != len(want) {
		t.Errorf("the copy holds %v", got)
	}
	last := tools.ran[len(tools.ran)-1]
	folder := last.args[len(last.args)-1]
	if server := strings.TrimPrefix(folder, e.dir+"/server/"); !serverIDPattern.MatchString(server) || !slices.Equal(last.args[8:], serverCopyArgs(folder)) {
		t.Fatalf("restic was given %q", last.args)
	}
	if _, err := os.Lstat(filepath.Join(e.dir, "server")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the folder stayed: %v", err)
	}
	for name, content := range got {
		if strings.Contains(content, password) {
			t.Fatalf("%s holds the storage password", name)
		}
	}
	// The folder is the same every night, so restic finds the copy before
	// it and counts them together.
	if _, err := e.BackupServer(ctx, engineTarget(t), state); err != nil || tools.ran[len(tools.ran)-1].args[len(last.args)-1] != folder {
		t.Fatalf("the second copy: %v", err)
	}
	// With no installer options and no website yet, the rest is copied.
	clear(got)
	os.Remove(e.options)
	os.RemoveAll(filepath.Join(filepath.Dir(e.dir), "owners"))
	if _, err := e.BackupServer(ctx, engineTarget(t), state); err != nil || len(got) != 5 {
		t.Fatalf("a copy of a new server: %v %v", got, err)
	}
}

// A copy that restic stored without one of its files is a failed one: it is
// not looked into before the day it is needed.
func TestServerCopyWithoutAFileHasFailed(t *testing.T) {
	e, tools, state := serverCopyFixture(t)
	if _, _, err := e.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, missing := range []uint64{1, 7} {
		tools.leftOut = missing
		var failed *BackupError
		if made, err := e.BackupServer(context.Background(), engineTarget(t), state); !errors.As(err, &failed) || failed.Step != "backup" || !strings.Contains(failed.Detail, " of 7 files") || made.ID != "" {
			t.Fatalf("%d files left out: %+v %v", missing, made, err)
		}
	}
}

// Root reads one regular file of the panel's and nothing the panel's user
// could point elsewhere.
func TestServerCopyReadsOnlyThePanelsOwnFile(t *testing.T) {
	for name, change := range map[string]func(e *resticEngine, state *serverState, file string){
		"missing":   func(_ *resticEngine, _ *serverState, file string) { os.Remove(file) },
		"empty":     func(_ *resticEngine, _ *serverState, file string) { os.Truncate(file, 0) },
		"too large": func(_ *resticEngine, _ *serverState, file string) { os.Truncate(file, MaxPanelCopyBytes+1) },
		"a link": func(e *resticEngine, _ *serverState, file string) {
			os.Remove(file)
			os.Symlink(e.options, file)
		},
		"a second name": func(e *resticEngine, _ *serverState, file string) {
			os.Remove(file)
			os.Link(e.options, file)
		},
		"a pipe": func(_ *resticEngine, _ *serverState, file string) {
			os.Remove(file)
			unix.Mkfifo(file, 0600)
		},
		"another user's": func(_ *resticEngine, state *serverState, _ string) { state.panelUID++ },
		"a linked folder": func(e *resticEngine, _ *serverState, _ string) {
			os.Symlink(e.panel, e.panel+"-link")
			e.panel += "-link"
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, tools, state := serverCopyFixture(t)
			change(e, &state, filepath.Join(e.panel, PanelCopyName))
			var failed *BackupError
			if _, err := e.BackupServer(context.Background(), engineTarget(t), state); !errors.As(err, &failed) || failed.Step != "state" {
				t.Fatalf("%v", err)
			}
			if len(tools.ran) != 0 {
				t.Fatalf("restic ran: %+v", tools.ran)
			}
		})
	}
}

func TestServerCopyStopsBeforeItFillsTheDisk(t *testing.T) {
	e, tools, state := serverCopyFixture(t)
	e.space = func(string) (uint64, uint64, uint64, error) { return minFreeBytes + 20, 1 << 30, 4096, nil }
	var failed *BackupError
	if _, err := e.BackupServer(context.Background(), engineTarget(t), state); !errors.As(err, &failed) || failed.Step != "space" || len(tools.ran) != 0 {
		t.Fatalf("a full disk: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(e.dir, "server")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the folder stayed: %v", err)
	}
	e.space = func(string) (uint64, uint64, uint64, error) { return 500 << 30, 1 << 40, 4096, nil }
	state.broker = func(func(io.WriterTo, int64) error) error { return ErrUnavailable }
	if _, err := e.BackupServer(context.Background(), engineTarget(t), state); !errors.Is(err, ErrUnavailable) || len(tools.ran) != 0 {
		t.Fatalf("a broker that cannot read its records: %v", err)
	}
}

func TestFetchServerCopyMakesItsOwnFolder(t *testing.T) {
	e, tools, _ := testEngine(t)
	ctx := context.Background()
	copyID, siteID := strings.Repeat("a", 64), strings.Repeat("d", 64)
	server := strings.Repeat("2", 16)
	raw, _ := json.Marshal([]any{serverCopyJSON("a", "2026-12-01T01:00:00Z", server), fixtureSnapshot("d", "2026-12-01T01:00:00Z", strings.Repeat("9", 32), "olduser")})
	tools.snapshots = string(raw)
	tools.restored = map[string]string{"panel-state.tar": "packed panel state"}
	to := filepath.Join(t.TempDir(), "old-server")
	// A website's backup is no server copy, and neither is one not there.
	for _, id := range []string{siteID, strings.Repeat("e", 64)} {
		if err := e.fetchServerCopy(ctx, engineTarget(t), id, to); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if _, err := os.Lstat(to); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused copy left its folder: %v", err)
	}
	if err := e.fetchServerCopy(ctx, engineTarget(t), copyID, to); err != nil {
		t.Fatal(err)
	}
	last := tools.ran[len(tools.ran)-1]
	if !slices.Equal(last.args[8:], restoreArgs(copyID+":/var/lib/sifruno-broker/backup/server/"+server, to, true)) {
		t.Fatalf("restic was given %q", last.args)
	}
	if b, err := os.ReadFile(filepath.Join(to, "panel-state.tar")); err != nil || string(b) != "packed panel state" {
		t.Fatalf("the fetched copy: %q %v", b, err)
	}
	if info, err := os.Lstat(to); err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("the folder: %v %v", info, err)
	}
	// Nothing that is there already is written into.
	if err := e.fetchServerCopy(ctx, engineTarget(t), copyID, to); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an existing folder: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(to, "panel-state.tar")); err != nil {
		t.Fatalf("a refused fetch removed what was there: %v", err)
	}
	// A copy without the panel's settings is not passed off as one.
	var failed *BackupError
	tools.restored = map[string]string{"accounts.json": "[]"}
	if err := e.fetchServerCopy(ctx, engineTarget(t), copyID, to+"-2"); !errors.As(err, &failed) || failed.Step != "snapshot" {
		t.Fatalf("an empty copy: %v", err)
	}
	if _, err := os.Lstat(to + "-2"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("it left its folder: %v", err)
	}
	e.space = func(string) (uint64, uint64, uint64, error) { return minFreeBytes, 1 << 30, 4096, nil }
	if err := e.fetchServerCopy(ctx, engineTarget(t), copyID, to+"-2"); !errors.As(err, &failed) || failed.Step != "space" {
		t.Fatalf("a full disk: %v", err)
	}
	if _, err := os.Lstat(to + "-2"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a failed fetch left its folder: %v", err)
	}
	for _, bad := range []string{"", "latest", strings.Repeat("a", 63), copyID + ":/etc"} {
		if err := FetchServerCopy(ctx, "/var/lib/sifruno-broker", bad, to); !errors.Is(err, ErrInvalid) {
			t.Errorf("ID %q: %v", bad, err)
		}
	}
}

// A lost server's copy comes back from the storage with restic itself, on a
// server with a key of its own that opened the storage with the saved
// password.
func TestAnotherServersCopyComesBack(t *testing.T) {
	restic := os.Getenv("SIFRUNO_TEST_RESTIC")
	if restic == "" {
		t.Skip("set SIFRUNO_TEST_RESTIC to restic's path")
	}
	ctx := context.Background()
	repo := t.TempDir()
	real := func(ctx context.Context, c backupCommand) ([]byte, int, error) {
		c.path, c.args = restic, append([]string{"--repo", repo}, c.args[4:]...)
		return runBackupCommand(ctx, c)
	}
	target := engineTarget(t)
	was, _, state := serverCopyFixture(t)
	was.run = real
	if _, _, err := was.Status(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := was.SetTarget(ctx, target); err != nil {
		t.Fatal(errorDetail(err))
	}
	old, err := was.BackupServer(ctx, target, state)
	if err != nil {
		t.Fatal(errorDetail(err))
	}
	password, _ := was.Password()

	e, _, state := serverCopyFixture(t)
	e.run = real
	if _, _, err := e.Status(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.OpenTarget(ctx, target, password); err != nil {
		t.Fatal(errorDetail(err))
	}
	// Clean-up keeps every copy of the last 7 days: the three the new server
	// makes today, and the old server's one.
	var own []string
	for range 3 {
		made, err := e.BackupServer(ctx, target, state)
		if err != nil {
			t.Fatal(errorDetail(err))
		}
		own = append(own, made.ID)
	}
	if got, err := e.Prune(ctx, target, nil); err != nil || got.Removed != 0 {
		t.Fatalf("prune: %+v %v", got, errorDetail(err))
	}
	raw, server, err := e.serverCopies(ctx, target)
	if err != nil {
		t.Fatal(errorDetail(err))
	}
	copies, err := parseServerCopies(raw, server)
	if err != nil || len(copies) != 4 || copies[0].ID != own[2] || !copies[0].ThisServer || copies[1].ID != own[1] || !copies[1].ThisServer || copies[2].ID != own[0] || !copies[2].ThisServer ||
		copies[3].ID != old.ID || copies[3].ThisServer || copies[3].Bytes != old.Bytes || old.Bytes == 0 {
		t.Fatalf("copies %+v, made %+v, %v", copies, old, err)
	}
	to := filepath.Join(t.TempDir(), "old-server")
	if err := e.fetchServerCopy(ctx, target, old.ID, to); err != nil {
		t.Fatal(errorDetail(err))
	}
	for name, want := range map[string]string{"panel-state.tar": "packed panel state", "accounts.json": "[]\n", "install-options": "panel_host=panel.example.test\n",
		"broker/hostaccounts.db": "broker database", "broker/.sifruno-state": "", "broker/owners/" + strings.Repeat("a", 32): "marker-a"} {
		b, err := os.ReadFile(filepath.Join(to, name))
		info, statErr := os.Lstat(filepath.Join(to, name))
		if err != nil || string(b) != want || statErr != nil || info.Mode().Perm() != 0600 {
			t.Errorf("%s: %q %v %v", name, b, err, info)
		}
	}
	if info, err := os.Lstat(to); err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("the folder: %v %v", info, err)
	}
}
