package hostaccounts

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// The effects of an app in a container on the server, each fixed:
//   - the broker's own files, <state>/apps/<account id>.json and
//     <account id>.env-<n> with the values of the environment: root's, 0600,
//     in a folder of root's, 0700;
//   - the three unit files of container_unit.go in /etc/systemd/system, and
//     systemctl to load, enable, start and stop them;
//   - podman through systemd-run, as the website's user in the same sandbox as
//     the app, for the download and for removing old images;
//   - mkdir, rm and unshare as the website's user, in its home;
//   - journalctl, for the lines the app wrote.

const (
	containerPulls = "sifruno-app-pull-*.service"
	// containerStartTime is over the unit's own TimeoutStartSec and
	// TimeoutStopSec together, so systemd gives up first.
	containerStartTime = 160 * time.Second
	// containerStopTime is over what systemd takes at most to stop the units
	// (TimeoutStopSec of the way in, then of the app). containerKillTime is
	// for systemd to see that everything of them was killed.
	containerStopTime = 20 * time.Second
	containerKillTime = 15 * time.Second
)

// errPodmanTime: podman's time was over, or its change was ended.
var errPodmanTime = errors.New("podman was stopped at its time limit")

// linuxContainers is the containerSystem of a server.
type linuxContainers struct {
	containerFiles
	n       *linuxSystem
	offered bool
}

// containerSystem is what the store runs apps with: nothing without the web
// operation.
func (n *linuxSystem) containerSystem() containerSystem {
	if n.webUser == "" {
		return nil
	}
	return linuxContainers{containerFiles: containerFiles{state: n.opts.StateDir}, n: n, offered: n.offersContainers}
}

func (l linuxContainers) Offered() bool { return l.offered }

// Ready says whether what an app needs is installed.
func (l linuxContainers) Ready() error {
	if l.n.webUser == "" {
		return ErrContainersOff
	}
	for _, p := range []string{podmanPath, nsenterPath, socketProxy, journalctlPath, unsharePath} {
		if _, err := trustedFile(p, false); err != nil {
			return ErrContainersOff
		}
	}
	return nil
}

// ---- The broker's files --------------------------------------------------------

// Records reads every record. One that cannot be read is named in damaged.
func (l linuxContainers) Records() (records []containerRecord, damaged []string, err error) {
	dir, err := l.folder()
	if err != nil {
		return nil, nil, err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, ErrUnavailable
	}
	for _, name := range names {
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !idPattern.MatchString(id) {
			continue
		}
		raw, meta, found, err := readAt(dir, name)
		var c containerRecord
		if err == nil && found && meta.uid == 0 && meta.mode == 0o600 {
			c, err = readContainerRecord(raw, id)
		} else if err == nil {
			err = ErrRecovery
		}
		if err != nil {
			damaged = append(damaged, id)
			continue
		}
		records = append(records, c)
	}
	return records, damaged, nil
}

func (l linuxContainers) Save(c containerRecord) error {
	raw, err := json.Marshal(c)
	if err != nil || !idPattern.MatchString(c.AccountID) {
		return ErrInvalid
	}
	dir, err := l.folder()
	if err != nil {
		return err
	}
	defer dir.Close()
	if saveIn(dir, c.AccountID+".json", append(raw, '\n')) != nil {
		return ErrUnavailable
	}
	return nil
}

// ---- The image -------------------------------------------------------------------

// asSite runs one fixed program as the website's user.
func (l linuxContainers) asSite(ctx context.Context, b containerBox, program string, args ...string) error {
	if _, err := trustedFile(program, false); err != nil || b.UID < firstAccountID || b.UID > lastAccountID {
		return ErrUnavailable
	}
	_, code, err := runBackupCommand(ctx, backupCommand{path: program, args: args, env: []string{"PATH=/usr/bin", "LANG=C", "HOME=" + b.Home}, dir: "/", uid: b.UID, gid: b.UID, limit: 5 * time.Minute})
	if err != nil || code != 0 {
		return ErrUnavailable
	}
	return nil
}

// podman runs one command of podman's as the website's user, in the sandbox
// its app has, and answers with what it printed.
func (l linuxContainers) podman(ctx context.Context, b containerBox, limit time.Duration, command ...string) (string, int, error) {
	var token [8]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", -1, ErrUnavailable
	}
	if _, err := trustedFile(systemdRun, false); err != nil {
		return "", -1, ErrUnavailable
	}
	unit := "sifruno-app-pull-" + strconv.Itoa(b.UID) + "-" + hex.EncodeToString(token[:]) + ".service"
	// A socket, not a pipe: mailCopyWire says why.
	ours, theirs, err := mailCopyWire()
	if err != nil {
		return "", -1, ErrUnavailable
	}
	defer ours.Close()
	// systemd-run ends when its unit has, which RuntimeMaxSec bounds. Killing
	// it would not end the unit, so the unit is stopped first.
	life, end := context.WithCancel(context.WithoutCancel(ctx))
	defer end()
	cmd := updateCommand(life, systemdRun, podmanOnceArgs(b, unit, limit, command...)...)
	cmd.Stdout, cmd.Stderr = theirs, theirs
	err = cmd.Start()
	theirs.Close()
	if err != nil {
		return "", -1, ErrUnavailable
	}
	stopped := context.AfterFunc(ctx, func() {
		_, _ = l.n.commandWithin(life, containerStopTime, systemctl, "stop", "--", unit)
	})
	defer stopped()
	_ = ours.SetReadDeadline(time.Now().Add(limit + 30*time.Second))
	out := &tailBuffer{}
	_, read := io.Copy(out, ours)
	if read != nil {
		_, _ = l.n.commandWithin(life, containerStopTime, systemctl, "stop", "--", unit)
		end()
	}
	err = cmd.Wait()
	var exit *exec.ExitError
	if read != nil || ctx.Err() != nil {
		return string(out.b), -1, errPodmanTime
	}
	if err != nil && !errors.As(err, &exit) {
		return string(out.b), -1, ErrUnavailable
	}
	return string(out.b), cmd.ProcessState.ExitCode(), nil
}

// Pull downloads the image a reference names now and answers with its ID.
func (l linuxContainers) Pull(ctx context.Context, b containerBox, image string) (string, error) {
	if !containerImagePattern.MatchString(image) {
		return "", ErrInvalid
	}
	own := b.Home + "/" + containerFolder
	if l.asSite(ctx, b, "/usr/bin/mkdir", "-p", "-m", "0700", "--", own, own+"/tmp", b.Home+"/"+containerData) != nil {
		return "", &ContainerError{Step: StepFolders, Detail: "mkdir, as the user " + b.Username + ": " + own + " and " + b.Home + "/" + containerData + " could not be made."}
	}
	since := time.Now()
	out, code, err := l.podman(ctx, b, containerPullTime, "pull", "--quiet", image)
	_ = l.asSite(context.WithoutCancel(ctx), b, "/usr/bin/rm", "-rf", "--", own+"/tmp")
	switch {
	case errors.Is(err, errPodmanTime), code != 0 && time.Since(since) >= containerPullTime:
		// systemd ended it when its time was over, or the broker did.
		return "", &ContainerError{Step: StepTime, Detail: containerDetail(out)}
	case err != nil:
		return "", &ContainerError{Step: StepImageDownload, Detail: "Podman could not be run."}
	case code != 0 && containerDetail(out) == "":
		return "", &ContainerError{Step: StepImageDownload, Detail: "Podman was ended before it was done, with status " + strconv.Itoa(code) + " and no word of its own: the website's limit of memory or processes may be too low for this image."}
	case code != 0:
		return "", containerFailure(out)
	}
	lines := strings.Fields(strings.TrimSpace(out))
	if len(lines) == 0 || !containerIDPattern.MatchString(lines[len(lines)-1]) {
		return "", &ContainerError{Step: StepImageDownload, Detail: containerDetail(out)}
	}
	return lines[len(lines)-1], nil
}

// KeepImage removes every image the website has but this one.
func (l linuxContainers) KeepImage(ctx context.Context, b containerBox, id string) error {
	out, code, err := l.podman(ctx, b, 2*time.Minute, "images", "--all", "--quiet", "--no-trunc")
	if err != nil || code != 0 {
		return ErrUnavailable
	}
	var old []string
	for _, line := range strings.Fields(out) {
		if have := strings.TrimPrefix(line, "sha256:"); containerIDPattern.MatchString(have) && have != id && !slices.Contains(old, have) {
			old = append(old, have)
		}
	}
	if len(old) == 0 {
		return nil
	}
	if _, code, err := l.podman(ctx, b, 5*time.Minute, append([]string{"rmi", "--"}, old...)...); err != nil || code != 0 {
		return ErrUnavailable
	}
	return nil
}

// Clear removes the image and everything podman kept beside it. rm runs as
// root of a user namespace that holds the website's user alone: an image has
// folders that even their owner may not change.
func (l linuxContainers) Clear(ctx context.Context, b containerBox) error {
	return l.asSite(ctx, b, unsharePath, "--user", "--map-root-user", "--", "/usr/bin/rm", "-rf", "--one-file-system", "--", b.Home+"/"+containerFolder)
}

// ---- The units -------------------------------------------------------------------

// Install writes the unit files and loads them. It starts and stops nothing.
func (l linuxContainers) Install(ctx context.Context, b containerBox, s containerSettings) error {
	if err := l.n.limitsUID(b.UID); err != nil {
		return err
	}
	files, err := containerUnits(b, s, l.n.webUser)
	if err != nil {
		return err
	}
	units, err := l.n.openUnitDir()
	if err != nil {
		return err
	}
	defer units.Close()
	want, changed := fileMeta{0, 0, limitsFileMode}, false
	for name, data := range files {
		if got, meta, found, err := readAt(units, name); err == nil && found && meta == want && bytes.Equal(got, data) {
			continue
		}
		if err := writeAt(units, name, data, want); err != nil {
			return err
		}
		changed = true
	}
	if !changed {
		return nil
	}
	return l.n.reloadSystemd(ctx)
}

// Start starts the app, or starts it again when it runs, and has it start
// with the server. It counts from the beginning how often the app ends.
func (l linuxContainers) Start(ctx context.Context, uid int, wait bool) error {
	if err := l.n.limitsUID(uid); err != nil {
		return err
	}
	since := time.Now()
	// enable and disable have systemd reread every unit when they are done, so
	// they get as long as a reload.
	if _, err := l.n.commandWithin(ctx, systemdReloadTimeout, systemctl, "enable", "--quiet", "--", containerUnit(uid)); err != nil {
		return err
	}
	l.forget(ctx, uid)
	args := []string{"restart", "--", containerUnit(uid)}
	if !wait {
		args = slices.Insert(args, 1, "--no-block")
	}
	if _, err := l.n.commandWithin(ctx, containerStartTime, systemctl, args...); err != nil {
		return &ContainerError{Step: StepStart, Detail: l.lastWords(ctx, uid, since)}
	}
	return nil
}

// forget has systemd forget how often the units failed: one over its start
// limit is refused until then. Units that systemd does not know are no error.
func (l linuxContainers) forget(ctx context.Context, uid int) {
	_, _, _ = l.n.commandStatus(ctx, commandTimeout, systemctl, "reset-failed", "--", containerSocket(uid), containerWeb(uid), containerUnit(uid))
}

// Stop ends the app and its way in, and keeps it from starting with the
// server. It answers when no process is left. The website's own programs
// cannot keep it from that. One of them can hold the app with ptrace: then
// SIGTERM does nothing, and after SIGKILL the app stays as a zombie until the
// program that holds it ends too. So when the units are late, others ends
// everything of the website's user.
func (l linuxContainers) Stop(ctx context.Context, uid int, others func(context.Context) error) error {
	if err := l.n.limitsUID(uid); err != nil {
		return err
	}
	// A unit without a file is not an error of stop; disable says it is.
	if _, _, err := l.n.commandStatus(ctx, systemdReloadTimeout, systemctl, "disable", "--quiet", "--", containerUnit(uid)); err != nil {
		return err
	}
	if err := stopUnits(uid, func(limit time.Duration, args ...string) (int, error) {
		_, code, err := l.n.commandStatus(ctx, limit, systemctl, args...)
		return code, err
	}, func() {
		// Whether it worked shows in whether the units stop now. Sweep has no
		// account to name.
		if others != nil {
			_ = others(ctx)
		}
	}); err != nil {
		return err
	}
	l.forget(ctx, uid)
	return nil
}

// stopUnits stops the three units with the systemctl that run is.
func stopUnits(uid int, run func(limit time.Duration, args ...string) (int, error), others func()) error {
	units := []string{"--", containerSocket(uid), containerWeb(uid), containerUnit(uid)}
	stop := func(limit time.Duration) bool {
		code, err := run(limit, append([]string{"stop"}, units...)...)
		return err == nil && (code == 0 || code == 5) // 5: not loaded
	}
	if stop(containerStopTime) {
		return nil
	}
	_, _ = run(commandTimeout, append([]string{"kill", "--signal=SIGKILL"}, units...)...)
	others()
	if stop(containerKillTime) {
		return nil
	}
	return ErrUnavailable
}

// Uninstall stops the app and removes its unit files.
func (l linuxContainers) Uninstall(ctx context.Context, uid int, others func(context.Context) error) error {
	if err := l.Stop(ctx, uid, others); err != nil {
		return err
	}
	units, err := l.n.openUnitDir()
	if err != nil {
		return err
	}
	defer units.Close()
	removed := false
	for _, name := range []string{containerUnit(uid), containerSocket(uid), containerWeb(uid)} {
		if err := unix.Unlinkat(int(units.Fd()), name, 0); err == nil {
			removed = true
		} else if !errors.Is(err, unix.ENOENT) {
			return ErrUnavailable
		}
	}
	if !removed {
		return nil
	}
	return l.n.reloadSystemd(ctx)
}

// EndDownloads ends those of an earlier broker. A download has a unit of its
// own, which goes on when the broker is gone.
func (l linuxContainers) EndDownloads(ctx context.Context) error {
	_, err := l.n.commandWithin(ctx, containerStopTime, systemctl, "stop", "--", containerPulls)
	return err
}

// Sweep removes the units of an account that has no app. held are the user
// numbers of those with one.
func (l linuxContainers) Sweep(ctx context.Context, held map[int]bool) (err error) {
	units, e := l.n.openUnitDir()
	if e != nil {
		return e
	}
	names, e := units.Readdirnames(-1)
	units.Close()
	if e != nil && !errors.Is(e, io.EOF) {
		return ErrUnavailable
	}
	for _, name := range names {
		digits, ok := strings.CutPrefix(name, "sifruno-app-")
		if !ok {
			continue
		}
		digits, _, _ = strings.Cut(strings.TrimPrefix(digits, "web-"), ".")
		uid, e := strconv.Atoi(digits)
		if e != nil || strconv.Itoa(uid) != digits || l.n.limitsUID(uid) != nil || held[uid] {
			continue
		}
		err = errors.Join(err, l.Uninstall(ctx, uid, nil))
	}
	return err
}

// ---- What it does now --------------------------------------------------------------

func (l linuxContainers) Status(ctx context.Context, uid, port int) (ContainerStatus, error) {
	if err := l.n.limitsUID(uid); err != nil {
		return ContainerStatus{}, err
	}
	out, err := l.n.command(ctx, systemctl, "show", "--timestamp=unix", "--property=ActiveState,NRestarts,ExecMainStatus,MainPID,StateChangeTimestamp", "--", containerUnit(uid))
	if err != nil {
		return ContainerStatus{}, err
	}
	status, main := readUnitStatus(out)
	if main > 0 && status.State == "running" {
		status.Ports = listeningPorts(main)
		status.Listens = slices.Contains(status.Ports, port)
	}
	return status, nil
}

// readUnitStatus reads systemctl show's lines.
func readUnitStatus(out []byte) (ContainerStatus, int) {
	v := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		name, value, _ := strings.Cut(line, "=")
		v[name] = value
	}
	number := func(s string) int { n, _ := strconv.Atoi(s); return n }
	s := ContainerStatus{Restarts: number(v["NRestarts"]), Since: int64(number(strings.TrimPrefix(v["StateChangeTimestamp"], "@")))}
	switch v["ActiveState"] {
	case "active", "reloading":
		s.State = "running"
	case "activating":
		s.State = "starting"
		if s.Restarts > 0 {
			s.State = "failing"
		}
	case "deactivating":
		s.State = "failing"
	case "failed":
		// Over the start limit of the unit: only a person starts it again.
		s.State = "given_up"
	default:
		s.State = "stopped"
	}
	if s.State != "running" {
		s.ExitStatus = number(v["ExecMainStatus"])
	}
	return s, number(v["MainPID"])
}

// listeningPorts are the TCP ports something in the container listens on and
// that 127.0.0.1 there reaches. main is conmon; its child is in the
// container's network, whose tables the kernel shows below /proc/<pid>/net.
func listeningPorts(main int) []int {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%d/children", main, main))
	if err != nil {
		return nil
	}
	children := strings.Fields(string(raw))
	if len(children) == 0 {
		return nil
	}
	own, err := os.Readlink("/proc/self/ns/net")
	theirs, err2 := os.Readlink("/proc/" + children[0] + "/ns/net")
	if err != nil || err2 != nil || own == theirs {
		return nil // never the server's own ports
	}
	var ports []int
	for _, table := range []string{"tcp", "tcp6"} {
		f, err := os.Open("/proc/" + children[0] + "/net/" + table)
		if err != nil {
			continue
		}
		ports = append(ports, readListeners(io.LimitReader(f, 4<<20))...)
		f.Close()
	}
	slices.Sort(ports)
	return slices.Compact(ports)
}

// listenAddresses are those of /proc/net/tcp and tcp6 that a connection to
// 127.0.0.1 reaches, beside 127.0.0.0/8 itself: every address, in both
// families, and 127.0.0.1 written as an IPv6 address.
var listenAddresses = []string{"00000000", "00000000000000000000000000000000", "0000000000000000FFFF00000100007F", "0000000000000000FFFF000000000000"}

func readListeners(r io.Reader) []int {
	var ports []int
	lines := bufio.NewScanner(r)
	for lines.Scan() {
		f := strings.Fields(lines.Text())
		if len(f) < 4 || f[3] != "0A" { // TCP_LISTEN
			continue
		}
		address, port, ok := strings.Cut(f[1], ":")
		if !ok || !slices.Contains(listenAddresses, address) && !(len(address) == 8 && strings.HasSuffix(address, "7F")) {
			continue
		}
		if n, err := strconv.ParseUint(port, 16, 16); err == nil && n > 0 {
			ports = append(ports, int(n))
		}
	}
	return ports
}

// Log reads the last lines the app wrote since a time: its own and podman's,
// not systemd's, which have no _SYSTEMD_UNIT of the app's.
func (l linuxContainers) Log(ctx context.Context, uid int, since time.Time, lines int) ([]ContainerLogLine, error) {
	if err := l.n.limitsUID(uid); err != nil {
		return nil, err
	}
	if _, err := trustedFile(journalctlPath, false); err != nil {
		return nil, ErrUnavailable
	}
	args := []string{"--quiet", "--no-pager", "--output=json", "--output-fields=MESSAGE", "--lines=" + strconv.Itoa(lines), fmt.Sprintf("--since=@%d.%06d", since.Unix(), since.Nanosecond()/1000), "_SYSTEMD_UNIT=" + containerUnit(uid)}
	w := &lastBytes{most: 2 << 20}
	if _, code, err := runBackupCommand(ctx, backupCommand{path: journalctlPath, args: args, env: []string{"PATH=/usr/bin", "LANG=C"}, dir: "/", limit: 30 * time.Second, stdout: w}); err != nil || code != 0 {
		return nil, ErrUnavailable
	}
	return readJournal(w.b), nil
}

// lastBytes keeps the end of what is written to it.
type lastBytes struct {
	b    []byte
	most int
}

func (w *lastBytes) Write(p []byte) (int, error) {
	w.b = append(w.b, p...)
	if over := len(w.b) - w.most; over > 0 {
		w.b = append(w.b[:0], w.b[over:]...)
	}
	return len(p), nil
}

const maxLogText = 2000

// readJournal reads journalctl's JSON lines. A message with bytes that are
// not text is a list of numbers there.
func readJournal(raw []byte) []ContainerLogLine {
	out := []ContainerLogLine{}
	for _, line := range bytes.Split(raw, []byte("\n")) {
		var entry struct {
			At      string          `json:"__REALTIME_TIMESTAMP"`
			Message json.RawMessage `json:"MESSAGE"`
		}
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		at, err := strconv.ParseInt(entry.At, 10, 64)
		if err != nil {
			continue
		}
		var text string
		if json.Unmarshal(entry.Message, &text) != nil {
			var numbers []int
			if json.Unmarshal(entry.Message, &numbers) != nil {
				continue
			}
			b := make([]byte, len(numbers))
			for i, n := range numbers {
				b[i] = byte(n)
			}
			text = string(b)
		}
		if text = plainLine(text); len(text) > maxLogText {
			text = strings.ToValidUTF8(text[:maxLogText], "") + "…"
		}
		out = append(out, ContainerLogLine{At: time.UnixMicro(at).UTC(), Text: text})
	}
	return out
}

// lastWords are the last lines of the app since a time, for an error.
func (l linuxContainers) lastWords(ctx context.Context, uid int, since time.Time) string {
	lines, err := l.Log(context.WithoutCancel(ctx), uid, since, 20)
	if err != nil {
		return ""
	}
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(line.Text + "\n")
	}
	return containerDetail(b.String())
}

// Listens waits until something listens on the port, and fails when the app
// ends before that, or when limit is over.
func (l linuxContainers) Listens(ctx context.Context, uid, port int, since time.Time, limit time.Duration) error {
	for until := time.Now().Add(limit); ; {
		status, err := l.Status(ctx, uid, port)
		if err != nil {
			return err
		}
		switch {
		case status.State != "running" || status.Restarts > 0:
			return &ContainerError{Step: StepEnded, Detail: l.lastWords(ctx, uid, since)}
		case status.Listens:
			return nil
		case time.Now().After(until):
			return &ContainerError{Step: StepPort, Ports: status.Ports, Detail: l.lastWords(ctx, uid, since)}
		}
		select {
		case <-ctx.Done():
			return ErrUnavailable
		case <-time.After(500 * time.Millisecond):
		}
	}
}
