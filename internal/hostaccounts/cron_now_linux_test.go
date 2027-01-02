//go:build linux

package hostaccounts

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func cronNowFixture(t *testing.T, home string, job CronJob, script string) ([]string, []string) {
	t.Helper()
	r := record{Account: Account{ID: strings.Repeat("a", 32), Username: "fixtureacct", UID: 20001, GID: 20001, Home: home}}
	args, env, err := cronNowCommand(r, job, script)
	if err != nil {
		t.Fatal(err)
	}
	return args, env
}

// The whole of what root starts: the account's user and slice, the time limit
// for every process, and the command in the environment only.
func TestCronNowCommand(t *testing.T) {
	job := CronJob{Schedule: "0 3 * * *", Command: "echo s3cr3t-token"}
	args, env := cronNowFixture(t, "/home/fixtureacct", job, cronRunPath)
	name := cronRecordName(job)
	want := []string{"--quiet", "--scope", "--collect", "--no-ask-password",
		"--unit=sifruno-cronrun-20001-" + name + ".scope", "--description=sifruno cron job run now", "--slice=user-20001.slice",
		"--property=TasksMax=100", "--property=RuntimeMaxSec=900", "--property=KillMode=control-group", "--property=KillSignal=SIGKILL",
		"--", "/usr/bin/setpriv", "--reuid=20001", "--regid=20001", "--clear-groups", "--no-new-privs", "--inh-caps=-all", "--bounding-set=-all",
		"--", "/usr/bin/env", "--unset=INVOCATION_ID", "--chdir=/home/fixtureacct", "--", "/bin/sh", "/usr/local/lib/sifruno/bin/cron-run.sh", name}
	if !slices.Equal(args, want) {
		t.Fatalf("%q", args)
	}
	if !slices.Equal(env, []string{"SHELL=/bin/sh", "HOME=/home/fixtureacct", "LOGNAME=fixtureacct", "USER=fixtureacct", "PATH=/usr/bin:/bin", "MAILTO=", "c=echo s3cr3t-token"}) {
		t.Fatalf("%q", env)
	}
	for name, r := range map[string]record{
		"root": {Account: Account{ID: strings.Repeat("a", 32), Username: "fixtureacct", Home: "/home/fixtureacct"}},
		"home": {Account: Account{ID: strings.Repeat("a", 32), Username: "fixtureacct", UID: 20001, GID: 20001, Home: "relative"}},
		"gid":  {Account: Account{ID: strings.Repeat("a", 32), Username: "fixtureacct", UID: 20001, GID: 0, Home: "/home/fixtureacct"}},
	} {
		if _, _, err := cronNowCommand(r, job, cronRunPath); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// What env and the shell then do, without the programs that need root: the
// run leaves the record that a run of the schedule leaves, in the home, with
// the variables crond gives and no other.
func TestCronNowLeavesTheSameRecord(t *testing.T) {
	c := newCrondRun(t, shells(t)[firstShell(t)])
	job := CronJob{Schedule: "0 3 * * *", Command: `env | grep -v '^PWD=\|^_=\|^SHLVL=' | sort > vars; echo boom; exit 3`}
	args, env := cronNowFixture(t, c.home, job, c.script)
	at := slices.Index(args, envPath)
	rest := args[at+1:]
	rest[slices.Index(rest, cronShell)] = c.sh
	cmd := exec.Command(envPath, rest...)
	cmd.Env = append(env, "INVOCATION_ID=0000")
	if err := cmd.Run(); err == nil {
		t.Fatal("the exit code was lost")
	}
	records := c.record(t, job)
	_, _, code, output, ok := cronEnd(records.End)
	if !ok || code != 3 || output != "boom" {
		t.Fatalf("%q", records.End)
	}
	b, err := os.ReadFile(filepath.Join(c.home, "vars"))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.TrimSpace(strings.ReplaceAll(string(b), c.home, "HOME"))
	if got != "HOME=HOME\nLOGNAME=fixtureacct\nMAILTO=\nPATH=/usr/bin:/bin\nSHELL=/bin/sh\nUSER=fixtureacct" {
		t.Fatalf("variables:\n%s", got)
	}
}

func firstShell(t *testing.T) string {
	for name := range shells(t) {
		return name
	}
	return ""
}
