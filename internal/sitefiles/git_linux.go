//go:build linux

package sitefiles

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- the name Git gives a file, not a protection
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"
)

// How a deploy works. The branch's newest commit alone is fetched into a
// bare repository in GitFolder. Git's index there lists the files the last
// deploy put in place, so one step (git read-tree --reset -u) makes the
// folder the same as the commit for those files: new and changed ones are
// written, ones that left the repository are removed, and a file that never
// came from Git is not touched. Before that step the folder is compared
// with the commit, and a deploy that would replace a file of the website's
// own, or one changed on the website since the last deploy, stops and asks
// about them. The answer names that question, so it never replaces a file
// that the question did not count.
//
// Git writes the index when all files are in place. A deploy that is ended
// before that leaves gitPlacing, the tree it was putting there: the next one
// knows that tree's files as Git's own and finishes the work.
//
// Nothing here is safer than the website's user, and nothing needs to be:
// everything runs as that user, in the account's slice, on its own files.
// Git and ssh run by absolute path with a fixed environment.

// The programs, from AlmaLinux's git-core and openssh-clients. Variables for
// the tests.
var (
	gitProgram   = "/usr/bin/git"
	sshProgram   = "/usr/bin/ssh"
	gitProtocols = "https:ssh"
	// gitRemote is the address git is given for a checked URL.
	gitRemote = func(url string) string { return url }
	// gitEnv is added to git's environment: nothing, but in tests.
	gitEnv []string
	// gitLockWait is how long an operation waits for the one before it.
	gitLockWait = 10 * time.Second
	// maxGitFetch bounds what a Git host may send for one deploy.
	maxGitFetch int64 = MaxExtractBytes
)

const (
	gitRef      = "refs/sifruno/deploy"
	gitPlacing  = "refs/sifruno/placing"
	gitSettings = "settings.json"
	// maxGitSettings bounds the settings file, which the website's own user
	// can write.
	maxGitSettings = 32 << 10
	// maxGitList bounds one list of files that git prints: MaxExtractEntries
	// names of 300 bytes with their hashes.
	maxGitList = 40 << 20
	// gitEndTime is what a deploy leaves at least of its time for the step
	// that puts files in place, which must not be cut off.
	gitEndTime = 3 * time.Minute
	// gitAskTime is how long the Git host has to name the branch's newest
	// commit.
	gitAskTime = time.Minute
	// gitWatchTime is how often a fetch's use of the disk is looked at.
	gitWatchTime = time.Second
)

type gitSaved struct {
	Source GitSource  `json:"source"`
	Last   *GitDeploy `json:"last,omitempty"`
}

// gitFail is a refusal with what git said about it.
type gitFail struct{ code, detail string }

func (e *gitFail) Error() string { return e.code + ": " + e.detail }

func gitRefuse(code string) error { return &gitFail{code: code} }

// gitJob is one Git operation of one website.
type gitJob struct {
	home string   // the home's path
	dir  string   // GitFolder's path
	root *os.Root // GitFolder
	lock *os.File
	// index, when it is set, is the index git uses instead of its own.
	index string
	// bare, when it is set, is the repository git works in instead of
	// gitOwnRepo.
	bare string
}

// gitOwnRepo is the website's repository, in GitFolder.
const gitOwnRepo = "repo.git"

func (j *gitJob) repo() string { return cmp.Or(j.bare, gitOwnRepo) }

func (j *gitJob) close() {
	if j.lock != nil {
		j.lock.Close() // gives the lock back
	}
	if j.root != nil {
		j.root.Close()
	}
}

// git answers a Git operation.
func (s *server) git(req Request) error {
	status, err := s.runGit(req)
	if err == nil {
		return answer(s.out, Answer{Git: status})
	}
	var refused *gitFail
	if errors.As(err, &refused) {
		return answer(s.out, Answer{Error: refused.code, Detail: gitLine(refused.detail)})
	}
	return s.fail(errorCode(err))
}

func (s *server) runGit(req Request) (*GitStatus, error) {
	// Git and ssh take paths, not descriptors.
	home, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(s.home))
	if err != nil {
		return nil, err
	}
	j := &gitJob{home: home, dir: filepath.Join(home, GitFolder)}
	defer j.close()
	if err := j.open(req.Op == OpGitConnect); errors.Is(err, fs.ErrNotExist) {
		if req.Op == OpGitDeploy || req.Op == OpGitPulls || req.Op == OpGitPack {
			return nil, gitRefuse(ErrGitNotConnected)
		}
		return &GitStatus{}, nil
	} else if err != nil {
		return nil, err
	}
	if req.Op != OpGitStatus {
		if err := j.take(); err != nil {
			return nil, err
		}
	}
	switch req.Op {
	case OpGitConnect:
		return j.connect(*req.Git)
	case OpGitDisconnect:
		root, err := os.OpenRoot(home)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		if err := root.RemoveAll(GitFolder); err != nil {
			return nil, err
		}
		return &GitStatus{}, nil
	case OpGitDeploy:
		return j.deploy(s, req.Replace, req.Unless)
	case OpGitPulls:
		return j.pulls()
	case OpGitPack:
		return j.pack(req.Branch)
	}
	saved, err := j.settings()
	if errors.Is(err, fs.ErrNotExist) {
		return &GitStatus{}, nil
	}
	if err != nil {
		return nil, err
	}
	return j.status(saved)
}

// open opens GitFolder; make makes it first.
func (j *gitJob) open(make bool) error {
	home, err := os.OpenRoot(j.home)
	if err != nil {
		return err
	}
	defer home.Close()
	if make {
		if err := home.Mkdir(GitFolder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	info, err := home.Lstat(GitFolder)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return gitRefuse(ErrGitFolder)
	}
	if info.Mode().Perm() != 0o700 {
		if err := home.Chmod(GitFolder, 0o700); err != nil {
			return err
		}
	}
	j.root, err = home.OpenRoot(GitFolder)
	return err
}

// take makes this the only change of the website's Git deploys. A check for
// new commits holds the same lock for a moment, so it waits a little.
func (j *gitJob) take() error {
	f, err := j.root.OpenFile("lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	for until := time.Now().Add(gitLockWait); ; time.Sleep(100 * time.Millisecond) {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			break
		}
		if errors.Is(err, unix.EWOULDBLOCK) && time.Now().Before(until) {
			continue
		}
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return gitRefuse(ErrGitBusy)
		}
		return err
	}
	j.lock = f
	return nil
}

// read opens one of the private files. The website's user can put anything
// under its name, also a pipe that nothing is ever written to: what is not a
// file counts as not there.
func (j *gitJob) read(name string) (*os.File, error) {
	f, err := j.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, fs.ErrNotExist
	}
	return f, nil
}

// settings reads what a connect and the last deploy saved. Settings that do
// not read as such are none: connecting again writes new ones.
func (j *gitJob) settings() (gitSaved, error) {
	var saved gitSaved
	f, err := j.read(gitSettings)
	if err != nil {
		return saved, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxGitSettings))
	if err != nil {
		return saved, err
	}
	if json.Unmarshal(raw, &saved) != nil || !ValidGitSource(saved.Source) {
		return gitSaved{}, fs.ErrNotExist
	}
	check := GitStatus{Connected: true, Source: saved.Source, PublicKey: "ssh-ed25519 " + strings.Repeat("A", 68), Last: saved.Last}
	if !ValidGitStatus(OpGitStatus, check) {
		saved.Last = nil
	}
	return saved, nil
}

func (j *gitJob) save(saved gitSaved) error {
	raw, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	return j.write(gitSettings, raw)
}

// write puts a private file in place whole.
func (j *gitJob) write(name string, raw []byte) error {
	temp := name + ".new"
	// What an ended job left, or the website's user put there.
	if err := j.root.Remove(temp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := j.root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err == nil {
		err = j.root.Rename(temp, name)
	}
	if err != nil {
		_ = j.root.Remove(temp)
	}
	return err
}

func (j *gitJob) connect(source GitSource) (*GitStatus, error) {
	saved, err := j.settings()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	moved := err == nil && saved.Source.Into != source.Into
	ctx, cancel := context.WithTimeout(context.Background(), gitAskTime)
	defer cancel()
	if moved {
		// The index lists files of the old folder, which stay where they are.
		// It leaves before the settings name the new one, and the new one's
		// comes after: ended anywhere between, no folder is deployed with
		// another's list.
		if err := j.keepIndex(ctx, saved.Source.Into); err != nil {
			return nil, err
		}
		j.forgetPlacing()
	}
	if err := j.makeKey(); err != nil {
		return nil, err
	}
	saved.Source = source
	if err := j.save(saved); err != nil {
		return nil, err
	}
	if moved {
		j.takeIndex(ctx, source.Into)
	}
	return j.status(saved)
}

// makeKey makes the website's key for its repository when there is none.
func (j *gitJob) makeKey() error {
	if _, err := j.publicKey(); err == nil {
		return nil
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	const comment = "sifruno-deploy"
	block, err := ssh.MarshalPrivateKey(private, comment)
	if err != nil {
		return err
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		return err
	}
	// The private half first: a public key alone would be shown and then
	// not work.
	if err := j.write("key", pem.EncodeToMemory(block)); err != nil {
		return err
	}
	return j.write("key.pub", []byte(strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))+" "+comment+"\n"))
}

func (j *gitJob) publicKey() (string, error) {
	if _, err := j.root.Lstat("key"); err != nil {
		return "", err
	}
	f, err := j.read("key.pub")
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxGitKey+1))
	line := strings.TrimSpace(string(raw))
	if err == nil && !gitPublicKey.MatchString(line) {
		err = fs.ErrNotExist
	}
	return line, err
}

func (j *gitJob) status(saved gitSaved) (*GitStatus, error) {
	key, err := j.publicKey()
	if errors.Is(err, fs.ErrNotExist) {
		return &GitStatus{}, nil // the key was removed by hand: connect again
	}
	if err != nil {
		return nil, err
	}
	return &GitStatus{Connected: true, Source: saved.Source, PublicKey: key, HostKey: j.hostKey(saved.Source.URL), Last: saved.Last}, nil
}

// hostKey is the fingerprint of the Git server's key, when it is known.
func (j *gitJob) hostKey(url string) string {
	transport, host, port, ok := GitAddress(url)
	if !ok || transport != "ssh" {
		return ""
	}
	if pinned, ok := pinnedKey(host, port); ok {
		raw, err := base64.StdEncoding.DecodeString(pinned)
		if err != nil {
			return ""
		}
		if key, err := ssh.ParsePublicKey(raw); err == nil {
			return ssh.FingerprintSHA256(key)
		}
		return ""
	}
	f, err := j.read("known_hosts")
	if err != nil {
		return ""
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return ""
	}
	want := hostPattern(host, port)
	for len(raw) > 0 {
		_, hosts, key, _, rest, err := ssh.ParseKnownHosts(raw)
		if err != nil {
			return ""
		}
		for _, h := range hosts {
			if strings.EqualFold(h, want) {
				return ssh.FingerprintSHA256(key)
			}
		}
		raw = rest
	}
	return ""
}

func pinnedKey(host, port string) (string, bool) {
	if port != "" && port != "22" {
		return "", false
	}
	key, ok := pinnedHosts[host]
	return key, ok
}

// sshCommand is the ssh that git runs, through a shell as git does: every
// part is fixed or the website's own home. It offers the website's key and
// no other, asks nothing, and reads no other file of settings. A server
// whose key is pinned must show that key; any other server's key is kept
// from the first deploy on, and a server that shows another one is refused.
func (j *gitJob) sshCommand(host, port string) (string, error) {
	if strings.ContainsAny(j.dir, "' \"\\%\n") {
		return "", gitRefuse(ErrGitFailed)
	}
	hosts, strict := "known_hosts", "accept-new"
	options := ""
	if key, ok := pinnedKey(host, port); ok {
		hosts, strict, options = "pinned_hosts", "yes", " -o HostKeyAlgorithms=ssh-ed25519"
		if err := j.write(hosts, []byte(host+" ssh-ed25519 "+key+"\n")); err != nil {
			return "", err
		}
	}
	return sshProgram + " -F /dev/null -i '" + j.dir + "/key' -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes" +
		" -o PreferredAuthentications=publickey -o ConnectTimeout=20 -o ServerAliveInterval=15 -o ServerAliveCountMax=4" +
		" -o ClearAllForwardings=yes -o PermitLocalCommand=no -o UpdateHostKeys=no -o LogLevel=ERROR" +
		" -o GlobalKnownHostsFile=/dev/null -o UserKnownHostsFile='" + j.dir + "/" + hosts + "' -o StrictHostKeyChecking=" + strict + options, nil
}

// gitSettingsArgs come before every git command: no password from anywhere,
// no hook, no cleaning in the background (the broker ends what is left when
// the helper ends), one thread (the website's memory limit covers git), and
// an end to a transfer that stands still. A fetch always arrives as one pack,
// whose size can be watched.
var gitSettingsArgs = []string{
	"-c", "credential.helper=", "-c", "core.hooksPath=/dev/null", "-c", "gc.autoDetach=false", "-c", "maintenance.autoDetach=false",
	"-c", "gc.pruneExpire=now", "-c", "gc.autoPackLimit=10", "-c", "pack.threads=1", "-c", "index.threads=1",
	"-c", "fetch.unpackLimit=1", "-c", "http.lowSpeedLimit=1000", "-c", "http.lowSpeedTime=60", "-c", "advice.detachedHead=false",
}

// limitedBuffer keeps at most limit bytes and says when there were more. It
// has no ReadFrom, which a copy would use instead of Write.
type limitedBuffer struct {
	kept  bytes.Buffer
	limit int
	over  bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.kept.Len()+len(p) > b.limit {
		b.over = true
		return 0, errors.New("more output than expected")
	}
	return b.kept.Write(p)
}

// endBuffer keeps the last bytes written to it.
type endBuffer struct{ b []byte }

func (e *endBuffer) Write(p []byte) (int, error) {
	const keep = 16 << 10
	e.b = append(e.b, p...)
	if len(e.b) > keep {
		e.b = append([]byte(nil), e.b[len(e.b)-keep:]...)
	}
	return len(p), nil
}

// run runs git on the bare repository; into, when it is set, is the folder
// the files go in. It answers what git printed, and on a failure a gitFail.
func (j *gitJob) run(ctx context.Context, into, sshCommand string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, gitProgram, append(append([]string{}, gitSettingsArgs...), args...)...) // #nosec G204 -- a fixed program; the arguments are checked (ValidGitSource)
	cmd.Dir = j.dir
	cmd.Env = append([]string{
		"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=" + j.dir, "GIT_DIR=" + j.dir + "/" + j.repo(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_ALLOW_PROTOCOL=" + gitProtocols, "GIT_SSH_COMMAND=" + sshCommand,
	}, gitEnv...)
	if j.index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+j.dir+"/"+j.index)
	}
	if into != "" {
		cmd.Dir = into
		cmd.Env = append(cmd.Env, "GIT_WORK_TREE="+into)
	}
	// Its own process group, so that ending git ends ssh and the rest too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	out, said := &limitedBuffer{limit: maxGitList}, &endBuffer{}
	cmd.Stdout, cmd.Stderr = out, said
	err := cmd.Run()
	switch {
	case err == nil:
		return out.kept.Bytes(), nil
	case ctx.Err() != nil:
		return nil, gitRefuse(ErrTimeLimit)
	case out.over:
		return nil, gitRefuse(ErrTooMany)
	case errors.Is(err, fs.ErrNotExist):
		return nil, gitRefuse(ErrGitMissing)
	}
	text := string(said.b)
	code := gitSaid(text)
	var ended *exec.ExitError
	if errors.As(err, &ended) {
		if w, ok := ended.Sys().(syscall.WaitStatus); ok && w.Signaled() {
			code = ErrGitMemory
		}
	}
	return nil, &gitFail{code: code, detail: text}
}

// gitSaid names what git's and ssh's English messages say. What it does not
// know is ErrGitFailed, with the message itself as the detail.
func gitSaid(text string) string {
	t := strings.ToLower(text)
	for _, known := range []struct{ code, words string }{
		{ErrGitMemory, "signal 9|out of memory"},
		{ErrQuota, "disk quota exceeded"},
		{ErrNoSpace, "no space left on device"},
		{ErrGitNoBranch, "couldn't find remote ref"},
		{ErrGitHostKey, "host key verification failed|remote host identification has changed|no matching host key type"},
		{ErrGitKeyRefused, "permission denied ("},
		{ErrGitCertificate, "ssl certificate problem|server certificate verification failed|no alternative certificate subject name|ssl: certificate"},
		{ErrGitHostError, "returned error: 5|returned error: 429"},
		{ErrGitAccess, "repository not found|could not read username|could not read password|authentication failed|does not appear to be a git repository|project you were looking for could not be found|returned error: 401|returned error: 403|returned error: 404|' not found|access denied"},
		{ErrGitUnreachable, "could not resolve host|connection refused|timed out|connection reset|no route to host|network is unreachable|connection closed by|failed to connect|couldn't connect to server|unable to access|name or service not known|operation too slow"},
	} {
		for _, w := range strings.Split(known.words, "|") {
			if strings.Contains(t, w) {
				return known.code
			}
		}
	}
	return ErrGitFailed
}

// gitLine is what git said as one line that an answer may carry: its last
// lines, without control characters.
func gitLine(text string) string {
	var lines []string
	for _, l := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if l = gitPlain(l); l != "" {
			lines = append(lines, l)
		}
	}
	for len(lines) > 1 && len(strings.Join(lines, " | ")) > maxGitDetail {
		lines = lines[1:]
	}
	return cutText(strings.Join(lines, " | "), maxGitDetail)
}

// gitPlain is text that a commit or a file name holds, fit to be shown.
func gitPlain(s string) string {
	s = strings.ToValidUTF8(s, "?")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsPrint(r):
			return r
		case unicode.IsSpace(r):
			return ' '
		}
		return '?'
	}, s))
}

func cutText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	s = s[:limit-3]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "..."
}

// gitFile is one file as a commit or the index has it.
type gitFile struct {
	mode, sha string
	size      int64
}

// gitWrites reports whether git puts a file with this path in a folder: it
// refuses a repository with one that leads out of the folder, or into a
// repository of its own.
func gitWrites(name string) bool {
	for _, n := range strings.Split(name, "/") {
		if n == "" || n == "." || n == ".." || strings.EqualFold(n, ".git") {
			return false
		}
	}
	return true
}

// tree reads the files of a commit's folder, and the paths of its
// submodules.
func (j *gitJob) tree(ctx context.Context, tree string) (map[string]gitFile, []string, error) {
	raw, err := j.run(ctx, "", "", "ls-tree", "-r", "-l", "-z", "--full-tree", tree)
	if err != nil {
		return nil, nil, err
	}
	files, total := map[string]gitFile{}, int64(0)
	var submodules []string
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
		if line == "" {
			continue
		}
		head, name, ok := strings.Cut(line, "\t")
		f := strings.Fields(head)
		if !ok || len(f) != 4 {
			return nil, nil, gitRefuse(ErrGitFailed)
		}
		if !gitWrites(name) {
			return nil, nil, &gitFail{code: ErrGitBadName, detail: gitPlain(name)}
		}
		if f[1] != "blob" {
			submodules = append(submodules, name)
			continue
		}
		size, err := strconv.ParseInt(f[3], 10, 64)
		if err != nil || size < 0 {
			return nil, nil, gitRefuse(ErrGitFailed)
		}
		files[name] = gitFile{mode: f[0], sha: f[2], size: size}
		if total += size; total > MaxExtractBytes {
			return nil, nil, gitRefuse(ErrTooLarge)
		}
	}
	if len(files)+len(submodules) > MaxExtractEntries {
		return nil, nil, gitRefuse(ErrTooMany)
	}
	return files, submodules, nil
}

// placed reads the files the last deploy put in place, from git's index.
func (j *gitJob) placed(ctx context.Context, into string) (map[string]gitFile, error) {
	files := map[string]gitFile{}
	if _, err := j.root.Lstat("repo.git/index"); errors.Is(err, fs.ErrNotExist) {
		return files, nil
	}
	raw, err := j.run(ctx, into, "", "ls-files", "-s", "-z")
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
		head, name, ok := strings.Cut(line, "\t")
		if f := strings.Fields(head); ok && len(f) == 3 && f[0] != "160000" {
			files[name] = gitFile{mode: f[0], sha: f[1]}
		}
	}
	return files, nil
}

// edited lists the files of the last deploy that are not as it left them,
// and those that are gone, which a deploy puts back. What is in a
// submodule's folder is not Git's here, and not looked at.
func (j *gitJob) edited(ctx context.Context, into string) (changed, gone []string, err error) {
	// The index remembers each file's times, so only changed ones are read.
	// Its exit status says that some are, which the next command lists.
	if _, err := j.run(ctx, into, "", "update-index", "-q", "--ignore-submodules", "--refresh"); err != nil {
		var refused *gitFail
		if errors.As(err, &refused) && refused.code != ErrGitFailed {
			return nil, nil, err
		}
	}
	raw, err := j.run(ctx, into, "", "diff-files", "--ignore-submodules", "--name-status", "-z")
	if err != nil {
		return nil, nil, err
	}
	f := strings.Split(string(raw), "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		switch f[i] {
		case "M", "T":
			changed = append(changed, f[i+1])
		case "D":
			gone = append(gone, f[i+1])
		}
	}
	return changed, gone, nil
}

// placing is the tree that a deploy was putting in place when it was ended,
// or "" when the last one finished.
func (j *gitJob) placing(ctx context.Context) (string, error) {
	raw, err := j.run(ctx, "", "", "rev-parse", "--verify", "--quiet", gitPlacing)
	var none *gitFail
	if errors.As(err, &none) && none.code == ErrGitFailed {
		return "", nil
	}
	return strings.TrimSpace(string(raw)), err
}

// unfinished answers the files of tree, which placing named, that are on the
// website as that deploy left them. The one it was writing when it was ended
// is only the beginning of its file. So is a file that the owner cut or
// emptied since, so it counts as Git's only when it is the one such file and
// a person asked for this deploy (byHand).
func (j *gitJob) unfinished(ctx context.Context, into, tree string, byHand bool) (map[string]gitFile, error) {
	if tree == "" {
		return nil, nil
	}
	var none *gitFail
	files, _, err := j.tree(ctx, tree)
	if errors.As(err, &none) && none.code == ErrGitFailed {
		// The tree is no longer there. Without it, what the deploy left
		// counts as the website's own, which is asked about.
		j.forgetPlacing()
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// An index of that tree, so that git compares as it writes: a
	// .gitattributes file can make a file differ from what the commit holds.
	j.index = "repo.git/placing.index"
	defer func() {
		_ = j.root.Remove(j.index)
		j.index = ""
	}()
	if _, err := j.run(ctx, "", "", "read-tree", tree); err != nil {
		if errors.As(err, &none) && none.code == ErrGitFailed {
			// Git refuses the tree, so none of it was put in place.
			return nil, nil
		}
		return nil, err
	}
	changed, gone, err := j.edited(ctx, into)
	if err != nil {
		return nil, err
	}
	for _, name := range gone {
		delete(files, name)
	}
	var short []string
	for _, name := range changed {
		if byHand && j.cutShort(ctx, filepath.Join(into, name), files[name]) {
			short = append(short, name)
		} else {
			delete(files, name)
		}
	}
	if len(short) > 1 {
		for _, name := range short {
			delete(files, name)
		}
	}
	return files, nil
}

// removeLeft removes what an ended deploy put in place and the commit of
// this one does not have. Git's index does not name those files, so git would
// leave them, and visitors could open them. It answers how many there were.
func removeLeft(into string, unfinished, before, files map[string]gitFile) (int, error) {
	var left []string
	for name := range unfinished {
		_, was := before[name]
		if _, still := files[name]; !was && !still {
			left = append(left, name)
		}
	}
	if len(left) == 0 {
		return 0, nil
	}
	root, err := os.OpenRoot(into)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	for i, name := range left {
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return i, err
		}
		// The folders that are empty now, as git does.
		for dir := path.Dir(name); dir != "." && root.Remove(dir) == nil; dir = path.Dir(dir) {
		}
	}
	return len(left), nil
}

// forgetPlacing removes gitPlacing once a deploy is whole, or changed
// nothing. Should that fail, the next deploy looks at every file again.
func (j *gitJob) forgetPlacing() {
	if _, err := j.root.Lstat("repo.git/HEAD"); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitAskTime)
	defer cancel()
	_, _ = j.run(ctx, "", "", "update-ref", "-d", gitPlacing)
}

// cutShort reports whether the file at p is only the beginning of what f
// names.
func (j *gitJob) cutShort(ctx context.Context, p string, f gitFile) bool {
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() >= f.size || f.size > maxGitList {
		return false
	}
	have, err := os.ReadFile(p) // #nosec G304 -- a file of the website, read as its own user
	if err != nil {
		return false
	}
	whole, err := j.run(ctx, "", "", "cat-file", "blob", f.sha)
	return err == nil && bytes.HasPrefix(whole, have)
}

// sameBlob reports whether the regular file at p holds what f names.
func sameBlob(p string, f gitFile) bool {
	if f.mode == "120000" {
		target, err := os.Readlink(p)
		return err == nil && blobName(strings.NewReader(target), int64(len(target))) == f.sha
	}
	h, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer h.Close()
	info, err := h.Stat()
	return err == nil && info.Mode().IsRegular() && info.Size() == f.size && blobName(h, f.size) == f.sha
}

func blobName(r io.Reader, size int64) string {
	h := sha1.New() // #nosec G401 -- the name Git gives a file, not a protection
	fmt.Fprintf(h, "blob %d\x00", size)
	if n, err := io.Copy(h, io.LimitReader(r, size+1)); err != nil || n != size {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// inTheWay compares the folder at into with the files a deploy would put
// there and answers those that are there without having come from Git, and
// which of them are not the same (taken). A file at a submodule's path is
// taken too: git makes an empty folder of it. It refuses what a deploy never
// replaces, asked or not: a folder where the repository has a file, unless
// all in it came from Git, and a link or a file where the repository has a
// folder.
func inTheWay(into string, files, before map[string]gitFile, submodules []string) (taken []string, own map[string]bool, err error) {
	own = map[string]bool{}
	folders := map[string]bool{".": true}
	// folder checks every folder on the way to a file, each once.
	var folder func(string) (bool, error)
	folder = func(p string) (bool, error) {
		if there, known := folders[p]; known {
			return there, nil
		}
		there, err := folder(path.Dir(p))
		if err != nil {
			return false, err
		}
		if there {
			info, err := os.Lstat(filepath.Join(into, p))
			switch {
			case errors.Is(err, fs.ErrNotExist):
				there = false
			case err != nil:
				return false, err
			case info.IsDir():
			default:
				if _, git := before[p]; !git {
					code := ErrNotAFolder
					if info.Mode()&fs.ModeSymlink != 0 {
						code = ErrIsLink
					}
					return false, &gitFail{code: code, detail: gitPlain(p)}
				}
				there = false // a file that became a folder in the repository
			}
		}
		folders[p] = there
		return there, nil
	}
	// at looks at what is there now; nil is nothing.
	at := func(name string) (fs.FileInfo, error) {
		if there, err := folder(path.Dir(name)); err != nil || !there {
			return nil, err
		}
		info, err := os.Lstat(filepath.Join(into, name))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return info, err
	}
	for _, name := range submodules {
		info, err := at(name)
		if err != nil {
			return nil, nil, err
		}
		if _, git := before[name]; info != nil && !info.IsDir() && !git {
			taken = append(taken, name)
		}
	}
	for name, f := range files {
		info, err := at(name)
		if err != nil {
			return nil, nil, err
		}
		if info == nil {
			continue
		}
		if info.IsDir() {
			err := filepath.WalkDir(filepath.Join(into, name), func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				own, err := filepath.Rel(into, p)
				if err != nil {
					return err
				}
				if _, git := before[own]; !git {
					return &gitFail{code: ErrIsAFolder, detail: gitPlain(name)}
				}
				return nil
			})
			if err != nil {
				return nil, nil, err
			}
			continue
		}
		if _, git := before[name]; !git {
			own[name] = true
			if !sameBlob(filepath.Join(into, name), f) {
				taken = append(taken, name)
			}
		}
	}
	return taken, own, nil
}

// question names a deploy's question: the commit, the folder and every file
// in the way.
func question(commit, into string, taken, edited []string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%q %q\n%q\n%q\n", commit, into, slices.Sorted(slices.Values(taken)), slices.Sorted(slices.Values(edited)))
	return hex.EncodeToString(h.Sum(nil))
}

// room checks that the disk has space for need bytes more, beside what is
// kept free for the server's other websites.
func (j *gitJob) room(need int64) error {
	dir, err := j.root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	if code := compressRoom(int(dir.Fd()), need); code != "" { // #nosec G115 -- a descriptor
		return gitRefuse(code)
	}
	return nil
}

// arriving is the size of the pack that a fetch is writing.
func (j *gitJob) arriving() int64 {
	total := int64(0)
	entries, _ := fs.ReadDir(j.root.FS(), j.repo()+gitPacks)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && strings.HasPrefix(e.Name(), "tmp_") {
			total += info.Size()
		}
	}
	return total
}

// fetch gets the branch's newest commit, as ref. It is stopped when it would fill
// the disk, or brings more than limit: only then is it known how much a Git
// host sends.
func (j *gitJob) fetch(ctx context.Context, command string, source GitSource, ref string, limit int64) error {
	if err := j.room(0); err != nil {
		return err
	}
	watched, stop := context.WithCancelCause(ctx)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		tick := time.NewTicker(gitWatchTime)
		defer tick.Stop()
		for {
			select {
			case <-watched.Done():
				return
			case <-tick.C:
			}
			err := j.room(0)
			if err == nil && j.arriving() > limit {
				err = gitRefuse(ErrTooLarge)
			}
			if err != nil {
				stop(err)
				return
			}
		}
	}()
	_, err := j.run(watched, "", command, "fetch", "--quiet", "--no-tags", "--force", "--depth=1", "--no-recurse-submodules", "--",
		gitRemote(source.URL), "+refs/heads/"+source.Branch+":"+ref)
	why := context.Cause(watched)
	stop(nil)
	<-ended
	if err == nil {
		return nil
	}
	if why != nil && ctx.Err() == nil {
		err = why
	}
	if left := j.tidy(); left != nil {
		return left
	}
	return err
}

func (j *gitJob) deploy(s *server, replace, unless string) (*GitStatus, error) {
	began := time.Now()
	saved, err := j.settings()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, gitRefuse(ErrGitNotConnected)
	}
	if err != nil {
		return nil, err
	}
	source := saved.Source
	transport, host, port, _ := GitAddress(source.URL)
	for _, program := range []string{gitProgram, sshProgram} {
		if _, err := os.Stat(program); err != nil && (program == gitProgram || transport == "ssh") {
			return nil, gitRefuse(ErrGitMissing)
		}
	}
	names, _ := SplitPath(source.Into)
	if dir, code := s.folder(names, false); code == "" {
		err := writable(dir)
		unix.Close(dir)
		if err != nil {
			return nil, err
		}
	} else if code != ErrNotFound {
		return nil, intoRefusal(code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), CompressTime-gitEndTime)
	defer cancel()
	command := ""
	if transport == "ssh" {
		if command, err = j.sshCommand(host, port); err != nil {
			return nil, err
		}
	}
	if err := j.repository(ctx); err != nil {
		return nil, err
	}
	half, err := j.placing(ctx)
	if err != nil {
		return nil, err
	}
	if unless != "" && half == "" {
		// Only asks for the branch's newest commit, so a check that finds
		// nothing new costs one small answer and no look at the files. After
		// a deploy that was ended, the website has files of two commits, so
		// this one goes on also when the branch is back at unless.
		asking, done := context.WithTimeout(ctx, gitAskTime)
		ref := "refs/heads/" + source.Branch
		said, err := j.run(asking, "", command, "ls-remote", "--quiet", "--", gitRemote(source.URL), ref)
		late := asking.Err() != nil && ctx.Err() == nil
		done()
		if late {
			return nil, gitRefuse(ErrGitUnreachable)
		}
		if err != nil {
			return nil, hostRefusal(err, host, port)
		}
		if refCommit(string(said), ref) == unless {
			return j.answer(saved, &GitRun{Commit: unless, Same: true})
		}
	}
	if err := j.fetch(ctx, command, source, gitRef, maxGitFetch); err != nil {
		return nil, hostRefusal(err, host, port)
	}
	last, tree, err := j.commit(ctx, source, gitRef)
	if err != nil {
		return nil, err
	}
	files, submodules, err := j.tree(ctx, tree)
	if err != nil {
		return nil, err
	}
	run := &GitRun{Commit: last.Commit, Submodules: len(submodules), LFS: j.usesLFS(ctx, tree, files)}
	into := filepath.Join(j.home, source.Into)
	if err := j.target(s, names); err != nil {
		return nil, err
	}
	before, err := j.placed(ctx, into)
	if err != nil {
		return nil, err
	}
	unfinished, err := j.unfinished(ctx, into, half, unless == "")
	if err != nil {
		return nil, err
	}
	known := maps.Clone(before)
	maps.Copy(known, unfinished)
	taken, own, err := inTheWay(into, files, known, submodules)
	if err != nil {
		return nil, err
	}
	changed, gone, err := j.edited(ctx, into)
	if err != nil {
		return nil, err
	}
	var edited []string
	for _, name := range changed {
		_, git := unfinished[name]
		if f, still := files[name]; !git && (!still || !sameBlob(filepath.Join(into, name), f)) {
			edited = append(edited, name)
		}
	}
	run.Taken, run.TakenNames = len(taken), firstNames(taken)
	run.Edited, run.EditedNames = len(edited), firstNames(edited)
	if len(taken)+len(edited) > 0 {
		// Asked again when the commit or the files are not those of the
		// question that was answered.
		if asks := question(last.Commit, source.Into, taken, edited); asks != replace {
			run.Question = asks
			return j.answer(saved, run)
		}
	}
	missing := map[string]bool{}
	for _, name := range gone {
		missing[name] = true
	}
	need := int64(0)
	for name, f := range files {
		old, was := before[name]
		switch {
		case !was && own[name]: // the same already, or counted as Taken
		case !was:
			run.Added++
		case old.sha != f.sha || old.mode != f.mode:
			run.Changed++
		case missing[name]:
			run.Restored++
		default:
			continue
		}
		need += f.size + 4096
	}
	for name := range before {
		if _, still := files[name]; !still {
			run.Removed++
		}
	}
	dir, code := s.folder(names, false)
	if code != "" {
		return nil, gitRefuse(code)
	}
	code = compressRoom(dir, need)
	unix.Close(dir)
	if code != "" {
		return nil, gitRefuse(code)
	}
	// Before the record of what was being placed is replaced: ended in
	// between, the next deploy still knows these files.
	left, err := removeLeft(into, unfinished, before, files)
	if err != nil {
		return nil, &gitFail{code: ErrGitHalf, detail: errorCode(err)}
	}
	run.Removed += left
	if _, err := j.run(ctx, "", "", "update-ref", gitPlacing, tree); err != nil {
		return nil, err
	}
	// From here on files change, so this step has all the time that is
	// left, and always some.
	placing, stop := context.WithTimeout(context.Background(), max(gitEndTime, CompressTime-time.Since(began)))
	defer stop()
	if _, err := j.run(placing, into, "", "read-tree", "--reset", "-u", tree); err != nil {
		var refused *gitFail
		if errors.As(err, &refused) {
			// Git looks at every name before it writes the first file.
			if _, name, bad := strings.Cut(refused.detail, "invalid path '"); bad {
				name, _, _ = strings.Cut(name, "'")
				j.forgetPlacing()
				return nil, &gitFail{code: ErrGitBadName, detail: gitPlain(name)}
			}
			return nil, &gitFail{code: ErrGitHalf, detail: refused.code + " | " + refused.detail}
		}
		return nil, err
	}
	j.forgetPlacing()
	run.Placed = true
	last.Files = len(files)
	last.Deployed = time.Now().UTC().Format(time.RFC3339)
	saved.Last = last
	if err := j.save(saved); err != nil {
		// The files are in place and the record of it is not.
		return nil, &gitFail{code: ErrGitHalf, detail: errorCode(err)}
	}
	return j.answer(saved, run)
}

// refCommit is the commit that ls-remote names for ref, or "". Git answers
// every ref that ends in the asked name, so a branch named a/refs/heads/main
// is in the answer for main too, and before it.
func refCommit(said, ref string) string {
	for line := range strings.Lines(said) {
		if commit, name, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok && name == ref {
			return commit
		}
	}
	return ""
}

func (j *gitJob) answer(saved gitSaved, run *GitRun) (*GitStatus, error) {
	status, err := j.status(saved)
	if err != nil {
		return nil, err
	}
	if !status.Connected {
		return nil, gitRefuse(ErrGitNotConnected)
	}
	status.Run = run
	return status, nil
}

// intoRefusal is a refusal of the settings' website folder.
func intoRefusal(code string) error {
	if code == ErrNotAFolder {
		code = ErrGitInto
	}
	return gitRefuse(code)
}

// hostRefusal tells a server whose key is pinned from one whose key was kept
// at the first deploy: connecting again helps only for the second.
func hostRefusal(err error, host, port string) error {
	var refused *gitFail
	if _, pinned := pinnedKey(host, port); pinned && errors.As(err, &refused) && refused.code == ErrGitHostKey {
		return &gitFail{code: ErrGitPinnedKey, detail: refused.detail}
	}
	return err
}

// firstNames are the first names in order, as an answer shows them.
func firstNames(names []string) []string {
	first := make([]string, 0, MaxGitNames)
	slices.Sort(names)
	for _, n := range names[:min(len(names), MaxGitNames)] {
		if n = cutText(gitPlain(n), maxGitNameBytes); n == "" {
			n = "?"
		}
		first = append(first, n)
	}
	return first
}

// gitPacks is where a fetch writes what arrives, in the repository.
const gitPacks = "/objects/pack"

// tidy removes what a git that was ended half way left in the repository:
// its lock files, for this job holds the only lock that counts, and the pack
// that did not arrive whole, which can be large. The repository of a pack goes
// whole.
func (j *gitJob) tidy() error {
	if err := j.root.RemoveAll(gitPreviewRepo); err != nil {
		return err
	}
	stale := []string{"index.lock", "placing.index", "placing.index.lock", "kept.index", "kept.index.lock", "shallow.lock", "config.lock", "HEAD.lock", "packed-refs.lock", "gc.pid", "gc.pid.lock", gitRef + ".lock", gitPlacing + ".lock"}
	for i, name := range stale {
		stale[i] = "repo.git/" + name
	}
	refs, err := fs.ReadDir(j.root.FS(), "repo.git/"+strings.TrimSuffix(gitKeptRef, "/"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range refs {
		if strings.HasSuffix(e.Name(), ".lock") {
			stale = append(stale, "repo.git/"+gitKeptRef+e.Name())
		}
	}
	entries, err := fs.ReadDir(j.root.FS(), gitOwnRepo+gitPacks)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		if n := e.Name(); strings.HasPrefix(n, "tmp_") || strings.HasPrefix(n, ".tmp-") || strings.HasSuffix(n, ".keep") {
			stale = append(stale, gitOwnRepo+gitPacks+"/"+n)
		}
	}
	for _, name := range stale {
		if err := j.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// repository makes the bare repository when there is none, and tidies the
// one that is there.
func (j *gitJob) repository(ctx context.Context) error {
	if _, err := j.root.Lstat("repo.git/HEAD"); err == nil {
		return j.tidy()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_, err := j.run(ctx, "", "", "init", "--quiet", "--bare", "--template=")
	return err
}

// commit reads the commit that was fetched as ref, and finds the tree to deploy.
func (j *gitJob) commit(ctx context.Context, source GitSource, ref string) (*GitDeploy, string, error) {
	raw, err := j.run(ctx, "", "", "show", "-s", "--no-show-signature", "--format=%H%x00%ct%x00%an%x00%s", ref)
	if err != nil {
		return nil, "", err
	}
	f := strings.SplitN(strings.TrimSuffix(string(raw), "\n"), "\x00", 4)
	if len(f) != 4 || !gitCommit.MatchString(f[0]) {
		return nil, "", gitRefuse(ErrGitFailed)
	}
	at, err := strconv.ParseInt(f[1], 10, 64)
	if err != nil {
		return nil, "", gitRefuse(ErrGitFailed)
	}
	last := &GitDeploy{
		Commit: f[0], Author: cutText(gitPlain(f[2]), maxGitText), Subject: cutText(gitPlain(f[3]), maxGitText),
		Committed: time.Unix(min(max(at, 0), 253402300799), 0).UTC().Format(time.RFC3339),
		URL:       source.URL, Branch: source.Branch, Folder: source.Folder, Into: source.Into,
	}
	if source.Folder == "" {
		tree, err := j.run(ctx, "", "", "rev-parse", "--verify", "--quiet", last.Commit+"^{tree}")
		return last, strings.TrimSpace(string(tree)), err
	}
	named := last.Commit + ":" + source.Folder
	if kind, err := j.run(ctx, "", "", "cat-file", "-t", named); err != nil || strings.TrimSpace(string(kind)) != "tree" {
		return nil, "", gitRefuse(ErrGitNoFolder)
	}
	tree, err := j.run(ctx, "", "", "rev-parse", "--verify", "--quiet", named)
	return last, strings.TrimSpace(string(tree)), err
}

// usesLFS reports whether the folder's own .gitattributes hands files to
// Git LFS.
func (j *gitJob) usesLFS(ctx context.Context, tree string, files map[string]gitFile) bool {
	f, ok := files[".gitattributes"]
	if !ok || f.size > 64<<10 || f.mode == "120000" {
		return false
	}
	raw, err := j.run(ctx, "", "", "cat-file", "blob", f.sha)
	if err != nil {
		return false
	}
	lines := bufio.NewScanner(bytes.NewReader(raw))
	for lines.Scan() {
		if l := strings.TrimSpace(lines.Text()); !strings.HasPrefix(l, "#") && strings.Contains(l, "filter=lfs") {
			return true
		}
	}
	return false
}

// target makes the folder the files go in, in a folder that is there.
func (j *gitJob) target(s *server, names []string) error {
	dir, code := s.folder(names, false)
	if code == "" {
		return unix.Close(dir)
	}
	if code != ErrNotFound {
		return intoRefusal(code)
	}
	parent, name, code := s.parent(names)
	if code != "" {
		return gitRefuse(code)
	}
	defer unix.Close(parent)
	if err := unix.Mkdirat(parent, name, 0o755); err != nil {
		return err
	}
	return nil
}
