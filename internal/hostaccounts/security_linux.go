package hostaccounts

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The Linux side of firewall and sign-in blocking (security.go). It runs
// these commands and no other, each by its absolute path with a fixed
// environment (updateCommand), with arguments from the fixed lists or
// addresses parseBlockAddress wrote:
//
//   - `systemctl show` of firewalld, fail2ban, PowerDNS and Stalwart;
//   - `systemctl enable --now fail2ban.service`, and for the firewall
//     `systemctl enable --now firewalld.service`, or `disable --now` when
//     it ran without the SSH port;
//   - `fail2ban-client status`, `get JAIL banip --with-time` (read line by
//     line, so any number of blocked addresses reads),
//     `set JAIL unbanip ADDRESS...` (up to maxUnbanBatch) and `reload`, for
//     Sifruno's jails;
//   - `firewall-cmd --get-default-zone` and `--list-all-zones` while it
//     runs;
//   - `firewall-offline-cmd --get-default-zone` and `--list-all-zones`, and `--zone=ZONE
//     --add-service` and `--add-port` for each zone in use, before it
//     starts;
//   - `dnf-3 --assumeyes --quiet install fail2ban-server fail2ban-firewalld`,
//     and when firewalld was not there before, `systemctl show` of its
//     LoadState and ActiveState and `systemctl disable firewalld.service`
//     right after, which neither starts nor stops it.
//
// It writes signinJailFile and panelFilterFile, and no other file.

const (
	firewallCmd        = "/usr/bin/firewall-cmd"
	firewallOfflineCmd = "/usr/bin/firewall-offline-cmd"
	fail2banClient     = "/usr/bin/fail2ban-client"
	sshdConfigFile     = "/etc/ssh/sshd_config"
	sshdProgram        = "/usr/sbin/sshd"
	maxSecurityOutput  = 1 << 20
)

// securityPackages are what the install asks dnf for. fail2ban-firewalld
// brings firewalld; the fail2ban package itself is not asked for, since it
// also brings fail2ban-sendmail and with it a second mail server beside
// Stalwart.
var securityPackages = []string{"fail2ban-server", "fail2ban-firewalld"}

// securityUnits are the units read, in this order.
var securityUnits = []hostService{
	{id: "firewall", unit: "firewalld.service"},
	{id: "fail2ban", unit: "fail2ban.service"},
	{id: "dns", unit: "pdns.service"},
	{id: "email", unit: "stalwart.service"},
}

type linuxSecurity struct {
	zone *time.Location
	// run runs one command built by updateCommand (securityRun); program
	// says whether a program is root's (rootProgram). Tests replace both.
	run func(*exec.Cmd) ([]byte, int)
	// lines runs a command whose answer can be long (the addresses a
	// jail blocks), handing each line of its output to each.
	lines   func(cmd *exec.Cmd, each func(string)) int
	program func(string) bool
	// proc is where the running sshd is looked for: /proc, or a test's.
	proc string
	// How long fail2ban may take to its first answer after a start, and from
	// then until it has Sifruno's jails; pause is between two questions.
	answerWait, jailWait, pause time.Duration
}

func newLinuxSecurity() *linuxSecurity {
	return &linuxSecurity{zone: time.Local, run: securityRun, lines: securityLines, program: rootProgram, proc: "/proc",
		answerWait: 45 * time.Second, jailWait: 5 * time.Second, pause: 300 * time.Millisecond}
}

// securityRun runs one command and answers what it printed, at most
// maxSecurityOutput, and its exit status (-1: it did not run to its end).
func securityRun(cmd *exec.Cmd) ([]byte, int) {
	out := &serviceOutput{limit: maxSecurityOutput}
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return out.Bytes(), 0
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		return out.Bytes(), exit.ExitCode()
	}
	return out.Bytes(), -1
}

// securityLines runs cmd and hands each line of its output to each, with
// no limit on how many lines there are and none of them held; its errors
// are dropped. A line over 4 KiB fails the run (-1), as does a failure to
// start or an answer that is not whole.
func securityLines(cmd *exec.Cmd, each func(string)) int {
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return -1
	}
	scan := bufio.NewScanner(stdout)
	scan.Buffer(make([]byte, 4096), 4096)
	for scan.Scan() {
		each(scan.Text())
	}
	broken := scan.Err() != nil
	if broken {
		_, _ = io.Copy(io.Discard, stdout) // so it can end
	}
	err = cmd.Wait()
	var exit *exec.ExitError
	switch {
	case broken:
		return -1
	case err == nil:
		return 0
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		return exit.ExitCode()
	}
	return -1
}

// runningZones reads every zone as the running firewalld has it. firewalld
// 1.3 (AlmaLinux 9.9) writes "public (active)" for its default zone, without
// "default", so the zone is asked for by name.
func (l *linuxSecurity) runningZones(ctx context.Context) ([]firewallZone, error) {
	name, status := l.run(updateCommand(ctx, firewallCmd, "--get-default-zone"))
	defaultZone := strings.TrimSpace(string(name))
	if status != 0 || defaultZone == "" {
		return nil, ErrUnavailable
	}
	out, status := l.run(updateCommand(ctx, firewallCmd, "--list-all-zones"))
	if status != 0 {
		return nil, ErrUnavailable
	}
	return firewallZones(out, defaultZone)
}

func (l *linuxSecurity) Read(ctx context.Context) (securityHost, error) {
	var host securityHost
	if ctx == nil || !l.program(systemctl) {
		return host, ErrUnavailable
	}
	out, status := l.run(serviceStatesCommand(ctx, securityUnits))
	if status != 0 {
		return host, ErrUnavailable
	}
	states, err := readUnitStates(out, len(securityUnits))
	if err != nil {
		return host, err
	}
	host.firewallInstalled = states[0].state != "" && l.program(firewallCmd) && l.program(firewallOfflineCmd)
	host.firewallRunning = host.firewallInstalled && states[0].state == "running"
	host.fail2banInstalled = states[1].state != "" && l.program(fail2banClient)
	host.fail2banRunning = host.fail2banInstalled && states[1].state == "running"
	host.dns, host.email = states[2].present, states[3].present
	if host.firewallRunning {
		zones, err := l.runningZones(ctx)
		if err != nil {
			return host, err
		}
		for _, z := range zones {
			if z.isDefault {
				host.zone, host.services, host.ports = z.name, z.services, z.ports
			}
		}
		host.zones = zonesInUse(zones)
	}
	if !host.fail2banRunning {
		return host, nil
	}
	// fail2ban may run with its socket not there yet: then it blocks
	// nothing yet either.
	out, status = l.run(updateCommand(ctx, fail2banClient, "status"))
	if status != 0 {
		return host, nil
	}
	jails, err := f2bJailList(out)
	if err != nil {
		return host, err
	}
	for _, name := range jails {
		j, ok := jailOfName(name)
		if !ok {
			continue
		}
		host.jails = append(host.jails, j.jail)
		shown := 0
		err := l.jailBlocked(ctx, j, func(a BlockedAddress) {
			if host.blockedTotal++; shown < maxBlockedShown {
				host.blocked = append(host.blocked, a)
				shown++
			}
		})
		if err != nil {
			return host, err
		}
	}
	return host, nil
}

func (l *linuxSecurity) EachBlocked(ctx context.Context, each func(BlockedAddress)) error {
	if ctx == nil || each == nil || !l.program(fail2banClient) {
		return ErrUnavailable
	}
	out, status := l.run(updateCommand(ctx, fail2banClient, "status"))
	if status != 0 {
		return ErrUnavailable
	}
	jails, err := f2bJailList(out)
	if err != nil {
		return err
	}
	for _, name := range jails {
		if j, ok := jailOfName(name); ok {
			if err := l.jailBlocked(ctx, j, each); err != nil {
				return err
			}
		}
	}
	return nil
}

// jailBlocked reads what one jail blocks, line by line (f2bBanLine): a
// line that does not read fails the whole read.
func (l *linuxSecurity) jailBlocked(ctx context.Context, j signinJail, each func(BlockedAddress)) error {
	var bad bool
	status := l.lines(updateCommand(ctx, fail2banClient, "get", j.jail, "banip", "--with-time"), func(line string) {
		if bad {
			return
		}
		a, ok, err := f2bBanLine(line, j, l.zone)
		if err != nil {
			bad = true
		} else if ok {
			each(a)
		}
	})
	if status != 0 || bad {
		return ErrUnavailable
	}
	return nil
}

// SSHPorts is every port sshd_config names (sshConfigReader), and every
// port the running sshd listens on (sshdListening), such as one a -p in
// /etc/sysconfig/sshd or a unit drop-in added. Either read failing refuses
// the whole read, so a port is never guessed.
func (l *linuxSecurity) SSHPorts() ([]int, error) {
	ports, err := sshConfigReader{read: readRootFile, glob: filepath.Glob}.ports(sshdConfigFile)
	if err != nil {
		return nil, err
	}
	live, err := sshdListening(l.proc)
	if err != nil {
		return nil, err
	}
	for _, p := range live {
		if !slices.Contains(ports, p) {
			ports = append(ports, p)
		}
	}
	return ports, nil
}

// sshdListening reads the TCP ports the running sshd listens on: each
// listening socket in proc/net/tcp and tcp6 that is an open file of a
// process running sshdProgram as root (its comm, its exe link and its real
// and effective user in status). A process named sshd that is not root's,
// or runs another program, is not asked: a website's own program must not
// get a port opened. No sshd running, or one socket activation started
// (the socket is systemd's then), gives none. A socket table or a running
// sshd's open files that cannot be read fail the read; a process that
// ends meanwhile is skipped.
func sshdListening(proc string) ([]int, error) {
	entries, err := os.ReadDir(proc)
	if err != nil {
		return nil, ErrUnavailable
	}
	inodes := map[string]bool{}
	for _, e := range entries {
		pid := e.Name()
		if strings.Trim(pid, "0123456789") != "" {
			continue
		}
		dir := filepath.Join(proc, pid)
		comm, err := os.ReadFile(filepath.Join(dir, "comm"))
		if err != nil || strings.TrimSpace(string(comm)) != "sshd" {
			continue
		}
		exe, err := os.Readlink(filepath.Join(dir, "exe"))
		if err != nil || strings.TrimSuffix(exe, " (deleted)") != sshdProgram || !rootProcess(dir) {
			continue
		}
		fds, err := os.ReadDir(filepath.Join(dir, "fd"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, ErrUnavailable
		}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(dir, "fd", fd.Name()))
			if inode, ok := strings.CutPrefix(target, "socket:["); err == nil && ok && strings.HasSuffix(inode, "]") {
				inodes[strings.TrimSuffix(inode, "]")] = true
			}
		}
	}
	ports := []int{}
	for _, name := range []string{"tcp", "tcp6"} {
		f, err := os.Open(filepath.Join(proc, "net", name))
		if name == "tcp6" && errors.Is(err, os.ErrNotExist) {
			continue // IPv6 is off in this kernel
		} else if err != nil {
			return nil, ErrUnavailable
		}
		scan := bufio.NewScanner(f)
		scan.Buffer(make([]byte, 4096), 4096)
		header := true
		for scan.Scan() {
			fields := strings.Fields(scan.Text())
			if header {
				header = false
				continue
			}
			if len(fields) < 10 {
				f.Close()
				return nil, ErrUnavailable
			}
			// "0A" is LISTEN; the local address is "HEX:PORT".
			if fields[3] != "0A" || !inodes[fields[9]] {
				continue
			}
			_, hex, _ := strings.Cut(fields[1], ":")
			p, err := strconv.ParseUint(hex, 16, 16)
			if err != nil || p == 0 {
				f.Close()
				return nil, ErrUnavailable
			}
			if !slices.Contains(ports, int(p)) {
				ports = append(ports, int(p))
			}
		}
		err = scan.Err()
		f.Close()
		if err != nil {
			return nil, ErrUnavailable
		}
	}
	slices.Sort(ports)
	return ports, nil
}

// rootProcess says whether the process's real and effective user are root.
func rootProcess(dir string) bool {
	status, err := os.ReadFile(filepath.Join(dir, "status"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(status), "\n") {
		if rest, ok := strings.CutPrefix(line, "Uid:"); ok {
			ids := strings.Fields(rest)
			return len(ids) >= 2 && ids[0] == "0" && ids[1] == "0"
		}
	}
	return false
}

// onlyRootChanges says whether info is a regular file whose content only
// root can change. It may have other names (hard links): they are the same
// file, with the same owner and mode, so none lets anyone else change it.
// AlmaLinux 9.9 ships the file sshd_config.d/50-redhat.conf includes with two
// names, and refusing that, as trustedFile does, left the SSH ports unknown:
// sign-in blocking never started, and the firewall could not be turned on.
func onlyRootChanges(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && st.Uid == 0 && info.Mode().Perm()&0022 == 0
}

// readRootFile reads a file only root can change (onlyRootChanges), in
// folders only root can change (authority), following a symlink when the link is root's and in
// such a folder too, at most 8 in a row. EL9's sshd_config.d/50-redhat.conf
// includes /etc/crypto-policies/back-ends/opensshserver.config, a symlink
// to /usr/share/crypto-policies/DEFAULT/opensshserver.txt: refusing every
// symlink made the SSH ports unreadable on a stock server.
func readRootFile(path string) ([]byte, error) {
	return rootFiles{
		folderOK: authority,
		fileOK: func(p string) error {
			if authority(filepath.Dir(p)) != nil {
				return ErrUnavailable
			}
			info, err := os.Lstat(p)
			if err != nil || !onlyRootChanges(info) {
				return ErrUnavailable
			}
			return nil
		},
		rootOwned: func(info os.FileInfo) bool {
			st, ok := info.Sys().(*syscall.Stat_t)
			return ok && st.Uid == 0
		},
	}.read(path)
}

// rootFiles holds readRootFile's checks, which a test replaces: a test's
// temporary folder is not root's alone.
type rootFiles struct {
	folderOK  func(dir string) error
	fileOK    func(path string) error
	rootOwned func(os.FileInfo) bool
}

func (r rootFiles) read(path string) ([]byte, error) {
	for hop := 0; ; hop++ {
		if !filepath.IsAbs(path) {
			return nil, ErrUnavailable
		}
		path = filepath.Clean(path)
		info, err := os.Lstat(path)
		if err != nil {
			return nil, ErrUnavailable
		}
		if info.Mode()&os.ModeSymlink == 0 {
			break
		}
		if hop == 8 || r.folderOK(filepath.Dir(path)) != nil || !r.rootOwned(info) {
			return nil, ErrUnavailable
		}
		target, err := os.Readlink(path)
		if err != nil {
			return nil, ErrUnavailable
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = target
	}
	if r.fileOK(path) != nil {
		return nil, ErrUnavailable
	}
	return os.ReadFile(path)
}

func (l *linuxSecurity) Install(ctx context.Context) (string, error) {
	if ctx == nil {
		return "", ErrInvalid
	}
	if info, e := trustedFile(dnfPath, false); e != nil || info.Mode().Perm()&0111 == 0 {
		return dnfPath + " is not a root-owned program only root can change.", ErrUnavailable
	}
	cmd := exec.CommandContext(ctx, dnfPath, append([]string{"--assumeyes", "--quiet", "install"}, securityPackages...)...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C", "HOME=/root"}
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.WaitDelay = 5 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
	}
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

func (l *linuxSecurity) FirewallPresent(ctx context.Context) (bool, error) {
	if ctx == nil || !l.program(systemctl) {
		return false, ErrUnavailable
	}
	load, _, err := l.firewalldUnit(ctx)
	return load != "not-found", err
}

// firewalldUnit reads firewalld.service's LoadState and ActiveState.
func (l *linuxSecurity) firewalldUnit(ctx context.Context) (load, active string, err error) {
	out, status := l.run(updateCommand(ctx, systemctl, "show", "--property=LoadState", "--property=ActiveState", "--", "firewalld.service"))
	if status != 0 {
		return "", "", ErrUnavailable
	}
	for _, line := range strings.Split(string(out), "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "LoadState":
			load = value
		case "ActiveState":
			active = value
		}
	}
	if load == "" || active == "" {
		return "", "", ErrUnavailable
	}
	return load, active, nil
}

func (l *linuxSecurity) KeepFirewallOffAtBoot(ctx context.Context) error {
	if ctx == nil || !l.program(systemctl) {
		return ErrUnavailable
	}
	load, active, err := l.firewalldUnit(ctx)
	switch {
	case err != nil:
		return &SecurityFailedError{Step: "boot", Detail: "systemctl could not say whether firewalld is installed."}
	case load == "not-found", active == "active", active == "activating", active == "reloading":
		// Not installed after all, or it runs: the admin's to keep.
		return nil
	}
	if out, status := l.run(updateCommand(ctx, systemctl, "disable", "firewalld.service")); status != 0 {
		return securityFailed("boot", out, "systemctl could not disable firewalld.")
	}
	return nil
}

// securityFile writes one of the two files when what it holds differs,
// atomically, mode 0644, or removes it with data nil. It answers whether it
// changed anything.
func securityFile(path string, data []byte) (bool, error) {
	if path != signinJailFile && path != panelFilterFile {
		return false, ErrInvalid
	}
	dir := filepath.Dir(path)
	if authority(dir) != nil {
		return false, ErrUnavailable
	}
	now, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if data == nil {
			return false, nil
		}
	case err != nil:
		return false, ErrUnavailable
	case data != nil && bytes.Equal(now, data):
		return false, nil
	}
	if data == nil {
		return true, os.Remove(path)
	}
	temp, err := os.CreateTemp(dir, ".sifruno-*")
	if err != nil {
		return false, ErrUnavailable
	}
	name := temp.Name()
	defer os.Remove(name)
	if _, err = temp.Write(data); err == nil {
		err = temp.Chmod(0644)
	}
	if err == nil {
		err = temp.Sync()
	}
	if e := temp.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		return false, ErrUnavailable
	}
	return true, nil
}

func securityFailed(step string, out []byte, fallback string) error {
	detail := installDetail(out)
	if detail == "" {
		detail = fallback
	}
	return &SecurityFailedError{Step: step, Detail: detail}
}

func (l *linuxSecurity) Apply(ctx context.Context, files *signinFiles) error {
	if ctx == nil || !l.program(systemctl) || !l.program(fail2banClient) {
		return ErrUnavailable
	}
	var jails, filter []byte
	if files != nil {
		jails, filter = files.jails, files.filter
	}
	// The filter first: the jail file names it.
	changedFilter, err := securityFile(panelFilterFile, filter)
	if err != nil {
		return &SecurityFailedError{Step: "write", Detail: "The file " + panelFilterFile + " could not be written."}
	}
	changedJails, err := securityFile(signinJailFile, jails)
	if err != nil {
		return &SecurityFailedError{Step: "write", Detail: "The file " + signinJailFile + " could not be written."}
	}
	return l.readSignins(ctx, files != nil, changedFilter || changedJails)
}

// fail2banActive is what systemd says of fail2ban, and whether it is active.
func (l *linuxSecurity) fail2banActive(ctx context.Context) ([]byte, bool) {
	out, status := l.run(updateCommand(ctx, systemctl, "show", "--property=ActiveState", "--value", "--", "fail2ban.service"))
	return out, status == 0 && strings.TrimSpace(string(out)) == "active"
}

// readSignins makes fail2ban work by the files as they are now: on, it runs
// and has Sifruno's jails; off, one that runs reads that they are gone.
//
// systemd calls fail2ban active from the moment it is started (its unit is
// Type=simple), seconds before it takes a command, and one sent in between
// fails. So each way waits for its first answer. A fail2ban that starts
// reads the files by itself and is not asked to read them again.
func (l *linuxSecurity) readSignins(ctx context.Context, on, changed bool) error {
	if !on && !changed {
		return nil
	}
	_, ran := l.fail2banActive(ctx)
	if on {
		if out, status := l.run(updateCommand(ctx, systemctl, "enable", "--now", "fail2ban.service")); status != 0 {
			return securityFailed("start", out, "systemctl could not start fail2ban.")
		}
	}
	if out, active := l.fail2banActive(ctx); !active {
		if !on {
			return nil // not running: it reads the files when it starts
		}
		return securityFailed("start", out, "fail2ban did not start.")
	}
	// Else it has read the files, or will, as it starts; one that ran before
	// the files were there has not, and reads them again below.
	again := !on || ran && changed
	var answered time.Time
	for start := time.Now(); ; {
		out, status := l.run(updateCommand(ctx, fail2banClient, "status"))
		if status == 0 {
			if again {
				break
			}
			if names, err := f2bJailList(out); err == nil && slices.Contains(names, signinJails[0].jail) {
				return nil
			}
			if answered.IsZero() {
				answered = time.Now()
			}
			if time.Since(answered) >= l.jailWait {
				break
			}
		} else if time.Since(start) >= l.answerWait {
			if on {
				return securityFailed("start", out, "fail2ban was started but did not answer.")
			}
			break
		}
		select {
		case <-ctx.Done():
			return securityFailed("start", out, "fail2ban was started but did not answer in time.")
		case <-time.After(l.pause):
		}
	}
	if out, status := l.run(updateCommand(ctx, fail2banClient, "reload")); status != 0 {
		return securityFailed("reload", out, "fail2ban could not read its settings again.")
	}
	return nil
}

// Unban asks fail2ban-client to unblock the addresses; it answers how
// many of them the jail blocked, which is not checked further.
func (l *linuxSecurity) Unban(ctx context.Context, jail string, addresses []string) (int, error) {
	if _, ok := jailOfName(jail); !ok || ctx == nil || len(addresses) == 0 || len(addresses) > maxUnbanBatch {
		return 0, ErrInvalid
	}
	for _, a := range addresses {
		if v, ok := parseSingleAddress(a); !ok || v != a {
			return 0, ErrInvalid
		}
	}
	if !l.program(fail2banClient) {
		return 0, ErrUnavailable
	}
	out, status := l.run(updateCommand(ctx, fail2banClient, append([]string{"set", jail, "unbanip"}, addresses...)...))
	if status != 0 {
		return 0, securityFailed("unblock", out, "fail2ban-client could not unblock the address.")
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || n < 0 {
		return 0, ErrUnavailable
	}
	return n, nil
}

func (l *linuxSecurity) StartFirewall(ctx context.Context, open firewallOpening) error {
	if ctx == nil || len(open.ssh) == 0 || !l.program(systemctl) || !l.program(firewallCmd) || !l.program(firewallOfflineCmd) {
		return ErrUnavailable
	}
	// Every zone in use, in the saved settings: the default zone takes each
	// interface bound to no other, and a zone an interface or a source is
	// bound to takes its own. Opening the default zone only would leave SSH
	// shut on an interface in another zone.
	// firewalld 1.3's offline client does not mark the default zone in its
	// list, so it is asked for by name.
	out, status := l.run(updateCommand(ctx, firewallOfflineCmd, "--get-default-zone"))
	if status != 0 {
		return securityFailed("open", out, "firewall-offline-cmd could not name firewalld's default zone.")
	}
	defaultZone := strings.TrimSpace(string(out))
	out, status = l.run(updateCommand(ctx, firewallOfflineCmd, "--list-all-zones"))
	saved, err := firewallZones(out, defaultZone)
	if status != 0 || err != nil {
		return securityFailed("open", out, "firewall-offline-cmd could not list firewalld's zones.")
	}
	for _, z := range saved {
		if !z.inUse() {
			continue
		}
		add := func(flag, value string, pattern func(string) bool) error {
			if !pattern(value) {
				return ErrInvalid
			}
			if out, status := l.run(updateCommand(ctx, firewallOfflineCmd, "--zone="+z.name, flag+value)); status != 0 {
				return securityFailed("open", out, "firewall-offline-cmd could not open "+value+" in zone "+z.name+".")
			}
			return nil
		}
		for _, s := range open.services {
			if err := add("--add-service=", s, firewallWord.MatchString); err != nil {
				return err
			}
		}
		for _, p := range open.ports {
			if err := add("--add-port=", p, firewallPort.MatchString); err != nil {
				return err
			}
		}
	}
	if out, status = l.run(updateCommand(ctx, systemctl, "enable", "--now", "firewalld.service")); status != 0 {
		if !l.stopAgain(ctx) {
			return &SecurityFailedError{Step: "rollback", Detail: "systemctl could not start firewalld properly, and could not stop it again either. " + stillRunning}
		}
		return securityFailed("firewall", out, "systemctl could not start firewalld.")
	}
	// Each zone in use now, as firewalld runs it: NetworkManager may have
	// put an interface in a zone the saved settings do not name.
	running, err := l.runningZones(ctx)
	var shut []string
	for _, z := range running {
		if z.inUse() && !sshAdmitted(open.ssh, z.services, z.ports) {
			shut = append(shut, z.name)
		}
	}
	if err != nil || len(shut) > 0 {
		// Left running, it could lock SSH out: it stops, and the server is
		// as it was, unless it will not stop.
		what := "firewall-cmd could not list the zones after the start"
		if len(shut) > 0 {
			what = "firewalld started without letting SSH in through zone " + strings.Join(shut, ", ")
		}
		if !l.stopAgain(ctx) {
			return &SecurityFailedError{Step: "rollback", Detail: what + ", and systemctl could not stop it again. " + stillRunning}
		}
		return &SecurityFailedError{Step: "verify", Detail: what + ", so it was stopped again."}
	}
	return nil
}

// stillRunning ends the detail of a firewalld that would not stop again.
const stillRunning = "firewalld may still be running and shutting SSH out: keep an open SSH session, and run systemctl disable --now firewalld.service on the server."

// stopAgain stops firewalld and keeps it from starting at boot, after a
// start that must not stay, on a short context of its own (the change's
// may be spent), and says whether it is stopped: systemctl succeeded and
// firewalld.service reads inactive or failed.
func (l *linuxSecurity) stopAgain(ctx context.Context) bool {
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), securityRollbackTimeout)
	defer cancel()
	if _, status := l.run(updateCommand(work, systemctl, "disable", "--now", "firewalld.service")); status != 0 {
		return false
	}
	_, active, err := l.firewalldUnit(work)
	return err == nil && (active == "inactive" || active == "failed")
}

// sshAdmitted says whether every SSH port is let in: as a port, or port 22
// as the ssh service.
func sshAdmitted(sshPorts []int, services, ports []string) bool {
	for _, p := range sshPorts {
		if !slices.Contains(ports, strconv.Itoa(p)+"/tcp") && !(p == 22 && slices.Contains(services, "ssh")) {
			return false
		}
	}
	return true
}

var _ securitySystem = (*linuxSecurity)(nil)
