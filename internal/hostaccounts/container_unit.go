package hostaccounts

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"sifruno/internal/olsweb"
)

// What systemd and Podman are told for one website's app: three units, which
// root writes and which name no file of the website's as a program or an
// option, and one podman command line. Everything here is a fixed text with
// the checked values of the record in it.
//
//	sifruno-app-<uid>.service      podman, as the website's user
//	sifruno-app-<uid>.socket       the web server's way in
//	sifruno-app-web-<uid>.service  carries each connection from that socket to
//	                               the app's port inside its own network
//
// The unit files, and the command line of each process, can be read by every
// user of the server. So the environment's values are in neither (they are a
// credential of the unit), nor is olsweb.App.Name.

const (
	podmanPath     = "/usr/bin/podman"
	nsenterPath    = "/usr/bin/nsenter"
	socketProxy    = "/usr/lib/systemd/systemd-socket-proxyd"
	journalctlPath = "/usr/bin/journalctl"
	unsharePath    = "/usr/bin/unshare"
	// containerRun is podman's HOME and run directory: memory of the unit's
	// own, gone with it. So no setting in the website's home (~/.config,
	// ~/.docker) counts, and no lock or lasting mark is left on the server.
	containerRun = "/run/sifruno-app"
)

// containerBox is the account an app runs as.
type containerBox struct {
	UID      int
	Username string
	Home     string
	Limits   AccountLimits
	// EnvFile is the absolute path of the file with the environment's values.
	EnvFile string
}

// serverUserPattern is a system user's name as it can stand in a unit file.
var serverUserPattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

func containerUnit(uid int) string   { return "sifruno-app-" + strconv.Itoa(uid) + ".service" }
func containerSocket(uid int) string { return "sifruno-app-" + strconv.Itoa(uid) + ".socket" }
func containerWeb(uid int) string    { return "sifruno-app-web-" + strconv.Itoa(uid) + ".service" }

// containerApp is where the web server finds the app.
func containerApp(uid int, name string) *olsweb.App {
	return &olsweb.App{Name: name, Socket: olsweb.AppSocketDir + "/" + strconv.Itoa(uid) + ".sock"}
}

// containerLevel is the SELinux categories of one app, which keep it from
// another app's files even where file modes would let it in. Two numbers that
// no two accounts share: firstAccountID to lastAccountID over 512 is under 118.
func containerLevel(uid int) string {
	return fmt.Sprintf("s0:c%d,c%d", uid%512, 512+uid/512)
}

// podmanSandbox are the settings of every unit that runs podman, for a unit
// file and for systemd-run alike.
//
// Not NoNewPrivileges: with it SELinux refuses podman the change into its own
// domain, and the network of the container with it. Nothing can be gained
// anyway: the bounding set is empty, and inside the container podman sets
// no-new-privileges itself.
//
// /etc/subuid and /etc/subgid are hidden: with a range in them podman would
// give files to other user numbers, which no disk limit of the website counts.
func podmanSandbox(b containerBox) []string {
	uid := strconv.Itoa(b.UID)
	return []string{
		"User=" + b.Username, "Group=" + b.Username, "Slice=user-" + uid + ".slice", "UMask=0022", "WorkingDirectory=/",
		"CapabilityBoundingSet=", "AmbientCapabilities=",
		"BindReadOnlyPaths=/dev/null:/etc/subuid /dev/null:/etc/subgid",
		"TemporaryFileSystem=/dev/shm:mode=1777,size=1M " + containerRun + ":mode=0700,uid=" + uid + ",gid=" + uid + ",size=16M",
		"Environment=HOME=" + containerRun + " XDG_RUNTIME_DIR=" + containerRun + " TMPDIR=" + b.Home + "/" + containerFolder + "/tmp" +
			" CONTAINERS_CONF=/dev/null CONTAINERS_REGISTRIES_CONF=/dev/null CONTAINERS_STORAGE_CONF=/dev/null STORAGE_DRIVER=overlay",
	}
}

// podmanArgs are what each podman command starts with. ignore_chown_errors
// lets an image whose files have many owners be unpacked with one user, the
// website's, who then owns them all.
func podmanArgs(home string) []string {
	return []string{"--root", home + "/" + containerFolder + "/storage", "--runroot", containerRun + "/c", "--storage-driver", "overlay",
		"--storage-opt", "ignore_chown_errors=true", "--transient-store", "--cgroup-manager", "cgroupfs", "--events-backend", "none", "--log-level", "fatal"}
}

// podmanRun is the command that starts the app: user 0 of a namespace in
// which 0 is the website's user and there is no other, without a capability,
// on a read-only image, with one folder of its own. It publishes no port.
func podmanRun(b containerBox, s containerSettings) []string {
	args := append([]string{podmanPath}, podmanArgs(b.Home)...)
	args = append(args, "run", "--detach", "--name", "app", "--replace", "--rm", "--pull=never",
		// systemd keeps the processes and their limits; podman ends once the
		// container has started, and what that prints goes to the journal.
		"--cgroups=disabled", "--sdnotify=ignore", "--conmon-pidfile="+containerPIDFile(b.UID), "--log-driver=journald", "--no-healthcheck", "--init",
		"--user=0", "--cap-drop=all", "--security-opt=no-new-privileges", "--security-opt=label=level:"+containerLevel(b.UID),
		// Ports under 1024 in its own network, which needs no capability then.
		"--sysctl=net.ipv4.ip_unprivileged_port_start=0",
		"--read-only", "--tmpfs=/tmp:rw,nosuid,nodev,size=64m", "--shm-size=16m",
		// An image can name folders to keep outside of it. Ignored: podman would
		// keep them until the next start only, and the loss would show too late.
		"--image-volume=ignore",
		"--volume="+b.Home+"/"+containerData+":/data:Z,nosuid,nodev",
		"--env-file=${CREDENTIALS_DIRECTORY}/env", "--env=PORT="+strconv.Itoa(s.Port),
		s.ImageID)
	return append(args, s.Command...)
}

// unitWord quotes one word of an ExecStart line, so that systemd changes
// nothing in it: no specifier, no variable, no escape (systemd.service(5),
// "Command lines").
func unitWord(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`).Replace(s) + `"`
}

// containerPIDFile is where conmon, which keeps the app, writes its number for
// systemd: outside containerRun, which systemd itself cannot see.
func containerPIDFile(uid int) string {
	return "/run/sifruno-app-" + strconv.Itoa(uid) + "/pid"
}

const unitHeader = "# Written by Sifruno's account service for one website's app. Do not edit: it is written again.\n"

// containerUnits are the unit files of an app, by name. webUser is the user
// OpenLiteSpeed's workers run as, the only one but root that may open the socket.
func containerUnits(b containerBox, s containerSettings, webUser string) (map[string][]byte, error) {
	if b.UID < firstAccountID || b.UID > lastAccountID || !validUsername(b.Username) || !unitPath(b.Home) || !unitPath(b.EnvFile) || !validContainerSettings(s) || !validGivenLimits(b.Limits) || !serverUserPattern.MatchString(webUser) {
		return nil, ErrInvalid
	}
	uid := strconv.Itoa(b.UID)
	run := podmanRun(b, s)
	words := make([]string, len(run))
	for i, w := range run {
		words[i] = unitWord(w)
		if strings.HasPrefix(w, "--env-file=") {
			words[i] = w // systemd fills in ${CREDENTIALS_DIRECTORY}
		}
	}
	app := unitHeader + `[Unit]
Description=App of the website account ` + b.Username + `
Wants=network-online.target ` + containerSocket(b.UID) + ` ` + containerWeb(b.UID) + `
After=network-online.target
RequiresMountsFor=` + b.Home + ` ` + path.Dir(b.EnvFile) + `
# An app that ends at once is started again for about half an hour, then only
# by a person: Start on the website's page forgets the count.
StartLimitIntervalSec=1h
StartLimitBurst=300

[Service]
# Not Type=notify: podman sends that message from a process that ends at once.
# A busy systemd finds nobody behind it ("Cannot find unit for notify message"),
# drops it and ends an app that runs. conmon's number is in this file before
# podman ends, and systemd takes it only for a process of this unit.
Type=forking
PIDFile=` + containerPIDFile(b.UID) + `
RuntimeDirectory=sifruno-app-` + uid + `
RuntimeDirectoryMode=0700
` + strings.Join(podmanSandbox(b), "\n") + `
LoadCredential=env:` + b.EnvFile + `
# The limits of the slice again, because an app reads its own unit's: Node and
# Java size their memory by them.
MemoryMax=` + strconv.Itoa(b.Limits.MemoryMiB) + `M
CPUQuota=` + strconv.Itoa(b.Limits.CPUPercent) + `%
# podman prints the container's number here; what the app prints comes over
# conmon, and podman's errors over stderr.
StandardOutput=null
KillMode=mixed
TimeoutStartSec=120
# As long as podman stop gives a container.
TimeoutStopSec=10
Restart=always
RestartSec=5
LogRateLimitIntervalSec=30
LogRateLimitBurst=2000
# The website's owner may have deleted it over SFTP.
ExecStartPre=/usr/bin/mkdir -p -m 0700 -- ` + b.Home + `/` + containerData + `
ExecStart=` + strings.Join(words, " ") + `

[Install]
WantedBy=multi-user.target
`
	socket := unitHeader + `[Unit]
Description=Way from the web server to the app of ` + b.Username + `

[Socket]
ListenStream=` + olsweb.AppSocketDir + `/` + uid + `.sock
SocketUser=` + webUser + `
SocketGroup=root
SocketMode=0600
DirectoryMode=0755
Backlog=512
RemoveOnStop=yes
# For an app over its start limit: each waiting visitor would ask for the start
# again, without end. Over this limit the socket closes, and the app's next
# start opens it.
TriggerLimitIntervalSec=10s
TriggerLimitBurst=50
Service=` + containerWeb(b.UID) + `
`
	// The app's own process is the child of conmon, the unit's main process:
	// its network is the one to enter. nsenter needs the user namespace first,
	// where the website's user is allowed to. (read answers 1: the kernel's
	// list has no line end.)
	//
	// No Restart: the socket starts this unit again with the next visitor. With
	// one, a restart in the middle of a stop pulls the app in again (BindsTo)
	// and the stop is cancelled. Where there is no app to enter it waits a
	// second, so that visitors do not make it start in a loop.
	//
	// TimeoutStopSec is short: the proxy keeps nothing, and a process of the
	// website's user can hold it so that it does not end on SIGTERM.
	web := unitHeader + `[Unit]
Description=Carries the web server's requests to the app of ` + b.Username + `
BindsTo=` + containerUnit(b.UID) + `
After=` + containerUnit(b.UID) + ` ` + containerSocket(b.UID) + `
Requires=` + containerSocket(b.UID) + `
StartLimitIntervalSec=5min
StartLimitBurst=200

[Service]
User=` + b.Username + `
Group=` + b.Username + `
Slice=user-` + uid + `.slice
WorkingDirectory=/
CapabilityBoundingSet=
NoNewPrivileges=yes
LimitNOFILE=8192
TimeoutStopSec=5
ExecStart=/usr/bin/sh -euc 'main=$$(/usr/bin/systemctl show --property=MainPID --value ` + containerUnit(b.UID) + `); read -r app rest < /proc/$$main/task/$$main/children || test "$${app:-}" || { sleep 1; exit 1; }; exec ` + nsenterPath + ` --preserve-credentials --user --net --target "$$app" ` + socketProxy + ` 127.0.0.1:` + strconv.Itoa(s.Port) + `'
`
	return map[string][]byte{containerUnit(b.UID): []byte(app), containerSocket(b.UID): []byte(socket), containerWeb(b.UID): []byte(web)}, nil
}

// podmanOnceArgs is systemd-run's whole argument list for one podman command
// beside the app: the download, and what goes with old images. The unit ends
// when podman does, or when limit is over; its output comes back.
func podmanOnceArgs(b containerBox, unit string, limit time.Duration, command ...string) []string {
	args := []string{"--quiet", "--pipe", "--wait", "--collect", "--no-ask-password", "--unit=" + unit, "--description=Sifruno image of " + b.Username}
	for _, p := range podmanSandbox(b) {
		args = append(args, "--property="+p)
	}
	args = append(args, "--property=RuntimeMaxSec="+strconv.Itoa(int(limit/time.Second)), "--property=TimeoutStopSec=10", "--property=LimitCORE=0", "--", podmanPath)
	return append(append(args, podmanArgs(b.Home)...), command...)
}

// unitPath says whether a path can stand in a unit file as it is.
func unitPath(p string) bool {
	return path.IsAbs(p) && path.Clean(p) == p && !strings.ContainsFunc(p, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("/._-", c))
	})
}
