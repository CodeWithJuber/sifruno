//go:build linux

package sitefiles

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/crypto/ssh"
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

func deployGit(t *testing.T, home *os.File, overwrite bool) GitStatus {
	t.Helper()
	a, _ := call(t, home, Request{Op: OpGitDeploy, Overwrite: overwrite}, nil)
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
	if run := status.Run; !run.Placed || run.Added+run.Changed+run.Removed != 0 {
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
	if status = deployGit(t, home, true); !status.Run.Placed || content(t, filepath.Join(web, "index.php")) != "repo" || status.Run.Taken != 1 || !slices.Equal(status.Run.TakenNames, []string{"index.php"}) {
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
	a, _ := call(t, home, Request{Op: OpGitDeploy, Overwrite: true}, nil)
	wantError(t, a, ErrIsAFolder)
	if a.Detail != "data" || content(t, filepath.Join(web, "data/own.txt")) != "own" {
		t.Fatalf("the folder was not left alone: %+v", a)
	}
	r.commit("Second", map[string]string{"-data": ""})

	// A link where the repository has a folder.
	if err := os.Symlink(outside, filepath.Join(web, "in")); err != nil {
		t.Fatal(err)
	}
	a, _ = call(t, home, Request{Op: OpGitDeploy, Overwrite: true}, nil)
	wantError(t, a, ErrIsLink)
	if content(t, filepath.Join(outside, "side.txt")) != "outside" {
		t.Fatal("a deploy wrote through a link")
	}
	if err := os.Remove(filepath.Join(web, "in")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(web, "in"), "a file", 0o644)
	a, _ = call(t, home, Request{Op: OpGitDeploy, Overwrite: true}, nil)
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
	a, _ = call(t, home, Request{Op: OpGitDeploy, Overwrite: true}, nil)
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
		wantError(t, a, ErrIsLink)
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

func TestGitDeployOneAtATimeAndAfterACrash(t *testing.T) {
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
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	deployGit(t, home, false)
	// What a git leaves that was ended half way.
	for _, stale := range []string{"index.lock", "shallow.lock", "refs/sifruno/deploy.lock"} {
		write(t, filepath.Join(dir, GitFolder, "repo.git", stale), "", 0o600)
	}
	r.commit("Second", map[string]string{"index.php": "y"})
	if run := deployGit(t, home, false).Run; !run.Placed || run.Changed != 1 {
		t.Errorf("after a crash: %+v", run)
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
