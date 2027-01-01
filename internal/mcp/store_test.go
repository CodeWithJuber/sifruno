package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func openStore(t *testing.T) *Store {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(dir, "mcp"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSetting(t *testing.T) {
	s := openStore(t)
	if v, err := s.Read(); err != nil || v != (Setting{}) || s.On() {
		t.Fatalf("before anyone saved it: %+v %v", v, err)
	}
	if v, err := s.Save(true, 0); err != nil || v != (Setting{On: true, Revision: 1}) || !s.On() {
		t.Fatalf("on: %+v %v", v, err)
	}
	if _, err := s.Save(false, 0); !errors.Is(err, ErrStale) || !s.On() {
		t.Fatalf("an older page saved over it: %v", err)
	}
	// Another panel process reads the same file.
	if again, err := Open(filepath.Dir(s.Path())); err != nil || !again.On() {
		t.Fatalf("after a restart: %v", err)
	}
	info, err := os.Stat(s.Path())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the file's mode: %v %v", info, err)
	}
	if v, err := s.Save(false, 1); err != nil || v.Revision != 2 || s.On() {
		t.Fatalf("off: %+v %v", v, err)
	}
}

func TestSettingThatCannotBeRead(t *testing.T) {
	for name, text := range map[string]string{"not JSON": "on", "another version": `{"version":2,"revision":1,"on":true}`, "no revision": `{"version":1,"on":true}`,
		"more": `{"version":1,"revision":1,"on":true,"tools":"all"}`, "two": `{"version":1,"revision":1,"on":true}{}`} {
		s := openStore(t)
		if err := os.WriteFile(s.Path(), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(); !errors.Is(err, ErrUnreadable) || s.On() {
			t.Errorf("%s: %v, on %t", name, err, s.On())
		}
		if _, err := s.Save(true, 0); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s was replaced: %v", name, err)
		}
	}
}

func TestLimits(t *testing.T) {
	l := NewLimits()
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	for i := range burst {
		if _, ok := l.Allow("a"); !ok {
			t.Fatalf("request %d was refused", i+1)
		}
	}
	if retry, ok := l.Allow("a"); ok || retry != 1 {
		t.Fatalf("past the burst: %t, retry after %d", ok, retry)
	}
	if _, ok := l.Allow("b"); !ok {
		t.Fatal("another token pays for the first")
	}
	now = now.Add(time.Second)
	for range perSecond {
		if _, ok := l.Allow("a"); !ok {
			t.Fatal("no request comes back with time")
		}
	}
	if _, ok := l.Allow("a"); ok {
		t.Fatal("more came back than should")
	}
	// Counts of tokens that are gone do not pile up.
	for i := range maxCounted * 3 {
		now = now.Add(time.Minute)
		l.Allow(string(rune('A' + i)))
	}
	if len(l.tokens) > maxCounted {
		t.Fatalf("%d counts are kept", len(l.tokens))
	}
}

func TestRunsFewTogether(t *testing.T) {
	l := NewLimits()
	release, started := make(chan struct{}), make(chan struct{})
	done := make(chan error, together)
	for i := range together {
		go func() {
			_, err := l.Run(context.Background(), string(rune('a'+i/tokenTogether)), func() (any, error) { started <- struct{}{}; <-release; return nil, nil })
			done <- err
		}()
		<-started
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	var refusal *Refusal
	if _, err := l.Run(ctx, "z", func() (any, error) { t.Error("one too many ran"); return nil, nil }); !errors.As(err, &refusal) {
		t.Fatalf("one too many: %v", err)
	}
	close(release)
	for range together {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if v, err := l.Run(context.Background(), "z", func() (any, error) { return 1, nil }); v != 1 || err != nil {
		t.Fatalf("after them: %v %v", v, err)
	}
}

// One token's long questions leave places for the others.
func TestOneTokenLeavesPlaces(t *testing.T) {
	l := NewLimits()
	release, started := make(chan struct{}), make(chan struct{})
	done := make(chan error, tokenTogether)
	for range tokenTogether {
		go func() {
			_, err := l.Run(context.Background(), "a", func() (any, error) { started <- struct{}{}; <-release; return nil, nil })
			done <- err
		}()
		<-started
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	var refusal *Refusal
	if _, err := l.Run(ctx, "a", func() (any, error) { t.Error("one too many of a token ran"); return nil, nil }); !errors.As(err, &refusal) {
		t.Fatalf("one too many of a token: %v", err)
	}
	if v, err := l.Run(context.Background(), "b", func() (any, error) { return 1, nil }); v != 1 || err != nil {
		t.Fatalf("another token: %v %v", v, err)
	}
	close(release)
	for range tokenTogether {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}
