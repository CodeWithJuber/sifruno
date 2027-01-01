//go:build linux

package sitefiles

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
)

// gitPreview is the ref a pack's branch is fetched to, apart from the
// website's own deploy.
const gitPreview = "refs/sifruno/preview"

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
	if err != nil {
		return nil, hostRefusal(err, host, port)
	}
	found := gitPulls(string(said), saved.Source.Branch)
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
	source := saved.Source
	source.Branch = branch
	if err := j.fetch(ctx, command, source, gitPreview); err != nil {
		return nil, hostRefusal(err, host, port)
	}
	defer func() {
		// The commit leaves the repository with Git's next cleaning.
		done, cancel := context.WithTimeout(context.Background(), gitAskTime)
		defer cancel()
		_, _ = j.run(done, "", "", "update-ref", "-d", gitPreview)
	}()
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
	if err := j.root.Mkdir("repo.git/info", 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	if err := j.write("repo.git/info/attributes", []byte("* -export-ignore -export-subst\n")); err != nil {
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
