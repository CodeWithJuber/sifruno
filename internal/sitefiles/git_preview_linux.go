//go:build linux

package sitefiles

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
)

const (
	// gitPreviewRepo is the repository of one pack. It borrows the objects of
	// the website's own, so only the difference arrives, and goes when the
	// archive is made: a branch must not fill the website's quota.
	gitPreviewRepo = "preview.git"
	// gitPreview is the ref the branch is fetched to there.
	gitPreview = "refs/sifruno/preview"
	// maxGitShallow bounds the list of commits without their parents.
	maxGitShallow = 1 << 20
)

// maxGitPack is MaxGitPackBytes, a variable for the tests.
var maxGitPack int64 = MaxGitPackBytes

// host is the ssh command for the settings' Git host, "" for https, once the
// programs are there.
func (j *gitJob) host(source GitSource) (command, name, port string, err error) {
	transport, name, port, _ := GitAddress(source.URL)
	for _, program := range []string{gitProgram, sshProgram} {
		if _, err := os.Stat(program); err != nil && (program == gitProgram || transport == "ssh") {
			return "", "", "", gitRefuse(ErrGitMissing)
		}
	}
	if transport == "ssh" {
		command, err = j.sshCommand(name, port)
	}
	return command, name, port, err
}

// pulls asks the Git host for its branches and pull requests. It fetches
// nothing.
func (j *gitJob) pulls() (*GitStatus, error) {
	saved, err := j.connected()
	if err != nil {
		return nil, err
	}
	command, host, port, err := j.host(saved.Source)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitAskTime)
	defer cancel()
	if err := j.repository(ctx); err != nil {
		return nil, err
	}
	said, err := j.run(ctx, "", command, "ls-remote", "--quiet", "--", gitRemote(saved.Source.URL),
		"refs/heads/*", "refs/pull/*/head", "refs/merge-requests/*/head")
	if ctx.Err() != nil {
		return nil, gitRefuse(ErrGitUnreachable)
	}
	var refused *gitFail
	if errors.As(err, &refused) && refused.code == ErrTooMany {
		return nil, gitRefuse(ErrGitTooManyRefs)
	}
	if err != nil {
		return nil, hostRefusal(err, host, port)
	}
	found, own := gitPulls(string(said), saved.Source.Branch)
	if !own {
		return nil, gitRefuse(ErrGitOwnBranch)
	}
	return j.previewAnswer(saved, func(s *GitStatus) { s.Pulls = &found })
}

// pack fetches the branch and packs the settings' folder of it. The website's
// index, its deployed commit and its files are not touched.
func (j *gitJob) pack(branch string) (*GitStatus, error) {
	saved, err := j.connected()
	if err != nil {
		return nil, err
	}
	name := strings.TrimPrefix(GitPackFile, GitFolder+"/")
	if err := j.root.RemoveAll(name); err != nil {
		return nil, err
	}
	command, host, port, err := j.host(saved.Source)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), CompressTime)
	defer cancel()
	if err := j.repository(ctx); err != nil {
		return nil, err
	}
	defer func() {
		j.bare = ""
		_ = j.root.RemoveAll(gitPreviewRepo)
	}()
	if err := j.borrow(ctx); err != nil {
		return nil, err
	}
	source := saved.Source
	source.Branch = branch
	if err := j.fetch(ctx, command, source, gitPreview, maxGitPack); err != nil {
		return nil, hostRefusal(err, host, port)
	}
	last, tree, err := j.commit(ctx, source, gitPreview)
	if err != nil {
		return nil, err
	}
	files, submodules, err := j.tree(ctx, tree)
	if err != nil {
		return nil, err
	}
	out := GitPack{Commit: last.Commit, Subject: last.Subject, Author: last.Author, Files: len(files), Submodules: len(submodules), LFS: j.usesLFS(ctx, tree, files)}
	for _, f := range files {
		out.Bytes += f.size
	}
	if out.Bytes > maxGitPack {
		return nil, gitRefuse(ErrTooLarge)
	}
	if err := j.room(out.Bytes); err != nil {
		return nil, err
	}
	// A repository can keep files out of its archives, or change them in
	// there. A deploy knows nothing of that, so a preview does not either.
	if err := j.root.Mkdir(gitPreviewRepo+"/info", 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	if err := j.write(gitPreviewRepo+"/info/attributes", []byte("* -export-ignore -export-subst\n")); err != nil {
		return nil, err
	}
	temp := name + ".new"
	if err := j.write(temp, nil); err != nil {
		return nil, err
	}
	defer func() { _ = j.root.Remove(temp) }()
	if _, err := j.run(ctx, "", "", "archive", "--format=zip", "--output="+j.dir+"/"+temp, tree); err != nil {
		return nil, err
	}
	info, err := j.root.Lstat(temp)
	if err != nil {
		return nil, err
	}
	if out.Size = info.Size(); out.Size > MaxUploadBytes {
		return nil, gitRefuse(ErrTooLarge)
	}
	if err := j.root.Rename(temp, name); err != nil {
		return nil, err
	}
	return j.previewAnswer(saved, func(s *GitStatus) { s.Pack = &out })
}

// borrow makes the repository of one pack and has git work in it. It names the
// website's own deployed commit as its own, which is how the Git host learns
// what it need not send. Without a deploy, or when that does not work, the
// whole branch arrives.
func (j *gitJob) borrow(ctx context.Context) error {
	deployed, _ := j.run(ctx, "", "", "rev-parse", "--verify", "--quiet", gitRef)
	j.bare = gitPreviewRepo
	if _, err := j.run(ctx, "", "", "init", "--quiet", "--bare", "--template="); err != nil {
		return err
	}
	commit := strings.TrimSpace(string(deployed))
	if !gitCommit.MatchString(commit) {
		return nil
	}
	// The website's repository has no commit before that one, and says so in
	// this file.
	if f, err := j.read(gitOwnRepo + "/shallow"); err == nil {
		raw, err := io.ReadAll(io.LimitReader(f, maxGitShallow))
		f.Close()
		if err != nil {
			return err
		}
		if err := j.write(gitPreviewRepo+"/shallow", raw); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := j.write(gitPreviewRepo+"/objects/info/alternates", []byte("../../"+gitOwnRepo+"/objects\n")); err != nil {
		return err
	}
	_, err := j.run(ctx, "", "", "update-ref", gitRef, commit)
	return err
}

func (j *gitJob) connected() (gitSaved, error) {
	saved, err := j.settings()
	if errors.Is(err, fs.ErrNotExist) {
		err = gitRefuse(ErrGitNotConnected)
	}
	return saved, err
}

func (j *gitJob) previewAnswer(saved gitSaved, fill func(*GitStatus)) (*GitStatus, error) {
	status, err := j.status(saved)
	if err != nil {
		return nil, err
	}
	if !status.Connected {
		return nil, gitRefuse(ErrGitNotConnected)
	}
	fill(status)
	return status, nil
}
