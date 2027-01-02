package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitefiles"
)

func (b *filesBroker) TrashFile(_ context.Context, id, path, actor string) (hostaccounts.FileEntry, error) {
	return b.entry(id, actor, sitefiles.Request{Op: sitefiles.OpTrash, Path: path, Sweep: true})
}
func (b *filesBroker) trash(id, actor string, req sitefiles.Request) (hostaccounts.TrashList, error) {
	a, _, err := b.serve(id, actor, req, nil)
	if err != nil {
		return hostaccounts.TrashList{}, err
	}
	return *a.Trash, nil
}
func (b *filesBroker) ListTrash(_ context.Context, id, actor string) (hostaccounts.TrashList, error) {
	return b.trash(id, actor, sitefiles.Request{Op: sitefiles.OpTrashList, Sweep: true})
}
func (b *filesBroker) RestoreTrash(_ context.Context, id, item, actor string) (hostaccounts.TrashItem, error) {
	t, err := b.trash(id, actor, sitefiles.Request{Op: sitefiles.OpTrashRestore, Item: item})
	if err != nil {
		return hostaccounts.TrashItem{}, err
	}
	return t.Items[0], nil
}
func (b *filesBroker) PurgeTrash(_ context.Context, id, item, actor string) (int, error) {
	t, err := b.trash(id, actor, sitefiles.Request{Op: sitefiles.OpTrashPurge, Item: item})
	return t.Left, err
}
func (b *filesBroker) EmptyTrash(_ context.Context, id, actor string) (int, error) {
	t, err := b.trash(id, actor, sitefiles.Request{Op: sitefiles.OpTrashEmpty})
	return t.Left, err
}

func TestWebsiteFilesTrash(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	home := broker.home(site.AccountID)
	page := filepath.Join(home, "public_html", "shop", "a.txt")
	os.MkdirAll(filepath.Dir(page), 0o755)
	os.WriteFile(page, []byte("hello"), 0o644)
	customer, customerCSRF := customerSession(t, f, cookie, csrf, "alice", loopback(f), site.AccountID)
	post := func(action string, body any) (int, string) {
		w := websiteRequest(f.handler, "POST", filesURL(site, "/"+action), body, customer, customerCSRF)
		if w.Code == 200 {
			return w.Code, w.Body.String()
		}
		return w.Code, problemDetail(t, w)
	}
	trashed := func() WebsiteTrash {
		t.Helper()
		w := websiteRequest(f.handler, "GET", filesURL(site, "/trash"), nil, customer, "")
		var out WebsiteTrash
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("trash %d %s", w.Code, w.Body.String())
		}
		return out
	}

	if got := trashed(); got.KeepDays != 30 || len(got.Items) != 0 || got.Items == nil {
		t.Fatalf("empty trash %+v", got)
	}
	if code, body := post("delete", map[string]any{"path": "public_html/shop", "trash": true}); code != 200 {
		t.Fatalf("to trash %d %s", code, body)
	}
	list := trashed()
	if len(list.Items) != 1 || list.Items[0].Path != "public_html/shop" || list.Items[0].Type != "folder" || list.Items[0].Size != 5 {
		t.Fatalf("list %+v", list)
	}
	deleted, _ := time.Parse(time.RFC3339, list.Items[0].Deleted)
	after, _ := time.Parse(time.RFC3339, list.Items[0].RemovedAfter)
	if after.Sub(deleted) != 30*24*time.Hour {
		t.Fatalf("removed after %s, deleted %s", list.Items[0].RemovedAfter, list.Items[0].Deleted)
	}
	// The home's listing leaves the trash folder out; its own view has it.
	w := websiteRequest(f.handler, "GET", filesURL(site, ""), nil, customer, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), sitefiles.TrashFolder) {
		t.Fatalf("home %d %s", w.Code, w.Body.String())
	}
	id := list.Items[0].ID

	// Put back never overwrites.
	os.MkdirAll(filepath.Join(home, "public_html", "shop"), 0o755)
	if code, detail := post("put-back", map[string]any{"id": id}); code != 409 || detail != restoreErrorText[sitefiles.ErrExists].detail {
		t.Fatalf("restore over %d %s", code, detail)
	}
	os.Remove(filepath.Join(home, "public_html", "shop"))
	if code, body := post("put-back", map[string]any{"id": id}); code != 200 || !strings.Contains(body, `"path":"public_html/shop"`) {
		t.Fatalf("restore %d %s", code, body)
	}
	if b, _ := os.ReadFile(page); string(b) != "hello" {
		t.Fatalf("put back %q", b)
	}
	if code, detail := post("put-back", map[string]any{"id": id}); code != 404 || detail != restoreErrorText[sitefiles.ErrNotFound].detail {
		t.Fatalf("restore twice %d %s", code, detail)
	}
	calls := len(broker.calls)
	if code, detail := post("purge", map[string]any{"id": "../x"}); code != 422 || detail != filesBadItem || len(broker.calls) != calls {
		t.Fatalf("bad id %d %s", code, detail)
	}
	post("delete", map[string]any{"path": "public_html/shop", "trash": true})
	if code, body := post("purge", map[string]any{"id": trashed().Items[0].ID}); code != 200 || !strings.Contains(body, `"left":0`) {
		t.Fatalf("purge %d %s", code, body)
	}
	os.WriteFile(filepath.Join(home, "public_html", "b"), []byte("x"), 0o644)
	post("delete", map[string]any{"path": "public_html/b", "trash": true})
	if code, body := post("empty-trash", map[string]any{}); code != 200 || !strings.Contains(body, `"left":0`) || len(trashed().Items) != 0 {
		t.Fatalf("empty %d %s", code, body)
	}

	// Without trash, and with trash false, a delete is for good, as it was.
	for i, body := range []map[string]any{{"path": "public_html/c"}, {"path": "public_html/c", "trash": false}} {
		os.WriteFile(filepath.Join(home, "public_html", "c"), []byte("x"), 0o644)
		if code, b := post("delete", body); code != 200 {
			t.Fatalf("delete %d: %d %s", i, code, b)
		}
		if _, err := os.Lstat(filepath.Join(home, "public_html", "c")); err == nil || len(trashed().Items) != 0 {
			t.Fatalf("delete %d went to the trash", i)
		}
	}
	// The folders the panel does not delete are not moved either.
	os.MkdirAll(filepath.Join(home, ".lsns", "tmp"), 0o700)
	calls = len(broker.calls)
	for _, path := range []string{"public_html", ".lsns/tmp", sitefiles.TrashFolder, sitefiles.TrashFolder + "/x", ""} {
		if code, _ := post("delete", map[string]any{"path": path, "trash": true}); code != 409 && code != 422 {
			t.Fatalf("trash %q: %d", path, code)
		}
	}
	if len(broker.calls) != calls {
		t.Fatal("a refused path reached the Panel helper")
	}
	// Another customer's website is not found.
	w = websiteRequest(f.handler, "POST", "/api/v1/websites/sites/"+strings.Repeat("d", 32)+"/files/empty-trash", map[string]any{}, customer, customerCSRF)
	if w.Code != 404 || problem(w) != "website_not_found" {
		t.Fatalf("elsewhere %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", filesURL(site, "/empty-trash"), map[string]any{}, customer, ""); w.Code != 403 {
		t.Fatalf("without CSRF %d", w.Code)
	}
}

// Every refusal of a move to the trash says the file stayed and offers
// Delete for good, including from a Panel helper that has no trash.
func TestWebsiteFilesTrashRefusals(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	home := broker.home(site.AccountID)
	os.WriteFile(filepath.Join(home, "a"), []byte("x"), 0o644)
	move := func(err error) (int, string) {
		broker.fmu.Lock()
		broker.fileErr = err
		broker.fmu.Unlock()
		w := websiteRequest(f.handler, "POST", filesURL(site, "/delete"), map[string]any{"path": "a", "trash": true}, cookie, csrf)
		return w.Code, problemDetail(t, w)
	}
	for code, want := range map[string]int{"quota": 507, "no_space": 507, "unsupported": 422, "permission": 403, "trash_full": 409, "trash_blocked": 409} {
		status, detail := move(&hostaccounts.FileError{Code: code})
		if status != want || detail != trashErrorText[code].detail || !strings.Contains(detail, "Delete for good") {
			t.Fatalf("%s: %d %s", code, status, detail)
		}
	}
	if status, detail := move(hostaccounts.ErrNotFound); status != 503 || detail != filesOlderHelper {
		t.Fatalf("older helper: %d %s", status, detail)
	}
	for _, path := range []string{"/trash", "/put-back"} {
		method, body := "GET", any(nil)
		if path == "/put-back" {
			method, body = "POST", map[string]any{"id": strconv.FormatInt(time.Now().Unix(), 10) + "-0000000000000001"}
		}
		w := websiteRequest(f.handler, method, filesURL(site, path), body, cookie, csrf)
		if w.Code != 503 || problemDetail(t, w) != filesOlderHelper {
			t.Fatalf("older helper %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	broker.fmu.Lock()
	broker.fileErr = nil
	broker.fmu.Unlock()
	// Suspended: the trash can be looked at, not changed.
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "suspended" })
	if w := websiteRequest(f.handler, "GET", filesURL(site, "/trash"), nil, cookie, ""); w.Code != 200 {
		t.Fatalf("suspended list %d %s", w.Code, w.Body.String())
	}
	calls := len(broker.calls)
	for action, body := range map[string]any{"delete": map[string]any{"path": "a", "trash": true}, "empty-trash": map[string]any{}} {
		w := websiteRequest(f.handler, "POST", filesURL(site, "/"+action), body, cookie, csrf)
		if w.Code != 409 || problemDetail(t, w) != filesSuspended {
			t.Fatalf("suspended %s: %d %s", action, w.Code, w.Body.String())
		}
	}
	if len(broker.calls) != calls {
		t.Fatal("a change to a suspended site reached the Panel helper")
	}
}
