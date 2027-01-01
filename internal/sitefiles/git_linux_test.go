//go:build linux

package sitefiles

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"
)

// These tests run the real git on a repository in a temporary folder. The
// address in the settings is a plain https one; gitRemote stands in for the
// network and hands git the folder.

type gitRepo struct {
	t   *testing.T
	dir string
}

func newRepo(t *testing.T) *gitRepo {
	t.Helper()
	if _, err := os.Stat(gitProgram); err != nil {
		t.Skip("git is not installed")
	}
	r := &gitRepo{t: t, dir: t.TempDir()}
	r.git("init", "--quiet", "--initial-branch=main")
	oldRemote, oldProtocols := gitRemote, gitProtocols
	gitRemote, gitProtocols = func(string) string { return r.dir }, "file"
	// The work tree of the test belongs to the test's user, as in a home.
	t.Cleanup(func() { gitRemote, gitProtocols = oldRemote, oldProtocols })
	return r
}

func (r *gitRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command(gitProgram, args...)
	cmd.Dir = r.dir
	cmd.Env = []string{
		"PATH=/usr/bin:/bin", "HOME=" + r.dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=A Person", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=A Person", "GIT_COMMITTER_EMAIL=a@example.com",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes files (a nil-like "" content with a "-" name prefix removes
// one) and commits them.
func (r *gitRepo) commit(message string, files map[string]string) string {
	r.t.Helper()
	for name, content := range files {
		if gone, ok := strings.CutPrefix(name, "-"); ok {
			if err := os.RemoveAll(filepath.Join(r.dir, gone)); err != nil {
				r.t.Fatal(err)
			}
			continue
		}
		write(r.t, filepath.Join(r.dir, name), content, 0o644)
	}
	r.git("add", "-A")
	r.git("commit", "--quiet", "--allow-empty", "-m", message)
	return r.git("rev-parse", "HEAD")
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func missing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s is there (%v)", path, err)
	}
}

func source(into, folder string) *GitSource {
	return &GitSource{URL: "https://git.example.com/owner/site", Branch: "main", Into: into, Folder: folder}
}

func connectGit(t *testing.T, home *os.File, s *GitSource) GitStatus {
	t.Helper()
	a, _ := call(t, home, Request{Op: OpGitConnect, Git: s}, nil)
	if a.Error != "" {
		t.Fatalf("connect: %+v", a)
	}
	return *a.Git
}

// deployGit deploys; replace answers the question it stops with.
func deployGit(t *testing.T, home *os.File, replace bool) GitStatus {
	t.Helper()
	a, _ := call(t, home, Request{Op: OpGitDeploy}, nil)
	if replace && a.Error == "" {
		if a.Git.Run.Placed {
			t.Fatalf("a deploy did not ask: %+v", a.Git.Run)
		}
		a, _ = call(t, home, Request{Op: OpGitDeploy, Replace: a.Git.Run.Question}, nil)
	}
	if a.Error != "" {
		t.Fatalf("deploy: %+v", a)
	}
	return *a.Git
}

func TestGitDeployFollowsTheBranch(t *testing.T) {
	r := newRepo(t)
	first := r.commit("First version", map[string]string{"index.php": "one", "css/site.css": "a{}", "old/page.php": "old", ".gitignore": "x"})
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "public_html/uploads/photo.jpg"), "photo", 0o644)

	a, _ := call(t, home, Request{Op: OpGitStatus}, nil)
	if a.Error != "" || a.Git.Connected {
		t.Fatalf("a home without Git: %+v", a)
	}
	missing(t, filepath.Join(dir, GitFolder))
	a, _ = call(t, home, Request{Op: OpGitDeploy}, nil)
	wantError(t, a, ErrGitNotConnected)

	status := connectGit(t, home, source("public_html", ""))
	if !status.Connected || status.Last != nil || !strings.HasPrefix(status.PublicKey, "ssh-ed25519 ") {
		t.Fatalf("after connecting: %+v", status)
	}
	if again := connectGit(t, home, source("public_html", "")); again.PublicKey != status.PublicKey {
		t.Error("connecting again made another key")
	}
	key := content(t, filepath.Join(dir, GitFolder, "key"))
	signer, err := ssh.ParsePrivateKey([]byte(key))
	if err != nil || !strings.HasPrefix(status.PublicKey, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))) {
		t.Fatalf("the two halves of the key do not match: %v", err)
	}
	for name, mode := range map[string]os.FileMode{"": 0o700, "key": 0o600, "settings.json": 0o600} {
		if info, err := os.Stat(filepath.Join(dir, GitFolder, name)); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s has mode %v, want %v (%v)", name, info.Mode().Perm(), mode, err)
		}
	}

	status = deployGit(t, home, false)
	if !status.Run.Placed || status.Run.Added != 4 || status.Run.Changed+status.Run.Removed != 0 || status.Last.Commit != first || status.Last.Subject != "First version" || status.Last.Author != "A Person" || status.Last.Files != 4 {
		t.Fatalf("the first deploy: run %+v last %+v", status.Run, status.Last)
	}
	if content(t, filepath.Join(dir, "public_html/index.php")) != "one" || content(t, filepath.Join(dir, "public_html/uploads/photo.jpg")) != "photo" {
		t.Error("the files are not in place")
	}
	missing(t, filepath.Join(dir, "public_html/.git"))
	if info, _ := os.Stat(filepath.Join(dir, "public_html/index.php")); info.Mode().Perm() != 0o644 {
		t.Errorf("a file has mode %v", info.Mode().Perm())
	}

	second := r.commit("Second version", map[string]string{"index.php": "two", "new.php": "new", "-old": ""})
	status = deployGit(t, home, false)
	if run := status.Run; !run.Placed || run.Added != 1 || run.Changed != 1 || run.Removed != 1 || status.Last.Commit != second {
		t.Fatalf("the second deploy: run %+v last %+v", status.Run, status.Last)
	}
	if content(t, filepath.Join(dir, "public_html/index.php")) != "two" || content(t, filepath.Join(dir, "public_html/new.php")) != "new" {
		t.Error("the second version is not in place")
	}
	missing(t, filepath.Join(dir, "public_html/old"))
	if content(t, filepath.Join(dir, "public_html/uploads/photo.jpg")) != "photo" {
		t.Error("a file of the website's own was touched")
	}

	// Nothing new: nothing changes, and a file deleted by hand comes back.
	if err := os.Remove(filepath.Join(dir, "public_html/new.php")); err != nil {
		t.Fatal(err)
	}
	status = deployGit(t, home, false)
	if run := status.Run; !run.Placed || run.Added+run.Changed+run.Removed != 0 || run.Restored != 1 {
		t.Errorf("a deploy of the same commit: %+v", run)
	}
	if content(t, filepath.Join(dir, "public_html/new.php")) != "new" {
		t.Error("a deleted file did not come back")
	}
	// A rewritten history is followed too.
	r.git("reset", "--quiet", "--hard", first)
	other := r.commit("Another second version", map[string]string{"index.php": "three"})
	if status = deployGit(t, home, false); status.Last.Commit != other || content(t, filepath.Join(dir, "public_html/index.php")) != "three" {
		t.Errorf("after a forced push: %+v", status.Last)
	}

	a, _ = call(t, home, Request{Op: OpGitStatus}, nil)
	if a.Git == nil || a.Git.Last == nil || a.Git.Last.Commit != other || a.Git.Run != nil {
		t.Errorf("the status does not name the last deploy: %+v", a)
	}
	a, _ = call(t, home, Request{Op: OpGitDisconnect}, nil)
	if a.Error != "" || a.Git.Connected {
		t.Fatalf("disconnect: %+v", a)
	}
	missing(t, filepath.Join(dir, GitFolder))
	if content(t, filepath.Join(dir, "public_html/index.php")) != "three" {
		t.Error("disconnecting removed the website's files")
	}
}

func TestGitDeployStopsBeforeItReplacesTheWebsitesOwnFiles(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "repo", "same.txt": "same", "a.txt": "a"})
	dir, home := newHome(t)
	web := filepath.Join(dir, "public_html")
	write(t, filepath.Join(web, "index.php"), "mine", 0o644)
	write(t, filepath.Join(web, "same.txt"), "same", 0o600)
	connectGit(t, home, source("public_html", ""))

	status := deployGit(t, home, false)
	if run := status.Run; run.Placed || run.Taken != 1 || !slices.Equal(run.TakenNames, []string{"index.php"}) || run.Edited != 0 || status.Last != nil {
		t.Fatalf("a deploy over another file: %+v %+v", status.Run, status.Last)
	}
	if content(t, filepath.Join(web, "index.php")) != "mine" {
		t.Fatal("the website's own file was replaced without asking")
	}
	missing(t, filepath.Join(web, "a.txt"))
	if status = deployGit(t, home, true); !status.Run.Placed || content(t, filepath.Join(web, "index.php")) != "repo" || status.Run.Taken != 1 || status.Run.Added != 1 || !slices.Equal(status.Run.TakenNames, []string{"index.php"}) {
		t.Fatalf("a deploy that was told to replace: %+v", status.Run)
	}

	// A file changed on the website since then.
	write(t, filepath.Join(web, "index.php"), "changed here", 0o644)
	r.commit("Second", map[string]string{"a.txt": "b"})
	status = deployGit(t, home, false)
	if run := status.Run; run.Placed || run.Edited != 1 || !slices.Equal(run.EditedNames, []string{"index.php"}) || run.Taken != 0 {
		t.Fatalf("a deploy over a changed file: %+v", run)
	}
	if content(t, filepath.Join(web, "index.php")) != "changed here" || content(t, filepath.Join(web, "a.txt")) != "a" {
		t.Fatal("a deploy that stopped changed files")
	}
	if status.Last == nil || status.Last.Subject != "First" {
		t.Errorf("a deploy that stopped is recorded: %+v", status.Last)
	}
	// Changed to what the repository has now: nothing is lost.
	r.commit("Third", map[string]string{"index.php": "changed here"})
	if status = deployGit(t, home, false); !status.Run.Placed || status.Run.Taken+status.Run.Edited != 0 || content(t, filepath.Join(web, "a.txt")) != "b" {
		t.Fatalf("the same change on both sides: %+v", status.Run)
	}
	// Changed here, and gone from the repository.
	write(t, filepath.Join(web, "a.txt"), "kept", 0o644)
	r.commit("Fourth", map[string]string{"-a.txt": ""})
	if status = deployGit(t, home, false); status.Run.Placed || status.Run.Edited != 1 {
		t.Fatalf("a changed file that left the repository: %+v", status.Run)
	}
	if status = deployGit(t, home, true); !status.Run.Placed || status.Run.Removed != 1 || status.Run.Edited != 1 {
		t.Fatalf("told to replace: %+v", status.Run)
	}
	missing(t, filepath.Join(web, "a.txt"))

	// Many files are counted, and the first are named.
	many := map[string]string{}
	for i := range 25 {
		many[fmt.Sprintf("many/%02d.txt", i)] = "repo"
		write(t, filepath.Join(web, fmt.Sprintf("many/%02d.txt", i)), "mine", 0o644)
	}
	r.commit("Many", many)
	if run := deployGit(t, home, false).Run; run.Taken != 25 || len(run.TakenNames) != MaxGitNames || run.TakenNames[0] != "many/00.txt" {
		t.Errorf("many files in the way: %+v", run)
	}
}

func TestGitDeployNeverGoesThroughLinksOrRemovesFolders(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"data": "a file", "in/side.txt": "x"})
	dir, home := newHome(t)
	web := filepath.Join(dir, "public_html")
	outside := t.TempDir()
	write(t, filepath.Join(outside, "side.txt"), "outside", 0o644)
	write(t, filepath.Join(web, "data/own.txt"), "own", 0o644)
	connectGit(t, home, source("public_html", ""))

	// A folder of the website's own where the repository has a file.
	a, _ := call(t, home, Request{Op: OpGitDeploy}, nil)
	wantError(t, a, ErrIsAFolder)
	if a.Detail != "data" || content(t, filepath.Join(web, "data/own.txt")) != "own" {
		t.Fatalf("the folder was not left alone: %+v", a)
	}
	r.commit("Second", map[string]string{"-data": ""})

	// A link where the repository has a folder.
	if err := os.Symlink(outside, filepath.Join(web, "in")); err != nil {
		t.Fatal(err)
	}
	a, _ = call(t, home, Request{Op: OpGitDeploy}, nil)
	wantError(t, a, ErrIsLink)
	if content(t, filepath.Join(outside, "side.txt")) != "outside" {
		t.Fatal("a deploy wrote through a link")
	}
	if err := os.Remove(filepath.Join(web, "in")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(web, "in"), "a file", 0o644)
	a, _ = call(t, home, Request{Op: OpGitDeploy}, nil)
	wantError(t, a, ErrNotAFolder)
	if err := os.Remove(filepath.Join(web, "in")); err != nil {
		t.Fatal(err)
	}
	deployGit(t, home, false)

	// The folder the files go in is a link itself, or is locked.
	if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	connectGit(t, home, source("linked", ""))
	a, _ = call(t, home, Request{Op: OpGitDeploy}, nil)
	wantError(t, a, ErrIsLink)

	// Its own folder is a link: nothing is written through it.
	if err := os.RemoveAll(filepath.Join(dir, GitFolder)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, GitFolder)); err != nil {
		t.Fatal(err)
	}
	for _, req := range []Request{{Op: OpGitStatus}, {Op: OpGitConnect, Git: source("public_html", "")}, {Op: OpGitDeploy}, {Op: OpGitDisconnect}} {
		a, _ = call(t, home, req, nil)
		wantError(t, a, ErrGitFolder)
	}
	missing(t, filepath.Join(outside, "settings.json"))
}

// A file of the repository becomes a folder and back, all from Git.
func TestGitDeployTurnsAFileIntoAFolder(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"thing": "file"})
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	write(t, filepath.Join(dir, "public_html/own.txt"), "own", 0o644)
	deployGit(t, home, false)
	r.commit("Second", map[string]string{"-thing": ""})
	r.commit("Second", map[string]string{"thing/in.txt": "in"})
	if run := deployGit(t, home, false).Run; !run.Placed || content(t, filepath.Join(dir, "public_html/thing/in.txt")) != "in" {
		t.Fatalf("a file that became a folder: %+v", run)
	}
	r.git("rm", "-r", "--quiet", "thing")
	r.commit("Third", map[string]string{"thing": "file"})
	if run := deployGit(t, home, false).Run; !run.Placed || content(t, filepath.Join(dir, "public_html/thing")) != "file" {
		t.Fatalf("a folder that became a file: %+v", run)
	}
}

func TestGitDeployAFolderIntoANewFolder(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"web/index.php": "web", "README.md": "read me", "file": "x"})
	dir, home := newHome(t)
	write(t, filepath.Join(dir, "public_html/index.html"), "hello", 0o644)
	connectGit(t, home, source("public_html/shop", "web"))
	status := deployGit(t, home, false)
	if status.Last.Files != 1 || content(t, filepath.Join(dir, "public_html/shop/index.php")) != "web" {
		t.Fatalf("a folder of the repository: %+v", status.Last)
	}
	missing(t, filepath.Join(dir, "public_html/shop/README.md"))

	// Another folder on the website: the old files stay, and are no longer
	// the deploy's to remove.
	connectGit(t, home, source("public_html/new", "web"))
	r.commit("Second", map[string]string{"web/more.php": "more", "-web/index.php": ""})
	if run := deployGit(t, home, false).Run; run.Added != 1 || run.Removed != 0 {
		t.Errorf("the first deploy into another folder: %+v", run)
	}
	if content(t, filepath.Join(dir, "public_html/shop/index.php")) != "web" {
		t.Error("the files of the old folder were touched")
	}

	for folder, code := range map[string]string{"missing": ErrGitNoFolder, "file": ErrGitNoFolder} {
		connectGit(t, home, source("public_html/new", folder))
		a, _ := call(t, home, Request{Op: OpGitDeploy}, nil)
		wantError(t, a, code)
	}
	connectGit(t, home, source("not/there", "web"))
	a, _ := call(t, home, Request{Op: OpGitDeploy}, nil)
	wantError(t, a, ErrNotFound)
	missing(t, filepath.Join(dir, "not"))
	// A file where the website folder should be, or on the way to it.
	for _, into := range []string{"public_html/index.html", "public_html/index.html/shop"} {
		connectGit(t, home, source(into, "web"))
		a, _ = call(t, home, Request{Op: OpGitDeploy}, nil)
		wantError(t, a, ErrGitInto)
	}
	other := source("public_html", "web")
	other.Branch = "nobody"
	connectGit(t, home, other)
	a, _ = call(t, home, Request{Op: OpGitDeploy}, nil)
	wantError(t, a, ErrGitNoBranch)
}

func TestGitDeployNamesWhatItLeavesOut(t *testing.T) {
	r := newRepo(t)
	sub := newBareCommit(t)
	r.commit("First", map[string]string{"index.php": "x", ".gitattributes": "# lfs\n*.psd filter=lfs diff=lfs merge=lfs -text\n"})
	r.git("-c", "protocol.file.allow=always", "submodule", "--quiet", "add", sub, "part")
	r.commit("With a part", nil)
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	run := deployGit(t, home, false).Run
	if !run.Placed || run.Submodules != 1 || !run.LFS {
		t.Errorf("run %+v", run)
	}
	if _, err := os.Stat(filepath.Join(dir, "public_html/part/file.txt")); err == nil {
		t.Error("a submodule's files came along")
	}
	// The next deploy is not confused by the submodule.
	r.commit("More", map[string]string{"index.php": "y"})
	if run = deployGit(t, home, false).Run; !run.Placed || run.Changed != 1 {
		t.Errorf("run %+v", run)
	}
}

func newBareCommit(t *testing.T) string {
	t.Helper()
	r := &gitRepo{t: t, dir: t.TempDir()}
	r.git("init", "--quiet", "--initial-branch=main")
	r.commit("Part", map[string]string{"file.txt": "part"})
	return r.dir
}

// A hook, a filter or a setting that a repository or the website's own
// files bring along is not run by a deploy.
func TestGitDeployRunsNothingOfTheRepository(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "x", ".gitattributes": "*.php filter=evil\n", ".gitconfig": "[filter \"evil\"]\n smudge = touch /ran\n"})
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	ran := filepath.Join(t.TempDir(), "ran")
	script := "#!/bin/sh\ntouch " + ran + "\n"
	write(t, filepath.Join(dir, ".gitconfig"), "[core]\n\thooksPath = "+dir+"/hooks\n[filter \"evil\"]\n\tsmudge = touch "+ran+"\n", 0o644)
	for _, h := range []string{"hooks/post-checkout", "hooks/reference-transaction", "hooks/post-index-change"} {
		write(t, filepath.Join(dir, h), script, 0o755)
	}
	if !deployGit(t, home, false).Run.Placed {
		t.Fatal("not placed")
	}
	missing(t, ran)
}

// A deploy that names the commit it is not for does nothing while that is
// the branch's newest, and deploys as any other once there is a newer one.
func TestGitDeployUnless(t *testing.T) {
	r := newRepo(t)
	first := r.commit("First", map[string]string{"index.php": "one"})
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	page := filepath.Join(dir, "public_html/index.php")
	deploy := func(unless string) GitRun {
		t.Helper()
		a, _ := call(t, home, Request{Op: OpGitDeploy, Unless: unless}, nil)
		if a.Error != "" {
			t.Fatalf("deploy: %+v", a)
		}
		return *a.Git.Run
	}
	if run := deploy(first); !run.Same || run.Placed || run.Commit != first {
		t.Fatalf("nothing new: %+v", run)
	}
	missing(t, page)
	if run := deploy(strings.Repeat("0", 40)); run.Same || !run.Placed || run.Commit != first || content(t, page) != "one" {
		t.Fatalf("the first deploy: %+v", run)
	}
	// Not even a file that was changed on the website is looked at.
	write(t, page, "changed here", 0o644)
	if run := deploy(first); !run.Same || run.Edited != 0 {
		t.Fatalf("nothing new, with a changed file: %+v", run)
	}
	second := r.commit("Second", map[string]string{"index.php": "two"})
	if run := deploy(first); run.Placed || run.Edited != 1 || run.Commit != second || content(t, page) != "changed here" {
		t.Fatalf("a new commit over a changed file: %+v", run)
	}
	if run := deploy(second); !run.Same {
		t.Fatalf("the commit that waits: %+v", run)
	}
	write(t, page, "one", 0o644)
	if run := deploy(first); !run.Placed || run.Changed != 1 || content(t, page) != "two" {
		t.Fatalf("the new commit: %+v", run)
	}
	r.git("branch", "-m", "main", "other")
	a, _ := call(t, home, Request{Op: OpGitDeploy, Unless: second}, nil)
	wantError(t, a, ErrGitNoBranch)
}

func TestGitDeployOneAtATimeAndAfterACrash(t *testing.T) {
	wait := gitLockWait
	gitLockWait = 0
	t.Cleanup(func() { gitLockWait = wait })
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "x"})
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	held, err := os.OpenFile(filepath.Join(dir, GitFolder, "lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	for _, req := range []Request{{Op: OpGitDeploy}, {Op: OpGitConnect, Git: source("public_html", "")}, {Op: OpGitDisconnect}} {
		a, _ := call(t, home, req, nil)
		wantError(t, a, ErrGitBusy)
	}
	if a, _ := call(t, home, Request{Op: OpGitStatus}, nil); a.Error != "" || !a.Git.Connected {
		t.Errorf("the settings do not show during a deploy: %+v", a)
	}
	// One that ends soon, as a look for new commits does, is waited for.
	gitLockWait = 30 * time.Second
	time.AfterFunc(300*time.Millisecond, func() { _ = syscall.Flock(int(held.Fd()), syscall.LOCK_UN) })
	deployGit(t, home, false)
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	deployGit(t, home, false)
	// What a git leaves that was ended half way.
	left := []string{"index.lock", "shallow.lock", "refs/sifruno/deploy.lock", "refs/sifruno/placing.lock", "objects/pack/tmp_pack_abc123", "objects/pack/pack-1.keep"}
	for _, stale := range left {
		write(t, filepath.Join(dir, GitFolder, "repo.git", stale), "", 0o600)
	}
	r.commit("Second", map[string]string{"index.php": "y"})
	if run := deployGit(t, home, false).Run; !run.Placed || run.Changed != 1 {
		t.Errorf("after a crash: %+v", run)
	}
	for _, stale := range left {
		missing(t, filepath.Join(dir, GitFolder, "repo.git", stale))
	}
}

// The answer to a question counts for the files it named and no other.
func TestGitDeployAsksAgain(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "repo", "other.php": "repo"})
	dir, home := newHome(t)
	web := filepath.Join(dir, "public_html")
	write(t, filepath.Join(web, "index.php"), "mine", 0o644)
	write(t, filepath.Join(web, "config.php"), "secrets", 0o644)
	connectGit(t, home, source("public_html", ""))
	asked := deployGit(t, home, false).Run
	answer := func(q string) GitRun {
		t.Helper()
		a, _ := call(t, home, Request{Op: OpGitDeploy, Replace: q}, nil)
		if a.Error != "" {
			t.Fatalf("deploy: %+v", a)
		}
		return *a.Git.Run
	}
	// The repository gains a file that the website has as its own.
	r.commit("Second", map[string]string{"config.php": "from git"})
	again := answer(asked.Question)
	if again.Placed || again.Question == asked.Question || !slices.Equal(again.TakenNames, []string{"config.php", "index.php"}) || content(t, filepath.Join(web, "config.php")) != "secrets" {
		t.Fatalf("a file that the question did not name: %+v", again)
	}
	if run := answer(again.Question); !run.Placed || run.Taken != 2 || content(t, filepath.Join(web, "config.php")) != "from git" {
		t.Fatalf("the second question: %+v", run)
	}
	// Another file is changed on the website after the question.
	write(t, filepath.Join(web, "index.php"), "changed", 0o644)
	r.commit("Third", map[string]string{"new.php": "new"})
	asked = deployGit(t, home, false).Run
	write(t, filepath.Join(web, "other.php"), "changed too", 0o644)
	if run := answer(asked.Question); run.Placed || run.Edited != 2 || content(t, filepath.Join(web, "other.php")) != "changed too" {
		t.Fatalf("another changed file: %+v", run)
	}
}

// A submodule is left out, but git makes a folder for it: what the website
// has at that path is asked about like at a file's, and what the folder holds
// is not looked at.
func TestGitDeploySubmodulePaths(t *testing.T) {
	r := newRepo(t)
	sub := newBareCommit(t)
	r.commit("First", map[string]string{"index.php": "x"})
	r.git("-c", "protocol.file.allow=always", "submodule", "--quiet", "add", sub, "part")
	r.git("-c", "protocol.file.allow=always", "submodule", "--quiet", "add", sub, "in/part")
	r.commit("With parts", nil)
	dir, home := newHome(t)
	web := filepath.Join(dir, "public_html")
	outside := t.TempDir()
	write(t, filepath.Join(web, "part"), "a file of the website's own", 0o644)
	if err := os.Symlink(outside, filepath.Join(web, "in")); err != nil {
		t.Fatal(err)
	}
	connectGit(t, home, source("public_html", ""))
	a, _ := call(t, home, Request{Op: OpGitDeploy}, nil)
	wantError(t, a, ErrIsLink)
	if err := os.Remove(filepath.Join(web, "in")); err != nil {
		t.Fatal(err)
	}
	if run := deployGit(t, home, false).Run; run.Placed || !slices.Equal(run.TakenNames, []string{"part"}) || content(t, filepath.Join(web, "part")) != "a file of the website's own" {
		t.Fatalf("a file at a submodule's path: %+v", run)
	}
	if run := deployGit(t, home, true).Run; !run.Placed || run.Taken != 1 {
		t.Fatalf("told to replace: %+v", run)
	}
	// The owner fills the folder with a clone of its own, at another commit.
	clone := &gitRepo{t: t, dir: filepath.Join(web, "part")}
	clone.git("init", "--quiet", "--initial-branch=main")
	clone.commit("Other", map[string]string{"mine.txt": "mine"})
	r.commit("Next", map[string]string{"index.php": "y"})
	if run := deployGit(t, home, false).Run; !run.Placed || run.Changed != 1 || content(t, filepath.Join(web, "part/mine.txt")) != "mine" {
		t.Fatalf("a filled submodule: %+v", run)
	}
}

// startPlacing leaves the website's repository as a deploy of the branch's
// newest commit does that is ended before it writes the first file.
func startPlacing(r *gitRepo, home string) *gitRepo {
	r.t.Helper()
	half := &gitRepo{t: r.t, dir: filepath.Join(home, GitFolder, "repo.git")}
	half.git("-c", "protocol.file.allow=always", "fetch", "--quiet", "--depth=1", "file://"+r.dir, "+refs/heads/main:refs/sifruno/deploy")
	half.git("update-ref", gitPlacing, "refs/sifruno/deploy^{tree}")
	return half
}

// A deploy that was ended while it put files in place: the next one knows
// them as Git's, also when the branch went on meanwhile, and asks only about
// the website's own.
func TestGitDeployAfterHalfADeploy(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "one", "same.php": "same"})
	dir, home := newHome(t)
	web := filepath.Join(dir, "public_html")
	connectGit(t, home, source("public_html", ""))
	deployGit(t, home, false)
	r.commit("Second", map[string]string{"index.php": "two", "new.php": "new in two", "page.txt": "a\nb\n", "large.php": strings.Repeat("large ", 1000), ".gitattributes": "*.txt text eol=crlf\n", "own.php": "git's"})
	half := startPlacing(r, dir)
	write(t, filepath.Join(web, ".gitattributes"), "*.txt text eol=crlf\n", 0o644)
	write(t, filepath.Join(web, "index.php"), "two", 0o644)
	write(t, filepath.Join(web, "page.txt"), "a\r\nb\r\n", 0o644)
	write(t, filepath.Join(web, "large.php"), "large large lar", 0o644)
	write(t, filepath.Join(web, "own.php"), "the website's", 0o644)
	r.commit("Third", map[string]string{"index.php": "three", "page.txt": "c\n", "large.php": "small now"})
	run := deployGit(t, home, false).Run
	if run.Placed || !slices.Equal(run.TakenNames, []string{"own.php"}) || run.Edited != 0 {
		t.Fatalf("after half a deploy: %+v", run)
	}
	if err := os.Remove(filepath.Join(web, "own.php")); err != nil {
		t.Fatal(err)
	}
	if run = deployGit(t, home, false).Run; !run.Placed || run.Changed != 1 || content(t, filepath.Join(web, "index.php")) != "three" || content(t, filepath.Join(web, "page.txt")) != "c\r\n" || content(t, filepath.Join(web, "large.php")) != "small now" {
		t.Fatalf("the rest of it: %+v", run)
	}
	// Finished: what is changed on the website from now on is its own.
	write(t, filepath.Join(web, "index.php"), "two", 0o644)
	if run = deployGit(t, home, false).Run; run.Placed || run.Edited != 1 {
		t.Fatalf("a change after it finished: %+v", run)
	}
	// What half a deploy left in one folder says nothing about another.
	half.git("update-ref", gitPlacing, "refs/sifruno/deploy^{tree}")
	connectGit(t, home, source("public_html/shop", ""))
	if left := half.git("for-each-ref", gitPlacing); left != "" {
		t.Errorf("still placing: %s", left)
	}
}

// What an ended deploy put there and the next commit does not have goes, and
// with it the folder that is empty then. A file the owner changed since, or
// one behind a link of theirs, stays.
func TestGitDeployRemovesWhatHalfADeployLeft(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "one"})
	dir, home := newHome(t)
	web := filepath.Join(dir, "public_html")
	connectGit(t, home, source("public_html", ""))
	deployGit(t, home, false)
	r.commit("Second", map[string]string{"debug.php": "secrets", "media/big/video.mp4": strings.Repeat("v", 1000), "media/kept.txt": "kept", "notes.txt": "notes", "linked/page.php": "page", "never.php": "not written"})
	half := startPlacing(r, dir)
	write(t, filepath.Join(web, "debug.php"), "secrets", 0o644)
	write(t, filepath.Join(web, "media/big/video.mp4"), strings.Repeat("v", 400), 0o644)
	write(t, filepath.Join(web, "media/kept.txt"), "kept", 0o644)
	write(t, filepath.Join(web, "notes.txt"), "the owner's", 0o644)
	write(t, filepath.Join(web, "other/page.php"), "page", 0o644)
	if err := os.Symlink("other", filepath.Join(web, "linked")); err != nil {
		t.Fatal(err)
	}
	r.git("rm", "--quiet", "debug.php", "media/big/video.mp4", "notes.txt", "linked/page.php", "never.php")
	r.commit("Third", map[string]string{"index.php": "three"})
	if run := deployGit(t, home, false).Run; !run.Placed || run.Removed != 2 || run.Changed != 1 {
		t.Fatalf("the next deploy: %+v", run)
	}
	missing(t, filepath.Join(web, "debug.php"))
	missing(t, filepath.Join(web, "media/big"))
	for name, want := range map[string]string{"index.php": "three", "media/kept.txt": "kept", "notes.txt": "the owner's", "other/page.php": "page"} {
		if got := content(t, filepath.Join(web, name)); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if left := half.git("for-each-ref", gitPlacing); left != "" {
		t.Errorf("still placing: %s", left)
	}
}

// A deploy without a person goes on after half a deploy also when the branch
// is back at the commit before it, and never takes a file that the owner may
// have cut short.
func TestGitDeployUnlessAfterHalfADeploy(t *testing.T) {
	r := newRepo(t)
	first := r.commit("First", map[string]string{"index.php": "one", ".htaccess": "deny", "conf.php": "configuration"})
	dir, home := newHome(t)
	web := filepath.Join(dir, "public_html")
	connectGit(t, home, source("public_html", ""))
	deployGit(t, home, false)
	r.commit("Second", map[string]string{"index.php": "two", "new.php": "new"})
	startPlacing(r, dir)
	write(t, filepath.Join(web, "index.php"), "two", 0o644)
	write(t, filepath.Join(web, "new.php"), "ne", 0o644)
	r.git("reset", "--quiet", "--hard", first)
	unless := func() GitRun {
		t.Helper()
		a, _ := call(t, home, Request{Op: OpGitDeploy, Unless: first}, nil)
		if a.Error != "" {
			t.Fatalf("deploy: %+v", a)
		}
		return *a.Git.Run
	}
	run := unless()
	if run.Same || !run.Placed || run.Changed != 0 || content(t, filepath.Join(web, "index.php")) != "one" {
		t.Fatalf("back at the first commit: %+v", run)
	}
	if run = unless(); !run.Same {
		t.Fatalf("once it is whole: %+v", run)
	}

	// Half a deploy again. One file cut short is the one it was writing when
	// a person asks, and more than one are the owner's work.
	startPlacing(r, dir)
	write(t, filepath.Join(web, ".htaccess"), "", 0o644)
	if run = unless(); run.Placed || !slices.Equal(run.EditedNames, []string{".htaccess"}) {
		t.Fatalf("an emptied file, without a person: %+v", run)
	}
	write(t, filepath.Join(web, "conf.php"), "conf", 0o644)
	if run = *deployGit(t, home, false).Run; run.Placed || run.Edited != 2 {
		t.Fatalf("two files cut short: %+v", run)
	}
	write(t, filepath.Join(web, "conf.php"), "configuration", 0o644)
	if run = *deployGit(t, home, false).Run; !run.Placed || content(t, filepath.Join(web, ".htaccess")) != "deny" {
		t.Fatalf("one file cut short: %+v", run)
	}
}

// A record of half a deploy that names a tree which is gone is dropped.
func TestGitDeployAfterItsRecordIsDamaged(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "one"})
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	deployGit(t, home, false)
	write(t, filepath.Join(dir, GitFolder, "repo.git", gitPlacing), strings.Repeat("1", 40)+"\n", 0o644)
	r.commit("Second", map[string]string{"index.php": "two"})
	if run := deployGit(t, home, false).Run; !run.Placed || run.Changed != 1 {
		t.Fatalf("with a damaged record: %+v", run)
	}
	missing(t, filepath.Join(dir, GitFolder, "repo.git", gitPlacing))
}

// The website's user can put a pipe where a private file belongs, which
// answers nobody who opens it.
func TestGitPrivateFilesThatArePipes(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "one"})
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	pipe := func(name string) {
		t.Helper()
		p := filepath.Join(dir, GitFolder, name)
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := unix.Mkfifo(p, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{gitSettings, "key.pub"} {
		pipe(name)
		if a, _ := call(t, home, Request{Op: OpGitStatus}, nil); a.Error != "" || a.Git.Connected {
			t.Errorf("%s is a pipe: %+v", name, a)
		}
		a, _ := call(t, home, Request{Op: OpGitDeploy}, nil)
		wantError(t, a, ErrGitNotConnected)
		pipe(name + ".new")
		connectGit(t, home, source("public_html", ""))
	}
	if !deployGit(t, home, false).Run.Placed {
		t.Error("not deployed after connecting again")
	}
	connectGit(t, home, &GitSource{URL: "git@git.example.com:a/b.git", Branch: "main", Into: "public_html"})
	pipe("known_hosts")
	if a, _ := call(t, home, Request{Op: OpGitStatus}, nil); a.Error != "" || !a.Git.Connected || a.Git.HostKey != "" {
		t.Errorf("known_hosts is a pipe: %+v", a)
	}
}

// Git names every ref that ends as the asked one does.
func TestGitRefCommit(t *testing.T) {
	old, tip := strings.Repeat("1", 40), strings.Repeat("2", 40)
	said := old + "\trefs/heads/a/refs/heads/main\n" + tip + "\trefs/heads/main\n"
	if got := refCommit(said, "refs/heads/main"); got != tip {
		t.Errorf("the branch's commit: %q", got)
	}
	if got := refCommit(said, "refs/heads/other"); got != "" {
		t.Errorf("a branch that is not there: %q", got)
	}
}

// Names that git never writes: refused before anything changes, by name.
func TestGitDeployRefusesNamesOfGitsOwn(t *testing.T) {
	r := newRepo(t)
	first := r.commit("First", map[string]string{"index.php": "x"})
	blob := r.git("rev-parse", "HEAD:index.php")
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	tree := func(line string) string {
		t.Helper()
		cmd := exec.Command(gitProgram, "mktree")
		cmd.Dir, cmd.Stdin = r.dir, strings.NewReader(line+"\n")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("mktree: %v", err)
		}
		return strings.TrimSpace(string(out))
	}
	for name, root := range map[string]string{
		".git/config": tree("040000 tree " + tree("100644 blob "+blob+"\tconfig") + "\t.git"),
		"../config":   tree("040000 tree " + tree("100644 blob "+blob+"\tconfig") + "\t.."),
		"git~1":       tree("100644 blob " + blob + "\tgit~1"),
	} {
		r.git("update-ref", "refs/heads/main", r.git("commit-tree", "-m", "Odd", root))
		a, _ := call(t, home, Request{Op: OpGitDeploy}, nil)
		wantError(t, a, ErrGitBadName)
		if a.Detail != name {
			t.Errorf("%s: %+v", name, a)
		}
		missing(t, filepath.Join(dir, "public_html", name))
	}
	// Renamed in the repository, the next deploy works.
	r.git("update-ref", "refs/heads/main", first)
	if !deployGit(t, home, false).Run.Placed {
		t.Error("not placed after the name was corrected")
	}
}

// A fetch that would fill the disk is not started, and one that brings more
// than a deploy takes is ended; neither leaves what it wrote.
func TestGitFetchKeepsToTheDisk(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "x"})
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	real := fstatfs
	t.Cleanup(func() { fstatfs = real })
	fstatfs = func(fd int, st *unix.Statfs_t) error {
		err := real(fd, st)
		st.Bavail = 1
		return err
	}
	a, _ := call(t, home, Request{Op: OpGitDeploy}, nil)
	wantError(t, a, ErrNoSpace)
	fstatfs = real

	program, limit := gitProgram, maxGitFetch
	t.Cleanup(func() { gitProgram, maxGitFetch = program, limit })
	maxGitFetch = 1000
	script := filepath.Join(t.TempDir(), "git")
	write(t, script, "#!/bin/sh\ncase \"$*\" in *' fetch '*) head -c 5000 /dev/zero > \"$GIT_DIR/objects/pack/tmp_pack_x\"; exec sleep 60;; esac\nexec "+program+" \"$@\"\n", 0o755)
	gitProgram = script
	began := time.Now()
	a, _ = call(t, home, Request{Op: OpGitDeploy}, nil)
	wantError(t, a, ErrTooLarge)
	if time.Since(began) > 30*time.Second {
		t.Error("the fetch was not ended")
	}
	missing(t, filepath.Join(dir, GitFolder, "repo.git/objects/pack/tmp_pack_x"))
	gitProgram, maxGitFetch = program, limit
	if !deployGit(t, home, false).Run.Placed {
		t.Error("the next deploy does not work")
	}
}

// Connecting again helps when the key was kept at the first deploy, not when
// it is one that this version knows.
func TestGitHostRefusal(t *testing.T) {
	for host, want := range map[string]string{"github.com": ErrGitPinnedKey, "git.example.com": ErrGitHostKey} {
		var refused *gitFail
		if err := hostRefusal(gitRefuse(ErrGitHostKey), host, ""); !errors.As(err, &refused) || refused.code != want {
			t.Errorf("%s: %v", host, err)
		}
	}
	if err := hostRefusal(gitRefuse(ErrGitAccess), "github.com", ""); err.Error() != gitRefuse(ErrGitAccess).Error() {
		t.Error(err)
	}
}

// The website's user can write everything in the folder: what it writes
// there is checked like a request.
func TestGitSettingsOfTheWebsitesOwnUser(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "x"})
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	settings := filepath.Join(dir, GitFolder, "settings.json")
	for _, raw := range []string{
		"", "{", `{"source":{"url":"ext::sh -c id","branch":"main","into":"public_html"}}`, `{"source":{"url":"https://git.example.com/a","branch":"--upload-pack=id","into":"public_html"}}`,
		`{"source":{"url":"https://git.example.com/a","branch":"main","into":"../other"}}`, `{"source":{"url":"https://git.example.com/a","branch":"main","into":"` + LockedFolder + `"}}`,
	} {
		write(t, settings, raw, 0o600)
		if a, _ := call(t, home, Request{Op: OpGitStatus}, nil); a.Error != "" || a.Git.Connected {
			t.Errorf("settings %q answer %+v", raw, a)
		}
		a, _ := call(t, home, Request{Op: OpGitDeploy}, nil)
		wantError(t, a, ErrGitNotConnected)
	}
	write(t, settings, `{"source":{"url":"https://git.example.com/a","branch":"main","into":"public_html"},"last":{"commit":"x"}}`, 0o600)
	if a, _ := call(t, home, Request{Op: OpGitStatus}, nil); a.Error != "" || !a.Git.Connected || a.Git.Last != nil {
		t.Errorf("a last deploy that does not read: %+v", a)
	}
	// A setting in the bare repository that would run a program is not
	// followed for the transfer.
	deployGit(t, home, false)
}

func TestGitSaid(t *testing.T) {
	for text, code := range map[string]string{
		"fatal: couldn't find remote ref refs/heads/x": ErrGitNoBranch,
		"git@github.com: Permission denied (publickey).\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists.": ErrGitKeyRefused,
		"ERROR: Repository not found.\nfatal: Could not read from remote repository.":                                                                                                      ErrGitAccess,
		"fatal: could not read Username for 'https://github.com': terminal prompts disabled":                                                                                               ErrGitAccess,
		"remote: Not Found\nfatal: repository 'https://example.com/x/' not found":                                                                                                          ErrGitAccess,
		"fatal: unable to access 'https://x.example/': Could not resolve host: x.example":                                                                                                  ErrGitUnreachable,
		"ssh: connect to host git.example.com port 22: Connection timed out\nfatal: Could not read from remote repository.":                                                                ErrGitUnreachable,
		"fatal: unable to access 'https://x.example/': The requested URL returned error: 503":                                                                                              ErrGitHostError,
		"fatal: unable to access 'https://x.example/': The requested URL returned error: 429":                                                                                              ErrGitHostError,
		"fatal: unable to access 'https://x.example/': SSL certificate problem: self-signed certificate":                                                                                   ErrGitCertificate,
		"Host key verification failed.\nfatal: Could not read from remote repository.":                                                                                                     ErrGitHostKey,
		"error: git-remote-https died of signal 9":                                                                                                                                         ErrGitMemory,
		"error: unable to write file x: Disk quota exceeded":                                                                                                                               ErrQuota,
		"error: file write error: No space left on device":                                                                                                                                 ErrNoSpace,
		"fatal: something new": ErrGitFailed,
	} {
		if got := gitSaid(text); got != code {
			t.Errorf("%q is %s, want %s", text, got, code)
		}
	}
	if got := gitLine("one\r\n\ttwo \x1b[31mred\u202e\n\n"); got != "one | two ?[31mred?" {
		t.Errorf("gitLine: %q", got)
	}
	if got := gitLine(strings.Repeat("long line ", 200) + "\nthe last line"); got != "the last line" {
		t.Errorf("gitLine of a long text: %q", got)
	}
	if got := cutText(strings.Repeat("é", 300), 200); len(got) > 200 || !strings.HasSuffix(got, "...") || strings.Contains(got, "\ufffd") {
		t.Errorf("cutText: %q", got)
	}
}

func TestGitSSHCommand(t *testing.T) {
	dir, _ := newHome(t)
	j := &gitJob{home: dir, dir: filepath.Join(dir, GitFolder)}
	defer j.close()
	if err := j.open(true); err != nil {
		t.Fatal(err)
	}
	pinned, err := j.sshCommand("github.com", "")
	if err != nil || !strings.Contains(pinned, "StrictHostKeyChecking=yes") || !strings.Contains(pinned, "/pinned_hosts'") {
		t.Errorf("github.com: %q %v", pinned, err)
	}
	if got := content(t, filepath.Join(dir, GitFolder, "pinned_hosts")); got != "github.com ssh-ed25519 "+pinnedHosts["github.com"]+"\n" {
		t.Errorf("pinned_hosts: %q", got)
	}
	other, err := j.sshCommand("git.example.com", "")
	if err != nil || !strings.Contains(other, "StrictHostKeyChecking=accept-new") || !strings.Contains(other, "/known_hosts'") {
		t.Errorf("another host: %q %v", other, err)
	}
	if elsewhere, _ := j.sshCommand("github.com", "2222"); strings.Contains(elsewhere, "pinned_hosts") {
		t.Error("another port of a pinned host uses its key")
	}
	j.dir = "/home/a b';id"
	if _, err := j.sshCommand("git.example.com", ""); err == nil {
		t.Error("a home that does not fit in the command is taken")
	}
	// The fingerprints that GitHub, GitLab and Bitbucket publish.
	for host, want := range map[string]string{
		"github.com":    "SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU",
		"gitlab.com":    "SHA256:eUXGGm1YGsMAS7vkcx6JOJdOGHPem5gQp4taiCfCLB8",
		"bitbucket.org": "SHA256:ybgmFkzwOSotHTHLJgHO0QN8L0xErw6vd0VhFA9m3SM",
	} {
		if got := j.hostKey("git@" + host + ":owner/repo"); got != want {
			t.Errorf("%s: %s, want %s", host, got, want)
		}
	}
}

// moveTo points the website's Git deploys at another folder and deploys.
func moveTo(t *testing.T, home *os.File, into string) GitStatus {
	t.Helper()
	connectGit(t, home, source(into, ""))
	return deployGit(t, home, false)
}

// prune is Git's own cleaning with nothing spared, as an automatic one here.
func prune(r *gitRepo, home string) {
	r.git("--git-dir="+filepath.Join(home, GitFolder, "repo.git"), "gc", "--quiet", "--prune=now")
}

// TestGitDeployReturnsToAFolder: coming back to a folder asks nothing about
// the files Git itself put there, and brings it up to date as any deploy.
func TestGitDeployReturnsToAFolder(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "one", "old.php": "old", "lib/a.php": "a"})
	dir, home := newHome(t)
	web := filepath.Join(dir, "public_html")
	write(t, filepath.Join(web, "mine.txt"), "mine", 0o644)
	connectGit(t, home, source("public_html", ""))
	deployGit(t, home, false)

	r.commit("Second", map[string]string{"index.php": "two"})
	if status := moveTo(t, home, "public_html/shop"); !status.Run.Placed {
		t.Fatalf("into the subfolder: %+v", status.Run)
	}
	r.commit("Third", map[string]string{"index.php": "three", "new.php": "new", "-old.php": "", "-lib": ""})
	deployGit(t, home, false)
	prune(r, dir)

	status := moveTo(t, home, "public_html")
	if run := status.Run; !run.Placed || run.Taken+run.Edited != 0 || run.Added != 1 || run.Changed != 1 || run.Removed != 2 {
		t.Fatalf("back in the first folder: %+v", run)
	}
	if content(t, filepath.Join(web, "index.php")) != "three" || content(t, filepath.Join(web, "new.php")) != "new" || content(t, filepath.Join(web, "mine.txt")) != "mine" {
		t.Error("the folder is not as the third commit and the website's own file")
	}
	missing(t, filepath.Join(web, "old.php"))
	missing(t, filepath.Join(web, "lib"))
	// And back again, to the subfolder.
	if status = moveTo(t, home, "public_html/shop"); !status.Run.Placed || status.Run.Taken+status.Run.Edited != 0 {
		t.Fatalf("back in the subfolder: %+v", status.Run)
	}
	a, _ := call(t, home, Request{Op: OpGitDisconnect}, nil)
	if a.Error != "" {
		t.Fatalf("disconnect: %+v", a)
	}
	missing(t, filepath.Join(dir, GitFolder))
}

func TestGitDeployReturnsToAFolderWithAnEditedFile(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "one", "a.txt": "a"})
	dir, home := newHome(t)
	web := filepath.Join(dir, "public_html")
	connectGit(t, home, source("public_html", ""))
	deployGit(t, home, false)
	moveTo(t, home, "public_html/shop")
	write(t, filepath.Join(web, "index.php"), "changed here", 0o644)
	status := moveTo(t, home, "public_html")
	if run := status.Run; run.Placed || run.Taken != 0 || run.Edited != 1 || !slices.Equal(run.EditedNames, []string{"index.php"}) {
		t.Fatalf("a file edited while the folder was left: %+v", run)
	}
	if content(t, filepath.Join(web, "index.php")) != "changed here" {
		t.Error("the edited file was replaced without asking")
	}
}

// A kept list whose objects are gone is not used: its files are asked about.
func TestGitDeployReturnsWithoutItsObjects(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "one"})
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	deployGit(t, home, false)
	moveTo(t, home, "public_html/shop")
	r.commit("Second", map[string]string{"index.php": "two"})
	deployGit(t, home, false)
	refs := filepath.Join(dir, GitFolder, "repo.git", "refs", "sifruno", "kept")
	if err := os.RemoveAll(refs); err != nil {
		t.Fatal(err)
	}
	prune(r, dir)
	status := moveTo(t, home, "public_html")
	if run := status.Run; run.Placed || run.Taken != 1 || run.Edited != 0 {
		t.Fatalf("back without the objects: %+v", run)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, GitFolder, gitKept, "*-"+keptKey("public_html"))); len(left) != 0 {
		t.Errorf("the unusable list is still kept: %q", left)
	}
}

// Only the newest maxGitKept folders' lists are kept.
func TestGitDeployKeepsAFewFolders(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "one"})
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	deployGit(t, home, false)
	for i := range maxGitKept + 1 {
		moveTo(t, home, fmt.Sprintf("public_html/s%d", i))
		if i == 3 {
			// What a job leaves that ended between the ref and the index.
			refs := filepath.Join(dir, GitFolder, "repo.git", "refs", "sifruno", "kept")
			tree, err := os.ReadFile(filepath.Join(refs, keptKey("public_html")))
			if err := errors.Join(err, os.WriteFile(filepath.Join(refs, keptKey("gone")), tree, 0600)); err != nil {
				t.Fatal(err)
			}
		}
	}
	lists, _ := os.ReadDir(filepath.Join(dir, GitFolder, gitKept))
	refs, _ := os.ReadDir(filepath.Join(dir, GitFolder, "repo.git", "refs", "sifruno", "kept"))
	if len(lists) != maxGitKept || len(refs) != maxGitKept {
		t.Fatalf("%d lists and %d refs are kept, want %d", len(lists), len(refs), maxGitKept)
	}
	r.commit("Second", map[string]string{"index.php": "two"})
	if status := moveTo(t, home, "public_html/s1"); !status.Run.Placed {
		t.Fatalf("a folder still kept: %+v", status.Run)
	}
	if status := moveTo(t, home, "public_html"); status.Run.Placed || status.Run.Taken != 1 {
		t.Fatalf("the oldest folder: %+v", status.Run)
	}
}

// The same with the ref still there and one file's object gone.
func TestGitDeployReturnsWithoutOneObject(t *testing.T) {
	r := newRepo(t)
	r.commit("First", map[string]string{"index.php": "one"})
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	deployGit(t, home, false)
	moveTo(t, home, "public_html/shop")
	// Loose objects, so that one of them can be taken away.
	bare := filepath.Join(dir, GitFolder, "repo.git")
	packs, _ := filepath.Glob(filepath.Join(bare, "objects/pack/*.pack"))
	for _, pack := range packs {
		raw := content(t, pack)
		if err := os.Remove(pack); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(strings.TrimSuffix(pack, ".pack") + ".idx")
		cmd := exec.Command(gitProgram, "--git-dir="+bare, "unpack-objects", "-q")
		cmd.Stdin = strings.NewReader(raw)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("unpack: %v %s", err, out)
		}
	}
	blob := blobName(strings.NewReader("one"), 3)
	if err := os.Remove(filepath.Join(bare, "objects", blob[:2], blob[2:])); err != nil {
		t.Fatal(err)
	}
	r.commit("Second", map[string]string{"index.php": "two"})
	if status := moveTo(t, home, "public_html"); status.Run.Placed || status.Run.Taken != 1 {
		t.Fatalf("back without one object: %+v", status.Run)
	}
}

// A command's output arrives through io.Copy, which prefers a writer's ReadFrom.
func TestGitOutputStopsAtItsLimit(t *testing.T) {
	out := &limitedBuffer{limit: 10}
	n, err := io.Copy(out, struct{ io.Reader }{strings.NewReader(strings.Repeat("x", 100<<10))})
	if err == nil || n > 10 || out.kept.Len() > 10 || !out.over {
		t.Fatalf("kept %d of %d bytes, %v", out.kept.Len(), n, err)
	}
}
