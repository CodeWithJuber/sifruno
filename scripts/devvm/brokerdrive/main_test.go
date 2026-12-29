package main

import (
	"bytes"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A broker that is not there has refused nothing. One that is there and gives
// no usable answer keeps the words the proofs match.
func TestNoAnswerIsNotARefusal(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the account broker is Linux only")
	}
	socket := filepath.Join(t.TempDir(), "b.sock")
	said := func() string {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"--socket", socket, "list"}, &stdout, &stderr); code != 1 || stdout.Len() != 0 {
			t.Fatalf("exit %d, stdout %q", code, stdout.String())
		}
		return stderr.String()
	}
	if got := said(); !strings.Contains(got, "the broker does not answer at "+socket) || strings.Contains(got, "broker refused") {
		t.Fatalf("with nothing listening: %q", got)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	if got := said(); got != "broker refused: native account service unavailable\n" {
		t.Fatalf("with a socket that hangs up: %q", got)
	}
}
