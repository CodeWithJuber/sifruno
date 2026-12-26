package hostaccounts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"time"

	"sifruno/internal/mailcopy"
)

// mailCopyRunner runs the program sifruno-mailcopy.
type mailCopyRunner interface {
	// Run starts the program on the folder stage and gives talk its stdin
	// and stdout, which end when ctx does or limit is over. The program has
	// ended when Run returns, unless the error is errCopyRuns.
	Run(ctx context.Context, stage string, limit time.Duration, talk func(in io.WriteCloser, out io.Reader) error) error
	// Stop ends every run there is on this server.
	Stop(ctx context.Context) error
}

// errCopyRuns: the program may still run. It has no way to begin another
// batch, and systemd ends it when its time is over.
var errCopyRuns = errors.New("the mail copy program could not be stopped")

const (
	mailCopyPath = "/usr/local/lib/sifruno/bin/sifruno-mailcopy"
	// mailCopyUnits are all units of mailCopyUnitPattern, for systemctl.
	// Only one copy runs at a time, so what they name at another's start or
	// end is a leftover, or that one.
	mailCopyUnits = "sifruno-mailcopy-*.service"
	// mailCopyExit is how long the program has to end once its stdin did
	// (it takes two seconds at most).
	mailCopyExit = 5 * time.Second
)

var (
	mailCopyUnitPattern  = regexp.MustCompile(`^sifruno-mailcopy-[0-9a-f]{16}\.service$`)
	mailCopyStagePattern = regexp.MustCompile(`^(?:/[A-Za-z0-9_][A-Za-z0-9._-]*)+$`)
)

// mailCopyRunArgs is systemd-run's whole argument list: the program without
// an argument, as a user that exists only while it runs, in a box that shows
// it the stage, read-only, and lets it speak with 127.0.0.1 alone. What it
// reads was written by strangers. The key goes over its stdin, and no core
// file is written that could hold it.
//
// MemoryMax is above the program's own bound of 384 MiB (its largest run
// took 423 MiB). GOMAXPROCS keeps its threads under TasksMax on a server
// with many processors, and leaves those to the websites.
func mailCopyRunArgs(unit, stage string, limit time.Duration) ([]string, bool) {
	if !mailCopyUnitPattern.MatchString(unit) || !mailCopyStagePattern.MatchString(stage) || limit < time.Second || limit > mailCopyTimeout {
		return nil, false
	}
	return []string{"--quiet", "--pipe", "--wait", "--collect", "--no-ask-password", "--unit=" + unit, "--description=Sifruno mail copy", "--setenv=GOMAXPROCS=2",
		"--property=DynamicUser=yes", "--property=NoNewPrivileges=yes", "--property=CapabilityBoundingSet=",
		"--property=ProtectSystem=strict", "--property=ProtectHome=yes", "--property=PrivateDevices=yes",
		"--property=BindReadOnlyPaths=" + stage + ":" + mailcopy.BoxFolder, "--property=WorkingDirectory=" + mailcopy.BoxFolder,
		"--property=RestrictAddressFamilies=AF_INET", "--property=IPAddressDeny=any", "--property=IPAddressAllow=127.0.0.1",
		"--property=MemoryMax=512M", "--property=TasksMax=32", "--property=LimitCORE=0",
		"--property=RuntimeMaxSec=" + strconv.Itoa(int(limit/time.Second)), "--property=TimeoutStopSec=5",
		"--", mailCopyPath}, true
}

// mailCopyStopArgs ends the copies' units and waits until they have ended.
// systemctl does not mind that there is none (its man page, on patterns).
func mailCopyStopArgs() []string { return []string{"stop", "--", mailCopyUnits} }

// unitMailCopy is the mailCopyRunner of a server with systemd.
type unitMailCopy struct{}

func (unitMailCopy) Stop(ctx context.Context) error {
	if !rootProgram(systemctl) {
		return errCopyRuns
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// A unit that ends by itself just then is a failure too, once.
	for range 2 {
		if updateCommand(ctx, systemctl, mailCopyStopArgs()...).Run() == nil {
			return nil
		}
	}
	return errCopyRuns
}

func (u unitMailCopy) Run(ctx context.Context, stage string, limit time.Duration, talk func(io.WriteCloser, io.Reader) error) error {
	for _, program := range []string{systemdRun, systemctl, mailCopyPath} {
		if !rootProgram(program) {
			return fmt.Errorf("%w: a program is missing or not root's: %s", ErrUnavailable, program)
		}
	}
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return ErrUnavailable
	}
	args, ok := mailCopyRunArgs("sifruno-mailcopy-"+hex.EncodeToString(random[:])+".service", stage, limit)
	if !ok {
		return ErrInvalid
	}
	// systemd-run ends when its unit has. Killing it would not end the unit,
	// so that comes last.
	life, end := context.WithCancel(context.WithoutCancel(ctx))
	defer end()
	ended, err := mailCopyDialog(ctx, updateCommand(life, systemdRun, args...), limit, talk)
	if !ended && u.Stop(life) != nil {
		return errCopyRuns
	}
	return err
}

// errCopyProgram is a program that did not end as it should, with what it or
// systemd-run said of it. Neither says a name or a word of the mail.
type errCopyProgram struct {
	err  error
	said string
}

func (e *errCopyProgram) Error() string { return e.err.Error() + ": " + e.said }
func (e *errCopyProgram) Unwrap() error { return e.err }

// mailCopyDialog starts cmd and lets talk speak with it, until talk is done,
// ctx ends or limit is over. ended says that cmd ended by itself, and well.
func mailCopyDialog(ctx context.Context, cmd *exec.Cmd, limit time.Duration, talk func(io.WriteCloser, io.Reader) error) (ended bool, err error) {
	theirIn, in, err := os.Pipe()
	if err != nil {
		return true, ErrUnavailable
	}
	defer in.Close()
	out, theirOut, err := os.Pipe()
	if err != nil {
		theirIn.Close()
		return true, ErrUnavailable
	}
	defer out.Close()
	said := &tailBuffer{}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = theirIn, theirOut, said
	err = cmd.Start()
	theirIn.Close()
	theirOut.Close()
	if err != nil {
		return true, ErrUnavailable
	}
	exit := make(chan error, 1)
	go func() { exit <- cmd.Wait() }()

	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	leave := context.AfterFunc(ctx, func() { in.Close(); out.Close() })
	err = talk(in, out)
	leave()
	// Without its stdin the program ends.
	in.Close()
	out.Close()
	select {
	case failed := <-exit:
		if err != nil && ctx.Err() == nil && len(said.b) > 0 {
			err = &errCopyProgram{err, installDetail(said.b)}
		}
		return failed == nil, err
	case <-time.After(mailCopyExit):
		return false, err
	}
}
