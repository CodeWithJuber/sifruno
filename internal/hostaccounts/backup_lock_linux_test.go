//go:build linux

package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// rcloneHello is how rclone 1.76.1 starts on its standard output, whatever
// it was asked for: the settings frame of its HTTP/2 server.
var rcloneHello = []byte("\x00\x00\x24\x04\x00\x00\x00\x00\x00\x00\x05\x00\x10\x00\x00\x00\x03\x00\x00\x00\xfa\x00\x06\x00\x10\x01\x40\x00\x01\x00\x00\x10\x00\x00\x04\x00\x10\x00\x00\x00\x09\x00\x00\x00\x01")

// openSSHSFTP is how OpenSSH's SFTP service answers a client's first packet.
var openSSHSFTP = []byte("\x00\x00\x00\x21\x02\x00\x00\x00\x03\x00\x00\x00\x13posix-rename@openssh\x00\x00\x00\x01\x31")

// fakeStorage is the storage server behind ssh. Its REST answers are those
// of rclone serve restic, with or without --append-only.
type fakeStorage struct {
	mu    sync.Mutex
	files map[string]string
	// sftp, command and rest say what each kind of request gets: "tied",
	// "open", "silent" (no answer), "dead" (ssh ends at once) or "other".
	sftp, command, rest string
	appendOnly          bool
	changes             bool   // a file can be overwritten all the same
	open                string // a folder whose files can be deleted all the same
	// answer changes one answer: "METHOD /path" to a status.
	answer map[string]int
	asked  []string
	lines  [][]string
}

func lockedStorage() *fakeStorage {
	return &fakeStorage{files: map[string]string{"/config": "config", "/snapshots/" + strings.Repeat("d", 64): "a backup", "/data/" + strings.Repeat("e", 64): "its data"},
		sftp: "tied", command: "tied", rest: "tied", appendOnly: true, answer: map[string]int{}}
}

func (f *fakeStorage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	what := r.Method + " " + r.URL.Path
	f.asked = append(f.asked, what)
	if code := f.answer[what]; code != 0 {
		w.WriteHeader(code)
		return
	}
	body, there := f.files[r.URL.Path]
	parts := strings.Split(r.URL.Path, "/")
	switch {
	case r.Method == "GET" && r.URL.Path == "/data/":
		list := []map[string]any{}
		for name, body := range f.files {
			if strings.HasPrefix(name, "/data/") {
				list = append(list, map[string]any{"name": name[6:], "size": len(body)})
			}
		}
		json.NewEncoder(w).Encode(list)
	case (r.Method == "GET" || r.Method == "HEAD") && there:
		io.WriteString(w, body)
	case r.Method == "POST" && there && f.appendOnly && !f.changes:
		w.WriteHeader(403)
	case r.Method == "POST":
		b, _ := io.ReadAll(r.Body)
		f.files[r.URL.Path] = string(b)
	// rclone refuses before it looks, except below a folder named locks.
	case r.Method == "DELETE" && f.appendOnly && parts[len(parts)-2] != "locks" && parts[1] != f.open:
		w.WriteHeader(403)
	case r.Method == "DELETE" && there:
		delete(f.files, r.URL.Path)
	default:
		w.WriteHeader(404)
	}
}

// ssh answers as the storage server does for these arguments.
func (f *fakeStorage) ssh(ctx context.Context, args []string, _ string) (*remoteLine, error) {
	f.lines = append(f.lines, args)
	here, there := net.Pipe()
	how := f.rest
	word := args[len(args)-1]
	switch {
	case word == "sftp":
		how = f.sftp
	case args[len(args)-2] == "echo":
		how = f.command
	}
	said := ""
	go func() {
		<-ctx.Done()
		here.Close()
	}()
	switch {
	case how == "dead":
		said = "ssh: connect to host backup.example.com port 22: Connection refused\n"
		there.Close()
	case how == "silent":
		go io.Copy(io.Discard, there)
	case how == "other":
		go io.Copy(io.Discard, there)
		go func() { io.WriteString(there, strings.Repeat("This account is not available.\n", 200)); there.Close() }()
	case word == lockRemoteWord:
		var protocols http.Protocols
		protocols.SetUnencryptedHTTP2(true)
		l := &oneConn{conn: make(chan net.Conn, 1), done: ctx.Done()}
		l.conn <- there
		go (&http.Server{Handler: f, Protocols: &protocols}).Serve(l)
	default:
		answer := rcloneHello
		if how == "open" {
			answer = openSSHSFTP
			if word != "sftp" {
				answer = []byte("Welcome\n" + word + "\n")
			}
		}
		go io.Copy(io.Discard, there)
		go there.Write(answer)
	}
	return &remoteLine{Reader: here, in: here, close: func() { here.Close() }, said: func() []byte { return []byte(said) }}, nil
}

type oneConn struct {
	conn chan net.Conn
	done <-chan struct{}
}

func (l *oneConn) Accept() (net.Conn, error) {
	select {
	case c := <-l.conn:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l *oneConn) Close() error   { return nil }
func (l *oneConn) Addr() net.Addr { return lineAddr{} }

func lockedTarget(t *testing.T) BackupTarget {
	target := engineTarget(t)
	target.AppendOnly = true
	return target
}

// Only when everything was refused is the storage Locked. What was not
// refused is Not locked, and anything unclear is Not known.
func TestCheckLockGivesThreeAnswers(t *testing.T) {
	for name, c := range map[string]struct {
		change     func(f *fakeStorage)
		state, why string
	}{
		"locked":                       {func(f *fakeStorage) {}, Locked, ""},
		"the key opens SFTP":           {func(f *fakeStorage) { f.sftp = "open" }, NotLocked, "sftp"},
		"the key runs commands":        {func(f *fakeStorage) { f.command = "open" }, NotLocked, "command"},
		"commands, and SFTP not known": {func(f *fakeStorage) { f.sftp, f.command = "dead", "open" }, NotLocked, "command"},
		"rclone without --append-only": {func(f *fakeStorage) { f.appendOnly = false }, NotLocked, "deleted"},
		"deletes refused, changes not": {func(f *fakeStorage) { f.changes = true }, NotLocked, "overwritten"},
		"SFTP not answered":            {func(f *fakeStorage) { f.sftp = "dead" }, LockUnknown, "connect"},
		"the command not answered":     {func(f *fakeStorage) { f.command = "dead" }, LockUnknown, "connect"},
		"the storage not reached":      {func(f *fakeStorage) { f.rest = "dead" }, LockUnknown, "connect"},
		"no shell":                     {func(f *fakeStorage) { f.sftp = "other" }, LockUnknown, "answer"},
		"the delete not understood":    {func(f *fakeStorage) { f.answer["DELETE "+lockProbe] = 500 }, LockUnknown, "answer"},
		"the file cannot be made":      {func(f *fakeStorage) { f.answer["POST "+lockProbe] = 500 }, LockUnknown, "answer"},
		"the file cannot be read":      {func(f *fakeStorage) { f.answer["GET "+lockProbe] = 500 }, LockUnknown, "answer"},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, _ := testEngine(t)
			f := lockedStorage()
			c.change(f)
			backups := maps.Clone(f.files)
			e.ssh = f.ssh
			got := e.CheckLock(context.Background(), lockedTarget(t))
			if got.State != c.state || got.Why != c.why || got.CheckedAt == nil {
				t.Fatalf("got %+v", got)
			}
			if (got.Detail != "") != (got.State != Locked) {
				t.Fatalf("detail %q", got.Detail)
			}
			// No backup was named, and none changed.
			for file, body := range backups {
				if f.files[file] != body || slices.ContainsFunc(f.asked, func(a string) bool { return strings.HasSuffix(a, " "+file) }) {
					t.Fatalf("%s was touched: %v", file, f.asked)
				}
			}
			for _, line := range f.lines {
				if line[0] != sshPath || !slices.Contains(line, "--") || slices.Contains(line, "rclone") {
					t.Fatalf("line %v", line)
				}
			}
		})
	}
}

// A folder in which the login files of the backup's user are seen is its
// home, or holds it: what this server adds there, the next sign-in could
// read. They are only looked for, by fixed names and before anything is
// written, and an answer that does not say stays Not known.
func TestCheckLockLooksForLoginFiles(t *testing.T) {
	user := lockedTarget(t).User
	for _, file := range []string{"/.ssh/authorized_keys", "/.bashrc", "/.profile", "/" + user + "/.ssh/authorized_keys", "/" + user + "/.bashrc", "/home/" + user + "/.bashrc"} {
		e, tools, _ := testEngine(t)
		f := lockedStorage()
		f.files[file] = "a login file"
		e.ssh = f.ssh
		if got := e.CheckLock(context.Background(), lockedTarget(t)); got.State != NotLocked || got.Why != "home" || !strings.Contains(got.Detail, file) {
			t.Fatalf("%s: %+v", file, got)
		}
		var failed *BackupError
		if _, _, err := e.SetTarget(context.Background(), lockedTarget(t)); !errors.As(err, &failed) || failed.Step != "not_locked" || !strings.HasPrefix(failed.Detail, "home: ") || len(tools.ran) != 0 {
			t.Fatalf("set-up with %s: %v after %d runs of restic", file, err, len(tools.ran))
		}
		for _, asked := range f.asked {
			if !strings.HasPrefix(asked, "HEAD /") {
				t.Fatalf("%s: asked %v", file, f.asked)
			}
		}
	}
	for _, code := range []int{500, 403, 301} {
		e, _, _ := testEngine(t)
		f := lockedStorage()
		f.answer["HEAD /.bashrc"] = code
		e.ssh = f.ssh
		if got := e.CheckLock(context.Background(), lockedTarget(t)); got.State != LockUnknown || got.Why != "answer" {
			t.Fatalf("%d: %+v", code, got)
		}
		// One that is seen settles it, also when another is not known.
		f.files["/"+user+"/.profile"] = "a login file"
		if got := e.CheckLock(context.Background(), lockedTarget(t)); got.State != NotLocked || got.Why != "home" {
			t.Fatalf("%d and a file: %+v", code, got)
		}
	}
}

// The check has one connection to the storage, and every request goes over
// it, however fast one follows the other. A client that asks for a second one
// would call a storage that answers "not reached", about once in 400 checks.
func TestCheckLockStaysOnItsConnection(t *testing.T) {
	e, _, _ := testEngine(t)
	for n := range 500 {
		f := lockedStorage()
		e.ssh = f.ssh
		if got := e.CheckLock(context.Background(), lockedTarget(t)); got.State != Locked {
			t.Fatalf("check %d: %+v", n, got)
		}
	}
}

// A storage where only one kind of file can be deleted is not locked, and
// the check finds it with names that belong to nothing.
func TestCheckLockAsksForEveryKindOfFile(t *testing.T) {
	for _, kind := range []string{"snapshots", "data", "index", "keys"} {
		e, _, _ := testEngine(t)
		f := lockedStorage()
		f.open = kind
		e.ssh = f.ssh
		if got := e.CheckLock(context.Background(), lockedTarget(t)); got.State != NotLocked || got.Why != "not_refused" || !strings.Contains(got.Detail, kind) {
			t.Fatalf("%s: %+v", kind, got)
		}
		if last := f.asked[len(f.asked)-1]; !strings.HasPrefix(last, "DELETE /"+kind+"/") || len(last) != len("DELETE /"+kind+"/")+64 {
			t.Fatalf("%s: asked %v", kind, f.asked)
		}
	}
}

// The second check finds the first one's file and makes no other.
func TestCheckLockLeavesOneFile(t *testing.T) {
	e, _, _ := testEngine(t)
	f := lockedStorage()
	e.ssh = f.ssh
	before := len(f.files)
	for range 3 {
		if got := e.CheckLock(context.Background(), lockedTarget(t)); got.State != Locked {
			t.Fatalf("%+v", got)
		}
	}
	if len(f.files) != before+1 || f.files[lockProbe] != lockText {
		t.Fatalf("files: %v", f.files)
	}
	// Once it is not locked, a check that could overwrite its file leaves
	// the other text, and the next one writes the first again.
	f.appendOnly = false
	f.answer["DELETE "+lockProbe] = 403
	if got := e.CheckLock(context.Background(), lockedTarget(t)); got.Why != "overwritten" {
		t.Fatalf("%+v", got)
	}
	f.appendOnly = true
	if got := e.CheckLock(context.Background(), lockedTarget(t)); got.State != Locked {
		t.Fatalf("after the lock is back: %+v", got)
	}
}

func TestCheckLockThatTakesTooLongIsNotKnown(t *testing.T) {
	for _, change := range []func(f *fakeStorage){func(f *fakeStorage) { f.sftp = "silent" }, func(f *fakeStorage) { f.command = "silent" }, func(f *fakeStorage) { f.rest = "silent" }} {
		e, _, _ := testEngine(t)
		f := lockedStorage()
		change(f)
		e.ssh = f.ssh
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		got := e.CheckLock(ctx, lockedTarget(t))
		cancel()
		if got.State != LockUnknown || got.Why != "timeout" {
			t.Fatalf("got %+v", got)
		}
	}
	e, _, _ := testEngine(t)
	e.tools = func() error { return ErrUnavailable }
	if got := e.CheckLock(context.Background(), lockedTarget(t)); got.State != LockUnknown || got.Why != "tools" {
		t.Fatalf("without ssh: %+v", got)
	}
}

// A new target is refused when it is not locked, before a repository is
// made when the key alone shows it, and nothing of it is kept.
func TestSetTargetTakesOnlyALockedStorage(t *testing.T) {
	for name, c := range map[string]struct {
		change func(f *fakeStorage)
		ran    int
		step   string
		state  string
	}{
		"locked":                       {func(f *fakeStorage) {}, 2, "", Locked},
		"the key opens SFTP":           {func(f *fakeStorage) { f.sftp = "open" }, 0, "not_locked", ""},
		"rclone without --append-only": {func(f *fakeStorage) { f.appendOnly = false }, 2, "not_locked", ""},
		"not known":                    {func(f *fakeStorage) { f.command = "dead" }, 2, "", LockUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			e, tools, _ := testEngine(t)
			f := lockedStorage()
			c.change(f)
			e.ssh = f.ssh
			_, lock, err := e.SetTarget(context.Background(), lockedTarget(t))
			var failed *BackupError
			if c.step != "" {
				if !errors.As(err, &failed) || failed.Step != c.step || failed.Detail == "" {
					t.Fatalf("got %v", err)
				}
			} else if err != nil || lock == nil || lock.State != c.state {
				t.Fatalf("got %+v %v", lock, err)
			}
			if len(tools.ran) != c.ran {
				t.Fatalf("restic ran %d times", len(tools.ran))
			}
			_, kept := os.Stat(filepath.Join(e.dir, knownHosts))
			if (kept == nil) != (c.step == "") {
				t.Fatalf("host keys: %v", kept)
			}
			for _, r := range tools.ran {
				if !slices.Equal(r.args[:2], []string{"--repo", "rclone:" + lockRemoteWord}) || !strings.HasPrefix(r.args[3], "rclone.program=/usr/bin/ssh ") || !strings.HasSuffix(r.args[3], " -- "+lockedTarget(t).Host) || r.args[5] != "rclone.args=" {
					t.Fatalf("restic got %v", r.args)
				}
			}
			for _, line := range f.lines {
				if !slices.Contains(line, "UserKnownHostsFile="+e.dir+"/"+knownHostsNext) {
					t.Fatalf("the check used other host keys: %v", line)
				}
			}
		})
	}
}

func TestOpenTargetTakesOnlyALockedStorage(t *testing.T) {
	password := strings.Repeat("P", 43)
	e, tools, _ := testEngine(t)
	tools.catConfig = 0
	f := lockedStorage()
	f.appendOnly = false
	e.ssh = f.ssh
	var failed *BackupError
	if _, err := e.OpenTarget(context.Background(), lockedTarget(t), password); !errors.As(err, &failed) || failed.Step != "not_locked" {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.dir, passwordFile)); err == nil {
		t.Fatal("the password was kept")
	}
	f.appendOnly = true
	if lock, err := e.OpenTarget(context.Background(), lockedTarget(t), password); err != nil || lock == nil || lock.State != Locked {
		t.Fatalf("got %+v %v", lock, err)
	}
	// An SFTP target is opened as before, and never asked.
	f.lines = nil
	if lock, err := e.OpenTarget(context.Background(), engineTarget(t), password); err != nil || lock != nil || len(f.lines) != 0 {
		t.Fatalf("SFTP: %+v %v %v", lock, err, f.lines)
	}
}

// A lock whose run is gone stops no backup and no list, on any storage. It goes
// before the first run since the broker started, and, when restic could not
// tell then that its run is gone, once the wait for it is over.
func TestStaleLockStopsNoBackup(t *testing.T) {
	for _, appendOnly := range []bool{true, false} {
		for _, test := range []struct {
			name  string
			after int // the unlock that takes the lock away
			want  []string
		}{
			{"at the first run", 1, []string{"unlock", "backup", "snapshots"}},
			{"after the wait", 2, []string{"unlock", "backup", "unlock", "backup", "snapshots"}},
		} {
			e, _, _ := testEngine(t)
			target := engineTarget(t)
			target.AppendOnly = appendOnly
			unlocks := 0
			var ran []string
			e.run = func(_ context.Context, c backupCommand) ([]byte, int, error) {
				what := c.args[slices.Index(c.args, "--retry-lock")+2]
				ran = append(ran, what)
				if what == "unlock" {
					unlocks++
				} else if unlocks < test.after {
					return []byte("repository is already locked"), resticLocked, nil
				}
				return nil, 0, nil
			}
			for _, what := range []string{"backup", "snapshots"} {
				if _, code, err := e.restic(context.Background(), target, knownHosts, time.Minute, nil, what); err != nil || code != 0 {
					t.Fatalf("%s, append-only %v: %s: exit %d %v", test.name, appendOnly, what, code, err)
				}
			}
			if !slices.Equal(ran, test.want) {
				t.Fatalf("%s, append-only %v: ran %v", test.name, appendOnly, ran)
			}
		}
	}
}

// A lock that somebody still holds stays, and the run says so.
func TestALiveLockIsLeftAlone(t *testing.T) {
	e, _, _ := testEngine(t)
	var ran []string
	e.run = func(_ context.Context, c backupCommand) ([]byte, int, error) {
		what := c.args[slices.Index(c.args, "--retry-lock")+2]
		ran = append(ran, what)
		if what == "unlock" {
			return nil, 0, nil
		}
		return []byte("repository is already locked"), resticLocked, nil
	}
	if _, code, err := e.restic(context.Background(), engineTarget(t), knownHosts, time.Minute, nil, "backup"); err != nil || code != resticLocked || !slices.Equal(ran, []string{"unlock", "backup", "unlock", "backup"}) {
		t.Fatalf("exit %d %v after %v", code, err, ran)
	}
}

func TestStoredCountsWhatTheStorageHolds(t *testing.T) {
	e, _, _ := testEngine(t)
	f := lockedStorage()
	e.ssh = f.ssh
	var ran []string
	e.run = func(_ context.Context, c backupCommand) ([]byte, int, error) {
		what := c.args[slices.Index(c.args, "--retry-lock")+2]
		ran = append(ran, what)
		if what == "snapshots" {
			io.WriteString(c.stdout, `[{"time":"2026-01-02T03:04:05Z","paths":["/home/a"]},{"time":"2026-01-03T03:04:05Z","paths":["/home/a"]}]`)
		}
		return nil, 0, nil
	}
	got := e.Stored(context.Background(), lockedTarget(t))
	if got == nil || got.Backups != 2 || got.Bytes != uint64(len("its data")) || got.Oldest.Format(time.DateOnly) != "2026-01-02" || got.Overdue != 0 {
		t.Fatalf("got %+v", got)
	}
	if !slices.Equal(ran, []string{"unlock", "snapshots"}) {
		t.Fatalf("ran %v", ran)
	}
	f.rest = "dead"
	if got := e.Stored(context.Background(), lockedTarget(t)); got != nil {
		t.Fatalf("a storage that was not reached: %+v", got)
	}
}

// startSSH's line ends with its time, and says what the program printed.
func TestStartSSHEnds(t *testing.T) {
	line, err := startSSH(context.Background(), []string{"/bin/sh", "-c", "echo refused >&2; exit 255"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	line.close()
	line.close()
	if got := strings.TrimSpace(string(line.said())); got != "refused" {
		t.Fatalf("said %q", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if line, err = startSSH(ctx, []string{"/bin/sleep", "60"}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, _ = io.ReadAll(line)
	line.close()
	if time.Since(start) > 10*time.Second {
		t.Fatal("the program outlived its time")
	}
}

// The whole of it against the real programs: rclone in the place of the
// storage server's side, started as its sshd would for the key.
func TestAppendOnlyStorageWithTheRealPrograms(t *testing.T) {
	restic, rclone := os.Getenv("SIFRUNO_TEST_RESTIC"), os.Getenv("SIFRUNO_TEST_RCLONE")
	if restic == "" || rclone == "" {
		t.Skip("set SIFRUNO_TEST_RESTIC and SIFRUNO_TEST_RCLONE to the programs' paths")
	}
	ctx := context.Background()
	store := t.TempDir()
	e, _, _ := testEngine(t)
	// Like the key's line, the script takes no notice of what it is asked.
	tied := t.TempDir() + "/tied"
	tie := func(limit string) {
		if err := os.WriteFile(tied, []byte("#!/bin/sh\nexec "+rclone+" serve restic --stdio "+limit+" "+store+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	tie("--append-only")
	e.ssh = func(ctx context.Context, _ []string, dir string) (*remoteLine, error) {
		return startSSH(ctx, []string{tied}, dir)
	}
	e.run = func(ctx context.Context, c backupCommand) ([]byte, int, error) {
		c.path, c.args = restic, slices.Clone(c.args)
		c.args[3] = "rclone.program=" + tied
		c.args[slices.Index(c.args, "--retry-lock")+1] = "1s"
		return runBackupCommand(ctx, c)
	}
	if _, _, err := e.Status(ctx); err != nil {
		t.Fatal(err)
	}
	target := lockedTarget(t)
	made, lock, err := e.SetTarget(ctx, target)
	if err != nil || !made || lock.State != Locked {
		t.Fatalf("set-up: %v %+v %s", made, lock, errorDetail(err))
	}
	site := t.TempDir()
	if err := os.WriteFile(site+"/index.php", []byte("<?php\n"), 0600); err != nil {
		t.Fatal(err)
	}
	restores := func(args ...string) ([]byte, int) {
		out, code, err := e.restic(ctx, target, knownHosts, time.Minute, nil, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out, code
	}
	if out, code := restores("backup", "--host", backupHost, site); code != 0 {
		t.Fatalf("backup: %d %s", code, out)
	}
	if out, code := restores("restore", "latest", "--target", t.TempDir(), "--verify"); code != 0 {
		t.Fatalf("restore: %d %s", code, out)
	}
	// The check's own file is in nobody's way.
	if out, code := restores("check", "--read-data-subset=1/1"); code != 0 || !strings.Contains(string(out), "no errors were found") {
		t.Fatalf("check: %d %s", code, out)
	}
	// A lock left behind by a run of this server that is gone.
	held := exec.Command(restic, "--repo", store, "--password-file", e.dir+"/"+passwordFile, "--limit-download", "1", "check", "--read-data")
	if err := held.Start(); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if locks, _ := os.ReadDir(store + "/locks"); len(locks) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = held.Process.Kill()
	_ = held.Wait()
	if locks, _ := os.ReadDir(store + "/locks"); len(locks) != 1 {
		t.Fatalf("%d locks were left", len(locks))
	}
	if out, code := restores("backup", "--host", backupHost, site); code != 0 {
		t.Fatalf("backup with a stale lock: %d %s", code, out)
	}
	if s := e.Stored(ctx, target); s == nil || s.Backups != 2 || s.Bytes == 0 || s.Overdue != 0 {
		t.Fatalf("stored: %+v", s)
	}
	tie("")
	if got := e.CheckLock(ctx, target); got.State != NotLocked || got.Why != "deleted" {
		t.Fatalf("without --append-only: %+v", got)
	}
}

// The same through a real sshd on this machine alone, as an ordinary process
// of an ordinary user: what the storage's side of the set-up decides is its
// key's line and its folder, and the check has to see each of them.
func TestAppendOnlyStorageOverSSH(t *testing.T) {
	restic, rclone, sshd := os.Getenv("SIFRUNO_TEST_RESTIC"), os.Getenv("SIFRUNO_TEST_RCLONE"), os.Getenv("SIFRUNO_TEST_SSHD")
	if restic == "" || rclone == "" || sshd == "" {
		t.Skip("set SIFRUNO_TEST_RESTIC, SIFRUNO_TEST_RCLONE and SIFRUNO_TEST_SSHD to the programs' paths")
	}
	// An sshd that is not root's signs in only its own user. Root runs it as
	// the one in SIFRUNO_TEST_SSH_USER, who needs a shell.
	name := os.Getenv("SIFRUNO_TEST_SSH_USER")
	who, err := user.Current()
	if name != "" {
		who, err = user.Lookup(name)
	}
	if err != nil || who.Uid == "0" {
		t.Skip("set SIFRUNO_TEST_SSH_USER to an ordinary user with a shell")
	}
	uid, _ := strconv.Atoi(who.Uid)
	gid, _ := strconv.Atoi(who.Gid)
	ctx := context.Background()
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Chmod(filepath.Dir(dir), 0755))
	folder := func(p string) string { must(os.MkdirAll(p, 0700)); must(os.Chown(p, uid, gid)); return p }
	file := func(p, text string, mode os.FileMode) {
		must(os.WriteFile(p, []byte(text), mode))
		must(os.Chown(p, uid, gid))
	}
	program, err := os.ReadFile(rclone)
	must(err)
	file(dir+"/rclone", string(program), 0755)
	// A folder of its own; a home; and a folder that holds the home.
	store, above := folder(dir+"/store"), folder(dir+"/above")
	home := folder(above + "/" + who.Username)
	folder(home + "/.ssh")
	file(home+"/.bashrc", "# the user's own\n", 0600)
	file(home+"/.ssh/authorized_keys", "# the user's own\n", 0600)

	hostKey := dir + "/host_key"
	must(exec.Command("/usr/bin/ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", hostKey).Run())
	must(os.Chown(hostKey, uid, gid))
	public, err := os.ReadFile(hostKey + ".pub")
	must(err)
	free, err := net.Listen("tcp", "127.0.0.1:0")
	must(err)
	port := free.Addr().(*net.TCPAddr).Port
	must(free.Close())
	file(dir+"/sshd_config", fmt.Sprintf("ListenAddress 127.0.0.1:%d\nHostKey %s\nPidFile none\nAuthorizedKeysFile %s/keys\nStrictModes no\nUsePAM no\nPasswordAuthentication no\nKbdInteractiveAuthentication no\nSubsystem sftp internal-sftp\n", port, hostKey, dir), 0600)
	server := exec.Command(sshd, "-D", "-e", "-f", dir+"/sshd_config")
	server.Dir = "/"
	if os.Getuid() == 0 {
		server.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
	}
	log := &strings.Builder{}
	server.Stderr = log
	must(server.Start())
	defer func() { _ = server.Process.Kill(); _ = server.Wait() }()
	for range 100 {
		if c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	e, _, _ := testEngine(t)
	e.ssh = startSSH
	e.run = func(ctx context.Context, c backupCommand) ([]byte, int, error) {
		c.path = restic
		return runBackupCommand(ctx, c)
	}
	key, _, err := e.Status(ctx)
	must(err)
	in := lockedInput()
	in.Host, in.Port, in.User, in.KnownHosts = "127.0.0.1", port, who.Username, string(public)
	target, ok := validBackupTarget(in, "admin")
	if !ok {
		t.Fatal("the target was refused")
	}
	serve := func(limit, folder string) string {
		return `restrict,command="` + dir + "/rclone serve restic --stdio " + limit + folder + `" `
	}
	for _, c := range []struct{ name, line, why string }{
		{"a key that is not tied", "", "sftp"},
		{"the user's home", serve("--append-only ", home), "home"},
		{"a folder that holds the home", serve("--append-only ", above), "home"},
		{"rclone may delete", serve("", store), "deleted"},
	} {
		file(dir+"/keys", c.line+key+"\n", 0600)
		var failed *BackupError
		if _, _, err := e.SetTarget(ctx, target); !errors.As(err, &failed) || failed.Step != "not_locked" || !strings.HasPrefix(failed.Detail, c.why+": ") {
			t.Fatalf("%s: %v %s\n%s", c.name, err, errorDetail(err), log)
		}
	}
	// Nothing was written into the home or above it.
	for p, want := range map[string]int{home: 2, above: 1} {
		if got, _ := os.ReadDir(p); len(got) != want {
			t.Fatalf("%s holds %v", p, got)
		}
	}
	file(dir+"/keys", serve("--append-only ", store)+key+"\n", 0600)
	if _, lock, err := e.SetTarget(ctx, target); err != nil || lock.State != Locked {
		t.Fatalf("a folder of its own: %+v %s\n%s", lock, errorDetail(err), log)
	}
	site := t.TempDir()
	must(os.WriteFile(site+"/index.php", []byte("<?php\n"), 0600))
	for _, args := range [][]string{{"backup", "--host", backupHost, site}, {"restore", "latest", "--target", t.TempDir(), "--verify"}} {
		if out, code, err := e.restic(ctx, target, knownHosts, time.Minute, nil, args...); err != nil || code != 0 {
			t.Fatalf("%s: %d %v %s", args[0], code, err, out)
		}
	}
	made, err := os.ReadDir(store + "/snapshots")
	if err != nil || len(made) != 1 {
		t.Fatalf("backups there: %v %v", made, err)
	}
	if out, code, err := e.restic(ctx, target, knownHosts, time.Minute, nil, "forget", made[0].Name()); err != nil || code == 0 || !strings.Contains(string(out), "403") {
		t.Fatalf("forget ended with %d: %v %s", code, err, out)
	}
	if _, err := os.Stat(store + "/snapshots/" + made[0].Name()); err != nil {
		t.Fatal("the backup is gone", err)
	}
	if got := e.Stored(ctx, target); got == nil || got.Backups != 1 {
		t.Fatalf("stored: %+v", got)
	}
	// The folder in use turns out to be a home later on.
	file(store+"/.profile", "# a login file\n", 0600)
	if got := e.CheckLock(ctx, target); got.State != NotLocked || got.Why != "home" {
		t.Fatalf("with a login file: %+v", got)
	}
	must(os.Remove(store + "/.profile"))
	if got := e.CheckLock(ctx, target); got.State != Locked {
		t.Fatalf("without it: %+v", got)
	}
	_ = server.Process.Kill()
	if got := e.CheckLock(ctx, target); got.State != LockUnknown || got.Why != "connect" {
		t.Fatalf("with sshd gone: %+v", got)
	}
}
