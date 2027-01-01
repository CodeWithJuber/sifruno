package adminnote

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The same cases as web/src/lib/website-note.test.mjs: the panel and the
// server trim and refuse alike, with the same words.
var textCases = []struct {
	name, in, out, why string
}{
	{"plain", "Pays by bank transfer", "Pays by bank transfer", ""},
	{"spaces around", " \n Pays by bank transfer \t\n", "Pays by bank transfer", ""},
	{"empty", "", "", ""},
	{"only spaces", " \t\r\n ", "", ""},
	{"only letters nobody can see", "\u200b \u2060\n\ufeff", "", ""},
	{"an emoji of several joined", "👩\u200d💻", "👩\u200d💻", ""},
	{"lines and a tab", "Plan\tStarter\n\nAsk before an update", "Plan\tStarter\n\nAsk before an update", ""},
	{"new lines from Windows", "one\r\ntwo\r\nthree", "one\ntwo\nthree", ""},
	{"every other new line", "a\rb\vc\fd\u0085e\u2028f\u2029g", "a\nb\nc\nd\ne\nf\ng", ""},
	{"markup stays text", "<b>Unpaid</b> & <script>x</script>", "<b>Unpaid</b> & <script>x</script>", ""},
	{"Arabic", "يدفع كل شهر", "يدفع كل شهر", ""},
	{"1000 letters of four bytes", strings.Repeat("😀", 1000), strings.Repeat("😀", 1000), ""},
	{"1001 letters", strings.Repeat("a", 1001), "", "The note is 1001 letters long; it can be at most 1000. Shorten it. Nothing changed."},
	{"NUL", "a\x00b", "", "The note has a hidden control character. Write it again without it. Nothing changed."},
	{"escape", "a\x1b[31m", "", "The note has a hidden control character. Write it again without it. Nothing changed."},
}

func TestClean(t *testing.T) {
	for _, c := range textCases {
		got, err := Clean(c.in)
		why := ""
		if err != nil {
			why = err.Error()
		}
		if got != c.out || why != c.why {
			t.Errorf("%s: %q, %q", c.name, got, why)
		}
	}
	if _, err := Clean("bad \xff text"); err == nil || err.Error() != "The note is not valid text. Nothing changed." {
		t.Fatalf("invalid UTF-8: %v", err)
	}
}

const idA, idB = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"

var at = time.Date(2027, 1, 1, 10, 20, 30, 999, time.FixedZone("here", 3600))

func openStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "admin-notes"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func set(t *testing.T, s *Store, id, text string, expected uint64) Note {
	t.Helper()
	n, _, err := s.Set(id, text, "amina", expected, at)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// A note is kept with who and when, changed from the revision the admin saw,
// and removed by an empty one. Another Store on the folder reads the same.
func TestSetChangesAndRemoves(t *testing.T) {
	s := openStore(t)
	if notes, err := s.All(); err != nil || len(notes) != 0 {
		t.Fatalf("empty store: %v %v", notes, err)
	}
	first := set(t, s, idA, "Pays by bank transfer", 0)
	if first.Revision != 1 || first.By != "amina" || first.ChangedAt.Format(time.RFC3339) != "2027-01-01T09:20:30Z" {
		t.Fatalf("first %+v", first)
	}
	other := set(t, s, idB, "Ask before an update", 0)
	second := set(t, s, idA, "Pays by card\nsince May", first.Revision)
	if second.Revision <= other.Revision {
		t.Fatalf("revisions %d then %d", other.Revision, second.Revision)
	}
	again, err := Open(filepath.Dir(s.Path()))
	if err != nil {
		t.Fatal(err)
	}
	notes, err := again.All()
	if err != nil || len(notes) != 2 || notes[idA] != second || notes[idB] != other {
		t.Fatalf("read again %+v %v", notes, err)
	}
	if n, there, err := s.Set(idA, "", "amina", second.Revision, at); err != nil || there || n != (Note{}) {
		t.Fatalf("removed %+v %v %v", n, there, err)
	}
	if notes, _ := s.All(); len(notes) != 1 {
		t.Fatalf("after the removal %+v", notes)
	}
}

// A change that names another revision than the note has changes nothing and
// answers the note as it is: also after the note was removed and written
// again, whose revision is a new one.
func TestSetRefusesAStaleChange(t *testing.T) {
	s := openStore(t)
	first := set(t, s, idA, "one", 0)
	for _, expected := range []uint64{0, first.Revision + 1} {
		if n, there, err := s.Set(idA, "two", "bilal", expected, at); !errors.Is(err, ErrStale) || !there || n != first {
			t.Fatalf("revision %d: %+v %v %v", expected, n, there, err)
		}
	}
	set(t, s, idA, "", first.Revision)
	if _, _, err := s.Set(idA, "two", "bilal", first.Revision, at); !errors.Is(err, ErrStale) {
		t.Fatalf("removed since: %v", err)
	}
	back := set(t, s, idA, "one", 0)
	if back.Revision == first.Revision {
		t.Fatalf("the revision %d came back", back.Revision)
	}
	if _, _, err := s.Set(idA, "", "bilal", first.Revision, at); !errors.Is(err, ErrStale) {
		t.Fatalf("an old page removed the new note: %v", err)
	}
}

// Saving the same words again keeps who wrote them and when.
func TestSetTheSameTextChangesNothing(t *testing.T) {
	s := openStore(t)
	first := set(t, s, idA, "one", 0)
	n, there, err := s.Set(idA, "one", "bilal", first.Revision, at.Add(time.Hour))
	if err != nil || !there || n != first {
		t.Fatalf("%+v %v %v", n, there, err)
	}
	if n, there, err := s.Set(idB, "", "bilal", 0, at); err != nil || there || n != (Note{}) {
		t.Fatalf("nothing removed: %+v %v %v", n, there, err)
	}
}

func TestSetRefusesWhatIsNotChecked(t *testing.T) {
	s := openStore(t)
	if _, _, err := s.Set("not-an-id", "one", "", 0, at); !errors.Is(err, ErrAccount) {
		t.Fatal(err)
	}
	var bad *TextError
	for _, text := range []string{" one", "a\r\nb", "a\x00", strings.Repeat("a", 1001)} {
		if _, _, err := s.Set(idA, text, "", 0, at); !errors.As(err, &bad) {
			t.Fatalf("%q: %v", text, err)
		}
	}
	if _, err := os.Stat(s.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a file was written: %v", err)
	}
}

func TestForget(t *testing.T) {
	s := openStore(t)
	if err := s.Forget(idA); err != nil {
		t.Fatal(err)
	}
	set(t, s, idA, "one", 0)
	kept := set(t, s, idB, "two", 0)
	if err := s.Forget(idA); err != nil {
		t.Fatal(err)
	}
	if notes, err := s.All(); err != nil || len(notes) != 1 || notes[idB] != kept {
		t.Fatalf("%+v %v", notes, err)
	}
}

// A file this package did not write is never read as no notes, and neither a
// save nor a delete replaces it.
func TestUnreadableFileIsLeftAlone(t *testing.T) {
	note := func(text, revision string) string {
		return `{"version":1,"changes":1,"notes":{"` + idA + `":{"text":"` + text + `","changed_at":"2027-01-01T00:00:00Z","revision":` + revision + `}}}`
	}
	for name, content := range map[string]string{
		"not JSON":               "{",
		"two values":             `{"version":1,"changes":0,"notes":{}} {}`,
		"another version":        `{"version":2,"changes":0,"notes":{}}`,
		"an unknown field":       `{"version":1,"changes":0,"notes":{},"more":1}`,
		"an id of another form":  strings.Replace(note("one", "1"), idA, "x", 1),
		"an empty note":          note("", "1"),
		"a note not trimmed":     note(" one", "1"),
		"a note without a count": note("one", "0"),
		"a count not reached":    note("one", "2"),
	} {
		s := openStore(t)
		if err := os.WriteFile(s.Path(), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.All(); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("%s: read: %v", name, err)
		}
		if _, _, err := s.Set(idB, "one", "", 0, at); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("%s: set: %v", name, err)
		}
		if err := s.Forget(idA); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("%s: forget: %v", name, err)
		}
		if raw, err := os.ReadFile(s.Path()); err != nil || string(raw) != content {
			t.Fatalf("%s: the file changed: %q %v", name, raw, err)
		}
	}
}

// The notes are the admin's: nobody else on the server reads the file, and a
// save leaves no second copy of it behind.
func TestFileIsPrivate(t *testing.T) {
	s := openStore(t)
	set(t, s, idA, "Owes two months <b>", 0)
	raw, err := os.ReadFile(s.Path())
	if err != nil || !strings.Contains(string(raw), "Owes two months <b>") {
		t.Fatalf("%q %v", raw, err)
	}
	if left, err := filepath.Glob(s.Path() + ".tmp-*"); err != nil || len(left) != 0 {
		t.Fatalf("%v %v", left, err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	for path, want := range map[string]os.FileMode{s.Path(): 0600, filepath.Dir(s.Path()): 0700} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s: %v %v", path, info.Mode(), err)
		}
	}
}

// The largest notes on as many websites as a server holds still fit.
func TestTheLargestNotesFit(t *testing.T) {
	s := openStore(t)
	v := file{Changes: 2000, Notes: map[string]Note{}}
	for i := range 2000 {
		id := strings.Repeat("0", 28) + string([]byte{"0123456789abcdef"[i>>12&15], "0123456789abcdef"[i>>8&15], "0123456789abcdef"[i>>4&15], "0123456789abcdef"[i&15]})
		v.Notes[id] = Note{Text: strings.Repeat("😀", 1000), ChangedAt: at.UTC().Truncate(time.Second), By: strings.Repeat("a", 32), Revision: uint64(i + 1)}
	}
	if err := s.write(v); err != nil {
		t.Fatal(err)
	}
	if notes, err := s.All(); err != nil || len(notes) != 2000 {
		t.Fatalf("%d %v", len(notes), err)
	}
	// Past the bound a save is refused, so the file stays one a read takes.
	for i := range 4000 {
		id := strings.Repeat("1", 28) + string([]byte{"0123456789abcdef"[i>>12&15], "0123456789abcdef"[i>>8&15], "0123456789abcdef"[i>>4&15], "0123456789abcdef"[i&15]})
		v.Notes[id] = Note{Text: strings.Repeat("😀", 1000), ChangedAt: at, Revision: 1}
	}
	if err := s.write(v); !errors.Is(err, ErrFull) {
		t.Fatal(err)
	}
	if notes, err := s.All(); err != nil || len(notes) != 2000 {
		t.Fatalf("after the refusal: %d %v", len(notes), err)
	}
}
