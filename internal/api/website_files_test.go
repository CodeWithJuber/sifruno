package api

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/sitefiles"
	"sifruno/internal/wizard"
)

// filesBroker is the sites broker with the file operations. Each account's
// home is a temporary folder, and each operation runs the real helper code
// (sitefiles.Serve) there, as the broker runs it as the site's user.
// fileErr, when set, is the answer instead; uploaded counts the bytes an
// upload read from the panel's stream.
type filesBroker struct {
	*sitesBroker
	t        *testing.T
	fmu      sync.Mutex
	homes    map[string]string
	calls    []string
	fileErr  error
	uploaded int64
	// gitRun, when set, is what a deploy answers: the network is not here.
	// gitInput is what the last one was asked.
	gitRun   *sitefiles.GitRun
	gitInput hostaccounts.GitDeployInput
	// options are what the panel was made with, to make another like it.
	options Options
}

func (b *filesBroker) home(id string) string {
	b.fmu.Lock()
	defer b.fmu.Unlock()
	if b.homes == nil {
		b.homes = map[string]string{}
	}
	if b.homes[id] == "" {
		b.homes[id] = b.t.TempDir()
	}
	return b.homes[id]
}

func (b *filesBroker) serve(id, actor string, req sitefiles.Request, body io.Reader) (sitefiles.Answer, *bufio.Reader, error) {
	b.fmu.Lock()
	b.calls = append(b.calls, req.Op+" "+req.Path+" actor="+actor)
	failure := b.fileErr
	b.fmu.Unlock()
	if failure != nil {
		return sitefiles.Answer{}, nil, failure
	}
	line, err := sitefiles.EncodeLine(req)
	if err != nil {
		return sitefiles.Answer{}, nil, hostaccounts.ErrInvalid
	}
	in := io.Reader(bytes.NewReader(line))
	if body != nil {
		in = io.MultiReader(in, body)
	}
	home, err := os.OpenFile(b.home(id), os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return sitefiles.Answer{}, nil, hostaccounts.ErrUnavailable
	}
	defer home.Close()
	var out bytes.Buffer
	if sitefiles.Serve(home, in, &out) != nil {
		return sitefiles.Answer{}, nil, hostaccounts.ErrUnavailable
	}
	br := bufio.NewReader(&out)
	answer, err := sitefiles.ReadLine(br, sitefiles.MaxAnswerLine)
	if err != nil {
		return sitefiles.Answer{}, nil, hostaccounts.ErrUnavailable
	}
	a, err := sitefiles.ParseAnswer(req, answer)
	if err != nil {
		return sitefiles.Answer{}, nil, hostaccounts.ErrUnavailable
	}
	if a.Error != "" {
		return sitefiles.Answer{}, nil, &hostaccounts.FileError{Code: a.Error, Detail: a.Detail}
	}
	return a, br, nil
}

func (b *filesBroker) ListFiles(_ context.Context, id, path, actor string) (hostaccounts.FileList, error) {
	a, _, err := b.serve(id, actor, sitefiles.Request{Op: sitefiles.OpList, Path: path}, nil)
	if err != nil {
		return hostaccounts.FileList{}, err
	}
	if a.Entries == nil {
		a.Entries = []hostaccounts.FileEntry{}
	}
	return hostaccounts.FileList{Path: path, Entries: a.Entries, Skipped: a.Skipped, Truncated: a.Truncated}, nil
}
func (b *filesBroker) ReadFile(_ context.Context, id, path, actor string) (hostaccounts.FileText, error) {
	a, rest, err := b.serve(id, actor, sitefiles.Request{Op: sitefiles.OpRead, Path: path}, nil)
	if err != nil {
		return hostaccounts.FileText{}, err
	}
	data, _ := io.ReadAll(rest)
	return hostaccounts.FileText{File: *a.File, Content: string(data)}, nil
}
func (b *filesBroker) WriteFile(_ context.Context, id string, in hostaccounts.FileWriteInput, actor string) (hostaccounts.FileEntry, error) {
	a, _, err := b.serve(id, actor, sitefiles.Request{Op: sitefiles.OpWrite, Path: in.Path, Size: int64(len(in.Content)), ExpectedVersion: in.ExpectedVersion}, strings.NewReader(in.Content))
	if err != nil {
		return hostaccounts.FileEntry{}, err
	}
	return *a.File, nil
}
func (b *filesBroker) UploadFile(_ context.Context, id string, in hostaccounts.FileUploadInput, body io.Reader, actor string) (hostaccounts.FileEntry, error) {
	counted := &countingBody{r: body}
	a, _, err := b.serve(id, actor, sitefiles.Request{Op: sitefiles.OpUpload, Path: in.Path, Size: in.Size, Overwrite: in.Overwrite}, counted)
	b.fmu.Lock()
	b.uploaded += counted.n
	b.fmu.Unlock()
	if err != nil {
		return hostaccounts.FileEntry{}, err
	}
	return *a.File, nil
}
func (b *filesBroker) DownloadFile(_ context.Context, id, path, actor string) (hostaccounts.FileEntry, io.ReadCloser, error) {
	a, rest, err := b.serve(id, actor, sitefiles.Request{Op: sitefiles.OpDownload, Path: path}, nil)
	if err != nil {
		return hostaccounts.FileEntry{}, nil, err
	}
	return *a.File, io.NopCloser(rest), nil
}
func (b *filesBroker) MakeFolder(_ context.Context, id, path, actor string) (hostaccounts.FileEntry, error) {
	return b.entry(id, actor, sitefiles.Request{Op: sitefiles.OpMkdir, Path: path})
}
func (b *filesBroker) RenameFile(_ context.Context, id, from, to, actor string) (hostaccounts.FileEntry, error) {
	return b.entry(id, actor, sitefiles.Request{Op: sitefiles.OpRename, Path: from, To: to})
}
func (b *filesBroker) DeleteFile(_ context.Context, id, path, actor string) (hostaccounts.FileEntry, error) {
	return b.entry(id, actor, sitefiles.Request{Op: sitefiles.OpDelete, Path: path})
}
func (b *filesBroker) SetFileMode(_ context.Context, id, path, mode, actor string) (hostaccounts.FileEntry, error) {
	return b.entry(id, actor, sitefiles.Request{Op: sitefiles.OpMode, Path: path, Mode: mode})
}
func (b *filesBroker) ExtractArchive(_ context.Context, id string, in hostaccounts.FileExtractInput, actor string) (hostaccounts.FileExtract, error) {
	a, _, err := b.serve(id, actor, sitefiles.Request{Op: sitefiles.OpExtract, Path: in.Path, To: in.To, Overwrite: in.Overwrite}, nil)
	if err != nil {
		return hostaccounts.FileExtract{}, err
	}
	return *a.Extract, nil
}
func (b *filesBroker) CompressFiles(_ context.Context, id string, in hostaccounts.FileCompressInput, actor string) (hostaccounts.FileCompress, error) {
	a, _, err := b.serve(id, actor, sitefiles.Request{Op: sitefiles.OpCompress, Path: in.Path, To: in.To, Names: in.Names}, nil)
	if err != nil {
		return hostaccounts.FileCompress{}, err
	}
	return *a.Compress, nil
}
func (b *filesBroker) CopyFiles(_ context.Context, id string, in hostaccounts.FileCopyInput, actor string) (hostaccounts.FileCopy, error) {
	a, _, err := b.serve(id, actor, sitefiles.Request{Op: sitefiles.OpCopy, Path: in.Path, To: in.To, Names: in.Names}, nil)
	if err != nil {
		return hostaccounts.FileCopy{}, err
	}
	return *a.Copy, nil
}
func (b *filesBroker) git(id, actor string, req sitefiles.Request) (hostaccounts.GitStatus, error) {
	a, _, err := b.serve(id, actor, req, nil)
	if err != nil {
		return hostaccounts.GitStatus{}, err
	}
	return *a.Git, nil
}
func (b *filesBroker) GitStatus(_ context.Context, id, actor string) (hostaccounts.GitStatus, error) {
	return b.git(id, actor, sitefiles.Request{Op: sitefiles.OpGitStatus})
}
func (b *filesBroker) ConnectGit(_ context.Context, id string, in hostaccounts.GitSource, actor string) (hostaccounts.GitStatus, error) {
	return b.git(id, actor, sitefiles.Request{Op: sitefiles.OpGitConnect, Git: &in})
}
func (b *filesBroker) DeployGit(_ context.Context, id string, in hostaccounts.GitDeployInput, actor string) (hostaccounts.GitStatus, error) {
	b.gitInput = in
	if b.gitRun == nil || b.fileErr != nil {
		return b.git(id, actor, sitefiles.Request{Op: sitefiles.OpGitDeploy, Replace: in.Replace, Unless: in.Unless})
	}
	s, err := b.git(id, actor, sitefiles.Request{Op: sitefiles.OpGitStatus})
	if err != nil {
		return s, err
	}
	s.Run = b.gitRun
	if s.Run.Placed {
		s.Last = &sitefiles.GitDeploy{Commit: strings.Repeat("a", 40), Subject: "First", Author: "A Person", Committed: "2026-12-26T10:00:00Z", Deployed: "2026-12-26T10:01:00Z", Files: 2, URL: s.Source.URL, Branch: s.Source.Branch, Into: s.Source.Into}
	}
	return s, nil
}
func (b *filesBroker) DisconnectGit(_ context.Context, id, actor string) (hostaccounts.GitStatus, error) {
	return b.git(id, actor, sitefiles.Request{Op: sitefiles.OpGitDisconnect})
}
func (b *filesBroker) entry(id, actor string, req sitefiles.Request) (hostaccounts.FileEntry, error) {
	a, _, err := b.serve(id, actor, req, nil)
	if err != nil {
		return hostaccounts.FileEntry{}, err
	}
	return *a.File, nil
}

type countingBody struct {
	r io.Reader
	n int64
}

func (c *countingBody) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// filesFixture is a panel with one website, example.com, whose home is a
// temporary folder.
func filesFixture(t *testing.T) (siteFixture, *filesBroker, Website) {
	t.Helper()
	f := websiteFixture(t)
	store, err := wizard.OpenStore(filepath.Join(realTempDir(t), "wizard"))
	if err != nil {
		t.Fatal(err)
	}
	broker := &filesBroker{sitesBroker: &sitesBroker{}, t: t}
	runner := wizard.New(broker.sitesBroker, wizardDatabaseSpy{}, store, nil)
	t.Cleanup(runner.Wait)
	broker.options = Options{Operator: f.manager, Accounts: broker, Wizard: runner, AllowedOrigins: []string{"http://127.0.0.1:8080"}}
	f.handler = New(broker.options)
	job := makeSite(t, runner, "example.com", "8.3")
	broker.mu.Lock()
	account := broker.accounts[0]
	broker.mu.Unlock()
	return f, broker, website(account, job, nil)
}

func filesURL(site Website, rest string) string {
	return "/api/v1/websites/sites/" + site.AccountID + "/files" + rest
}

// rawRequest sends body as it is, with its own content type and length.
func rawRequest(h http.Handler, method, path, contentType string, body io.Reader, length int64, cookie *http.Cookie, csrf, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, body)
	r.RemoteAddr = "127.0.0.1:14000"
	r.ContentLength = length
	if token == "" {
		r.Header.Set("Origin", "http://127.0.0.1:8080")
	} else {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func decodeFile(t *testing.T, w *httptest.ResponseRecorder) WebsiteFile {
	t.Helper()
	var e WebsiteFile
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &e) != nil || e.Name == "" {
		t.Fatalf("file answer %d: %s", w.Code, w.Body.String())
	}
	return e
}

func TestWebsiteFilesWorkOnTheHome(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	get := func(rest string) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "GET", filesURL(site, rest), nil, cookie, "")
	}
	post := func(action string, body any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", filesURL(site, "/"+action), body, cookie, csrf)
	}
	var folder WebsiteFolder
	if w := get(""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &folder) != nil || folder.Path != "" || folder.Entries == nil || len(folder.Entries) != 0 {
		t.Fatalf("empty home: %d %s", w.Code, w.Body.String())
	}
	if e := decodeFile(t, post("folder", map[string]string{"path": "public_html"})); e.Type != "folder" {
		t.Fatalf("folder %+v", e)
	}
	page := "<?php echo 'héllo';\n"
	saved := decodeFile(t, post("save", map[string]string{"path": "public_html/index.php", "content": page, "expected_version": ""}))
	if saved.Size != int64(len(page)) || saved.Mode != "0644" || len(saved.Version) != 16 {
		t.Fatalf("saved %+v", saved)
	}
	var text WebsiteFileText
	if w := get("/content?path=public_html%2Findex.php"); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &text) != nil || text.Content != page || text.File.Version != saved.Version {
		t.Fatalf("read %d %s", w.Code, w.Body.String())
	}
	again := decodeFile(t, post("save", map[string]string{"path": "public_html/index.php", "content": "<?php echo 2;", "expected_version": saved.Version}))
	if w := post("save", map[string]string{"path": "public_html/index.php", "content": "lost", "expected_version": saved.Version}); w.Code != 409 || problemDetail(t, w) != filesChanged {
		t.Fatalf("stale save %d %s", w.Code, w.Body.String())
	}
	if b, _ := os.ReadFile(filepath.Join(broker.home(site.AccountID), "public_html", "index.php")); string(b) != "<?php echo 2;" {
		t.Fatalf("on disk %q", b)
	}
	_ = again

	// Upload streams the request's own bytes; download streams them back.
	data := bytes.Repeat([]byte("zip\x00\xff"), 200_000)
	upload := func(path, overwrite string, body []byte) *httptest.ResponseRecorder {
		return rawRequest(f.handler, "POST", filesURL(site, "/upload?path="+path+"&overwrite="+overwrite), "application/octet-stream", bytes.NewReader(body), int64(len(body)), cookie, csrf, "")
	}
	if e := decodeFile(t, upload("public_html%2Fs%C3%A9t%C3%A9.zip", "false", data)); e.Size != int64(len(data)) || e.Name != "sété.zip" {
		t.Fatalf("upload %+v", e)
	}
	if broker.uploaded != int64(len(data)) {
		t.Fatalf("the broker read %d of %d bytes", broker.uploaded, len(data))
	}
	if w := upload("public_html%2Fs%C3%A9t%C3%A9.zip", "false", []byte("x")); w.Code != 409 || !strings.Contains(problemDetail(t, w), "already there") {
		t.Fatalf("upload over a file %d %s", w.Code, w.Body.String())
	}
	if w := upload("public_html%2Fs%C3%A9t%C3%A9.zip", "true", data); w.Code != 200 {
		t.Fatalf("overwrite %d %s", w.Code, w.Body.String())
	}
	w := get("/download?path=public_html%2Fs%C3%A9t%C3%A9.zip")
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) || w.Header().Get("Content-Length") != strconv.Itoa(len(data)) ||
		w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("Content-Disposition") != `attachment; filename*=utf-8''s%C3%A9t%C3%A9.zip` {
		t.Fatalf("download %d %v (%d bytes)", w.Code, w.Header(), w.Body.Len())
	}

	// A tenant's link to /etc/shadow is listed as a link and never read.
	os.Symlink("/etc/shadow", filepath.Join(broker.home(site.AccountID), "public_html", "shadow"))
	if w := get("/content?path=public_html%2Fshadow"); w.Code != 422 || !strings.Contains(problemDetail(t, w), "never follows links") || problemTechnical(t, w) != "account service: file operation failed: is_link" {
		t.Fatalf("link read %d %s", w.Code, w.Body.String())
	}
	if w := get("/download?path=public_html%2Fshadow"); w.Code != 422 || w.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("link download %d %s", w.Code, w.Body.String())
	}
	folder = WebsiteFolder{}
	if w := get("?path=public_html"); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &folder) != nil || len(folder.Entries) != 3 {
		t.Fatalf("list %d %s", w.Code, w.Body.String())
	}
	for _, e := range folder.Entries {
		if e.Name == "shadow" && (e.Type != "link" || e.Size != 0) {
			t.Fatalf("link listed as %+v", e)
		}
	}

	// Rename, mode and delete; the site's own folder is kept.
	if e := decodeFile(t, post("rename", map[string]string{"path": "public_html/sété.zip", "to": "backup.zip"})); e.Name != "backup.zip" {
		t.Fatalf("rename %+v", e)
	}
	if e := decodeFile(t, post("mode", map[string]string{"path": "public_html/index.php", "mode": "0600"})); e.Mode != "0600" {
		t.Fatalf("mode %+v", e)
	}
	for action, body := range map[string]map[string]string{
		"delete": {"path": "public_html"},
		"rename": {"path": "public_html", "to": "old_html"},
		"mode":   {"path": "public_html", "mode": "0700"},
	} {
		if w := post(action, body); w.Code != 409 || problemDetail(t, w) != filesSiteFolder {
			t.Fatalf("%s of public_html: %d %s", action, w.Code, w.Body.String())
		}
	}
	if e := decodeFile(t, post("delete", map[string]string{"path": "backup.zip"})); e.Type != "file" {
		t.Fatalf("delete %+v", e)
	}
	broker.fmu.Lock()
	defer broker.fmu.Unlock()
	if !strings.HasSuffix(broker.calls[0], "actor=local-operator") {
		t.Fatalf("calls %q", broker.calls)
	}
}

// OpenLiteSpeed makes .lsns/tmp in every site's home for the PHP's /tmp.
// The file manager lists it as locked, and refuses to change it or anything
// in it, or to move anything into it, before the broker is asked.
func TestWebsiteFilesLockOpenLiteSpeedsFolder(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	get := func(rest string) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "GET", filesURL(site, rest), nil, cookie, "")
	}
	post := func(action string, body any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", filesURL(site, "/"+action), body, cookie, csrf)
	}
	home := broker.home(site.AccountID)
	for _, dir := range []string{".lsns/tmp", "public_html", ".lsnsish"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "public_html", "index.php"), []byte("<?php"), 0o644); err != nil {
		t.Fatal(err)
	}
	var folder WebsiteFolder
	if w := get(""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &folder) != nil || folder.Locked != "" || len(folder.Entries) != 3 {
		t.Fatalf("home: %d %s", w.Code, w.Body.String())
	}
	locked := map[string]string{}
	for _, e := range folder.Entries {
		locked[e.Name] = e.Locked
	}
	if !strings.HasPrefix(locked[".lsns"], "OpenLiteSpeed's working folder") || !strings.HasPrefix(locked["public_html"], "The folder the website serves") || locked[".lsnsish"] != "" {
		t.Fatalf("locked notes %q", locked)
	}
	folder = WebsiteFolder{}
	if w := get("?path=.lsns"); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &folder) != nil || folder.Locked == "" || len(folder.Entries) != 1 || folder.Entries[0].Locked == "" {
		t.Fatalf(".lsns: %d %s", w.Code, w.Body.String())
	}
	folder = WebsiteFolder{}
	if w := get("?path=public_html"); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &folder) != nil || folder.Locked != "" || folder.Entries[0].Locked != "" {
		t.Fatalf("public_html: %d %s", w.Code, w.Body.String())
	}

	before := len(broker.calls)
	for name, w := range map[string]*httptest.ResponseRecorder{
		"delete .lsns":            post("delete", map[string]string{"path": ".lsns"}),
		"delete .lsns/tmp":        post("delete", map[string]string{"path": ".lsns/tmp"}),
		"rename .lsns":            post("rename", map[string]string{"path": ".lsns", "to": "old-lsns"}),
		"move .lsns/tmp out":      post("rename", map[string]string{"path": ".lsns/tmp", "to": "tmp"}),
		"move a file into .lsns":  post("rename", map[string]string{"path": "public_html/index.php", "to": ".lsns/index.php"}),
		"rename a folder to it":   post("rename", map[string]string{"path": ".lsnsish", "to": ".lsns"}),
		"permissions of .lsns":    post("mode", map[string]string{"path": ".lsns", "mode": "0700"}),
		"new folder in .lsns":     post("folder", map[string]string{"path": ".lsns/new"}),
		"new file in .lsns":       post("save", map[string]string{"path": ".lsns/tmp/x.php", "content": "<?php", "expected_version": ""}),
		"upload into .lsns":       rawRequest(f.handler, "POST", filesURL(site, "/upload?path=.lsns%2Ftmp%2Fx.zip&overwrite=false"), "application/octet-stream", bytes.NewReader([]byte("x")), 1, cookie, csrf, ""),
		"delete the site folder":  post("delete", map[string]string{"path": "public_html"}),
		"rename the site folder":  post("rename", map[string]string{"path": "public_html", "to": "old_html"}),
		"permissions of the site": post("mode", map[string]string{"path": "public_html", "mode": "0700"}),
	} {
		want := filesLsns
		if strings.Contains(name, "site") {
			want = filesSiteFolder
		}
		if w.Code != 409 || problemDetail(t, w) != want {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	broker.fmu.Lock()
	calls := len(broker.calls)
	broker.fmu.Unlock()
	if calls != before {
		t.Fatalf("a refused change reached the broker: %d calls", calls-before)
	}
	if _, err := os.Stat(filepath.Join(home, ".lsns", "tmp")); err != nil {
		t.Fatal(err)
	}
	// What is inside the site folder, and a name that only starts the same,
	// still change.
	if e := decodeFile(t, post("rename", map[string]string{"path": ".lsnsish", "to": "lsns-notes"})); e.Name != "lsns-notes" {
		t.Fatalf("rename %+v", e)
	}
	if e := decodeFile(t, post("mode", map[string]string{"path": "public_html/index.php", "mode": "0600"})); e.Mode != "0600" {
		t.Fatalf("mode %+v", e)
	}
}

func TestWebsiteFilesRefuseBadRequests(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	post := func(action string, body any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", filesURL(site, "/"+action), body, cookie, csrf)
	}
	before := len(broker.calls)
	for name, tc := range map[string]struct {
		w      *httptest.ResponseRecorder
		status int
	}{
		"absolute path":       {websiteRequest(f.handler, "GET", filesURL(site, "?path=%2Fetc"), nil, cookie, ""), 422},
		"traversal":           {websiteRequest(f.handler, "GET", filesURL(site, "/content?path=public_html%2F..%2F..%2Fetc%2Fpasswd"), nil, cookie, ""), 422},
		"NUL":                 {post("folder", map[string]string{"path": "a\x00b"}), 422},
		"long name":           {post("folder", map[string]string{"path": strings.Repeat("n", 256)}), 422},
		"control character":   {post("folder", map[string]string{"path": "a\nb"}), 422},
		"empty path":          {post("delete", map[string]string{"path": ""}), 422},
		"unknown key":         {post("delete", map[string]string{"path": "a", "recursive": "yes"}), 422},
		"number as path":      {post("delete", map[string]any{"path": 1}), 422},
		"setuid mode":         {post("mode", map[string]string{"path": "a", "mode": "4755"}), 422},
		"rename into itself":  {post("rename", map[string]string{"path": "a", "to": "a/b"}), 422},
		"bad version":         {post("save", map[string]string{"path": "a", "content": "x", "expected_version": "yesterday"}), 422},
		"binary text":         {post("save", map[string]string{"path": "a", "content": "a\x00b", "expected_version": ""}), 422},
		"text over 1 MiB":     {post("save", map[string]string{"path": "a", "content": strings.Repeat("a", sitefiles.MaxTextBytes+1), "expected_version": ""}), 413},
		"body over 6 MiB":     {post("save", `{"path":"a","content":"`+strings.Repeat("a", maxSaveBody)+`","expected_version":""}`), 413},
		"download extra key":  {websiteRequest(f.handler, "GET", filesURL(site, "/download?path=a&as=b"), nil, cookie, ""), 422},
		"upload as a form":    {rawRequest(f.handler, "POST", filesURL(site, "/upload?path=a&overwrite=false"), "multipart/form-data; boundary=x", strings.NewReader("--x--"), 5, cookie, csrf, ""), 415},
		"upload over 64 MiB":  {rawRequest(f.handler, "POST", filesURL(site, "/upload?path=a&overwrite=false"), "application/octet-stream", strings.NewReader("x"), sitefiles.MaxUploadBytes+1, cookie, csrf, ""), 413},
		"upload no overwrite": {rawRequest(f.handler, "POST", filesURL(site, "/upload?path=a"), "application/octet-stream", strings.NewReader("x"), 1, cookie, csrf, ""), 422},
		"upload bad path":     {rawRequest(f.handler, "POST", filesURL(site, "/upload?path=..%2Fx&overwrite=false"), "application/octet-stream", strings.NewReader("x"), 1, cookie, csrf, ""), 422},
		"unknown site":        {websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+strings.Repeat("e", 32)+"/files", nil, cookie, ""), 404},
	} {
		if tc.w.Code != tc.status {
			t.Errorf("%s: %d, want %d: %s", name, tc.w.Code, tc.status, tc.w.Body.String())
		}
	}
	if len(broker.calls) != before {
		t.Fatalf("a refused request reached the account service: %q", broker.calls[before:])
	}
	// An upload whose body is shorter than its Content-Length makes nothing.
	short := rawRequest(f.handler, "POST", filesURL(site, "/upload?path=short.bin&overwrite=false"), "application/octet-stream", strings.NewReader("abc"), 10, cookie, csrf, "")
	if short.Code == 200 {
		t.Fatal("a short upload must fail")
	}
	if _, err := os.Stat(filepath.Join(broker.home(site.AccountID), "short.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a short upload left a file")
	}
}

func TestWebsiteFilesAdmission(t *testing.T) {
	f, broker, site := filesFixture(t)
	if w := websiteRequest(f.handler, "GET", filesURL(site, ""), nil, nil, ""); w.Code != 401 {
		t.Fatalf("unauthenticated list: %d", w.Code)
	}
	cookie, csrf := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "POST", filesURL(site, "/folder"), map[string]string{"path": "x"}, cookie, ""); w.Code != 403 {
		t.Fatalf("change without CSRF: %d", w.Code)
	}
	if w := rawRequest(f.handler, "POST", filesURL(site, "/upload?path=x&overwrite=false"), "application/octet-stream", strings.NewReader("x"), 1, cookie, "", ""); w.Code != 403 {
		t.Fatalf("upload without CSRF: %d", w.Code)
	}
	for _, method := range []string{"PUT", "DELETE", "PATCH"} {
		if w := websiteRequest(f.handler, method, filesURL(site, "/delete"), map[string]string{"path": "x"}, cookie, csrf); w.Code != 405 {
			t.Fatalf("%s: %d", method, w.Code)
		}
	}

	// An API token reads and downloads, and changes nothing.
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "Billing", "expires_in_days": 30}, cookie, csrf)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil {
		t.Fatalf("token: %d %s", w.Code, w.Body.String())
	}
	os.WriteFile(filepath.Join(broker.home(site.AccountID), "a.txt"), []byte("hello"), 0o644)
	for _, rest := range []string{"", "/content?path=a.txt", "/download?path=a.txt"} {
		if w := rawRequest(f.handler, "GET", filesURL(site, rest), "", nil, 0, nil, "", created.Token); w.Code != 200 {
			t.Fatalf("token GET %s: %d %s", rest, w.Code, w.Body.String())
		}
	}
	calls := len(broker.calls)
	for _, action := range tokenRefusedSiteFiles {
		body := `{"path":"b.txt"}`
		w := rawRequest(f.handler, "POST", filesURL(site, "/"+action), "application/json", strings.NewReader(body), int64(len(body)), nil, "", created.Token)
		if w.Code != 403 || problemError(t, w) != "token_not_allowed" {
			t.Fatalf("token POST %s: %d %s", action, w.Code, w.Body.String())
		}
	}
	if w := rawRequest(f.handler, "POST", filesURL(site, "/upload?path=b.txt&overwrite=false"), "application/octet-stream", strings.NewReader("x"), 1, nil, "", created.Token); w.Code != 403 {
		t.Fatalf("token upload: %d", w.Code)
	}
	if len(broker.calls) != calls {
		t.Fatal("a token's change reached the account service")
	}
}

func TestWebsiteFilesExplainTheAccountService(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	mkdir := func() *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", filesURL(site, "/folder"), map[string]string{"path": "new"}, cookie, csrf)
	}
	list := func() *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "GET", filesURL(site, ""), nil, cookie, "")
	}
	for err, want := range map[error]struct {
		status int
		detail string
		w      func() *httptest.ResponseRecorder
	}{
		hostaccounts.ErrConflict:                 {409, filesBusy, mkdir},
		hostaccounts.ErrRecovery:                 {503, filesNeedsCheck, mkdir},
		hostaccounts.ErrUnavailable:              {503, filesNotAnswered, mkdir},
		&hostaccounts.FileError{Code: "quota"}:   {507, fileErrorText[sitefiles.ErrQuota].detail, mkdir},
		&hostaccounts.FileError{Code: "locked"}:  {409, filesLsns, mkdir},
		&hostaccounts.FileError{Code: "newcode"}: {503, fileErrorText[sitefiles.ErrFailed].detail, mkdir},
		errors.Join(hostaccounts.ErrUnavailable): {503, filesReadFailed, list},
	} {
		broker.fmu.Lock()
		broker.fileErr = err
		broker.fmu.Unlock()
		w := want.w()
		if w.Code != want.status || problemDetail(t, w) != want.detail || !strings.HasPrefix(problemTechnical(t, w), "account service: ") {
			t.Fatalf("%v: %d %s", err, w.Code, w.Body.String())
		}
	}
	broker.fmu.Lock()
	broker.fileErr = nil
	broker.fmu.Unlock()

	// Suspended: the files can be looked at, not changed.
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "suspended" })
	if w := list(); w.Code != 200 {
		t.Fatalf("suspended list: %d", w.Code)
	}
	calls := len(broker.calls)
	if w := mkdir(); w.Code != 409 || problemDetail(t, w) != filesSuspended {
		t.Fatalf("suspended change: %d %s", w.Code, w.Body.String())
	}
	if w := rawRequest(f.handler, "POST", filesURL(site, "/upload?path=x&overwrite=false"), "application/octet-stream", strings.NewReader("x"), 1, cookie, csrf, ""); w.Code != 409 {
		t.Fatalf("suspended upload: %d", w.Code)
	}
	if len(broker.calls) != calls {
		t.Fatal("a change to a suspended site reached the account service")
	}
}

// What the website's customer can put back in Files after the hosting
// account changed public_html (site_folder_changed): a public_html that was
// only renamed or moved goes back under its name, the same folder, so the
// web server serves it again. Files cannot re-permission public_html or the
// home, cannot replace public_html, and cannot make the website use the
// folder as it is now: that is the admin's folder action.
func TestWebsiteFilesPutARenamedSiteFolderBack(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	customer, customerCSRF := customerSession(t, f, cookie, csrf, "bakery", loopback(f), site.AccountID)
	post := func(action string, body any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", filesURL(site, "/"+action), body, customer, customerCSRF)
	}
	home := broker.home(site.AccountID)
	if err := os.MkdirAll(filepath.Join(home, "old_html"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "old_html", "index.php"), []byte("<?php"), 0o644); err != nil {
		t.Fatal(err)
	}
	inode := func(name string) uint64 {
		t.Helper()
		var st syscall.Stat_t
		if err := syscall.Lstat(filepath.Join(home, name), &st); err != nil {
			t.Fatal(err)
		}
		return st.Ino
	}
	renamed := inode("old_html")
	if e := decodeFile(t, post("rename", map[string]string{"path": "old_html", "to": "public_html"})); e.Name != "public_html" || e.Type != "folder" {
		t.Fatalf("renamed back %+v", e)
	}
	if inode("public_html") != renamed {
		t.Fatal("public_html is not the folder that was renamed")
	}
	// Another folder does not take its name while it is there.
	if err := os.Mkdir(filepath.Join(home, "new_html"), 0o750); err != nil {
		t.Fatal(err)
	}
	if w := post("rename", map[string]string{"path": "new_html", "to": "public_html"}); w.Code != 409 || !strings.Contains(problemDetail(t, w), "already there") || inode("public_html") != renamed {
		t.Fatalf("rename onto public_html: %d %s", w.Code, w.Body.String())
	}
	// public_html itself, and the home, do not change in Files.
	for name, w := range map[string]*httptest.ResponseRecorder{
		"delete public_html":         post("delete", map[string]string{"path": "public_html"}),
		"rename public_html":         post("rename", map[string]string{"path": "public_html", "to": "old_html"}),
		"permissions of public_html": post("mode", map[string]string{"path": "public_html", "mode": "0750"}),
	} {
		if w.Code != 409 || problemDetail(t, w) != filesSiteFolder {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if w := post("mode", map[string]string{"path": "", "mode": "0750"}); w.Code != 422 || problemDetail(t, w) != filesBadPath {
		t.Errorf("permissions of the home: %d %s", w.Code, w.Body.String())
	}
	// Using public_html as it is now is the admin's.
	if w := websiteRequest(f.handler, "POST", sitePath(site, "folder"), map[string]any{"expected_revision": site.Revision}, customer, customerCSRF); w.Code != 403 {
		t.Errorf("folder action by the customer: %d %s", w.Code, w.Body.String())
	}
}

// archive is a zip of name: body pairs, in order; a name that ends in
// "->" plus a target is a symbolic link.
func archive(t *testing.T, entries ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i+1 < len(entries); i += 2 {
		h := &zip.FileHeader{Name: entries[i], Method: zip.Deflate}
		body := entries[i+1]
		if name, target, ok := strings.Cut(entries[i], " -> "); ok {
			h.Name, body = name, target
			h.SetMode(fs.ModeSymlink | 0o777)
		}
		w, err := z.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func decodeExtracted(t *testing.T, w *httptest.ResponseRecorder) WebsiteFileExtracted {
	t.Helper()
	var x WebsiteFileExtracted
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &x) != nil {
		t.Fatalf("extract answer %d: %s", w.Code, w.Body.String())
	}
	return x
}

// An extract unpacks an archive the owner uploaded, as the site's user,
// and answers what it wrote and what it skipped. Each refusal says what
// happened, why and what to do, with the helper's code under the
// technical details.
func TestWebsiteFilesExtractArchives(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	post := func(body any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", filesURL(site, "/extract"), body, cookie, csrf)
	}
	home := broker.home(site.AccountID)
	os.MkdirAll(filepath.Join(home, "public_html"), 0o755)
	os.WriteFile(filepath.Join(home, "public_html", "shop.zip"), archive(t, "index.php", "<?php echo 1;", "css/site.css", "body{}", "evil -> /etc/passwd", ""), 0o644)
	x := decodeExtracted(t, post(map[string]any{"path": "public_html/shop.zip", "to": "public_html/shop", "overwrite": false}))
	if x != (WebsiteFileExtracted{Path: "public_html/shop", NewFolder: true, Files: 2, Folders: 1, Bytes: 19, Links: 1}) {
		t.Fatalf("extract %+v", x)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "public_html", "shop", "css", "site.css")); string(b) != "body{}" {
		t.Fatalf("site.css %q", b)
	}
	if _, err := os.Lstat(filepath.Join(home, "public_html", "shop", "evil")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the archive's link was made")
	}
	w := post(map[string]any{"path": "public_html/shop.zip", "to": "public_html/shop", "overwrite": false})
	if w.Code != 409 || problemDetail(t, w) != extractErrorText[sitefiles.ErrExists].detail || problemTechnical(t, w) != "account service: file operation failed: exists" {
		t.Fatalf("extract over files %d %s", w.Code, w.Body.String())
	}
	if x := decodeExtracted(t, post(map[string]any{"path": "public_html/shop.zip", "to": "public_html/shop", "overwrite": true})); x.Replaced != 2 || x.NewFolder {
		t.Fatalf("extract with overwrite %+v", x)
	}
	// Into the folder the archive is in, and into the home.
	os.WriteFile(filepath.Join(home, "public_html", "more.zip"), archive(t, "more.txt", "more"), 0o644)
	if x := decodeExtracted(t, post(map[string]any{"path": "public_html/more.zip", "to": "public_html", "overwrite": false})); x.Files != 1 || x.NewFolder || x.Path != "public_html" {
		t.Fatalf("extract beside %+v", x)
	}
	if x := decodeExtracted(t, post(map[string]any{"path": "public_html/more.zip", "to": "", "overwrite": false})); x.Files != 1 || x.Path != "" {
		t.Fatalf("extract into the home %+v", x)
	}

	// The helper's refusals, explained for an extract.
	os.WriteFile(filepath.Join(home, "slip.zip"), archive(t, "ok.txt", "ok", "../../evil.php", "evil"), 0o644)
	os.WriteFile(filepath.Join(home, "noise.zip"), []byte("not a zip"), 0o644)
	os.Symlink(t.TempDir(), filepath.Join(home, "elsewhere"))
	for name, tc := range map[string]struct {
		body   map[string]any
		status int
		code   string
	}{
		"zip slip":     {map[string]any{"path": "slip.zip", "to": "slip", "overwrite": false}, 422, sitefiles.ErrUnsafe},
		"damaged":      {map[string]any{"path": "noise.zip", "to": "noise", "overwrite": false}, 422, sitefiles.ErrNotArchive},
		"through link": {map[string]any{"path": "slip.zip", "to": "elsewhere/slip", "overwrite": false}, 422, sitefiles.ErrIsLink},
		"missing":      {map[string]any{"path": "gone.zip", "to": "gone", "overwrite": false}, 404, sitefiles.ErrNotFound},
	} {
		w := post(tc.body)
		if w.Code != tc.status || problemDetail(t, w) != extractErrorText[tc.code].detail || problemTechnical(t, w) != "account service: file operation failed: "+tc.code {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	for code, text := range extractErrorText {
		if text.detail == "" || !strings.Contains(text.detail, ".") || !sitefiles.ErrorCode(code) {
			t.Errorf("%s: %+v", code, text)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "slip")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused extract left its folder")
	}

	// Refused by the panel before the account service is asked.
	before := len(broker.calls)
	for name, tc := range map[string]struct {
		body   any
		status int
	}{
		"not an archive":     {map[string]any{"path": "public_html/index.php", "to": "x", "overwrite": false}, 422},
		"into itself":        {map[string]any{"path": "shop.zip", "to": "shop.zip/x", "overwrite": false}, 422},
		"onto itself":        {map[string]any{"path": "shop.zip", "to": "shop.zip", "overwrite": false}, 422},
		"outside":            {map[string]any{"path": "shop.zip", "to": "../x", "overwrite": false}, 422},
		"empty archive path": {map[string]any{"path": "", "to": "x", "overwrite": false}, 422},
		"into .lsns":         {map[string]any{"path": "shop.zip", "to": ".lsns/tmp", "overwrite": false}, 409},
		"overwrite a word":   {map[string]any{"path": "shop.zip", "to": "x", "overwrite": "yes"}, 422},
		"unknown key":        {map[string]any{"path": "shop.zip", "to": "x", "overwrite": false, "mode": "0777"}, 422},
	} {
		if w := post(tc.body); w.Code != tc.status {
			t.Errorf("%s: %d, want %d: %s", name, w.Code, tc.status, w.Body.String())
		}
	}
	if len(broker.calls) != before {
		t.Fatalf("a refused extract reached the account service: %q", broker.calls[before:])
	}

	// A suspended website's files are not changed.
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "suspended" })
	if w := post(map[string]any{"path": "public_html/more.zip", "to": "public_html/new", "overwrite": false}); w.Code != 409 || problemDetail(t, w) != filesSuspended {
		t.Fatalf("suspended extract %d %s", w.Code, w.Body.String())
	}
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "active" })
	broker.fmu.Lock()
	defer broker.fmu.Unlock()
	if broker.calls[0] != "extract public_html/shop.zip actor=local-operator" || broker.calls[4] != "extract public_html/more.zip actor=local-operator" {
		t.Fatalf("calls %q", broker.calls)
	}
}

// A customer extracts on its own website, through the same route and
// checks as an admin; a website that is not its own is refused like one
// that does not exist.
func TestWebsiteFilesExtractForACustomer(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	home := broker.home(site.AccountID)
	os.MkdirAll(filepath.Join(home, "public_html"), 0o755)
	os.WriteFile(filepath.Join(home, "public_html", "shop.zip"), archive(t, "index.php", "<?php echo 1;"), 0o644)
	customer, customerCSRF := customerSession(t, f, cookie, csrf, "alice", loopback(f), site.AccountID)
	w := websiteRequest(f.handler, "POST", filesURL(site, "/extract"), map[string]any{"path": "public_html/shop.zip", "to": "public_html/shop", "overwrite": false}, customer, customerCSRF)
	if x := decodeExtracted(t, w); x.Files != 1 || !x.NewFolder {
		t.Fatalf("customer extract %+v", x)
	}
	w = websiteRequest(f.handler, "POST", filesURL(site, "/extract"), map[string]any{"path": "public_html/shop.zip", "to": "public_html/shop", "overwrite": false}, customer, customerCSRF)
	if w.Code != 409 || problemDetail(t, w) != extractErrorText[sitefiles.ErrExists].detail {
		t.Fatalf("customer extract over files %d %s", w.Code, w.Body.String())
	}
	w = websiteRequest(f.handler, "POST", "/api/v1/websites/sites/"+strings.Repeat("d", 32)+"/files/extract", map[string]any{"path": "a.zip", "to": "a", "overwrite": false}, customer, customerCSRF)
	if w.Code != 404 || problem(w) != "website_not_found" {
		t.Fatalf("customer extract elsewhere %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", filesURL(site, "/extract"), map[string]any{"path": "public_html/shop.zip", "to": "x", "overwrite": false}, customer, ""); w.Code != 403 {
		t.Fatalf("customer extract without CSRF: %d", w.Code)
	}
}

// TestWebsiteFilesExtractKeepsOutOfTheLockedFolder: upload, save, new
// folder and rename refuse a path in .lsns; so does an extract, whether
// the folder to extract into is there or an entry of the archive would
// land there through the home. Nothing is written, .lsns is not made, and
// what PHP keeps there stays. The rule is the helper's own
// (sitefiles.Locked), so the panel and the helper agree on it.
func TestWebsiteFilesExtractKeepsOutOfTheLockedFolder(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	home := broker.home(site.AccountID)
	os.MkdirAll(filepath.Join(home, "public_html"), 0o755)
	os.WriteFile(filepath.Join(home, "public_html", "pack.zip"), archive(t, "index.php", "<?php echo 1;", ".lsns/tmp/x.php", "<?php echo 2;"), 0o644)
	customer, customerCSRF := customerSession(t, f, cookie, csrf, "alice", loopback(f), site.AccountID)
	refused := func(name string, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != 409 || problemDetail(t, w) != extractErrorText[sitefiles.ErrLocked].detail || problemTechnical(t, w) != "account service: file operation failed: locked" {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	nothing := func(name string) {
		t.Helper()
		if entries, _ := os.ReadDir(home); len(entries) != 1 || entries[0].Name() != "public_html" {
			t.Fatalf("%s: the home holds %v", name, entries)
		}
		if entries, _ := os.ReadDir(filepath.Join(home, "public_html")); len(entries) != 1 {
			t.Fatalf("%s: public_html holds %v", name, entries)
		}
	}
	for _, overwrite := range []bool{false, true} {
		refused("admin", websiteRequest(f.handler, "POST", filesURL(site, "/extract"), map[string]any{"path": "public_html/pack.zip", "to": "", "overwrite": overwrite}, cookie, csrf))
		nothing("admin")
		refused("customer", websiteRequest(f.handler, "POST", filesURL(site, "/extract"), map[string]any{"path": "public_html/pack.zip", "to": "", "overwrite": overwrite}, customer, customerCSRF))
		nothing("customer")
	}
	os.MkdirAll(filepath.Join(home, ".lsns", "tmp"), 0o755)
	os.WriteFile(filepath.Join(home, ".lsns", "tmp", "x.php"), []byte("php's own"), 0o600)
	refused("into a home with .lsns", websiteRequest(f.handler, "POST", filesURL(site, "/extract"), map[string]any{"path": "public_html/pack.zip", "to": "", "overwrite": true}, cookie, csrf))
	if b, _ := os.ReadFile(filepath.Join(home, ".lsns", "tmp", "x.php")); string(b) != "php's own" {
		t.Fatalf(".lsns/tmp/x.php now %q", b)
	}
	if _, err := os.Lstat(filepath.Join(home, "index.php")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused extract wrote index.php")
	}
	// The destination check stays the panel's own, before the account
	// service is asked, with the words every other change uses.
	before := len(broker.calls)
	w := websiteRequest(f.handler, "POST", filesURL(site, "/extract"), map[string]any{"path": "public_html/pack.zip", "to": ".lsns", "overwrite": false}, cookie, csrf)
	if w.Code != 409 || problemDetail(t, w) != filesLsns || len(broker.calls) != before {
		t.Fatalf("into .lsns: %d %s", w.Code, w.Body.String())
	}
	// The panel's lock is the helper's.
	for path, want := range map[string]bool{".lsns": true, ".lsns/tmp": true, ".lsns/tmp/x": true, ".lsnsx": false, "public_html/.lsns": false, "": false} {
		if (lockedFile(path, false) == filesLsns) != want || sitefiles.Locked(path) != want {
			t.Errorf("%q: locked %v, want %v", path, sitefiles.Locked(path), want)
		}
	}
	// An archive whose .lsns is not the home's extracts as any other.
	w = websiteRequest(f.handler, "POST", filesURL(site, "/extract"), map[string]any{"path": "public_html/pack.zip", "to": "public_html/pack", "overwrite": false}, cookie, csrf)
	if x := decodeExtracted(t, w); x.Files != 2 || !strings.Contains(w.Body.String(), `"denied":0`) {
		t.Fatalf("into public_html/pack: %s", w.Body.String())
	}
}

// TestWebsiteFilesExtractWordsFitEveryCause: a refusal's words are true
// for each cause the helper answers it for.
func TestWebsiteFilesExtractWordsFitEveryCause(t *testing.T) {
	for code, causes := range map[string][]string{
		// Over the entries, or a zip's directory or a tar's names over 32 MiB.
		sitefiles.ErrTooMany: {"100,000 files and folders", "32 MiB"},
		// A file of the archive in the folder, or the new folder's name
		// taken while it extracted.
		sitefiles.ErrExists: {"files in the archive are already there", "the new folder's name"},
		// Not enough room, with the spare an extract leaves, before it
		// starts; or the disk filled while it ran.
		sitefiles.ErrNoSpace: {"enough free space to unpack the archive safely", "space free for the server's other websites", "anything already unpacked was removed"},
		// The archive; the folder to extract into, a folder in it the
		// archive adds or replaces files in, or the folder a new folder
		// would be made in.
		sitefiles.ErrPermission: {"cannot read the archive", "the folder to extract into", "a folder in it where the archive adds or replaces files", "for a new folder, the folder it would be made in"},
		// An entry for .lsns, or a folder to extract into in it.
		sitefiles.ErrLocked: {"the archive holds files or folders for it", "the folder to extract into is in it"},
	} {
		text, ok := extractErrorText[code]
		if !ok {
			t.Errorf("%s: no words", code)
			continue
		}
		for _, cause := range causes {
			if !strings.Contains(text.detail, cause) {
				t.Errorf("%s: %q does not say %q", code, text.detail, cause)
			}
		}
	}
	if extractErrorText[sitefiles.ErrLocked].status != 409 || fileErrorText[sitefiles.ErrLocked].detail != filesLsns {
		t.Error("locked is a conflict with the lock's own words")
	}
}

// TestWebsiteFilesUnsupportedNamesBothCauses: the helper answers
// unsupported for a move between two disks and, for a rename, extract,
// compress or copy, where the filesystem cannot rename without the risk of
// replacing a file; every operation shows these words.
func TestWebsiteFilesUnsupportedNamesBothCauses(t *testing.T) {
	text := fileErrorText[sitefiles.ErrUnsupported]
	for _, cause := range []string{"two disks", "without the risk of replacing", "Nothing was replaced", "ask whoever runs this server"} {
		if !strings.Contains(text.detail, cause) {
			t.Errorf("%q does not say %q", text.detail, cause)
		}
	}
	for code, words := range map[string]map[string]struct {
		status int
		detail string
	}{"extract": extractErrorText, "compress": compressErrorText, "copy": copyErrorText} {
		if _, ok := words[sitefiles.ErrUnsupported]; ok {
			t.Errorf("%s has its own unsupported words", code)
		}
	}
}

// TestWebsiteFilesExtractedSaysWhatCanStay: names that were not put in
// place are removed, but the hidden folder they were in stays, empty, in a
// folder to extract into whose own permissions changed while the archive
// was extracted; the answer's description says so instead of promising
// nothing is left. A folder read-only from the start refuses the extract
// only when the archive adds or replaces names in it.
func TestWebsiteFilesExtractedSaysWhatCanStay(t *testing.T) {
	doc := func(field string) string {
		f, ok := reflect.TypeFor[WebsiteFileExtracted]().FieldByName(field)
		if !ok {
			t.Fatalf("no field %s", field)
		}
		return f.Tag.Get("doc")
	}
	for _, field := range []string{"NotPlaced", "Denied"} {
		if d := doc(field); strings.Contains(d, "not left behind") || !strings.Contains(d, "They were removed.") {
			t.Errorf("%s: %q", field, d)
		}
	}
	if d := doc("Path"); !strings.Contains(d, "an empty hidden folder") || !strings.Contains(d, "made read-only while the archive was extracted") {
		t.Errorf("Path: %q", doc("Path"))
	}
	if d := doc("Denied"); !strings.Contains(d, "adds or replaces names in") {
		t.Errorf("Denied: %q", d)
	}
}

func decodeCompressed(t *testing.T, w *httptest.ResponseRecorder) WebsiteFileCompressed {
	t.Helper()
	var x WebsiteFileCompressed
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &x) != nil {
		t.Fatalf("compress answer %d: %s", w.Code, w.Body.String())
	}
	return x
}

// compressSite is a small site in public_html/blog, with a link the
// compress leaves out.
func compressSite(t *testing.T, home string) {
	t.Helper()
	blog := filepath.Join(home, "public_html", "blog")
	os.MkdirAll(filepath.Join(blog, "css"), 0o755)
	os.WriteFile(filepath.Join(blog, "index.php"), []byte("<?php echo 1;"), 0o644)
	os.WriteFile(filepath.Join(blog, "css", "site.css"), []byte("body{}"), 0o644)
	os.Symlink("/etc/passwd", filepath.Join(blog, "evil"))
}

// A compress packs a folder, or names ticked in one, into a new .zip
// beside them, as the site's user, and answers what it packed and what it
// left out. Each refusal says what happened, why and what to do, with the
// helper's code under the technical details.
func TestWebsiteFilesCompressFolders(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	post := func(body any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", filesURL(site, "/compress"), body, cookie, csrf)
	}
	home := broker.home(site.AccountID)
	compressSite(t, home)
	x := decodeCompressed(t, post(map[string]any{"path": "public_html/blog", "to": "public_html/blog.zip"}))
	info, err := os.Lstat(filepath.Join(home, "public_html", "blog.zip"))
	if err != nil || info.Mode() != 0o600 {
		t.Fatalf("blog.zip %v %v", info, err)
	}
	if x != (WebsiteFileCompressed{Path: "public_html/blog.zip", Files: 2, Folders: 1, Bytes: 19, Size: info.Size(), Links: 1}) {
		t.Fatalf("compress %+v", x)
	}
	w := post(map[string]any{"path": "public_html/blog", "to": "public_html/blog.zip"})
	if w.Code != 409 || problemDetail(t, w) != compressErrorText[sitefiles.ErrExists].detail || problemTechnical(t, w) != "account service: file operation failed: exists" {
		t.Fatalf("compress onto a taken name %d %s", w.Code, w.Body.String())
	}
	// Ticked names, and the home with OpenLiteSpeed's folder ticked.
	if x := decodeCompressed(t, post(map[string]any{"path": "public_html/blog", "names": []string{"index.php", "css", "evil"}, "to": "public_html/blog/pick.zip"})); x.Files != 2 || x.Folders != 1 || x.Links != 1 || x.Path != "public_html/blog/pick.zip" {
		t.Fatalf("compress of ticked names %+v", x)
	}
	os.MkdirAll(filepath.Join(home, ".lsns", "tmp"), 0o755)
	if x := decodeCompressed(t, post(map[string]any{"path": "", "names": []string{"public_html", ".lsns"}, "to": "site.zip"})); x.Locked != 1 || x.Files != 4 || x.Path != "site.zip" {
		t.Fatalf("compress of the home %+v", x)
	}

	// The helper's refusals, explained for a compress.
	os.Symlink(t.TempDir(), filepath.Join(home, "elsewhere"))
	for name, tc := range map[string]struct {
		body   map[string]any
		status int
		code   string
	}{
		"missing":      {map[string]any{"path": "public_html/gone", "to": "public_html/gone.zip"}, 404, sitefiles.ErrNotFound},
		"ticked gone":  {map[string]any{"path": "public_html", "names": []string{"gone"}, "to": "public_html/gone.zip"}, 404, sitefiles.ErrNotFound},
		"a link":       {map[string]any{"path": "elsewhere", "to": "elsewhere.zip"}, 422, sitefiles.ErrIsLink},
		"through link": {map[string]any{"path": "elsewhere/x", "to": "elsewhere/x.zip"}, 422, sitefiles.ErrIsLink},
		"a file":       {map[string]any{"path": "public_html/blog/index.php", "to": "public_html/blog/index.zip"}, 422, sitefiles.ErrNotAFolder},
	} {
		w := post(tc.body)
		if w.Code != tc.status || problemDetail(t, w) != compressErrorText[tc.code].detail || problemTechnical(t, w) != "account service: file operation failed: "+tc.code {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	for code, text := range compressErrorText {
		if text.detail == "" || !strings.Contains(text.detail, ".") || !sitefiles.ErrorCode(code) {
			t.Errorf("%s: %+v", code, text)
		}
	}

	// Refused by the panel before the account service is asked.
	var many []string
	for i := range sitefiles.MaxCompressNames + 1 {
		many = append(many, "n"+strconv.Itoa(i))
	}
	before := len(broker.calls)
	for name, tc := range map[string]struct {
		body   any
		status int
		detail string
	}{
		"not a zip":         {map[string]any{"path": "public_html/blog", "to": "public_html/blog.tar.gz"}, 422, filesNotAZip},
		"no name":           {map[string]any{"path": "public_html/blog", "to": "public_html/.zip/x"}, 422, filesNotAZip},
		"not beside it":     {map[string]any{"path": "public_html/blog", "to": "blog.zip"}, 422, filesZipBeside},
		"inside it":         {map[string]any{"path": "public_html/blog", "to": "public_html/blog/blog.zip"}, 422, filesZipBeside},
		"ticked elsewhere":  {map[string]any{"path": "public_html", "names": []string{"blog"}, "to": "blog.zip"}, 422, filesZipBeside},
		"the home":          {map[string]any{"path": "", "to": "home.zip"}, 422, filesCompressHome},
		"omitted path":      {map[string]any{"names": []string{"public_html"}, "to": "silent.zip"}, 422, ""},
		"omitted to":        {map[string]any{"path": "public_html/blog"}, 422, ""},
		"empty names":       {map[string]any{"path": "public_html", "names": []string{}, "to": "public_html/a.zip"}, 422, filesNoneTicked},
		"an empty name":     {map[string]any{"path": "public_html", "names": []string{""}, "to": "public_html/a.zip"}, 422, filesTickedName},
		"a path as a name":  {map[string]any{"path": "public_html", "names": []string{"blog/css"}, "to": "public_html/a.zip"}, 422, filesTickedName},
		"a name twice":      {map[string]any{"path": "public_html", "names": []string{"blog", "blog"}, "to": "public_html/a.zip"}, 422, filesTickedName},
		"the zip ticked":    {map[string]any{"path": "public_html", "names": []string{"a.zip"}, "to": "public_html/a.zip"}, 422, filesTickedName},
		"too many ticked":   {map[string]any{"path": "public_html", "names": many, "to": "public_html/a.zip"}, 413, filesTooManyTicked},
		"in .lsns":          {map[string]any{"path": ".lsns/tmp", "to": ".lsns/tmp.zip"}, 409, filesLsns},
		"ticked in .lsns":   {map[string]any{"path": ".lsns", "names": []string{"tmp"}, "to": ".lsns/tmp.zip"}, 409, filesLsns},
		"outside":           {map[string]any{"path": "../x", "to": "x.zip"}, 422, filesBadPath},
		"names not a list":  {map[string]any{"path": "public_html", "names": "blog", "to": "public_html/a.zip"}, 422, ""},
		"a number as name":  {map[string]any{"path": "public_html", "names": []any{1}, "to": "public_html/a.zip"}, 422, ""},
		"null names":        {map[string]any{"path": "public_html", "names": nil, "to": "public_html/a.zip"}, 422, ""},
		"unknown key":       {map[string]any{"path": "public_html/blog", "to": "public_html/x.zip", "overwrite": true}, 422, ""},
		"path not text":     {map[string]any{"path": 7, "to": "public_html/x.zip"}, 422, ""},
		"over the body cap": {map[string]any{"path": "public_html", "names": []string{strings.Repeat("<", 300<<10)}, "to": "public_html/a.zip"}, 413, ""},
	} {
		w := post(tc.body)
		if w.Code != tc.status || (tc.detail != "" && problemDetail(t, w) != tc.detail) {
			t.Errorf("%s: %d, want %d: %s", name, w.Code, tc.status, w.Body.String())
		}
	}
	if len(broker.calls) != before {
		t.Fatalf("a refused compress reached the account service: %q", broker.calls[before:])
	}

	// The most names a compress takes pass the panel's bound on the body.
	var most []string
	for i := range sitefiles.MaxCompressNames {
		most = append(most, strings.Repeat("<", sitefiles.MaxCompressNameBytes/sitefiles.MaxCompressNames-4)+strconv.Itoa(1000+i))
	}
	if w := post(map[string]any{"path": "public_html", "names": most, "to": "public_html/most.zip"}); w.Code != 404 || problemDetail(t, w) != compressErrorText[sitefiles.ErrNotFound].detail {
		t.Fatalf("the most names: %d %.300s", w.Code, w.Body.String())
	}

	// A suspended website's files are not changed.
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "suspended" })
	if w := post(map[string]any{"path": "public_html/blog", "to": "public_html/blog-2.zip"}); w.Code != 409 || problemDetail(t, w) != filesSuspended {
		t.Fatalf("suspended compress %d %s", w.Code, w.Body.String())
	}
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "active" })
	broker.fmu.Lock()
	defer broker.fmu.Unlock()
	if broker.calls[0] != "compress public_html/blog actor=local-operator" {
		t.Fatalf("calls %q", broker.calls)
	}
	r := httptest.NewRequest("POST", filesURL(site, "/compress"), nil)
	if fileRouteWait(r) != transfer || !slices.Contains(tokenRefusedSiteFiles, "compress") || fileRoute(r) != "compress" {
		t.Fatal("a compress waits on the transfer limit, and a token may not use it")
	}
}

func TestWebsiteFilesCompressWordsFitEveryCause(t *testing.T) {
	for code, causes := range map[string][]string{
		sitefiles.ErrTooMany:    {"100,000", "32 MiB"},
		sitefiles.ErrTooLarge:   {"4 GiB"},
		sitefiles.ErrTimeLimit:  {"13 minutes", "removed"},
		sitefiles.ErrChanged:    {"changed", "reload the folder", "try again"},
		sitefiles.ErrExists:     {"already there", "while the files were compressed", "Choose another name"},
		sitefiles.ErrNoSpace:    {"free space", "space free for the server's other websites", "removed"},
		sitefiles.ErrQuota:      {"quota", "removed"},
		sitefiles.ErrPermission: {"cannot read", "cannot write in the folder the .zip goes in"},
		sitefiles.ErrLocked:     {".lsns"},
		sitefiles.ErrNotFound:   {"not there"},
		sitefiles.ErrIsLink:     {"link"},
		sitefiles.ErrNotAFolder: {"a file"},
	} {
		text, ok := compressErrorText[code]
		if !ok {
			t.Errorf("%s: no words", code)
			continue
		}
		for _, cause := range causes {
			if !strings.Contains(text.detail, cause) {
				t.Errorf("%s: %q does not say %q", code, text.detail, cause)
			}
		}
		if !strings.Contains(text.detail, "nothing was compressed") && !strings.Contains(text.detail, "no .zip was made") {
			t.Errorf("%s: %q does not say nothing was made", code, text.detail)
		}
	}
	if d := reflect.TypeFor[WebsiteFileCompressed]().Field(0).Tag.Get("doc"); !strings.Contains(d, "0600") {
		t.Errorf("the answer does not say the .zip is the website user's only: %q", d)
	}
}

// A customer compresses their own website's files, and nobody else's.
func TestWebsiteFilesCompressForACustomer(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	compressSite(t, broker.home(site.AccountID))
	customer, customerCSRF := customerSession(t, f, cookie, csrf, "alice", loopback(f), site.AccountID)
	w := websiteRequest(f.handler, "POST", filesURL(site, "/compress"), map[string]any{"path": "public_html", "names": []string{"blog"}, "to": "public_html/blog.zip"}, customer, customerCSRF)
	if x := decodeCompressed(t, w); x.Path != "public_html/blog.zip" || x.Files != 2 || x.Folders != 2 || x.Links != 1 {
		t.Fatalf("customer compress %+v", x)
	}
	w = websiteRequest(f.handler, "POST", filesURL(site, "/compress"), map[string]any{"path": "public_html/blog", "to": "public_html/blog.zip"}, customer, customerCSRF)
	if w.Code != 409 || problemDetail(t, w) != compressErrorText[sitefiles.ErrExists].detail {
		t.Fatalf("customer compress over a file %d %s", w.Code, w.Body.String())
	}
	w = websiteRequest(f.handler, "POST", "/api/v1/websites/sites/"+strings.Repeat("d", 32)+"/files/compress", map[string]any{"path": "a", "to": "a.zip"}, customer, customerCSRF)
	if w.Code != 404 || problem(w) != "website_not_found" {
		t.Fatalf("customer compress elsewhere %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", filesURL(site, "/compress"), map[string]any{"path": "public_html/blog", "to": "public_html/b.zip"}, customer, ""); w.Code != 403 {
		t.Fatalf("customer compress without CSRF: %d", w.Code)
	}
}

func decodeCopied(t *testing.T, w *httptest.ResponseRecorder) WebsiteFileCopied {
	t.Helper()
	var x WebsiteFileCopied
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &x) != nil {
		t.Fatalf("copy answer %d: %s", w.Code, w.Body.String())
	}
	return x
}

// A copy puts names ticked in one folder into another folder of the same
// website, as the site's user, and answers what it copied and what it left
// out. A taken name is refused by name; each refusal says what happened,
// why and what to do, with the helper's code under the technical details.
func TestWebsiteFilesCopyNames(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	post := func(body any) *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", filesURL(site, "/copy"), body, cookie, csrf)
	}
	home := broker.home(site.AccountID)
	compressSite(t, home)
	os.MkdirAll(filepath.Join(home, "backup"), 0o755)
	x := decodeCopied(t, post(map[string]any{"path": "public_html", "names": []string{"blog"}, "to": "backup"}))
	if x != (WebsiteFileCopied{To: "backup", Files: 2, Folders: 2, Bytes: 19, Links: 1}) {
		t.Fatalf("copy %+v", x)
	}
	if b, err := os.ReadFile(filepath.Join(home, "backup", "blog", "css", "site.css")); err != nil || string(b) != "body{}" {
		t.Fatalf("the copy %q %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(home, "backup", "blog", "evil")); err == nil {
		t.Fatal("a link was copied")
	}
	// Ticked names into the home.
	if x := decodeCopied(t, post(map[string]any{"path": "public_html/blog", "names": []string{"index.php", "css"}, "to": ""})); x.Files != 2 || x.Folders != 1 || x.To != "" {
		t.Fatalf("copy into the home %+v", x)
	}
	// A taken name refuses the whole copy, by name, and replaces nothing.
	os.WriteFile(filepath.Join(home, "backup", "notes.txt"), []byte("mine"), 0o644)
	os.WriteFile(filepath.Join(home, "public_html", "notes.txt"), []byte("theirs"), 0o644)
	w := post(map[string]any{"path": "public_html", "names": []string{"notes.txt"}, "to": "backup"})
	if w.Code != 409 || problemDetail(t, w) != fmt.Sprintf(filesCopyTakenName, `"notes.txt"`) || problemTechnical(t, w) != "account service: file operation failed: exists" {
		t.Fatalf("copy onto a taken name %d %s", w.Code, w.Body.String())
	}
	if b, _ := os.ReadFile(filepath.Join(home, "backup", "notes.txt")); string(b) != "mine" {
		t.Fatalf("a taken name was replaced: %q", b)
	}

	// The helper's refusals, explained for a copy.
	os.Symlink(t.TempDir(), filepath.Join(home, "elsewhere"))
	for name, tc := range map[string]struct {
		body   map[string]any
		status int
		code   string
	}{
		"missing":       {map[string]any{"path": "public_html", "names": []string{"gone"}, "to": "backup/blog"}, 404, sitefiles.ErrNotFound},
		"no such place": {map[string]any{"path": "public_html", "names": []string{"notes.txt"}, "to": "nowhere"}, 404, sitefiles.ErrNotFound},
		"a link":        {map[string]any{"path": "public_html", "names": []string{"notes.txt"}, "to": "elsewhere"}, 422, sitefiles.ErrIsLink},
		"a file":        {map[string]any{"path": "public_html", "names": []string{"blog"}, "to": "backup/notes.txt"}, 422, sitefiles.ErrNotAFolder},
	} {
		w := post(tc.body)
		if w.Code != tc.status || problemDetail(t, w) != copyErrorText[tc.code].detail || problemTechnical(t, w) != "account service: file operation failed: "+tc.code {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	for code, text := range copyErrorText {
		if text.detail == "" || !strings.Contains(text.detail, "othing was copied") || !sitefiles.ErrorCode(code) {
			t.Errorf("%s: %+v", code, text)
		}
	}

	// Refused by the panel before the account service is asked.
	var many []string
	for i := range sitefiles.MaxCompressNames + 1 {
		many = append(many, "n"+strconv.Itoa(i))
	}
	before := len(broker.calls)
	for name, tc := range map[string]struct {
		body   any
		status int
		detail string
	}{
		"the same folder":   {map[string]any{"path": "public_html", "names": []string{"blog"}, "to": "public_html"}, 422, filesCopySame},
		"into itself":       {map[string]any{"path": "public_html", "names": []string{"blog"}, "to": "public_html/blog"}, 422, filesCopyInto},
		"into its own":      {map[string]any{"path": "public_html", "names": []string{"blog"}, "to": "public_html/blog/css"}, 422, filesCopyInto},
		"empty names":       {map[string]any{"path": "public_html", "names": []string{}, "to": "backup"}, 422, filesCopyNone},
		"an empty name":     {map[string]any{"path": "public_html", "names": []string{""}, "to": "backup"}, 422, filesCopyTicked},
		"a path as a name":  {map[string]any{"path": "public_html", "names": []string{"blog/css"}, "to": "backup"}, 422, filesCopyTicked},
		"a name twice":      {map[string]any{"path": "public_html", "names": []string{"blog", "blog"}, "to": "backup"}, 422, filesCopyTicked},
		"too many ticked":   {map[string]any{"path": "public_html", "names": many, "to": "backup"}, 413, filesCopyTooMany},
		"out of .lsns":      {map[string]any{"path": ".lsns", "names": []string{"tmp"}, "to": "backup"}, 409, filesCopyLsns},
		".lsns ticked":      {map[string]any{"path": "", "names": []string{".lsns"}, "to": "backup"}, 409, filesCopyLsns},
		"into .lsns":        {map[string]any{"path": "public_html", "names": []string{"blog"}, "to": ".lsns/tmp"}, 409, filesCopyLsns},
		"a .lsns into home": {map[string]any{"path": "public_html/old", "names": []string{".lsns"}, "to": ""}, 409, filesCopyLsns},
		"outside":           {map[string]any{"path": "public_html", "names": []string{"blog"}, "to": "../x"}, 422, filesBadPath},
		"no names":          {map[string]any{"path": "public_html", "to": "backup"}, 422, ""},
		"null names":        {map[string]any{"path": "public_html", "names": nil, "to": "backup"}, 422, ""},
		"names not a list":  {map[string]any{"path": "public_html", "names": "blog", "to": "backup"}, 422, ""},
		"a number as name":  {map[string]any{"path": "public_html", "names": []any{1}, "to": "backup"}, 422, ""},
		"no to":             {map[string]any{"path": "public_html", "names": []string{"blog"}}, 422, ""},
		"unknown key":       {map[string]any{"path": "public_html", "names": []string{"blog"}, "to": "backup", "overwrite": true}, 422, ""},
		"over the body cap": {map[string]any{"path": "public_html", "names": []string{strings.Repeat("<", 300<<10)}, "to": "backup"}, 413, ""},
	} {
		w := post(tc.body)
		if w.Code != tc.status || (tc.detail != "" && problemDetail(t, w) != tc.detail) {
			t.Errorf("%s: %d, want %d: %s", name, w.Code, tc.status, w.Body.String())
		}
	}
	if len(broker.calls) != before {
		t.Fatalf("a refused copy reached the account service: %q", broker.calls[before:])
	}

	// The most names a copy takes pass the panel's bound on the body.
	var most []string
	for i := range sitefiles.MaxCompressNames {
		most = append(most, strings.Repeat("<", sitefiles.MaxCompressNameBytes/sitefiles.MaxCompressNames-4)+strconv.Itoa(1000+i))
	}
	if w := post(map[string]any{"path": "public_html", "names": most, "to": "backup"}); w.Code != 404 || problemDetail(t, w) != copyErrorText[sitefiles.ErrNotFound].detail {
		t.Fatalf("the most names: %d %.300s", w.Code, w.Body.String())
	}

	// A suspended website's files are not changed.
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "suspended" })
	if w := post(map[string]any{"path": "public_html", "names": []string{"blog"}, "to": "backup/blog/css"}); w.Code != 409 || problemDetail(t, w) != filesSuspended {
		t.Fatalf("suspended copy %d %s", w.Code, w.Body.String())
	}
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "active" })
	broker.fmu.Lock()
	defer broker.fmu.Unlock()
	if broker.calls[0] != "copy public_html actor=local-operator" {
		t.Fatalf("calls %q", broker.calls)
	}
	r := httptest.NewRequest("POST", filesURL(site, "/copy"), nil)
	if fileRouteWait(r) != transfer || !slices.Contains(tokenRefusedSiteFiles, "copy") || fileRoute(r) != "copy" {
		t.Fatal("a copy waits on the transfer limit, and a token may not use it")
	}
}

func TestWebsiteFilesCopyWordsFitEveryCause(t *testing.T) {
	for code, causes := range map[string][]string{
		sitefiles.ErrTooMany:    {"100,000", "32 MiB"},
		sitefiles.ErrTooLarge:   {"4 GiB"},
		sitefiles.ErrTimeLimit:  {"13 minutes", "removed"},
		sitefiles.ErrExists:     {"already in the folder you chose", "nothing was replaced"},
		sitefiles.ErrChanged:    {"changed", "removed"},
		sitefiles.ErrNoSpace:    {"free space", "server's other websites", "removed"},
		sitefiles.ErrQuota:      {"quota", "removed"},
		sitefiles.ErrPermission: {"cannot read", "cannot write in the folder to copy into"},
		sitefiles.ErrLocked:     {".lsns"},
		sitefiles.ErrNotFound:   {"not there"},
		sitefiles.ErrIsLink:     {"link"},
		sitefiles.ErrNotAFolder: {"a file"},
	} {
		text, ok := copyErrorText[code]
		if !ok {
			t.Errorf("%s: no words", code)
			continue
		}
		for _, cause := range causes {
			if !strings.Contains(text.detail, cause) {
				t.Errorf("%s: %q does not say %q", code, text.detail, cause)
			}
		}
	}
}

// A customer copies their own website's files, and nobody else's.
func TestWebsiteFilesCopyForACustomer(t *testing.T) {
	f, broker, site := filesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	compressSite(t, broker.home(site.AccountID))
	customer, customerCSRF := customerSession(t, f, cookie, csrf, "alice", loopback(f), site.AccountID)
	w := websiteRequest(f.handler, "POST", filesURL(site, "/copy"), map[string]any{"path": "public_html", "names": []string{"blog"}, "to": ""}, customer, customerCSRF)
	if x := decodeCopied(t, w); x.To != "" || x.Files != 2 || x.Folders != 2 || x.Links != 1 {
		t.Fatalf("customer copy %+v", x)
	}
	w = websiteRequest(f.handler, "POST", filesURL(site, "/copy"), map[string]any{"path": "public_html", "names": []string{"blog"}, "to": ""}, customer, customerCSRF)
	if w.Code != 409 || problemDetail(t, w) != fmt.Sprintf(filesCopyTakenName, `"blog"`) {
		t.Fatalf("customer copy onto a taken name %d %s", w.Code, w.Body.String())
	}
	w = websiteRequest(f.handler, "POST", "/api/v1/websites/sites/"+strings.Repeat("d", 32)+"/files/copy", map[string]any{"path": "a", "names": []string{"b"}, "to": "c"}, customer, customerCSRF)
	if w.Code != 404 || problem(w) != "website_not_found" {
		t.Fatalf("customer copy elsewhere %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", filesURL(site, "/copy"), map[string]any{"path": "public_html", "names": []string{"blog"}, "to": "public_html/blog-2"}, customer, ""); w.Code != 403 {
		t.Fatalf("customer copy without CSRF: %d", w.Code)
	}
}
