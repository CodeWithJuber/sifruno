package hostaccounts

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
	"sifruno/internal/olsweb"
)

// The tests below write a site's files into its public_html; the fake's
// file helper runs the real helper code there (files_fake_test.go), so the
// rules come from the same scan and conversion a server runs.

const (
	shopPlugin = "wp-content/plugins/shop/.htaccess"
	shopFolder = "/wp-content/plugins/shop/"
)

func writeSiteFile(t *testing.T, r record, rel, content string) {
	t.Helper()
	path := filepath.Join(r.Account.PublicHTML, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// vhostOf is a site's vhconf.conf as the broker last installed it.
func vhostOf(t *testing.T, f *fakeNative, id string) string {
	t.Helper()
	return string(renderAtHomeRoot(f.sites)[olsweb.VhostConfigPath(siteName(id))])
}

// closedContext is the line a folder closed to everyone starts with in the
// vhost (olsweb access.go).
func closedContext(path string) string { return "context exp:(?s)^" + path + ".*" }

func folderPaths(folders []olsweb.Folder) []string {
	out := []string{}
	for _, f := range folders {
		out = append(out, f.Path)
	}
	return out
}

// TestPluginRulesApplyAtTheWatchersRestart: OpenLiteSpeed does not read
// access rules from .htaccess, so the rule of a plugin's .htaccess that
// closes its folder applies only once the broker converts it. The .htaccess
// watcher's restart checks the site and puts the converted rule into its
// vhost; a later change to the file is picked up, and removing the plugin
// removes the rule. Nothing of it changes the account or its history.
func TestPluginRulesApplyAtTheWatchersRestart(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	ctx := context.Background()
	writeSiteFile(t, r, shopPlugin, "Require all denied\n")
	// Before: a restart that does not check the files (as every restart
	// did) leaves the folder open.
	if err := s.reloadWebServer(ctx); err != nil {
		t.Fatal(err)
	}
	if folders := siteOf(t, f.sites, r.Account.ID).Folders; len(folders) != 0 || strings.Contains(vhostOf(t, f, r.Account.ID), shopFolder) {
		t.Fatalf("closed before the check: %+v", folders)
	}
	if err := s.reloadForHtaccess(ctx); err != nil {
		t.Fatal(err)
	}
	want := []olsweb.Folder{{Path: shopFolder, Hosts: olsweb.HostsNone}}
	if folders := siteOf(t, f.sites, r.Account.ID).Folders; !reflect.DeepEqual(folders, want) {
		t.Fatalf("folders %+v", folders)
	}
	if vhost := vhostOf(t, f, r.Account.ID); !strings.Contains(vhost, closedContext(shopFolder)) {
		t.Fatalf("the vhost does not close the folder:\n%s", vhost)
	}
	// A later web change keeps the rule.
	if err := s.reloadWebServer(ctx); err != nil {
		t.Fatal(err)
	}
	if folders := siteOf(t, f.sites, r.Account.ID).Folders; !reflect.DeepEqual(folders, want) {
		t.Fatalf("folders after a web change %+v", folders)
	}
	// The plugin's update changes its rule.
	writeSiteFile(t, r, shopPlugin, "Require ip 192.0.2.0/24\n")
	if err := s.reloadForHtaccess(ctx); err != nil {
		t.Fatal(err)
	}
	want = []olsweb.Folder{{Path: shopFolder, Hosts: olsweb.HostsOnly, Networks: []string{"192.0.2.0/24"}}}
	if folders := siteOf(t, f.sites, r.Account.ID).Folders; !reflect.DeepEqual(folders, want) {
		t.Fatalf("folders after the change %+v", folders)
	}
	// Removing the plugin removes its rule.
	if err := os.RemoveAll(filepath.Join(r.Account.PublicHTML, "wp-content", "plugins", "shop")); err != nil {
		t.Fatal(err)
	}
	if err := s.reloadForHtaccess(ctx); err != nil {
		t.Fatal(err)
	}
	if folders := siteOf(t, f.sites, r.Account.ID).Folders; len(folders) != 0 || strings.Contains(vhostOf(t, f, r.Account.ID), shopFolder) {
		t.Fatalf("folders after the removal %+v", folders)
	}
	if after := recordFor(t, s, r.Account.ID); after.Account.Revision != r.Account.Revision || after.HistorySequence != r.HistorySequence || after.Pending != nil {
		t.Fatalf("the checks changed the account: %+v", after)
	}
}

// TestPluginRulesOfOneSiteStayInIt: each site's rules come from its own
// files and go into its own vhost.
func TestPluginRulesOfOneSiteStayInIt(t *testing.T) {
	s, f := webStore(t)
	ctx := context.Background()
	a := liveFixture(t, s)
	other := createFixtureNamed(t, s, "secondacct", "second.test")
	if _, err := s.setWeb(ctx, other.ID, WebInput{PHPVersion: "8.3", QuotaMiB: 200, ExpectedRevision: other.Revision, Reason: "Go live"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	b := recordFor(t, s, other.ID)
	writeSiteFile(t, a, shopPlugin, "Require all denied\n")
	writeSiteFile(t, b, "private/.htaccess", "Deny from all\n")
	before := vhostOf(t, f, b.Account.ID)
	if err := s.reloadForHtaccess(ctx); err != nil {
		t.Fatal(err)
	}
	if got := folderPaths(siteOf(t, f.sites, a.Account.ID).Folders); !slices.Equal(got, []string{shopFolder}) {
		t.Fatalf("first site %v", got)
	}
	if got := folderPaths(siteOf(t, f.sites, b.Account.ID).Folders); !slices.Equal(got, []string{"/private/"}) {
		t.Fatalf("second site %v", got)
	}
	after := vhostOf(t, f, b.Account.ID)
	if strings.Contains(after, shopFolder) || after == before {
		t.Fatalf("second site's vhost:\n%s", after)
	}
	// A site whose check fails keeps what it had; the others still change.
	os.Remove(filepath.Join(b.Account.PublicHTML, "private", ".htaccess"))
	if err := os.Chmod(a.Account.PublicHTML, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(a.Account.PublicHTML, 0o750)
	if os.Geteuid() == 0 {
		t.Skip("root reads a folder with mode 0")
	}
	if err := s.reloadForHtaccess(ctx); err != nil {
		t.Fatal(err)
	}
	if got := folderPaths(siteOf(t, f.sites, a.Account.ID).Folders); !slices.Equal(got, []string{shopFolder}) {
		t.Fatalf("first site after a failed check %v", got)
	}
	if got := siteOf(t, f.sites, b.Account.ID).Folders; len(got) != 0 {
		t.Fatalf("second site %v", got)
	}
}

// TestHostileHtaccessIsBoundedAndReported: a file too large to read, and
// one whose access rules do not convert, keep today's behaviour and are
// named, in plain words, in what the site reports; the rest of the site's
// rules still apply.
func TestHostileHtaccessIsBoundedAndReported(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	ctx := context.Background()
	writeSiteFile(t, r, shopPlugin, "Require all denied\n")
	writeSiteFile(t, r, "wp-content/plugins/big/.htaccess", "Require all denied\n"+strings.Repeat("#", 2<<20))
	writeSiteFile(t, r, "wp-content/plugins/odd/.htaccess", "Deny from all\nFrobnicate on\n")
	writeSiteFile(t, r, "members/.htaccess", "AuthType Basic\nAuthName \"Members\"\nAuthUserFile /home/u/.htpasswd\nRequire valid-user\n")
	if err := s.reloadForHtaccess(ctx); err != nil {
		t.Fatal(err)
	}
	if got := folderPaths(siteOf(t, f.sites, r.Account.ID).Folders); !slices.Equal(got, []string{shopFolder}) {
		t.Fatalf("folders %v", got)
	}
	rules, err := s.siteAccessRules(ctx, r.Account.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules.Applied) != 1 || rules.Applied[0].File != "public_html/"+shopPlugin || rules.Applied[0].Path != shopFolder || rules.Applied[0].Rule != "closed to everyone (403)" {
		t.Fatalf("applied %+v", rules.Applied)
	}
	var files []string
	for _, n := range rules.NotApplied {
		files = append(files, n.File)
		if n.Reason == "" || !validText(n.Reason, 1024) {
			t.Fatalf("note %+v", n)
		}
	}
	slices.Sort(files)
	if want := []string{"public_html/members/.htaccess", "public_html/wp-content/plugins/big/.htaccess", "public_html/wp-content/plugins/odd/.htaccess"}; !slices.Equal(files, want) {
		t.Fatalf("not applied %v: %+v", files, rules.NotApplied)
	}
	if rules.ChangedAt.IsZero() {
		t.Fatal("no time")
	}
	// The same files again change nothing, not even the time.
	if err := s.reloadForHtaccess(ctx); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.siteAccessRules(ctx, r.Account.ID); !again.ChangedAt.Equal(rules.ChangedAt) {
		t.Fatalf("changed at %v, then %v", rules.ChangedAt, again.ChangedAt)
	}
}

// TestAccessAnswerIsCheckedBeforeTheConfig: the helper runs with the
// tenant's rights, so a rule it answers that olsweb would refuse never
// reaches the config, and the site's other rules still do.
func TestAccessAnswerIsCheckedBeforeTheConfig(t *testing.T) {
	site := siteName("0123456789abcdef0123456789abcdef")
	good := htaccess.FolderRule{File: shopPlugin, Path: shopFolder, Hosts: htaccess.Hosts{Kind: htaccess.HostsNone}}
	for name, bad := range map[string]htaccess.FolderRule{
		"site root":        {File: ".htaccess", Path: "/", Hosts: htaccess.Hosts{Kind: htaccess.HostsNone}},
		"quote in path":    {File: "a/.htaccess", Path: "/a\"b/", Hosts: htaccess.Hosts{Kind: htaccess.HostsNone}},
		"script allowed":   {File: "a/.htaccess", Path: "/a/", Hosts: htaccess.Hosts{Kind: htaccess.HostsNone}, Allow: []string{"x.php"}},
		"password":         {File: "a/.htaccess", Path: "/a/", Hosts: htaccess.Hosts{Kind: htaccess.HostsAll}, Realm: &htaccess.Realm{Name: "x", UserFile: "/etc/shadow"}},
		"unknown kind":     {File: "a/.htaccess", Path: "/a/", Hosts: htaccess.Hosts{Kind: "maybe"}},
		"inside the other": {File: "wp-content/plugins/shop/x/.htaccess", Path: shopFolder + "x/", Hosts: htaccess.Hosts{Kind: htaccess.HostsNone}},
	} {
		t.Run(name, func(t *testing.T) {
			entry := checkedAccess(site, fileIdentity{Dev: 1, Ino: 2}, htaccess.LiveConversion{Rules: []htaccess.FolderRule{good, bad}})
			if !reflect.DeepEqual(entry.Rules, []htaccess.FolderRule{good}) || len(entry.Notes) != 1 || entry.Notes[0].Reason == "" {
				t.Fatalf("%+v", entry)
			}
		})
	}
}

// TestMovedSiteKeepsItsFoldersAndGetsNewPlugins: a moved site's folders,
// carried from its old server, stay as they were; a plugin installed later
// adds its rule beside them; a rule that would change them is reported.
func TestMovedSiteKeepsItsFoldersAndGetsNewPlugins(t *testing.T) {
	s, f := webStore(t)
	live := liveFixture(t, s)
	ctx := context.Background()
	done := busy(s, live.Account.ID)
	if err := s.setSiteFolders(ctx, live.Account.ID, fixtureProtection(live.Account.ID), "test operator", "Move a website here"); err != nil {
		t.Fatal(err)
	}
	done()
	moved := siteOf(t, f.sites, live.Account.ID).Folders
	// The moved files, edited since: the move's rule stays.
	writeSiteFile(t, live, "wp-content/plugins/akismet/.htaccess", "Require all granted\n<Files x.json>\nRequire all denied\n</Files>\n")
	writeSiteFile(t, live, shopPlugin, "Require all denied\n")
	// A folder before the password folder would move its user file's place.
	writeSiteFile(t, live, "aaa/.htaccess", "Deny from all\n")
	if err := s.reloadForHtaccess(ctx); err != nil {
		t.Fatal(err)
	}
	folders := siteOf(t, f.sites, live.Account.ID).Folders
	if !reflect.DeepEqual(folders[:2], moved) || len(folders) != 3 || folders[2].Path != shopFolder {
		t.Fatalf("folders %+v", folders)
	}
	rules, err := s.siteAccessRules(ctx, live.Account.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules.Applied) != 1 || rules.Applied[0].Path != shopFolder {
		t.Fatalf("applied %+v", rules.Applied)
	}
	if len(rules.NotApplied) != 1 || rules.NotApplied[0].File != "public_html/aaa/.htaccess" {
		t.Fatalf("not applied %+v", rules.NotApplied)
	}
}

// TestPluginRulesSurviveARestartOfTheBroker: the checked rules are kept,
// so the config rendered when the broker starts still has them before
// any check has run.
func TestPluginRulesSurviveARestartOfTheBroker(t *testing.T) {
	s, f, opts := setupStore(t)
	s.web = &WebOptions{ServerUser: "nobody"}
	r := liveFixture(t, s)
	writeSiteFile(t, r, shopPlugin, "Require all denied\n")
	if err := s.reloadForHtaccess(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
	again, err := openStore(context.Background(), opts, f)
	if err != nil {
		t.Fatal(err)
	}
	defer again.close()
	again.web = &WebOptions{ServerUser: "nobody"}
	runs := f.fileRuns()
	f.sites = nil
	if err := again.reloadWebServer(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := folderPaths(siteOf(t, f.sites, r.Account.ID).Folders); !slices.Equal(got, []string{shopFolder}) || f.fileRuns() != runs {
		t.Fatalf("after a restart %v, %d checks", got, f.fileRuns()-runs)
	}
}

// TestWordPressInstallAppliesItsPluginsRules: a website made with New
// website has its plugins' rules in force when the install answers, before
// any watcher restart.
func TestWordPressInstallAppliesItsPluginsRules(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	f.wpFiles = map[string]string{shopPlugin: "Require all denied\n"}
	if _, err := s.installWordPress(context.Background(), r.Account.ID, wordpressInput(r.Account.Username, r.Account.Revision), "test operator"); err != nil {
		t.Fatal(err)
	}
	if got := folderPaths(siteOf(t, f.sites, r.Account.ID).Folders); !slices.Equal(got, []string{shopFolder}) {
		t.Fatalf("after the install %v", got)
	}
}

// TestRejectedRulesKeepTheConfigInForce: if the config test refuses the
// site list with the new rules, the rules in force before stay, and the
// web server still restarts for the .htaccess changes.
func TestRejectedRulesKeepTheConfigInForce(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	ctx := context.Background()
	writeSiteFile(t, r, shopPlugin, "Require all denied\n")
	if err := s.reloadForHtaccess(ctx); err != nil {
		t.Fatal(err)
	}
	logs := captureRecoveryLog(t)
	writeSiteFile(t, r, "wp-content/plugins/refused/.htaccess", "Require all denied\n")
	f.rejectFolder = "/wp-content/plugins/refused/"
	before := f.siteApplies
	if err := s.reloadForHtaccess(ctx); err != nil {
		t.Fatal(err)
	}
	// The whole list, the site's new rules alone, then the restart with the
	// rules in force.
	if got := folderPaths(siteOf(t, f.sites, r.Account.ID).Folders); !slices.Equal(got, []string{shopFolder}) || f.siteApplies != before+3 {
		t.Fatalf("folders %v after %d installs", got, f.siteApplies-before)
	}
	if out := logged(logs); !strings.Contains(out, "access rules") || strings.Contains(out, r.Account.Username) {
		t.Fatalf("log %q", out)
	}
}

// TestOneSitesRefusedRulesHoldUpNoOther: when the config test refuses the
// list with one website's new rules, another website's new rules still go
// in, and the refused website keeps what it had.
func TestOneSitesRefusedRulesHoldUpNoOther(t *testing.T) {
	s, f := webStore(t)
	ctx := context.Background()
	a := liveFixture(t, s)
	other := createFixtureNamed(t, s, "secondacct", "second.test")
	if _, err := s.setWeb(ctx, other.ID, WebInput{PHPVersion: "8.3", QuotaMiB: 200, ExpectedRevision: other.Revision, Reason: "Go live"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	b := recordFor(t, s, other.ID)
	writeSiteFile(t, a, shopPlugin, "Require all denied\n")
	if err := s.reloadForHtaccess(ctx); err != nil {
		t.Fatal(err)
	}
	captureRecoveryLog(t)
	writeSiteFile(t, a, "wp-content/plugins/refused/.htaccess", "Require all denied\n")
	writeSiteFile(t, b, "private/.htaccess", "Deny from all\n")
	f.rejectFolder = "/wp-content/plugins/refused/"
	if err := s.reloadForHtaccess(ctx); err != nil {
		t.Fatal(err)
	}
	if got := folderPaths(siteOf(t, f.sites, a.Account.ID).Folders); !slices.Equal(got, []string{shopFolder}) {
		t.Fatalf("refused site %v", got)
	}
	if got := folderPaths(siteOf(t, f.sites, b.Account.ID).Folders); !slices.Equal(got, []string{"/private/"}) {
		t.Fatalf("other site %v", got)
	}
	// What is kept is what is in force: a start renders the same.
	if got := s.access[b.Account.ID].Rules; len(got) != 1 || got[0].Path != "/private/" {
		t.Fatalf("kept %+v", got)
	}
	if got := s.access[a.Account.ID].Rules; len(got) != 1 {
		t.Fatalf("kept for the refused site %+v", got)
	}
}

// TestAnOlderCheckNeverReplacesANewerOne: a restart's check and an
// install's can run at once; whichever started later stays.
func TestAnOlderCheckNeverReplacesANewerOne(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	ctx := context.Background()
	writeSiteFile(t, r, shopPlugin, "Require all denied\n")
	older, err := s.checkAccess(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	writeSiteFile(t, r, "wp-content/plugins/later/.htaccess", "Require all denied\n")
	newer, err := s.checkAccess(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.installAccess(ctx, map[string]siteAccess{r.Account.ID: newer}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.installAccess(ctx, map[string]siteAccess{r.Account.ID: older}, false); err != nil {
		t.Fatal(err)
	}
	if got := folderPaths(siteOf(t, f.sites, r.Account.ID).Folders); !slices.Equal(got, []string{"/wp-content/plugins/later/", shopFolder}) {
		t.Fatalf("folders %v", got)
	}
}

// TestAccessRulesRead: the broker answers what a website's .htaccess files
// give it; a site never checked answers empty lists.
func TestAccessRulesRead(t *testing.T) {
	s, _ := webStore(t)
	r := liveFixture(t, s)
	get := func(id string) (int, string) {
		w := httptest.NewRecorder()
		handler(s).ServeHTTP(w, httptest.NewRequest("GET", "http://unix/v1/accounts/"+id+"/access-rules", nil))
		return w.Code, w.Body.String()
	}
	if code, out := get(r.Account.ID); code != 200 || !strings.Contains(out, `"applied":[]`) || !strings.Contains(out, `"not_applied":[]`) {
		t.Fatalf("before a check: %d %s", code, out)
	}
	writeSiteFile(t, r, shopPlugin, "Require all denied\n")
	writeSiteFile(t, r, "wp-content/plugins/odd/.htaccess", "Deny from all\nFrobnicate on\n")
	if err := s.reloadForHtaccess(context.Background()); err != nil {
		t.Fatal(err)
	}
	code, out := get(r.Account.ID)
	if code != 200 || !strings.Contains(out, `"applied":[{"file":"public_html/`+shopPlugin+`","path":"`+shopFolder+`","rule":"closed to everyone (403)"}]`) ||
		!strings.Contains(out, `"file":"public_html/wp-content/plugins/odd/.htaccess","line":2,"directive":"Frobnicate on"`) {
		t.Fatalf("after a check: %d %s", code, out)
	}
	if code, _ := get("0123456789abcdef0123456789abcdef"); code != 404 {
		t.Fatalf("unknown account: %d", code)
	}
	if code, _ := get("not-an-id"); code != 400 {
		t.Fatalf("bad id: %d", code)
	}
}

// TestAnotherPublicHTMLDropsTheOldRulesAndWakesTheWatcher: the rules came
// from the folder the site used; once it uses another, they no longer
// apply, and the watcher is asked for a restart that checks the new one.
func TestAnotherPublicHTMLDropsTheOldRulesAndWakesTheWatcher(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	wakes := 0
	s.htaccessWake = func() { wakes++ }
	writeSiteFile(t, r, shopPlugin, "Require all denied\n")
	if err := s.reloadForHtaccess(context.Background()); err != nil {
		t.Fatal(err)
	}
	tenantMovesPublicHTML(f, r.Account.Username)
	f.missingPath = ""
	if _, err := adopt(s, r.Account.ID, r.Account.Revision); err != nil {
		t.Fatal(err)
	}
	if wakes != 1 {
		t.Fatalf("%d wakes", wakes)
	}
	if err := s.reloadWebServer(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := siteOf(t, f.sites, r.Account.ID).Folders; len(got) != 0 {
		t.Fatalf("the old folder's rules %+v", got)
	}
	if err := s.reloadForHtaccess(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := folderPaths(siteOf(t, f.sites, r.Account.ID).Folders); !slices.Equal(got, []string{shopFolder}) {
		t.Fatalf("after the check %v", got)
	}
}

// TestAccessChecksWaitForUnfinishedOperations: as for every restart, an
// unfinished operation holds the check up, and nothing is scanned.
func TestAccessChecksWaitForUnfinishedOperations(t *testing.T) {
	s, f := webStore(t)
	a := createFixture(t, s)
	f.failure = "web-after"
	if _, err := s.setWeb(context.Background(), a.ID, WebInput{PHPVersion: "8.3", QuotaMiB: 200, ExpectedRevision: a.Revision, Reason: "Go live"}, "test operator"); !errors.Is(err, ErrRecovery) {
		t.Fatalf("failed apply: %v", err)
	}
	f.failure = ""
	runs := f.fileRuns()
	if err := s.reloadForHtaccess(context.Background()); !errors.Is(err, errHoldsEveryChange) || f.fileRuns() != runs {
		t.Fatalf("%v, %d checks", err, f.fileRuns()-runs)
	}
}
