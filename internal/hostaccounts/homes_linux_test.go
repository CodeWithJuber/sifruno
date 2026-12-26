package hostaccounts

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// strayHome is a native whose homes folder holds one entry that is no
// account's.
type strayHome struct {
	*fakeNative
	path string
}

func (s *strayHome) GuardHomes([]record) error {
	if s.path == "" {
		return nil
	}
	return homesError(s.path)
}

// The folder's name goes from the check, over the wire, to the panel, and
// into the broker's log. What cannot be shown is left out, and the answer is
// a recovery all the same.
func TestHomesErrorTravels(t *testing.T) {
	for path, want := range map[string]string{
		"/home/jane":                          "/home/jane",
		"/home/a b":                           "/home/a b",
		"/home/\x1b[2J":                       "",
		"/home/\xff":                          "",
		"/home/" + strings.Repeat("a", 2<<10): "",
	} {
		w := httptest.NewRecorder()
		writeError(w, homesError(path))
		if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), `"home"`) != (want != "") {
			t.Fatalf("%q: %d %s", path, w.Code, w.Body)
		}
		c := &client{configured: true, http: &http.Client{Transport: previewRoundTrip(func(*http.Request) (*http.Response, error) { return w.Result(), nil })}}
		_, err := c.List(t.Context())
		var homes *HomesError
		if !errors.Is(err, ErrRecovery) || errors.As(err, &homes) != (want != "") || want != "" && homes.Path != want {
			t.Fatalf("%q: the panel got %v", path, err)
		}
	}
}

// The account list says which folder it is, once it is gone the list is
// back, and every other operation refuses with a recovery as before.
func TestListNamesTheFolderInTheHomesFolder(t *testing.T) {
	s, f, _ := setupStore(t)
	log := captureRecoveryLog(t)
	stray := &strayHome{fakeNative: f, path: "/home/jane"}
	s.native = stray
	_, err := s.list(t.Context())
	var homes *HomesError
	if !errors.As(err, &homes) || homes.Path != "/home/jane" || !errors.Is(err, ErrRecovery) || err.Error() != ErrRecovery.Error() {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(log.String(), "/home/jane is no account's home") {
		t.Fatalf("log: %s", log.String())
	}
	stray.path = ""
	if _, err := s.list(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// The real check, on a homes folder of root's: an account's home and the
// trash are known, and a folder, a file or a link beside them is named.
func TestRootOnlyGuardHomesNamesWhatIsInTheWay(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: the homes folder must be root's")
	}
	base, err := os.MkdirTemp("/etc", "sifruno-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	if err := os.Chmod(base, 0755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"shop", trashName} {
		if err := os.Mkdir(filepath.Join(base, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	n := &linuxSystem{opts: BrokerOptions{HomesDir: base}}
	known := []record{{Account: Account{Username: "shop"}}}
	if err := n.GuardHomes(known); err != nil {
		t.Fatalf("only known folders: %v", err)
	}
	stray := filepath.Join(base, "jane")
	for what, put := range map[string]func() error{
		"a folder": func() error { return os.Mkdir(stray, 0700) },
		"a file":   func() error { return os.WriteFile(stray, nil, 0600) },
		"a link":   func() error { return os.Symlink("shop", stray) },
	} {
		if err := put(); err != nil {
			t.Fatal(err)
		}
		var homes *HomesError
		if err := n.GuardHomes(known); !errors.As(err, &homes) || homes.Path != stray {
			t.Fatalf("%s: %v", what, err)
		}
		if err := os.Remove(stray); err != nil {
			t.Fatal(err)
		}
	}
	if err := n.GuardHomes(known); err != nil {
		t.Fatalf("after it is gone: %v", err)
	}
}
