package hostaccounts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDNFArgumentsAreFixedPerVersion(t *testing.T) {
	args, ok := dnfArgs("7.4")
	want := []string{"--assumeyes", "--quiet", "install", "lsphp74", "lsphp74-common", "lsphp74-mysqlnd", "lsphp74-gd", "lsphp74-mbstring", "lsphp74-xml", "lsphp74-opcache", "lsphp74-intl", "lsphp74-zip", "lsphp74-process", "lsphp74-bcmath", "lsphp74-pdo", "lsphp74-json"}
	if !ok || !slices.Equal(args, want) {
		t.Fatalf("%v", args)
	}
	for _, v := range []string{"7.3", "8.5", "", "-y", "--setopt=x"} {
		if _, ok := dnfArgs(v); ok {
			t.Fatalf("%q", v)
		}
	}
	p := newLinuxPHP(t.TempDir())
	if _, err := p.InstallPHP(context.Background(), "8.5"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("%v", err)
	}
}

// Only a root-owned lsphp in root-owned folders counts as installed: a
// test's own files, or a link, never do.
func TestInstalledPHPNeedsARootOwnedBinary(t *testing.T) {
	root := t.TempDir()
	p := &linuxPHP{stateDir: root, serverRoot: root}
	for _, dir := range []string{"lsphp74/bin", "lsphp80/bin"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "lsphp74", "bin", "lsphp"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/bin/true", filepath.Join(root, "lsphp80", "bin", "lsphp")); err != nil {
		t.Fatal(err)
	}
	got := p.InstalledPHP()
	if os.Geteuid() != 0 && len(got) != 0 {
		t.Fatalf("%v", got)
	}
	if slices.Contains(got, "8.0") {
		t.Fatalf("a link counted: %v", got)
	}
}
