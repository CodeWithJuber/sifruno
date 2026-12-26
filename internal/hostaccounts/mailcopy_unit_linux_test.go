package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/mailcopy"
)

// systemd-run's arguments, whole: they are the box around the program that
// reads what strangers wrote.
func TestMailCopyUnitArguments(t *testing.T) {
	const unit = "sifruno-mailcopy-0123456789abcdef.service"
	const stage = "/var/lib/sifruno-broker/mailmove/0a1b/info/stage"
	got, ok := mailCopyRunArgs(unit, stage, 90*time.Second)
	want := strings.Split(`--quiet
--pipe
--wait
--collect
--no-ask-password
--unit=sifruno-mailcopy-0123456789abcdef.service
--description=Sifruno mail copy
--setenv=GOMAXPROCS=2
--property=DynamicUser=yes
--property=NoNewPrivileges=yes
--property=CapabilityBoundingSet=
--property=ProtectSystem=strict
--property=ProtectHome=yes
--property=PrivateDevices=yes
--property=BindReadOnlyPaths=/var/lib/sifruno-broker/mailmove/0a1b/info/stage:/run/sifruno-mail
--property=WorkingDirectory=/run/sifruno-mail
--property=RestrictAddressFamilies=AF_INET
--property=IPAddressDeny=any
--property=IPAddressAllow=127.0.0.1
--property=MemoryMax=512M
--property=TasksMax=32
--property=LimitCORE=0
--property=RuntimeMaxSec=90
--property=TimeoutStopSec=5
--
/usr/local/lib/sifruno/bin/sifruno-mailcopy`, "\n")
	if !ok || !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	for _, unit := range []string{"", "sshd.service", "sifruno-mailcopy-.service", "sifruno-mailcopy-0123456789abcdeg.service", "sifruno-mailcopy-0123456789abcdef", unit + "\n", "-" + unit} {
		if _, ok := mailCopyRunArgs(unit, stage, time.Minute); ok {
			t.Errorf("the unit %q is taken", unit)
		}
	}
	// A colon or a space would be more than one path to systemd.
	for _, stage := range []string{"", "/", "stage", "/a/../b", "/a:/etc", "/a b", "/a/%h", "/a\n", "/a//b", "/a/"} {
		if _, ok := mailCopyRunArgs(unit, stage, time.Minute); ok {
			t.Errorf("the stage %q is taken", stage)
		}
	}
	for _, limit := range []time.Duration{0, -time.Second, time.Second - 1, mailCopyTimeout + 1} {
		if _, ok := mailCopyRunArgs(unit, stage, limit); ok {
			t.Errorf("the limit %v is taken", limit)
		}
	}
	if got := mailCopyStopArgs(); !slices.Equal(got, []string{"stop", "--", "sifruno-mailcopy-*.service"}) {
		t.Errorf("%q", got)
	}
}

// Whatever the program does, the broker is done with it in time and knows
// whether it ended.
func TestMailCopyDialogEnds(t *testing.T) {
	// As mailcopy's dialog does: a program that has ended before it was told
	// anything fails the write, a moment later the read.
	read := func(in io.WriteCloser, out io.Reader) error {
		if _, err := io.WriteString(in, "hello\n"); err != nil {
			return mailcopy.ErrEnded
		}
		if b, _ := io.ReadAll(out); string(b) != "hello\n" {
			return mailcopy.ErrEnded
		}
		return nil
	}
	life, end := context.WithCancel(context.Background())
	defer end()
	sh := func(script string) *exec.Cmd { return exec.CommandContext(life, "/bin/sh", "-c", script) }
	if ended, err := mailCopyDialog(life, sh("read a; echo $a"), time.Minute, read); !ended || err != nil {
		t.Error(ended, err)
	}
	// systemd takes no pipe from a service under SELinux (mailCopyWire).
	files := func(_ io.WriteCloser, out io.Reader) error {
		if b, _ := io.ReadAll(out); strings.Count(string(b), "socket:[") != 3 {
			return fmt.Errorf("the program's standard files are %q", b)
		}
		return nil
	}
	if ended, err := mailCopyDialog(life, sh("for f in 0 1 2; do readlink /proc/$$/fd/$f; done"), time.Minute, files); !ended || err != nil {
		t.Error(ended, err)
	}
	var program *errCopyProgram
	ended, err := mailCopyDialog(life, sh("echo 'Failed to start' >&2; exit 1"), time.Minute, read)
	if ended || !errors.Is(err, mailcopy.ErrEnded) || !errors.As(err, &program) || program.said != "Failed to start" {
		t.Error(ended, err)
	}
	if ended, err := mailCopyDialog(life, exec.Command("/nowhere/program"), time.Minute, read); !ended || err != ErrUnavailable {
		t.Error("a program that is not there: ", ended, err)
	}
	// It says nothing, until its time is over; without its stdin it ends.
	began := time.Now()
	if ended, err := mailCopyDialog(life, sh("exec cat >/dev/null"), 300*time.Millisecond, read); !ended || err != mailcopy.ErrEnded || time.Since(began) > 2*time.Second {
		t.Error(ended, err, time.Since(began))
	}
	// It does not mind that either: systemd has to end it.
	ctx, cancel := context.WithCancel(life)
	time.AfterFunc(100*time.Millisecond, cancel)
	began = time.Now()
	if ended, err := mailCopyDialog(ctx, sh("exec sleep 60 <&-"), time.Minute, read); ended || err != mailcopy.ErrEnded || time.Since(began) > mailCopyExit+2*time.Second {
		t.Error(ended, err, time.Since(began))
	}
}
