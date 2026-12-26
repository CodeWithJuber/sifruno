package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestMain lets the test binary be the program.
func TestMain(m *testing.M) {
	if os.Getenv("SIFRUNO_MAILCOPY_TEST") == "run" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func start(t *testing.T, stdin string, args ...string) (code int, out, errs string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, args...)
	cmd.Env = append(os.Environ(), "SIFRUNO_MAILCOPY_TEST=run")
	cmd.Dir = t.TempDir()
	cmd.Stdin = strings.NewReader(stdin)
	var o, e strings.Builder
	cmd.Stdout, cmd.Stderr = &o, &e
	err = cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), o.String(), e.String()
}

func TestItRefusesArgumentsAndRoot(t *testing.T) {
	const words = "sifruno-mailcopy runs only as a throwaway user, started by the account broker\n"
	if code, out, errs := start(t, "", "--help"); code != 2 || out != "" || errs != words {
		t.Errorf("with an argument: %d, %q, %q", code, out, errs)
	}
	if os.Getuid() == 0 {
		if code, out, errs := start(t, ""); code != 2 || out != "" || errs != words {
			t.Errorf("as root: %d, %q, %q", code, out, errs)
		}
		return
	}
	// As anyone else it wants to hear what to do.
	if code, out, errs := start(t, "hello\n"); code != 1 || out != "" || !strings.HasPrefix(errs, "sifruno-mailcopy: ") {
		t.Errorf("without a first line: %d, %q, %q", code, out, errs)
	}
}
