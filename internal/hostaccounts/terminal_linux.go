//go:build linux

package hostaccounts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"sifruno/internal/termwire"
)

const (
	// bashPath is /bin/bash; /bin is a link there, and the broker follows
	// none to a program it runs.
	bashPath = "/usr/bin/bash"
	// terminalUnits are all units of terminalUnitPattern, for systemctl.
	terminalUnits = "sifruno-terminal-*.scope"
	// terminalHangup is how long a shell has to end once its terminal hung
	// up, before it is killed. An editor saves its swap file in it.
	terminalHangup = 500 * time.Millisecond
	// terminalTyping is how long a program may take nothing of what is
	// typed before the rest of it is dropped.
	terminalTyping = 5 * time.Second
	// terminalKills is how often the end of a terminal's scope is tried.
	terminalKills = 3
)

var terminalUnitPattern = regexp.MustCompile(`^sifruno-terminal-[0-9]{5}-[0-9a-f]{16}\.scope$`)

func terminalUnit(uid int) (string, error) {
	if !validLimitUID(uid) {
		return "", ErrInvalid
	}
	var b [8]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", ErrUnavailable
	}
	return "sifruno-terminal-" + strconv.Itoa(uid) + "-" + hex.EncodeToString(b[:]) + ".scope", nil
}

// terminalRunArgs is systemd-run's whole argument list for a terminal: what a
// site step gets (siteRunArgsIn explains each part), with a unit name of its
// own, a longer time and another environment. The user, the slice with the
// plan's limits, no_new_privs and the empty capability sets are the same, so
// the shell can do nothing that a cron job of the website cannot, and less: a
// setuid program such as sudo or crontab gives it nothing.
//
// The environment is the whole of it:
//
//   - HOME is the website's own, as cron has it, not the empty one of a step:
//     a person's shell reads its ~/.bashrc, wp and composer their settings.
//     The website's programs can write those files; that is why the page says
//     that no server password belongs here.
//   - PATH begins with the website's PHP, so php and composer run the version
//     the website runs. A cron job has /usr/bin:/bin alone, but that has no
//     php at all on a server with OpenLiteSpeed.
//   - wp is a function that bash takes from the environment, as WP-CLI's file
//     is not a program by itself.
//   - No history is kept: ~/.bash_history would be a file of everything typed,
//     in the website's home, its backups and its exports. The same goes for
//     the files of the MariaDB client and of less.
//   - PS1 names the user and the folder; bash's own would name the version.
func terminalRunArgs(r record, unit string, phpDir string, wp bool) ([]string, error) {
	uid, a := r.Account.UID, r.Account
	limits := recordLimits(r)
	if !validLimitUID(uid) || a.GID != uid || !terminalUnitPattern.MatchString(unit) || !strings.HasPrefix(unit, "sifruno-terminal-"+strconv.Itoa(uid)+"-") ||
		!validLimits(limits) || !validUsername(a.Username) || !cleanAbsolute(a.Home) || !cleanAbsolute(a.PublicHTML) ||
		phpDir != "" && (!cleanAbsolute(phpDir) || strings.Contains(phpDir, ":")) {
		return nil, ErrInvalid
	}
	id, path := strconv.Itoa(uid), "/usr/local/bin:/usr/bin:/bin"
	if phpDir != "" {
		path = phpDir + ":" + path
	}
	out := []string{
		"--quiet", "--scope", "--collect", "--no-ask-password",
		"--unit=" + unit,
		"--description=sifruno terminal",
		"--slice=user-" + id + ".slice",
		"--property=TasksMax=" + strconv.Itoa(limits.Processes),
		// The broker ends it at TerminalLife; this is for one that is gone.
		"--property=RuntimeMaxSec=" + strconv.Itoa(int((TerminalLife+time.Minute)/time.Second)),
		"--property=KillMode=control-group",
		"--property=KillSignal=SIGKILL",
		"--", setprivPath,
		"--reuid=" + id, "--regid=" + id, "--clear-groups",
		"--no-new-privs", "--inh-caps=-all", "--bounding-set=-all",
		"--pdeathsig=keep",
		"--", envPath, "-i", "--chdir=" + a.PublicHTML, "--",
		"PATH=" + path,
		"LANG=C.UTF-8",
		"TERM=xterm-256color",
		"HOME=" + a.Home,
		"USER=" + a.Username,
		"LOGNAME=" + a.Username,
		"SHELL=" + bashPath,
		`PS1=\u:\w\$ `,
		"HISTFILE=",
		"MYSQL_HISTFILE=/dev/null",
		"LESSHISTFILE=-",
	}
	if wp && phpDir != "" {
		// No limit of PHP's own, which WP-CLI itself lifted until 3.0: the
		// account's slice bounds the memory of everything here.
		out = append(out, `BASH_FUNC_wp%%=() { php -d memory_limit=-1 `+wpcliPath+` "$@"; }`)
	}
	return append(out, bashPath), nil
}

func cleanAbsolute(p string) bool {
	return filepath.IsAbs(p) && filepath.Clean(p) == p && p != "/" && !strings.ContainsAny(p, "\x00\r\n")
}

// StartTerminal starts bash as the account's user, through the pinned
// systemd-run, setpriv and env, in a transient scope in the account's user
// slice (terminalRunArgs). Root opens nothing in the website: env, which is
// the account's user by then, enters public_html. bash is checked like the
// file helper before every start.
func (n *linuxSystem) StartTerminal(ctx context.Context, r record, in TerminalInput) (shell, error) {
	if ctx.Err() != nil || n.webUID <= 0 || !r.Web.enabled() || n.limitsUID(r.Account.UID) != nil {
		return nil, ErrUnavailable
	}
	if !n.pinned(systemdRun, setprivPath, envPath) {
		return nil, ErrUnavailable
	}
	runs := func(p string) bool {
		info, e := trustedFile(p, false)
		return e == nil && info.Mode().Perm()&0001 != 0
	}
	if !runs(bashPath) {
		return nil, ErrUnavailable
	}
	// A website without its PHP or WP-CLI still gets a shell.
	php, wp := wpPHP(r.Web.PHPVersion), false
	if runs(php) {
		_, e := trustedFile(wpcliPath, false)
		php, wp = filepath.Dir(php), e == nil
	} else {
		php = ""
	}
	unit, e := terminalUnit(r.Account.UID)
	if e != nil {
		return nil, ErrUnavailable
	}
	args, e := terminalRunArgs(r, unit, php, wp)
	if e != nil {
		return nil, ErrUnavailable
	}
	cmd := exec.Command(systemdRun, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C"}
	return startOnTerminal(cmd, in, r.Account.UID, func() error { return n.killTerminal(unit) })
}

// pinned reports whether each of these programs is still the file the broker
// found at its start.
func (n *linuxSystem) pinned(paths ...string) bool {
	for _, p := range paths {
		before, ok := n.tools[p]
		actual, e := trustedFile(p, false)
		if !ok || e != nil || !os.SameFile(before, actual) || before.Size() != actual.Size() || !before.ModTime().Equal(actual.ModTime()) {
			return false
		}
	}
	return true
}

// killTerminal kills every process left in a terminal's scope: a job in the
// background, or one that left the shell's session.
func (n *linuxSystem) killTerminal(unit string) error {
	if !terminalUnitPattern.MatchString(unit) {
		return ErrInvalid
	}
	for range terminalKills {
		out, code, e := n.commandStatus(context.Background(), siteStopTimeout, systemctl, "kill", "--signal=SIGKILL", unit)
		if e == nil && siteUnitGone(unit, code, out) {
			return nil
		}
	}
	return ErrUnavailable
}

// StopTerminals ends every terminal on the server: what a broker that was
// killed left. The shell of such a one is gone with the broker (pdeathsig),
// but not what it started. systemctl does not mind that there is none.
func (n *linuxSystem) StopTerminals(ctx context.Context) error {
	// A scope that ends by itself just then is a failure too, once.
	for range 2 {
		if _, code, e := n.commandStatus(ctx, siteStopTimeout, systemctl, "stop", "--", terminalUnits); e == nil && code == 0 {
			return nil
		}
	}
	return ErrUnavailable
}

// ptyShell is a program on a pseudo-terminal of its own.
type ptyShell struct {
	// pty is the broker's side of the terminal. Closing it hangs up.
	pty  *os.File
	cmd  *exec.Cmd
	rest func() error

	ended  chan struct{}
	status int // set before ended is closed
	// typing guards the time limit for typing, which is over for good once
	// ended is closed.
	typing sync.Mutex

	mu   sync.Mutex
	gone bool // rest has succeeded since the program ended
}

// startOnTerminal starts cmd on a new pseudo-terminal, which is given to uid
// as sshd does, so that a program can open it by its name (tmux, script). The
// program is in a session of its own with that terminal as its controlling
// one, and has it as its three standard files and nothing else of the
// broker's: Go opens every file with O_CLOEXEC, and so does this. What the
// broker was itself started with is marked here.
//
// rest ends what the program started and left; it is called only when the
// program itself has ended.
func startOnTerminal(cmd *exec.Cmd, in TerminalInput, uid int, rest func() error) (shell, error) {
	if !termwire.ValidSize(in.Columns, in.Rows) {
		return nil, ErrInvalid
	}
	pty, tty, e := openTerminalPair(uid)
	if e != nil {
		return nil, ErrUnavailable
	}
	defer tty.Close()
	p := &ptyShell{pty: pty, cmd: cmd, rest: rest, ended: make(chan struct{})}
	if p.Resize(in.Columns, in.Rows) != nil {
		pty.Close()
		return nil, ErrUnavailable
	}
	if unix.CloseRange(3, math.MaxUint32, unix.CLOSE_RANGE_CLOEXEC) != nil {
		pty.Close()
		return nil, ErrUnavailable
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0, Pdeathsig: syscall.SIGKILL}
	started := make(chan error)
	go func() {
		// The parent-death signal comes when the thread that started the
		// program ends, not the broker (prctl(2)), so that thread stays with
		// this goroutine for as long as the program runs.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if e := cmd.Start(); e != nil {
			started <- e
			return
		}
		// No memory image of a shell or of what it runs is written, with what
		// was typed in it. The program is still systemd-run here, which has
		// started nothing; what it becomes and starts inherits the limit.
		e := unix.Prlimit(cmd.Process.Pid, unix.RLIMIT_CORE, &unix.Rlimit{}, nil)
		if e != nil {
			cmd.Process.Kill()
			cmd.Wait()
			started <- e
			return
		}
		started <- nil
		_ = cmd.Wait() // what it ended with is in ProcessState
		p.status = exitStatus(cmd.ProcessState)
		close(p.ended)
		p.typing.Lock()
		defer p.typing.Unlock()
		_ = p.pty.SetWriteDeadline(time.Now()) // what is being typed stops
	}()
	if <-started != nil {
		pty.Close()
		return nil, ErrUnavailable
	}
	return p, nil
}

func exitStatus(state *os.ProcessState) int {
	if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return state.ExitCode()
}

// openTerminalPair opens a new pseudo-terminal: the broker's side, which Go
// waits for as it does for a socket, and the program's, which belongs to uid
// and to nobody else.
func openTerminalPair(uid int) (pty, tty *os.File, err error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (*os.File, *os.File, error) {
		unix.Close(fd)
		return nil, nil, err
	}
	if err = unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		return fail(err)
	}
	other, err := programSide(uintptr(fd))
	if err != nil {
		return fail(err)
	}
	tty = os.NewFile(uintptr(other), "tty")
	fail = func(err error) (*os.File, *os.File, error) {
		unix.Close(fd)
		tty.Close()
		return nil, nil, err
	}
	if err = unix.Fchown(other, uid, -1); err != nil {
		return fail(err)
	}
	if err = unix.Fchmod(other, 0o600); err != nil {
		return fail(err)
	}
	// Backspace takes a whole character that is more than one byte.
	modes, err := unix.IoctlGetTermios(other, unix.TCGETS)
	if err != nil {
		return fail(err)
	}
	modes.Iflag |= unix.IUTF8
	if err = unix.IoctlSetTermios(other, unix.TCSETS, modes); err != nil {
		return fail(err)
	}
	return os.NewFile(uintptr(fd), "pty"), tty, nil
}

// programSide opens the program's side of a pseudo-terminal straight from the
// broker's side, pty, and not by its name in /dev/pts.
func programSide(pty uintptr) (int, error) {
	fd, _, errno := unix.Syscall(unix.SYS_IOCTL, pty, unix.TIOCGPTPEER, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC)
	if errno != 0 {
		return -1, errno
	}
	return int(fd), nil
}

// Read ends with an error when no process has the terminal open any more.
func (p *ptyShell) Read(b []byte) (int, error) { return p.pty.Read(b) }

// Write types nothing once the program has ended: another program of the
// website may still have the terminal open, and would read it.
func (p *ptyShell) Write(b []byte) (int, error) {
	done := 0
	for done < len(b) {
		// A program that takes some of it has its time again.
		if e := p.mayType(); e != nil {
			return done, e
		}
		n, e := p.pty.Write(b[done:min(done+1024, len(b))])
		done += n
		if e == nil {
			continue
		}
		select {
		case <-p.ended:
			return done, os.ErrClosed
		default:
		}
		if errors.Is(e, os.ErrDeadlineExceeded) {
			e = errors.Join(e, p.forget())
		}
		return done, e
	}
	return done, nil
}

// mayType gives the next piece its time, unless the program has ended.
func (p *ptyShell) mayType() error {
	p.typing.Lock()
	defer p.typing.Unlock()
	select {
	case <-p.ended:
		return os.ErrClosed
	default:
	}
	if p.pty.SetWriteDeadline(time.Now().Add(terminalTyping)) != nil {
		return os.ErrClosed // Stop has closed it
	}
	return nil
}

// forget throws away what was typed and no program has read yet. A full
// terminal takes nothing more, not even Ctrl+C.
func (p *ptyShell) forget() error {
	raw, e := p.pty.SyscallConn()
	if e != nil {
		return e
	}
	var failed error
	e = raw.Control(func(pty uintptr) {
		// Only the program's side can throw away all of it: what waits on the
		// way to that side, and what that side has.
		fd, e := programSide(pty)
		if e == nil {
			e = errors.Join(unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIFLUSH), unix.Close(fd))
		}
		failed = e
	})
	return errors.Join(e, failed)
}

func (p *ptyShell) Resize(columns, rows int) error {
	raw, e := p.pty.SyscallConn()
	if e != nil {
		return e
	}
	var failed error
	e = raw.Control(func(fd uintptr) {
		failed = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(columns), Row: uint16(rows)})
	})
	return errors.Join(e, failed)
}

func (p *ptyShell) Ended() <-chan struct{} { return p.ended }

func (p *ptyShell) Status() int { return p.status }

func (p *ptyShell) Rest() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone {
		return nil
	}
	e := p.rest()
	p.gone = e == nil
	return e
}

func (p *ptyShell) Stop() error {
	p.pty.Close()
	select {
	case <-p.ended:
	case <-time.After(terminalHangup):
		_ = p.cmd.Process.Kill()
		<-p.ended
	}
	// Only now: a systemd-run that still ran could make the scope after its
	// end was asked for.
	return p.Rest()
}
