//go:build linux

package hostaccounts

import (
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The native side of Run now. The job runs in a transient scope of its own in
// the account's user slice: it is not in the broker's service, so a restart of
// the broker leaves it running, and systemd ends it at CronNowLimit on its
// own. The unit's name is made of the account and the job, so systemd itself
// holds at most one of each.

const (
	// cronShell is what crond starts a job with.
	cronShell = "/bin/sh"
	// accountProcesses is the installer's pam_limits line for nproc, which a
	// job of crond gets through PAM (install.sh, 90-sifruno-accounts.conf).
	accountProcesses = 4096
	// cronNowStartWait is how long the start may take until the job's shell
	// runs as the account, and cronNowMarkWait how much longer the broker
	// waits for the run's mark, so that the answer shows it running.
	cronNowStartWait = 5 * time.Second
	cronNowMarkWait  = time.Second
)

func cronNowUnit(uid int, job string) string {
	return "sifruno-cronrun-" + strconv.Itoa(uid) + "-" + job + ".scope"
}

// cronNowCommand is systemd-run's whole argument list and environment for one
// run. The user, the slice with the plan's limits and no supplementary group
// are as under crond; no_new_privs and the empty capability sets are as a
// site step has them, so a setuid program gives the run nothing.
//
// The environment is the whole of the run's, and what crond gives a job of the
// panel's crontab: its five variables and MAILTO. The command is in c, as the
// crontab's line hands it to cron_run.sh, and in no program's arguments but
// its own shell's, which other websites' users could read. env enters the home
// as the account's user, as crond does, so root follows no path in it.
func cronNowCommand(r record, job CronJob, script string) (args, env []string, err error) {
	uid, a, limits := r.Account.UID, r.Account, recordLimits(r)
	if !validLimitUID(uid) || a.GID != uid || !validLimits(limits) || !validUsername(a.Username) || !cleanAbsolute(a.Home) ||
		!cleanAbsolute(script) || storedCronJobProblem(job) != "" {
		return nil, nil, ErrInvalid
	}
	id, name := strconv.Itoa(uid), cronRecordName(job)
	args = []string{
		"--quiet", "--scope", "--collect", "--no-ask-password",
		"--unit=" + cronNowUnit(uid, name),
		"--description=sifruno cron job run now",
		"--slice=user-" + id + ".slice",
		"--property=TasksMax=" + strconv.Itoa(limits.Processes),
		"--property=RuntimeMaxSec=" + strconv.Itoa(int(CronNowLimit/time.Second)),
		"--property=KillMode=control-group",
		"--property=KillSignal=SIGKILL",
		"--", setprivPath,
		"--reuid=" + id, "--regid=" + id, "--clear-groups",
		"--no-new-privs", "--inh-caps=-all", "--bounding-set=-all",
		// systemd-run adds INVOCATION_ID to what a scope gets.
		"--", envPath, "--unset=INVOCATION_ID", "--chdir=" + a.Home, "--",
		cronShell, script, name,
	}
	env = []string{
		"SHELL=" + cronShell,
		"HOME=" + a.Home,
		"LOGNAME=" + a.Username,
		"USER=" + a.Username,
		"PATH=/usr/bin:/bin",
		"MAILTO=",
		"c=" + job.Command,
	}
	return args, env, nil
}

// CronNowRunning asks systemd whether the job's scope is there.
func (n *linuxSystem) CronNowRunning(ctx context.Context, r record, name string) (bool, error) {
	if !validLimitUID(r.Account.UID) || !cronNowJobPattern(name) {
		return false, ErrInvalid
	}
	out, code, e := n.commandStatus(ctx, siteStopTimeout, systemctl, "show", "--property=ActiveState", "--value", cronNowUnit(r.Account.UID, name))
	if e != nil || code != 0 {
		return false, ErrUnavailable
	}
	// A unit that systemd does not have is inactive too.
	state := strings.TrimSpace(string(out))
	return state != "inactive" && state != "failed", nil
}

// StartCronNow starts the run and returns once its shell is the account's, so
// that a suspend which follows ends it. It waits for nothing more of the job.
func (n *linuxSystem) StartCronNow(ctx context.Context, r record, job CronJob) error {
	if ctx.Err() != nil || n.limitsUID(r.Account.UID) != nil || !n.pinned(systemdRun, setprivPath, envPath) {
		return ErrUnavailable
	}
	args, env, e := cronNowCommand(r, job, n.cronRun)
	if e != nil {
		return ErrUnavailable
	}
	cmd := exec.Command(systemdRun, args...)
	cmd.Dir, cmd.Env = "/", env
	// A session of its own, as crond gives a job, and no file of the
	// broker's: the three standard ones are /dev/null, and what the broker
	// was itself started with is marked here. No parent-death signal: the
	// job goes on when the broker is restarted.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if unix.CloseRange(3, math.MaxUint32, unix.CLOSE_RANGE_CLOEXEC) != nil {
		return ErrUnavailable
	}
	started := time.Now().Unix()
	if cmd.Start() != nil {
		return ErrUnavailable
	}
	// The program is still systemd-run here; what it becomes inherits these.
	for resource, limit := range map[int]uint64{unix.RLIMIT_NPROC: accountProcesses, unix.RLIMIT_CORE: 0} {
		if e := unix.Prlimit(cmd.Process.Pid, resource, &unix.Rlimit{Cur: limit, Max: limit}, nil); e != nil && !errors.Is(e, unix.ESRCH) {
			cmd.Process.Kill()
			cmd.Wait()
			return ErrUnavailable
		}
	}
	over := make(chan struct{})
	go func() {
		_ = cmd.Wait() // how the job ended is in its record
		close(over)
	}()
	return n.awaitCronNow(r, cronRecordName(job), cmd.Process, started, over)
}

// awaitCronNow waits until the run is there: its process is the account's and
// has left its mark, or it is over already and has left its record. A process
// that is over with neither did not start the job.
func (n *linuxSystem) awaitCronNow(r record, name string, process *os.Process, started int64, over <-chan struct{}) error {
	deadline := time.Now().Add(cronNowStartWait)
	var switched time.Time
	recorded := func() (marked, ended bool) {
		records, _ := n.CronRecords(r.Account, []string{name})
		pid, _, ok := cronMark(records[0].Mark)
		from, _, _, _, whole := cronEnd(records[0].End)
		return ok && pid == process.Pid, whole && from >= started
	}
	for {
		select {
		case <-over:
			// A run that ended takes its mark away and leaves the end.
			if marked, ended := recorded(); marked || ended {
				return nil
			}
			return ErrUnavailable
		case <-time.After(20 * time.Millisecond):
		}
		if switched.IsZero() {
			if status, e := readProcStatus("/proc/" + strconv.Itoa(process.Pid) + "/status"); e == nil {
				if ids, ok := statusUIDs(status); ok && int(ids[0]) == r.Account.UID {
					switched = time.Now()
				}
			}
		}
		if !switched.IsZero() {
			if marked, _ := recorded(); marked || time.Since(switched) >= cronNowMarkWait {
				return nil
			}
			continue
		}
		if time.Now().After(deadline) {
			// Still root's: systemd has not answered systemd-run.
			_ = process.Kill()
			<-over
			return ErrUnavailable
		}
	}
}
