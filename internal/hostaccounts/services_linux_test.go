package hostaccounts

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The operations run exactly these commands, by absolute path, with no
// shell and a fixed environment, for a unit of the fixed list.
func TestServiceCommandsAreExact(t *testing.T) {
	ctx := context.Background()
	dns, _ := findHostService("dns")
	web, _ := findHostService("web")
	email, _ := findHostService("email")
	env := []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C"}
	for want, cmd := range map[string]interface {
		String() string
	}{
		"/usr/bin/systemctl show --timestamp=unix --property=Id,LoadState,ActiveState,SubState,UnitFileState,ActiveEnterTimestamp,MainPID -- pdns.service stalwart.service": serviceStatesCommand(ctx, []hostService{dns, email}),
		"/usr/bin/systemctl reset-failed -- pdns.service": serviceResetCommand(ctx, dns),
		"/usr/bin/systemctl restart -- pdns.service":      serviceRestartCommand(ctx, dns),
		"/usr/local/lsws/bin/openlitespeed -t":            serviceTestCommand(ctx),
		"/usr/bin/journalctl --no-pager --quiet --output=json --lines=301 --output-fields=MESSAGE,PRIORITY,SYSLOG_IDENTIFIER,_COMM --unit=pdns.service": serviceJournalCommand(ctx, dns, false),
		// The name in the journal, which is not the one the list has.
		"/usr/bin/journalctl --no-pager --quiet --output=json --lines=301 --output-fields=MESSAGE,PRIORITY,SYSLOG_IDENTIFIER,_COMM --unit=lshttpd.service": serviceJournalCommand(ctx, web, false),
		"/usr/bin/journalctl --no-pager --quiet --output=json --lines=301 --priority=warning --unit=stalwart.service":                                      serviceJournalCommand(ctx, email, true),
		"/usr/bin/journalctl --no-pager --quiet --output=json --lines=301 --output-fields=MESSAGE,PRIORITY,SYSLOG_IDENTIFIER,_COMM --priority=warning":     serviceJournalCommand(ctx, hostService{}, true),
	} {
		if got := cmd.String(); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	if cmd := serviceRestartCommand(ctx, dns); cmd.Dir != "/" || !slices.Equal(cmd.Env, env) || cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid {
		t.Fatalf("%q %q", cmd.Dir, cmd.Env)
	}
	ssh, _ := findHostService("ssh")
	if err := newLinuxServices().Restart(ctx, ssh); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("ssh: %v", err)
	}
}

// As AlmaLinux 9's systemd 252 answers: lsws is another name of lshttpd,
// httpd came with a package and is off, and there is no stalwart.
const shownUnits = `Id=lshttpd.service
LoadState=loaded
ActiveState=active
SubState=running
UnitFileState=enabled
ActiveEnterTimestamp=@1798781139
MainPID=10547

Id=httpd.service
LoadState=loaded
ActiveState=inactive
UnitFileState=disabled
ActiveEnterTimestamp=

Id=stalwart.service
LoadState=not-found
ActiveState=inactive
UnitFileState=
ActiveEnterTimestamp=

Id=crond.service
LoadState=loaded
ActiveState=inactive
UnitFileState=enabled
ActiveEnterTimestamp=@1798766790

Id=pdns.service
LoadState=loaded
ActiveState=failed
UnitFileState=disabled
ActiveEnterTimestamp=@1798766790
`

func TestUnitStatesAreReadInOrder(t *testing.T) {
	got, err := readUnitStates([]byte(shownUnits), 5)
	if err != nil {
		t.Fatal(err)
	}
	want := []unitState{
		{id: "lshttpd.service", present: true, state: "running", since: time.Unix(1798781139, 0).UTC(), pid: 10547},
		{id: "httpd.service", state: "stopped"},
		{id: "stalwart.service"},
		{id: "crond.service", present: true, state: "stopped"},
		{id: "pdns.service", present: true, state: "failed"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%+v", got)
	}
	for _, bad := range []string{"", shownUnits + "\nId=x.service\nLoadState=loaded\n", strings.Replace(shownUnits, "ActiveState=active", "ActiveState=odd", 1), strings.Replace(shownUnits, "LoadState=loaded", "", 1)} {
		if _, err = readUnitStates([]byte(bad), 5); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%.60q: %v", bad, err)
		}
	}
}

// A service that ends by itself, and that systemd starts once more a moment
// later and again, is down all that time; one that starts is not.
func TestUnitThatCannotStartIsDown(t *testing.T) {
	for sub, want := range map[string]string{"auto-restart": "failed", "auto-restart-queued": "failed", "start": "starting", "start-pre": "starting"} {
		got, err := readUnitStates([]byte("Id=pdns.service\nLoadState=loaded\nActiveState=activating\nSubState="+sub+"\nUnitFileState=enabled\nActiveEnterTimestamp=\nMainPID=0\n"), 1)
		if err != nil || got[0].state != want || !got[0].present || got[0].pid != 0 {
			t.Errorf("%s: %+v %v", sub, got, err)
		}
	}
}

// The web server hands over to a new process. One that runs on with the
// process it had was not restarted, whatever its script answered.
func TestRestartThatKeptTheProcess(t *testing.T) {
	ran := func(pid int) unitState { return unitState{state: "running", pid: pid} }
	for _, c := range []struct {
		before, after unitState
		want          bool
	}{
		{ran(7), ran(7), true},
		{ran(7), ran(8), false},
		{unitState{state: "stopped"}, ran(8), false},
		{unitState{}, ran(7), false}, // what ran before could not be read
		{ran(7), unitState{state: "failed"}, false},
	} {
		if got := sameProcess(c.before, c.after); got != c.want {
			t.Errorf("%+v then %+v: %v", c.before, c.after, got)
		}
	}
	if !validServiceStep("kept") || validServiceStep("other") {
		t.Error("steps")
	}
}

func TestServiceLogFileLines(t *testing.T) {
	zone := time.FixedZone("", 3*3600)
	web := "cut in half\n" +
		"2027-01-01 07:13:25.198099 [INFO] [198312] Daily download QUIC.cloud whitelist IP\n" +
		"2027-01-01 07:14:00.000001 [ERROR] [198312] [config:server] bad line\r\n" +
		"   it goes on here\n\n" +
		"2027-01-01 07:15:00.5 [WARN] [198312] careful\n"
	got := parseServiceLogFile([]byte(web), false, false, zone)
	if len(got) != 4 || got[0].Level != "" || !got[0].At.Equal(time.Date(2027, 1, 1, 4, 13, 25, 198099000, time.UTC)) || got[0].Text != "[INFO] [198312] Daily download QUIC.cloud whitelist IP" ||
		got[1].Level != "error" || got[2].Level != "error" || !got[2].At.IsZero() || got[2].Text != "   it goes on here" || got[3].Level != "warning" {
		t.Fatalf("%+v", got)
	}
	if got = parseServiceLogFile([]byte(web), true, true, zone); len(got) != 3 || got[0].Level != "error" {
		t.Fatalf("%+v", got)
	}
	database := "2027-01-01  5:41:09 0 [Note] InnoDB: Buffer pool(s) load completed\n2027-01-01 15:41:09 7 [Warning] Aborted connection 7\nVersion: '10.11.19-MariaDB'\n"
	got = parseServiceLogFile([]byte(database), true, false, zone)
	if len(got) != 3 || !got[0].At.Equal(time.Date(2027, 1, 1, 2, 41, 9, 0, time.UTC)) || got[0].Text != "0 [Note] InnoDB: Buffer pool(s) load completed" || got[1].Level != "warning" || got[2].Level != "warning" {
		t.Fatalf("%+v", got)
	}
	// What a website says in the web server's log is not a level.
	if got = parseServiceLogFile([]byte("2027-01-01 07:13:25.1 [INFO] [1] "+strings.Repeat("x", 80)+" [ERROR] said the page\n"), true, true, zone); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	if got = parseServiceLogFile([]byte(strings.Repeat("line\n", 2*maxServiceLogLines)), true, false, zone); len(got) != maxServiceLogLines+1 {
		t.Fatalf("%d lines", len(got))
	}
}

func TestJournalRows(t *testing.T) {
	rows := `{"PRIORITY":"5","__REALTIME_TIMESTAMP":"1798788075712163","MESSAGE":"SMTP RCPT TO command","SYSLOG_IDENTIFIER":"stalwart","TO":"info@example.net","REMOTEIP":"192.0.2.7","SPANID":"349","_PID":"7","RESULT":"[]","PROPERTY":"(null)"}
{"PRIORITY":"4","__REALTIME_TIMESTAMP":"1798788075712164","MESSAGE":[104,105,255],"_COMM":"pdns_server"}
{"PRIORITY":"3","MESSAGE":null}
`
	got, err := parseJournal([]byte(rows), true)
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	if got[0].Text != "SMTP RCPT TO command · remoteip: 192.0.2.7 · to: info@example.net" || got[0].Level != "" || got[0].Program != "stalwart" || !got[0].At.Equal(time.UnixMicro(1798788075712163)) {
		t.Errorf("%+v", got[0])
	}
	if got[1].Text != "hi\xff" || got[1].Level != "warning" || got[1].Program != "pdns_server" {
		t.Errorf("%+v", got[1])
	}
	if got[2].Text != "(a line that is too long to show)" || got[2].Level != "error" || !got[2].At.IsZero() {
		t.Errorf("%+v", got[2])
	}
	if got, err = parseJournal([]byte(rows), false); err != nil || got[0].Text != "SMTP RCPT TO command" {
		t.Errorf("%+v %v", got, err)
	}
	if _, err = parseJournal([]byte("-- No entries --\n"), false); !errors.Is(err, ErrUnavailable) {
		t.Error(err)
	}
}

// The service's own user may own the log and its folder: a link there, or
// a second name of another user's file, is not read.
func TestServiceLogFileIsNotFollowed(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root's folders")
	}
	root, err := os.MkdirTemp("/var", "sifruno-test-")
	if err != nil {
		t.Skip("no folder of root's to use: ", err)
	}
	defer os.RemoveAll(root)
	if authority(root) != nil {
		t.Skip("/var is not root's alone here")
	}
	dir := filepath.Join(root, "db")
	log := filepath.Join(dir, "db.log")
	if raw, _, err := readServiceLogFile(log, 64); err != nil || raw != nil {
		t.Fatalf("no folder: %q %v", raw, err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Mkdir(dir, 0o750))
	must(os.Chown(dir, 4242, 4242))
	if raw, _, err := readServiceLogFile(log, 64); err != nil || raw != nil {
		t.Fatalf("no file: %q %v", raw, err)
	}
	must(os.WriteFile(log, []byte("0123456789"), 0o640))
	if _, _, err := readServiceLogFile(log, 64); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("root's file in the service's folder: %v", err)
	}
	must(os.Chown(log, 4242, 4242))
	if raw, whole, err := readServiceLogFile(log, 64); err != nil || !whole || string(raw) != "0123456789" {
		t.Fatalf("%q %v %v", raw, whole, err)
	}
	if raw, whole, err := readServiceLogFile(log, 4); err != nil || whole || string(raw) != "6789" {
		t.Fatalf("%q %v %v", raw, whole, err)
	}
	must(os.Link(log, filepath.Join(dir, "other")))
	if _, _, err := readServiceLogFile(log, 64); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a file with two names: %v", err)
	}
	must(os.Remove(log))
	must(os.Symlink("/etc/passwd", log))
	if _, _, err := readServiceLogFile(log, 64); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a link: %v", err)
	}
	must(os.Chmod(dir, 0o777))
	if _, _, err := readServiceLogFile(log, 64); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a folder anyone writes: %v", err)
	}
}

// A command's output arrives through io.Copy, which prefers a writer's ReadFrom.
func TestServiceOutputStopsAtItsLimit(t *testing.T) {
	out := &serviceOutput{limit: 10}
	n, err := io.Copy(out, struct{ io.Reader }{strings.NewReader(strings.Repeat("x", 100<<10))})
	if err == nil || n > 10 || out.kept.Len() > 10 {
		t.Fatalf("kept %d of %d bytes, %v", out.kept.Len(), n, err)
	}
}
