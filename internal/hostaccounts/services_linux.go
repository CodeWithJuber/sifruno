package hostaccounts

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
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

// The Linux side of services (services.go). It runs these commands and no
// other, each by its absolute path with a fixed environment (updateCommand)
// and with a unit of the fixed list:
//
//   - `systemctl show` for what the units do now;
//   - `systemctl reset-failed`, then `systemctl restart`, of one unit;
//   - `journalctl` for the last lines of one unit, or the warnings of all;
//   - `openlitespeed -t`, the test of the web server's settings.
//
// A log a program writes itself is read straight from its file.

const (
	journalctl = "/usr/bin/journalctl"
	// serviceSettle is how long a service must go on running after its
	// restart: one of Type=simple counts as started before it has read its
	// settings.
	serviceSettle = 2 * time.Second
	// maxServiceOutput bounds what a command may say. 301 rows of the
	// journal stay far below it; journalctl leaves out a field over 4 KiB.
	maxServiceOutput = 8 << 20
	// serviceLogTail is how much of a log file's end is read, and
	// serviceProblemTail how much is searched for its problems.
	serviceLogTail     = 512 << 10
	serviceProblemTail = 4 << 20
)

// linuxServices has no state. settle is serviceSettle, or shorter in a test.
type linuxServices struct{ settle time.Duration }

func newLinuxServices() *linuxServices { return &linuxServices{settle: serviceSettle} }

// serviceOutput keeps a command's output up to its bound and fails past it. It
// has no ReadFrom, which a copy would use instead of Write.
type serviceOutput struct {
	kept  bytes.Buffer
	limit int
}

func (b *serviceOutput) Write(p []byte) (int, error) {
	if b.kept.Len()+len(p) > b.limit {
		return 0, ErrUnavailable
	}
	return b.kept.Write(p)
}

func (b *serviceOutput) Bytes() []byte { return b.kept.Bytes() }

// serviceStatesCommand, serviceResetCommand, serviceRestartCommand,
// serviceTestCommand and serviceJournalCommand are the commands, exactly.
func serviceStatesCommand(ctx context.Context, services []hostService) *exec.Cmd {
	args := []string{"show", "--timestamp=unix", "--property=Id,LoadState,ActiveState,SubState,UnitFileState,ActiveEnterTimestamp,MainPID", "--"}
	for _, s := range services {
		args = append(args, s.unit)
	}
	return updateCommand(ctx, systemctl, args...)
}

func serviceResetCommand(ctx context.Context, s hostService) *exec.Cmd {
	return updateCommand(ctx, systemctl, "reset-failed", "--", s.unit)
}

func serviceRestartCommand(ctx context.Context, s hostService) *exec.Cmd {
	return updateCommand(ctx, systemctl, "restart", "--", s.unit)
}

func serviceTestCommand(ctx context.Context) *exec.Cmd {
	return updateCommand(ctx, olsBinary, "-t")
}

func serviceJournalCommand(ctx context.Context, s hostService, problems bool) *exec.Cmd {
	args := []string{"--no-pager", "--quiet", "--output=json", "--lines=" + strconv.Itoa(maxServiceLogLines+1)}
	if !s.fields {
		args = append(args, "--output-fields=MESSAGE,PRIORITY,SYSLOG_IDENTIFIER,_COMM")
	}
	if problems {
		args = append(args, "--priority=warning")
	}
	if unit := cmp.Or(s.journal, s.unit); unit != "" {
		args = append(args, "--unit="+unit)
	}
	return updateCommand(ctx, journalctl, args...)
}

// States reads the units with one command. systemctl answers each in the
// order asked, a blank line between them.
func (l *linuxServices) States(ctx context.Context, services []hostService) ([]unitState, error) {
	if ctx == nil || len(services) == 0 || !rootProgram(systemctl) {
		return nil, ErrUnavailable
	}
	out := &serviceOutput{limit: 64 << 10}
	cmd := serviceStatesCommand(ctx, services)
	cmd.Stdout = out
	if cmd.Run() != nil {
		return nil, ErrUnavailable
	}
	return readUnitStates(out.Bytes(), len(services))
}

// readUnitStates reads systemctl show's answer about n units. A unit counts
// as one this server has when it is installed and either starts with the
// server or is not simply off: httpd or a mail server that came with a
// package and was never turned on is not.
func readUnitStates(out []byte, n int) ([]unitState, error) {
	blocks := strings.Split(strings.TrimRight(string(out), "\n"), "\n\n")
	if len(blocks) != n {
		return nil, ErrUnavailable
	}
	states := make([]unitState, 0, n)
	for _, block := range blocks {
		v := map[string]string{}
		for _, line := range strings.Split(strings.Trim(block, "\n"), "\n") {
			name, value, _ := strings.Cut(line, "=")
			v[name] = value
		}
		if v["LoadState"] == "" {
			return nil, ErrUnavailable
		}
		s := unitState{id: v["Id"]}
		if v["LoadState"] == "loaded" {
			state, ok := serviceState(v["ActiveState"], v["SubState"])
			if !ok || !validUnitName(s.id) {
				return nil, ErrUnavailable
			}
			s.state = state
			s.present = state != "stopped" || v["UnitFileState"] == "enabled" || v["UnitFileState"] == "enabled-runtime"
			if at, e := strconv.ParseInt(strings.TrimPrefix(v["ActiveEnterTimestamp"], "@"), 10, 64); e == nil && at > 0 && state == "running" {
				s.since = time.Unix(at, 0).UTC()
			}
			if pid, e := strconv.Atoi(v["MainPID"]); e == nil && pid > 0 && state == "running" {
				s.pid = pid
			}
		}
		states = append(states, s)
	}
	return states, nil
}

// TestWeb runs OpenLiteSpeed's own test of its settings and judges what is
// the server's own, as every change of a website does (olsTestPasses): a
// website whose settings it refuses is left out and stops no other.
func (l *linuxServices) TestWeb(ctx context.Context) error {
	if ctx == nil || !rootProgram(olsBinary) {
		return ErrUnavailable
	}
	out := &serviceOutput{limit: maxServiceOutput}
	cmd := serviceTestCommand(ctx)
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	var exit *exec.ExitError
	code := 0
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		return ErrUnavailable
	}
	if olsTestPasses(out.Bytes(), code, nil, nil, nil) {
		return nil
	}
	detail := "openlitespeed -t exited with status " + strconv.Itoa(code) + "."
	for _, line := range olsLines(out.Bytes()) {
		if line.isError {
			detail += " " + line.context + " " + line.text
			break
		}
	}
	return &ServiceRestartError{Step: "config", Detail: detail}
}

// Restart starts the unit again and looks once more after settle. The
// reset clears systemd's count of failed starts, past which it refuses one
// a person asks for too; that the unit has none is no error. OpenLiteSpeed
// is told to hand over to a new process, and its script answers that all is
// well also when the old one hangs and does not: that is looked at too.
func (l *linuxServices) Restart(ctx context.Context, s hostService) error {
	if ctx == nil || !s.restart || !rootProgram(systemctl) {
		return ErrUnavailable
	}
	var before unitState
	if s.id == "web" {
		if states, err := l.States(ctx, []hostService{s}); err == nil {
			before = states[0]
		}
	}
	_ = serviceResetCommand(ctx, s).Run()
	out := &tailBuffer{}
	cmd := serviceRestartCommand(ctx, s)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return &ServiceRestartError{Step: "restart", Detail: "systemctl restart " + s.unit + " did not end within " + serviceRestartTimeout.String() + ". systemd goes on with it. " + string(out.b)}
		}
		return &ServiceRestartError{Step: "restart", Detail: "systemctl restart " + s.unit + ": " + string(out.b)}
	}
	select {
	case <-ctx.Done():
	case <-time.After(l.settle):
	}
	// Its own time: the restart above is done, whatever it took.
	after, cancel := context.WithTimeout(context.WithoutCancel(ctx), serviceReadTimeout)
	defer cancel()
	states, err := l.States(after, []hostService{s})
	for range 5 {
		if err != nil || !sameProcess(before, states[0]) {
			break
		}
		time.Sleep(l.settle)
		states, err = l.States(after, []hostService{s})
	}
	if err != nil {
		return &ServiceRestartError{Step: "after", Detail: "The state of " + s.unit + " could not be read after its restart."}
	}
	if states[0].state != "running" {
		return &ServiceRestartError{Step: "after", Detail: s.unit + " started, and was " + states[0].state + " " + l.settle.String() + " later."}
	}
	if sameProcess(before, states[0]) {
		return &ServiceRestartError{Step: "kept", Detail: states[0].id + " had the main process " + strconv.Itoa(before.pid) + " before the restart and has it still. To end it: /usr/local/lsws/bin/lswsctrl stop"}
	}
	return nil
}

// sameProcess says that a service which ran before its restart runs on with
// the same main process.
func sameProcess(before, after unitState) bool {
	return before.pid > 0 && after.state == "running" && after.pid == before.pid
}

// Log reads the service's own log file where it writes one, else its
// journal.
func (l *linuxServices) Log(ctx context.Context, s hostService, problems bool) ([]ServiceLogLine, error) {
	if ctx == nil {
		return nil, ErrUnavailable
	}
	if s.file != "" {
		limit := int64(serviceLogTail)
		if problems {
			limit = serviceProblemTail
		}
		raw, whole, err := readServiceLogFile(s.file, limit)
		if err != nil {
			return nil, err
		}
		if raw != nil {
			return parseServiceLogFile(raw, whole, problems, time.Local), nil
		}
	}
	if !rootProgram(journalctl) {
		return nil, ErrUnavailable
	}
	out := &serviceOutput{limit: maxServiceOutput}
	cmd := serviceJournalCommand(ctx, s, problems)
	cmd.Stdout = out
	if cmd.Run() != nil {
		return nil, ErrUnavailable
	}
	return parseJournal(out.Bytes(), s.fields)
}

// readServiceLogFile reads at most limit bytes of the log's end; whole says
// that they are all of it. None there is nil. The file may belong to the
// service's own user, who can put anything there, so it is opened without
// following a link and must be a plain file with one name, in a folder that
// is root's or its owner's, which root's folders hold.
func readServiceLogFile(path string, limit int64) (raw []byte, whole bool, err error) {
	dir := filepath.Dir(path)
	if authority(filepath.Dir(dir)) != nil {
		return nil, false, ErrUnavailable
	}
	folder, e := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		return nil, false, nil
	}
	if e != nil {
		return nil, false, ErrUnavailable
	}
	defer unix.Close(folder)
	var of unix.Stat_t
	if unix.Fstat(folder, &of) != nil || of.Mode&0022 != 0 {
		return nil, false, ErrUnavailable
	}
	fd, e := unix.Openat(folder, filepath.Base(path), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if errors.Is(e, unix.ENOENT) {
		return nil, false, nil
	}
	if e != nil {
		return nil, false, ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return nil, false, ErrUnavailable
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink != 1 || of.Uid != 0 && st.Uid != of.Uid {
		return nil, false, ErrUnavailable
	}
	from := max(info.Size()-limit, 0)
	raw, e = io.ReadAll(io.NewSectionReader(f, from, limit))
	if e != nil {
		return nil, false, ErrUnavailable
	}
	if raw == nil {
		raw = []byte{}
	}
	return raw, from == 0, nil
}

// serviceFileTime is how OpenLiteSpeed and MariaDB begin a line, in the
// server's own time; a fraction of a second may follow, and MariaDB writes
// an hour below ten with a space before it.
const serviceFileTime = "2006-01-02 15:04:05"

// parseServiceLogFile reads the lines of a log file's end, the newest
// maxServiceLogLines+1 of them. A line without a time goes on with the one
// before it, and has its level.
func parseServiceLogFile(raw []byte, whole, problems bool, zone *time.Location) []ServiceLogLine {
	if !whole {
		// The first line is most likely cut.
		_, rest, _ := bytes.Cut(raw, []byte("\n"))
		raw = rest
	}
	var lines []ServiceLogLine
	level := ""
	for text := range strings.SplitSeq(string(raw), "\n") {
		text = strings.TrimRight(text, " \r")
		if text == "" {
			continue
		}
		line := ServiceLogLine{Text: text}
		if day, rest, ok := strings.Cut(text, " "); ok {
			clock, said, _ := strings.Cut(strings.TrimLeft(rest, " "), " ")
			if at, e := time.ParseInLocation(serviceFileTime, day+" "+clock, zone); e == nil {
				line.At, line.Text, level = at.UTC(), said, serviceFileLevel(said)
			}
		}
		line.Level = level
		if problems && line.Level == "" {
			continue
		}
		lines = append(lines, line)
	}
	if over := len(lines) - (maxServiceLogLines + 1); over > 0 {
		lines = lines[over:]
	}
	return lines
}

// serviceFileLevel finds the level in the words that begin a line: in
// OpenLiteSpeed's the first of them, in MariaDB's after the thread.
func serviceFileLevel(text string) string {
	for _, word := range strings.Fields(text[:min(len(text), 64)]) {
		switch word {
		case "[ERROR]":
			return "error"
		case "[WARN]", "[Warning]":
			return "warning"
		}
	}
	return ""
}

// journalField reads one field of a journal row: text, or the bytes of text
// that is not UTF-8, or null for one that journalctl left out as too long.
func journalField(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var numbers []int
	if json.Unmarshal(raw, &numbers) != nil {
		return ""
	}
	b := make([]byte, 0, len(numbers))
	for _, n := range numbers {
		b = append(b, byte(n))
	}
	return string(b)
}

// journalPlain are the fields of a row that say nothing about what
// happened: the message itself, the program and the numbers programs put
// beside it. What begins with "_" is the journal's own.
var journalPlain = []string{"MESSAGE", "MESSAGE_ID", "PRIORITY", "INVOCATION_ID", "CODE_FILE", "CODE_LINE", "CODE_FUNC", "ERRNO", "TID", "UNIT", "JOB_ID", "JOB_TYPE", "JOB_RESULT",
	"SPANID", "BLOBID", "CHANGEID", "DOCUMENTID", "MAILBOXID", "ACCOUNTID", "ID", "LOCALPORT", "REMOTEPORT", "FINGERPRINT"}

// maxJournalFields bounds the fields added to one line's text.
const maxJournalFields = 12

// parseJournal reads journalctl's rows, one JSON object in a line. With
// fields, a row's own fields follow its message as name: value.
func parseJournal(raw []byte, fields bool) ([]ServiceLogLine, error) {
	var lines []ServiceLogLine
	for row := range bytes.SplitSeq(raw, []byte("\n")) {
		if len(bytes.TrimSpace(row)) == 0 {
			continue
		}
		var v map[string]json.RawMessage
		if json.Unmarshal(row, &v) != nil {
			return nil, ErrUnavailable
		}
		line := ServiceLogLine{Program: journalField(v["SYSLOG_IDENTIFIER"]), Text: journalField(v["MESSAGE"])}
		if line.Program == "" {
			line.Program = journalField(v["_COMM"])
		}
		if line.Text == "" {
			line.Text = "(a line that is too long to show)"
		}
		if at, e := strconv.ParseInt(journalField(v["__REALTIME_TIMESTAMP"]), 10, 64); e == nil && at > 0 {
			line.At = time.UnixMicro(at).UTC()
		}
		if p, e := strconv.Atoi(journalField(v["PRIORITY"])); e == nil && p <= 3 {
			line.Level = "error"
		} else if e == nil && p == 4 {
			line.Level = "warning"
		}
		if fields {
			var names []string
			for name := range v {
				if !strings.HasPrefix(name, "_") && !strings.HasPrefix(name, "SYSLOG_") && !slices.Contains(journalPlain, name) {
					names = append(names, name)
				}
			}
			slices.Sort(names)
			for _, name := range names[:min(len(names), maxJournalFields)] {
				if value := strings.TrimSpace(journalField(v[name])); value != "" && value != "[]" && value != "(null)" {
					line.Text += " · " + strings.ToLower(name) + ": " + value
				}
			}
		}
		lines = append(lines, line)
	}
	return lines, nil
}

var _ servicesSystem = (*linuxServices)(nil)
