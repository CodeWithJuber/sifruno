package sitefiles

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const (
	mainCommit   = "1111111111111111111111111111111111111111"
	branchCommit = "2222222222222222222222222222222222222222"
	forkCommit   = "3333333333333333333333333333333333333333"
	otherCommit  = "4444444444444444444444444444444444444444"
)

func refs(lines ...string) string { return strings.Join(lines, "\n") + "\n" }

// A fork's pull request has a ref in the repository, and anyone can open one:
// only a commit that is the head of a branch of the repository counts.
func TestGitPullsLeavesForksOut(t *testing.T) {
	got := gitPulls(refs(
		branchCommit+"\trefs/heads/feature/menu",
		mainCommit+"\trefs/heads/main",
		branchCommit+"\trefs/pull/7/head",
		forkCommit+"\trefs/pull/8/head",
	), "main")
	want := GitPulls{Open: []GitPull{{Number: 7, Branch: "feature/menu", Commit: branchCommit}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestGitPullsReadsEveryHost(t *testing.T) {
	for name, tc := range map[string]struct {
		said []string
		want []GitPull
	}{
		"GitLab's merge requests":                     {[]string{branchCommit + "\trefs/heads/a", branchCommit + "\trefs/merge-requests/12/head"}, []GitPull{{12, "a", branchCommit}}},
		"a merge result is not a head":                {[]string{branchCommit + "\trefs/heads/a", branchCommit + "\trefs/pull/12/merge"}, nil},
		"the branch the website deploys":              {[]string{branchCommit + "\trefs/heads/main", branchCommit + "\trefs/pull/12/head"}, nil},
		"a branch without commits of its own":         {[]string{branchCommit + "\trefs/heads/main", branchCommit + "\trefs/heads/a", branchCommit + "\trefs/pull/12/head"}, nil},
		"the newest of two requests":                  {[]string{branchCommit + "\trefs/heads/a", branchCommit + "\trefs/pull/2/head", branchCommit + "\trefs/pull/12/head"}, []GitPull{{12, "a", branchCommit}}},
		"two branches at one commit":                  {[]string{branchCommit + "\trefs/heads/b", branchCommit + "\trefs/heads/a", branchCommit + "\trefs/pull/2/head"}, []GitPull{{2, "a", branchCommit}}},
		"newest first":                                {[]string{branchCommit + "\trefs/heads/a", otherCommit + "\trefs/heads/b", branchCommit + "\trefs/pull/2/head", otherCommit + "\trefs/pull/10/head"}, []GitPull{{10, "b", otherCommit}, {2, "a", branchCommit}}},
		"a branch that only ends like a pull request": {[]string{forkCommit + "\trefs/heads/refs/pull/3/head"}, nil},
		"what is no ref":                              {[]string{"warning", "x\trefs/heads/a", branchCommit + "\trefs/heads/a b", branchCommit + "\trefs/pull/0/head", branchCommit + "\trefs/pull/99999999999999999999/head"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := gitPulls(refs(tc.said...), "main")
			if !reflect.DeepEqual(got.Open, tc.want) || got.More {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestGitPullsIsBounded(t *testing.T) {
	var said []string
	for i := 1; i <= MaxGitPulls+5; i++ {
		c := fmt.Sprintf("%040x", i)
		said = append(said, c+fmt.Sprintf("\trefs/heads/b%d", i), c+fmt.Sprintf("\trefs/pull/%d/head", i))
	}
	got := gitPulls(refs(said...), "main")
	if len(got.Open) != MaxGitPulls || !got.More || got.Open[0].Number != MaxGitPulls+5 {
		t.Fatalf("%d requests, more %v, first %+v", len(got.Open), got.More, got.Open[0])
	}
}

func TestGitPreviewRequests(t *testing.T) {
	for _, tc := range []struct {
		r  Request
		ok bool
	}{
		{Request{Op: OpGitPulls}, true},
		{Request{Op: OpGitPulls, Branch: "a"}, false},
		{Request{Op: OpGitPack, Branch: "feature/menu"}, true},
		{Request{Op: OpGitPack}, false},
		{Request{Op: OpGitPack, Branch: "--upload-pack=x"}, false},
		{Request{Op: OpGitPack, Branch: "a", Unless: mainCommit}, false},
		{Request{Op: OpGitDeploy, Branch: "a"}, false},
		{Request{Op: OpList, Branch: "a"}, false},
	} {
		if err := Validate(tc.r); (err == nil) != tc.ok {
			t.Errorf("%+v: %v", tc.r, err)
		}
	}
}

// The answer comes from a process of the website's own user.
func TestGitPreviewAnswersAreChecked(t *testing.T) {
	base := func() GitStatus {
		return GitStatus{Connected: true, Source: GitSource{URL: "https://git.example.com/o/r", Branch: "main", Into: "public_html"}, PublicKey: "ssh-ed25519 " + strings.Repeat("A", 68)}
	}
	pack := GitPack{Commit: branchCommit, Subject: "New menu", Author: "A Person", Files: 2, Bytes: 10, Size: 200}
	check := func(name, op string, want bool, change func(*GitStatus)) {
		g := base()
		change(&g)
		if got := ValidGitStatus(op, g); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
	check("pulls", OpGitPulls, true, func(g *GitStatus) { g.Pulls = &GitPulls{Open: []GitPull{{1, "a", branchCommit}}} })
	check("no pulls", OpGitPulls, false, func(g *GitStatus) {})
	check("pulls of a status", OpGitStatus, false, func(g *GitStatus) { g.Pulls = &GitPulls{} })
	check("the deployed branch", OpGitPulls, false, func(g *GitStatus) { g.Pulls = &GitPulls{Open: []GitPull{{1, "main", branchCommit}}} })
	check("one number twice", OpGitPulls, false, func(g *GitStatus) {
		g.Pulls = &GitPulls{Open: []GitPull{{1, "a", branchCommit}, {1, "b", otherCommit}}}
	})
	check("a pack", OpGitPack, true, func(g *GitStatus) { p := pack; g.Pack = &p })
	check("a large pack", OpGitPack, false, func(g *GitStatus) { p := pack; p.Size = MaxUploadBytes + 1; g.Pack = &p })
	check("a pack of a deploy", OpGitDeploy, false, func(g *GitStatus) { p := pack; g.Pack = &p })
	check("not connected", OpGitPack, false, func(g *GitStatus) { *g = GitStatus{} })
}
