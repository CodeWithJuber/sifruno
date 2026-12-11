package suspendnote

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The same cases as web/src/lib/suspend-reason.test.mjs: the panel and the
// server trim and refuse alike, with the same words.
var reasonCases = []struct {
	name, in, out, why string
}{
	{"plain", "Invoice 1042 is unpaid", "Invoice 1042 is unpaid", ""},
	{"spaces around", "  Invoice 1042 is unpaid  ", "Invoice 1042 is unpaid", ""},
	{"empty", "", "", ""},
	{"only spaces", " \t ", "", ""},
	{"markup stays text", "<b>Unpaid</b> & <script>x</script>", "<b>Unpaid</b> & <script>x</script>", ""},
	{"Arabic", "الفاتورة 1042 غير مدفوعة", "الفاتورة 1042 غير مدفوعة", ""},
	{"200 letters", strings.Repeat("a", 200), strings.Repeat("a", 200), ""},
	{"200 letters of two bytes", strings.Repeat("é", 200), strings.Repeat("é", 200), ""},
	{"200 letters of four bytes", strings.Repeat("😀", 200), strings.Repeat("😀", 200), ""},
	{"201 letters", strings.Repeat("a", 201), "", "The reason is 201 letters long; it can be at most 200. Shorten it. Nothing changed."},
	{"a very long one", strings.Repeat("a", 100000), "", "The reason is 100000 letters long; it can be at most 200. Shorten it. Nothing changed."},
	{"line feed", "Unpaid\ninvoice", "", "The reason has a line break. Write it on one line. Nothing changed."},
	{"carriage return", "Unpaid\rinvoice", "", "The reason has a line break. Write it on one line. Nothing changed."},
	{"line separator", "Unpaid invoice", "", "The reason has a line break. Write it on one line. Nothing changed."},
	{"tab", "Unpaid\tinvoice", "", "The reason has a control character, such as a tab. Remove it. Nothing changed."},
	{"NUL", "Unpaid\x00invoice", "", "The reason has a control character, such as a tab. Remove it. Nothing changed."},
	{"escape", "Unpaid\x1b[31m", "", "The reason has a control character, such as a tab. Remove it. Nothing changed."},
}

func TestCleanReason(t *testing.T) {
	for _, c := range reasonCases {
		got, err := CleanReason(c.in)
		why := ""
		if err != nil {
			why = err.Error()
		}
		if got != c.out || why != c.why {
			t.Errorf("%s: %q, %q", c.name, got, why)
		}
	}
	if _, err := CleanReason("bad \xff text"); err == nil || err.Error() != "The reason is not valid text. Nothing changed." {
		t.Fatalf("invalid UTF-8: %v", err)
	}
}

const idA, idB = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"

func openStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "suspend-notes"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStoreKeepsReplacesAndRemoves(t *testing.T) {
	s := openStore(t)
	if notes, err := s.All(); err != nil || len(notes) != 0 {
		t.Fatalf("empty store: %v %v", notes, err)
	}
	at := time.Date(2026, 12, 11, 9, 30, 15, 500, time.FixedZone("x", 3600))
	first := Note{Reason: "Invoice 1042 is unpaid", SuspendedAt: at, By: "local-operator", Revision: 4}
	if err := s.Put(idA, first); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Get(idA)
	if err != nil || !ok || got.Reason != first.Reason || got.By != "local-operator" || got.Revision != 4 || !got.SuspendedAt.Equal(at.Truncate(time.Second)) || got.SuspendedAt.Location() != time.UTC {
		t.Fatalf("get: %+v %v %v", got, ok, err)
	}
	if _, ok, err := s.Get(idB); ok || err != nil {
		t.Fatalf("no note: %v %v", ok, err)
	}
	// The file is private.
	info, err := os.Stat(s.Path())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v %v", info.Mode(), err)
	}
	dir, err := os.Stat(filepath.Dir(s.Path()))
	if err != nil || dir.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode %v %v", dir.Mode(), err)
	}
	// Replaced whole; another website's note is untouched.
	if err := s.Put(idB, Note{SuspendedAt: at, By: "admin", Revision: 2}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(idA, Note{Reason: "Abuse report 77", SuspendedAt: at, By: "admin", Revision: 5}); err != nil {
		t.Fatal(err)
	}
	notes, err := s.All()
	if err != nil || len(notes) != 2 || notes[idA].Reason != "Abuse report 77" || notes[idB].Reason != "" {
		t.Fatalf("all: %+v %v", notes, err)
	}
	// RemoveIf leaves a note that changed since it was seen.
	if err := s.RemoveIf(idA, first); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Get(idA); !ok {
		t.Fatal("RemoveIf removed a newer note")
	}
	if err := s.RemoveIf(idA, notes[idA]); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Get(idA); ok {
		t.Fatal("RemoveIf kept the note it saw")
	}
	if err := s.Remove(idB); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(idB); err != nil {
		t.Fatalf("removing nothing: %v", err)
	}
	if notes, err := s.All(); err != nil || len(notes) != 0 {
		t.Fatalf("after removes: %v %v", notes, err)
	}
	// No temporary file is left behind.
	entries, _ := os.ReadDir(filepath.Dir(s.Path()))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("left %s", e.Name())
		}
	}
}

func TestStoreRefusesWhatItWouldNotWrite(t *testing.T) {
	s := openStore(t)
	for name, c := range map[string]struct {
		id string
		n  Note
	}{
		"not an id":     {"not-an-id", Note{Reason: "x"}},
		"upper case id": {strings.ToUpper(idA), Note{Reason: "x"}},
		"untrimmed":     {idA, Note{Reason: " x"}},
		"line break":    {idA, Note{Reason: "a\nb"}},
		"too long":      {idA, Note{Reason: strings.Repeat("a", 201)}},
	} {
		if err := s.Put(c.id, c.n); err == nil {
			t.Errorf("%s: kept", name)
		}
	}
	if _, err := os.Stat(s.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused note wrote the file: %v", err)
	}
}

// A file that is not one this package wrote is an error on every call, and
// no save replaces it.
func TestStoreDamagedFileIsKept(t *testing.T) {
	for name, content := range map[string]string{
		"not JSON":        "{damaged",
		"another version": `{"version":2,"notes":{}}`,
		"unknown key":     `{"version":1,"notes":{},"extra":1}`,
		"bad id":          `{"version":1,"notes":{"x":{"reason":"","suspended_at":"2026-12-11T09:30:00Z","by":"a","revision":1}}}`,
		"bad reason":      `{"version":1,"notes":{"` + idA + `":{"reason":"a\nb","suspended_at":"2026-12-11T09:30:00Z","by":"a","revision":1}}}`,
		"two values":      `{"version":1,"notes":{}} {}`,
	} {
		s := openStore(t)
		if err := os.WriteFile(s.Path(), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.All(); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: All %v", name, err)
		}
		if _, _, err := s.Get(idA); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: Get %v", name, err)
		}
		if err := s.Put(idA, Note{Reason: "x", Revision: 1}); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: Put %v", name, err)
		}
		if err := s.Remove(idA); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: Remove %v", name, err)
		}
		if raw, _ := os.ReadFile(s.Path()); string(raw) != content {
			t.Errorf("%s: overwritten: %q", name, raw)
		}
	}
}

// Requests at once each keep their own website's note.
func TestStoreIsSafeForRequestsAtOnce(t *testing.T) {
	s := openStore(t)
	var wg sync.WaitGroup
	ids := []string{}
	for i := range 20 {
		id := strings.Repeat(string("0123456789abcdef"[i%16]), 31) + string("0123456789abcdef"[i/16])
		ids = append(ids, id)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Put(id, Note{Reason: "Reason " + id[:4], Revision: uint64(i + 1)}); err != nil {
				t.Error(err)
			}
			_, _, _ = s.Get(id)
		}()
	}
	wg.Wait()
	notes, err := s.All()
	if err != nil || len(notes) != len(ids) {
		t.Fatalf("%d notes, %v", len(notes), err)
	}
}
