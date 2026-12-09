//go:build linux

package hostaccounts

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/cpmove"
	"sifruno/internal/sitesource"
)

func TestServerCopyRunsAsTheFoldersOwner(t *testing.T) {
	src := serverSource{site: sitesource.ServerSite{Server: "nginx", DocRoot: "/var/www/blog"}, owner: sitesource.Owner{Name: "www-data", UID: 33}}
	args, ok := serverFetchArgs("/usr/bin/ssh -p 22", "source.example.test", src, "/stage/files/public_html", 1234)
	if !ok {
		t.Fatal("refused")
	}
	for _, want := range []string{"--rsync-path=/usr/sbin/runuser -u www-data -- /usr/bin/rsync", "--groupmap=nobody:1234,apache:1234,www-data:1234,nginx:1234,*:0", "--exclude=.htaccess", "--chmod=ug-s", "--one-file-system"} {
		if !slices.Contains(args, want) {
			t.Errorf("args lack %q: %v", want, args)
		}
	}
	if args[len(args)-2] != "source.example.test:/var/www/blog/" || args[len(args)-3] != "--" {
		t.Fatalf("source = %v", args)
	}
	src.site.Server = "apache"
	if args, _ = serverFetchArgs("/usr/bin/ssh", "h.example.test", src, "/d", 1); slices.Contains(args, "--exclude=.htaccess") {
		t.Fatal("an Apache site's .htaccess files are left out")
	}
	root := serverSource{site: src.site, owner: sitesource.Owner{Name: "root", UID: 0}}
	if sender, ok := serverSender(root.owner); !ok || sender != "/usr/bin/rsync" {
		t.Fatalf("root's own folder: %q %v", sender, ok)
	}
	for _, bad := range []sitesource.Owner{{Name: "root", UID: 5}, {Name: "x y", UID: 1000}, {Name: "toor", UID: 0}} {
		if _, ok := serverSender(bad); ok {
			t.Errorf("%+v is a sender", bad)
		}
	}
	bad := serverSource{site: sitesource.ServerSite{DocRoot: "/etc"}, owner: src.owner}
	if _, ok := serverFetchArgs("/usr/bin/ssh", "h.example.test", bad, "/d", 1); ok {
		t.Fatal("/etc is copied")
	}
	if home := (serverSource{site: sitesource.ServerSite{DocRoot: "/home/shop/public_html"}}).stagedHome(); home != "/home/shop" {
		t.Fatalf("home = %q", home)
	}
}

func TestServerRulesAndWPConfigAreWrittenIntoTheStagedCopy(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "shop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wp-config.php"), []byte("<?php\ndefine('DB_NAME', 'wordpress');\ndefine('DB_USER', 'wpuser');\ndefine('DB_PASSWORD', 'x');\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	public, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer public.Close()
	files := map[string]string{"": "# Moved\nRewriteEngine On\n", "private/inner": "# Moved\nRequire all denied\n", "shop": "# Moved\nRequire all denied\n"}
	if err := writeConverted(public, files); err != nil {
		t.Fatal(err)
	}
	for folder, text := range files {
		got, err := os.ReadFile(filepath.Join(dir, folder, ".htaccess"))
		if err != nil || string(got) != text {
			t.Fatalf("%s: %q %v", folder, got, err)
		}
	}
	// A file already there is never overwritten.
	var failed *MigrationError
	if err := writeConverted(public, map[string]string{"shop": "x"}); !errors.As(err, &failed) || failed.Step != "copy" {
		t.Fatalf("a second write: %v", err)
	}
	if err := rewriteStagedWPConfig(public, "shop_wordpress", "shop_wpuser"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "wp-config.php"))
	info, _ := os.Stat(filepath.Join(dir, "wp-config.php"))
	if !strings.Contains(string(got), "define('DB_NAME', 'shop_wordpress');") || !strings.Contains(string(got), "define('DB_USER', 'shop_wpuser');") || !strings.Contains(string(got), "'DB_PASSWORD', 'x'") || info.Mode().Perm() != 0o640 {
		t.Fatalf("wp-config.php = %s %v", got, info.Mode())
	}
	// A link is never followed.
	if err := os.Remove(filepath.Join(dir, "wp-config.php")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "wp-config.php")); err != nil {
		t.Fatal(err)
	}
	if err := rewriteStagedWPConfig(public, "a", "b"); !errors.As(err, &failed) || failed.Step != "copy" {
		t.Fatalf("a link: %v", err)
	}
	if err := os.Symlink("/tmp", filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := writeConverted(public, map[string]string{"linked": "x"}); !errors.As(err, &failed) {
		t.Fatalf("a linked folder: %v", err)
	}
}

// serverFixtureSource is an Apache site on another Linux server whose
// document root is a home's public_html, owned by the home's user.
func serverFixtureSource() serverSource {
	return serverSource{site: sitesource.ServerSite{Server: "apache", DocRoot: "/home/fixtureacct/public_html"}, owner: sitesource.Owner{Name: "fixtureacct", UID: 1000}}
}

// The files step of a move from another Linux server judges the links it
// staged by the rule a cPanel server's links meet (archiveLinks), before
// anything reaches the home: each link below is judged as the same link in
// a cPanel home's public_html is, in the same words but for what holds the
// copy (the website's folder, not the whole home). Before, the links came
// as they were, and the tier check refused every link to a folder once the
// hosting account was made.
func TestServerFilesJudgesLinksAsTheCPanelSourcesDo(t *testing.T) {
	const fix = " On the old server, replace the link with what it leads to or remove it, then move the website again."
	const outside = ", outside the website's folder; a link moves only when it stays inside that folder."
	// cpanelWords is the same refusal from a cPanel copy, whose words name
	// the home.
	cpanelWords := strings.NewReplacer(outside, ", outside the account's home; a link moves only when it stays inside the home.",
		"It names that folder by its full path", "It names the home by its full path",
		"which the website's folder does not hold", "which the old server's home folder does not hold")
	for name, c := range map[string]struct {
		site map[string]string
		// refused is the whole refusal, in this Source's words; "" when
		// the copy goes on.
		refused string
	}{
		"a folder outside the home": {map[string]string{"index.php": "x", "conf": "->/etc"}, "The link public_html/conf leads to /etc" + outside + fix},
		"a sibling folder":          {map[string]string{"index.php": "x", "assets/img/logo.png": "png", "images": "->assets/img"}, ""},
		"a chain that stays inside": {map[string]string{"index.php": "x", "assets/img/logo.png": "png", "pics": "->media", "media": "->assets/img"}, ""},
		"a chain out of the home":   {map[string]string{"index.php": "x", "a": "->b", "b": "->../../etc"}, "The link public_html/a leads to b" + outside + fix + " Also: public_html/b."},
		"a name the folder lacks": {map[string]string{"index.php": "x", "gone": "->old-photos"},
			"The link public_html/gone leads to old-photos, which the website's folder does not hold or this move leaves out (mail, logs, tmp, ssl, .ssh and the like)." + fix},
		"the site's folder by its full path": {map[string]string{"index.php": "x", "assets/img/logo.png": "png", "media": "->/home/fixtureacct/public_html/assets"},
			"The link public_html/media leads to /home/fixtureacct/public_html/assets" + outside + " It names that folder by its full path: write it relative to the link's own folder." + fix},
		"rules behind a link": {map[string]string{"index.php": "x", "staff/.htaccess": "Require all denied\n", "team": "->staff"},
			"The link public_html/team leads to the folder public_html/staff, which holds .htaccess files or links to folders; this server applies a folder's .htaccess rules at its own address, not through a link." + fix},
		"a loop": {map[string]string{"index.php": "x", "a": "->b", "b": "->a"},
			"The link public_html/a leads round a loop of links, or through more than 40." + fix + " Also: public_html/b."},
	} {
		// From a cPanel server over SSH: the same entries in the home's
		// public_html.
		m, f, _ := testMigrator(t)
		rec := openedRecord(t, m)
		r := engineRecord(filepath.Dir(m.e.dir))
		for entry, content := range c.site {
			f.home["public_html/"+entry] = content
		}
		_, cpanel := m.Files(context.Background(), rec, "/home/fixtureacct", r, 1, backupLeftover{Op: strings.Repeat("5", 32)}, noProtection(t))
		cpanelCopied := slices.ContainsFunc(f.ran, func(c ranCommand) bool { return c.path == cpPath })
		// From another Linux server: the document root alone.
		m, f, _ = testMigrator(t)
		rec = openedRecord(t, m)
		rec.Via = ViaServer
		r = engineRecord(filepath.Dir(m.e.dir))
		f.home = c.site
		_, server := m.ServerFiles(context.Background(), rec, serverFixtureSource(), r, 1, backupLeftover{Op: strings.Repeat("6", 32)}, noProtection(t))
		serverCopied := slices.ContainsFunc(f.ran, func(c ranCommand) bool { return c.path == cpPath })
		if c.refused == "" {
			if cpanel != nil || server != nil || !cpanelCopied || !serverCopied {
				t.Errorf("%s: cPanel %v (copied %v), server %v (copied %v)", name, cpanel, cpanelCopied, server, serverCopied)
			}
			continue
		}
		var cp, srv *MigrationError
		if !errors.As(server, &srv) || srv.Step != "source" || srv.Detail != c.refused || serverCopied {
			t.Errorf("%s: server %v (copied %v)\nwant %q", name, server, serverCopied, c.refused)
		}
		if want := cpanelWords.Replace(c.refused); !errors.As(cpanel, &cp) || cp.Step != "source" || cp.Detail != want || cpanelCopied {
			t.Errorf("%s: cPanel %v (copied %v)\nwant %q", name, cpanel, cpanelCopied, want)
		}
	}
}

// The copy of another Linux server's website holds its folder alone, so a
// link that leaves the folder is refused wherever it then leads: to a
// folder beside it in the old home (which a cPanel copy, holding the whole
// home, carries), to the folder above it, or back into a folder of the
// copy's own name.
func TestServerFilesRefusesALinkOutOfTheSitesFolder(t *testing.T) {
	m, f, _ := testMigrator(t)
	rec := openedRecord(t, m)
	f.home = map[string]string{"public_html/index.php": "x", "public_html/data": "->../data", "data/report.csv": "x"}
	if _, err := m.Files(context.Background(), rec, "/home/fixtureacct", engineRecord(filepath.Dir(m.e.dir)), 1, backupLeftover{Op: strings.Repeat("7", 32)}, noProtection(t)); err != nil {
		t.Fatalf("cPanel: %v", err)
	}
	blog := serverSource{site: sitesource.ServerSite{Server: "apache", DocRoot: "/var/www/blog"}, owner: sitesource.Owner{Name: "apache", UID: 48}}
	for _, c := range []struct {
		src          serverSource
		link, target string
	}{
		{serverFixtureSource(), "data", "../data"},
		{blog, "up", "../"},
		{blog, "up", ".."},
		{blog, "same", "../blog/assets"},
		{blog, "other", "../public_html/assets"},
		{serverFixtureSource(), "again", "../public_html/assets"},
	} {
		m, f, _ := testMigrator(t)
		rec := openedRecord(t, m)
		rec.Via = ViaServer
		f.home = map[string]string{"index.php": "x", "assets/logo.png": "png", c.link: "->" + c.target}
		_, err := m.ServerFiles(context.Background(), rec, c.src, engineRecord(filepath.Dir(m.e.dir)), 1, backupLeftover{Op: strings.Repeat("8", 32)}, noProtection(t))
		var failed *MigrationError
		if !errors.As(err, &failed) || failed.Step != "source" || !strings.HasPrefix(failed.Detail, "The link public_html/"+c.link+" leads to "+c.target+", outside the website's folder;") {
			t.Errorf("%s -> %s in %s: %v", c.link, c.target, c.src.site.DocRoot, err)
		}
		if slices.ContainsFunc(f.ran, func(c ranCommand) bool { return c.path == cpPath }) {
			t.Errorf("%s -> %s: cp ran into the home", c.link, c.target)
		}
	}
}

// An nginx site's files step judges what it staged once nginx's rules are
// written as .htaccess files, as placeFiles will scan it: a link to a
// folder nginx closed is refused, as a link to a folder with .htaccess
// rules is.
func TestServerFilesJudgesTheLinksWithNginxsRules(t *testing.T) {
	src := serverSource{site: sitesource.ServerSite{Server: "nginx", DocRoot: "/var/www/blog", Htaccess: map[string]string{"private": "# Moved\nRequire all denied\n"}}, owner: sitesource.Owner{Name: "nginx", UID: 995}}
	for _, c := range []struct {
		site    map[string]string
		refused string
	}{
		{map[string]string{"index.php": "x", "private/notes.txt": "x", "notes": "->private"}, "The link public_html/notes leads to the folder public_html/private, which holds .htaccess files"},
		{map[string]string{"index.php": "x", "private/notes.txt": "x", "assets/img/logo.png": "png", "images": "->assets/img"}, ""},
	} {
		m, f, _ := testMigrator(t)
		rec := openedRecord(t, m)
		rec.Via = ViaServer
		f.home = c.site
		_, err := m.ServerFiles(context.Background(), rec, src, engineRecord(filepath.Dir(m.e.dir)), 1, backupLeftover{Op: strings.Repeat("9", 32)}, func(SiteProtection) error { return nil })
		copied := slices.ContainsFunc(f.ran, func(c ranCommand) bool { return c.path == cpPath })
		var failed *MigrationError
		switch {
		case c.refused == "" && (err != nil || !copied):
			t.Errorf("%v: %v (copied %v)", c.site, err, copied)
		case c.refused != "" && (!errors.As(err, &failed) || failed.Step != "source" || !strings.HasPrefix(failed.Detail, c.refused) || copied):
			t.Errorf("%v: %v (copied %v)", c.site, err, copied)
		}
	}
}

// The plan of a move from another Linux server lists the document root as
// the copy reads it: rsync as the folder's owner, the copy's filesystem and
// excludes, links as links, and no destination, so nothing is staged. The
// folder is followed alone, with the .htaccess files nginx's rules become
// where the copy writes them, so a link to a folder nginx closed is judged
// as the files step will judge it, and its links are named as the copy
// stages it, below public_html. What the owner may not read stops it as it
// would stop the copy, and a listing that is not rsync's stops it too.
func TestServerLinksListsTheFolderAsTheCopyReadsIt(t *testing.T) {
	m, f, _ := testMigrator(t)
	rec := openedRecord(t, m)
	rec.Via = ViaServer
	src := serverSource{site: sitesource.ServerSite{Server: "nginx", DocRoot: "/var/www/blog",
		Htaccess: map[string]string{"": "# Moved\nRewriteEngine On\n", "private": "# Moved\nRequire all denied\n"}}, owner: sitesource.Owner{Name: "nginx", UID: 995}}
	f.home = map[string]string{
		"index.php":           "x",
		"assets/img/logo.png": "png",
		"images":              "->assets/img",
		"private/notes.txt":   "x",
		"notes":               "->private",
		"old/.htaccess":       "Require all denied\n",
		"old/index.html":      "x",
		"legacy":              "->old",
		"conf":                "->/etc",
	}
	links, err := m.ServerLinks(context.Background(), rec, src)
	if err != nil {
		t.Fatal(err)
	}
	want := []cpmove.Link{
		{Name: "public_html/conf", Target: "/etc", Problem: cpmove.LinkOutside},
		{Name: "public_html/images", Target: "assets/img", To: "public_html/assets/img", Folder: true},
		// nginx never read old/.htaccess, and the copy leaves it out.
		{Name: "public_html/legacy", Target: "old", To: "public_html/old", Folder: true},
		{Name: "public_html/notes", Target: "private", To: "public_html/private", Folder: true, Holds: true},
	}
	if !reflect.DeepEqual(links, want) {
		t.Fatalf("links\n %+v\nwant\n %+v", links, want)
	}
	c := f.ran[len(f.ran)-1]
	args := strings.Join(c.args, " ")
	for _, want := range []string{"--rsync-path=" + sourceRunuserPath + " -u nginx -- " + sourceRsyncPath, " -rl -8 --list-only --one-file-system ", "--exclude=.htaccess"} {
		if !strings.Contains(args, want) {
			t.Errorf("rsync lacks %q: %s", want, args)
		}
	}
	if c.path != rsyncPath || c.uid != 0 || c.args[len(c.args)-1] != "source.example.test:/var/www/blog/" || c.args[len(c.args)-2] != "--" {
		t.Fatalf("rsync: %+v", c)
	}
	// nginx's rule for a folder the website holds as a link cannot be
	// written into the copy, so the plan stops, as the copy would.
	src.site.Htaccess["images"] = "# Moved\nRequire all denied\n"
	var failed *MigrationError
	if _, err = m.ServerLinks(context.Background(), rec, src); !errors.As(err, &failed) || failed.Step != "source" || !strings.HasPrefix(failed.Detail, "nginx's rules for the folder images are written into that folder in the copy") {
		t.Fatalf("a rule's folder that is a link: %v", err)
	}
	delete(src.site.Htaccess, "images")
	// A name rsync never lists is not taken as the folder.
	f.home = map[string]string{"index.php": "x", "a/../b": "->/etc"}
	if _, err = m.ServerLinks(context.Background(), rec, src); !errors.As(err, &failed) || failed.Step != "source" ||
		!strings.HasPrefix(failed.Detail, "The old server's list of the website's folder (rsync --list-only) could not be read") {
		t.Fatalf("a listing that is not rsync's: %v", err)
	}
	if failed := homeFailure(cpmove.ErrLimit, fromServerSite).(*MigrationError); !strings.HasPrefix(failed.Detail, "The website's folder holds more than this move checks") {
		t.Fatalf("past the bounds: %q", failed.Detail)
	}
	f.listExit = 23
	if _, err = m.ServerLinks(context.Background(), rec, src); !errors.As(err, &failed) || failed.Step != "fetch" || !strings.Contains(failed.Detail, "cannot be read by their owner nginx") {
		t.Fatalf("unreadable: %v", err)
	}
	rec.Via = ""
	if _, err = m.ServerLinks(context.Background(), rec, src); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a cPanel server's migration listed a website's folder: %v", err)
	}
}

// rsync's listing of a document root and a walk of the same folder staged
// as public_html read into the same model, so the plan and the files step
// judge its links alike; a link that leaves the folder is outside it.
func TestServerListingReadsWhatTheStagedWalkReads(t *testing.T) {
	if _, err := os.Stat(rsyncPath); err != nil {
		t.Skip("rsync is not installed here")
	}
	dir := t.TempDir() + "/files/public_html"
	for _, d := range []string{"assets/img", "staff"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{"index.php": "<?php echo 1;", "assets/img/a.png": "png", "staff/.htaccess": "Require all denied\n", "we -> ird": "x"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{"images": "assets/img", "team": "staff", "conf": "/etc", "data": "../data", "up": "..", "back": "../public_html/assets", "a": "b", "b": "../../etc", "x -> y": "we -> ird"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(rsyncPath, "-rl", "-8", "--list-only", "--", dir+"/")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	l := newHomeListing()
	if _, err := l.Write(out); err != nil || l.close() != nil {
		t.Fatalf("listing %q: %v", out, err)
	}
	listed, err := l.home.Links(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	staged, err := stagedLinks(context.Background(), dir, fromServerSite)
	if err != nil {
		t.Fatal(err)
	}
	listed, staged = inPublicHTML(listed), inPublicHTML(staged)
	if !reflect.DeepEqual(listed, staged) || len(listed) != 9 {
		t.Fatalf("listed\n %+v\nstaged\n %+v", listed, staged)
	}
	for _, want := range []cpmove.Link{
		{Name: "public_html/a", Target: "b", Problem: cpmove.LinkOutside},
		{Name: "public_html/data", Target: "../data", Problem: cpmove.LinkOutside},
		{Name: "public_html/up", Target: "..", Problem: cpmove.LinkOutside},
		{Name: "public_html/back", Target: "../public_html/assets", Problem: cpmove.LinkOutside},
		{Name: "public_html/images", Target: "assets/img", To: "public_html/assets/img", Folder: true},
		{Name: "public_html/team", Target: "staff", To: "public_html/staff", Folder: true, Holds: true},
		{Name: "public_html/x -> y", Target: "we -> ird", To: "public_html/we -> ird"},
	} {
		if !slices.Contains(listed, want) {
			t.Errorf("no %+v in %+v", want, listed)
		}
	}
}

// The preflight fetches the .htaccess and .user.ini files at every level,
// and for an nginx site keeps the root's .user.ini beside nginx's
// converted rules.
func TestServerPreflightKeepsTheRootUserINI(t *testing.T) {
	src := serverSource{site: sitesource.ServerSite{Server: "nginx", DocRoot: "/var/www/blog"}, owner: sitesource.Owner{Name: "nginx", UID: 995}}
	args, ok := serverHtaccessArgs("/usr/bin/ssh", "source.example.test", src, "/stage/found")
	dirs := slices.Index(args, "--include=*/")
	if !ok || dirs < 0 || !slices.Equal(args[dirs:dirs+4], []string{"--include=*/", "--include=.htaccess", "--include=.user.ini", "--exclude=*"}) {
		t.Fatalf("args = %v", args)
	}
	for _, tc := range []struct {
		name string
		make func(found string) error
		kept bool
	}{
		{"a file", func(found string) error {
			return os.WriteFile(filepath.Join(found, ".user.ini"), []byte("memory_limit = 512M\n"), 0o644)
		}, true},
		{"a link", func(found string) error { return os.Symlink("/etc/php.ini", filepath.Join(found, ".user.ini")) }, true},
		{"a folder", func(found string) error { return os.MkdirAll(filepath.Join(found, ".user.ini", "sub"), 0o755) }, false},
		{"none", func(string) error { return nil }, false},
	} {
		dir := t.TempDir()
		for _, d := range []string{"found", "htaccess/public_html"} {
			if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := tc.make(filepath.Join(dir, "found")); err != nil {
			t.Fatal(err)
		}
		stage, err := os.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		err = keepUserINI(int(stage.Fd()))
		stage.Close()
		_, kept := os.Lstat(filepath.Join(dir, "htaccess/public_html/.user.ini"))
		if err != nil || (kept == nil) != tc.kept {
			t.Errorf("%s: err %v, kept %v", tc.name, err, kept == nil)
		}
	}
}

// An nginx site's .user.ini files below the document root's top are kept
// in their folders beside nginx's converted rules: a folder the rules made
// is used, a missing one is made, and a .user.ini folder, a link on the
// way or the root's file are left where they are.
func TestServerPreflightKeepsFolderUserINIs(t *testing.T) {
	dir := t.TempDir()
	found := filepath.Join(dir, "found")
	for _, d := range []string{"found/shop/deep", "found/blog", "found/odd/.user.ini", "found/real", "htaccess/public_html/shop"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for f, body := range map[string]string{"found/.user.ini": "a=1\n", "found/shop/.user.ini": "b=2\n", "found/shop/deep/.user.ini": "c=3\n", "found/blog/.user.ini": "d=4\n", "found/real/.user.ini": "e=5\n"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A link to a folder: the walk does not go through it.
	if err := os.Symlink("real", filepath.Join(found, "linked")); err != nil {
		t.Fatal(err)
	}
	stage, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	public, err := os.Open(filepath.Join(dir, "htaccess/public_html"))
	if err != nil {
		t.Fatal(err)
	}
	defer public.Close()
	if err := keepFolderUserINIs(int(stage.Fd()), found, public); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]string{"shop/.user.ini": "b=2\n", "shop/deep/.user.ini": "c=3\n", "blog/.user.ini": "d=4\n", "real/.user.ini": "e=5\n"} {
		got, err := os.ReadFile(filepath.Join(dir, "htaccess/public_html", f))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", f, got, err)
		}
	}
	for _, f := range []string{"htaccess/public_html/.user.ini", "htaccess/public_html/linked", "htaccess/public_html/odd"} {
		if _, err := os.Lstat(filepath.Join(dir, f)); err == nil {
			t.Errorf("%s was made", f)
		}
	}
	if _, err := os.Stat(filepath.Join(found, ".user.ini")); err != nil {
		t.Errorf("the root's .user.ini moved: %v", err)
	}
}
