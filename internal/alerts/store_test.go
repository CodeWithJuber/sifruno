package alerts

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"sifruno/internal/hostaccounts"
)

// secretHook is a synthetic address with a token-like path: it must never
// leave the store except to the sender.
const secretHook = "https://hooks.example.test/services/SYNTHETIC-TOKEN-7f3a9c"

// realTempDir is a temporary folder with symbolic links resolved, as
// securestate requires.
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func openStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(realTempDir(t), "alerts"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func ptr[T any](v T) *T { return &v }

func TestStoreRoundTripsRecoveryAtWebsiteCapacity(t *testing.T) {
	accounts := fakeAccounts{}
	var jobs fakeJobs
	for i := range 2000 {
		id := fmt.Sprintf("%032x", i)
		jobs = append(jobs, id)
		accounts.list = append(accounts.list, hostaccounts.Account{
			ID: id, Domain: fmt.Sprintf("shop-%d.example.com", i), State: "recovery_required",
		})
	}
	findings, err := (RecoveryCheck{Accounts: accounts, Jobs: jobs}).Run(t.Context(), now)
	if err != nil || len(findings) != len(jobs) {
		t.Fatalf("recovery findings: %d, %v", len(findings), err)
	}
	store := openStore(t)
	if _, err := store.update(func(r *Record) error {
		r.Current, r.Reported = findings, findings
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Read()
	if err != nil || len(got.Current) != len(jobs) || len(got.Reported) != len(jobs) {
		t.Fatalf("current %d, reported %d: %v", len(got.Current), len(got.Reported), err)
	}
}

func TestOversizedAlertUpdateKeepsPreviousRecord(t *testing.T) {
	store := openStore(t)
	if _, err := store.SaveSettings(false, nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.update(func(r *Record) error {
		r.Current = []Finding{{Detail: strings.Repeat("x", maxFileBytes)}}
		return nil
	}); err == nil {
		t.Fatal("accepted an unreadable record")
	}
	got, err := store.Read()
	if err != nil || got.Revision != 1 || len(got.Current) != 0 {
		t.Fatalf("previous settings lost: revision %d, %v", got.Revision, err)
	}
}

func TestStoreSavesSettingsWithModes(t *testing.T) {
	s := openStore(t)
	r, err := s.Read()
	if err != nil || r.Enabled || r.Webhook != "" || r.Revision != 0 {
		t.Fatalf("empty: %+v %v", r, err)
	}
	r, err = s.SaveSettings(true, ptr(secretHook), 0)
	if err != nil || !r.Enabled || r.Webhook != secretHook || r.Revision != 1 || r.WebhookHost() != "hooks.example.test" {
		t.Fatalf("save: %+v %v", r, err)
	}
	info, err := os.Stat(s.Path())
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("file mode: %v %v", info.Mode(), err)
	}
	dir, err := os.Stat(filepath.Dir(s.Path()))
	if err != nil || dir.Mode().Perm() != 0700 {
		t.Fatalf("folder mode: %v %v", dir.Mode(), err)
	}
	// A missing key keeps the address; an empty one removes it.
	if r, err = s.SaveSettings(false, nil, 1); err != nil || r.Webhook != secretHook || r.Enabled {
		t.Fatalf("keep: %+v %v", r, err)
	}
	if r, err = s.SaveSettings(false, ptr(""), 2); err != nil || r.Webhook != "" || r.WebhookHost() != "" || r.Revision != 3 {
		t.Fatalf("remove: %+v %v", r, err)
	}
	// Stale: nothing changes.
	if _, err = s.SaveSettings(true, ptr(secretHook), 1); !errors.Is(err, ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	if r, _ = s.Read(); r.Enabled || r.Webhook != "" || r.Revision != 3 {
		t.Fatalf("stale changed it: %+v", r)
	}
	// No temporary files left behind.
	entries, _ := os.ReadDir(filepath.Dir(s.Path()))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("left %s", e.Name())
		}
	}
}

func TestWebhookShape(t *testing.T) {
	for _, ok := range []string{secretHook, "https://10.0.0.5:8443/hook", "https://chat.example.com/hooks/abc?x=1"} {
		if err := ValidWebhook(ok); err != nil {
			t.Fatalf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://hooks.example.test/x", "ftp://x", "https://", "https:///x", "https://user:pw@hooks.example.test/x", "https://hooks.example.test/a b", "https://hooks.example.test/a\nb", "https://hooks.example.test\\x", "javascript:alert(1)", "https://h.example.test/" + strings.Repeat("a", MaxWebhook)} {
		if err := ValidWebhook(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
		if strings.Contains(ErrWebhook.Error(), "example.test") {
			t.Fatal("the refusal quotes the address")
		}
	}
	s := openStore(t)
	if _, err := s.SaveSettings(true, ptr("http://hooks.example.test/x"), 0); !errors.Is(err, ErrWebhook) {
		t.Fatalf("http saved: %v", err)
	}
	if _, err := os.Stat(s.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused save wrote the file")
	}
}

// A damaged file is an error, never an empty record, and nothing
// overwrites it: a save and an evaluation both leave it.
func TestDamagedFileIsKept(t *testing.T) {
	s := openStore(t)
	for _, damaged := range []string{"{damaged", `{"version":2}`, `{"version":1,"webhook":"http://x"}`, `{"version":1,"extra":1}`} {
		if err := os.WriteFile(s.Path(), []byte(damaged), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("%s: %v", damaged, err)
		}
		if _, err := s.SaveSettings(true, ptr(secretHook), 0); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("save over %s: %v", damaged, err)
		}
		e := NewEvaluator(s, []Check{DiskCheck{Monitor: &fakeMonitor{percent: 95}}}, &recorder{}, "h", nil)
		e.RunOnce(t.Context())
		if raw, _ := os.ReadFile(s.Path()); string(raw) != damaged {
			t.Fatalf("overwritten: %q", raw)
		}
	}
}

// Saves from many goroutines: each one either wins its revision or is
// stale, and the revision ends at the number of wins.
func TestConcurrentSaves(t *testing.T) {
	s := openStore(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				r, err := s.Read()
				if err != nil {
					t.Error(err)
					return
				}
				if _, err := s.SaveSettings(true, ptr(secretHook), r.Revision); err == nil {
					mu.Lock()
					wins++
					mu.Unlock()
					return
				} else if !errors.Is(err, ErrStale) {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if r, err := s.Read(); err != nil || r.Revision != uint64(wins) || wins != 16 {
		t.Fatalf("%+v %v wins=%d", r, err, wins)
	}
}
