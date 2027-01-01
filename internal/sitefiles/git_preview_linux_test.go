//go:build linux

package sitefiles

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

// pullRepo is a repository with a branch, its pull request 4, and a fork's
// pull request 5, which is only a ref.
func pullRepo(t *testing.T) (*gitRepo, string) {
	t.Helper()
	r := newRepo(t)
	r.commit("First version", map[string]string{"index.html": "production", "web/index.html": "web"})
	r.git("checkout", "--quiet", "-b", "feature/menu")
	branch := r.commit("New menu", map[string]string{"index.html": "preview", "menu.html": "menu", ".gitattributes": "menu.html export-ignore\n"})
	r.git("update-ref", "refs/pull/4/head", branch)
	r.git("checkout", "--quiet", "--detach")
	fork := r.commit("A stranger's change", map[string]string{"index.html": "stranger"})
	r.git("update-ref", "refs/pull/5/head", fork)
	r.git("checkout", "--quiet", "main")
	return r, branch
}

func packedNames(t *testing.T, path string) map[string]bool {
	t.Helper()
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	names := map[string]bool{}
	for _, f := range z.File {
		names[f.Name] = true
	}
	return names
}

func TestGitPullsAndPackLeaveTheWebsiteAlone(t *testing.T) {
	_, branch := pullRepo(t)
	dir, home := newHome(t)
	a, _ := call(t, home, Request{Op: OpGitPulls}, nil)
	wantError(t, a, ErrGitNotConnected)
	connectGit(t, home, source("public_html", ""))
	before := deployGit(t, home, false)

	a, _ = call(t, home, Request{Op: OpGitPulls}, nil)
	if a.Error != "" || len(a.Git.Pulls.Open) != 1 || a.Git.Pulls.Open[0] != (GitPull{4, "feature/menu", branch}) {
		t.Fatalf("pulls: %+v %+v", a, a.Git)
	}
	a, _ = call(t, home, Request{Op: OpGitPack, Branch: "feature/menu"}, nil)
	if a.Error != "" || a.Git.Pack.Commit != branch || a.Git.Pack.Subject != "New menu" || a.Git.Pack.Files != 4 {
		t.Fatalf("pack: %+v %+v", a, a.Git)
	}
	packed := filepath.Join(dir, GitPackFile)
	if info, err := os.Stat(packed); err != nil || info.Size() != a.Git.Pack.Size || info.Mode().Perm() != 0o600 {
		t.Fatalf("the archive: %v %v", info, err)
	}
	// A preview has every file a deploy would put there, whatever the
	// repository says about archives.
	names := packedNames(t, packed)
	for _, want := range []string{"index.html", "menu.html", "web/index.html", ".gitattributes"} {
		if !names[want] {
			t.Errorf("%s is not in the archive: %v", want, names)
		}
	}

	if got := content(t, filepath.Join(dir, "public_html/index.html")); got != "production" {
		t.Errorf("the website serves %q", got)
	}
	missing(t, filepath.Join(dir, "public_html/menu.html"))
	again := deployGit(t, home, false)
	if r := again.Run; !r.Placed || r.Added+r.Changed+r.Removed+r.Restored+r.Taken+r.Edited != 0 || again.Last.Commit != before.Last.Commit {
		t.Errorf("the next deploy of the website: %+v", r)
	}
}

func TestGitPackTakesTheFolderAndRefusesAGoneBranch(t *testing.T) {
	r, _ := pullRepo(t)
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", "web"))
	a, _ := call(t, home, Request{Op: OpGitPack, Branch: "feature/menu"}, nil)
	if names := packedNames(t, filepath.Join(dir, GitPackFile)); a.Error != "" || len(names) != 1 || !names["index.html"] {
		t.Fatalf("pack of a folder: %+v %v", a, names)
	}
	r.git("branch", "-D", "feature/menu")
	a, _ = call(t, home, Request{Op: OpGitPack, Branch: "feature/menu"}, nil)
	wantError(t, a, ErrGitNoBranch)
	missing(t, filepath.Join(dir, GitPackFile))
}

func TestGitPackIsBounded(t *testing.T) {
	pullRepo(t)
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	old := maxGitPack
	t.Cleanup(func() { maxGitPack = old })
	maxGitPack = 10
	a, _ := call(t, home, Request{Op: OpGitPack, Branch: "feature/menu"}, nil)
	wantError(t, a, ErrTooLarge)
	missing(t, filepath.Join(dir, GitPackFile))
}
