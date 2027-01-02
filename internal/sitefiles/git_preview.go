package sitefiles

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Previews of pull requests. A preview is a website of its own; these two
// operations run for the website whose Git settings name the repository, as
// its own user and with its own key, and change none of its files.
//
// A Git host keeps the head of every pull request as a ref of the repository
// it was opened in: refs/pull/N/head on GitHub, Gitea and Forgejo,
// refs/merge-requests/N/head on GitLab. Pull requests from forks are among
// them, and anyone can open one. So a pull request counts only while its head
// is also the head of a branch of the repository itself, which only people who
// may write there can make, and a pack is always fetched from that branch.
// What the refs do not say is whether a pull request is still open: one that
// was closed while its branch stays as it was looks like an open one.
const (
	// OpGitPulls asks the Git host for the pull requests of the repository's
	// own branches.
	OpGitPulls = "git_pulls"
	// OpGitPack fetches one branch and packs its files as a .zip at
	// GitPackFile.
	OpGitPack = "git_pack"
)

// GitPackFile is the archive a pack leaves in the home, until the next one or
// the delete of whoever asked for it.
const GitPackFile = GitFolder + "/preview.zip"

const (
	// MaxGitPulls bounds the pull requests one answer names.
	MaxGitPulls = 200
	// MaxGitBranches bounds the branches of one pull request that an answer
	// names, so that the largest list fits MaxAnswerLine in any spelling
	// (hostaccounts, TestTheLargestListOfPullRequestsFits).
	MaxGitBranches = 16
	// MaxGitPackBytes bounds what a pack fetches, and the files of one pack before they are packed. The
	// archive is at most MaxUploadBytes, which is how it reaches the preview.
	MaxGitPackBytes = 512 << 20
)

// GitPull is a pull request of a branch of the repository itself. Also are the
// other branches at the same commit: the refs do not say which of them it is
// for.
type GitPull struct {
	Number int      `json:"number"`
	Branch string   `json:"branch"`
	Commit string   `json:"commit"`
	Also   []string `json:"also,omitempty"`
}

// GitPulls are the pull requests found, the newest first. More says that
// there are others, so one that is not named here can still be there.
type GitPulls struct {
	Open []GitPull `json:"open"`
	More bool      `json:"more,omitempty"`
}

// GitPack is a branch's newest commit as it was packed.
type GitPack struct {
	Commit     string `json:"commit"`
	Subject    string `json:"subject"`
	Author     string `json:"author"`
	Files      int    `json:"files"`
	Bytes      int64  `json:"bytes"`
	Size       int64  `json:"size"`
	Submodules int    `json:"submodules"`
	LFS        bool   `json:"lfs"`
}

var gitPullRef = regexp.MustCompile(`^refs/(?:pull|merge-requests)/([1-9][0-9]{0,8})/head$`)

// gitPulls reads what ls-remote said. production is the branch the website
// itself deploys: it has no preview, and neither has a branch at the same
// commit. own says whether that branch is in the answer; one without it is no
// list of this repository's branches, whatever else it holds.
func gitPulls(said, production string) (out GitPulls, own bool) {
	branches, requests := map[string][]string{}, map[string]int{}
	live := ""
	for line := range strings.Lines(said) {
		commit, ref, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "\t")
		if !ok || !gitCommit.MatchString(commit) {
			continue
		}
		if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
			if name == production {
				live = commit
			} else if GitBranch(name) {
				branches[commit] = append(branches[commit], name)
			}
		} else if m := gitPullRef.FindStringSubmatch(ref); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				requests[commit] = max(requests[commit], n)
			}
		}
	}
	for commit, n := range requests {
		names := branches[commit]
		if len(names) == 0 || commit == live {
			continue
		}
		slices.Sort(names)
		pull := GitPull{Number: n, Branch: names[0], Commit: commit}
		if len(names) > 1 {
			pull.Also = slices.Clone(names[1:min(len(names), MaxGitBranches)])
		}
		out.Open = append(out.Open, pull)
	}
	slices.SortFunc(out.Open, func(a, b GitPull) int { return b.Number - a.Number })
	if len(out.Open) > MaxGitPulls {
		out.Open, out.More = out.Open[:MaxGitPulls], true
	}
	return out, live != ""
}

// validGitPulls checks an answer's pull requests; production is the branch of
// the settings.
func validGitPulls(p GitPulls, production string) bool {
	if len(p.Open) > MaxGitPulls {
		return false
	}
	numbers := map[int]bool{}
	for _, r := range p.Open {
		if r.Number < 1 || numbers[r.Number] || !gitCommit.MatchString(r.Commit) || len(r.Also) >= MaxGitBranches {
			return false
		}
		for _, branch := range append([]string{r.Branch}, r.Also...) {
			if branch == production || !GitBranch(branch) {
				return false
			}
		}
		numbers[r.Number] = true
	}
	return true
}

func validGitPack(p GitPack) bool {
	return gitCommit.MatchString(p.Commit) && gitText(p.Subject, maxGitText) && gitText(p.Author, maxGitText) &&
		p.Files >= 0 && p.Files <= MaxExtractEntries && p.Submodules >= 0 && p.Submodules <= MaxExtractEntries &&
		p.Bytes >= 0 && p.Bytes <= MaxGitPackBytes && p.Size > 0 && p.Size <= MaxUploadBytes
}
