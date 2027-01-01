package hostaccounts

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Firewall and sign-in blocking (README, Firewall and sign-in blocking).
// The admin sees whether firewalld runs and what its default zone lets in,
// turns on sign-in blocking (fail2ban with its firewalld action), lists
// and unblocks the addresses it blocked, keeps a list of addresses it never
// blocks, and turns firewalld on. Every change is one of the operations
// below: a request names a service of the fixed list, never a jail, a path
// or a program, and an address is IPv4 read through netip.
//
// The broker writes two files and no other: signinJailFile and
// panelFilterFile. The distribution's own files are never changed. Whether
// blocking is on, and the never-block list, live in the store; at each
// start the files are made to match them again (securityAtStart), so a
// change cut short half way is finished or undone there.

const (
	// signinJailFile holds Sifruno's jails, and panelFilterFile the filter
	// for the panel's own log line (operator: "Sign-in failed at ... from").
	signinJailFile  = "/etc/fail2ban/jail.d/sifruno-signins.local"
	panelFilterFile = "/etc/fail2ban/filter.d/sifruno-panel.conf"

	// The defaults: 5 failures within 10 minutes block an address for an
	// hour, longer each time it comes back, at most a week.
	signinMaxRetry  = 5
	signinFindTime  = 10 * time.Minute
	signinBanTime   = time.Hour
	signinBanMax    = 7 * 24 * time.Hour
	maxNeverBlock   = 64
	maxBlockedShown = 500
	// maxUnbanBatch is how many addresses one fail2ban-client unbanip
	// takes.
	maxUnbanBatch = 100

	// panelPublicPort is the panel's HTTPS port when the installer was given
	// --panel-host (its PANEL_HTTPS_LISTEN); without it the panel listens on
	// loopback only, where every sign-in comes from 127.0.0.1.
	panelPublicPort = 8443

	securityReadTimeout = 30 * time.Second
	// securityRollbackTimeout bounds stopping firewalld again after a
	// failed start, on a context of its own.
	securityRollbackTimeout = 30 * time.Second
	securityChangeTimeout   = 2 * time.Minute
	securityInstallTimeout  = 20 * time.Minute
)

// signinJail is one jail of the fixed list: the service the panel names,
// the jail's name in fail2ban, its filter, and which journal rows it reads
// when the filter's own choice is too wide ("": the filter's).
type signinJail struct {
	service      string
	jail         string
	filter       string
	journalmatch string
}

// sshJournalMatch narrows the distribution's sshd filter to rows that sshd
// itself wrote. That filter's own journalmatch is "_SYSTEMD_UNIT=sshd.service
// + _COMM=sshd", and "+" means or: any local program named sshd, such as a
// link to logger in a website's home, could write a row that counts and get
// any address blocked. Here the two fields are joined by a space, which
// means and. _SYSTEMD_UNIT comes from the process's control group, which
// journald reads itself, so only a process in sshd.service matches; a
// signed-in user's processes are in their session's scope, not there. The
// second group is for OpenSSH 9.8 and later, where sshd-session writes the
// rows. A jail's own journalmatch replaces its filter's (fail2ban 1.0).
const sshJournalMatch = "_SYSTEMD_UNIT=sshd.service _COMM=sshd + _SYSTEMD_UNIT=sshd.service _COMM=sshd-session"

// signinJails is every jail Sifruno writes, in the order the panel lists
// them. Email (Stalwart) is not one: its journal rows keep the remote
// address in a field of its own, which fail2ban's journal backend does not
// read, so no filter could see who failed.
var signinJails = []signinJail{
	{service: "ssh", jail: "sifruno-sshd", filter: "sshd", journalmatch: sshJournalMatch},
	{service: "panel", jail: "sifruno-panel", filter: "sifruno-panel"},
}

func findSigninJail(service string) (signinJail, bool) {
	i := slices.IndexFunc(signinJails, func(j signinJail) bool { return j.service == service })
	if i < 0 {
		return signinJail{}, false
	}
	return signinJails[i], true
}

func jailOfName(jail string) (signinJail, bool) {
	i := slices.IndexFunc(signinJails, func(j signinJail) bool { return j.jail == jail })
	if i < 0 {
		return signinJail{}, false
	}
	return signinJails[i], true
}

// mailPorts are the mail ports the installer opens for Stalwart
// (install.sh MAIL_PORTS): SMTP, submission over TLS, submission, IMAPS.
var mailPorts = []string{"25/tcp", "465/tcp", "587/tcp", "993/tcp"}

// SecurityState is what the page shows.
type SecurityState struct {
	Firewall FirewallState  `json:"firewall"`
	Blocking SigninBlocking `json:"blocking"`
	// Blocked is what Sifruno's jails block now, soonest end first: the
	// first maxBlockedShown of BlockedTotal. The never-block list unblocks
	// every address it covers, shown or not.
	Blocked      []BlockedAddress `json:"blocked"`
	BlockedTotal int              `json:"blocked_total"`
	// NeverBlock is the admin's list; ServerAddresses are this server's own
	// IPv4 addresses, which are never blocked either.
	NeverBlock      []string `json:"never_block"`
	ServerAddresses []string `json:"server_addresses"`
	// SSHPorts are the ports sshd listens on, from sshd_config and the
	// running sshd; empty when either could not be read, and then the
	// firewall is not turned on.
	SSHPorts []int `json:"ssh_ports"`
	// Opens is what turning the firewall on lets in, in firewalld's words
	// ("http", "8443/tcp").
	Opens   []string        `json:"opens"`
	Install SecurityInstall `json:"install"`
}

// FirewallState is firewalld. Services and Ports are its default zone's
// while it runs, else empty: nothing is filtered. Zones are every zone
// traffic can reach while it runs, the default zone first: the default,
// and each zone firewalld calls active or that an interface or a source is
// bound to.
type FirewallState struct {
	Installed bool           `json:"installed"`
	Running   bool           `json:"running"`
	Zone      string         `json:"zone,omitempty"`
	Services  []string       `json:"services"`
	Ports     []string       `json:"ports"`
	Zones     []FirewallZone `json:"zones"`
}

// FirewallZone is one zone in use, with what it lets in.
type FirewallZone struct {
	Name     string   `json:"name"`
	Default  bool     `json:"default"`
	Services []string `json:"services"`
	Ports    []string `json:"ports"`
}

// SigninBlocking is fail2ban. On is the admin's choice; Jails are
// Sifruno's jails that fail2ban runs now; Services are what they cover.
type SigninBlocking struct {
	Installed       bool     `json:"installed"`
	Running         bool     `json:"running"`
	On              bool     `json:"on"`
	Jails           []string `json:"jails"`
	Services        []string `json:"services"`
	MaxRetry        int      `json:"max_retry"`
	FindTimeMinutes int      `json:"find_time_minutes"`
	BanTimeMinutes  int      `json:"ban_time_minutes"`
}

// BlockedAddress is one address a jail blocks, from Since until Until.
type BlockedAddress struct {
	Address string    `json:"address"`
	Service string    `json:"service"`
	Jail    string    `json:"jail"`
	Since   time.Time `json:"since"`
	Until   time.Time `json:"until"`
}

// SecurityInstall is the last install of fail2ban and firewalld: State is
// "" (never), "running", "installed", "failed" or "interrupted" (the broker
// stopped while dnf ran). Detail is the end of dnf's output on a failure.
// FirewallAbsent says firewalld was not installed when the install began:
// its package's preset may enable it at boot, and it would then shut the
// web, mail and panel ports and a custom SSH port at the next restart, so
// the install turns that off again, or the next start does when the
// broker stopped in the middle.
type SecurityInstall struct {
	State          string    `json:"state"`
	OperationID    string    `json:"operation_id,omitempty"`
	Actor          string    `json:"actor,omitempty"`
	StartedAt      time.Time `json:"started_at,omitzero"`
	EndedAt        time.Time `json:"ended_at,omitzero"`
	Detail         string    `json:"detail,omitempty"`
	FirewallAbsent bool      `json:"firewall_absent,omitempty"`
}

// SigninBlockingInput turns blocking on or off. AdminAddress is the
// address the admin asks from, which turning it on adds to the never-block
// list; "" or a loopback address adds nothing.
type SigninBlockingInput struct {
	On           bool   `json:"on"`
	AdminAddress string `json:"admin_address"`
}

// UnblockInput unblocks one address in one service's jail.
type UnblockInput struct {
	Address string `json:"address"`
	Service string `json:"service"`
}

// NeverBlockInput is the whole never-block list: IPv4 addresses and
// networks (CIDR), at most maxNeverBlock.
type NeverBlockInput struct {
	Addresses []string `json:"addresses"`
}

// SecurityRefusedError is a change not made because of how the server is.
// Reason is "not_installed" (fail2ban or firewalld is not installed),
// "firewall_off" (blocking needs firewalld to run), "firewall_on" (it runs
// already), "ssh_port_unknown" (sshd_config could not be read, so turning
// the firewall on could lock SSH out) or "busy" (an install runs).
type SecurityRefusedError struct{ Reason string }

func (e *SecurityRefusedError) Error() string { return "security change refused: " + e.Reason }

var securityRefusals = []string{"not_installed", "firewall_off", "firewall_on", "ssh_port_unknown", "busy"}

// SecurityFailedError is a change that failed at Step: "write" (the jail
// files), "start" (systemctl), "reload" (fail2ban-client reload), "unblock",
// "open" (firewall-offline-cmd), "verify" (firewalld ran without the SSH
// port, so it was stopped again), "boot" (firewalld could not be kept from
// starting at boot after the install), "firewall" (systemctl could not
// start firewalld, and it was stopped again), "rollback" (firewalld had to
// be stopped again and would not stop: it may still run). Detail is
// printable ASCII.
type SecurityFailedError struct{ Step, Detail string }

func (e *SecurityFailedError) Error() string {
	return "security change failed at " + e.Step + ": " + e.Detail
}

var securitySteps = []string{"write", "start", "reload", "unblock", "open", "verify", "boot", "firewall", "rollback"}

// SecurityService is the broker's security surface.
type SecurityService interface {
	SecurityState(ctx context.Context) (SecurityState, error)
	InstallSecurity(ctx context.Context, actor string) (SecurityState, error)
	SetSigninBlocking(ctx context.Context, in SigninBlockingInput, actor string) (SecurityState, error)
	Unblock(ctx context.Context, in UnblockInput, actor string) (SecurityState, error)
	SetNeverBlock(ctx context.Context, in NeverBlockInput, actor string) (SecurityState, error)
	StartFirewall(ctx context.Context, actor string) (SecurityState, error)
}

// securityHost is what the Linux side reads of the server.
type securityHost struct {
	firewallInstalled bool
	firewallRunning   bool
	zone              string
	services          []string
	ports             []string
	zones             []FirewallZone // the zones in use, default first
	fail2banInstalled bool
	fail2banRunning   bool
	jails             []string // Sifruno's, of those fail2ban runs
	// blocked is at most maxBlockedShown addresses of each jail, in
	// fail2ban's order; blockedTotal counts them all.
	blocked      []BlockedAddress
	blockedTotal int
	dns          bool // PowerDNS is installed: port 53 opens
	email        bool // Stalwart is installed: the mail ports open
}

// signinFiles are the two files with what they hold.
type signinFiles struct {
	jails  []byte
	filter []byte
}

// firewallOpening is what turning firewalld on adds to every zone in use
// before it starts: services and ports, the SSH ports among them.
type firewallOpening struct {
	services []string
	ports    []string
	ssh      []int
}

// securitySystem is the Linux side (security_linux.go); tests use a fake.
type securitySystem interface {
	Read(ctx context.Context) (securityHost, error)
	// SSHPorts reads the ports sshd listens on: those sshd_config names
	// and those the running sshd listens on.
	SSHPorts() ([]int, error)
	// Install runs dnf for fail2ban and firewalld, answering dnf's output
	// on a failure.
	Install(ctx context.Context) (string, error)
	// FirewallPresent says whether systemd knows firewalld.service.
	FirewallPresent(ctx context.Context) (bool, error)
	// KeepFirewallOffAtBoot disables firewalld.service without starting
	// or stopping it, unless it is not there or runs. It fails with a
	// *SecurityFailedError.
	KeepFirewallOffAtBoot(ctx context.Context) error
	// Apply writes the files, starts fail2ban and has it read them again;
	// nil removes them and has it forget Sifruno's jails. What is already
	// so is not written again. It fails with a *SecurityFailedError.
	Apply(ctx context.Context, files *signinFiles) error
	// EachBlocked calls each for every address a jail of the list blocks,
	// however many, holding none of them.
	EachBlocked(ctx context.Context, each func(BlockedAddress)) error
	// Unban unblocks 1 to maxUnbanBatch addresses in one jail of the list,
	// answering how many of them it blocked.
	Unban(ctx context.Context, jail string, addresses []string) (int, error)
	// StartFirewall opens what is asked in the saved settings of every zone
	// in use (the default zone, and each one an interface or a source is
	// bound to), starts firewalld, and checks that every zone in use then
	// lets the SSH ports in; if not, it stops firewalld again. It fails
	// with a *SecurityFailedError.
	StartFirewall(ctx context.Context, open firewallOpening) error
}

var securityBucket = []byte("hostbroker-security-v1")

var (
	securitySettingsKey = []byte("settings")
	securityInstallKey  = []byte("install")
)

// securitySettings is the admin's choice. Decided says that someone chose
// (the admin on the page, or --protect-signins once): the broker flag only
// acts while it is false, so an update never turns blocking on by itself.
type securitySettings struct {
	On         bool      `json:"on"`
	Decided    bool      `json:"decided"`
	NeverBlock []string  `json:"never_block"`
	ChangedBy  string    `json:"changed_by,omitempty"`
	ChangedAt  time.Time `json:"changed_at,omitzero"`
}

// securityLocks: change lets one change run at a time; install is held by
// the install that runs in the background.
type securityLocks struct {
	change  sync.Mutex
	install sync.Mutex
}

// parseBlockAddress reads an IPv4 address or network: "192.0.2.7" or
// "198.51.100.0/24". An IPv6 address, an IPv4 address written as IPv6, a
// network with host bits set, one wider than /8 and anything with a zone
// are refused. Its written form is the canonical one, a single address
// without /32.
func parseBlockAddress(s string) (string, bool) {
	if s == "" || len(s) > 18 || strings.TrimSpace(s) != s {
		return "", false
	}
	if !strings.Contains(s, "/") {
		a, err := netip.ParseAddr(s)
		if err != nil || !a.Is4() || a.Zone() != "" || a.IsUnspecified() {
			return "", false
		}
		return a.String(), true
	}
	p, err := netip.ParsePrefix(s)
	if err != nil || !p.Addr().Is4() || p.Bits() < 8 || p.Masked() != p {
		return "", false
	}
	if p.Bits() == 32 {
		return p.Addr().String(), true
	}
	return p.String(), true
}

// parseSingleAddress reads one IPv4 address, as fail2ban blocks them.
func parseSingleAddress(s string) (string, bool) {
	v, ok := parseBlockAddress(s)
	return v, ok && !strings.Contains(v, "/")
}

// canonicalNeverBlock reads a whole list: each entry once, in the order
// given.
func canonicalNeverBlock(list []string) ([]string, bool) {
	if list == nil || len(list) > maxNeverBlock {
		return nil, false
	}
	out := []string{}
	for _, entry := range list {
		v, ok := parseBlockAddress(entry)
		if !ok {
			return nil, false
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out, true
}

// coveredBy says whether the address is in one of the entries.
func coveredBy(address string, list []string) bool {
	a, err := netip.ParseAddr(address)
	if err != nil {
		return false
	}
	for _, entry := range list {
		if p, err := netip.ParsePrefix(entry); err == nil && p.Contains(a) || entry == address {
			return true
		}
	}
	return false
}

func validSigninBlocking(in SigninBlockingInput, actor string) bool {
	if in.AdminAddress != "" {
		if _, err := netip.ParseAddr(in.AdminAddress); err != nil || len(in.AdminAddress) > 64 {
			return false
		}
	}
	return validText(actor, 120)
}

func validUnblock(in UnblockInput, actor string) bool {
	_, ok := parseSingleAddress(in.Address)
	_, known := findSigninJail(in.Service)
	return ok && known && validText(actor, 120)
}

func validNeverBlock(in NeverBlockInput, actor string) bool {
	_, ok := canonicalNeverBlock(in.Addresses)
	return ok && validText(actor, 120)
}

// f2bDuration writes a duration as fail2ban reads one: "10m", "1h", "1w".
func f2bDuration(d time.Duration) string {
	switch {
	case d%(7*24*time.Hour) == 0:
		return strconv.Itoa(int(d/(7*24*time.Hour))) + "w"
	case d%time.Hour == 0:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/time.Minute)) + "m"
}

// renderSigninJails writes the jail file: the SSH jail on sshd's ports, and
// the panel's on panelPort when it listens on one that is not loopback (0:
// none). ignore is every address never blocked, loopback first. Each value
// is a number, a word of the fixed list or an address parseBlockAddress
// wrote, so nothing in it can start another setting.
func renderSigninJails(sshPorts []int, panelPort int, ignore []string) []byte {
	var b bytes.Buffer
	b.WriteString("# Written by Sifruno's Panel helper; changes here are replaced. Use the\n")
	b.WriteString("# panel instead: Security, Firewall and sign-in blocking.\n")
	ports := make([]string, 0, len(sshPorts))
	for _, p := range sshPorts {
		ports = append(ports, strconv.Itoa(p))
	}
	jail := func(j signinJail, port string) {
		fmt.Fprintf(&b, "\n[%s]\n", j.jail)
		fmt.Fprintf(&b, "enabled = true\n")
		fmt.Fprintf(&b, "filter = %s\n", j.filter)
		fmt.Fprintf(&b, "backend = systemd\n")
		if j.journalmatch != "" {
			fmt.Fprintf(&b, "journalmatch = %s\n", j.journalmatch)
		}
		fmt.Fprintf(&b, "banaction = firewallcmd-rich-rules\n")
		fmt.Fprintf(&b, "port = %s\n", port)
		fmt.Fprintf(&b, "protocol = tcp\n")
		fmt.Fprintf(&b, "maxretry = %d\n", signinMaxRetry)
		fmt.Fprintf(&b, "findtime = %s\n", f2bDuration(signinFindTime))
		fmt.Fprintf(&b, "bantime = %s\n", f2bDuration(signinBanTime))
		fmt.Fprintf(&b, "bantime.increment = true\n")
		fmt.Fprintf(&b, "bantime.maxtime = %s\n", f2bDuration(signinBanMax))
		fmt.Fprintf(&b, "ignoreself = true\n")
		fmt.Fprintf(&b, "ignoreip = %s\n", strings.Join(ignore, " "))
	}
	ssh, _ := findSigninJail("ssh")
	jail(ssh, strings.Join(ports, ","))
	if panelPort != 0 {
		panel, _ := findSigninJail("panel")
		jail(panel, strconv.Itoa(panelPort))
	}
	return b.Bytes()
}

// panelFilter matches the panel's line (operator.SignInFailedLine) and
// nothing else, and only in the panel unit's journal rows: journald sets
// _SYSTEMD_UNIT from the process's control group, so a program outside the
// unit cannot write a row that counts. The panel logs on its standard
// error, and the programs it starts do not share it.
const panelFilter = `# Written by Sifruno's Panel helper; changes here are replaced.
# The panel's failed sign-ins: "Sign-in failed at TIME from ADDRESS".

[INCLUDES]
before = common.conf

[Definition]
_daemon = \S+
failregex = ^%(__prefix_line)sSign-in failed at \S+ from <ADDR>\s*$
ignoreregex =
journalmatch = _SYSTEMD_UNIT=sifruno.service
`

// f2bJailList reads `fail2ban-client status`: the names after "Jail list:".
func f2bJailList(out []byte) ([]string, error) {
	for _, line := range strings.Split(string(out), "\n") {
		_, rest, ok := strings.Cut(line, "Jail list:")
		if !ok {
			continue
		}
		jails := []string{}
		for _, name := range strings.Split(rest, ",") {
			if name = strings.TrimSpace(name); name != "" {
				jails = append(jails, name)
			}
		}
		return jails, nil
	}
	return nil, ErrUnavailable
}

// banLine is one line of `fail2ban-client get JAIL banip --with-time`:
// "192.0.2.2 \t2027-01-01 10:57:43 + 3600 = 2027-01-01 11:57:43".
var banLine = regexp.MustCompile(`^(\S+)\s+(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}) \+ -?\d+ = (\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})$`)

// f2bBanLine reads one line of that answer for one jail of the list; times
// are the server's local time (zone). A blank line, and a blocked IPv6
// address (Sifruno blocks IPv4 only and the page cannot unblock it), read
// as nothing (false).
func f2bBanLine(line string, j signinJail, zone *time.Location) (BlockedAddress, bool, error) {
	if line = strings.TrimSpace(line); line == "" {
		return BlockedAddress{}, false, nil
	}
	m := banLine.FindStringSubmatch(line)
	if m == nil {
		return BlockedAddress{}, false, ErrUnavailable
	}
	since, e1 := time.ParseInLocation(time.DateTime, m[2], zone)
	until, e2 := time.ParseInLocation(time.DateTime, m[3], zone)
	if e1 != nil || e2 != nil {
		return BlockedAddress{}, false, ErrUnavailable
	}
	address, ok := parseSingleAddress(m[1])
	if !ok {
		if a, err := netip.ParseAddr(m[1]); err == nil && a.Is6() {
			return BlockedAddress{}, false, nil
		}
		return BlockedAddress{}, false, ErrUnavailable
	}
	return BlockedAddress{Address: address, Service: j.service, Jail: j.jail, Since: since.UTC(), Until: until.UTC()}, true, nil
}

var (
	firewallWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]{0,63}$`)
	firewallPort = regexp.MustCompile(`^[0-9]{1,5}(-[0-9]{1,5})?/(tcp|udp|sctp|dccp)$`)
	// firewallZoneLine starts a zone in --list-all-zones: "public (default,
	// active)", "internal (active)", "block".
	firewallZoneLine = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_.+-]{0,63})(?: \(([a-z, ]{1,40})\))?$`)
)

// firewallZone is one zone of `--list-all-zones`: firewall-cmd's while
// firewalld runs, firewall-offline-cmd's (its saved settings) before it
// starts.
type firewallZone struct {
	name      string
	isDefault bool // "(default)" after the name
	active    bool // "(active)": firewalld runs and traffic reaches it
	bound     bool // an interface or a source is bound to it
	services  []string
	ports     []string
}

// inUse says whether traffic can reach the zone: the default zone takes
// every interface bound to no other; an active or bound one takes its own.
func (z firewallZone) inUse() bool { return z.isDefault || z.active || z.bound }

// firewallZones reads `--list-all-zones`: each zone's name line, then its
// settings indented by two spaces. Rich rules and forward ports go on
// lines of their own indented by a tab, and are skipped. Each zone names
// its services, and exactly one is the default. firewall-cmd marks it
// "(default)"; firewall-offline-cmd of firewalld 1.3 (AlmaLinux 9.9) marks
// none, so its caller passes the zone `--get-default-zone` named as
// defaultZone, which must be in the list and agree with any mark.
func firewallZones(out []byte, defaultZone string) ([]firewallZone, error) {
	if defaultZone != "" && !firewallWord.MatchString(defaultZone) {
		return nil, ErrUnavailable
	}
	var zones []firewallZone
	defaults := 0
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, " \r")
		switch {
		case line == "":
		case line[0] != ' ' && line[0] != '\t':
			m := firewallZoneLine.FindStringSubmatch(line)
			if m == nil {
				return nil, ErrUnavailable
			}
			z := firewallZone{name: m[1]}
			for _, word := range strings.Split(m[2], ",") {
				switch strings.TrimSpace(word) {
				case "default":
					z.isDefault = true
					defaults++
				case "active":
					z.active = true
				}
			}
			zones = append(zones, z)
		case strings.HasPrefix(line, "  ") && len(line) > 2 && line[2] != ' ' && line[2] != '\t' && len(zones) > 0:
			key, value, ok := strings.Cut(line[2:], ":")
			if !ok {
				continue
			}
			z := &zones[len(zones)-1]
			words := strings.Fields(value)
			switch key {
			case "interfaces", "sources":
				z.bound = z.bound || len(words) > 0
			case "services":
				for _, w := range words {
					if !firewallWord.MatchString(w) {
						return nil, ErrUnavailable
					}
				}
				z.services = append([]string{}, words...)
			case "ports":
				for _, w := range words {
					if !firewallPort.MatchString(w) {
						return nil, ErrUnavailable
					}
				}
				z.ports = append([]string{}, words...)
			}
		}
	}
	if defaultZone != "" {
		named := 0
		for i := range zones {
			if zones[i].name == defaultZone {
				named++
				if !zones[i].isDefault {
					zones[i].isDefault = true
					defaults++
				}
			}
		}
		if named != 1 {
			return nil, ErrUnavailable
		}
	}
	if len(zones) == 0 || defaults != 1 {
		return nil, ErrUnavailable
	}
	for i := range zones {
		if zones[i].services == nil {
			return nil, ErrUnavailable
		}
		if zones[i].ports == nil {
			zones[i].ports = []string{}
		}
	}
	return zones, nil
}

// zonesInUse is what the page shows of the zones: those in use, the
// default first.
func zonesInUse(zones []firewallZone) []FirewallZone {
	out := []FirewallZone{}
	for _, z := range zones {
		if z.inUse() {
			out = append(out, FirewallZone{Name: z.name, Default: z.isDefault, Services: z.services, Ports: z.ports})
		}
	}
	slices.SortStableFunc(out, func(a, b FirewallZone) int {
		switch {
		case a.Default == b.Default:
			return 0
		case a.Default:
			return -1
		}
		return 1
	})
	return out
}

// sshConfigFiles reads the ports sshd listens on: every Port line, and the
// port of a ListenAddress that names one, in the file and the files its
// Include lines name (relative to /etc/ssh, globs allowed, as sshd reads
// them). Lines inside a Match block are skipped: Port cannot be there. No
// Port line means 22. A file that cannot be read is an error, so a port is
// never guessed. read and glob are os.ReadFile and filepath.Glob, or a
// test's.
type sshConfigReader struct {
	read func(string) ([]byte, error)
	glob func(string) ([]string, error)
}

func (r sshConfigReader) ports(path string) ([]int, error) {
	var ports, listen []int
	if err := r.file(path, 0, &ports, &listen); err != nil {
		return nil, err
	}
	if len(ports) == 0 {
		ports = []int{22}
	}
	for _, p := range listen {
		if !slices.Contains(ports, p) {
			ports = append(ports, p)
		}
	}
	return ports, nil
}

func (r sshConfigReader) file(path string, depth int, ports, listen *[]int) error {
	if depth > 8 || !filepath.IsAbs(path) {
		return ErrUnavailable
	}
	raw, err := r.read(path)
	if err != nil {
		return ErrUnavailable
	}
	scan := bufio.NewScanner(bytes.NewReader(raw))
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// "Port 22", "Port=22" and "Port = 22" are the same line.
		key, rest := line, ""
		if i := strings.IndexAny(line, " \t="); i >= 0 {
			key, rest = line[:i], strings.TrimSpace(line[i:])
			rest = strings.TrimSpace(strings.TrimPrefix(rest, "="))
		}
		args := strings.Fields(rest)
		switch strings.ToLower(key) {
		case "match":
			return scan.Err()
		case "port":
			if len(args) != 1 {
				return ErrUnavailable
			}
			p, err := strconv.Atoi(args[0])
			if err != nil || p < 1 || p > 65535 {
				return ErrUnavailable
			}
			if !slices.Contains(*ports, p) {
				*ports = append(*ports, p)
			}
		case "listenaddress":
			if len(args) == 0 {
				return ErrUnavailable
			}
			if _, port, err := net.SplitHostPort(args[0]); err == nil {
				p, err := strconv.Atoi(port)
				if err != nil || p < 1 || p > 65535 {
					return ErrUnavailable
				}
				*listen = append(*listen, p)
			}
		case "include":
			for _, pattern := range args {
				if !filepath.IsAbs(pattern) {
					pattern = filepath.Join("/etc/ssh", pattern)
				}
				names, err := r.glob(pattern)
				if err != nil {
					return ErrUnavailable
				}
				slices.Sort(names)
				for _, name := range names {
					if err := r.file(name, depth+1, ports, listen); err != nil {
						return err
					}
				}
			}
		}
	}
	if scan.Err() != nil {
		return ErrUnavailable
	}
	return nil
}

// validSecurityState checks what the broker says before the panel uses it.
func validSecurityState(st SecurityState) bool {
	f, b := st.Firewall, st.Blocking
	if f.Services == nil || f.Ports == nil || b.Jails == nil || b.Services == nil || st.Blocked == nil || st.NeverBlock == nil ||
		st.ServerAddresses == nil || st.SSHPorts == nil || st.Opens == nil || len(st.Blocked) > maxBlockedShown || st.BlockedTotal < len(st.Blocked) ||
		len(st.NeverBlock) > maxNeverBlock || len(st.ServerAddresses) > 256 || len(st.SSHPorts) > 64 {
		return false
	}
	if f.Zone != "" && !firewallWord.MatchString(f.Zone) || f.Zones == nil || len(f.Zones) > 64 {
		return false
	}
	for _, z := range f.Zones {
		if !firewallWord.MatchString(z.Name) || z.Services == nil || z.Ports == nil || len(z.Services) > 128 || len(z.Ports) > 128 {
			return false
		}
		for _, w := range z.Services {
			if !firewallWord.MatchString(w) {
				return false
			}
		}
		for _, w := range z.Ports {
			if !firewallPort.MatchString(w) {
				return false
			}
		}
	}
	for _, w := range f.Services {
		if !firewallWord.MatchString(w) {
			return false
		}
	}
	for _, w := range append(slices.Clone(f.Ports), st.Opens...) {
		if !firewallPort.MatchString(w) && !firewallWord.MatchString(w) {
			return false
		}
	}
	for _, name := range b.Jails {
		if _, ok := jailOfName(name); !ok {
			return false
		}
	}
	for _, name := range b.Services {
		if _, ok := findSigninJail(name); !ok {
			return false
		}
	}
	for _, a := range st.Blocked {
		j, ok := jailOfName(a.Jail)
		if _, single := parseSingleAddress(a.Address); !ok || !single || j.service != a.Service || a.Since.IsZero() || a.Until.IsZero() {
			return false
		}
	}
	for _, a := range append(slices.Clone(st.NeverBlock), st.ServerAddresses...) {
		if v, ok := parseBlockAddress(a); !ok || v != a {
			return false
		}
	}
	for _, p := range st.SSHPorts {
		if p < 1 || p > 65535 {
			return false
		}
	}
	i := st.Install
	switch i.State {
	case "":
		return i.OperationID == "" && i.Actor == "" && i.Detail == ""
	case "running", "installed", "failed", "interrupted":
		return idPattern.MatchString(i.OperationID) && validText(i.Actor, 120) && len(i.Detail) <= maxPHPDetail && !i.StartedAt.IsZero()
	}
	return false
}

func (s *store) securitySettings() (securitySettings, error) {
	out := securitySettings{NeverBlock: []string{}}
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(securityBucket)
		if b == nil {
			return nil
		}
		raw := b.Get(securitySettingsKey)
		if raw == nil {
			return nil
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if d.Decode(&out) != nil {
			return ErrUnavailable
		}
		if list, ok := canonicalNeverBlock(out.NeverBlock); !ok || !slices.Equal(list, out.NeverBlock) {
			return ErrUnavailable
		}
		return nil
	})
	return out, err
}

func (s *store) securityInstall() (SecurityInstall, error) {
	var out SecurityInstall
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(securityBucket)
		if b == nil {
			return nil
		}
		raw := b.Get(securityInstallKey)
		if raw == nil {
			return nil
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if d.Decode(&out) != nil || out.State == "" {
			return ErrUnavailable
		}
		return nil
	})
	return out, err
}

func (s *store) putSecurity(key []byte, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return ErrUnavailable
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(securityBucket)
		if err != nil {
			return err
		}
		return b.Put(key, raw)
	})
}

// serverIPv4 is this server's own IPv4 addresses, loopback left out.
func (s *store) serverIPv4() []string {
	read := s.interfaces
	if read == nil {
		read = net.InterfaceAddrs
	}
	out := []string{}
	addresses, err := read()
	if err != nil {
		return out
	}
	for _, a := range addresses {
		p, err := netip.ParsePrefix(a.String())
		if err != nil {
			continue
		}
		if ip := p.Addr().Unmap(); ip.Is4() && !ip.IsLoopback() && !slices.Contains(out, ip.String()) {
			out = append(out, ip.String())
		}
	}
	return out
}

// panelPort is the panel's public port, 0 when it listens on loopback only.
func (s *store) panelPort() int {
	if s.web != nil && len(s.web.PanelHosts) > 0 {
		return panelPublicPort
	}
	return 0
}

// coveredServices is what blocking covers on this server.
func (s *store) coveredServices() []string {
	if s.panelPort() != 0 {
		return []string{"ssh", "panel"}
	}
	return []string{"ssh"}
}

// signinFilesFor renders the files for a never-block list. The jails
// block IPv4 addresses only: "::/0" in ignoreip lets every IPv6 address
// through (fail2ban compares an address only with networks of its own
// family), because the page lists, unblocks and keeps IPv4 addresses
// only, and an IPv6 block it cannot show or lift could shut the admin out.
func (s *store) signinFilesFor(sshPorts []int, neverBlock []string) *signinFiles {
	ignore := append([]string{"127.0.0.1/8", "::/0"}, s.serverIPv4()...)
	for _, entry := range neverBlock {
		if !slices.Contains(ignore, entry) {
			ignore = append(ignore, entry)
		}
	}
	return &signinFiles{jails: renderSigninJails(sshPorts, s.panelPort(), ignore), filter: []byte(panelFilter)}
}

// openingFor is what turning firewalld on opens on this server.
func (s *store) openingFor(host securityHost, sshPorts []int) firewallOpening {
	open := firewallOpening{services: []string{"http", "https"}, ports: []string{}, ssh: sshPorts}
	if host.dns {
		open.services = append(open.services, "dns")
	}
	if p := s.panelPort(); p != 0 {
		open.ports = append(open.ports, strconv.Itoa(p)+"/tcp")
	}
	if host.email {
		open.ports = append(open.ports, mailPorts...)
	}
	for _, p := range sshPorts {
		if port := strconv.Itoa(p) + "/tcp"; !slices.Contains(open.ports, port) {
			open.ports = append(open.ports, port)
		}
	}
	return open
}

// securityState reads the state for the page.
func (s *store) securityState(ctx context.Context) (SecurityState, error) {
	if ctx == nil {
		return SecurityState{}, ErrInvalid
	}
	if s.security == nil {
		return SecurityState{}, ErrUnavailable
	}
	settings, err := s.securitySettings()
	if err != nil {
		return SecurityState{}, err
	}
	install, err := s.securityInstall()
	if err != nil {
		return SecurityState{}, err
	}
	reading, cancel := context.WithTimeout(ctx, securityReadTimeout)
	defer cancel()
	host, err := s.security.Read(reading)
	if err != nil {
		return SecurityState{}, ErrUnavailable
	}
	sshPorts, err := s.security.SSHPorts()
	if err != nil {
		sshPorts = []int{}
	}
	open := s.openingFor(host, sshPorts)
	out := SecurityState{
		Firewall: FirewallState{Installed: host.firewallInstalled, Running: host.firewallRunning, Services: []string{}, Ports: []string{}, Zones: []FirewallZone{}},
		Blocking: SigninBlocking{
			Installed: host.fail2banInstalled, Running: host.fail2banRunning, On: settings.On, Jails: []string{}, Services: s.coveredServices(),
			MaxRetry: signinMaxRetry, FindTimeMinutes: int(signinFindTime / time.Minute), BanTimeMinutes: int(signinBanTime / time.Minute),
		},
		Blocked: []BlockedAddress{}, NeverBlock: settings.NeverBlock, ServerAddresses: s.serverIPv4(), SSHPorts: sshPorts,
		Opens: append(slices.Clone(open.services), open.ports...), Install: install,
	}
	if host.firewallRunning {
		out.Firewall.Zone = host.zone
		out.Firewall.Services = append(out.Firewall.Services, host.services...)
		out.Firewall.Ports = append(out.Firewall.Ports, host.ports...)
		out.Firewall.Zones = append(out.Firewall.Zones, host.zones...)
	}
	for _, j := range host.jails {
		if _, ok := jailOfName(j); ok && !slices.Contains(out.Blocking.Jails, j) {
			out.Blocking.Jails = append(out.Blocking.Jails, j)
		}
	}
	out.Blocked = append(out.Blocked, host.blocked...)
	slices.SortStableFunc(out.Blocked, func(a, b BlockedAddress) int { return a.Until.Compare(b.Until) })
	if len(out.Blocked) > maxBlockedShown {
		out.Blocked = out.Blocked[:maxBlockedShown]
	}
	out.BlockedTotal = max(host.blockedTotal, len(out.Blocked))
	return out, nil
}

// applySettings makes the files match settings: rendered when on, removed
// when off.
func (s *store) applySettings(ctx context.Context, settings securitySettings) error {
	if !settings.On {
		return s.security.Apply(ctx, nil)
	}
	sshPorts, err := s.security.SSHPorts()
	if err != nil {
		return &SecurityRefusedError{Reason: "ssh_port_unknown"}
	}
	return s.security.Apply(ctx, s.signinFilesFor(sshPorts, settings.NeverBlock))
}

// changeSettings applies next and then stores it. If applying fails, the
// settings before are applied again and stay stored; if storing fails, the
// same. So the files always match what the store says, or match it again at
// the next start.
func (s *store) changeSettings(ctx context.Context, before, next securitySettings) error {
	if err := s.applySettings(ctx, next); err != nil {
		_ = s.applySettings(ctx, before)
		return err
	}
	if err := s.putSecurity(securitySettingsKey, next); err != nil {
		_ = s.applySettings(ctx, before)
		return ErrUnavailable
	}
	return nil
}

// unblockCovered unblocks every blocked address that the list covers,
// also those the page does not show, maxUnbanBatch at a time.
func (s *store) unblockCovered(ctx context.Context, list []string) {
	covered := map[string][]string{}
	if s.security.EachBlocked(ctx, func(a BlockedAddress) {
		if coveredBy(a.Address, list) {
			covered[a.Jail] = append(covered[a.Jail], a.Address)
		}
	}) != nil {
		return
	}
	for jail, addresses := range covered {
		for batch := range slices.Chunk(addresses, maxUnbanBatch) {
			_, _ = s.security.Unban(ctx, jail, batch)
		}
	}
}

// installSecurity starts dnf for fail2ban and firewalld in the background
// and answers at once; the page reads the state until the install ends.
// The start is journaled before dnf runs and its end after; an install the
// broker stopped in the middle of reads "interrupted" at the next start.
// When firewalld was not installed before, it is disabled again at once
// after dnf (never started or stopped): installing turns neither on.
func (s *store) installSecurity(ctx context.Context, actor string) (SecurityState, error) {
	if ctx == nil || !validText(actor, 120) {
		return SecurityState{}, ErrInvalid
	}
	if s.security == nil {
		return SecurityState{}, ErrUnavailable
	}
	if !s.securityLocks.install.TryLock() {
		return SecurityState{}, &SecurityRefusedError{Reason: "busy"}
	}
	id, err := randomID()
	if err != nil {
		s.securityLocks.install.Unlock()
		return SecurityState{}, ErrUnavailable
	}
	row := SecurityInstall{State: "running", OperationID: id, Actor: actor, StartedAt: time.Now().UTC()}
	if s.putSecurity(securityInstallKey, row) != nil {
		s.securityLocks.install.Unlock()
		return SecurityState{}, ErrUnavailable
	}
	go func() {
		defer s.securityLocks.install.Unlock()
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), securityInstallTimeout)
		defer cancel()
		present, err := s.security.FirewallPresent(work)
		if err == nil && !present {
			row.FirewallAbsent = true
			err = s.putSecurity(securityInstallKey, row)
		}
		if err != nil {
			row.State, row.EndedAt, row.Detail = "failed", time.Now().UTC(), "The Panel helper could not tell whether firewalld was installed already, so it installed nothing."
			_ = s.putSecurity(securityInstallKey, row)
			return
		}
		out, err := s.security.Install(work)
		row.State, row.EndedAt = "installed", time.Now().UTC()
		if err != nil {
			row.State, row.Detail = "failed", installDetail([]byte(out))
			if row.Detail == "" {
				row.Detail = "dnf could not run."
			}
		}
		if row.FirewallAbsent {
			// Even after a failed dnf: it may have installed firewalld.
			if detail := s.keepFirewallOffAtBoot(ctx); detail != "" {
				row.State, row.Detail = "failed", strings.TrimSpace(row.Detail+" "+detail)
			}
		}
		_ = s.putSecurity(securityInstallKey, row)
	}()
	return s.securityState(context.WithoutCancel(ctx))
}

// keepFirewallOffAtBoot disables firewalld at boot on a short context of
// its own, and answers what to tell the admin when it could not.
func (s *store) keepFirewallOffAtBoot(ctx context.Context) string {
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), securityReadTimeout)
	defer cancel()
	if s.security.KeepFirewallOffAtBoot(work) != nil {
		return "firewalld was installed, and it may start at the next boot and shut ports this server uses: systemctl could not turn that off. Run systemctl disable firewalld on the server before it restarts, or turn the firewall on from this page."
	}
	return ""
}

// setSigninBlocking turns blocking on or off. On needs fail2ban and a
// running firewalld, and adds the admin's own address to the never-block
// list.
func (s *store) setSigninBlocking(ctx context.Context, in SigninBlockingInput, actor string) (SecurityState, error) {
	if ctx == nil || !validSigninBlocking(in, actor) {
		return SecurityState{}, ErrInvalid
	}
	if s.security == nil {
		return SecurityState{}, ErrUnavailable
	}
	s.securityLocks.change.Lock()
	defer s.securityLocks.change.Unlock()
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), securityChangeTimeout)
	defer cancel()
	before, err := s.securitySettings()
	if err != nil {
		return SecurityState{}, err
	}
	next := before
	next.On, next.Decided, next.ChangedBy, next.ChangedAt = in.On, true, actor, time.Now().UTC()
	next.NeverBlock = slices.Clone(before.NeverBlock)
	if in.On {
		host, err := s.security.Read(work)
		switch {
		case err != nil:
			return SecurityState{}, ErrUnavailable
		case !host.fail2banInstalled || !host.firewallInstalled:
			return SecurityState{}, &SecurityRefusedError{Reason: "not_installed"}
		case !host.firewallRunning:
			return SecurityState{}, &SecurityRefusedError{Reason: "firewall_off"}
		}
		if own, ok := adminNeverBlock(in.AdminAddress); ok && !coveredBy(own, next.NeverBlock) && len(next.NeverBlock) < maxNeverBlock {
			next.NeverBlock = append(next.NeverBlock, own)
		}
	}
	if err := s.changeSettings(work, before, next); err != nil {
		return SecurityState{}, err
	}
	return s.securityState(context.WithoutCancel(ctx))
}

// adminNeverBlock is the admin's address as a never-block entry: IPv4 and
// not loopback (which is never blocked).
func adminNeverBlock(address string) (string, bool) {
	a, err := netip.ParseAddr(address)
	if err != nil {
		return "", false
	}
	a = a.Unmap()
	if !a.Is4() || a.IsLoopback() || a.IsUnspecified() {
		return "", false
	}
	return a.String(), true
}

// unblock unblocks one address in one service's jail.
func (s *store) unblock(ctx context.Context, in UnblockInput, actor string) (SecurityState, error) {
	if ctx == nil || !validUnblock(in, actor) {
		return SecurityState{}, ErrInvalid
	}
	if s.security == nil {
		return SecurityState{}, ErrUnavailable
	}
	s.securityLocks.change.Lock()
	defer s.securityLocks.change.Unlock()
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), securityChangeTimeout)
	defer cancel()
	j, _ := findSigninJail(in.Service)
	address, _ := parseSingleAddress(in.Address)
	if n, err := s.security.Unban(work, j.jail, []string{address}); err != nil {
		return SecurityState{}, err
	} else if n == 0 {
		return SecurityState{}, ErrNotFound
	}
	return s.securityState(context.WithoutCancel(ctx))
}

// setNeverBlock stores the whole never-block list; with blocking on, the
// jails read it at once and every blocked address it covers is unblocked.
func (s *store) setNeverBlock(ctx context.Context, in NeverBlockInput, actor string) (SecurityState, error) {
	if ctx == nil || !validNeverBlock(in, actor) {
		return SecurityState{}, ErrInvalid
	}
	if s.security == nil {
		return SecurityState{}, ErrUnavailable
	}
	s.securityLocks.change.Lock()
	defer s.securityLocks.change.Unlock()
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), securityChangeTimeout)
	defer cancel()
	before, err := s.securitySettings()
	if err != nil {
		return SecurityState{}, err
	}
	next := before
	next.NeverBlock, _ = canonicalNeverBlock(in.Addresses)
	next.ChangedBy, next.ChangedAt = actor, time.Now().UTC()
	if !before.On {
		if s.putSecurity(securitySettingsKey, next) != nil {
			return SecurityState{}, ErrUnavailable
		}
		return s.securityState(context.WithoutCancel(ctx))
	}
	if err := s.changeSettings(work, before, next); err != nil {
		return SecurityState{}, err
	}
	s.unblockCovered(work, next.NeverBlock)
	return s.securityState(context.WithoutCancel(ctx))
}

// startFirewall turns firewalld on: the web ports, the panel's, DNS and
// mail where this server has them, and always the SSH ports are opened in
// the saved settings of every zone in use first, and only then does it
// start. It is refused when sshd_config cannot be read.
func (s *store) startFirewall(ctx context.Context, actor string) (SecurityState, error) {
	if ctx == nil || !validText(actor, 120) {
		return SecurityState{}, ErrInvalid
	}
	if s.security == nil {
		return SecurityState{}, ErrUnavailable
	}
	s.securityLocks.change.Lock()
	defer s.securityLocks.change.Unlock()
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), securityChangeTimeout)
	defer cancel()
	host, err := s.security.Read(work)
	switch {
	case err != nil:
		return SecurityState{}, ErrUnavailable
	case !host.firewallInstalled:
		return SecurityState{}, &SecurityRefusedError{Reason: "not_installed"}
	case host.firewallRunning:
		return SecurityState{}, &SecurityRefusedError{Reason: "firewall_on"}
	}
	sshPorts, err := s.security.SSHPorts()
	if err != nil || len(sshPorts) == 0 {
		return SecurityState{}, &SecurityRefusedError{Reason: "ssh_port_unknown"}
	}
	if err := s.security.StartFirewall(work, s.openingFor(host, sshPorts)); err != nil {
		return SecurityState{}, err
	}
	// fail2ban stops with firewalld (PartOf); with blocking on it starts
	// again with its jails.
	if settings, err := s.securitySettings(); err == nil && settings.On {
		_ = s.applySettings(work, settings)
	}
	return s.securityState(context.WithoutCancel(ctx))
}

// securityAtStart finishes what a stopped broker left: an install that was
// running is marked interrupted, and the files are made to match the
// settings. With protect (the broker's --protect-signins) and nobody having
// chosen yet, blocking is turned on once, if fail2ban is installed and
// firewalld runs.
func (s *store) securityAtStart(ctx context.Context, protect bool) error {
	if s.security == nil {
		return ErrUnavailable
	}
	s.securityLocks.change.Lock()
	defer s.securityLocks.change.Unlock()
	var problems []error
	if install, err := s.securityInstall(); err != nil {
		problems = append(problems, err)
	} else if install.State == "running" {
		install.State, install.EndedAt, install.Detail = "interrupted", time.Now().UTC(), "The Panel helper stopped while dnf ran."
		if install.FirewallAbsent {
			if detail := s.keepFirewallOffAtBoot(ctx); detail != "" {
				install.Detail += " " + detail
				problems = append(problems, ErrUnavailable)
			}
		}
		problems = append(problems, s.putSecurity(securityInstallKey, install))
	}
	settings, err := s.securitySettings()
	if err != nil {
		return errors.Join(append(problems, err)...)
	}
	work, cancel := context.WithTimeout(ctx, securityChangeTimeout)
	defer cancel()
	switch {
	case !settings.Decided && protect:
		host, err := s.security.Read(work)
		if err != nil || !host.fail2banInstalled || !host.firewallRunning {
			problems = append(problems, ErrUnavailable)
			break
		}
		next := settings
		next.On, next.Decided, next.ChangedBy, next.ChangedAt = true, true, "installer", time.Now().UTC()
		problems = append(problems, s.changeSettings(work, settings, next))
	case settings.Decided:
		problems = append(problems, s.applySettings(work, settings))
	}
	return errors.Join(problems...)
}
