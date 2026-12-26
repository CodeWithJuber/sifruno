//go:build linux

package hostaccounts

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"sifruno/internal/sitefiles"
)

// brokerClient is a client wired to the broker's real handler over a real
// connection, so request and answer streams and their bounds are the ones
// the socket carries.
func brokerClient(t *testing.T, s *store) *client {
	t.Helper()
	srv := httptest.NewServer(handler(s))
	t.Cleanup(srv.Close)
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
	h := &http.Client{Timeout: time.Minute, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: dial}}
	return &client{configured: true, http: h, slow: h, long: h}
}

func fileError(t *testing.T, err error, code string) {
	t.Helper()
	var failed *FileError
	if !errors.As(err, &failed) || failed.Code != code || !errors.Is(err, ErrFileFailed) {
		t.Fatalf("got %v, want the helper's %q", err, code)
	}
}

// A backup file this server has no room for is refused before it is read: the
// caller, still sending, gets the reason.
func TestArchiveRefusedBeforeItIsReadSaysWhy(t *testing.T) {
	s, f, _ := migrateStore(t)
	f.noRoom = true
	c := brokerClient(t, s)
	data := make([]byte, 8<<20)
	for range 20 {
		_, err := c.OpenArchiveMigration(context.Background(), MigrationArchiveInput{Size: int64(len(data)), Reason: "x"}, bytes.NewReader(data), "test operator")
		var failed *MigrationError
		if !errors.As(err, &failed) || failed.Step != "space" || failed.Detail != "no room" {
			t.Fatalf("got %v, want the reason", err)
		}
	}
}

func TestFilesThroughTheBrokerAsTheSiteUser(t *testing.T) {
	s, f := webStore(t)
	a := createFixture(t, s)
	before := recordFor(t, s, a.ID)
	c := brokerClient(t, s)
	ctx := context.Background()
	const actor = "test operator"
	if _, err := c.MakeFolder(ctx, a.ID, "public_html", actor); err != nil {
		t.Fatal(err)
	}
	page := "<?php echo 'hello';\n"
	written, err := c.WriteFile(ctx, a.ID, FileWriteInput{Path: "public_html/index.php", Content: page}, actor)
	if err != nil || written.Size != int64(len(page)) || written.Mode != "0644" {
		t.Fatalf("write %+v %v", written, err)
	}
	text, err := c.ReadFile(ctx, a.ID, "public_html/index.php", actor)
	if err != nil || text.Content != page || text.File.Version != written.Version {
		t.Fatalf("read %+v %v", text, err)
	}
	// A save from a page that loaded an older version is refused.
	if _, err := c.WriteFile(ctx, a.ID, FileWriteInput{Path: "public_html/index.php", Content: "x", ExpectedVersion: strings.Repeat("0", 16)}, actor); err == nil {
		t.Fatal("a stale save must be refused")
	} else {
		fileError(t, err, sitefiles.ErrChanged)
	}

	// An upload and a download stream through the broker, bytes exact.
	data := bytes.Repeat([]byte("sifruno\x00\xff"), 400_000)
	up, err := c.UploadFile(ctx, a.ID, FileUploadInput{Path: "public_html/site.zip", Size: int64(len(data))}, bytes.NewReader(data), actor)
	if err != nil || up.Size != int64(len(data)) {
		t.Fatalf("upload %+v %v", up, err)
	}
	if _, err := c.UploadFile(ctx, a.ID, FileUploadInput{Path: "public_html/site.zip", Size: 1}, strings.NewReader("x"), actor); err == nil {
		t.Fatal("an upload over a file without overwrite must be refused")
	} else {
		fileError(t, err, sitefiles.ErrExists)
	}
	// The helper refuses that before it reads the bytes, as it does when the
	// quota fills up in the middle. However many bytes are still on their way,
	// the caller gets the reason and not a lost connection.
	for range 20 {
		_, err := c.UploadFile(ctx, a.ID, FileUploadInput{Path: "public_html/site.zip", Size: int64(len(data))}, bytes.NewReader(data), actor)
		fileError(t, err, sitefiles.ErrExists)
	}
	entry, body, err := c.DownloadFile(ctx, a.ID, "public_html/site.zip", actor)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(body)
	body.Close()
	if err != nil || entry.Size != int64(len(data)) || !bytes.Equal(got, data) {
		t.Fatalf("download %+v: %d bytes, %v", entry, len(got), err)
	}

	// A tenant's link to /etc/shadow is listed as a link and never read.
	if err := os.Symlink("/etc/shadow", filepath.Join(a.Home, "public_html", "shadow.txt")); err != nil {
		t.Fatal(err)
	}
	list, err := c.ListFiles(ctx, a.ID, "public_html", actor)
	if err != nil || len(list.Entries) != 3 {
		t.Fatalf("list %+v %v", list, err)
	}
	for _, e := range list.Entries {
		if e.Name == "shadow.txt" && e.Type != "link" {
			t.Fatalf("the link must be listed as a link: %+v", e)
		}
	}
	_, err = c.ReadFile(ctx, a.ID, "public_html/shadow.txt", actor)
	fileError(t, err, sitefiles.ErrIsLink)
	_, _, err = c.DownloadFile(ctx, a.ID, "public_html/shadow.txt", actor)
	fileError(t, err, sitefiles.ErrIsLink)

	// Rename, mode, and a delete of a folder holding a link to a folder
	// outside the home: the link goes, its target stays.
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MakeFolder(ctx, a.ID, "old", actor); err != nil {
		t.Fatal(err)
	}
	os.Symlink(outside, filepath.Join(a.Home, "old", "elsewhere"))
	if moved, err := c.RenameFile(ctx, a.ID, "public_html/site.zip", "old/site.zip", actor); err != nil || moved.Name != "site.zip" {
		t.Fatalf("rename %+v %v", moved, err)
	}
	if e, err := c.SetFileMode(ctx, a.ID, "public_html/index.php", "0600", actor); err != nil || e.Mode != "0600" {
		t.Fatalf("mode %+v %v", e, err)
	}
	if _, err := c.SetFileMode(ctx, a.ID, "public_html/index.php", "4755", actor); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a setuid mode must be refused before it is sent: %v", err)
	}
	if gone, err := c.DeleteFile(ctx, a.ID, "old", actor); err != nil || gone.Type != "folder" {
		t.Fatalf("delete %+v %v", gone, err)
	}
	if b, err := os.ReadFile(filepath.Join(outside, "keep.txt")); err != nil || string(b) != "keep" {
		t.Fatal("a folder delete went through a link")
	}

	// Nothing of this is journaled: the record is as it was.
	if after := recordFor(t, s, a.ID); after != before {
		t.Fatalf("file operations changed the account record: %+v", after.Account)
	}
	if len(s.fileRuns) != 0 || len(s.installing) != 0 {
		t.Fatal("a finished file operation left the account counted as running")
	}
	if f.fileRuns() == 0 {
		t.Fatal("no run reached the helper")
	}
}

func TestFilesRefusalsBeforeTheHelper(t *testing.T) {
	s, f := webStore(t)
	a := createFixture(t, s)
	ctx := context.Background()
	list := sitefiles.Request{Op: sitefiles.OpList}
	write := sitefiles.Request{Op: sitefiles.OpMkdir, Path: "new"}
	run := func(id, actor string, req sitefiles.Request) error {
		_, err := s.runFile(ctx, id, actor, req, nil, nil)
		return err
	}
	for name, tc := range map[string]struct {
		id, actor string
		req       sitefiles.Request
		want      error
	}{
		"bad id":           {"../" + a.ID, "op", list, ErrInvalid},
		"no actor":         {a.ID, "", list, ErrInvalid},
		"absolute path":    {a.ID, "op", sitefiles.Request{Op: sitefiles.OpList, Path: "/etc"}, ErrInvalid},
		"traversal":        {a.ID, "op", sitefiles.Request{Op: sitefiles.OpRead, Path: "public_html/../../x"}, ErrInvalid},
		"NUL":              {a.ID, "op", sitefiles.Request{Op: sitefiles.OpMkdir, Path: "a\x00b"}, ErrInvalid},
		"long name":        {a.ID, "op", sitefiles.Request{Op: sitefiles.OpMkdir, Path: strings.Repeat("n", 256)}, ErrInvalid},
		"unknown op":       {a.ID, "op", sitefiles.Request{Op: "exec", Path: "x"}, ErrInvalid},
		"unknown account":  {strings.Repeat("e", 32), "op", list, ErrNotFound},
		"read with a body": {a.ID, "op", sitefiles.Request{Op: sitefiles.OpUpload, Path: "x", Size: 1}, ErrInvalid},
	} {
		if err := run(tc.id, tc.actor, tc.req); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if f.fileRuns() != 0 {
		t.Fatal("a refused request reached the helper")
	}

	// Suspended: reads still work, changes wait for a resume.
	suspended, err := s.setState(ctx, a.ID, StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "Unpaid"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if err := run(a.ID, "op", list); err != nil {
		t.Fatalf("a suspended site's files must list: %v", err)
	}
	if err := run(a.ID, "op", write); !errors.Is(err, ErrConflict) {
		t.Fatalf("a change to a suspended site: %v", err)
	}
	if _, err := s.setState(ctx, a.ID, StateInput{State: "active", ExpectedRevision: suspended.Revision, Reason: "Paid"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	// A WordPress install or restore writing into the home holds changes,
	// not reads.
	s.mu.Lock()
	s.installing = map[string]bool{a.ID: true}
	s.mu.Unlock()
	if err := run(a.ID, "op", list); err != nil {
		t.Fatalf("a read during an install: %v", err)
	}
	if err := run(a.ID, "op", write); !errors.Is(err, ErrConflict) {
		t.Fatalf("a change during an install: %v", err)
	}
	s.mu.Lock()
	s.installing = nil
	s.mu.Unlock()

	// The web operation off: no site steps run at all.
	web := s.web
	s.web = nil
	if err := run(a.ID, "op", list); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("files with the web operation off: %v", err)
	}
	s.web = web

	// A helper that fails is unavailable, not a refusal of the helper's.
	f.files.fail = true
	if err := run(a.ID, "op", list); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a failed helper: %v", err)
	}
	f.files.fail = false
}

// Another account's unfinished operation does not stop a file operation;
// the account's own does. A file operation never marks the account busy,
// so a suspend runs while one is in flight.
func TestFilesAndPendingOperations(t *testing.T) {
	s, f := webStore(t)
	ctx := context.Background()
	a := createFixture(t, s)
	other := createFixtureNamed(t, s, "secondacct", "second.test")
	// What a refresh journals when it finds the other account's identity
	// changed: a conflict that stops every mutation of every account.
	r := recordFor(t, s, other.ID)
	before := r.Account
	r.Pending = &pending{Action: "conflict", Target: r.Account.State, Actor: "broker-reconcile", Reason: "Managed operating system identity changed"}
	s.mu.Lock()
	r, err := s.beginOperation(r, &before)
	if err == nil {
		_, err = s.resultEvent(r, *r.Pending, "recovery_required")
	}
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.setPlan(ctx, a.ID, PlanInput{Plan: "larger", ExpectedRevision: a.Revision, Reason: "Plan"}, "test operator"); !errors.Is(err, ErrRecovery) {
		t.Fatalf("the conflict must stop mutations: %v", err)
	}
	list := sitefiles.Request{Op: sitefiles.OpList}
	if _, err := s.runFile(ctx, a.ID, "op", list, nil, nil); err != nil {
		t.Fatalf("another account's unfinished operation stopped a file list: %v", err)
	}
	if _, err := s.runFile(ctx, a.ID, "op", sitefiles.Request{Op: sitefiles.OpMkdir, Path: "made"}, nil, nil); err != nil {
		t.Fatalf("another account's unfinished operation stopped a file change: %v", err)
	}
	if _, err := s.runFile(ctx, other.ID, "op", list, nil, nil); !errors.Is(err, ErrRecovery) {
		t.Fatalf("the account's own unfinished operation: %v", err)
	}

	// Hold runs open: four may run for one account, a fifth waits its turn
	// as a conflict, and another account still runs.
	s2, f2 := webStore(t)
	one := createFixture(t, s2)
	two := createFixtureNamed(t, s2, "secondacct", "second.test")
	f2.files.started = make(chan string, 8)
	f2.files.gate = make(chan struct{})
	errs := make(chan error, maxFileRuns)
	for range maxFileRuns {
		go func() {
			_, err := s2.runFile(ctx, one.ID, "op", list, nil, nil)
			errs <- err
		}()
	}
	for range maxFileRuns {
		<-f2.files.started
	}
	if _, err := s2.runFile(ctx, one.ID, "op", list, nil, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("a fifth run for one account: %v", err)
	}
	// The account is not busy: its suspend goes ahead meanwhile.
	if _, err := s2.setState(ctx, one.ID, StateInput{State: "suspended", ExpectedRevision: one.Revision, Reason: "Unpaid"}, "test operator"); err != nil {
		t.Fatalf("a suspend while file operations run: %v", err)
	}
	other2 := make(chan error, 1)
	go func() {
		_, err := s2.runFile(ctx, two.ID, "op", list, nil, nil)
		other2 <- err
	}()
	if got := <-f2.files.started; got != two.Username {
		t.Fatalf("started %s", got)
	}
	close(f2.files.gate)
	for range maxFileRuns {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if err := <-other2; err != nil {
		t.Fatalf("another account's run: %v", err)
	}
	if len(s2.fileRuns) != 0 {
		t.Fatalf("runs left counted: %v", s2.fileRuns)
	}
	_ = f
}

func TestFilesHTTPContract(t *testing.T) {
	s, _ := webStore(t)
	a := createFixture(t, s)
	h := handler(s)
	post := func(op, contentType, body string, length int64) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+a.ID+"/files/"+op, strings.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		req.ContentLength = length
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	jsonPost := func(op, body string) *httptest.ResponseRecorder {
		return post(op, "application/json", body, int64(len(body)))
	}
	if rec := jsonPost("mkdir", `{"input":{"path":"public_html"},"actor":"op"}`); rec.Code != 200 {
		t.Fatalf("mkdir %d %s", rec.Code, rec.Body)
	}
	// Each route takes only its own keys.
	for op, body := range map[string]string{
		"list":   `{"input":{"path":"","mode":"0644"},"actor":"op"}`,
		"rename": `{"input":{"path":"a","to":"b","overwrite":true},"actor":"op"}`,
		"read":   `{"input":{"path":"a"},"actor":"op","extra":1}`,
		"delete": `{"input":{"path":null},"actor":"op"}`,
		"mode":   `{"input":{"path":"a","mode":"0644"}}`,
		"exec":   `{"input":{"path":"a"},"actor":"op"}`,
	} {
		if rec := jsonPost(op, body); rec.Code != 400 && rec.Code != 404 {
			t.Errorf("%s %s: %d", op, body, rec.Code)
		}
	}
	if rec := jsonPost("delete", `{"input":{"path":"public_html"},"actor":"op"}`); rec.Code != 200 {
		t.Fatalf("a files delete must not reach the account delete: %d %s", rec.Code, rec.Body)
	}
	jsonPost("mkdir", `{"input":{"path":"public_html"},"actor":"op"}`)

	// An upload is one JSON line and exactly its size in bytes.
	frame := func(op, input, data string) (string, int64) {
		line := `{"input":` + input + `,"actor":"op"}` + "\n"
		return line + data, int64(len(line) + len(data))
	}
	body, n := frame("upload", `{"path":"public_html/a.txt","size":5,"overwrite":false}`, "hello")
	if rec := post("upload", "application/octet-stream", body, n); rec.Code != 200 {
		t.Fatalf("upload %d %s", rec.Code, rec.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(a.Home, "public_html", "a.txt")); string(b) != "hello" {
		t.Fatalf("uploaded %q", b)
	}
	for name, tc := range map[string]struct {
		contentType, body string
		length            int64
	}{
		"json content type": {"application/json", body, n},
		"length over":       {"application/octet-stream", body, n + 1},
		"length under":      {"application/octet-stream", body, n - 1},
		"unknown key":       {"application/octet-stream", strings.Replace(body, `"overwrite":false`, `"overwrite":false,"mode":"0777"`, 1), n + 14},
		"missing key":       {"application/octet-stream", strings.Replace(body, `,"overwrite":false`, ``, 1), n - 18},
		"over the bound": func() struct {
			contentType, body string
			length            int64
		} {
			b, l := frame("upload", `{"path":"public_html/big","size":`+strconv.Itoa(sitefiles.MaxUploadBytes+1)+`,"overwrite":false}`, "")
			return struct {
				contentType, body string
				length            int64
			}{"application/octet-stream", b, l + sitefiles.MaxUploadBytes + 1}
		}(),
	} {
		if rec := post("upload", tc.contentType, tc.body, tc.length); rec.Code != 400 {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	// A refusal of the helper's names its reason.
	body, n = frame("upload", `{"path":"public_html/a.txt","size":5,"overwrite":false}`, "again")
	rec := post("upload", "application/octet-stream", body, n)
	var failure struct{ Error, Reason string }
	if rec.Code != 422 || json.Unmarshal(rec.Body.Bytes(), &failure) != nil || failure.Error != "file_failed" || failure.Reason != sitefiles.ErrExists {
		t.Fatalf("refused upload %d %s", rec.Code, rec.Body)
	}
	// A download is the entry's line, then exactly its bytes.
	rec = jsonPost("download", `{"input":{"path":"public_html/a.txt"},"actor":"op"}`)
	line, rest, _ := strings.Cut(rec.Body.String(), "\n")
	var e FileEntry
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/octet-stream" || json.Unmarshal([]byte(line), &e) != nil || e.Size != 5 || rest != "hello" ||
		rec.Header().Get("Content-Length") != strconv.Itoa(len(line)+1+5) {
		t.Fatalf("download %d %v %q", rec.Code, rec.Header(), rec.Body)
	}
	// A read of a binary file is refused as such, before any bytes.
	os.WriteFile(filepath.Join(a.Home, "public_html", "logo.png"), []byte("\x89PNG\x00"), 0o644)
	rec = jsonPost("read", `{"input":{"path":"public_html/logo.png"},"actor":"op"}`)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), `"reason":"binary"`) {
		t.Fatalf("binary read %d %s", rec.Code, rec.Body)
	}
}

// The client refuses what the broker would before it connects, and checks
// the broker's answers again.
func TestFilesClientChecks(t *testing.T) {
	c, ok := NewClient("").(FilesService)
	if !ok {
		t.Fatal("the client has no file operations")
	}
	ctx := context.Background()
	id := strings.Repeat("a", 32)
	if _, err := c.ListFiles(ctx, id, "", "operator"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("no socket: %v", err)
	}
	for name, err := range map[string]error{
		"bad id":    func() error { _, err := c.ListFiles(ctx, "../x", "", "operator"); return err }(),
		"no actor":  func() error { _, err := c.ListFiles(ctx, id, "", ""); return err }(),
		"traversal": func() error { _, err := c.ReadFile(ctx, id, "../etc/passwd", "operator"); return err }(),
		"absolute":  func() error { _, _, err := c.DownloadFile(ctx, id, "/etc/shadow", "operator"); return err }(),
		"binary": func() error {
			_, err := c.WriteFile(ctx, id, FileWriteInput{Path: "a", Content: "a\x00"}, "operator")
			return err
		}(),
		"setuid": func() error { _, err := c.SetFileMode(ctx, id, "a", "4755", "operator"); return err }(),
		"too large": func() error {
			_, err := c.UploadFile(ctx, id, FileUploadInput{Path: "a", Size: sitefiles.MaxUploadBytes + 1}, strings.NewReader(""), "operator")
			return err
		}(),
		"no body": func() error {
			_, err := c.UploadFile(ctx, id, FileUploadInput{Path: "a", Size: 1}, nil, "operator")
			return err
		}(),
		"into itself": func() error { _, err := c.RenameFile(ctx, id, "a", "a/b", "operator"); return err }(),
	} {
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A broker answer that breaks the rules is not passed on.
	answer := func(status int, contentType, body string) *client {
		return &client{configured: true, slow: &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1, Request: r}, nil
		})}}
	}
	when := `"modified":"2026-11-24T10:00:00Z"`
	if _, err := answer(200, "application/json", `{"path":"","entries":[{"name":"../x","type":"file","size":1,"mode":"0644",`+when+`,"version":"0123456789abcdef"}],"skipped":0,"truncated":false}`).ListFiles(ctx, id, "", "op"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a bad name in a list: %v", err)
	}
	short := `{"name":"a.txt","type":"file","size":10,"mode":"0644",` + when + `,"version":"0123456789abcdef"}` + "\nabc"
	if _, err := answer(200, "application/octet-stream", short).ReadFile(ctx, id, "a.txt", "op"); err == nil {
		t.Fatal("a read that ends before its size must fail")
	}
	other := `{"name":"b.txt","type":"file","size":3,"mode":"0644",` + when + `,"version":"0123456789abcdef"}` + "\nabc"
	if _, err := answer(200, "application/octet-stream", other).ReadFile(ctx, id, "a.txt", "op"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("an answer about another file: %v", err)
	}
	if _, err := answer(422, "application/json", `{"error":"file_failed","reason":"quota"}`).MakeFolder(ctx, id, "a", "op"); err == nil {
		t.Fatal("a refusal must be an error")
	} else {
		fileError(t, err, sitefiles.ErrQuota)
	}
	if _, err := answer(422, "application/json", `{"error":"file_failed","reason":"something new"}`).MakeFolder(ctx, id, "a", "op"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("an unknown reason: %v", err)
	}
}

func extractFixture(t *testing.T, home string) {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, body := range map[string]string{"index.php": "<?php echo 1;", "css/site.css": "body{}"} {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(body))
	}
	h := &zip.FileHeader{Name: "passwd"}
	h.SetMode(fs.ModeSymlink | 0o777)
	f, _ := w.CreateHeader(h)
	f.Write([]byte("/etc/passwd"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "public_html"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "public_html", "shop.zip"), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestFilesExtractThroughTheBroker: the broker passes extract as a change
// of the tenant's files: active accounts only, not during an install, on
// the transfer time limit, and its answer is the helper's checked counts.
func TestFilesExtractThroughTheBroker(t *testing.T) {
	if !fileWrites(sitefiles.OpExtract) || fileLimit(sitefiles.OpExtract) != fileTransferTimeout {
		t.Fatal("an extract must be a change on the transfer time limit")
	}
	s, f := webStore(t)
	a := createFixture(t, s)
	extractFixture(t, a.Home)
	ctx := context.Background()
	extract := sitefiles.Request{Op: sitefiles.OpExtract, Path: "public_html/shop.zip", To: "public_html/shop"}
	run := func(req sitefiles.Request) (sitefiles.Answer, error) {
		return s.runFile(ctx, a.ID, "test operator", req, nil, nil)
	}
	// Suspended, or with an install writing into the home: refused before
	// the helper runs.
	suspended, err := s.setState(ctx, a.ID, StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "Unpaid"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run(extract); !errors.Is(err, ErrConflict) {
		t.Fatalf("an extract in a suspended site: %v", err)
	}
	if _, err := s.setState(ctx, a.ID, StateInput{State: "active", ExpectedRevision: suspended.Revision, Reason: "Paid"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.installing = map[string]bool{a.ID: true}
	s.mu.Unlock()
	if _, err := run(extract); !errors.Is(err, ErrConflict) {
		t.Fatalf("an extract during an install: %v", err)
	}
	s.mu.Lock()
	s.installing = nil
	s.mu.Unlock()
	if f.fileRuns() != 0 {
		t.Fatal("a refused extract reached the helper")
	}
	before := recordFor(t, s, a.ID)
	// A request that breaks extract's rules never reaches the helper.
	for _, bad := range []sitefiles.Request{
		{Op: sitefiles.OpExtract, Path: "public_html/notes.txt", To: "public_html/notes"},
		{Op: sitefiles.OpExtract, Path: "public_html/shop.zip", To: "../shop"},
		{Op: sitefiles.OpExtract, Path: "public_html/shop.zip", To: "x", Mode: "0644"},
	} {
		if _, err := run(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}

	a2, err := run(extract)
	if err != nil || a2.Extract == nil || a2.File != nil {
		t.Fatalf("extract %+v %v", a2, err)
	}
	if got := *a2.Extract; got != (FileExtract{NewFolder: true, Files: 2, Folders: 1, Bytes: 19, Links: 1}) {
		t.Fatalf("extract counts %+v", got)
	}
	if b, err := os.ReadFile(filepath.Join(a.Home, "public_html", "shop", "css", "site.css")); err != nil || string(b) != "body{}" {
		t.Fatalf("site.css %q %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(a.Home, "public_html", "shop", "passwd")); !os.IsNotExist(err) {
		t.Fatal("the archive's link was made")
	}
	_, err = run(extract)
	fileError(t, err, sitefiles.ErrExists)

	// Over the broker's socket: the route takes exactly path, to and
	// overwrite, and answers the counts or the helper's reason.
	h := handler(s)
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+a.ID+"/files/extract", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := post(`{"input":{"path":"public_html/shop.zip","to":"public_html/shop","overwrite":true},"actor":"op"}`)
	var counts FileExtract
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &counts) != nil || counts != (FileExtract{Files: 2, Replaced: 2, Bytes: 19, Links: 1}) {
		t.Fatalf("extract over HTTP %d %s", rec.Code, rec.Body)
	}
	rec = post(`{"input":{"path":"public_html/shop.zip","to":"public_html/shop","overwrite":false},"actor":"op"}`)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), `"reason":"exists"`) {
		t.Fatalf("refused extract %d %s", rec.Code, rec.Body)
	}
	for _, body := range []string{
		`{"input":{"path":"public_html/shop.zip","to":"public_html/x","overwrite":false,"mode":"0755"},"actor":"op"}`,
		`{"input":{"path":"public_html/shop.zip","to":"public_html/x","overwrite":false},"actor":"op","extra":1}`,
		`{"input":{"path":"public_html/shop.zip","to":"/tmp/x","overwrite":false},"actor":"op"}`,
	} {
		if rec := post(body); rec.Code != 400 {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if after := recordFor(t, s, a.ID); after != before {
		t.Fatalf("an extract changed the account record: %+v", after.Account)
	}
	if len(s.fileRuns) != 0 {
		t.Fatalf("runs left counted: %v", s.fileRuns)
	}
}

// TestFilesExtractClient: the client sends exactly extract's keys, waits on
// its long limit, and passes on only counts that check.
func TestFilesExtractClient(t *testing.T) {
	s, _ := webStore(t)
	a := createFixture(t, s)
	extractFixture(t, a.Home)
	c := brokerClient(t, s)
	ctx := context.Background()
	got, err := c.ExtractArchive(ctx, a.ID, FileExtractInput{Path: "public_html/shop.zip", To: "public_html"}, "test operator")
	if err != nil || got != (FileExtract{Files: 2, Folders: 1, Bytes: 19, Links: 1}) {
		t.Fatalf("extract %+v %v", got, err)
	}
	_, err = c.ExtractArchive(ctx, a.ID, FileExtractInput{Path: "public_html/shop.zip", To: "public_html"}, "test operator")
	fileError(t, err, sitefiles.ErrExists)
	got, err = c.ExtractArchive(ctx, a.ID, FileExtractInput{Path: "public_html/shop.zip", To: "public_html", Overwrite: true}, "test operator")
	if err != nil || got.Replaced != 2 {
		t.Fatalf("extract over %+v %v", got, err)
	}

	id := strings.Repeat("a", 32)
	for name, in := range map[string]FileExtractInput{
		"not an archive": {Path: "notes.txt", To: "notes"},
		"outside":        {Path: "a.zip", To: "../a"},
		"into itself":    {Path: "a.zip", To: "a.zip/x"},
		"absolute":       {Path: "/tmp/a.zip", To: "a"},
	} {
		if _, err := c.ExtractArchive(ctx, id, in, "operator"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var sent string
	answer := func(body string) *client {
		h := &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(r.Body)
			sent = string(b)
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1, Request: r}, nil
		})}
		// Only the long client answers: an extract may run 15 minutes,
		// past the slow client's limit.
		return &client{configured: true, long: h}
	}
	ok := `{"new_folder":true,"files":1,"folders":0,"replaced":0,"bytes":1,"links":0,"special":0,"unusable":0,"not_placed":0}`
	if got, err := answer(ok).ExtractArchive(ctx, id, FileExtractInput{Path: "a.zip", To: "a"}, "op"); err != nil || got.Files != 1 {
		t.Fatalf("a good answer: %+v %v", got, err)
	}
	if sent != `{"input":{"overwrite":false,"path":"a.zip","to":"a"},"actor":"op"}` {
		t.Fatalf("sent %s", sent)
	}
	for _, bad := range []string{
		`{"new_folder":true,"files":-1,"folders":0,"replaced":0,"bytes":1,"links":0,"special":0,"unusable":0,"not_placed":0}`,
		`{"new_folder":true,"files":1,"folders":0,"replaced":1,"bytes":1,"links":0,"special":0,"unusable":0,"not_placed":0}`,
		`{"new_folder":true,"files":1,"folders":0,"replaced":0,"bytes":1,"links":0,"special":0,"unusable":0,"not_placed":0,"extra":1}`,
		`{"name":"a","type":"folder","size":0,"mode":"0755","modified":"2026-11-24T10:00:00Z"}`,
	} {
		if _, err := answer(bad).ExtractArchive(ctx, id, FileExtractInput{Path: "a.zip", To: "a"}, "op"); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

// TestFilesExtractWakesTheHtaccessWatcher: an extract puts folders in place
// by renaming them, and the .htaccess watcher does not see a .htaccess that
// comes in inside a folder (htaccess_watch_linux.go). So after an extract
// that may have put folders in place on a live site, the broker asks the
// watcher for a restart, as for a site that starts using another
// public_html: one that succeeded, one that failed for a reason the helper
// did not name, and one whose helper ended badly after its answer. A
// refused extract, another file operation, or a site that is not live asks
// for none.
func TestFilesExtractWakesTheHtaccessWatcher(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	wakes := 0
	s.htaccessWake = func() { wakes++ }
	extractFixture(t, r.Account.Home)
	ctx := context.Background()
	run := func(id string, req sitefiles.Request) error {
		_, err := s.runFile(ctx, id, "test operator", req, nil, nil)
		return err
	}
	extract := sitefiles.Request{Op: sitefiles.OpExtract, Path: "public_html/shop.zip", To: "public_html/shop"}
	if err := run(r.Account.ID, sitefiles.Request{Op: sitefiles.OpMkdir, Path: "public_html/other"}); err != nil || wakes != 0 {
		t.Fatalf("a new folder: %v, %d wakes", err, wakes)
	}
	if err := run(r.Account.ID, extract); err != nil {
		t.Fatal(err)
	}
	if wakes != 1 {
		t.Fatalf("an extract: %d wakes", wakes)
	}
	fileError(t, run(r.Account.ID, extract), sitefiles.ErrExists)
	if wakes != 1 {
		t.Fatalf("a refused extract: %d wakes", wakes)
	}
	if err := run(r.Account.ID, sitefiles.Request{Op: sitefiles.OpExtract, Path: "public_html/shop.zip", To: "public_html/shop", Overwrite: true}); err != nil || wakes != 2 {
		t.Fatalf("an extract over files: %v, %d wakes", err, wakes)
	}
	// "failed" may come after a new folder is in place (sitefiles commit);
	// a refusal comes before anything is.
	f.files.reply = `{"error":"failed"}` + "\n"
	fileError(t, run(r.Account.ID, extract), sitefiles.ErrFailed)
	if wakes != 3 {
		t.Fatalf("a failed extract: %d wakes", wakes)
	}
	f.files.reply = `{"error":"locked"}` + "\n"
	fileError(t, run(r.Account.ID, extract), sitefiles.ErrLocked)
	f.files.reply = ""
	if wakes != 3 {
		t.Fatalf("a refused extract: %d wakes", wakes)
	}
	f.files.badEnd = true
	if err := run(r.Account.ID, sitefiles.Request{Op: sitefiles.OpExtract, Path: "public_html/shop.zip", To: "public_html/shop-2"}); !errors.Is(err, ErrUnavailable) || wakes != 4 {
		t.Fatalf("an extract whose helper ended badly after its answer: %v, %d wakes", err, wakes)
	}
	f.files.badEnd = false
	if _, err := os.Stat(filepath.Join(r.Account.Home, "public_html", "shop-2", "index.php")); err != nil {
		t.Fatalf("the extract that ended badly put nothing in place: %v", err)
	}
	other := createFixtureNamed(t, s, "otheracct", "other.test")
	extractFixture(t, other.Home)
	if err := run(other.ID, extract); err != nil || wakes != 4 {
		t.Fatalf("an extract on a site that is not live: %v, %d wakes", err, wakes)
	}
}

// TestFilesExtractWakesTheWatcherWhenTheHelperDies: a helper ended by its
// time limit or by the memory limit while it puts folders in place, or
// after that and before its answer, gives the broker no answer it can
// read, yet folders may be in place. So an extract on a live site that
// does not end in a refusal the broker read asks for a restart, however
// else it ends. A refusal read whole, and a request the broker refuses
// before any helper runs, ask for none.
func TestFilesExtractWakesTheWatcherWhenTheHelperDies(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	wakes := 0
	s.htaccessWake = func() { wakes++ }
	extractFixture(t, r.Account.Home)
	ctx := context.Background()
	run := func(req sitefiles.Request) error {
		_, err := s.runFile(ctx, r.Account.ID, "test operator", req, nil, nil)
		return err
	}
	extract := func(to string) sitefiles.Request {
		return sitefiles.Request{Op: sitefiles.OpExtract, Path: "public_html/shop.zip", To: to}
	}
	f.files.mute = true
	if err := run(extract("public_html/shop")); !errors.Is(err, ErrUnavailable) || wakes != 1 {
		t.Fatalf("a helper that died after its work, before its answer: %v, %d wakes", err, wakes)
	}
	f.files.mute = false
	if _, err := os.Stat(filepath.Join(r.Account.Home, "public_html", "shop", "index.php")); err != nil {
		t.Fatalf("the helper that died put nothing in place: %v", err)
	}
	for i, reply := range []string{
		`{"extract":{"new_folder":tr`,    // cut off
		"{\"extract\":7}\n",              // not an answer
		"{\"error\":\"no_such_code\"}\n", // not a code
	} {
		f.files.reply = reply
		if err := run(extract("public_html/shop-2")); !errors.Is(err, ErrUnavailable) || wakes != 2+i {
			t.Fatalf("an answer the broker cannot read (%q): %v, %d wakes", reply, err, wakes)
		}
	}
	f.files.reply = `{"error":"exists"}` + "\n"
	fileError(t, run(extract("public_html/shop")), sitefiles.ErrExists)
	f.files.reply = ""
	if wakes != 4 {
		t.Fatalf("a refusal: %d wakes", wakes)
	}
	if err := run(sitefiles.Request{Op: sitefiles.OpExtract, Path: "public_html/../shop.zip", To: "x"}); !errors.Is(err, ErrInvalid) || wakes != 4 {
		t.Fatalf("a request refused before the helper ran: %v, %d wakes", err, wakes)
	}
}

func compressFixture(t *testing.T, home string) {
	t.Helper()
	blog := filepath.Join(home, "public_html", "blog")
	if err := os.MkdirAll(filepath.Join(blog, "css"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"index.php": "<?php echo 1;", "css/site.css": "body{}"} {
		if err := os.WriteFile(filepath.Join(blog, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(blog, "passwd")); err != nil {
		t.Fatal(err)
	}
}

// TestFilesCompressThroughTheBroker: the broker passes compress as a change
// of the tenant's files: active accounts only, not during an install,
// counted against the account's runs, on the transfer time limit, which
// the helper's own limit stays inside; its route takes exactly path, names
// and to, names up to the helper's bounds, and answers the helper's
// checked counts.
func TestFilesCompressThroughTheBroker(t *testing.T) {
	if !fileWrites(sitefiles.OpCompress) || fileLimit(sitefiles.OpCompress) != fileTransferTimeout {
		t.Fatal("a compress must be a change on the transfer time limit")
	}
	if sitefiles.CompressTime+2*time.Minute > fileTransferTimeout {
		t.Fatal("the helper must stop a compress, and remove what it wrote, well before the broker ends it")
	}
	s, f := webStore(t)
	a := createFixture(t, s)
	compressFixture(t, a.Home)
	ctx := context.Background()
	compress := sitefiles.Request{Op: sitefiles.OpCompress, Path: "public_html/blog", To: "public_html/blog.zip"}
	run := func(req sitefiles.Request) (sitefiles.Answer, error) {
		return s.runFile(ctx, a.ID, "test operator", req, nil, nil)
	}
	suspended, err := s.setState(ctx, a.ID, StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "Unpaid"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run(compress); !errors.Is(err, ErrConflict) {
		t.Fatalf("a compress in a suspended site: %v", err)
	}
	if _, err := s.setState(ctx, a.ID, StateInput{State: "active", ExpectedRevision: suspended.Revision, Reason: "Paid"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.installing = map[string]bool{a.ID: true}
	s.mu.Unlock()
	if _, err := run(compress); !errors.Is(err, ErrConflict) {
		t.Fatalf("a compress during an install: %v", err)
	}
	s.mu.Lock()
	s.installing = nil
	s.fileRuns = map[string]int{a.ID: maxFileRuns}
	s.mu.Unlock()
	if _, err := run(compress); !errors.Is(err, ErrConflict) {
		t.Fatalf("a compress past the account's running file operations: %v", err)
	}
	s.mu.Lock()
	s.fileRuns = nil
	s.mu.Unlock()
	if f.fileRuns() != 0 {
		t.Fatal("a refused compress reached the helper")
	}
	before := recordFor(t, s, a.ID)
	for _, bad := range []sitefiles.Request{
		{Op: sitefiles.OpCompress, Path: "public_html/blog", To: "public_html/blog.tar.gz"},
		{Op: sitefiles.OpCompress, Path: "public_html/blog", To: "blog.zip"},
		{Op: sitefiles.OpCompress, Path: "public_html", To: "public_html/a.zip", Names: []string{"blog/index.php"}},
		{Op: sitefiles.OpList, Path: "public_html", Names: []string{"blog"}},
	} {
		if _, err := run(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	got, err := run(compress)
	if err != nil || got.Compress == nil || got.File != nil {
		t.Fatalf("compress %+v %v", got, err)
	}
	info, err := os.Lstat(filepath.Join(a.Home, "public_html", "blog.zip"))
	if err != nil || info.Mode() != 0o600 {
		t.Fatalf("blog.zip %v %v", info, err)
	}
	if c := *got.Compress; c != (sitefiles.CompressResult{Files: 2, Folders: 1, Bytes: 19, Size: info.Size(), Links: 1}) {
		t.Fatalf("compress counts %+v", c)
	}
	_, err = run(compress)
	fileError(t, err, sitefiles.ErrExists)

	h := handler(s)
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+a.ID+"/files/compress", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := post(`{"input":{"path":"public_html/blog","names":["index.php","css","passwd"],"to":"public_html/blog/pick.zip"},"actor":"op"}`)
	var counts sitefiles.CompressResult
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &counts) != nil || counts.Files != 2 || counts.Folders != 1 || counts.Links != 1 || counts.Size < sitefiles.EmptyZipBytes {
		t.Fatalf("compress over HTTP %d %s", rec.Code, rec.Body)
	}
	rec = post(`{"input":{"path":"public_html/blog","names":[],"to":"public_html/blog.zip"},"actor":"op"}`)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), `"reason":"exists"`) {
		t.Fatalf("refused compress %d %s", rec.Code, rec.Body)
	}
	// The most names a compress takes, each of the longest, pass the
	// broker's bound on a request and reach the helper (which finds none of
	// them).
	var names []string
	for i := range sitefiles.MaxCompressNames {
		names = append(names, strings.Repeat("<", sitefiles.MaxCompressNameBytes/sitefiles.MaxCompressNames-4)+strconv.Itoa(1000+i))
	}
	many, _ := json.Marshal(names)
	rec = post(`{"input":{"path":"public_html","names":` + string(many) + `,"to":"public_html/many.zip"},"actor":"op"}`)
	if len(many) <= MaxRequestBytes || rec.Code != 422 || !strings.Contains(rec.Body.String(), `"reason":"not_found"`) {
		t.Fatalf("a compress of %d bytes of names: %d %s", len(many), rec.Code, rec.Body)
	}
	for _, body := range []string{
		`{"input":{"path":"public_html/blog","names":[],"to":"public_html/x.zip","overwrite":false},"actor":"op"}`,
		`{"input":{"path":"public_html/blog","names":null,"to":"public_html/x.zip"},"actor":"op"}`,
		`{"input":{"path":"public_html/blog","names":"css","to":"public_html/x.zip"},"actor":"op"}`,
		`{"input":{"path":"public_html/blog","names":[],"to":"public_html/x.zip"},"actor":"op","extra":1}`,
		`{"input":{"path":"public_html/blog","names":[],"to":"/tmp/x.zip"},"actor":"op"}`,
		`{"input":{"path":"public_html/blog","names":[],"to":"public_html/x.zip"},"actor":"` + strings.Repeat("a", 300<<10) + `"}`,
	} {
		if rec := post(body); rec.Code != 400 {
			t.Errorf("%.200s: %d %s", body, rec.Code, rec.Body)
		}
	}
	// Names are compress's own: the other routes refuse them.
	req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+a.ID+"/files/list", strings.NewReader(`{"input":{"path":"public_html","names":["blog"]},"actor":"op"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("a list with names: %d %s", rec.Code, rec.Body)
	}
	if after := recordFor(t, s, a.ID); after != before {
		t.Fatalf("a compress changed the account record: %+v", after.Account)
	}
	if len(s.fileRuns) != 0 {
		t.Fatalf("runs left counted: %v", s.fileRuns)
	}
}

// TestFilesCompressAsksNoWake: a compress puts one new file in place and
// no folder, so unlike an extract it asks the .htaccess watcher for no
// restart, whatever its end.
func TestFilesCompressAsksNoWake(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	wakes := 0
	s.htaccessWake = func() { wakes++ }
	compressFixture(t, r.Account.Home)
	run := func(req sitefiles.Request) error {
		_, err := s.runFile(context.Background(), r.Account.ID, "test operator", req, nil, nil)
		return err
	}
	if err := run(sitefiles.Request{Op: sitefiles.OpCompress, Path: "public_html/blog", To: "public_html/blog.zip"}); err != nil {
		t.Fatal(err)
	}
	f.files.reply = `{"error":"failed"}` + "\n"
	fileError(t, run(sitefiles.Request{Op: sitefiles.OpCompress, Path: "public_html/blog", To: "public_html/blog-2.zip"}), sitefiles.ErrFailed)
	f.files.reply = ""
	if wakes != 0 {
		t.Fatalf("a compress asked for %d wakes", wakes)
	}
}

// TestFilesCompressClient: the client sends exactly compress's keys, names
// as a list even when none are ticked, waits on its long limit, and passes
// on only counts that check.
func TestFilesCompressClient(t *testing.T) {
	s, _ := webStore(t)
	a := createFixture(t, s)
	compressFixture(t, a.Home)
	c := brokerClient(t, s)
	ctx := context.Background()
	got, err := c.CompressFiles(ctx, a.ID, FileCompressInput{Path: "public_html/blog", To: "public_html/blog.zip"}, "test operator")
	if err != nil || got.Files != 2 || got.Folders != 1 || got.Bytes != 19 || got.Links != 1 {
		t.Fatalf("compress %+v %v", got, err)
	}
	_, err = c.CompressFiles(ctx, a.ID, FileCompressInput{Path: "public_html/blog", To: "public_html/blog.zip"}, "test operator")
	fileError(t, err, sitefiles.ErrExists)
	got, err = c.CompressFiles(ctx, a.ID, FileCompressInput{Path: "public_html/blog", Names: []string{"css"}, To: "public_html/blog/css.zip"}, "test operator")
	if err != nil || got != (FileCompress{Files: 1, Folders: 1, Bytes: 6, Size: got.Size}) || got.Size < sitefiles.EmptyZipBytes {
		t.Fatalf("compress of ticked names %+v %v", got, err)
	}
	// The most names a compress takes, of the characters JSON makes
	// longest, fit the client's bound and the broker's.
	var names []string
	for i := range sitefiles.MaxCompressNames {
		names = append(names, strings.Repeat("<", sitefiles.MaxCompressNameBytes/sitefiles.MaxCompressNames-4)+strconv.Itoa(1000+i))
	}
	_, err = c.CompressFiles(ctx, a.ID, FileCompressInput{Path: "public_html", Names: names, To: "public_html/many.zip"}, strings.Repeat("<", 120))
	fileError(t, err, sitefiles.ErrNotFound)

	id := strings.Repeat("a", 32)
	for name, in := range map[string]FileCompressInput{
		"not a zip":          {Path: "public_html/blog", To: "public_html/blog.tar"},
		"not beside it":      {Path: "public_html/blog", To: "blog.zip"},
		"outside":            {Path: "public_html/blog", To: "../blog.zip"},
		"a path as a name":   {Path: "public_html", Names: []string{"blog/css"}, To: "public_html/a.zip"},
		"the zip's own name": {Path: "public_html", Names: []string{"a.zip"}, To: "public_html/a.zip"},
		"the home":           {Path: "", To: "home.zip"},
	} {
		if _, err := c.CompressFiles(ctx, id, in, "operator"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var sent string
	answer := func(body string) *client {
		h := &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(r.Body)
			sent = string(b)
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1, Request: r}, nil
		})}
		// Only the long client answers: a compress may run 15 minutes.
		return &client{configured: true, long: h}
	}
	ok := `{"files":1,"folders":0,"bytes":1,"size":120,"links":0,"special":0,"locked":0,"unusable":0}`
	if got, err := answer(ok).CompressFiles(ctx, id, FileCompressInput{Path: "a", To: "a.zip"}, "op"); err != nil || got.Files != 1 || got.Size != 120 {
		t.Fatalf("a good answer: %+v %v", got, err)
	}
	if sent != `{"input":{"names":[],"path":"a","to":"a.zip"},"actor":"op"}` {
		t.Fatalf("sent %s", sent)
	}
	if _, err := answer(ok).CompressFiles(ctx, id, FileCompressInput{Path: "a", Names: []string{"b", "c"}, To: "a/x.zip"}, "op"); err != nil {
		t.Fatal(err)
	}
	if sent != `{"input":{"names":["b","c"],"path":"a","to":"a/x.zip"},"actor":"op"}` {
		t.Fatalf("sent %s", sent)
	}
	for _, bad := range []string{
		`{"files":-1,"folders":0,"bytes":1,"size":120,"links":0,"special":0,"locked":0,"unusable":0}`,
		`{"files":1,"folders":0,"bytes":1,"size":12,"links":0,"special":0,"locked":0,"unusable":0}`,
		`{"files":1,"folders":0,"bytes":1,"size":120,"links":0,"special":0,"locked":1,"unusable":0}`,
		`{"files":1,"folders":0,"bytes":1,"size":120,"links":0,"special":0,"locked":0,"unusable":0,"extra":1}`,
		`{"new_folder":true,"files":1,"folders":0,"replaced":0,"bytes":1,"links":0,"special":0,"unusable":0,"not_placed":0}`,
	} {
		if _, err := answer(bad).CompressFiles(ctx, id, FileCompressInput{Path: "a", To: "a.zip"}, "op"); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

// TestFilesCopyThroughTheBroker: the broker passes copy as a change of the
// tenant's files, on the transfer time limit, the helper's own limit
// inside it; its route takes exactly path, names and to, names up to the
// helper's bounds, and answers the helper's checked counts.
func TestFilesCopyThroughTheBroker(t *testing.T) {
	if !fileWrites(sitefiles.OpCopy) || fileLimit(sitefiles.OpCopy) != fileTransferTimeout {
		t.Fatal("a copy must be a change on the transfer time limit")
	}
	s, f := webStore(t)
	a := createFixture(t, s)
	compressFixture(t, a.Home)
	if err := os.Mkdir(filepath.Join(a.Home, "backup"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	copyBlog := sitefiles.Request{Op: sitefiles.OpCopy, Path: "public_html", To: "backup", Names: []string{"blog"}}
	run := func(req sitefiles.Request) (sitefiles.Answer, error) {
		return s.runFile(ctx, a.ID, "test operator", req, nil, nil)
	}
	suspended, err := s.setState(ctx, a.ID, StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "Unpaid"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run(copyBlog); !errors.Is(err, ErrConflict) {
		t.Fatalf("a copy in a suspended site: %v", err)
	}
	if _, err := s.setState(ctx, a.ID, StateInput{State: "active", ExpectedRevision: suspended.Revision, Reason: "Paid"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if f.fileRuns() != 0 {
		t.Fatal("a refused copy reached the helper")
	}
	for _, bad := range []sitefiles.Request{
		{Op: sitefiles.OpCopy, Path: "public_html", To: "public_html", Names: []string{"blog"}},
		{Op: sitefiles.OpCopy, Path: "public_html", To: "public_html/blog/css", Names: []string{"blog"}},
		{Op: sitefiles.OpCopy, Path: "public_html", To: "backup"},
	} {
		if _, err := run(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	got, err := run(copyBlog)
	if err != nil || got.Copy == nil || got.File != nil {
		t.Fatalf("copy %+v %v", got, err)
	}
	if c := *got.Copy; c != (sitefiles.CopyResult{Files: 2, Folders: 2, Bytes: 19, Links: 1}) {
		t.Fatalf("copy counts %+v", c)
	}
	if b, err := os.ReadFile(filepath.Join(a.Home, "backup", "blog", "index.php")); err != nil || string(b) != "<?php echo 1;" {
		t.Fatalf("the copy %q %v", b, err)
	}
	_, err = run(copyBlog)
	fileError(t, err, sitefiles.ErrExists)

	h := handler(s)
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+a.ID+"/files/copy", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := post(`{"input":{"path":"public_html/blog","names":["index.php","css","passwd"],"to":""},"actor":"op"}`)
	var counts sitefiles.CopyResult
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &counts) != nil || counts != (sitefiles.CopyResult{Files: 2, Folders: 1, Bytes: 19, Links: 1}) {
		t.Fatalf("copy over HTTP %d %s", rec.Code, rec.Body)
	}
	rec = post(`{"input":{"path":"public_html/blog","names":["index.php"],"to":""},"actor":"op"}`)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), `"reason":"exists"`) {
		t.Fatalf("refused copy %d %s", rec.Code, rec.Body)
	}
	var names []string
	for i := range sitefiles.MaxCompressNames {
		names = append(names, strings.Repeat("<", sitefiles.MaxCompressNameBytes/sitefiles.MaxCompressNames-4)+strconv.Itoa(1000+i))
	}
	many, _ := json.Marshal(names)
	rec = post(`{"input":{"path":"public_html","names":` + string(many) + `,"to":"backup"},"actor":"op"}`)
	if len(many) <= MaxRequestBytes || rec.Code != 422 || !strings.Contains(rec.Body.String(), `"reason":"not_found"`) {
		t.Fatalf("a copy of %d bytes of names: %d %s", len(many), rec.Code, rec.Body)
	}
	for _, body := range []string{
		`{"input":{"path":"public_html","names":["blog"],"to":"backup","overwrite":false},"actor":"op"}`,
		`{"input":{"path":"public_html","names":null,"to":"backup"},"actor":"op"}`,
		`{"input":{"path":"public_html","names":[],"to":"backup"},"actor":"op"}`,
		`{"input":{"path":"public_html","to":"backup"},"actor":"op"}`,
		`{"input":{"path":"public_html","names":["blog"],"to":"/tmp"},"actor":"op"}`,
	} {
		if rec := post(body); rec.Code != 400 {
			t.Errorf("%.200s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if len(s.fileRuns) != 0 {
		t.Fatalf("runs left counted: %v", s.fileRuns)
	}
}

// TestFilesCopyWakesTheWatcher: a copy puts folders in place by renaming
// them, so on a live site every copy whose helper ran asks the .htaccess
// watcher for a restart, a refusal too; one refused before the helper ran
// asks for none.
func TestFilesCopyWakesTheWatcher(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	wakes := 0
	s.htaccessWake = func() { wakes++ }
	compressFixture(t, r.Account.Home)
	run := func(req sitefiles.Request) error {
		_, err := s.runFile(context.Background(), r.Account.ID, "test operator", req, nil, nil)
		return err
	}
	copyBlog := sitefiles.Request{Op: sitefiles.OpCopy, Path: "public_html", To: "", Names: []string{"blog"}}
	if err := run(copyBlog); err != nil || wakes != 1 {
		t.Fatalf("a copy: %v, %d wakes", err, wakes)
	}
	fileError(t, run(copyBlog), sitefiles.ErrExists)
	if wakes != 2 {
		t.Fatalf("a refused copy asked for %d wakes in all, want 2", wakes)
	}
	f.files.reply = `{"error":"failed"}` + "\n"
	fileError(t, run(copyBlog), sitefiles.ErrFailed)
	f.files.reply = ""
	if err := run(sitefiles.Request{Op: sitefiles.OpCopy, Path: "public_html", To: "public_html"}); !errors.Is(err, ErrInvalid) || wakes != 3 {
		t.Fatalf("a request refused before the helper ran: %v, %d wakes", err, wakes)
	}
}

// TestFilesCopyClient: the client sends exactly copy's keys, waits on its
// long limit, and passes on only counts that check.
func TestFilesCopyClient(t *testing.T) {
	s, _ := webStore(t)
	a := createFixture(t, s)
	compressFixture(t, a.Home)
	c := brokerClient(t, s)
	ctx := context.Background()
	got, err := c.CopyFiles(ctx, a.ID, FileCopyInput{Path: "public_html", Names: []string{"blog"}, To: ""}, "test operator")
	if err != nil || got != (FileCopy{Files: 2, Folders: 2, Bytes: 19, Links: 1}) {
		t.Fatalf("copy %+v %v", got, err)
	}
	_, err = c.CopyFiles(ctx, a.ID, FileCopyInput{Path: "public_html", Names: []string{"blog"}, To: ""}, "test operator")
	fileError(t, err, sitefiles.ErrExists)

	id := strings.Repeat("a", 32)
	for name, in := range map[string]FileCopyInput{
		"no names":         {Path: "public_html", To: "backup"},
		"the same folder":  {Path: "public_html", Names: []string{"blog"}, To: "public_html"},
		"into itself":      {Path: "public_html", Names: []string{"blog"}, To: "public_html/blog/css"},
		"a path as a name": {Path: "public_html", Names: []string{"blog/css"}, To: "backup"},
		"outside":          {Path: "public_html", Names: []string{"blog"}, To: "../backup"},
		"the locked one":   {Path: "public_html/old", Names: []string{".lsns"}, To: ""},
	} {
		if _, err := c.CopyFiles(ctx, id, in, "operator"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var sent string
	answer := func(body string) *client {
		h := &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(r.Body)
			sent = string(b)
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1, Request: r}, nil
		})}
		// Only the long client answers: a copy may run 15 minutes.
		return &client{configured: true, long: h}
	}
	ok := `{"files":1,"folders":0,"bytes":1,"links":0,"special":0,"unusable":0}`
	if got, err := answer(ok).CopyFiles(ctx, id, FileCopyInput{Path: "a", Names: []string{"b"}, To: "c"}, "op"); err != nil || got.Files != 1 {
		t.Fatalf("a good answer: %+v %v", got, err)
	}
	if sent != `{"input":{"names":["b"],"path":"a","to":"c"},"actor":"op"}` {
		t.Fatalf("sent %s", sent)
	}
	for _, bad := range []string{
		`{"files":-1,"folders":2,"bytes":1,"links":0,"special":0,"unusable":0}`,
		`{"files":0,"folders":0,"bytes":0,"links":0,"special":0,"unusable":0}`,
		`{"files":1,"folders":0,"bytes":1,"links":0,"special":0,"unusable":0,"extra":1}`,
		`{"files":1,"folders":0,"bytes":1,"size":120,"links":0,"special":0,"locked":0,"unusable":0}`,
	} {
		if _, err := answer(bad).CopyFiles(ctx, id, FileCopyInput{Path: "a", Names: []string{"b"}, To: "c"}, "op"); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
