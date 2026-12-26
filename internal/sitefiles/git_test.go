package sitefiles

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGitAddress(t *testing.T) {
	for s, want := range map[string]string{
		"https://github.com/owner/repo":               "https github.com ",
		"https://github.com/owner/repo.git":           "https github.com ",
		"https://Git.Example.com:8443/a/b/c-d_e.git/": "https git.example.com 8443",
		"https://github.com/owner/.github":            "https github.com ",
		"https://203.0.113.7/owner/repo":              "https 203.0.113.7 ",
		"git@github.com:owner/repo.git":               "ssh github.com ",
		"git@git.example.com:/srv/git/site.git":       "ssh git.example.com ",
		"deploy@git.example.com:~deploy/site":         "ssh git.example.com ",
		"ssh://git@git.example.com:2222/owner/repo":   "ssh git.example.com 2222",
		"ssh://git@git.example.com/~git/repo.git":     "ssh git.example.com ",
	} {
		transport, host, port, ok := GitAddress(s)
		if got := transport + " " + host + " " + port; !ok || got != want {
			t.Errorf("GitAddress(%q) = %q, %v; want %q", s, got, ok, want)
		}
	}
	for _, s := range []string{
		"", "github.com/owner/repo", "http://github.com/owner/repo", "git://github.com/owner/repo", "file:///etc", "/etc/passwd", "ext::sh -c id",
		"https://user:secret@github.com/owner/repo", "https://token@github.com/owner/repo", "ssh://git:secret@github.com/owner/repo", "ssh://github.com/owner/repo",
		"https://github.com", "https://github.com/", "https://github.com//owner", "https://github.com/a/../b", "https://github.com/a/./b", "https://github.com/a//b",
		"https://github.com/a?b=c", "https://github.com/a?", "https://github.com/a#b", "https://github.com/a%20b", "https://github.com/a b", "https://github.com/-o",
		"https://-github.com/a", "https://git hub.com/a", "https://github.com:/a", "https://github.com:0/a", "https://github.com:99999999/a", "https://[::1]/a",
		"git@-oProxyCommand=id:owner/repo", "-oProxyCommand=id@github.com:a", "git@github.com:-owner/repo", "git@github.com:", "git@github.com:a;id", "git@github.com:a'b", "git@github.com:a$b",
		"git@github.com:owner/repo\n", "https://github.com/" + strings.Repeat("a", MaxGitURL),
	} {
		if transport, host, _, ok := GitAddress(s); ok {
			t.Errorf("GitAddress(%q) is taken as %s %s", s, transport, host)
		}
	}
}

func TestGitBranchAndFolders(t *testing.T) {
	for _, s := range []string{"main", "release/2.x", "feature/añadir", "v1.0", "a@b", "x-1"} {
		if !GitBranch(s) {
			t.Errorf("branch %q is refused", s)
		}
	}
	for _, s := range []string{"", "-f", "--upload-pack=id", "a..b", "a b", "a:b", "a~1", "a^", "a?", "a*", "a[", "a\\b", "@", "a@{1}", "/a", "a/", "a//b", ".a", "a/.b", "a.lock", "a.lock/b", "a.", "a\x00", "a\n", strings.Repeat("a", MaxGitBranch+1)} {
		if GitBranch(s) {
			t.Errorf("branch %q is taken", s)
		}
	}
	for _, p := range []string{"public_html", "public_html/wp-content/themes/mine", "app"} {
		if !GitInto(p) {
			t.Errorf("folder %q is refused", p)
		}
	}
	for _, p := range []string{"", "/public_html", "public_html/..", LockedFolder, LockedFolder + "/tmp", GitFolder, GitFolder + "/repo.git", "public_html/"} {
		if GitInto(p) {
			t.Errorf("folder %q is taken", p)
		}
	}
	source := GitSource{URL: "https://github.com/o/r", Branch: "main", Into: "public_html"}
	if !ValidGitSource(source) {
		t.Fatal("a plain source is refused")
	}
	source.Folder = "web/.GIT"
	if ValidGitSource(source) {
		t.Error("a .git folder of the repository is taken")
	}
}

func TestGitRequests(t *testing.T) {
	source := GitSource{URL: "https://github.com/o/r", Branch: "main", Into: "public_html"}
	for _, r := range []Request{{Op: OpGitStatus}, {Op: OpGitConnect, Git: &source}, {Op: OpGitDeploy}, {Op: OpGitDeploy, Replace: strings.Repeat("a", 64)}, {Op: OpGitDeploy, Unless: strings.Repeat("a", 40)}, {Op: OpGitDisconnect}} {
		if err := Validate(r); err != nil {
			t.Errorf("%+v is refused: %v", r, err)
		}
		line, err := EncodeLine(r)
		if back, e := ParseRequest(line[:len(line)-1]); err != nil || e != nil || back.Op != r.Op || (back.Git == nil) != (r.Git == nil) {
			t.Errorf("%+v does not come back: %+v %v", r, back, e)
		}
	}
	for _, r := range []Request{
		{Op: OpGitConnect}, {Op: OpGitStatus, Git: &source}, {Op: OpGitDeploy, Git: &source}, {Op: OpGitDeploy, Overwrite: true}, {Op: OpGitStatus, Replace: strings.Repeat("a", 64)}, {Op: OpGitDeploy, Replace: "yes"}, {Op: OpGitDeploy, Replace: strings.Repeat("a", 64), Unless: strings.Repeat("a", 40)}, {Op: OpList, Replace: strings.Repeat("a", 64)}, {Op: OpGitStatus, Unless: strings.Repeat("a", 40)}, {Op: OpGitDeploy, Unless: "--upload-pack=id"}, {Op: OpList, Unless: strings.Repeat("a", 40)}, {Op: OpGitDeploy, Path: "a"},
		{Op: OpGitDeploy, Names: []string{"a"}}, {Op: OpGitDisconnect, To: "a"}, {Op: OpGitConnect, Git: &GitSource{}}, {Op: OpList, Git: &source}, {Op: OpDelete, Path: "a", Git: &source},
	} {
		if Validate(r) == nil {
			t.Errorf("%+v is taken", r)
		}
	}
}

func TestGitAnswers(t *testing.T) {
	source := GitSource{URL: "git@github.com:o/r.git", Branch: "main", Into: "public_html"}
	good := func() GitStatus {
		return GitStatus{
			Connected: true, Source: source, PublicKey: "ssh-ed25519 " + strings.Repeat("A", 68) + " sifruno-deploy", HostKey: "SHA256:" + strings.Repeat("a", 43),
			Last: &GitDeploy{Commit: strings.Repeat("a", 40), Subject: "Fix <the> footer", Author: "Someone", Committed: "2026-12-26T10:00:00Z", Deployed: "2026-12-26T10:01:00Z", Files: 3, URL: source.URL, Branch: "main", Into: "public_html"},
			Run:  &GitRun{Commit: strings.Repeat("a", 40), Placed: true, Added: 3},
		}
	}
	parse := func(op string, a Answer) error {
		line, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		r := Request{Op: op}
		if op == OpGitConnect {
			r.Git = &source
		}
		_, err = ParseAnswer(r, line)
		return err
	}
	g := good()
	if err := parse(OpGitDeploy, Answer{Git: &g}); err != nil {
		t.Fatal(err)
	}
	stopped := good()
	stopped.Last, stopped.Run = nil, &GitRun{Commit: strings.Repeat("b", 40), Taken: 12, TakenNames: strings.Split("a b c d e f g h i j", " "), Question: strings.Repeat("c", 64)}
	if err := parse(OpGitDeploy, Answer{Git: &stopped}); err != nil {
		t.Error("a deploy that stopped is refused:", err)
	}
	same := good()
	same.Run = &GitRun{Commit: strings.Repeat("a", 40), Same: true}
	if err := parse(OpGitDeploy, Answer{Git: &same}); err != nil {
		t.Error("a look that found nothing new is refused:", err)
	}
	if err := parse(OpGitStatus, Answer{Git: &GitStatus{}}); err != nil {
		t.Error("no settings are refused:", err)
	}
	if err := parse(OpGitDeploy, Answer{Error: ErrGitFailed, Detail: "fatal: something"}); err != nil {
		t.Error("a refusal with its detail is refused:", err)
	}
	for name, change := range map[string]func(*GitStatus){
		"no run":             func(g *GitStatus) { g.Run = nil },
		"placed but no last": func(g *GitStatus) { g.Last = nil },
		"a private key":      func(g *GitStatus) { g.PublicKey = "-----BEGIN OPENSSH PRIVATE KEY-----" },
		"two lines of key":   func(g *GitStatus) { g.PublicKey += "\nssh-rsa AAAA" },
		"another host key":   func(g *GitStatus) { g.HostKey = "MD5:aa" },
		"a bad address":      func(g *GitStatus) { g.Source.URL = "file:///etc" },
		"a bad old address":  func(g *GitStatus) { g.Last.URL = "file:///etc" },
		"a short commit":     func(g *GitStatus) { g.Last.Commit = "abc" },
		"a line break":       func(g *GitStatus) { g.Last.Subject = "a\nb" },
		"a turned text":      func(g *GitStatus) { g.Last.Subject = "a\u202eb" },
		"a long subject":     func(g *GitStatus) { g.Last.Subject = strings.Repeat("a", 201) },
		"a bad time":         func(g *GitStatus) { g.Last.Deployed = "yesterday" },
		"below zero":         func(g *GitStatus) { g.Run.Added = -1 },
		"too many":           func(g *GitStatus) { g.Run.Added = MaxExtractEntries + 1 },
		"names, no count":    func(g *GitStatus) { g.Run.TakenNames = []string{"a"} },
		"count, no names":    func(g *GitStatus) { g.Run.Taken = 1 },
		"neither":            func(g *GitStatus) { g.Run = &GitRun{Commit: strings.Repeat("a", 40)} },
		"placed, a question": func(g *GitStatus) { g.Run.Question = strings.Repeat("c", 64) },
		"no question":        func(g *GitStatus) { g.Run = &GitRun{Commit: g.Run.Commit, Taken: 1, TakenNames: []string{"a"}} },
		"no commit":          func(g *GitStatus) { g.Run.Commit = "" },
		"same and placed":    func(g *GitStatus) { g.Run.Same = true },
		"same, with files":   func(g *GitStatus) { g.Run.Same, g.Run.Placed = true, false },
	} {
		g := good()
		change(&g)
		if parse(OpGitDeploy, Answer{Git: &g}) == nil {
			t.Errorf("an answer with %s is taken", name)
		}
	}
	g = good()
	for name, err := range map[string]error{
		"a run for a status":          parse(OpGitStatus, Answer{Git: &g}),
		"no answer for a status":      parse(OpGitStatus, Answer{}),
		"git for a list":              parse(OpList, Answer{Git: &g}),
		"a detail for a list":         parse(OpList, Answer{Error: ErrFailed, Detail: "x"}),
		"a detail and no error":       parse(OpGitDisconnect, Answer{Git: &GitStatus{}, Detail: "x"}),
		"a detail with a line break":  parse(OpGitDeploy, Answer{Error: ErrGitFailed, Detail: "a\nb"}),
		"settings after a disconnect": parse(OpGitDisconnect, Answer{Git: &GitStatus{Connected: true, Source: source, PublicKey: g.PublicKey}}),
		"none after a connect":        parse(OpGitConnect, Answer{Git: &GitStatus{}}),
	} {
		if err == nil {
			t.Errorf("%s is taken", name)
		}
	}
}
