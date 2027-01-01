package hostaccounts

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeCommands answers the Linux side's commands as a server would, and
// logs each one as "program arg ...". answer takes that line.
type fakeCommands struct {
	mu     sync.Mutex
	calls  []string
	answer func(line string) (string, int)
}

func (f *fakeCommands) run(cmd *exec.Cmd) ([]byte, int) {
	line := filepath.Base(cmd.Path) + " " + strings.Join(cmd.Args[1:], " ")
	f.mu.Lock()
	f.calls = append(f.calls, line)
	f.mu.Unlock()
	out, status := f.answer(line)
	return []byte(out), status
}

func (f *fakeCommands) security() *linuxSecurity {
	return &linuxSecurity{run: f.run, program: func(string) bool { return true }}
}

func (f *fakeCommands) called(prefix string) []string {
	var out []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			out = append(out, c)
		}
	}
	return out
}

func TestTurningFirewalldOnOpensAndChecksEveryZoneInUse(t *testing.T) {
	saved := string(securitySample(t, "firewall-offline-list-all-zones-alma9.txt"))
	// Once it runs: public and internal let 2222 in.
	admits := strings.ReplaceAll(strings.ReplaceAll(string(securitySample(t, "firewall-list-all-zones-alma9.txt")),
		"  ports: 8443/tcp", "  ports: 8443/tcp 2222/tcp"), "samba-client ssh\n  ports: ", "samba-client ssh\n  ports: 2222/tcp")
	running := admits
	f := &fakeCommands{answer: func(line string) (string, int) {
		switch line {
		case "firewall-offline-cmd --list-all-zones":
			return saved, 0
		case "firewall-cmd --list-all-zones":
			return running, 0
		}
		return "", 0
	}}
	open := firewallOpening{services: []string{"http"}, ports: []string{"2222/tcp"}, ssh: []int{2222}}
	if err := f.security().StartFirewall(context.Background(), open); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"firewall-offline-cmd --zone=internal --add-service=http", "firewall-offline-cmd --zone=internal --add-port=2222/tcp",
		"firewall-offline-cmd --zone=public --add-service=http", "firewall-offline-cmd --zone=public --add-port=2222/tcp",
	}
	if got := f.called("firewall-offline-cmd --zone="); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("opened:\n%s", strings.Join(got, "\n"))
	}
	if got := f.called("systemctl"); len(got) != 1 || got[0] != "systemctl enable --now firewalld.service" {
		t.Fatalf("%v", got)
	}

	// NetworkManager put an interface in zone work, which the saved
	// settings did not name: firewalld is stopped again, and the error
	// names the zone.
	running = admits + "work (active)\n  interfaces: eth1\n  sources: \n  services: cockpit dhcpv6-client\n  ports: \n"
	f.calls = nil
	err := f.security().StartFirewall(context.Background(), open)
	var failed *SecurityFailedError
	if !errors.As(err, &failed) || failed.Step != "verify" || !strings.Contains(failed.Detail, "zone work") || strings.Contains(failed.Detail, "public") {
		t.Fatalf("%v", err)
	}
	if got := f.called("systemctl"); len(got) != 2 || got[1] != "systemctl disable --now firewalld.service" {
		t.Fatalf("not stopped again: %v", got)
	}

	// The saved zones cannot be read: nothing is opened or started.
	saved = "FirewallD is not running\n"
	f.calls = nil
	if err = f.security().StartFirewall(context.Background(), open); !errors.As(err, &failed) || failed.Step != "open" || len(f.called("systemctl")) != 0 {
		t.Fatalf("%v %v", err, f.calls)
	}
}

func TestReadShowsEveryZoneInUse(t *testing.T) {
	zones := string(securitySample(t, "firewall-list-all-zones-alma9.txt"))
	f := &fakeCommands{answer: func(line string) (string, int) {
		switch {
		case strings.HasPrefix(line, "systemctl show"):
			return "Id=firewalld.service\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\nActiveEnterTimestamp=@1700000000\nMainPID=10\n\n" +
				"Id=fail2ban.service\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nUnitFileState=\nActiveEnterTimestamp=\nMainPID=0\n\n" +
				"Id=pdns.service\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nUnitFileState=\nActiveEnterTimestamp=\nMainPID=0\n\n" +
				"Id=stalwart.service\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nUnitFileState=\nActiveEnterTimestamp=\nMainPID=0\n", 0
		case line == "firewall-cmd --list-all-zones":
			return zones, 0
		}
		return "", 1
	}}
	host, err := f.security().Read(context.Background())
	if err != nil || !host.firewallRunning || host.zone != "public" || len(host.zones) != 2 || host.zones[1].Name != "internal" {
		t.Fatalf("%+v %v", host, err)
	}
}

func TestKeepingFirewalldOffAtBootNeitherStartsNorStopsIt(t *testing.T) {
	state := "LoadState=loaded\nActiveState=inactive\n"
	status := 0
	f := &fakeCommands{answer: func(line string) (string, int) {
		switch line {
		case "systemctl show --property=LoadState --property=ActiveState -- firewalld.service":
			return state, 0
		case "systemctl disable firewalld.service":
			return "Removed \"/etc/systemd/system/multi-user.target.wants/firewalld.service\".", status
		}
		return "", 1
	}}
	l := f.security()
	if present, err := l.FirewallPresent(context.Background()); !present || err != nil {
		t.Fatalf("%v %v", present, err)
	}
	if err := l.KeepFirewallOffAtBoot(context.Background()); err != nil || len(f.called("systemctl disable")) != 1 {
		t.Fatalf("%v %v", err, f.calls)
	}
	for _, c := range f.calls {
		if strings.Contains(c, "--now") || strings.Contains(c, " start") || strings.Contains(c, " stop") {
			t.Fatalf("it started or stopped firewalld: %s", c)
		}
	}
	// It runs (the admin turned it on) or is not there: nothing is done.
	for _, st := range []string{"LoadState=loaded\nActiveState=active\n", "LoadState=not-found\nActiveState=inactive\n"} {
		state, f.calls = st, nil
		if err := l.KeepFirewallOffAtBoot(context.Background()); err != nil || len(f.called("systemctl disable")) != 0 {
			t.Fatalf("%q: %v %v", st, err, f.calls)
		}
	}
	if present, err := l.FirewallPresent(context.Background()); present || err != nil {
		t.Fatalf("not-found: %v %v", present, err)
	}
	state, status = "LoadState=loaded\nActiveState=inactive\n", 1
	var failed *SecurityFailedError
	if err := l.KeepFirewallOffAtBoot(context.Background()); !errors.As(err, &failed) || failed.Step != "boot" {
		t.Fatalf("%v", err)
	}
	state = "garbage"
	if _, err := l.FirewallPresent(context.Background()); err == nil {
		t.Fatal("an unreadable answer was read")
	}
}

// fakeProc is a /proc with the processes and sockets the test names.
func fakeProc(t *testing.T, procs map[string][3]string, tcp, tcp6 string) string {
	t.Helper()
	proc := t.TempDir()
	for pid, p := range procs { // comm, exe, uid; fd 3 is socket:[<pid>0]
		dir := filepath.Join(proc, pid)
		must(t, os.MkdirAll(filepath.Join(dir, "fd"), 0755))
		must(t, os.WriteFile(filepath.Join(dir, "comm"), []byte(p[0]+"\n"), 0644))
		must(t, os.Symlink(p[1], filepath.Join(dir, "exe")))
		must(t, os.WriteFile(filepath.Join(dir, "status"), []byte("Name:\t"+p[0]+"\nUid:\t"+p[2]+"\t"+p[2]+"\t"+p[2]+"\t"+p[2]+"\n"), 0644))
		must(t, os.Symlink("socket:["+pid+"0]", filepath.Join(dir, "fd", "3")))
		must(t, os.Symlink("/dev/null", filepath.Join(dir, "fd", "0")))
	}
	must(t, os.MkdirAll(filepath.Join(proc, "net"), 0755))
	head := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	must(t, os.WriteFile(filepath.Join(proc, "net", "tcp"), []byte(head+tcp), 0644))
	if tcp6 != "" {
		must(t, os.WriteFile(filepath.Join(proc, "net", "tcp6"), []byte(head+tcp6), 0644))
	}
	return proc
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestSSHPortsComeFromTheRunningSshdToo(t *testing.T) {
	procs := map[string][3]string{
		"812":  {"sshd", "/usr/sbin/sshd", "0"},           // the server: 2222 (from -p), 22 on IPv6
		"900":  {"sshd", "/home/site1/bin/sshd", "0"},     // another program named sshd
		"901":  {"sshd", "/usr/sbin/sshd", "1001"},        // sshd, but not root's
		"1000": {"bash", "/usr/bin/bash", "0"},            // listens, but is not sshd
		"1200": {"sshd", "/usr/sbin/sshd (deleted)", "0"}, // after an update, before the restart
	}
	row := func(port, state, inode string) string {
		return "   0: 00000000:" + port + " 00000000:0000 " + state + " 00000000:00000000 00:00000000 00000000     0        0 " + inode + " 1 0000000000000000 100 0 0 10 0\n"
	}
	tcp := row("08AE", "0A", "8120") + row("1F90", "0A", "9000") + row("0FA1", "0A", "9010") + row("0050", "0A", "10000") + row("0016", "01", "8120") + row("0BB8", "0A", "12000")
	tcp6 := "   0: 00000000000000000000000000000000:0016 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 8120 1 0000000000000000 100 0 0 10 0\n"
	got, err := sshdListening(fakeProc(t, procs, tcp, tcp6))
	if err != nil || !slices.Equal(got, []int{22, 2222, 3000}) {
		t.Fatalf("%v %v", got, err)
	}
	// No sshd runs: none, and no error.
	if got, err = sshdListening(fakeProc(t, map[string][3]string{"1000": {"bash", "/usr/bin/bash", "0"}}, tcp, "")); err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	// A socket table that cannot be read refuses the read.
	proc := fakeProc(t, procs, "short line\n", "")
	if got, err = sshdListening(proc); err == nil {
		t.Fatalf("a broken table was read: %v", got)
	}
	os.Remove(filepath.Join(proc, "net", "tcp"))
	if got, err = sshdListening(proc); err == nil {
		t.Fatalf("a missing table was read: %v", got)
	}
}
