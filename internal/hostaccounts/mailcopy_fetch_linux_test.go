package hostaccounts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"sifruno/internal/mailcopy"
)

var testOld = oldMailbox{user: "fixtureacct", home: "/home/fixtureacct", domain: "fixture.test", name: "info"}

// Both commands, whole. The old server's rsync runs as the account.
func TestMailRsyncArguments(t *testing.T) {
	list, ok := mailListArgs("ssh -x", "source.example.test", testOld)
	want := []string{"--rsh=ssh -x", "--rsync-path=/usr/sbin/runuser -u fixtureacct -- /usr/bin/rsync", "--list-only", "-r", "-8", "--one-file-system", "--exclude=tmp", "--timeout=300",
		"--", "source.example.test:/home/fixtureacct/mail/fixture.test/info/"}
	if !ok || !slices.Equal(list, want) {
		t.Errorf("%q", list)
	}
	fetch, ok := mailFetchArgs("ssh -x", "source.example.test", testOld, "/s/round", "/s/files")
	want = []string{"--rsh=ssh -x", "--rsync-path=/usr/sbin/runuser -u fixtureacct -- /usr/bin/rsync", "-t", "--no-links", "--no-specials", "--no-devices", "--chmod=D755,F644",
		"--max-size=52428800", "--from0", "--files-from=/s/round", "--timeout=300", "--", "source.example.test:/home/fixtureacct/mail/fixture.test/info/", "/s/files/"}
	if !ok || !slices.Equal(fetch, want) {
		t.Errorf("%q", fetch)
	}
	for name, change := range map[string]func(o *oldMailbox, host *string){
		"root":                 func(o *oldMailbox, _ *string) { o.user, o.home = "root;id", "/root;id" },
		"another's home":       func(o *oldMailbox, _ *string) { o.home = "/home/other" },
		"a home with a step":   func(o *oldMailbox, _ *string) { o.home = "/home/../fixtureacct" },
		"a home with a space":  func(o *oldMailbox, _ *string) { o.home = "/home/a b/fixtureacct" },
		"a relative home":      func(o *oldMailbox, _ *string) { o.home = "fixtureacct" },
		"a domain with a step": func(o *oldMailbox, _ *string) { o.domain = "../etc" },
		"no domain":            func(o *oldMailbox, _ *string) { o.domain = "" },
		"a name with a slash":  func(o *oldMailbox, _ *string) { o.name = "info/../sales" },
		"a name of dots":       func(o *oldMailbox, _ *string) { o.name = ".." },
		"no name":              func(o *oldMailbox, _ *string) { o.name = "" },
		"an option as host":    func(_ *oldMailbox, h *string) { *h = "-oProxyCommand=x" },
		"this server":          func(_ *oldMailbox, h *string) { *h = "127.0.0.1" },
	} {
		o, host := testOld, "source.example.test"
		change(&o, &host)
		_, list := mailListArgs("ssh", host, o)
		_, fetch := mailFetchArgs("ssh", host, o, "/s/round", "/s/files")
		if list || fetch {
			t.Errorf("%s is taken", name)
		}
	}
	for _, path := range []string{"", "s/round", "/s/../round", "/s/a b", "/s/$x", "/s:/round"} {
		_, round := mailFetchArgs("ssh", "source.example.test", testOld, path, "/s/files")
		_, dest := mailFetchArgs("ssh", "source.example.test", testOld, "/s/round", path)
		if round || dest {
			t.Errorf("%q is taken", path)
		}
	}
}

// oldPeer is the migrator with an old server that has box as the mailbox:
// the real rsync on both ends, with ssh and runuser left out.
func oldPeer(t *testing.T, box string) (*migrator, migrationRecord, *[]backupCommand) {
	t.Helper()
	m, _, _ := testMigrator(t)
	rec := openedRecord(t, m)
	m.e.space = func(string) (uint64, uint64, uint64, error) { return 1 << 40, 2 << 40, 4096, nil }
	ssh := filepath.Join(t.TempDir(), "ssh")
	// host, "runuser -u USER -- rsync" as one word, and the server's own
	// arguments, of which the last is the path.
	if err := os.WriteFile(ssh, []byte("#!/bin/sh\nshift 2\nn=$#\nfor a do shift; [ $((n-=1)) = 0 ] && a='"+box+"/'; set -- \"$@\" \"$a\"; done\nexec /usr/bin/rsync \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ran := &[]backupCommand{}
	m.e.run = func(ctx context.Context, c backupCommand) ([]byte, int, error) {
		*ran = append(*ran, c)
		c.args = slices.Clone(c.args)
		c.args[0] = "--rsh=" + ssh
		return runBackupCommand(ctx, c)
	}
	return m, rec, ran
}

// What the real rsync brings of a mailbox made to be troublesome: the list
// that internal/mailcopy reads, and of the round regular files alone. Links,
// a pipe, a file that is too large and a name that is gone bring nothing and
// stop nothing.
func TestMailRsyncBringsRegularFiles(t *testing.T) {
	box := filepath.Join(t.TempDir(), "box")
	for _, d := range []string{"cur", "tmp", ".Sent/cur"} {
		if err := os.MkdirAll(filepath.Join(box, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Unix(1_600_000_000, 0)
	for _, name := range []string{"cur/1:2,S", ".Sent/cur/2:2,", "tmp/3", "cur/large"} {
		if err := errors.Join(os.WriteFile(filepath.Join(box, name), []byte("Subject: x\n\ny\n"), 0o600), os.Chtimes(filepath.Join(box, name), at, at)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.Truncate(filepath.Join(box, "cur/large"), mailcopy.MaxMessageBytes+1), os.Symlink("/etc/shadow", filepath.Join(box, "cur/link")),
		os.Symlink("/etc", filepath.Join(box, ".Etc")), syscall.Mkfifo(filepath.Join(box, "cur/pipe"), 0o600)); err != nil {
		t.Fatal(err)
	}
	m, rec, ran := oldPeer(t, box)
	stage := t.TempDir()
	var list bytes.Buffer
	if whole, err := m.ListMail(context.Background(), rec, testOld, &list, stage, time.Minute); err != nil || !whole {
		t.Fatal(err)
	}
	for _, want := range []string{"-rw-------             14 2020/09/13 12:26:40 .Sent/cur/2:2,\n", " cur/1:2,S\n", " cur/link", "52,428,801"} {
		if !strings.Contains(list.String(), want) {
			t.Errorf("no %q in\n%s", want, &list)
		}
	}
	if strings.Contains(list.String(), "tmp") || strings.Contains(list.String(), "Etc/") {
		t.Error("tmp is listed, or what a link leads to")
	}
	round, files := filepath.Join(stage, "round"), filepath.Join(stage, "files")
	names := []string{"cur/1:2,S", ".Sent/cur/2:2,", "cur/link", "cur/pipe", "cur/large", "cur/gone"}
	if err := errors.Join(os.WriteFile(round, []byte(strings.Join(names, "\x00")+"\x00"), 0o600), os.Mkdir(files, 0o755)); err != nil {
		t.Fatal(err)
	}
	if err := m.FetchMail(context.Background(), rec, testOld, round, files, 100, time.Minute); err != nil {
		t.Fatal(err)
	}
	var came []string
	if err := filepath.WalkDir(files, func(path string, d os.DirEntry, err error) error {
		if err != nil || path == files {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(files, path)
		if d.IsDir() {
			came = append(came, fmt.Sprintf("%s %v", name, info.Mode()))
		} else {
			came = append(came, fmt.Sprintf("%s %v %d %v", name, info.Mode(), info.Size(), info.ModTime().Equal(at)))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if want := []string{".Sent drwxr-xr-x", ".Sent/cur drwxr-xr-x", ".Sent/cur/2:2, -rw-r--r-- 14 true", "cur drwxr-xr-x", "cur/1:2,S -rw-r--r-- 14 true"}; !slices.Equal(came, want) {
		t.Errorf("%q", came)
	}
	for _, c := range *ran {
		if c.path != rsyncPath || c.uid != 0 || c.memory != maxMailRsyncMemory || c.limit != time.Minute || !slices.Contains(c.env, "TZ=UTC") || !slices.Contains(c.env, "LANG=C.UTF-8") {
			t.Errorf("%+v", c)
		}
	}
}

// An old server that means harm: a list that is too long by one byte, one
// that never ends, one that never comes, files that grow, and a disk that is
// nearly full. Each has an error of its own, and none is waited for.
func TestMailRsyncIsBounded(t *testing.T) {
	m, rec, _ := oldPeer(t, "/nowhere")
	instead := func(script string) {
		m.e.run = func(ctx context.Context, c backupCommand) ([]byte, int, error) {
			c.args, c.path, c.memory = []string{"-c", script, "sh", c.args[len(c.args)-1]}, "/bin/sh", 0
			return runBackupCommand(ctx, c)
		}
	}
	dir, whole := t.TempDir(), false
	list := func(script string, limit time.Duration) (int64, error) {
		instead(script)
		f, err := os.Create(filepath.Join(dir, "list"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		whole, err = m.ListMail(context.Background(), rec, testOld, f, dir, limit)
		info, _ := f.Stat()
		return info.Size(), err
	}
	if n, err := list("exec head -c 134217728 /dev/zero", time.Minute); n != mailcopy.MaxListBytes || err != nil {
		t.Error("the longest list: ", n, err)
	}
	if n, err := list("exec head -c 134217729 /dev/zero", time.Minute); n > mailcopy.MaxListBytes || err != errMailTooLong {
		t.Error("a byte more: ", n, err)
	}
	if n, err := list("exec cat /dev/zero", time.Minute); n > mailcopy.MaxListBytes || err != errMailTooLong {
		t.Error("a list without an end: ", n, err)
	}
	if _, err := list("exec sleep 60", 300*time.Millisecond); err != errMailTime {
		t.Error("a list that never comes: ", err)
	}
	if _, err := list("exit 0", time.Minute); err != nil || !whole {
		t.Error("a whole list: ", whole, err)
	}
	if _, err := list("exit 24", time.Minute); err != nil || whole {
		t.Error("a message went meanwhile: ", whole, err)
	}
	var old *MigrationError
	for _, script := range []string{"exit 23", "exit 12", "echo 'Permission denied (publickey).' >&2; exit 255"} {
		if _, err := list(script, time.Minute); !errors.As(err, &old) {
			t.Error(script, err)
		}
	}
	gone, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	instead("exec sleep 60")
	if _, err := m.ListMail(gone, rec, testOld, io.Discard, dir, time.Minute); err != ErrUnavailable {
		t.Error("ended from outside: ", err)
	}

	files := filepath.Join(dir, "files")
	if err := os.Mkdir(files, 0o755); err != nil {
		t.Fatal(err)
	}
	fetch := func(script string, bytes uint64) error {
		instead(script)
		return m.FetchMail(context.Background(), rec, testOld, "/s/round", files, bytes, time.Minute)
	}
	for _, code := range []string{"0", "23", "24"} {
		if err := fetch("exit "+code, 1); err != nil {
			t.Error(code, err)
		}
	}
	if err := fetch("exit 30", 1); !errors.As(err, &old) {
		t.Error("the connection broke: ", err)
	}
	if err := fetch("exec cat /dev/zero | head -c 300000000 >$1/a; exec sleep 60", 1); err != errMailMore {
		t.Error("files that grow: ", err)
	}
	free := uint64(1 << 40)
	m.e.space = func(string) (uint64, uint64, uint64, error) { return free, 1 << 40, 4096, nil }
	free = freeMargin(1<<40) + 2*1000 + 64<<20
	if err := fetch("exit 0", 1000); err != nil {
		t.Error("just enough room: ", err)
	}
	free--
	if err := fetch("exit 0", 1000); err != errMailRoom {
		t.Error("a byte short: ", err)
	}
	if _, err := list("exit 0", time.Minute); err != nil {
		t.Error(err)
	}
	free = freeMargin(1<<40) - 1
	if _, err := list("exec sleep 60", time.Minute); err != errMailRoom {
		t.Error("the disk filled up: ", err)
	}
}

// The bound on a program's memory holds.
func TestBackupCommandMemory(t *testing.T) {
	out, code, err := runBackupCommand(context.Background(), backupCommand{path: "/bin/sh", args: []string{"-c", "sleep 0.2; ulimit -v"}, limit: time.Minute, memory: 512 << 20})
	if err != nil || code != 0 || strings.TrimSpace(string(out)) != "524288" {
		t.Errorf("%q %d %v", out, code, err)
	}
}

// oldMaildir is the folder of one mailbox there, listed and fetched with the
// real rsync. Each hook runs before its step; its error is the step's.
type oldMaildir struct {
	dir           string
	clock         int64
	list, fetched func() error
	hold          string // a name that rsync lists and then does not find
	left          time.Duration
	listing       func(io.Writer) // instead of rsync's
	// moves is a message that is on the move in the listings missed (counted
	// from 1) and so in none of them; torn is whether rsync says so.
	moves  string
	missed []int
	torn   bool
	calls  []string
}

func (o *oldMaildir) put(t *testing.T, name, body string) {
	t.Helper()
	path := filepath.Join(o.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	o.clock += 60
	if err := os.Chtimes(path, time.Unix(o.clock, 0), time.Unix(o.clock, 0)); err != nil {
		t.Fatal(err)
	}
}

func (f *fakeMigrate) ListMail(ctx context.Context, m migrationRecord, box oldMailbox, list io.Writer, dir string, limit time.Duration) (whole bool, err error) {
	o := f.oldMail
	o.calls = append(o.calls, "list")
	if m.Via == ViaMailFile {
		return f.disk.ListMail(ctx, m, box, list, dir, limit)
	}
	if end, ok := ctx.Deadline(); ok {
		o.left = time.Until(end)
	}
	if o.list != nil {
		if err := o.list(); err != nil {
			return false, err
		}
	}
	if o.listing != nil {
		o.listing(list)
		return true, nil
	}
	args, nth := []string{"--list-only", "-r", "-8", "--exclude=tmp", o.dir + "/"}, strings.Count(strings.Join(o.calls, " "), "list")
	moved := slices.Contains(o.missed, nth)
	if moved {
		args = append([]string{"--exclude=" + o.moves}, args...)
	}
	c := exec.CommandContext(ctx, "/usr/bin/rsync", args...)
	c.Env, c.Stdout = []string{"TZ=UTC", "LANG=C.UTF-8"}, list
	if c.Run() != nil {
		return false, ErrUnavailable
	}
	return !(moved && o.torn), nil
}

func (f *fakeMigrate) FetchMail(ctx context.Context, m migrationRecord, box oldMailbox, round, dest string, bytes uint64, limit time.Duration) error {
	o := f.oldMail
	o.calls = append(o.calls, "fetch")
	if m.Via == ViaMailFile {
		if o.fetched != nil {
			if err := o.fetched(); err != nil {
				return err
			}
		}
		return f.disk.FetchMail(ctx, m, box, round, dest, bytes, limit)
	}
	var after error
	if o.fetched != nil {
		if after = o.fetched(); after != nil && !strings.HasPrefix(after.Error(), "after: ") {
			return after
		}
	}
	args := []string{"-t", "--no-links", "--chmod=D755,F644", "--from0", "--files-from=" + round, o.dir + "/", dest + "/"}
	if o.hold != "" {
		args = append([]string{"--exclude=" + o.hold}, args...)
	}
	_ = exec.CommandContext(ctx, "/usr/bin/rsync", args...).Run()
	if ctx.Err() != nil {
		return ErrUnavailable
	}
	return errors.Unwrap(after)
}
