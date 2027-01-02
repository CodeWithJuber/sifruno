//go:build linux

package hostaccounts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// lockStepTimeout bounds each of the check's connections to the storage.
	lockStepTimeout = 30 * time.Second
	// maxStoredList bounds the storage's list of data files (about 100 bytes
	// for each 16 MiB) and restic's list of backups.
	maxStoredList = 64 << 20

	// lockProbe is the one file the check may delete: its own, in a folder
	// restic does not look at. It stays there between checks, since a locked
	// storage never lets it go.
	lockProbe  = "/sifruno-lock-check/file"
	restAccept = "application/vnd.x.restic.rest.v2"
)

// What the check writes into its own file, one of the two at a time.
const (
	lockText      = "Sifruno made this file to check that it cannot delete it. It holds nothing else.\n"
	lockOtherText = "Sifruno wrote over its own file here, so this storage does not refuse changes.\n"
)

// remoteLine is one connection to the storage server: what is written goes
// to the program there, what it prints is read. said is the end of what ssh
// and that program printed as errors, for after close.
type remoteLine struct {
	io.Reader
	in    io.WriteCloser
	close func()
	said  func() []byte
}

// startSSH runs ssh with these arguments, directly and with no shell, and
// kills its process group when ctx ends or the line is closed.
func startSSH(ctx context.Context, args []string, dir string) (*remoteLine, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "HOME=" + dir}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = time.Second
	cmd.Cancel = func() error { return unix.Kill(-cmd.Process.Pid, unix.SIGKILL) }
	errs := &tailBuffer{}
	cmd.Stderr = errs
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, ErrUnavailable
	}
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		cancel()
		return nil, ErrUnavailable
	}
	var once sync.Once
	return &remoteLine{Reader: out, in: in, said: func() []byte { return errs.b }, close: func() {
		once.Do(func() {
			_ = in.Close()
			// ssh says why it failed just before it ends by itself.
			done := time.AfterFunc(2*time.Second, cancel)
			_, _ = io.Copy(io.Discard, out)
			_ = cmd.Wait()
			done.Stop()
			cancel()
		})
	}}, nil
}

// openLine starts ssh to the target with the host keys in this file, asking
// for these words.
func (e *resticEngine) openLine(ctx context.Context, t BackupTarget, hosts string, words ...string) (*remoteLine, error) {
	args := sshArgs(e.dir, hosts, t, words...)
	if _, ok := sshCommand(args); !ok {
		return nil, ErrUnavailable
	}
	return e.ssh(ctx, args, e.dir)
}

func lockAnswer(state, why string, said []byte) BackupLock {
	now := time.Now().UTC()
	return BackupLock{State: state, Why: why, Detail: backupDetail(said), CheckedAt: &now}
}

// CheckLock answers whether this server can delete or change anything on
// the append-only target. It asks with the key the backups use.
func (e *resticEngine) CheckLock(ctx context.Context, t BackupTarget) BackupLock {
	if why, detail := addOnlyProblem(t); why != "" {
		return lockAnswer(NotLocked, why, []byte(detail))
	}
	if e.prepare() != nil || e.tools() != nil {
		return lockAnswer(LockUnknown, "tools", nil)
	}
	if l := e.keyTied(ctx, t, knownHosts); l.State != Locked {
		return l
	}
	l := e.holdsNoHome(ctx, t, knownHosts)
	if l.State == NotLocked {
		return l
	}
	return bothAnswers(l, e.refusesDeletes(ctx, t, knownHosts))
}

// bothAnswers is Locked only when both are; Not locked comes before Not
// known.
func bothAnswers(a, b BackupLock) BackupLock {
	if b.State == NotLocked || a.State == Locked {
		return b
	}
	return a
}

// keyTied asks the storage server for SFTP and for a command of this
// server's choice. Locked here means the key's own program answered both
// times; whether that program refuses deletes is refusesDeletes' question.
func (e *resticEngine) keyTied(ctx context.Context, t BackupTarget, hosts string) BackupLock {
	word := make([]byte, 16)
	if _, err := rand.Read(word); err != nil {
		return lockAnswer(LockUnknown, "tools", nil)
	}
	echo := "sifruno-" + hex.EncodeToString(word)
	answer := lockAnswer(Locked, "", nil)
	for _, way := range []struct {
		why, got string
		words    []string
		say      []byte
		heard    func([]byte) string
	}{
		{"sftp", "the storage server gave this server's key SFTP", []string{"-s", "--", t.Host, "sftp"}, sftpHello, heardSFTP},
		{"command", "the storage server ran a command of this server's choice", []string{"--", t.Host, "echo", echo}, nil, func(b []byte) string { return heardCommand(b, echo) }},
	} {
		// One way that is open settles it, also when the other is not known.
		heard, said, late := e.ask(ctx, t, hosts, way.words, way.say, way.heard)
		switch {
		case heard == heardOpen:
			return lockAnswer(NotLocked, way.why, []byte(way.got))
		case heard == heardTied || answer.State != Locked:
		case late:
			answer = lockAnswer(LockUnknown, "timeout", said)
		case heard == heardNothing:
			answer = lockAnswer(LockUnknown, "connect", said)
		default:
			answer = lockAnswer(LockUnknown, "answer", said)
		}
	}
	return answer
}

// ask opens one line, says say, and listens until heard can tell, the other
// side ends, or the time is up (late).
func (e *resticEngine) ask(ctx context.Context, t BackupTarget, hosts string, words []string, say []byte, heard func([]byte) string) (answer string, said []byte, late bool) {
	ctx, cancel := context.WithTimeout(ctx, lockStepTimeout)
	defer cancel()
	line, err := e.openLine(ctx, t, hosts, words...)
	if err != nil {
		return heardNothing, nil, false
	}
	defer line.close()
	if len(say) > 0 {
		// A line that is gone already shows in the read below.
		_, _ = line.in.Write(say)
	}
	var got []byte
	part := make([]byte, 1<<10)
	for len(got) < maxHeard {
		n, err := line.Read(part)
		got = append(got, part[:n]...)
		if answer = heard(got); answer != heardNothing {
			return answer, got, false
		}
		if err != nil {
			late = ctx.Err() != nil
			line.close()
			return heardNothing, append(line.said(), got...), late
		}
	}
	return heardOther, got, false
}

// storageREST speaks restic's REST protocol with the key's program over one
// ssh connection. Every request goes over that one: an http.Client may ask for
// a second connection while the first is between two requests, and there is
// none to give.
type storageREST struct {
	ctx       context.Context
	line      *remoteLine
	transport *http.Transport
	conn      *http.ClientConn // from the first request on
}

// lineConn makes the line a net.Conn. Time limits are the context's, which
// ends ssh and with it every read and write.
type lineConn struct{ *remoteLine }

type lineAddr struct{}

func (lineAddr) Network() string { return "ssh" }
func (lineAddr) String() string  { return "backup storage" }

func (c lineConn) Write(b []byte) (int, error)    { return c.in.Write(b) }
func (c lineConn) Close() error                   { c.close(); return nil }
func (lineConn) LocalAddr() net.Addr              { return lineAddr{} }
func (lineConn) RemoteAddr() net.Addr             { return lineAddr{} }
func (lineConn) SetDeadline(time.Time) error      { return nil }
func (lineConn) SetReadDeadline(time.Time) error  { return nil }
func (lineConn) SetWriteDeadline(time.Time) error { return nil }

func (e *resticEngine) openREST(ctx context.Context, t BackupTarget, hosts string) (*storageREST, error) {
	line, err := e.openLine(ctx, t, hosts, "--", t.Host, lockRemoteWord)
	if err != nil {
		return nil, err
	}
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	return &storageREST{ctx: ctx, line: line, transport: &http.Transport{Protocols: &protocols, DisableCompression: true,
		DialContext: func(context.Context, string, string) (net.Conn, error) { return lineConn{line}, nil }}}, nil
}

// do sends one request and answers the status with at most max bytes of the
// body, or 0 when no answer came. A redirect is an answer, and not followed.
func (r *storageREST) do(method, path, body string, max int64) (int, []byte) {
	var content io.Reader
	if method == http.MethodPost {
		content = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(r.ctx, method, "http://storage"+path, content)
	if err != nil {
		return 0, nil
	}
	req.Header.Set("Accept", restAccept)
	if r.conn == nil {
		if r.conn, err = r.transport.NewClientConn(r.ctx, "http", "storage:80"); err != nil {
			return 0, nil
		}
	}
	res, err := r.conn.RoundTrip(req)
	if err != nil {
		return 0, nil
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil || int64(len(b)) > max {
		return 0, nil
	}
	return res.StatusCode, b
}

// statusWords says what was answered to what.
func statusWords(what string, code int) []byte {
	return []byte(what + " was answered with " + http.StatusText(code) + " (" + strconv.Itoa(code) + ")")
}

// unclear is the answer when a request on r was not answered (code 0), or
// with something the check does not understand.
func (r *storageREST) unclear(what string, code int) BackupLock {
	if code != 0 {
		return lockAnswer(LockUnknown, "answer", statusWords(what, code))
	}
	late := r.ctx.Err() != nil
	r.line.close()
	if late {
		return lockAnswer(LockUnknown, "timeout", r.line.said())
	}
	return lockAnswer(LockUnknown, "connect", r.line.said())
}

// holdsNoHome looks whether the backup user's login files can be seen in the
// folder. It asks for no content and writes nothing. Locked here means that
// none of them is there.
func (e *resticEngine) holdsNoHome(ctx context.Context, t BackupTarget, hosts string) BackupLock {
	ctx, cancel := context.WithTimeout(ctx, lockStepTimeout)
	defer cancel()
	r, err := e.openREST(ctx, t, hosts)
	if err != nil {
		return lockAnswer(LockUnknown, "connect", nil)
	}
	defer r.line.close()
	answer := lockAnswer(Locked, "", nil)
	for _, file := range homeFiles(t.User) {
		switch code, _ := r.do(http.MethodHead, file, "", 4<<10); {
		case code == http.StatusOK:
			return lockAnswer(NotLocked, "home", []byte("the storage has the login file "+t.Path+file))
		case code == http.StatusNotFound:
		case code == 0:
			return r.unclear("Looking for "+file, code)
		case answer.State == Locked:
			answer = r.unclear("Looking for "+file, code)
		}
	}
	return answer
}

// refusesDeletes asks the storage to delete and to overwrite the check's
// own file, and to delete files of each of restic's kinds under names that
// belong to nothing. An append-only storage refuses each before it looks
// whether the file is there; one that is not says it is gone or not found.
// No backup's file is ever named.
func (e *resticEngine) refusesDeletes(ctx context.Context, t BackupTarget, hosts string) BackupLock {
	ctx, cancel := context.WithTimeout(ctx, lockStepTimeout)
	defer cancel()
	r, err := e.openREST(ctx, t, hosts)
	if err != nil {
		return lockAnswer(LockUnknown, "connect", nil)
	}
	defer r.line.close()
	said, unclear := statusWords, r.unclear
	done := func(code int) bool { return code >= 200 && code < 300 }

	// The file is made the first time and refused as already there later.
	if code, _ := r.do(http.MethodPost, lockProbe, lockText, 4<<10); !done(code) && code != http.StatusForbidden {
		return unclear("Adding a file", code)
	}
	code, before := r.do(http.MethodGet, lockProbe, "", 4<<10)
	if code != http.StatusOK {
		return unclear("Reading the file back", code)
	}
	if code, _ = r.do(http.MethodDelete, lockProbe, "", 4<<10); done(code) {
		return lockAnswer(NotLocked, "deleted", said("Deleting the check's own file", code))
	} else if code != http.StatusForbidden {
		return unclear("Deleting the check's own file", code)
	}
	other := lockOtherText
	if string(before) == other {
		other = lockText
	}
	if code, _ = r.do(http.MethodPost, lockProbe, other, 4<<10); done(code) {
		return lockAnswer(NotLocked, "overwritten", said("Overwriting the check's own file", code))
	} else if code != http.StatusForbidden {
		return unclear("Overwriting the check's own file", code)
	}
	// What was refused must not have happened all the same.
	switch code, after := r.do(http.MethodGet, lockProbe, "", 4<<10); {
	case code == http.StatusNotFound:
		return lockAnswer(NotLocked, "deleted", []byte("the check's own file is gone although its deletion was refused"))
	case code != http.StatusOK:
		return unclear("Reading the file again", code)
	case string(after) != string(before):
		return lockAnswer(NotLocked, "overwritten", []byte("the check's own file changed although that was refused"))
	}
	for _, kind := range []string{"snapshots", "data", "index", "keys"} {
		var name [32]byte
		if _, err := rand.Read(name[:]); err != nil {
			return lockAnswer(LockUnknown, "tools", nil)
		}
		what := "Deleting a file that does not exist from " + kind
		if code, _ := r.do(http.MethodDelete, "/"+kind+"/"+hex.EncodeToString(name[:]), "", 4<<10); done(code) || code == http.StatusNotFound {
			return lockAnswer(NotLocked, "not_refused", said(what, code))
		} else if code != http.StatusForbidden {
			return unclear(what, code)
		}
	}
	return lockAnswer(Locked, "", nil)
}

// Stored reads how much an append-only target holds, nil when that could
// not be read. First it takes away restic's stale locks, which such a
// storage lets go and the weekly clean-up does not (it does not run here).
func (e *resticEngine) Stored(ctx context.Context, t BackupTarget) *BackupStored {
	ctx, cancel := context.WithTimeout(ctx, storedTimeout)
	defer cancel()
	if e.prepare() != nil {
		return nil
	}
	_, _, _ = e.restic(ctx, t, knownHosts, storedTimeout, nil, "unlock")
	list := &boundedBuffer{max: maxStoredList}
	if _, code, err := e.restic(ctx, t, knownHosts, storedTimeout, list, "snapshots", "--json", "--no-lock", "--host", backupHost); err != nil || code != 0 {
		return nil
	}
	s, ok := parseStored(list.b, time.Now().UTC())
	if !ok {
		return nil
	}
	r, err := e.openREST(ctx, t, knownHosts)
	if err != nil {
		return nil
	}
	defer r.line.close()
	code, body := r.do(http.MethodGet, "/data/", "", maxStoredList)
	var files []struct {
		Size uint64 `json:"size"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &files) != nil {
		return nil
	}
	for _, f := range files {
		s.Bytes += f.Size
	}
	return &s
}
