//go:build linux

package hostaccounts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/sitefiles"
)

func node(kind, p string, size uint64) map[string]any {
	return map[string]any{"message_type": "node", "type": kind, "path": p, "size": size, "mtime": "2026-12-24T01:02:03.5Z"}
}

func TestListFilesShowsOneFolderOfTheBackup(t *testing.T) {
	e, tools, _ := testEngine(t)
	r := engineRecord(filepath.Dir(e.dir))
	tools.snapshots = restoreSnapshots(r, e.dir)
	web := r.Account.PublicHTML
	tools.lsNodes = []map[string]any{
		{"message_type": "snapshot"},
		node("dir", web, 0),
		node("file", web+"/index.php", 12),
		node("dir", web+"/wp-content", 0),
		node("file", web+"/wp-content/deeper.php", 9), // restic lists one level; this is not it
		node("symlink", web+"/link", 0),
		node("fifo", web+"/pipe", 0),
		node("file", web+"/bad\ufffdname", 1),
		node("file", web+"/line\nbreak", 1),
	}
	in := BackupFilesInput{Snapshot: strings.Repeat("d", 64), Path: "public_html"}
	got, err := e.ListFiles(context.Background(), engineTarget(t), r, in)
	if err != nil {
		t.Fatal(err)
	}
	when := "2026-12-24T01:02:03.5Z"
	want := []BackupFile{{"index.php", "file", 12, when}, {"wp-content", "folder", 0, when}, {"link", "link", 0, when}, {"pipe", "other", 0, when}}
	if got.Path != "public_html" || got.Skipped != 2 || got.Truncated || !slices.Equal(got.Entries, want) {
		t.Fatalf("list: %+v", got)
	}
	last := tools.ran[len(tools.ran)-1]
	if last.uid != 0 || !slices.Equal(last.args[8:], []string{"ls", "--json", in.Snapshot, web}) {
		t.Fatalf("restic ran as %d with %q", last.uid, last.args)
	}

	var refused *BackupError
	tools.lsNodes = []map[string]any{{"message_type": "snapshot"}}
	if _, err := e.ListFiles(context.Background(), engineTarget(t), r, in); !errors.As(err, &refused) || refused.Step != "snapshot" {
		t.Fatalf("a folder the backup does not have: %v", err)
	}
	tools.lsNodes = []map[string]any{node("file", web, 3)}
	if _, err := e.ListFiles(context.Background(), engineTarget(t), r, in); !errors.As(err, &refused) || refused.Step != "snapshot" {
		t.Fatalf("a file asked for as a folder: %v", err)
	}
	ran := len(tools.ran)
	in.Snapshot = strings.Repeat("7", 64)
	if _, err := e.ListFiles(context.Background(), engineTarget(t), r, in); !errors.As(err, &refused) || refused.Step != "snapshot" {
		t.Fatalf("another site's backup: %v", err)
	}
	if slices.ContainsFunc(tools.ran[ran:], func(c ranCommand) bool { return slices.Contains(c.args, "ls") }) {
		t.Fatal("restic listed a backup that is not the site's")
	}
}

// One file and one folder go into the site with the backup's own modes, by
// a copy that runs as the site user, and nothing beside them changes.
func TestRestoreFilePutsOneItemBack(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*resticEngine, *fakeTools, record, string) {
		e, tools, _ := testEngine(t)
		r := engineRecord(filepath.Dir(e.dir))
		tools.snapshots, tools.realCopy = restoreSnapshots(r, e.dir), true
		web := r.Account.PublicHTML
		if err := os.MkdirAll(web+"/shop", 0750); err != nil {
			t.Fatal(err)
		}
		for name, text := range map[string]string{"/wp-config.php": "new", "/other.php": "other", "/shop/added.php": "added", "/shop/page.php": "new page"} {
			if err := os.WriteFile(web+name, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return e, tools, r, web
	}
	in := RestoreFileInput{ExpectedRevision: 1, Snapshot: strings.Repeat("d", 64), Reason: "Restore"}
	read := func(t *testing.T, p string) string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	restic := func(tools *fakeTools) []string {
		for _, c := range tools.ran {
			if slices.Contains(c.args, "--target") {
				return c.args[8:]
			}
		}
		return nil
	}

	t.Run("a file where it was", func(t *testing.T) {
		e, tools, r, web := setup(t)
		tools.lsNodes = []map[string]any{node("file", web+"/wp-config.php", 3)}
		tools.restored = map[string]string{"wp-config.php": "old"}
		tools.restoredModes = map[string]os.FileMode{"wp-config.php": 0600}
		l, placed := engineLeftover(), ""
		in := in
		in.Path = "public_html/wp-config.php"
		got, err := e.RestoreFile(ctx, engineTarget(t), r, in, func(kind string) error {
			if read(t, web+"/wp-config.php") != "new" {
				t.Error("the site changed before the place was checked")
			}
			placed = kind
			return nil
		}, l)
		if err != nil {
			t.Fatal(err)
		}
		if placed != "file" || got != (RestoreFileResult{Snapshot: in.Snapshot, Path: in.Path, Type: "file", Files: 1, Bytes: 3}) {
			t.Fatalf("placed %q, result %+v", placed, got)
		}
		if read(t, web+"/wp-config.php") != "old" || read(t, web+"/other.php") != "other" {
			t.Fatal("the wrong file was restored")
		}
		if info, _ := os.Lstat(web + "/wp-config.php"); info.Mode().Perm() != 0600 {
			t.Fatalf("mode %o", info.Mode().Perm())
		}
		want := append(restoreArgs(in.Snapshot+":"+web, filepath.Join(e.stage, l.Op, "files"), false), "--include", "/wp-config.php")
		if !slices.Equal(restic(tools), want) {
			t.Fatalf("restic: %q", restic(tools))
		}
		for _, c := range tools.ran {
			if (c.path == cpPath || c.path == xargsPath) && (c.uid != 20000 || c.gid != 20000) {
				t.Fatalf("%s ran as %d:%d", c.path, c.uid, c.gid)
			}
		}
	})

	t.Run("a folder where it was keeps what was added", func(t *testing.T) {
		e, tools, r, web := setup(t)
		tools.lsNodes = []map[string]any{node("dir", web+"/shop", 0), node("file", web+"/shop/page.php", 8), node("file", web+"/shopping", 1<<40)}
		tools.restored = map[string]string{"shop/page.php": "old page"}
		tools.restoredModes = map[string]os.FileMode{"shop/page.php": 0604, "shop": 0711}
		in := in
		in.Path = "public_html/shop"
		got, err := e.RestoreFile(ctx, engineTarget(t), r, in, func(string) error { return nil }, engineLeftover())
		if err != nil {
			t.Fatal(err)
		}
		if got.Type != "folder" || got.Files != 2 || got.Bytes != 8 {
			t.Fatalf("result %+v", got)
		}
		if read(t, web+"/shop/page.php") != "old page" || read(t, web+"/shop/added.php") != "added" {
			t.Fatal("the folder was not filled from the backup, or lost what was added")
		}
		for name, mode := range map[string]os.FileMode{"/shop": 0711, "/shop/page.php": 0604} {
			if info, _ := os.Lstat(web + name); info.Mode().Perm() != mode {
				t.Fatalf("%s has mode %o, want %o", name, info.Mode().Perm(), mode)
			}
		}
	})

	t.Run("a copy beside it", func(t *testing.T) {
		e, tools, r, web := setup(t)
		tools.lsNodes = []map[string]any{node("file", web+"/wp-config.php", 3)}
		tools.restored = map[string]string{"wp-config.php": "old"}
		tools.restoredModes = map[string]os.FileMode{"wp-config.php": 0600}
		in := in
		in.Path, in.CopyAs = "public_html/wp-config.php", "wp-config (24 Dec).php"
		if _, err := e.RestoreFile(ctx, engineTarget(t), r, in, func(string) error { return nil }, engineLeftover()); err != nil {
			t.Fatal(err)
		}
		if read(t, web+"/wp-config.php") != "new" || read(t, web+"/wp-config (24 Dec).php") != "old" {
			t.Fatal("the copy went to the wrong place")
		}
		if info, _ := os.Lstat(web + "/wp-config (24 Dec).php"); info.Mode().Perm() != 0600 {
			t.Fatalf("the copy's mode %o", info.Mode().Perm())
		}
	})

	t.Run("a refused place changes nothing", func(t *testing.T) {
		e, tools, r, web := setup(t)
		tools.lsNodes = []map[string]any{node("file", web+"/wp-config.php", 3)}
		tools.restored = map[string]string{"wp-config.php": "old"}
		in := in
		in.Path = "public_html/wp-config.php"
		stop := &BackupError{Step: "place", Detail: "taken"}
		if _, err := e.RestoreFile(ctx, engineTarget(t), r, in, func(string) error { return stop }, engineLeftover()); err != stop {
			t.Fatalf("error %v", err)
		}
		if read(t, web+"/wp-config.php") != "new" {
			t.Fatal("the site changed")
		}
	})

	t.Run("nothing is staged for what cannot be restored", func(t *testing.T) {
		e, tools, r, web := setup(t)
		in := in
		in.Path = "public_html/wp-config.php"
		for name, nodes := range map[string][]map[string]any{
			"not there": {{"message_type": "snapshot"}},
			"a link":    {node("symlink", web+"/wp-config.php", 0)},
		} {
			tools.lsNodes = nodes
			var refused *BackupError
			if _, err := e.RestoreFile(ctx, engineTarget(t), r, in, nil, engineLeftover()); !errors.As(err, &refused) || refused.Step != "snapshot" {
				t.Fatalf("%s: %v", name, err)
			}
		}
		// The size is this file's or folder's own, not the whole backup's.
		tools.lsNodes = []map[string]any{node("file", web+"/wp-config.php", 600<<30)}
		var refused *BackupError
		if _, err := e.RestoreFile(ctx, engineTarget(t), r, in, nil, engineLeftover()); !errors.As(err, &refused) || refused.Step != "space" {
			t.Fatalf("too large: %v", err)
		}
		if restic(tools) != nil {
			t.Fatal("restic restored something")
		}
	})
}

func TestIncludeOnlyMatchesOneName(t *testing.T) {
	for name, want := range map[string]string{"index.php": "/index.php", `a*b?[1]\x`: `/a\*b\?\[1]\\x`, "!bang": "/!bang", " lead": "/ lead"} {
		if got := includeOnly(name); got != want {
			t.Errorf("%q: %q", name, got)
		}
	}
}

func TestRestoreFileValidation(t *testing.T) {
	good := RestoreFileInput{ExpectedRevision: 1, Snapshot: strings.Repeat("d", 64), Path: "public_html/a.php", Reason: "Restore"}
	if !validRestoreFile(good, "admin") {
		t.Fatal("a good request was refused")
	}
	for name, change := range map[string]func(*RestoreFileInput){
		"no revision":       func(in *RestoreFileInput) { in.ExpectedRevision = 0 },
		"no snapshot":       func(in *RestoreFileInput) { in.Snapshot = "latest" },
		"the home":          func(in *RestoreFileInput) { in.Path = "" },
		"public_html":       func(in *RestoreFileInput) { in.Path = "public_html" },
		"the locked folder": func(in *RestoreFileInput) { in.Path = sitefiles.LockedFolder + "/x" },
		"out of the home":   func(in *RestoreFileInput) { in.Path = "public_html/../../x" },
		"an absolute path":  func(in *RestoreFileInput) { in.Path = "/etc/passwd" },
		"a line break":      func(in *RestoreFileInput) { in.Path = "public_html/a\nb" },
		"a copy elsewhere":  func(in *RestoreFileInput) { in.CopyAs = "../b.php" },
		"a copy as a path":  func(in *RestoreFileInput) { in.CopyAs = "b/c.php" },
		"a copy as itself":  func(in *RestoreFileInput) { in.CopyAs = "a.php" },
		"a copy as public_html": func(in *RestoreFileInput) {
			in.Path, in.CopyAs = "notes", "public_html"
		},
		"no reason": func(in *RestoreFileInput) { in.Reason = "" },
	} {
		in := good
		change(&in)
		if validRestoreFile(in, "admin") {
			t.Errorf("%s was accepted", name)
		}
	}
}
