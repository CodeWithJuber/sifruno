package panelstate

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/activitylog"
	"sifruno/internal/alerts"
	"sifruno/internal/brand"
	"sifruno/internal/customernotice"
	"sifruno/internal/customerrequests"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/hostcontact"
	"sifruno/internal/hostpkgs"
	"sifruno/internal/operator"
	"sifruno/internal/plans"
	"sifruno/internal/securityadvice"
	"sifruno/internal/sites"
	"sifruno/internal/statuspage"
	"sifruno/internal/trail"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

// openStores opens what the panel opens from its state folder.
func openStores(t *testing.T, dir string) (*trail.Store, *sites.Store) {
	t.Helper()
	journal, err := trail.Open(filepath.Join(dir, "trail"))
	if err != nil {
		t.Fatal(err)
	}
	websites, err := sites.Open(filepath.Join(dir, "sites"), journal)
	if err != nil {
		t.Fatal(err)
	}
	return journal, websites
}

// openOthers opens the stores whose folders come back on a new server
// (docs/installation.md, "Rebuild on a new server") and closes them again.
// It returns the host's plans.
func openOthers(t *testing.T, dir string) *plans.Store {
	t.Helper()
	access, err := operator.Open(filepath.Join(dir, "operator"))
	if err != nil {
		t.Fatal(err)
	}
	if err := access.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := hostcontact.Open(filepath.Join(dir, "host-contact")); err != nil {
		t.Fatal(err)
	}
	if _, err := brand.Open(filepath.Join(dir, "brand")); err != nil {
		t.Fatal(err)
	}
	if _, err := customernotice.Open(filepath.Join(dir, "customer-notice")); err != nil {
		t.Fatal(err)
	}
	if _, err := customerrequests.Open(filepath.Join(dir, "customer-requests")); err != nil {
		t.Fatal(err)
	}
	if _, err := statuspage.Open(statuspage.Config{Dir: filepath.Join(dir, "status-page")}); err != nil {
		t.Fatal(err)
	}
	if _, err := securityadvice.Open(filepath.Join(dir, "security-advice")); err != nil {
		t.Fatal(err)
	}
	if _, err := alerts.Open(filepath.Join(dir, "alerts")); err != nil {
		t.Fatal(err)
	}
	if _, err := activitylog.Open(filepath.Join(dir, "activity")); err != nil {
		t.Fatal(err)
	}
	if _, err := hostpkgs.Open(filepath.Join(dir, "packages.json")); err != nil {
		t.Fatal(err)
	}
	named, err := plans.Open(filepath.Join(dir, "plans"))
	if err != nil {
		t.Fatal(err)
	}
	return named
}

func unpack(t *testing.T, packed, to string) []string {
	t.Helper()
	f, err := os.Open(packed)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	names := []string{}
	for in := tar.NewReader(f); ; {
		h, err := in.Next()
		if err == io.EOF {
			slices.Sort(names)
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Uid != 0 || h.Gid != 0 || h.Uname != "" {
			t.Errorf("%s names an owner", h.Name)
		}
		target := filepath.Join(to, filepath.FromSlash(h.Name))
		if h.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, os.FileMode(h.Mode)); err != nil {
				t.Fatal(err)
			}
			continue
		}
		names = append(names, h.Name)
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, os.FileMode(h.Mode))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.Copy(out, in); err != nil || out.Close() != nil {
			t.Fatal(err)
		}
	}
}

// What was packed while the panel ran opens again as the panel's state in
// the same place, and holds no open sign-in.
func TestPackedStateOpensAgain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the panel's state is copied on a Linux server")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "state")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	_, websites := openStores(t, dir)
	defer websites.Close()
	site, err := websites.Create(sites.CreateInput{Name: "Shop", Domain: "shop.example.test"}, "local-operator")
	if err != nil {
		t.Fatal(err)
	}
	starter, _, err := openOthers(t, dir).Create("Starter", plans.Limits{DiskMiB: 5120, Processes: 100, MemoryMiB: 1024, CPUPercent: 100, IOMiBPerSecond: 50, IOPS: 2000}, nil, plans.Counts{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"packages.json":                                 `{}`,
		"operator/customers.json":                       `{"version":1,"customers":[]}`,
		"operator/sessions.json":                        "open sign-ins",
		"customer-requests/requests.json":               `{"version":1,"requests":[]}`,
		"operator/customers.json.tmp-Ab1":               "half a file",
		"whmapi-sessions.json":                          "open sign-ins",
		"phpmyadmin/logins.json":                        "temporary database users",
		"resource-use/0123456789abcdef0123456789abcdef": "CPU and memory history",
		"usage-days/0123456789abcdef0123456789abcdef":   "disk use and traffic by day",
		"webhooks/webhooks.json":                        `{"version":1}`,
		"webhooks/queue.json":                           "events that wait",
		"webhooks/queue.damaged.json":                   "events that waited",
		"packages.json.tmp":                             "half a file",
		"packages.json.lock":                            "",
		"wizard/.jobs.json.tmp-12":                      "half a file",
		"outside.txt":                                   "not in the state",
	} {
		write(t, filepath.Join(dir, name), content)
	}
	if err := os.Rename(filepath.Join(dir, "outside.txt"), filepath.Join(base, "outside.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "outside.txt"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	// Changes go on while it is packed.
	stop, stopped := make(chan struct{}), make(chan error, 1)
	go func() {
		for n := 0; ; n++ {
			select {
			case <-stop:
				stopped <- nil
				return
			default:
			}
			tmp := filepath.Join(dir, "whmapi-tokens.json.tmp")
			if err := os.WriteFile(tmp, bytes.Repeat([]byte("x"), 1000*(n%7)+1), 0600); err != nil {
				stopped <- err
				return
			}
			if err := os.Rename(tmp, filepath.Join(dir, "whmapi-tokens.json")); err != nil {
				stopped <- err
				return
			}
			if _, err := websites.Create(sites.CreateInput{Name: "More", Domain: "more" + strings.Repeat("a", n%40) + ".example.test"}, "local-operator"); err != nil && n < 5 {
				stopped <- err
				return
			}
		}
	}()
	s := New(dir, websites)
	packed := filepath.Join(dir, hostaccounts.PanelCopyName)
	for range 5 {
		if err := s.Pack(); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(packed)
	if err != nil || info.Mode().Perm() != 0600 || info.Size() == 0 {
		t.Fatalf("the packed file: %v %v", info, err)
	}
	keep := filepath.Join(base, "copy.tar")
	if err := os.Rename(packed, keep); err != nil {
		t.Fatal(err)
	}
	if err := websites.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, filepath.Join(base, "lost")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	names := unpack(t, keep, dir)
	for _, want := range []string{"packages.json", "plans/plans.json", "operator/.sifruno-state", "operator/access.key", "operator/customers.json", "customer-requests/requests.json", "webhooks/webhooks.json", "sites/sites.db", "trail/key", "trail/events.jsonl"} {
		if !slices.Contains(names, want) {
			t.Errorf("%s is not in the copy", want)
		}
	}
	for _, name := range names {
		if strings.Contains(name, "sessions.json") || strings.Contains(name, "phpmyadmin") || strings.Contains(name, "resource-use") || strings.Contains(name, "usage-days") || strings.Contains(name, "webhooks/queue") || strings.Contains(name, ".tmp") || strings.HasSuffix(name, ".lock") || strings.Contains(name, hostaccounts.PanelCopyName) || name == "link" {
			t.Errorf("%s is in the copy", name)
		}
	}
	if key, err := os.ReadFile(filepath.Join(dir, "operator/access.key")); err != nil {
		t.Fatal(err)
	} else if was, err := os.ReadFile(filepath.Join(base, "lost/operator/access.key")); err != nil || !bytes.Equal(key, was) {
		t.Fatalf("the panel's key differs: %v", err)
	}
	// The panel starts with it: no store refuses its folder.
	if saved, err := openOthers(t, dir).Read(); err != nil || len(saved.Plans) != 1 || saved.Plans[0].ID != starter.ID {
		t.Fatalf("the plans: %+v %v", saved, err)
	}
	_, again := openStores(t, dir)
	defer again.Close()
	items, err := again.List()
	if err != nil || !slices.ContainsFunc(items, func(v sites.Site) bool { return v.ID == site.ID && v.Domain == "shop.example.test" }) {
		t.Fatalf("the static websites: %+v %v", items, err)
	}
	if files, err := again.Files(site.ID); err != nil || len(files) != 1 {
		t.Fatalf("the website's files: %+v %v", files, err)
	}
}

type still struct{ err error }

func (s still) Hold(do func(io.WriterTo) error) error {
	if s.err != nil {
		return s.err
	}
	return do(strings.NewReader("database"))
}

func TestFailedPackLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "sites/data/a/index.html"), "hello")
	write(t, filepath.Join(dir, "trail/key"), "key")
	s := New(dir, still{errors.New("the websites are closed")})
	if err := s.Pack(); err == nil {
		t.Fatal("packed without the websites")
	}
	s.websites = still{}
	s.free = func(string) (uint64, error) { return minFree - 1, nil }
	var failed *hostaccounts.BackupError
	if err := s.Pack(); !errors.As(err, &failed) || failed.Step != "space" {
		t.Fatalf("a full disk: %v", err)
	}
	s.free = func(string) (uint64, error) { return minFree, nil }
	names := func() []string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	if got := names(); !slices.Equal(got, []string{"sites", "trail"}) {
		t.Fatalf("failed copies left %v", got)
	}
	// A half-written one from a panel that stopped does not stand in the way.
	write(t, filepath.Join(dir, unfinished), "half")
	if err := s.Pack(); err != nil {
		t.Fatal(err)
	}
	if got := unpack(t, filepath.Join(dir, hostaccounts.PanelCopyName), t.TempDir()); !slices.Equal(got, []string{"sites/data/a/index.html", "sites/sites.db", "trail/key"}) {
		t.Fatalf("packed %v", got)
	}
	write(t, filepath.Join(dir, unfinished), "half")
	for range 2 {
		if err := s.Remove(); err != nil {
			t.Fatal(err)
		}
	}
	if got := names(); !slices.Equal(got, []string{"sites", "trail"}) {
		t.Fatalf("the packed file stayed: %v", got)
	}
}

func TestPackStopsAtItsLimit(t *testing.T) {
	var kept bytes.Buffer
	w := &limited{w: &kept, left: 5}
	if n, err := w.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	if _, err := w.Write([]byte("def")); !errors.Is(err, errTooLarge) || kept.String() != "abc" {
		t.Fatalf("%q %v", kept.String(), err)
	}
}
