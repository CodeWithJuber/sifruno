//go:build linux

package sitefiles

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- the name Git gives a file, not a protection
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
// own, or one changed on the website since the last deploy, stops and says
// which, unless the request says to replace them.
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
)

const (
	gitRef      = "refs/sifruno/deploy"
	gitSettings = "settings.json"
	// maxGitSettings bounds the settings file, which the website's own user
	// can write.
	maxGitSettings = 32 << 10
	// maxGitList bounds one list of files that git prints: MaxExtractEntries
	// names of 300 bytes with their hashes.
	maxGitList = 40 << 20
	// gitEndTime is what a deploy leaves of its time for the step that puts
	// files in place, which must not be cut off.
	gitEndTime = 3 * time.Minute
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
}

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
		if req.Op == OpGitDeploy {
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
		return j.deploy(s, req.Overwrite)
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
	if info.Mode()&fs.ModeSymlink != 0 {
		return gitRefuse(ErrIsLink)
	}
	if !info.IsDir() {
		return gitRefuse(ErrNotAFolder)
	}
	if info.Mode().Perm() != 0o700 {
		if err := home.Chmod(GitFolder, 0o700); err != nil {
			return err
		}
	}
	j.root, err = home.OpenRoot(GitFolder)
	return err
}

// take makes this the only change of the website's Git deploys.
func (j *gitJob) take() error {
	f, err := j.root.OpenFile("lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return gitRefuse(ErrGitBusy)
		}
		return err
	}
	j.lock = f
	return nil
}

// settings reads what a connect and the last deploy saved. Settings that do
// not read as such are none: connecting again writes new ones.
func (j *gitJob) settings() (gitSaved, error) {
	var saved gitSaved
	f, err := j.root.Open(gitSettings)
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
	f, err := j.root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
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
	if err == nil && saved.Source.Into != source.Into {
		// The index lists files of the old folder, which stay where they are.
		if err := j.root.Remove("repo.git/index"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	if err := j.makeKey(); err != nil {
		return nil, err
	}
	saved.Source = source
	if err := j.save(saved); err != nil {
		return nil, err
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
	f, err := j.root.Open("key.pub")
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
	f, err := j.root.Open("known_hosts")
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
// an end to a transfer that stands still.
var gitSettingsArgs = []string{
	"-c", "credential.helper=", "-c", "core.hooksPath=/dev/null", "-c", "gc.autoDetach=false", "-c", "maintenance.autoDetach=false",
	"-c", "gc.pruneExpire=now", "-c", "gc.autoPackLimit=10", "-c", "pack.threads=1", "-c", "index.threads=1",
	"-c", "http.lowSpeedLimit=1000", "-c", "http.lowSpeedTime=60", "-c", "advice.detachedHead=false",
}

// limitedBuffer keeps at most limit bytes and says when there were more.
type limitedBuffer struct {
	bytes.Buffer
	limit int
	over  bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		b.over = true
		return 0, errors.New("more output than expected")
	}
	return b.Buffer.Write(p)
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
		"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=" + j.dir, "GIT_DIR=" + j.dir + "/repo.git",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_ALLOW_PROTOCOL=" + gitProtocols, "GIT_SSH_COMMAND=" + sshCommand,
	}, gitEnv...)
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
		return out.Bytes(), nil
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

// tree reads the files of a commit's folder, and counts the submodules.
func (j *gitJob) tree(ctx context.Context, tree string) (map[string]gitFile, int, error) {
	raw, err := j.run(ctx, "", "", "ls-tree", "-r", "-l", "-z", "--full-tree", tree)
	if err != nil {
		return nil, 0, err
	}
	files, submodules, total := map[string]gitFile{}, 0, int64(0)
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
		if line == "" {
			continue
		}
		head, name, ok := strings.Cut(line, "\t")
		f := strings.Fields(head)
		if !ok || len(f) != 4 || name == "" {
			return nil, 0, gitRefuse(ErrGitFailed)
		}
		if f[1] != "blob" {
			submodules++
			continue
		}
		size, err := strconv.ParseInt(f[3], 10, 64)
		if err != nil || size < 0 {
			return nil, 0, gitRefuse(ErrGitFailed)
		}
		files[name] = gitFile{mode: f[0], sha: f[2], size: size}
		if total += size; total > MaxExtractBytes {
			return nil, 0, gitRefuse(ErrTooLarge)
		}
	}
	if len(files)+submodules > MaxExtractEntries {
		return nil, 0, gitRefuse(ErrTooMany)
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

// edited lists the files of the last deploy that are not as it left them.
// One that is gone is not among them: a deploy puts it back.
func (j *gitJob) edited(ctx context.Context, into string) ([]string, error) {
	// The index remembers each file's times, so only changed ones are read.
	// Its exit status says that some are, which the next command lists.
	if _, err := j.run(ctx, into, "", "update-index", "-q", "--refresh"); err != nil {
		var refused *gitFail
		if errors.As(err, &refused) && refused.code != ErrGitFailed {
			return nil, err
		}
	}
	raw, err := j.run(ctx, into, "", "diff-files", "--name-status", "-z")
	if err != nil {
		return nil, err
	}
	var names []string
	f := strings.Split(string(raw), "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		if f[i] == "M" || f[i] == "T" {
			names = append(names, f[i+1])
		}
	}
	return names, nil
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
// there and answers those that are taken by a file that did not come from
// Git and is not the same. It refuses what a deploy never replaces, asked or
// not: a folder where the repository has a file, unless all in it came from
// Git, and a link or a file where the repository has a folder.
func inTheWay(into string, files, before map[string]gitFile) ([]string, error) {
	var taken []string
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
	for name, f := range files {
		there, err := folder(path.Dir(name))
		if err != nil {
			return nil, err
		}
		if !there {
			continue
		}
		at := filepath.Join(into, name)
		info, err := os.Lstat(at)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			err := filepath.WalkDir(at, func(p string, d fs.DirEntry, err error) error {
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
				return nil, err
			}
			continue
		}
		if _, git := before[name]; !git && !sameBlob(at, f) {
			taken = append(taken, name)
		}
	}
	return taken, nil
}

func (j *gitJob) deploy(s *server, overwrite bool) (*GitStatus, error) {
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
		return nil, gitRefuse(code)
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
	if _, err := j.run(ctx, "", command, "fetch", "--quiet", "--no-tags", "--force", "--depth=1", "--no-recurse-submodules", "--",
		gitRemote(source.URL), "+refs/heads/"+source.Branch+":"+gitRef); err != nil {
		return nil, err
	}
	last, tree, err := j.commit(ctx, source)
	if err != nil {
		return nil, err
	}
	files, submodules, err := j.tree(ctx, tree)
	if err != nil {
		return nil, err
	}
	run := &GitRun{Submodules: submodules, LFS: j.usesLFS(ctx, tree, files)}
	into := filepath.Join(j.home, source.Into)
	if err := j.target(s, names); err != nil {
		return nil, err
	}
	before, err := j.placed(ctx, into)
	if err != nil {
		return nil, err
	}
	taken, err := inTheWay(into, files, before)
	if err != nil {
		return nil, err
	}
	changed, err := j.edited(ctx, into)
	if err != nil {
		return nil, err
	}
	var edited []string
	for _, name := range changed {
		if f, still := files[name]; !still || !sameBlob(filepath.Join(into, name), f) {
			edited = append(edited, name)
		}
	}
	if len(taken)+len(edited) > 0 && !overwrite {
		run.Taken, run.TakenNames = len(taken), firstNames(taken)
		run.Edited, run.EditedNames = len(edited), firstNames(edited)
		return j.answer(saved, run)
	}
	need := int64(0)
	for name, f := range files {
		old, was := before[name]
		switch {
		case !was:
			run.Added++
		case old.sha != f.sha || old.mode != f.mode:
			run.Changed++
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
	// From here on files change, so this step has time of its own.
	placing, stop := context.WithTimeout(context.Background(), gitEndTime)
	defer stop()
	if _, err := j.run(placing, into, "", "read-tree", "--reset", "-u", tree); err != nil {
		var refused *gitFail
		if errors.As(err, &refused) {
			return nil, &gitFail{code: ErrGitHalf, detail: refused.code + " | " + refused.detail}
		}
		return nil, err
	}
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

// repository makes the bare repository when there is none, and removes the
// lock files of a git that was ended half way: this job holds the only lock
// that counts.
func (j *gitJob) repository(ctx context.Context) error {
	if _, err := j.root.Lstat("repo.git/HEAD"); err == nil {
		for _, stale := range []string{"index.lock", "shallow.lock", "config.lock", "HEAD.lock", "packed-refs.lock", "gc.pid", "gc.pid.lock", gitRef + ".lock"} {
			if err := j.root.Remove("repo.git/" + stale); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_, err := j.run(ctx, "", "", "init", "--quiet", "--bare", "--template=")
	return err
}

// commit reads the commit that was fetched, and finds the tree to deploy.
func (j *gitJob) commit(ctx context.Context, source GitSource) (*GitDeploy, string, error) {
	raw, err := j.run(ctx, "", "", "show", "-s", "--no-show-signature", "--format=%H%x00%ct%x00%an%x00%s", gitRef)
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
		return gitRefuse(code)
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
