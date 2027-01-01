package hostaccounts

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// linuxUpdater starts the updater in its transient unit and reads its
// state. stateDir is updateStateDir, a field so a test can use a scratch
// folder.
type linuxUpdater struct {
	stateDir string
}

func newLinuxUpdater() *linuxUpdater { return &linuxUpdater{stateDir: updateStateDir} }

// updateCommand is a command of the update operation: run as root with no
// shell, a fixed environment, from /, in its own process group that the
// context's end kills.
func updateCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C"}
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.WaitDelay = 5 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
	}
	return cmd
}

// updateStateCommand and updateStartCommand are the operation's two
// commands, exactly: the unit's state, and the updater's start for tag.
func updateStateCommand(ctx context.Context) *exec.Cmd {
	return updateCommand(ctx, systemctl, "show", "--property=ActiveState", "--value", "--", updateUnit)
}

func updateStartCommand(ctx context.Context, tag string) (*exec.Cmd, bool) {
	args, ok := updateRunArgs(tag)
	if !ok {
		return nil, false
	}
	return updateCommand(ctx, systemdRun, args...), true
}

// rootProgram is a regular, executable, root-owned file that only root can
// change, in folders only root can change. Each program is checked when it
// runs, not pinned at start: an update replaces the updater and get.sh, a
// system update systemd's own.
func rootProgram(path string) bool {
	info, e := trustedFile(path, false)
	return e == nil && info.Mode().Perm()&0100 != 0
}

// UpdateRunning asks systemd for the unit's ActiveState. A unit that is
// not loaded is "inactive".
func (u *linuxUpdater) UpdateRunning(ctx context.Context) (bool, error) {
	if ctx == nil || !rootProgram(systemctl) {
		return false, ErrUnavailable
	}
	cmd := updateStateCommand(ctx)
	out := &tailBuffer{}
	cmd.Stdout = out
	if cmd.Run() != nil {
		return false, ErrUnavailable
	}
	running, ok := updateUnitActive(strings.TrimSpace(string(out.b)))
	if !ok {
		return false, ErrUnavailable
	}
	return running, nil
}

// UpdateFiles reads the status file whole and the last updateLogTail bytes
// of the log. Each must be root's, mode 0600, one link, in root's folders.
func (u *linuxUpdater) UpdateFiles() ([]byte, []byte, error) {
	status, err := readUpdateFile(filepath.Join(u.stateDir, "status"), maxUpdateStatusFile, false)
	if err != nil || status == nil {
		return nil, nil, err
	}
	log, err := readUpdateFile(filepath.Join(u.stateDir, "update.log"), updateLogTail, true)
	if err != nil {
		return nil, nil, err
	}
	return status, log, nil
}

// readUpdateFile reads at most limit bytes of path: its start, or its end
// with tail. A file that is not there is nil; one larger than limit
// without tail is ErrUnavailable. The updater replaces its status file with
// a rename, so a file that is another one by the time it is open is read
// again, a few times at most.
func readUpdateFile(path string, limit int64, tail bool) ([]byte, error) {
	for range 3 {
		b, e := readUpdateFileOnce(path, limit, tail)
		if !errors.Is(e, errUpdateFileReplaced) {
			return b, e
		}
	}
	return nil, ErrUnavailable
}

var errUpdateFileReplaced = errors.New("hostaccounts: the file was replaced while it was opened")

func readUpdateFileOnce(path string, limit int64, tail bool) ([]byte, error) {
	if _, e := os.Lstat(path); errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	info, e := trustedFile(path, true)
	if e != nil {
		return nil, ErrUnavailable
	}
	fd, e := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if e != nil {
		return nil, ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	held, e := f.Stat()
	if e != nil || !held.Mode().IsRegular() {
		return nil, ErrUnavailable
	}
	if !os.SameFile(info, held) {
		return nil, errUpdateFileReplaced
	}
	if tail {
		return updateFileEnd(f, held.Size(), limit)
	}
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(b)) > limit {
		return nil, ErrUnavailable
	}
	return b, nil
}

// updateFileEnd reads the last limit bytes of the first size bytes of f.
// size is what f held a moment ago: the updater writes on while this reads,
// and what it adds meanwhile waits for the next read.
func updateFileEnd(f io.ReaderAt, size, limit int64) ([]byte, error) {
	b, e := io.ReadAll(io.NewSectionReader(f, max(0, size-limit), min(size, limit)))
	if e != nil {
		return nil, ErrUnavailable
	}
	return b, nil
}

// StartUpdate checks systemd-run, the updater and its get.sh, then starts
// the updater in its unit. systemd-run returns once the updater runs; its
// output is kept for a failure's detail.
func (u *linuxUpdater) StartUpdate(ctx context.Context, tag string) (string, error) {
	cmd, ok := updateStartCommand(ctx, tag)
	if !ok || ctx == nil {
		return "", ErrInvalid
	}
	for _, p := range []string{systemdRun, updaterPath, updateGetPath} {
		if !rootProgram(p) {
			return p + " is not a root-owned program that only root can change. Run the installer again from the command line (docs/installation.md, Update Sifruno).", ErrUnavailable
		}
	}
	out := &tailBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	if ctx.Err() != nil {
		return "systemd-run did not answer within " + updateStartTimeout.String() + ". " + string(out.b), errCommandStopped
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return string(out.b), ErrUnavailable
	}
	if err != nil {
		return "systemd-run exited with status " + strconv.Itoa(exit.ExitCode()) + ": " + string(out.b), &commandError{program: "systemd-run", status: exit.ExitCode()}
	}
	return "", nil
}

var _ updateSystem = (*linuxUpdater)(nil)
