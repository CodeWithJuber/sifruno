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
	"time"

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
	if last.uid != 0 || !slices.Equal(last.args[8:], []string{"ls", "--json", "--no-lock", in.Snapshot, web}) {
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
		got, err := e.RestoreFile(ctx, engineTarget(t), r, in, itemPlace{take: func(kind string) error {
			if read(t, web+"/wp-config.php") != "new" {
				t.Error("the site changed before the place was checked")
			}
			placed = kind
			return nil
		}}, l)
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
		got, err := e.RestoreFile(ctx, engineTarget(t), r, in, itemPlace{take: func(string) error { return nil }}, engineLeftover())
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

	// The site's side of a copy is the store's own, with the real file
	// helper; the fake engine's tests have the rest of it.
	copyOf := func(t *testing.T, r record, in RestoreFileInput) itemPlace {
		s, _ := backupStore(t)
		return s.placeFor(ctx, r, in, strings.Repeat("5", 32))
	}
	hidden := ".sifruno-" + strings.Repeat("5", 32) + ".tmp"
	// stopped is cp ending part way for want of room.
	stopped := func(tools *fakeTools) {
		tools.failCopy = true
		tools.duringRun = func(c backupCommand) {
			if c.path != cpPath {
				return
			}
			from, to := c.args[len(c.args)-2], c.args[len(c.args)-1]
			info, err := os.Stat(from)
			if err == nil && info.IsDir() {
				if err = os.MkdirAll(to, 0700); err == nil {
					to += "/page.php"
				}
			}
			os.Remove(to)
			if err != nil || os.WriteFile(to, []byte("ol"), 0600) != nil {
				t.Error("the fixture could not stop a copy part way")
			}
		}
	}
	before := []string{"other.php", "shop", "wp-config.php"}

	// What the site's own permissions or quota refuse, the helper refuses
	// before cp runs, with its own reason.
	t.Run("a copy that gets no place does not start", func(t *testing.T) {
		e, tools, r, web := setup(t)
		tools.lsNodes = []map[string]any{node("file", web+"/wp-config.php", 3)}
		tools.restored = map[string]string{"wp-config.php": "old"}
		in := in
		in.Path, in.CopyAs = "public_html/wp-config.php", "back.php"
		place := copyOf(t, r, in)
		// The tests may run as root, which may write anywhere, so the
		// refusal is one root gets too.
		if err := os.WriteFile(web+"/"+hidden, nil, 0600); err != nil {
			t.Fatal(err)
		}
		var refused *BackupError
		if _, err := e.RestoreFile(ctx, engineTarget(t), r, in, place, engineLeftover()); !errors.As(err, &refused) || refused.Step != "place" {
			t.Fatal(err)
		}
		if slices.ContainsFunc(tools.ran, func(c ranCommand) bool { return c.path == cpPath }) {
			t.Fatal("cp ran without a place to copy to")
		}
	})

	t.Run("a copy beside it", func(t *testing.T) {
		e, tools, r, web := setup(t)
		tools.lsNodes = []map[string]any{node("file", web+"/wp-config.php", 3)}
		tools.restored = map[string]string{"wp-config.php": "old"}
		tools.restoredModes = map[string]os.FileMode{"wp-config.php": 0600}
		in := in
		in.Path, in.CopyAs = "public_html/wp-config.php", "wp-config (24 Dec).php"
		tools.duringRun = func(c backupCommand) {
			if _, err := os.Lstat(web + "/" + in.CopyAs); err == nil {
				t.Errorf("the copy had its name while %s ran", c.path)
			}
		}
		if _, err := e.RestoreFile(ctx, engineTarget(t), r, in, copyOf(t, r, in), engineLeftover()); err != nil {
			t.Fatal(err)
		}
		if read(t, web+"/wp-config.php") != "new" || read(t, web+"/"+in.CopyAs) != "old" {
			t.Fatal("the copy went to the wrong place")
		}
		if info, _ := os.Lstat(web + "/" + in.CopyAs); info.Mode().Perm() != 0600 {
			t.Fatalf("the copy's mode %o", info.Mode().Perm())
		}
		if names := namesIn(t, web); !slices.Equal(names, []string{"other.php", "shop", in.CopyAs, "wp-config.php"}) {
			t.Fatalf("public_html holds %q", names)
		}
	})

	t.Run("a folder's copy", func(t *testing.T) {
		e, tools, r, web := setup(t)
		tools.lsNodes = []map[string]any{node("dir", web+"/shop", 0), node("file", web+"/shop/page.php", 8)}
		tools.restored = map[string]string{"shop/page.php": "old page"}
		tools.restoredModes = map[string]os.FileMode{"shop/page.php": 0604, "shop": 0711}
		in := in
		in.Path, in.CopyAs = "public_html/shop", "shop-old"
		if _, err := e.RestoreFile(ctx, engineTarget(t), r, in, copyOf(t, r, in), engineLeftover()); err != nil {
			t.Fatal(err)
		}
		if read(t, web+"/shop/page.php") != "new page" || read(t, web+"/shop-old/page.php") != "old page" {
			t.Fatal("the copy went to the wrong place")
		}
		for name, mode := range map[string]os.FileMode{"/shop-old": 0711, "/shop-old/page.php": 0604} {
			if info, _ := os.Lstat(web + name); info.Mode().Perm() != mode {
				t.Fatalf("%s has mode %o, want %o", name, info.Mode().Perm(), mode)
			}
		}
	})

	t.Run("a copy that stops part way leaves nothing", func(t *testing.T) {
		for name, nodes := range map[string][]map[string]any{"wp-config.php": {node("file", "", 3)}, "shop": {node("dir", "", 0), node("file", "", 8)}} {
			e, tools, r, web := setup(t)
			nodes[0]["path"] = web + "/" + name
			if len(nodes) > 1 {
				nodes[1]["path"] = web + "/shop/page.php"
			}
			tools.lsNodes, tools.restored = nodes, map[string]string{"wp-config.php": "old", "shop/page.php": "old page"}
			stopped(tools)
			in := in
			in.Path, in.CopyAs = "public_html/"+name, "back"
			var failed *BackupError
			if _, err := e.RestoreFile(ctx, engineTarget(t), r, in, copyOf(t, r, in), engineLeftover()); !errors.As(err, &failed) || failed.Step != "copy" || strings.Contains(failed.Detail, CopyLeft) {
				t.Fatalf("%s: %v", name, err)
			}
			if names := namesIn(t, web); !slices.Equal(names, before) {
				t.Fatalf("%s: public_html holds %q", name, names)
			}
		}
	})

	t.Run("a copy never writes over a name taken meanwhile", func(t *testing.T) {
		e, tools, r, web := setup(t)
		tools.lsNodes = []map[string]any{node("file", web+"/wp-config.php", 3)}
		tools.restored = map[string]string{"wp-config.php": "old"}
		tools.duringRun = func(c backupCommand) {
			if c.path == cpPath && os.WriteFile(web+"/back.php", []byte("the site's own"), 0600) != nil {
				t.Error("fixture")
			}
		}
		in := in
		in.Path, in.CopyAs = "public_html/wp-config.php", "back.php"
		var failed *BackupError
		if _, err := e.RestoreFile(ctx, engineTarget(t), r, in, copyOf(t, r, in), engineLeftover()); !errors.As(err, &failed) || failed.Step != "place" || failed.Detail != copyNameTaken {
			t.Fatal(err)
		}
		if read(t, web+"/back.php") != "the site's own" {
			t.Fatal("the site's own file was written over")
		}
		if names := namesIn(t, web); !slices.Equal(names, []string{"back.php", "other.php", "shop", "wp-config.php"}) {
			t.Fatalf("public_html holds %q", names)
		}
	})

	t.Run("a copy that cannot be removed is named", func(t *testing.T) {
		for _, step := range []string{"copy", "place"} {
			e, tools, r, web := setup(t)
			tools.lsNodes = []map[string]any{node("file", web+"/wp-config.php", 3)}
			tools.restored = map[string]string{"wp-config.php": "old"}
			in := in
			in.Path, in.CopyAs = "public_html/wp-config.php", "back.php"
			place := copyOf(t, r, in)
			place.drop = func() error { return &FileError{Code: sitefiles.ErrPermission} }
			if step == "copy" {
				stopped(tools)
			} else {
				place.name = func() error { return ErrUnavailable }
			}
			var failed *BackupError
			_, err := e.RestoreFile(ctx, engineTarget(t), r, in, place, engineLeftover())
			if !errors.As(err, &failed) || failed.Step != step || !strings.HasSuffix(failed.Detail, CopyLeft+hidden+" in the same folder. Delete it under Files.") {
				t.Fatalf("%s: %v", step, err)
			}
		}
	})

	t.Run("in its old place, a copy that stops part way is not undone", func(t *testing.T) {
		e, tools, r, web := setup(t)
		tools.lsNodes = []map[string]any{node("file", web+"/wp-config.php", 3)}
		tools.restored = map[string]string{"wp-config.php": "old"}
		stopped(tools)
		in := in
		in.Path = "public_html/wp-config.php"
		var failed *BackupError
		if _, err := e.RestoreFile(ctx, engineTarget(t), r, in, copyOf(t, r, in), engineLeftover()); !errors.As(err, &failed) || failed.Step != "copy" || strings.Contains(failed.Detail, CopyLeft) {
			t.Fatal(err)
		}
		if names := namesIn(t, web); !slices.Equal(names, before) || read(t, web+"/wp-config.php") != "ol" {
			t.Fatalf("public_html holds %q", names)
		}
	})

	t.Run("a refused place changes nothing", func(t *testing.T) {
		e, tools, r, web := setup(t)
		tools.lsNodes = []map[string]any{node("file", web+"/wp-config.php", 3)}
		tools.restored = map[string]string{"wp-config.php": "old"}
		in := in
		in.Path = "public_html/wp-config.php"
		stop := &BackupError{Step: "place", Detail: "taken"}
		if _, err := e.RestoreFile(ctx, engineTarget(t), r, in, itemPlace{take: func(string) error { return stop }}, engineLeftover()); err != stop {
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
			if _, err := e.RestoreFile(ctx, engineTarget(t), r, in, itemPlace{}, engineLeftover()); !errors.As(err, &refused) || refused.Step != "snapshot" {
				t.Fatalf("%s: %v", name, err)
			}
		}
		// The size is this file's or folder's own, not the whole backup's.
		tools.lsNodes = []map[string]any{node("file", web+"/wp-config.php", 600<<30)}
		var refused *BackupError
		if _, err := e.RestoreFile(ctx, engineTarget(t), r, in, itemPlace{}, engineLeftover()); !errors.As(err, &refused) || refused.Step != "space" {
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

// A closed page ends the listing, over the real client and a real
// connection, and frees its place.
func TestABackupFileListEndsWithItsReader(t *testing.T) {
	s, f := backupStore(t)
	configureTarget(t, s)
	a := createFixture(t, s)
	began, ended := make(chan struct{}), make(chan struct{})
	f.listing = func(ctx context.Context, _ record) error {
		if until, ok := ctx.Deadline(); !ok || time.Until(until) < backupListTimeout-10*time.Second {
			t.Errorf("a listing may run until %v, %v", until, ok)
		}
		close(began)
		<-ctx.Done()
		close(ended)
		return ErrUnavailable
	}
	c := brokerClient(t, s)
	list := BackupFilesInput{Snapshot: strings.Repeat("d", 64), Path: "public_html"}
	ctx, leave := context.WithCancel(context.Background())
	go func() { <-began; leave() }()
	if _, err := c.ListBackupFiles(ctx, a.ID, list); err == nil {
		t.Fatal("a listing nobody waited for was answered")
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the listing went on without its reader")
	}
	f.listing = nil
	if got, err := c.ListBackupFiles(context.Background(), a.ID, list); err != nil || len(got.Entries) != 1 {
		t.Fatalf("the next listing: %+v %v", got, err)
	}
	// Busy reaches the panel as itself.
	f.listing = func(context.Context, record) error { return ErrBackupListBusy }
	if _, err := c.ListBackupFiles(context.Background(), a.ID, list); !errors.Is(err, ErrBackupListBusy) {
		t.Fatalf("busy: %v", err)
	}
}
