package hostaccounts

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"sifruno/internal/olsweb"
)

func TestWebmailIdentity(t *testing.T) {
	user := func(uid, gid int) nativeUser { return nativeUser{Username: "sifwebmail", UID: uid, GID: gid} }
	other := nativeUser{Username: "nobody", UID: 65534, GID: 65534}
	if uid, gid, ok := webmailIdentity([]nativeUser{other, user(990, 989)}, "sifwebmail"); !ok || uid != 990 || gid != 989 {
		t.Fatal(uid, gid, ok)
	}
	for name, users := range map[string][]nativeUser{
		"nobody of the name":    {other},
		"root":                  {user(0, 989)},
		"root's group":          {user(990, 0)},
		"a website's user":      {user(firstAccountID, 989)},
		"a website's group":     {user(990, lastAccountID)},
		"the name twice":        {user(990, 989), user(991, 989)},
		"the name twice, wrong": {user(990, 989), user(0, 0)},
	} {
		if _, _, ok := webmailIdentity(users, "sifwebmail"); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

// The public file is root's and readable by all, inside a folder that is
// root's and closed to others.
// The web server gets webmail's name only while the installer's vhost is in
// its config, and then has the HTTPS listener without any website's
// certificate.
func TestWebmailInTheRenderedConfig(t *testing.T) {
	n := &linuxSystem{webUser: "lswrkr", webGroup: "lswrkr", panelHosts: []string{"panel.example.test"}, webmailHost: "mail.example.test"}
	with := []byte("user nobody\n  include   /usr/local/lsws/conf/sifruno-webmail.conf  \n")
	for name, c := range map[string]struct {
		main     []byte
		fragment bool
		host     string
	}{
		"in the config":           {with, true, "mail.example.test"},
		"its file is gone":        {with, false, ""},
		"not included":            {[]byte("user nobody\n"), true, ""},
		"included in a remark":    {[]byte("# include /usr/local/lsws/conf/sifruno-webmail.conf\n"), true, ""},
		"another file's included": {[]byte("include /usr/local/lsws/conf/sifruno.conf\n"), true, ""},
	} {
		server, secure := n.renderedServer(nil, c.main, c.fragment)
		if server.WebmailHost != c.host || secure != (c.host != "") || !slices.Equal(server.ChallengeHosts, n.panelHosts) || server.ChallengeUser != "lswrkr" {
			t.Errorf("%s: %+v, HTTPS %v", name, server, secure)
		}
		files, err := olsweb.Render(server)
		if err != nil {
			t.Fatal(err)
		}
		mapped := false
		for _, f := range files {
			mapped = mapped || strings.Contains(string(f), "sifruno_webmail mail.example.test")
		}
		if mapped != (c.host != "") {
			t.Errorf("%s: mapped %v", name, mapped)
		}
	}
	n.webmailHost = ""
	if server, secure := n.renderedServer(nil, with, true); server.WebmailHost != "" || secure {
		t.Errorf("without --webmail-host: %+v", server)
	}
}

func TestWebmailCertificateFile(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("a folder of root's needs root")
	}
	dir := filepath.Join(t.TempDir(), "webmail")
	w := linuxWebmail{dir: dir}
	if err := w.Publish([]byte("chain")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("no folder: %v", err)
	}
	if err := os.Mkdir(dir, 0750); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, webmailCertFile)
	for _, want := range []string{"first", "first", "second"} {
		if err := w.Publish([]byte(want)); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(file)
		uid, gid, mode, err := ownerOfHandle(f)
		f.Close()
		if err != nil || uid != 0 || gid != 0 || mode != 0644 || !bytes.Equal(got, []byte(want)) {
			t.Fatalf("%q, owner %d:%d mode %o, %v", got, uid, gid, mode, err)
		}
	}
	// The same chain is not written again, and nothing is left beside it.
	before, _ := os.Stat(file)
	if err := w.Publish([]byte("second")); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(file); !os.SameFile(before, after) {
		t.Fatal("the same chain was written again")
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatalf("files left over: %v", left)
	}
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if err := w.Publish([]byte("third")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a folder others write: %v", err)
	}
}

// The script runs as webmail's user, in no other group, with a clean
// environment, and gets the address on its input only.
func TestWebmailForgetCommand(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("running as another user needs root")
	}
	users, err := systemUsers()
	if err != nil {
		t.Skip("no readable /etc/passwd")
	}
	uid, gid, ok := webmailIdentity(users, "daemon")
	if !ok {
		t.Skip("no user daemon")
	}
	shell := ""
	for _, p := range []string{"/usr/bin/dash", "/usr/bin/bash"} {
		if shell == "" && rootProgram(p) {
			shell = p
		}
	}
	// The script must be in root's folders, so not below /tmp.
	dir, err := os.MkdirTemp("/var/lib", "sifruno-test-")
	if err != nil || shell == "" {
		t.Skip("no folder or shell of root's")
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	out := filepath.Join(dir, "out")
	if os.Chmod(dir, 0755) != nil || os.WriteFile(out, nil, 0600) != nil || os.Chown(out, uid, gid) != nil {
		t.Fatal("fixture")
	}
	script := filepath.Join(dir, "forget")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(script, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	w := linuxWebmail{php: shell, script: script, user: "daemon", limit: 10 * time.Second}
	t.Setenv("SIFRUNO_SECRET", "not for webmail")
	write("read -r a; echo \"$a|$#|$(id -u):$(id -G)|$PWD|$HOME|$SIFRUNO_SECRET\" >" + out + "\n")
	if err := w.Forget(context.Background(), "info@example.com"); err != nil {
		t.Fatal(err)
	}
	want := "info@example.com|0|" + strconv.Itoa(uid) + ":" + strconv.Itoa(gid) + "|/||\n"
	if got, _ := os.ReadFile(out); string(got) != want {
		t.Fatalf("%q, want %q", got, want)
	}
	write("exit 1\n")
	if err := w.Forget(context.Background(), "@example.com"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a script that failed: %v", err)
	}
	if err := w.Forget(context.Background(), "info@example.com\n@other.test"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("two lines: %v", err)
	}
	write("sleep 60\n")
	w.limit = 200 * time.Millisecond
	if err := w.Forget(context.Background(), "info@example.com"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a script that hangs: %v", err)
	}
	write("exit 0\n")
	w.limit = 10 * time.Second
	if err := os.Chmod(script, 0666); err != nil {
		t.Fatal(err)
	}
	if err := w.Forget(context.Background(), "info@example.com"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a script others write: %v", err)
	}
	w.user = "root"
	_ = os.Chmod(script, 0644)
	if err := w.Forget(context.Background(), "info@example.com"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("as root: %v", err)
	}
}
