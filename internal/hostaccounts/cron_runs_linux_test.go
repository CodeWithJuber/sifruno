//go:build linux

package hostaccounts

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// crondRun is one way to run a job as crond 1.5.7 does (do_command.c): the
// command's "\%" made "%", a session of its own, the home as the directory,
// the five variables crond sets, standard input at its end, and standard
// output and error in one pipe that is read to its end.
type crondRun struct {
	sh, home, script string
}

// shells are the ones /bin/sh is here: bash by that name on AlmaLinux, dash
// on Debian and its like.
func shells(t *testing.T) map[string]string {
	out := map[string]string{}
	for _, name := range []string{"bash", "dash"} {
		path, e := exec.LookPath(name)
		if e != nil {
			continue
		}
		sh := filepath.Join(t.TempDir(), "sh")
		if os.Symlink(path, sh) != nil {
			t.Fatal("fixture")
		}
		out[name] = sh
	}
	if len(out) == 0 {
		t.Fatal("neither bash nor dash is here")
	}
	return out
}

func newCrondRun(t *testing.T, sh string) crondRun {
	t.Helper()
	// crond leaves the job three open files; what started this test may have
	// left it more, which a child would have too.
	for fd := 3; fd < 10; fd++ {
		unix.CloseOnExec(fd)
	}
	r := crondRun{sh: sh, home: t.TempDir(), script: filepath.Join(t.TempDir(), "cron-run.sh")}
	if os.WriteFile(r.script, bytes.ReplaceAll(cronRunScript, []byte("/bin/sh"), []byte(sh)), 0644) != nil {
		t.Fatal("fixture")
	}
	return r
}

func (c crondRun) command(command string) *exec.Cmd {
	cmd := exec.Command(c.sh, "-c", strings.ReplaceAll(command, `\%`, "%"))
	cmd.Dir = c.home
	cmd.Env = []string{"SHELL=/bin/sh", "HOME=" + c.home, "LOGNAME=fixtureacct", "USER=fixtureacct", "PATH=/usr/bin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}

// run gives what the job printed to crond and its exit code, 128 and the
// signal's number when a signal ended it, as a shell counts it.
func (c crondRun) run(t *testing.T, command string) (string, int) {
	t.Helper()
	out, e := c.command(command).CombinedOutput()
	var exit *exec.ExitError
	if e != nil && !errors.As(e, &exit) {
		t.Fatal(e)
	}
	if exit == nil {
		return string(out), 0
	}
	if ws := exit.Sys().(syscall.WaitStatus); ws.Signaled() {
		return string(out), 128 + int(ws.Signal())
	}
	return string(out), exit.ExitCode()
}

// line is the command field of the job's line in the crontab, with the
// fixture's shell and file.
func (c crondRun) line(job CronJob) string {
	line := strings.TrimSuffix(strings.TrimPrefix(string(renderCrontab([]CronJob{job})), cronFileHeader+job.Schedule+" "), "\n")
	at := strings.LastIndex(line, cronLineRun)
	return line[:at] + strings.NewReplacer(cronRunPath, c.script, "/bin/sh", c.sh).Replace(line[at:])
}

func (c crondRun) record(t *testing.T, job CronJob) cronRecord {
	t.Helper()
	out := make([]cronRecord, 1)
	homes, e := os.Open(filepath.Dir(c.home))
	if e != nil {
		t.Fatal(e)
	}
	defer homes.Close()
	readCronRecords(homes, filepath.Base(c.home), os.Getuid(), []string{cronRecordName(job)}, out)
	return out[0]
}

func (c crondRun) files(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, e := os.ReadDir(c.home)
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range entries {
		if entry.Name() != cronRunsFolder {
			b, _ := os.ReadFile(filepath.Join(c.home, entry.Name()))
			out[entry.Name()] = strings.ReplaceAll(string(b), c.home, "HOME")
		}
	}
	return out
}

// A job's line does what the command alone did: the same files, the same
// exit code to crond, the same user, folder, variables, input and open
// files. What it printed is in its record.
func TestCronLineRunsTheCommandAsBefore(t *testing.T) {
	commands := map[string]string{
		"plain":             "echo out; echo err >&2; exit 3",
		"worked":            "echo fine",
		"quotes":            `printf '<%s>' 'it'\''s' "a \"b\" \$HOME $HOME" > q; echo '"' "'" \' ; false`,
		"quotes at the end": `echo 'a' 'b'`,
		"pipes":             "printf '3\\n1\\n2\\n' | sort | tee sorted | tail -n 1; exit 1",
		"and, or":           "true && echo yes > yes; false || echo no > no; false && echo never; test -f none",
		"redirects":         "{ echo a; echo b >&2; } > both 2>&1; cat < both >> again; exec 3> three; echo c >&3; exit 9",
		"trailing comment":  "echo commented > c; exit 4 # a comment; exit 5",
		"unicode":           "echo 'سلام 😀 नमस्ते' | tee u; exit 1",
		"backslashes":       `printf 'a\\b\tc\n' | tee b; echo a\ b "\\"; exit 1`,
		"percent":           `date +\%Y > /dev/null && printf '\%s\n' x | tee p; exit 6`,
		"semicolon":         "cd /; pwd;",
		"glob and tilde":    "touch g1 g2; echo g* ~ ~/x; exit 1",
		"variables":         "f=mine c=mine d=mine r=mine; echo $f $c $d $r $0 $# > v; exit 1",
		"names of the line": "echo \"[$f$c$d$b$r$s$p]\" > names",
		"heredoc like":      "cat <<< x || echo no here string; exit 1",
		"environment":       "env | grep -v '^_=' | sort > env; pwd > pwd; id > id; umask > umask; ulimit -n > limit",
		"input at its end":  "cat > in; wc -c < in; exit 1",
		"open files":        "ls /proc/self/fd | wc -l > fds",
		"own session":       `test "$(ps -o sid= -p $$ | tr -d ' ')" = $$ && test "$(ps -o pgid= -p $$ | tr -d ' ')" = $$; echo $? > leader`,
		"broken pipe":       "trap > traps; yes | head -n 1 > first; exit 1",
		"syntax error":      "if then",
		"not found":         "/nonexistent/command --now",
		"not a program":     "/etc",
		"killed":            "echo before; kill -9 $$; echo after",
		"terminated":        "echo before; kill $$; sleep 5",
		"kills its group":   "echo before; kill 0; sleep 5",
		"exec":              "exec sh -c 'echo replaced; exit 8'",
		"output closed":     "exec >&- 2>&-; exit 2",
		"no newline":        "printf partial; exit 1",
		"background done":   "(sleep 0.2; echo late) & echo now; wait; exit 1",
	}
	for name, sh := range shells(t) {
		t.Run(name, func(t *testing.T) {
			for what, command := range commands {
				t.Run(what, func(t *testing.T) {
					job := CronJob{Schedule: "* * * * *", Command: strings.ReplaceAll(command, `\%`, "%")}
					plain, recorded := newCrondRun(t, sh), newCrondRun(t, sh)
					wantOut, wantCode := plain.run(t, command)
					out, code := recorded.run(t, strings.ReplaceAll(recorded.line(job), "%", `\%`))
					if out != "" || code != wantCode {
						t.Errorf("exit %d and %q to crond, want %d and nothing", code, out, wantCode)
					}
					got, want := recorded.files(t), plain.files(t)
					for file := range want {
						if got[file] != want[file] {
							t.Errorf("%s is\n%s\nwithout the record it is\n%s", file, got[file], want[file])
						}
					}
					if len(got) != len(want) {
						t.Errorf("files %v, want %v", got, want)
					}
					run, running := cronRunOf(recorded.record(t, job), 1, time.Now())
					if run == nil || running != "" || run.ExitCode != wantCode || (run.Result == CronWorked) != (wantCode == 0) {
						t.Fatalf("record %+v %q", run, running)
					}
					wantOut = strings.ReplaceAll(wantOut, plain.home, recorded.home)
					if wantCode == 0 {
						wantOut = ""
					}
					// A shell that names a signal ("Killed") does so in the
					// record alone: crond has no shell that waits for the job.
					if wantCode > 128 {
						if !strings.HasPrefix(run.Output, strings.TrimRight(wantOut, "\n")) || strings.Contains(run.Output, "after") {
							t.Errorf("output %q, want %q", run.Output, wantOut)
						}
					} else if run.Output != cronOutput(wantOut) {
						t.Errorf("output %q, want %q", run.Output, cronOutput(wantOut))
					}
				})
			}
		})
	}
}

// A job that counts itself, so as not to run twice, finds the same number of
// processes with its command in their arguments as under crond alone: one,
// whether or not the line finds cron_run.sh.
func TestCronLineCountsOnceInTheProcessList(t *testing.T) {
	const command = "pgrep -fc count-me-in-HOME > n; true"
	for name, sh := range shells(t) {
		t.Run(name, func(t *testing.T) {
			count := func(what string, recorded, file bool) {
				t.Helper()
				c := newCrondRun(t, sh)
				if !file && os.Remove(c.script) != nil {
					t.Fatal("fixture")
				}
				// The home's name keeps it apart from every other test's.
				line := strings.ReplaceAll(command, "HOME", filepath.Base(filepath.Dir(c.home))+filepath.Base(c.home))
				if recorded {
					line = c.line(CronJob{"* * * * *", line})
				}
				if _, code := c.run(t, line); code != 0 || c.files(t)["n"] != "1\n" {
					t.Errorf("%s: exit %d, counted %q", what, code, c.files(t)["n"])
				}
			}
			count("plain", false, true)
			count("recorded", true, true)
			count("without the file", true, false)
		})
	}
}

// Where the file is gone the command sees what it sees under crond, and no
// variable of the line.
func TestCronLineWithoutTheFileIsThePlainCommand(t *testing.T) {
	for name, sh := range shells(t) {
		t.Run(name, func(t *testing.T) {
			const command = "env | grep -v '^_=' | sort; echo $0 $# [$c]; ls /proc/self/fd | wc -l; exit 3"
			plain, c := newCrondRun(t, sh), newCrondRun(t, sh)
			if os.Remove(c.script) != nil {
				t.Fatal("fixture")
			}
			want, _ := plain.run(t, command)
			got, code := c.run(t, c.line(CronJob{"* * * * *", command}))
			if strings.ReplaceAll(got, c.home, "HOME") != strings.ReplaceAll(want, plain.home, "HOME") || code != 3 {
				t.Fatalf("exit %d, got\n%s\nwant\n%s", code, got, want)
			}
		})
	}
}

// Records of jobs that were changed or removed go when a new job first runs;
// nothing else in the folder does.
func TestCronRecordsAreBounded(t *testing.T) {
	for name, sh := range shells(t) {
		t.Run(name, func(t *testing.T) {
			c := newCrondRun(t, sh)
			folder := filepath.Join(c.home, cronRunsFolder)
			if os.Mkdir(folder, 0700) != nil || os.WriteFile(filepath.Join(folder, "notes"), nil, 0600) != nil {
				t.Fatal("fixture")
			}
			start := time.Now().Add(-1000 * time.Hour)
			file := func(i int, end string) string { return filepath.Join(folder, fmt.Sprintf("%016x", i)+end) }
			for i := range 150 {
				for _, end := range []string{".run", ".end"} {
					at := start.Add(time.Duration(i) * time.Hour)
					if os.WriteFile(file(i, end), []byte("0\n"), 0600) != nil || os.Chtimes(file(i, end), at, at) != nil {
						t.Fatal("fixture")
					}
				}
			}
			if os.Chtimes(filepath.Join(folder, "notes"), start, start) != nil {
				t.Fatal("fixture")
			}
			count := func() int { entries, _ := os.ReadDir(folder); return len(entries) }
			job := CronJob{"* * * * *", "exit 1"}
			c.run(t, c.line(job))
			exists := func(path string) bool { _, e := os.Stat(path); return e == nil }
			if count() != 201 || exists(file(0, ".run")) || !exists(file(149, ".end")) || !exists(filepath.Join(folder, "notes")) {
				t.Fatalf("%d files", count())
			}
			if run, _ := cronRunOf(c.record(t, job), 1, time.Now()); run == nil || run.ExitCode != 1 {
				t.Fatalf("the new job's record: %+v", run)
			}
		})
	}
}

// Nothing about the record may keep a job from running.
func TestCronLineRunsWithoutARecord(t *testing.T) {
	for name, sh := range shells(t) {
		for what, spoil := range map[string]func(crondRun) error{
			"no file to read":        func(c crondRun) error { return os.Remove(c.script) },
			"a file is in the way":   func(c crondRun) error { return os.WriteFile(filepath.Join(c.home, cronRunsFolder), nil, 0600) },
			"a link to nowhere":      func(c crondRun) error { return os.Symlink("/nonexistent", filepath.Join(c.home, cronRunsFolder)) },
			"a folder at both files": func(c crondRun) error { return spoilRecords(c) },
		} {
			t.Run(name+"/"+what, func(t *testing.T) {
				c := newCrondRun(t, sh)
				if e := spoil(c); e != nil {
					t.Fatal(e)
				}
				if _, code := c.run(t, c.line(CronJob{"* * * * *", "echo ran > ran; exit 7"})); code != 7 || c.files(t)["ran"] != "ran\n" {
					t.Fatalf("exit %d, files %v", code, c.files(t))
				}
			})
		}
	}
}

func spoilRecords(c crondRun) error {
	name := filepath.Join(c.home, cronRunsFolder, cronRecordName(CronJob{"* * * * *", "echo ran > ran; exit 7"}))
	return errors.Join(os.MkdirAll(name+".run", 0700), os.MkdirAll(name+".end", 0700))
}

func TestCronRecordsStaySmallAndCurrent(t *testing.T) {
	for name, sh := range shells(t) {
		t.Run(name, func(t *testing.T) {
			c := newCrondRun(t, sh)
			job := CronJob{"* * * * *", "if [ -f ok ]; then echo fine; else seq 1 100000; exit 1; fi"}
			folder := filepath.Join(c.home, cronRunsFolder)
			for range 3 {
				c.run(t, c.line(job))
			}
			run, _ := cronRunOf(c.record(t, job), 1, time.Now())
			if run == nil || run.Result != CronFailed || !strings.HasSuffix(run.Output, "99999\n100000") || strings.Count(run.Output, "\n") != maxCronOutputLines-1 {
				t.Fatalf("%+v", run)
			}
			entries, _ := os.ReadDir(folder)
			size := int64(0)
			for _, entry := range entries {
				info, _ := entry.Info()
				size += info.Size()
				if info.Mode().Perm()&0022 != 0 {
					t.Fatalf("%s is %v", entry.Name(), info.Mode())
				}
			}
			if info, e := os.Stat(folder); e != nil || info.Mode().Perm() != 0700 || len(entries) != 2 || size > maxCronRecord {
				t.Fatalf("%d files of %d bytes in %v %v", len(entries), size, info.Mode(), e)
			}
			// A short record over a long one: nothing of the old one is read.
			if os.WriteFile(filepath.Join(c.home, "ok"), nil, 0600) != nil {
				t.Fatal("fixture")
			}
			c.run(t, c.line(job))
			if run, running := cronRunOf(c.record(t, job), 1, time.Now()); run == nil || run.Result != CronWorked || run.Output != "" || running != "" {
				t.Fatalf("%+v %q", run, running)
			}
		})
	}
}

// A job that goes on is running, one whose processes are gone was stopped,
// and the end of an older run does not hide a newer one that goes on.
func TestCronRunning(t *testing.T) {
	for name, sh := range shells(t) {
		t.Run(name, func(t *testing.T) {
			c := newCrondRun(t, sh)
			// It ends by itself once the test's folder is gone.
			job := CronJob{"* * * * *", "echo started > started; while [ -f started ] && [ ! -f go ]; do sleep 0.05; done; rm go; exit 1"}
			begin := func() *exec.Cmd {
				t.Helper()
				cmd := c.command(c.line(job))
				if e := cmd.Start(); e != nil {
					t.Fatal(e)
				}
				wait(t, func() bool {
					r := c.record(t, job)
					_, running := cronRunOf(r, 1, time.Now())
					return running != "" && strings.HasPrefix(string(r.Mark), strconv.Itoa(cmd.Process.Pid)+" ")
				})
				return cmd
			}
			first := begin()
			if run, _ := cronRunOf(c.record(t, job), 1, time.Now()); run != nil {
				t.Fatalf("ended already: %+v", run)
			}
			// Starts count in seconds, so the next one starts in the next.
			time.Sleep(1100 * time.Millisecond)
			second := begin()
			if os.WriteFile(filepath.Join(c.home, "go"), nil, 0600) != nil {
				t.Fatal("fixture")
			}
			// One of the two ends; which one is up to the jobs.
			wait(t, func() bool { return len(c.record(t, job).End) > 0 })
			if os.WriteFile(filepath.Join(c.home, "go"), nil, 0600) != nil {
				t.Fatal("fixture")
			}
			_, _ = first.Process.Wait()
			_, _ = second.Process.Wait()
			if run, running := cronRunOf(c.record(t, job), 1, time.Now()); run == nil || run.Result != CronFailed || running != "" {
				t.Fatalf("both over: %+v %q", run, running)
			}
			time.Sleep(1100 * time.Millisecond)
			_ = os.Remove(filepath.Join(c.home, "go"))
			third := begin()
			// A suspend or a restart ends every process of the website.
			_ = third.Process.Kill()
			_, _ = third.Process.Wait()
			if run, running := cronRunOf(c.record(t, job), 1, time.Now()); run == nil || run.Result != CronStopped || running != "" {
				t.Fatalf("stopped: %+v %q", run, running)
			}
			if os.WriteFile(filepath.Join(c.home, "go"), nil, 0600) != nil {
				t.Fatal("fixture")
			}
		})
	}
	// A number another process took since: this test's own process did not
	// start when such a mark says.
	if cronRunning(os.Getpid(), os.Getuid(), time.Now().Add(-24*time.Hour).Unix()) || cronRunning(os.Getpid(), os.Getuid()+1, time.Now().Unix()) {
		t.Fatal("another process taken for the run")
	}
}

func wait(t *testing.T, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("waited ten seconds")
}

func TestProcessAge(t *testing.T) {
	stat := "42 (a ) b (c) S 1 42 42 0 -1 4194304 1 2 3 4 5 6 7 8 20 0 1 0 100 1 1"
	var now unix.Timespec
	if unix.ClockGettime(unix.CLOCK_BOOTTIME, &now) != nil {
		t.Fatal("clock")
	}
	if age, ok := processAge([]byte(stat)); !ok || age < time.Duration(now.Nano())-time.Second || age > time.Duration(now.Nano()) {
		t.Fatalf("%v %v", age, ok)
	}
	for _, bad := range []string{"", "42 (x", "42 (x) S 1 2", strings.Replace(stat, " 100 ", " x ", 1)} {
		if _, ok := processAge([]byte(bad)); ok {
			t.Errorf("%q has an age", bad)
		}
	}
}

// The account's user may put anything in the folder, and root reads it.
func TestCronRecordsFromAHostileHome(t *testing.T) {
	homes := t.TempDir()
	home := filepath.Join(homes, "fixtureacct")
	folder := filepath.Join(home, cronRunsFolder)
	outside := filepath.Join(homes, "outside")
	good := []byte("1700000000 1700000001 1\nsecret\n\x00")
	if os.MkdirAll(folder, 0700) != nil || os.Mkdir(outside, 0700) != nil || os.WriteFile(filepath.Join(outside, "x.end"), good, 0600) != nil {
		t.Fatal("fixture")
	}
	read := func(name string, uid int) cronRecord {
		t.Helper()
		dir, e := os.Open(homes)
		if e != nil {
			t.Fatal(e)
		}
		defer dir.Close()
		out := make([]cronRecord, 1)
		done := make(chan struct{})
		go func() { defer close(done); readCronRecords(dir, "fixtureacct", uid, []string{name}, out) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the read waits")
		}
		return out[0]
	}
	path := func(name string) string { return filepath.Join(folder, name+".end") }
	if e := errors.Join(
		os.WriteFile(path("good"), good, 0600),
		os.Symlink(filepath.Join(outside, "x.end"), path("link")),
		os.Symlink("good.end", path("near")),
		os.Link(filepath.Join(outside, "x.end"), path("hard")),
		syscall.Mkfifo(path("fifo"), 0600),
		os.Mkdir(path("folder"), 0700),
		os.WriteFile(path("big"), append(bytes.Repeat([]byte("1"), 1<<20), good...), 0600),
	); e != nil {
		t.Fatal(e)
	}
	uid := os.Getuid()
	if !bytes.Equal(read("good", uid).End, good) {
		t.Fatal("an ordinary record is not read")
	}
	if read("good", uid+1).End != nil {
		t.Error("another user's file is read")
	}
	for _, name := range []string{"link", "near", "hard", "fifo", "folder", "none"} {
		if b := read(name, uid).End; b != nil {
			t.Errorf("%s: %q", name, b)
		}
	}
	if n := len(read("big", uid).End); n != maxCronRecord {
		t.Errorf("read %d bytes of a big file", n)
	}
	// The folder itself a link.
	if os.Rename(folder, folder+"-was") != nil || os.Symlink(outside, folder) != nil {
		t.Fatal("fixture")
	}
	if read("x", uid).End != nil {
		t.Error("followed a folder that is a link")
	}
}

// Root-only: the file the lines read, as the broker writes it. Run on the dev
// VM as TestRootOnlyCrontabFile is.
func TestRootOnlyCronRunFile(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: checks the owner and mode of the installed file")
	}
	base, e := os.MkdirTemp("/var/lib", "sifruno-cron-run-test-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	n := &linuxSystem{cronRun: filepath.Join(base, "cron-run.sh")}
	if os.Chmod(base, 0755) != nil || n.cronRunInstalled() {
		t.Fatal("fixture")
	}
	check := func() {
		t.Helper()
		if e := n.InstallCronRun(); e != nil || !n.cronRunInstalled() {
			t.Fatalf("install: %v", e)
		}
		info, e := os.Lstat(n.cronRun)
		got, _ := os.ReadFile(n.cronRun)
		if e != nil || info.Mode() != 0644 || info.Sys().(*syscall.Stat_t).Uid != 0 || !bytes.Equal(got, cronRunScript) {
			t.Fatalf("%v %v", info, e)
		}
	}
	check()
	if os.WriteFile(n.cronRun, []byte("# an earlier broker's\n"), 0644) != nil || n.cronRunInstalled() {
		t.Fatal("another content taken for the broker's")
	}
	check()
	if os.Chmod(n.cronRun, 0666) != nil || n.cronRunInstalled() {
		t.Fatal("a file others may write taken for the broker's")
	}
	check()
	// A folder others may write is no place for what every website runs.
	if os.Chmod(base, 0777) != nil {
		t.Fatal("fixture")
	}
	if n.cronRunInstalled() || !errors.Is(n.InstallCronRun(), ErrUnavailable) {
		t.Fatal("a folder others may write")
	}
}
