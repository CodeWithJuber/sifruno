//go:build linux

package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"sifruno/internal/sitefiles"
)

func TestFilesTrashThroughTheBroker(t *testing.T) {
	for _, op := range []string{sitefiles.OpTrash, sitefiles.OpTrashRestore, sitefiles.OpTrashPurge, sitefiles.OpTrashEmpty} {
		if !fileWrites(op) {
			t.Fatalf("%s must be a change", op)
		}
	}
	if fileWrites(sitefiles.OpTrashList) {
		t.Fatal("a list of the trash is a read")
	}
	s, f := webStore(t)
	a := createFixture(t, s)
	c := brokerClient(t, s)
	ctx := context.Background()
	const actor = "test operator"
	page := filepath.Join(a.Home, "public_html", "index.php")
	if _, err := c.MakeFolder(ctx, a.ID, "public_html", actor); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(page, []byte("page"), 0o644); err != nil {
		t.Fatal(err)
	}
	// An item past its time, which a list of a suspended site leaves alone.
	old := filepath.Join(a.Home, sitefiles.TrashFolder, strconv.FormatInt(time.Now().Add(-40*24*time.Hour).Unix(), 10)+"-0000000000000001")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(old, "info.json"), []byte(`{"path":"x","type":"file","size":1}`), 0o600)
	os.WriteFile(filepath.Join(old, "data"), []byte("x"), 0o600)

	suspended, err := s.setState(ctx, a.ID, StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "Unpaid"}, actor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListFiles(ctx, a.ID, "", actor); err != nil {
		t.Fatal(err)
	}
	list, err := c.ListTrash(ctx, a.ID, actor)
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("a suspended site's trash: %+v %v", list, err)
	}
	if _, err := c.TrashFile(ctx, a.ID, "public_html/index.php", actor); !errors.Is(err, ErrConflict) {
		t.Fatalf("a suspended site changed: %v", err)
	}
	if _, err := c.EmptyTrash(ctx, a.ID, actor); !errors.Is(err, ErrConflict) {
		t.Fatalf("a suspended site changed: %v", err)
	}
	if _, err := s.setState(ctx, a.ID, StateInput{State: "active", ExpectedRevision: suspended.Revision, Reason: "Paid"}, actor); err != nil {
		t.Fatal(err)
	}

	moved, err := c.TrashFile(ctx, a.ID, "public_html/index.php", actor)
	if err != nil || moved.Name != "index.php" {
		t.Fatalf("trash %+v %v", moved, err)
	}
	// The move swept the old item.
	if _, err := os.Lstat(old); !os.IsNotExist(err) {
		t.Fatalf("the old item is still there: %v", err)
	}
	list, err = c.ListTrash(ctx, a.ID, actor)
	if err != nil || len(list.Items) != 1 || list.Items[0].Path != "public_html/index.php" {
		t.Fatalf("list %+v %v", list, err)
	}
	id := list.Items[0].ID
	os.WriteFile(page, []byte("newer"), 0o644)
	_, err = c.RestoreTrash(ctx, a.ID, id, actor)
	fileError(t, err, sitefiles.ErrExists)
	os.Remove(page)
	wakes := 0
	s.htaccessWake = func() { wakes++ }
	back, err := c.RestoreTrash(ctx, a.ID, id, actor)
	if err != nil || back.Path != "public_html/index.php" {
		t.Fatalf("restore %+v %v", back, err)
	}
	if b, err := os.ReadFile(page); err != nil || string(b) != "page" {
		t.Fatalf("put back %q %v", b, err)
	}
	if _, err := c.TrashFile(ctx, a.ID, "public_html/index.php", actor); err != nil {
		t.Fatal(err)
	}
	list, _ = c.ListTrash(ctx, a.ID, actor)
	if left, err := c.PurgeTrash(ctx, a.ID, list.Items[0].ID, actor); err != nil || left != 0 {
		t.Fatalf("purge %d %v", left, err)
	}
	if left, err := c.EmptyTrash(ctx, a.ID, actor); err != nil || left != 0 {
		t.Fatalf("empty %d %v", left, err)
	}
	if _, err := c.RestoreTrash(ctx, a.ID, "../x", actor); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a bad item ID must be refused before it is sent: %v", err)
	}
	if f.fileRuns() == 0 {
		t.Fatal("no run reached the helper")
	}
}

// A Panel helper that does not know a file operation answers as it answers
// any route it does not know, which the panel tells apart from a website
// that is not there by having found the website first.
func TestFilesUnknownOperationAnswersNotFound(t *testing.T) {
	s, _ := webStore(t)
	a := createFixture(t, s)
	c := brokerClient(t, s)
	resp, err := c.http.Post("http://unix/v1/accounts/"+a.ID+"/files/trash_of_a_later_release", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct{ Error string }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || body.Error != "not_found" || !errors.Is(fileFailure([]byte(`{"error":"not_found"}`)), ErrNotFound) {
		t.Fatalf("%d %+v %v", resp.StatusCode, body, err)
	}
}
