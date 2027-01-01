package hostaccounts

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sifruno/internal/olsweb"
)

// A firewall that is on while its files are gone renders no module block:
// one that names a missing rule file would fail every website's change.
func TestFirewallNotRenderedWhileNotReady(t *testing.T) {
	n := &linuxSystem{webUser: "lswrkr", webGroup: "lswrkr", offersFirewall: true}
	if n.FirewallReady() == nil {
		t.Skip("this machine has the firewall's files")
	}
	n.SetFirewall(&olsweb.WAF{Mode: olsweb.WAFBlock})
	server, _ := n.renderedServer(nil, nil, false)
	if server.WAF != nil {
		t.Fatalf("rendered while not ready: %+v", server.WAF)
	}
	files, err := olsweb.Render(server)
	if err != nil {
		t.Fatal(err)
	}
	for name, f := range files {
		if strings.Contains(string(f), "mod_security") {
			t.Errorf("%s has the module block", name)
		}
	}
}

// The server's reads and rotation of the audit log, in a folder of the
// test's: the files must be root's, so it runs as root only.
func TestFirewallLogFileReads(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("the log's files must be root's")
	}
	root := t.TempDir()
	dir, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	log := filepath.Join(root, "audit.log")
	write := func(s string) {
		f, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(s)
		f.Close()
	}
	// Not there yet: empty.
	got, pos, skipped, err := firewallLogSinceAt(dir, firewallLogPos{}, 100)
	if err != nil || len(got) != 0 || skipped || pos.Offset != 0 {
		t.Fatalf("no log: %q %+v %v", got, pos, err)
	}
	write("one\n")
	got, pos, skipped, err = firewallLogSinceAt(dir, pos, 100)
	if err != nil || string(got) != "one\n" || skipped || pos.Offset != 4 || string(pos.Mark) != "one\n" {
		t.Fatalf("first: %q %+v %t %v", got, pos, skipped, err)
	}
	write("two\n")
	got, pos, _, _ = firewallLogSinceAt(dir, pos, 100)
	if string(got) != "two\n" {
		t.Fatalf("second: %q", got)
	}
	// Written after the read, then copied aside and emptied: the next read
	// has the rest from audit.log.1 and the new start.
	write("three\n")
	if err := firewallLogRotateAt(dir, pos); err != nil {
		t.Fatal(err)
	}
	write("four\n")
	got, pos, skipped, err = firewallLogSinceAt(dir, pos, 100)
	if err != nil || string(got) != "three\nfour\n" || skipped {
		t.Fatalf("after the rotation: %q %t %v", got, skipped, err)
	}
	if old, _ := os.ReadFile(log + ".1"); string(old) != "one\ntwo\nthree\n" {
		t.Fatalf("audit.log.1: %q", old)
	}
	// A longer backlog than the limit: its end, and skipped.
	write(strings.Repeat("x", 300))
	got, _, skipped, _ = firewallLogSinceAt(dir, pos, 100)
	if len(got) != 100 || !skipped {
		t.Fatalf("backlog: %d %t", len(got), skipped)
	}
	// Another file at the name, and audit.log.1 not the one read: skipped.
	// The old file stays, under another name, so that the new one cannot
	// get its inode.
	if err := os.Rename(log, log+".gone"); err != nil {
		t.Fatal(err)
	}
	write("five\n")
	_ = os.WriteFile(log+".1", bytes.Repeat([]byte("y"), 50), 0600)
	got, _, skipped, _ = firewallLogSinceAt(dir, pos, 100)
	if string(got) != "five\n" || !skipped {
		t.Fatalf("another file: %q %t", got, skipped)
	}
	// Rotation refuses a file other than the one read, and a file others
	// may write is not read.
	if firewallLogRotateAt(dir, pos) == nil {
		t.Fatal("rotated another file")
	}
	_ = os.Chmod(log, 0666)
	if _, _, _, err := firewallLogSinceAt(dir, firewallLogPos{}, 100); err == nil {
		t.Fatal("read a file others may write")
	}
	// A link is not followed.
	_ = os.Remove(log)
	_ = os.Symlink(log+".1", log)
	if _, _, _, err := firewallLogSinceAt(dir, firewallLogPos{}, 100); err == nil {
		t.Fatal("followed a link")
	}
}
