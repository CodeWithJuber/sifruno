package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func restoreFileInput(a Account, p, copyAs string) RestoreFileInput {
	return RestoreFileInput{ExpectedRevision: a.Revision, Snapshot: strings.Repeat("d", 64), Path: p, CopyAs: copyAs, Reason: "Restore a file"}
}

// What is restored is checked against what the website has now, by the
// site's own file helper, before anything is copied.
func TestRestoreFileLooksAtThePlaceFirst(t *testing.T) {
	s, f := backupStore(t)
	configureTarget(t, s)
	a := createFixture(t, s)
	web := a.Home + "/public_html"
	if err := os.MkdirAll(web+"/folder", 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(web+"/index.php", []byte("now"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("index.php", web+"/link"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, kind, path, copyAs, refused string
	}{
		{"a file over a file", "file", "public_html/index.php", "", ""},
		{"a file over a link", "file", "public_html/link", "", ""},
		{"a file that is gone", "file", "public_html/gone.php", "", ""},
		{"a folder into itself", "folder", "public_html/folder", "", ""},
		{"a file in the home", "file", "notes.txt", "", ""},
		{"a file over a folder", "file", "public_html/folder", "", "something else"},
		{"a folder over a file", "folder", "public_html/index.php", "", "something else"},
		{"a folder over a link", "folder", "public_html/link", "", "something else"},
		{"a folder that is gone", "file", "public_html/old/page.php", "", "not on the website any more"},
		{"a copy as a taken name", "file", "public_html/gone.php", "index.php", "already has"},
		{"a folder copied as a taken name", "folder", "public_html/gone", "folder", "already has"},
		{"a copy as a link's name", "file", "public_html/index.php", "link", "already has"},
		{"a copy as a folder's name", "file", "public_html/index.php", "folder", "already has"},
		{"a folder copied as a file's name", "folder", "public_html/folder", "index.php", "already has"},
		{"a folder copied as a link's name", "folder", "public_html/folder", "link", "already has"},
		{"a copy whose name for now is too long", "file", strings.Repeat("deep-folder-/", 60) + strings.Repeat("d", 220) + "/a", "b", "too long a path"},
		{"a copy beside a gone folder", "file", "public_html/old/page.php", "page-copy.php", "not on the website any more"},
		{"a copy", "file", "public_html/index.php", "index-old.php", ""},
		{"a folder's copy", "folder", "public_html/folder", "folder-old", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.kind, f.files = c.kind, nil
			got, err := s.restoreBackupFile(context.Background(), a.ID, restoreFileInput(a, c.path, c.copyAs), "test operator")
			var refused *BackupError
			switch {
			case c.refused == "" && (err != nil || got.Type != c.kind || len(f.files) != 1):
				t.Fatalf("%+v %v", got, err)
			case c.refused != "" && (!errors.As(err, &refused) || refused.Step != "place" || !strings.Contains(refused.Detail, c.refused) || len(f.files) != 0):
				t.Fatalf("%+v %v", got, err)
			}
			if len(f.seen) != 1 {
				t.Fatalf("leftovers recorded before the restore: %+v", f.seen)
			}
		})
	}
	// Both copies are there under the names asked for, and nothing else is.
	if b, err := os.ReadFile(web + "/index-old.php"); err != nil || string(b) != "restored" {
		t.Fatalf("the copy: %q %v", b, err)
	}
	if info, err := os.Lstat(web + "/folder-old"); err != nil || !info.IsDir() {
		t.Fatalf("the folder's copy: %v %v", info, err)
	}
	if names := namesIn(t, web); !slices.Equal(names, []string{"folder", "folder-old", "index-old.php", "index.php", "link"}) {
		t.Fatalf("public_html holds %q", names)
	}
	if b, _ := os.ReadFile(web + "/index.php"); string(b) != "now" {
		t.Fatalf("the site's file is %q", b)
	}
	if s.installing[a.ID] {
		t.Fatal("the account stayed busy")
	}
	stale := restoreFileInput(a, "public_html/index.php", "")
	stale.ExpectedRevision++
	if _, err := s.restoreBackupFile(context.Background(), a.ID, stale, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("another revision: %v", err)
	}
}

func namesIn(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// One website lists one folder at a time, the server a few, and the rest
// wait a while and are then told that it is busy.
func TestBackupFileListsTakeTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &store{fileLists: make(chan struct{}, maxBackupFileLists), fileListOf: map[string]chan struct{}{}}
		ctx := context.Background()
		turn := func(id string) func() {
			t.Helper()
			release, err := s.fileListTurn(ctx, id)
			if err != nil {
				t.Fatalf("%s: %v", id, err)
			}
			return release
		}
		first := turn("a")
		start := time.Now()
		if _, err := s.fileListTurn(ctx, "a"); !errors.Is(err, ErrBackupListBusy) || time.Since(start) != backupFileListWait {
			t.Fatalf("a second list of one website: %v after %v", err, time.Since(start))
		}
		// The next folder of the same website goes on as soon as the one
		// before it ends, and takes no other website's place meanwhile.
		time.AfterFunc(time.Second, first)
		start = time.Now()
		held := []func(){turn("a")}
		if time.Since(start) != time.Second {
			t.Fatalf("waited %v", time.Since(start))
		}
		for i := 1; i < maxBackupFileLists; i++ {
			held = append(held, turn(strings.Repeat("b", i)))
		}
		start = time.Now()
		if _, err := s.fileListTurn(ctx, "c"); !errors.Is(err, ErrBackupListBusy) || time.Since(start) != backupFileListWait {
			t.Fatalf("one more than the server runs: %v after %v", err, time.Since(start))
		}
		// A reader who leaves while waiting holds nothing.
		gone, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if _, err := s.fileListTurn(gone, "c"); err == nil || errors.Is(err, ErrBackupListBusy) {
			t.Fatalf("a reader who left: %v", err)
		}
		for _, release := range held {
			release()
		}
		if len(s.fileLists) != 0 || len(s.fileListOf) != 0 {
			t.Fatalf("held after all ended: %d, %v", len(s.fileLists), s.fileListOf)
		}
		turn("c")()
	})
}

func TestBackupFilesHTTPContract(t *testing.T) {
	s, f := backupStore(t)
	a := createFixture(t, s)
	if err := os.MkdirAll(a.PublicHTML, 0750); err != nil {
		t.Fatal(err)
	}
	h := handler(s)
	call := func(path string, body any) *httptest.ResponseRecorder {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "http://unix"+path, strings.NewReader(string(b)))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	type body struct {
		Input any    `json:"input"`
		Actor string `json:"actor"`
	}
	files, restore := "/v1/accounts/"+a.ID+"/backup-files", "/v1/accounts/"+a.ID+"/restore-file"
	list := BackupFilesInput{Snapshot: strings.Repeat("d", 64), Path: "public_html"}
	if w := call(files, body{list, "panel"}); w.Code != 422 || !strings.Contains(w.Body.String(), `"step":"target"`) {
		t.Fatalf("without storage: %d %s", w.Code, w.Body)
	}
	configureTarget(t, s)
	if w := call(files, body{list, "panel"}); w.Code != 200 || !strings.Contains(w.Body.String(), `"path":"public_html","entries":[{"name":"index.php","type":"file","size":12,"modified":""}]`) {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	if w := call(restore, body{restoreFileInput(a, "public_html/a.php", ""), "panel"}); w.Code != 200 || !strings.Contains(w.Body.String(), `"type":"file"`) || len(f.files) != 1 {
		t.Fatalf("restore: %d %s", w.Code, w.Body)
	}
	list.Path = "../other"
	for name, w := range map[string]*httptest.ResponseRecorder{
		"a path out of the home": call(files, body{list, "panel"}),
		"an unknown field":       call(files, body{map[string]string{"snapshot": strings.Repeat("d", 64), "path": "", "target": "/"}, "panel"}),
		"a missing field":        call(restore, body{map[string]any{"snapshot": strings.Repeat("d", 64), "path": "a"}, "panel"}),
		"the home itself":        call(restore, body{restoreFileInput(a, "", ""), "panel"}),
		"another account's ID":   call("/v1/accounts/x/restore-file", body{restoreFileInput(a, "a", ""), "panel"}),
	} {
		if w.Code != 400 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if len(f.files) != 1 {
		t.Fatalf("restored %+v", f.files)
	}
}
