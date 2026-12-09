//go:build linux

package hostaccounts

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/olsweb"
)

// phpFolderSite is a site whose PHP folders the check judges, each with a
// setting whose value the log must never show.
func phpFolderSite(docRoot string, paths ...string) olsweb.Site {
	s := olsweb.Site{Name: "u" + strings.Repeat("d", 31), Username: "phpacct", DocRoot: docRoot}
	for _, p := range paths {
		s.PHPFolders = append(s.PHPFolders, olsweb.PHPFolder{Path: p, Settings: []olsweb.PHPSetting{{Name: "memory_limit", Value: "377M"}}})
	}
	return s
}

// phpFolderTree makes <tmp>/homes/phpacct/public_html as the test's user,
// home and public_html with mode 0750, and in public_html: the folders
// blog/wp-admin/, a file notes, and the links link (to blog) and via (to
// blog). It returns the homes folder, opened, and its path.
func phpFolderTree(t *testing.T) (*os.File, string) {
	t.Helper()
	homesDir := filepath.Join(t.TempDir(), "homes")
	home := filepath.Join(homesDir, "phpacct")
	public := filepath.Join(home, "public_html")
	if os.MkdirAll(filepath.Join(public, "blog", "wp-admin"), 0750) != nil || os.Chmod(home, 0750) != nil || os.Chmod(public, 0750) != nil {
		t.Fatal("fixture")
	}
	if os.WriteFile(filepath.Join(public, "notes"), []byte("x"), 0640) != nil || os.Symlink("blog", filepath.Join(public, "link")) != nil || os.Symlink(filepath.Join(public, "blog"), filepath.Join(public, "via")) != nil {
		t.Fatal("fixture")
	}
	homes, e := os.Open(homesDir)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { homes.Close() })
	return homes, homesDir
}

func phpFolderPaths(s olsweb.Site) []string {
	var out []string
	for _, f := range s.PHPFolders {
		out = append(out, f.Path)
	}
	return out
}

// Only a real folder below the document root, reached without a link,
// keeps its PHP settings; each folder left out is logged by site and path,
// without its settings.
func TestPHPFolderCheckKeepsOnlyRealFolders(t *testing.T) {
	homes, homesDir := phpFolderTree(t)
	log := captureRecoveryLog(t)
	docRoot := filepath.Join(homesDir, "phpacct", "public_html")
	site := phpFolderSite(docRoot, "/blog/", "/blog/wp-admin/", "/gone/", "/link/", "/notes/", "/notes/inner/", "/via/wp-admin/")
	paused := site
	paused.Name, paused.Suspended = "u"+strings.Repeat("e", 31), true
	plain := phpFolderSite(docRoot)
	plain.Name = "u" + strings.Repeat("f", 31)
	sites := []olsweb.Site{site, paused, plain}
	before := slices.Clone(site.PHPFolders)

	got := keepPresentPHPFolders(homes, homesDir, sites, nil)
	if want := []string{"/blog/", "/blog/wp-admin/"}; !reflect.DeepEqual(phpFolderPaths(got[0]), want) {
		t.Fatalf("kept %v, want %v", phpFolderPaths(got[0]), want)
	}
	if !reflect.DeepEqual(got[0].PHPFolders, before[:2]) {
		t.Fatalf("a kept folder changed: %+v", got[0].PHPFolders)
	}
	if !reflect.DeepEqual(got[1], paused) || !reflect.DeepEqual(got[2], plain) {
		t.Fatalf("a suspended site or one without PHP folders changed: %+v", got[1:])
	}
	if !reflect.DeepEqual(sites[0].PHPFolders, before) {
		t.Fatal("the check changed the caller's sites")
	}

	lines := strings.Split(strings.TrimSpace(log.String()), "\n")
	want := map[string]string{
		"/gone/":         "no such file or directory",
		"/link/":         "too many levels of symbolic links",
		"/notes/":        "not a directory",
		"/notes/inner/":  "not a directory",
		"/via/wp-admin/": "too many levels of symbolic links",
	}
	if len(lines) != len(want) {
		t.Fatalf("log:\n%s", log)
	}
	for i, path := range []string{"/gone/", "/link/", "/notes/", "/notes/inner/", "/via/wp-admin/"} {
		prefix := "sifruno broker: php folders: site=" + site.Name + " user=phpacct path=\"" + path + "\": its PHP settings are left out of the web server's config (error=\"" + want[path] + "\"), because " + whyFolderNotThere
		if lines[i] != prefix {
			t.Errorf("line %d:\n%s\nwant\n%s", i, lines[i], prefix)
		}
	}
	if strings.Contains(log.String(), "377M") || strings.Contains(log.String(), "memory_limit") || strings.Contains(log.String(), docRoot) {
		t.Fatalf("the log shows a setting or the tenant's path:\n%s", log)
	}
}

// A site's PHP folders are checked only below the public_html the broker
// recorded; when its document root is anything else, all of them are left
// out, even where the folders are there.
func TestPHPFolderCheckNeedsTheRecordedDocRoot(t *testing.T) {
	folders := []string{"/blog/", "/blog/wp-admin/"}
	cases := []struct {
		name    string
		change  func(t *testing.T, homesDir string) (docRoot string)
		broken  bool
		noHomes bool
		why     string
	}{
		{name: "the recorded document root", why: ""},
		{name: "the store found public_html changed", broken: true, why: whyDocRootChanged},
		{name: "the homes folder is not root's alone", noHomes: true, why: whyHomesUntrusted},
		{name: "a document root other than <home>/public_html", why: whyDocRootChanged, change: func(t *testing.T, homesDir string) string {
			www := filepath.Join(homesDir, "phpacct", "www")
			if os.MkdirAll(filepath.Join(www, "blog", "wp-admin"), 0750) != nil || os.Chmod(www, 0750) != nil {
				t.Fatal("fixture")
			}
			return www
		}},
		{name: "public_html is a link to a folder with the folders", why: whyDocRootChanged, change: func(t *testing.T, homesDir string) string {
			home := filepath.Join(homesDir, "phpacct")
			if os.Rename(filepath.Join(home, "public_html"), filepath.Join(home, "site")) != nil || os.Symlink("site", filepath.Join(home, "public_html")) != nil {
				t.Fatal("fixture")
			}
			return ""
		}},
		{name: "public_html with mode 0755", why: whyDocRootChanged, change: func(t *testing.T, homesDir string) string {
			if os.Chmod(filepath.Join(homesDir, "phpacct", "public_html"), 0755) != nil {
				t.Fatal("fixture")
			}
			return ""
		}},
		{name: "the home with mode 0755", why: whyDocRootChanged, change: func(t *testing.T, homesDir string) string {
			if os.Chmod(filepath.Join(homesDir, "phpacct"), 0755) != nil {
				t.Fatal("fixture")
			}
			return ""
		}},
		{name: "public_html is missing", why: whyDocRootChanged, change: func(t *testing.T, homesDir string) string {
			if os.RemoveAll(filepath.Join(homesDir, "phpacct", "public_html")) != nil {
				t.Fatal("fixture")
			}
			return ""
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			homes, homesDir := phpFolderTree(t)
			log := captureRecoveryLog(t)
			docRoot := filepath.Join(homesDir, "phpacct", "public_html")
			if c.change != nil {
				if other := c.change(t, homesDir); other != "" {
					docRoot = other
				}
			}
			site := phpFolderSite(docRoot, folders...)
			broken := map[string]bool{}
			if c.broken {
				broken[olsweb.NamePrefix+site.Name] = true
			}
			if c.noHomes {
				homes = nil
			}
			got := keepPresentPHPFolders(homes, homesDir, []olsweb.Site{site}, broken)
			if c.why == "" {
				if !reflect.DeepEqual(phpFolderPaths(got[0]), folders) || log.Len() != 0 {
					t.Fatalf("kept %v, log %q", phpFolderPaths(got[0]), log)
				}
				return
			}
			if len(got[0].PHPFolders) != 0 {
				t.Fatalf("kept %v", phpFolderPaths(got[0]))
			}
			if n := strings.Count(log.String(), "because "+c.why+"\n"); n != len(folders) {
				t.Fatalf("log:\n%s", log)
			}
		})
	}
}

// The broker's own entry point opens the homes folder only when root alone
// can change it and every folder on its way, as for every other path it
// opens in a home.
func TestRootOnlyPHPFolderCheckTrustsOnlyARootHomesFolder(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: the homes folder must be root's")
	}
	base, e := os.MkdirTemp("/etc", "sifruno-test-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	const uid, gid = 54323, 54323
	homesDir := filepath.Join(base, "homes")
	home := filepath.Join(homesDir, "phpacct")
	public := filepath.Join(home, "public_html")
	if os.Chmod(base, 0755) != nil || os.Mkdir(homesDir, 0755) != nil || os.Chmod(homesDir, 0755) != nil {
		t.Fatal("fixture")
	}
	for _, p := range []string{home, public, filepath.Join(public, "blog")} {
		if os.Mkdir(p, 0750) != nil || os.Chown(p, uid, gid) != nil || os.Chmod(p, 0750) != nil {
			t.Fatalf("fixture %s", p)
		}
	}
	log := captureRecoveryLog(t)
	n := &linuxSystem{opts: BrokerOptions{HomesDir: homesDir}}
	sites := []olsweb.Site{phpFolderSite(public, "/blog/", "/gone/")}
	if got := n.presentPHPFolders(sites, nil); !reflect.DeepEqual(phpFolderPaths(got[0]), []string{"/blog/"}) {
		t.Fatalf("kept %v", phpFolderPaths(got[0]))
	}
	if strings.Count(log.String(), "\n") != 1 || !strings.Contains(log.String(), `path="/gone/"`) {
		t.Fatalf("log:\n%s", log)
	}
	if got := n.presentPHPFolders([]olsweb.Site{phpFolderSite(public)}, nil); len(got[0].PHPFolders) != 0 {
		t.Fatal("a site without PHP folders gained some")
	}

	log.Reset()
	if os.Chmod(homesDir, 0775) != nil {
		t.Fatal("fixture")
	}
	if got := n.presentPHPFolders(sites, nil); len(got[0].PHPFolders) != 0 {
		t.Fatalf("kept %v below a homes folder another group can write", phpFolderPaths(got[0]))
	}
	if strings.Count(log.String(), "because "+whyHomesUntrusted+"\n") != 2 {
		t.Fatalf("log:\n%s", log)
	}
}
