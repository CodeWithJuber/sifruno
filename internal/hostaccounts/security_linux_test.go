package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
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

// lines answers as run does, a line at a time.
func (f *fakeCommands) lines(cmd *exec.Cmd, each func(string)) int {
	out, status := f.run(cmd)
	for line := range strings.Lines(string(out)) {
		each(strings.TrimSuffix(line, "\n"))
	}
	return status
}

func (f *fakeCommands) security() *linuxSecurity {
	return &linuxSecurity{zone: time.UTC, run: f.run, lines: f.lines, program: func(string) bool { return true }}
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
	active, stopStatus, startStatus := "inactive", 0, 0
	defaultZone, defaultStatus, runningDefaultStatus := "public", 0, 0
	f := &fakeCommands{answer: func(line string) (string, int) {
		switch line {
		case "firewall-offline-cmd --get-default-zone":
			return defaultZone + "\n", defaultStatus
		case "firewall-offline-cmd --list-all-zones":
			return saved, 0
		case "firewall-cmd --get-default-zone":
			return defaultZone + "\n", runningDefaultStatus
		case "firewall-cmd --list-all-zones":
			return running, 0
		case "systemctl show --property=LoadState --property=ActiveState -- firewalld.service":
			return "LoadState=loaded\nActiveState=" + active + "\n", 0
		case "systemctl disable --now firewalld.service":
			return "", stopStatus
		case "systemctl enable --now firewalld.service":
			return "Job for firewalld.service failed.", startStatus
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
	if got := f.called("systemctl disable"); len(got) != 1 || got[0] != "systemctl disable --now firewalld.service" {
		t.Fatalf("not stopped again: %v", got)
	}

	// It would not stop again (systemctl failed, or it still runs): the
	// error says so, and what to do, rather than "stopped again".
	for _, c := range []struct {
		state  string
		status int
	}{{"inactive", 1}, {"active", 0}, {"deactivating", 0}} {
		active, stopStatus = c.state, c.status
		err = f.security().StartFirewall(context.Background(), open)
		if !errors.As(err, &failed) || failed.Step != "rollback" || strings.Contains(failed.Detail, "stopped again") ||
			!strings.Contains(failed.Detail, "zone work") || !strings.Contains(failed.Detail, "systemctl disable --now firewalld.service") || len(failed.Detail) > 512 {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	active, stopStatus = "inactive", 0

	// systemctl could not start it: stopped again, or said when it would
	// not stop.
	running, startStatus = admits, 1
	if err = f.security().StartFirewall(context.Background(), open); !errors.As(err, &failed) || failed.Step != "firewall" {
		t.Fatalf("%v", err)
	}
	active = "active"
	if err = f.security().StartFirewall(context.Background(), open); !errors.As(err, &failed) || failed.Step != "rollback" {
		t.Fatalf("%v", err)
	}
	active, startStatus = "inactive", 0

	// The saved zones cannot be read: nothing is opened or started.
	saved = "FirewallD is not running\n"
	f.calls = nil
	if err = f.security().StartFirewall(context.Background(), open); !errors.As(err, &failed) || failed.Step != "open" || len(f.called("systemctl")) != 0 {
		t.Fatalf("%v %v", err, f.calls)
	}

	// firewalld 1.3.4 on AlmaLinux 9.9, never started: its offline client
	// marks no default zone. The one --get-default-zone names is opened.
	saved = string(securitySample(t, "firewall-offline-list-all-zones-alma9.9.txt"))
	// Once it runs, firewall-cmd of 1.3.4 marks it "(active)" and not
	// "(default)" either.
	running = strings.Replace(string(securitySample(t, "firewall-list-all-zones-alma9.9.txt")), "  ports: 8443/tcp 22/tcp", "  ports: 2222/tcp", 1)
	f.calls = nil
	if err = f.security().StartFirewall(context.Background(), open); err != nil {
		t.Fatal(err)
	}
	want = []string{"firewall-offline-cmd --zone=public --add-service=http", "firewall-offline-cmd --zone=public --add-port=2222/tcp"}
	if got := f.called("firewall-offline-cmd --zone="); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("opened:\n%s", strings.Join(got, "\n"))
	}

	// Once it runs it cannot name the default zone: whether that zone lets
	// SSH in is not known, so it is stopped again.
	runningDefaultStatus = 1
	f.calls = nil
	if err = f.security().StartFirewall(context.Background(), open); !errors.As(err, &failed) || failed.Step != "verify" || len(f.called("systemctl disable --now")) != 1 {
		t.Fatalf("%v %v", err, f.calls)
	}
	runningDefaultStatus = 0

	// It cannot name the default zone: nothing is opened or started.
	defaultStatus = 1
	f.calls = nil
	if err = f.security().StartFirewall(context.Background(), open); !errors.As(err, &failed) || failed.Step != "open" || len(f.called("systemctl")) != 0 || len(f.called("firewall-offline-cmd --zone=")) != 0 {
		t.Fatalf("%v %v", err, f.calls)
	}
}

func TestReadShowsEveryZoneInUse(t *testing.T) {
	zones := string(securitySample(t, "firewall-list-all-zones-alma9.txt"))
	defaultStatus := 0
	f := &fakeCommands{answer: func(line string) (string, int) {
		switch {
		case strings.HasPrefix(line, "systemctl show"):
			return "Id=firewalld.service\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\nActiveEnterTimestamp=@1700000000\nMainPID=10\n\n" +
				"Id=fail2ban.service\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nUnitFileState=\nActiveEnterTimestamp=\nMainPID=0\n\n" +
				"Id=pdns.service\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nUnitFileState=\nActiveEnterTimestamp=\nMainPID=0\n\n" +
				"Id=stalwart.service\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nUnitFileState=\nActiveEnterTimestamp=\nMainPID=0\n", 0
		case line == "firewall-cmd --get-default-zone":
			return "public\n", defaultStatus
		case line == "firewall-cmd --list-all-zones":
			return zones, 0
		}
		return "", 1
	}}
	host, err := f.security().Read(context.Background())
	if err != nil || !host.firewallRunning || host.zone != "public" || len(host.zones) != 2 || host.zones[1].Name != "internal" {
		t.Fatalf("%+v %v", host, err)
	}

	// firewalld 1.3.4 on AlmaLinux 9.9, running: no zone is marked
	// "(default)".
	zones = string(securitySample(t, "firewall-list-all-zones-alma9.9.txt"))
	host, err = f.security().Read(context.Background())
	if err != nil || !host.firewallRunning || host.zone != "public" || len(host.zones) != 1 || !slices.Equal(host.ports, []string{"8443/tcp", "22/tcp"}) {
		t.Fatalf("%+v %v", host, err)
	}
	// Which zone is the default is not guessed.
	defaultStatus = 1
	if host, err = f.security().Read(context.Background()); err == nil {
		t.Fatalf("read without a default zone: %+v", host)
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

// fail2ban's answer is read line by line: 20000 blocked addresses read
// (the page keeps 500 of each jail and counts the rest), where a read held
// whole stopped at 1 MiB.
func TestAJailBlockingThousandsStillReads(t *testing.T) {
	var many strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&many, "10.%d.%d.%d \t2027-01-01 10:57:43 + 3600 = 2027-01-01 11:57:43\n", i/65536, i/256%256, i%256)
	}
	f := &fakeCommands{answer: func(line string) (string, int) {
		switch line {
		case "systemctl show --timestamp=unix --property=Id,LoadState,ActiveState,SubState,UnitFileState,ActiveEnterTimestamp,MainPID -- firewalld.service fail2ban.service pdns.service stalwart.service":
			unit := func(id, active, sub string) string {
				return "Id=" + id + "\nLoadState=loaded\nActiveState=" + active + "\nSubState=" + sub + "\nUnitFileState=enabled\n"
			}
			return unit("firewalld.service", "inactive", "dead") + "\n" + unit("fail2ban.service", "active", "running") + "\n" +
				unit("pdns.service", "inactive", "dead") + "\n" + unit("stalwart.service", "inactive", "dead"), 0
		case "fail2ban-client status":
			return "Status\n|- Number of jail:\t2\n`- Jail list:\tsifruno-panel, sifruno-sshd\n", 0
		case "fail2ban-client get sifruno-sshd banip --with-time":
			return many.String(), 0
		case "fail2ban-client get sifruno-panel banip --with-time":
			return "192.0.2.9 \t2027-01-01 10:57:43 + 3600 = 2027-01-01 11:57:43\n2001:db8::1 \t2027-01-01 10:57:43 + 3600 = 2027-01-01 11:57:43\n", 0
		}
		return "", 1
	}}
	l := f.security()
	n := 0
	if err := l.EachBlocked(context.Background(), func(BlockedAddress) { n++ }); err != nil || n != 20001 {
		t.Fatalf("%d %v", n, err)
	}
	host, err := l.Read(context.Background())
	shown := map[string]int{}
	for _, a := range host.blocked {
		shown[a.Jail]++
	}
	if err != nil || host.blockedTotal != 20001 || shown["sifruno-sshd"] != maxBlockedShown || shown["sifruno-panel"] != 1 {
		t.Fatalf("%d %v %v", host.blockedTotal, shown, err)
	}
	// One line that does not read fails the read, not a guess.
	many.WriteString("garbage\n")
	if err := l.EachBlocked(context.Background(), func(BlockedAddress) {}); err == nil {
		t.Fatal("a broken answer was read")
	}
}

// systemd calls fail2ban active seconds before it takes a command: a reload
// sent then failed, and sign-in blocking was taken back.
func TestSigninBlockingWaitsForFail2ban(t *testing.T) {
	const (
		show   = "systemctl show --property=ActiveState --value -- fail2ban.service"
		enable = "systemctl enable --now fail2ban.service"
		status = "fail2ban-client status"
		reload = "fail2ban-client reload"
		none   = "Status\n|- Number of jail:\t0\n`- Jail list:\t\n"
		ours   = "Status\n|- Number of jail:\t2\n`- Jail list:\tsifruno-panel, sifruno-sshd\n"
	)
	for name, c := range map[string]struct {
		on, changed, ran, dead bool
		// silent is how many questions go unanswered at first, empty how many
		// answers then have no jail; -1: all of them.
		silent, empty int
		step          string
		reloads       int
	}{
		"turned on, fail2ban off before":      {on: true, changed: true, silent: 4},
		"turned on, the jails come after":     {on: true, changed: true, silent: 2, empty: 3},
		"turned on, fail2ban ran before":      {on: true, changed: true, ran: true, reloads: 1},
		"changed while fail2ban starts":       {on: true, changed: true, ran: true, silent: 4, reloads: 1},
		"as asked already":                    {on: true, ran: true},
		"as asked already, the server starts": {on: true, ran: true, silent: 4},
		"fail2ban ran before the files were":  {on: true, ran: true, empty: -1, reloads: 1},
		"fail2ban does not start":             {on: true, changed: true, dead: true, step: "start"},
		"fail2ban never answers":              {on: true, changed: true, silent: -1, step: "start"},
		"turned off":                          {changed: true, ran: true, reloads: 1},
		"turned off while fail2ban starts":    {changed: true, ran: true, silent: 4, reloads: 1},
		"turned off, fail2ban not running":    {changed: true},
		"off already":                         {ran: true},
	} {
		t.Run(name, func(t *testing.T) {
			active, asked := c.ran, 0
			up := func() bool { return active && c.silent >= 0 && asked > c.silent }
			f := &fakeCommands{answer: func(line string) (string, int) {
				switch line {
				case show:
					if active {
						return "active\n", 0
					}
					return "inactive\n", 0
				case enable:
					active = !c.dead
					return "", 0
				case status:
					if asked++; !up() {
						return "ERROR   Failed to access socket path: /var/run/fail2ban/fail2ban.sock. Is fail2ban running?\n", 255
					}
					if c.empty < 0 || asked <= c.silent+c.empty {
						return none, 0
					}
					return ours, 0
				case reload:
					if !up() {
						return "ERROR   Failed to access socket path: /var/run/fail2ban/fail2ban.sock. Is fail2ban running?\n", 255
					}
					return "OK\n", 0
				}
				t.Errorf("ran %q", line)
				return "", 1
			}}
			l := f.security()
			l.answerWait, l.jailWait, l.pause = 200*time.Millisecond, 50*time.Millisecond, time.Millisecond
			err := l.readSignins(context.Background(), c.on, c.changed)
			var failed *SecurityFailedError
			if c.step == "" && err != nil || c.step != "" && (!errors.As(err, &failed) || failed.Step != c.step || failed.Detail == "") {
				t.Fatalf("answered %v", err)
			}
			if got := len(f.called(reload)); got != c.reloads {
				t.Fatalf("%d reloads: %q", got, f.calls)
			}
			if !c.on && len(f.called(enable)) > 0 {
				t.Fatalf("turning it off started fail2ban: %q", f.calls)
			}
		})
	}
}

func TestSecurityLinesHasNoLimitOnLines(t *testing.T) {
	// 300000 lines, about 2 MiB: more than securityRun keeps.
	n := 0
	if status := securityLines(exec.Command("/usr/bin/seq", "1", "300000"), func(string) { n++ }); status != 0 || n != 300000 {
		t.Fatalf("%d %d", status, n)
	}
	if status := securityLines(exec.Command("/usr/bin/false"), func(string) {}); status != 1 {
		t.Fatalf("%d", status)
	}
	// A line over 4 KiB is not an answer fail2ban gives.
	if status := securityLines(exec.Command("/usr/bin/head", "-c", "100000", "/dev/zero"), func(string) {}); status != -1 {
		t.Fatalf("%d", status)
	}
}

func TestUnbanTakesABatchAndCountsWhatWasBlocked(t *testing.T) {
	f := &fakeCommands{answer: func(line string) (string, int) {
		if strings.HasPrefix(line, "fail2ban-client set sifruno-sshd unbanip ") {
			return "2\n", 0
		}
		return "", 1
	}}
	l := f.security()
	if n, err := l.Unban(context.Background(), "sifruno-sshd", []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"}); n != 2 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if !slices.Equal(f.calls, []string{"fail2ban-client set sifruno-sshd unbanip 192.0.2.1 192.0.2.2 192.0.2.3"}) {
		t.Fatalf("%v", f.calls)
	}
	many := make([]string, maxUnbanBatch+1)
	for i := range many {
		many[i] = fmt.Sprintf("192.0.2.%d", i+1)
	}
	for _, bad := range [][]string{nil, many, {"192.0.2.1", "--all"}, {"192.0.2.0/24"}, {"2001:db8::1"}} {
		if _, err := l.Unban(context.Background(), "sifruno-sshd", bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%v: %v", bad, err)
		}
	}
	if _, err := l.Unban(context.Background(), "sshd", []string{"192.0.2.1"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("%v", err)
	}
	var failed *SecurityFailedError
	if _, err := l.Unban(context.Background(), "sifruno-panel", []string{"192.0.2.1"}); !errors.As(err, &failed) || failed.Step != "unblock" {
		t.Fatalf("%v", err)
	}
}

// A stock AlmaLinux 9: sshd_config includes sshd_config.d/*.conf, whose
// 50-redhat.conf includes the crypto policy, a symlink into /usr/share. It
// reads when every link is root's in a folder only root can change and the
// file it ends at passes trustedFile; not otherwise.
func TestAnSSHIncludeThatIsASymlinkReads(t *testing.T) {
	root := t.TempDir()
	put := func(name, text string) string {
		t.Helper()
		p := filepath.Join(root, name)
		must(t, os.MkdirAll(filepath.Dir(p), 0755))
		must(t, os.WriteFile(p, []byte(text), 0644))
		return p
	}
	policy := put("usr/share/crypto-policies/DEFAULT/opensshserver.txt", "Ciphers aes256-gcm@openssh.com\n")
	link := filepath.Join(root, "etc/crypto-policies/back-ends/opensshserver.config")
	must(t, os.MkdirAll(filepath.Dir(link), 0755))
	must(t, os.Symlink(policy, link))
	put("etc/ssh/sshd_config.d/50-redhat.conf", "Include "+link+"\nSyslogFacility AUTHPRIV\n")
	put("etc/ssh/sshd_config.d/60-port.conf", "Port 2222\n")
	main := put("etc/ssh/sshd_config", "Include "+filepath.Join(root, "etc/ssh/sshd_config.d/*.conf")+"\n")

	var folders, files []string
	checks := rootFiles{
		folderOK:  func(dir string) error { folders = append(folders, dir); return nil },
		fileOK:    func(p string) error { files = append(files, p); return nil },
		rootOwned: func(os.FileInfo) bool { return true },
	}
	reader := func(r rootFiles) sshConfigReader { return sshConfigReader{read: r.read, glob: filepath.Glob} }
	if got, err := reader(checks).ports(main); err != nil || !slices.Equal(got, []int{2222}) {
		t.Fatalf("%v %v", got, err)
	}
	if !slices.Contains(folders, filepath.Dir(link)) || !slices.Contains(files, policy) || slices.Contains(files, link) {
		t.Fatalf("the link's folder and the file it ends at were not checked: %v %v", folders, files)
	}
	// A relative link, as ln -s ../../usr/... makes, reads the same.
	must(t, os.Remove(link))
	rel, _ := filepath.Rel(filepath.Dir(link), policy)
	must(t, os.Symlink(rel, link))
	if _, err := reader(checks).ports(main); err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]rootFiles{
		"a link not root's": {folderOK: checks.folderOK, fileOK: checks.fileOK, rootOwned: func(os.FileInfo) bool { return false }},
		"a link in a folder others can change": {folderOK: func(dir string) error {
			if dir == filepath.Dir(link) {
				return ErrUnavailable
			}
			return nil
		}, fileOK: checks.fileOK, rootOwned: checks.rootOwned},
		"a file others can change": {folderOK: checks.folderOK, fileOK: func(p string) error {
			if p == policy {
				return ErrUnavailable
			}
			return nil
		}, rootOwned: checks.rootOwned},
	} {
		if got, err := reader(r).ports(main); err == nil {
			t.Errorf("%s was read: %v", name, got)
		}
	}
	// Links that go round and round end, refused.
	loop := filepath.Join(root, "etc/ssh/loop")
	must(t, os.Symlink(loop, loop))
	if _, err := checks.read(loop); err == nil {
		t.Fatal("a symlink loop was read")
	}
	// The real checks: a temporary folder is not root's alone.
	if _, err := readRootFile(main); err == nil {
		t.Fatal("a file in a folder others can change was read")
	}
}

// fakeInfo is a file's Lstat, for the owner and mode a test's user cannot
// give a real one.
type fakeInfo struct {
	os.FileInfo
	mode os.FileMode
	st   syscall.Stat_t
}

func (f fakeInfo) Mode() os.FileMode { return f.mode }
func (f fakeInfo) Sys() any          { return &f.st }

// A stock AlmaLinux 9.9 gives the crypto policy for sshd two names.
func TestFileOnlyRootChanges(t *testing.T) {
	for name, c := range map[string]struct {
		info fakeInfo
		want bool
	}{
		"root's, one name":            {fakeInfo{mode: 0644, st: syscall.Stat_t{Nlink: 1}}, true},
		"root's, two names":           {fakeInfo{mode: 0644, st: syscall.Stat_t{Nlink: 2}}, true},
		"another user's":              {fakeInfo{mode: 0644, st: syscall.Stat_t{Nlink: 1, Uid: 1000}}, false},
		"another user's, two names":   {fakeInfo{mode: 0644, st: syscall.Stat_t{Nlink: 2, Uid: 1000}}, false},
		"its group can change it":     {fakeInfo{mode: 0664, st: syscall.Stat_t{Nlink: 2}}, false},
		"everybody can change it":     {fakeInfo{mode: 0646, st: syscall.Stat_t{Nlink: 1}}, false},
		"a link, which is followed":   {fakeInfo{mode: 0777 | os.ModeSymlink, st: syscall.Stat_t{Nlink: 1}}, false},
		"a pipe that would never end": {fakeInfo{mode: 0600 | os.ModeNamedPipe, st: syscall.Stat_t{Nlink: 1}}, false},
		"a folder":                    {fakeInfo{mode: 0755 | os.ModeDir, st: syscall.Stat_t{Nlink: 2}}, false},
	} {
		if got := onlyRootChanges(c.info); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
