package hostcontact

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func openStore(t *testing.T) *Store {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(root, "host-contact"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var filled = Contact{Name: "HostLelo", Email: "support@example.com", Phone: "+1 (555) 010-0199", URL: "https://example.com/support"}

func TestEachFieldAtItsLimitAndShape(t *testing.T) {
	for _, c := range []struct {
		name  string
		in    Contact
		field string // "" when accepted
	}{
		{"empty record", Contact{}, ""},
		{"filled record", filled, ""},
		{"name of 80 bytes", Contact{Name: strings.Repeat("a", 80)}, ""},
		{"name of 81 bytes", Contact{Name: strings.Repeat("a", 81)}, "name"},
		{"name of 80 bytes in two-byte letters", Contact{Name: strings.Repeat("é", 40)}, ""},
		{"name of 82 bytes in two-byte letters", Contact{Name: strings.Repeat("é", 41)}, "name"},
		{"name with a line break", Contact{Name: "Host\nLelo"}, "name"},
		{"name with a tab", Contact{Name: "Host\tLelo"}, "name"},
		{"name with a space at the end", Contact{Name: "HostLelo "}, "name"},
		{"name not UTF-8", Contact{Name: "Host\xffLelo"}, "name"},
		{"email of 254 bytes", Contact{Email: strings.Repeat("a", 63) + "@" + strings.Repeat("b", 185) + ".test"}, ""},
		{"email of 255 bytes", Contact{Email: strings.Repeat("a", 64) + "@" + strings.Repeat("b", 185) + ".test"}, "email"},
		{"email without @", Contact{Email: "support.example.com"}, "email"},
		{"email with two @", Contact{Email: "a@b@example.com"}, "email"},
		{"email with a space", Contact{Email: "sup port@example.com"}, "email"},
		{"email with nothing before @", Contact{Email: "@example.com"}, "email"},
		{"phone of 40 bytes", Contact{Phone: strings.Repeat("1", 40)}, ""},
		{"phone of 41 bytes", Contact{Phone: strings.Repeat("1", 41)}, "phone"},
		{"phone with a letter", Contact{Phone: "+1 555 CALL"}, "phone"},
		{"phone without a digit", Contact{Phone: "+ ( ) - ."}, "phone"},
		{"https address", Contact{URL: "https://example.com/support?topic=a#b"}, ""},
		{"https address of 2048 bytes", Contact{URL: "https://example.com/" + strings.Repeat("a", 2048-20)}, ""},
		{"https address of 2049 bytes", Contact{URL: "https://example.com/" + strings.Repeat("a", 2049-20)}, "url"},
		{"http address", Contact{URL: "http://example.com/support"}, "url"},
		{"javascript address", Contact{URL: "javascript:alert(1)"}, "url"},
		{"data address", Contact{URL: "data:text/html,hi"}, "url"},
		{"relative address", Contact{URL: "/support"}, "url"},
		{"address with user and password", Contact{URL: "https://user:pass@example.com/"}, "url"},
		{"address with a user name", Contact{URL: "https://user@example.com/"}, "url"},
		{"address without a host", Contact{URL: "https:///support"}, "url"},
		{"address in capitals", Contact{URL: "HTTPS://example.com/"}, "url"},
		{"address with a backslash", Contact{URL: "https://example.com\\@evil.example/"}, "url"},
		{"address with a space", Contact{URL: "https://example.com/a b"}, "url"},
		{"address with a control character", Contact{URL: "https://example.com/\x7f"}, "url"},
	} {
		err := Validate(c.in)
		var fe *FieldError
		switch {
		case c.field == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.field != "" && (!errors.As(err, &fe) || fe.Field != c.field):
			t.Errorf("%s: want %s refused, got %v", c.name, c.field, err)
		}
	}
}

func TestMissingFileIsAnEmptyRecord(t *testing.T) {
	s := openStore(t)
	got, err := s.Read()
	if err != nil || got != (Saved{}) {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestSaveThenReadAndTheFileIsPrivate(t *testing.T) {
	s := openStore(t)
	saved, err := s.Save(filled, 0)
	if err != nil || saved.Contact != filled || saved.Revision != 1 {
		t.Fatalf("%+v %v", saved, err)
	}
	got, err := s.Read()
	if err != nil || got != saved {
		t.Fatalf("%+v %v", got, err)
	}
	info, err := os.Stat(s.Path())
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("file mode %v %v", info.Mode(), err)
	}
	dir, err := os.Stat(filepath.Dir(s.Path()))
	if err != nil || dir.Mode().Perm() != 0700 {
		t.Fatalf("folder mode %v %v", dir.Mode(), err)
	}
	// Clearing every field is a save like any other.
	cleared, err := s.Save(Contact{}, 1)
	if err != nil || cleared != (Saved{Revision: 2}) {
		t.Fatalf("%+v %v", cleared, err)
	}
	entries, _ := os.ReadDir(filepath.Dir(s.Path()))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("temporary file left: %s", e.Name())
		}
	}
}

func TestStaleSaveChangesNothing(t *testing.T) {
	s := openStore(t)
	if _, err := s.Save(filled, 0); err != nil {
		t.Fatal(err)
	}
	now, err := s.Save(Contact{Name: "Someone else"}, 0)
	if !errors.Is(err, ErrStale) || now.Contact != filled || now.Revision != 1 {
		t.Fatalf("%+v %v", now, err)
	}
	if got, _ := s.Read(); got.Contact != filled || got.Revision != 1 {
		t.Fatalf("changed: %+v", got)
	}
	if _, err := s.Save(Contact{Name: "Bad\x00"}, 1); err == nil {
		t.Fatal("invalid field saved")
	}
	if got, _ := s.Read(); got.Contact != filled {
		t.Fatalf("changed: %+v", got)
	}
}

func TestUnreadableFileIsAnErrorAndIsNotOverwritten(t *testing.T) {
	for name, content := range map[string]string{
		"not JSON":        "{not json",
		"empty":           "",
		"unknown key":     `{"version":1,"revision":1,"contact":{"name":"a"},"extra":1}`,
		"wrong version":   `{"version":2,"revision":1,"contact":{}}`,
		"invalid field":   `{"version":1,"revision":1,"contact":{"url":"javascript:alert(1)"}}`,
		"two JSON values": `{"version":1,"revision":1,"contact":{}} {}`,
	} {
		s := openStore(t)
		if err := os.WriteFile(s.Path(), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: read %v", name, err)
		}
		if _, err := s.Save(filled, 0); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: save %v", name, err)
		}
		if raw, _ := os.ReadFile(s.Path()); string(raw) != content {
			t.Errorf("%s: overwritten with %q", name, raw)
		}
	}
}

// Saves from many goroutines at once: each one that wins writes a whole
// record, and the file always reads as one of the records sent. Run with
// -race.
func TestConcurrentSavesKeepAWholeRecord(t *testing.T) {
	s := openStore(t)
	records := []Contact{
		filled,
		{Name: strings.Repeat("b", MaxName), Email: "b@example.com", Phone: "2", URL: "https://b.example.com/"},
		{Name: "C"},
	}
	var wg sync.WaitGroup
	for i := range 60 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for {
				current, err := s.Read()
				if err != nil {
					t.Error(err)
					return
				}
				if _, err := s.Save(records[i%len(records)], current.Revision); err == nil {
					return
				} else if !errors.Is(err, ErrStale) {
					t.Error(err)
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			got, err := s.Read()
			if err != nil {
				t.Error(err)
				return
			}
			if got.Revision != 0 && got.Contact != records[0] && got.Contact != records[1] && got.Contact != records[2] {
				t.Errorf("a mixed record: %+v", got)
			}
		}()
	}
	wg.Wait()
	if got, err := s.Read(); err != nil || got.Revision != 60 {
		t.Fatalf("%+v %v", got, err)
	}
}
