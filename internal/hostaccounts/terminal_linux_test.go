//go:build linux

package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"sifruno/internal/termwire"
)

// The user, the slice and the limits are a site step's; the program and its
// environment are fixed, whatever the account is called.
func TestTerminalRunArgsBoundTheShellToTheAccountSlice(t *testing.T) {
	r := record{Account: Account{UID: 20001, GID: 20001, Username: "alice", Home: "/home/alice", PublicHTML: "/home/alice/public_html", Limits: AccountLimits{Processes: 64, MemoryMiB: 512, CPUPercent: 50}}}
	unit, err := terminalUnit(20001)
	if err != nil || !strings.HasPrefix(unit, "sifruno-terminal-20001-") || siteUnitPattern.MatchString(unit) {
		t.Fatalf("unit %q: %v", unit, err)
	}
	got, err := terminalRunArgs(r, unit, "/usr/local/lsws/lsphp83/bin", true)
	want := []string{
		"--quiet", "--scope", "--collect", "--no-ask-password",
		"--unit=" + unit,
		"--description=sifruno terminal",
		"--slice=user-20001.slice",
		"--property=TasksMax=64",
		"--property=RuntimeMaxSec=28860",
		"--property=KillMode=control-group",
		"--property=KillSignal=SIGKILL",
		"--", "/usr/bin/setpriv",
		"--reuid=20001", "--regid=20001", "--clear-groups",
		"--no-new-privs", "--inh-caps=-all", "--bounding-set=-all",
		"--pdeathsig=keep",
		"--", "/usr/bin/env", "-i", "--chdir=/home/alice/public_html", "--",
		"PATH=/usr/local/lsws/lsphp83/bin:/usr/local/bin:/usr/bin:/bin",
		"LANG=C.UTF-8",
		"TERM=xterm-256color",
		"HOME=/home/alice",
		"USER=alice",
		"LOGNAME=alice",
		"SHELL=/usr/bin/bash",
		`PS1=\u:\w\$ `,
		"HISTFILE=",
		"MYSQL_HISTFILE=/dev/null",
		"LESSHISTFILE=-",
		`BASH_FUNC_wp%%=() { php -d memory_limit=-1 /usr/local/lib/sifruno/wp-cli-3.0.1.phar "$@"; }`,
		"/usr/bin/bash",
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("args: %v\n got %q\nwant %q", err, got, want)
	}
	without, err := terminalRunArgs(r, unit, "", true)
	if err != nil || !slices.Contains(without, "PATH=/usr/local/bin:/usr/bin:/bin") || strings.Contains(strings.Join(without, " "), "wp-cli") {
		t.Fatalf("a website without its PHP: %v %q", err, without)
	}
	for name, change := range map[string]func(*record, *string, *string){
		"root":                    func(r *record, unit, _ *string) { r.Account.UID, r.Account.GID = 0, 0 },
		"a system user":           func(r *record, _, _ *string) { r.Account.UID, r.Account.GID = 990, 990 },
		"another group":           func(r *record, _, _ *string) { r.Account.GID = 20002 },
		"another account's unit":  func(_ *record, unit, _ *string) { *unit = "sifruno-terminal-20002-0123456789abcdef.scope" },
		"a unit of another kind":  func(_ *record, unit, _ *string) { *unit = "sifruno-site-20001-0123456789abcdef.scope" },
		"a name that is not one":  func(r *record, _, _ *string) { r.Account.Username = "a=b" },
		"no folder":               func(r *record, _, _ *string) { r.Account.PublicHTML = "" },
		"a folder with a way up":  func(r *record, _, _ *string) { r.Account.PublicHTML = "/home/alice/../bob" },
		"a home with a line feed": func(r *record, _, _ *string) { r.Account.Home = "/home/alice\nX=1" },
		"two folders for PHP":     func(_ *record, _, php *string) { *php = "/usr/bin:/tmp" },
	} {
		r, unit, php := r, unit, ""
		change(&r, &unit, &php)
		if got, err := terminalRunArgs(r, unit, php, false); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v %q", name, err, got)
		}
	}
}

func TestStartTerminalRefusesBeforeStartingAnything(t *testing.T) {
	r := record{Account: Account{UID: 20001, GID: 20001, Username: "alice", Home: "/home/alice", PublicHTML: "/home/alice/public_html"}, Web: WebState{PHPVersion: "8.3", QuotaMiB: 200}}
	if !r.Web.enabled() {
		t.Fatal("the fixture's website is not live")
	}
	for name, c := range map[string]struct {
		n *linuxSystem
		r record
	}{
		"no web operation":      {&linuxSystem{opts: BrokerOptions{ControllerUID: 20500}, tools: map[string]os.FileInfo{}}, r},
		"no website":            {&linuxSystem{opts: BrokerOptions{ControllerUID: 20500}, webUID: 990, tools: map[string]os.FileInfo{}}, record{Account: r.Account}},
		"the controller's user": {&linuxSystem{opts: BrokerOptions{ControllerUID: 20001}, webUID: 990, tools: map[string]os.FileInfo{}}, r},
		"tools not checked":     {&linuxSystem{opts: BrokerOptions{ControllerUID: 20500}, webUID: 990, tools: map[string]os.FileInfo{}}, r},
	} {
		if sh, err := c.n.StartTerminal(t.Context(), c.r, usualSize); !errors.Is(err, ErrUnavailable) || sh != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// realShell starts bash as this test's user with the terminal's own
// environment, its home and its folder in a new folder. What it leaves
// running is ended through its session, for want of a scope.
func realShell(t *testing.T, home string) func(TerminalInput) (shell, error) {
	t.Helper()
	r := record{Account: Account{UID: 20001, GID: 20001, Username: "alice", Home: home, PublicHTML: filepath.Join(home, "public_html"), Limits: AccountLimits{Processes: 64, MemoryMiB: 512, CPUPercent: 50}}}
	if err := os.MkdirAll(r.Account.PublicHTML, 0o755); err != nil {
		t.Fatal(err)
	}
	args, err := terminalRunArgs(r, "sifruno-terminal-20001-0123456789abcdef.scope", "", false)
	if err != nil {
		t.Fatal(err)
	}
	// From env on: neither systemd nor another user is to be had here.
	args = args[slices.Index(args, envPath):]
	return func(in TerminalInput) (shell, error) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = "/"
		return startOnTerminal(cmd, in, os.Getuid(), func() error { return endSession(cmd.Process.Pid) })
	}
}

// endSession kills every process of a session, as the scope's end does.
func endSession(id int) error {
	for range 100 {
		left := sessionProcesses(id)
		if len(left) == 0 {
			return nil
		}
		for _, pid := range left {
			unix.Kill(pid, unix.SIGKILL)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return ErrUnavailable
}

// sessionProcesses are the processes of a session that are not zombies.
func sessionProcesses(id int) []int {
	var out []int
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, path := range stats {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		fields := strings.Fields(string(data[strings.LastIndexByte(string(data), ')')+1:]))
		if len(fields) > 3 && fields[0] != "Z" && fields[3] == strconv.Itoa(id) {
			pid, _ := strconv.Atoi(strings.Fields(string(data))[0])
			out = append(out, pid)
		}
	}
	return out
}

// realTerminal opens a terminal through the broker's real route with a real
// shell on a real pseudo-terminal behind it.
func realTerminal(t *testing.T) (*store, Terminal, string) {
	t.Helper()
	s, f := webStore(t)
	home := t.TempDir()
	f.terminals.real = realShell(t, home)
	term := openFixtureTerminal(t, brokerClient(t, s), liveFixture(t, s).Account.ID)
	notForever(t, term)
	return s, term, home
}

// notForever ends a terminal that something keeps open, so that a test that
// waits for it fails and does not hang.
func notForever(t *testing.T, term Terminal) {
	late := time.AfterFunc(time.Minute, func() { term.Close() })
	t.Cleanup(func() { late.Stop() })
}

func say(t *testing.T, term Terminal, line string) {
	t.Helper()
	if err := term.Type([]byte(line)); err != nil {
		t.Fatal(err)
	}
}

// The broker's files are closed to the shell: it has the terminal three times
// and bash's own fourth one, whatever else the broker holds open.
func TestTerminalHasNothingOfTheBrokers(t *testing.T) {
	secret, err := os.Open("/etc/hostname")
	if err != nil {
		t.Fatal(err)
	}
	defer secret.Close()
	// As a file that the broker was started with: it goes to every program
	// that is not kept from it.
	if _, err := unix.FcntlInt(secret.Fd(), unix.F_SETFD, 0); err != nil {
		t.Fatal(err)
	}
	_, term, home := realTerminal(t)
	say(t, term, "ls -l /proc/$$/fd | cat; echo done:$((40+2))\n")
	text := shown(t, term, "done:42")
	found := regexp.MustCompile(` (\d+) -> (\S+)`).FindAllStringSubmatch(text, -1)
	var numbers []string
	for _, m := range found {
		numbers = append(numbers, m[1])
		if !strings.HasPrefix(m[2], "/dev/pts/") {
			t.Errorf("descriptor %s is %s", m[1], m[2])
		}
	}
	if !slices.Equal(numbers, []string{"0", "1", "2", "255"}) {
		t.Fatalf("descriptors %q in %q", numbers, text)
	}

	// The environment bash was started with; a startup file of this computer
	// may have added to it since.
	say(t, term, "echo names:$(tr '\\0' '\\n' </proc/$$/environ | cut -d= -f1 | sort | tr '\\n' ,):names; echo done:$((40+3))\n")
	names := regexp.MustCompile(`names:(\S+):names`).FindStringSubmatch(shown(t, term, "done:43"))
	if want := "HISTFILE,HOME,LANG,LESSHISTFILE,LOGNAME,MYSQL_HISTFILE,PATH,PS1,SHELL,TERM,USER,"; names == nil || names[1] != want {
		t.Fatalf("environment %q, want %q", names, want)
	}
	say(t, term, "pwd; umask; ulimit -c; ulimit -Hc; stat -Lc '%U %a' /proc/self/fd/0; echo done:$((40+4))\n")
	text = shown(t, term, "done:44")
	me, _ := exec.Command("id", "-un").Output()
	for _, line := range []string{filepath.Join(home, "public_html"), "0022", "0\r\n0\r\n", strings.TrimSpace(string(me)) + " 600"} {
		if !strings.Contains(text, line) {
			t.Errorf("no %q in %q", line, text)
		}
	}
}

// wp is the website's WP-CLI, run with the PHP that comes first in PATH, and
// not a thing a program outside bash has to find.
func TestTerminalHasWP(t *testing.T) {
	r := record{Account: Account{UID: 20001, GID: 20001, Username: "alice", Home: t.TempDir(), Limits: AccountLimits{Processes: 64, MemoryMiB: 512, CPUPercent: 50}}}
	r.Account.PublicHTML = r.Account.Home
	php := t.TempDir()
	if err := os.WriteFile(filepath.Join(php, "php"), []byte("#!/bin/sh\nprintf '<%s>' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	args, err := terminalRunArgs(r, "sifruno-terminal-20001-0123456789abcdef.scope", php, true)
	if err != nil {
		t.Fatal(err)
	}
	args = append(args[slices.Index(args, envPath):], "-c", `wp plugin list "a b"`)
	out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
	if want := "<-d><memory_limit=-1><" + wpcliPath + "><plugin><list><a b>"; err != nil || string(out) != want {
		t.Fatalf("%v: %q, want %q", err, out, want)
	}
}

func TestTerminalIsATerminal(t *testing.T) {
	_, term, _ := realTerminal(t)
	say(t, term, "echo size:$(stty size)\n")
	shown(t, term, "size:24 80")
	if err := term.Resize(132, 43); err != nil {
		t.Fatal(err)
	}
	say(t, term, "echo size:$(stty size)\n")
	shown(t, term, "size:43 132")
	// Ctrl-C reaches what runs in front, which needs the controlling
	// terminal, and the shell goes on.
	say(t, term, "echo wait:$((1+1)); sleep 300\n")
	shown(t, term, "wait:2")
	time.Sleep(200 * time.Millisecond)
	say(t, term, "\x03")
	say(t, term, "echo after:$?\n")
	shown(t, term, "after:130")
	// Backspace takes a whole letter of two bytes.
	say(t, term, "cat | od -c | head -1; echo done:$((40+2))\n")
	time.Sleep(200 * time.Millisecond)
	say(t, term, "aé\x7fb\n\x04")
	if text := shown(t, term, "done:42"); !regexp.MustCompile(`0000000 +a +b +\\n`).MatchString(text) {
		t.Fatalf("after a backspace: %q", text)
	}
	say(t, term, "exit 7\n")
	if _, end := endOf(t, term); end != (termwire.End{Reason: TerminalExited, Status: 7}) {
		t.Fatalf("%+v", end)
	}
}

// Everything printed arrives, in order and whole.
func TestTerminalShowsAllOfALongOutput(t *testing.T) {
	_, term, _ := realTerminal(t)
	say(t, term, "stty -opost; seq 1 400000; exit\n")
	text, end := endOf(t, term)
	if end.Reason != TerminalExited || end.Status != 0 {
		t.Fatalf("%+v", end)
	}
	text = text[strings.Index(text, "\r1\n2\n")+1:]
	for i := 1; i <= 400000; i++ {
		line := strconv.Itoa(i) + "\n"
		if !strings.HasPrefix(text, line) {
			t.Fatalf("line %d is %q", i, text[:min(len(text), 40)])
		}
		text = text[len(line):]
	}
}

// What the shell started ends with it, also what let go of the terminal or
// ignores its end.
func TestTerminalLeavesNothingRunning(t *testing.T) {
	for name, leave := range map[string]func(Terminal){
		"the shell ends":       func(term Terminal) { term.Type([]byte("exit\n")) },
		"the panel goes":       func(term Terminal) { term.Close() },
		"a program is stopped": func(term Terminal) { term.Type([]byte("sleep 303\n")); term.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			s, term, _ := realTerminal(t)
			say(t, term, "trap '' HUP; nohup sleep 301 >/dev/null 2>&1 & (trap '' HUP TERM; sleep 302) & echo shell:$$:\n")
			text := shown(t, term, ":\r\n")
			m := regexp.MustCompile(`shell:(\d+):`).FindStringSubmatch(text)
			for m == nil {
				text += shown(t, term, ":\r\n")
				m = regexp.MustCompile(`shell:(\d+):`).FindStringSubmatch(text)
			}
			id, _ := strconv.Atoi(m[1])
			if n := len(sessionProcesses(id)); n < 3 {
				t.Fatalf("only %d processes run in the shell's session", n)
			}
			leave(term)
			eventually(t, "its end", func() bool { return s.terminals.count() == 0 })
			if left := sessionProcesses(id); len(left) != 0 {
				t.Fatalf("still running: %v", left)
			}
		})
	}
}

// A shell that could not even start in its folder says so, and is not taken
// for one a person ended.
func TestTerminalWithoutItsFolder(t *testing.T) {
	s, f := webStore(t)
	home := t.TempDir()
	f.terminals.real = realShell(t, home)
	if err := os.RemoveAll(filepath.Join(home, "public_html")); err != nil {
		t.Fatal(err)
	}
	term := openFixtureTerminal(t, brokerClient(t, s), liveFixture(t, s).Account.ID)
	if text, end := endOf(t, term); end != (termwire.End{Reason: TerminalNotStarted, Status: 125}) {
		t.Fatalf("%+v; shown %q", end, text)
	}
}

// What is typed is in no file of the website afterwards: bash keeps no
// history, and no program left it anywhere in the home.
func TestTerminalKeepsNothingTyped(t *testing.T) {
	log := captureRecoveryLog(t)
	s, term, home := realTerminal(t)
	const secret = "made-up-secret-7391"
	say(t, term, "echo "+secret+" | wc -c; history -a; echo done:$((40+2))\n")
	shown(t, term, "done:42")
	say(t, term, "exit\n")
	endOf(t, term)
	eventually(t, "its end", func() bool { return s.terminals.count() == 0 })
	files := 0
	err := filepath.WalkDir(home, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		data, err := os.ReadFile(path)
		if strings.Contains(string(data), secret) {
			t.Errorf("%s holds what was typed", path)
		}
		return err
	})
	if err != nil || files != 0 {
		t.Fatalf("%d files in the home, %v", files, err)
	}
	if err := s.db.Sync(); err != nil {
		t.Fatal(err)
	}
	state, err := os.ReadDir(s.opts.StateDir)
	if err != nil || len(state) == 0 {
		t.Fatalf("the broker's state: %d files, %v", len(state), err)
	}
	for _, e := range state {
		if data, err := os.ReadFile(filepath.Join(s.opts.StateDir, e.Name())); err == nil && strings.Contains(string(data), secret) {
			t.Errorf("the broker's %s holds what was typed", e.Name())
		}
	}
	if strings.Contains(log.String(), secret) {
		t.Error("the log holds what was typed")
	}
}

// A paste into a program that reads nothing stops there: none of it runs, also
// not after the program has ended, and Ctrl+C still reaches the program.
func TestTerminalStopsAPasteThatIsNotTaken(t *testing.T) {
	_, term, _ := realTerminal(t)
	say(t, term, "PS1=; stty -echo; echo done:$((40+2))\n")
	shown(t, term, "done:42")
	say(t, term, "echo wait:$((1+1)); sleep 300\n")
	// With the end of its line, which can come on its own: nothing else is
	// shown until the paste is dropped.
	shown(t, term, "wait:2\r\n")
	time.Sleep(200 * time.Millisecond)
	var paste strings.Builder
	for n := 0; paste.Len() < 300<<10; n++ {
		fmt.Fprintf(&paste, "echo ran:%05d some-folder/%05d/cache\n", n, n)
	}
	typed := make(chan error, 1)
	go func() { typed <- term.Type([]byte(paste.String())) }()
	if p, _, err := term.Next(); err != ErrTerminalDropped {
		t.Fatalf("a paste nobody read: %q %v", p, err)
	}
	if err := <-typed; err != nil {
		t.Fatal(err)
	}
	if err := term.Resume(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	say(t, term, "\x03")
	say(t, term, "echo after:$?\n")
	if text := shown(t, term, "after:130"); strings.Contains(text, "ran:") || strings.Contains(text, "folder") {
		t.Fatalf("a part of the paste ran: %q", text[:min(len(text), 400)])
	}
	if d := time.Since(start); d > terminalTyping {
		t.Fatalf("Ctrl+C took %v", d)
	}
}

// Another program of the website may have the terminal open, and is in no
// scope of it. It reads nothing that is typed once the shell has ended, and
// does not keep the terminal open.
func TestTerminalEndsThoughAnotherHasItOpen(t *testing.T) {
	s, f := webStore(t)
	var sh shell
	start := realShell(t, t.TempDir())
	f.terminals.real = func(in TerminalInput) (_ shell, err error) { sh, err = start(in); return sh, err }
	term := openFixtureTerminal(t, brokerClient(t, s), liveFixture(t, s).Account.ID)
	notForever(t, term)
	say(t, term, "echo tty:$(tty):\n")
	name := regexp.MustCompile(`tty:(/dev/pts/\d+):`)
	text := ""
	for !name.MatchString(text) {
		text += shown(t, term, "\n")
	}
	fd, err := unix.Open(name.FindStringSubmatch(text)[1], unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	other := os.NewFile(uintptr(fd), "other")
	defer other.Close()
	say(t, term, "exit 4\n")
	<-sh.Ended()
	ended := time.Now()
	read := make(chan string, 1)
	go func() {
		all, _ := io.ReadAll(other)
		read <- string(all)
	}()
	for range 10 {
		say(t, term, "typed after the end\n")
		time.Sleep(20 * time.Millisecond)
	}
	if text, end := endOf(t, term); end != (termwire.End{Reason: TerminalExited, Status: 4}) {
		t.Fatalf("%+v; shown %q", end, text)
	}
	eventually(t, "its place to be free", func() bool { return s.terminals.count() == 0 })
	if d := time.Since(ended); d < terminalOutput/2 || d > terminalOutput+2*time.Second {
		t.Fatalf("it ended %v after its shell", d)
	}
	if text := <-read; text != "" {
		t.Fatalf("the other program read %q", text)
	}
}

// What is being typed stops when the program ends.
func TestTerminalStopsTypingWithItsProgram(t *testing.T) {
	sh, err := startOnTerminal(exec.Command("/usr/bin/sleep", "0.5"), usualSize, os.Getuid(), func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer sh.Stop()
	raw, err := sh.(*ptyShell).pty.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var fd int
	raw.Control(func(pty uintptr) { fd, err = programSide(pty) })
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd) // open for longer than the program runs
	start := time.Now()
	if _, err := sh.Write([]byte(strings.Repeat("y\n", 1<<19))); err != os.ErrClosed || time.Since(start) > terminalTyping/2 {
		t.Fatalf("after %v: %v", time.Since(start), err)
	}
	if n, err := sh.Write([]byte("x")); n != 0 || err != os.ErrClosed {
		t.Fatalf("%d bytes went in after the end: %v", n, err)
	}
}

// A program that takes nothing holds up neither the broker nor the end.
func TestTerminalDropsWhatNobodyTakes(t *testing.T) {
	home := t.TempDir()
	sh, err := realShell(t, home)(usualSize)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := sh.Read(buf); err != nil {
				return
			}
		}
	}()
	sh.Write([]byte("stty raw -echo; sleep 300\n"))
	time.Sleep(300 * time.Millisecond)
	start := time.Now()
	n, err := sh.Write(make([]byte, 1<<20))
	if !errors.Is(err, os.ErrDeadlineExceeded) || n >= 1<<20 || time.Since(start) > 4*terminalTyping {
		t.Fatalf("%d bytes went in after %v: %v", n, time.Since(start), err)
	}
	if err := sh.Stop(); err != nil {
		t.Fatal(err)
	}
	if sh.Status() != 128+int(syscall.SIGHUP) && sh.Status() != 128+int(syscall.SIGKILL) {
		t.Fatalf("status %d", sh.Status())
	}
	if err := sh.Stop(); err != nil {
		t.Fatalf("a second stop: %v", err)
	}
	if err := sh.Resize(80, 24); err == nil {
		t.Fatal("a terminal that is gone took a size")
	}
	if _, err := startOnTerminal(exec.Command("/nonexistent"), usualSize, os.Getuid(), nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a program there is not: %v", err)
	}
	if _, err := startOnTerminal(exec.CommandContext(context.Background(), "/usr/bin/true"), TerminalInput{}, os.Getuid(), nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no size: %v", err)
	}
}
