package customernotice

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var now = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)

func openStore(t *testing.T) *Store {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(root, "customer-notice"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The same cases are in web/src/lib/customer-notice.test.mjs.
func TestClean(t *testing.T) {
	for _, c := range []struct{ name, in, want, why string }{
		{"a line", "  We are closed on Friday. \n", "We are closed on Friday.", ""},
		{"lines from any browser", "One\r\nTwo\rThree\u2028Four", "One\nTwo\nThree\nFour", ""},
		{"a tab stays", "A\tB", "A\tB", ""},
		{"only spaces", " \n\t ", "", ""},
		{"only letters nobody sees", "\u200b\u200d", "", ""},
		{"1000 letters of four bytes", strings.Repeat("😀", 1000), strings.Repeat("😀", 1000), ""},
		{"1001 letters", strings.Repeat("a", 1001), "", "The notice is 1001 letters long; it can be at most 1000. Shorten it."},
		{"a hidden control character", "A\x07B", "", "The notice has a hidden control character. Write it again without it."},
		{"not UTF-8", "A\xffB", "", "The notice is not valid text."},
	} {
		got, err := Clean(c.in)
		if got != c.want || (err == nil) != (c.why == "") || (err != nil && err.Error() != c.why) {
			t.Errorf("%s: got %q, %v", c.name, got, err)
		}
	}
}

func TestSaveReadAndTakeDown(t *testing.T) {
	s := openStore(t)
	if n, err := s.Read(); err != nil || n != (Notice{}) || n.Shown(now) {
		t.Fatalf("nothing saved: %+v %v", n, err)
	}
	until := now.Add(72 * time.Hour)
	saved, err := s.Save(" Maintenance on Friday. ", until, "zubair", 0, now)
	want := Notice{Text: "Maintenance on Friday.", Until: until, ChangedAt: now, By: "zubair", Revision: 1}
	if err != nil || saved != want {
		t.Fatalf("save: %+v %v", saved, err)
	}
	if again, err := s.Read(); err != nil || again != want {
		t.Fatalf("read: %+v %v", again, err)
	}
	if !saved.Shown(now) || !saved.Shown(until.Add(-time.Second)) || saved.Shown(until) {
		t.Fatal("it is shown until the time it ends, and not after")
	}
	info, err := os.Stat(s.Path())
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("file: %v %v", info, err)
	}
	// Taken down: the time goes with the text, and the revision still rises.
	down, err := s.Save("", until, "", 1, now.Add(time.Hour))
	if err != nil || down.Text != "" || !down.Until.IsZero() || down.Revision != 2 || down.Shown(now) {
		t.Fatalf("taken down: %+v %v", down, err)
	}
	// No end: it stays.
	stays, err := s.Save("Call us on the new number.", time.Time{}, "", 2, now)
	if err != nil || !stays.Shown(now.AddDate(5, 0, 0)) {
		t.Fatalf("no end: %+v %v", stays, err)
	}
}

func TestSaveRefusesAWrongEnd(t *testing.T) {
	s := openStore(t)
	for name, until := range map[string]time.Time{"now": now, "past": now.Add(-time.Minute), "over a year": now.Add(MaxAhead + time.Hour)} {
		var field *FieldError
		if _, err := s.Save("Closed.", until, "", 0, now); !errors.As(err, &field) || field.Field != "until" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n, err := s.Read(); err != nil || n != (Notice{}) {
		t.Fatalf("something was saved: %+v %v", n, err)
	}
	if _, err := s.Save("Closed.", now.Add(MaxAhead), "", 0, now); err != nil {
		t.Fatalf("a year ahead: %v", err)
	}
}

func TestStaleSaveChangesNothing(t *testing.T) {
	s := openStore(t)
	first, err := s.Save("First.", time.Time{}, "a", 0, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save("Second.", time.Time{}, "b", 0, now); !errors.Is(err, ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	if n, err := s.Read(); err != nil || n != first {
		t.Fatalf("changed: %+v %v", n, err)
	}
	// Of many saves over one revision, one is kept.
	var wg sync.WaitGroup
	var mu sync.Mutex
	kept := 0
	for range 20 {
		wg.Go(func() {
			if _, err := s.Save("Race.", time.Time{}, "", 1, now); err == nil {
				mu.Lock()
				kept++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if kept != 1 {
		t.Fatalf("%d saves were kept", kept)
	}
}

// A file this package did not write is never read as no notice, and a save
// leaves it where it is.
func TestUnreadableFileStays(t *testing.T) {
	for name, raw := range map[string]string{
		"not JSON":        "{",
		"empty":           "",
		"another version": `{"version":2,"notice":{"text":"a","revision":1}}`,
		"no revision":     `{"version":1,"notice":{"text":"a"}}`,
		"unknown field":   `{"version":1,"notice":{"text":"a","revision":1},"more":1}`,
		"two values":      `{"version":1,"notice":{"text":"a","revision":1}} {}`,
		"a control":       `{"version":1,"notice":{"text":"a\u0007b","revision":1}}`,
		"too large":       `{"version":1,"notice":{"text":"` + strings.Repeat("a", maxFileBytes) + `","revision":1}}`,
	} {
		s := openStore(t)
		if err := os.WriteFile(s.Path(), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: read: %v", name, err)
		}
		if _, err := s.Save("New.", time.Time{}, "", 0, now); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: save: %v", name, err)
		}
		if kept, err := os.ReadFile(s.Path()); err != nil || string(kept) != raw {
			t.Errorf("%s: the file was changed: %v", name, err)
		}
	}
}
