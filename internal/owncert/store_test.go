package owncert

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const site1 = "0123456789abcdef0123456789abcdef"

func fp(c byte) string { return strings.Repeat(string(c), 64) }

func record(c byte) Record {
	return Record{Fingerprint: fp(c), Issuer: "Example CA", Trusted: true, InstalledAt: now, By: "customer:bakery"}
}

func openStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "own"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStoreMarksOnlyTheInstalledCertificate(t *testing.T) {
	s := openStore(t)
	// Written before the install: nothing installed matches it yet.
	if err := s.Add(site1, "", record('a')); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Installed(site1, fp('z')); ok {
		t.Fatal("a certificate the person did not install is marked as their own")
	}
	if r, ok, err := s.Installed(site1, fp('a')); err != nil || !ok || r.Issuer != "Example CA" {
		t.Fatalf("got %+v %v %v", r, ok, err)
	}
	// A second certificate: the first stays beside it until the install
	// ends, then only the installed one is kept.
	if err := s.Add(site1, fp('a'), record('b')); err != nil {
		t.Fatal(err)
	}
	all, _ := s.All()
	if len(all[site1]) != 2 {
		t.Fatalf("records: %+v", all[site1])
	}
	// The install was refused: the first certificate is still installed.
	if err := s.Settle(site1, fp('a')); err != nil {
		t.Fatal(err)
	}
	if all, _ = s.All(); len(all[site1]) != 1 || all[site1][0].Fingerprint != fp('a') {
		t.Fatalf("records: %+v", all[site1])
	}
	// A free certificate replaced it: nothing is marked any more.
	if err := s.Settle(site1, fp('f')); err != nil {
		t.Fatal(err)
	}
	if all, _ = s.All(); len(all) != 0 {
		t.Fatalf("records: %+v", all)
	}
}

func TestStoreAskFree(t *testing.T) {
	s := openStore(t)
	if err := s.AskFree(site1, fp('a'), now); !errors.Is(err, ErrRecord) {
		t.Fatalf("asked free for a website without its own certificate: %v", err)
	}
	_ = s.Add(site1, "", record('a'))
	if err := s.AskFree(site1, fp('b'), now); !errors.Is(err, ErrRecord) {
		t.Fatalf("asked free for a certificate that is not the installed one: %v", err)
	}
	if err := s.AskFree(site1, fp('a'), now); err != nil {
		t.Fatal(err)
	}
	r, _, _ := s.Installed(site1, fp('a'))
	if !r.FreeAskedAt.Equal(now) {
		t.Fatalf("free asked at %v", r.FreeAskedAt)
	}
	// Asked again: the first time stays.
	_ = s.AskFree(site1, fp('a'), now.Add(time.Hour))
	if r, _, _ = s.Installed(site1, fp('a')); !r.FreeAskedAt.Equal(now) {
		t.Fatalf("free asked at %v", r.FreeAskedAt)
	}
	if err := s.Forget(site1); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.All(); len(all) != 0 {
		t.Fatalf("records: %+v", all)
	}
}

func TestStoreRefusesWhatItDoesNotWrite(t *testing.T) {
	s := openStore(t)
	if err := s.Add("not-an-id", "", record('a')); !errors.Is(err, ErrRecord) {
		t.Fatalf("got %v", err)
	}
	if err := s.Add(site1, "", Record{Fingerprint: "short", InstalledAt: now}); !errors.Is(err, ErrRecord) {
		t.Fatalf("got %v", err)
	}
	if err := os.WriteFile(s.Path(), []byte(`{"version":1,"sites":{"x":[]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.All(); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("got %v", err)
	}
	// An unreadable file is left as it is.
	if err := s.Add(site1, "", record('a')); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("got %v", err)
	}
	raw, _ := os.ReadFile(s.Path())
	if !strings.Contains(string(raw), `"x"`) {
		t.Fatalf("the file was replaced: %s", raw)
	}
}

func TestStoreFileHoldsNoCertificateOrKey(t *testing.T) {
	s := openStore(t)
	_ = s.Add(site1, "", record('a'))
	raw, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(s.Path())
	if info.Mode().Perm() != 0o600 || strings.Contains(string(raw), "BEGIN") {
		t.Fatalf("mode %v, file %s", info.Mode().Perm(), raw)
	}
}
