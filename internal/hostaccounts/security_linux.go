package hostaccounts

import (
	"bytes"
	"context"
	"errors"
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
//   - `fail2ban-client status`, `get JAIL banip --with-time`,
//     `set JAIL unbanip ADDRESS` and `reload`, for Sifruno's jails;
//   - `firewall-cmd --list-all-zones` while it runs;
//   - `firewall-offline-cmd --list-all-zones`, and `--zone=ZONE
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
	run     func(*exec.Cmd) ([]byte, int)
	program func(string) bool
}

func newLinuxSecurity() *linuxSecurity {
	return &linuxSecurity{zone: time.Local, run: securityRun, program: rootProgram}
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
		out, status = l.run(updateCommand(ctx, firewallCmd, "--list-all-zones"))
		if status != 0 {
			return host, ErrUnavailable
		}
		zones, err := firewallZones(out)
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
		out, status = l.run(updateCommand(ctx, fail2banClient, "get", j.jail, "banip", "--with-time"))
		if status != 0 {
			return host, ErrUnavailable
		}
		blocked, err := f2bBanList(out, j, l.zone)
		if err != nil {
			return host, err
		}
		host.blocked = append(host.blocked, blocked...)
	}
	return host, nil
}

func (l *linuxSecurity) SSHPorts() ([]int, error) {
	return sshConfigReader{read: readRootFile, glob: filepath.Glob}.ports(sshdConfigFile)
}

// readRootFile reads a file only root can change, in folders only root can
// change: sshd_config and the files it includes.
func readRootFile(path string) ([]byte, error) {
	if _, err := trustedFile(path, false); err != nil {
		return nil, err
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
	if files != nil {
		if out, status := l.run(updateCommand(ctx, systemctl, "enable", "--now", "fail2ban.service")); status != 0 {
			return securityFailed("start", out, "systemctl could not start fail2ban.")
		}
	} else if !changedJails && !changedFilter {
		return nil
	}
	out, status := l.run(updateCommand(ctx, systemctl, "show", "--property=ActiveState", "--value", "--", "fail2ban.service"))
	if status != 0 || strings.TrimSpace(string(out)) != "active" {
		if files == nil {
			return nil // not running: it reads the files when it starts
		}
		return securityFailed("start", out, "fail2ban did not start.")
	}
	if !changedJails && !changedFilter && files != nil {
		// Already as asked; a fail2ban that runs without Sifruno's jails
		// (started before the files were there) still reads them again.
		if out, status = l.run(updateCommand(ctx, fail2banClient, "status")); status == 0 {
			if names, err := f2bJailList(out); err == nil && slices.Contains(names, signinJails[0].jail) {
				return nil
			}
		}
	}
	if out, status = l.run(updateCommand(ctx, fail2banClient, "reload")); status != 0 {
		return securityFailed("reload", out, "fail2ban could not read its settings again.")
	}
	return nil
}

func (l *linuxSecurity) Unban(ctx context.Context, jail, address string) error {
	if _, ok := jailOfName(jail); !ok || ctx == nil {
		return ErrInvalid
	}
	if v, ok := parseSingleAddress(address); !ok || v != address {
		return ErrInvalid
	}
	if !l.program(fail2banClient) {
		return ErrUnavailable
	}
	out, status := l.run(updateCommand(ctx, fail2banClient, "set", jail, "unbanip", address))
	if status != 0 {
		return securityFailed("unblock", out, "fail2ban-client could not unblock the address.")
	}
	if n, err := strconv.Atoi(strings.TrimSpace(string(out))); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}

func (l *linuxSecurity) StartFirewall(ctx context.Context, open firewallOpening) error {
	if ctx == nil || len(open.ssh) == 0 || !l.program(systemctl) || !l.program(firewallCmd) || !l.program(firewallOfflineCmd) {
		return ErrUnavailable
	}
	// Every zone in use, in the saved settings: the default zone takes each
	// interface bound to no other, and a zone an interface or a source is
	// bound to takes its own. Opening the default zone only would leave SSH
	// shut on an interface in another zone.
	out, status := l.run(updateCommand(ctx, firewallOfflineCmd, "--list-all-zones"))
	saved, err := firewallZones(out)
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
		l.run(updateCommand(ctx, systemctl, "disable", "--now", "firewalld.service"))
		return securityFailed("start", out, "systemctl could not start firewalld.")
	}
	// Each zone in use now, as firewalld runs it: NetworkManager may have
	// put an interface in a zone the saved settings do not name.
	out, status = l.run(updateCommand(ctx, firewallCmd, "--list-all-zones"))
	running, err := firewallZones(out)
	var shut []string
	for _, z := range running {
		if z.inUse() && !sshAdmitted(open.ssh, z.services, z.ports) {
			shut = append(shut, z.name)
		}
	}
	if status != 0 || err != nil || len(shut) > 0 {
		// Left running, it could lock SSH out: it stops, and the server is
		// as it was.
		l.run(updateCommand(ctx, systemctl, "disable", "--now", "firewalld.service"))
		if len(shut) == 0 {
			return &SecurityFailedError{Step: "verify", Detail: "firewall-cmd could not list the zones after the start, so firewalld was stopped again."}
		}
		return &SecurityFailedError{Step: "verify", Detail: "firewalld started without letting SSH in through zone " + strings.Join(shut, ", ") + ", so it was stopped again."}
	}
	return nil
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
