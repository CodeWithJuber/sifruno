package hostaccounts

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"sifruno/internal/olsweb"
)

// dnfPath is dnf itself: /usr/bin/dnf is a link to it on AlmaLinux 9, and
// the broker runs no program through a link.
const dnfPath = "/usr/bin/dnf-3"

// linuxPHP installs PHP versions with dnf and reads which are installed.
// stateDir is where dnf runs from, and its HOME; serverRoot is
// olsweb.ServerRoot, a field so a test can use a scratch directory.
type linuxPHP struct {
	stateDir   string
	serverRoot string
}

func newLinuxPHP(stateDir string) *linuxPHP {
	return &linuxPHP{stateDir: stateDir, serverRoot: olsweb.ServerRoot}
}

// InstalledPHP lists the versions on the list whose lsphp binary is a
// regular, executable, root-owned file only root can change, in folders
// only root can change: what OpenLiteSpeed would start for a site.
func (p *linuxPHP) InstalledPHP() []string {
	out := []string{}
	for _, v := range olsweb.PHPVersions {
		path := filepath.Join(p.serverRoot, "lsphp"+strings.ReplaceAll(v, ".", ""), "bin", "lsphp")
		if info, e := trustedFile(path, false); e == nil && info.Mode().Perm()&0111 != 0 {
			out = append(out, v)
		}
	}
	return out
}

// dnfArgs is dnf's whole argument list for a version on the list: yes to
// every question (the repositories and their keys are the installer's),
// quiet, and the version's fixed packages. No other argument is possible.
func dnfArgs(version string) ([]string, bool) {
	pkgs, ok := phpPackages(version)
	if !ok {
		return nil, false
	}
	return append([]string{"--assumeyes", "--quiet", "install"}, pkgs...), true
}

// InstallPHP runs dnf for the version's packages, as root, with a fixed
// environment, no shell and bounded output, in its own process group that
// the context's end kills. dnf-3 is checked when it runs, not when the
// broker starts, since a system update replaces it.
func (p *linuxPHP) InstallPHP(ctx context.Context, version string) (string, error) {
	args, ok := dnfArgs(version)
	if !ok || ctx == nil {
		return "", ErrInvalid
	}
	if info, e := trustedFile(dnfPath, false); e != nil || info.Mode().Perm()&0111 == 0 {
		return dnfPath + " is not a root-owned program only root can change.", ErrUnavailable
	}
	cmd := exec.CommandContext(ctx, dnfPath, args...)
	cmd.Dir = p.stateDir
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C", "HOME=" + p.stateDir}
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.WaitDelay = 5 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
	}
	// The last 64 KiB of its output, which never stops dnf (wordpress_linux.go).
	out := &tailBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	if ctx.Err() != nil {
		return string(out.b), errCommandStopped
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return string(out.b), ErrUnavailable
	}
	if err != nil {
		return string(out.b), &commandError{program: "dnf", status: exit.ExitCode()}
	}
	return "", nil
}

var _ phpSystem = (*linuxPHP)(nil)
