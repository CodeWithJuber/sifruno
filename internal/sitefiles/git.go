package sitefiles

import (
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Deploy from Git: a website takes its files from one branch of a Git
// repository. Like every file operation it runs as the website's own user in
// its home; git_linux.go does the work.
//
// Everything it keeps is in GitFolder, in the website's home and so part of
// its backups and moves: the settings, the website's own SSH key for the
// repository (made here, it never leaves the home), the Git server's host
// keys, and a bare repository that remembers which files came from Git. The
// repository is never inside the folder the website serves.
const (
	// OpGitStatus reads the settings, the public key and the last deploy.
	OpGitStatus = "git_status"
	// OpGitConnect saves where the files come from and go to, and makes the
	// key when there is none. It does not use the network.
	OpGitConnect = "git_connect"
	// OpGitDeploy fetches the branch and puts its files in place.
	OpGitDeploy = "git_deploy"
	// OpGitDisconnect removes GitFolder. The website's files stay.
	OpGitDisconnect = "git_disconnect"
)

// GitFolder holds what a website's Git deploys need, in its home.
const GitFolder = ".sifruno-git"

// Bounds of the settings and of what an answer says.
const (
	MaxGitURL       = 500
	MaxGitBranch    = 200
	maxGitKey       = 200
	maxGitText      = 200
	maxGitDetail    = 600
	MaxGitNames     = 10
	maxGitNameBytes = MaxPathBytes * 2
)

// GitSource is where a website's files come from and where they go.
type GitSource struct {
	// URL is https://host/path, ssh://user@host/path or user@host:path. It
	// never holds a password: the website's SSH key opens a private one.
	URL    string `json:"url"`
	Branch string `json:"branch"`
	// Folder is the folder of the repository to deploy; "" is all of it.
	Folder string `json:"folder"`
	// Into is the folder the files go in, relative to the home.
	Into string `json:"into"`
}

// GitDeploy is the last deploy that finished.
type GitDeploy struct {
	Commit    string `json:"commit"`
	Subject   string `json:"subject"`
	Author    string `json:"author"`
	Committed string `json:"committed"`
	Deployed  string `json:"deployed"`
	Files     int    `json:"files"`
	// The source it came from, which can have been changed since.
	URL    string `json:"url"`
	Branch string `json:"branch"`
	Folder string `json:"folder"`
	Into   string `json:"into"`
}

// GitRun says what one deploy did. When Placed is false nothing was changed:
// Taken files are in the way that did not come from Git, or Edited ones that
// did and were changed on the website since. Question then names the commit
// and all these files: a deploy that sends it back as Replace replaces them,
// and asks again when the commit or the files are others by then. When Placed
// is true they were replaced; an edited one that left the repository was
// removed. TakenNames and EditedNames are the first MaxGitNames of them.
//
// Added counts files that were not there, Changed ones of the last deploy
// that the repository has changed since, Removed ones that left it, and
// Restored ones of the last deploy that were gone from the website.
//
// Commit is the branch's newest commit as the deploy found it. Same is set
// when that is the one the request named with Unless: nothing was fetched
// or compared then.
type GitRun struct {
	Commit      string   `json:"commit"`
	Same        bool     `json:"same,omitempty"`
	Placed      bool     `json:"placed"`
	Added       int      `json:"added"`
	Changed     int      `json:"changed"`
	Removed     int      `json:"removed"`
	Restored    int      `json:"restored"`
	Taken       int      `json:"taken"`
	TakenNames  []string `json:"taken_names,omitempty"`
	Edited      int      `json:"edited"`
	EditedNames []string `json:"edited_names,omitempty"`
	Question    string   `json:"question,omitempty"`
	// Submodules are other repositories inside this one, which are left out.
	Submodules int `json:"submodules"`
	// LFS says that the repository keeps large files in Git LFS, which is
	// not fetched: those files arrive as short pointer files.
	LFS bool `json:"lfs"`
}

// GitStatus is a website's Git settings. Connected is false, and the rest
// empty, when there are none.
type GitStatus struct {
	Connected bool      `json:"connected"`
	Source    GitSource `json:"source"`
	// PublicKey is the website's own key, to be added to a private
	// repository as a read-only deploy key.
	PublicKey string `json:"public_key"`
	// HostKey is the fingerprint of the Git server's key as the first
	// deploy over SSH saw it, or as this version knows it; "" before that
	// and for https.
	HostKey string     `json:"host_key"`
	Last    *GitDeploy `json:"last,omitempty"`
	// Run is a deploy's own answer.
	Run *GitRun `json:"run,omitempty"`
	// Pulls and Pack are the answers of the two operations previews use
	// (git_preview.go).
	Pulls *GitPulls `json:"pulls,omitempty"`
	Pack  *GitPack  `json:"pack,omitempty"`
}

// The refusals only a Git operation answers.
const (
	ErrGitMissing      = "git_missing"       // git or ssh is not installed
	ErrGitNotConnected = "git_not_connected" // there are no settings
	ErrGitBusy         = "git_busy"          // another Git job of this website runs
	ErrGitAccess       = "git_access"        // the repository is not there, or private
	ErrGitKeyRefused   = "git_key_refused"   // the server does not take the website's key
	ErrGitNoBranch     = "git_no_branch"     // no such branch
	ErrGitNoFolder     = "git_no_folder"     // no such folder in the repository
	ErrGitUnreachable  = "git_unreachable"   // the server did not answer
	ErrGitHostError    = "git_host_error"    // the server answered with an error of its own
	ErrGitHostKey      = "git_host_key"      // the server's key is not the one the first deploy saw
	ErrGitPinnedKey    = "git_pinned_key"    // the server's key is not the one it publishes (pinnedHosts)
	ErrGitCertificate  = "git_certificate"   // the server's https certificate is not trusted
	ErrGitMemory       = "git_memory"        // git was ended, as by the memory limit
	ErrGitBadName      = "git_bad_name"      // the repository has a name that git never writes, as .git/config
	ErrGitInto         = "git_into"          // the website folder of the settings, or one on the way to it, is a file
	ErrGitFolder       = "git_folder"        // GitFolder is a link or a file
	ErrGitHalf         = "git_half"          // git stopped while it put files in place
	ErrGitOwnBranch    = "git_own_branch"    // the host's list lacks the branch the website deploys
	ErrGitTooManyRefs  = "git_too_many_refs" // the host's list of branches and pull requests is too long
	ErrGitFailed       = "git_failed"        // git refused for another reason (Detail)
)

func init() {
	for _, code := range []string{ErrGitMissing, ErrGitNotConnected, ErrGitBusy, ErrGitAccess, ErrGitKeyRefused, ErrGitNoBranch, ErrGitNoFolder, ErrGitUnreachable, ErrGitHostError, ErrGitHostKey, ErrGitPinnedKey, ErrGitCertificate, ErrGitMemory, ErrGitBadName, ErrGitInto, ErrGitFolder, ErrGitHalf, ErrGitOwnBranch, ErrGitTooManyRefs, ErrGitFailed} {
		errorCodes[code] = true
	}
}

// IsGit reports whether op is one of the Git operations.
func IsGit(op string) bool {
	switch op {
	case OpGitStatus, OpGitConnect, OpGitDeploy, OpGitDisconnect, OpGitPulls, OpGitPack:
		return true
	}
	return false
}

var (
	gitUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$`)
	gitHost = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)*[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	gitPort = regexp.MustCompile(`^[1-9][0-9]{0,4}$`)
	gitName = regexp.MustCompile(`^[A-Za-z0-9._+@~-]+$`)
)

// gitPath checks a repository's path on its server: names of plain
// characters, none of them "." or "..", and no dash first, which a program
// on the way could read as an option.
func gitPath(p string) bool {
	p = strings.TrimSuffix(strings.TrimPrefix(p, "/"), "/")
	if p == "" || p[0] == '-' {
		return false
	}
	for _, n := range strings.Split(p, "/") {
		if n == "." || n == ".." || !gitName.MatchString(n) {
			return false
		}
	}
	return true
}

// GitAddress checks a repository's address and says which server and
// transport it names. port is "" for the transport's own.
func GitAddress(s string) (transport, host, port string, ok bool) {
	if s == "" || len(s) > MaxGitURL || strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", "", "", false
	}
	if user, rest, found := strings.Cut(s, "@"); found && !strings.Contains(s, "://") {
		host, path, found := strings.Cut(rest, ":")
		if !found || !gitUser.MatchString(user) || !gitHost.MatchString(host) || len(host) > 253 || !gitPath(path) {
			return "", "", "", false
		}
		return "ssh", strings.ToLower(host), "", true
	}
	u, err := url.Parse(s)
	if err != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || strings.Contains(s, "%") || strings.Contains(s, "#") {
		return "", "", "", false
	}
	switch u.Scheme {
	case "https":
		if u.User != nil {
			return "", "", "", false
		}
	case "ssh":
		if _, password := u.User.Password(); password || !gitUser.MatchString(u.User.Username()) {
			return "", "", "", false
		}
	default:
		return "", "", "", false
	}
	// Git takes the transport's name in small letters only.
	if !strings.HasPrefix(s, u.Scheme+"://") {
		return "", "", "", false
	}
	host, port = u.Hostname(), u.Port()
	if !gitHost.MatchString(host) || len(host) > 253 || (port != "" && !gitPort.MatchString(port)) || strings.HasSuffix(u.Host, ":") {
		return "", "", "", false
	}
	if len(u.Path) < 2 || u.Path[0] != '/' || u.Path[1] == '/' || !gitPath(u.Path) {
		return "", "", "", false
	}
	return u.Scheme, strings.ToLower(host), port, true
}

// GitBranch reports whether s can name a branch: Git's own rules
// (git-check-ref-format), and printable ASCII or letters of any script.
func GitBranch(s string) bool {
	if s == "" || len(s) > MaxGitBranch || !utf8.ValidString(s) || s == "@" || s[0] == '-' || strings.HasSuffix(s, ".") ||
		strings.Contains(s, "..") || strings.Contains(s, "@{") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part[0] == '.' || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || !unicode.IsPrint(r) || strings.ContainsRune("~^:?*[\\", r)
	})
}

// GitInto reports whether files may be deployed into the folder at p: a
// folder of the home, never the home itself, OpenLiteSpeed's folder or the
// one this feature keeps its own files in.
func GitInto(p string) bool {
	names, ok := SplitPath(p)
	return ok && len(names) > 0 && !Locked(p) && names[0] != GitFolder
}

// ValidGitSource checks the settings.
func ValidGitSource(g GitSource) bool {
	_, _, _, ok := GitAddress(g.URL)
	folder, plain := SplitPath(g.Folder)
	if !ok || !plain || !GitBranch(g.Branch) || !GitInto(g.Into) {
		return false
	}
	// Git refuses a folder of this name in a repository, in any case.
	for _, n := range folder {
		if strings.EqualFold(n, ".git") {
			return false
		}
	}
	return true
}

// validGit checks a Git request's fields: only a connect carries a source,
// only a pack names a branch, and only a deploy the question it answers or the
// commit it is not for, and never both.
func validGit(r Request) bool {
	if r.Path != "" || r.To != "" || r.Size != 0 || r.Mode != "" || r.ExpectedVersion != "" || r.Names != nil || r.Overwrite {
		return false
	}
	if r.Op == OpGitPack && !GitBranch(r.Branch) || r.Op != OpGitPack && r.Branch != "" {
		return false
	}
	return (r.Git != nil) == (r.Op == OpGitConnect) && (r.Git == nil || ValidGitSource(*r.Git)) && (r.Op == OpGitDeploy || r.Replace == "" && r.Unless == "") &&
		(r.Replace == "" || r.Unless == "" && GitQuestion(r.Replace)) && (r.Unless == "" || gitCommit.MatchString(r.Unless))
}

// GitQuestion reports whether s has the form of a GitRun's Question.
func GitQuestion(s string) bool { return gitQuestion.MatchString(s) }

var (
	gitCommit      = regexp.MustCompile(`^[0-9a-f]{40}$`)
	gitQuestion    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	gitFingerprint = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)
	gitPublicKey   = regexp.MustCompile(`^ssh-ed25519 [A-Za-z0-9+/]{68}( [A-Za-z0-9._-]{1,80})?$`)
)

func gitText(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}

func gitTime(s string) bool {
	if len(s) > 40 {
		return false
	}
	t, err := time.Parse(time.RFC3339, s)
	return err == nil && t.UTC().Format(time.RFC3339) == s
}

func gitNames(names []string, count int) bool {
	if len(names) != min(count, MaxGitNames) {
		return false
	}
	for _, n := range names {
		if n == "" || !gitText(n, maxGitNameBytes) {
			return false
		}
	}
	return true
}

// ValidGitStatus checks a status as an answer to op may carry it.
func ValidGitStatus(op string, g GitStatus) bool {
	if !g.Connected {
		return (op == OpGitStatus || op == OpGitDisconnect) && g == (GitStatus{})
	}
	if op == OpGitDisconnect || !ValidGitSource(g.Source) || len(g.PublicKey) > maxGitKey || !gitPublicKey.MatchString(g.PublicKey) ||
		(g.HostKey != "" && !gitFingerprint.MatchString(g.HostKey)) || (g.Run != nil) != (op == OpGitDeploy) ||
		(g.Pulls != nil) != (op == OpGitPulls) || (g.Pack != nil) != (op == OpGitPack) ||
		(g.Pulls != nil && !validGitPulls(*g.Pulls, g.Source.Branch)) || (g.Pack != nil && !validGitPack(*g.Pack)) {
		return false
	}
	if l := g.Last; l != nil {
		if !gitCommit.MatchString(l.Commit) || !gitText(l.Subject, maxGitText) || !gitText(l.Author, maxGitText) || !gitTime(l.Committed) || !gitTime(l.Deployed) ||
			l.Files < 0 || l.Files > MaxExtractEntries || !ValidGitSource(GitSource{URL: l.URL, Branch: l.Branch, Folder: l.Folder, Into: l.Into}) {
			return false
		}
	}
	r := g.Run
	if r == nil {
		return true
	}
	for _, n := range []int{r.Added, r.Changed, r.Removed, r.Restored, r.Taken, r.Edited, r.Submodules} {
		if n < 0 || n > MaxExtractEntries {
			return false
		}
	}
	if !gitCommit.MatchString(r.Commit) || !gitNames(r.TakenNames, r.Taken) || !gitNames(r.EditedNames, r.Edited) {
		return false
	}
	placed, stopped := r.Added+r.Changed+r.Removed+r.Restored, r.Taken+r.Edited
	switch {
	case r.Same:
		return !r.Placed && placed+stopped+r.Submodules == 0 && !r.LFS && r.Question == ""
	case r.Placed:
		return g.Last != nil && r.Question == ""
	}
	return stopped > 0 && placed == 0 && GitQuestion(r.Question)
}

// ValidDetail reports whether s may be a Git refusal's detail: what git
// said, on one line.
func ValidDetail(s string) bool { return gitText(s, maxGitDetail) }

// pinnedHosts are the ed25519 host keys that large Git hosts publish, so the
// first deploy from one of them already knows its server. Read on
// 2026-12-26 from docs.github.com ("GitHub's SSH key fingerprints"),
// docs.gitlab.com ("GitLab.com settings") and bitbucket.org/site/ssh.
var pinnedHosts = map[string]string{
	"github.com":    "AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
	"gitlab.com":    "AAAAC3NzaC1lZDI1NTE5AAAAIAfuCHKVTjquxvt6CM6tdG4SLp1Btn/nOeHHE5UOzRdf",
	"bitbucket.org": "AAAAC3NzaC1lZDI1NTE5AAAAIIazEu89wgQZ4bqs3d63QSMzYVa0MuJ2e2gKTKqu+UUO",
}

// hostPattern is the name ssh keeps a server's key under.
func hostPattern(host, port string) string {
	if port == "" || port == "22" {
		return host
	}
	if a, err := netip.ParseAddr(host); err == nil {
		host = a.String()
	}
	return "[" + host + "]:" + port
}
