package htaccess

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func mkdirs(t *testing.T, root string, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
}

func scan(t *testing.T, root string, layout Layout, limits Limits) Report {
	t.Helper()
	r, err := Scan(root, layout, limits)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

type siteSummary struct {
	Name    string
	Verdict Verdict
	Causes  []string
	Links   []string
	Files   []string
}

func summarize(r Report) []siteSummary {
	var out []siteSummary
	for _, s := range r.Sites {
		sum := siteSummary{Name: s.Name, Verdict: s.Verdict, Causes: s.Causes, Links: s.SymlinkedDirs}
		for _, f := range s.Files {
			sum.Files = append(sum.Files, f.Path+" "+f.URLPath+" "+string(f.Verdict))
		}
		out = append(out, sum)
	}
	return out
}

func TestScanSingleNestedProtection(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		".htaccess":               wordpressBlock,
		"members/.htaccess":       passwordProtected,
		"members/area/index.html": "x",
		"assets/htaccess.txt":     "Deny from all\n",
		"assets/.htaccess.bak":    "Deny from all\n",
	})
	r := scan(t, root, LayoutSingle, DefaultLimits())
	want := []siteSummary{{Name: ".", Verdict: VerdictCompat, Causes: []string{CauseAccessControl}, Files: []string{
		".htaccess / native",
		"members/.htaccess /members/ compat",
	}}}
	if got := summarize(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("sites %+v, want %+v", got, want)
	}
	rules := r.Sites[0].Files[1].AccessRules
	if len(rules) != 1 || rules[0].Path != "/members/" || rules[0].Kind != AccessPassword || rules[0].ExpectStatus != 401 {
		t.Fatalf("access rules %+v", rules)
	}
	if f := r.Sites[0].Files[1].Findings[0]; f.File != "members/.htaccess" || f.Access.Path != "/members/" {
		t.Fatalf("finding %+v", f)
	}
	tt := r.Totals
	if tt.Sites != 1 || tt.Files != 2 || tt.CompatSitesNestedOnly != 1 || tt.CompatSitesByCauseSet["access_control"] != 1 ||
		tt.DirectivesByCategory[CategoryRewrite] != 7 || tt.DirectivesByCategory[CategoryAccessControl] != 4 || r.Truncated {
		t.Fatalf("totals %+v", tt)
	}
}

func TestScanDirLayout(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"alpha/.htaccess":       wordpressBlock,
		"beta/.htaccess":        cachePluginBlocks,
		"gamma/index.html":      "no htaccess",
		"delta/.htaccess":       "FooBar on\nWeird.Thing x\n",
		"notes.txt":             "a file at the root is not a site",
		".hidden/.htaccess":     "Deny from all\n",
		"beta/blog/.htaccess":   wordpressBlock,
		"alpha/deep/.htaccess2": "Deny from all\n",
	})
	r := scan(t, root, LayoutDir, DefaultLimits())
	// The blog copy keeps "RewriteBase /", which does not name /blog/, so it
	// is convertible rather than native; see the Unverified list in doc.go.
	want := []siteSummary{
		{Name: "alpha", Verdict: VerdictNative, Files: []string{"alpha/.htaccess / native"}},
		{Name: "beta", Verdict: VerdictConvertible, Files: []string{"beta/.htaccess / convertible", "beta/blog/.htaccess /blog/ convertible"}},
		{Name: "delta", Verdict: VerdictCompat, Causes: []string{CauseUnknown}, Files: []string{"delta/.htaccess / compat"}},
		{Name: "gamma", Verdict: VerdictNative},
	}
	if got := summarize(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("sites %+v, want %+v", got, want)
	}
	tt := r.Totals
	wantVerdicts := map[Verdict]int{VerdictNative: 2, VerdictConvertible: 1, VerdictCompat: 1}
	if tt.Sites != 4 || !reflect.DeepEqual(tt.SitesByVerdict, wantVerdicts) || tt.SitesWithoutHtaccess != 1 || tt.Files != 4 {
		t.Fatalf("totals %+v", tt)
	}
	wantUnknown := []NameCount{{"(not a directive name)", 1}, {"foobar", 1}}
	if !reflect.DeepEqual(tt.TopUnknown, wantUnknown) {
		t.Fatalf("top unknown %+v", tt.TopUnknown)
	}
}

func TestScanSymlinksInsideSite(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setup   func(t *testing.T, root string)
		verdict Verdict
		links   []string
	}{
		{"directory outside the site", func(t *testing.T, root string) {
			mkdirs(t, root, "other")
			symlink(t, "../other", filepath.Join(root, "site", "shared"))
		}, VerdictCompat, []string{"site/shared"}},
		{"absolute link to /etc", func(t *testing.T, root string) {
			symlink(t, "/etc", filepath.Join(root, "site", "etc"))
		}, VerdictCompat, []string{"site/etc"}},
		{"sibling directory inside the site", func(t *testing.T, root string) {
			mkdirs(t, root, "site/real")
			symlink(t, "real", filepath.Join(root, "site", "alias"))
		}, VerdictCompat, []string{"site/alias"}},
		{"dangling link", func(t *testing.T, root string) {
			symlink(t, "missing", filepath.Join(root, "site", "gone"))
		}, VerdictCompat, []string{"site/gone"}},
		{"link to a regular file", func(t *testing.T, root string) {
			writeTree(t, root, map[string]string{"site/real.txt": "x"})
			symlink(t, "real.txt", filepath.Join(root, "site", "copy.txt"))
		}, VerdictNative, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeTree(t, root, map[string]string{"site/.htaccess": wordpressBlock})
			tc.setup(t, root)
			r := scan(t, root, LayoutDir, DefaultLimits())
			var site SiteResult
			for _, s := range r.Sites {
				if s.Name == "site" {
					site = s
				}
			}
			if site.Verdict != tc.verdict || !reflect.DeepEqual(site.SymlinkedDirs, tc.links) {
				t.Fatalf("site %+v", site)
			}
			if tc.verdict == VerdictCompat {
				if !reflect.DeepEqual(site.Causes, []string{CauseSymlinkNotFollowed}) || r.Totals.SymlinkedDirsNotFollowed != 1 || r.Totals.CompatSitesByCause[CauseSymlinkNotFollowed] != 1 {
					t.Fatalf("site %+v totals %+v", site, r.Totals)
				}
			}
		})
	}
}

func TestScanCPanelLayout(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"alice/public_html/.htaccess":             wordpressBlock,
		"alice/public_html/members/.htaccess":     passwordProtected,
		"alice/.htaccess":                         "Deny from all\n",
		"bob/public_html/.htaccess":               "php_value memory_limit 256M\n",
		"bob/public_html/addon.example/.htaccess": wordpressBlock,
		"dave/public_html":                        "a file, not a docroot",
		"frank/public_html/index.html":            "x",
	})
	mkdirs(t, root, "carol/mail", ".cpanel", "virtfs", "erin")
	symlink(t, "../alice/public_html", filepath.Join(root, "erin", "public_html"))
	r := scan(t, root, LayoutCPanel, DefaultLimits())
	want := []siteSummary{
		{Name: "alice/public_html", Verdict: VerdictCompat, Causes: []string{CauseAccessControl}, Files: []string{
			"alice/public_html/.htaccess / native",
			"alice/public_html/members/.htaccess /members/ compat",
		}},
		{Name: "bob/public_html", Verdict: VerdictConvertible, Files: []string{
			"bob/public_html/.htaccess / native",
			"bob/public_html/addon.example/.htaccess /addon.example/ convertible",
		}},
		{Name: "erin/public_html", Verdict: VerdictCompat, Causes: []string{CauseSymlinkNotFollowed}, Links: []string{"erin/public_html"}},
		{Name: "frank/public_html", Verdict: VerdictNative},
	}
	if got := summarize(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("sites %+v, want %+v", got, want)
	}
	tt := r.Totals
	if tt.Sites != 4 || tt.AccountsWithoutDocroot != 3 || tt.SymlinkedDirsNotFollowed != 1 || tt.CompatSitesNestedOnly != 1 ||
		tt.CompatSitesByCause[CauseAccessControl] != 1 || tt.CompatSitesByCause[CauseSymlinkNotFollowed] != 1 || tt.SitesWithoutHtaccess != 2 {
		t.Fatalf("totals %+v", tt)
	}
}

func TestScanIrregularHtaccess(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"linked/real.conf": "RewriteEngine On\n",
		"big/.htaccess":    "# " + string(make([]byte, MaxFileBytes)),
		"dirnamed/x":       "x",
		"plain/.htaccess":  "RewriteEngine On\n",
	})
	symlink(t, "real.conf", filepath.Join(root, "linked", ".htaccess"))
	mkdirs(t, root, "dirnamed/.htaccess")
	r := scan(t, root, LayoutDir, DefaultLimits())
	causes := map[string][]string{}
	for _, s := range r.Sites {
		causes[s.Name] = s.Causes
	}
	want := map[string][]string{
		"big":      {CauseOversizeFile},
		"dirnamed": {CauseIrregularFile},
		"linked":   {CauseIrregularFile},
		"plain":    nil,
	}
	if !reflect.DeepEqual(causes, want) {
		t.Fatalf("causes %v", causes)
	}
	if r.Totals.UnreadableFiles != 3 || r.Totals.Files != 4 {
		t.Fatalf("totals %+v", r.Totals)
	}
}

func TestScanLimitsTruncate(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"a/.htaccess":       wordpressBlock,
		"a/x/y/z/.htaccess": wordpressBlock,
		"b/.htaccess":       wordpressBlock,
	})
	for _, tc := range []struct {
		name   string
		limits Limits
		sites  int
		causes []string
		full   bool
	}{
		{"depth", Limits{MaxDepth: 2, MaxFilesPerSite: 10, MaxEntriesPerSite: 100, MaxSites: 10}, 2, []string{CauseScanTruncated}, false},
		{"files", Limits{MaxDepth: 10, MaxFilesPerSite: 1, MaxEntriesPerSite: 100, MaxSites: 10}, 2, []string{CauseScanTruncated}, false},
		{"entries", Limits{MaxDepth: 10, MaxFilesPerSite: 10, MaxEntriesPerSite: 3, MaxSites: 10}, 2, []string{CauseScanTruncated}, false},
		{"sites", Limits{MaxDepth: 10, MaxFilesPerSite: 10, MaxEntriesPerSite: 100, MaxSites: 1}, 1, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := scan(t, root, LayoutDir, tc.limits)
			if len(r.Sites) != tc.sites || !r.Truncated || r.Sites[0].Name != "a" || !reflect.DeepEqual(r.Sites[0].Causes, tc.causes) || r.SitesLimitReached != tc.full {
				t.Fatalf("report %+v", summarize(r))
			}
			if !tc.full && (r.Totals.TruncatedSites != 1 || r.Sites[0].Verdict != VerdictCompat) {
				t.Fatalf("totals %+v", r.Totals)
			}
		})
	}
}

func TestScanRejectsBadRoots(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	writeTree(t, root, map[string]string{"file": "x"})
	for _, dir := range []string{filepath.Join(root, "missing"), file} {
		if _, err := Scan(dir, LayoutSingle, DefaultLimits()); !errors.Is(err, ErrRoot) {
			t.Fatalf("%s: %v", dir, err)
		}
	}
	if _, err := Scan(root, Layout("flat"), DefaultLimits()); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("layout: %v", err)
	}
	if _, err := Scan(root, LayoutSingle, Limits{}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("limits: %v", err)
	}
}

// A caller that has checked a link itself (a backup file's home, every
// entry of which it read) sets it aside: the site is judged again on what
// is left, and a link it did not check still counts.
func TestWithoutLinks(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{".htaccess": wordpressBlock, "assets/img/logo.png": "png"})
	symlink(t, "assets/img", filepath.Join(root, "images"))
	symlink(t, "missing", filepath.Join(root, "gone"))
	site := scan(t, root, LayoutSingle, DefaultLimits()).Sites[0]
	if site.Verdict != VerdictCompat || !reflect.DeepEqual(site.SymlinkedDirs, []string{"gone", "images"}) {
		t.Fatalf("scanned %+v", site)
	}
	one := site.WithoutLinks(func(rel string) bool { return rel == "images" })
	if one.Verdict != VerdictCompat || !reflect.DeepEqual(one.Causes, []string{CauseSymlinkNotFollowed}) || !reflect.DeepEqual(one.SymlinkedDirs, []string{"gone"}) {
		t.Fatalf("one set aside %+v", one)
	}
	both := site.WithoutLinks(func(string) bool { return true })
	if both.Verdict != VerdictNative || both.Causes != nil || both.SymlinkedDirs != nil || len(both.Files) != 1 {
		t.Fatalf("both set aside %+v", both)
	}
	if conv := ConvertSite(both); !conv.Native {
		t.Fatalf("converted %+v", conv)
	}
	// The scan's own result is unchanged.
	if !reflect.DeepEqual(site.SymlinkedDirs, []string{"gone", "images"}) || site.Verdict != VerdictCompat {
		t.Fatalf("the scan's result changed: %+v", site)
	}
	// A file's own cause stays.
	writeTree(t, root, map[string]string{"private/.htaccess": "Deny from all\n"})
	site = scan(t, root, LayoutSingle, DefaultLimits()).Sites[0]
	if got := site.WithoutLinks(func(string) bool { return true }); got.Verdict != VerdictCompat || !reflect.DeepEqual(got.Causes, []string{CauseAccessControl}) {
		t.Fatalf("with a file's cause %+v", got)
	}
}

// The .user.ini files below a site's root are read as the root's is, each
// with its folder's URL path, and the root's fields stay as they were.
func TestScanReadsUserINIBelowTheRoot(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"site/.user.ini":                 "memory_limit = 256M\n",
		"site/blog/.user.ini":            "max_execution_time = 60\nopen_basedir = /x\n",
		"site/blog/deep/.user.ini":       "memory_limit = 512M\n" + wordfenceUserINI,
		"site/blog-old/.user.ini":        "upload_max_filesize = 8M\n",
		"site/linked/real.ini":           "memory_limit = 1G\n",
		"site/big/x.txt":                 "x",
		"site/named/.user.ini/.htaccess": "Deny from all\n",
	})
	symlink(t, "real.ini", filepath.Join(root, "site", "linked", ".user.ini"))
	if err := os.WriteFile(filepath.Join(root, "site", "big", ".user.ini"), make([]byte, MaxFileBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	site := scan(t, root, LayoutDir, DefaultLimits()).Sites[0]
	if site.Name != "site" || len(site.UserINIPHP.Settings) != 1 || site.UserINIPHP.Settings[0].Value != "256M" || len(site.UserINI) != 0 || site.UserINIFoldersOver != 0 {
		t.Fatalf("site %+v", site)
	}
	type folder struct {
		Path, File string
		Settings   []string
		NotCarried []string
		Warnings   []string
	}
	var got []folder
	for _, f := range site.UserINIFolders {
		g := folder{Path: f.Path, File: f.File}
		for _, s := range f.PHP.Settings {
			g.Settings = append(g.Settings, s.File+":"+strconv.Itoa(s.Line)+" "+s.Name+"="+s.Value)
		}
		for _, w := range f.PHP.NotCarried {
			g.NotCarried = append(g.NotCarried, w.Directive)
		}
		for _, w := range f.Warnings {
			g.Warnings = append(g.Warnings, w.Directive+" "+w.Reason)
		}
		got = append(got, g)
	}
	// The walk's order: depth first, by name.
	want := []folder{
		{Path: "/big/", File: "site/big/.user.ini", Warnings: []string{" the .user.ini of the folder /big/ was not read (larger than 1 MiB), so what PHP settings it gave that folder, and whether it made PHP run a file before every script there (such as a firewall), is not known. Check it on the old server before cutover, and set what the folder needs again after the move."}},
		{Path: "/blog/", File: "site/blog/.user.ini", Settings: []string{"site/blog/.user.ini:1 max_execution_time=60"}, NotCarried: []string{"open_basedir"}},
		{Path: "/blog/deep/", File: "site/blog/deep/.user.ini", Settings: []string{"site/blog/deep/.user.ini:1 memory_limit=512M"},
			Warnings: []string{"auto_prepend_file " + UserINIWarnings("x", []byte(wordfenceUserINI))[0].Reason}},
		{Path: "/blog-old/", File: "site/blog-old/.user.ini", Settings: []string{"site/blog-old/.user.ini:1 upload_max_filesize=8M"}},
		{Path: "/linked/", File: "site/linked/.user.ini", Warnings: []string{" the .user.ini of the folder /linked/ was not read (a link, which the check does not follow), so what PHP settings it gave that folder, and whether it made PHP run a file before every script there (such as a firewall), is not known. Check it on the old server before cutover, and set what the folder needs again after the move."}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("folders\n%+v\nwant\n%+v", got, want)
	}
	// The link is still not followed, and a link to a file is no link to
	// a folder: the site's only cause is the folder named .user.ini, whose
	// .htaccess the walk read.
	if len(site.SymlinkedDirs) != 0 || len(site.Files) != 1 || site.Files[0].Path != "site/named/.user.ini/.htaccess" || !reflect.DeepEqual(site.Causes, []string{CauseAccessControl}) {
		t.Fatalf("links %v, files %+v, causes %v", site.SymlinkedDirs, site.Files, site.Causes)
	}

	// In the cPanel layout a folder's path is below the account's
	// public_html.
	root = t.TempDir()
	writeTree(t, root, map[string]string{"alice/public_html/blog/.user.ini": "memory_limit = 256M\n"})
	site = scan(t, root, LayoutCPanel, DefaultLimits()).Sites[0]
	if len(site.UserINIFolders) != 1 || site.UserINIFolders[0].Path != "/blog/" || site.UserINIFolders[0].File != "alice/public_html/blog/.user.ini" || len(site.UserINIFolders[0].PHP.Settings) != 1 {
		t.Fatalf("cPanel layout: %+v", site.UserINIFolders)
	}
}

// Past MaxUserINIFolders the scan only counts the files, and the site's
// verdict does not change: what was not read holds no access rule.
func TestScanBoundsUserINIFolders(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{".htaccess": wordpressBlock}
	for i := range MaxUserINIFolders + 3 {
		files[fmt.Sprintf("f%03d/.user.ini", i)] = "memory_limit = 128M\n"
	}
	writeTree(t, root, files)
	site := scan(t, root, LayoutSingle, DefaultLimits()).Sites[0]
	if len(site.UserINIFolders) != MaxUserINIFolders || site.UserINIFoldersOver != 3 || site.Truncated || site.Verdict != VerdictNative {
		t.Fatalf("%d folders, %d over, truncated %v, verdict %s", len(site.UserINIFolders), site.UserINIFoldersOver, site.Truncated, site.Verdict)
	}
	if first, last := site.UserINIFolders[0], site.UserINIFolders[MaxUserINIFolders-1]; first.Path != "/f000/" || first.File != "f000/.user.ini" || last.Path != "/f063/" {
		t.Fatalf("first %+v, last %+v", first, last)
	}
}
