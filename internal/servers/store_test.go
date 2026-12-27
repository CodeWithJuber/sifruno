package servers

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var testToken = "sfr_" + strings.Repeat("A", 43)

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		"https://Panel.Example.com/":     "https://panel.example.com",
		"https://panel.example.com:443":  "https://panel.example.com",
		"https://panel.example.com:8443": "https://panel.example.com:8443",
		" https://10.0.0.5:8443 ":        "https://10.0.0.5:8443",
		"https://[2001:db8::1]/":         "https://[2001:db8::1]",
		"https://[2001:db8::1]:8443":     "https://[2001:db8::1]:8443",
	} {
		if got, err := address(in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "panel.example.com", "http://panel.example.com", "ftp://panel.example.com", "https://", "https://user:pw@panel.example.com",
		"https://panel.example.com/panel", "https://panel.example.com?x=1", "https://panel.example.com#x", "https://panel.example.com:0",
		"https://panel.example.com:99999", "https://pa nel.example.com", "https://pänel.example.com", "https://panel.example.com\\@evil.example",
		"https://[fe80::1%25eth0]", "https://a..example.com"} {
		if got, err := address(in); err == nil {
			t.Errorf("%q was accepted as %q", in, got)
		}
	}
}

func TestStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "servers")
	dir, _ = filepath.Abs(dir)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Read(); err != nil || got.Revision != 0 || len(got.Servers) != 0 {
		t.Fatalf("empty: %+v %v", got, err)
	}
	var fieldError *FieldError
	if _, err := s.Add(Change{Address: "https://one.example.com"}, 0); !errors.As(err, &fieldError) || fieldError.Field != "token" {
		t.Fatalf("without a token: %v", err)
	}
	for _, c := range []Change{
		{Address: "https://one.example.com", Token: new("sfr_short")},
		{Address: "https://one.example.com", Token: &testToken, Name: testToken},
		{Address: "https://one.example.com", Token: &testToken, Name: strings.Repeat("n", 65)},
	} {
		if _, err := s.Add(c, 0); !errors.As(err, &fieldError) || strings.Contains(err.Error(), "sfr_A") {
			t.Fatalf("%q: %v", c.Name, err)
		}
	}
	saved, err := s.Add(Change{Name: " Office ", Address: "https://one.example.com/", Token: &testToken}, 0)
	if err != nil || saved.Revision != 1 || len(saved.Servers) != 1 || saved.Servers[0].Name != "Office" {
		t.Fatalf("add: %v", err)
	}
	id := saved.Servers[0].ID
	info, _ := os.Stat(s.Path())
	folder, _ := os.Stat(dir)
	if runtime.GOOS != "windows" && (info.Mode().Perm() != 0600 || folder.Mode().Perm() != 0700) {
		t.Fatalf("modes: %v %v", info.Mode(), folder.Mode())
	}
	if _, err := s.Add(Change{Address: "https://ONE.example.com", Token: &testToken}, 1); !errors.As(err, &fieldError) || fieldError.Field != "address" {
		t.Fatalf("twice: %v", err)
	}
	if _, err := s.Add(Change{Address: "https://two.example.com", Token: &testToken}, 0); !errors.Is(err, ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	// The name changes and the token stays; a new address needs the token.
	saved, err = s.Change(id, Change{Name: "Desk", Address: "https://one.example.com"}, 1)
	if err != nil || saved.Servers[0].Token != testToken || saved.Servers[0].Name != "Desk" {
		t.Fatalf("rename: %v", err)
	}
	for _, c := range []Change{{Address: "https://evil.example.net"}, {Address: "https://one.example.com:8443", Token: new("")}} {
		if _, err := s.Change(id, c, 2); !errors.As(err, &fieldError) || fieldError.Field != "token" {
			t.Fatalf("the saved token would go to %s: %v", c.Address, err)
		}
	}
	if _, err := s.Change("ffffffffffffffffffffffffffffffff", Change{Address: "https://x.example.com", Token: &testToken}, 2); !errors.Is(err, ErrMissing) {
		t.Fatalf("missing: %v", err)
	}
	for i := 1; i < MaxServers; i++ {
		if saved, err = s.Add(Change{Address: "https://s" + strings.Repeat("x", i) + ".example.com", Token: &testToken}, saved.Revision); err != nil {
			t.Fatalf("server %d: %v", i, err)
		}
	}
	if _, err := s.Add(Change{Address: "https://more.example.com", Token: &testToken}, saved.Revision); !errors.Is(err, ErrFull) {
		t.Fatalf("21st: %v", err)
	}
	if saved, err = s.Remove(id, saved.Revision); err != nil || len(saved.Servers) != MaxServers-1 {
		t.Fatalf("remove: %v", err)
	}
	for _, v := range saved.Views() {
		if v.ID == id {
			t.Fatal("still there")
		}
	}

	// A file that is not the panel's is never an empty list, and nothing is
	// saved over it.
	good, _ := os.ReadFile(s.Path())
	for name, bad := range map[string]string{"cut": string(good[:20]), "empty": "", "extra": string(good) + "{}", "field": `{"version":1,"revision":1,"servers":[],"x":1}`,
		"address": `{"version":1,"revision":1,"servers":[{"id":"` + id + `","name":"","address":"http://a.example.com","token":"` + testToken + `"}]}`} {
		if err := os.WriteFile(s.Path(), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(); !errors.Is(err, ErrUnreadable) || strings.Contains(err.Error(), "sfr_") {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := s.Add(Change{Address: "https://new.example.com", Token: &testToken}, 0); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: saved over: %v", name, err)
		}
	}
	_ = os.WriteFile(s.Path(), good, 0600)
	if runtime.GOOS != "windows" {
		_ = os.Chmod(s.Path(), 0644)
		if _, err := s.Read(); !errors.Is(err, ErrUnreadable) {
			t.Errorf("wrong mode: %v", err)
		}
	}
}

// A write the panel was stopped in leaves its file with the tokens; the next
// start takes it away and nothing else.
func TestOpenRemovesAHalfWrittenFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "servers")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(Change{Address: "https://one.example.com", Token: &testToken}, 0); err != nil {
		t.Fatal(err)
	}
	left := s.Path() + ".tmp-123"
	if err := os.WriteFile(left, []byte(testToken), 0600); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("it is still there: %v", err)
	}
	if got, err := s.Read(); err != nil || len(got.Servers) != 1 {
		t.Errorf("the list: %v", err)
	}
}
