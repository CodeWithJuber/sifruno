//go:build linux

package sitefiles

import (
	"archive/zip"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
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
	if a.Error != "" || len(a.Git.Pulls.Open) != 1 || !reflect.DeepEqual(a.Git.Pulls.Open[0], GitPull{4, "feature/menu", branch, nil}) {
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

// gitSize is what the website's Git folder takes of its quota, without the
// archive of a pack.
func gitSize(t *testing.T, home string) (total int64) {
	t.Helper()
	dir := filepath.Join(home, GitFolder)
	if err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || path == filepath.Join(home, GitPackFile) {
			return err
		}
		info, err := e.Info()
		total += info.Size()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return total
}

// A pack fetches only what the website's own deploy does not have, and leaves
// nothing of it but the archive in the website's quota.
func TestGitPackFetchesTheDifferenceAndKeepsNone(t *testing.T) {
	r := newRepo(t)
	const large = 2 << 20
	all := noise(large + large/4)
	r.commit("First version", map[string]string{"index.html": "production", "photo.bin": all[:large]})
	r.git("checkout", "--quiet", "-b", "feature/menu")
	r.commit("New menu", map[string]string{"menu.bin": all[large:]})
	r.git("checkout", "--quiet", "main")
	dir, home := newHome(t)
	connectGit(t, home, source("public_html", ""))

	program, limit := gitProgram, maxGitPack
	t.Cleanup(func() { gitProgram, maxGitPack = program, limit })
	arrived := filepath.Join(t.TempDir(), "arrived")
	watch := filepath.Join(t.TempDir(), "git")
	write(t, watch, "#!/bin/sh\n"+program+" \"$@\" || exit $?\ncase \"$*\" in *' fetch '*) cat \"$GIT_DIR\"/objects/pack/*.pack | wc -c > "+arrived+";; esac\n", 0o755)
	gitProgram = watch
	fetched := func() int {
		n, err := strconv.Atoi(strings.TrimSpace(content(t, arrived)))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Before the first deploy there is nothing to leave out.
	a, _ := call(t, home, Request{Op: OpGitPack, Branch: "feature/menu"}, nil)
	if a.Error != "" || fetched() < large {
		t.Fatalf("the first pack: %+v, %d bytes", a, fetched())
	}
	deployGit(t, home, false)
	before := gitSize(t, dir)
	for range 2 {
		a, _ = call(t, home, Request{Op: OpGitPack, Branch: "feature/menu"}, nil)
		if a.Error != "" || a.Git.Pack.Files != 3 {
			t.Fatalf("pack: %+v %+v", a, a.Git)
		}
		if n := fetched(); n < large/4 || n > large/2 {
			t.Errorf("%d bytes were fetched for a difference of %d", n, large/4)
		}
		if after := gitSize(t, dir); after != before {
			t.Errorf("the website's Git folder went from %d to %d bytes", before, after)
		}
	}

	// One that was cut off by the system goes with the next Git job.
	write(t, filepath.Join(dir, GitFolder, "preview.git/objects/pack/tmp_pack_x"), "left", 0o600)
	a, _ = call(t, home, Request{Op: OpGitPulls}, nil)
	if a.Error != "" {
		t.Fatalf("pulls: %+v", a)
	}
	missing(t, filepath.Join(dir, GitFolder, "preview.git"))

	// A branch that sends more than a preview may have is stopped on the way.
	maxGitPack = 1000
	write(t, watch, "#!/bin/sh\ncase \"$*\" in *' fetch '*) head -c 5000 /dev/zero > \"$GIT_DIR/objects/pack/tmp_pack_x\"; exec sleep 60;; esac\nexec "+program+" \"$@\"\n", 0o755)
	began := time.Now()
	a, _ = call(t, home, Request{Op: OpGitPack, Branch: "feature/menu"}, nil)
	wantError(t, a, ErrTooLarge)
	if time.Since(began) > 30*time.Second {
		t.Error("the fetch was not ended")
	}
	if after := gitSize(t, dir); after != before {
		t.Errorf("a stopped pack left %d bytes", after-before)
	}
}

// An answer without the website's own branch says nothing about the others,
// and a list that is too long is not taken for too many files.
func TestGitPullsRefusesAListItCannotTrust(t *testing.T) {
	r, _ := pullRepo(t)
	_, home := newHome(t)
	connectGit(t, home, source("public_html", ""))
	program := gitProgram
	t.Cleanup(func() { gitProgram = program })
	// A little more than what is kept: had the bound no effect, the answer
	// would be another refusal, and the test no danger to the machine.
	long := filepath.Join(t.TempDir(), "git")
	write(t, long, "#!/bin/sh\ncase \"$*\" in *' ls-remote '*) yes refs | head -c 50000000; exit 0;; esac\nexec "+program+" \"$@\"\n", 0o755)
	gitProgram = long
	a, _ := call(t, home, Request{Op: OpGitPulls}, nil)
	wantError(t, a, ErrGitTooManyRefs)
	gitProgram = program

	r.git("checkout", "--quiet", "--detach")
	r.git("branch", "-D", "main")
	a, _ = call(t, home, Request{Op: OpGitPulls}, nil)
	wantError(t, a, ErrGitOwnBranch)
}
