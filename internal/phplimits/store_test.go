package phplimits

import (
	"errors"
	"maps"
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
	s, err := Open(filepath.Join(root, "php-limits"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var filled = Limits{"memory_limit": "512m", "upload_max_filesize": "256M", "post_max_size": "256M", "max_execution_time": "300", "max_input_time": "300", "max_input_vars": "10000"}

func TestNothingSavedAllowsNothing(t *testing.T) {
	got, err := openStore(t).Read()
	if err != nil || got.Revision != 0 || got.Limits == nil || len(got.Limits) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestSaveThenReadAndTheFileIsPrivate(t *testing.T) {
	s := openStore(t)
	want := maps.Clone(filled)
	want["memory_limit"] = "512M"
	saved, err := s.Save(filled, 0)
	if err != nil || saved.Revision != 1 || !maps.Equal(saved.Limits, want) {
		t.Fatalf("%+v %v", saved, err)
	}
	if got, err := s.Read(); err != nil || got.Revision != 1 || !maps.Equal(got.Limits, want) {
		t.Fatalf("read back %+v %v", got, err)
	}
	info, err := os.Stat(s.Path())
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("mode %v %v", info.Mode(), err)
	}
	// An empty value is no limit, as a missing one is; clearing all is a record.
	saved, err = s.Save(Limits{"memory_limit": "", "max_input_vars": "3000"}, 1)
	if err != nil || saved.Revision != 2 || !maps.Equal(saved.Limits, Limits{"max_input_vars": "3000"}) {
		t.Fatalf("one limit %+v %v", saved, err)
	}
	if saved, err = s.Save(nil, 2); err != nil || saved.Revision != 3 || len(saved.Limits) != 0 {
		t.Fatalf("cleared %+v %v", saved, err)
	}
	if got, err := s.Read(); err != nil || got.Revision != 3 || len(got.Limits) != 0 {
		t.Fatalf("cleared, read back %+v %v", got, err)
	}
	if files, _ := filepath.Glob(filepath.Join(filepath.Dir(s.Path()), "*.tmp-*")); len(files) != 0 {
		t.Fatalf("left behind %v", files)
	}
}

func TestEachLimitIsHeldToItsSettingsRange(t *testing.T) {
	s := openStore(t)
	for _, c := range []struct {
		name string
		in   Limits
		bad  string // the setting named, "" when saved
	}{
		{"the most memory a website can have", Limits{"memory_limit": "65536M"}, ""},
		{"more than that", Limits{"memory_limit": "65537M"}, "memory_limit"},
		{"less than PHP needs", Limits{"memory_limit": "31M"}, "memory_limit"},
		{"no limit at all", Limits{"memory_limit": "-1"}, "memory_limit"},
		{"a number without a unit", Limits{"upload_max_filesize": "64"}, "upload_max_filesize"},
		{"more than 2G", Limits{"upload_max_filesize": "3G"}, "upload_max_filesize"},
		{"a post below an upload", Limits{"upload_max_filesize": "64M", "post_max_size": "32M"}, "post_max_size"},
		{"no end to a page", Limits{"max_execution_time": "0"}, "max_execution_time"},
		{"more than an hour", Limits{"max_input_time": "3601"}, "max_input_time"},
		{"too few fields", Limits{"max_input_vars": "99"}, "max_input_vars"},
		{"a line break", Limits{"max_input_vars": "3000\n"}, "max_input_vars"},
		{"another setting", Limits{"open_basedir": "/"}, "open_basedir"},
	} {
		before, _ := s.Read()
		_, err := s.Save(c.in, before.Revision)
		var value *ValueError
		switch {
		case c.bad == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.bad != "" && (!errors.As(err, &value) || value.Name != c.bad || value.Reason == "" || strings.Contains(value.Reason, "this website's")):
			t.Errorf("%s: want %s refused, got %v", c.name, c.bad, err)
		case c.bad != "":
			if after, _ := s.Read(); after.Revision != before.Revision {
				t.Errorf("%s: saved", c.name)
			}
		}
	}
}

func TestAStaleSaveChangesNothing(t *testing.T) {
	s := openStore(t)
	if _, err := s.Save(filled, 0); err != nil {
		t.Fatal(err)
	}
	if now, err := s.Save(Limits{}, 0); !errors.Is(err, ErrStale) || now.Revision != 1 {
		t.Fatalf("%+v %v", now, err)
	}
	// Of many saves over one revision, one is kept.
	var wg sync.WaitGroup
	results := make([]error, 8)
	for i := range results {
		wg.Go(func() { _, results[i] = s.Save(Limits{"max_input_vars": "3000"}, 1) })
	}
	wg.Wait()
	kept := 0
	for _, err := range results {
		if err == nil {
			kept++
		} else if !errors.Is(err, ErrStale) {
			t.Fatal(err)
		}
	}
	if got, _ := s.Read(); kept != 1 || got.Revision != 2 {
		t.Fatalf("kept %d, revision %d", kept, got.Revision)
	}
}

func TestADamagedFileIsNeitherReadNorReplaced(t *testing.T) {
	for name, content := range map[string]string{
		"empty":             "",
		"not JSON":          "memory_limit=512M",
		"another version":   `{"version":2,"revision":1,"limits":{}}`,
		"no revision":       `{"version":1,"limits":{}}`,
		"no limits":         `{"version":1,"revision":1}`,
		"an unknown field":  `{"version":1,"revision":1,"limits":{},"all":true}`,
		"an unknown name":   `{"version":1,"revision":1,"limits":{"open_basedir":"/"}}`,
		"a value out of it": `{"version":1,"revision":1,"limits":{"max_execution_time":"99999"}}`,
		"another form":      `{"version":1,"revision":1,"limits":{"memory_limit":"512m"}}`,
		"an empty limit":    `{"version":1,"revision":1,"limits":{"memory_limit":""}}`,
		"two records":       `{"version":1,"revision":1,"limits":{}} {}`,
		"far too long":      `{"version":1,"revision":1,"limits":{}}` + strings.Repeat(" ", maxFileBytes),
	} {
		s := openStore(t)
		if err := os.WriteFile(s.Path(), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Read(); !errors.Is(err, ErrUnreadable) || len(got.Limits) != 0 {
			t.Errorf("%s: read %+v %v", name, got, err)
		}
		if _, err := s.Save(filled, 1); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: saved over: %v", name, err)
		}
		if raw, _ := os.ReadFile(s.Path()); string(raw) != content {
			t.Errorf("%s: the file changed", name)
		}
	}
}
