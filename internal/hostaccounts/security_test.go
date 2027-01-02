package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var updateSecurityGolden = flag.Bool("update", false, "rewrite the golden files under testdata/security")

func securitySample(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "security", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBlockAddressesAreIPv4Only(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.7": "192.0.2.7", "198.51.100.0/24": "198.51.100.0/24", "203.0.113.9/32": "203.0.113.9", "10.0.0.0/8": "10.0.0.0/8",
	} {
		if got, ok := parseBlockAddress(in); !ok || got != want {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{
		"", " 192.0.2.7", "192.0.2.7 ", "2001:db8::1", "2001:db8::/32", "::ffff:192.0.2.7", "192.0.2.7%eth0", "192.0.2.1/24",
		"0.0.0.0", "0.0.0.0/0", "10.0.0.0/7", "192.0.2", "192.0.2.256", "example.com", "192.0.2.7/33", "192.0.2.7\n", "192.0.2.7 ignoreip = 0.0.0.0/0",
		"/etc/passwd", "192.0.2.7/../1", "01.2.3.4",
	} {
		if got, ok := parseBlockAddress(in); ok {
			t.Errorf("%q: accepted as %q", in, got)
		}
	}
	if _, ok := parseSingleAddress("198.51.100.0/24"); ok {
		t.Error("a network was taken as one address")
	}
	if list, ok := canonicalNeverBlock([]string{"192.0.2.7", "192.0.2.7/32", "198.51.100.0/24"}); !ok || !slices.Equal(list, []string{"192.0.2.7", "198.51.100.0/24"}) {
		t.Errorf("%v %v", list, ok)
	}
	if _, ok := canonicalNeverBlock(nil); ok {
		t.Error("nil list accepted")
	}
	if _, ok := canonicalNeverBlock(make([]string, maxNeverBlock+1)); ok {
		t.Error("too long a list accepted")
	}
	if !coveredBy("198.51.100.9", []string{"198.51.100.0/24"}) || !coveredBy("192.0.2.7", []string{"192.0.2.7"}) || coveredBy("192.0.2.8", []string{"192.0.2.7"}) {
		t.Error("coveredBy")
	}
}

func TestJailsComeFromTheFixedList(t *testing.T) {
	if j, ok := findSigninJail("ssh"); !ok || j.jail != "sifruno-sshd" || j.filter != "sshd" {
		t.Fatalf("%+v", j)
	}
	if j, ok := findSigninJail("panel"); !ok || j.jail != "sifruno-panel" {
		t.Fatalf("%+v", j)
	}
	for _, name := range []string{"email", "sshd", "sifruno-sshd", "../sshd", "ssh/../panel", "recidive", ""} {
		if _, ok := findSigninJail(name); ok {
			t.Errorf("service %q accepted", name)
		}
	}
	for _, name := range []string{"sshd", "sifruno-sshd/../x", "sifruno-sshd ", "/etc/fail2ban/jail.d/sifruno-sshd"} {
		if _, ok := jailOfName(name); ok {
			t.Errorf("jail %q accepted", name)
		}
	}
	for _, in := range []UnblockInput{
		{Address: "192.0.2.7", Service: "sifruno-sshd"}, {Address: "192.0.2.7", Service: "ssh/"}, {Address: "2001:db8::1", Service: "ssh"},
		{Address: "192.0.2.0/24", Service: "ssh"}, {Address: "192.0.2.7", Service: ""},
	} {
		if validUnblock(in, "admin") {
			t.Errorf("%+v accepted", in)
		}
	}
	if !validUnblock(UnblockInput{Address: "192.0.2.7", Service: "panel"}, "admin") || validUnblock(UnblockInput{Address: "192.0.2.7", Service: "panel"}, "") {
		t.Error("validUnblock")
	}
	if validSigninBlocking(SigninBlockingInput{On: true, AdminAddress: "not an address"}, "admin") || !validSigninBlocking(SigninBlockingInput{On: true, AdminAddress: "2001:db8::1"}, "admin") {
		t.Error("validSigninBlocking")
	}
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	file := filepath.Join("testdata", "security", name)
	if *updateSecurityGolden {
		if err := os.WriteFile(file, got, 0644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs:\n%s", name, got)
	}
}

func TestJailAndFilterFilesMatchTheGoldenFiles(t *testing.T) {
	golden(t, "jails-ssh.golden", renderSigninJails([]int{22}, 0, []string{"127.0.0.1/8", "::/0", "192.0.2.1"}))
	golden(t, "jails-ssh-panel.golden", renderSigninJails([]int{22, 2222}, panelPublicPort, []string{"127.0.0.1/8", "::/0", "192.0.2.1", "198.51.100.0/24", "203.0.113.5"}))
	golden(t, "filter-panel.golden", []byte(panelFilter))
	if !bytes.Contains([]byte(panelFilter), []byte("journalmatch = _SYSTEMD_UNIT=sifruno.service\n")) {
		t.Fatal("the panel filter reads more than the panel's journal")
	}
}

// The SSH jail reads only rows sshd wrote in its own unit: the distribution
// filter's "_SYSTEMD_UNIT=sshd.service + _COMM=sshd" would also take a row
// from any local program named sshd.
func TestTheSSHJailReadsOnlySshdsOwnRows(t *testing.T) {
	jails := string(renderSigninJails([]int{22}, panelPublicPort, []string{"127.0.0.1/8", "::/0", "192.0.2.1"}))
	ssh, panel, _ := strings.Cut(jails, "[sifruno-panel]")
	if !strings.Contains(ssh, "\njournalmatch = _SYSTEMD_UNIT=sshd.service _COMM=sshd + _SYSTEMD_UNIT=sshd.service _COMM=sshd-session\n") {
		t.Fatalf("%s", ssh)
	}
	// Each "+" group names the unit, so no group matches on the program's
	// name alone.
	for _, group := range strings.Split(sshJournalMatch, "+") {
		if !strings.Contains(group, "_SYSTEMD_UNIT=sshd.service ") {
			t.Errorf("a group without the unit: %q", group)
		}
	}
	if strings.Contains(panel, "journalmatch") {
		t.Fatalf("the panel jail overrides its own filter: %s", panel)
	}
	// With fail2ban on this machine: it reads the jail's journalmatch in
	// place of the filter's. Nothing is started; -d only prints the
	// settings it would send.
	client, err := exec.LookPath("fail2ban-client")
	if err != nil {
		t.Skip("fail2ban-client is not installed here")
	}
	if _, err := os.Stat("/etc/fail2ban/filter.d/sshd.conf"); err != nil {
		t.Skip("no /etc/fail2ban/filter.d/sshd.conf here")
	}
	conf := t.TempDir()
	if out, err := exec.Command("cp", "-r", "/etc/fail2ban/.", conf).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	names, _ := filepath.Glob(filepath.Join(conf, "jail.d", "*"))
	for _, name := range names {
		os.Remove(name)
	}
	os.WriteFile(filepath.Join(conf, "jail.d", "sifruno-signins.local"), []byte(jails), 0644)
	os.WriteFile(filepath.Join(conf, "filter.d", "sifruno-panel.conf"), []byte(panelFilter), 0644)
	out, err := exec.Command(client, "-c", conf, "-d").CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for _, want := range []string{
		"['set', 'sifruno-sshd', 'addjournalmatch', '_SYSTEMD_UNIT=sshd.service', '_COMM=sshd', '+', '_SYSTEMD_UNIT=sshd.service', '_COMM=sshd-session']",
		"['set', 'sifruno-panel', 'addjournalmatch', '_SYSTEMD_UNIT=sifruno.service']",
		// Every IPv6 address is let through: the jails block IPv4 only.
		"['set', 'sifruno-sshd', 'addignoreip', '127.0.0.1/8', '::/0', '192.0.2.1']",
	} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fail2ban does not read %s", want)
		}
	}
	if bytes.Contains(out, []byte("'_SYSTEMD_UNIT=sshd.service', '+', '_COMM=sshd'")) {
		t.Error("fail2ban still reads the filter's wider match")
	}
}

func TestFail2banAnswersAreRead(t *testing.T) {
	jails, err := f2bJailList(securitySample(t, "fail2ban-status.txt"))
	if err != nil || !slices.Equal(jails, []string{"sifruno-panel", "sifruno-sshd"}) {
		t.Fatalf("%v %v", jails, err)
	}
	if jails, err = f2bJailList([]byte("Status\n|- Number of jail:\t0\n`- Jail list:\t\n")); err != nil || len(jails) != 0 {
		t.Fatalf("%v %v", jails, err)
	}
	if _, err = f2bJailList([]byte("ERROR   Failed to access socket path")); err == nil {
		t.Fatal("an error was read as a list")
	}
	zone := time.FixedZone("server", 2*3600)
	panel, _ := findSigninJail("panel")
	list, err := f2bBanList(securitySample(t, "fail2ban-banip-panel.txt"), panel, zone)
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	want := BlockedAddress{Address: "192.0.2.2", Service: "panel", Jail: "sifruno-panel",
		Since: time.Date(2027, 1, 1, 8, 57, 43, 0, time.UTC), Until: time.Date(2027, 1, 1, 9, 57, 43, 0, time.UTC)}
	if list[0] != want || list[1].Address != "203.0.113.9" {
		t.Fatalf("%+v", list)
	}
	ssh, _ := findSigninJail("ssh")
	if list, err = f2bBanList(securitySample(t, "fail2ban-banip-sshd.txt"), ssh, time.UTC); err != nil || len(list) != 1 || list[0].Service != "ssh" || list[0].Until.Sub(list[0].Since) != 10*time.Minute {
		t.Fatalf("%+v %v", list, err)
	}
	if list, err = f2bBanList([]byte("2001:db8::7 \t2027-01-01 10:57:43 + 3600 = 2027-01-01 11:57:43\n"), ssh, time.UTC); err != nil || len(list) != 0 {
		t.Fatalf("an IPv6 block: %+v %v", list, err)
	}
	for _, bad := range []string{"192.0.2.2", "192.0.2.2 \t2027-01-01 10:57:43 + 3600 = soon", "x; rm \t2027-01-01 10:57:43 + 3600 = 2027-01-01 11:57:43"} {
		if _, err = f2bBanList([]byte(bad), ssh, time.UTC); err == nil {
			t.Errorf("%q read", bad)
		}
	}
	if list, err = f2bBanList(nil, ssh, time.UTC); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("empty: %v %v", list, err)
	}
}

func TestFirewalldZonesAreRead(t *testing.T) {
	zones, err := firewallZones(securitySample(t, "firewall-list-all-zones-alma9.txt"), "")
	if err != nil || len(zones) != 6 {
		t.Fatalf("%+v %v", zones, err)
	}
	var inUse []string
	for _, z := range zones {
		if z.inUse() {
			inUse = append(inUse, z.name)
		}
	}
	if !slices.Equal(inUse, []string{"internal", "public"}) {
		t.Fatalf("in use: %v", inUse)
	}
	shown := zonesInUse(zones)
	if len(shown) != 2 || shown[0].Name != "public" || !shown[0].Default || !slices.Equal(shown[0].Ports, []string{"8443/tcp"}) ||
		shown[1].Name != "internal" || !slices.Equal(shown[1].Services, []string{"cockpit", "dhcpv6-client", "mdns", "samba-client", "ssh"}) || shown[1].Ports == nil {
		t.Fatalf("%+v", shown)
	}
	// Before firewalld starts: no zone is active, and the ones in use are
	// the default and those an interface or a source is bound to.
	saved, err := firewallZones(securitySample(t, "firewall-offline-list-all-zones-alma9.txt"), "public")
	if err != nil || len(zonesInUse(saved)) != 2 || saved[2].active || !saved[2].bound {
		t.Fatalf("%+v %v", saved, err)
	}
	// firewalld 1.3.4 on AlmaLinux 9.9, before it first starts: the offline
	// client marks no zone, so the default is the one --get-default-zone
	// names, and only it is in use.
	fresh := securitySample(t, "firewall-offline-list-all-zones-alma9.9.txt")
	if saved, err = firewallZones(fresh, "public"); err != nil || len(saved) != 10 {
		t.Fatalf("%+v %v", saved, err)
	}
	if shown := zonesInUse(saved); len(shown) != 1 || shown[0].Name != "public" || !shown[0].Default || !slices.Equal(shown[0].Services, []string{"cockpit", "dhcpv6-client", "ssh"}) {
		t.Fatalf("%+v", shown)
	}
	for name, zone := range map[string]string{"no zone named": "", "a zone not in the list": "home2", "a strange name": "public; reboot"} {
		if _, err := firewallZones(fresh, zone); err == nil {
			t.Errorf("%s: read", name)
		}
	}
	if _, err := firewallZones(securitySample(t, "firewall-offline-list-all-zones-alma9.txt"), "internal"); err == nil {
		t.Error("a default that differs from the marked one was read")
	}
	// firewalld 2.x adds lines; a tab starts a rich rule or a forward port.
	two := "public (default, active)\n  target: default\n  ingress-priority: 0\n  egress-priority: 0\n  interfaces: eth0\n  sources: \n  services: ssh\n  ports: 2222/tcp 8443/tcp\n  forward-ports: \n\tport=80:proto=tcp:toport=8080:toaddr=\n  rich rules: \n\trule family=\"ipv4\" service name=\"http\" accept\n"
	if zones, err = firewallZones([]byte(two), ""); err != nil || len(zones) != 1 || !slices.Equal(zones[0].ports, []string{"2222/tcp", "8443/tcp"}) {
		t.Fatalf("%+v %v", zones, err)
	}
	for name, bad := range map[string]string{
		"strange service": "public (default)\n  services: ssh $(reboot)\n",
		"not running":     "FirewallD is not running\n",
		"no default":      "public (active)\n  services: ssh\n  ports: \n",
		"two defaults":    "a (default)\n  services: ssh\nb (default)\n  services: ssh\n",
		"no services":     "public (default)\n  ports: 22/tcp\n",
		"empty":           "",
	} {
		if _, err := firewallZones([]byte(bad), ""); err == nil {
			t.Errorf("%s was read", name)
		}
	}
	services, ports := []string{"ssh"}, []string{"2222/tcp"}
	if !sshAdmitted([]int{22}, services, nil) || !sshAdmitted([]int{2222}, nil, ports) || sshAdmitted([]int{22, 2200}, services, ports) {
		t.Fatal("sshAdmitted")
	}
}

// sshFiles is a fake file system for sshd_config and what it includes.
func sshFiles(files map[string]string) sshConfigReader {
	return sshConfigReader{
		read: func(name string) ([]byte, error) {
			v, ok := files[name]
			if !ok {
				return nil, os.ErrNotExist
			}
			return []byte(v), nil
		},
		glob: func(pattern string) ([]string, error) {
			var out []string
			for name := range files {
				if ok, err := path.Match(pattern, name); err != nil {
					return nil, err
				} else if ok {
					out = append(out, name)
				}
			}
			return out, nil
		},
	}
}

func TestSSHPortsAreReadFromSshdConfig(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		want  []int
	}{
		"none":      {map[string]string{"/etc/ssh/sshd_config": "# Port 2222\nPermitRootLogin no\n"}, []int{22}},
		"one":       {map[string]string{"/etc/ssh/sshd_config": "Port 2222\n"}, []int{2222}},
		"spellings": {map[string]string{"/etc/ssh/sshd_config": "port=2200\n  PORT = 2201\nPort\t2202\n"}, []int{2200, 2201, 2202}},
		"include": {map[string]string{
			"/etc/ssh/sshd_config":                      "Include /etc/ssh/sshd_config.d/*.conf\nPort 22\n",
			"/etc/ssh/sshd_config.d/50-redhat.conf":     "Port 2222\n",
			"/etc/ssh/sshd_config.d/40-sifruno.conf":    "PasswordAuthentication no\n",
			"/etc/ssh/sshd_config.d/notes.txt":          "Port 9\n",
			"/etc/ssh/sshd_config.d/60-nested.conf":     "Include extra/*.conf\n",
			"/etc/ssh/extra/1.conf":                     "Port 2022\n",
			"/etc/ssh/sshd_config.d/70-match.conf":      "Match User sftp\n  Port 7777\n",
			"/etc/ssh/sshd_config.d/80-listen.conf":     "ListenAddress 0.0.0.0:2300\nListenAddress 192.0.2.1\n",
			"/etc/ssh/sshd_config.d/90-after-many.conf": "Port 2222\n",
		}, []int{2222, 2022, 22, 2300}},
		"relative": {map[string]string{"/etc/ssh/sshd_config": "Include sshd_config.d/*.conf\n", "/etc/ssh/sshd_config.d/a.conf": "Port 2022\n"}, []int{2022}},
	} {
		got, err := sshFiles(c.files).ports("/etc/ssh/sshd_config")
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	for name, files := range map[string]map[string]string{
		"missing":      {},
		"bad port":     {"/etc/ssh/sshd_config": "Port 99999\n"},
		"two on one":   {"/etc/ssh/sshd_config": "Port 22 2222\n"},
		"not a number": {"/etc/ssh/sshd_config": "Port ssh\n"},
		"loop":         {"/etc/ssh/sshd_config": "Include /etc/ssh/sshd_config\n"},
		"bad listen":   {"/etc/ssh/sshd_config": "ListenAddress [::]:0\n"},
	} {
		if got, err := sshFiles(files).ports("/etc/ssh/sshd_config"); err == nil {
			t.Errorf("%s: %v", name, got)
		}
	}
	// A real folder, as the broker reads it: an included file it cannot
	// read refuses the whole read.
	dir := t.TempDir()
	main := filepath.Join(dir, "sshd_config")
	os.WriteFile(main, []byte("Include "+filepath.Join(dir, "d", "*.conf")+"\n"), 0644)
	os.Mkdir(filepath.Join(dir, "d"), 0755)
	os.WriteFile(filepath.Join(dir, "d", "a.conf"), []byte("Port 2022\n"), 0644)
	real := sshConfigReader{read: os.ReadFile, glob: filepath.Glob}
	if got, err := real.ports(main); err != nil || !slices.Equal(got, []int{2022}) {
		t.Fatalf("%v %v", got, err)
	}
	os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, "d", "b.conf"))
	if got, err := real.ports(main); err == nil {
		t.Fatalf("an unreadable include was skipped: %v", got)
	}
}

// fakeSecurity is a server with firewalld and fail2ban as the test says.
type fakeSecurity struct {
	mu         sync.Mutex
	host       securityHost
	ssh        []int
	sshErr     error
	applied    []*signinFiles
	applyErr   error
	unbanned   []string
	unbanCalls int
	unbanErr   error
	opened     []firewallOpening
	startErr   error
	installed  int
	installGo  chan struct{} // closed: the install ends
	installOK  bool
	// firewalld before the install, and the calls that keep it off at boot.
	fwPresent    bool
	fwPresentErr error
	keptOff      int
	keepErr      error
}

func (f *fakeSecurity) FirewallPresent(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fwPresent, f.fwPresentErr
}

func (f *fakeSecurity) KeepFirewallOffAtBoot(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keptOff++
	return f.keepErr
}

func (f *fakeSecurity) Read(context.Context) (securityHost, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := f.host
	h.blocked = slices.Clone(f.host.blocked)
	h.blockedTotal = len(h.blocked)
	if len(h.blocked) > maxBlockedShown {
		h.blocked = h.blocked[:maxBlockedShown]
	}
	return h, nil
}

func (f *fakeSecurity) EachBlocked(_ context.Context, each func(BlockedAddress)) error {
	f.mu.Lock()
	blocked := slices.Clone(f.host.blocked)
	f.mu.Unlock()
	for _, a := range blocked {
		each(a)
	}
	return nil
}

func (f *fakeSecurity) SSHPorts() ([]int, error) { return f.ssh, f.sshErr }

func (f *fakeSecurity) Install(context.Context) (string, error) {
	<-f.installGo
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installed++
	if !f.installOK {
		return "Error: Unable to find a match: fail2ban-server", &commandError{program: "dnf", status: 1}
	}
	f.host.fail2banInstalled, f.host.firewallInstalled = true, true
	return "", nil
}

func (f *fakeSecurity) Apply(_ context.Context, files *signinFiles) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applied = append(f.applied, files)
	if f.applyErr != nil && files != nil {
		return f.applyErr
	}
	f.host.jails = nil
	if files != nil {
		f.host.jails = []string{"sifruno-sshd"}
	}
	return nil
}

func (f *fakeSecurity) Unban(_ context.Context, jail string, addresses []string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(addresses) == 0 || len(addresses) > maxUnbanBatch {
		return 0, ErrInvalid
	}
	f.unbanCalls++
	n := 0
	for _, address := range addresses {
		f.unbanned = append(f.unbanned, jail+" "+address)
		if f.unbanErr != nil {
			return 0, f.unbanErr
		}
		i := slices.IndexFunc(f.host.blocked, func(b BlockedAddress) bool { return b.Jail == jail && b.Address == address })
		if i >= 0 {
			f.host.blocked = slices.Delete(f.host.blocked, i, i+1)
			n++
		}
	}
	return n, nil
}

func (f *fakeSecurity) StartFirewall(_ context.Context, open firewallOpening) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, open)
	if f.startErr != nil {
		return f.startErr
	}
	f.host.firewallRunning, f.host.zone, f.host.services, f.host.ports = true, "public", open.services, open.ports
	f.host.zones = []FirewallZone{{Name: "public", Default: true, Services: open.services, Ports: open.ports}}
	return nil
}

func securityStore(t *testing.T) (*store, *fakeSecurity) {
	t.Helper()
	s, _, _ := setupStore(t)
	s.interfaces = func() ([]net.Addr, error) {
		return []net.Addr{
			&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)},
			&net.IPNet{IP: net.ParseIP("192.0.2.1"), Mask: net.CIDRMask(28, 32)},
			&net.IPNet{IP: net.ParseIP("2001:db8::1"), Mask: net.CIDRMask(64, 128)},
		}, nil
	}
	f := &fakeSecurity{ssh: []int{22}, installGo: make(chan struct{})}
	s.security = f
	return s, f
}

func readyHost(f *fakeSecurity) {
	f.host = securityHost{firewallInstalled: true, firewallRunning: true, zone: "public", services: []string{"ssh"}, ports: []string{}, fail2banInstalled: true, fail2banRunning: true}
}

func TestSecurityStateOnANewServer(t *testing.T) {
	s, _ := securityStore(t)
	st, err := s.securityState(context.Background())
	if err != nil || !validSecurityState(st) {
		t.Fatalf("%+v %v", st, err)
	}
	if st.Firewall.Installed || st.Blocking.Installed || st.Blocking.On || st.Install.State != "" || !slices.Equal(st.ServerAddresses, []string{"192.0.2.1"}) ||
		!slices.Equal(st.Opens, []string{"http", "https", "22/tcp"}) || !slices.Equal(st.Blocking.Services, []string{"ssh"}) ||
		st.Blocking.MaxRetry != 5 || st.Blocking.FindTimeMinutes != 10 || st.Blocking.BanTimeMinutes != 60 {
		t.Fatalf("%+v", st)
	}
}

func TestTurningBlockingOnNeedsFail2banAndFirewalld(t *testing.T) {
	s, f := securityStore(t)
	on := SigninBlockingInput{On: true, AdminAddress: "203.0.113.5"}
	var refused *SecurityRefusedError
	if _, err := s.setSigninBlocking(context.Background(), on, "admin"); !errors.As(err, &refused) || refused.Reason != "not_installed" {
		t.Fatalf("%v", err)
	}
	f.host = securityHost{firewallInstalled: true, fail2banInstalled: true}
	if _, err := s.setSigninBlocking(context.Background(), on, "admin"); !errors.As(err, &refused) || refused.Reason != "firewall_off" {
		t.Fatalf("%v", err)
	}
	if len(f.applied) != 0 {
		t.Fatalf("applied: %v", f.applied)
	}
	readyHost(f)
	f.ssh = []int{2222}
	st, err := s.setSigninBlocking(context.Background(), on, "admin")
	if err != nil || !st.Blocking.On || !slices.Equal(st.NeverBlock, []string{"203.0.113.5"}) || !slices.Equal(st.Blocking.Jails, []string{"sifruno-sshd"}) {
		t.Fatalf("%+v %v", st, err)
	}
	files := f.applied[len(f.applied)-1]
	if files == nil || !bytes.Contains(files.jails, []byte("ignoreip = 127.0.0.1/8 ::/0 192.0.2.1 203.0.113.5\n")) || !bytes.Contains(files.jails, []byte("port = 2222\n")) ||
		bytes.Contains(files.jails, []byte("[sifruno-panel]")) || string(files.filter) != panelFilter {
		t.Fatalf("%s", files.jails)
	}
	// Again from a loopback tunnel, or from the same address: nothing more.
	for _, from := range []string{"127.0.0.1", "203.0.113.5", "::ffff:203.0.113.5", ""} {
		if st, err = s.setSigninBlocking(context.Background(), SigninBlockingInput{On: true, AdminAddress: from}, "admin"); err != nil || len(st.NeverBlock) != 1 {
			t.Fatalf("%s: %+v %v", from, st, err)
		}
	}
	if st, err = s.setSigninBlocking(context.Background(), SigninBlockingInput{On: false}, "admin"); err != nil || st.Blocking.On || f.applied[len(f.applied)-1] != nil {
		t.Fatalf("%+v %v", st, err)
	}
	if settings, _ := s.securitySettings(); !settings.Decided || settings.On || settings.ChangedBy != "admin" {
		t.Fatalf("%+v", settings)
	}
}

func TestAFailedApplyLeavesTheSettingsAsTheyWere(t *testing.T) {
	s, f := securityStore(t)
	readyHost(f)
	f.applyErr = &SecurityFailedError{Step: "reload", Detail: "ERROR  NOK: ('sifruno-sshd',)"}
	_, err := s.setSigninBlocking(context.Background(), SigninBlockingInput{On: true, AdminAddress: "203.0.113.5"}, "admin")
	var failed *SecurityFailedError
	if !errors.As(err, &failed) || failed.Step != "reload" {
		t.Fatalf("%v", err)
	}
	if len(f.applied) != 2 || f.applied[0] == nil || f.applied[1] != nil {
		t.Fatalf("the settings before were not applied again: %v", f.applied)
	}
	if settings, _ := s.securitySettings(); settings.On || settings.Decided || len(settings.NeverBlock) != 0 {
		t.Fatalf("%+v", settings)
	}
	f.applyErr = nil
	f.sshErr = os.ErrPermission
	var refused *SecurityRefusedError
	if _, err = s.setSigninBlocking(context.Background(), SigninBlockingInput{On: true}, "admin"); !errors.As(err, &refused) || refused.Reason != "ssh_port_unknown" {
		t.Fatalf("%v", err)
	}
}

func TestUnblockAndNeverBlock(t *testing.T) {
	s, f := securityStore(t)
	readyHost(f)
	at := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	f.host.blocked = []BlockedAddress{
		{Address: "198.51.100.7", Service: "ssh", Jail: "sifruno-sshd", Since: at, Until: at.Add(time.Hour)},
		{Address: "198.51.100.8", Service: "panel", Jail: "sifruno-panel", Since: at, Until: at.Add(30 * time.Minute)},
		{Address: "192.0.2.9", Service: "ssh", Jail: "sifruno-sshd", Since: at, Until: at.Add(2 * time.Hour)},
	}
	st, err := s.securityState(context.Background())
	if err != nil || len(st.Blocked) != 3 || st.Blocked[0].Address != "198.51.100.8" {
		t.Fatalf("not soonest end first: %+v %v", st.Blocked, err)
	}
	if st, err = s.unblock(context.Background(), UnblockInput{Address: "198.51.100.7", Service: "ssh"}, "admin"); err != nil || len(st.Blocked) != 2 {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err = s.unblock(context.Background(), UnblockInput{Address: "198.51.100.7", Service: "ssh"}, "admin"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if _, err = s.unblock(context.Background(), UnblockInput{Address: "198.51.100.7", Service: "sifruno-sshd"}, "admin"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("%v", err)
	}
	if !slices.Equal(f.unbanned, []string{"sifruno-sshd 198.51.100.7", "sifruno-sshd 198.51.100.7"}) {
		t.Fatalf("%v", f.unbanned)
	}
	// Off: the list is only stored.
	if st, err = s.setNeverBlock(context.Background(), NeverBlockInput{Addresses: []string{"198.51.100.0/24"}}, "admin"); err != nil || !slices.Equal(st.NeverBlock, []string{"198.51.100.0/24"}) || len(f.applied) != 0 {
		t.Fatalf("%+v %v %v", st, err, f.applied)
	}
	if _, err = s.setNeverBlock(context.Background(), NeverBlockInput{Addresses: []string{"2001:db8::/32"}}, "admin"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("%v", err)
	}
	if _, err = s.setSigninBlocking(context.Background(), SigninBlockingInput{On: true}, "admin"); err != nil {
		t.Fatal(err)
	}
	// On: the jails read it, and what it covers is unblocked.
	st, err = s.setNeverBlock(context.Background(), NeverBlockInput{Addresses: []string{"198.51.100.0/24", "192.0.2.9"}}, "admin")
	if err != nil || len(st.Blocked) != 0 || !bytes.Contains(f.applied[len(f.applied)-1].jails, []byte("ignoreip = 127.0.0.1/8 ::/0 192.0.2.1 198.51.100.0/24 192.0.2.9\n")) {
		t.Fatalf("%+v %v", st, err)
	}
}

// Thousands of blocked addresses: the page gets the first 500 and the
// total, and the never-block list still unblocks every one it covers, in
// batches, shown or not. Turning blocking on and the firewall on still work.
func TestManyBlockedAddressesBreakNothing(t *testing.T) {
	s, f := securityStore(t)
	readyHost(f)
	at := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	for i := range 3000 {
		jail, service := "sifruno-sshd", "ssh"
		if i%3 == 0 {
			jail, service = "sifruno-panel", "panel"
		}
		f.host.blocked = append(f.host.blocked, BlockedAddress{Address: fmt.Sprintf("10.1.%d.%d", i/250, i%250+1), Service: service, Jail: jail, Since: at, Until: at.Add(time.Duration(i) * time.Second)})
	}
	f.host.blocked = append(f.host.blocked, BlockedAddress{Address: "192.0.2.77", Service: "ssh", Jail: "sifruno-sshd", Since: at, Until: at.Add(time.Hour)})
	st, err := s.securityState(context.Background())
	if err != nil || len(st.Blocked) != maxBlockedShown || st.BlockedTotal != 3001 {
		t.Fatalf("%d of %d: %v", len(st.Blocked), st.BlockedTotal, err)
	}
	if _, err = s.setSigninBlocking(context.Background(), SigninBlockingInput{On: true}, "admin"); err != nil {
		t.Fatal(err)
	}
	st, err = s.setNeverBlock(context.Background(), NeverBlockInput{Addresses: []string{"10.1.0.0/16"}}, "admin")
	if err != nil || st.BlockedTotal != 1 || len(st.Blocked) != 1 || st.Blocked[0].Address != "192.0.2.77" {
		t.Fatalf("%d left: %+v %v", st.BlockedTotal, st.Blocked, err)
	}
	// 1000 panel and 2000 SSH addresses, at most maxUnbanBatch a call.
	if f.unbanCalls != 30 || len(f.unbanned) != 3000 {
		t.Fatalf("%d calls for %d addresses", f.unbanCalls, len(f.unbanned))
	}
}

// The mail server's name is in PanelHosts too, so the list says nothing
// about the panel's port.
func TestThePanelsPortIsKnownByItsOwnOption(t *testing.T) {
	s, _ := securityStore(t)
	s.web = &WebOptions{ServerUser: "nobody", PanelHosts: []string{"mail.example.test"}}
	if open := s.openingFor(securityHost{}, []int{22}); slices.Contains(open.ports, "8443/tcp") || !slices.Equal(s.coveredServices(), []string{"ssh"}) {
		t.Fatalf("a panel on loopback only: %+v %v", open, s.coveredServices())
	}
	s.web, s.panelPublic = nil, true
	if open := s.openingFor(securityHost{}, []int{22}); !slices.Contains(open.ports, "8443/tcp") || !slices.Equal(s.coveredServices(), []string{"ssh", "panel"}) {
		t.Fatalf("a public panel: %+v %v", open, s.coveredServices())
	}
	if files := s.signinFilesFor([]int{22}, nil); !bytes.Contains(files.jails, []byte("[sifruno-panel]")) {
		t.Fatalf("no jail for the panel:\n%s", files.jails)
	}
}

func TestTurningTheFirewallOnOpensSSHFirst(t *testing.T) {
	s, f := securityStore(t)
	var refused *SecurityRefusedError
	if _, err := s.startFirewall(context.Background(), "admin"); !errors.As(err, &refused) || refused.Reason != "not_installed" {
		t.Fatalf("%v", err)
	}
	f.host = securityHost{firewallInstalled: true, fail2banInstalled: true, dns: true, email: true}
	f.sshErr = os.ErrPermission
	if _, err := s.startFirewall(context.Background(), "admin"); !errors.As(err, &refused) || refused.Reason != "ssh_port_unknown" {
		t.Fatalf("%v", err)
	}
	if len(f.opened) != 0 {
		t.Fatal("the firewall was started without the SSH port")
	}
	f.sshErr, f.ssh = nil, []int{2222}
	// A panel opened by its IP address, or by a name without a certificate,
	// has no PanelHosts.
	s.panelPublic = true
	st, err := s.startFirewall(context.Background(), "admin")
	if err != nil || !st.Firewall.Running || len(f.opened) != 1 {
		t.Fatalf("%+v %v", st, err)
	}
	open := f.opened[0]
	if !slices.Equal(open.services, []string{"http", "https", "dns"}) || !slices.Equal(open.ports, []string{"8443/tcp", "25/tcp", "465/tcp", "587/tcp", "993/tcp", "2222/tcp"}) || !slices.Equal(open.ssh, []int{2222}) {
		t.Fatalf("%+v", open)
	}
	if !slices.Equal(st.Blocking.Services, []string{"ssh", "panel"}) {
		t.Fatalf("%+v", st.Blocking)
	}
	if _, err = s.startFirewall(context.Background(), "admin"); !errors.As(err, &refused) || refused.Reason != "firewall_on" {
		t.Fatalf("%v", err)
	}
	f.host.firewallRunning = false
	f.startErr = &SecurityFailedError{Step: "verify", Detail: "firewalld started without letting SSH in, so it was stopped again."}
	var failed *SecurityFailedError
	if _, err = s.startFirewall(context.Background(), "admin"); !errors.As(err, &failed) || failed.Step != "verify" {
		t.Fatalf("%v", err)
	}
}

func waitInstall(t *testing.T, s *store, state string) SecurityInstall {
	t.Helper()
	for range 200 {
		if i, err := s.securityInstall(); err == nil && i.State == state {
			return i
		}
		time.Sleep(10 * time.Millisecond)
	}
	i, err := s.securityInstall()
	t.Fatalf("install %+v %v, want %s", i, err, state)
	return i
}

func TestInstallRunsInTheBackground(t *testing.T) {
	s, f := securityStore(t)
	st, err := s.installSecurity(context.Background(), "admin")
	if err != nil || st.Install.State != "running" || !validSecurityState(st) {
		t.Fatalf("%+v %v", st, err)
	}
	var refused *SecurityRefusedError
	if _, err = s.installSecurity(context.Background(), "admin"); !errors.As(err, &refused) || refused.Reason != "busy" {
		t.Fatalf("a second install: %v", err)
	}
	close(f.installGo)
	i := waitInstall(t, s, "failed")
	if !strings.Contains(i.Detail, "Unable to find a match") || i.EndedAt.IsZero() {
		t.Fatalf("%+v", i)
	}
	// The lock is given back once the row is written.
	for range 200 {
		if s.securityLocks.install.TryLock() {
			s.securityLocks.install.Unlock()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.installOK = true
	if _, err = s.installSecurity(context.Background(), "admin"); err != nil {
		t.Fatal(err)
	}
	waitInstall(t, s, "installed")
	if st, err = s.securityState(context.Background()); err != nil || !st.Blocking.Installed || !st.Firewall.Installed {
		t.Fatalf("%+v %v", st, err)
	}
}

// Installing firewalld may enable it at boot (its preset), and the next
// restart would then shut the web, mail and panel ports: when it was not
// installed before, the install disables it again at once, even when dnf
// failed, and never when it was there already.
func TestInstallKeepsANewFirewalldOffAtBoot(t *testing.T) {
	s, f := securityStore(t)
	close(f.installGo)
	f.installOK = true
	install := func(state string) SecurityInstall {
		t.Helper()
		for !s.securityLocks.install.TryLock() {
			time.Sleep(10 * time.Millisecond)
		}
		s.securityLocks.install.Unlock()
		if _, err := s.installSecurity(context.Background(), "admin"); err != nil {
			t.Fatal(err)
		}
		i := waitInstall(t, s, state)
		for !s.securityLocks.install.TryLock() {
			time.Sleep(10 * time.Millisecond)
		}
		s.securityLocks.install.Unlock()
		return i
	}
	if i := install("installed"); !i.FirewallAbsent || f.keptOff != 1 {
		t.Fatalf("%+v kept off %d", i, f.keptOff)
	}
	f.installOK = false
	if i := install("failed"); f.keptOff != 2 || !strings.Contains(i.Detail, "Unable to find a match") {
		t.Fatalf("after a failed dnf: %+v kept off %d", i, f.keptOff)
	}
	f.installOK, f.keepErr = true, &SecurityFailedError{Step: "boot", Detail: "Failed to disable unit"}
	if i := install("failed"); !strings.Contains(i.Detail, "Run systemctl disable firewalld") {
		t.Fatalf("%+v", i)
	}
	f.keepErr, f.fwPresent, f.keptOff = nil, true, 0
	if i := install("installed"); i.FirewallAbsent || f.keptOff != 0 {
		t.Fatalf("a firewalld that was there was touched: %+v kept off %d", i, f.keptOff)
	}
	f.fwPresentErr = ErrUnavailable
	installedBefore := f.installed
	if i := install("failed"); f.installed != installedBefore || !strings.Contains(i.Detail, "installed nothing") {
		t.Fatalf("dnf ran without knowing: %+v", i)
	}
	// The broker stopped while dnf ran: the next start disables it.
	f.fwPresentErr, f.keptOff = nil, 0
	if err := s.putSecurity(securityInstallKey, SecurityInstall{State: "running", OperationID: strings.Repeat("b", 32), Actor: "admin", StartedAt: time.Now().UTC(), FirewallAbsent: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.securityAtStart(context.Background(), false); err != nil || f.keptOff != 1 {
		t.Fatalf("%v kept off %d", err, f.keptOff)
	}
	if i, _ := s.securityInstall(); i.State != "interrupted" {
		t.Fatalf("%+v", i)
	}
}

func TestAtStartTheFilesFollowTheStore(t *testing.T) {
	s, f := securityStore(t)
	readyHost(f)
	// An install the broker stopped in the middle of.
	if err := s.putSecurity(securityInstallKey, SecurityInstall{State: "running", OperationID: strings.Repeat("a", 32), Actor: "admin", StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	// Nobody chose and no flag: nothing is touched.
	if err := s.securityAtStart(context.Background(), false); err != nil || len(f.applied) != 0 {
		t.Fatalf("%v %v", err, f.applied)
	}
	if i, _ := s.securityInstall(); i.State != "interrupted" || i.Detail == "" {
		t.Fatalf("%+v", i)
	}
	// --protect-signins, nobody chose: on, once.
	if err := s.securityAtStart(context.Background(), true); err != nil || len(f.applied) != 1 || f.applied[0] == nil {
		t.Fatalf("%v %v", err, f.applied)
	}
	if settings, _ := s.securitySettings(); !settings.On || !settings.Decided || settings.ChangedBy != "installer" {
		t.Fatalf("%+v", settings)
	}
	// The admin turns it off; an update starts the broker with the flag
	// again, and it stays off (its files are removed, if any were left).
	if _, err := s.setSigninBlocking(context.Background(), SigninBlockingInput{On: false}, "admin"); err != nil {
		t.Fatal(err)
	}
	f.applied = nil
	if err := s.securityAtStart(context.Background(), true); err != nil || len(f.applied) != 1 || f.applied[0] != nil {
		t.Fatalf("%v %v", err, f.applied)
	}
	if settings, _ := s.securitySettings(); settings.On {
		t.Fatal("the flag turned blocking on over the admin's choice")
	}
}

func TestSecurityRoutes(t *testing.T) {
	s, f := securityStore(t)
	h := handler(s)
	call := func(method, path, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://unix"+path, strings.NewReader(payload))
		req.Host = "unix"
		if payload != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := call("GET", "/v1/security", "")
	var st SecurityState
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &st) != nil || !validSecurityState(st) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for path, body := range map[string]string{
		"/v1/security/unblock":         `{"input":{"address":"192.0.2.7","service":"sifruno-sshd"},"actor":"admin"}`,
		"/v1/security/never-block":     `{"input":{"addresses":["2001:db8::1"]},"actor":"admin"}`,
		"/v1/security/signin-blocking": `{"input":{"on":true,"admin_address":"192.0.2.7","jail":"x"},"actor":"admin"}`,
		"/v1/security/firewall/start":  `{"input":{"ports":["1/tcp"]},"actor":"admin"}`,
		"/v1/security/install":         `{"input":{},"actor":""}`,
	} {
		if rec = call("POST", path, body); rec.Code != 400 {
			t.Errorf("%s %s: %d %s", path, body, rec.Code, rec.Body)
		}
	}
	if rec = call("POST", "/v1/security", `{}`); rec.Code != 404 {
		t.Errorf("%d", rec.Code)
	}
	if rec = call("GET", "/v1/security/unblock", ""); rec.Code != 404 {
		t.Errorf("%d", rec.Code)
	}
	rec = call("POST", "/v1/security/signin-blocking", `{"input":{"on":true,"admin_address":"192.0.2.7"},"actor":"admin"}`)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), `"error":"security_refused","reason":"not_installed"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	readyHost(f)
	f.applyErr = &SecurityFailedError{Step: "start", Detail: "Job for fail2ban.service failed."}
	rec = call("POST", "/v1/security/signin-blocking", `{"input":{"on":true,"admin_address":"192.0.2.7"},"actor":"admin"}`)
	var failure struct{ Error, Step, Detail string }
	if rec.Code != 422 || json.Unmarshal(rec.Body.Bytes(), &failure) != nil || failure.Error != "security_failed" || failure.Step != "start" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	f.applyErr = nil
	if rec = call("POST", "/v1/security/firewall/start", `{"input":{},"actor":"admin"}`); rec.Code != 409 || !strings.Contains(rec.Body.String(), "firewall_on") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec = call("POST", "/v1/security/never-block", `{"input":{"addresses":["192.0.2.0/24"]},"actor":"admin"}`); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestBrokerSecurityStateIsCheckedAgain(t *testing.T) {
	s, f := securityStore(t)
	readyHost(f)
	st, err := s.securityState(context.Background())
	if err != nil || !validSecurityState(st) {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*SecurityState){
		"nil list":     func(s *SecurityState) { s.Blocked = nil },
		"strange jail": func(s *SecurityState) { s.Blocking.Jails = []string{"recidive"} },
		"ipv6 blocked": func(s *SecurityState) {
			s.Blocked = []BlockedAddress{{Address: "2001:db8::1", Service: "ssh", Jail: "sifruno-sshd", Since: time.Now(), Until: time.Now()}}
		},
		"wrong service": func(s *SecurityState) {
			s.Blocked = []BlockedAddress{{Address: "192.0.2.5", Service: "panel", Jail: "sifruno-sshd", Since: time.Now(), Until: time.Now()}}
		},
		"bad zone":    func(s *SecurityState) { s.Firewall.Zone = "public; reboot" },
		"bad port":    func(s *SecurityState) { s.SSHPorts = []int{0} },
		"install":     func(s *SecurityState) { s.Install = SecurityInstall{State: "running"} },
		"never block": func(s *SecurityState) { s.NeverBlock = []string{"192.0.2.1/24"} },
	} {
		c := st
		c.Blocked, c.NeverBlock, c.SSHPorts = slices.Clone(st.Blocked), slices.Clone(st.NeverBlock), slices.Clone(st.SSHPorts)
		change(&c)
		if validSecurityState(c) {
			t.Errorf("%s: accepted", name)
		}
	}
}

// f2bBanList reads a whole answer (f2bBanLine).
func f2bBanList(out []byte, j signinJail, zone *time.Location) ([]BlockedAddress, error) {
	list := []BlockedAddress{}
	for _, line := range strings.Split(string(out), "\n") {
		a, ok, err := f2bBanLine(line, j, zone)
		if err != nil {
			return nil, err
		}
		if ok {
			list = append(list, a)
		}
	}
	return list, nil
}
