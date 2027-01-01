package securityadvice

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func openStore(t *testing.T) *Store {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(root, "security-advice"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The same cases are in web/src/lib/security-advice.test.mjs.
func TestCleanReason(t *testing.T) {
	for _, c := range []struct{ name, in, want, why string }{
		{"a line", "  Our data centre has its own firewall. \n", "Our data centre has its own firewall.", ""},
		{"lines become one", "One\r\nTwo\tThree\u2028Four", "One Two Three Four", ""},
		{"300 letters of four bytes", strings.Repeat("😀", 300), strings.Repeat("😀", 300), ""},
		{"nothing", " \n ", "", "Write a reason first, so the next admin knows why the check was set aside."},
		{"only letters nobody sees", "\u200b\u200d", "", "Write a reason first, so the next admin knows why the check was set aside."},
		{"301 letters", strings.Repeat("a", 301), "", "The reason is 301 letters long; it can be at most 300. Shorten it."},
		{"a hidden control character", "A\x07B", "", "The reason has a hidden control character. Write it again without it."},
		{"not UTF-8", "A\xffB", "", "The reason is not valid text."},
	} {
		got, err := CleanReason(c.in)
		if got != c.want || (err == nil) != (c.why == "") || (err != nil && err.Error() != c.why) {
			t.Errorf("%s: got %q, %v", c.name, got, err)
		}
	}
}

func TestSetAsideAndBringBack(t *testing.T) {
	s := openStore(t)
	if r, err := s.Read(); err != nil || r.Revision != 0 || len(r.Checks) != 0 {
		t.Fatalf("nothing saved: %+v %v", r, err)
	}
	first, err := s.SetAside(Firewall, " Our network has one. ", "zubair", 0, now)
	want := Record{Revision: 1, Checks: map[string]Aside{Firewall: {Reason: "Our network has one.", At: now, By: "zubair"}}}
	if err != nil || !reflect.DeepEqual(first, want) {
		t.Fatalf("set aside: %+v %v", first, err)
	}
	if again, err := s.Read(); err != nil || !reflect.DeepEqual(again, want) {
		t.Fatalf("read: %+v %v", again, err)
	}
	info, err := os.Stat(s.Path())
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("file: %v %v", info, err)
	}
	second, err := s.SetAside(Alerts, "We watch another way.", "", 1, now)
	if err != nil || len(second.Checks) != 2 || second.Revision != 2 {
		t.Fatalf("a second: %+v %v", second, err)
	}
	back, err := s.BringBack(Firewall, 2)
	if err != nil || back.Revision != 3 || len(back.Checks) != 1 || back.Checks[Alerts].Reason == "" {
		t.Fatalf("brought back: %+v %v", back, err)
	}
	// The last one brought back leaves a record a new Store reads.
	if _, err := s.BringBack(Alerts, 3); err != nil {
		t.Fatal(err)
	}
	if r, err := s.Read(); err != nil || r.Revision != 4 || len(r.Checks) != 0 {
		t.Fatalf("none left: %+v %v", r, err)
	}
}

func TestRefusedChangesChangeNothing(t *testing.T) {
	s := openStore(t)
	first, err := s.SetAside(Firewall, "One.", "a", 0, now)
	if err != nil {
		t.Fatal(err)
	}
	var reason *ReasonError
	if _, err := s.SetAside(Alerts, " ", "b", 1, now); !errors.As(err, &reason) {
		t.Errorf("no reason: %v", err)
	}
	if _, err := s.SetAside(Alerts, "Two.", "b", 0, now); !errors.Is(err, ErrStale) {
		t.Errorf("stale: %v", err)
	}
	if _, err := s.BringBack(Firewall, 0); !errors.Is(err, ErrStale) {
		t.Errorf("stale, back: %v", err)
	}
	if _, err := s.BringBack(Alerts, 1); !errors.Is(err, ErrCheck) {
		t.Errorf("not set aside: %v", err)
	}
	if _, err := s.SetAside("../x", "Two.", "b", 1, now); !errors.Is(err, ErrCheck) {
		t.Errorf("no name of a check: %v", err)
	}
	if r, err := s.Read(); err != nil || !reflect.DeepEqual(r, first) {
		t.Fatalf("changed: %+v %v", r, err)
	}
	// Of many changes over one revision, one is kept.
	var wg sync.WaitGroup
	var mu sync.Mutex
	kept := 0
	for range 20 {
		wg.Go(func() {
			if _, err := s.SetAside(Backups, "Race.", "", 1, now); err == nil {
				mu.Lock()
				kept++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if kept != 1 {
		t.Fatalf("%d of 20 changes over one revision were kept", kept)
	}
}

func TestADamagedFileIsNeverReadAsNone(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":      "{",
		"empty":         "",
		"another":       `{"version":1,"record":{"revision":1,"checks":{},"more":1}}`,
		"later version": `{"version":2,"record":{"revision":1,"checks":{}}}`,
		"no revision":   `{"version":1,"record":{"revision":0,"checks":{}}}`,
		"no checks":     `{"version":1,"record":{"revision":1}}`,
		"no reason":     `{"version":1,"record":{"revision":1,"checks":{"firewall":{"reason":"","at":"2027-01-01T10:00:00Z"}}}}`,
		"no time":       `{"version":1,"record":{"revision":1,"checks":{"firewall":{"reason":"x","at":"0001-01-01T00:00:00Z"}}}}`,
		"a wrong name":  `{"version":1,"record":{"revision":1,"checks":{"<b>":{"reason":"x","at":"2027-01-01T10:00:00Z"}}}}`,
		"two values":    `{"version":1,"record":{"revision":1,"checks":{}}}{}`,
	} {
		s := openStore(t)
		if err := os.WriteFile(s.Path(), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: read %v", name, err)
		}
		if _, err := s.SetAside(Firewall, "x", "", 0, now); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: changed over it: %v", name, err)
		}
		if raw, err := os.ReadFile(s.Path()); err != nil || string(raw) != body {
			t.Errorf("%s: the file was replaced", name)
		}
	}
	// A check of a later release stays in the record.
	s := openStore(t)
	later := `{"version":1,"record":{"revision":7,"checks":{"disk_encryption":{"reason":"x","at":"2027-01-01T10:00:00Z"}}}}`
	if err := os.WriteFile(s.Path(), []byte(later), 0600); err != nil {
		t.Fatal(err)
	}
	if r, err := s.SetAside(Firewall, "y", "", 7, now.Add(time.Hour)); err != nil || len(r.Checks) != 2 {
		t.Fatalf("with a later release's check: %+v %v", r, err)
	}
}
