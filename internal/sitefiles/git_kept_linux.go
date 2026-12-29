//go:build linux

package sitefiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"
)

// When the settings' folder changes, Git's index of the folder that is left
// is kept, so that coming back to it finds Git's own files there and asks
// nothing about them. A ref names each kept index's tree, so that Git's
// cleaning leaves its objects. Losing one costs a question, never a file:
// without an index every file there counts as the website's own.

const (
	// gitKept holds the indexes, each named after the time its folder was
	// left and a hash of the folder, never the folder's own text.
	gitKept    = "repo.git/kept"
	gitKeptRef = "refs/sifruno/kept/"
	// maxGitKept bounds them; the folder left longest ago goes first.
	maxGitKept = 8
	// gitKeptCopy is the index that git reads for keptTree.
	gitKeptCopy = "repo.git/kept.index"
)

func keptKey(into string) string {
	sum := sha256.Sum256([]byte(into))
	return hex.EncodeToString(sum[:16])
}

// keptLists are the kept indexes' names, the one left longest ago first.
func (j *gitJob) keptLists() []string {
	entries, _ := fs.ReadDir(j.root.FS(), gitKept) // sorted by name
	var names []string
	for _, e := range entries {
		if _, key, ok := strings.Cut(e.Name(), "-"); ok && len(key) == 2*16 && e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	return names
}

// keptFor is the kept index of into, or "".
func (j *gitJob) keptFor(into string) string {
	names := j.keptLists()
	slices.Reverse(names)
	for _, name := range names {
		if strings.HasSuffix(name, "-"+keptKey(into)) {
			return name
		}
	}
	return ""
}

// dropKept removes a kept index and the ref of its folder.
func (j *gitJob) dropKept(ctx context.Context, name string) {
	_ = j.root.Remove(gitKept + "/" + name)
	_, key, _ := strings.Cut(name, "-")
	_, _ = j.run(ctx, "", "", "update-ref", "-d", gitKeptRef+key)
}

// keptTree is the tree that the index at name lists. Git reads a copy:
// writing a tree rewrites the index, and a newer index would make git trust
// the times of a file changed just after the deploy.
func (j *gitJob) keptTree(ctx context.Context, name string) (string, error) {
	f, err := j.read(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxGitList))
	if err != nil {
		return "", err
	}
	if err := j.write(gitKeptCopy, raw); err != nil {
		return "", err
	}
	j.index = gitKeptCopy
	defer func() {
		_ = j.root.Remove(gitKeptCopy)
		j.index = ""
	}()
	tree, err := j.run(ctx, "", "", "write-tree")
	return strings.TrimSpace(string(tree)), err
}

// keepIndex keeps the index of the folder into, which is being left. No
// index stays in use, also when it could not be kept.
func (j *gitJob) keepIndex(ctx context.Context, into string) error {
	keep := func() error {
		if err := j.tidy(); err != nil {
			return err
		}
		tree, err := j.keptTree(ctx, "repo.git/index")
		if err != nil {
			return err
		}
		if err := j.root.Mkdir(gitKept, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		if old := j.keptFor(into); old != "" {
			j.dropKept(ctx, old)
		}
		if _, err := j.run(ctx, "", "", "update-ref", gitKeptRef+keptKey(into), tree); err != nil {
			return err
		}
		return j.root.Rename("repo.git/index", fmt.Sprintf("%s/%020d-%s", gitKept, time.Now().UnixNano(), keptKey(into)))
	}
	if _, err := j.root.Lstat("repo.git/index"); err == nil {
		_ = keep() // without it the folder's files are asked about
	}
	if err := j.root.Remove("repo.git/index"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// takeIndex puts the kept index of into back in use, when there is one that
// git reads and whose objects are all there, and lets the oldest of more
// than maxGitKept go, and a ref that a job ended half way left without its
// index.
func (j *gitJob) takeIndex(ctx context.Context, into string) {
	if name := j.keptFor(into); name != "" {
		if j.usable(ctx, name, into) && j.root.Rename(gitKept+"/"+name, "repo.git/index") == nil {
			// The index in use keeps its objects itself.
			_, _ = j.run(ctx, "", "", "update-ref", "-d", gitKeptRef+keptKey(into))
		} else {
			j.dropKept(ctx, name)
		}
	}
	names := j.keptLists()
	over := max(len(names)-maxGitKept, 0)
	for _, name := range names[:over] {
		j.dropKept(ctx, name)
	}
	kept := map[string]bool{}
	for _, name := range names[over:] {
		_, key, _ := strings.Cut(name, "-")
		kept[key] = true
	}
	refs, _ := j.run(ctx, "", "", "for-each-ref", "--format=%(refname)", gitKeptRef)
	for ref := range strings.Lines(string(refs)) {
		ref = strings.TrimSpace(ref)
		if key, ok := strings.CutPrefix(ref, gitKeptRef); ok && !kept[key] {
			_, _ = j.run(ctx, "", "", "update-ref", "-d", ref)
		}
	}
}

func (j *gitJob) usable(ctx context.Context, name, into string) bool {
	tree, err := j.keptTree(ctx, gitKept+"/"+name)
	if err != nil {
		return false
	}
	ref, err := j.run(ctx, "", "", "rev-parse", "--verify", "--quiet", gitKeptRef+keptKey(into))
	if err != nil || strings.TrimSpace(string(ref)) != tree {
		return false
	}
	// A missing object is printed with a "?" before its name.
	objects, err := j.run(ctx, "", "", "rev-list", "--objects", "--missing=print", tree)
	return err == nil && !strings.HasPrefix(string(objects), "?") && !strings.Contains(string(objects), "\n?")
}
