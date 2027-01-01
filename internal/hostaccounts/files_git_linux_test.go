//go:build linux

package hostaccounts

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sifruno/internal/sitefiles"
)

var gitFixture = GitSource{URL: "git@github.com:owner/site.git", Branch: "main", Into: "public_html"}

// gitReply is a helper's answer to a deploy of gitFixture.
func gitReply(t *testing.T, run sitefiles.GitRun) string {
	t.Helper()
	run.Commit = strings.Repeat("a", 40)
	line, err := sitefiles.EncodeLine(sitefiles.Answer{Git: &GitStatus{
		Connected: true, Source: gitFixture, PublicKey: "ssh-ed25519 " + strings.Repeat("A", 68) + " sifruno-deploy",
		Last: &sitefiles.GitDeploy{Commit: strings.Repeat("a", 40), Subject: "First", Author: "A", Committed: "2026-12-26T10:00:00Z", Deployed: "2026-12-26T10:01:00Z", Files: 1, URL: gitFixture.URL, Branch: "main", Into: "public_html"},
		Run:  &run,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return string(line)
}

func TestFilesGitThroughTheBroker(t *testing.T) {
	for _, op := range []string{sitefiles.OpGitConnect, sitefiles.OpGitDeploy, sitefiles.OpGitDisconnect, sitefiles.OpGitPulls, sitefiles.OpGitPack} {
		if !fileWrites(op) {
			t.Errorf("%s must be a change", op)
		}
	}
	if fileWrites(sitefiles.OpGitStatus) || fileLimit(sitefiles.OpGitDeploy) != fileTransferTimeout || fileLimit(sitefiles.OpGitPack) != fileTransferTimeout || fileLimit(sitefiles.OpGitConnect) != fileTimeout {
		t.Error("the operations' limits")
	}
	s, f := webStore(t)
	a := createFixture(t, s)
	c := brokerClient(t, s)
	ctx := context.Background()
	const actor = "test operator"

	status, err := c.GitStatus(ctx, a.ID, actor)
	if err != nil || status.Connected {
		t.Fatalf("a website without Git: %+v %v", status, err)
	}
	_, err = c.DeployGit(ctx, a.ID, GitDeployInput{}, actor)
	fileError(t, err, sitefiles.ErrGitNotConnected)
	var previews GitPreviewService = c
	_, err = previews.GitPulls(ctx, a.ID, actor)
	fileError(t, err, sitefiles.ErrGitNotConnected)
	_, err = previews.PackGit(ctx, a.ID, "feature/menu", actor)
	fileError(t, err, sitefiles.ErrGitNotConnected)
	if _, err := previews.PackGit(ctx, a.ID, "--upload-pack=x", actor); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a branch that is an option: %v", err)
	}
	status, err = c.ConnectGit(ctx, a.ID, gitFixture, actor)
	if err != nil || !status.Connected || status.Source != gitFixture || !strings.HasPrefix(status.PublicKey, "ssh-ed25519 ") || status.HostKey == "" {
		t.Fatalf("connect %+v %v", status, err)
	}
	if info, err := os.Stat(filepath.Join(a.Home, sitefiles.GitFolder, "key")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the website's key: %v %v", info, err)
	}

	// Suspended: the settings can be read, and nothing changes.
	suspended, err := s.setState(ctx, a.ID, StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "Unpaid"}, actor)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.GitStatus(ctx, a.ID, actor); err != nil || got.PublicKey != status.PublicKey {
		t.Fatalf("the status of a suspended website: %+v %v", got, err)
	}
	runs := f.fileRuns()
	_, e1 := c.ConnectGit(ctx, a.ID, gitFixture, actor)
	_, e2 := c.DeployGit(ctx, a.ID, GitDeployInput{}, actor)
	_, e3 := c.DisconnectGit(ctx, a.ID, actor)
	_, e4 := previews.GitPulls(ctx, a.ID, actor)
	_, e5 := previews.PackGit(ctx, a.ID, "feature/menu", actor)
	if !errors.Is(e4, ErrConflict) || !errors.Is(e5, ErrConflict) {
		t.Fatalf("previews of a suspended website: %v, %v", e4, e5)
	}
	if !errors.Is(e1, ErrConflict) || !errors.Is(e2, ErrConflict) || !errors.Is(e3, ErrConflict) || f.fileRuns() != runs {
		t.Fatalf("changes on a suspended website: %v, %v, %v", e1, e2, e3)
	}
	_, err = s.setState(ctx, a.ID, StateInput{State: "active", ExpectedRevision: suspended.Revision, Reason: "Paid"}, actor)
	if err != nil {
		t.Fatal(err)
	}
	before := recordFor(t, s, a.ID)
	if status, err = c.DisconnectGit(ctx, a.ID, actor); err != nil || status.Connected {
		t.Fatalf("disconnect %+v %v", status, err)
	}
	if _, err := os.Stat(filepath.Join(a.Home, sitefiles.GitFolder)); !os.IsNotExist(err) {
		t.Fatalf("the key is still there: %v", err)
	}
	if after := recordFor(t, s, a.ID); after != before || len(s.fileRuns) != 0 {
		t.Fatalf("Git changed the account's record: %+v", recordFor(t, s, a.ID).Account)
	}
}

// A deploy that put files in place, or stopped while it did, asks the
// .htaccess watcher for a restart; one that changed nothing does not.
func TestFilesGitWakesTheWatcher(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	wakes := 0
	s.htaccessWake = func() { wakes++ }
	run := func(req sitefiles.Request) error {
		_, err := s.runFile(context.Background(), r.Account.ID, "test operator", req, nil, nil)
		return err
	}
	deploy := sitefiles.Request{Op: sitefiles.OpGitDeploy}
	for _, step := range []struct {
		what, reply, code string
		wakes             int
	}{
		{"placed", gitReply(t, sitefiles.GitRun{Placed: true, Added: 1}), "", 1},
		{"nothing new", gitReply(t, sitefiles.GitRun{Same: true}), "", 0},
		{"stopped before", gitReply(t, sitefiles.GitRun{Taken: 1, TakenNames: []string{"index.php"}, Question: strings.Repeat("c", 64)}), "", 0},
		{"refused", `{"error":"git_access","detail":"not found"}` + "\n", sitefiles.ErrGitAccess, 0},
		{"stopped while it placed", `{"error":"git_half","detail":"quota"}` + "\n", sitefiles.ErrGitHalf, 1},
		{"no reason", `{"error":"failed"}` + "\n", sitefiles.ErrFailed, 1},
	} {
		f.files.reply = step.reply
		wakes = 0
		err := run(deploy)
		if step.code == "" && err != nil {
			t.Fatalf("%s: %v", step.what, err)
		}
		if step.code != "" {
			fileError(t, err, step.code)
		}
		if wakes != step.wakes {
			t.Errorf("%s: %d wakes, want %d", step.what, wakes, step.wakes)
		}
	}
	f.files.reply = ""
	wakes = 0
	source := gitFixture
	if err := run(sitefiles.Request{Op: sitefiles.OpGitConnect, Git: &source}); err != nil || wakes != 0 {
		t.Errorf("a connect: %v, %d wakes", err, wakes)
	}
}

// The largest answer that is valid passes the helper's line and the client: as
// many pull requests and branches as there can be, each name as long as it can
// be, of a character that JSON writes as six.
func TestTheLargestListOfPullRequestsFits(t *testing.T) {
	status := GitStatus{Connected: true, Source: gitFixture, PublicKey: "ssh-ed25519 " + strings.Repeat("A", 68) + " sifruno-deploy", Pulls: &GitPulls{More: true}}
	for i := range sitefiles.MaxGitPulls {
		var names []string
		for j := range sitefiles.MaxGitBranches {
			end := fmt.Sprintf("%d-%d", i, j)
			names = append(names, strings.Repeat("&", sitefiles.MaxGitBranch-len(end))+end)
		}
		status.Pulls.Open = append(status.Pulls.Open, GitPull{Number: 999_999_999 - i, Branch: names[0], Commit: fmt.Sprintf("%040x", i), Also: names[1:]})
	}
	line, err := sitefiles.EncodeLine(sitefiles.Answer{Git: &status})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sitefiles.ReadLine(bufio.NewReader(bytes.NewReader(line)), sitefiles.MaxAnswerLine); err != nil {
		t.Errorf("the helper's line of %d bytes: %v", len(line), err)
	}
	body, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	h := &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: -1, Request: r}, nil
	})}
	got, err := (&client{configured: true, long: h, slow: h}).GitPulls(context.Background(), strings.Repeat("a", 32), "op")
	if err != nil || len(got.Pulls.Open) != sitefiles.MaxGitPulls {
		t.Errorf("an answer of %d bytes: %v", len(body), err)
	}
}

// The client sends exactly each operation's keys, waits for a deploy on its
// long limit, and passes on only answers and details that check.
func TestFilesGitClient(t *testing.T) {
	id := strings.Repeat("a", 32)
	ctx := context.Background()
	var sent, path string
	answer := func(code int, body string) *client {
		h := &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(r.Body)
			sent, path = string(b), r.URL.Path
			return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1, Request: r}, nil
		})}
		return &client{configured: true, long: h, slow: h}
	}
	var wrapped struct {
		Git json.RawMessage `json:"git"`
	}
	if err := json.Unmarshal([]byte(gitReply(t, sitefiles.GitRun{Placed: true, Added: 1})), &wrapped); err != nil {
		t.Fatal(err)
	}
	c := answer(200, string(wrapped.Git))
	c.slow = nil // a deploy may run 15 minutes
	if got, err := c.DeployGit(ctx, id, GitDeployInput{Replace: strings.Repeat("c", 64)}, "op"); err != nil || !got.Run.Placed || sent != `{"input":{"replace":"`+strings.Repeat("c", 64)+`","unless":""},"actor":"op"}` || path != "/v1/accounts/"+id+"/files/git_deploy" {
		t.Fatalf("deploy: %+v %v, sent %s to %s", got, err, sent, path)
	}
	// The same answer is none for a status: a status runs nothing.
	if _, err := answer(200, string(wrapped.Git)).GitStatus(ctx, id, "op"); !errors.Is(err, ErrUnavailable) || sent != `{"input":{},"actor":"op"}` {
		t.Fatalf("status: %v, sent %s", err, sent)
	}
	if _, err := answer(200, `{"connected":false}`).ConnectGit(ctx, id, gitFixture, "op"); !errors.Is(err, ErrUnavailable) || sent != `{"input":{"branch":"main","folder":"","into":"public_html","url":"git@github.com:owner/site.git"},"actor":"op"}` {
		t.Fatalf("connect: %v, sent %s", err, sent)
	}
	for _, bad := range []GitSource{
		{}, {URL: "file:///etc", Branch: "main", Into: "public_html"}, {URL: gitFixture.URL, Branch: "--exec", Into: "public_html"}, {URL: gitFixture.URL, Branch: "main", Into: "../x"}, {URL: gitFixture.URL, Branch: "main", Into: ".lsns"},
	} {
		sent = ""
		if _, err := answer(200, "").ConnectGit(ctx, id, bad, "op"); !errors.Is(err, ErrInvalid) || sent != "" {
			t.Errorf("%+v: %v, sent %q", bad, err, sent)
		}
	}
	_, err := answer(422, `{"error":"file_failed","reason":"git_failed","detail":"fatal: something"}`).DeployGit(ctx, id, GitDeployInput{}, "op")
	var failed *FileError
	if !errors.As(err, &failed) || failed.Code != sitefiles.ErrGitFailed || failed.Detail != "fatal: something" {
		t.Errorf("a refusal: %v", err)
	}
	for _, bad := range []string{`{"error":"file_failed","reason":"git_failed","detail":"a\nb"}`, `{"error":"file_failed","reason":"other"}`, `{"error":"file_failed","reason":"git_failed","detail":"` + strings.Repeat("a", 601) + `"}`} {
		if _, err := answer(422, bad).DeployGit(ctx, id, GitDeployInput{}, "op"); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%.80s: %v", bad, err)
		}
	}
}

func TestFilesGitHTTPContract(t *testing.T) {
	s, f := webStore(t)
	a := createFixture(t, s)
	post := func(op, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+a.ID+"/files/"+op, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler(s).ServeHTTP(rec, req)
		return rec
	}
	for _, bad := range [][2]string{
		{"git_status", `{"input":{"path":""},"actor":"op"}`},
		{"git_deploy", `{"input":{"overwrite":true},"actor":"op"}`},
		{"git_deploy", `{"input":{"replace":"","unless":"","url":"https://github.com/a/b"},"actor":"op"}`},
		{"git_deploy", `{"input":{"replace":"yes","unless":""},"actor":"op"}`},
		{"git_deploy", `{"input":{"replace":"","unless":"main"},"actor":"op"}`},
		{"git_connect", `{"input":{"url":"https://github.com/a/b","branch":"main","folder":""},"actor":"op"}`},
		{"git_connect", `{"input":{"url":"ext::sh -c id","branch":"main","folder":"","into":"public_html"},"actor":"op"}`},
		{"git_connect", `{"input":{"url":"https://github.com/a/b","branch":"-x","folder":"","into":"public_html"},"actor":"op"}`},
		{"git_connect", `{"input":{"url":"https://github.com/a/b","branch":"main","folder":"../x","into":"public_html"},"actor":"op"}`},
		{"git_connect", `{"input":{"url":"https://github.com/a/b","branch":"main","folder":"","into":""},"actor":"op"}`},
	} {
		if rec := post(bad[0], bad[1]); rec.Code != 400 {
			t.Errorf("%s %s: %d %s", bad[0], bad[1], rec.Code, rec.Body)
		}
	}
	if f.fileRuns() != 0 {
		t.Fatal("a refused request reached the helper")
	}
	f.files.reply = `{"error":"git_key_refused","detail":"Permission denied (publickey)."}` + "\n"
	if rec := post("git_deploy", `{"input":{"replace":"","unless":""},"actor":"op"}`); rec.Code != 422 || rec.Body.String() != `{"error":"file_failed","reason":"git_key_refused","detail":"Permission denied (publickey)."}`+"\n" {
		t.Errorf("a refusal: %d %s", rec.Code, rec.Body)
	}
	f.files.reply = `{"error":"exists"}` + "\n"
	if rec := post("mkdir", `{"input":{"path":"a"},"actor":"op"}`); rec.Body.String() != `{"error":"file_failed","reason":"exists"}`+"\n" {
		t.Errorf("another refusal gained a detail: %s", rec.Body)
	}
}
